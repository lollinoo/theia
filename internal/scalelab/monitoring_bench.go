package scalelab

// This file implements in-process native monitoring scale benchmarks exercising the real
// remotewrite, syslog, victorialogs, presets, and evaluator packages over loopback.

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	"github.com/lollinoo/theia/internal/cache"
	"github.com/lollinoo/theia/internal/domain"
	"github.com/lollinoo/theia/internal/metrics/remotewrite"
	"github.com/lollinoo/theia/internal/monitoringalerts/evaluator"
	"github.com/lollinoo/theia/internal/monitoringalerts/presets"
	"github.com/lollinoo/theia/internal/monitoringquery"
	"github.com/lollinoo/theia/internal/observability"
	"github.com/lollinoo/theia/internal/syslog"
	"github.com/lollinoo/theia/internal/victorialogs"
)

const (
	defaultStaticInterfacesPerDevice  = 8
	defaultDynamicInterfacesPerDevice = 16
	defaultMaxInterfaceSeries         = 256
	defaultSpoofFloodIPs              = 12000
	defaultAlertTicks                 = 3
	defaultMinSyslogMessages          = 1000
	maxAllowedDrainMs                 = 4000.0
	maxAllowedGoroutineDelta          = 10
	evalIntervalBoundMs               = 15000.0
)

func (o MonitoringBenchmarkOptions) withDefaults(profile Profile) MonitoringBenchmarkOptions {
	if o.StaticInterfacesPerDevice <= 0 {
		o.StaticInterfacesPerDevice = defaultStaticInterfacesPerDevice
	}
	if o.DynamicInterfacesPerDevice <= 0 {
		o.DynamicInterfacesPerDevice = defaultDynamicInterfacesPerDevice
	}
	if o.MaxInterfaceSeries <= 0 {
		o.MaxInterfaceSeries = defaultMaxInterfaceSeries
	}
	if o.SyslogMessages <= 0 {
		o.SyslogMessages = max(profile.DeviceCount*2, defaultMinSyslogMessages)
	}
	if o.SpoofFloodIPs <= 0 {
		o.SpoofFloodIPs = defaultSpoofFloodIPs
	}
	if o.AlertTicks <= 0 {
		o.AlertTicks = defaultAlertTicks
	}
	return o
}

// RunMonitoringBenchmark executes the native monitoring scale benchmark suite
// (Remote Write + cardinality protection, Syslog UDP/TCP + VictoriaLogs + spoof-flood,
// and native Alert Evaluator across all 18 built-in rules) for the supplied profile.
func RunMonitoringBenchmark(
	ctx context.Context,
	profile Profile,
	scenario Scenario,
	opts MonitoringBenchmarkOptions,
) (*MonitoringBenchmarkReport, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if profile.DeviceCount <= 0 {
		return nil, fmt.Errorf("profile device count must be positive, got %d", profile.DeviceCount)
	}
	opts = opts.withDefaults(profile)

	runtime.GC()
	var memBefore runtime.MemStats
	runtime.ReadMemStats(&memBefore)
	goroutinesBefore := runtime.NumGoroutine()

	rwOut, err := runRemoteWriteBench(ctx, profile, scenario, opts)
	if err != nil {
		return nil, fmt.Errorf("remote_write benchmark: %w", err)
	}

	slOut, err := runSyslogBench(ctx, profile, scenario, opts)
	if err != nil {
		return nil, fmt.Errorf("syslog benchmark: %w", err)
	}

	alReport, err := runAlertEvalBench(ctx, profile, scenario, opts)
	if err != nil {
		return nil, fmt.Errorf("alert evaluator benchmark: %w", err)
	}

	// Allow loopback httptest idle-connection goroutines to unwind before measuring delta.
	runtime.GC()
	goroutinesAfter := runtime.NumGoroutine()
	settleDeadline := time.Now().Add(250 * time.Millisecond)
	for goroutinesAfter-goroutinesBefore > maxAllowedGoroutineDelta && time.Now().Before(settleDeadline) {
		time.Sleep(10 * time.Millisecond)
		runtime.GC()
		goroutinesAfter = runtime.NumGoroutine()
	}

	var memAfter runtime.MemStats
	runtime.ReadMemStats(&memAfter)

	resources := ResourceUsageSummary{
		HeapAllocBeforeBytes: memBefore.HeapAlloc,
		HeapAllocAfterBytes:  memAfter.HeapAlloc,
		HeapDeltaBytes:       int64(memAfter.HeapAlloc) - int64(memBefore.HeapAlloc),
		GoroutinesBefore:     goroutinesBefore,
		GoroutinesAfter:      goroutinesAfter,
		GoroutineDelta:       goroutinesAfter - goroutinesBefore,
	}

	assertions := evaluateMonitoringAssertions(
		rwOut.report,
		slOut.report,
		alReport,
		resources,
		monitoringAssertionSignals{
			rwDrainErr:      rwOut.drainErr,
			vlDrainErr:      slOut.drainErr,
			udpLogsReceived: slOut.udpLogsReceived,
		},
	)
	passed := true
	for _, a := range assertions {
		if !a.Passed {
			passed = false
			break
		}
	}

	return &MonitoringBenchmarkReport{
		RemoteWrite: rwOut.report,
		Syslog:      slOut.report,
		Alerting:    alReport,
		Resources:   resources,
		Passed:      passed,
		Assertions:  assertions,
	}, nil
}

type benchInterface struct {
	Name    string
	IfIndex int
	IfType  int
	Static  bool
}

type rwBenchOutcome struct {
	report   RemoteWriteBenchReport
	drainErr error
}

type syslogBenchOutcome struct {
	report          SyslogBenchReport
	drainErr        error
	udpLogsReceived int64
}

type monitoringAssertionSignals struct {
	rwDrainErr      error
	vlDrainErr      error
	udpLogsReceived int64
}

