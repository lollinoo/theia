package domain

// This file defines settings domain contracts and lifecycle invariants.

import "errors"

// ErrSettingNotFound indicates that a requested runtime setting does not exist.
var ErrSettingNotFound = errors.New("setting not found")

// Setting keys for runtime configuration stored in the primary database.
const (
	SettingPrometheusURL                       = "prometheus_url"
	SettingGrafanaURL                          = "grafana_url"
	SettingGrafanaDashboardConfig              = "grafana_dashboard_config"
	SettingGrafanaLegacyDeviceURLPrefix        = "grafana_dashboard_url:"
	SettingPollingInterval                     = "polling_interval_seconds"
	SettingSNMPWorkerPoolSize                  = "snmp_worker_pool_size"
	SettingSNMPWorkerPoolPerformance           = "snmp_worker_pool_performance_size"
	SettingSNMPWorkerPoolOperational           = "snmp_worker_pool_operational_size"
	SettingSNMPWorkerPoolStatic                = "snmp_worker_pool_static_size"
	SettingSNMPTimeout                         = "snmp_timeout_seconds"
	SettingSNMPRetries                         = "snmp_retries"
	SettingSNMPPerformanceCounterTimeoutMillis = "snmp_performance_counter_timeout_ms"
	SettingSNMPPerformanceCounterRetries       = "snmp_performance_counter_retries"
	SettingPollingEssentialWorkers             = "polling_essential_workers"
	SettingPollingMaxWorkersPerSite            = "polling_max_workers_per_site"
	SettingPollingMaxWorkersPerSubnet          = "polling_max_workers_per_subnet"
	SettingPollingMaxWorkersPerDevice          = "polling_max_workers_per_device"
	SettingPollingMaxInflightPerProfile        = "polling_max_inflight_per_snmp_profile"
	SettingPollingEssentialTimeoutMillis       = "polling_essential_timeout_ms"
	SettingPollingEssentialRetries             = "polling_essential_retries"
	SettingPollingWebSocketCoalesceMS          = "polling_websocket_coalesce_ms"
	SettingPollingCapacitySafetyMargin         = "polling_capacity_safety_margin"
	SettingPollingForceOverCapacity            = "polling_force_over_capacity"
	SettingTimezone                            = "timezone"
	SettingTopologyDiscoveryDefaultMode        = "topology_discovery_default_mode"
	SettingInstanceBackupIntervalHours         = "instance_backup_interval_hours"
	SettingInstanceBackupRetentionCount        = "instance_backup_retention_count"
	SettingDeviceBackupIntervalHours           = "device_backup_interval_hours"
	SettingDeviceBackupRetentionCount          = "device_backup_retention_count"
	// SettingBridgeSecret is the deprecated legacy global bridge secret key.
	// Runtime bridge authentication uses per-user bridge_credentials instead.
	SettingBridgeSecret = "bridge_secret"
	// SettingBridgePort holds the TCP port the WinBox bridge listens on.
	// Defaults to "1337" to match the bridge's default ListenPort.
	SettingBridgePort                         = "bridge_port"
	SettingNetworkProbePorts                  = "network_probe_ports"
	SettingMonitoringDynamicInterfacesEnabled = "monitoring_dynamic_interfaces_enabled"
	SettingMonitoringDynamicInterfaceRegex    = "monitoring_dynamic_interface_regex"
	SettingMonitoringMaxInterfaceSeries       = "monitoring_max_interface_series"
	// Monitoring syslog & app-log settings are managed exclusively via
	// /api/v1/monitoring/syslog/settings (gated by datasources:manage).
	SettingMonitoringSyslogUnknownIPPolicy = "monitoring_syslog_unknown_ip_policy"
	SettingMonitoringSyslogAllowedCIDRs    = "monitoring_syslog_allowed_cidrs"
	SettingMonitoringSyslogRateLimitPerIP  = "monitoring_syslog_rate_limit_per_ip"
	SettingMonitoringSyslogRateBurstPerIP  = "monitoring_syslog_rate_burst_per_ip"
	SettingMonitoringAppLogsEnabled        = "monitoring_app_logs_enabled"
)

// SettingPollingPersistenceBatchMS identifies the obsolete stored persistence batching key.
// Deprecated: persistence batching is not implemented.
const SettingPollingPersistenceBatchMS = "polling_persistence_batch_ms"

// DefaultSettings returns the default runtime settings.
func DefaultSettings() map[string]string {
	return map[string]string{
		SettingPrometheusURL:                 "",
		SettingGrafanaURL:                    "",
		SettingGrafanaDashboardConfig:        "{}",
		SettingPollingInterval:               "60",
		SettingSNMPWorkerPoolSize:            "5",
		SettingSNMPWorkerPoolPerformance:     "3",
		SettingSNMPWorkerPoolOperational:     "1",
		SettingSNMPWorkerPoolStatic:          "1",
		SettingSNMPTimeout:                   "10",
		SettingSNMPRetries:                   "2",
		SettingPollingEssentialWorkers:       "64",
		SettingPollingMaxWorkersPerSite:      "16",
		SettingPollingMaxWorkersPerSubnet:    "8",
		SettingPollingMaxWorkersPerDevice:    "1",
		SettingPollingMaxInflightPerProfile:  "16",
		SettingPollingEssentialTimeoutMillis: "1200",
		SettingPollingEssentialRetries:       "1",
		SettingPollingWebSocketCoalesceMS:    "500",
		SettingPollingCapacitySafetyMargin:   "1.5",
		SettingPollingForceOverCapacity:      "false",
		SettingTimezone:                      "UTC",
		SettingTopologyDiscoveryDefaultMode:  string(TopologyDiscoveryModeLLDPCDP),
		SettingInstanceBackupIntervalHours:   "0",
		SettingInstanceBackupRetentionCount:  "5",
		SettingDeviceBackupIntervalHours:     "0",
		SettingDeviceBackupRetentionCount:    "5",
		SettingBridgePort:                         "1337",
		SettingNetworkProbePorts:                  FormatProbePortsCSV(DefaultNetworkProbePorts),
		SettingMonitoringDynamicInterfacesEnabled: "false",
		SettingMonitoringDynamicInterfaceRegex:    DefaultDynamicInterfaceRegex,
		SettingMonitoringMaxInterfaceSeries:       "256",
	}
}

// SettingsRepository defines persistence operations for runtime settings.
// Get returns ErrSettingNotFound when key does not exist.
type SettingsRepository interface {
	Get(key string) (string, error)
	Set(key, value string) error
	GetAll() (map[string]string, error)
}

// AtomicSettingsRepository updates a setting from its latest persisted value
// while preventing concurrent updates to the same key from overwriting each other.
type AtomicSettingsRepository interface {
	SettingsRepository
	Update(key string, update func(current string) (string, error)) (string, error)
}
