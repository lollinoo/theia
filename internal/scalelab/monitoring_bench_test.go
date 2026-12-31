package scalelab

// This file verifies the 1,500–5,000+ device scale-lab profiles and native monitoring benchmarks.

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/lollinoo/theia/internal/metrics/remotewrite"
	"github.com/lollinoo/theia/internal/syslog"
)

func TestBuiltinProfiles_Cover150030005000(t *testing.T) {
	cases := []struct {
		name         string
		wantDevices  int
		wantBurstAdd int
		wantUnresAdd int
	}{
		{name: "1500", wantDevices: 1500, wantBurstAdd: 75, wantUnresAdd: 300},
		{name: "3000", wantDevices: 3000, wantBurstAdd: 150, wantUnresAdd: 600},
		{name: "5000", wantDevices: 5000, wantBurstAdd: 250, wantUnresAdd: 1000},
	}

	prevDevices := 0
	for _, tc := range cases {
		profile, err := BuiltinProfile(tc.name)
		if err != nil {
			t.Fatalf("BuiltinProfile(%q): %v", tc.name, err)
		}
		if profile.Name != tc.name {
			t.Fatalf("profile name = %q, want %q", profile.Name, tc.name)
		}
		if profile.DeviceCount != tc.wantDevices {
			t.Fatalf("profile %s device_count = %d, want %d", tc.name, profile.DeviceCount, tc.wantDevices)
		}
		if profile.DeviceCount <= prevDevices {
			t.Fatalf("profile %s device_count %d not strictly greater than %d", tc.name, profile.DeviceCount, prevDevices)
		}
		prevDevices = profile.DeviceCount

		if profile.DefaultBurstAdds != tc.wantBurstAdd {
			t.Fatalf("profile %s default_burst_adds = %d, want %d", tc.name, profile.DefaultBurstAdds, tc.wantBurstAdd)
		}
		if profile.DefaultUnresolvedAdd != tc.wantUnresAdd {
			t.Fatalf("profile %s default_unresolved_add = %d, want %d", tc.name, profile.DefaultUnresolvedAdd, tc.wantUnresAdd)
		}
		if profile.PerformanceInterval != 30*time.Second || profile.OperationalInterval != 60*time.Second || profile.StaticInterval != 5*time.Minute {
			t.Fatalf("profile %s unexpected intervals: perf=%s op=%s static=%s", tc.name, profile.PerformanceInterval, profile.OperationalInterval, profile.StaticInterval)
		}
	}
}

