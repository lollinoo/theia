package evaluator

// This file implements deterministic alert fingerprinting, threshold/hysteresis
// condition evaluation, and the ok -> pending -> firing -> resolved state machine
// with silence suppression, history recording, notification enqueueing, and WS signaling.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/lollinoo/theia/internal/domain"
	"github.com/lollinoo/theia/internal/logging"
	"github.com/lollinoo/theia/internal/ws"
)

// AlertEvaluationCandidate represents one evaluated metric or log series for a rule.
type AlertEvaluationCandidate struct {
	Fingerprint string
	Labels      map[string]string
	Value       *float64
	Breaching   bool
	DeviceID    *string
	Hostname    string
}

type instanceKey struct {
	ruleID      string
	fingerprint string
}

// ComputeFingerprint returns the deterministic 64-character lowercase hex SHA-256
// fingerprint over ruleID and sorted label key=value pairs separated by NUL bytes.
func ComputeFingerprint(ruleID string, labels map[string]string) string {
	h := sha256.New()
	h.Write([]byte(ruleID))
	h.Write([]byte{0})

	if len(labels) > 0 {
		keys := make([]string, 0, len(labels))
		for k := range labels {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			h.Write([]byte(k))
			h.Write([]byte{'='})
			h.Write([]byte(labels[k]))
			h.Write([]byte{0})
		}
	}

	return hex.EncodeToString(h.Sum(nil))
}

// EvaluateCondition evaluates value against cond.Operator and cond.Threshold.
// When currentlyFiring is true and cond.ResolveThreshold is configured, hysteresis
// keeps the series breaching until value crosses the resolve threshold.
func EvaluateCondition(cond domain.AlertCondition, value float64, currentlyFiring bool) bool {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return false
	}

	op := cond.Operator
	if op == "" || op == domain.AlertConditionOpPresent {
		return true
	}
	if cond.Threshold == nil || math.IsNaN(*cond.Threshold) || math.IsInf(*cond.Threshold, 0) {
		return false
	}

	if currentlyFiring && cond.ResolveThreshold != nil &&
		!math.IsNaN(*cond.ResolveThreshold) && !math.IsInf(*cond.ResolveThreshold, 0) {
		rt := *cond.ResolveThreshold
		switch op {
		case domain.AlertConditionOpGT, domain.AlertConditionOpGTE:
			return value > rt
		case domain.AlertConditionOpLT, domain.AlertConditionOpLTE:
			return value < rt
		}
	}

	th := *cond.Threshold
	switch op {
	case domain.AlertConditionOpGT:
		return value > th
	case domain.AlertConditionOpGTE:
		return value >= th
	case domain.AlertConditionOpLT:
		return value < th
	case domain.AlertConditionOpLTE:
		return value <= th
	case domain.AlertConditionOpEQ:
		return value == th
	case domain.AlertConditionOpNEQ:
		return value != th
	default:
		return false
	}
}

// applyRuleEvaluation reconciles evaluated candidates against in-memory active instances
// for a single rule, persisting state transitions, history events, notifications, and WS signals.
// Returns true if firing device alerts may have changed and pipeline sync is needed.
func (e *Evaluator) applyRuleEvaluation(
	ctx context.Context,
	rule domain.AlertRule,
	candidates []AlertEvaluationCandidate,
	compiledSilences []CompiledSilence,
	now time.Time,
) bool {
	seenBreaching := make(map[string]struct{}, len(candidates))
	pipelineDirty := false

	for _, cand := range candidates {
		if !cand.Breaching {
			continue
		}
		seenBreaching[cand.Fingerprint] = struct{}{}
		if e.handleBreachingCandidate(ctx, rule, cand, compiledSilences, now) {
			pipelineDirty = true
		}
	}

	// Snapshot currently active instances for this rule that were not breaching this tick.
	var stale []domain.AlertInstance
	e.mu.Lock()
	for k, inst := range e.activeInstances {
		if k.ruleID != rule.ID {
			continue
		}
		if _, ok := seenBreaching[k.fingerprint]; !ok {
			stale = append(stale, cloneAlertInstance(inst))
		}
	}
	e.mu.Unlock()

	for _, inst := range stale {
		if e.handleClearedInstance(ctx, rule, inst, compiledSilences, now) {
			pipelineDirty = true
		}
	}

	return pipelineDirty
}

