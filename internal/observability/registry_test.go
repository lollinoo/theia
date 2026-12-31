package observability

// This file exercises registry behavior so refactors preserve the documented contract.

import (
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/lollinoo/theia/internal/domain"
)

func TestRegistryHandlerRendersPrometheusSeries(t *testing.T) {
	registry := NewRegistry()
	deviceID := uuid.New()

	registry.SetSchedulerReadyDepth(domain.VolatilityClassStatic, 3)
	registry.SetSchedulerInFlight(2)
	registry.SetSchedulerQueueLag(domain.VolatilityClassStatic, 15*time.Second)
	registry.IncSchedulerTaskDispatchForTask("essential", domain.VolatilityClassPerformance)
	registry.IncSchedulerTaskDispatchForTask("background", domain.VolatilityClassStatic)
	registry.IncSchedulerBackpressure(domain.VolatilityClassStatic, "class_limit")
	registry.IncSchedulerScopedBackpressure(
		"background",
		domain.VolatilityClassOperational,
		"device_limit",
		"device",
		deviceID.String(),
		"edge-router-01",
	)
	registry.SetRuntimeWorkerSettingsEffective([]RuntimeWorkerSettingEffective{
		{Setting: "polling_essential_workers", Value: 72},
	})
	registry.ObserveSchedulerTaskDuration(domain.VolatilityClassStatic, 250*time.Millisecond)
	registry.SetPollingEssentialOverloaded(true)
	registry.IncPollingDeadlineMiss()
	registry.IncPollResult(domain.VolatilityClassStatic, true)
	registry.SetDiscoveryNeighborCounts(deviceID, map[domain.DiscoveryProtocol]int{
		domain.DiscoveryProtocolLLDP: 2,
	})
	registry.IncLinkUpsert(domain.DiscoveryProtocolLLDP, domain.LinkUpsertKindCreated)
	registry.IncCacheInvalidation("link_repo")
	registry.IncCacheReload()
	registry.ObserveTopologyMaterialization(125*time.Millisecond, true)
	registry.IncTopologyMaterializationSkip("unchanged")
	registry.IncStaticPersistenceSkip("unchanged")
	registry.IncStaticCollectionSkip("if_descr_walk", "cooldown")
	registry.ObserveRefreshSnapshotBuild("full", 250*time.Millisecond, true)
	registry.ObserveRefreshSnapshotBuild("dirty", 50*time.Millisecond, false)
	registry.IncRefreshTopologyReload("topology_dirty")
	registry.IncDeviceImportTopologyRunEvent("recovered")
	registry.IncDeviceImportTopologyItemOutcome("unresolved_neighbors")
	registry.IncDeviceImportTopologyRetry("automatic_followup")
	registry.IncDeviceImportTopologyLayout("stale")
	registry.ObservePrometheusRuntimeRequest("query", "success", 120*time.Millisecond)
	registry.ObservePrometheusRuntimeRequest("query", "timeout", 3*time.Second)
	registry.ObservePrometheusRuntimeRequest("alerts", "error", 90*time.Millisecond)
	registry.ObserveSNMPCollectorOperation("performance", "sysuptime_probe", "success", 25*time.Millisecond)
	registry.ObserveSNMPCollectorOperation("performance", "bulk_walk", "timeout", 3*time.Second)
	registry.ObserveSNMPCollectorOperation("performance", "if_hc_in_octets_walk", "success", 80*time.Millisecond)
	registry.ObserveSNMPCollectorDeviceOperation(deviceID.String(), "edge-router-01", "192.0.2.10", "performance", "bulk_walk", "timeout", 3*time.Second, true)
	registry.IncSNMPCollectorEarlyExit("performance", "sysuptime_probe_failed")
	registry.ObserveWSMessage("broadcast", "snapshot", 512)
	registry.IncWSBackpressure("broadcast", "hub_buffer_full")
	registry.IncWSBackpressure("client_send", "client_buffer_full")
	registry.IncWSClientResyncRequired("overview", "client_resync_scheduled", "http")
	registry.IncWSClientResyncRequired("overview", "state_changes_dropped", "legacy")
	registry.AddWSOverviewMailboxCleared("client_mailbox_full", 2)
	registry.IncWSOverviewResyncSuppressed("client_resync_scheduled")
	registry.IncWSConnectionEvent("connected")
	registry.IncWSConnectionEvent("disconnected")
	registry.SetWSConnectedClients(3)
	registry.SetBulkOperationInFlight("bulk_download", "local", 2)
	registry.SetBulkOperationConcurrencyLimit("bulk_download", "global", "local", 4)
	registry.IncBulkOperationRejection("bulk_download", "global_concurrency_limit", "local")
	registry.ObserveBulkOperationCompletion("bulk_download", "local", "success", 150*time.Millisecond, 2, 3, 128)
	registry.AddUnknownNeighbors(deviceID, domain.DiscoveryProtocolLLDP, 4)
	registry.AddDroppedStateChanges(7)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/metrics", nil)
	registry.ServeHTTP(rec, req)

	body := rec.Body.String()
	if got := rec.Header().Get("Content-Type"); !strings.Contains(got, "text/plain") {
		t.Fatalf("Content-Type = %q, want text/plain", got)
	}
	assertContainsMetric(t, body, `theia_scheduler_ready_queue_depth{volatility_class="static"} 3`)
	assertContainsMetric(t, body, `theia_scheduler_in_flight_tasks 2`)
	assertContainsMetric(t, body, `theia_scheduler_queue_lag_seconds{volatility_class="static"} 15`)
	assertContainsMetric(t, body, `theia_scheduler_task_dispatch_total{task_kind="essential",volatility_class="performance"} 1`)
	assertContainsMetric(t, body, `theia_scheduler_task_dispatch_total{task_kind="background",volatility_class="static"} 1`)
	assertContainsMetric(t, body, `theia_scheduler_backpressure_total{reason="class_limit",volatility_class="static"} 1`)
	assertContainsMetric(t, body, `# HELP theia_scheduler_scoped_backpressure_total Scheduler backpressure events by task kind, volatility class, reason, and isolation scope.`)
	assertContainsMetric(t, body, `theia_scheduler_scoped_backpressure_total{reason="device_limit",scope="device",scope_id="`+deviceID.String()+`",scope_name="edge-router-01",task_kind="background",volatility_class="operational"} 1`)
	assertContainsMetric(t, body, `# HELP theia_runtime_worker_setting_effective Effective runtime worker and polling tuning settings after defaults and bounds are applied.`)
	assertContainsMetric(t, body, `theia_runtime_worker_setting_effective{setting="polling_essential_workers"} 72`)
	assertContainsMetric(t, body, `theia_polling_essential_overloaded 1`)
	assertContainsMetric(t, body, `theia_polling_deadline_miss_total 1`)
	assertContainsMetric(t, body, `theia_poll_results_total{outcome="success",volatility_class="static"} 1`)
	assertContainsMetric(t, body, `theia_discovery_neighbors{device_id="`+deviceID.String()+`",protocol="lldp"} 2`)
	assertContainsMetric(t, body, `theia_link_upserts_total{protocol="lldp",result="created"} 1`)
	assertContainsMetric(t, body, `theia_device_import_topology_run_events_total{event="recovered"} 1`)
	assertContainsMetric(t, body, `theia_device_import_topology_item_outcomes_total{result="unresolved_neighbors"} 1`)
	assertContainsMetric(t, body, `theia_device_import_topology_retries_total{kind="automatic_followup"} 1`)
	assertContainsMetric(t, body, `theia_device_import_topology_layout_total{result="stale"} 1`)
	assertContainsMetric(t, body, `theia_cache_invalidation_total{source="link_repo"} 1`)
	assertContainsMetric(t, body, `theia_cache_reload_total 1`)
	assertContainsMetric(t, body, `theia_topology_materialization_seconds_count{result="success"} 1`)
	assertContainsMetric(t, body, `theia_topology_materialization_skips_total{reason="unchanged"} 1`)
	assertContainsMetric(t, body, `theia_static_persistence_skips_total{reason="unchanged"} 1`)
	assertContainsMetric(t, body, `theia_static_collection_skips_total{operation="if_descr_walk",reason="cooldown"} 1`)
	assertContainsMetric(t, body, `theia_refresh_snapshot_build_seconds_count{mode="full",result="success"} 1`)
	assertContainsMetric(t, body, `theia_refresh_snapshot_build_seconds_count{mode="dirty",result="error"} 1`)
	assertContainsMetric(t, body, `theia_refresh_topology_reload_total{reason="topology_dirty"} 1`)
	assertContainsMetric(t, body, `theia_prometheus_runtime_requests_total{operation="alerts",result="error"} 1`)
	assertContainsMetric(t, body, `theia_prometheus_runtime_requests_total{operation="query",result="success"} 1`)
	assertContainsMetric(t, body, `theia_prometheus_runtime_requests_total{operation="query",result="timeout"} 1`)
	assertContainsMetric(t, body, `theia_prometheus_runtime_request_seconds_count{operation="alerts",result="error"} 1`)
	assertContainsMetric(t, body, `theia_prometheus_runtime_request_seconds_count{operation="query",result="success"} 1`)
	assertContainsMetric(t, body, `theia_prometheus_runtime_request_seconds_count{operation="query",result="timeout"} 1`)
	assertContainsMetric(t, body, `theia_snmp_collector_operations_total{collector="performance",operation="bulk_walk",result="timeout"} 1`)
	assertContainsMetric(t, body, `theia_snmp_collector_operations_total{collector="performance",operation="sysuptime_probe",result="success"} 1`)
	assertContainsMetric(t, body, `theia_snmp_collector_operation_seconds_count{collector="performance",operation="bulk_walk",result="timeout"} 1`)
	assertContainsMetric(t, body, `theia_snmp_collector_operation_seconds_count{collector="performance",operation="sysuptime_probe",result="success"} 1`)
	assertContainsMetric(t, body, `theia_snmp_collector_operation_seconds_bucket{collector="performance",operation="if_hc_in_octets_walk",result="success",le="0.1"} 1`)
	assertContainsMetric(t, body, `theia_snmp_collector_device_operation_last_duration_seconds{collector="performance",device="edge-router-01",device_id="`+deviceID.String()+`",operation="bulk_walk",result="timeout",target="192.0.2.10"} 3`)
	assertContainsMetric(t, body, `theia_snmp_collector_device_slow_operations_total{collector="performance",device="edge-router-01",device_id="`+deviceID.String()+`",operation="bulk_walk",result="timeout",target="192.0.2.10"} 1`)
	assertContainsMetric(t, body, `theia_snmp_collector_early_exit_total{collector="performance",reason="sysuptime_probe_failed"} 1`)
	assertContainsMetric(t, body, `theia_ws_messages_total{scope="broadcast",type="snapshot"} 1`)
	assertContainsMetric(t, body, `theia_ws_message_payload_bytes_count{scope="broadcast",type="snapshot"} 1`)
	assertContainsMetric(t, body, `theia_ws_backpressure_total{reason="hub_buffer_full",scope="broadcast"} 1`)
	assertContainsMetric(t, body, `theia_ws_backpressure_total{reason="client_buffer_full",scope="client_send"} 1`)
	assertContainsMetric(t, body, `theia_ws_client_resync_required_total{bootstrap="http",reason="client_resync_scheduled",scope="overview"} 1`)
	assertContainsMetric(t, body, `theia_ws_client_resync_required_total{bootstrap="legacy",reason="state_changes_dropped",scope="overview"} 1`)
	assertContainsMetric(t, body, `theia_ws_overview_mailbox_clear_total{reason="client_mailbox_full"} 2`)
	assertContainsMetric(t, body, `theia_ws_overview_resync_suppressed_total{reason="client_resync_scheduled"} 1`)
	assertContainsMetric(t, body, `theia_ws_connections_total{event="connected"} 1`)
	assertContainsMetric(t, body, `theia_ws_connections_total{event="disconnected"} 1`)
	assertContainsMetric(t, body, `theia_ws_connected_clients 3`)
	assertContainsMetric(t, body, `theia_bulk_operation_in_flight{operation="bulk_download",source="local"} 2`)
	assertContainsMetric(t, body, `theia_bulk_operation_concurrency_limit{operation="bulk_download",scope="global",source="local"} 4`)
	assertContainsMetric(t, body, `theia_bulk_operation_rejections_total{operation="bulk_download",reason="global_concurrency_limit",source="local"} 1`)
	assertContainsMetric(t, body, `theia_bulk_operation_completions_total{operation="bulk_download",result="success",source="local"} 1`)
	assertContainsMetric(t, body, `theia_bulk_operation_duration_seconds_count{operation="bulk_download",result="success",source="local"} 1`)
	assertContainsMetric(t, body, `theia_bulk_operation_selected_devices_total{operation="bulk_download",result="success",source="local"} 2`)
	assertContainsMetric(t, body, `theia_bulk_operation_selected_files_total{operation="bulk_download",result="success",source="local"} 3`)
	assertContainsMetric(t, body, `theia_bulk_operation_selected_bytes_total{operation="bulk_download",result="success",source="local"} 128`)
	assertContainsMetric(t, body, `theia_unknown_neighbors_total{device_id="`+deviceID.String()+`",protocol="lldp"} 4`)
	assertContainsMetric(t, body, `theia_state_changes_dropped_total 7`)
}

