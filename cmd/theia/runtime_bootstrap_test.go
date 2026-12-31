package main

// This file exercises runtime bootstrap behavior so refactors preserve the documented contract.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/lollinoo/theia/internal/domain"
	"github.com/lollinoo/theia/internal/logging"
	"github.com/lollinoo/theia/internal/repository/postgres"
	"github.com/lollinoo/theia/internal/service"
	"github.com/lollinoo/theia/internal/syslog"
	"github.com/lollinoo/theia/internal/ws"
	"gopkg.in/yaml.v3"
)

type stubRuntimeStopper struct {
	name  string
	stops *[]string
	mu    *sync.Mutex
}

func (s stubRuntimeStopper) Stop() {
	if s.mu != nil {
		s.mu.Lock()
		defer s.mu.Unlock()
	}
	*s.stops = append(*s.stops, s.name)
}

type blockingRuntimeStopper struct {
	started chan struct{}
	release <-chan struct{}
}

func (s blockingRuntimeStopper) Stop() {
	close(s.started)
	<-s.release
}

type stubRuntimeServer struct {
	listenErr error
}

type orderedRuntimePipelineStarter struct {
	events *[]string
}

func (s orderedRuntimePipelineStarter) Start(context.Context) error {
	*s.events = append(*s.events, "pipeline-start")
	return nil
}

type orderedTopologyRecoveryCoordinator struct {
	events *[]string
}

func (c orderedTopologyRecoveryCoordinator) PrepareRecovery(
	context.Context,
) (service.DeviceImportTopologyRecoveryPlan, error) {
	*c.events = append(*c.events, "recovery-prepare")
	return service.DeviceImportTopologyRecoveryPlan{}, nil
}

func (c orderedTopologyRecoveryCoordinator) ResumeRecovery(
	context.Context,
	service.DeviceImportTopologyRecoveryPlan,
) error {
	*c.events = append(*c.events, "recovery-resume")
	return nil
}

func (s stubRuntimeServer) ListenAndServe() error {
	return s.listenErr
}

func (stubRuntimeServer) Shutdown(context.Context) error {
	return nil
}

func TestStartPipelineWithTopologyRecoveryRepairsStateBeforeWorkers(t *testing.T) {
	events := make([]string, 0, 3)
	err := startPipelineWithTopologyRecovery(
		context.Background(),
		orderedRuntimePipelineStarter{events: &events},
		orderedTopologyRecoveryCoordinator{events: &events},
	)
	if err != nil {
		t.Fatalf("startPipelineWithTopologyRecovery: %v", err)
	}
	if got, want := fmt.Sprint(events), "[recovery-prepare pipeline-start recovery-resume]"; got != want {
		t.Fatalf("startup order = %s, want %s", got, want)
	}
}

type runtimeDebugSettingsRepo struct {
	values map[string]string
}

type runtimeWebSocketPipelineStub struct {
	hub       *ws.Hub
	syncCalls chan ws.RuntimeSyncRequest
	ackCalls  chan ws.RuntimeCursor
}

func (s *runtimeWebSocketPipelineStub) GetOrBuildOverviewSnapshot() (*ws.SnapshotPayload, uint64) {
	return ws.EmptySnapshot(), 42
}

func (s *runtimeWebSocketPipelineStub) GetAlerts() ws.AlertMessagePayload {
	return ws.AlertMessagePayload{}
}

func (s *runtimeWebSocketPipelineStub) GetPrometheusStatus() ws.PrometheusStatusPayload {
	return ws.PrometheusStatusPayload{}
}

func (s *runtimeWebSocketPipelineStub) SyncOverviewClient(client *ws.Client, request ws.RuntimeSyncRequest) {
	snapshot := ws.EmptySnapshot()
	s.hub.ReplaceOverviewStream(client, ws.OverviewSyncBatch{
		Reason:          ws.ResyncReasonClientResync,
		Mode:            ws.OverviewSyncModeSnapshot,
		RuntimeStreamID: "runtime-stream-1",
		TargetVersion:   42,
		RuntimeIdentity: ws.RuntimeIdentityForSnapshot(snapshot),
		Snapshot:        snapshot,
	})
	s.syncCalls <- request
}

func (s *runtimeWebSocketPipelineStub) ObserveRuntimeAck(_ *ws.Client, cursor ws.RuntimeCursor) {
	s.ackCalls <- cursor
}

