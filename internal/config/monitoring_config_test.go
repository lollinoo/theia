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
		"THEIA_SYSLOG_ENABLED",
		"THEIA_SYSLOG_UDP_ADDR",
		"THEIA_SYSLOG_TCP_ADDR",
		"THEIA_SYSLOG_RECV_BUFFER_BYTES",
		"THEIA_SYSLOG_WORKERS",
		"THEIA_SYSLOG_QUEUE_CAPACITY",
		"THEIA_SYSLOG_RATE_LIMIT_PER_IP",
		"THEIA_SYSLOG_RATE_BURST_PER_IP",
		"THEIA_SYSLOG_UNKNOWN_IP_POLICY",
		"THEIA_SYSLOG_ALLOWED_CIDRS",
		"THEIA_MONITORING_APP_LOGS_ENABLED",
		"THEIA_MONITORING_LOGS_BATCH_SIZE",
		"THEIA_MONITORING_LOGS_FLUSH_INTERVAL_MS",
		"THEIA_MONITORING_LOGS_QUEUE_CAPACITY",
		"THEIA_MONITORING_LOGS_TIMEOUT_SECONDS",
		"THEIA_MONITORING_LOGS_RETRIES",
		"THEIA_ALERT_HISTORY_RETENTION_DAYS",
		"THEIA_ALERT_EVAL_INTERVAL_SECONDS",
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
	if !m.SyslogEnabled {
		t.Fatal("SyslogEnabled = false, want true")
	}
	if m.SyslogUDPAddr != ":5514" || m.SyslogTCPAddr != ":5514" {
		t.Fatalf("syslog addrs = (%q, %q), want (:5514, :5514)", m.SyslogUDPAddr, m.SyslogTCPAddr)
	}
	if m.SyslogRecvBufferBytes != 4194304 || m.SyslogWorkers != 4 || m.SyslogQueueCapacity != 16384 {
		t.Fatalf("syslog recv/workers/queue = (%d, %d, %d), want (4194304, 4, 16384)", m.SyslogRecvBufferBytes, m.SyslogWorkers, m.SyslogQueueCapacity)
	}
	if m.SyslogRateLimitPerIP != 200 || m.SyslogRateBurstPerIP != 500 {
		t.Fatalf("syslog rate/burst = (%d, %d), want (200, 500)", m.SyslogRateLimitPerIP, m.SyslogRateBurstPerIP)
	}
	if m.SyslogUnknownIPPolicy != "drop" || m.SyslogAllowedCIDRs != "" {
		t.Fatalf("syslog policy/cidrs = (%q, %q), want (drop, \"\")", m.SyslogUnknownIPPolicy, m.SyslogAllowedCIDRs)
	}
	if m.AppLogsToVictoriaLogs {
		t.Fatal("AppLogsToVictoriaLogs = true, want false")
	}
	if m.LogsBatchSize != 1000 || m.LogsFlushIntervalMS != 1000 || m.LogsQueueCapacity != 50000 {
		t.Fatalf("logs batch/flush/queue = (%d, %d, %d), want (1000, 1000, 50000)", m.LogsBatchSize, m.LogsFlushIntervalMS, m.LogsQueueCapacity)
	}
	if m.LogsTimeoutSeconds != 5 || m.LogsRetries != 3 {
		t.Fatalf("logs timeout/retries = (%d, %d), want (5, 3)", m.LogsTimeoutSeconds, m.LogsRetries)
	}
	if m.LogsWriterActive() {
		t.Fatal("LogsWriterActive() = true, want false when VictoriaLogsURL is empty")
	}
	if m.SyslogActive() {
		t.Fatal("SyslogActive() = true, want false when VictoriaLogsURL is empty")
	}
	if got := m.VictoriaLogsInsertEndpoint(); got != "" {
		t.Fatalf("VictoriaLogsInsertEndpoint() = %q, want empty", got)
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

func TestLoad_SyslogAndLogsFromYAMLAndEnv(t *testing.T) {
	clearMonitoringEnv(t)
	path := filepath.Join(t.TempDir(), "config.yaml")
	contents := `
monitoring:
  victoria_logs_url: "http://vl.local:9428/"
  syslog_enabled: false
  syslog_udp_addr: "127.0.0.1:15514"
  syslog_tcp_addr: "[::1]:15514"
  syslog_recv_buffer_bytes: 1048576
  syslog_workers: 8
  syslog_queue_capacity: 4096
  syslog_rate_limit_per_ip: 0
  syslog_rate_burst_per_ip: 0
  syslog_unknown_ip_policy: "ALLOWLIST"
  syslog_allowed_cidrs: "10.0.0.0/8, 192.168.1.0/24"
  app_logs_to_victorialogs: true
  logs_batch_size: 250
  logs_flush_interval_ms: 500
  logs_queue_capacity: 8000
  logs_timeout_seconds: 10
  logs_retries: 0
`
	if err := os.WriteFile(path, []byte(contents), 0o644); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}

	t.Run("YAML values", func(t *testing.T) {
		cfg, err := Load(path)
		if err != nil {
			t.Fatalf("Load failed: %v", err)
		}
		m := cfg.Monitoring
		if m.SyslogEnabled {
			t.Fatal("SyslogEnabled = true, want false")
		}
		if m.SyslogUDPAddr != "127.0.0.1:15514" || m.SyslogTCPAddr != "[::1]:15514" {
			t.Fatalf("syslog addrs = (%q, %q)", m.SyslogUDPAddr, m.SyslogTCPAddr)
		}
		if m.SyslogRecvBufferBytes != 1048576 || m.SyslogWorkers != 8 || m.SyslogQueueCapacity != 4096 {
			t.Fatalf("syslog recv/workers/queue = (%d, %d, %d)", m.SyslogRecvBufferBytes, m.SyslogWorkers, m.SyslogQueueCapacity)
		}
		if m.SyslogRateLimitPerIP != 0 || m.SyslogRateBurstPerIP != 0 {
			t.Fatalf("syslog rate/burst = (%d, %d)", m.SyslogRateLimitPerIP, m.SyslogRateBurstPerIP)
		}
		if m.SyslogUnknownIPPolicy != "allowlist" || m.SyslogAllowedCIDRs != "10.0.0.0/8, 192.168.1.0/24" {
			t.Fatalf("syslog policy/cidrs = (%q, %q)", m.SyslogUnknownIPPolicy, m.SyslogAllowedCIDRs)
		}
		if !m.AppLogsToVictoriaLogs {
			t.Fatal("AppLogsToVictoriaLogs = false, want true")
		}
		if m.LogsBatchSize != 250 || m.LogsFlushIntervalMS != 500 || m.LogsQueueCapacity != 8000 {
			t.Fatalf("logs batch/flush/queue = (%d, %d, %d)", m.LogsBatchSize, m.LogsFlushIntervalMS, m.LogsQueueCapacity)
		}
		if m.LogsTimeoutSeconds != 10 || m.LogsRetries != 0 {
			t.Fatalf("logs timeout/retries = (%d, %d)", m.LogsTimeoutSeconds, m.LogsRetries)
		}
		if !m.LogsWriterActive() || m.SyslogActive() {
			t.Fatalf("active flags = (logs=%v, syslog=%v), want (true, false)", m.LogsWriterActive(), m.SyslogActive())
		}
	})

	t.Run("env overrides and explicit empty clearing", func(t *testing.T) {
		t.Setenv("THEIA_SYSLOG_ENABLED", "true")
		t.Setenv("THEIA_SYSLOG_UDP_ADDR", "")
		t.Setenv("THEIA_SYSLOG_TCP_ADDR", "0.0.0.0:6514")
		t.Setenv("THEIA_SYSLOG_RECV_BUFFER_BYTES", "2097152")
		t.Setenv("THEIA_SYSLOG_WORKERS", "16")
		t.Setenv("THEIA_SYSLOG_QUEUE_CAPACITY", "32768")
		t.Setenv("THEIA_SYSLOG_RATE_LIMIT_PER_IP", "500")
		t.Setenv("THEIA_SYSLOG_RATE_BURST_PER_IP", "1000")
		t.Setenv("THEIA_SYSLOG_UNKNOWN_IP_POLICY", "drop")
		t.Setenv("THEIA_SYSLOG_ALLOWED_CIDRS", "")
		t.Setenv("THEIA_MONITORING_APP_LOGS_ENABLED", "false")
		t.Setenv("THEIA_MONITORING_LOGS_BATCH_SIZE", "2000")
		t.Setenv("THEIA_MONITORING_LOGS_FLUSH_INTERVAL_MS", "2500")
		t.Setenv("THEIA_MONITORING_LOGS_QUEUE_CAPACITY", "100000")
		t.Setenv("THEIA_MONITORING_LOGS_TIMEOUT_SECONDS", "12")
		t.Setenv("THEIA_MONITORING_LOGS_RETRIES", "5")

		cfg, err := Load(path)
		if err != nil {
			t.Fatalf("Load failed: %v", err)
		}
		m := cfg.Monitoring
		if !m.SyslogEnabled || m.SyslogUDPAddr != "" || m.SyslogTCPAddr != "0.0.0.0:6514" {
			t.Fatalf("syslog enabled/addrs = (%v, %q, %q)", m.SyslogEnabled, m.SyslogUDPAddr, m.SyslogTCPAddr)
		}
		if m.SyslogRecvBufferBytes != 2097152 || m.SyslogWorkers != 16 || m.SyslogQueueCapacity != 32768 {
			t.Fatalf("syslog recv/workers/queue = (%d, %d, %d)", m.SyslogRecvBufferBytes, m.SyslogWorkers, m.SyslogQueueCapacity)
		}
		if m.SyslogRateLimitPerIP != 500 || m.SyslogRateBurstPerIP != 1000 {
			t.Fatalf("syslog rate/burst = (%d, %d)", m.SyslogRateLimitPerIP, m.SyslogRateBurstPerIP)
		}
		if m.SyslogUnknownIPPolicy != "drop" || m.SyslogAllowedCIDRs != "" {
			t.Fatalf("syslog policy/cidrs = (%q, %q)", m.SyslogUnknownIPPolicy, m.SyslogAllowedCIDRs)
		}
		if m.AppLogsToVictoriaLogs {
			t.Fatal("AppLogsToVictoriaLogs = true, want false")
		}
		if m.LogsBatchSize != 2000 || m.LogsFlushIntervalMS != 2500 || m.LogsQueueCapacity != 100000 {
			t.Fatalf("logs batch/flush/queue = (%d, %d, %d)", m.LogsBatchSize, m.LogsFlushIntervalMS, m.LogsQueueCapacity)
		}
		if m.LogsTimeoutSeconds != 12 || m.LogsRetries != 5 {
			t.Fatalf("logs timeout/retries = (%d, %d)", m.LogsTimeoutSeconds, m.LogsRetries)
		}
		if !m.SyslogActive() {
			t.Fatal("SyslogActive() = false, want true with TCP addr set")
		}
	})
}