func runRemoteWriteBench(
	ctx context.Context,
	profile Profile,
	_ Scenario,
	opts MonitoringBenchmarkOptions,
) (rwBenchOutcome, error) {
	reg := observability.NewRegistry()

	var (
		batchesReceived atomic.Int64
		latMu           sync.Mutex
		flushLatencies  []float64
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		_, _ = io.Copy(io.Discard, r.Body)
		_ = r.Body.Close()
		batchesReceived.Add(1)

		ms := time.Since(start).Seconds() * 1000
		latMu.Lock()
		flushLatencies = append(flushLatencies, ms)
		latMu.Unlock()

		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	tr := &http.Transport{}
	defer tr.CloseIdleConnections()

	cfg := remotewrite.DefaultConfig(srv.URL + "/api/v1/write")
	cfg.Registry = reg
	cfg.FlushInterval = 50 * time.Millisecond
	cfg.ShutdownFlushTimeout = 4 * time.Second
	cfg.HTTPClient = &http.Client{Transport: tr}

	writer, err := remotewrite.NewWriter(cfg)
	if err != nil {
		return rwBenchOutcome{}, err
	}
	writer.Start()

	defaultDisabled := false
	maxSeries := opts.MaxInterfaceSeries
	defaultPolicy := remotewrite.ResolveInterfacePolicy(
		remotewrite.InterfacePolicyOverride{},
		remotewrite.InterfacePolicyOverride{},
		remotewrite.InterfacePolicyOverride{
			DynamicInterfacesEnabled: &defaultDisabled,
			MaxInterfaceSeries:       &maxSeries,
		},
	)

	// Secondary policy verifies dynamic-enabled cardinality capping never evicts static uplinks
	// even though ASCII '<' in <pppoe-user-*> sorts before 'e'/'s'.
	dynamicEnabled := true
	tightCap := opts.StaticInterfacesPerDevice + 2
	cappedPolicy := remotewrite.ResolveInterfacePolicy(
		remotewrite.InterfacePolicyOverride{
			DynamicInterfacesEnabled: &dynamicEnabled,
			MaxInterfaceSeries:       &tightCap,
		},
		remotewrite.InterfacePolicyOverride{},
		remotewrite.InterfacePolicyOverride{},
	)

	templateIfaces := buildBenchInterfaces(opts.StaticInterfacesPerDevice, opts.DynamicInterfacesPerDevice)
	now := time.Now().UTC()
	up := true
	snmpOK := true
	netOK := true

	var (
		samplesEnqueued          int
		dynamicInterfacesDropped int
		cardinalityDropped       int
		physicalUplinksEvicted   int
		queueDepthMax            int64
	)

	benchStart := time.Now()
	highWatermark := int64(cfg.QueueCapacity * 6 / 10)

	for i := 0; i < profile.DeviceCount; i++ {
		if ctx.Err() != nil {
			break
		}

		devID := deviceID(i)
		ip := syntheticDeviceIP(i)
		id := remotewrite.DeviceIdentity{
			DeviceID:      devID,
			Hostname:      fmt.Sprintf("scale-router-%04d", i+1),
			IP:            ip,
			Vendor:        "mikrotik",
			SysName:       fmt.Sprintf("scale-router-%04d", i+1),
			OSVersion:     "7.16.1",
			HardwareModel: "CCR2004-1G-12S+2XS",
		}

		kept, droppedDyn, droppedCard := remotewrite.FilterInterfaces(templateIfaces, func(it benchInterface) string {
			return it.Name
		}, defaultPolicy)
		dynamicInterfacesDropped += droppedDyn
		cardinalityDropped += droppedCard
		physicalUplinksEvicted += countEvictedStaticUplinks(opts.StaticInterfacesPerDevice, kept)

		// Periodically exercise enabled+capped dynamic churn to prove uplinks are never evicted.
		if i%100 == 0 {
			cappedKept, _, cappedCard := remotewrite.FilterInterfaces(templateIfaces, func(it benchInterface) string {
				return it.Name
			}, cappedPolicy)
			cardinalityDropped += cappedCard
			physicalUplinksEvicted += countEvictedStaticUplinks(opts.StaticInterfacesPerDevice, cappedKept)
		}

		uptime := float64(86400 + i*17)
		cpu := float64(15 + (i % 70))
		mem := float64(30 + (i % 50))
		temp := float64(38 + (i % 25))
		volt := 24.1

		batch := make([]remotewrite.Sample, 0, 10+len(kept)*9)
		batch = append(batch, remotewrite.BuildDeviceInfoSamples(id, now)...)
		batch = append(batch, remotewrite.BuildDeviceReachabilitySamples(id, &up, &snmpOK, &netOK, now)...)
		batch = append(batch, remotewrite.BuildDeviceMetricsSamples(id, remotewrite.DeviceMetricsInput{
			UptimeSeconds:      &uptime,
			CPUPercent:         &cpu,
			MemoryPercent:      &mem,
			TemperatureCelsius: &temp,
			VoltageVolts:       &volt,
			Sensors: []remotewrite.SensorReading{
				{Name: "cpu-temperature", Unit: "celsius", Value: temp},
			},
		}, now)...)

		for idx, iface := range kept {
			rx := uint64(1_000_000 + (i+1)*(idx+1)*4096)
			tx := uint64(500_000 + (i+1)*(idx+1)*2048)
			speed := uint64(10_000_000_000)
			if strings.HasPrefix(iface.Name, "ether") {
				speed = 1_000_000_000
			}
			downs := uint64(idx % 3)
			fcs := uint64(0)

			batch = append(batch, remotewrite.BuildInterfaceCounterSamples(id, remotewrite.InterfaceCounterInput{
				IfName:     iface.Name,
				IfIndex:    iface.IfIndex,
				IfType:     iface.IfType,
				RxBytes:    &rx,
				TxBytes:    &tx,
				SpeedBps:   &speed,
				LinkDowns:  &downs,
				RxFCSError: &fcs,
				TxFCSError: &fcs,
			}, now)...)
			batch = append(batch, remotewrite.BuildInterfaceStatusSamples(id, remotewrite.InterfaceStatusInput{
				IfName:          iface.Name,
				IfIndex:         iface.IfIndex,
				IfType:          iface.IfType,
				OperStatus:      "up",
				OperStatusCode:  1,
				AdminStatus:     "up",
				AdminStatusCode: 1,
				SpeedBps:        &speed,
			}, now)...)
		}

		writer.Enqueue(batch)
		samplesEnqueued += len(batch)

		// Sample queue depth periodically and yield briefly above the high watermark so
		// large 5,000-device bursts pace like staggered pollers instead of overflowing the ring.
		if i == 0 || (i+1)%100 == 0 || i == profile.DeviceCount-1 {
			depth := int64(parsePromMetricSum(reg.MarshalPrometheus(), "theia_remote_write_queue_depth", ""))
			if depth > queueDepthMax {
				queueDepthMax = depth
			}
			for depth > highWatermark && ctx.Err() == nil {
				time.Sleep(5 * time.Millisecond)
				depth = int64(parsePromMetricSum(reg.MarshalPrometheus(), "theia_remote_write_queue_depth", ""))
				if depth > queueDepthMax {
					queueDepthMax = depth
				}
			}
		}
	}

	avail := 99.5
	avgCPU := 42.0
	rollupSamples := remotewrite.BuildFleetRollupSamples(remotewrite.FleetRollupSnapshot{
		Devices:             remotewrite.RollupDeviceCounts{Up: profile.DeviceCount},
		DevicesByVendor:     map[string]remotewrite.RollupDeviceCounts{"mikrotik": {Up: profile.DeviceCount}},
		AvailabilityPercent: &avail,
		CPUPercentAvg:       &avgCPU,
		Links:               remotewrite.RollupLinkCounts{Up: profile.DeviceCount},
	}, now)
	writer.Enqueue(rollupSamples)
	samplesEnqueued += len(rollupSamples)

	drainStart := time.Now()
	drainCtx, drainCancel := context.WithTimeout(ctx, 4*time.Second)
	drainErr := writer.StopWithContext(drainCtx)
	drainCancel()
	drainMs := time.Since(drainStart).Seconds() * 1000
	if drainErr != nil && ctx.Err() != nil {
		return rwBenchOutcome{}, drainErr
	}

	totalSec := time.Since(benchStart).Seconds()
	metricsText := reg.MarshalPrometheus()
	samplesWritten := int64(parsePromMetricSum(metricsText, "theia_remote_write_samples_written_total", ""))
	samplesDropped := int64(parsePromMetricSum(metricsText, "theia_remote_write_samples_dropped_total", ""))

	throughput := 0.0
	if totalSec > 0 {
		throughput = float64(samplesWritten) / totalSec
	}

	latMu.Lock()
	latSummary := summarizeLatencies(flushLatencies)
	latMu.Unlock()

	return rwBenchOutcome{
		report: RemoteWriteBenchReport{
			Devices:                  profile.DeviceCount,
			SamplesEnqueued:          samplesEnqueued,
			SamplesWritten:           samplesWritten,
			SamplesDropped:           samplesDropped,
			DynamicInterfacesDropped: dynamicInterfacesDropped,
			CardinalityDropped:       cardinalityDropped,
			PhysicalUplinksEvicted:   physicalUplinksEvicted,
			BatchesReceived:          batchesReceived.Load(),
			QueueDepthMax:            queueDepthMax,
			ThroughputSamplesPerSec:  throughput,
			FlushLatency:             latSummary,
			DrainDurationMs:          drainMs,
		},
		drainErr: drainErr,
	}, nil
}

func buildBenchInterfaces(staticCount, dynamicCount int) []benchInterface {
	out := make([]benchInterface, 0, staticCount+dynamicCount)
	idx := 1
	// Include ether1..6 and sfp-sfpplus1..2 (scaling cleanly for custom counts).
	etherCount := min(staticCount, 6)
	for i := 1; i <= etherCount; i++ {
		out = append(out, benchInterface{
			Name:    fmt.Sprintf("ether%d", i),
			IfIndex: idx,
			IfType:  6, // ethernetCsmacd
			Static:  true,
		})
		idx++
	}
	for i := 1; i <= staticCount-etherCount; i++ {
		out = append(out, benchInterface{
			Name:    fmt.Sprintf("sfp-sfpplus%d", i),
			IfIndex: idx,
			IfType:  6,
			Static:  true,
		})
		idx++
	}
	for i := 1; i <= dynamicCount; i++ {
		out = append(out, benchInterface{
			Name:    fmt.Sprintf("<pppoe-user-%04d>", i),
			IfIndex: idx,
			IfType:  23, // ppp
			Static:  false,
		})
		idx++
	}
	return out
}

func countEvictedStaticUplinks(expectedStatic int, kept []benchInterface) int {
	keptStatic := 0
	for _, it := range kept {
		if it.Static {
			keptStatic++
		}
	}
	if keptStatic >= expectedStatic {
		return 0
	}
	return expectedStatic - keptStatic
}

type benchSyslogDeviceLookup struct {
	devices map[string]syslog.DeviceMatch
}

func (l *benchSyslogDeviceLookup) LookupDeviceByIP(ip string) (syslog.DeviceMatch, bool) {
	m, ok := l.devices[ip]
	return m, ok
}

type noopLogSink struct{}

func (noopLogSink) Enqueue([]victorialogs.LogEntry) {}

func runSyslogBench(
	ctx context.Context,
	profile Profile,
	_ Scenario,
	opts MonitoringBenchmarkOptions,
) (syslogBenchOutcome, error) {
	reg := observability.NewRegistry()

	var (
		linesReceived    atomic.Int64
		udpLinesReceived atomic.Int64
		latMu            sync.Mutex
		ingestLat        []float64
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		var reader io.Reader = r.Body
		if strings.EqualFold(r.Header.Get("Content-Encoding"), "gzip") {
			gz, err := gzip.NewReader(r.Body)
			if err != nil {
				_ = r.Body.Close()
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			defer gz.Close()
			reader = gz
		}
		raw, err := io.ReadAll(reader)
		_ = r.Body.Close()
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}

		count := int64(bytes.Count(raw, []byte{'\n'}))
		if len(raw) > 0 && raw[len(raw)-1] != '\n' {
			count++
		}
		linesReceived.Add(count)
		udpLinesReceived.Add(int64(bytes.Count(raw, []byte(`"protocol":"udp"`))))

		ms := time.Since(start).Seconds() * 1000
		latMu.Lock()
		ingestLat = append(ingestLat, ms)
		latMu.Unlock()

		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	tr := &http.Transport{}
	defer tr.CloseIdleConnections()

	vlCfg := victorialogs.DefaultWriterConfig(srv.URL + "/insert/jsonline")
	vlCfg.FlushInterval = 50 * time.Millisecond
	vlCfg.ShutdownFlushTimeout = 4 * time.Second
	vlCfg.Registry = reg
	vlCfg.HTTPClient = &http.Client{Transport: tr}

	vlWriter, err := victorialogs.NewWriter(vlCfg)
	if err != nil {
		return syslogBenchOutcome{}, err
	}
	vlWriter.Start()

	lookupMap := make(map[string]syslog.DeviceMatch, profile.DeviceCount+1)
	lookupMap["127.0.0.1"] = syslog.DeviceMatch{
		DeviceID: deviceID(0),
		Hostname: "scale-router-0001",
		Vendor:   "mikrotik",
	}
	for i := 0; i < profile.DeviceCount; i++ {
		lookupMap[syntheticDeviceIP(i)] = syslog.DeviceMatch{
			DeviceID: deviceID(i),
			Hostname: fmt.Sprintf("scale-router-%04d", i+1),
			Vendor:   "mikrotik",
		}
	}

	queueCap := max(opts.SyslogMessages*2, syslog.DefaultQueueCapacity)
	receiver, err := syslog.NewReceiver(syslog.Config{
		UDPAddr:       "127.0.0.1:0",
		TCPAddr:       "127.0.0.1:0",
		QueueCapacity: queueCap,
		DeviceLookup:  &benchSyslogDeviceLookup{devices: lookupMap},
		PolicyProvider: func() syslog.PolicySnapshot {
			return syslog.PolicySnapshot{
				UnknownIPPolicy: syslog.UnknownIPPolicyDrop,
				RateLimitPerIP:  100000,
				RateBurstPerIP:  100000,
			}
		},
		Sink:     vlWriter,
		Registry: reg,
	})
	if err != nil {
		vlWriter.Stop()
		return syslogBenchOutcome{}, err
	}
	if err := receiver.Start(); err != nil {
		vlWriter.Stop()
		return syslogBenchOutcome{}, err
	}

	udpCount := opts.SyslogMessages / 2
	tcpCount := opts.SyslogMessages - udpCount

	sampleFrames := []string{
		"<134>Dec 31 09:00:00 scale-router-0001 system,info device configuration changed by admin",
		"<132>Dec 31 09:00:01 scale-router-0001 interface,warning ether1 link down (peer core-02:ether1)",
		"<134>Dec 31 09:00:02 scale-router-0001 ospf,route,info neighbor 10.100.0.11 state Full on ether1",
		"<131>Dec 31 09:00:03 scale-router-0001 bgp,error peer 203.0.113.11 (AS64512) connection reset",
	}

	benchStart := time.Now()

	// Send loopback UDP frames.
	udpConn, err := net.Dial("udp", receiver.UDPAddr().String())
	if err != nil {
		receiver.Stop()
		vlWriter.Stop()
		return syslogBenchOutcome{}, fmt.Errorf("dial syslog udp: %w", err)
	}
	for i := 0; i < udpCount; i++ {
		frame := sampleFrames[i%len(sampleFrames)]
		_, _ = udpConn.Write([]byte(frame))
	}
	_ = udpConn.Close()

	// Send loopback TCP frames (RFC 6587 LF-delimited).
	tcpConn, err := net.Dial("tcp", receiver.TCPAddr().String())
	if err != nil {
		receiver.Stop()
		vlWriter.Stop()
		return syslogBenchOutcome{}, fmt.Errorf("dial syslog tcp: %w", err)
	}
	bw := bufio.NewWriterSize(tcpConn, 64*1024)
	for i := 0; i < tcpCount; i++ {
		frame := sampleFrames[i%len(sampleFrames)]
		_, _ = bw.WriteString(frame)
		_ = bw.WriteByte('\n')
	}
	_ = bw.Flush()
	_ = tcpConn.Close()

	// Wait briefly for loopback TCP/UDP frames to enter the receiver before stopping listeners.
	var queueDepthMax int64
	waitDeadline := time.Now().Add(2 * time.Second)
	var lastRecv float64
	stableTicks := 0
	for time.Now().Before(waitDeadline) && ctx.Err() == nil {
		prom := reg.MarshalPrometheus()
		depth := int64(parsePromMetricSum(prom, "theia_victorialogs_queue_depth", ""))
		if depth > queueDepthMax {
			queueDepthMax = depth
		}
		tcpRecv := parsePromMetricSum(prom, "theia_syslog_packets_received_total", `proto="tcp"`)
		totalRecv := parsePromMetricSum(prom, "theia_syslog_packets_received_total", "")
		if int(tcpRecv) >= tcpCount {
			if totalRecv == lastRecv {
				stableTicks++
				if stableTicks >= 3 {
					break
				}
			} else {
				stableTicks = 0
				lastRecv = totalRecv
			}
		}
		time.Sleep(10 * time.Millisecond)
	}

	drainStart := time.Now()
	receiver.Stop()
	drainCtx, drainCancel := context.WithTimeout(ctx, 4*time.Second)
	drainErr := vlWriter.StopWithContext(drainCtx)
	drainCancel()
	drainMs := time.Since(drainStart).Seconds() * 1000
	if drainErr != nil && ctx.Err() != nil {
		return syslogBenchOutcome{}, drainErr
	}

	totalSec := time.Since(benchStart).Seconds()
	prom := reg.MarshalPrometheus()
	vlDropped := int64(parsePromMetricSum(prom, "theia_victorialogs_entries_dropped_total", ""))
	logsReceived := linesReceived.Load()

	// Deterministic spoof-flood phase: prove 10k LRU IP table cap + per-IP rate limiting.
	limiter := syslog.NewIPLimiter(syslog.MaxTrackedIPs)
	floodNow := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
	for i := 0; i < opts.SpoofFloodIPs; i++ {
		ip := netip.AddrFrom4([4]byte{198, 18, byte((i >> 8) & 0xff), byte(i & 0xff)})
		_ = limiter.Allow(ip, floodNow, 10, 20)
	}
	limiterLen := limiter.Len()

	var rateLimitedDrops int64
	floodSource := netip.AddrFrom4([4]byte{198, 19, 0, 1})
	for i := 0; i < 200; i++ {
		if !limiter.Allow(floodSource, floodNow, 10, 20) {
			rateLimitedDrops++
		}
	}

	// Unknown-IP drop phase: verify drop policy rejects unmatched source IPs.
	unknownIPDrops, err := measureUnknownIPDrops(ctx)
	if err != nil {
		return syslogBenchOutcome{}, err
	}

	throughput := 0.0
	if totalSec > 0 {
		throughput = float64(logsReceived) / totalSec
	}

	latMu.Lock()
	latSummary := summarizeLatencies(ingestLat)
	latMu.Unlock()

	return syslogBenchOutcome{
		report: SyslogBenchReport{
			UDPFramesSent:           udpCount,
			TCPFramesSent:           tcpCount,
			LogsReceived:            logsReceived,
			LogsDropped:             vlDropped,
			SpoofFloodIPsSent:       opts.SpoofFloodIPs,
			LimiterLenAfterFlood:    limiterLen,
			LimiterCap:              syslog.MaxTrackedIPs,
			RateLimitedDrops:        rateLimitedDrops,
			UnknownIPDrops:          unknownIPDrops,
			QueueDepthMax:           queueDepthMax,
			ThroughputEntriesPerSec: throughput,
			IngestLatency:           latSummary,
			DrainDurationMs:         drainMs,
		},
		drainErr:        drainErr,
		udpLogsReceived: udpLinesReceived.Load(),
	}, nil
}

func measureUnknownIPDrops(ctx context.Context) (int64, error) {
	dropReg := observability.NewRegistry()
	dropReceiver, err := syslog.NewReceiver(syslog.Config{
		TCPAddr:       "127.0.0.1:0",
		DeviceLookup:  nil,
		PolicyProvider: func() syslog.PolicySnapshot {
			return syslog.PolicySnapshot{
				UnknownIPPolicy: syslog.UnknownIPPolicyDrop,
				RateLimitPerIP:  1000,
				RateBurstPerIP:  1000,
			}
		},
		Sink:     noopLogSink{},
		Registry: dropReg,
	})
	if err != nil {
		return 0, fmt.Errorf("create drop-policy syslog receiver: %w", err)
	}
	if err := dropReceiver.Start(); err != nil {
		return 0, fmt.Errorf("start drop-policy syslog receiver: %w", err)
	}
	defer dropReceiver.Stop()

	const probeFrames = 20
	conn, err := net.Dial("tcp", dropReceiver.TCPAddr().String())
	if err != nil {
		return 0, fmt.Errorf("dial drop-policy syslog receiver: %w", err)
	}
	for i := 0; i < probeFrames; i++ {
		_, _ = io.WriteString(conn, "<134>Dec 31 09:00:00 rogue-host system,info unauthorized syslog probe\n")
	}
	_ = conn.Close()

	deadline := time.Now().Add(500 * time.Millisecond)
	var drops int64
	for time.Now().Before(deadline) && ctx.Err() == nil {
		drops = int64(parsePromMetricSum(dropReg.MarshalPrometheus(), "theia_syslog_messages_dropped_total", `reason="unknown_ip"`))
		if drops >= probeFrames {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	return drops, nil
}

func runAlertEvalBench(
	ctx context.Context,
	profile Profile,
	_ Scenario,
	opts MonitoringBenchmarkOptions,
) (AlertEvalBenchReport, error) {
	rules, err := presets.BuiltinAlertRules()
	if err != nil {
		return AlertEvalBenchReport{}, fmt.Errorf("load builtin alert rules: %w", err)
	}

	baseTime := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
	silences := buildBenchSilences(baseTime)

	repo := newBenchAlertRepo(rules, silences)
	querySvc := newBenchAlertQueryService(profile.DeviceCount, baseTime)
	devLookup := newBenchAlertDeviceLookup(profile.DeviceCount)

	var clockMu sync.Mutex
	currentTime := baseTime
	nowFn := func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return currentTime
	}

	ev := evaluator.NewEvaluator(evaluator.EvaluatorConfig{
		Repo:         repo,
		QueryService: querySvc,
		DeviceLookup: devLookup,
		Now:          nowFn,
	})
	defer ev.Stop()

	tickDurations := make([]float64, 0, opts.AlertTicks)
	for tick := 0; tick < opts.AlertTicks; tick++ {
		if ctx.Err() != nil {
			break
		}
		if tick > 0 {
			// Advance by 65s so all 30s/60s eval intervals & for_seconds durations trigger pending -> firing.
			clockMu.Lock()
			currentTime = currentTime.Add(65 * time.Second)
			clockMu.Unlock()
		}
		start := time.Now()
		ev.EvaluateOnce(ctx)
		tickDurations = append(tickDurations, time.Since(start).Seconds()*1000)
	}

	firingCount, silencedCount := repo.countFiringAndSilenced()

	return AlertEvalBenchReport{
		RuleCount:           len(rules),
		SeriesPerDeviceRule: profile.DeviceCount,
		SilenceCount:        len(silences),
		Ticks:               len(tickDurations),
		FiringInstances:     firingCount,
		SilencedInstances:   silencedCount,
		EvalLatency:         summarizeLatencies(tickDurations),
	}, nil
}

func buildBenchSilences(baseTime time.Time) []domain.AlertSilence {
	starts := baseTime.Add(-1 * time.Hour)
	ends := baseTime.Add(24 * time.Hour)
	return []domain.AlertSilence{
		{
			ID:       "bench-silence-1",
			Comment:  "Regex silence for maintenance batch 0001-0050",
			Matchers: []domain.AlertLabelMatcher{{Name: "hostname", Operator: domain.AlertMatcherOpRegex, Value: `^scale-router-00(0[1-9]|[1-4][0-9]|50)$`}},
			StartsAt: starts,
			EndsAt:   ends,
			Active:   true,
		},
		{
			ID:       "bench-silence-2",
			Comment:  "Regex silence for uplink ether1 flapping",
			Matchers: []domain.AlertLabelMatcher{{Name: "if_name", Operator: domain.AlertMatcherOpRegex, Value: `^ether1$`}, {Name: "hostname", Operator: domain.AlertMatcherOpRegex, Value: `^scale-router-01[0-9]{2}$`}},
			StartsAt: starts,
			EndsAt:   ends,
			Active:   true,
		},
		{
			ID:       "bench-silence-3",
			Comment:  "Regex silence for staging rack",
			Matchers: []domain.AlertLabelMatcher{{Name: "hostname", Operator: domain.AlertMatcherOpRegex, Value: `^staging-.*$`}},
			StartsAt: starts,
			EndsAt:   ends,
			Active:   true,
		},
		{
			ID:       "bench-silence-4",
			Comment:  "Exact vendor silence for non-matching vendor",
			Matchers: []domain.AlertLabelMatcher{{Name: "vendor", Operator: domain.AlertMatcherOpEQ, Value: "ubiquiti"}},
			StartsAt: starts,
			EndsAt:   ends,
			Active:   true,
		},
		{
			ID:       "bench-silence-5",
			Comment:  "Regex silence for lab interfaces",
			Matchers: []domain.AlertLabelMatcher{{Name: "if_name", Operator: domain.AlertMatcherOpRegex, Value: `^lab-.*$`}},
			StartsAt: starts,
			EndsAt:   ends,
			Active:   true,
		},
	}
}

func evaluateMonitoringAssertions(
	rw RemoteWriteBenchReport,
	sl SyslogBenchReport,
	al AlertEvalBenchReport,
	res ResourceUsageSummary,
	sig monitoringAssertionSignals,
) []MonitoringAssertion {
	return []MonitoringAssertion{
		{
			Name:   "physical_uplinks_protected",
			Passed: rw.PhysicalUplinksEvicted == 0 && rw.DynamicInterfacesDropped > 0 && rw.CardinalityDropped > 0,
			Details: fmt.Sprintf(
				"physical_uplinks_evicted=%d (want 0) dynamic_dropped=%d cardinality_dropped=%d",
				rw.PhysicalUplinksEvicted, rw.DynamicInterfacesDropped, rw.CardinalityDropped,
			),
		},
		{
			Name:   "remote_write_zero_baseline_drops",
			Passed: rw.SamplesDropped == 0 && rw.SamplesWritten > 0 && rw.SamplesWritten == int64(rw.SamplesEnqueued),
			Details: fmt.Sprintf(
				"samples_enqueued=%d samples_written=%d samples_dropped=%d",
				rw.SamplesEnqueued, rw.SamplesWritten, rw.SamplesDropped,
			),
		},
		{
			Name:   "remote_write_queue_bounded",
			Passed: rw.QueueDepthMax > 0 && rw.QueueDepthMax < remotewrite.DefaultQueueCapacity,
			Details: fmt.Sprintf(
				"queue_depth_max=%d cap=%d (want 0 < depth < cap)",
				rw.QueueDepthMax, remotewrite.DefaultQueueCapacity,
			),
		},
		{
			Name:   "remote_write_drain_bounded",
			Passed: sig.rwDrainErr == nil && rw.DrainDurationMs <= maxAllowedDrainMs,
			Details: fmt.Sprintf(
				"drain_duration_ms=%.2f (max %.0f) drain_err=%v",
				rw.DrainDurationMs, maxAllowedDrainMs, sig.rwDrainErr,
			),
		},
		{
			Name:   "syslog_lru_cap_enforced",
			Passed: sl.SpoofFloodIPsSent > sl.LimiterCap && sl.LimiterLenAfterFlood == sl.LimiterCap,
			Details: fmt.Sprintf(
				"limiter_len=%d cap=%d after %d spoofed IPs",
				sl.LimiterLenAfterFlood, sl.LimiterCap, sl.SpoofFloodIPsSent,
			),
		},
		{
			Name:    "syslog_rate_limit_enforced",
			Passed:  sl.RateLimitedDrops > 0 && sl.UnknownIPDrops > 0,
			Details: fmt.Sprintf("rate_limited_drops=%d unknown_ip_drops=%d", sl.RateLimitedDrops, sl.UnknownIPDrops),
		},
		{
			Name: "syslog_ingest_and_drain_bounded",
			Passed: sig.vlDrainErr == nil &&
				sl.LogsDropped == 0 &&
				sl.LogsReceived >= int64(sl.TCPFramesSent) &&
				sig.udpLogsReceived > 0 &&
				sl.DrainDurationMs <= maxAllowedDrainMs,
			Details: fmt.Sprintf(
				"logs_received=%d tcp_sent=%d udp_received=%d logs_dropped=%d drain_duration_ms=%.2f (max %.0f) drain_err=%v",
				sl.LogsReceived, sl.TCPFramesSent, sig.udpLogsReceived, sl.LogsDropped, sl.DrainDurationMs, maxAllowedDrainMs, sig.vlDrainErr,
			),
		},
		{
			Name:    "evaluator_rules_loaded",
			Passed:  al.RuleCount == 18,
			Details: fmt.Sprintf("rule_count=%d (want 18)", al.RuleCount),
		},
		{
			Name: "evaluator_tick_within_interval",
			Passed: al.Ticks > 0 &&
				al.FiringInstances > 0 &&
				al.SilencedInstances > 0 &&
				al.EvalLatency.P95Ms < evalIntervalBoundMs,
			Details: fmt.Sprintf(
				"ticks=%d firing=%d silenced=%d eval_p95_ms=%.2f (max %.0f)",
				al.Ticks, al.FiringInstances, al.SilencedInstances, al.EvalLatency.P95Ms, evalIntervalBoundMs,
			),
		},
		{
			Name:    "goroutines_bounded",
			Passed:  res.GoroutineDelta <= maxAllowedGoroutineDelta,
			Details: fmt.Sprintf("goroutines_before=%d after=%d delta=%d (max %d)", res.GoroutinesBefore, res.GoroutinesAfter, res.GoroutineDelta, maxAllowedGoroutineDelta),
		},
	}
}

// parsePromMetricSum sums all Prometheus exposition sample values matching metricName
// and optional labelSubstring (e.g. `reason="unknown_ip"`).
func parsePromMetricSum(exposition []byte, metricName, labelSubstring string) float64 {
	var total float64
	for _, rawLine := range strings.Split(string(exposition), "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || line[0] == '#' {
			continue
		}
		if !strings.HasPrefix(line, metricName) {
			continue
		}
		rest := line[len(metricName):]
		if len(rest) == 0 || (rest[0] != ' ' && rest[0] != '\t' && rest[0] != '{') {
			continue
		}
		if labelSubstring != "" && !strings.Contains(rest, labelSubstring) {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		val, err := strconv.ParseFloat(fields[len(fields)-1], 64)
		if err == nil {
			total += val
		}
	}
	return total
}

func syntheticDeviceIP(index int) string {
	// Deterministically map up to 65k+ devices inside 10.x.y.z (avoiding .0 and .255 host octets).
	b2 := (index / 250) / 250
	b3 := (index / 250) % 250
	b4 := (index % 250) + 1
	return fmt.Sprintf("10.%d.%d.%d", b2%250+1, b3, b4)
}

// --- In-memory test doubles for the alert evaluator benchmark ---

type benchAlertQueryService struct {
	byExpr map[string][]monitoringquery.InstantSeries
}

func newBenchAlertQueryService(deviceCount int, ts time.Time) *benchAlertQueryService {
	tsMs := ts.UnixMilli()

	upSeries := make([]monitoringquery.InstantSeries, 0, deviceCount)
	cpuSeries := make([]monitoringquery.InstantSeries, 0, deviceCount)
	linkDownSeries := make([]monitoringquery.InstantSeries, 0, deviceCount)
	utilSeries := make([]monitoringquery.InstantSeries, 0, deviceCount)

	for i := 0; i < deviceCount; i++ {
		devID := deviceID(i)
		hostname := fmt.Sprintf("scale-router-%04d", i+1)
		ip := syntheticDeviceIP(i)
		breach := (i % 50) == 0 // ~2% deterministic breach rate

		upVal := 1.0
		if breach {
			upVal = 0.0
		}
		upSeries = append(upSeries, monitoringquery.InstantSeries{
			Metric: map[string]string{
				"device_id": devID,
				"hostname":  hostname,
				"ip":        ip,
				"vendor":    "mikrotik",
			},
			Value: monitoringquery.NewSamplePoint(tsMs, upVal),
		})

		cpuVal := 35.0
		if breach {
			cpuVal = 92.0
		}
		cpuSeries = append(cpuSeries, monitoringquery.InstantSeries{
			Metric: map[string]string{
				"device_id": devID,
				"hostname":  hostname,
				"ip":        ip,
				"vendor":    "mikrotik",
			},
			Value: monitoringquery.NewSamplePoint(tsMs, cpuVal),
		})

		operVal := 1.0
		if breach {
			operVal = 2.0
		}
		linkDownSeries = append(linkDownSeries, monitoringquery.InstantSeries{
			Metric: map[string]string{
				"device_id": devID,
				"hostname":  hostname,
				"ip":        ip,
				"vendor":    "mikrotik",
				"if_name":   "ether1",
			},
			Value: monitoringquery.NewSamplePoint(tsMs, operVal),
		})

		utilVal := 0.25
		if breach {
			utilVal = 0.91
		}
		utilSeries = append(utilSeries, monitoringquery.InstantSeries{
			Metric: map[string]string{
				"device_id": devID,
				"hostname":  hostname,
				"ip":        ip,
				"vendor":    "mikrotik",
				"if_name":   "sfp-sfpplus1",
			},
			Value: monitoringquery.NewSamplePoint(tsMs, utilVal),
		})
	}

	return &benchAlertQueryService{
		byExpr: map[string][]monitoringquery.InstantSeries{
			"theia_device_up":                      upSeries,
			"theia_device_cpu_utilization_percent": cpuSeries,
			"theia_interface_oper_status":          linkDownSeries,
			"rate(theia_interface_rx_bytes_total[5m]) * 8 / (theia_interface_speed_bps > 0)": utilSeries,
		},
	}
}

func (q *benchAlertQueryService) InstantQuery(_ context.Context, req monitoringquery.InstantQueryRequest) (*monitoringquery.InstantQueryResult, error) {
	if series, ok := q.byExpr[req.Query]; ok {
		return &monitoringquery.InstantQueryResult{
			DatasourceID: "system-vm",
			ResultType:   "vector",
			Series:       series,
		}, nil
	}
	// Non-breaching single series for the 14 runtime rules.
	return &monitoringquery.InstantQueryResult{
		DatasourceID: "system-vm",
		ResultType:   "vector",
		Series: []monitoringquery.InstantSeries{{
			Metric: map[string]string{"job": "theia-backend", "instance": "localhost:8080"},
			Value:  monitoringquery.NewSamplePoint(req.Time.UnixMilli(), 0),
		}},
	}, nil
}

func (q *benchAlertQueryService) QueryRawLogs(_ context.Context, _ monitoringquery.RawLogsQueryRequest) (*monitoringquery.RawLogsQueryResult, error) {
	return &monitoringquery.RawLogsQueryResult{}, nil
}

type benchAlertDeviceLookup struct {
	byIP map[string]cache.DeviceIPMatch
	byID map[uuid.UUID]domain.Device
}

func newBenchAlertDeviceLookup(deviceCount int) *benchAlertDeviceLookup {
	byIP := make(map[string]cache.DeviceIPMatch, deviceCount)
	byID := make(map[uuid.UUID]domain.Device, deviceCount)
	for i := 0; i < deviceCount; i++ {
		id := uuid.MustParse(deviceID(i))
		hostname := fmt.Sprintf("scale-router-%04d", i+1)
		ip := syntheticDeviceIP(i)
		byIP[ip] = cache.DeviceIPMatch{
			DeviceID: id,
			Hostname: hostname,
			Vendor:   "mikrotik",
			IP:       ip,
		}
		byID[id] = domain.Device{
			ID:       id,
			Hostname: hostname,
			IP:       ip,
			Vendor:   "mikrotik",
		}
	}
	return &benchAlertDeviceLookup{byIP: byIP, byID: byID}
}

func (l *benchAlertDeviceLookup) LookupDeviceByIP(ip string) (cache.DeviceIPMatch, bool) {
	m, ok := l.byIP[ip]
	return m, ok
}

func (l *benchAlertDeviceLookup) GetDeviceByID(id uuid.UUID) (domain.Device, bool, error) {
	d, ok := l.byID[id]
	return d, ok, nil
}

type benchAlertRepo struct {
	mu        sync.Mutex
	rules     []domain.AlertRule
	silences  []domain.AlertSilence
	instances map[string]domain.AlertInstance
}

func newBenchAlertRepo(rules []domain.AlertRule, silences []domain.AlertSilence) *benchAlertRepo {
	return &benchAlertRepo{
		rules:     append([]domain.AlertRule(nil), rules...),
		silences:  append([]domain.AlertSilence(nil), silences...),
		instances: make(map[string]domain.AlertInstance),
	}
}

func (r *benchAlertRepo) countFiringAndSilenced() (firing, silenced int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, inst := range r.instances {
		if inst.State == domain.AlertInstanceStateFiring {
			firing++
			if inst.Silenced {
				silenced++
			}
		}
	}
	return firing, silenced
}

func benchInstKey(ruleID, fp string) string {
	return ruleID + "|" + fp
}

// --- MonitoringAlertRuleRepository ---

func (r *benchAlertRepo) ListAlertRules(_ context.Context, _ domain.AlertRuleListFilter) ([]domain.AlertRule, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]domain.AlertRule(nil), r.rules...), nil
}

func (r *benchAlertRepo) GetAlertRuleByID(_ context.Context, id string) (*domain.AlertRule, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.rules {
		if r.rules[i].ID == id {
			cp := r.rules[i]
			return &cp, nil
		}
	}
	return nil, errors.New("not found")
}

func (r *benchAlertRepo) GetAlertRuleByUID(_ context.Context, uid string) (*domain.AlertRule, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.rules {
		if r.rules[i].UID == uid {
			cp := r.rules[i]
			return &cp, nil
		}
	}
	return nil, errors.New("not found")
}

func (r *benchAlertRepo) CreateAlertRule(_ context.Context, rule *domain.AlertRule) (*domain.AlertRule, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.rules = append(r.rules, *rule)
	cp := *rule
	return &cp, nil
}

func (r *benchAlertRepo) UpdateAlertRule(_ context.Context, _ string, rule *domain.AlertRule) (*domain.AlertRule, error) {
	cp := *rule
	return &cp, nil
}

func (r *benchAlertRepo) SetAlertRuleEnabled(_ context.Context, _ string, _ bool, _ *string) (*domain.AlertRule, error) {
	return nil, errors.New("unsupported")
}

func (r *benchAlertRepo) UpdateAlertRuleEvalStatus(_ context.Context, _ string, _ time.Time, _ string) error {
	return nil
}

func (r *benchAlertRepo) DeleteAlertRule(_ context.Context, _ string) error { return nil }
func (r *benchAlertRepo) SyncBuiltinAlertRules(_ context.Context, _ []domain.AlertRule) error {
	return nil
}

// --- MonitoringAlertSilenceRepository ---

func (r *benchAlertRepo) ListAlertSilences(_ context.Context, _ domain.AlertSilenceListFilter) ([]domain.AlertSilence, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]domain.AlertSilence(nil), r.silences...), nil
}

