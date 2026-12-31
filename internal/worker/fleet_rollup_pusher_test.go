package worker

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/lollinoo/theia/internal/domain"
	"github.com/lollinoo/theia/internal/metrics/remotewrite"
	"github.com/lollinoo/theia/internal/polling"
	"github.com/lollinoo/theia/internal/state"
)

type recordingRollupSink struct {
	mu      sync.Mutex
	batches [][]remotewrite.Sample
}

func (s *recordingRollupSink) Enqueue(samples []remotewrite.Sample) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := make([]remotewrite.Sample, len(samples))
	copy(cp, samples)
	s.batches = append(s.batches, cp)
}

func (s *recordingRollupSink) batchCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.batches)
}

func (s *recordingRollupSink) lastBatch() []remotewrite.Sample {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.batches) == 0 {
		return nil
	}
	return s.batches[len(s.batches)-1]
}

type stubRollupStateSource struct {
	mu     sync.RWMutex
	states map[uuid.UUID]state.DeviceState
}

func (s *stubRollupStateSource) Snapshot() map[uuid.UUID]state.DeviceState {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make(map[uuid.UUID]state.DeviceState, len(s.states))
	for k, v := range s.states {
		out[k] = v
	}
	return out
}

type stubRollupTopologySource struct {
	mu         sync.RWMutex
	devices    []domain.Device
	links      []domain.Link
	devicesErr error
	linksErr   error
}

func (s *stubRollupTopologySource) GetDevices() ([]domain.Device, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.devicesErr != nil {
		return nil, s.devicesErr
	}
	return append([]domain.Device(nil), s.devices...), nil
}

func (s *stubRollupTopologySource) GetLinks() ([]domain.Link, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.linksErr != nil {
		return nil, s.linksErr
	}
	return append([]domain.Link(nil), s.links...), nil
}

type stubRollupAreaSource struct {
	mu    sync.RWMutex
	areas []domain.Area
	err   error
}

func (s *stubRollupAreaSource) GetAll() ([]domain.Area, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.err != nil {
		return nil, s.err
	}
	return append([]domain.Area(nil), s.areas...), nil
}

func findRollupSample(samples []remotewrite.Sample, name string, wantLabels map[string]string) (float64, bool) {
	for _, sample := range samples {
		labels := make(map[string]string, len(sample.Labels))
		for _, l := range sample.Labels {
			labels[l.Name] = l.Value
		}
		if labels["__name__"] != name {
			continue
		}
		if len(labels)-1 != len(wantLabels) {
			continue
		}
		matched := true
		for k, v := range wantLabels {
			if labels[k] != v {
				matched = false
				break
			}
		}
		if matched {
			return sample.Value, true
		}
	}
	return 0, false
}

