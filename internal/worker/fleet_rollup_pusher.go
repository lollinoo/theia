package worker

import (
	"context"
	"log"
	"math"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/lollinoo/theia/internal/domain"
	"github.com/lollinoo/theia/internal/metrics/remotewrite"
	"github.com/lollinoo/theia/internal/polling"
	"github.com/lollinoo/theia/internal/state"
)

const (
	// DefaultFleetRollupInterval is the default cadence for fleet/area rollup pushes.
	DefaultFleetRollupInterval = 30 * time.Second
	// MaxRollupAreas bounds per-area rollup series cardinality.
	MaxRollupAreas = 500
)

// FleetRollupStateSource provides a deep-copied snapshot of live device runtime states.
type FleetRollupStateSource interface {
	Snapshot() map[uuid.UUID]state.DeviceState
}

// FleetRollupTopologySource provides cached devices and topology links.
type FleetRollupTopologySource interface {
	GetDevices() ([]domain.Device, error)
	GetLinks() ([]domain.Link, error)
}

// FleetRollupAreaSource provides the authoritative set of existing areas.
type FleetRollupAreaSource interface {
	GetAll() ([]domain.Area, error)
}

// FleetRollupConfig configures periodic fleet and area rollup remote_write pushing.
type FleetRollupConfig struct {
	Sink       remotewrite.Sink
	StateStore FleetRollupStateSource
	Topology   FleetRollupTopologySource
	AreaRepo   FleetRollupAreaSource
	Interval   time.Duration
	MaxAreas   int
	Now        func() time.Time
}

// FleetRollupPusher periodically computes fleet-wide and per-area operational rollups
// from live in-memory state and topology cache and enqueues them non-blockingly into
// a remotewrite.Sink.
type FleetRollupPusher struct {
	sink       remotewrite.Sink
	stateStore FleetRollupStateSource
	topology   FleetRollupTopologySource
	areaRepo   FleetRollupAreaSource
	interval   time.Duration
	maxAreas   int
	now        func() time.Time

	areaMu           sync.Mutex
	lastValidAreaIDs map[uuid.UUID]struct{}
	hasValidAreaIDs  bool

	mu      sync.Mutex
	started bool
	cancel  context.CancelFunc
	done    chan struct{}
}

// NewFleetRollupPusher constructs a FleetRollupPusher with defaults applied.
func NewFleetRollupPusher(cfg FleetRollupConfig) *FleetRollupPusher {
	interval := cfg.Interval
	if interval <= 0 {
		interval = DefaultFleetRollupInterval
	}
	maxAreas := cfg.MaxAreas
	if maxAreas <= 0 {
		maxAreas = MaxRollupAreas
	}
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}

	return &FleetRollupPusher{
		sink:       cfg.Sink,
		stateStore: cfg.StateStore,
		topology:   cfg.Topology,
		areaRepo:   cfg.AreaRepo,
		interval:   interval,
		maxAreas:   maxAreas,
		now:        nowFn,
	}
}

// Start launches the background rollup loop (running an initial PushOnce immediately,
// then repeating on the configured interval).
func (p *FleetRollupPusher) Start(ctx context.Context) {
	if p == nil || p.sink == nil || p.stateStore == nil || p.topology == nil {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}

	p.mu.Lock()
	if p.started {
		p.mu.Unlock()
		return
	}
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	p.started = true
	p.cancel = cancel
	p.done = done
	p.mu.Unlock()

	go func() {
		defer close(done)
		p.PushOnce(runCtx)

		ticker := time.NewTicker(p.interval)
		defer ticker.Stop()
		for {
			select {
			case <-runCtx.Done():
				return
			case <-ticker.C:
				p.PushOnce(runCtx)
			}
		}
	}()
}

// Stop implements the no-arg runtimeChild.stopper contract, cancelling the loop
// and waiting for it to exit cleanly.
func (p *FleetRollupPusher) Stop() {
	if p == nil {
		return
	}
	p.mu.Lock()
	cancel := p.cancel
	done := p.done
	p.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if done != nil {
		<-done
	}
}

