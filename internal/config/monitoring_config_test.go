package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lollinoo/theia/internal/instance"
)

func clearMonitoringEnv(t *testing.T) {
	t.Helper()
	keys := []string{
		"THEIA_VICTORIAMETRICS_URL",
		"THEIA_VICTORIALOGS_URL",
		"THEIA_MONITORING_METRICS_RETENTION",
		"THEIA_MONITORING_LOGS_RETENTION",
		"THEIA_MONITORING_REMOTE_WRITE_ENABLED",
		"THEIA_MONITORING_REMOTE_WRITE_BATCH_SIZE",
		"THEIA_MONITORING_REMOTE_WRITE_FLUSH_INTERVAL_MS",
		"THEIA_MONITORING_REMOTE_WRITE_QUEUE_CAPACITY",
		"THEIA_MONITORING_REMOTE_WRITE_TIMEOUT_SECONDS",
		"THEIA_MONITORING_REMOTE_WRITE_RETRIES",
		"THEIA_MONITORING_SELF_METRICS_INTERVAL_SECONDS",
		"THEIA_MONITORING_DYNAMIC_INTERFACE_DEFAULT_REGEX",
		"THEIA_MONITORING_DYNAMIC_INTERFACE_MAX_SERIES",
	}
	for _, key := range keys {
		prev, existed := os.LookupEnv(key)
		if err := os.Unsetenv(key); err != nil {
			t.Fatalf("Unsetenv(%s): %v", key, err)
		}
		t.Cleanup(func() {
			if existed {
				_ = os.Setenv(key, prev)
			} else {
				_ = os.Unsetenv(key)
			}
		})
	}
}

func TestLoad_MonitoringDefaults(t *testing.T) {
	clearMonitoringEnv(t)
	cfg, err := Load("/nonexistent-config.yaml")
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}

	m := cfg.Monitoring
	if m.VictoriaMetricsURL != "" {
		t.Fatalf("VictoriaMetricsURL = %q, want empty", m.VictoriaMetricsURL)
	}
	if m.VictoriaLogsURL != "" {
		t.Fatalf("VictoriaLogsURL = %q, want empty", m.VictoriaLogsURL)
	}
	if m.MetricsRetention != "90d" {
		t.Fatalf("MetricsRetention = %q, want 90d", m.MetricsRetention)
	}
	if m.LogsRetention != "90d" {
		t.Fatalf("LogsRetention = %q, want 90d", m.LogsRetention)
	}
	if !m.RemoteWriteEnabled {
		t.Fatal("RemoteWriteEnabled = false, want true")
	}
	if m.RemoteWriteBatchSize != 2000 {
		t.Fatalf("RemoteWriteBatchSize = %d, want 2000", m.RemoteWriteBatchSize)
	}
	if m.RemoteWriteFlushIntervalMS != 2000 {
		t.Fatalf("RemoteWriteFlushIntervalMS = %d, want 2000", m.RemoteWriteFlushIntervalMS)
	}
	if m.RemoteWriteQueueCapacity != 100000 {
		t.Fatalf("RemoteWriteQueueCapacity = %d, want 100000", m.RemoteWriteQueueCapacity)
	}
	if m.RemoteWriteTimeoutSeconds != 5 {
		t.Fatalf("RemoteWriteTimeoutSeconds = %d, want 5", m.RemoteWriteTimeoutSeconds)
	}
	if m.RemoteWriteRetries != 3 {
		t.Fatalf("RemoteWriteRetries = %d, want 3", m.RemoteWriteRetries)
	}
	if m.SelfMetricsIntervalSeconds != 15 {
		t.Fatalf("SelfMetricsIntervalSeconds = %d, want 15", m.SelfMetricsIntervalSeconds)
	}
	wantRegex := `(?is)^(<.*>|pppoe-.*|l2tp-.*|pptp-.*|sstp-.*|ovpn-.*)$`
	if m.DynamicInterfaceDefaultRegex != wantRegex {
		t.Fatalf("DynamicInterfaceDefaultRegex = %q, want %q", m.DynamicInterfaceDefaultRegex, wantRegex)
	}
	if m.DynamicInterfaceMaxSeries != 256 {
		t.Fatalf("DynamicInterfaceMaxSeries = %d, want 256", m.DynamicInterfaceMaxSeries)
	}
	if m.RemoteWriteActive() {
		t.Fatal("RemoteWriteActive() = true, want false when VictoriaMetricsURL is empty")
	}
	if got := m.RemoteWriteEndpoint(); got != "" {
		t.Fatalf("RemoteWriteEndpoint() = %q, want empty", got)
	}
}