func TestFleetRollupPusher_ClassificationAndVirtualExclusion(t *testing.T) {
	sink := &recordingRollupSink{}

	idUp := uuid.New()
	idHardDown := uuid.New()
	idUnreachable := uuid.New()
	idSNMPDegraded := uuid.New()
	idSoftDown := uuid.New()
	idWarning := uuid.New()
	idCritical := uuid.New()
	idUpStale := uuid.New()
	idUnknown := uuid.New()
	idVirtualNoIP := uuid.New()
	idVirtualWithIP := uuid.New()

	topology := &stubRollupTopologySource{
		devices: []domain.Device{
			{ID: idUp, Hostname: "up-1", IP: "10.0.0.1", Vendor: "MikroTik", DeviceType: domain.DeviceTypeRouter},
			{ID: idHardDown, Hostname: "down-1", IP: "10.0.0.2", Vendor: "MikroTik", DeviceType: domain.DeviceTypeRouter},
			{ID: idUnreachable, Hostname: "down-2", IP: "10.0.0.3", Vendor: "Cisco", DeviceType: domain.DeviceTypeSwitch},
			{ID: idSNMPDegraded, Hostname: "deg-snmp", IP: "10.0.0.4", Vendor: "MikroTik", DeviceType: domain.DeviceTypeRouter},
			{ID: idSoftDown, Hostname: "deg-soft", IP: "10.0.0.5", Vendor: "MikroTik", DeviceType: domain.DeviceTypeRouter},
			{ID: idWarning, Hostname: "deg-warn", IP: "10.0.0.6", Vendor: "Cisco", DeviceType: domain.DeviceTypeSwitch},
			{ID: idCritical, Hostname: "deg-crit", IP: "10.0.0.7", Vendor: "Cisco", DeviceType: domain.DeviceTypeSwitch},
			{ID: idUpStale, Hostname: "deg-stale", IP: "10.0.0.8", Vendor: "", DeviceType: domain.DeviceTypeRouter},
			{ID: idUnknown, Hostname: "unk-1", IP: "10.0.0.9", Vendor: "", DeviceType: domain.DeviceTypeRouter},
			// Virtual without IP: must be excluded from all monitored device metrics.
			{ID: idVirtualNoIP, Hostname: "virt-no-ip", IP: "", Vendor: "MikroTik", DeviceType: domain.DeviceTypeVirtual},
			// Virtual with IP: monitored for reachability.
			{ID: idVirtualWithIP, Hostname: "virt-ip", IP: "10.0.0.10", Vendor: "Virtual", DeviceType: domain.DeviceTypeVirtual},
		},
	}

	stateSrc := &stubRollupStateSource{
		states: map[uuid.UUID]state.DeviceState{
			idUp:            {Reachability: state.ReachabilityUp, Health: state.HealthStatusHealthy, PrimaryHealth: polling.PrimaryHealthUpFresh},
			idHardDown:      {Reachability: state.ReachabilityHardDown, Health: state.HealthStatusHealthy},
			idUnreachable:   {Reachability: state.ReachabilitySoftDown, PrimaryHealth: polling.PrimaryHealthUnreachable},
			idSNMPDegraded:  {Reachability: state.ReachabilityUp, PrimaryHealth: polling.PrimaryHealthSNMPDegraded},
			idSoftDown:      {Reachability: state.ReachabilitySoftDown, PrimaryHealth: polling.PrimaryHealthProbing},
			idWarning:       {Reachability: state.ReachabilityUp, Health: state.HealthStatusWarning},
			idCritical:      {Reachability: state.ReachabilityUp, Health: state.HealthStatusCritical},
			idUpStale:       {Reachability: state.ReachabilityUp, Stale: true, Health: state.HealthStatusHealthy},
			idUnknown:       {Reachability: state.ReachabilityUnknown, PrimaryHealth: polling.PrimaryHealthProbing},
			idVirtualNoIP:   {Reachability: state.ReachabilityUp, Health: state.HealthStatusHealthy, Metrics: domain.DeviceMetrics{CPUPercent: floatPtr(99)}},
			idVirtualWithIP: {Reachability: state.ReachabilityUp, Health: state.HealthStatusHealthy},
		},
	}

	pusher := NewFleetRollupPusher(FleetRollupConfig{
		Sink:       sink,
		StateStore: stateSrc,
		Topology:   topology,
		Now:        func() time.Time { return time.Unix(1700000000, 0).UTC() },
	})

	pusher.PushOnce(context.Background())

	samples := sink.lastBatch()
	if len(samples) == 0 {
		t.Fatal("expected samples to be enqueued")
	}

	// Monitored total = 10 (virtual-no-IP excluded):
	// up = 2 (idUp, idVirtualWithIP)
	// down = 2 (idHardDown, idUnreachable)
	// degraded = 5 (idSNMPDegraded, idSoftDown, idWarning, idCritical, idUpStale)
	// unknown = 1 (idUnknown)
	// reachable_up = 6 (idUp, idSNMPDegraded, idWarning, idCritical, idUpStale, idVirtualWithIP) => 60%
	assertSampleEq(t, samples, remotewrite.MetricFleetDevicesTotal, map[string]string{"status": "up"}, 2)
	assertSampleEq(t, samples, remotewrite.MetricFleetDevicesTotal, map[string]string{"status": "down"}, 2)
	assertSampleEq(t, samples, remotewrite.MetricFleetDevicesTotal, map[string]string{"status": "degraded"}, 5)
	assertSampleEq(t, samples, remotewrite.MetricFleetDevicesTotal, map[string]string{"status": "unknown"}, 1)
	assertSampleEq(t, samples, remotewrite.MetricFleetAvailabilityPercent, nil, 60.0)

	// Per-vendor counts (virtual-no-IP excluded from mikrotik).
	assertSampleEq(t, samples, remotewrite.MetricFleetDevicesByVendor, map[string]string{"vendor": "mikrotik", "status": "up"}, 1)
	assertSampleEq(t, samples, remotewrite.MetricFleetDevicesByVendor, map[string]string{"vendor": "mikrotik", "status": "down"}, 1)
	assertSampleEq(t, samples, remotewrite.MetricFleetDevicesByVendor, map[string]string{"vendor": "mikrotik", "status": "degraded"}, 2)
	assertSampleEq(t, samples, remotewrite.MetricFleetDevicesByVendor, map[string]string{"vendor": "cisco", "status": "down"}, 1)
	assertSampleEq(t, samples, remotewrite.MetricFleetDevicesByVendor, map[string]string{"vendor": "cisco", "status": "degraded"}, 2)
	assertSampleEq(t, samples, remotewrite.MetricFleetDevicesByVendor, map[string]string{"vendor": "default", "status": "degraded"}, 1)
	assertSampleEq(t, samples, remotewrite.MetricFleetDevicesByVendor, map[string]string{"vendor": "default", "status": "unknown"}, 1)

	// Virtual-no-IP's CPU=99 must NOT be emitted; no monitored devices had CPU metrics so CPU series are omitted.
	if _, found := findRollupSample(samples, remotewrite.MetricFleetCPUPercentAvg, nil); found {
		t.Fatal("expected fleet CPU avg to be omitted when no monitored eligible device reports CPU")
	}
}