func (e *Evaluator) handleBreachingCandidate(
	ctx context.Context,
	rule domain.AlertRule,
	cand AlertEvaluationCandidate,
	compiledSilences []CompiledSilence,
	now time.Time,
) bool {
	key := instanceKey{ruleID: rule.ID, fingerprint: cand.Fingerprint}

	e.mu.Lock()
	existing, hasExisting := e.activeInstances[key]
	if hasExisting {
		existing = cloneAlertInstance(existing)
	}
	delete(e.resolvePendingSince, key)
	e.mu.Unlock()

	renderedAnnotations, summary, description := renderRuleAnnotations(rule, cand.Labels, cand.Value)
	areaIDs := e.lookupDeviceAreaIDs(cand.DeviceID)
	silenced, silenceIDs := MatchCompiledSilences(rule, cand, areaIDs, compiledSilences, now)
	if silenceIDs == nil {
		silenceIDs = []string{}
	}

	forDuration := time.Duration(rule.ForSeconds) * time.Second
	repeatInterval := time.Duration(rule.RepeatIntervalSeconds) * time.Second

	// Case 1: New alert (ok -> pending or ok -> firing).
	if !hasExisting || existing.State == domain.AlertInstanceStateResolved {
		inst := domain.AlertInstance{
			ID:          uuid.NewString(),
			RuleID:      rule.ID,
			RuleUID:     rule.UID,
			RuleName:    rule.Name,
			RuleGroup:   rule.RuleGroup,
			Kind:        rule.Kind,
			IsBuiltin:   rule.IsBuiltin,
			Fingerprint: cand.Fingerprint,
			Severity:    rule.Severity,
			DeviceID:    cloneStringPtr(cand.DeviceID),
			Hostname:    cand.Hostname,
			Labels:      cloneStringMap(cand.Labels),
			Annotations: renderedAnnotations,
			Summary:     summary,
			Description: description,
			Value:       cloneFloatPtr(cand.Value),
			LastEvalAt:  now,
			Silenced:    silenced,
			SilenceIDs:  silenceIDs,
			UpdatedAt:   now,
		}

		if forDuration > 0 {
			pendingAt := now
			inst.State = domain.AlertInstanceStatePending
			inst.PendingSince = &pendingAt
			saved := e.persistUpsertInstance(ctx, inst)
			e.setActiveInstance(key, saved)
			e.emitAlertEvent("pending", rule.ID, saved.DeviceID, saved.Severity, saved.State, now)
			return false
		}

		firingAt := now
		inst.State = domain.AlertInstanceStateFiring
		inst.FiringSince = &firingAt
		shouldNotify := !silenced && len(rule.ChannelIDs) > 0
		if shouldNotify {
			notifiedAt := now
			inst.LastNotifiedAt = &notifiedAt
		}
		saved := e.persistUpsertInstance(ctx, inst)
		e.setActiveInstance(key, saved)

		e.appendHistory(ctx, rule, saved, domain.AlertHistoryEventFiring, "ok", string(domain.AlertInstanceStateFiring), nil, now)
		if silenced {
			e.appendHistory(ctx, rule, saved, domain.AlertHistoryEventSilenced, string(domain.AlertInstanceStateFiring), string(domain.AlertInstanceStateFiring), map[string]any{"silence_ids": silenceIDs}, now)
		}
		if shouldNotify {
			e.enqueueNotification(rule, saved, "firing")
		}
		e.emitAlertEvent("firing", rule.ID, saved.DeviceID, saved.Severity, saved.State, now)
		return saved.DeviceID != nil
	}

	// Update mutable metadata on existing active instance.
	prevSummary := existing.Summary
	prevSeverity := existing.Severity
	prevDeviceID := existing.DeviceID
	wasSilenced := existing.Silenced

	existing.RuleUID = rule.UID
	existing.RuleName = rule.Name
	existing.RuleGroup = rule.RuleGroup
	existing.Kind = rule.Kind
	existing.IsBuiltin = rule.IsBuiltin
	existing.Severity = rule.Severity
	existing.DeviceID = cloneStringPtr(cand.DeviceID)
	existing.Hostname = cand.Hostname
	existing.Labels = cloneStringMap(cand.Labels)
	existing.Annotations = renderedAnnotations
	existing.Summary = summary
	existing.Description = description
	existing.Value = cloneFloatPtr(cand.Value)
	existing.LastEvalAt = now
	existing.Silenced = silenced
	existing.SilenceIDs = silenceIDs
	existing.UpdatedAt = now

	// Case 2: Existing pending -> check if for_seconds elapsed.
	if existing.State == domain.AlertInstanceStatePending {
		if existing.PendingSince == nil {
			pendingAt := now
			existing.PendingSince = &pendingAt
		}
		if now.Sub(*existing.PendingSince) >= forDuration {
			firingAt := now
			existing.State = domain.AlertInstanceStateFiring
			existing.FiringSince = &firingAt
			existing.ResolvedAt = nil

			shouldNotify := !silenced && len(rule.ChannelIDs) > 0
			if shouldNotify {
				notifiedAt := now
				existing.LastNotifiedAt = &notifiedAt
			}

			saved := e.persistUpsertInstance(ctx, existing)
			e.setActiveInstance(key, saved)

			e.appendHistory(ctx, rule, saved, domain.AlertHistoryEventFiring, string(domain.AlertInstanceStatePending), string(domain.AlertInstanceStateFiring), nil, now)
			if silenced {
				e.appendHistory(ctx, rule, saved, domain.AlertHistoryEventSilenced, string(domain.AlertInstanceStateFiring), string(domain.AlertInstanceStateFiring), map[string]any{"silence_ids": silenceIDs}, now)
			}
			if shouldNotify {
				e.enqueueNotification(rule, saved, "firing")
			}
			e.emitAlertEvent("firing", rule.ID, saved.DeviceID, saved.Severity, saved.State, now)
			return saved.DeviceID != nil
		}

		saved := e.persistUpsertInstance(ctx, existing)
		e.setActiveInstance(key, saved)
		return false
	}

	// Case 3: Existing firing -> re-evaluate silences and repeat interval.
	if !wasSilenced && silenced {
		e.appendHistory(ctx, rule, existing, domain.AlertHistoryEventSilenced, string(domain.AlertInstanceStateFiring), string(domain.AlertInstanceStateFiring), map[string]any{"silence_ids": silenceIDs}, now)
		e.emitAlertEvent("silenced", rule.ID, existing.DeviceID, existing.Severity, existing.State, now)
	} else if wasSilenced && !silenced {
		e.emitAlertEvent("unsilenced", rule.ID, existing.DeviceID, existing.Severity, existing.State, now)
	}

	shouldRepeatNotify := false
	if !silenced && len(rule.ChannelIDs) > 0 {
		if existing.LastNotifiedAt == nil {
			shouldRepeatNotify = true
		} else if repeatInterval > 0 && now.Sub(*existing.LastNotifiedAt) >= repeatInterval {
			shouldRepeatNotify = true
		}
	}
	if shouldRepeatNotify {
		notifiedAt := now
		existing.LastNotifiedAt = &notifiedAt
	}

	saved := e.persistUpsertInstance(ctx, existing)
	e.setActiveInstance(key, saved)

	if shouldRepeatNotify {
		e.enqueueNotification(rule, saved, "firing")
	}

	return prevSummary != saved.Summary || prevSeverity != saved.Severity || !equalStringPtrs(prevDeviceID, saved.DeviceID)
}