func TestLoad_MonitoringFromYAML(t *testing.T) {
	clearMonitoringEnv(t)
	t.Run("full monitoring block", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "config.yaml")
		contents := `
monitoring:
  victoria_metrics_url: "https://vm.example.com/vm///"
  victoria_logs_url: "http://vl.example.com:9428/"
  metrics_retention: "180d"
  logs_retention: "30d"
  remote_write_enabled: false
  remote_write_batch_size: 500
  remote_write_flush_interval_ms: 1500
  remote_write_queue_capacity: 50000
  remote_write_timeout_seconds: 8
  remote_write_retries: 0
  self_metrics_interval_seconds: 30
  dynamic_interface_default_regex: "^pppoe-"
  dynamic_interface_max_series: 1024
`
		if err := os.WriteFile(path, []byte(contents), 0o644); err != nil {
			t.Fatalf("WriteFile failed: %v", err)
		}

		cfg, err := Load(path)
		if err != nil {
			t.Fatalf("Load failed: %v", err)
		}
		m := cfg.Monitoring
		if m.VictoriaMetricsURL != "https://vm.example.com/vm" {
			t.Fatalf("VictoriaMetricsURL = %q, want trailing slashes trimmed", m.VictoriaMetricsURL)
		}
		if m.VictoriaLogsURL != "http://vl.example.com:9428" {
			t.Fatalf("VictoriaLogsURL = %q, want trailing slash trimmed", m.VictoriaLogsURL)
		}
		if m.MetricsRetention != "180d" || m.LogsRetention != "30d" {
			t.Fatalf("retentions = (%q, %q), want (180d, 30d)", m.MetricsRetention, m.LogsRetention)
		}
		if m.RemoteWriteEnabled {
			t.Fatal("RemoteWriteEnabled = true, want false")
		}
		if m.RemoteWriteBatchSize != 500 || m.RemoteWriteFlushIntervalMS != 1500 || m.RemoteWriteQueueCapacity != 50000 {
			t.Fatalf("batch/flush/queue = (%d, %d, %d), want (500, 1500, 50000)", m.RemoteWriteBatchSize, m.RemoteWriteFlushIntervalMS, m.RemoteWriteQueueCapacity)
		}
		if m.RemoteWriteTimeoutSeconds != 8 || m.RemoteWriteRetries != 0 || m.SelfMetricsIntervalSeconds != 30 {
			t.Fatalf("timeout/retries/self = (%d, %d, %d), want (8, 0, 30)", m.RemoteWriteTimeoutSeconds, m.RemoteWriteRetries, m.SelfMetricsIntervalSeconds)
		}
		if m.DynamicInterfaceDefaultRegex != "^pppoe-" || m.DynamicInterfaceMaxSeries != 1024 {
			t.Fatalf("dynamic = (%q, %d), want (^pppoe-, 1024)", m.DynamicInterfaceDefaultRegex, m.DynamicInterfaceMaxSeries)
		}
	})

	t.Run("partial monitoring block preserves defaults", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "config.yaml")
		contents := `
monitoring:
  victoria_metrics_url: "http://victoriametrics:8428/"
`
		if err := os.WriteFile(path, []byte(contents), 0o644); err != nil {
			t.Fatalf("WriteFile failed: %v", err)
		}

		cfg, err := Load(path)
		if err != nil {
			t.Fatalf("Load failed: %v", err)
		}
		m := cfg.Monitoring
		if m.VictoriaMetricsURL != "http://victoriametrics:8428" {
			t.Fatalf("VictoriaMetricsURL = %q, want http://victoriametrics:8428", m.VictoriaMetricsURL)
		}
		if !m.RemoteWriteEnabled || m.RemoteWriteBatchSize != 2000 || m.DynamicInterfaceMaxSeries != 256 || m.MetricsRetention != "90d" {
			t.Fatalf("omitted defaults were not preserved: %+v", m)
		}
		if !m.RemoteWriteActive() {
			t.Fatal("RemoteWriteActive() = false, want true")
		}
		if got := m.RemoteWriteEndpoint(); got != "http://victoriametrics:8428/api/v1/write" {
			t.Fatalf("RemoteWriteEndpoint() = %q", got)
		}
	})
}