func (r *benchAlertRepo) ListActiveAlertSilences(_ context.Context, at time.Time) ([]domain.AlertSilence, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]domain.AlertSilence, 0, len(r.silences))
	for _, s := range r.silences {
		if s.Active && !at.Before(s.StartsAt) && at.Before(s.EndsAt) {
			out = append(out, s)
		}
	}
	return out, nil
}

func (r *benchAlertRepo) GetAlertSilenceByID(_ context.Context, _ string) (*domain.AlertSilence, error) {
	return nil, errors.New("not found")
}

func (r *benchAlertRepo) CreateAlertSilence(_ context.Context, silence *domain.AlertSilence) (*domain.AlertSilence, error) {
	cp := *silence
	return &cp, nil
}

func (r *benchAlertRepo) ExpireAlertSilence(_ context.Context, _ string, _ time.Time) (*domain.AlertSilence, error) {
	return nil, errors.New("not found")
}

func (r *benchAlertRepo) DeleteAlertSilence(_ context.Context, _ string) error { return nil }

// --- MonitoringAlertInstanceRepository ---

func (r *benchAlertRepo) ListAlertInstances(_ context.Context, _ domain.AlertInstanceListFilter) ([]domain.AlertInstance, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]domain.AlertInstance, 0, len(r.instances))
	for _, inst := range r.instances {
		out = append(out, inst)
	}
	return out, nil
}

