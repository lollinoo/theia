package worker

import (
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/lollinoo/theia/internal/collector"
	"github.com/lollinoo/theia/internal/domain"
	"github.com/lollinoo/theia/internal/metrics/remotewrite"
	"github.com/lollinoo/theia/internal/observability"
	"github.com/lollinoo/theia/internal/polling"
)

type recordingMetricsSink struct {
	mu      sync.Mutex
	samples []remotewrite.Sample
}

func (s *recordingMetricsSink) Enqueue(samples []remotewrite.Sample) {
	cp := make([]remotewrite.Sample, len(samples))
	copy(cp, samples)
	s.mu.Lock()
	s.samples = append(s.samples, cp...)
	s.mu.Unlock()
}

func (s *recordingMetricsSink) snapshot() []remotewrite.Sample {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := make([]remotewrite.Sample, len(s.samples))
	copy(cp, s.samples)
	return cp
}

func (s *recordingMetricsSink) reset() {
	s.mu.Lock()
	s.samples = nil
	s.mu.Unlock()
}

func sampleLabels(s remotewrite.Sample) map[string]string {
	m := make(map[string]string, len(s.Labels))
	for _, l := range s.Labels {
		m[l.Name] = l.Value
	}
	return m
}

func groupByMetric(samples []remotewrite.Sample) map[string][]remotewrite.Sample {
	out := make(map[string][]remotewrite.Sample)
	for _, s := range samples {
		out[sampleLabels(s)["__name__"]] = append(out[sampleLabels(s)["__name__"]], s)
	}
	return out
}

func defaultDroppedCount(t *testing.T, reason string) float64 {
	t.Helper()
	prefix := `theia_remote_write_samples_dropped_total{reason="` + reason + `"} `
	for _, line := range strings.Split(string(observability.Default().MarshalPrometheus()), "\n") {
		if strings.HasPrefix(line, prefix) {
			raw := strings.TrimPrefix(line, prefix)
			v, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)
			if err != nil {
				t.Fatalf("parse dropped metric %q: %v", line, err)
			}
			return v
		}
	}
	return 0
}

func newEmitterTestRunner(sink remotewrite.Sink, settings domain.SettingsRepository, fallback remotewrite.InterfacePolicyOverride) *pipelineTaskRunner {
	p := &PipelineOrchestrator{settingsRepo: settings}
	p.SetMetricsSink(sink)
	p.SetGlobalInterfacePolicyFallback(fallback)
	return &pipelineTaskRunner{pipeline: p}
}

func emitterTestDevice() domain.Device {
	return domain.Device{
		ID:            uuid.MustParse("11111111-1111-1111-1111-111111111111"),
		Hostname:      "core-rtr-01",
		IP:            "192.0.2.1",
		Vendor:        "mikrotik",
		SysName:       "core-rtr-01.lan",
		SysDescr:      "RouterOS CCR2004",
		OSVersion:     "7.16",
		HardwareModel: "CCR2004",
	}
}

func uint64Ptr(v uint64) *uint64 { return &v }
func boolPtr(v bool) *bool       { return &v }

func TestMetricsEmitter_NilSinkNoOp(t *testing.T) {
	dev := emitterTestDevice()
	ts := time.Now().UTC()
	runner := newEmitterTestRunner(nil, newMockWorkerSettingsRepo(), remotewrite.InterfacePolicyOverride{})

	// Must not panic or emit when sink, pipeline, or runner is nil.
	runner.emitEssentialMetrics(dev, collector.EssentialResult{SNMPReachable: polling.TriStateTrue}, ts)
	runner.emitPerformanceMetrics(dev, collector.PerformanceResult{Counters: []collector.InterfaceCounterSnapshot{{IfName: "ether1"}}}, ts)
	runner.emitOperationalMetrics(dev, collector.OperationalResult{Reachable: true}, ts)
	runner.emitStaticMetrics(dev, collector.StaticResult{Interfaces: []domain.Interface{{IfName: "ether1", OperStatus: "up"}}}, ts)
	runner.emitVirtualOperationalMetrics(dev, collector.OperationalResult{Reachable: true}, ts)

	var nilRunner *pipelineTaskRunner
	nilRunner.emitEssentialMetrics(dev, collector.EssentialResult{}, ts)
	nilRunner.emitPerformanceMetrics(dev, collector.PerformanceResult{}, ts)
	nilRunner.emitOperationalMetrics(dev, collector.OperationalResult{}, ts)
	nilRunner.emitStaticMetrics(dev, collector.StaticResult{}, ts)
	nilRunner.emitVirtualOperationalMetrics(dev, collector.OperationalResult{}, ts)
}

