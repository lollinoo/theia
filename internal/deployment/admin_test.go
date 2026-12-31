package deployment

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/lollinoo/theia/internal/domain"
	"github.com/lollinoo/theia/internal/instance"
	"github.com/lollinoo/theia/internal/service"
	"gopkg.in/yaml.v3"
)

func testConfig() Config {
	return Config{Version: 1, Project: "theia-test", Release: "v1.8.0", BackendImage: "test-backend:v1.8.0", FrontendImage: "test-frontend:v1.8.0", Hostname: "localhost", TLSMode: "internal", HTTPPort: 4080, HTTPSPort: 4443, BindAddress: "127.0.0.1", BundledPostgres: true, PostgresMajor: 18}
}

func TestInstallOrdersMaintenanceBeforeHTTPAndNeverRegenerates(t *testing.T) {
	var commands []string
	var output bytes.Buffer
	a := &Admin{Dir: t.TempDir(), Output: &output, ReadyCheck: func(context.Context, Config) error { return nil }, Runner: func(_ context.Context, _ string, args []string, _ io.Writer) error {
		commands = append(commands, strings.Join(args, " "))
		return nil
	}}
	if err := a.Install(context.Background(), InstallOptions{Config: testConfig()}); err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(commands, "\n")
	migrateIdx := strings.Index(joined, "maintenance migrate")
	monitoringIdx := strings.Index(joined, "120 victoriametrics victorialogs")
	httpIdx := strings.Index(joined, "120 backend frontend")
	if migrateIdx < 0 || monitoringIdx < 0 || httpIdx < 0 || migrateIdx > monitoringIdx || monitoringIdx > httpIdx {
		t.Fatalf("expected maintenance migrate -> monitoring -> HTTP ordering, got:\n%s", joined)
	}
	s, err := (instance.Store{Path: StatePath(a.Dir)}).Load()
	if err != nil {
		t.Fatal(err)
	}
	compose, err := os.ReadFile(filepath.Join(a.Dir, "compose.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{s.DatabasePassword, s.SessionSecret, s.MetricsToken, s.CredentialKeys[s.ActiveKeyID].Secret} {
		if strings.Contains(string(compose), secret) {
			t.Fatal("generated Compose exposes a private secret")
		}
	}
	before, _ := os.ReadFile(StatePath(a.Dir))
	if err := a.Install(context.Background(), InstallOptions{Config: testConfig()}); err == nil {
		t.Fatal("existing instance was reinstalled")
	}
	after, _ := os.ReadFile(StatePath(a.Dir))
	if !bytes.Equal(before, after) {
		t.Fatal("failed reinstall replaced secrets")
	}
	if !strings.Contains(output.String(), "/activate#token=") {
		t.Fatal("activation link missing")
	}
}

func TestInstallFailureLeavesSecretsAndDoesNotStartHTTP(t *testing.T) {
	var commands []string
	a := &Admin{Dir: t.TempDir(), Output: io.Discard, ReadyCheck: func(context.Context, Config) error { return nil }, Runner: func(_ context.Context, _ string, args []string, _ io.Writer) error {
		command := strings.Join(args, " ")
		commands = append(commands, command)
		if strings.Contains(command, "maintenance migrate") {
			return fmt.Errorf("injected migration failure")
		}
		return nil
	}}
	if err := a.Install(context.Background(), InstallOptions{Config: testConfig()}); err == nil {
		t.Fatal("failure ignored")
	}
	if _, err := (instance.Store{Path: StatePath(a.Dir)}).Load(); err != nil {
		t.Fatal("secrets lost on failure", err)
	}
	if strings.Contains(strings.Join(commands, "\n"), "120 backend frontend") {
		t.Fatal("HTTP started after failed migration")
	}
}

func TestComposeHasOnlyFrontendPortsAndPersistentSecretFiles(t *testing.T) {
	c := testConfig()
	doc, err := RenderCompose(t.TempDir(), c)
	if err != nil {
		t.Fatal(err)
	}
	var parsed map[string]any
	if err := yaml.Unmarshal(doc, &parsed); err != nil {
		t.Fatal(err)
	}
	services := parsed["services"].(map[string]any)
	for _, name := range []string{"postgres", "victoriametrics", "victorialogs"} {
		svc, ok := services[name].(map[string]any)
		if !ok {
			t.Fatalf("%s service missing", name)
		}
		if _, exists := svc["ports"]; exists {
			t.Fatalf("%s was published", name)
		}
	}
	backend := services["backend"].(map[string]any)
	backendPorts, ok := backend["ports"].([]any)
	if !ok || len(backendPorts) != 2 || backendPorts[0] != "127.0.0.1:5514:5514/udp" || backendPorts[1] != "127.0.0.1:5514:5514/tcp" {
		t.Fatalf("unexpected backend published ports: %#v", backend["ports"])
	}
	backendEnv := backend["environment"].(map[string]any)
	for key, want := range map[string]string{
		"THEIA_VICTORIAMETRICS_URL":          "http://victoriametrics:8428",
		"THEIA_VICTORIALOGS_URL":             "http://victorialogs:9428",
		"THEIA_MONITORING_METRICS_RETENTION": DefaultMonitoringRetention,
		"THEIA_MONITORING_LOGS_RETENTION":    DefaultMonitoringRetention,
		"THEIA_SYSLOG_UDP_ADDR":              ":5514",
		"THEIA_SYSLOG_TCP_ADDR":              ":5514",
	} {
		if backendEnv[key] != want {
			t.Fatalf("backend env %s = %v, want %q", key, backendEnv[key], want)
		}
	}
	if dependsOn, ok := backend["depends_on"].(map[string]any); !ok || len(dependsOn) != 1 || dependsOn["postgres"] == nil {
		t.Fatalf("backend depends_on should remain strictly postgres, got: %#v", backend["depends_on"])
	}
	if _, exists := parsed["secrets"]; !exists {
		t.Fatal("password file was not configured")
	}

	// Explicit 0 syslog ports omit backend ports key while keeping VM/VL enabled.
	zeroPorts := testConfig()
	zeroPorts.SyslogUDPPort = IntPtr(0)
	zeroPorts.SyslogTCPPort = IntPtr(0)
	doc, err = RenderCompose(t.TempDir(), zeroPorts)
	if err != nil {
		t.Fatal(err)
	}
	var zeroParsed map[string]any
	if err := yaml.Unmarshal(doc, &zeroParsed); err != nil {
		t.Fatal(err)
	}
	zeroServices := zeroParsed["services"].(map[string]any)
	if _, exists := zeroServices["backend"].(map[string]any)["ports"]; exists {
		t.Fatal("backend ports key should be omitted when UDP and TCP syslog ports are 0")
	}

	// MonitoringDisabled omits VM/VL services, monitoring env vars, and syslog ports.
	disabled := testConfig()
	disabled.MonitoringDisabled = true
	doc, err = RenderCompose(t.TempDir(), disabled)
	if err != nil {
		t.Fatal(err)
	}
	var disabledParsed map[string]any
	if err := yaml.Unmarshal(doc, &disabledParsed); err != nil {
		t.Fatal(err)
	}
	disabledServices := disabledParsed["services"].(map[string]any)
	for _, name := range []string{"victoriametrics", "victorialogs"} {
		if _, exists := disabledServices[name]; exists {
			t.Fatalf("%s should be absent when monitoring is disabled", name)
		}
	}
	disabledBackend := disabledServices["backend"].(map[string]any)
	if _, exists := disabledBackend["ports"]; exists {
		t.Fatal("backend ports should be absent when monitoring is disabled")
	}
	disabledEnv := disabledBackend["environment"].(map[string]any)
	for _, key := range []string{"THEIA_VICTORIAMETRICS_URL", "THEIA_VICTORIALOGS_URL", "THEIA_SYSLOG_UDP_ADDR", "THEIA_SYSLOG_TCP_ADDR"} {
		if _, exists := disabledEnv[key]; exists {
			t.Fatalf("monitoring env %s should be absent when monitoring is disabled", key)
		}
	}

	c.BundledPostgres = false
	doc, err = RenderCompose(t.TempDir(), c)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(doc), "postgres:") || strings.Contains(string(doc), "postgres_password") {
		t.Fatal("external deployment contains bundled database")
	}
}