func (r *benchAlertRepo) ListAlertInstancesByRule(_ context.Context, ruleID string) ([]domain.AlertInstance, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []domain.AlertInstance
	for _, inst := range r.instances {
		if inst.RuleID == ruleID {
			out = append(out, inst)
		}
	}
	return out, nil
}

func (r *benchAlertRepo) UpsertAlertInstance(_ context.Context, instance *domain.AlertInstance) (*domain.AlertInstance, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	cp := *instance
	if cp.ID == "" {
		cp.ID = benchInstKey(cp.RuleID, cp.Fingerprint)
	}
	r.instances[benchInstKey(cp.RuleID, cp.Fingerprint)] = cp
	return &cp, nil
}

func (r *benchAlertRepo) DeleteAlertInstance(_ context.Context, ruleID, fingerprint string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.instances, benchInstKey(ruleID, fingerprint))
	return nil
}

func (r *benchAlertRepo) MarkAlertInstanceNotified(_ context.Context, ruleID, fingerprint string, notifiedAt time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	key := benchInstKey(ruleID, fingerprint)
	if inst, ok := r.instances[key]; ok {
		t := notifiedAt
		inst.LastNotifiedAt = &t
		r.instances[key] = inst
	}
	return nil
}

func (r *benchAlertRepo) DeleteStaleResolvedAlertInstances(_ context.Context, _ time.Time) (int64, error) {
	return 0, nil
}

