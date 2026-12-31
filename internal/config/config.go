package config

// This file defines config configuration loading, defaults, and validation behavior.

import (
	"encoding/json"
	"fmt"
	"log"
	"math"
	"net"
	"net/netip"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/lollinoo/theia/internal/crypto"
	"github.com/lollinoo/theia/internal/instance"
	"github.com/lollinoo/theia/internal/secretinput"
	"gopkg.in/yaml.v3"
)

const (
	maxInstanceBackupDurationSeconds = int64(math.MaxInt64 / int64(time.Second))

	defaultDynamicInterfaceRegex    = `(?is)^(<.*>|pppoe-.*|l2tp-.*|pptp-.*|sstp-.*|ovpn-.*)$`
	defaultDynamicInterfaceMaxLen   = 256
	defaultDynamicInterfaceMaxLimit = 256
	hardDynamicInterfaceMaxLimit    = 4096

	maxSyslogWorkers = 64

	defaultAlertHistoryRetentionDays = 90
	minAlertHistoryRetentionDays     = 1
	maxAlertHistoryRetentionDays     = 3650

	defaultAlertEvalIntervalSeconds = 15
	minAlertEvalIntervalSeconds     = 5
	maxAlertEvalIntervalSeconds     = 300
)

// Config holds bootstrap configuration loaded from YAML / environment.
// Runtime settings (Prometheus URL, polling interval, etc.) are stored
// in the primary database settings table and managed via the API.
type Config struct {
	InstanceStatePath           string `yaml:"instance_state"`
	instanceState               *instance.State
	ListenAddr                  string                      `yaml:"listen_addr"`
	DBDSN                       string                      `yaml:"db_dsn"`
	DBMaxOpenConns              int                         `yaml:"db_max_open_conns"`
	DBMaxIdleConns              int                         `yaml:"db_max_idle_conns"`
	DataDir                     string                      `yaml:"data_dir"`
	LogLevel                    string                      `yaml:"log_level"`
	BridgeBinariesDir           string                      `yaml:"bridge_binaries_dir"`
	DeploymentEnv               string                      `yaml:"deployment_env"`
	SessionSecret               string                      `yaml:"session_secret"`
	SessionTTLMinutes           int                         `yaml:"session_ttl_minutes"`
	PasswordResetTTLMinutes     int                         `yaml:"password_reset_ttl_minutes"`
	MetricsToken                string                      `yaml:"metrics_token"`
	AllowedOrigins              []string                    `yaml:"allowed_origins"`
	RestoreArchiveLimits        RestoreArchiveLimits        `yaml:"restore_archive_limits"`
	InstanceBackupArchiveLimits InstanceBackupArchiveLimits `yaml:"instance_backup_archive_limits"`
	BulkDownloadLimits          BulkDownloadLimits          `yaml:"bulk_download_limits"`
	Monitoring                  MonitoringConfig            `yaml:"monitoring" json:"monitoring,omitempty"`
}

// MonitoringConfig holds native monitoring storage endpoints, async remote_write
// tuning, self-metrics push cadence, and dynamic interface cardinality guardrails.
type MonitoringConfig struct {
	VictoriaMetricsURL           string `yaml:"victoria_metrics_url" json:"victoria_metrics_url,omitempty"`
	VictoriaLogsURL              string `yaml:"victoria_logs_url" json:"victoria_logs_url,omitempty"`
	MetricsRetention             string `yaml:"metrics_retention" json:"metrics_retention,omitempty"`
	LogsRetention                string `yaml:"logs_retention" json:"logs_retention,omitempty"`
	RemoteWriteEnabled           bool   `yaml:"remote_write_enabled" json:"remote_write_enabled"`
	RemoteWriteBatchSize         int    `yaml:"remote_write_batch_size" json:"remote_write_batch_size,omitempty"`
	RemoteWriteFlushIntervalMS   int    `yaml:"remote_write_flush_interval_ms" json:"remote_write_flush_interval_ms,omitempty"`
	RemoteWriteQueueCapacity     int    `yaml:"remote_write_queue_capacity" json:"remote_write_queue_capacity,omitempty"`
	RemoteWriteTimeoutSeconds    int    `yaml:"remote_write_timeout_seconds" json:"remote_write_timeout_seconds,omitempty"`
	RemoteWriteRetries           int    `yaml:"remote_write_retries" json:"remote_write_retries"`
	SelfMetricsIntervalSeconds   int    `yaml:"self_metrics_interval_seconds" json:"self_metrics_interval_seconds,omitempty"`
	DynamicInterfaceDefaultRegex string `yaml:"dynamic_interface_default_regex" json:"dynamic_interface_default_regex,omitempty"`
	DynamicInterfaceMaxSeries    int    `yaml:"dynamic_interface_max_series" json:"dynamic_interface_max_series,omitempty"`
	SyslogEnabled                bool   `yaml:"syslog_enabled" json:"syslog_enabled"`
	SyslogUDPAddr                string `yaml:"syslog_udp_addr" json:"syslog_udp_addr,omitempty"`
	SyslogTCPAddr                string `yaml:"syslog_tcp_addr" json:"syslog_tcp_addr,omitempty"`
	SyslogRecvBufferBytes        int    `yaml:"syslog_recv_buffer_bytes" json:"syslog_recv_buffer_bytes,omitempty"`
	SyslogWorkers                int    `yaml:"syslog_workers" json:"syslog_workers,omitempty"`
	SyslogQueueCapacity          int    `yaml:"syslog_queue_capacity" json:"syslog_queue_capacity,omitempty"`
	SyslogRateLimitPerIP         int    `yaml:"syslog_rate_limit_per_ip" json:"syslog_rate_limit_per_ip"`
	SyslogRateBurstPerIP         int    `yaml:"syslog_rate_burst_per_ip" json:"syslog_rate_burst_per_ip"`
	SyslogUnknownIPPolicy        string `yaml:"syslog_unknown_ip_policy" json:"syslog_unknown_ip_policy,omitempty"`
	SyslogAllowedCIDRs           string `yaml:"syslog_allowed_cidrs" json:"syslog_allowed_cidrs,omitempty"`
	AppLogsToVictoriaLogs        bool   `yaml:"app_logs_to_victorialogs" json:"app_logs_to_victorialogs"`
	LogsBatchSize                int    `yaml:"logs_batch_size" json:"logs_batch_size,omitempty"`
	LogsFlushIntervalMS          int    `yaml:"logs_flush_interval_ms" json:"logs_flush_interval_ms,omitempty"`
	LogsQueueCapacity            int    `yaml:"logs_queue_capacity" json:"logs_queue_capacity,omitempty"`
	LogsTimeoutSeconds           int    `yaml:"logs_timeout_seconds" json:"logs_timeout_seconds,omitempty"`
	LogsRetries                  int    `yaml:"logs_retries" json:"logs_retries"`
	AlertHistoryRetentionDays    int    `yaml:"alert_history_retention_days" json:"alert_history_retention_days,omitempty"`
	AlertEvalIntervalSeconds     int    `yaml:"alert_eval_interval_seconds" json:"alert_eval_interval_seconds,omitempty"`
}