func TestMetricsEmitter_EssentialHook(t *testing.T) {
	sink := &recordingMetricsSink{}
	runner := newEmitterTestRunner(sink, newMockWorkerSettingsRepo(), remotewrite.InterfacePolicyOverride{})
	dev := emitterTestDevice()
	ts := time.Date(2026, 12, 31, 2, 0, 0, 0, time.UTC)

	runner.emitEssentialMetrics(dev, collector.EssentialResult{
		SNMPReachable:    polling.TriStateTrue,
		NetworkReachable: polling.TriStateFalse,
		UptimeSecs:       floatPtr(3600),
		CPUPercent:       floatPtr(18.5),
		MemPercent:       floatPtr(55.0),
	}, ts)

	byName := groupByMetric(sink.snapshot())
	for _, metric := range []string{
		remotewrite.MetricDeviceInfo,
		remotewrite.MetricDeviceUp,
		remotewrite.MetricDeviceSNMPReachable,
		remotewrite.MetricDeviceNetworkReachable,
		remotewrite.MetricDeviceUptimeSeconds,
		remotewrite.MetricDeviceCPUUtilizationPercent,
		remotewrite.MetricDeviceMemoryUtilizationPercent,
	} {
		if len(byName[metric]) != 1 {
			t.Fatalf("expected 1 sample for %s, got %d", metric, len(byName[metric]))
		}
	}
	if byName[remotewrite.MetricDeviceUp][0].Value != 1 ||
		byName[remotewrite.MetricDeviceSNMPReachable][0].Value != 1 ||
		byName[remotewrite.MetricDeviceNetworkReachable][0].Value != 0 {
		t.Fatalf("unexpected reachability values in essential emit")
	}

	// TriStateUnknown omits reachability gauges and up.
	sink.reset()
	runner.emitEssentialMetrics(dev, collector.EssentialResult{
		SNMPReachable:    polling.TriStateUnknown,
		NetworkReachable: polling.TriStateUnknown,
	}, ts)
	byName = groupByMetric(sink.snapshot())
	if len(byName[remotewrite.MetricDeviceInfo]) != 1 {
		t.Fatalf("expected info sample even when reachability unknown")
	}
	if len(byName[remotewrite.MetricDeviceUp]) != 0 ||
		len(byName[remotewrite.MetricDeviceSNMPReachable]) != 0 ||
		len(byName[remotewrite.MetricDeviceNetworkReachable]) != 0 {
		t.Fatalf("expected unknown reachability gauges to be omitted")
	}
}