func TestLoad_RejectsInvalidSyslogAndLogsConfig(t *testing.T) {
	clearMonitoringEnv(t)
	tests := []struct {
		name  string
		key   string
		value string
	}{
		{name: "syslog enabled invalid bool", key: "THEIA_SYSLOG_ENABLED", value: "notabool"},
		{name: "syslog udp addr missing port", key: "THEIA_SYSLOG_UDP_ADDR", value: "127.0.0.1"},
		{name: "syslog udp addr out of range port", key: "THEIA_SYSLOG_UDP_ADDR", value: ":70000"},
		{name: "syslog tcp addr non-numeric port", key: "THEIA_SYSLOG_TCP_ADDR", value: ":syslog"},
		{name: "syslog recv buffer zero", key: "THEIA_SYSLOG_RECV_BUFFER_BYTES", value: "0"},
		{name: "syslog workers zero", key: "THEIA_SYSLOG_WORKERS", value: "0"},
		{name: "syslog workers above max", key: "THEIA_SYSLOG_WORKERS", value: "65"},
		{name: "syslog queue capacity zero", key: "THEIA_SYSLOG_QUEUE_CAPACITY", value: "0"},
		{name: "syslog rate limit negative", key: "THEIA_SYSLOG_RATE_LIMIT_PER_IP", value: "-1"},
		{name: "syslog rate burst negative", key: "THEIA_SYSLOG_RATE_BURST_PER_IP", value: "-1"},
		{name: "syslog unknown ip policy invalid", key: "THEIA_SYSLOG_UNKNOWN_IP_POLICY", value: "accept"},
		{name: "syslog allowed cidrs invalid prefix", key: "THEIA_SYSLOG_ALLOWED_CIDRS", value: "10.0.0.1"},
		{name: "syslog allowed cidrs empty segment", key: "THEIA_SYSLOG_ALLOWED_CIDRS", value: "10.0.0.0/8,"},
		{name: "app logs invalid bool", key: "THEIA_MONITORING_APP_LOGS_ENABLED", value: "nope"},
		{name: "logs batch size zero", key: "THEIA_MONITORING_LOGS_BATCH_SIZE", value: "0"},
		{name: "logs flush interval zero", key: "THEIA_MONITORING_LOGS_FLUSH_INTERVAL_MS", value: "0"},
		{name: "logs queue capacity zero", key: "THEIA_MONITORING_LOGS_QUEUE_CAPACITY", value: "0"},
		{name: "logs timeout zero", key: "THEIA_MONITORING_LOGS_TIMEOUT_SECONDS", value: "0"},
		{name: "logs retries negative", key: "THEIA_MONITORING_LOGS_RETRIES", value: "-1"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv(tt.key, tt.value)
			if _, err := Load("/nonexistent-config.yaml"); err == nil {
				t.Fatalf("Load() error = nil, want rejection for %s=%q", tt.key, tt.value)
			}
		})
	}
}