func TestRuntimeBootstrapWebSocketHandlerWiresRuntimeControls(t *testing.T) {
	hub := ws.NewHub()
	go hub.Run()
	pipeline := &runtimeWebSocketPipelineStub{
		hub:       hub,
		syncCalls: make(chan ws.RuntimeSyncRequest, 1),
		ackCalls:  make(chan ws.RuntimeCursor, 1),
	}
	server := httptest.NewServer(newRuntimeWebSocketHandler(hub, pipeline, nil))
	t.Cleanup(server.Close)

	wsURL := "ws" + strings.TrimPrefix(server.URL, "http") +
		"?runtime_protocol=2&runtime_stream_id=runtime-stream-1&runtime_version=41"
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("dial runtime WebSocket handler: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })

	wantBootstrapCursor := ws.RuntimeCursor{StreamID: "runtime-stream-1", Version: 41, Known: true}
	select {
	case request := <-pipeline.syncCalls:
		if request.Cursor != wantBootstrapCursor {
			t.Fatalf("bootstrap sync cursor = %#v, want %#v", request.Cursor, wantBootstrapCursor)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for production runtime sync callback")
	}

	if err := conn.WriteJSON(map[string]any{
		"type": ws.MessageTypeRuntimeAck,
		"payload": map[string]any{
			"runtime_stream_id": "runtime-stream-1",
			"runtime_version":   42,
		},
	}); err != nil {
		t.Fatalf("write production runtime ACK: %v", err)
	}
	wantAck := ws.RuntimeCursor{StreamID: "runtime-stream-1", Version: 42, Known: true}
	select {
	case cursor := <-pipeline.ackCalls:
		if cursor != wantAck {
			t.Fatalf("observed runtime ACK = %#v, want %#v", cursor, wantAck)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for production runtime ACK observer")
	}
}

func (r runtimeDebugSettingsRepo) Get(key string) (string, error) {
	value, ok := r.values[key]
	if !ok {
		return "", errors.New("missing setting")
	}
	return value, nil
}

func (r runtimeDebugSettingsRepo) Set(key, value string) error {
	if r.values == nil {
		r.values = map[string]string{}
	}
	r.values[key] = value
	return nil
}

func (r runtimeDebugSettingsRepo) GetAll() (map[string]string, error) {
	out := make(map[string]string, len(r.values))
	for key, value := range r.values {
		out[key] = value
	}
	return out, nil
}

func TestRuntimeDebugSettingsSummaryIncludesEffectivePollingConfig(t *testing.T) {
	cfg := &runtimeConfig{
		ListenAddr: ":8080",
		LogLevel:   "debug",
	}
	repo := runtimeDebugSettingsRepo{values: map[string]string{
		domain.SettingPollingInterval:            "30",
		domain.SettingSNMPWorkerPoolPerformance:  "32",
		domain.SettingSNMPWorkerPoolOperational:  "16",
		domain.SettingSNMPWorkerPoolStatic:       "6",
		domain.SettingPollingMaxWorkersPerDevice: "2",
		domain.SettingSNMPTimeout:                "8",
		domain.SettingSNMPRetries:                "1",
		domain.SettingPollingWebSocketCoalesceMS: "250",
		domain.SettingPrometheusURL:              "http://prometheus.internal:9090",
	}}

	summary := runtimeDebugSettingsSummary(cfg, repo)

	for _, want := range []string{
		"log_level=debug", "listen=:8080",
		"polling_interval_seconds=30",
		"pool_performance=32",
		"pool_operational=16",
		"pool_static=6",
		"polling_max_workers_per_device=2",
		"snmp_timeout_seconds=8",
		"snmp_retries=1",
		"websocket_coalesce_ms=250",
		"prometheus_configured=true",
	} {
		if !strings.Contains(summary, want) {
			t.Fatalf("summary missing %s: %q", want, summary)
		}
	}
	if strings.Contains(summary, "prometheus.internal") {
		t.Fatalf("summary leaked Prometheus URL: %q", summary)
	}
}

func TestRuntimeDebugSettingsSummaryIncludesMonitoringFlagsWithoutLeaking(t *testing.T) {
	tests := []struct {
		name      string
		cfg       *runtimeConfig
		wantParts []string
		denyParts []string
	}{
		{
			name: "configured and enabled",
			cfg: func() *runtimeConfig {
				cfg := &runtimeConfig{ListenAddr: ":8080", LogLevel: "debug"}
				cfg.Monitoring.VictoriaMetricsURL = "https://ingest:vm-secret-token@vm.internal:8428"
				cfg.Monitoring.VictoriaLogsURL = "https://ingest:vl-secret-token@vl.internal:9428"
				cfg.Monitoring.RemoteWriteEnabled = true
				cfg.Monitoring.SyslogEnabled = true
				cfg.Monitoring.SyslogUDPAddr = ":5514"
				cfg.Monitoring.SyslogTCPAddr = ":5514"
				cfg.Monitoring.SyslogAllowedCIDRs = "10.200.0.0/16"
				cfg.Monitoring.AppLogsToVictoriaLogs = true
				return cfg
			}(),
			wantParts: []string{
				"victoriametrics_configured=true",
				"victorialogs_configured=true",
				"remote_write_enabled=true",
				"syslog_enabled=true",
				"app_logs_enabled=true",
			},
			denyParts: []string{
				"vm.internal",
				"vl.internal",
				"vm-secret-token",
				"vl-secret-token",
				"10.200.0.0/16",
				":5514",
			},
		},
		{
			name: "configured but remote write and syslog disabled",
			cfg: func() *runtimeConfig {
				cfg := &runtimeConfig{ListenAddr: ":8080", LogLevel: "info"}
				cfg.Monitoring.VictoriaMetricsURL = "http://vm.internal:8428"
				cfg.Monitoring.RemoteWriteEnabled = false
				cfg.Monitoring.SyslogEnabled = true
				cfg.Monitoring.SyslogUDPAddr = ":5514"
				cfg.Monitoring.AppLogsToVictoriaLogs = false
				return cfg
			}(),
			wantParts: []string{
				"victoriametrics_configured=true",
				"victorialogs_configured=false",
				"remote_write_enabled=false",
				"syslog_enabled=false",
				"app_logs_enabled=false",
			},
			denyParts: []string{"vm.internal", ":5514"},
		},
		{
			name: "nil config",
			cfg:  nil,
			wantParts: []string{
				"victoriametrics_configured=false",
				"victorialogs_configured=false",
				"remote_write_enabled=false",
				"syslog_enabled=false",
				"app_logs_enabled=false",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			summary := runtimeDebugSettingsSummary(tt.cfg, runtimeDebugSettingsRepo{})
			for _, want := range tt.wantParts {
				if !strings.Contains(summary, want) {
					t.Fatalf("summary missing %s: %q", want, summary)
				}
			}
			for _, deny := range tt.denyParts {
				if strings.Contains(summary, deny) {
					t.Fatalf("summary leaked %q: %q", deny, summary)
				}
			}
		})
	}

	t.Run("settings repo overrides app_logs_enabled", func(t *testing.T) {
		cfg := &runtimeConfig{ListenAddr: ":8080", LogLevel: "info"}
		cfg.Monitoring.VictoriaLogsURL = "https://token@vl.secret:9428"
		cfg.Monitoring.AppLogsToVictoriaLogs = false
		repo := runtimeDebugSettingsRepo{values: map[string]string{
			domain.SettingMonitoringAppLogsEnabled: "true",
		}}
		summary := runtimeDebugSettingsSummary(cfg, repo)
		if !strings.Contains(summary, "app_logs_enabled=true") {
			t.Fatalf("summary missing app_logs_enabled=true: %q", summary)
		}
		if strings.Contains(summary, "vl.secret") || strings.Contains(summary, "token@") {
			t.Fatalf("summary leaked VictoriaLogs credentials: %q", summary)
		}
	})
}

func TestProductionStagingConfigSurfacesDoNotShipSecretDefaults(t *testing.T) {
	repoRoot := filepath.Clean(filepath.Join("..", ".."))
	surfaces := []struct {
		path                 string
		deploymentEnv        string
		requireBlankEnvValue bool
		requirePostgresEnv   bool
		rejectConcreteDSN    bool
	}{
		{path: ".env.prod.example", deploymentEnv: "production", requireBlankEnvValue: true, rejectConcreteDSN: true},
		{path: ".env.staging.example", deploymentEnv: "staging", requireBlankEnvValue: true, rejectConcreteDSN: true},
		{path: "docker-compose.prod.yml", deploymentEnv: "production", requirePostgresEnv: true},
		{path: "docker-compose.staging.yml", deploymentEnv: "staging", requirePostgresEnv: true},
		{path: "Makefile"},
		{path: "SETUP.md", rejectConcreteDSN: true},
		{path: "config.example.yaml", rejectConcreteDSN: true},
		{path: "cmd/theia/runtime_bootstrap.go", rejectConcreteDSN: true},
	}
	unsafeFragments := []struct {
		name  string
		value string
	}{
		{name: "overrideable deployment environment", value: "THEIA_DEPLOYMENT_ENV=${THEIA_DEPLOYMENT_ENV:-"},
		{name: "placeholder PostgreSQL password", value: "POSTGRES_PASSWORD=change-me"},
		{name: "concrete PostgreSQL DSN example", value: "THEIA_DB_DSN=postgres://"},
		{name: "placeholder PostgreSQL DSN password", value: "THEIA_DB_DSN=postgres://theia:change-me@"},
		{name: "PostgreSQL password fallback", value: "POSTGRES_PASSWORD:-"},
		{name: "PostgreSQL DSN fallback", value: "THEIA_DB_DSN:-postgres://"},
	}
	concreteDSNFragments := []struct {
		name  string
		value string
	}{
		{name: "concrete local PostgreSQL DSN example", value: "postgres://theia:theia@"},
		{name: "concrete yaml PostgreSQL DSN example", value: "db_dsn: \"postgres://"},
	}

	if isTracked, err := gitPathIsTracked(repoRoot, "config.yaml"); err != nil {
		t.Fatalf("check tracked config.yaml: %v", err)
	} else if isTracked {
		t.Error("config.yaml must not be tracked because local config files may contain secrets")
	}
	gitignoreBytes, err := os.ReadFile(filepath.Join(repoRoot, ".gitignore"))
	if err != nil {
		t.Fatalf("ReadFile(.gitignore): %v", err)
	}
	if !gitignoreHasPattern(string(gitignoreBytes), "config.yaml") {
		t.Error(".gitignore must ignore config.yaml")
	}

	for _, surface := range surfaces {
		t.Run(surface.path, func(t *testing.T) {
			contentBytes, err := os.ReadFile(filepath.Join(repoRoot, surface.path))
			if err != nil {
				t.Fatalf("ReadFile(%s): %v", surface.path, err)
			}
			content := string(contentBytes)

			if surface.deploymentEnv != "" && !surfaceContainsDeploymentEnv(content, surface.deploymentEnv) {
				t.Errorf("%s must set THEIA_DEPLOYMENT_ENV for %s validation", surface.path, surface.deploymentEnv)
			}
			for _, unsafe := range unsafeFragments {
				if strings.Contains(content, unsafe.value) {
					t.Errorf("%s contains unsafe %s fragment %q", surface.path, unsafe.name, unsafe.value)
				}
			}
			if surface.rejectConcreteDSN {
				for _, unsafe := range concreteDSNFragments {
					if strings.Contains(content, unsafe.value) {
						t.Errorf("%s contains unsafe %s fragment %q", surface.path, unsafe.name, unsafe.value)
					}
				}
			}
			if surface.requireBlankEnvValue {
				for _, key := range []string{"THEIA_DB_DSN", "POSTGRES_PASSWORD", "THEIA_SESSION_SECRET", "THEIA_METRICS_TOKEN"} {
					value, ok := envExampleAssignment(content, key)
					if !ok {
						t.Errorf("%s must include %s=", surface.path, key)
						continue
					}
					if value != "" {
						t.Errorf("%s must leave %s blank in the tracked example", surface.path, key)
					}
				}
			}
			if surface.requirePostgresEnv {
				const postgresPasswordRequirement = "- POSTGRES_PASSWORD=${POSTGRES_PASSWORD:?POSTGRES_PASSWORD must be set}"
				if got := countActiveLines(content, postgresPasswordRequirement); got < 2 {
					t.Errorf("%s must pass POSTGRES_PASSWORD to both backend and postgres service; found %d active entries", surface.path, got)
				}
				const sessionSecretRequirement = "- THEIA_SESSION_SECRET=${THEIA_SESSION_SECRET:?THEIA_SESSION_SECRET must be set}"
				if got := countActiveLines(content, sessionSecretRequirement); got != 1 {
					t.Errorf("%s must pass required THEIA_SESSION_SECRET to backend; found %d active entries", surface.path, got)
				}
				const metricsTokenRequirement = "- THEIA_METRICS_TOKEN=${THEIA_METRICS_TOKEN:?THEIA_METRICS_TOKEN must be set}"
				if got := countActiveLines(content, metricsTokenRequirement); got != 1 {
					t.Errorf("%s must pass required THEIA_METRICS_TOKEN to backend; found %d active entries", surface.path, got)
				}
			}
		})
	}
}

func TestSessionSecretDocumentationMatchesRuntimeRequirement(t *testing.T) {
	repoRoot := filepath.Clean(filepath.Join("..", ".."))
	docs := []string{"config.example.yaml", "SETUP.md"}
	stalePhrases := []string{
		"Required for staging and production",
		"required for staging/production runtime startup",
	}
	wantPhrase := "Required whenever the backend initializes first-party password auth"

	for _, doc := range docs {
		t.Run(doc, func(t *testing.T) {
			contentBytes, err := os.ReadFile(filepath.Join(repoRoot, doc))
			if err != nil {
				t.Fatalf("ReadFile(%s): %v", doc, err)
			}
			content := string(contentBytes)
			for _, stale := range stalePhrases {
				if strings.Contains(content, stale) {
					t.Fatalf("%s contains stale session_secret requirement wording %q", doc, stale)
				}
			}
			if !strings.Contains(content, wantPhrase) {
				t.Fatalf("%s must document session_secret as a runtime auth requirement", doc)
			}
		})
	}
}

func TestSetupRequiredOperatorInputsIncludeMetricsToken(t *testing.T) {
	repoRoot := filepath.Clean(filepath.Join("..", ".."))
	contentBytes, err := os.ReadFile(filepath.Join(repoRoot, "SETUP.md"))
	if err != nil {
		t.Fatalf("ReadFile(SETUP.md): %v", err)
	}
	content := string(contentBytes)
	requiredKeys := []string{
		"THEIA_ENCRYPTION_KEY",
		"THEIA_SESSION_SECRET",
		"THEIA_METRICS_TOKEN",
		"THEIA_DB_DSN",
		"POSTGRES_PASSWORD",
	}

	for _, heading := range []string{"## Production Environment", "## Staging Environment"} {
		t.Run(heading, func(t *testing.T) {
			block := markdownBlockBetween(content, heading, "For bundled PostgreSQL")
			for _, key := range requiredKeys {
				if !strings.Contains(block, "- `"+key) {
					t.Errorf("SETUP.md %s required operator inputs missing %s", heading, key)
				}
			}
		})
	}
}

func TestCIImageJobsPublishThroughSharedScriptAfterGates(t *testing.T) {
	repoRoot := filepath.Clean(filepath.Join("..", ".."))
	workflow := readGitHubWorkflow(t, filepath.Join(repoRoot, ".github", "workflows", "ci.yml"))

	for _, jobName := range []string{"publish-master-images", "publish-release-images"} {
		t.Run(jobName, func(t *testing.T) {
			job := requireWorkflowJob(t, workflow, jobName)
			for _, want := range []string{"always()", "!contains(needs.*.result, 'failure')", "!contains(needs.*.result, 'cancelled')"} {
				if !strings.Contains(job.If, want) {
					t.Fatalf("%s if = %q, want fragment %q", jobName, job.If, want)
				}
			}
			for _, want := range []string{"backend-fast", "frontend-fast", "browser-e2e", "deployment-integration"} {
				if !stringSliceContains([]string(job.Needs), want) {
					t.Fatalf("%s needs = %#v, want %q", jobName, job.Needs, want)
				}
			}
			if job.Permissions["packages"] != "write" {
				t.Fatalf("%s packages permission = %q, want write", jobName, job.Permissions["packages"])
			}

			checkoutIndex, publishIndex := -1, -1
			for i, step := range job.Steps {
				if step.Uses == "actions/checkout@v7" && checkoutIndex == -1 {
					checkoutIndex = i
				}
				if strings.Contains(step.Run, "scripts/ci/publish-images.sh") {
					publishIndex = i
					if step.Env["GHCR_TOKEN"] != "${{ secrets.GITHUB_TOKEN }}" {
						t.Fatalf("%s GHCR_TOKEN = %q, want GitHub token", jobName, step.Env["GHCR_TOKEN"])
					}
				}
			}
			if publishIndex == -1 {
				t.Fatalf("%s has no step running scripts/ci/publish-images.sh", jobName)
			}
			if checkoutIndex == -1 || checkoutIndex > publishIndex {
				t.Fatalf("%s checkout index = %d, want before publish step %d", jobName, checkoutIndex, publishIndex)
			}
		})
	}
}

func TestDockerfileUsesPostgres18ClientTools(t *testing.T) {
	repoRoot := filepath.Clean(filepath.Join("..", ".."))
	content, err := os.ReadFile(filepath.Join(repoRoot, "Dockerfile"))
	if err != nil {
		t.Fatalf("read Dockerfile: %v", err)
	}
	dockerfile := string(content)

	if !strings.Contains(dockerfile, "FROM postgres:18-bookworm AS postgres-tools") {
		t.Fatalf("Dockerfile postgres-tools stage must use PostgreSQL 18 client tools")
	}
	for _, tool := range []string{"pg_dump", "pg_restore", "psql"} {
		want := "/usr/lib/postgresql/18/bin/" + tool
		if !strings.Contains(dockerfile, want) {
			t.Fatalf("Dockerfile must copy %s from PostgreSQL 18 tools", tool)
		}
	}
}

func TestDeploymentConfigsUsePostgres18(t *testing.T) {
	repoRoot := filepath.Clean(filepath.Join("..", ".."))
	imageFiles := []struct {
		path      string
		wantCount int
	}{
		{path: "docker-compose.yml", wantCount: 1},
		{path: "docker-compose.prod.yml", wantCount: 1},
		{path: "docker-compose.staging.yml", wantCount: 1},
		{path: filepath.Join(".woodpecker", "woodpecker.yml"), wantCount: 2},
		{path: filepath.Join(".github", "workflows", "ci.yml"), wantCount: 2},
	}

	for _, file := range imageFiles {
		t.Run(file.path, func(t *testing.T) {
			content, err := os.ReadFile(filepath.Join(repoRoot, file.path))
			if err != nil {
				t.Fatalf("read %s: %v", file.path, err)
			}
			var images []string
			for _, line := range strings.Split(string(content), "\n") {
				line = strings.TrimSpace(line)
				if strings.HasPrefix(line, "image: postgres:") {
					images = append(images, strings.TrimPrefix(line, "image: "))
				}
			}
			if len(images) != file.wantCount {
				t.Fatalf("%s PostgreSQL image count = %d, want %d", file.path, len(images), file.wantCount)
			}
			for _, image := range images {
				if image != "postgres:18-bookworm" {
					t.Fatalf("%s PostgreSQL image = %q, want postgres:18-bookworm", file.path, image)
				}
			}
		})
	}

	volumeFiles := []struct {
		path            string
		wantVolume      string
		forbiddenVolume string
	}{
		{
			path:            "docker-compose.yml",
			wantVolume:      "theia-postgres18-data:/var/lib/postgresql",
			forbiddenVolume: "theia-postgres-data:/var/lib/postgresql",
		},
		{
			path:            "docker-compose.prod.yml",
			wantVolume:      "theia-prod-postgres18-data:/var/lib/postgresql",
			forbiddenVolume: "theia-prod-postgres-data:/var/lib/postgresql",
		},
		{
			path:            "docker-compose.staging.yml",
			wantVolume:      "theia-staging-postgres18-data:/var/lib/postgresql",
			forbiddenVolume: "theia-staging-postgres-data:/var/lib/postgresql",
		},
	}
	for _, file := range volumeFiles {
		t.Run(file.path+"-volume", func(t *testing.T) {
			content, err := os.ReadFile(filepath.Join(repoRoot, file.path))
			if err != nil {
				t.Fatalf("read %s: %v", file.path, err)
			}
			text := string(content)
			if strings.Contains(text, ":/var/lib/postgresql/data") {
				t.Fatalf("%s still uses the pre-18 PostgreSQL data mount", file.path)
			}
			if !strings.Contains(text, file.wantVolume) {
				t.Fatalf("%s must contain PostgreSQL volume %q", file.path, file.wantVolume)
			}
			if strings.Contains(text, file.forbiddenVolume) {
				t.Fatalf("%s still reuses legacy PostgreSQL volume %q", file.path, file.forbiddenVolume)
			}
		})
	}
}

func TestWoodpeckerPipelineUsesWorkflowDirectory(t *testing.T) {
	repoRoot := filepath.Clean(filepath.Join("..", ".."))
	legacyPath := filepath.Join(repoRoot, "woodpecker.yml")
	if _, err := os.Stat(legacyPath); err == nil {
		t.Fatalf("legacy Woodpecker pipeline %s still exists", legacyPath)
	} else if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("stat legacy Woodpecker pipeline: %v", err)
	}

	workflowPath := filepath.Join(repoRoot, ".woodpecker", "woodpecker.yml")
	content, err := os.ReadFile(workflowPath)
	if err != nil {
		t.Fatalf("read Woodpecker workflow pipeline: %v", err)
	}
	var workflow map[string]any
	if err := yaml.Unmarshal(content, &workflow); err != nil {
		t.Fatalf("parse Woodpecker workflow pipeline: %v", err)
	}
	if workflow["steps"] == nil {
		t.Fatal("Woodpecker workflow pipeline has no steps")
	}
}

func TestImagePublishingPushesPullableManifests(t *testing.T) {
	repoRoot := filepath.Clean(filepath.Join("..", ".."))
	content, err := os.ReadFile(filepath.Join(repoRoot, "scripts", "ci", "publish-images.sh"))
	if err != nil {
		t.Fatalf("read publish-images.sh: %v", err)
	}
	script := string(content)
	for _, option := range []string{"--push", "--provenance=false", "--sbom=false", "docker buildx build"} {
		if !strings.Contains(script, option) {
			t.Fatalf("publish-images.sh missing %s", option)
		}
	}

	pipeline, err := os.ReadFile(filepath.Join(repoRoot, ".woodpecker", "woodpecker.yml"))
	if err != nil {
		t.Fatalf("read Woodpecker workflow pipeline: %v", err)
	}
	for _, call := range []string{
		"publish-images.sh linux/amd64 master",
		`publish-images.sh linux/amd64,linux/arm64 "$CI_COMMIT_TAG" latest`,
	} {
		if !strings.Contains(string(pipeline), call) {
			t.Fatalf("Woodpecker pipeline missing %q", call)
		}
	}
}

func TestPrometheusConfigsScrapeBackendMetrics(t *testing.T) {
	repoRoot := filepath.Clean(filepath.Join("..", ".."))
	tests := []struct {
		path     string
		wantAuth bool
	}{
		{path: "docker/prometheus/prometheus.yml"},
		{path: "docker/prometheus/prometheus.prod.yml", wantAuth: true},
	}

	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			cfg := readPrometheusConfig(t, filepath.Join(repoRoot, tt.path))
			job := requirePrometheusScrapeJob(t, cfg, "theia-backend")
			if job.MetricsPath != "/metrics" {
				t.Fatalf("%s theia-backend metrics_path = %q, want /metrics", tt.path, job.MetricsPath)
			}
			if !prometheusScrapeJobHasTarget(job, "backend:8080") {
				t.Fatalf("%s theia-backend targets = %#v, want backend:8080", tt.path, job.StaticConfigs)
			}

			if !tt.wantAuth {
				if job.Authorization.Type != "" || job.Authorization.Credentials != "" || job.Authorization.CredentialsFile != "" {
					t.Fatalf("%s dev backend scrape must not require auth by default: %#v", tt.path, job.Authorization)
				}
				return
			}

			if job.Authorization.Type != "Bearer" {
				t.Fatalf("%s authorization.type = %q, want Bearer", tt.path, job.Authorization.Type)
			}
			if job.Authorization.Credentials != "" {
				t.Fatalf("%s must not embed a literal bearer token", tt.path)
			}
			if job.Authorization.CredentialsFile != "/run/secrets/theia_metrics_token" {
				t.Fatalf("%s authorization.credentials_file = %q, want /run/secrets/theia_metrics_token", tt.path, job.Authorization.CredentialsFile)
			}
			if !stringSliceContains(cfg.RuleFiles, "/etc/prometheus/alert_rules.yml") {
				t.Fatalf("%s rule_files = %#v, want absolute alert rules path for generated production config", tt.path, cfg.RuleFiles)
			}
		})
	}
}

