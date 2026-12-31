package worker

// This file exercises pipeline runtime state behavior so refactors preserve the documented contract.

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/lollinoo/theia/internal/collector"
	"github.com/lollinoo/theia/internal/domain"
	"github.com/lollinoo/theia/internal/state"
	"github.com/lollinoo/theia/internal/ws"
)

func TestPipelineRuntimeStreamInitializesUUIDAndJournal(t *testing.T) {
	runtime := newPipelineRuntimeState(ws.PrometheusStatusPayload{})

	if runtime.overviewStreamID == "" {
		t.Fatal("overview stream ID is empty")
	}
	if _, err := uuid.Parse(runtime.overviewStreamID); err != nil {
		t.Fatalf("overview stream ID %q is not a UUID: %v", runtime.overviewStreamID, err)
	}
	if runtime.overviewJournal == nil {
		t.Fatal("overview journal is nil")
	}
	if runtime.overviewJournal.capacity != overviewJournalCapacity {
		t.Fatalf("overview journal capacity = %d, want %d", runtime.overviewJournal.capacity, overviewJournalCapacity)
	}
	if runtime.overviewJournal.maxBytes != overviewJournalMaxBytes {
		t.Fatalf("overview journal max bytes = %d, want %d", runtime.overviewJournal.maxBytes, overviewJournalMaxBytes)
	}
}

func TestPipelineRuntimeStateSetAlertsIncrementsVersionOnlyOnChange(t *testing.T) {
	deviceID := uuid.New()
	runtime := newPipelineRuntimeState(ws.PrometheusStatusPayload{})

	runtime.setAlerts(map[uuid.UUID][]domain.AlertState{
		deviceID: {{
			DeviceID:  deviceID,
			Severity:  "critical",
			AlertName: "DeviceDown",
			State:     "firing",
			Summary:   "device down",
		}},
	})
	first := runtime.getAlerts()
	if first.Version != 1 {
		t.Fatalf("first alert version = %d, want 1", first.Version)
	}
	if len(first.Alerts) != 1 {
		t.Fatalf("expected 1 alert after initial set, got %d", len(first.Alerts))
	}

	runtime.setAlerts(map[uuid.UUID][]domain.AlertState{
		deviceID: {{
			DeviceID:  deviceID,
			Severity:  "critical",
			AlertName: "DeviceDown",
			State:     "firing",
			Summary:   "device down",
		}},
	})
	second := runtime.getAlerts()
	if second.Version != first.Version {
		t.Fatalf("unchanged alert version = %d, want %d", second.Version, first.Version)
	}

	runtime.setAlerts(map[uuid.UUID][]domain.AlertState{
		deviceID: {{
			DeviceID:  deviceID,
			Severity:  "warning",
			AlertName: "DeviceDown",
			State:     "firing",
			Summary:   "device down",
		}},
	})
	third := runtime.getAlerts()
	if third.Version != first.Version+1 {
		t.Fatalf("changed alert version = %d, want %d", third.Version, first.Version+1)
	}
	if len(third.Alerts) != 1 || third.Alerts[0].Severity != "warning" {
		t.Fatalf("expected updated alert payload, got %#v", third.Alerts)
	}
}

func TestPipelineRuntimeStatePrunePrometheusHostnamesDropsExpiredEntries(t *testing.T) {
	now := time.Date(2026, 4, 18, 12, 0, 0, 0, time.UTC)
	freshDeviceID := uuid.New()
	expiredDeviceID := uuid.New()
	runtime := newPipelineRuntimeState(ws.PrometheusStatusPayload{})
	runtime.now = func() time.Time { return now }

	runtime.recordPrometheusHostname(freshDeviceID, "fresh-host")
	runtime.recordPrometheusHostname(expiredDeviceID, "expired-host")

	runtime.mu.Lock()
	runtime.hostnameObservedAt[expiredDeviceID] = now.Add(-prometheusEnrichmentRetention - time.Second)
	runtime.mu.Unlock()

	runtime.prunePrometheusHostnames()

	runtime.mu.RLock()
	defer runtime.mu.RUnlock()
	if got := runtime.hostnames[freshDeviceID]; got != "fresh-host" {
		t.Fatalf("fresh hostname = %q, want %q", got, "fresh-host")
	}
	if got := runtime.hostnames[expiredDeviceID]; got != "" {
		t.Fatalf("expired hostname = %q, want empty", got)
	}
	if _, ok := runtime.hostnameObservedAt[expiredDeviceID]; ok {
		t.Fatal("expected expired observation timestamp to be pruned")
	}
	if _, ok := runtime.hostnameObservedAt[freshDeviceID]; !ok {
		t.Fatal("expected fresh observation timestamp to remain")
	}
}