// PushOnce computes one point-in-time fleet and per-area rollup snapshot and
// enqueues all resulting samples into the configured Sink.
func (p *FleetRollupPusher) PushOnce(ctx context.Context) {
	if p == nil || p.sink == nil || p.stateStore == nil || p.topology == nil {
		return
	}
	if ctx != nil && ctx.Err() != nil {
		return
	}

	devices, err := p.topology.GetDevices()
	if err != nil {
		log.Printf("Warning: fleet rollup pusher failed to load devices: %v", err)
		return
	}
	links, err := p.topology.GetLinks()
	if err != nil {
		log.Printf("Warning: fleet rollup pusher failed to load links: %v", err)
		return
	}

	states := p.stateStore.Snapshot()
	validAreaIDs := p.resolveValidAreaIDs()
	ts := p.now()

	fleetSnap, areaSnaps := p.computeRollups(devices, links, states, validAreaIDs)
	samples := make([]remotewrite.Sample, 0, 32+len(areaSnaps)*15)
	samples = append(samples, remotewrite.BuildFleetRollupSamples(fleetSnap, ts)...)
	for _, areaSnap := range areaSnaps {
		samples = append(samples, remotewrite.BuildAreaRollupSamples(areaSnap, ts)...)
	}

	p.sink.Enqueue(samples)
}

func (p *FleetRollupPusher) resolveValidAreaIDs() map[uuid.UUID]struct{} {
	if p.areaRepo == nil {
		return nil
	}

	areas, err := p.areaRepo.GetAll()
	if err != nil {
		log.Printf("Warning: fleet rollup pusher failed to load areas (using last-known valid set): %v", err)
		p.areaMu.Lock()
		defer p.areaMu.Unlock()
		if p.hasValidAreaIDs {
			return p.lastValidAreaIDs
		}
		return nil
	}

	valid := make(map[uuid.UUID]struct{}, len(areas))
	for _, area := range areas {
		if area.ID != uuid.Nil {
			valid[area.ID] = struct{}{}
		}
	}

	p.areaMu.Lock()
	p.lastValidAreaIDs = valid
	p.hasValidAreaIDs = true
	p.areaMu.Unlock()

	return valid
}

type rollupDeviceStatus uint8

const (
	rollupDeviceUnknown rollupDeviceStatus = iota
	rollupDeviceUp
	rollupDeviceDown
	rollupDeviceDegraded
)

type rollupLinkStatus uint8

const (
	rollupLinkUnknown rollupLinkStatus = iota
	rollupLinkUp
	rollupLinkDown
)

type resourceAccumulator struct {
	cpuSum    float64
	cpuMax    float64
	cpuCount  int
	memSum    float64
	memMax    float64
	memCount  int
	tempMax   float64
	tempCount int
}

func (a *resourceAccumulator) add(metrics domain.DeviceMetrics) {
	if metrics.CPUPercent != nil && isFiniteFloat(*metrics.CPUPercent) {
		v := *metrics.CPUPercent
		a.cpuSum += v
		if a.cpuCount == 0 || v > a.cpuMax {
			a.cpuMax = v
		}
		a.cpuCount++
	}
	if metrics.MemPercent != nil && isFiniteFloat(*metrics.MemPercent) {
		v := *metrics.MemPercent
		a.memSum += v
		if a.memCount == 0 || v > a.memMax {
			a.memMax = v
		}
		a.memCount++
	}
	if metrics.TempCelsius != nil && isFiniteFloat(*metrics.TempCelsius) {
		v := *metrics.TempCelsius
		if a.tempCount == 0 || v > a.tempMax {
			a.tempMax = v
		}
		a.tempCount++
	}
}

func (a *resourceAccumulator) cpuAvg() *float64 {
	if a.cpuCount == 0 {
		return nil
	}
	v := a.cpuSum / float64(a.cpuCount)
	return &v
}