func TestHandlerRendersGoAndProcessMetrics(t *testing.T) {
	registry := ResetDefaultForTest()
	registry.SetSchedulerInFlight(2)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/metrics", nil)
	Handler().ServeHTTP(rec, req)

	body := rec.Body.String()
	assertContainsMetric(t, body, `process_cpu_seconds_total`)
	assertContainsMetric(t, body, `process_resident_memory_bytes`)
	assertContainsMetric(t, body, `go_goroutines`)
	assertContainsMetric(t, body, `go_memstats_heap_alloc_bytes`)
	assertContainsMetric(t, body, `go_memstats_gc_cpu_fraction`)
	assertContainsMetric(t, body, `theia_scheduler_in_flight_tasks 2`)
}

func TestRegistryRuntimeRecoveryCountersStartAtZero(t *testing.T) {
	registry := NewRegistry()
	body := string(registry.MarshalPrometheus())

	series := 0
	for _, line := range strings.Split(body, "\n") {
		if !strings.HasPrefix(line, "theia_ws_runtime_recovery_total{") {
			continue
		}
		series++
		if !strings.HasSuffix(line, " 0") {
			t.Fatalf("fresh runtime recovery series is not zero: %q", line)
		}
	}
	want := len(wsRuntimeRecoveryModes) * len(wsRuntimeRecoveryReasons) * len(wsRuntimeRecoveryOutcomes)
	if series != want {
		t.Fatalf("runtime recovery zero series = %d, want %d", series, want)
	}

	registry.IncWSRuntimeRecovery("replay", "client_gap", "failed")
	body = string(registry.MarshalPrometheus())
	assertContainsMetric(t, body, `theia_ws_runtime_recovery_total{mode="replay",outcome="failed",reason="client_gap"} 1`)
}