func TestPipelineRuntimeStateCounterCooldownPolicy(t *testing.T) {
	deviceID := uuid.New()
	operation := "if_hc_in_octets_walk"
	now := time.Date(2026, 6, 19, 12, 0, 0, 0, time.UTC)
	runtime := newPipelineRuntimeState(ws.PrometheusStatusPayload{})

	runtime.RecordCounterWalkResult(deviceID, operation, "timeout", now, 30*time.Second)
	if runtime.ShouldSkipCounterWalk(deviceID, operation, now.Add(time.Second)) {
		t.Fatal("single timeout should not start counter walk cooldown")
	}

	runtime.RecordCounterWalkResult(deviceID, operation, "error", now.Add(2*time.Second), 30*time.Second)
	runtime.RecordCounterWalkResult(deviceID, operation, "timeout", now.Add(3*time.Second), 30*time.Second)
	if runtime.ShouldSkipCounterWalk(deviceID, operation, now.Add(4*time.Second)) {
		t.Fatal("non-timeout error should break the timeout streak")
	}

	runtime.RecordCounterWalkResult(deviceID, operation, "timeout", now.Add(5*time.Second), 30*time.Second)
	if !runtime.ShouldSkipCounterWalk(deviceID, operation, now.Add(6*time.Second)) {
		t.Fatal("two consecutive timeouts should start counter walk cooldown")
	}
	if runtime.ShouldSkipCounterWalk(deviceID, operation, now.Add(2*time.Minute)) {
		t.Fatal("counter walk cooldown should expire after the backoff window")
	}

	runtime.RecordCounterWalkResult(deviceID, operation, "success", now.Add(3*time.Minute), 30*time.Second)
	runtime.mu.RLock()
	_, ok := runtime.counterWalkCooldowns[deviceID][operation]
	runtime.mu.RUnlock()
	if ok {
		t.Fatal("success should clear counter walk cooldown state")
	}
}

func TestPipelineOrchestratorResetDeviceRuntimeClearsVolatileDeviceState(t *testing.T) {
	deviceID := uuid.New()
	store := state.NewStore()
	cpu := 42.0
	now := time.Date(2026, 4, 27, 8, 30, 0, 0, time.UTC)
	store.Update(state.StateUpdate{
		DeviceID:        deviceID,
		VolatilityClass: domain.VolatilityClassPerformance,
		Metrics: &domain.DeviceMetrics{
			DeviceID:    deviceID,
			CPUPercent:  &cpu,
			CollectedAt: now,
		},
		PollSuccess:      true,
		ExpectedInterval: 30 * time.Second,
		Timestamp:        now,
	})
	<-store.Changes()

	pipeline := &PipelineOrchestrator{
		stateStore: store,
		runtime:    newPipelineRuntimeState(ws.PrometheusStatusPayload{}),
	}
	pipeline.runtime.prevCounters[deviceID] = map[string]collector.CounterBaseline{
		"ether1": {InOctets: 100, OutOctets: 200, SampledAt: now},
	}
	pipeline.runtime.hostnames[deviceID] = "old-prom-host"
	pipeline.runtime.hostnameObservedAt[deviceID] = now

	pipeline.ResetDeviceRuntime(deviceID)

	if _, ok := store.GetDevice(deviceID); ok {
		t.Fatal("expected reset to remove device state from store")
	}

	pipeline.runtime.mu.RLock()
	_, countersPresent := pipeline.runtime.prevCounters[deviceID]
	hostname := pipeline.runtime.hostnames[deviceID]
	_, hostnameObserved := pipeline.runtime.hostnameObservedAt[deviceID]
	pipeline.runtime.mu.RUnlock()
	if countersPresent {
		t.Fatal("expected reset to remove interface counter baselines")
	}
	if hostname != "" {
		t.Fatalf("expected reset to remove prometheus hostname, got %q", hostname)
	}
	if hostnameObserved {
		t.Fatal("expected reset to remove prometheus hostname observation timestamp")
	}

	select {
	case ids := <-store.Changes():
		if len(ids) != 1 || ids[0] != deviceID {
			t.Fatalf("reset emitted changed device IDs = %v, want [%s]", ids, deviceID)
		}
	case <-time.After(100 * time.Millisecond):
		t.Fatal("expected reset to emit a state change")
	}
}