func TestUpgradeRecoversOriginalReleaseAfterMigrationRollback(t *testing.T) {
	dir := t.TempDir()
	original := testConfig()
	if err := SaveConfig(dir, original); err != nil {
		t.Fatal(err)
	}
	if err := WriteCompose(dir, original); err != nil {
		t.Fatal(err)
	}
	a := &Admin{Dir: dir, Output: io.Discard, ReadyCheck: func(context.Context, Config) error { return nil }, Runner: func(_ context.Context, _ string, args []string, _ io.Writer) error {
		if strings.Contains(strings.Join(args, " "), "maintenance migrate") {
			data, _ := json.Marshal(&service.MaintenanceOperation{ID: "a55c7aaf-0f9d-4aeb-8df1-279c0b2b5466", Phase: "rolled_back", VerifiedReleaseTag: original.Release})
			if err := instance.WritePrivateFile(filepath.Join(StatePath(dir)+".operations", "current.json"), data); err != nil {
				return err
			}
			return fmt.Errorf("injected rollback")
		}
		return nil
	}}
	if err := a.Upgrade(context.Background(), "v1.9.0", "test-backend:v1.9.0", "test-frontend:v1.9.0"); err == nil {
		t.Fatal("failed upgrade was reported as success")
	}
	restored, err := LoadConfig(dir)
	if err != nil {
		t.Fatal(err)
	}
	if restored.Release != original.Release || restored.BackendImage != original.BackendImage {
		t.Fatal("original release was not restored")
	}
	j, err := a.loadUpgrade()
	if err != nil || j.Phase != "rolled_back" {
		t.Fatal("rollback journal was not completed", err)
	}
}