func (e *Evaluator) handleClearedInstance(
	ctx context.Context,
	rule domain.AlertRule,
	inst domain.AlertInstance,
	compiledSilences []CompiledSilence,
	now time.Time,
) bool {
	key := instanceKey{ruleID: rule.ID, fingerprint: inst.Fingerprint}

	// Case 4: Transient pending cleared before for_seconds -> delete without resolved notification.
	if inst.State == domain.AlertInstanceStatePending {
		if e.repo != nil {
			if err := e.repo.DeleteAlertInstance(ctx, rule.ID, inst.Fingerprint); err != nil {
				logging.Warnf("evaluator: failed to delete transient pending alert instance (rule=%s): %v", rule.ID, err)
			}
		}
		e.removeActiveInstance(key)
		e.emitAlertEvent("resolved", rule.ID, inst.DeviceID, inst.Severity, "ok", now)
		return false
	}

	// Case 5: Firing -> respect resolve_for_seconds before resolving.
	resolveFor := time.Duration(rule.ResolveForSeconds) * time.Second
	if resolveFor > 0 {
		e.mu.Lock()
		since, exists := e.resolvePendingSince[key]
		if !exists {
			e.resolvePendingSince[key] = now
			since = now
		}
		e.mu.Unlock()

		if now.Sub(since) < resolveFor {
			inst.LastEvalAt = now
			inst.UpdatedAt = now
			saved := e.persistUpsertInstance(ctx, inst)
			e.setActiveInstance(key, saved)
			return false
		}
	}

	// Transition firing -> resolved.
	cand := AlertEvaluationCandidate{
		Fingerprint: inst.Fingerprint,
		Labels:      inst.Labels,
		Value:       inst.Value,
		DeviceID:    inst.DeviceID,
		Hostname:    inst.Hostname,
	}
	areaIDs := e.lookupDeviceAreaIDs(inst.DeviceID)
	silenced, silenceIDs := MatchCompiledSilences(rule, cand, areaIDs, compiledSilences, now)
	if silenceIDs == nil {
		silenceIDs = []string{}
	}

	resolvedAt := now
	inst.State = domain.AlertInstanceStateResolved
	inst.ResolvedAt = &resolvedAt
	inst.LastEvalAt = now
	inst.Silenced = silenced
	inst.SilenceIDs = silenceIDs
	inst.UpdatedAt = now

	saved := e.persistUpsertInstance(ctx, inst)
	e.removeActiveInstance(key)

	e.appendHistory(ctx, rule, saved, domain.AlertHistoryEventResolved, string(domain.AlertInstanceStateFiring), string(domain.AlertInstanceStateResolved), nil, now)

	if inst.LastNotifiedAt != nil && !silenced && rule.NotifyOnResolve && len(rule.ChannelIDs) > 0 {
		e.enqueueNotification(rule, saved, "resolved")
	}

	e.emitAlertEvent("resolved", rule.ID, saved.DeviceID, saved.Severity, saved.State, now)
	return saved.DeviceID != nil
}