func TestPipelineOrchestratorResetDeviceRuntimeClearsStaticPersistenceDedupe(t *testing.T) {
	deviceID := uuid.New()
	pipeline := &PipelineOrchestrator{
		runtime:                newPipelineRuntimeState(ws.PrometheusStatusPayload{}),
		staticPersistenceCache: make(map[uuid.UUID]staticPersistenceCacheEntry),
	}
	pipeline.staticPersistenceCache[deviceID] = staticPersistenceCacheEntry{
		fingerprint: "old-fingerprint",
		persistedAt: time.Date(2026, 6, 17, 12, 0, 0, 0, time.UTC),
	}

	pipeline.ResetDeviceRuntime(deviceID)

	pipeline.staticPersistenceMu.Lock()
	defer pipeline.staticPersistenceMu.Unlock()
	if _, ok := pipeline.staticPersistenceCache[deviceID]; ok {
		t.Fatal("expected reset to clear static persistence dedupe entry")
	}
}

func TestPipelineRuntimeStateTwoSourceMergeAndNativePrecedence(t *testing.T) {
	deviceA := uuid.New()
	deviceB := uuid.New()
	runtime := newPipelineRuntimeState(ws.PrometheusStatusPayload{})

	if !runtime.setAlerts(map[uuid.UUID][]domain.AlertState{
		deviceA: {
			{
				DeviceID:  deviceA,
				Instance:  "10.0.0.1",
				Severity:  "warning",
				AlertName: "DeviceDown",
				State:     "firing",
				Summary:   "external device down",
			},
			{
				DeviceID:  deviceA,
				Instance:  "10.0.0.1",
				Severity:  "warning",
				AlertName: "ExternalOnlyAlert",
				State:     "firing",
				Summary:   "external only",
			},
		},
	}) {
		t.Fatal("expected initial external setAlerts to report changed")
	}

	if !runtime.setNativeAlerts(map[uuid.UUID][]domain.AlertState{
		deviceA: {
			{
				DeviceID:  deviceA,
				Severity:  "critical",
				AlertName: "DeviceDown",
				State:     "firing",
				Summary:   "native device down",
			},
		},
		deviceB: {
			{
				DeviceID:  deviceB,
				Severity:  "warning",
				AlertName: "HighCPU",
				State:     "firing",
				Summary:   "native high cpu",
			},
		},
	}) {
		t.Fatal("expected setNativeAlerts to report changed")
	}

	merged := runtime.getAlerts()
	if merged.Version != 2 {
		t.Fatalf("merged alert version = %d, want 2", merged.Version)
	}
	if len(merged.Alerts) != 3 {
		t.Fatalf("expected 3 deduplicated alerts (native DeviceDown + external ExternalOnlyAlert + native HighCPU), got %#v", merged.Alerts)
	}

	byKey := make(map[string]ws.AlertDTO, len(merged.Alerts))
	for _, alert := range merged.Alerts {
		byKey[alert.DeviceID+":"+alert.AlertName] = alert
	}
	if got := byKey[deviceA.String()+":DeviceDown"]; got.Severity != "critical" || got.Summary != "native device down" {
		t.Fatalf("expected native alert to take precedence on (deviceID, alertName), got %#v", got)
	}
	if got := byKey[deviceA.String()+":ExternalOnlyAlert"]; got.Summary != "external only" {
		t.Fatalf("expected non-overlapping external alert to remain, got %#v", got)
	}
	if got := byKey[deviceB.String()+":HighCPU"]; got.Summary != "native high cpu" {
		t.Fatalf("expected native alert for deviceB to be present, got %#v", got)
	}

	// External snapshot must stay separate, deterministic, and cloned.
	ext := runtime.getExternalAlerts()
	if len(ext) != 2 {
		t.Fatalf("expected 2 external alerts, got %#v", ext)
	}
	ext[0].Summary = "mutated"
	extAgain := runtime.getExternalAlerts()
	if extAgain[0].Summary == "mutated" {
		t.Fatal("expected getExternalAlerts to return a cloned snapshot")
	}
}