func (a *resourceAccumulator) cpuMaxPtr() *float64 {
	if a.cpuCount == 0 {
		return nil
	}
	v := a.cpuMax
	return &v
}

func (a *resourceAccumulator) memAvg() *float64 {
	if a.memCount == 0 {
		return nil
	}
	v := a.memSum / float64(a.memCount)
	return &v
}

func (a *resourceAccumulator) memMaxPtr() *float64 {
	if a.memCount == 0 {
		return nil
	}
	v := a.memMax
	return &v
}

func (a *resourceAccumulator) tempMaxPtr() *float64 {
	if a.tempCount == 0 {
		return nil
	}
	v := a.tempMax
	return &v
}

type areaRollupAccumulator struct {
	devices      remotewrite.RollupDeviceCounts
	totalDevices int
	reachableUp  int
	resources    resourceAccumulator
	trafficRxBps float64
	trafficTxBps float64
	links        remotewrite.RollupLinkCounts
}

func (p *FleetRollupPusher) computeRollups(
	devices []domain.Device,
	links []domain.Link,
	states map[uuid.UUID]state.DeviceState,
	validAreaIDs map[uuid.UUID]struct{},
) (remotewrite.FleetRollupSnapshot, []remotewrite.AreaRollupSnapshot) {
	deviceByID := make(map[uuid.UUID]domain.Device, len(devices))
	devicesByVendor := make(map[string]remotewrite.RollupDeviceCounts)
	areaAccs := make(map[uuid.UUID]*areaRollupAccumulator)

	var (
		fleetDevices     remotewrite.RollupDeviceCounts
		fleetTotal       int
		fleetReachableUp int
		fleetResources   resourceAccumulator
		fleetCPUValues   []float64
		fleetTrafficRx   float64
		fleetTrafficTx   float64
		fleetLinks       remotewrite.RollupLinkCounts
	)

	getAreaAcc := func(id uuid.UUID) *areaRollupAccumulator {
		acc, ok := areaAccs[id]
		if !ok {
			acc = &areaRollupAccumulator{}
			areaAccs[id] = acc
		}
		return acc
	}

	for _, dev := range devices {
		deviceByID[dev.ID] = dev
		if domain.IsVirtualNoIPDevice(dev) {
			continue
		}

		st := states[dev.ID]
		status := classifyRollupDeviceStatus(st)
		incrementDeviceCounts(&fleetDevices, status)
		fleetTotal++
		isReachableUp := st.Reachability == state.ReachabilityUp
		if isReachableUp {
			fleetReachableUp++
		}

		vendorKey := normalizeVendorKey(dev.Vendor)
		vendorCounts := devicesByVendor[vendorKey]
		incrementDeviceCounts(&vendorCounts, status)
		devicesByVendor[vendorKey] = vendorCounts

		resourceEligible := isReachableUp && !st.Stale
		if resourceEligible {
			fleetResources.add(st.Metrics)
			if st.Metrics.CPUPercent != nil && isFiniteFloat(*st.Metrics.CPUPercent) {
				fleetCPUValues = append(fleetCPUValues, *st.Metrics.CPUPercent)
			}
		}

		if len(validAreaIDs) > 0 && len(dev.AreaIDs) > 0 {
			seen := make(map[uuid.UUID]struct{}, len(dev.AreaIDs))
			for _, areaID := range dev.AreaIDs {
				if areaID == uuid.Nil {
					continue
				}
				if _, valid := validAreaIDs[areaID]; !valid {
					continue
				}
				if _, dup := seen[areaID]; dup {
					continue
				}
				seen[areaID] = struct{}{}

				acc := getAreaAcc(areaID)
				incrementDeviceCounts(&acc.devices, status)
				acc.totalDevices++
				if isReachableUp {
					acc.reachableUp++
				}
				if resourceEligible {
					acc.resources.add(st.Metrics)
				}
			}
		}
	}

	for _, link := range links {
		srcDev, srcOK := deviceByID[link.SourceDeviceID]
		dstDev, dstOK := deviceByID[link.TargetDeviceID]
		if !srcOK || !dstOK {
			continue
		}

		srcVirtualNoIP := domain.IsVirtualNoIPDevice(srcDev)
		dstVirtualNoIP := domain.IsVirtualNoIPDevice(dstDev)
		if srcVirtualNoIP && dstVirtualNoIP {
			continue
		}

		srcState := states[link.SourceDeviceID]
		dstState := states[link.TargetDeviceID]

		linkStatus := classifyRollupLinkStatus(srcVirtualNoIP, dstVirtualNoIP, srcState, dstState)
		incrementLinkCounts(&fleetLinks, linkStatus)

		var rxBps, txBps float64
		var srcLinkMetrics, dstLinkMetrics []domain.LinkMetrics
		if !srcVirtualNoIP && srcState.Reachability == state.ReachabilityUp && !srcState.Stale {
			srcLinkMetrics = srcState.LinkMetrics
		}
		if !dstVirtualNoIP && dstState.Reachability == state.ReachabilityUp && !dstState.Stale {
			dstLinkMetrics = dstState.LinkMetrics
		}
		if len(srcLinkMetrics) > 0 || len(dstLinkMetrics) > 0 {
			if metric := selectNormalizedLinkMetric(link, srcDev, dstDev, srcLinkMetrics, dstLinkMetrics); metric != nil {
				if metric.RxBps != nil && isFiniteFloat(*metric.RxBps) && *metric.RxBps >= 0 {
					rxBps = *metric.RxBps
				}
				if metric.TxBps != nil && isFiniteFloat(*metric.TxBps) && *metric.TxBps >= 0 {
					txBps = *metric.TxBps
				}
			}
		}
		fleetTrafficRx += rxBps
		fleetTrafficTx += txBps

		if len(validAreaIDs) > 0 && (len(srcDev.AreaIDs) > 0 || len(dstDev.AreaIDs) > 0) {
			seen := make(map[uuid.UUID]struct{}, len(srcDev.AreaIDs)+len(dstDev.AreaIDs))
			creditArea := func(areaID uuid.UUID) {
				if areaID == uuid.Nil {
					return
				}
				if _, valid := validAreaIDs[areaID]; !valid {
					return
				}
				if _, dup := seen[areaID]; dup {
					return
				}
				seen[areaID] = struct{}{}

				acc := getAreaAcc(areaID)
				incrementLinkCounts(&acc.links, linkStatus)
				acc.trafficRxBps += rxBps
				acc.trafficTxBps += txBps
			}
			for _, areaID := range srcDev.AreaIDs {
				creditArea(areaID)
			}
			for _, areaID := range dstDev.AreaIDs {
				creditArea(areaID)
			}
		}
	}

	fleetSnap := remotewrite.FleetRollupSnapshot{
		Devices:             fleetDevices,
		DevicesByVendor:     devicesByVendor,
		AvailabilityPercent: availabilityPercentPtr(fleetReachableUp, fleetTotal),
		CPUPercentAvg:       fleetResources.cpuAvg(),
		CPUPercentMax:       fleetResources.cpuMaxPtr(),
		CPUPercentP95:       nearestRankPercentile(fleetCPUValues, 95),
		MemoryPercentAvg:    fleetResources.memAvg(),
		MemoryPercentMax:    fleetResources.memMaxPtr(),
		TemperatureMaxC:     fleetResources.tempMaxPtr(),
		TrafficRxBps:        fleetTrafficRx,
		TrafficTxBps:        fleetTrafficTx,
		Links:               fleetLinks,
	}

	if len(areaAccs) == 0 {
		return fleetSnap, nil
	}

	type areaEntry struct {
		id  uuid.UUID
		key string
		acc *areaRollupAccumulator
	}
	entries := make([]areaEntry, 0, len(areaAccs))
	for id, acc := range areaAccs {
		entries = append(entries, areaEntry{
			id:  id,
			key: id.String(),
			acc: acc,
		})
	}
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].key < entries[j].key
	})
	if len(entries) > p.maxAreas {
		entries = entries[:p.maxAreas]
	}

	areaSnaps := make([]remotewrite.AreaRollupSnapshot, 0, len(entries))
	for _, entry := range entries {
		acc := entry.acc
		areaSnaps = append(areaSnaps, remotewrite.AreaRollupSnapshot{
			AreaID:              entry.key,
			Devices:             acc.devices,
			AvailabilityPercent: availabilityPercentPtr(acc.reachableUp, acc.totalDevices),
			CPUPercentAvg:       acc.resources.cpuAvg(),
			CPUPercentMax:       acc.resources.cpuMaxPtr(),
			MemoryPercentAvg:    acc.resources.memAvg(),
			MemoryPercentMax:    acc.resources.memMaxPtr(),
			TemperatureMaxC:     acc.resources.tempMaxPtr(),
			TrafficRxBps:        acc.trafficRxBps,
			TrafficTxBps:        acc.trafficTxBps,
			Links:               acc.links,
		})
	}

	return fleetSnap, areaSnaps
}

