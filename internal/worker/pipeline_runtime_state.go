package worker

// This file defines pipeline runtime state worker behavior, background lifecycle, and runtime state updates.

import (
	"reflect"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/lollinoo/theia/internal/collector"
	"github.com/lollinoo/theia/internal/domain"
	"github.com/lollinoo/theia/internal/polling"
	"github.com/lollinoo/theia/internal/ws"
)

type pipelineRuntimeState struct {
	mu                   sync.RWMutex
	lastSnapshot         *ws.SnapshotPayload
	overviewVersion      uint64
	overviewStreamID     string
	overviewJournal      *overviewJournal
	topologyVersion      uint64
	alertVersion         uint64
	promStatus           ws.PrometheusStatusPayload
	hostnames            map[uuid.UUID]string
	hostnameObservedAt   map[uuid.UUID]time.Time
	externalPromAlerts   map[uuid.UUID][]domain.AlertState
	nativeAlerts         map[uuid.UUID][]domain.AlertState
	alerts               map[uuid.UUID][]domain.AlertState
	previousAlertRuntime map[uuid.UUID]ws.DeviceRuntimeDTO
	lastPollingHealth    polling.HealthSnapshot
	lastPollingHealthAt  time.Time
	prevCounters         map[uuid.UUID]map[string]collector.CounterBaseline
	counterWalkCooldowns map[uuid.UUID]map[string]counterWalkCooldownState
	prevHashes           *sectionHashes
	now                  func() time.Time
}

type counterWalkCooldownState struct {
	ConsecutiveTimeouts int
	BackoffLevel        int
	CooldownUntil       time.Time
	LastAttemptAt       time.Time
	LastSuccessAt       time.Time
	LastResult          string
}

func newPipelineRuntimeState(initialPromStatus ws.PrometheusStatusPayload) *pipelineRuntimeState {
	return &pipelineRuntimeState{
		lastSnapshot:         ws.EmptySnapshot(),
		overviewStreamID:     uuid.NewString(),
		overviewJournal:      newOverviewJournal(overviewJournalCapacity, overviewJournalMaxBytes),
		promStatus:           initialPromStatus,
		hostnames:            make(map[uuid.UUID]string),
		hostnameObservedAt:   make(map[uuid.UUID]time.Time),
		externalPromAlerts:   make(map[uuid.UUID][]domain.AlertState),
		nativeAlerts:         make(map[uuid.UUID][]domain.AlertState),
		alerts:               make(map[uuid.UUID][]domain.AlertState),
		previousAlertRuntime: make(map[uuid.UUID]ws.DeviceRuntimeDTO),
		prevCounters:         make(map[uuid.UUID]map[string]collector.CounterBaseline),
		counterWalkCooldowns: make(map[uuid.UUID]map[string]counterWalkCooldownState),
		now:                  time.Now,
	}
}

func (s *pipelineRuntimeState) getOverviewSnapshot() (*ws.SnapshotPayload, uint64) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return ws.CloneSnapshot(s.lastSnapshot), s.overviewVersion
}

func (s *pipelineRuntimeState) isPromAvailable() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.promStatus.Enabled && s.promStatus.Available
}

func (s *pipelineRuntimeState) getPrometheusStatus() ws.PrometheusStatusPayload {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.promStatus
}

func (s *pipelineRuntimeState) getAlerts() ws.AlertMessagePayload {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return ws.AlertMessagePayload{
		Version: s.alertVersion,
		Alerts:  ws.AlertsToDTOs(flattenAlerts(cloneAlertGroups(s.alerts))),
	}
}

func (s *pipelineRuntimeState) setAlerts(next map[uuid.UUID][]domain.AlertState) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	previous := ws.AlertsToDTOs(flattenAlerts(cloneAlertGroups(s.alerts)))
	s.externalPromAlerts = cloneAlertGroups(next)
	merged := mergeAlertGroups(s.externalPromAlerts, s.nativeAlerts)
	current := ws.AlertsToDTOs(flattenAlerts(cloneAlertGroups(merged)))
	changed := !reflect.DeepEqual(previous, current)
	s.alerts = merged
	if changed {
		s.alertVersion++
	}
	return changed
}

func (s *pipelineRuntimeState) setNativeAlerts(next map[uuid.UUID][]domain.AlertState) bool {
	filtered := filterNativeFiringAlertGroups(next)

	s.mu.Lock()
	defer s.mu.Unlock()

	previous := ws.AlertsToDTOs(flattenAlerts(cloneAlertGroups(s.alerts)))
	s.nativeAlerts = filtered
	merged := mergeAlertGroups(s.externalPromAlerts, s.nativeAlerts)
	current := ws.AlertsToDTOs(flattenAlerts(cloneAlertGroups(merged)))
	changed := !reflect.DeepEqual(previous, current)
	s.alerts = merged
	if changed {
		s.alertVersion++
	}
	return changed
}