func TestMetricsEmitter_PerformanceHookAndDropCounters(t *testing.T) {
	sink := &recordingMetricsSink{}
	settings := newMockWorkerSettingsRepo()
	_ = settings.Set(domain.SettingMonitoringDynamicInterfacesEnabled, "false")
	_ = settings.Set(domain.SettingMonitoringMaxInterfaceSeries, "2")

	runner := newEmitterTestRunner(sink, settings, remotewrite.InterfacePolicyOverride{})
	dev := emitterTestDevice()
	ts := time.Date(2026, 12, 31, 2, 0, 0, 0, time.UTC)

	beforeDyn := defaultDroppedCount(t, "dynamic_interface_disabled")
	beforeCard := defaultDroppedCount(t, "cardinality_limit")

	runner.emitPerformanceMetrics(dev, collector.PerformanceResult{
		Metrics: domain.DeviceMetrics{
			CPUPercent:   floatPtr(33.3),
			MemPercent:   floatPtr(44.4),
			TempCelsius:  floatPtr(-5.5),
			VoltageVolts: floatPtr(24.2),
			UptimeSecs:   floatPtr(9000),
			Sensors: []domain.DeviceSensor{
				{Name: "cpu-temp", Unit: "celsius", Value: 48},
			},
		},
		Counters: []collector.InterfaceCounterSnapshot{
			{IfIndex: 10, IfName: "<pppoe-0001>", IfType: 23, InOctets: 10, OutOctets: 20},
			{IfIndex: 1, IfName: "ether1", IfType: 6, InOctets: 100, OutOctets: 200, SpeedBps: 1_000_000_000, LinkDowns: uint64Ptr(1), RxFCSError: uint64Ptr(2), TxFCSError: uint64Ptr(3)},
			{IfIndex: 2, IfName: "ether2", IfType: 6, InOctets: 300, OutOctets: 400},
			{IfIndex: 3, IfName: "sfp1", IfType: 6, InOctets: 500, OutOctets: 600},
		},
	}, ts)

	if delta := defaultDroppedCount(t, "dynamic_interface_disabled") - beforeDyn; delta != 1 {
		t.Fatalf("dynamic_interface_disabled delta = %v, want 1", delta)
	}
	if delta := defaultDroppedCount(t, "cardinality_limit") - beforeCard; delta != 1 {
		t.Fatalf("cardinality_limit delta = %v, want 1", delta)
	}

	byName := groupByMetric(sink.snapshot())
	for _, metric := range []string{
		remotewrite.MetricDeviceCPUUtilizationPercent,
		remotewrite.MetricDeviceMemoryUtilizationPercent,
		remotewrite.MetricDeviceTemperatureCelsius,
		remotewrite.MetricDeviceVoltageVolts,
		remotewrite.MetricDeviceUptimeSeconds,
		remotewrite.MetricDeviceSensorValue,
		remotewrite.MetricInterfaceRxBytesTotal,
		remotewrite.MetricInterfaceTxBytesTotal,
		remotewrite.MetricInterfaceSpeedBps,
		remotewrite.MetricInterfaceLinkDownsTotal,
		remotewrite.MetricInterfaceRxFCSErrorsTotal,
		remotewrite.MetricInterfaceTxFCSErrorsTotal,
	} {
		if len(byName[metric]) == 0 {
			t.Fatalf("missing metric %s", metric)
		}
	}
	if len(byName[remotewrite.MetricInterfaceRxBytesTotal]) != 2 {
		t.Fatalf("expected 2 kept interface rx series, got %d", len(byName[remotewrite.MetricInterfaceRxBytesTotal]))
	}
	for _, s := range byName[remotewrite.MetricInterfaceRxBytesTotal] {
		m := sampleLabels(s)
		if m["if_name"] != "ether1" && m["if_name"] != "ether2" {
			t.Fatalf("unexpected kept interface %q", m["if_name"])
		}
		if _, hasIdx := m["if_index"]; hasIdx {
			t.Fatalf("forbidden if_index label emitted: %+v", m)
		}
	}
}