func TestProductionMetricsStackUsesComposeNetworkAndMetricsSecret(t *testing.T) {
	repoRoot := filepath.Clean(filepath.Join("..", ".."))
	compose := readComposeConfig(t, filepath.Join(repoRoot, "docker-compose.prod.yml"))
	prometheus, ok := compose.Services["prometheus"]
	if !ok {
		t.Fatal("docker-compose.prod.yml missing prometheus service")
	}
	if prometheus.NetworkMode != "" {
		t.Fatalf("prometheus network_mode = %q, want Compose network so backend service DNS is reachable", prometheus.NetworkMode)
	}
	if !stringSliceContains(prometheus.Networks, "theia-net") {
		t.Fatalf("prometheus networks = %#v, want theia-net", prometheus.Networks)
	}
	if !stringSliceContains(prometheus.Ports, "${PROMETHEUS_BIND_ADDR:-127.0.0.1}:${PROMETHEUS_PORT:-9090}:9090") {
		t.Fatalf("prometheus ports = %#v, want loopback-bound PROMETHEUS_PORT mapping", prometheus.Ports)
	}
	if !stringSliceContains(prometheus.Secrets, "theia_metrics_token") {
		t.Fatalf("prometheus secrets = %#v, want theia_metrics_token", prometheus.Secrets)
	}
	if !reflect.DeepEqual(prometheus.Entrypoint, []string{"/bin/sh", "-c"}) {
		t.Fatalf("prometheus entrypoint = %#v, want shell templating entrypoint", prometheus.Entrypoint)
	}
	if len(prometheus.Command) != 1 {
		t.Fatalf("prometheus command = %#v, want single shell command", prometheus.Command)
	}
	for _, fragment := range []string{
		`sed "s/backend:8080/backend:${BACKEND_PORT:-8080}/g"`,
		"--config.file=/tmp/prometheus.yml",
		"exec /bin/prometheus",
	} {
		if !strings.Contains(prometheus.Command[0], fragment) {
			t.Fatalf("prometheus command = %q, want fragment %q", prometheus.Command[0], fragment)
		}
	}
	secret, ok := compose.Secrets["theia_metrics_token"]
	if !ok {
		t.Fatal("docker-compose.prod.yml missing theia_metrics_token secret")
	}
	if secret.Environment != "THEIA_METRICS_TOKEN" {
		t.Fatalf("theia_metrics_token secret environment = %q, want THEIA_METRICS_TOKEN", secret.Environment)
	}

	snmpExporter, ok := compose.Services["snmp-exporter"]
	if !ok {
		t.Fatal("docker-compose.prod.yml missing snmp-exporter service")
	}
	if snmpExporter.NetworkMode != "" {
		t.Fatalf("snmp-exporter network_mode = %q, want Compose network so Prometheus can scrape by service DNS", snmpExporter.NetworkMode)
	}
	if !stringSliceContains(snmpExporter.Networks, "theia-net") {
		t.Fatalf("snmp-exporter networks = %#v, want theia-net", snmpExporter.Networks)
	}
}

func TestRuntimeHTTPHandlerServesPprofWithMetricsToken(t *testing.T) {
	routerHit := false
	router := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		routerHit = true
		http.NotFound(w, r)
	})
	metrics := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("metrics-ok"))
	})
	handler := runtimeHTTPHandler(router, metrics, "0123456789abcdef0123456789abcdef")

	req := httptest.NewRequest(http.MethodGet, "/debug/pprof/goroutine?debug=1", nil)
	req.Header.Set("Authorization", "Bearer 0123456789abcdef0123456789abcdef")
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("pprof status = %d, want %d; body: %s", rec.Code, http.StatusOK, rec.Body.String())
	}
	if routerHit {
		t.Fatal("pprof request reached main API router")
	}
	if !strings.Contains(rec.Body.String(), "goroutine profile") {
		t.Fatalf("pprof body = %q, want goroutine profile", rec.Body.String())
	}
}

func TestRuntimeHTTPHandlerRejectsPprofWithoutMetricsToken(t *testing.T) {
	router := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatal("unauthorized pprof request reached main API router")
	})
	metrics := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatal("unauthorized pprof request reached metrics handler")
	})
	handler := runtimeHTTPHandler(router, metrics, "0123456789abcdef0123456789abcdef")

	req := httptest.NewRequest(http.MethodGet, "/debug/pprof/", nil)
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("pprof status = %d, want %d", rec.Code, http.StatusUnauthorized)
	}
	if got := rec.Header().Get("WWW-Authenticate"); got != `Bearer realm="theia-metrics"` {
		t.Fatalf("WWW-Authenticate = %q, want metrics bearer challenge", got)
	}
}

func TestRuntimeHTTPHandlerStillServesMetricsWithMetricsToken(t *testing.T) {
	router := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatal("metrics request reached main API router")
	})
	metrics := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("metrics-ok"))
	})
	handler := runtimeHTTPHandler(router, metrics, "0123456789abcdef0123456789abcdef")

	req := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	req.Header.Set("Authorization", "Bearer 0123456789abcdef0123456789abcdef")
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("metrics status = %d, want %d", rec.Code, http.StatusOK)
	}
	if rec.Body.String() != "metrics-ok" {
		t.Fatalf("metrics body = %q, want metrics-ok", rec.Body.String())
	}
}

func TestPrometheusAlertRulesCoverRuntimePerformanceSignals(t *testing.T) {
	repoRoot := filepath.Clean(filepath.Join("..", ".."))
	rules := readPrometheusRules(t, filepath.Join(repoRoot, "docker/prometheus/alert_rules.yml"))
	tests := []struct {
		alert                string
		wantSeverity         string
		wantFragments        []string
		wantSummaryFragments []string
	}{
		{
			alert:        "BulkOperationRejections",
			wantSeverity: "warning",
			wantFragments: []string{
				"theia_bulk_operation_rejections_total",
				"increase(",
			},
		},
		{
			alert:        "BulkOperationSaturated",
			wantSeverity: "warning",
			wantFragments: []string{
				"theia_bulk_operation_in_flight",
				"theia_bulk_operation_concurrency_limit",
				`scope="global"`,
			},
		},
		{
			alert:        "WebSocketBackpressure",
			wantSeverity: "warning",
			wantFragments: []string{
				"theia_ws_backpressure_total",
				"increase(",
			},
		},
		{
			alert:        "WebSocketResyncRequired",
			wantSeverity: "warning",
			wantFragments: []string{
				"theia_ws_client_resync_required_total",
				"increase(",
			},
		},
		{
			alert:        "PollingEssentialOverloaded",
			wantSeverity: "warning",
			wantFragments: []string{
				"theia_polling_essential_overloaded",
				"== 1",
			},
		},
		{
			alert:        "PollingDeadlineMisses",
			wantSeverity: "warning",
			wantFragments: []string{
				"theia_polling_deadline_miss_total",
				"increase(",
			},
		},
		{
			alert:        "PollingFailuresHigh",
			wantSeverity: "warning",
			wantFragments: []string{
				"theia_poll_results_total",
				`outcome="failure"`,
			},
		},
		{
			alert:        "SchedulerQueueLagHigh",
			wantSeverity: "warning",
			wantFragments: []string{
				"theia_scheduler_queue_lag_seconds",
				"max by",
			},
		},
		{
			alert:        "SchedulerBackpressure",
			wantSeverity: "warning",
			wantFragments: []string{
				"theia_scheduler_backpressure_total",
				"increase(",
			},
		},
		{
			alert:        "SchedulerTaskDurationHigh",
			wantSeverity: "warning",
			wantFragments: []string{
				"theia_scheduler_task_duration_seconds_bucket",
				"histogram_quantile",
			},
		},
		{
			alert:        "SNMPBulkWalkErrors",
			wantSeverity: "warning",
			wantFragments: []string{
				"theia_snmp_collector_operations_total",
				`operation=~".*_walk"`,
				"collector, operation, result",
			},
			wantSummaryFragments: []string{
				"{{ $labels.operation }}",
			},
		},
		{
			alert:        "SNMPBulkWalkSlow",
			wantSeverity: "warning",
			wantFragments: []string{
				"theia_snmp_collector_operation_seconds_bucket",
				`operation=~".*_walk"`,
				"histogram_quantile",
				"collector, operation, le",
			},
			wantSummaryFragments: []string{
				"{{ $labels.operation }}",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.alert, func(t *testing.T) {
			rule := requirePrometheusAlertRule(t, rules, tt.alert)
			if rule.Expr == "" {
				t.Fatalf("%s expression is empty", tt.alert)
			}
			for _, fragment := range tt.wantFragments {
				if !strings.Contains(rule.Expr, fragment) {
					t.Fatalf("%s expression = %q, want fragment %q", tt.alert, rule.Expr, fragment)
				}
			}
			if got := rule.Labels["severity"]; got != tt.wantSeverity {
				t.Fatalf("%s severity = %q, want %q", tt.alert, got, tt.wantSeverity)
			}
			if rule.For == "" {
				t.Fatalf("%s must define a for duration", tt.alert)
			}
			if rule.Annotations["summary"] == "" {
				t.Fatalf("%s must define a summary annotation", tt.alert)
			}
			for _, fragment := range tt.wantSummaryFragments {
				if !strings.Contains(rule.Annotations["summary"], fragment) {
					t.Fatalf("%s summary = %q, want fragment %q", tt.alert, rule.Annotations["summary"], fragment)
				}
			}
		})
	}
}

func markdownBlockBetween(content, start, end string) string {
	startIndex := strings.Index(content, start)
	if startIndex < 0 {
		return ""
	}
	block := content[startIndex:]
	endIndex := strings.Index(block, end)
	if endIndex < 0 {
		return block
	}
	return block[:endIndex]
}

func gitPathIsTracked(repoRoot, path string) (bool, error) {
	cmd := exec.Command("git", "ls-files", "--error-unmatch", path)
	cmd.Dir = repoRoot
	err := cmd.Run()
	if err == nil {
		return true, nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return false, nil
	}
	return false, err
}

func gitignoreHasPattern(content, pattern string) bool {
	for _, line := range strings.Split(content, "\n") {
		line = strings.TrimSpace(line)
		if line == pattern {
			return true
		}
	}
	return false
}

func countActiveLines(content, want string) int {
	count := 0
	for _, line := range strings.Split(content, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "#") {
			continue
		}
		if line == want {
			count++
		}
	}
	return count
}

