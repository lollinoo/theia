package evaluator

// This file implements LogsQL/LogQL log alert rule evaluation against the narrow
// QueryService interface, building structured LogsQL filters, enforcing
// monitoring:system:read scoping, grouping matching log entries, and evaluating counts.

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/lollinoo/theia/internal/domain"
	"github.com/lollinoo/theia/internal/monitoringquery"
	"github.com/lollinoo/theia/internal/victorialogs"
)

// evaluateLogRule builds the effective log query, fetches raw logs over
// [now - log_window_seconds, now], groups entries by condition.group_by,
// and evaluates each group's count against condition.operator + threshold/hysteresis.
func evaluateLogRule(
	ctx context.Context,
	querySvc QueryService,
	deviceLookup DeviceLookup,
	rule domain.AlertRule,
	firingFingerprints map[string]bool,
	now time.Time,
	timeout time.Duration,
) ([]AlertEvaluationCandidate, error) {
	if querySvc == nil {
		return nil, errors.New("monitoring query service is not configured")
	}

	query, err := buildLogRuleQuery(rule)
	if err != nil {
		return nil, err
	}

	windowSec := rule.Condition.LogWindowSeconds
	if windowSec <= 0 {
		windowSec = domain.AlertRuleDefaultLogWindowSeconds
	}
	start := now.Add(-time.Duration(windowSec) * time.Second)

	dsID := ""
	if rule.DatasourceID != nil {
		dsID = strings.TrimSpace(*rule.DatasourceID)
	}
	timeoutSec := int(timeout.Seconds())
	if timeoutSec <= 0 {
		timeoutSec = monitoringquery.DefaultTimeoutSeconds
	}

	allowSystemLogs := rule.RequiredPermission == domain.PermissionMonitoringSystemRead
	res, err := querySvc.QueryRawLogs(ctx, monitoringquery.RawLogsQueryRequest{
		DatasourceID:    dsID,
		Query:           query,
		Start:           start,
		End:             now,
		Limit:           monitoringquery.MaxRawLogsLimit,
		Direction:       "desc",
		AllowSystemLogs: allowSystemLogs,
		TimeoutSeconds:  timeoutSec,
	})
	if err != nil {
		return nil, err
	}

	return buildLogCandidates(rule, res, deviceLookup, firingFingerprints), nil
}

// buildLogRuleQuery combines optional rule.QueryExpr with structured condition filters.
// Pure raw queries (including Loki LogQL) are passed through unchanged when no structured
// filters are configured; otherwise structured filters are compiled via victorialogs.BuildFilterLogsQL.
func buildLogRuleQuery(rule domain.AlertRule) (string, error) {
	cond := rule.Condition
	rawExpr := strings.TrimSpace(rule.QueryExpr)
	hasStructured := cond.LogSourceType != "" ||
		len(cond.LogSeverities) > 0 ||
		len(cond.LogTopics) > 0 ||
		strings.TrimSpace(cond.LogPattern) != "" ||
		strings.TrimSpace(cond.LogDeviceID) != ""

	if rawExpr != "" && !hasStructured {
		return rawExpr, nil
	}

	sourceTypes := resolveLogSourceTypes(cond.LogSourceType, rule.RequiredPermission == domain.PermissionMonitoringSystemRead)
	filter := victorialogs.LogQueryFilter{
		SourceTypes:  sourceTypes,
		Severities:   cond.LogSeverities,
		Topics:       cond.LogTopics,
		IncludeRegex: strings.TrimSpace(cond.LogPattern),
	}
	if devID := strings.TrimSpace(cond.LogDeviceID); devID != "" {
		filter.DeviceIDs = []string{devID}
	}

	structuredExpr, err := victorialogs.BuildFilterLogsQL(filter)
	if err != nil {
		return "", fmt.Errorf("build log alert filter: %w", err)
	}

	if rawExpr == "" {
		return structuredExpr, nil
	}
	return structuredExpr + " " + rawExpr, nil
}

func resolveLogSourceTypes(sourceType string, allowSystemLogs bool) []string {
	switch strings.ToLower(strings.TrimSpace(sourceType)) {
	case "theia_backend":
		if allowSystemLogs {
			return []string{victorialogs.SourceTypeTheiaBackend}
		}
		return []string{victorialogs.SourceTypeSyslog}
	case "all":
		if allowSystemLogs {
			return []string{victorialogs.SourceTypeSyslog, victorialogs.SourceTypeTheiaBackend}
		}
		return []string{victorialogs.SourceTypeSyslog}
	default:
		return []string{victorialogs.SourceTypeSyslog}
	}
}

type logGroupBucket struct {
	key    string
	count  int
	labels map[string]string
}