func TestMonitoringConfig_LogsAndSyslogHelpers(t *testing.T) {
	tests := []struct {
		name           string
		cfg            MonitoringConfig
		wantLogsActive bool
		wantSyslog     bool
		wantInsertURL  string
	}{
		{
			name: "configured with syslog enabled and UDP+TCP",
			cfg: MonitoringConfig{
				VictoriaLogsURL: "http://victorialogs:9428",
				SyslogEnabled:   true,
				SyslogUDPAddr:   ":5514",
				SyslogTCPAddr:   ":5514",
			},
			wantLogsActive: true,
			wantSyslog:     true,
			wantInsertURL:  "http://victorialogs:9428/insert/jsonline",
		},
		{
			name: "trailing slashes trimmed",
			cfg: MonitoringConfig{
				VictoriaLogsURL: "  https://vl.example.com/logs///  ",
				SyslogEnabled:   true,
				SyslogUDPAddr:   ":5514",
			},
			wantLogsActive: true,
			wantSyslog:     true,
			wantInsertURL:  "https://vl.example.com/logs/insert/jsonline",
		},
		{
			name: "syslog enabled but both addrs empty",
			cfg: MonitoringConfig{
				VictoriaLogsURL: "http://victorialogs:9428",
				SyslogEnabled:   true,
				SyslogUDPAddr:   "  ",
				SyslogTCPAddr:   "",
			},
			wantLogsActive: true,
			wantSyslog:     false,
			wantInsertURL:  "http://victorialogs:9428/insert/jsonline",
		},
		{
			name: "syslog disabled with URL",
			cfg: MonitoringConfig{
				VictoriaLogsURL: "http://victorialogs:9428",
				SyslogEnabled:   false,
				SyslogUDPAddr:   ":5514",
			},
			wantLogsActive: true,
			wantSyslog:     false,
			wantInsertURL:  "http://victorialogs:9428/insert/jsonline",
		},
		{
			name: "empty URL disables both",
			cfg: MonitoringConfig{
				VictoriaLogsURL: "   ",
				SyslogEnabled:   true,
				SyslogUDPAddr:   ":5514",
			},
			wantLogsActive: false,
			wantSyslog:     false,
			wantInsertURL:  "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.cfg.LogsWriterActive(); got != tt.wantLogsActive {
				t.Fatalf("LogsWriterActive() = %v, want %v", got, tt.wantLogsActive)
			}
			if got := tt.cfg.SyslogActive(); got != tt.wantSyslog {
				t.Fatalf("SyslogActive() = %v, want %v", got, tt.wantSyslog)
			}
			if got := tt.cfg.VictoriaLogsInsertEndpoint(); got != tt.wantInsertURL {
				t.Fatalf("VictoriaLogsInsertEndpoint() = %q, want %q", got, tt.wantInsertURL)
			}
		})
	}
}