func TestRunMonitoringBenchmark_Profile1500PassesAssertions(t *testing.T) {
	profile, err := BuiltinProfile("1500")
	if err != nil {
		t.Fatalf("BuiltinProfile(1500): %v", err)
	}
	scenario, err := BuiltinScenario("baseline", profile)
	if err != nil {
		t.Fatalf("BuiltinScenario(baseline): %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	report, err := RunMonitoringBenchmark(ctx, profile, scenario, MonitoringBenchmarkOptions{})
	if err != nil {
		t.Fatalf("RunMonitoringBenchmark(1500): %v", err)
	}

	if len(report.Assertions) != 10 {
		t.Fatalf("assertion count = %d, want 10", len(report.Assertions))
	}
	for _, a := range report.Assertions {
		if !a.Passed {
			t.Errorf("assertion %q failed: %s", a.Name, a.Details)
		}
	}
	if !report.Passed {
		t.Fatalf("expected monitoring benchmark report.Passed=true for profile 1500")
	}

	if report.RemoteWrite.Devices != 1500 {
		t.Fatalf("remote_write.devices = %d, want 1500", report.RemoteWrite.Devices)
	}
	if report.RemoteWrite.DynamicInterfacesDropped == 0 {
		t.Fatalf("expected dynamic interfaces to be dropped")
	}
	if report.RemoteWrite.CardinalityDropped == 0 {
		t.Fatalf("expected cardinality cap check to drop excess dynamic interfaces")
	}
	if report.Alerting.FiringInstances == 0 {
		t.Fatalf("expected deterministic breaching series to fire alerts")
	}
	if report.Alerting.SilencedInstances == 0 {
		t.Fatalf("expected regex silences to silence matching firing instances")
	}
}

func TestRunMonitoringBenchmark_Profile5000(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping 5,000-device monitoring benchmark under -short")
	}

	profile, err := BuiltinProfile("5000")
	if err != nil {
		t.Fatalf("BuiltinProfile(5000): %v", err)
	}
	scenario, err := BuiltinScenario("baseline", profile)
	if err != nil {
		t.Fatalf("BuiltinScenario(baseline): %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	report, err := RunMonitoringBenchmark(ctx, profile, scenario, MonitoringBenchmarkOptions{})
	if err != nil {
		t.Fatalf("RunMonitoringBenchmark(5000): %v", err)
	}

	for _, a := range report.Assertions {
		if !a.Passed {
			t.Errorf("assertion %q failed: %s", a.Name, a.Details)
		}
	}
	if !report.Passed {
		t.Fatalf("expected monitoring benchmark report.Passed=true for profile 5000")
	}
}

func TestEvaluateMonitoringAssertions_RejectsRegressions(t *testing.T) {
	baseRW := RemoteWriteBenchReport{
		SamplesEnqueued:          1000,
		SamplesWritten:           1000,
		SamplesDropped:           0,
		DynamicInterfacesDropped: 16,
		CardinalityDropped:       10,
		PhysicalUplinksEvicted:   0,
		QueueDepthMax:            500,
		DrainDurationMs:          120,
	}
	baseSL := SyslogBenchReport{
		UDPFramesSent:        500,
		TCPFramesSent:        500,
		LogsReceived:         950,
		LogsDropped:          0,
		SpoofFloodIPsSent:    12000,
		LimiterLenAfterFlood: syslog.MaxTrackedIPs,
		LimiterCap:           syslog.MaxTrackedIPs,
		RateLimitedDrops:     180,
		UnknownIPDrops:       20,
		DrainDurationMs:      150,
	}
	baseAL := AlertEvalBenchReport{
		RuleCount:         18,
		Ticks:             3,
		FiringInstances:   10,
		SilencedInstances: 2,
		EvalLatency:       LatencySummary{P95Ms: 25},
	}
	baseRes := ResourceUsageSummary{GoroutineDelta: 0}
	baseSig := monitoringAssertionSignals{udpLogsReceived: 450}

	find := func(assertions []MonitoringAssertion, name string) MonitoringAssertion {
		t.Helper()
		for _, a := range assertions {
			if a.Name == name {
				return a
			}
		}
		t.Fatalf("assertion %q not found", name)
		return MonitoringAssertion{}
	}

	for _, a := range evaluateMonitoringAssertions(baseRW, baseSL, baseAL, baseRes, baseSig) {
		if !a.Passed {
			t.Fatalf("baseline assertion %q unexpectedly failed: %s", a.Name, a.Details)
		}
	}

	cases := []struct {
		name      string
		assertion string
		mutate    func(*RemoteWriteBenchReport, *SyslogBenchReport, *AlertEvalBenchReport, *ResourceUsageSummary, *monitoringAssertionSignals)
	}{
		{
			name:      "queue at capacity fails",
			assertion: "remote_write_queue_bounded",
			mutate:    func(rw *RemoteWriteBenchReport, _ *SyslogBenchReport, _ *AlertEvalBenchReport, _ *ResourceUsageSummary, _ *monitoringAssertionSignals) { rw.QueueDepthMax = remotewrite.DefaultQueueCapacity },
		},
		{
			name:      "samples written mismatch fails",
			assertion: "remote_write_zero_baseline_drops",
			mutate:    func(rw *RemoteWriteBenchReport, _ *SyslogBenchReport, _ *AlertEvalBenchReport, _ *ResourceUsageSummary, _ *monitoringAssertionSignals) { rw.SamplesWritten = int64(rw.SamplesEnqueued - 1) },
		},
		{
			name:      "zero cardinality drops fails",
			assertion: "physical_uplinks_protected",
			mutate:    func(rw *RemoteWriteBenchReport, _ *SyslogBenchReport, _ *AlertEvalBenchReport, _ *ResourceUsageSummary, _ *monitoringAssertionSignals) { rw.CardinalityDropped = 0 },
		},
		{
			name:      "rw drain error fails",
			assertion: "remote_write_drain_bounded",
			mutate:    func(_ *RemoteWriteBenchReport, _ *SyslogBenchReport, _ *AlertEvalBenchReport, _ *ResourceUsageSummary, sig *monitoringAssertionSignals) { sig.rwDrainErr = errors.New("deadline exceeded") },
		},
		{
			name:      "vl drain error fails",
			assertion: "syslog_ingest_and_drain_bounded",
			mutate:    func(_ *RemoteWriteBenchReport, _ *SyslogBenchReport, _ *AlertEvalBenchReport, _ *ResourceUsageSummary, sig *monitoringAssertionSignals) { sig.vlDrainErr = errors.New("deadline exceeded") },
		},
		{
			name:      "vl logs dropped fails",
			assertion: "syslog_ingest_and_drain_bounded",
			mutate:    func(_ *RemoteWriteBenchReport, sl *SyslogBenchReport, _ *AlertEvalBenchReport, _ *ResourceUsageSummary, _ *monitoringAssertionSignals) { sl.LogsDropped = 1 },
		},
		{
			name:      "zero udp logs fails",
			assertion: "syslog_ingest_and_drain_bounded",
			mutate:    func(_ *RemoteWriteBenchReport, _ *SyslogBenchReport, _ *AlertEvalBenchReport, _ *ResourceUsageSummary, sig *monitoringAssertionSignals) { sig.udpLogsReceived = 0 },
		},
		{
			name:      "limiter len mismatch fails",
			assertion: "syslog_lru_cap_enforced",
			mutate:    func(_ *RemoteWriteBenchReport, sl *SyslogBenchReport, _ *AlertEvalBenchReport, _ *ResourceUsageSummary, _ *monitoringAssertionSignals) { sl.LimiterLenAfterFlood = 0 },
		},
		{
			name:      "zero firing alerts fails",
			assertion: "evaluator_tick_within_interval",
			mutate:    func(_ *RemoteWriteBenchReport, _ *SyslogBenchReport, al *AlertEvalBenchReport, _ *ResourceUsageSummary, _ *monitoringAssertionSignals) { al.FiringInstances = 0 },
		},
		{
			name:      "zero silenced alerts fails",
			assertion: "evaluator_tick_within_interval",
			mutate:    func(_ *RemoteWriteBenchReport, _ *SyslogBenchReport, al *AlertEvalBenchReport, _ *ResourceUsageSummary, _ *monitoringAssertionSignals) { al.SilencedInstances = 0 },
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rw, sl, al, res, sig := baseRW, baseSL, baseAL, baseRes, baseSig
			tc.mutate(&rw, &sl, &al, &res, &sig)
			got := find(evaluateMonitoringAssertions(rw, sl, al, res, sig), tc.assertion)
			if got.Passed {
				t.Fatalf("expected assertion %q to fail for %s, but it passed (%s)", tc.assertion, tc.name, got.Details)
			}
		})
	}
}
