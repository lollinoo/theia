package evaluator

// This file implements PromQL/MetricsQL metric alert rule evaluation against
// the narrow QueryService interface, supporting implicit presence, threshold
// comparisons, hysteresis, NaN/Inf filtering, and device identity resolution.

import (
	"context"
	"errors"
	"math"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/lollinoo/theia/internal/domain"
	"github.com/lollinoo/theia/internal/monitoringquery"
)

// evaluateMetricRule executes a PromQL/MetricsQL instant query for rule and builds
// evaluation candidates with breaching state (honoring hysteresis for already-firing instances).
func evaluateMetricRule(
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

	dsID := ""
	if rule.DatasourceID != nil {
		dsID = strings.TrimSpace(*rule.DatasourceID)
	}
	timeoutSec := int(timeout.Seconds())
	if timeoutSec <= 0 {
		timeoutSec = monitoringquery.DefaultTimeoutSeconds
	}

	res, err := querySvc.InstantQuery(ctx, monitoringquery.InstantQueryRequest{
		DatasourceID:   dsID,
		Query:          rule.QueryExpr,
		Time:           now,
		TimeoutSeconds: timeoutSec,
	})
	if err != nil {
		return nil, err
	}
	if res == nil || len(res.Series) == 0 {
		return nil, nil
	}

	candidates := make([]AlertEvaluationCandidate, 0, len(res.Series))
	for _, series := range res.Series {
		if series.Value.Value == nil {
			continue
		}
		val := *series.Value.Value
		if math.IsNaN(val) || math.IsInf(val, 0) {
			continue
		}

		labels := mergeRuleAndSeriesLabels(rule.Labels, series.Metric)
		deviceID, hostname := resolveCandidateDevice(labels, deviceLookup)
		if deviceID != nil && labels["device_id"] == "" {
			labels["device_id"] = *deviceID
		}
		if hostname != "" && labels["hostname"] == "" {
			labels["hostname"] = hostname
		}

		fp := ComputeFingerprint(rule.ID, labels)
		currentlyFiring := firingFingerprints != nil && firingFingerprints[fp]
		breaching := EvaluateCondition(rule.Condition, val, currentlyFiring)

		valCopy := val
		candidates = append(candidates, AlertEvaluationCandidate{
			Fingerprint: fp,
			Labels:      labels,
			Value:       &valCopy,
			Breaching:   breaching,
			DeviceID:    deviceID,
			Hostname:    hostname,
		})
	}

	return candidates, nil
}

// resolveCandidateDevice resolves a canonical device UUID and hostname from series labels
// via labels["device_id"] or DeviceLookup.LookupDeviceByIP(labels["ip"] / labels["source_ip"]).
func resolveCandidateDevice(labels map[string]string, deviceLookup DeviceLookup) (*string, string) {
	hostname := strings.TrimSpace(labels["hostname"])
	if hostname == "" {
		hostname = strings.TrimSpace(labels["instance"])
	}

	if rawID := strings.TrimSpace(labels["device_id"]); rawID != "" {
		if parsed, err := uuid.Parse(rawID); err == nil && parsed != uuid.Nil {
			canonical := parsed.String()
			if hostname == "" && deviceLookup != nil {
				if dev, ok, err := deviceLookup.GetDeviceByID(parsed); err == nil && ok {
					hostname = strings.TrimSpace(dev.Hostname)
				}
			}
			return &canonical, hostname
		}
	}

	if deviceLookup != nil {
		ip := strings.TrimSpace(labels["ip"])
		if ip == "" {
			ip = strings.TrimSpace(labels["source_ip"])
		}
		if ip != "" {
			if match, ok := deviceLookup.LookupDeviceByIP(ip); ok && match.DeviceID != uuid.Nil {
				canonical := match.DeviceID.String()
				if hostname == "" {
					hostname = strings.TrimSpace(match.Hostname)
				}
				return &canonical, hostname
			}
		}
	}

	return nil, hostname
}

func mergeRuleAndSeriesLabels(ruleLabels, seriesLabels map[string]string) map[string]string {
	merged := make(map[string]string, len(ruleLabels)+len(seriesLabels))
	for k, v := range ruleLabels {
		merged[k] = v
	}
	for k, v := range seriesLabels {
		merged[k] = v
	}
	return merged
}