func (e *Evaluator) persistUpsertInstance(ctx context.Context, inst domain.AlertInstance) domain.AlertInstance {
	if e.repo == nil {
		return inst
	}
	saved, err := e.repo.UpsertAlertInstance(ctx, &inst)
	if err != nil {
		logging.Warnf("evaluator: failed to upsert alert instance (rule=%s, state=%s): %v", inst.RuleID, inst.State, err)
		return inst
	}
	if saved == nil {
		return inst
	}
	// Preserve in-memory silence IDs which are computed dynamically per tick.
	saved.SilenceIDs = append([]string(nil), inst.SilenceIDs...)
	if saved.SilenceIDs == nil {
		saved.SilenceIDs = []string{}
	}
	return *saved
}

func (e *Evaluator) appendHistory(
	ctx context.Context,
	rule domain.AlertRule,
	inst domain.AlertInstance,
	eventType domain.AlertHistoryEventType,
	previousState string,
	state string,
	details map[string]any,
	now time.Time,
) {
	if e.repo == nil {
		return
	}
	ruleID := rule.ID
	if details == nil {
		details = map[string]any{}
	}
	evt := &domain.AlertHistoryEvent{
		ID:            uuid.NewString(),
		RuleID:        &ruleID,
		RuleUID:       rule.UID,
		RuleName:      rule.Name,
		Fingerprint:   inst.Fingerprint,
		EventType:     eventType,
		PreviousState: previousState,
		State:         state,
		Severity:      inst.Severity,
		DeviceID:      cloneStringPtr(inst.DeviceID),
		Hostname:      inst.Hostname,
		Summary:       inst.Summary,
		Value:         cloneFloatPtr(inst.Value),
		Labels:        cloneStringMap(inst.Labels),
		Details:       details,
		CreatedAt:     now,
	}
	if err := e.repo.AppendAlertHistory(ctx, evt); err != nil {
		logging.Warnf("evaluator: failed to append alert history (rule=%s, event=%s): %v", rule.ID, eventType, err)
	}
}