func TestMetricsEmitter_OperationalHookSnapshotsAndFallback(t *testing.T) {
	sink := &recordingMetricsSink{}
	settings := newMockWorkerSettingsRepo()
	_ = settings.Set(domain.SettingMonitoringDynamicInterfacesEnabled, "false")
	runner := newEmitterTestRunner(sink, settings, remotewrite.InterfacePolicyOverride{})
	dev := emitterTestDevice()
	dev.Interfaces = []domain.Interface{
		{IfIndex: 5, IfName: "ether1", IfDescr: "LAN", IfType: 6, Speed: 1_000_000_000},
	}
	ts := time.Date(2026, 12, 31, 2, 0, 0, 0, time.UTC)

	beforeDyn := defaultDroppedCount(t, "dynamic_interface_disabled")
	runner.emitOperationalMetrics(dev, collector.OperationalResult{
		Reachable:  true,
		UptimeSecs: floatPtr(1200),
		InterfaceStatusSnapshots: []collector.InterfaceStatusSnapshot{
			{IfIndex: 1, IfName: "ether1", IfType: 6, OperStatus: "up", OperStatusCode: 1, SpeedBps: 1_000_000_000},
			{IfIndex: 2, IfName: "<pppoe-user>", IfType: 23, OperStatus: "up", OperStatusCode: 1},
		},
	}, ts)

	if delta := defaultDroppedCount(t, "dynamic_interface_disabled") - beforeDyn; delta != 1 {
		t.Fatalf("dynamic_interface_disabled delta = %v, want 1", delta)
	}
	byName := groupByMetric(sink.snapshot())
	if len(byName[remotewrite.MetricDeviceUp]) != 1 ||
		len(byName[remotewrite.MetricDeviceSNMPReachable]) != 1 ||
		len(byName[remotewrite.MetricDeviceNetworkReachable]) != 0 ||
		len(byName[remotewrite.MetricDeviceUptimeSeconds]) != 1 ||
		len(byName[remotewrite.MetricInterfaceOperStatus]) != 1 ||
		len(byName[remotewrite.MetricInterfaceSpeedBps]) != 1 {
		t.Fatalf("unexpected operational snapshot series counts: %d total samples", len(sink.snapshot()))
	}

	// Fallback path using InterfaceStatuses map enriched from device.Interfaces.
	sink.reset()
	runner.emitOperationalMetrics(dev, collector.OperationalResult{
		Reachable:         false,
		InterfaceStatuses: map[string]string{"ether1": "down"},
	}, ts)
	byName = groupByMetric(sink.snapshot())
	if byName[remotewrite.MetricDeviceUp][0].Value != 0 || byName[remotewrite.MetricDeviceSNMPReachable][0].Value != 0 {
		t.Fatalf("expected up=0 and snmp_reachable=0 on unreachable operational poll")
	}
	oper := byName[remotewrite.MetricInterfaceOperStatus]
	if len(oper) != 1 || oper[0].Value != 2 || sampleLabels(oper[0])["if_type"] != "ethernetCsmacd" {
		t.Fatalf("fallback InterfaceStatuses enrichment failed: %+v", oper)
	}
	if len(byName[remotewrite.MetricInterfaceSpeedBps]) != 1 {
		t.Fatalf("expected speed_bps enriched from device.Interfaces")
	}
}

func TestMetricsEmitter_StaticAndVirtualOperationalHooks(t *testing.T) {
	sink := &recordingMetricsSink{}
	settings := newMockWorkerSettingsRepo()
	_ = settings.Set(domain.SettingMonitoringDynamicInterfacesEnabled, "false")
	runner := newEmitterTestRunner(sink, settings, remotewrite.InterfacePolicyOverride{})
	dev := emitterTestDevice()
	ts := time.Date(2026, 12, 31, 2, 0, 0, 0, time.UTC)

	beforeDyn := defaultDroppedCount(t, "dynamic_interface_disabled")
	runner.emitStaticMetrics(dev, collector.StaticResult{
		SysName:       "renamed-rtr",
		OSVersion:     "7.17",
		HardwareModel: "CCR2116",
		Vendor:        "MikroTik",
		Metrics: domain.DeviceMetrics{
			TempCelsius:  floatPtr(-2),
			VoltageVolts: floatPtr(48.1),
		},
		Interfaces: []domain.Interface{
			{IfIndex: 1, IfName: "ether1", IfType: 6, OperStatus: "up", AdminStatus: "up", Speed: 10_000_000_000},
			{IfIndex: 2, IfName: "l2tp-in1", IfType: 131, OperStatus: "up", AdminStatus: "up"},
		},
	}, ts)

	if delta := defaultDroppedCount(t, "dynamic_interface_disabled") - beforeDyn; delta != 1 {
		t.Fatalf("dynamic_interface_disabled delta = %v, want 1", delta)
	}
	byName := groupByMetric(sink.snapshot())
	infoLabels := sampleLabels(byName[remotewrite.MetricDeviceInfo][0])
	if infoLabels["sys_name"] != "renamed-rtr" || infoLabels["os_version"] != "7.17" || infoLabels["hardware_model"] != "CCR2116" {
		t.Fatalf("static result identity did not override device info labels: %+v", infoLabels)
	}
	if len(byName[remotewrite.MetricDeviceTemperatureCelsius]) != 1 ||
		len(byName[remotewrite.MetricDeviceVoltageVolts]) != 1 ||
		len(byName[remotewrite.MetricInterfaceOperStatus]) != 1 ||
		len(byName[remotewrite.MetricInterfaceAdminStatus]) != 1 ||
		len(byName[remotewrite.MetricInterfaceSpeedBps]) != 1 {
		t.Fatalf("missing expected static/bootstrap emitted metrics")
	}

	// Virtual operational hook emits up and network_reachable only.
	sink.reset()
	runner.emitVirtualOperationalMetrics(dev, collector.OperationalResult{Reachable: true}, ts)
	byName = groupByMetric(sink.snapshot())
	if len(byName[remotewrite.MetricDeviceUp]) != 1 ||
		len(byName[remotewrite.MetricDeviceNetworkReachable]) != 1 ||
		len(byName[remotewrite.MetricDeviceSNMPReachable]) != 0 ||
		byName[remotewrite.MetricDeviceUp][0].Value != 1 ||
		byName[remotewrite.MetricDeviceNetworkReachable][0].Value != 1 {
		t.Fatalf("unexpected virtual operational samples: %+v", sink.snapshot())
	}
}