func TestFleetRollupPusher_ResourceExclusionAndP95Math(t *testing.T) {
	sink := &recordingRollupSink{}
	areaID := uuid.New()

	devices := make([]domain.Device, 0, 24)
	states := make(map[uuid.UUID]state.DeviceState, 24)

	// 20 eligible Up && !Stale devices with CPU = 5, 10, 15, ..., 100
	// RAM = 10, 20, ..., 200 (let's use 20..58 step 2), Temp = 30..49
	var cpuSum, memSum float64
	for i := 1; i <= 20; i++ {
		id := uuid.New()
		cpu := float64(i * 5) // 5..100; sorted[18] = 95 (nearest-rank P95 of 20 = ceil(19) = 19th = 95)
		mem := float64(20 + i*2)
		temp := float64(30 + i)
		cpuSum += cpu
		memSum += mem
		devices = append(devices, domain.Device{
			ID:         id,
			Hostname:   fmt.Sprintf("r-%02d", i),
			IP:         fmt.Sprintf("10.1.0.%d", i),
			Vendor:     "mikrotik",
			DeviceType: domain.DeviceTypeRouter,
			AreaIDs:    []uuid.UUID{areaID},
		})
		states[id] = state.DeviceState{
			Reachability: state.ReachabilityUp,
			Stale:        false,
			Metrics: domain.DeviceMetrics{
				CPUPercent:  floatPtr(cpu),
				MemPercent:  floatPtr(mem),
				TempCelsius: floatPtr(temp),
			},
		}
	}

	// Add frozen/down, stale, and non-finite devices that MUST be excluded from resource rollups.
	idDownFrozen := uuid.New()
	idStale := uuid.New()
	idNaN := uuid.New()
	devices = append(devices,
		domain.Device{ID: idDownFrozen, Hostname: "down-frozen", IP: "10.1.1.1", DeviceType: domain.DeviceTypeRouter, AreaIDs: []uuid.UUID{areaID}},
		domain.Device{ID: idStale, Hostname: "up-stale", IP: "10.1.1.2", DeviceType: domain.DeviceTypeRouter, AreaIDs: []uuid.UUID{areaID}},
		domain.Device{ID: idNaN, Hostname: "up-nan", IP: "10.1.1.3", DeviceType: domain.DeviceTypeRouter, AreaIDs: []uuid.UUID{areaID}},
	)
	states[idDownFrozen] = state.DeviceState{
		Reachability: state.ReachabilityHardDown,
		Stale:        false,
		Metrics: domain.DeviceMetrics{
			CPUPercent:  floatPtr(999),
			MemPercent:  floatPtr(999),
			TempCelsius: floatPtr(999),
		},
	}
	states[idStale] = state.DeviceState{
		Reachability: state.ReachabilityUp,
		Stale:        true,
		Metrics: domain.DeviceMetrics{
			CPUPercent:  floatPtr(888),
			MemPercent:  floatPtr(888),
			TempCelsius: floatPtr(888),
		},
	}
	states[idNaN] = state.DeviceState{
		Reachability: state.ReachabilityUp,
		Stale:        false,
		Metrics: domain.DeviceMetrics{
			CPUPercent:  floatPtr(math.NaN()),
			MemPercent:  floatPtr(math.Inf(1)),
			TempCelsius: floatPtr(math.Inf(-1)),
		},
	}

	pusher := NewFleetRollupPusher(FleetRollupConfig{
		Sink:       sink,
		StateStore: &stubRollupStateSource{states: states},
		Topology:   &stubRollupTopologySource{devices: devices},
		AreaRepo:   &stubRollupAreaSource{areas: []domain.Area{{ID: areaID, Name: "Core"}}},
	})
	pusher.PushOnce(context.Background())

	samples := sink.lastBatch()
	wantCPUAvg := cpuSum / 20.0 // 52.5
	wantMemAvg := memSum / 20.0 // 41.0

	assertSampleNear(t, samples, remotewrite.MetricFleetCPUPercentAvg, nil, wantCPUAvg)
	assertSampleNear(t, samples, remotewrite.MetricFleetCPUPercentMax, nil, 100.0)
	assertSampleNear(t, samples, remotewrite.MetricFleetCPUPercentP95, nil, 95.0)
	assertSampleNear(t, samples, remotewrite.MetricFleetMemoryPercentAvg, nil, wantMemAvg)
	assertSampleNear(t, samples, remotewrite.MetricFleetMemoryPercentMax, nil, 60.0)
	assertSampleNear(t, samples, remotewrite.MetricFleetTemperatureCelsiusMax, nil, 50.0)

	areaLabels := map[string]string{"area_id": areaID.String()}
	assertSampleNear(t, samples, remotewrite.MetricAreaCPUPercentAvg, areaLabels, wantCPUAvg)
	assertSampleNear(t, samples, remotewrite.MetricAreaCPUPercentMax, areaLabels, 100.0)
	assertSampleNear(t, samples, remotewrite.MetricAreaMemoryPercentAvg, areaLabels, wantMemAvg)
	assertSampleNear(t, samples, remotewrite.MetricAreaMemoryPercentMax, areaLabels, 60.0)
	assertSampleNear(t, samples, remotewrite.MetricAreaTemperatureCelsiusMax, areaLabels, 50.0)
}