func TestPipelineRuntimeStateSetNativeAlertsFiltersNonFiringAndNilDevice(t *testing.T) {
	deviceID := uuid.New()
	runtime := newPipelineRuntimeState(ws.PrometheusStatusPayload{})

	// Only pending, resolved, and uuid.Nil alerts must be filtered out with no version bump.
	changed := runtime.setNativeAlerts(map[uuid.UUID][]domain.AlertState{
		uuid.Nil: {
			{
				DeviceID:  uuid.Nil,
				Severity:  "critical",
				AlertName: "FleetAlert",
				State:     "firing",
				Summary:   "fleet wide",
			},
		},
		deviceID: {
			{
				DeviceID:  deviceID,
				Severity:  "warning",
				AlertName: "PendingAlert",
				State:     "pending",
				Summary:   "not yet firing",
			},
			{
				DeviceID:  deviceID,
				Severity:  "warning",
				AlertName: "ResolvedAlert",
				State:     "resolved",
				Summary:   "already resolved",
			},
			{
				DeviceID:  deviceID,
				Severity:  "info",
				AlertName: "EmptyStateAlert",
				State:     "",
				Summary:   "empty state",
			},
		},
	})
	if changed {
		t.Fatal("expected filtered-only native alerts not to report changed")
	}
	if got := runtime.getAlerts(); got.Version != 0 || len(got.Alerts) != 0 {
		t.Fatalf("expected version=0 and 0 alerts, got version=%d alerts=%#v", got.Version, got.Alerts)
	}

	// Mix firing with pending and uuid.Nil; only device-scoped firing alert is emitted.
	changed = runtime.setNativeAlerts(map[uuid.UUID][]domain.AlertState{
		uuid.Nil: {
			{
				DeviceID:  uuid.Nil,
				Severity:  "critical",
				AlertName: "FleetAlert",
				State:     "firing",
				Summary:   "fleet wide",
			},
		},
		deviceID: {
			{
				DeviceID:  deviceID,
				Severity:  "warning",
				AlertName: "PendingAlert",
				State:     "pending",
				Summary:   "still pending",
			},
			{
				Severity:  "critical",
				AlertName: "DeviceDown",
				State:     "FIRING",
				Summary:   "router down",
			},
		},
	})
	if !changed {
		t.Fatal("expected firing native alert to report changed")
	}
	got := runtime.getAlerts()
	if got.Version != 1 || len(got.Alerts) != 1 {
		t.Fatalf("expected version=1 and 1 alert, got version=%d alerts=%#v", got.Version, got.Alerts)
	}
	if got.Alerts[0].DeviceID != deviceID.String() || got.Alerts[0].AlertName != "DeviceDown" || got.Alerts[0].State != "firing" {
		t.Fatalf("unexpected emitted native alert: %#v", got.Alerts[0])
	}

	// Re-applying identical firing set (even with different pending noise) must keep alertVersion stable.
	if runtime.setNativeAlerts(map[uuid.UUID][]domain.AlertState{
		deviceID: {
			{
				DeviceID:  deviceID,
				Severity:  "info",
				AlertName: "AnotherPending",
				State:     "pending",
				Summary:   "noise",
			},
			{
				DeviceID:  deviceID,
				Severity:  "critical",
				AlertName: "DeviceDown",
				State:     "firing",
				Summary:   "router down",
			},
		},
	}) {
		t.Fatal("expected unchanged firing set to report changed=false")
	}
	if after := runtime.getAlerts(); after.Version != 1 {
		t.Fatalf("alert version = %d, want 1", after.Version)
	}
}