func TestRegistryRuntimeRecoveryMetricsUseBoundedLabels(t *testing.T) {
	registry := NewRegistry()

	registry.IncWSRuntimeRecovery("current", "connect", "scheduled")
	registry.IncWSRuntimeRecovery("replay", "client_gap", "completed")
	registry.IncWSRuntimeRecovery("snapshot", "stream_mismatch", "failed")
	registry.IncWSRuntimeRecovery("http_fallback", "timeout", "scheduled")
	registry.IncWSRuntimeRecovery("http_fallback", "timeout", "completed")
	registry.ObserveWSRuntimeRecoveryDuration("replay", "completed", 250*time.Millisecond)
	registry.ObserveWSRuntimeRecoveryDuration("snapshot", "failed", 2*time.Second)
	registry.ObserveWSRuntimeAckLag(0)
	registry.ObserveWSRuntimeAckLag(5)
	registry.ObserveWSRuntimeReplayVersions(2)
	registry.ObserveWSRuntimeReplayVersions(40)

	registry.IncWSRuntimeRecovery("client-stream-id", "connect", "scheduled")
	registry.IncWSRuntimeRecovery("replay", "client-address", "completed")
	registry.IncWSRuntimeRecovery("snapshot", "timeout", "unknown-outcome")
	registry.ObserveWSRuntimeRecoveryDuration("unknown-mode", "failed", time.Second)
	registry.ObserveWSRuntimeRecoveryDuration("current", "scheduled", time.Second)
	registry.ObserveWSRuntimeRecoveryDuration("current", "completed", -time.Second)

	body := string(registry.MarshalPrometheus())
	assertContainsMetric(t, body, `theia_ws_runtime_recovery_total{mode="current",outcome="scheduled",reason="connect"} 1`)
	assertContainsMetric(t, body, `theia_ws_runtime_recovery_total{mode="replay",outcome="completed",reason="client_gap"} 1`)
	assertContainsMetric(t, body, `theia_ws_runtime_recovery_total{mode="snapshot",outcome="failed",reason="stream_mismatch"} 1`)
	assertContainsMetric(t, body, `theia_ws_runtime_recovery_total{mode="http_fallback",outcome="scheduled",reason="timeout"} 1`)
	assertContainsMetric(t, body, `theia_ws_runtime_recovery_total{mode="http_fallback",outcome="completed",reason="timeout"} 1`)
	assertContainsMetric(t, body, `theia_ws_runtime_recovery_duration_seconds_count{mode="replay",outcome="completed"} 1`)
	assertContainsMetric(t, body, `theia_ws_runtime_recovery_duration_seconds_sum{mode="snapshot",outcome="failed"} 2`)
	assertContainsMetric(t, body, `theia_ws_runtime_ack_lag_versions_count 2`)
	assertContainsMetric(t, body, `theia_ws_runtime_ack_lag_versions_sum 5`)
	assertContainsMetric(t, body, `theia_ws_runtime_replay_versions_count 2`)
	assertContainsMetric(t, body, `theia_ws_runtime_replay_versions_sum 42`)
	for _, forbidden := range []string{"client-stream-id", "client-address", "unknown-outcome", "unknown-mode"} {
		if strings.Contains(body, forbidden) {
			t.Fatalf("metrics output contains unbounded label %q\n%s", forbidden, body)
		}
	}
}

