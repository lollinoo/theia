package presets

// This file defines all 18 built-in alerting rule presets ported from
// docker/prometheus/alert_rules.yml (4 device rules remapped to canonical M1 metrics
// and 14 Theia runtime rules preserved verbatim).

import (
	"context"
	"errors"
	"fmt"
	"sort"

	"github.com/lollinoo/theia/internal/domain"
)

const builtinAlertRuleVersion = 1

type builtinRuleSpec struct {
	uid                string
	name               string
	description        string
	group              string
	queryExpr          string
	operator           domain.AlertConditionOperator
	threshold          float64
	evalIntervalSec    int
	forSec             int
	severity           domain.AlertSeverity
	requiredPermission string
	summary            string
}

var builtinAlertRuleSpecs = []builtinRuleSpec{
	// 4 device alert rules remapped to canonical Milestone 1 metrics (visible to all monitoring:read roles).
	{
		uid:             "builtin-alert-device-down",
		name:            "DeviceDown",
		description:     "Fires when a monitored network device reports unavailable (theia_device_up == 0).",
		group:           "theia_device_alerts",
		queryExpr:       "theia_device_up",
		operator:        domain.AlertConditionOpEQ,
		threshold:       0,
		evalIntervalSec: 30,
		forSec:          30,
		severity:        domain.AlertSeverityCritical,
		summary:         "Device {{ $labels.hostname }} is down",
	},
	{
		uid:             "builtin-alert-high-cpu",
		name:            "HighCPU",
		description:     "Fires when a device CPU utilization exceeds 85%.",
		group:           "theia_device_alerts",
		queryExpr:       "theia_device_cpu_utilization_percent",
		operator:        domain.AlertConditionOpGT,
		threshold:       85,
		evalIntervalSec: 60,
		forSec:          60,
		severity:        domain.AlertSeverityWarning,
		summary:         "High CPU on {{ $labels.hostname }}",
	},
	{
		uid:             "builtin-alert-link-down",
		name:            "LinkDown",
		description:     "Fires when a device interface operational status transitions to down (RFC 2863 code 2).",
		group:           "theia_device_alerts",
		queryExpr:       "theia_interface_oper_status",
		operator:        domain.AlertConditionOpEQ,
		threshold:       2,
		evalIntervalSec: 30,
		forSec:          30,
		severity:        domain.AlertSeverityWarning,
		summary:         "Interface {{ $labels.if_name }} down on {{ $labels.hostname }}",
	},
	{
		uid:             "builtin-alert-high-link-utilization",
		name:            "HighLinkUtilization",
		description:     "Fires when inbound interface utilization exceeds 80% of negotiated link speed over 5 minutes.",
		group:           "theia_device_alerts",
		queryExpr:       "rate(theia_interface_rx_bytes_total[5m]) * 8 / (theia_interface_speed_bps > 0)",
		operator:        domain.AlertConditionOpGT,
		threshold:       0.8,
		evalIntervalSec: 60,
		forSec:          60,
		severity:        domain.AlertSeverityWarning,
		summary:         "High utilization on {{ $labels.if_name }} of {{ $labels.hostname }}",
	},

	// 14 Theia runtime alert rules preserved verbatim (gated by monitoring:system:read).
	{
		uid:                "builtin-alert-bulk-operation-rejections",
		name:               "BulkOperationRejections",
		description:        "Fires when bulk operation rejections exceed 5 over 5 minutes.",
		group:              "theia_runtime_alerts",
		queryExpr:          "sum by (job, instance, operation, reason, source) (increase(theia_bulk_operation_rejections_total[5m]))",
		operator:           domain.AlertConditionOpGT,
		threshold:          5,
		evalIntervalSec:    60,
		forSec:             60,
		severity:           domain.AlertSeverityWarning,
		requiredPermission: domain.PermissionMonitoringSystemRead,
		summary:            "Bulk {{ $labels.operation }} requests are being rejected",
	},
	{
		uid:                "builtin-alert-bulk-operation-saturated",
		name:               "BulkOperationSaturated",
		description:        "Fires when bulk operation concurrency reaches at least 90% of the global limit for 5 minutes.",
		group:              "theia_runtime_alerts",
		queryExpr:          `theia_bulk_operation_in_flight / on(job, instance, operation, source) group_left(scope) theia_bulk_operation_concurrency_limit{scope="global"}`,
		operator:           domain.AlertConditionOpGTE,
		threshold:          0.9,
		evalIntervalSec:    60,
		forSec:             300,
		severity:           domain.AlertSeverityWarning,
		requiredPermission: domain.PermissionMonitoringSystemRead,
		summary:            "Bulk {{ $labels.operation }} concurrency is saturated",
	},
	{
		uid:                "builtin-alert-websocket-backpressure",
		name:               "WebSocketBackpressure",
		description:        "Fires when WebSocket backpressure drops more than 25 messages over 5 minutes.",
		group:              "theia_runtime_alerts",
		queryExpr:          "sum by (job, instance, scope, reason) (increase(theia_ws_backpressure_total[5m]))",
		operator:           domain.AlertConditionOpGT,
		threshold:          25,
		evalIntervalSec:    60,
		forSec:             60,
		severity:           domain.AlertSeverityWarning,
		requiredPermission: domain.PermissionMonitoringSystemRead,
		summary:            "WebSocket backpressure is dropping {{ $labels.scope }} messages",
	},
	{
		uid:                "builtin-alert-websocket-resync-required",
		name:               "WebSocketResyncRequired",
		description:        "Fires when WebSocket clients require more than 10 resyncs over 5 minutes.",
		group:              "theia_runtime_alerts",
		queryExpr:          "sum by (job, instance, scope, reason, bootstrap) (increase(theia_ws_client_resync_required_total[5m]))",
		operator:           domain.AlertConditionOpGT,
		threshold:          10,
		evalIntervalSec:    60,
		forSec:             60,
		severity:           domain.AlertSeverityWarning,
		requiredPermission: domain.PermissionMonitoringSystemRead,
		summary:            "WebSocket clients require repeated {{ $labels.scope }} resyncs",
	},
	{
		uid:                "builtin-alert-runtime-recovery-failures",
		name:               "RuntimeRecoveryFailures",
		description:        "Fires when WebSocket runtime recovery fails continuously for 10 minutes.",
		group:              "theia_runtime_alerts",
		queryExpr:          `sum by (job, instance, mode, reason) (increase(theia_ws_runtime_recovery_total{outcome="failed"}[5m]))`,
		operator:           domain.AlertConditionOpGT,
		threshold:          0,
		evalIntervalSec:    60,
		forSec:             600,
		severity:           domain.AlertSeverityWarning,
		requiredPermission: domain.PermissionMonitoringSystemRead,
		summary:            "Runtime recovery is failing in {{ $labels.mode }} mode",
	},
	{
		uid:                "builtin-alert-runtime-ack-lag-high",
		name:               "RuntimeAckLagHigh",
		description:        "Fires when p95 WebSocket runtime ACK lag stays above 32 versions for 10 minutes.",
		group:              "theia_runtime_alerts",
		queryExpr:          "histogram_quantile(0.95, sum by (job, instance, le) (rate(theia_ws_runtime_ack_lag_versions_bucket[5m])))",
		operator:           domain.AlertConditionOpGT,
		threshold:          32,
		evalIntervalSec:    60,
		forSec:             600,
		severity:           domain.AlertSeverityWarning,
		requiredPermission: domain.PermissionMonitoringSystemRead,
		summary:            "Runtime ACK lag p95 is above 32 versions",
	},
	{
		uid:                "builtin-alert-polling-essential-overloaded",
		name:               "PollingEssentialOverloaded",
		description:        "Fires when the essential polling lane reports overloaded for 2 minutes.",
		group:              "theia_runtime_alerts",
		queryExpr:          "theia_polling_essential_overloaded",
		operator:           domain.AlertConditionOpEQ,
		threshold:          1,
		evalIntervalSec:    30,
		forSec:             120,
		severity:           domain.AlertSeverityWarning,
		requiredPermission: domain.PermissionMonitoringSystemRead,
		summary:            "Essential polling lane is overloaded",
	},
	{
		uid:                "builtin-alert-polling-deadline-misses",
		name:               "PollingDeadlineMisses",
		description:        "Fires when essential polling deadlines are missed over a 5-minute window.",
		group:              "theia_runtime_alerts",
		queryExpr:          "increase(theia_polling_deadline_miss_total[5m])",
		operator:           domain.AlertConditionOpGT,
		threshold:          0,
		evalIntervalSec:    60,
		forSec:             60,
		severity:           domain.AlertSeverityWarning,
		requiredPermission: domain.PermissionMonitoringSystemRead,
		summary:            "Essential polling deadlines are being missed",
	},
	{
		uid:                "builtin-alert-polling-failures-high",
		name:               "PollingFailuresHigh",
		description:        "Fires when polling failures exceed 5 over 5 minutes for a volatility class.",
		group:              "theia_runtime_alerts",
		queryExpr:          `sum by (job, instance, volatility_class) (increase(theia_poll_results_total{outcome="failure"}[5m]))`,
		operator:           domain.AlertConditionOpGT,
		threshold:          5,
		evalIntervalSec:    60,
		forSec:             60,
		severity:           domain.AlertSeverityWarning,
		requiredPermission: domain.PermissionMonitoringSystemRead,
		summary:            "Polling failures are elevated for {{ $labels.volatility_class }} tasks",
	},
	{
		uid:                "builtin-alert-scheduler-queue-lag-high",
		name:               "SchedulerQueueLagHigh",
		description:        "Fires when scheduler queue lag exceeds 30 seconds for 5 minutes.",
		group:              "theia_runtime_alerts",
		queryExpr:          "max by (job, instance, volatility_class) (theia_scheduler_queue_lag_seconds)",
		operator:           domain.AlertConditionOpGT,
		threshold:          30,
		evalIntervalSec:    60,
		forSec:             300,
		severity:           domain.AlertSeverityWarning,
		requiredPermission: domain.PermissionMonitoringSystemRead,
		summary:            "Scheduler {{ $labels.volatility_class }} queue lag is high",
	},
	{
		uid:                "builtin-alert-scheduler-backpressure",
		name:               "SchedulerBackpressure",
		description:        "Fires when scheduler backpressure events exceed 10 over 5 minutes.",
		group:              "theia_runtime_alerts",
		queryExpr:          "sum by (job, instance, volatility_class, reason) (increase(theia_scheduler_backpressure_total[5m]))",
		operator:           domain.AlertConditionOpGT,
		threshold:          10,
		evalIntervalSec:    60,
		forSec:             60,
		severity:           domain.AlertSeverityWarning,
		requiredPermission: domain.PermissionMonitoringSystemRead,
		summary:            "Scheduler {{ $labels.volatility_class }} backpressure is recurring",
	},
	{
		uid:                "builtin-alert-scheduler-task-duration-high",
		name:               "SchedulerTaskDurationHigh",
		description:        "Fires when p95 scheduler task duration stays above 30 seconds for 5 minutes.",
		group:              "theia_runtime_alerts",
		queryExpr:          "histogram_quantile(0.95, sum by (job, instance, volatility_class, le) (rate(theia_scheduler_task_duration_seconds_bucket[5m])))",
		operator:           domain.AlertConditionOpGT,
		threshold:          30,
		evalIntervalSec:    60,
		forSec:             300,
		severity:           domain.AlertSeverityWarning,
		requiredPermission: domain.PermissionMonitoringSystemRead,
		summary:            "Scheduler {{ $labels.volatility_class }} task duration is high",
	},
	{
		uid:                "builtin-alert-snmp-bulk-walk-errors",
		name:               "SNMPBulkWalkErrors",
		description:        "Fires when SNMP bulk walk timeouts or errors exceed 3 over 5 minutes.",
		group:              "theia_runtime_alerts",
		queryExpr:          `sum by (job, instance, collector, operation, result) (increase(theia_snmp_collector_operations_total{operation=~".*_walk",result=~"timeout|error"}[5m]))`,
		operator:           domain.AlertConditionOpGT,
		threshold:          3,
		evalIntervalSec:    60,
		forSec:             60,
		severity:           domain.AlertSeverityWarning,
		requiredPermission: domain.PermissionMonitoringSystemRead,
		summary:            "SNMP {{ $labels.operation }} failures detected for {{ $labels.collector }}",
	},
	{
		uid:                "builtin-alert-snmp-bulk-walk-slow",
		name:               "SNMPBulkWalkSlow",
		description:        "Fires when p95 SNMP bulk walk latency exceeds 2 seconds for 5 minutes.",
		group:              "theia_runtime_alerts",
		queryExpr:          `histogram_quantile(0.95, sum by (job, instance, collector, operation, le) (rate(theia_snmp_collector_operation_seconds_bucket{operation=~".*_walk"}[5m])))`,
		operator:           domain.AlertConditionOpGT,
		threshold:          2,
		evalIntervalSec:    60,
		forSec:             300,
		severity:           domain.AlertSeverityWarning,
		requiredPermission: domain.PermissionMonitoringSystemRead,
		summary:            "SNMP {{ $labels.operation }} latency is high for {{ $labels.collector }}",
	},
}

