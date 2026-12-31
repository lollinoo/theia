package worker

// This file adapts collector poll results into canonical remote_write metric samples.

import (
	"strconv"
	"strings"
	"time"

	"github.com/lollinoo/theia/internal/collector"
	"github.com/lollinoo/theia/internal/domain"
	"github.com/lollinoo/theia/internal/metrics/remotewrite"
	"github.com/lollinoo/theia/internal/observability"
	"github.com/lollinoo/theia/internal/polling"
)

func (r *pipelineTaskRunner) emitEssentialMetrics(device domain.Device, result collector.EssentialResult, ts time.Time) {
	if r == nil || r.pipeline == nil || r.pipeline.metricsSink == nil {
		return
	}

	id := deviceIdentityFromDevice(device)
	snmpReachable := triStateBoolPtr(result.SNMPReachable)
	networkReachable := triStateBoolPtr(result.NetworkReachable)
	var upPtr *bool
	if snmpReachable != nil || networkReachable != nil {
		up := result.SNMPReachable == polling.TriStateTrue || result.NetworkReachable == polling.TriStateTrue
		upPtr = &up
	}

	samples := make([]remotewrite.Sample, 0, 8)
	samples = append(samples, remotewrite.BuildDeviceInfoSamples(id, ts)...)
	samples = append(samples, remotewrite.BuildDeviceReachabilitySamples(id, upPtr, snmpReachable, networkReachable, ts)...)
	if result.UptimeSecs != nil || result.CPUPercent != nil || result.MemPercent != nil {
		samples = append(samples, remotewrite.BuildDeviceMetricsSamples(id, remotewrite.DeviceMetricsInput{
			UptimeSeconds: result.UptimeSecs,
			CPUPercent:    result.CPUPercent,
			MemoryPercent: result.MemPercent,
		}, ts)...)
	}

	if len(samples) > 0 {
		r.pipeline.metricsSink.Enqueue(samples)
	}
}

func (r *pipelineTaskRunner) emitPerformanceMetrics(device domain.Device, result collector.PerformanceResult, ts time.Time) {
	if r == nil || r.pipeline == nil || r.pipeline.metricsSink == nil {
		return
	}

	id := deviceIdentityFromDevice(device)
	samples := remotewrite.BuildDeviceMetricsSamples(id, deviceMetricsInput(result.Metrics), ts)

	if len(result.Counters) > 0 {
		policy := r.resolveInterfacePolicy(device)
		kept, droppedDynamic, droppedCardinality := remotewrite.FilterInterfaces(
			result.Counters,
			func(c collector.InterfaceCounterSnapshot) string {
				return remotewrite.ResolveInterfaceName(c.IfName, c.IfDescr, c.IfIndex)
			},
			policy,
		)
		recordInterfaceFilterDrops(droppedDynamic, droppedCardinality)

		for _, c := range kept {
			rx := c.InOctets
			tx := c.OutOctets
			var speedBps *uint64
			if c.SpeedBps > 0 {
				v := uint64(c.SpeedBps)
				speedBps = &v
			}
			samples = append(samples, remotewrite.BuildInterfaceCounterSamples(id, remotewrite.InterfaceCounterInput{
				IfName:     c.IfName,
				IfDescr:    c.IfDescr,
				IfIndex:    c.IfIndex,
				IfType:     c.IfType,
				RxBytes:    &rx,
				TxBytes:    &tx,
				SpeedBps:   speedBps,
				LinkDowns:  c.LinkDowns,
				RxFCSError: c.RxFCSError,
				TxFCSError: c.TxFCSError,
			}, ts)...)
		}
	}

	if len(samples) > 0 {
		r.pipeline.metricsSink.Enqueue(samples)
	}
}

func (r *pipelineTaskRunner) emitOperationalMetrics(device domain.Device, result collector.OperationalResult, ts time.Time) {
	if r == nil || r.pipeline == nil || r.pipeline.metricsSink == nil {
		return
	}

	id := deviceIdentityFromDevice(device)
	up := result.Reachable
	snmpReachable := result.Reachable
	samples := remotewrite.BuildDeviceReachabilitySamples(id, &up, &snmpReachable, nil, ts)
	if result.UptimeSecs != nil {
		samples = append(samples, remotewrite.BuildDeviceMetricsSamples(id, remotewrite.DeviceMetricsInput{
			UptimeSeconds: result.UptimeSecs,
		}, ts)...)
	}

	statusInputs := operationalInterfaceStatusInputs(device, result)
	if len(statusInputs) > 0 {
		policy := r.resolveInterfacePolicy(device)
		kept, droppedDynamic, droppedCardinality := remotewrite.FilterInterfaces(
			statusInputs,
			func(in remotewrite.InterfaceStatusInput) string {
				return remotewrite.ResolveInterfaceName(in.IfName, in.IfDescr, in.IfIndex)
			},
			policy,
		)
		recordInterfaceFilterDrops(droppedDynamic, droppedCardinality)

		for _, in := range kept {
			samples = append(samples, remotewrite.BuildInterfaceStatusSamples(id, in, ts)...)
		}
	}

	if len(samples) > 0 {
		r.pipeline.metricsSink.Enqueue(samples)
	}
}