func surfaceContainsDeploymentEnv(content, deploymentEnv string) bool {
	for _, line := range strings.Split(content, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "#") {
			continue
		}
		if line == "THEIA_DEPLOYMENT_ENV="+deploymentEnv || line == "- THEIA_DEPLOYMENT_ENV="+deploymentEnv {
			return true
		}
	}
	return false
}

func envExampleAssignment(content, key string) (string, bool) {
	prefix := key + "="
	for _, line := range strings.Split(content, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, prefix) {
			return strings.TrimSpace(strings.TrimPrefix(line, prefix)), true
		}
	}
	return "", false
}

type prometheusConfigFile struct {
	RuleFiles     []string                 `yaml:"rule_files"`
	ScrapeConfigs []prometheusScrapeConfig `yaml:"scrape_configs"`
}

type prometheusScrapeConfig struct {
	JobName        string                    `yaml:"job_name"`
	MetricsPath    string                    `yaml:"metrics_path"`
	StaticConfigs  []prometheusStaticConfig  `yaml:"static_configs"`
	Authorization  prometheusAuthorization   `yaml:"authorization"`
	RelabelConfigs []prometheusRelabelConfig `yaml:"relabel_configs"`
}

type prometheusStaticConfig struct {
	Targets []string `yaml:"targets"`
}

type prometheusAuthorization struct {
	Type            string `yaml:"type"`
	Credentials     string `yaml:"credentials"`
	CredentialsFile string `yaml:"credentials_file"`
}

type prometheusRelabelConfig struct {
	TargetLabel string `yaml:"target_label"`
	Replacement string `yaml:"replacement"`
}

type prometheusRuleFile struct {
	Groups []prometheusRuleGroup `yaml:"groups"`
}

type prometheusRuleGroup struct {
	Name  string                `yaml:"name"`
	Rules []prometheusAlertRule `yaml:"rules"`
}

type prometheusAlertRule struct {
	Alert       string            `yaml:"alert"`
	Expr        string            `yaml:"expr"`
	For         string            `yaml:"for"`
	Labels      map[string]string `yaml:"labels"`
	Annotations map[string]string `yaml:"annotations"`
}

type composeConfigFile struct {
	Services map[string]composeService `yaml:"services"`
	Secrets  map[string]composeSecret  `yaml:"secrets"`
}

type githubWorkflowFile struct {
	Jobs map[string]githubWorkflowJob `yaml:"jobs"`
}

type githubWorkflowJob struct {
	If          string               `yaml:"if"`
	Needs       githubWorkflowNeeds  `yaml:"needs"`
	Permissions map[string]string    `yaml:"permissions"`
	Steps       []githubWorkflowStep `yaml:"steps"`
}

type githubWorkflowNeeds []string

func (n *githubWorkflowNeeds) UnmarshalYAML(value *yaml.Node) error {
	switch value.Kind {
	case yaml.ScalarNode:
		if value.Value != "" {
			*n = []string{value.Value}
		}
	case yaml.SequenceNode:
		values := make([]string, 0, len(value.Content))
		for _, item := range value.Content {
			values = append(values, item.Value)
		}
		*n = values
	}
	return nil
}

type githubWorkflowStep struct {
	Name string            `yaml:"name"`
	Uses string            `yaml:"uses"`
	Run  string            `yaml:"run"`
	Env  map[string]string `yaml:"env"`
}

type composeService struct {
	Profiles    []string            `yaml:"profiles"`
	NetworkMode string              `yaml:"network_mode"`
	Networks    []string            `yaml:"networks"`
	Ports       []string            `yaml:"ports"`
	Volumes     []string            `yaml:"volumes"`
	Secrets     []string            `yaml:"secrets"`
	Entrypoint  []string            `yaml:"entrypoint"`
	Command     []string            `yaml:"command"`
	DependsOn   composeDependsOn    `yaml:"depends_on"`
	Healthcheck composeHealthcheck  `yaml:"healthcheck"`
}

type composeDependsOn []string

func (d *composeDependsOn) UnmarshalYAML(value *yaml.Node) error {
	switch value.Kind {
	case yaml.SequenceNode:
		deps := make([]string, 0, len(value.Content))
		for _, item := range value.Content {
			deps = append(deps, item.Value)
		}
		*d = deps
	case yaml.MappingNode:
		deps := make([]string, 0, len(value.Content)/2)
		for i := 0; i+1 < len(value.Content); i += 2 {
			deps = append(deps, value.Content[i].Value)
		}
		*d = deps
	}
	return nil
}

type composeHealthcheck struct {
	Test []string `yaml:"test"`
}

type composeSecret struct {
	Environment string `yaml:"environment"`
}

func readPrometheusConfig(t *testing.T, path string) prometheusConfigFile {
	t.Helper()
	var cfg prometheusConfigFile
	readYAMLFile(t, path, &cfg)
	return cfg
}

func readPrometheusRules(t *testing.T, path string) prometheusRuleFile {
	t.Helper()
	var rules prometheusRuleFile
	readYAMLFile(t, path, &rules)
	return rules
}

func readComposeConfig(t *testing.T, path string) composeConfigFile {
	t.Helper()
	var compose composeConfigFile
	readYAMLFile(t, path, &compose)
	return compose
}

func readGitHubWorkflow(t *testing.T, path string) githubWorkflowFile {
	t.Helper()
	var workflow githubWorkflowFile
	readYAMLFile(t, path, &workflow)
	return workflow
}

func readYAMLFile(t *testing.T, path string, target any) {
	t.Helper()
	contentBytes, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile(%s): %v", path, err)
	}
	if err := yaml.Unmarshal(contentBytes, target); err != nil {
		t.Fatalf("yaml.Unmarshal(%s): %v", path, err)
	}
}

func requirePrometheusScrapeJob(t *testing.T, cfg prometheusConfigFile, jobName string) prometheusScrapeConfig {
	t.Helper()
	for _, job := range cfg.ScrapeConfigs {
		if job.JobName == jobName {
			return job
		}
	}
	t.Fatalf("missing Prometheus scrape job %q", jobName)
	return prometheusScrapeConfig{}
}

func prometheusScrapeJobHasTarget(job prometheusScrapeConfig, target string) bool {
	for _, staticConfig := range job.StaticConfigs {
		if stringSliceContains(staticConfig.Targets, target) {
			return true
		}
	}
	return false
}

func requirePrometheusAlertRule(t *testing.T, rules prometheusRuleFile, alert string) prometheusAlertRule {
	t.Helper()
	for _, group := range rules.Groups {
		for _, rule := range group.Rules {
			if rule.Alert == alert {
				return rule
			}
		}
	}
	t.Fatalf("missing Prometheus alert %q", alert)
	return prometheusAlertRule{}
}

func requireWorkflowJob(t *testing.T, workflow githubWorkflowFile, name string) githubWorkflowJob {
	t.Helper()
	job, ok := workflow.Jobs[name]
	if !ok {
		t.Fatalf("missing workflow job %q", name)
	}
	return job
}