// RemoteWriteActive reports whether native remote_write ingestion should start.
func (m MonitoringConfig) RemoteWriteActive() bool {
	return m.RemoteWriteEnabled && strings.TrimSpace(m.VictoriaMetricsURL) != ""
}

// RemoteWriteEndpoint returns the VictoriaMetrics Prometheus remote_write URL, or "" if unset.
func (m MonitoringConfig) RemoteWriteEndpoint() string {
	base := strings.TrimRight(strings.TrimSpace(m.VictoriaMetricsURL), "/")
	if base == "" {
		return ""
	}
	return base + "/api/v1/write"
}

// LogsWriterActive reports whether the VictoriaLogs batch writer should start.
func (m MonitoringConfig) LogsWriterActive() bool {
	return strings.TrimSpace(m.VictoriaLogsURL) != ""
}

// SyslogActive reports whether the native UDP/TCP syslog receiver should start.
func (m MonitoringConfig) SyslogActive() bool {
	if !m.SyslogEnabled || !m.LogsWriterActive() {
		return false
	}
	return strings.TrimSpace(m.SyslogUDPAddr) != "" || strings.TrimSpace(m.SyslogTCPAddr) != ""
}

// VictoriaLogsInsertEndpoint returns the VictoriaLogs JSONLine ingestion URL, or "" if unset.
func (m MonitoringConfig) VictoriaLogsInsertEndpoint() string {
	base := strings.TrimRight(strings.TrimSpace(m.VictoriaLogsURL), "/")
	if base == "" {
		return ""
	}
	return base + "/insert/jsonline"
}

// RestoreArchiveLimits holds defensive quotas for uploaded restore archives.
type RestoreArchiveLimits struct {
	MaxCompressedBytes int64 `yaml:"max_compressed_bytes"`
	MaxTotalBytes      int64 `yaml:"max_total_bytes"`
	MaxEntryBytes      int64 `yaml:"max_entry_bytes"`
	MaxFileEntries     int   `yaml:"max_file_entries"`
}

// InstanceBackupArchiveLimits holds defensive quotas for instance backup archive creation.
type InstanceBackupArchiveLimits struct {
	MaxTotalBytes      int64 `yaml:"max_total_bytes"`
	MaxEntryBytes      int64 `yaml:"max_entry_bytes"`
	MaxFileEntries     int   `yaml:"max_file_entries"`
	MaxDurationSeconds int   `yaml:"max_duration_seconds"`
}

// BulkDownloadLimits holds defensive quotas for one bulk backup download request.
type BulkDownloadLimits struct {
	MaxDevices            int   `yaml:"max_devices"`
	MaxFiles              int   `yaml:"max_files"`
	MaxBytes              int64 `yaml:"max_bytes"`
	MaxConcurrentPerActor int   `yaml:"max_concurrent_per_actor"`
	MaxConcurrentGlobal   int   `yaml:"max_concurrent_global"`
}

// defaults returns a Config with sensible default values.
func defaults() *Config {
	return &Config{
		ListenAddr:     ":8080",
		DBMaxOpenConns: 16,
		DBMaxIdleConns: 8,
		DataDir:        "./data",
		LogLevel:       "info",
		DeploymentEnv:  "development",
		RestoreArchiveLimits: RestoreArchiveLimits{
			MaxCompressedBytes: 256 << 20,
			MaxTotalBytes:      1 << 30,
			MaxEntryBytes:      512 << 20,
			MaxFileEntries:     25000,
		},
		InstanceBackupArchiveLimits: InstanceBackupArchiveLimits{
			MaxTotalBytes:      2 << 30,
			MaxEntryBytes:      1 << 30,
			MaxFileEntries:     50000,
			MaxDurationSeconds: 30 * 60,
		},
		BulkDownloadLimits: BulkDownloadLimits{
			MaxDevices:            100,
			MaxFiles:              500,
			MaxBytes:              512 << 20,
			MaxConcurrentPerActor: 1,
			MaxConcurrentGlobal:   4,
		},
		Monitoring: MonitoringConfig{
			MetricsRetention:             "90d",
			LogsRetention:                "90d",
			RemoteWriteEnabled:           true,
			RemoteWriteBatchSize:         2000,
			RemoteWriteFlushIntervalMS:   2000,
			RemoteWriteQueueCapacity:     100000,
			RemoteWriteTimeoutSeconds:    5,
			RemoteWriteRetries:           3,
			SelfMetricsIntervalSeconds:   15,
			DynamicInterfaceDefaultRegex: defaultDynamicInterfaceRegex,
			DynamicInterfaceMaxSeries:    defaultDynamicInterfaceMaxLimit,
			SyslogEnabled:                true,
			SyslogUDPAddr:                ":5514",
			SyslogTCPAddr:                ":5514",
			SyslogRecvBufferBytes:        4 << 20,
			SyslogWorkers:                4,
			SyslogQueueCapacity:          16384,
			SyslogRateLimitPerIP:         200,
			SyslogRateBurstPerIP:         500,
			SyslogUnknownIPPolicy:        "drop",
			SyslogAllowedCIDRs:           "",
			AppLogsToVictoriaLogs:        false,
			LogsBatchSize:                1000,
			LogsFlushIntervalMS:          1000,
			LogsQueueCapacity:            50000,
			LogsTimeoutSeconds:           5,
			LogsRetries:                  3,
			AlertHistoryRetentionDays:    defaultAlertHistoryRetentionDays,
			AlertEvalIntervalSeconds:     defaultAlertEvalIntervalSeconds,
		},
	}
}