func (r *pipelineTaskRunner) emitStaticMetrics(device domain.Device, result collector.StaticResult, ts time.Time) {
	if r == nil || r.pipeline == nil || r.pipeline.metricsSink == nil {
		return
	}

	id := deviceIdentityFromStatic(device, result)
	samples := make([]remotewrite.Sample, 0, 8+len(result.Interfaces)*3)
	samples = append(samples, remotewrite.BuildDeviceInfoSamples(id, ts)...)
	samples = append(samples, remotewrite.BuildDeviceMetricsSamples(id, deviceMetricsInput(result.Metrics), ts)...)

	if len(result.Interfaces) > 0 {
		policy := r.resolveInterfacePolicy(device)
		kept, droppedDynamic, droppedCardinality := remotewrite.FilterInterfaces(
			result.Interfaces,
			func(iface domain.Interface) string {
				return remotewrite.ResolveInterfaceName(iface.IfName, iface.IfDescr, iface.IfIndex)
			},
			policy,
		)
		recordInterfaceFilterDrops(droppedDynamic, droppedCardinality)

		for _, iface := range kept {
			var speedBps *uint64
			if iface.Speed > 0 {
				v := uint64(iface.Speed)
				speedBps = &v
			}
			samples = append(samples, remotewrite.BuildInterfaceStatusSamples(id, remotewrite.InterfaceStatusInput{
				IfName:      iface.IfName,
				IfDescr:     iface.IfDescr,
				IfIndex:     iface.IfIndex,
				IfType:      iface.IfType,
				OperStatus:  iface.OperStatus,
				AdminStatus: iface.AdminStatus,
				SpeedBps:    speedBps,
			}, ts)...)
		}
	}

	if len(samples) > 0 {
		r.pipeline.metricsSink.Enqueue(samples)
	}
}

func (r *pipelineTaskRunner) emitVirtualOperationalMetrics(device domain.Device, result collector.OperationalResult, ts time.Time) {
	if r == nil || r.pipeline == nil || r.pipeline.metricsSink == nil {
		return
	}

	id := deviceIdentityFromDevice(device)
	up := result.Reachable
	networkReachable := result.Reachable
	samples := remotewrite.BuildDeviceReachabilitySamples(id, &up, nil, &networkReachable, ts)
	if len(samples) > 0 {
		r.pipeline.metricsSink.Enqueue(samples)
	}
}

func (r *pipelineTaskRunner) resolveInterfacePolicy(device domain.Device) remotewrite.EffectiveInterfacePolicy {
	global := r.pipeline.globalInterfacePolicyFallback
	if repo := r.pipeline.settingsRepo; repo != nil {
		if raw, err := repo.Get(domain.SettingMonitoringDynamicInterfacesEnabled); err == nil {
			if enabled, parseErr := strconv.ParseBool(strings.TrimSpace(raw)); parseErr == nil {
				global.DynamicInterfacesEnabled = &enabled
			}
		}
		if raw, err := repo.Get(domain.SettingMonitoringDynamicInterfaceRegex); err == nil {
			if trimmed := strings.TrimSpace(raw); trimmed != "" {
				global.DynamicInterfaceRegex = &trimmed
			}
		}
		if raw, err := repo.Get(domain.SettingMonitoringMaxInterfaceSeries); err == nil {
			if maxSeries, parseErr := strconv.Atoi(strings.TrimSpace(raw)); parseErr == nil && maxSeries > 0 {
				global.MaxInterfaceSeries = &maxSeries
			}
		}
	}

	deviceOverride := remotewrite.InterfacePolicyOverride{
		DynamicInterfacesEnabled: device.DynamicInterfacesEnabled,
	}
	if regex := strings.TrimSpace(device.DynamicInterfaceRegex); regex != "" {
		deviceOverride.DynamicInterfaceRegex = &regex
	}
	if device.MaxInterfaceSeries > 0 {
		maxSeries := device.MaxInterfaceSeries
		deviceOverride.MaxInterfaceSeries = &maxSeries
	}

	return remotewrite.ResolveInterfacePolicy(deviceOverride, remotewrite.InterfacePolicyOverride{}, global)
}