func (e *Evaluator) enqueueNotification(rule domain.AlertRule, inst domain.AlertInstance, eventType string) {
	if e.notifier == nil || len(rule.ChannelIDs) == 0 {
		return
	}
	channelIDs := append([]string(nil), rule.ChannelIDs...)
	e.notifier.EnqueueAlertNotification(rule, cloneAlertInstance(inst), eventType, channelIDs)
}

func (e *Evaluator) emitAlertEvent(
	eventType string,
	ruleID string,
	deviceID *string,
	severity domain.AlertSeverity,
	state domain.AlertInstanceState,
	now time.Time,
) {
	if e.broadcaster == nil {
		return
	}
	devStr := ""
	if deviceID != nil {
		devStr = *deviceID
	}
	e.broadcaster.Broadcast(ws.NewMonitoringAlertEventMessage(ws.MonitoringAlertEventPayload{
		EventType:  eventType,
		RuleID:     ruleID,
		DeviceID:   devStr,
		Severity:   string(severity),
		State:      string(state),
		OccurredAt: now.UTC().Format(time.RFC3339),
	}))
}

func (e *Evaluator) setActiveInstance(key instanceKey, inst domain.AlertInstance) {
	e.mu.Lock()
	e.activeInstances[key] = cloneAlertInstance(inst)
	e.mu.Unlock()
}

func (e *Evaluator) removeActiveInstance(key instanceKey) {
	e.mu.Lock()
	delete(e.activeInstances, key)
	delete(e.resolvePendingSince, key)
	e.mu.Unlock()
}

func (e *Evaluator) lookupDeviceAreaIDs(deviceID *string) []string {
	if deviceID == nil || e.deviceLookup == nil {
		return nil
	}
	parsed, err := uuid.Parse(strings.TrimSpace(*deviceID))
	if err != nil || parsed == uuid.Nil {
		return nil
	}
	dev, ok, err := e.deviceLookup.GetDeviceByID(parsed)
	if err != nil || !ok || len(dev.AreaIDs) == 0 {
		return nil
	}
	areaIDs := make([]string, 0, len(dev.AreaIDs))
	for _, id := range dev.AreaIDs {
		if id != uuid.Nil {
			areaIDs = append(areaIDs, id.String())
		}
	}
	return areaIDs
}

func cloneAlertInstance(inst domain.AlertInstance) domain.AlertInstance {
	cloned := inst
	cloned.DeviceID = cloneStringPtr(inst.DeviceID)
	cloned.Labels = cloneStringMap(inst.Labels)
	cloned.Annotations = cloneStringMap(inst.Annotations)
	cloned.Value = cloneFloatPtr(inst.Value)
	cloned.PendingSince = cloneTimePtr(inst.PendingSince)
	cloned.FiringSince = cloneTimePtr(inst.FiringSince)
	cloned.ResolvedAt = cloneTimePtr(inst.ResolvedAt)
	cloned.LastNotifiedAt = cloneTimePtr(inst.LastNotifiedAt)
	if inst.SilenceIDs != nil {
		cloned.SilenceIDs = append([]string(nil), inst.SilenceIDs...)
	}
	return cloned
}

func cloneStringMap(m map[string]string) map[string]string {
	if m == nil {
		return map[string]string{}
	}
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func cloneStringPtr(p *string) *string {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func cloneFloatPtr(p *float64) *float64 {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func cloneTimePtr(p *time.Time) *time.Time {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func equalStringPtrs(a, b *string) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}