// --- MonitoringAlertHistoryRepository ---

func (r *benchAlertRepo) AppendAlertHistory(_ context.Context, _ *domain.AlertHistoryEvent) error {
	return nil
}

func (r *benchAlertRepo) ListAlertHistory(_ context.Context, _ domain.AlertHistoryListFilter) (*domain.AlertHistoryPage, error) {
	return &domain.AlertHistoryPage{}, nil
}

func (r *benchAlertRepo) PruneAlertHistory(_ context.Context, _ time.Time) (int64, error) {
	return 0, nil
}

// --- MonitoringNotificationChannelRepository ---

func (r *benchAlertRepo) ListNotificationChannels(_ context.Context) ([]domain.NotificationChannel, error) {
	return nil, nil
}

func (r *benchAlertRepo) GetNotificationChannelByID(_ context.Context, _ string) (*domain.NotificationChannel, error) {
	return nil, errors.New("not found")
}

func (r *benchAlertRepo) GetNotificationChannelsByIDs(_ context.Context, _ []string) ([]domain.NotificationChannel, error) {
	return nil, nil
}

func (r *benchAlertRepo) CreateNotificationChannel(_ context.Context, _ domain.NotificationChannelWrite) (*domain.NotificationChannel, error) {
	return nil, errors.New("unsupported")
}

func (r *benchAlertRepo) UpdateNotificationChannel(_ context.Context, _ string, _ domain.NotificationChannelWrite) (*domain.NotificationChannel, error) {
	return nil, errors.New("unsupported")
}

func (r *benchAlertRepo) DeleteNotificationChannel(_ context.Context, _ string) error { return nil }

func (r *benchAlertRepo) DecryptNotificationChannelSecrets(_ context.Context, _ *domain.NotificationChannel) (domain.NotificationChannelSecrets, error) {
	return domain.NotificationChannelSecrets{}, nil
}