func TestLoad_MonitoringPartialManagedJSONPreservesDefaults(t *testing.T) {
	clearMonitoringEnv(t)
	// Ensure no conflicting env vars leak into managed instance loading.
	for _, key := range []string{
		"THEIA_ENCRYPTION_KEY_ID", "THEIA_ENCRYPTION_KEYS", "THEIA_ENCRYPTION_KEY",
		"THEIA_SESSION_SECRET", "THEIA_METRICS_TOKEN",
	} {
		t.Setenv(key, "")
	}

	tests := []struct {
		name    string
		appJSON string
		wantVM  string
		wantMax int
	}{
		{
			name:    "legacy managed JSON without monitoring key",
			appJSON: `{"ListenAddr":":9091"}`,
			wantVM:  "",
			wantMax: 256,
		},
		{
			name:    "partial monitoring JSON preserves omitted defaults",
			appJSON: `{"monitoring":{"victoria_metrics_url":"http://vm.local:8428/","dynamic_interface_max_series":512}}`,
			wantVM:  "http://vm.local:8428",
			wantMax: 512,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			state, err := instance.Generate(time.Now())
			if err != nil {
				t.Fatalf("instance.Generate failed: %v", err)
			}
			state.ApplicationConfig = json.RawMessage(tt.appJSON)

			statePath := filepath.Join(t.TempDir(), "managed", "instance.json")
			if err := (instance.Store{Path: statePath}).Create(state); err != nil {
				t.Fatalf("Store.Create failed: %v", err)
			}
			t.Setenv("THEIA_INSTANCE_STATE", statePath)

			cfg, err := Load("/nonexistent-config.yaml")
			if err != nil {
				t.Fatalf("Load failed: %v", err)
			}
			if cfg.Monitoring.VictoriaMetricsURL != tt.wantVM {
				t.Fatalf("VictoriaMetricsURL = %q, want %q", cfg.Monitoring.VictoriaMetricsURL, tt.wantVM)
			}
			if cfg.Monitoring.DynamicInterfaceMaxSeries != tt.wantMax {
				t.Fatalf("DynamicInterfaceMaxSeries = %d, want %d", cfg.Monitoring.DynamicInterfaceMaxSeries, tt.wantMax)
			}
			if !cfg.Monitoring.RemoteWriteEnabled || cfg.Monitoring.RemoteWriteBatchSize != 2000 || cfg.Monitoring.MetricsRetention != "90d" {
				t.Fatalf("omitted defaults were not preserved: %+v", cfg.Monitoring)
			}
		})
	}
}