func (s *pipelineRuntimeState) getExternalAlerts() []domain.AlertState {
	s.mu.RLock()
	flattened := flattenAlerts(cloneAlertGroups(s.externalPromAlerts))
	s.mu.RUnlock()

	sort.Slice(flattened, func(i, j int) bool {
		if flattened[i].DeviceID != flattened[j].DeviceID {
			return flattened[i].DeviceID.String() < flattened[j].DeviceID.String()
		}
		if flattened[i].Severity != flattened[j].Severity {
			return flattened[i].Severity < flattened[j].Severity
		}
		if flattened[i].AlertName != flattened[j].AlertName {
			return flattened[i].AlertName < flattened[j].AlertName
		}
		if flattened[i].State != flattened[j].State {
			return flattened[i].State < flattened[j].State
		}
		if flattened[i].Summary != flattened[j].Summary {
			return flattened[i].Summary < flattened[j].Summary
		}
		return flattened[i].Instance < flattened[j].Instance
	})

	return flattened
}

type alertDedupeKey struct {
	deviceID  uuid.UUID
	alertName string
}

// filterNativeFiringAlertGroups keeps only device-scoped firing alerts so pending
// or resolved native incidents never leak into MessageTypeAlert.
func filterNativeFiringAlertGroups(in map[uuid.UUID][]domain.AlertState) map[uuid.UUID][]domain.AlertState {
	if len(in) == 0 {
		return nil
	}

	out := make(map[uuid.UUID][]domain.AlertState, len(in))
	for deviceID, alerts := range in {
		if deviceID == uuid.Nil {
			continue
		}
		for _, alert := range alerts {
			mapped := alert
			if mapped.DeviceID == uuid.Nil {
				mapped.DeviceID = deviceID
			}
			if mapped.DeviceID == uuid.Nil {
				continue
			}
			if !strings.EqualFold(strings.TrimSpace(mapped.State), "firing") {
				continue
			}
			mapped.State = "firing"
			out[mapped.DeviceID] = append(out[mapped.DeviceID], mapped)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// mergeAlertGroups combines native firing alerts with external Prometheus alerts,
// giving native alerts precedence on matching (deviceID, alertName) pairs.
func mergeAlertGroups(
	external map[uuid.UUID][]domain.AlertState,
	native map[uuid.UUID][]domain.AlertState,
) map[uuid.UUID][]domain.AlertState {
	if len(external) == 0 && len(native) == 0 {
		return make(map[uuid.UUID][]domain.AlertState)
	}

	merged := make(map[uuid.UUID][]domain.AlertState, len(external)+len(native))
	nativeSeen := make(map[alertDedupeKey]struct{})

	for deviceID, alerts := range native {
		if deviceID == uuid.Nil {
			continue
		}
		for _, alert := range alerts {
			mapped := alert
			if mapped.DeviceID == uuid.Nil {
				mapped.DeviceID = deviceID
			}
			if mapped.DeviceID == uuid.Nil || !strings.EqualFold(strings.TrimSpace(mapped.State), "firing") {
				continue
			}
			mapped.State = "firing"
			merged[mapped.DeviceID] = append(merged[mapped.DeviceID], mapped)
			nativeSeen[alertDedupeKey{deviceID: mapped.DeviceID, alertName: mapped.AlertName}] = struct{}{}
		}
	}

	for deviceID, alerts := range external {
		for _, alert := range alerts {
			mapped := alert
			if mapped.DeviceID == uuid.Nil {
				mapped.DeviceID = deviceID
			}
			if _, shadowed := nativeSeen[alertDedupeKey{deviceID: mapped.DeviceID, alertName: mapped.AlertName}]; shadowed {
				continue
			}
			merged[mapped.DeviceID] = append(merged[mapped.DeviceID], mapped)
		}
	}

	return merged
}

func (s *pipelineRuntimeState) setPrometheusStatus(status ws.PrometheusStatusPayload) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	changed := s.promStatus != status
	s.promStatus = status
	return changed
}

func (s *pipelineRuntimeState) recordPrometheusHostname(deviceID uuid.UUID, hostname string) {
	if hostname == "" {
		return
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.hostnames[deviceID] = hostname
	s.hostnameObservedAt[deviceID] = s.clockNow()
}

func (s *pipelineRuntimeState) clearPrometheusHostnames() {
	s.mu.Lock()
	defer s.mu.Unlock()
	clear(s.hostnames)
	clear(s.hostnameObservedAt)
}

func (s *pipelineRuntimeState) resetDeviceRuntime(deviceID uuid.UUID) {
	if s == nil || deviceID == uuid.Nil {
		return
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.prevCounters, deviceID)
	delete(s.counterWalkCooldowns, deviceID)
	delete(s.hostnames, deviceID)
	delete(s.hostnameObservedAt, deviceID)
}

func (s *pipelineRuntimeState) ShouldSkipCounterWalk(deviceID uuid.UUID, operation string, now time.Time) bool {
	if s == nil || deviceID == uuid.Nil || operation == "" {
		return false
	}
	if now.IsZero() {
		now = s.clockNow()
	}
	now = now.UTC()

	s.mu.Lock()
	defer s.mu.Unlock()
	operations := s.counterWalkCooldowns[deviceID]
	if len(operations) == 0 {
		return false
	}
	state := operations[operation]
	return !state.CooldownUntil.IsZero() && now.Before(state.CooldownUntil)
}

func (s *pipelineRuntimeState) RecordCounterWalkResult(deviceID uuid.UUID, operation string, result string, now time.Time, expectedInterval time.Duration) {
	if s == nil || deviceID == uuid.Nil || operation == "" {
		return
	}
	if result == "skipped_cooldown" {
		return
	}
	if now.IsZero() {
		now = s.clockNow()
	}
	now = now.UTC()

	s.mu.Lock()
	defer s.mu.Unlock()
	switch result {
	case "success":
		s.clearCounterWalkCooldownLocked(deviceID, operation)
	case "timeout":
		if s.counterWalkCooldowns == nil {
			s.counterWalkCooldowns = make(map[uuid.UUID]map[string]counterWalkCooldownState)
		}
		operations := s.counterWalkCooldowns[deviceID]
		if operations == nil {
			operations = make(map[string]counterWalkCooldownState)
			s.counterWalkCooldowns[deviceID] = operations
		}
		state := operations[operation]
		state.ConsecutiveTimeouts++
		state.LastAttemptAt = now
		state.LastResult = result
		if state.ConsecutiveTimeouts >= 2 {
			duration := counterWalkCooldownDuration(expectedInterval, state.BackoffLevel)
			state.CooldownUntil = now.Add(duration)
			state.BackoffLevel++
		}
		operations[operation] = state
	default:
		s.clearCounterWalkCooldownLocked(deviceID, operation)
	}
}

func (s *pipelineRuntimeState) clearCounterWalkCooldownLocked(deviceID uuid.UUID, operation string) {
	operations := s.counterWalkCooldowns[deviceID]
	if len(operations) == 0 {
		return
	}
	delete(operations, operation)
	if len(operations) == 0 {
		delete(s.counterWalkCooldowns, deviceID)
	}
}

func counterWalkCooldownDuration(expectedInterval time.Duration, backoffLevel int) time.Duration {
	const (
		minCooldown = time.Minute
		maxCooldown = 30 * time.Minute
	)
	if expectedInterval <= 0 {
		expectedInterval = minCooldown
	}
	duration := expectedInterval
	for i := 0; i < backoffLevel; i++ {
		if duration >= maxCooldown/2 {
			duration = maxCooldown
			break
		}
		duration *= 2
	}
	if duration < minCooldown {
		return minCooldown
	}
	if duration > maxCooldown {
		return maxCooldown
	}
	return duration
}

func (s *pipelineRuntimeState) prunePrometheusHostnames() {
	cutoff := s.clockNow().Add(-prometheusEnrichmentRetention)

	s.mu.Lock()
	defer s.mu.Unlock()
	for deviceID, observedAt := range s.hostnameObservedAt {
		if observedAt.After(cutoff) {
			continue
		}
		delete(s.hostnameObservedAt, deviceID)
		delete(s.hostnames, deviceID)
	}
}

func (s *pipelineRuntimeState) clockNow() time.Time {
	if s != nil && s.now != nil {
		return s.now().UTC()
	}
	return time.Now().UTC()
}

func (p *PipelineOrchestrator) ResetDeviceRuntime(deviceID uuid.UUID) {
	if p == nil || deviceID == uuid.Nil {
		return
	}
	p.clearStaticPersistenceDedupe(deviceID)
	if p.runtime != nil {
		p.runtime.resetDeviceRuntime(deviceID)
	}
	if p.stateStore != nil {
		p.stateStore.Remove(deviceID)
	}
}

func (p *PipelineOrchestrator) clearStaticPersistenceDedupe(deviceID uuid.UUID) {
	if p == nil || deviceID == uuid.Nil {
		return
	}
	p.staticPersistenceMu.Lock()
	defer p.staticPersistenceMu.Unlock()
	delete(p.staticPersistenceCache, deviceID)
}