func TestMetricsEmitter_PolicyResolutionSettingsAndConfigFallback(t *testing.T) {
	dev := emitterTestDevice()
	fallback := remotewrite.InterfacePolicyOverride{
		DynamicInterfacesEnabled: boolPtr(true),
		DynamicInterfaceRegex:    stringPtr(`^cfg-`),
		MaxInterfaceSeries:       intPtr(300),
	}

	// When settingsRepo is nil, config fallback applies.
	runnerNoRepo := newEmitterTestRunner(&recordingMetricsSink{}, nil, fallback)
	policy := runnerNoRepo.resolveInterfacePolicy(dev)
	if !policy.DynamicInterfacesEnabled || policy.DynamicInterfaceRegex != `^cfg-` || policy.MaxInterfaceSeries != 300 {
		t.Fatalf("config fallback not applied: %+v", policy)
	}

	// Invalid values in settingsRepo retain config fallback.
	badRepo := newMockWorkerSettingsRepo()
	_ = badRepo.Set(domain.SettingMonitoringDynamicInterfacesEnabled, "not-a-bool")
	_ = badRepo.Set(domain.SettingMonitoringDynamicInterfaceRegex, " ")
	_ = badRepo.Set(domain.SettingMonitoringMaxInterfaceSeries, "-5")
	runnerBad := newEmitterTestRunner(&recordingMetricsSink{}, badRepo, fallback)
	policy = runnerBad.resolveInterfacePolicy(dev)
	if !policy.DynamicInterfacesEnabled || policy.DynamicInterfaceRegex != `^cfg-` || policy.MaxInterfaceSeries != 300 {
		t.Fatalf("invalid settings did not fall back to config: %+v", policy)
	}

	// Valid settingsRepo values override config fallback.
	repo := newMockWorkerSettingsRepo()
	_ = repo.Set(domain.SettingMonitoringDynamicInterfacesEnabled, "false")
	_ = repo.Set(domain.SettingMonitoringDynamicInterfaceRegex, `^dyn-`)
	_ = repo.Set(domain.SettingMonitoringMaxInterfaceSeries, "150")
	runnerRepo := newEmitterTestRunner(&recordingMetricsSink{}, repo, fallback)
	policy = runnerRepo.resolveInterfacePolicy(dev)
	if policy.DynamicInterfacesEnabled || policy.DynamicInterfaceRegex != `^dyn-` || policy.MaxInterfaceSeries != 150 {
		t.Fatalf("settingsRepo did not override config fallback: %+v", policy)
	}

	// Device-level overrides win over settingsRepo.
	dev.DynamicInterfacesEnabled = boolPtr(true)
	dev.DynamicInterfaceRegex = `^dev-`
	dev.MaxInterfaceSeries = 64
	policy = runnerRepo.resolveInterfacePolicy(dev)
	if !policy.DynamicInterfacesEnabled || policy.DynamicInterfaceRegex != `^dev-` || policy.MaxInterfaceSeries != 64 {
		t.Fatalf("device override did not win over settingsRepo: %+v", policy)
	}
}