func TestLoad_MonitoringEnvOverridesAndExplicitEmptyClearing(t *testing.T) {
	clearMonitoringEnv(t)
	path := filepath.Join(t.TempDir(), "config.yaml")
	contents := `
monitoring:
  victoria_metrics_url: "http://from-yaml:8428"
  victoria_logs_url: "http://from-yaml:9428"
  dynamic_interface_default_regex: "^from-yaml-"
`
	if err := os.WriteFile(path, []byte(contents), 0o644); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}

	t.Run("explicit empty env clears YAML values", func(t *testing.T) {
		t.Setenv("THEIA_VICTORIAMETRICS_URL", "")
		t.Setenv("THEIA_VICTORIALOGS_URL", "")
		t.Setenv("THEIA_MONITORING_DYNAMIC_INTERFACE_DEFAULT_REGEX", "")

		cfg, err := Load(path)
		if err != nil {
			t.Fatalf("Load failed: %v", err)
		}
		if cfg.Monitoring.VictoriaMetricsURL != "" {
			t.Fatalf("VictoriaMetricsURL = %q, want empty", cfg.Monitoring.VictoriaMetricsURL)
		}
		if cfg.Monitoring.VictoriaLogsURL != "" {
			t.Fatalf("VictoriaLogsURL = %q, want empty", cfg.Monitoring.VictoriaLogsURL)
		}
		if cfg.Monitoring.DynamicInterfaceDefaultRegex != "" {
			t.Fatalf("DynamicInterfaceDefaultRegex = %q, want empty", cfg.Monitoring.DynamicInterfaceDefaultRegex)
		}
		if cfg.Monitoring.RemoteWriteActive() {
			t.Fatal("RemoteWriteActive() = true, want false after clearing URL")
		}
	})

	t.Run("all monitoring env vars override YAML and defaults", func(t *testing.T) {
		t.Setenv("THEIA_VICTORIAMETRICS_URL", "https://vm.env.local:8428/")
		t.Setenv("THEIA_VICTORIALOGS_URL", "https://vl.env.local:9428/")
		t.Setenv("THEIA_MONITORING_METRICS_RETENTION", "365d")
		t.Setenv("THEIA_MONITORING_LOGS_RETENTION", "14d")
		t.Setenv("THEIA_MONITORING_REMOTE_WRITE_ENABLED", "false")
		t.Setenv("THEIA_MONITORING_REMOTE_WRITE_BATCH_SIZE", "1000")
		t.Setenv("THEIA_MONITORING_REMOTE_WRITE_FLUSH_INTERVAL_MS", "3500")
		t.Setenv("THEIA_MONITORING_REMOTE_WRITE_QUEUE_CAPACITY", "25000")
		t.Setenv("THEIA_MONITORING_REMOTE_WRITE_TIMEOUT_SECONDS", "9")
		t.Setenv("THEIA_MONITORING_REMOTE_WRITE_RETRIES", "0")
		t.Setenv("THEIA_MONITORING_SELF_METRICS_INTERVAL_SECONDS", "60")
		t.Setenv("THEIA_MONITORING_DYNAMIC_INTERFACE_DEFAULT_REGEX", "^l2tp-")
		t.Setenv("THEIA_MONITORING_DYNAMIC_INTERFACE_MAX_SERIES", "4096")

		cfg, err := Load(path)
		if err != nil {
			t.Fatalf("Load failed: %v", err)
		}
		m := cfg.Monitoring
		if m.VictoriaMetricsURL != "https://vm.env.local:8428" {
			t.Fatalf("VictoriaMetricsURL = %q", m.VictoriaMetricsURL)
		}
		if m.VictoriaLogsURL != "https://vl.env.local:9428" {
			t.Fatalf("VictoriaLogsURL = %q", m.VictoriaLogsURL)
		}
		if m.MetricsRetention != "365d" || m.LogsRetention != "14d" {
			t.Fatalf("retentions = (%q, %q)", m.MetricsRetention, m.LogsRetention)
		}
		if m.RemoteWriteEnabled {
			t.Fatal("RemoteWriteEnabled = true, want false")
		}
		if m.RemoteWriteBatchSize != 1000 || m.RemoteWriteFlushIntervalMS != 3500 || m.RemoteWriteQueueCapacity != 25000 {
			t.Fatalf("batch/flush/queue = (%d, %d, %d)", m.RemoteWriteBatchSize, m.RemoteWriteFlushIntervalMS, m.RemoteWriteQueueCapacity)
		}
		if m.RemoteWriteTimeoutSeconds != 9 || m.RemoteWriteRetries != 0 || m.SelfMetricsIntervalSeconds != 60 {
			t.Fatalf("timeout/retries/self = (%d, %d, %d)", m.RemoteWriteTimeoutSeconds, m.RemoteWriteRetries, m.SelfMetricsIntervalSeconds)
		}
		if m.DynamicInterfaceDefaultRegex != "^l2tp-" || m.DynamicInterfaceMaxSeries != 4096 {
			t.Fatalf("dynamic = (%q, %d)", m.DynamicInterfaceDefaultRegex, m.DynamicInterfaceMaxSeries)
		}
	})
}