// Load reads configuration from a YAML file and then applies environment
// variable overrides. Environment variables take precedence over the file.
//
// Supported env vars:
//   - THEIA_LISTEN_ADDR
//   - THEIA_DB_DSN
//   - THEIA_DB_MAX_OPEN_CONNS
//   - THEIA_DB_MAX_IDLE_CONNS
//   - THEIA_DATA_DIR
//   - THEIA_LOG_LEVEL
//   - THEIA_BRIDGE_BINARIES_DIR
//   - THEIA_DEPLOYMENT_ENV
//   - THEIA_SESSION_SECRET
//   - THEIA_SESSION_TTL_MINUTES
//   - THEIA_PASSWORD_RESET_TTL_MINUTES
//   - THEIA_METRICS_TOKEN
//   - THEIA_ALLOWED_ORIGINS
//   - THEIA_RESTORE_MAX_COMPRESSED_BYTES
//   - THEIA_RESTORE_MAX_TOTAL_BYTES
//   - THEIA_RESTORE_MAX_ENTRY_BYTES
//   - THEIA_RESTORE_MAX_FILE_ENTRIES
//   - THEIA_INSTANCE_BACKUP_MAX_TOTAL_BYTES
//   - THEIA_INSTANCE_BACKUP_MAX_ENTRY_BYTES
//   - THEIA_INSTANCE_BACKUP_MAX_FILE_ENTRIES
//   - THEIA_INSTANCE_BACKUP_MAX_DURATION_SECONDS
//   - THEIA_BULK_DOWNLOAD_MAX_DEVICES
//   - THEIA_BULK_DOWNLOAD_MAX_FILES
//   - THEIA_BULK_DOWNLOAD_MAX_BYTES
//   - THEIA_BULK_DOWNLOAD_MAX_CONCURRENT_PER_ACTOR
//   - THEIA_BULK_DOWNLOAD_MAX_CONCURRENT_GLOBAL
func Load(path string) (*Config, error) {
	cfg := defaults()
	// Decode deprecated quotas only to report their presence; persistent runs do not use them.
	fileConfig := struct {
		*Config          `yaml:",inline"`
		BulkBackupLimits any `yaml:"bulk_backup_limits"`
	}{Config: cfg}

	data, err := os.ReadFile(path)
	if err != nil {
		if !os.IsNotExist(err) {
			return nil, fmt.Errorf("reading config file: %w", err)
		}
		// Config file not found — proceed with defaults + env overrides
	} else {
		if err := yaml.Unmarshal(data, &fileConfig); err != nil {
			return nil, fmt.Errorf("parsing config file: %w", err)
		}
	}

	managedPath := cfg.InstanceStatePath
	if value := os.Getenv("THEIA_INSTANCE_STATE"); value != "" {
		managedPath = value
	}
	if managedPath != "" {
		state, err := (instance.Store{Path: managedPath}).Load()
		if err != nil {
			return nil, fmt.Errorf("load managed instance: %w", err)
		}
		if len(state.ApplicationConfig) > 0 {
			if err := json.Unmarshal(state.ApplicationConfig, cfg); err != nil {
				return nil, fmt.Errorf("invalid imported application configuration")
			}
			cfg.InstanceStatePath = managedPath
		}
	}
	// Environment variable overrides
	if v := os.Getenv("THEIA_LISTEN_ADDR"); v != "" {
		cfg.ListenAddr = v
	}
	if v := os.Getenv("THEIA_DB_DSN"); v != "" {
		cfg.DBDSN = v
	}
	if v := os.Getenv("THEIA_INSTANCE_STATE"); v != "" {
		cfg.InstanceStatePath = v
	}
	if v := os.Getenv("THEIA_DB_MAX_OPEN_CONNS"); v != "" {
		parsed, err := parsePositiveEnvInt("THEIA_DB_MAX_OPEN_CONNS", v)
		if err != nil {
			return nil, err
		}
		cfg.DBMaxOpenConns = parsed
	}
	if v := os.Getenv("THEIA_DB_MAX_IDLE_CONNS"); v != "" {
		parsed, err := parseNonNegativeEnvInt("THEIA_DB_MAX_IDLE_CONNS", v)
		if err != nil {
			return nil, err
		}
		cfg.DBMaxIdleConns = parsed
	}

	if v := os.Getenv("THEIA_DATA_DIR"); v != "" {
		cfg.DataDir = v
	}
	if v := os.Getenv("THEIA_LOG_LEVEL"); v != "" {
		cfg.LogLevel = v
	}
	if v := os.Getenv("THEIA_BRIDGE_BINARIES_DIR"); v != "" {
		cfg.BridgeBinariesDir = v
	}
	if v := os.Getenv("THEIA_DEPLOYMENT_ENV"); v != "" {
		cfg.DeploymentEnv = v
	}
	if v := os.Getenv("THEIA_SESSION_SECRET"); v != "" {
		cfg.SessionSecret = v
	}
	if v := os.Getenv("THEIA_SESSION_TTL_MINUTES"); v != "" {
		minutes, err := parseNonNegativeEnvInt("THEIA_SESSION_TTL_MINUTES", v)
		if err != nil {
			return nil, err
		}
		cfg.SessionTTLMinutes = minutes
	}
	if v := os.Getenv("THEIA_PASSWORD_RESET_TTL_MINUTES"); v != "" {
		minutes, err := parseNonNegativeEnvInt("THEIA_PASSWORD_RESET_TTL_MINUTES", v)
		if err != nil {
			return nil, err
		}
		cfg.PasswordResetTTLMinutes = minutes
	}
	if v := os.Getenv("THEIA_METRICS_TOKEN"); v != "" {
		cfg.MetricsToken = v
	}
	if v := os.Getenv("THEIA_ALLOWED_ORIGINS"); v != "" {
		cfg.AllowedOrigins = splitAllowedOrigins(v)
	}
	for _, field := range []struct {
		name   string
		target *string
	}{
		{"THEIA_DB_DSN", &cfg.DBDSN}, {"THEIA_SESSION_SECRET", &cfg.SessionSecret}, {"THEIA_METRICS_TOKEN", &cfg.MetricsToken},
	} {
		value, err := secretinput.Read(field.name)
		if err != nil {
			return nil, err
		}
		if value != "" {
			*field.target = value
		}
	}
	if cfg.InstanceStatePath != "" {
		state, err := (instance.Store{Path: cfg.InstanceStatePath}).Load()
		if err != nil {
			return nil, fmt.Errorf("load managed instance: %w", err)
		}
		for _, name := range []string{"THEIA_ENCRYPTION_KEY_ID", "THEIA_ENCRYPTION_KEYS", "THEIA_ENCRYPTION_KEY", "THEIA_SESSION_SECRET", "THEIA_METRICS_TOKEN"} {
			if os.Getenv(name) != "" || os.Getenv(name+"_FILE") != "" {
				return nil, fmt.Errorf("%s conflicts with managed instance state", name)
			}
		}
		if cfg.SessionSecret != "" || cfg.MetricsToken != "" {
			return nil, fmt.Errorf("session and metrics secrets must come from managed instance state")
		}
		cfg.instanceState = state
		cfg.SessionSecret, cfg.MetricsToken = state.SessionSecret, state.MetricsToken
		if cfg.DBDSN == "" {
			cfg.DBDSN = state.DBDSN
		}
	} else if strings.TrimSpace(cfg.DBDSN) == "" {
		derivedDSN, err := derivePostgresDSNFromEnv()
		if err != nil {
			return nil, err
		}
		cfg.DBDSN = derivedDSN
	}
	if cfg.DBMaxOpenConns <= 0 {
		return nil, fmt.Errorf("db_max_open_conns must be positive")
	}
	if cfg.DBMaxIdleConns < 0 || cfg.DBMaxIdleConns > cfg.DBMaxOpenConns {
		return nil, fmt.Errorf("db_max_idle_conns must be between zero and db_max_open_conns")
	}

	if err := applyArchiveLimitEnv(cfg); err != nil {
		return nil, err
	}
	if err := applyBulkLimitEnv(cfg); err != nil {
		return nil, err
	}
	if err := applyMonitoringEnv(cfg); err != nil {
		return nil, err
	}
	if err := validateArchiveLimits(cfg); err != nil {
		return nil, err
	}
	if err := validateBulkLimits(cfg); err != nil {
		return nil, err
	}
	if err := validateMonitoringConfig(cfg); err != nil {
		return nil, err
	}
	if err := normalizeDeploymentEnv(cfg); err != nil {
		return nil, err
	}

	if fileConfig.BulkBackupLimits != nil || os.Getenv("THEIA_BULK_BACKUP_MAX_DEVICES") != "" || os.Getenv("THEIA_BULK_BACKUP_MAX_QUEUED_JOBS") != "" {
		log.Print("Warning: bulk_backup_limits and THEIA_BULK_BACKUP_MAX_* are deprecated and ignored; persistent bulk backup runs use bounded batches")
	}
	return cfg, nil
}