func TestFleetRollupPusher_BidirectionalLinkDeduplicationAndAreaCrediting(t *testing.T) {
	sink := &recordingRollupSink{}
	areaA := uuid.New()
	areaB := uuid.New()

	devA1 := uuid.New()
	devA2 := uuid.New()
	devB1 := uuid.New()
	devDown := uuid.New()
	devVirtNoIP1 := uuid.New()
	devVirtNoIP2 := uuid.New()

	linkIntraA := uuid.New()
	linkInterAB := uuid.New()
	linkStaleDown := uuid.New()
	linkVirtVirt := uuid.New()

	topology := &stubRollupTopologySource{
		devices: []domain.Device{
			{ID: devA1, Hostname: "a1", IP: "10.2.0.1", DeviceType: domain.DeviceTypeRouter, AreaIDs: []uuid.UUID{areaA}},
			{ID: devA2, Hostname: "a2", IP: "10.2.0.2", DeviceType: domain.DeviceTypeRouter, AreaIDs: []uuid.UUID{areaA}},
			{ID: devB1, Hostname: "b1", IP: "10.2.0.3", DeviceType: domain.DeviceTypeRouter, AreaIDs: []uuid.UUID{areaB}},
			{ID: devDown, Hostname: "d1", IP: "10.2.0.4", DeviceType: domain.DeviceTypeRouter, AreaIDs: []uuid.UUID{areaB}},
			{ID: devVirtNoIP1, Hostname: "v1", IP: "", DeviceType: domain.DeviceTypeVirtual, AreaIDs: []uuid.UUID{areaA}},
			{ID: devVirtNoIP2, Hostname: "v2", IP: "", DeviceType: domain.DeviceTypeVirtual, AreaIDs: []uuid.UUID{areaB}},
		},
		links: []domain.Link{
			// Intra-area link: both devA1 and devA2 report bps — must NOT double count!
			{ID: linkIntraA, SourceDeviceID: devA1, SourceIfName: "ether1", TargetDeviceID: devA2, TargetIfName: "ether1"},
			// Inter-area link: only target reports bps — selectNormalizedLinkMetric falls back to target; credited once to areaA and once to areaB.
			{ID: linkInterAB, SourceDeviceID: devA2, SourceIfName: "ether2", TargetDeviceID: devB1, TargetIfName: "ether1"},
			// Link where both monitored endpoints are down/stale: status=down, traffic ignored.
			{ID: linkStaleDown, SourceDeviceID: devDown, SourceIfName: "ether1", TargetDeviceID: devDown, TargetIfName: "ether2"},
			// Virtual-to-virtual no-IP link: skipped completely.
			{ID: linkVirtVirt, SourceDeviceID: devVirtNoIP1, SourceIfName: "eth0", TargetDeviceID: devVirtNoIP2, TargetIfName: "eth0"},
		},
	}

	stateSrc := &stubRollupStateSource{
		states: map[uuid.UUID]state.DeviceState{
			devA1: {
				Reachability: state.ReachabilityUp,
				LinkMetrics: []domain.LinkMetrics{
					{IfName: "ether1", RxBps: floatPtr(1000), TxBps: floatPtr(2000)},
				},
			},
			devA2: {
				Reachability: state.ReachabilityUp,
				LinkMetrics: []domain.LinkMetrics{
					// Opposite end of linkIntraA — must NOT be added again.
					{IfName: "ether1", RxBps: floatPtr(2000), TxBps: floatPtr(1000)},
				},
			},
			devB1: {
				Reachability: state.ReachabilityUp,
				LinkMetrics: []domain.LinkMetrics{
					{IfName: "ether1", RxBps: floatPtr(500), TxBps: floatPtr(700)},
				},
			},
			devDown: {
				Reachability: state.ReachabilityHardDown,
				LinkMetrics: []domain.LinkMetrics{
					{IfName: "ether1", RxBps: floatPtr(99999), TxBps: floatPtr(99999)},
				},
			},
		},
	}

	pusher := NewFleetRollupPusher(FleetRollupConfig{
		Sink:       sink,
		StateStore: stateSrc,
		Topology:   topology,
		AreaRepo: &stubRollupAreaSource{
			areas: []domain.Area{
				{ID: areaA, Name: "Area A"},
				{ID: areaB, Name: "Area B"},
			},
		},
	})
	pusher.PushOnce(context.Background())

	samples := sink.lastBatch()

	// Fleet totals: linkIntraA (1000/2000) + linkInterAB (500/700) = 1500 RX / 2700 TX; links: 2 up, 1 down, 0 unknown.
	assertSampleEq(t, samples, remotewrite.MetricFleetTrafficRxBps, nil, 1500)
	assertSampleEq(t, samples, remotewrite.MetricFleetTrafficTxBps, nil, 2700)
	assertSampleEq(t, samples, remotewrite.MetricFleetLinksTotal, map[string]string{"status": "up"}, 2)
	assertSampleEq(t, samples, remotewrite.MetricFleetLinksTotal, map[string]string{"status": "down"}, 1)
	assertSampleEq(t, samples, remotewrite.MetricFleetLinksTotal, map[string]string{"status": "unknown"}, 0)

	// Area A gets linkIntraA ONCE + linkInterAB ONCE => 2 up links, 1500 RX / 2700 TX.
	assertSampleEq(t, samples, remotewrite.MetricAreaLinksTotal, map[string]string{"area_id": areaA.String(), "status": "up"}, 2)
	assertSampleEq(t, samples, remotewrite.MetricAreaTrafficRxBps, map[string]string{"area_id": areaA.String()}, 1500)
	assertSampleEq(t, samples, remotewrite.MetricAreaTrafficTxBps, map[string]string{"area_id": areaA.String()}, 2700)

	// Area B gets linkInterAB (up, 500/700) + linkStaleDown (down, 0/0).
	assertSampleEq(t, samples, remotewrite.MetricAreaLinksTotal, map[string]string{"area_id": areaB.String(), "status": "up"}, 1)
	assertSampleEq(t, samples, remotewrite.MetricAreaLinksTotal, map[string]string{"area_id": areaB.String(), "status": "down"}, 1)
	assertSampleEq(t, samples, remotewrite.MetricAreaTrafficRxBps, map[string]string{"area_id": areaB.String()}, 500)
	assertSampleEq(t, samples, remotewrite.MetricAreaTrafficTxBps, map[string]string{"area_id": areaB.String()}, 700)
}