func TestPipelineRuntimeStateClearingOneSourcePreservesOther(t *testing.T) {
	deviceID := uuid.New()
	runtime := newPipelineRuntimeState(ws.PrometheusStatusPayload{})

	runtime.setAlerts(map[uuid.UUID][]domain.AlertState{
		deviceID: {{
			DeviceID:  deviceID,
			Severity:  "warning",
			AlertName: "DeviceDown",
			State:     "firing",
			Summary:   "prom down",
		}},
	})
	runtime.setNativeAlerts(map[uuid.UUID][]domain.AlertState{
		deviceID: {{
			DeviceID:  deviceID,
			Severity:  "critical",
			AlertName: "DeviceDown",
			State:     "firing",
			Summary:   "native down",
		}},
	})
	beforeClear := runtime.getAlerts()
	if beforeClear.Version != 2 || len(beforeClear.Alerts) != 1 || beforeClear.Alerts[0].Summary != "native down" {
		t.Fatalf("unexpected state before clear: %#v", beforeClear)
	}

	// Clearing native alerts restores the external alert without losing it.
	if !runtime.setNativeAlerts(nil) {
		t.Fatal("expected clearing native alerts to report changed")
	}
	afterNativeClear := runtime.getAlerts()
	if afterNativeClear.Version != 3 || len(afterNativeClear.Alerts) != 1 || afterNativeClear.Alerts[0].Summary != "prom down" {
		t.Fatalf("expected external alert to remain after clearing native alerts, got %#v", afterNativeClear)
	}

	// Re-add native alert, then clear external alerts; native alert must survive.
	runtime.setNativeAlerts(map[uuid.UUID][]domain.AlertState{
		deviceID: {{
			DeviceID:  deviceID,
			Severity:  "critical",
			AlertName: "NativeCPU",
			State:     "firing",
			Summary:   "native cpu",
		}},
	})
	if !runtime.setAlerts(nil) {
		t.Fatal("expected clearing external alerts to report changed")
	}
	afterExternalClear := runtime.getAlerts()
	if len(afterExternalClear.Alerts) != 1 || afterExternalClear.Alerts[0].AlertName != "NativeCPU" {
		t.Fatalf("expected native alert to remain after clearing external alerts, got %#v", afterExternalClear)
	}
	if ext := runtime.getExternalAlerts(); len(ext) != 0 {
		t.Fatalf("expected 0 external alerts after clear, got %#v", ext)
	}
}

func TestPipelineOrchestratorSetNativeAlertsAndGetExternalAlerts(t *testing.T) {
	deviceID := uuid.New()
	pipeline := &PipelineOrchestrator{
		runtime:     newPipelineRuntimeState(ws.PrometheusStatusPayload{}),
		alertNotify: make(chan struct{}, 1),
	}

	pipeline.runtime.setAlerts(map[uuid.UUID][]domain.AlertState{
		deviceID: {{
			DeviceID:  deviceID,
			Instance:  "10.0.0.5",
			Severity:  "warning",
			AlertName: "ExternalHighMem",
			State:     "firing",
			Summary:   "prom mem",
		}},
	})

	ext := pipeline.GetExternalAlerts()
	if len(ext) != 1 || ext[0].AlertName != "ExternalHighMem" {
		t.Fatalf("GetExternalAlerts() = %#v, want ExternalHighMem", ext)
	}

	pipeline.SetNativeAlerts(map[uuid.UUID][]domain.AlertState{
		deviceID: {{
			DeviceID:  deviceID,
			Severity:  "critical",
			AlertName: "NativeDown",
			State:     "firing",
			Summary:   "native down",
		}},
	})

	select {
	case <-pipeline.alertNotify:
	default:
		t.Fatal("expected SetNativeAlerts to signal alertNotify on change")
	}

	// Repeating the same native alerts must not signal alertNotify.
	pipeline.SetNativeAlerts(map[uuid.UUID][]domain.AlertState{
		deviceID: {{
			DeviceID:  deviceID,
			Severity:  "critical",
			AlertName: "NativeDown",
			State:     "firing",
			Summary:   "native down",
		}},
	})

	select {
	case <-pipeline.alertNotify:
		t.Fatal("expected unchanged SetNativeAlerts not to signal alertNotify")
	default:
	}

	// Signaling must remain non-blocking when alertNotify already has a pending notification.
	pipeline.alertNotify <- struct{}{}
	pipeline.SetNativeAlerts(nil)
	if got := pipeline.GetAlerts(); len(got.Alerts) != 1 || got.Alerts[0].AlertName != "ExternalHighMem" {
		t.Fatalf("expected external alert to remain after clearing native alerts, got %#v", got)
	}
}