// CredentialKeyring resolves managed state, environment keys, or the persistent auto-generated keyring in DataDir.
func (cfg *Config) CredentialKeyring() (*crypto.Keyring, error) {
	if cfg.instanceState != nil {
		return cfg.instanceState.Keyring()
	}
	return crypto.LoadOrGenerateKeyring(cfg.DataDir)
}

// InstanceID exposes only the public identifier used by the maintenance receipt.
func (cfg *Config) InstanceID() string {
	if cfg.instanceState == nil {
		return ""
	}
	return cfg.instanceState.InstanceID
}

func normalizeDeploymentEnv(cfg *Config) error {
	normalized := strings.ToLower(strings.TrimSpace(cfg.DeploymentEnv))
	if normalized == "" {
		normalized = "development"
	}
	switch normalized {
	case "development", "staging", "production":
		cfg.DeploymentEnv = normalized
		return nil
	default:
		return fmt.Errorf("deployment_env must be one of development, staging, production")
	}
}

func parseNonNegativeEnvInt(key, value string) (int, error) {
	minutes, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil {
		return 0, fmt.Errorf("parsing %s: %w", key, err)
	}
	if minutes < 0 {
		return 0, fmt.Errorf("parsing %s: value must be non-negative", key)
	}
	return minutes, nil
}

func applyArchiveLimitEnv(cfg *Config) error {
	if v := os.Getenv("THEIA_RESTORE_MAX_COMPRESSED_BYTES"); v != "" {
		parsed, err := parsePositiveEnvInt64("THEIA_RESTORE_MAX_COMPRESSED_BYTES", v)
		if err != nil {
			return err
		}
		cfg.RestoreArchiveLimits.MaxCompressedBytes = parsed
	}
	if v := os.Getenv("THEIA_RESTORE_MAX_TOTAL_BYTES"); v != "" {
		parsed, err := parsePositiveEnvInt64("THEIA_RESTORE_MAX_TOTAL_BYTES", v)
		if err != nil {
			return err
		}
		cfg.RestoreArchiveLimits.MaxTotalBytes = parsed
	}
	if v := os.Getenv("THEIA_RESTORE_MAX_ENTRY_BYTES"); v != "" {
		parsed, err := parsePositiveEnvInt64("THEIA_RESTORE_MAX_ENTRY_BYTES", v)
		if err != nil {
			return err
		}
		cfg.RestoreArchiveLimits.MaxEntryBytes = parsed
	}
	if v := os.Getenv("THEIA_RESTORE_MAX_FILE_ENTRIES"); v != "" {
		parsed, err := parsePositiveEnvInt("THEIA_RESTORE_MAX_FILE_ENTRIES", v)
		if err != nil {
			return err
		}
		cfg.RestoreArchiveLimits.MaxFileEntries = parsed
	}
	if v := os.Getenv("THEIA_INSTANCE_BACKUP_MAX_TOTAL_BYTES"); v != "" {
		parsed, err := parsePositiveEnvInt64("THEIA_INSTANCE_BACKUP_MAX_TOTAL_BYTES", v)
		if err != nil {
			return err
		}
		cfg.InstanceBackupArchiveLimits.MaxTotalBytes = parsed
	}
	if v := os.Getenv("THEIA_INSTANCE_BACKUP_MAX_ENTRY_BYTES"); v != "" {
		parsed, err := parsePositiveEnvInt64("THEIA_INSTANCE_BACKUP_MAX_ENTRY_BYTES", v)
		if err != nil {
			return err
		}
		cfg.InstanceBackupArchiveLimits.MaxEntryBytes = parsed
	}
	if v := os.Getenv("THEIA_INSTANCE_BACKUP_MAX_FILE_ENTRIES"); v != "" {
		parsed, err := parsePositiveEnvInt("THEIA_INSTANCE_BACKUP_MAX_FILE_ENTRIES", v)
		if err != nil {
			return err
		}
		cfg.InstanceBackupArchiveLimits.MaxFileEntries = parsed
	}
	if v := os.Getenv("THEIA_INSTANCE_BACKUP_MAX_DURATION_SECONDS"); v != "" {
		parsed, err := parsePositiveEnvDurationSeconds("THEIA_INSTANCE_BACKUP_MAX_DURATION_SECONDS", v)
		if err != nil {
			return err
		}
		cfg.InstanceBackupArchiveLimits.MaxDurationSeconds = parsed
	}
	return nil
}