func TestFleetRollupPusher_FrozenLinkMetricsExcludedFromDownOrStaleEndpoint(t *testing.T) {
	sink := &recordingRollupSink{}
	areaID := uuid.New()

	devDown := uuid.New()
	devStale := uuid.New()
	devUpFreshWithMetrics := uuid.New()
	devUpFreshNoMetrics := uuid.New()

	linkDownToFresh := uuid.New()
	linkStaleToFresh := uuid.New()
	linkFreshNoMetricsToStale := uuid.New()

	topology := &stubRollupTopologySource{
		devices: []domain.Device{
			{ID: devDown, Hostname: "down-src", IP: "10.6.0.1", DeviceType: domain.DeviceTypeRouter, AreaIDs: []uuid.UUID{areaID}},
			{ID: devStale, Hostname: "stale-src", IP: "10.6.0.2", DeviceType: domain.DeviceTypeRouter, AreaIDs: []uuid.UUID{areaID}},
			{ID: devUpFreshWithMetrics, Hostname: "fresh-dst", IP: "10.6.0.3", DeviceType: domain.DeviceTypeRouter, AreaIDs: []uuid.UUID{areaID}},
			{ID: devUpFreshNoMetrics, Hostname: "fresh-empty", IP: "10.6.0.4", DeviceType: domain.DeviceTypeRouter, AreaIDs: []uuid.UUID{areaID}},
		},
		links: []domain.Link{
			// Source is HardDown with frozen 500k/600k; Target is Up+fresh with 100/200 -> must use Target (100/200).
			{ID: linkDownToFresh, SourceDeviceID: devDown, SourceIfName: "ether1", TargetDeviceID: devUpFreshWithMetrics, TargetIfName: "ether1"},
			// Source is Up+Stale with frozen 700k/800k; Target is Up+fresh with 300/400 -> must use Target (300/400).
			{ID: linkStaleToFresh, SourceDeviceID: devStale, SourceIfName: "ether1", TargetDeviceID: devUpFreshWithMetrics, TargetIfName: "ether2"},
			// Source is Up+fresh with NO metrics; Target is Up+Stale with frozen 900k/950k -> must contribute 0/0.
			{ID: linkFreshNoMetricsToStale, SourceDeviceID: devUpFreshNoMetrics, SourceIfName: "ether1", TargetDeviceID: devStale, TargetIfName: "ether2"},
		},
	}

	stateSrc := &stubRollupStateSource{
		states: map[uuid.UUID]state.DeviceState{
			devDown: {
				Reachability: state.ReachabilityHardDown,
				LinkMetrics: []domain.LinkMetrics{
					{IfName: "ether1", RxBps: floatPtr(500000), TxBps: floatPtr(600000)},
				},
			},
			devStale: {
				Reachability: state.ReachabilityUp,
				Stale:        true,
				LinkMetrics: []domain.LinkMetrics{
					{IfName: "ether1", RxBps: floatPtr(700000), TxBps: floatPtr(800000)},
					{IfName: "ether2", RxBps: floatPtr(900000), TxBps: floatPtr(950000)},
				},
			},
			devUpFreshWithMetrics: {
				Reachability: state.ReachabilityUp,
				Stale:        false,
				LinkMetrics: []domain.LinkMetrics{
					{IfName: "ether1", RxBps: floatPtr(100), TxBps: floatPtr(200)},
					{IfName: "ether2", RxBps: floatPtr(300), TxBps: floatPtr(400)},
				},
			},
			devUpFreshNoMetrics: {
				Reachability: state.ReachabilityUp,
				Stale:        false,
			},
		},
	}

	pusher := NewFleetRollupPusher(FleetRollupConfig{
		Sink:       sink,
		StateStore: stateSrc,
		Topology:   topology,
		AreaRepo:   &stubRollupAreaSource{areas: []domain.Area{{ID: areaID, Name: "Core"}}},
	})
	pusher.PushOnce(context.Background())

	samples := sink.lastBatch()
	// Expected total traffic: (100+300+0) = 400 RX, (200+400+0) = 600 TX.
	assertSampleEq(t, samples, remotewrite.MetricFleetTrafficRxBps, nil, 400)
	assertSampleEq(t, samples, remotewrite.MetricFleetTrafficTxBps, nil, 600)
	assertSampleEq(t, samples, remotewrite.MetricAreaTrafficRxBps, map[string]string{"area_id": areaID.String()}, 400)
	assertSampleEq(t, samples, remotewrite.MetricAreaTrafficTxBps, map[string]string{"area_id": areaID.String()}, 600)
}