func TestConfigRejectsMutableTagsAndShellLikeInput(t *testing.T) {
	for _, value := range []string{"test:latest", "test:master", "test:main", "test:", "test:tag\nmalicious", "test:$(id)"} {
		c := testConfig()
		c.BackendImage = value
		if c.Validate() == nil {
			t.Fatalf("invalid backend image accepted: %q", value)
		}
		c = testConfig()
		c.VictoriaMetricsImage = value
		if c.Validate() == nil {
			t.Fatalf("invalid victoriametrics image accepted: %q", value)
		}
		c = testConfig()
		c.VictoriaLogsImage = value
		if c.Validate() == nil {
			t.Fatalf("invalid victorialogs image accepted: %q", value)
		}
	}
	for _, retention := range []string{"0d", "6m", "12h", "23h", "90x", "90d;id", "-7d"} {
		c := testConfig()
		c.MetricsRetention = retention
		if c.Validate() == nil {
			t.Fatalf("invalid metrics retention accepted: %q", retention)
		}
		c = testConfig()
		c.LogsRetention = retention
		if c.Validate() == nil {
			t.Fatalf("invalid logs retention accepted: %q", retention)
		}
	}
	for _, retention := range []string{"24h", "48h", "1d", "30d", "12w", "1y"} {
		c := testConfig()
		c.MetricsRetention = retention
		c.LogsRetention = retention
		if err := c.Validate(); err != nil {
			t.Fatalf("valid retention %q rejected: %v", retention, err)
		}
	}
	for _, addr := range []string{"localhost", "myhost.lan", "127.0.0.1;id", "127.0.0.1:5514", "$(id)"} {
		c := testConfig()
		c.SyslogBindAddr = addr
		if c.Validate() == nil {
			t.Fatalf("invalid syslog bind address accepted: %q", addr)
		}
	}
	for _, port := range []int{-1, 65536} {
		c := testConfig()
		c.SyslogUDPPort = IntPtr(port)
		if c.Validate() == nil {
			t.Fatalf("invalid syslog udp port accepted: %d", port)
		}
		c = testConfig()
		c.SyslogTCPPort = IntPtr(port)
		if c.Validate() == nil {
			t.Fatalf("invalid syslog tcp port accepted: %d", port)
		}
	}
	c := testConfig()
	c.VictoriaMetricsVolume = "shared-vol"
	c.VictoriaLogsVolume = "shared-vol"
	if c.Validate() == nil {
		t.Fatal("duplicate monitoring volume name accepted")
	}
	c = testConfig()
	c.DataVolume = "victoriametrics_data"
	if c.Validate() == nil {
		t.Fatal("data volume colliding with default victoriametrics_data accepted")
	}
	c = testConfig()
	c.PostgresVolume = "victorialogs_data"
	if c.Validate() == nil {
		t.Fatal("postgres volume colliding with default victorialogs_data accepted")
	}
	c = testConfig()
	c.VictoriaMetricsVolume = "victorialogs_data"
	if c.Validate() == nil {
		t.Fatal("victoriametrics volume colliding with default victorialogs_data accepted")
	}
	c = testConfig()
	c.MonitoringDisabled = true
	c.DataVolume = "victoriametrics_data"
	if err := c.Validate(); err != nil {
		t.Fatalf("data volume named victoriametrics_data should be allowed when monitoring is disabled: %v", err)
	}
}