func applyBulkLimitEnv(cfg *Config) error {
	if v := os.Getenv("THEIA_BULK_DOWNLOAD_MAX_DEVICES"); v != "" {
		parsed, err := parsePositiveEnvInt("THEIA_BULK_DOWNLOAD_MAX_DEVICES", v)
		if err != nil {
			return err
		}
		cfg.BulkDownloadLimits.MaxDevices = parsed
	}
	if v := os.Getenv("THEIA_BULK_DOWNLOAD_MAX_FILES"); v != "" {
		parsed, err := parsePositiveEnvInt("THEIA_BULK_DOWNLOAD_MAX_FILES", v)
		if err != nil {
			return err
		}
		cfg.BulkDownloadLimits.MaxFiles = parsed
	}
	if v := os.Getenv("THEIA_BULK_DOWNLOAD_MAX_BYTES"); v != "" {
		parsed, err := parsePositiveEnvInt64("THEIA_BULK_DOWNLOAD_MAX_BYTES", v)
		if err != nil {
			return err
		}
		cfg.BulkDownloadLimits.MaxBytes = parsed
	}
	if v := os.Getenv("THEIA_BULK_DOWNLOAD_MAX_CONCURRENT_PER_ACTOR"); v != "" {
		parsed, err := parsePositiveEnvInt("THEIA_BULK_DOWNLOAD_MAX_CONCURRENT_PER_ACTOR", v)
		if err != nil {
			return err
		}
		cfg.BulkDownloadLimits.MaxConcurrentPerActor = parsed
	}
	if v := os.Getenv("THEIA_BULK_DOWNLOAD_MAX_CONCURRENT_GLOBAL"); v != "" {
		parsed, err := parsePositiveEnvInt("THEIA_BULK_DOWNLOAD_MAX_CONCURRENT_GLOBAL", v)
		if err != nil {
			return err
		}
		cfg.BulkDownloadLimits.MaxConcurrentGlobal = parsed
	}
	return nil
}

func parsePositiveEnvInt64(key, value string) (int64, error) {
	parsed, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
	if err != nil {
		return 0, fmt.Errorf("parsing %s: %w", key, err)
	}
	if parsed <= 0 {
		return 0, fmt.Errorf("parsing %s: value must be positive", key)
	}
	return parsed, nil
}

func parsePositiveEnvInt(key, value string) (int, error) {
	parsed, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil {
		return 0, fmt.Errorf("parsing %s: %w", key, err)
	}
	if parsed <= 0 {
		return 0, fmt.Errorf("parsing %s: value must be positive", key)
	}
	return parsed, nil
}

func parsePositiveEnvDurationSeconds(key, value string) (int, error) {
	parsed, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
	if err != nil {
		return 0, fmt.Errorf("parsing %s: %w", key, err)
	}
	if parsed <= 0 {
		return 0, fmt.Errorf("parsing %s: value must be positive", key)
	}
	if parsed > maxInstanceBackupDurationSeconds || parsed > int64(math.MaxInt) {
		return 0, fmt.Errorf("parsing %s: value exceeds maximum supported duration", key)
	}
	return int(parsed), nil
}

func validateArchiveLimits(cfg *Config) error {
	if err := validatePositiveInt64("restore_archive_limits.max_compressed_bytes", cfg.RestoreArchiveLimits.MaxCompressedBytes); err != nil {
		return err
	}
	if err := validatePositiveInt64("restore_archive_limits.max_total_bytes", cfg.RestoreArchiveLimits.MaxTotalBytes); err != nil {
		return err
	}
	if err := validatePositiveInt64("restore_archive_limits.max_entry_bytes", cfg.RestoreArchiveLimits.MaxEntryBytes); err != nil {
		return err
	}
	if err := validatePositiveInt("restore_archive_limits.max_file_entries", cfg.RestoreArchiveLimits.MaxFileEntries); err != nil {
		return err
	}
	if err := validatePositiveInt64("instance_backup_archive_limits.max_total_bytes", cfg.InstanceBackupArchiveLimits.MaxTotalBytes); err != nil {
		return err
	}
	if err := validatePositiveInt64("instance_backup_archive_limits.max_entry_bytes", cfg.InstanceBackupArchiveLimits.MaxEntryBytes); err != nil {
		return err
	}
	if err := validatePositiveInt("instance_backup_archive_limits.max_file_entries", cfg.InstanceBackupArchiveLimits.MaxFileEntries); err != nil {
		return err
	}
	if err := validatePositiveInt("instance_backup_archive_limits.max_duration_seconds", cfg.InstanceBackupArchiveLimits.MaxDurationSeconds); err != nil {
		return err
	}
	if int64(cfg.InstanceBackupArchiveLimits.MaxDurationSeconds) > maxInstanceBackupDurationSeconds {
		return fmt.Errorf("instance_backup_archive_limits.max_duration_seconds exceeds maximum supported duration")
	}
	return nil
}

func validateBulkLimits(cfg *Config) error {
	if err := validatePositiveInt("bulk_download_limits.max_devices", cfg.BulkDownloadLimits.MaxDevices); err != nil {
		return err
	}
	if err := validatePositiveInt("bulk_download_limits.max_files", cfg.BulkDownloadLimits.MaxFiles); err != nil {
		return err
	}
	if err := validatePositiveInt64("bulk_download_limits.max_bytes", cfg.BulkDownloadLimits.MaxBytes); err != nil {
		return err
	}
	if err := validatePositiveInt("bulk_download_limits.max_concurrent_per_actor", cfg.BulkDownloadLimits.MaxConcurrentPerActor); err != nil {
		return err
	}
	if err := validatePositiveInt("bulk_download_limits.max_concurrent_global", cfg.BulkDownloadLimits.MaxConcurrentGlobal); err != nil {
		return err
	}
	if cfg.BulkDownloadLimits.MaxConcurrentGlobal == math.MaxInt {
		return fmt.Errorf("bulk_download_limits.max_concurrent_global must leave room for one lease probe connection")
	}
	return nil
}

func validatePositiveInt64(name string, value int64) error {
	if value <= 0 {
		return fmt.Errorf("%s must be positive", name)
	}
	return nil
}

func validatePositiveInt(name string, value int) error {
	if value <= 0 {
		return fmt.Errorf("%s must be positive", name)
	}
	return nil
}