func TestFleetRollupPusher_DeletedAreaFilteringAndTransientAreaRepoFallback(t *testing.T) {
	sink := &recordingRollupSink{}
	validArea := uuid.New()
	deletedArea := uuid.New()
	devID := uuid.New()

	topology := &stubRollupTopologySource{
		devices: []domain.Device{
			{
				ID:         devID,
				Hostname:   "r1",
				IP:         "10.3.0.1",
				DeviceType: domain.DeviceTypeRouter,
				// Duplicate validArea + stale deletedArea cached on device.
				AreaIDs: []uuid.UUID{validArea, validArea, deletedArea},
			},
		},
	}
	stateSrc := &stubRollupStateSource{
		states: map[uuid.UUID]state.DeviceState{
			devID: {Reachability: state.ReachabilityUp},
		},
	}
	areaSrc := &stubRollupAreaSource{
		areas: []domain.Area{{ID: validArea, Name: "Mutable Display Name"}},
	}

	pusher := NewFleetRollupPusher(FleetRollupConfig{
		Sink:       sink,
		StateStore: stateSrc,
		Topology:   topology,
		AreaRepo:   areaSrc,
	})

	// Tick 1: validArea succeeds, deletedArea is filtered out, duplicate AreaID is counted once.
	pusher.PushOnce(context.Background())
	samples := sink.lastBatch()
	assertSampleEq(t, samples, remotewrite.MetricAreaDevicesTotal, map[string]string{"area_id": validArea.String(), "status": "up"}, 1)
	if _, found := findRollupSample(samples, remotewrite.MetricAreaDevicesTotal, map[string]string{"area_id": deletedArea.String(), "status": "up"}); found {
		t.Fatal("expected deleted area ID to be excluded from area rollups")
	}
	// Verify no sample ever carries an area_name label.
	for _, s := range samples {
		for _, l := range s.Labels {
			if l.Name == "area_name" {
				t.Fatalf("unexpected area_name label on metric %v", s.Labels)
			}
		}
	}

	// Tick 2: transient DB error from AreaRepo — must retain last-known valid area ID set.
	areaSrc.mu.Lock()
	areaSrc.err = errors.New("connection reset by peer")
	areaSrc.mu.Unlock()

	pusher.PushOnce(context.Background())
	samples = sink.lastBatch()
	assertSampleEq(t, samples, remotewrite.MetricAreaDevicesTotal, map[string]string{"area_id": validArea.String(), "status": "up"}, 1)
	if _, found := findRollupSample(samples, remotewrite.MetricAreaDevicesTotal, map[string]string{"area_id": deletedArea.String(), "status": "up"}); found {
		t.Fatal("expected deleted area ID to remain excluded during transient AreaRepo error")
	}
}