func classifyRollupDeviceStatus(st state.DeviceState) rollupDeviceStatus {
	if st.Reachability == state.ReachabilityHardDown || st.PrimaryHealth == polling.PrimaryHealthUnreachable {
		return rollupDeviceDown
	}
	if st.PrimaryHealth == polling.PrimaryHealthSNMPDegraded ||
		st.Reachability == state.ReachabilitySoftDown ||
		st.Health == state.HealthStatusWarning ||
		st.Health == state.HealthStatusCritical ||
		(st.Reachability == state.ReachabilityUp && st.Stale) {
		return rollupDeviceDegraded
	}
	if st.Reachability == state.ReachabilityUp {
		return rollupDeviceUp
	}
	return rollupDeviceUnknown
}

func classifyRollupLinkStatus(srcVirtualNoIP, dstVirtualNoIP bool, srcState, dstState state.DeviceState) rollupLinkStatus {
	allUp := true
	check := func(st state.DeviceState) bool {
		if st.Reachability == state.ReachabilityHardDown || st.PrimaryHealth == polling.PrimaryHealthUnreachable {
			return true // down
		}
		if st.Reachability != state.ReachabilityUp {
			allUp = false
		}
		return false
	}

	if !srcVirtualNoIP && check(srcState) {
		return rollupLinkDown
	}
	if !dstVirtualNoIP && check(dstState) {
		return rollupLinkDown
	}
	if allUp {
		return rollupLinkUp
	}
	return rollupLinkUnknown
}