func TestLegacyConfigLoadAndSyslogPortRoundTrip(t *testing.T) {
	t.Run("legacy_pre_m7_deployment_json", func(t *testing.T) {
		dir := t.TempDir()
		legacyJSON := `{
  "version": 1,
  "project": "theia-legacy",
  "release": "v1.8.0",
  "backend_image": "test-backend:v1.8.0",
  "frontend_image": "test-frontend:v1.8.0",
  "hostname": "localhost",
  "tls_mode": "internal",
  "http_port": 4080,
  "https_port": 4443,
  "bind_address": "127.0.0.1",
  "bundled_postgres": true,
  "postgres_major": 18
}
`
		if err := instance.WritePrivateFile(configPath(dir), []byte(legacyJSON)); err != nil {
			t.Fatal(err)
		}
		loaded, err := LoadConfig(dir)
		if err != nil {
			t.Fatalf("LoadConfig(legacy) error = %v", err)
		}
		if loaded.MonitoringDisabled {
			t.Fatal("legacy config should keep monitoring enabled by default")
		}
		if loaded.SyslogUDPPort != nil || loaded.SyslogTCPPort != nil {
			t.Fatalf("legacy config should leave syslog port pointers nil, got udp=%v tcp=%v", loaded.SyslogUDPPort, loaded.SyslogTCPPort)
		}
		if loaded.EffectiveVictoriaMetricsImage() != DefaultVictoriaMetricsImage ||
			loaded.EffectiveVictoriaLogsImage() != DefaultVictoriaLogsImage ||
			loaded.EffectiveMetricsRetention() != DefaultMonitoringRetention ||
			loaded.EffectiveLogsRetention() != DefaultMonitoringRetention ||
			loaded.EffectiveSyslogBindAddr() != DefaultSyslogBindAddress ||
			loaded.EffectiveSyslogUDPPort() != DefaultSyslogPort ||
			loaded.EffectiveSyslogTCPPort() != DefaultSyslogPort {
			t.Fatalf("legacy config effective defaults mismatch: %+v", loaded)
		}
	})

	t.Run("syslog_port_zero_vs_nil_round_trip", func(t *testing.T) {
		dir := t.TempDir()
		cfg := testConfig()
		cfg.SyslogUDPPort = IntPtr(0)
		cfg.SyslogTCPPort = nil
		if err := SaveConfig(dir, cfg); err != nil {
			t.Fatal(err)
		}
		loaded, err := LoadConfig(dir)
		if err != nil {
			t.Fatal(err)
		}
		if loaded.SyslogUDPPort == nil || *loaded.SyslogUDPPort != 0 || loaded.EffectiveSyslogUDPPort() != 0 {
			t.Fatalf("expected explicit 0 UDP port to survive round-trip, got ptr=%v effective=%d", loaded.SyslogUDPPort, loaded.EffectiveSyslogUDPPort())
		}
		if loaded.SyslogTCPPort != nil || loaded.EffectiveSyslogTCPPort() != DefaultSyslogPort {
			t.Fatalf("expected nil TCP port to survive round-trip and default to %d, got ptr=%v effective=%d", DefaultSyslogPort, loaded.SyslogTCPPort, loaded.EffectiveSyslogTCPPort())
		}
	})
}

func TestUpgradePrePullsMonitoringImages(t *testing.T) {
	tests := []struct {
		name               string
		monitoringDisabled bool
		offlineImages      bool
		wantPulls          []string
	}{
		{
			name:               "monitoring_enabled",
			monitoringDisabled: false,
			offlineImages:      false,
			wantPulls: []string{
				"test-backend:v1.9.0",
				"test-frontend:v1.9.0",
				DefaultVictoriaMetricsImage,
				DefaultVictoriaLogsImage,
			},
		},
		{
			name:               "monitoring_disabled",
			monitoringDisabled: true,
			offlineImages:      false,
			wantPulls: []string{
				"test-backend:v1.9.0",
				"test-frontend:v1.9.0",
			},
		},
		{
			name:               "offline_images",
			monitoringDisabled: false,
			offlineImages:      true,
			wantPulls:          nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			original := testConfig()
			original.MonitoringDisabled = tt.monitoringDisabled
			var pulled []string
			a := &Admin{
				Dir:           dir,
				Output:        io.Discard,
				OfflineImages: true,
				ReadyCheck:    func(context.Context, Config) error { return nil },
				Runner: func(_ context.Context, _ string, args []string, _ io.Writer) error {
					if len(args) == 2 && args[0] == "pull" {
						pulled = append(pulled, args[1])
					}
					return nil
				},
			}
			if err := a.Install(context.Background(), InstallOptions{Config: original}); err != nil {
				t.Fatal(err)
			}
			pulled = nil
			a.OfflineImages = tt.offlineImages
			if err := a.Upgrade(context.Background(), "v1.9.0", "test-backend:v1.9.0", "test-frontend:v1.9.0"); err != nil {
				t.Fatal(err)
			}
			if len(pulled) != len(tt.wantPulls) {
				t.Fatalf("pulled images = %v, want %v", pulled, tt.wantPulls)
			}
			for i := range tt.wantPulls {
				if pulled[i] != tt.wantPulls[i] {
					t.Fatalf("pulled[%d] = %q, want %q (all=%v)", i, pulled[i], tt.wantPulls[i], pulled)
				}
			}
		})
	}
}