// BuiltinAlertRules returns all 18 validated built-in alert rules sorted deterministically by UID.
func BuiltinAlertRules() ([]domain.AlertRule, error) {
	rules := make([]domain.AlertRule, 0, len(builtinAlertRuleSpecs))
	seenUIDs := make(map[string]struct{}, len(builtinAlertRuleSpecs))

	for _, spec := range builtinAlertRuleSpecs {
		threshold := spec.threshold
		rule := domain.AlertRule{
			// Deterministic ID = UID avoids PK/UID divergence across concurrent startups.
			ID:          spec.uid,
			UID:         spec.uid,
			Name:        spec.name,
			Description: spec.description,
			RuleGroup:   spec.group,
			Kind:        domain.AlertRuleKindMetric,
			QueryExpr:   spec.queryExpr,
			Condition: domain.AlertCondition{
				Operator:  spec.operator,
				Threshold: &threshold,
			},
			EvalIntervalSeconds:   spec.evalIntervalSec,
			ForSeconds:            spec.forSec,
			ResolveForSeconds:     0,
			RepeatIntervalSeconds: domain.AlertRuleDefaultRepeatIntervalSeconds,
			Severity:              spec.severity,
			Labels:                map[string]string{},
			Annotations: map[string]string{
				"summary": spec.summary,
			},
			ChannelIDs:         []string{},
			NotifyOnResolve:    true,
			Enabled:            true,
			IsBuiltin:          true,
			BuiltinVersion:     builtinAlertRuleVersion,
			RequiredPermission: spec.requiredPermission,
		}

		if err := rule.Validate(); err != nil {
			return nil, fmt.Errorf("validate builtin alert rule %q: %w", spec.uid, err)
		}
		if _, dup := seenUIDs[rule.UID]; dup {
			return nil, fmt.Errorf("duplicate builtin alert rule uid %q", rule.UID)
		}
		seenUIDs[rule.UID] = struct{}{}

		rules = append(rules, rule)
	}

	sort.Slice(rules, func(i, j int) bool {
		return rules[i].UID < rules[j].UID
	})

	return rules, nil
}

// EnsureBuiltinAlertRules loads all 18 built-in alert rules and syncs them idempotently
// through repo.SyncBuiltinAlertRules.
func EnsureBuiltinAlertRules(ctx context.Context, repo domain.MonitoringAlertRuleRepository) error {
	if repo == nil {
		return errors.New("monitoring alert rule repository is required")
	}

	rules, err := BuiltinAlertRules()
	if err != nil {
		return err
	}

	return repo.SyncBuiltinAlertRules(ctx, rules)
}