func TestFleetRollupPusher_MaxRollupAreasCapDeterministic(t *testing.T) {
	sink := &recordingRollupSink{}
	totalAreas := MaxRollupAreas + 12

	areas := make([]domain.Area, 0, totalAreas)
	areaIDStrings := make([]string, 0, totalAreas)
	areaIDs := make([]uuid.UUID, 0, totalAreas)
	for i := 0; i < totalAreas; i++ {
		id := uuid.New()
		areas = append(areas, domain.Area{ID: id, Name: fmt.Sprintf("area-%03d", i)})
		areaIDStrings = append(areaIDStrings, id.String())
		areaIDs = append(areaIDs, id)
	}
	sort.Strings(areaIDStrings)

	devID := uuid.New()
	topology := &stubRollupTopologySource{
		devices: []domain.Device{
			{ID: devID, Hostname: "core", IP: "10.4.0.1", DeviceType: domain.DeviceTypeRouter, AreaIDs: areaIDs},
		},
	}
	stateSrc := &stubRollupStateSource{
		states: map[uuid.UUID]state.DeviceState{
			devID: {Reachability: state.ReachabilityUp},
		},
	}

	pusher := NewFleetRollupPusher(FleetRollupConfig{
		Sink:       sink,
		StateStore: stateSrc,
		Topology:   topology,
		AreaRepo:   &stubRollupAreaSource{areas: areas},
	})
	pusher.PushOnce(context.Background())

	samples := sink.lastBatch()
	emittedAreas := make(map[string]struct{})
	for _, s := range samples {
		var name, areaID string
		for _, l := range s.Labels {
			if l.Name == "__name__" {
				name = l.Value
			} else if l.Name == "area_id" {
				areaID = l.Value
			}
		}
		if name == remotewrite.MetricAreaDevicesTotal && areaID != "" {
			emittedAreas[areaID] = struct{}{}
		}
	}

	if len(emittedAreas) != MaxRollupAreas {
		t.Fatalf("expected exactly %d rolled-up areas, got %d", MaxRollupAreas, len(emittedAreas))
	}
	for _, expected := range areaIDStrings[:MaxRollupAreas] {
		if _, ok := emittedAreas[expected]; !ok {
			t.Fatalf("expected lexicographically sorted area %s to be included", expected)
		}
	}
	for _, excluded := range areaIDStrings[MaxRollupAreas:] {
		if _, ok := emittedAreas[excluded]; ok {
			t.Fatalf("expected area %s beyond cap to be excluded", excluded)
		}
	}
}