func TestBackupExportVerifiesBytesAndPreservesExistingFiles(t *testing.T) {
	for _, corrupt := range []bool{false, true} {
		t.Run(fmt.Sprint("corrupt=", corrupt), func(t *testing.T) {
			dir := t.TempDir()
			if err := SaveConfig(dir, testConfig()); err != nil {
				t.Fatal(err)
			}
			body := []byte("verified-encrypted-archive")
			hash := sha256.Sum256(body)
			backup := domain.InstanceBackup{ID: uuid.New(), FileName: "instance.tar.gz.age", Status: domain.InstanceBackupStatusSuccess, SizeBytes: int64(len(body)), SHA256: hex.EncodeToString(hash[:])}
			a := &Admin{Dir: dir, Output: io.Discard, ReadyCheck: func(context.Context, Config) error { return nil }, Runner: func(_ context.Context, _ string, args []string, out io.Writer) error {
				if strings.Contains(strings.Join(args, " "), "maintenance backup") {
					return json.NewEncoder(out).Encode(backup)
				}
				for _, arg := range args {
					if arg == "cp" {
						data := body
						if corrupt {
							data = []byte("corrupt-copy")
						}
						return os.WriteFile(args[len(args)-1], data, 0600)
					}
				}
				return nil
			}}
			output := filepath.Join(t.TempDir(), "operator.age")
			err := a.Backup(context.Background(), output)
			if corrupt {
				if err == nil {
					t.Fatal("corrupt export was accepted")
				}
				if _, err := os.Lstat(output); !os.IsNotExist(err) {
					t.Fatal("unverified output was published")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(output)
			if err != nil || !bytes.Equal(data, body) {
				t.Fatal("exported bytes differ", err)
			}
			if err := a.Backup(context.Background(), output); err == nil {
				t.Fatal("existing export was overwritten")
			}
		})
	}
}

func TestKubernetesInstallExternalPostgresTrimsCRLFAndRejectsEmpty(t *testing.T) {
	dir := t.TempDir()
	k := &Kubernetes{Dir: dir, Output: io.Discard, Runner: func(_ context.Context, _ string, _ []string, _ io.Writer) error {
		return nil
	}}
	cfg := KubernetesConfig{
		Name:          "theia",
		Namespace:     "theia",
		Context:       "test-ctx",
		Release:       "v1.8.0",
		BackendImage:  "test-backend:v1.8.0",
		FrontendImage: "test-frontend:v1.8.0",
		Hostname:      "theia.local",
		TLSSecret:     "theia-tls",
	}

	emptyFile := filepath.Join(dir, "empty.dsn")
	if err := os.WriteFile(emptyFile, []byte("\r\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := k.Install(context.Background(), cfg, emptyFile, false); err == nil || !strings.Contains(err.Error(), "external database connection file is empty") {
		t.Fatalf("expected empty DSN error, got: %v", err)
	}

	validFile := filepath.Join(dir, "valid.dsn")
	dsn := "postgres://user:pass@host:5432/theia?sslmode=disable"
	if err := os.WriteFile(validFile, []byte(dsn+"\r\n"), 0600); err != nil {
		t.Fatal(err)
	}
	var capturedDSN string
	k.Runner = func(_ context.Context, program string, args []string, out io.Writer) error {
		cmd := strings.Join(args, " ")
		if strings.Contains(cmd, "apply -f") {
			for i, arg := range args {
				if arg == "-f" && i+1 < len(args) {
					content, err := os.ReadFile(args[i+1])
					if err == nil {
						var obj map[string]any
						if json.Unmarshal(content, &obj) == nil {
							if stringData, ok := obj["stringData"].(map[string]any); ok {
								if stateJSON, ok := stringData["state.json"].(string); ok {
									var st instance.State
									if json.Unmarshal([]byte(stateJSON), &st) == nil {
										capturedDSN = st.DBDSN
									}
								}
							}
						}
					}
				}
			}
		}
		if strings.Contains(cmd, "jsonpath={.items[0].metadata.name}") {
			_, _ = io.WriteString(out, "test-pod")
		}
		return nil
	}
	dir2 := t.TempDir()
	k.Dir = dir2
	if err := k.Install(context.Background(), cfg, validFile, false); err != nil {
		t.Fatal(err)
	}
	if capturedDSN != dsn {
		t.Fatalf("expected trimmed DSN %q, got %q", dsn, capturedDSN)
	}
}

func TestKubernetesUpgradeSuccessAndRollbackRemoveMaintenance(t *testing.T) {
	dir := t.TempDir()
	cfg := KubernetesConfig{
		Name:          "theia",
		Namespace:     "theia",
		Context:       "test-ctx",
		Release:       "v1.8.0",
		BackendImage:  "test-backend:v1.8.0",
		FrontendImage: "test-frontend:v1.8.0",
		Hostname:      "theia.local",
		TLSSecret:     "theia-tls",
	}
	cfgData, _ := json.Marshal(cfg)
	_ = instance.WritePrivateFile(filepath.Join(dir, "control", "kubernetes.json"), cfgData)

	var commands []string
	k := &Kubernetes{
		Dir:    dir,
		Output: io.Discard,
		Runner: func(_ context.Context, program string, args []string, out io.Writer) error {
			cmd := program + " " + strings.Join(args, " ")
			commands = append(commands, cmd)
			if strings.Contains(cmd, "jsonpath={.items[0].metadata.name}") {
				_, _ = io.WriteString(out, "test-pod")
			}
			if strings.Contains(cmd, "theia maintenance status") {
				_ = json.NewEncoder(out).Encode(&service.MaintenanceOperation{Phase: "completed", VerifiedReleaseTag: "v1.9.0"})
			}
			return nil
		},
	}

	// 1. Successful upgrade
	if err := k.Upgrade(context.Background(), "v1.9.0", "test-backend:v1.9.0", "test-frontend:v1.9.0"); err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(commands, "\n")
	rmMaintenance := "kubectl --context test-ctx --namespace theia exec deployment/theia-backend -- rm -f /persist/control/public/deployment-maintenance"
	if !strings.Contains(joined, rmMaintenance) {
		t.Fatalf("expected rm -f deployment-maintenance on success, got commands:\n%s", joined)
	}
	data, err := os.ReadFile(filepath.Join(dir, "control", "kubernetes-upgrade.json"))
	if err != nil {
		t.Fatal(err)
	}
	var journal kubernetesUpgrade
	if err := json.Unmarshal(data, &journal); err != nil {
		t.Fatal(err)
	}
	if journal.Phase != "completed" {
		t.Fatalf("expected completed journal phase, got %s", journal.Phase)
	}

	// 2. Rollback upgrade
	commands = nil
	k.Runner = func(_ context.Context, program string, args []string, out io.Writer) error {
		cmd := program + " " + strings.Join(args, " ")
		commands = append(commands, cmd)
		if strings.Contains(cmd, "jsonpath={.items[0].metadata.name}") {
			_, _ = io.WriteString(out, "test-pod")
		}
		if strings.Contains(cmd, "theia maintenance migrate") {
			return fmt.Errorf("migration failure")
		}
		if strings.Contains(cmd, "theia maintenance status") {
			_ = json.NewEncoder(out).Encode(&service.MaintenanceOperation{Phase: "rolled_back", VerifiedReleaseTag: "v1.9.0"})
		}
		return nil
	}
	if err := k.Upgrade(context.Background(), "v2.0.0", "test-backend:v2.0.0", "test-frontend:v2.0.0"); err == nil {
		t.Fatal("expected migration failure error")
	}
	joined = strings.Join(commands, "\n")
	if !strings.Contains(joined, rmMaintenance) {
		t.Fatalf("expected rm -f deployment-maintenance on rollback, got commands:\n%s", joined)
	}
	data, err = os.ReadFile(filepath.Join(dir, "control", "kubernetes-upgrade.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &journal); err != nil {
		t.Fatal(err)
	}
	if journal.Phase != "rolled_back" {
		t.Fatalf("expected rolled_back journal phase, got %s", journal.Phase)
	}

	// 3. New upgrade after rolled_back should succeed and not fail as incomplete
	commands = nil
	k.Runner = func(_ context.Context, program string, args []string, out io.Writer) error {
		cmd := program + " " + strings.Join(args, " ")
		commands = append(commands, cmd)
		if strings.Contains(cmd, "jsonpath={.items[0].metadata.name}") {
			_, _ = io.WriteString(out, "test-pod")
		}
		if strings.Contains(cmd, "theia maintenance status") {
			_ = json.NewEncoder(out).Encode(&service.MaintenanceOperation{Phase: "completed", VerifiedReleaseTag: "v2.0.0"})
		}
		return nil
	}
	if err := k.Upgrade(context.Background(), "v2.0.0", "test-backend:v2.0.0", "test-frontend:v2.0.0"); err != nil {
		t.Fatalf("unexpected error starting upgrade after rollback: %v", err)
	}
}

func TestKubernetesRestoreRemovesMaintenanceWhenNotPrepared(t *testing.T) {
	for _, prepared := range []bool{false, true} {
		t.Run(fmt.Sprintf("prepared=%v", prepared), func(t *testing.T) {
			dir := t.TempDir()
			cfg := KubernetesConfig{
				Name:           "theia",
				Namespace:      "theia",
				Context:        "test-ctx",
				Release:        "v1.8.0",
				BackendImage:   "test-backend:v1.8.0",
				FrontendImage:  "test-frontend:v1.8.0",
				Hostname:       "theia.local",
				TLSSecret:      "theia-tls",
				PrepareRestore: prepared,
			}
			cfgData, _ := json.Marshal(cfg)
			_ = instance.WritePrivateFile(filepath.Join(dir, "control", "kubernetes.json"), cfgData)

			recoveryFile := filepath.Join(dir, "recovery.txt")
			_ = os.WriteFile(recoveryFile, []byte("test-recovery-key"), 0600)
			archiveFile := filepath.Join(dir, "archive.age")
			_ = os.WriteFile(archiveFile, []byte("test-archive"), 0600)

			var commands []string
			k := &Kubernetes{
				Dir:    dir,
				Output: io.Discard,
				Runner: func(_ context.Context, program string, args []string, out io.Writer) error {
					cmd := program + " " + strings.Join(args, " ")
					commands = append(commands, cmd)
					if strings.Contains(cmd, "jsonpath={.items[0].metadata.name}") {
						_, _ = io.WriteString(out, "test-pod")
					}
					return nil
				},
			}

			if err := k.Restore(context.Background(), archiveFile, recoveryFile); err != nil {
				t.Fatal(err)
			}
			joined := strings.Join(commands, "\n")
			rmMaintenance := "kubectl --context test-ctx --namespace theia exec deployment/theia-backend -- rm -f /persist/control/public/deployment-maintenance"
			if !prepared {
				if !strings.Contains(joined, rmMaintenance) {
					t.Fatalf("expected rm -f deployment-maintenance on restore when !prepared, got commands:\n%s", joined)
				}
			} else {
				if strings.Contains(joined, rmMaintenance) {
					t.Fatalf("did not expect rm -f deployment-maintenance on restore when prepared, got commands:\n%s", joined)
				}
			}
		})
	}
}

func TestWaitHTTPSProxyMode(t *testing.T) {
	var requestedHost string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestedHost = r.Host
		if r.URL.Path == "/readyz" {
			w.WriteHeader(http.StatusOK)
		} else {
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	u, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	host, portStr, _ := net.SplitHostPort(u.Host)
	var port int
	_, _ = fmt.Sscanf(portStr, "%d", &port)

	cfg := testConfig()
	cfg.TLSMode = "proxy"
	cfg.Hostname = "theia.custom-domain.internal"
	cfg.BindAddress = host
	cfg.HTTPPort = port

	a := &Admin{Dir: t.TempDir(), Output: io.Discard}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := a.waitHTTPS(ctx, cfg); err != nil {
		t.Fatalf("waitHTTPS failed: %v", err)
	}
	if requestedHost != cfg.Hostname {
		t.Fatalf("expected request Host %q, got %q", cfg.Hostname, requestedHost)
	}
}

func TestChartFrontendPodAffinityUsesTheiaInstance(t *testing.T) {
	dir := t.TempDir()
	if err := ExportChart(dir); err != nil {
		t.Fatal(err)
	}
	resourcesData, err := os.ReadFile(filepath.Join(dir, "templates", "resources.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	content := string(resourcesData)
	if strings.Contains(content, "podAffinity:\n          requiredDuringSchedulingIgnoredDuringExecution:\n            - labelSelector:\n                matchLabels: {app: {{ $name }}-backend}") {
		t.Fatal("resources.yaml frontend podAffinity still matches backend app label")
	}
	if !strings.Contains(content, "podAffinity:\n          requiredDuringSchedulingIgnoredDuringExecution:\n            - labelSelector:\n                matchLabels: {theia-instance: {{ $name }}}") {
		t.Fatal("resources.yaml frontend podAffinity does not match theia-instance label")
	}
}

func TestChartMonitoringResourcesAndKubernetesConfig(t *testing.T) {
	dir := t.TempDir()
	if err := ExportChart(dir); err != nil {
		t.Fatal(err)
	}
	valuesData, err := os.ReadFile(filepath.Join(dir, "values.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var values map[string]any
	if err := yaml.Unmarshal(valuesData, &values); err != nil {
		t.Fatal(err)
	}
	monitoring, ok := values["monitoring"].(map[string]any)
	if !ok {
		t.Fatal("chart values.yaml missing monitoring block")
	}
	if monitoring["enabled"] != true || monitoring["metricsRetention"] != DefaultMonitoringRetention || monitoring["logsRetention"] != DefaultMonitoringRetention {
		t.Fatalf("unexpected monitoring defaults in values.yaml: %#v", monitoring)
	}
	vm := monitoring["victoriaMetrics"].(map[string]any)
	vl := monitoring["victoriaLogs"].(map[string]any)
	syslog := monitoring["syslog"].(map[string]any)
	if vm["image"] != DefaultVictoriaMetricsImage || vl["image"] != DefaultVictoriaLogsImage {
		t.Fatalf("unexpected monitoring images: vm=%v vl=%v", vm["image"], vl["image"])
	}
	if syslog["udpPort"] != DefaultSyslogPort || syslog["tcpPort"] != DefaultSyslogPort || syslog["serviceType"] != DefaultSyslogServiceType {
		t.Fatalf("unexpected syslog defaults: %#v", syslog)
	}

	resourcesData, err := os.ReadFile(filepath.Join(dir, "templates", "resources.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	content := string(resourcesData)
	for _, want := range []string{
		"name: {{ $vmclaim }}",
		"name: {{ $vlclaim }}",
		"name: {{ $name }}-victoriametrics",
		"name: {{ $name }}-victorialogs",
		"name: {{ $name }}-syslog",
		"runAsUser: 65534",
		"fsGroupChangePolicy: OnRootMismatch",
		"httpGet: {path: /health, port: http}",
		"THEIA_VICTORIAMETRICS_URL",
		"THEIA_VICTORIALOGS_URL",
		"THEIA_SYSLOG_UDP_ADDR",
		"THEIA_SYSLOG_TCP_ADDR",
		"{name: syslog-udp, containerPort: 5514, protocol: UDP}",
		"{name: syslog-tcp, containerPort: 5514, protocol: TCP}",
	} {
		if !strings.Contains(content, want) {
			t.Fatalf("resources.yaml missing expected monitoring snippet %q", want)
		}
	}
	// Ensure VM/VL templates do not carry theia-instance label (which would co-locate and break len(pods)==2).
	if strings.Count(content, "theia-instance: {{ $name }}") != 4 {
		t.Fatalf("expected exactly 4 occurrences of theia-instance label (backend+frontend labels & podAffinity), got %d", strings.Count(content, "theia-instance: {{ $name }}"))
	}

	// Verify Kubernetes.Install rejects pre-existing VM/VL PVCs.
	for _, existingClaim := range []string{"theia-victoriametrics", "theia-victorialogs"} {
		t.Run("rejects_existing_"+existingClaim, func(t *testing.T) {
			cfg := KubernetesConfig{
				Name:          "theia",
				Namespace:     "theia",
				Context:       "test-ctx",
				Release:       "v1.8.0",
				BackendImage:  "test-backend:v1.8.0",
				FrontendImage: "test-frontend:v1.8.0",
				Hostname:      "theia.local",
				TLSSecret:     "theia-tls",
			}
			k := &Kubernetes{
				Dir:    t.TempDir(),
				Output: io.Discard,
				Runner: func(_ context.Context, _ string, args []string, out io.Writer) error {
					cmd := strings.Join(args, " ")
					if strings.Contains(cmd, "get pvc "+existingClaim) {
						_, _ = io.WriteString(out, "persistentvolumeclaim/"+existingClaim+"\n")
					}
					return nil
				},
			}
			if err := k.Install(context.Background(), cfg, "", false); err == nil || !strings.Contains(err.Error(), "instance PVC already exists") {
				t.Fatalf("expected pre-existing PVC error for %s, got: %v", existingClaim, err)
			}
		})
	}

	// Verify Kubernetes.helm() marshals monitoring values accurately.
	var capturedValues map[string]any
	k := &Kubernetes{
		Dir:    t.TempDir(),
		Output: io.Discard,
		Runner: func(_ context.Context, program string, args []string, _ io.Writer) error {
			if program == "helm" {
				for i, arg := range args {
					if arg == "-f" && i+1 < len(args) {
						data, err := os.ReadFile(args[i+1])
						if err != nil {
							return err
						}
						return yaml.Unmarshal(data, &capturedValues)
					}
				}
			}
			return nil
		},
	}
	cfg := KubernetesConfig{
		Name:              "theia",
		Namespace:         "theia",
		Context:           "test-ctx",
		Release:           "v1.8.0",
		BackendImage:      "test-backend:v1.8.0",
		FrontendImage:     "test-frontend:v1.8.0",
		Hostname:          "theia.local",
		TLSSecret:         "theia-tls",
		MetricsRetention:  "30d",
		LogsRetention:     "14d",
		SyslogUDPPort:     IntPtr(0),
		SyslogTCPPort:     IntPtr(6514),
		SyslogServiceType: "NodePort",
	}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	if err := k.helm(context.Background(), cfg); err != nil {
		t.Fatal(err)
	}
	mVals := capturedValues["monitoring"].(map[string]any)
	if mVals["enabled"] != true || mVals["metricsRetention"] != "30d" || mVals["logsRetention"] != "14d" {
		t.Fatalf("unexpected helm monitoring values: %#v", mVals)
	}
	sVals := mVals["syslog"].(map[string]any)
	if sVals["udpPort"] != 0 || sVals["tcpPort"] != 6514 || sVals["serviceType"] != "NodePort" {
		t.Fatalf("unexpected helm syslog values: %#v", sVals)
	}
}