func stringSliceContains(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func TestRuntimeBootstrapRunWrapsLoadConfigError(t *testing.T) {
	bootstrap := &runtimeBootstrap{}
	original := loadRuntimeConfig
	loadRuntimeConfig = func(path string) (*runtimeConfig, error) {
		return nil, errors.New("boom")
	}
	t.Cleanup(func() { loadRuntimeConfig = original })

	err := bootstrap.Run("/tmp/theia.yaml")
	if err == nil {
		t.Fatal("Run() error = nil, want wrapped load config error")
	}
	if got, want := err.Error(), "load config: boom"; got != want {
		t.Fatalf("Run() error = %q, want %q", got, want)
	}
}

func TestConfigureInstanceBackupArchiveLimitsUsesRuntimeConfig(t *testing.T) {
	cfg := &runtimeConfig{}
	cfg.RestoreArchiveLimits.MaxCompressedBytes = 101
	cfg.RestoreArchiveLimits.MaxTotalBytes = 202
	cfg.RestoreArchiveLimits.MaxEntryBytes = 303
	cfg.RestoreArchiveLimits.MaxFileEntries = 4
	cfg.InstanceBackupArchiveLimits.MaxTotalBytes = 505
	cfg.InstanceBackupArchiveLimits.MaxEntryBytes = 606
	cfg.InstanceBackupArchiveLimits.MaxFileEntries = 7
	cfg.InstanceBackupArchiveLimits.MaxDurationSeconds = 8

	svc := service.NewInstanceBackupService(nil, nil, nil, "", "", "", "", "", nil)
	configureInstanceBackupArchiveLimits(svc, cfg)

	restoreLimits := svc.RestoreArchiveLimits()
	if restoreLimits.MaxCompressedBytes != 101 ||
		restoreLimits.MaxTotalBytes != 202 ||
		restoreLimits.MaxEntryBytes != 303 ||
		restoreLimits.MaxFileEntries != 4 {
		t.Fatalf("restore limits = %#v, want runtime config values", restoreLimits)
	}
	backupLimits := svc.BackupArchiveLimits()
	if backupLimits.MaxTotalBytes != 505 ||
		backupLimits.MaxEntryBytes != 606 ||
		backupLimits.MaxFileEntries != 7 ||
		backupLimits.MaxDuration != 8*time.Second {
		t.Fatalf("backup limits = %#v, want runtime config values", backupLimits)
	}
}

func TestConfigureBackupServiceBulkOperationLimitsUsesRuntimeConfig(t *testing.T) {
	cfg := &runtimeConfig{}
	cfg.BulkDownloadLimits.MaxDevices = 13
	cfg.BulkDownloadLimits.MaxFiles = 14
	cfg.BulkDownloadLimits.MaxBytes = 15
	cfg.BulkDownloadLimits.MaxConcurrentPerActor = 16
	cfg.BulkDownloadLimits.MaxConcurrentGlobal = 17

	svc := service.NewBackupService(nil, nil, nil, nil, nil, nil, nil, nil, "", nil)
	configureBackupServiceBulkOperationLimits(svc, cfg)

	limits := svc.BulkOperationLimits()
	if limits.BulkDownloadMaxDevices != 13 ||
		limits.BulkDownloadMaxFiles != 14 ||
		limits.BulkDownloadMaxBytes != 15 ||
		limits.BulkDownloadMaxConcurrentPerActor != 16 ||
		limits.BulkDownloadMaxConcurrentGlobal != 17 {
		t.Fatalf("bulk operation limits = %#v, want runtime config values", limits)
	}
}

func TestRuntimeBootstrapRunRejectsUnsafeProductionSecretsBeforeOpeningDatabase(t *testing.T) {
	bootstrap := &runtimeBootstrap{}
	runtimeDir := t.TempDir()

	originalLoadRuntimeConfig := loadRuntimeConfig
	loadRuntimeConfig = func(path string) (*runtimeConfig, error) {
		return &runtimeConfig{
			DeploymentEnv: "production",
			DBDSN:         "postgres://theia:strong-password@postgres:5432/theia?sslmode=disable",
			DataDir:       runtimeDir,
			ListenAddr:    ":0",
			LogLevel:      "info",
		}, nil
	}
	t.Cleanup(func() { loadRuntimeConfig = originalLoadRuntimeConfig })

	openCalled := false
	originalOpenPrimaryDB := openPrimaryRuntimeDB
	openPrimaryRuntimeDB = func(dsn string) (*sql.DB, error) {
		openCalled = true
		return nil, errors.New("open should not be called")
	}
	t.Cleanup(func() { openPrimaryRuntimeDB = originalOpenPrimaryDB })

	t.Setenv("THEIA_ENCRYPTION_KEY", "change-me")
	t.Setenv("POSTGRES_PASSWORD", "strong-password")

	err := bootstrap.Run("/tmp/theia.yaml")
	if err == nil {
		t.Fatal("Run() error = nil, want unsafe secret rejection")
	}
	if got := err.Error(); !strings.Contains(got, "THEIA_ENCRYPTION_KEY") || !strings.Contains(got, "example") {
		t.Fatalf("Run() error = %q, want encryption key example rejection", got)
	}
	if openCalled {
		t.Fatal("openPrimaryRuntimeDB was called before unsafe secret rejection")
	}
}

func TestDevComposeConfigDefinesNativeMonitoringAndLegacyMetricsProfile(t *testing.T) {
	repoRoot := filepath.Clean(filepath.Join("..", ".."))
	compose := readComposeConfig(t, filepath.Join(repoRoot, "docker-compose.yml"))

	for _, tc := range []struct {
		name      string
		wantVol   string
		wantFlag  string
		wantCheck string
	}{
		{
			name:      "victoriametrics",
			wantVol:   "theia-victoriametrics-data:/victoria-metrics-data",
			wantFlag:  "-retentionPeriod=${VICTORIAMETRICS_RETENTION:-90d}",
			wantCheck: "-healthcheck",
		},
		{
			name:      "victorialogs",
			wantVol:   "theia-victorialogs-data:/victoria-logs-data",
			wantFlag:  "-retentionPeriod=${VICTORIALOGS_RETENTION:-90d}",
			wantCheck: "-healthcheck",
		},
	} {
		svc, ok := compose.Services[tc.name]
		if !ok {
			t.Fatalf("docker-compose.yml missing %s service", tc.name)
		}
		if !reflect.DeepEqual(svc.Profiles, []string{"dev"}) {
			t.Fatalf("%s profiles = %#v, want [dev]", tc.name, svc.Profiles)
		}
		if !stringSliceContains(svc.Volumes, tc.wantVol) {
			t.Fatalf("%s volumes = %#v, want %q", tc.name, svc.Volumes, tc.wantVol)
		}
		if !stringSliceContains(svc.Command, tc.wantFlag) {
			t.Fatalf("%s command = %#v, want %q", tc.name, svc.Command, tc.wantFlag)
		}
		if !stringSliceContains(svc.Healthcheck.Test, tc.wantCheck) {
			t.Fatalf("%s healthcheck.test = %#v, want %q", tc.name, svc.Healthcheck.Test, tc.wantCheck)
		}
	}

	for _, legacy := range []string{"prometheus", "snmp-exporter"} {
		svc, ok := compose.Services[legacy]
		if !ok {
			t.Fatalf("docker-compose.yml missing legacy %s service", legacy)
		}
		if !reflect.DeepEqual(svc.Profiles, []string{"metrics"}) {
			t.Fatalf("%s profiles = %#v, want [metrics]", legacy, svc.Profiles)
		}
	}

	backend, ok := compose.Services["backend"]
	if !ok {
		t.Fatal("docker-compose.yml missing backend service")
	}
	if !stringSliceContains(backend.DependsOn, "postgres") {
		t.Fatalf("backend depends_on = %#v, want postgres", backend.DependsOn)
	}
	for _, forbidden := range []string{"victoriametrics", "victorialogs"} {
		if stringSliceContains(backend.DependsOn, forbidden) {
			t.Fatalf("backend depends_on must not include %s: %#v", forbidden, backend.DependsOn)
		}
	}
}

func TestProdComposeConfigStartsNativeMonitoringInDefaultProfile(t *testing.T) {
	repoRoot := filepath.Clean(filepath.Join("..", ".."))
	compose := readComposeConfig(t, filepath.Join(repoRoot, "docker-compose.prod.yml"))

	for _, tc := range []struct {
		name     string
		wantPort string
		wantVol  string
		wantFlag string
	}{
		{
			name:     "victoriametrics",
			wantPort: "${VICTORIAMETRICS_BIND_ADDR:-127.0.0.1}:${VICTORIAMETRICS_PORT:-8428}:8428",
			wantVol:  "theia-prod-victoriametrics-data:/victoria-metrics-data",
			wantFlag: "-retentionPeriod=${VICTORIAMETRICS_RETENTION:-90d}",
		},
		{
			name:     "victorialogs",
			wantPort: "${VICTORIALOGS_BIND_ADDR:-127.0.0.1}:${VICTORIALOGS_PORT:-9428}:9428",
			wantVol:  "theia-prod-victorialogs-data:/victoria-logs-data",
			wantFlag: "-retentionPeriod=${VICTORIALOGS_RETENTION:-90d}",
		},
	} {
		svc, ok := compose.Services[tc.name]
		if !ok {
			t.Fatalf("docker-compose.prod.yml missing %s service", tc.name)
		}
		if len(svc.Profiles) != 0 {
			t.Fatalf("%s profiles = %#v, want default profile (empty)", tc.name, svc.Profiles)
		}
		if !stringSliceContains(svc.Ports, tc.wantPort) {
			t.Fatalf("%s ports = %#v, want loopback-bound %q", tc.name, svc.Ports, tc.wantPort)
		}
		if !stringSliceContains(svc.Volumes, tc.wantVol) {
			t.Fatalf("%s volumes = %#v, want %q", tc.name, svc.Volumes, tc.wantVol)
		}
		if !stringSliceContains(svc.Command, tc.wantFlag) {
			t.Fatalf("%s command = %#v, want %q", tc.name, svc.Command, tc.wantFlag)
		}
		if !stringSliceContains(svc.Healthcheck.Test, "-healthcheck") {
			t.Fatalf("%s healthcheck.test = %#v, want -healthcheck", tc.name, svc.Healthcheck.Test)
		}
		if !stringSliceContains(svc.Networks, "theia-net") {
			t.Fatalf("%s networks = %#v, want theia-net", tc.name, svc.Networks)
		}
	}

	for _, legacy := range []string{"prometheus", "snmp-exporter"} {
		svc, ok := compose.Services[legacy]
		if !ok {
			t.Fatalf("docker-compose.prod.yml missing legacy %s service", legacy)
		}
		if !reflect.DeepEqual(svc.Profiles, []string{"metrics"}) {
			t.Fatalf("%s profiles = %#v, want [metrics]", legacy, svc.Profiles)
		}
	}

	backend, ok := compose.Services["backend"]
	if !ok {
		t.Fatal("docker-compose.prod.yml missing backend service")
	}
	for _, forbidden := range []string{"victoriametrics", "victorialogs"} {
		if stringSliceContains(backend.DependsOn, forbidden) {
			t.Fatalf("prod backend depends_on must not include %s: %#v", forbidden, backend.DependsOn)
		}
	}
}

func TestRuntimeBootstrapStopRuntimeStopsChildrenInReverseOrder(t *testing.T) {
	bootstrap := &runtimeBootstrap{}
	var order []string
	children := runtimeChildren{
		{name: "pipeline", stopper: stubRuntimeStopper{name: "pipeline", stops: &order}},
		{name: "instance-backups", stopper: stubRuntimeStopper{name: "instance-backups", stops: &order}},
		{name: "device-backups", stopper: stubRuntimeStopper{name: "device-backups", stops: &order}},
	}

	bootstrap.stopRuntime(children)

	if got, want := fmt.Sprint(order), "[device-backups instance-backups pipeline]"; got != want {
		t.Fatalf("stop order = %s, want %s", got, want)
	}
}

func TestRuntimeBootstrapStopRuntimeOrdersMonitoringChildrenInReverse(t *testing.T) {
	sourceBytes, err := os.ReadFile("runtime_bootstrap.go")
	if err != nil {
		t.Fatalf("ReadFile(runtime_bootstrap.go): %v", err)
	}
	source := string(sourceBytes)
	idxRW := strings.Index(source, `name: "metrics-remote-write"`)
	idxPipeline := strings.Index(source, `name: "pipeline"`)
	idxSelfMetrics := strings.Index(source, `name: "self-metrics-pusher"`)
	if idxRW < 0 || idxPipeline < 0 || idxSelfMetrics < 0 {
		t.Fatalf("missing monitoring child registrations in runtime_bootstrap.go: rw=%d pipeline=%d self=%d", idxRW, idxPipeline, idxSelfMetrics)
	}
	if !(idxRW < idxPipeline && idxPipeline < idxSelfMetrics) {
		t.Fatalf("runtimeChildren registration order invalid: rw=%d pipeline=%d self=%d (want rw < pipeline < self so reverse shutdown stops self -> pipeline -> rw)", idxRW, idxPipeline, idxSelfMetrics)
	}

	bootstrap := &runtimeBootstrap{}
	var order []string
	children := runtimeChildren{
		{name: "device-service", stopper: stubRuntimeStopper{name: "device-service", stops: &order}},
		{name: "metrics-remote-write", stopper: stubRuntimeStopper{name: "metrics-remote-write", stops: &order}},
		{name: "pipeline", stopper: stubRuntimeStopper{name: "pipeline", stops: &order}},
		{name: "self-metrics-pusher", stopper: stubRuntimeStopper{name: "self-metrics-pusher", stops: &order}},
		{name: "instance-backup-scheduler", stopper: stubRuntimeStopper{name: "instance-backup-scheduler", stops: &order}},
		{name: "device-backup-scheduler", stopper: stubRuntimeStopper{name: "device-backup-scheduler", stops: &order}},
	}

	bootstrap.stopRuntime(children)

	want := "[device-backup-scheduler instance-backup-scheduler self-metrics-pusher pipeline metrics-remote-write device-service]"
	if got := fmt.Sprint(order); got != want {
		t.Fatalf("stop order = %s, want %s", got, want)
	}
}

func TestComposeConfigsExposeNonRootSyslogPorts(t *testing.T) {
	repoRoot := filepath.Clean(filepath.Join("..", ".."))

	tests := []struct {
		file          string
		wantPorts     []string
		wantProfiles  []string
		wantLoopback  bool
		checkProdNet  bool
		checkDevDepPG bool
	}{
		{
			file:          "docker-compose.yml",
			wantPorts:     []string{"${BACKEND_PORT:-8080}:8080", "${SYSLOG_UDP_PORT:-5514}:5514/udp", "${SYSLOG_TCP_PORT:-5514}:5514/tcp"},
			wantProfiles:  []string{"dev", "test"},
			checkDevDepPG: true,
		},
		{
			file:         "docker-compose.prod.yml",
			wantPorts:    []string{"${SYSLOG_BIND_ADDR:-127.0.0.1}:${SYSLOG_UDP_PORT:-5514}:5514/udp", "${SYSLOG_BIND_ADDR:-127.0.0.1}:${SYSLOG_TCP_PORT:-5514}:5514/tcp"},
			wantLoopback: true,
			checkProdNet: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.file, func(t *testing.T) {
			compose := readComposeConfig(t, filepath.Join(repoRoot, tt.file))
			backend, ok := compose.Services["backend"]
			if !ok {
				t.Fatalf("%s missing backend service", tt.file)
			}
			for _, wantPort := range tt.wantPorts {
				if !stringSliceContains(backend.Ports, wantPort) {
					t.Fatalf("%s backend.ports = %#v, want %q", tt.file, backend.Ports, wantPort)
				}
			}
			for _, port := range backend.Ports {
				if strings.HasSuffix(port, ":514/udp") || strings.HasSuffix(port, ":514/tcp") {
					t.Fatalf("%s backend must not bind privileged syslog port %q", tt.file, port)
				}
				if tt.wantLoopback && (strings.HasSuffix(port, ":5514/udp") || strings.HasSuffix(port, ":5514/tcp")) {
					if !strings.HasPrefix(port, "${SYSLOG_BIND_ADDR:-127.0.0.1}:") {
						t.Fatalf("%s syslog port %q must default to loopback binding", tt.file, port)
					}
				}
			}
			if tt.wantProfiles != nil && !reflect.DeepEqual(backend.Profiles, tt.wantProfiles) {
				t.Fatalf("%s backend.profiles = %#v, want %#v", tt.file, backend.Profiles, tt.wantProfiles)
			}
			if tt.checkProdNet && !stringSliceContains(backend.Networks, "theia-net") {
				t.Fatalf("%s backend.networks = %#v, want theia-net", tt.file, backend.Networks)
			}
			if tt.checkDevDepPG && !stringSliceContains(backend.DependsOn, "postgres") {
				t.Fatalf("%s backend.depends_on = %#v, want postgres", tt.file, backend.DependsOn)
			}
			for _, forbidden := range []string{"victoriametrics", "victorialogs"} {
				if stringSliceContains(backend.DependsOn, forbidden) {
					t.Fatalf("%s backend.depends_on must not include %s", tt.file, forbidden)
				}
			}
			for _, legacy := range []string{"prometheus", "snmp-exporter"} {
				svc, exists := compose.Services[legacy]
				if !exists {
					t.Fatalf("%s missing legacy %s service", tt.file, legacy)
				}
				if !reflect.DeepEqual(svc.Profiles, []string{"metrics"}) {
					t.Fatalf("%s %s profiles = %#v, want [metrics]", tt.file, legacy, svc.Profiles)
				}
			}
		})
	}
}

func TestRuntimeBootstrapStopRuntimeOrdersLogsChildrenInReverse(t *testing.T) {
	sourceBytes, err := os.ReadFile("runtime_bootstrap.go")
	if err != nil {
		t.Fatalf("ReadFile(runtime_bootstrap.go): %v", err)
	}
	block := markdownBlockBetween(string(sourceBytes), "children := runtimeChildren{", "var server *http.Server")
	if block == "" {
		t.Fatal("failed to locate runtimeChildren registration block in runtime_bootstrap.go")
	}

	idxLogsWriter := strings.Index(block, `name: "logs-writer"`)
	idxAppLogSink := strings.Index(block, `name: "app-log-sink"`)
	idxSyslog := strings.Index(block, `name: "syslog-receiver"`)
	idxPipeline := strings.Index(block, `name: "pipeline"`)
	idxDeviceBackup := strings.Index(block, `name: "device-backup-scheduler"`)
	idxQueryProxy := strings.Index(block, `name: "monitoring-query-proxy"`)
	idxAlertPruner := strings.Index(block, `name: "alert-history-pruner"`)
	idxAlertDispatcher := strings.Index(block, `name: "alert-dispatcher"`)
	idxAlertEvaluator := strings.Index(block, `name: "alert-evaluator"`)
	idxLiveTail := strings.Index(block, `name: "logs-live-tail"`)
	if idxLogsWriter < 0 || idxAppLogSink < 0 || idxSyslog < 0 || idxPipeline < 0 || idxDeviceBackup < 0 ||
		idxQueryProxy < 0 || idxAlertPruner < 0 || idxAlertDispatcher < 0 || idxAlertEvaluator < 0 || idxLiveTail < 0 {
		t.Fatalf("missing monitoring child registrations: logs-writer=%d app-log-sink=%d syslog-receiver=%d pipeline=%d device-backup-scheduler=%d monitoring-query-proxy=%d alert-history-pruner=%d alert-dispatcher=%d alert-evaluator=%d logs-live-tail=%d",
			idxLogsWriter, idxAppLogSink, idxSyslog, idxPipeline, idxDeviceBackup, idxQueryProxy, idxAlertPruner, idxAlertDispatcher, idxAlertEvaluator, idxLiveTail)
	}
	// Registration order must be logs-writer < app-log-sink < syslog-receiver < pipeline < ... < device-backup-scheduler < monitoring-query-proxy < alert-history-pruner < alert-dispatcher < alert-evaluator < logs-live-tail
	// so reverse shutdown closes live tail first, stops alert-evaluator -> alert-dispatcher -> alert-history-pruner -> monitoring-query-proxy, stops producers, and drains logs-writer last.
	if !(idxLogsWriter < idxAppLogSink && idxAppLogSink < idxSyslog && idxSyslog < idxPipeline &&
		idxPipeline < idxDeviceBackup && idxDeviceBackup < idxQueryProxy &&
		idxQueryProxy < idxAlertPruner && idxAlertPruner < idxAlertDispatcher &&
		idxAlertDispatcher < idxAlertEvaluator && idxAlertEvaluator < idxLiveTail) {
		t.Fatalf("invalid registration order: logs-writer=%d app-log-sink=%d syslog-receiver=%d pipeline=%d device-backup-scheduler=%d monitoring-query-proxy=%d alert-history-pruner=%d alert-dispatcher=%d alert-evaluator=%d logs-live-tail=%d",
			idxLogsWriter, idxAppLogSink, idxSyslog, idxPipeline, idxDeviceBackup, idxQueryProxy, idxAlertPruner, idxAlertDispatcher, idxAlertEvaluator, idxLiveTail)
	}

	bootstrap := &runtimeBootstrap{}
	var order []string
	children := runtimeChildren{
		{name: "device-service", stopper: stubRuntimeStopper{name: "device-service", stops: &order}},
		{name: "metrics-remote-write", stopper: stubRuntimeStopper{name: "metrics-remote-write", stops: &order}},
		{name: "logs-writer", stopper: stubRuntimeStopper{name: "logs-writer", stops: &order}},
		{name: "app-log-sink", stopper: stubRuntimeStopper{name: "app-log-sink", stops: &order}},
		{name: "syslog-receiver", stopper: stubRuntimeStopper{name: "syslog-receiver", stops: &order}},
		{name: "pipeline", stopper: stubRuntimeStopper{name: "pipeline", stops: &order}},
		{name: "self-metrics-pusher", stopper: stubRuntimeStopper{name: "self-metrics-pusher", stops: &order}},
		{name: "instance-backup-scheduler", stopper: stubRuntimeStopper{name: "instance-backup-scheduler", stops: &order}},
		{name: "device-backup-scheduler", stopper: stubRuntimeStopper{name: "device-backup-scheduler", stops: &order}},
		{name: "logs-live-tail", stopper: stubRuntimeStopper{name: "logs-live-tail", stops: &order}},
	}

	bootstrap.stopRuntime(children)

	want := "[logs-live-tail device-backup-scheduler instance-backup-scheduler self-metrics-pusher pipeline syslog-receiver app-log-sink logs-writer metrics-remote-write device-service]"
	if got := fmt.Sprint(order); got != want {
		t.Fatalf("stop order = %s, want %s", got, want)
	}
}

func TestRuntimeBootstrapStopRuntimeContinuesAfterChildStopTimeout(t *testing.T) {
	originalTimeout := runtimeChildStopTimeout
	runtimeChildStopTimeout = 20 * time.Millisecond
	t.Cleanup(func() { runtimeChildStopTimeout = originalTimeout })

	bootstrap := &runtimeBootstrap{}
	var (
		mu      sync.Mutex
		order   []string
		started = make(chan struct{})
		release = make(chan struct{})
	)
	children := runtimeChildren{
		{name: "pipeline", stopper: stubRuntimeStopper{name: "pipeline", stops: &order, mu: &mu}},
		{name: "stuck-instance-backups", stopper: blockingRuntimeStopper{started: started, release: release}},
		{name: "device-backups", stopper: stubRuntimeStopper{name: "device-backups", stops: &order, mu: &mu}},
	}

	returned := make(chan struct{})
	go func() {
		bootstrap.stopRuntime(children)
		close(returned)
	}()

	select {
	case <-started:
	case <-time.After(250 * time.Millisecond):
		close(release)
		t.Fatal("blocking child Stop() was not called")
	}

	select {
	case <-returned:
	case <-time.After(250 * time.Millisecond):
		close(release)
		t.Fatal("stopRuntime did not return after child stop timeout")
	}
	close(release)

	mu.Lock()
	got := fmt.Sprint(order)
	mu.Unlock()
	if want := "[device-backups pipeline]"; got != want {
		t.Fatalf("stop order = %s, want %s", got, want)
	}
}

func TestRuntimeBootstrapServeTreatsServerClosedAsSuccess(t *testing.T) {
	bootstrap := &runtimeBootstrap{}

	if err := bootstrap.serve(stubRuntimeServer{listenErr: http.ErrServerClosed}); err != nil {
		t.Fatalf("serve() error = %v, want nil", err)
	}
	if err := bootstrap.serve(stubRuntimeServer{}); err != nil {
		t.Fatalf("serve() unexpected error = %v", err)
	}

	boom := errors.New("boom")
	if err := bootstrap.serve(stubRuntimeServer{listenErr: boom}); !reflect.DeepEqual(err, boom) {
		t.Fatalf("serve() error = %v, want %v", err, boom)
	}
}

func TestRuntimeBootstrapRunHardensBackupDirForPostgres(t *testing.T) {
	bootstrap := &runtimeBootstrap{}
	runtimeDir := t.TempDir()
	backupTarget := filepath.Join(runtimeDir, "backup-target")
	if err := os.Mkdir(backupTarget, 0o700); err != nil {
		t.Fatalf("Mkdir(backupTarget): %v", err)
	}
	backupLink := filepath.Join(runtimeDir, "backup-link")
	createRuntimeTestSymlink(t, backupTarget, backupLink)

	originalLoadRuntimeConfig := loadRuntimeConfig
	loadRuntimeConfig = func(path string) (*runtimeConfig, error) {
		return &runtimeConfig{
			DBDSN:      "postgres://user:pass@127.0.0.1:1/theia?sslmode=disable",
			DataDir:    runtimeDir,
			ListenAddr: ":0",
			LogLevel:   "info",
		}, nil
	}
	t.Cleanup(func() { loadRuntimeConfig = originalLoadRuntimeConfig })

	originalBackupDir, hadBackupDir := os.LookupEnv("THEIA_BACKUP_DIR")
	if err := os.Setenv("THEIA_BACKUP_DIR", backupLink); err != nil {
		t.Fatalf("Setenv(THEIA_BACKUP_DIR): %v", err)
	}
	t.Cleanup(func() {
		if hadBackupDir {
			_ = os.Setenv("THEIA_BACKUP_DIR", originalBackupDir)
		} else {
			_ = os.Unsetenv("THEIA_BACKUP_DIR")
		}
	})

	err := bootstrap.Run("/tmp/theia.yaml")
	if err == nil {
		t.Fatal("Run() error = nil, want backup directory hardening error")
	}
	if got, want := err.Error(), fmt.Sprintf("prepare backup directory %s: ensure private dir: path is a symlink", backupLink); got != want {
		t.Fatalf("Run() error = %q, want %q", got, want)
	}
}

func TestRuntimeBootstrapRunTightensExistingKnownHostsFile(t *testing.T) {
	bootstrap := &runtimeBootstrap{}
	runtimeDir := t.TempDir()
	knownHostsPath := filepath.Join(runtimeDir, "known_hosts")
	if err := os.WriteFile(knownHostsPath, []byte("127.0.0.1 ssh-ed25519 AAAA\n"), 0o644); err != nil {
		t.Fatalf("WriteFile(known_hosts): %v", err)
	}

	originalLoadRuntimeConfig := loadRuntimeConfig
	loadRuntimeConfig = func(path string) (*runtimeConfig, error) {
		return &runtimeConfig{
			DBDSN:          "postgres://user:pass@127.0.0.1:1/theia?sslmode=disable",
			DBMaxOpenConns: 16,
			DBMaxIdleConns: 8,
			DataDir:        runtimeDir,
			ListenAddr:     ":0",
			LogLevel:       "info",
		}, nil
	}
	t.Cleanup(func() { loadRuntimeConfig = originalLoadRuntimeConfig })

	err := bootstrap.Run("/tmp/theia.yaml")
	if err == nil {
		t.Fatal("Run() error = nil, want database connect error")
	}
	if !strings.Contains(err.Error(), "connect to database") {
		t.Fatalf("Run() error = %q, want connect wrapper", err.Error())
	}
	if !strings.Contains(err.Error(), "THEIA_DB_DSN") {
		t.Fatalf("Run() error = %q, want postgres recovery hint", err.Error())
	}

	info, statErr := os.Stat(knownHostsPath)
	if statErr != nil {
		t.Fatalf("Stat(known_hosts): %v", statErr)
	}
	assertRuntimePathMode(t, "known_hosts", info.Mode().Perm(), 0o600)
}

func TestRuntimeBootstrapRunRejectsMissingPostgresDSNWithGuidance(t *testing.T) {
	bootstrap := &runtimeBootstrap{}
	runtimeDir := t.TempDir()

	originalLoadRuntimeConfig := loadRuntimeConfig
	loadRuntimeConfig = func(path string) (*runtimeConfig, error) {
		return &runtimeConfig{
			DataDir:    runtimeDir,
			ListenAddr: ":0",
			LogLevel:   "info",
		}, nil
	}
	t.Cleanup(func() { loadRuntimeConfig = originalLoadRuntimeConfig })

	err := bootstrap.Run("/tmp/theia.yaml")
	if err == nil {
		t.Fatal("Run() error = nil, want postgres DSN error")
	}
	if got := err.Error(); !strings.Contains(got, "postgres is the required database and needs db_dsn") {
		t.Fatalf("Run() error = %q, want missing DSN guidance", got)
	}
}

func TestRuntimeBootstrapRunTreatsBlankDriverAsPostgresDefault(t *testing.T) {
	bootstrap := &runtimeBootstrap{}
	runtimeDir := t.TempDir()

	originalLoadRuntimeConfig := loadRuntimeConfig
	loadRuntimeConfig = func(path string) (*runtimeConfig, error) {
		return &runtimeConfig{
			DataDir:    runtimeDir,
			ListenAddr: ":0",
			LogLevel:   "info",
		}, nil
	}
	t.Cleanup(func() { loadRuntimeConfig = originalLoadRuntimeConfig })

	err := bootstrap.Run("/tmp/theia.yaml")
	if err == nil {
		t.Fatal("Run() error = nil, want postgres DSN error for blank driver")
	}
	if got := err.Error(); !strings.Contains(got, "postgres is the required database and needs db_dsn") {
		t.Fatalf("Run() error = %q, want missing DSN guidance", got)
	}
	if got := err.Error(); !strings.Contains(got, "THEIA_DB_DSN") {
		t.Fatalf("Run() error = %q, want postgres recovery hint", got)
	}
}

func TestValidateDeploymentSecretPolicyRejectsUnsafeProductionAndStagingSecrets(t *testing.T) {
	tests := []struct {
		name string
		cfg  *runtimeConfig
		env  map[string]string
		want []string
	}{
		{
			name: "production missing encryption key",
			cfg:  &runtimeConfig{DeploymentEnv: "production", DBDSN: "postgres://theia:strong-password@postgres:5432/theia?sslmode=disable"},
			env:  map[string]string{"THEIA_ENCRYPTION_KEY": "", "POSTGRES_PASSWORD": "strong-password"},
			want: []string{"THEIA_ENCRYPTION_KEY", "required"},
		},
		{
			name: "production missing active keyring id",
			cfg:  &runtimeConfig{DeploymentEnv: "production", DBDSN: "postgres://theia:strong-password@postgres:5432/theia?sslmode=disable"},
			env:  map[string]string{"THEIA_ENCRYPTION_KEYS": "kid-a=strong-encryption-key", "POSTGRES_PASSWORD": "strong-password"},
			want: []string{"THEIA_ENCRYPTION_KEY_ID", "required"},
		},
		{
			name: "production missing keyring keys",
			cfg:  &runtimeConfig{DeploymentEnv: "production", DBDSN: "postgres://theia:strong-password@postgres:5432/theia?sslmode=disable"},
			env:  map[string]string{"THEIA_ENCRYPTION_KEY_ID": "kid-a", "POSTGRES_PASSWORD": "strong-password"},
			want: []string{"THEIA_ENCRYPTION_KEYS", "required"},
		},
		{
			name: "production rejects keyring placeholder secret",
			cfg:  &runtimeConfig{DeploymentEnv: "production", DBDSN: "postgres://theia:strong-password@postgres:5432/theia?sslmode=disable"},
			env:  map[string]string{"THEIA_ENCRYPTION_KEY_ID": "kid-a", "THEIA_ENCRYPTION_KEYS": "kid-a=change-me", "POSTGRES_PASSWORD": "strong-password"},
			want: []string{"THEIA_ENCRYPTION_KEYS", "example"},
		},
		{
			name: "production rejects example encryption key",
			cfg:  &runtimeConfig{DeploymentEnv: "production", DBDSN: "postgres://theia:strong-password@postgres:5432/theia?sslmode=disable"},
			env:  map[string]string{"THEIA_ENCRYPTION_KEY": "change-me", "POSTGRES_PASSWORD": "strong-password"},
			want: []string{"THEIA_ENCRYPTION_KEY", "example"},
		},
		{
			name: "staging rejects example encryption key",
			cfg:  &runtimeConfig{DeploymentEnv: "staging", DBDSN: "postgres://theia:strong-password@postgres:5432/theia?sslmode=disable"},
			env:  map[string]string{"THEIA_ENCRYPTION_KEY": "change-me", "POSTGRES_PASSWORD": "strong-password"},
			want: []string{"THEIA_ENCRYPTION_KEY", "example"},
		},
		{
			name: "staging missing encryption key",
			cfg:  &runtimeConfig{DeploymentEnv: "staging", DBDSN: "postgres://theia:strong-password@postgres:5432/theia?sslmode=disable"},
			env:  map[string]string{"THEIA_ENCRYPTION_KEY": "", "POSTGRES_PASSWORD": "strong-password"},
			want: []string{"THEIA_ENCRYPTION_KEY", "required"},
		},
		{
			name: "production rejects example db dsn password",
			cfg:  &runtimeConfig{DeploymentEnv: "production", DBDSN: "postgres://theia:change-me@postgres:5432/theia?sslmode=disable"},
			env:  map[string]string{"THEIA_ENCRYPTION_KEY": "strong-encryption-key", "POSTGRES_PASSWORD": "strong-password"},
			want: []string{"THEIA_DB_DSN", "example"},
		},
		{
			name: "production rejects example db dsn password after postgres driver normalization",
			cfg:  &runtimeConfig{DeploymentEnv: "production", DBDSN: "postgres://theia:change-me@postgres:5432/theia?sslmode=disable"},
			env:  map[string]string{"THEIA_ENCRYPTION_KEY": "strong-encryption-key", "POSTGRES_PASSWORD": "strong-password"},
			want: []string{"THEIA_DB_DSN", "example"},
		},
		{
			name: "production rejects example db dsn keyword password",
			cfg:  &runtimeConfig{DeploymentEnv: "production", DBDSN: "host=postgres user=theia password='change-me' dbname=theia sslmode=disable"},
			env:  map[string]string{"THEIA_ENCRYPTION_KEY": "strong-encryption-key", "POSTGRES_PASSWORD": "strong-password"},
			want: []string{"THEIA_DB_DSN", "example"},
		},
		{
			name: "production rejects duplicate keyword dsn placeholder password",
			cfg:  &runtimeConfig{DeploymentEnv: "production", DBDSN: "host=postgres user=theia password=strong-password password=change-me dbname=theia sslmode=disable"},
			env:  map[string]string{"THEIA_ENCRYPTION_KEY": "strong-encryption-key", "POSTGRES_PASSWORD": "strong-password"},
			want: []string{"THEIA_DB_DSN", "example"},
		},
		{
			name: "production rejects example db dsn url query password",
			cfg:  &runtimeConfig{DeploymentEnv: "production", DBDSN: "postgres://theia@postgres:5432/theia?password=change-me&sslmode=disable"},
			env:  map[string]string{"THEIA_ENCRYPTION_KEY": "strong-encryption-key", "POSTGRES_PASSWORD": "strong-password"},
			want: []string{"THEIA_DB_DSN", "example"},
		},
		{
			name: "staging rejects example db dsn password",
			cfg:  &runtimeConfig{DeploymentEnv: "staging", DBDSN: "host=postgres user=theia password=change-me dbname=theia sslmode=disable"},
			env:  map[string]string{"THEIA_ENCRYPTION_KEY": "strong-encryption-key", "POSTGRES_PASSWORD": "strong-password"},
			want: []string{"THEIA_DB_DSN", "example"},
		},
		{
			name: "production rejects postgres password env placeholder",
			cfg:  &runtimeConfig{DeploymentEnv: "production", DBDSN: "postgres://theia:strong-password@postgres:5432/theia?sslmode=disable"},
			env:  map[string]string{"THEIA_ENCRYPTION_KEY": "strong-encryption-key", "POSTGRES_PASSWORD": "change-me"},
			want: []string{"POSTGRES_PASSWORD", "example"},
		},
		{
			name: "staging rejects postgres password env placeholder",
			cfg:  &runtimeConfig{DeploymentEnv: "staging", DBDSN: "postgres://theia:strong-password@postgres:5432/theia?sslmode=disable"},
			env:  map[string]string{"THEIA_ENCRYPTION_KEY": "strong-encryption-key", "POSTGRES_PASSWORD": "change-me"},
			want: []string{"POSTGRES_PASSWORD", "example"},
		},
		{
			name: "production requires session secret",
			cfg:  &runtimeConfig{DeploymentEnv: "production", DBDSN: "postgres://theia:strong-password@postgres:5432/theia?sslmode=disable"},
			env:  map[string]string{"THEIA_ENCRYPTION_KEY": "strong-encryption-key", "POSTGRES_PASSWORD": "strong-password"},
			want: []string{"THEIA_SESSION_SECRET", "required"},
		},
		{
			name: "production rejects weak session secret",
			cfg:  &runtimeConfig{DeploymentEnv: "production", DBDSN: "postgres://theia:strong-password@postgres:5432/theia?sslmode=disable", SessionSecret: "short-secret"},
			env:  map[string]string{"THEIA_ENCRYPTION_KEY": "strong-encryption-key", "POSTGRES_PASSWORD": "strong-password"},
			want: []string{"THEIA_SESSION_SECRET", "weak"},
		},
		{
			name: "production requires metrics token",
			cfg:  &runtimeConfig{DeploymentEnv: "production", DBDSN: "postgres://theia:strong-password@postgres:5432/theia?sslmode=disable", SessionSecret: "0123456789abcdef0123456789abcdef"},
			env:  map[string]string{"THEIA_ENCRYPTION_KEY": "strong-encryption-key", "POSTGRES_PASSWORD": "strong-password"},
			want: []string{"THEIA_METRICS_TOKEN", "required"},
		},
		{
			name: "staging rejects weak metrics token",
			cfg:  &runtimeConfig{DeploymentEnv: "staging", DBDSN: "postgres://theia:strong-password@postgres:5432/theia?sslmode=disable", SessionSecret: "0123456789abcdef0123456789abcdef", MetricsToken: "short-token"},
			env:  map[string]string{"THEIA_ENCRYPTION_KEY": "strong-encryption-key", "POSTGRES_PASSWORD": "strong-password"},
			want: []string{"THEIA_METRICS_TOKEN", "weak"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("THEIA_ENCRYPTION_KEY", "")
			t.Setenv("THEIA_ENCRYPTION_KEY_ID", "")
			t.Setenv("THEIA_ENCRYPTION_KEYS", "")
			for key, value := range tt.env {
				t.Setenv(key, value)
			}
			err := validateDeploymentSecretPolicy(tt.cfg)
			if err == nil {
				t.Fatal("validateDeploymentSecretPolicy() error = nil, want rejection")
			}
			for _, want := range tt.want {
				if !strings.Contains(err.Error(), want) {
					t.Fatalf("error = %q, want %q", err.Error(), want)
				}
			}
		})
	}
}

func TestValidateDeploymentSecretPolicyAllowsDevelopmentBlankAndSafeProductionSecrets(t *testing.T) {
	tests := []struct {
		name string
		cfg  *runtimeConfig
		env  map[string]string
	}{
		{
			name: "blank deployment env does not enforce secret policy",
			cfg:  &runtimeConfig{DeploymentEnv: "", DBDSN: "postgres://theia:change-me@postgres:5432/theia?sslmode=disable"},
			env:  map[string]string{"THEIA_ENCRYPTION_KEY": "", "POSTGRES_PASSWORD": "change-me"},
		},
		{
			name: "development deployment env does not enforce secret policy",
			cfg:  &runtimeConfig{DeploymentEnv: "development", DBDSN: "postgres://theia:change-me@postgres:5432/theia?sslmode=disable"},
			env:  map[string]string{"THEIA_ENCRYPTION_KEY": "change-me", "POSTGRES_PASSWORD": "change-me"},
		},
		{
			name: "production accepts non-placeholder secrets",
			cfg:  &runtimeConfig{DeploymentEnv: "production", DBDSN: "postgres://theia:strong-password@postgres:5432/theia?sslmode=disable", SessionSecret: "0123456789abcdef0123456789abcdef", MetricsToken: "abcdef0123456789abcdef0123456789"},
			env:  map[string]string{"THEIA_ENCRYPTION_KEY": "strong-encryption-key", "POSTGRES_PASSWORD": "another-strong-password"},
		},
		{
			name: "production accepts keyring secrets",
			cfg:  &runtimeConfig{DeploymentEnv: "production", DBDSN: "postgres://theia:strong-password@postgres:5432/theia?sslmode=disable", SessionSecret: "0123456789abcdef0123456789abcdef", MetricsToken: "abcdef0123456789abcdef0123456789"},
			env:  map[string]string{"THEIA_ENCRYPTION_KEY_ID": "kid-b", "THEIA_ENCRYPTION_KEYS": "kid-a=old-strong-encryption-key,kid-b=new-strong-encryption-key", "POSTGRES_PASSWORD": "another-strong-password"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("THEIA_ENCRYPTION_KEY", "")
			t.Setenv("THEIA_ENCRYPTION_KEY_ID", "")
			t.Setenv("THEIA_ENCRYPTION_KEYS", "")
			for key, value := range tt.env {
				t.Setenv(key, value)
			}
			if err := validateDeploymentSecretPolicy(tt.cfg); err != nil {
				t.Fatalf("validateDeploymentSecretPolicy() error = %v, want nil", err)
			}
		})
	}
}

func TestRuntimeBootstrapRunWrapsPostgresConnectFailureWithGuidance(t *testing.T) {
	bootstrap := &runtimeBootstrap{}
	runtimeDir := t.TempDir()

	originalLoadRuntimeConfig := loadRuntimeConfig
	loadRuntimeConfig = func(path string) (*runtimeConfig, error) {
		return &runtimeConfig{
			DBDSN:          "postgres://user:pass@127.0.0.1:1/theia?sslmode=disable",
			DBMaxOpenConns: 16,
			DBMaxIdleConns: 8,
			DataDir:        runtimeDir,
			ListenAddr:     ":0",
			LogLevel:       "info",
		}, nil
	}
	t.Cleanup(func() { loadRuntimeConfig = originalLoadRuntimeConfig })

	err := bootstrap.Run("/tmp/theia.yaml")
	if err == nil {
		t.Fatal("Run() error = nil, want postgres connection error")
	}
	if got := err.Error(); !strings.Contains(got, "connect to database") {
		t.Fatalf("Run() error = %q, want connect wrapper", got)
	}
	if got := err.Error(); !strings.Contains(got, "set THEIA_DB_DSN") {
		t.Fatalf("Run() error = %q, want postgres recovery hint", got)
	}
}

func TestRuntimeBootstrapRunWrapsPostgresOpenFailureWithGuidance(t *testing.T) {
	bootstrap := &runtimeBootstrap{}
	runtimeDir := t.TempDir()

	originalLoadRuntimeConfig := loadRuntimeConfig
	loadRuntimeConfig = func(path string) (*runtimeConfig, error) {
		return &runtimeConfig{
			DBDSN:      "postgres://user:%zz@127.0.0.1:5432/theia?sslmode=disable",
			DataDir:    runtimeDir,
			ListenAddr: ":0",
			LogLevel:   "info",
		}, nil
	}
	t.Cleanup(func() { loadRuntimeConfig = originalLoadRuntimeConfig })

	originalOpenPrimaryDB := openPrimaryRuntimeDB
	openPrimaryRuntimeDB = func(dsn string) (*sql.DB, error) {
		return nil, errors.New("boom")
	}
	t.Cleanup(func() { openPrimaryRuntimeDB = originalOpenPrimaryDB })

	err := bootstrap.Run("/tmp/theia.yaml")
	if err == nil {
		t.Fatal("Run() error = nil, want postgres open error")
	}
	if got := err.Error(); !strings.Contains(got, "open database") {
		t.Fatalf("Run() error = %q, want open wrapper", got)
	}
	if got := err.Error(); !strings.Contains(got, "set THEIA_DB_DSN") {
		t.Fatalf("Run() error = %q, want postgres recovery hint", got)
	}
}

func TestDownloadLeasePoolUsesConfiguredConcurrency(t *testing.T) {
	cfg := &runtimeConfig{}
	cfg.BulkDownloadLimits.MaxConcurrentGlobal = 17
	db, err := postgres.OpenPrimaryDB("postgres://unused/unused")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	configureDownloadLeasePool(db, cfg)
	if got := db.Stats().MaxOpenConnections; got != 18 {
		t.Fatalf("max open=%d, want 18 including the rejection probe", got)
	}
	cfg.BulkDownloadLimits.MaxConcurrentGlobal = 0
	configureDownloadLeasePool(db, cfg)
	if got := db.Stats().MaxOpenConnections; got != service.DefaultBulkOperationLimits.BulkDownloadMaxConcurrentGlobal+1 {
		t.Fatalf("default max open=%d", got)
	}
}

func TestConfiguredDownloadLeasePoolKeepsRejectionProbeAvailable(t *testing.T) {
	dsn := os.Getenv("THEIA_TEST_DB_DSN")
	if dsn == "" {
		t.Skip("THEIA_TEST_DB_DSN is required")
	}
	db, err := postgres.OpenPrimaryDB(dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	cfg := &runtimeConfig{}
	cfg.BulkDownloadLimits.MaxConcurrentGlobal = 6
	configureDownloadLeasePool(db, cfg)
	repo := postgres.NewBulkOperationLeaseRepo(db)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	prefix := t.Name() + time.Now().String()
	for i := range 6 {
		lease, acquired, err := repo.TryAcquireBulkOperationLease(ctx, fmt.Sprintf("%s:%d", prefix, i))
		if err != nil || !acquired {
			t.Fatalf("lease %d acquired=%v error=%v", i, acquired, err)
		}
		defer lease.Release()
	}
	if _, acquired, err := repo.TryAcquireBulkOperationLease(ctx, prefix+":0"); err != nil || acquired {
		t.Fatalf("busy lease probe acquired=%v error=%v", acquired, err)
	}
	if stats := db.Stats(); stats.InUse != 6 || stats.WaitCount != 0 {
		t.Fatalf("lease pool stats=%+v", stats)
	}
}

type mapSettingsRepo struct {
	mu     sync.RWMutex
	values map[string]string
}

func newDefaultSeededSettingsRepo() *mapSettingsRepo {
	seeded := make(map[string]string)
	for k, v := range domain.DefaultSettings() {
		seeded[k] = v
	}
	return &mapSettingsRepo{values: seeded}
}

func (r *mapSettingsRepo) Get(key string) (string, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	v, ok := r.values[key]
	if !ok {
		return "", domain.ErrSettingNotFound
	}
	return v, nil
}

func (r *mapSettingsRepo) Set(key, value string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.values[key] = value
	return nil
}

func (r *mapSettingsRepo) GetAll() (map[string]string, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make(map[string]string, len(r.values))
	for k, v := range r.values {
		out[k] = v
	}
	return out, nil
}

func TestLoadInitialSyslogRuntimeSettingsSurvivesDefaultSeededRepo(t *testing.T) {
	repo := newDefaultSeededSettingsRepo()
	cfg := &runtimeConfig{}
	cfg.Monitoring.SyslogUnknownIPPolicy = domain.SyslogUnknownIPPolicyAllowlist
	cfg.Monitoring.SyslogAllowedCIDRs = "10.0.0.0/8,192.168.10.0/24"
	cfg.Monitoring.SyslogRateLimitPerIP = 350
	cfg.Monitoring.SyslogRateBurstPerIP = 700
	cfg.Monitoring.AppLogsToVictoriaLogs = true

	got := loadInitialSyslogRuntimeSettings(cfg, repo)
	if got.UnknownIPPolicy != domain.SyslogUnknownIPPolicyAllowlist {
		t.Fatalf("UnknownIPPolicy = %q, want allowlist", got.UnknownIPPolicy)
	}
	if !reflect.DeepEqual(got.AllowedCIDRs, []string{"10.0.0.0/8", "192.168.10.0/24"}) {
		t.Fatalf("AllowedCIDRs = %#v, want [10.0.0.0/8 192.168.10.0/24]", got.AllowedCIDRs)
	}
	if got.RateLimitPerIP != 350 || got.RateBurstPerIP != 700 {
		t.Fatalf("rate/burst = %d/%d, want 350/700", got.RateLimitPerIP, got.RateBurstPerIP)
	}
	if !got.AppLogsEnabled {
		t.Fatal("AppLogsEnabled = false, want true")
	}

	// Explicit DB override still wins over YAML/env baseline.
	_ = repo.Set(domain.SettingMonitoringSyslogUnknownIPPolicy, domain.SyslogUnknownIPPolicyDrop)
	_ = repo.Set(domain.SettingMonitoringAppLogsEnabled, "false")
	got = loadInitialSyslogRuntimeSettings(cfg, repo)
	if got.UnknownIPPolicy != domain.SyslogUnknownIPPolicyDrop || got.AppLogsEnabled {
		t.Fatalf("explicit DB override did not win: %+v", got)
	}
	if got.RateLimitPerIP != 350 || got.RateBurstPerIP != 700 {
		t.Fatalf("non-overridden config values lost: %+v", got)
	}
}

func TestSyslogRuntimePolicyConcurrentApplySnapshotAndStopSink(t *testing.T) {
	t.Cleanup(logging.ClearSink)
	logging.Configure("info")

	var sinkCalls atomic.Int64
	sink := logging.Sink(func(logging.Entry) {
		sinkCalls.Add(1)
	})

	policy := newSyslogRuntimePolicy(domain.SyslogRuntimeSettings{
		UnknownIPPolicy: domain.SyslogUnknownIPPolicyAllowlist,
		AllowedCIDRs:    []string{"10.1.0.0/16"},
		RateLimitPerIP:  100,
		RateBurstPerIP:  200,
		AppLogsEnabled:  true,
	}, sink)

	logging.Infof("syslog runtime policy sink probe enabled")
	if sinkCalls.Load() == 0 {
		t.Fatal("expected logging sink to receive entry when AppLogsEnabled=true")
	}

	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				if (worker+j)%2 == 0 {
					policy.Apply(domain.SyslogRuntimeSettings{
						UnknownIPPolicy: domain.SyslogUnknownIPPolicyAllowlist,
						AllowedCIDRs:    []string{"10.2.0.0/16"},
						RateLimitPerIP:  200,
						RateBurstPerIP:  400,
						AppLogsEnabled:  true,
					})
				} else {
					policy.Apply(domain.SyslogRuntimeSettings{
						UnknownIPPolicy: domain.SyslogUnknownIPPolicyDrop,
						AllowedCIDRs:    nil,
						RateLimitPerIP:  50,
						RateBurstPerIP:  100,
						AppLogsEnabled:  false,
					})
				}
			}
		}(i)
	}
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				snap := policy.Snapshot()
				if snap.UnknownIPPolicy != syslog.UnknownIPPolicyDrop && snap.UnknownIPPolicy != syslog.UnknownIPPolicyAllowlist {
					t.Errorf("unexpected snapshot policy: %q", snap.UnknownIPPolicy)
				}
			}
		}()
	}
	wg.Wait()

	policy.StopSink()
	afterStop := sinkCalls.Load()

	// Subsequent Apply after StopSink must never re-attach the logging sink.
	policy.Apply(domain.SyslogRuntimeSettings{
		UnknownIPPolicy: domain.SyslogUnknownIPPolicyDrop,
		RateLimitPerIP:  100,
		RateBurstPerIP:  200,
		AppLogsEnabled:  true,
	})
	logging.Infof("syslog runtime policy sink probe after stop")
	if sinkCalls.Load() != afterStop {
		t.Fatalf("logging sink invoked after StopSink: before=%d after=%d", afterStop, sinkCalls.Load())
	}
}