func recordInterfaceFilterDrops(droppedDynamic, droppedCardinality int) {
	if droppedDynamic > 0 {
		observability.Default().AddRemoteWriteSamplesDropped("dynamic_interface_disabled", uint64(droppedDynamic))
	}
	if droppedCardinality > 0 {
		observability.Default().AddRemoteWriteSamplesDropped("cardinality_limit", uint64(droppedCardinality))
	}
}

func deviceIdentityFromDevice(device domain.Device) remotewrite.DeviceIdentity {
	ip := strings.TrimSpace(domain.PrimaryAddress(device))
	if ip == "" {
		ip = strings.TrimSpace(device.IP)
	}
	return remotewrite.DeviceIdentity{
		DeviceID:      device.ID.String(),
		Hostname:      device.Hostname,
		IP:            ip,
		Vendor:        device.Vendor,
		SysName:       device.SysName,
		SysDescr:      device.SysDescr,
		OSVersion:     device.OSVersion,
		HardwareModel: device.HardwareModel,
	}
}

func deviceIdentityFromStatic(device domain.Device, result collector.StaticResult) remotewrite.DeviceIdentity {
	id := deviceIdentityFromDevice(device)
	if v := strings.TrimSpace(result.SysName); v != "" {
		id.SysName = v
	}
	if v := strings.TrimSpace(result.SysDescr); v != "" {
		id.SysDescr = v
	}
	if v := strings.TrimSpace(result.OSVersion); v != "" {
		id.OSVersion = v
	}
	if v := strings.TrimSpace(result.HardwareModel); v != "" {
		id.HardwareModel = v
	}
	if v := strings.TrimSpace(result.Vendor); v != "" {
		id.Vendor = v
	}
	return id
}

func deviceMetricsInput(m domain.DeviceMetrics) remotewrite.DeviceMetricsInput {
	var sensors []remotewrite.SensorReading
	if len(m.Sensors) > 0 {
		sensors = make([]remotewrite.SensorReading, 0, len(m.Sensors))
		for _, s := range m.Sensors {
			sensors = append(sensors, remotewrite.SensorReading{
				Name:  s.Name,
				Unit:  s.Unit,
				Value: s.Value,
			})
		}
	}
	return remotewrite.DeviceMetricsInput{
		UptimeSeconds:      m.UptimeSecs,
		CPUPercent:         m.CPUPercent,
		MemoryPercent:      m.MemPercent,
		TemperatureCelsius: m.TempCelsius,
		VoltageVolts:       m.VoltageVolts,
		Sensors:            sensors,
	}
}

func operationalInterfaceStatusInputs(device domain.Device, result collector.OperationalResult) []remotewrite.InterfaceStatusInput {
	if len(result.InterfaceStatusSnapshots) > 0 {
		out := make([]remotewrite.InterfaceStatusInput, 0, len(result.InterfaceStatusSnapshots))
		for _, snap := range result.InterfaceStatusSnapshots {
			var speedBps *uint64
			if snap.SpeedBps > 0 {
				v := uint64(snap.SpeedBps)
				speedBps = &v
			}
			out = append(out, remotewrite.InterfaceStatusInput{
				IfName:         snap.IfName,
				IfDescr:        snap.IfDescr,
				IfIndex:        snap.IfIndex,
				IfType:         snap.IfType,
				OperStatus:     snap.OperStatus,
				OperStatusCode: snap.OperStatusCode,
				SpeedBps:       speedBps,
			})
		}
		return out
	}

	if len(result.InterfaceStatuses) == 0 {
		return nil
	}

	knownByName := make(map[string]domain.Interface, len(device.Interfaces))
	for _, iface := range device.Interfaces {
		if name := strings.TrimSpace(iface.IfName); name != "" {
			knownByName[name] = iface
		}
		if descr := strings.TrimSpace(iface.IfDescr); descr != "" {
			if _, exists := knownByName[descr]; !exists {
				knownByName[descr] = iface
			}
		}
	}

	out := make([]remotewrite.InterfaceStatusInput, 0, len(result.InterfaceStatuses))
	for name, status := range result.InterfaceStatuses {
		in := remotewrite.InterfaceStatusInput{
			IfName:     name,
			OperStatus: status,
		}
		if iface, ok := knownByName[strings.TrimSpace(name)]; ok {
			in.IfDescr = iface.IfDescr
			in.IfIndex = iface.IfIndex
			in.IfType = iface.IfType
			if iface.Speed > 0 {
				v := uint64(iface.Speed)
				in.SpeedBps = &v
			}
		}
		out = append(out, in)
	}
	return out
}

func triStateBoolPtr(state polling.TriState) *bool {
	switch state {
	case polling.TriStateTrue:
		v := true
		return &v
	case polling.TriStateFalse:
		v := false
		return &v
	default:
		return nil
	}
}