func applyMonitoringEnv(cfg *Config) error {
	if v, ok := os.LookupEnv("THEIA_VICTORIAMETRICS_URL"); ok {
		cfg.Monitoring.VictoriaMetricsURL = strings.TrimSpace(v)
	}
	if v, ok := os.LookupEnv("THEIA_VICTORIALOGS_URL"); ok {
		cfg.Monitoring.VictoriaLogsURL = strings.TrimSpace(v)
	}
	if v := strings.TrimSpace(os.Getenv("THEIA_MONITORING_METRICS_RETENTION")); v != "" {
		cfg.Monitoring.MetricsRetention = v
	}
	if v := strings.TrimSpace(os.Getenv("THEIA_MONITORING_LOGS_RETENTION")); v != "" {
		cfg.Monitoring.LogsRetention = v
	}
	if v := strings.TrimSpace(os.Getenv("THEIA_MONITORING_REMOTE_WRITE_ENABLED")); v != "" {
		parsed, err := strconv.ParseBool(v)
		if err != nil {
			return fmt.Errorf("parsing THEIA_MONITORING_REMOTE_WRITE_ENABLED: %w", err)
		}
		cfg.Monitoring.RemoteWriteEnabled = parsed
	}
	if v := os.Getenv("THEIA_MONITORING_REMOTE_WRITE_BATCH_SIZE"); v != "" {
		parsed, err := parsePositiveEnvInt("THEIA_MONITORING_REMOTE_WRITE_BATCH_SIZE", v)
		if err != nil {
			return err
		}
		cfg.Monitoring.RemoteWriteBatchSize = parsed
	}
	if v := os.Getenv("THEIA_MONITORING_REMOTE_WRITE_FLUSH_INTERVAL_MS"); v != "" {
		parsed, err := parsePositiveEnvInt("THEIA_MONITORING_REMOTE_WRITE_FLUSH_INTERVAL_MS", v)
		if err != nil {
			return err
		}
		cfg.Monitoring.RemoteWriteFlushIntervalMS = parsed
	}
	if v := os.Getenv("THEIA_MONITORING_REMOTE_WRITE_QUEUE_CAPACITY"); v != "" {
		parsed, err := parsePositiveEnvInt("THEIA_MONITORING_REMOTE_WRITE_QUEUE_CAPACITY", v)
		if err != nil {
			return err
		}
		cfg.Monitoring.RemoteWriteQueueCapacity = parsed
	}
	if v := os.Getenv("THEIA_MONITORING_REMOTE_WRITE_TIMEOUT_SECONDS"); v != "" {
		parsed, err := parsePositiveEnvInt("THEIA_MONITORING_REMOTE_WRITE_TIMEOUT_SECONDS", v)
		if err != nil {
			return err
		}
		cfg.Monitoring.RemoteWriteTimeoutSeconds = parsed
	}
	if v := os.Getenv("THEIA_MONITORING_REMOTE_WRITE_RETRIES"); v != "" {
		parsed, err := parseNonNegativeEnvInt("THEIA_MONITORING_REMOTE_WRITE_RETRIES", v)
		if err != nil {
			return err
		}
		cfg.Monitoring.RemoteWriteRetries = parsed
	}
	if v := os.Getenv("THEIA_MONITORING_SELF_METRICS_INTERVAL_SECONDS"); v != "" {
		parsed, err := parsePositiveEnvInt("THEIA_MONITORING_SELF_METRICS_INTERVAL_SECONDS", v)
		if err != nil {
			return err
		}
		cfg.Monitoring.SelfMetricsIntervalSeconds = parsed
	}
	if v, ok := os.LookupEnv("THEIA_MONITORING_DYNAMIC_INTERFACE_DEFAULT_REGEX"); ok {
		cfg.Monitoring.DynamicInterfaceDefaultRegex = strings.TrimSpace(v)
	}
	if v := os.Getenv("THEIA_MONITORING_DYNAMIC_INTERFACE_MAX_SERIES"); v != "" {
		parsed, err := parsePositiveEnvInt("THEIA_MONITORING_DYNAMIC_INTERFACE_MAX_SERIES", v)
		if err != nil {
			return err
		}
		cfg.Monitoring.DynamicInterfaceMaxSeries = parsed
	}
	if v := strings.TrimSpace(os.Getenv("THEIA_SYSLOG_ENABLED")); v != "" {
		parsed, err := strconv.ParseBool(v)
		if err != nil {
			return fmt.Errorf("parsing THEIA_SYSLOG_ENABLED: %w", err)
		}
		cfg.Monitoring.SyslogEnabled = parsed
	}
	if v, ok := os.LookupEnv("THEIA_SYSLOG_UDP_ADDR"); ok {
		cfg.Monitoring.SyslogUDPAddr = strings.TrimSpace(v)
	}
	if v, ok := os.LookupEnv("THEIA_SYSLOG_TCP_ADDR"); ok {
		cfg.Monitoring.SyslogTCPAddr = strings.TrimSpace(v)
	}
	if v := os.Getenv("THEIA_SYSLOG_RECV_BUFFER_BYTES"); v != "" {
		parsed, err := parsePositiveEnvInt("THEIA_SYSLOG_RECV_BUFFER_BYTES", v)
		if err != nil {
			return err
		}
		cfg.Monitoring.SyslogRecvBufferBytes = parsed
	}
	if v := os.Getenv("THEIA_SYSLOG_WORKERS"); v != "" {
		parsed, err := parsePositiveEnvInt("THEIA_SYSLOG_WORKERS", v)
		if err != nil {
			return err
		}
		cfg.Monitoring.SyslogWorkers = parsed
	}
	if v := os.Getenv("THEIA_SYSLOG_QUEUE_CAPACITY"); v != "" {
		parsed, err := parsePositiveEnvInt("THEIA_SYSLOG_QUEUE_CAPACITY", v)
		if err != nil {
			return err
		}
		cfg.Monitoring.SyslogQueueCapacity = parsed
	}
	if v := os.Getenv("THEIA_SYSLOG_RATE_LIMIT_PER_IP"); v != "" {
		parsed, err := parseNonNegativeEnvInt("THEIA_SYSLOG_RATE_LIMIT_PER_IP", v)
		if err != nil {
			return err
		}
		cfg.Monitoring.SyslogRateLimitPerIP = parsed
	}
	if v := os.Getenv("THEIA_SYSLOG_RATE_BURST_PER_IP"); v != "" {
		parsed, err := parseNonNegativeEnvInt("THEIA_SYSLOG_RATE_BURST_PER_IP", v)
		if err != nil {
			return err
		}
		cfg.Monitoring.SyslogRateBurstPerIP = parsed
	}
	if v := strings.TrimSpace(os.Getenv("THEIA_SYSLOG_UNKNOWN_IP_POLICY")); v != "" {
		cfg.Monitoring.SyslogUnknownIPPolicy = v
	}
	if v, ok := os.LookupEnv("THEIA_SYSLOG_ALLOWED_CIDRS"); ok {
		cfg.Monitoring.SyslogAllowedCIDRs = strings.TrimSpace(v)
	}
	if v := strings.TrimSpace(os.Getenv("THEIA_MONITORING_APP_LOGS_ENABLED")); v != "" {
		parsed, err := strconv.ParseBool(v)
		if err != nil {
			return fmt.Errorf("parsing THEIA_MONITORING_APP_LOGS_ENABLED: %w", err)
		}
		cfg.Monitoring.AppLogsToVictoriaLogs = parsed
	}
	if v := os.Getenv("THEIA_MONITORING_LOGS_BATCH_SIZE"); v != "" {
		parsed, err := parsePositiveEnvInt("THEIA_MONITORING_LOGS_BATCH_SIZE", v)
		if err != nil {
			return err
		}
		cfg.Monitoring.LogsBatchSize = parsed
	}
	if v := os.Getenv("THEIA_MONITORING_LOGS_FLUSH_INTERVAL_MS"); v != "" {
		parsed, err := parsePositiveEnvInt("THEIA_MONITORING_LOGS_FLUSH_INTERVAL_MS", v)
		if err != nil {
			return err
		}
		cfg.Monitoring.LogsFlushIntervalMS = parsed
	}
	if v := os.Getenv("THEIA_MONITORING_LOGS_QUEUE_CAPACITY"); v != "" {
		parsed, err := parsePositiveEnvInt("THEIA_MONITORING_LOGS_QUEUE_CAPACITY", v)
		if err != nil {
			return err
		}
		cfg.Monitoring.LogsQueueCapacity = parsed
	}
	if v := os.Getenv("THEIA_MONITORING_LOGS_TIMEOUT_SECONDS"); v != "" {
		parsed, err := parsePositiveEnvInt("THEIA_MONITORING_LOGS_TIMEOUT_SECONDS", v)
		if err != nil {
			return err
		}
		cfg.Monitoring.LogsTimeoutSeconds = parsed
	}
	if v := os.Getenv("THEIA_MONITORING_LOGS_RETRIES"); v != "" {
		parsed, err := parseNonNegativeEnvInt("THEIA_MONITORING_LOGS_RETRIES", v)
		if err != nil {
			return err
		}
		cfg.Monitoring.LogsRetries = parsed
	}
	if v := os.Getenv("THEIA_ALERT_HISTORY_RETENTION_DAYS"); v != "" {
		parsed, err := parsePositiveEnvInt("THEIA_ALERT_HISTORY_RETENTION_DAYS", v)
		if err != nil {
			return err
		}
		cfg.Monitoring.AlertHistoryRetentionDays = parsed
	}
	if v := os.Getenv("THEIA_ALERT_EVAL_INTERVAL_SECONDS"); v != "" {
		parsed, err := parsePositiveEnvInt("THEIA_ALERT_EVAL_INTERVAL_SECONDS", v)
		if err != nil {
			return err
		}
		cfg.Monitoring.AlertEvalIntervalSeconds = parsed
	}
	return nil
}