func TestLoad_RejectsInvalidMonitoringConfig(t *testing.T) {
	clearMonitoringEnv(t)
	t.Run("invalid env values", func(t *testing.T) {
		tests := []struct {
			name  string
			key   string
			value string
		}{
			{name: "vm url bad scheme", key: "THEIA_VICTORIAMETRICS_URL", value: "ftp://vm:8428"},
			{name: "vm url missing host", key: "THEIA_VICTORIAMETRICS_URL", value: "http://"},
			{name: "vm url empty hostname with port", key: "THEIA_VICTORIAMETRICS_URL", value: "http://:8428"},
			{name: "vm url with query", key: "THEIA_VICTORIAMETRICS_URL", value: "http://vm:8428?token=secret"},
			{name: "vm url with trailing query", key: "THEIA_VICTORIAMETRICS_URL", value: "http://vm:8428?"},
			{name: "vm url with fragment", key: "THEIA_VICTORIAMETRICS_URL", value: "http://vm:8428#frag"},
			{name: "vl url relative path", key: "THEIA_VICTORIALOGS_URL", value: "/logs"},
			{name: "vl url with query", key: "THEIA_VICTORIALOGS_URL", value: "http://vl:9428?key=val"},
			{name: "remote write enabled invalid bool", key: "THEIA_MONITORING_REMOTE_WRITE_ENABLED", value: "maybe"},
			{name: "batch size zero", key: "THEIA_MONITORING_REMOTE_WRITE_BATCH_SIZE", value: "0"},
			{name: "flush interval negative", key: "THEIA_MONITORING_REMOTE_WRITE_FLUSH_INTERVAL_MS", value: "-5"},
			{name: "queue capacity non integer", key: "THEIA_MONITORING_REMOTE_WRITE_QUEUE_CAPACITY", value: "abc"},
			{name: "timeout zero", key: "THEIA_MONITORING_REMOTE_WRITE_TIMEOUT_SECONDS", value: "0"},
			{name: "retries negative", key: "THEIA_MONITORING_REMOTE_WRITE_RETRIES", value: "-1"},
			{name: "self metrics interval zero", key: "THEIA_MONITORING_SELF_METRICS_INTERVAL_SECONDS", value: "0"},
			{name: "dynamic regex invalid syntax", key: "THEIA_MONITORING_DYNAMIC_INTERFACE_DEFAULT_REGEX", value: "[unclosed"},
			{name: "dynamic regex too long", key: "THEIA_MONITORING_DYNAMIC_INTERFACE_DEFAULT_REGEX", value: strings.Repeat("a", 257)},
			{name: "max series zero", key: "THEIA_MONITORING_DYNAMIC_INTERFACE_MAX_SERIES", value: "0"},
			{name: "max series above hard cap", key: "THEIA_MONITORING_DYNAMIC_INTERFACE_MAX_SERIES", value: "4097"},
		}

		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Setenv(tt.key, tt.value)
				if _, err := Load("/nonexistent-config.yaml"); err == nil {
					t.Fatalf("Load() error = nil, want rejection for %s=%q", tt.key, tt.value)
				}
			})
		}
	})

	t.Run("invalid YAML values", func(t *testing.T) {
		tests := []struct {
			name     string
			contents string
			want     string
		}{
			{
				name:     "invalid vm url",
				contents: "monitoring:\n  victoria_metrics_url: \"victoriametrics:8428\"\n",
				want:     "monitoring.victoria_metrics_url",
			},
			{
				name:     "negative retries",
				contents: "monitoring:\n  remote_write_retries: -2\n",
				want:     "monitoring.remote_write_retries",
			},
			{
				name:     "max series zero",
				contents: "monitoring:\n  dynamic_interface_max_series: 0\n",
				want:     "monitoring.dynamic_interface_max_series",
			},
			{
				name:     "max series above 4096",
				contents: "monitoring:\n  dynamic_interface_max_series: 5000\n",
				want:     "monitoring.dynamic_interface_max_series",
			},
			{
				name:     "invalid regex",
				contents: "monitoring:\n  dynamic_interface_default_regex: \"(\"\n",
				want:     "monitoring.dynamic_interface_default_regex",
			},
		}

		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				path := filepath.Join(t.TempDir(), "config.yaml")
				if err := os.WriteFile(path, []byte(tt.contents), 0o644); err != nil {
					t.Fatalf("WriteFile failed: %v", err)
				}
				_, err := Load(path)
				if err == nil {
					t.Fatalf("Load() error = nil, want %s rejection", tt.want)
				}
				if !strings.Contains(err.Error(), tt.want) {
					t.Fatalf("Load() error = %q, want %s", err.Error(), tt.want)
				}
			})
		}
	})
}

func TestMonitoringConfig_RemoteWriteHelpers(t *testing.T) {
	tests := []struct {
		name         string
		cfg          MonitoringConfig
		wantActive   bool
		wantEndpoint string
	}{
		{
			name:         "enabled with URL",
			cfg:          MonitoringConfig{RemoteWriteEnabled: true, VictoriaMetricsURL: "http://victoriametrics:8428"},
			wantActive:   true,
			wantEndpoint: "http://victoriametrics:8428/api/v1/write",
		},
		{
			name:         "enabled with trailing slashes and spaces",
			cfg:          MonitoringConfig{RemoteWriteEnabled: true, VictoriaMetricsURL: "  https://vm.example.com/prefix///  "},
			wantActive:   true,
			wantEndpoint: "https://vm.example.com/prefix/api/v1/write",
		},
		{
			name:         "disabled with URL still computes endpoint",
			cfg:          MonitoringConfig{RemoteWriteEnabled: false, VictoriaMetricsURL: "http://victoriametrics:8428"},
			wantActive:   false,
			wantEndpoint: "http://victoriametrics:8428/api/v1/write",
		},
		{
			name:         "enabled with empty or whitespace URL",
			cfg:          MonitoringConfig{RemoteWriteEnabled: true, VictoriaMetricsURL: "   "},
			wantActive:   false,
			wantEndpoint: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.cfg.RemoteWriteActive(); got != tt.wantActive {
				t.Fatalf("RemoteWriteActive() = %v, want %v", got, tt.wantActive)
			}
			if got := tt.cfg.RemoteWriteEndpoint(); got != tt.wantEndpoint {
				t.Fatalf("RemoteWriteEndpoint() = %q, want %q", got, tt.wantEndpoint)
			}
		})
	}
}