func TestFleetRollupPusher_StartStopLifecycleUnderRace(t *testing.T) {
	sink := &recordingRollupSink{}
	devID := uuid.New()
	topology := &stubRollupTopologySource{
		devices: []domain.Device{
			{ID: devID, Hostname: "r1", IP: "10.5.0.1", DeviceType: domain.DeviceTypeRouter},
		},
	}
	stateSrc := &stubRollupStateSource{
		states: map[uuid.UUID]state.DeviceState{
			devID: {Reachability: state.ReachabilityUp},
		},
	}

	pusher := NewFleetRollupPusher(FleetRollupConfig{
		Sink:       sink,
		StateStore: stateSrc,
		Topology:   topology,
		Interval:   15 * time.Millisecond,
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Idempotent Start calls.
	pusher.Start(ctx)
	pusher.Start(ctx)

	deadline := time.Now().Add(2 * time.Second)
	for sink.batchCount() < 2 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if sink.batchCount() < 2 {
		t.Fatalf("expected at least 2 rollup pushes (initial + tick), got %d", sink.batchCount())
	}

	// Concurrent Stop calls must be safe and clean.
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			pusher.Stop()
		}()
	}
	wg.Wait()

	countAfterStop := sink.batchCount()
	time.Sleep(40 * time.Millisecond)
	if sink.batchCount() != countAfterStop {
		t.Fatalf("expected no pushes after Stop, got %d -> %d", countAfterStop, sink.batchCount())
	}
}

func assertSampleEq(t *testing.T, samples []remotewrite.Sample, name string, labels map[string]string, want float64) {
	t.Helper()
	got, ok := findRollupSample(samples, name, labels)
	if !ok {
		t.Fatalf("missing sample %s labels=%v", name, labels)
	}
	if got != want {
		t.Fatalf("sample %s labels=%v = %v, want %v", name, labels, got, want)
	}
}

func assertSampleNear(t *testing.T, samples []remotewrite.Sample, name string, labels map[string]string, want float64) {
	t.Helper()
	got, ok := findRollupSample(samples, name, labels)
	if !ok {
		t.Fatalf("missing sample %s labels=%v", name, labels)
	}
	if math.Abs(got-want) > 1e-9 {
		t.Fatalf("sample %s labels=%v = %v, want %v", name, labels, got, want)
	}
}