func buildLogCandidates(
	rule domain.AlertRule,
	res *monitoringquery.RawLogsQueryResult,
	deviceLookup DeviceLookup,
	firingFingerprints map[string]bool,
) []AlertEvaluationCandidate {
	var entries []monitoringquery.NormalizedLogEntry
	totalCount := 0
	if res != nil {
		entries = res.Entries
		totalCount = res.Count
		if len(entries) > totalCount {
			totalCount = len(entries)
		}
	}

	groupBy := strings.ToLower(strings.TrimSpace(rule.Condition.GroupBy))
	if groupBy == "" {
		labels := mergeRuleAndSeriesLabels(rule.Labels, nil)
		if devID := strings.TrimSpace(rule.Condition.LogDeviceID); devID != "" {
			labels["device_id"] = devID
		}
		deviceID, hostname := resolveCandidateDevice(labels, deviceLookup)
		if hostname != "" && labels["hostname"] == "" {
			labels["hostname"] = hostname
		}
		val := float64(totalCount)
		fp := ComputeFingerprint(rule.ID, labels)
		currentlyFiring := firingFingerprints != nil && firingFingerprints[fp]
		return []AlertEvaluationCandidate{
			{
				Fingerprint: fp,
				Labels:      labels,
				Value:       &val,
				Breaching:   EvaluateCondition(rule.Condition, val, currentlyFiring),
				DeviceID:    deviceID,
				Hostname:    hostname,
			},
		}
	}

	buckets := make(map[string]*logGroupBucket)
	for _, entry := range entries {
		key, groupLabels := extractLogGroup(groupBy, entry)
		b, ok := buckets[key]
		if !ok {
			b = &logGroupBucket{
				key:    key,
				labels: mergeRuleAndSeriesLabels(rule.Labels, groupLabels),
			}
			buckets[key] = b
		}
		b.count++
	}

	if len(buckets) == 0 {
		return nil
	}

	keys := make([]string, 0, len(buckets))
	for k := range buckets {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	candidates := make([]AlertEvaluationCandidate, 0, len(keys))
	for _, k := range keys {
		b := buckets[k]
		deviceID, hostname := resolveCandidateDevice(b.labels, deviceLookup)
		if deviceID != nil && b.labels["device_id"] == "" {
			b.labels["device_id"] = *deviceID
		}
		if hostname != "" && b.labels["hostname"] == "" {
			b.labels["hostname"] = hostname
		}

		val := float64(b.count)
		// Hash only rule.Labels + the grouping key so volatile secondary labels
		// (e.g., source_ip/vendor on a multi-homed device) never flap the incident fingerprint.
		fpLabels := mergeRuleAndSeriesLabels(rule.Labels, map[string]string{groupBy: b.key})
		fp := ComputeFingerprint(rule.ID, fpLabels)
		currentlyFiring := firingFingerprints != nil && firingFingerprints[fp]
		candidates = append(candidates, AlertEvaluationCandidate{
			Fingerprint: fp,
			Labels:      b.labels,
			Value:       &val,
			Breaching:   EvaluateCondition(rule.Condition, val, currentlyFiring),
			DeviceID:    deviceID,
			Hostname:    hostname,
		})
	}

	return candidates
}

func extractLogGroup(groupBy string, entry monitoringquery.NormalizedLogEntry) (string, map[string]string) {
	labels := make(map[string]string, 4)
	switch groupBy {
	case "device_id":
		key := strings.TrimSpace(entry.DeviceID)
		if key == "" {
			key = "unknown"
		}
		labels["device_id"] = key
		if h := strings.TrimSpace(entry.Hostname); h != "" {
			labels["hostname"] = h
		}
		if v := strings.TrimSpace(entry.Vendor); v != "" {
			labels["vendor"] = v
		}
		if ip := strings.TrimSpace(entry.SourceIP); ip != "" {
			labels["source_ip"] = ip
		}
		return key, labels

	case "hostname":
		key := strings.TrimSpace(entry.Hostname)
		if key == "" {
			key = "unknown"
		}
		labels["hostname"] = key
		if d := strings.TrimSpace(entry.DeviceID); d != "" {
			labels["device_id"] = d
		}
		if ip := strings.TrimSpace(entry.SourceIP); ip != "" {
			labels["source_ip"] = ip
		}
		return key, labels

	case "source_ip":
		key := strings.TrimSpace(entry.SourceIP)
		if key == "" {
			key = "unknown"
		}
		labels["source_ip"] = key
		if d := strings.TrimSpace(entry.DeviceID); d != "" {
			labels["device_id"] = d
		}
		if h := strings.TrimSpace(entry.Hostname); h != "" {
			labels["hostname"] = h
		}
		return key, labels

	case "topic":
		key := strings.TrimSpace(entry.Topic)
		if key == "" {
			key = "unknown"
		}
		labels["topic"] = key
		return key, labels

	case "severity":
		key := strings.TrimSpace(entry.Severity)
		if key == "" {
			key = "unknown"
		}
		labels["severity"] = key
		return key, labels

	default:
		return "all", labels
	}
}