func validateMonitoringConfig(cfg *Config) error {
	var err error
	if cfg.Monitoring.VictoriaMetricsURL, err = normalizeMonitoringURL("monitoring.victoria_metrics_url", cfg.Monitoring.VictoriaMetricsURL); err != nil {
		return err
	}
	if cfg.Monitoring.VictoriaLogsURL, err = normalizeMonitoringURL("monitoring.victoria_logs_url", cfg.Monitoring.VictoriaLogsURL); err != nil {
		return err
	}
	cfg.Monitoring.MetricsRetention = strings.TrimSpace(cfg.Monitoring.MetricsRetention)
	cfg.Monitoring.LogsRetention = strings.TrimSpace(cfg.Monitoring.LogsRetention)

	if err := validatePositiveInt("monitoring.remote_write_batch_size", cfg.Monitoring.RemoteWriteBatchSize); err != nil {
		return err
	}
	if err := validatePositiveInt("monitoring.remote_write_flush_interval_ms", cfg.Monitoring.RemoteWriteFlushIntervalMS); err != nil {
		return err
	}
	if err := validatePositiveInt("monitoring.remote_write_queue_capacity", cfg.Monitoring.RemoteWriteQueueCapacity); err != nil {
		return err
	}
	if err := validatePositiveInt("monitoring.remote_write_timeout_seconds", cfg.Monitoring.RemoteWriteTimeoutSeconds); err != nil {
		return err
	}
	if cfg.Monitoring.RemoteWriteRetries < 0 {
		return fmt.Errorf("monitoring.remote_write_retries must be non-negative")
	}
	if err := validatePositiveInt("monitoring.self_metrics_interval_seconds", cfg.Monitoring.SelfMetricsIntervalSeconds); err != nil {
		return err
	}
	cfg.Monitoring.DynamicInterfaceDefaultRegex = strings.TrimSpace(cfg.Monitoring.DynamicInterfaceDefaultRegex)
	if cfg.Monitoring.DynamicInterfaceDefaultRegex != "" {
		if len(cfg.Monitoring.DynamicInterfaceDefaultRegex) > defaultDynamicInterfaceMaxLen {
			return fmt.Errorf("monitoring.dynamic_interface_default_regex must be at most %d characters", defaultDynamicInterfaceMaxLen)
		}
		if _, err := regexp.Compile(cfg.Monitoring.DynamicInterfaceDefaultRegex); err != nil {
			return fmt.Errorf("monitoring.dynamic_interface_default_regex is invalid: %w", err)
		}
	}
	if cfg.Monitoring.DynamicInterfaceMaxSeries < 1 || cfg.Monitoring.DynamicInterfaceMaxSeries > hardDynamicInterfaceMaxLimit {
		return fmt.Errorf("monitoring.dynamic_interface_max_series must be between 1 and %d", hardDynamicInterfaceMaxLimit)
	}
	cfg.Monitoring.SyslogUDPAddr = strings.TrimSpace(cfg.Monitoring.SyslogUDPAddr)
	if err := validateOptionalHostPort("monitoring.syslog_udp_addr", cfg.Monitoring.SyslogUDPAddr); err != nil {
		return err
	}
	cfg.Monitoring.SyslogTCPAddr = strings.TrimSpace(cfg.Monitoring.SyslogTCPAddr)
	if err := validateOptionalHostPort("monitoring.syslog_tcp_addr", cfg.Monitoring.SyslogTCPAddr); err != nil {
		return err
	}
	if err := validatePositiveInt("monitoring.syslog_recv_buffer_bytes", cfg.Monitoring.SyslogRecvBufferBytes); err != nil {
		return err
	}
	if cfg.Monitoring.SyslogWorkers < 1 || cfg.Monitoring.SyslogWorkers > maxSyslogWorkers {
		return fmt.Errorf("monitoring.syslog_workers must be between 1 and %d", maxSyslogWorkers)
	}
	if err := validatePositiveInt("monitoring.syslog_queue_capacity", cfg.Monitoring.SyslogQueueCapacity); err != nil {
		return err
	}
	if cfg.Monitoring.SyslogRateLimitPerIP < 0 {
		return fmt.Errorf("monitoring.syslog_rate_limit_per_ip must be non-negative")
	}
	if cfg.Monitoring.SyslogRateBurstPerIP < 0 {
		return fmt.Errorf("monitoring.syslog_rate_burst_per_ip must be non-negative")
	}
	cfg.Monitoring.SyslogUnknownIPPolicy = strings.ToLower(strings.TrimSpace(cfg.Monitoring.SyslogUnknownIPPolicy))
	switch cfg.Monitoring.SyslogUnknownIPPolicy {
	case "drop", "allowlist":
	default:
		return fmt.Errorf("monitoring.syslog_unknown_ip_policy must be either drop or allowlist")
	}
	cfg.Monitoring.SyslogAllowedCIDRs = strings.TrimSpace(cfg.Monitoring.SyslogAllowedCIDRs)
	if err := validateCIDRList("monitoring.syslog_allowed_cidrs", cfg.Monitoring.SyslogAllowedCIDRs); err != nil {
		return err
	}
	if err := validatePositiveInt("monitoring.logs_batch_size", cfg.Monitoring.LogsBatchSize); err != nil {
		return err
	}
	if err := validatePositiveInt("monitoring.logs_flush_interval_ms", cfg.Monitoring.LogsFlushIntervalMS); err != nil {
		return err
	}
	if err := validatePositiveInt("monitoring.logs_queue_capacity", cfg.Monitoring.LogsQueueCapacity); err != nil {
		return err
	}
	if err := validatePositiveInt("monitoring.logs_timeout_seconds", cfg.Monitoring.LogsTimeoutSeconds); err != nil {
		return err
	}
	if cfg.Monitoring.LogsRetries < 0 {
		return fmt.Errorf("monitoring.logs_retries must be non-negative")
	}
	if cfg.Monitoring.AlertHistoryRetentionDays < minAlertHistoryRetentionDays || cfg.Monitoring.AlertHistoryRetentionDays > maxAlertHistoryRetentionDays {
		return fmt.Errorf("monitoring.alert_history_retention_days must be between %d and %d", minAlertHistoryRetentionDays, maxAlertHistoryRetentionDays)
	}
	if cfg.Monitoring.AlertEvalIntervalSeconds < minAlertEvalIntervalSeconds || cfg.Monitoring.AlertEvalIntervalSeconds > maxAlertEvalIntervalSeconds {
		return fmt.Errorf("monitoring.alert_eval_interval_seconds must be between %d and %d", minAlertEvalIntervalSeconds, maxAlertEvalIntervalSeconds)
	}
	return nil
}