func assertContainsMetric(t *testing.T, body, needle string) {
	t.Helper()
	if !strings.Contains(body, needle) {
		t.Fatalf("metrics output missing %q\n%s", needle, body)
	}
}

func TestRegistryRemoteWriteMetricsAndMarshalExposition(t *testing.T) {
	registry := NewRegistry()
	registry.SetRemoteWriteQueueDepth(42)
	registry.SetRemoteWriteQueueCapacity(100000)
	registry.AddRemoteWriteSamplesWritten(250)
	registry.AddRemoteWriteSamplesDropped("queue_full", 5)
	registry.AddRemoteWriteSamplesDropped("cardinality_limit", 12)
	registry.IncRemoteWriteRetry("server_error")
	registry.ObserveRemoteWriteFlush("success", 125*time.Millisecond, 4096)
	registry.ObserveRemoteWriteFlush("timeout", 5*time.Second, 0)

	raw, err := MarshalExposition(registry)
	if err != nil {
		t.Fatalf("MarshalExposition() error = %v", err)
	}
	body := string(raw)

	// Runtime metrics + custom remote_write metrics must both be present.
	assertContainsMetric(t, body, `go_goroutines`)
	assertContainsMetric(t, body, `go_memstats_gc_cpu_fraction`)
	assertContainsMetric(t, body, `theia_remote_write_queue_depth 42`)
	assertContainsMetric(t, body, `theia_remote_write_queue_capacity 100000`)
	assertContainsMetric(t, body, `theia_remote_write_samples_written_total 250`)
	assertContainsMetric(t, body, `theia_remote_write_samples_dropped_total{reason="cardinality_limit"} 12`)
	assertContainsMetric(t, body, `theia_remote_write_samples_dropped_total{reason="queue_full"} 5`)
	assertContainsMetric(t, body, `theia_remote_write_retries_total{reason="server_error"} 1`)
	assertContainsMetric(t, body, `theia_remote_write_flush_total{result="success"} 1`)
	assertContainsMetric(t, body, `theia_remote_write_flush_total{result="timeout"} 1`)
	assertContainsMetric(t, body, `theia_remote_write_flush_duration_seconds_count{result="success"} 1`)
	assertContainsMetric(t, body, `theia_remote_write_flush_duration_seconds_count{result="timeout"} 1`)
	assertContainsMetric(t, body, `theia_remote_write_batch_bytes_count 1`)
	assertContainsMetric(t, body, `theia_remote_write_batch_bytes_sum 4096`)
}