func incrementDeviceCounts(counts *remotewrite.RollupDeviceCounts, status rollupDeviceStatus) {
	switch status {
	case rollupDeviceUp:
		counts.Up++
	case rollupDeviceDown:
		counts.Down++
	case rollupDeviceDegraded:
		counts.Degraded++
	default:
		counts.Unknown++
	}
}

func incrementLinkCounts(counts *remotewrite.RollupLinkCounts, status rollupLinkStatus) {
	switch status {
	case rollupLinkUp:
		counts.Up++
	case rollupLinkDown:
		counts.Down++
	default:
		counts.Unknown++
	}
}

func availabilityPercentPtr(reachableUp, total int) *float64 {
	if total <= 0 {
		return nil
	}
	v := (float64(reachableUp) * 100.0) / float64(total)
	return &v
}

func nearestRankPercentile(values []float64, p float64) *float64 {
	n := len(values)
	if n == 0 {
		return nil
	}
	sort.Float64s(values)
	rank := int(math.Ceil((p / 100.0) * float64(n)))
	if rank < 1 {
		rank = 1
	}
	if rank > n {
		rank = n
	}
	v := values[rank-1]
	return &v
}

func normalizeVendorKey(vendor string) string {
	v := strings.ToLower(strings.TrimSpace(vendor))
	if v == "" {
		return "default"
	}
	return v
}

func isFiniteFloat(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}