func validateOptionalHostPort(name, addr string) error {
	if addr == "" {
		return nil
	}
	_, portStr, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("%s must be a valid host:port address: %w", name, err)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port < 0 || port > 65535 {
		return fmt.Errorf("%s must have a valid numeric port (0-65535)", name)
	}
	return nil
}

func validateCIDRList(name, raw string) error {
	if raw == "" {
		return nil
	}
	for _, part := range strings.Split(raw, ",") {
		entry := strings.TrimSpace(part)
		if entry == "" {
			return fmt.Errorf("%s contains an empty CIDR entry", name)
		}
		if _, err := netip.ParsePrefix(entry); err != nil {
			return fmt.Errorf("%s contains invalid CIDR %q: %w", name, entry, err)
		}
	}
	return nil
}

func normalizeMonitoringURL(name, raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return "", fmt.Errorf("%s is invalid: %w", name, err)
	}
	if (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Hostname() == "" {
		return "", fmt.Errorf("%s must be a valid http or https URL", name)
	}
	if parsed.RawQuery != "" || parsed.ForceQuery || parsed.Fragment != "" {
		return "", fmt.Errorf("%s must not include query parameters or fragments", name)
	}
	return strings.TrimRight(trimmed, "/"), nil
}

func splitAllowedOrigins(value string) []string {
	fields := strings.FieldsFunc(value, func(r rune) bool {
		return r == ',' || r == '\n' || r == '\r' || r == '\t' || r == ' '
	})
	origins := make([]string, 0, len(fields))
	for _, field := range fields {
		field = strings.TrimSpace(field)
		if field != "" {
			origins = append(origins, field)
		}
	}
	return origins
}

func derivePostgresDSNFromEnv() (string, error) {
	password, err := secretinput.Read("POSTGRES_PASSWORD")
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(password) == "" {
		return "", nil
	}
	user := strings.TrimSpace(os.Getenv("POSTGRES_USER"))
	if user == "" {
		user = "theia"
	}
	db := strings.TrimSpace(os.Getenv("POSTGRES_DB"))
	if db == "" {
		db = "theia"
	}
	host := strings.TrimSpace(os.Getenv("POSTGRES_HOST"))
	if host == "" {
		host = "postgres"
	}
	port := strings.TrimSpace(os.Getenv("POSTGRES_PORT"))
	if port == "" {
		port = "5432"
	}
	sslmode := strings.TrimSpace(os.Getenv("POSTGRES_SSLMODE"))
	if sslmode == "" {
		sslmode = "disable"
	}
	dsn := &url.URL{
		Scheme:   "postgres",
		User:     url.UserPassword(user, password),
		Host:     net.JoinHostPort(host, port),
		Path:     "/" + db,
		RawQuery: "sslmode=" + url.QueryEscape(sslmode),
	}
	return dsn.String(), nil
}