func TestRegistrySyslogAndVictoriaLogsMetricsAndSnapshotCloning(t *testing.T) {
	registry := NewRegistry()

	// Verify blank labels, zero counts, and negative gauges/durations are guarded.
	registry.IncSyslogPacketsReceived("  ")
	registry.IncSyslogMessagesParsed("")
	registry.IncSyslogMessagesDropped(" ")
	registry.AddVictoriaLogsEntriesWritten(0)
	registry.AddVictoriaLogsEntriesDropped("", 5)
	registry.AddVictoriaLogsEntriesDropped("queue_full", 0)
	registry.SetVictoriaLogsQueueDepth(-10)
	registry.SetVictoriaLogsQueueCapacity(-1)
	registry.ObserveVictoriaLogsFlush("", time.Second)
	if registry.victoriaLogsQueueDepth != 0 || registry.victoriaLogsQueueCapacity != 0 {
		t.Fatalf("negative queue gauges not clamped: depth=%v capacity=%v", registry.victoriaLogsQueueDepth, registry.victoriaLogsQueueCapacity)
	}

	registry.IncSyslogPacketsReceived("udp")
	registry.IncSyslogPacketsReceived("tcp")
	registry.IncSyslogMessagesParsed("routeros")
	registry.IncSyslogMessagesDropped("rate_limited")
	registry.AddVictoriaLogsEntriesWritten(120)
	registry.AddVictoriaLogsEntriesDropped("queue_full", 7)
	registry.SetVictoriaLogsQueueDepth(19)
	registry.SetVictoriaLogsQueueCapacity(50000)
	registry.ObserveVictoriaLogsFlush("success", 125*time.Millisecond)
	registry.ObserveVictoriaLogsFlush("error", -5*time.Millisecond)

	assertAllNine := func(t *testing.T, body string) {
		t.Helper()
		for _, needle := range []string{
			`# HELP theia_syslog_packets_received_total `,
			`# TYPE theia_syslog_packets_received_total counter`,
			`theia_syslog_packets_received_total{proto="tcp"} 1`,
			`theia_syslog_packets_received_total{proto="udp"} 1`,
			`# HELP theia_syslog_messages_parsed_total `,
			`# TYPE theia_syslog_messages_parsed_total counter`,
			`theia_syslog_messages_parsed_total{format="routeros"} 1`,
			`# HELP theia_syslog_messages_dropped_total `,
			`# TYPE theia_syslog_messages_dropped_total counter`,
			`theia_syslog_messages_dropped_total{reason="rate_limited"} 1`,
			`# HELP theia_victorialogs_entries_written_total `,
			`# TYPE theia_victorialogs_entries_written_total counter`,
			`theia_victorialogs_entries_written_total 120`,
			`# HELP theia_victorialogs_entries_dropped_total `,
			`# TYPE theia_victorialogs_entries_dropped_total counter`,
			`theia_victorialogs_entries_dropped_total{reason="queue_full"} 7`,
			`# HELP theia_victorialogs_queue_depth `,
			`# TYPE theia_victorialogs_queue_depth gauge`,
			`theia_victorialogs_queue_depth 19`,
			`# HELP theia_victorialogs_queue_capacity `,
			`# TYPE theia_victorialogs_queue_capacity gauge`,
			`theia_victorialogs_queue_capacity 50000`,
			`# HELP theia_victorialogs_flush_total `,
			`# TYPE theia_victorialogs_flush_total counter`,
			`theia_victorialogs_flush_total{result="error"} 1`,
			`theia_victorialogs_flush_total{result="success"} 1`,
			`# HELP theia_victorialogs_flush_duration_seconds `,
			`# TYPE theia_victorialogs_flush_duration_seconds histogram`,
			`theia_victorialogs_flush_duration_seconds_bucket{result="success",le="0.25"} 1`,
			`theia_victorialogs_flush_duration_seconds_bucket{result="success",le="+Inf"} 1`,
			`theia_victorialogs_flush_duration_seconds_count{result="success"} 1`,
			`theia_victorialogs_flush_duration_seconds_sum{result="success"} 0.125`,
			`theia_victorialogs_flush_duration_seconds_count{result="error"} 1`,
			`theia_victorialogs_flush_duration_seconds_sum{result="error"} 0`,
		} {
			assertContainsMetric(t, body, needle)
		}
	}

	assertAllNine(t, string(registry.MarshalPrometheus()))

	rawExposition, err := MarshalExposition(registry)
	if err != nil {
		t.Fatalf("MarshalExposition() error = %v", err)
	}
	exposition := string(rawExposition)
	assertContainsMetric(t, exposition, `go_goroutines`)
	assertAllNine(t, exposition)

	// snapshotForScrape() must release the live lock and isolate all 9 metrics from subsequent mutations.
	snap := registry.snapshotForScrape()
	if !registry.mu.TryLock() {
		t.Fatal("snapshotForScrape kept live registry locked")
	}
	registry.mu.Unlock()

	registry.IncSyslogPacketsReceived("udp")
	registry.IncSyslogMessagesParsed("rfc5424")
	registry.IncSyslogMessagesDropped("unknown_ip")
	registry.AddVictoriaLogsEntriesWritten(999)
	registry.AddVictoriaLogsEntriesDropped("queue_full", 50)
	registry.SetVictoriaLogsQueueDepth(88)
	registry.SetVictoriaLogsQueueCapacity(99999)
	registry.ObserveVictoriaLogsFlush("success", 2*time.Second)
	registry.ObserveVictoriaLogsFlush("timeout", 5*time.Second)

	assertAllNine(t, string(snap.MarshalPrometheus()))
	if snap.syslogPacketsReceived["udp"] != 1 ||
		snap.syslogMessagesParsed["rfc5424"] != 0 ||
		snap.syslogMessagesDropped["unknown_ip"] != 0 ||
		snap.victoriaLogsEntriesWritten != 120 ||
		snap.victoriaLogsEntriesDropped["queue_full"] != 7 ||
		snap.victoriaLogsQueueDepth != 19 ||
		snap.victoriaLogsQueueCapacity != 50000 ||
		snap.victoriaLogsFlushTotal["success"] != 1 ||
		snap.victoriaLogsFlushTotal["timeout"] != 0 ||
		snap.victoriaLogsFlushDuration["success"].count != 1 ||
		snap.victoriaLogsFlushDuration["success"].sum != 0.125 {
		t.Fatal("snapshot shares mutable syslog/victorialogs metric state with live registry")
	}

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for range 100 {
			registry.IncSyslogPacketsReceived("udp")
			registry.IncSyslogMessagesParsed("routeros")
			registry.IncSyslogMessagesDropped("queue_full")
			registry.AddVictoriaLogsEntriesWritten(1)
			registry.AddVictoriaLogsEntriesDropped("queue_full", 1)
			registry.SetVictoriaLogsQueueDepth(5)
			registry.SetVictoriaLogsQueueCapacity(100)
			registry.ObserveVictoriaLogsFlush("success", time.Millisecond)
		}
	}()
	go func() {
		defer wg.Done()
		for range 100 {
			_ = registry.MarshalPrometheus()
		}
	}()
	wg.Wait()
}
