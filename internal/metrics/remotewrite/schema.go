package remotewrite

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/lollinoo/theia/internal/domain"
)

// Canonical device metric names (10 series).
const (
	MetricDeviceInfo                     = "theia_device_info"
	MetricDeviceUp                       = "theia_device_up"
	MetricDeviceSNMPReachable            = "theia_device_snmp_reachable"
	MetricDeviceNetworkReachable         = "theia_device_network_reachable"
	MetricDeviceUptimeSeconds            = "theia_device_uptime_seconds"
	MetricDeviceCPUUtilizationPercent    = "theia_device_cpu_utilization_percent"
	MetricDeviceMemoryUtilizationPercent = "theia_device_memory_utilization_percent"
	MetricDeviceTemperatureCelsius       = "theia_device_temperature_celsius"
	MetricDeviceVoltageVolts             = "theia_device_voltage_volts"
	MetricDeviceSensorValue              = "theia_device_sensor_value"
)

// Canonical interface metric names (8 series).
const (
	MetricInterfaceRxBytesTotal      = "theia_interface_rx_bytes_total"
	MetricInterfaceTxBytesTotal      = "theia_interface_tx_bytes_total"
	MetricInterfaceOperStatus        = "theia_interface_oper_status"
	MetricInterfaceAdminStatus       = "theia_interface_admin_status"
	MetricInterfaceSpeedBps          = "theia_interface_speed_bps"
	MetricInterfaceLinkDownsTotal    = "theia_interface_link_downs_total"
	MetricInterfaceRxFCSErrorsTotal  = "theia_interface_rx_fcs_errors_total"
	MetricInterfaceTxFCSErrorsTotal  = "theia_interface_tx_fcs_errors_total"
)

const (
	maxInfoLabelBytes   = 256
	maxSensorLabelBytes = 128
)

var controlCharReplacer = strings.NewReplacer("\r", "", "\n", "", "\x00", "")

// DeviceIdentity carries the stable device labels attached to every device and interface series.
type DeviceIdentity struct {
	DeviceID      string
	Hostname      string
	IP            string
	Vendor        string
	SysName       string
	SysDescr      string
	OSVersion     string
	HardwareModel string
}

// SensorReading holds one normalized hardware sensor observation.
type SensorReading struct {
	Name  string
	Unit  string
	Value float64
}

// DeviceMetricsInput carries optional device health and telemetry gauges.
type DeviceMetricsInput struct {
	UptimeSeconds      *float64
	CPUPercent         *float64
	MemoryPercent      *float64
	TemperatureCelsius *float64
	VoltageVolts       *float64
	Sensors            []SensorReading
}

// InterfaceCounterInput carries raw SNMP interface counters for one interface.
type InterfaceCounterInput struct {
	IfName     string
	IfDescr    string
	IfIndex    int // fallback only if IfName and IfDescr are empty; never emitted as a label
	IfType     int
	RxBytes    *uint64
	TxBytes    *uint64
	SpeedBps   *uint64
	LinkDowns  *uint64
	RxFCSError *uint64
	TxFCSError *uint64
}

// InterfaceStatusInput carries operational/admin status and speed for one interface.
type InterfaceStatusInput struct {
	IfName          string
	IfDescr         string
	IfIndex         int // fallback only if IfName and IfDescr are empty; never emitted as a label
	IfType          int
	OperStatus      string
	OperStatusCode  int
	AdminStatus     string
	AdminStatusCode int
	SpeedBps        *uint64
}

// BuildDeviceInfoSamples emits the constant-1 theia_device_info series.
func BuildDeviceInfoSamples(id DeviceIdentity, ts time.Time) []Sample {
	tsMs := normalizeTimestampMs(ts)
	labels := make([]Label, 0, 9)
	labels = append(labels, Label{Name: "__name__", Value: MetricDeviceInfo})
	labels = appendDeviceBaseLabels(labels, id)
	if v := truncateLabel(id.SysName, maxInfoLabelBytes); v != "" {
		labels = append(labels, Label{Name: "sys_name", Value: v})
	}
	if v := truncateLabel(id.SysDescr, maxInfoLabelBytes); v != "" {
		labels = append(labels, Label{Name: "sys_descr", Value: v})
	}
	if v := truncateLabel(id.OSVersion, maxInfoLabelBytes); v != "" {
		labels = append(labels, Label{Name: "os_version", Value: v})
	}
	if v := truncateLabel(id.HardwareModel, maxInfoLabelBytes); v != "" {
		labels = append(labels, Label{Name: "hardware_model", Value: v})
	}
	return []Sample{{Labels: labels, Value: 1, TimestampMs: tsMs}}
}

// BuildDeviceReachabilitySamples emits up, snmp_reachable, and network_reachable
// gauges for any non-nil pointer.
func BuildDeviceReachabilitySamples(id DeviceIdentity, up, snmpReachable, networkReachable *bool, ts time.Time) []Sample {
	tsMs := normalizeTimestampMs(ts)
	out := make([]Sample, 0, 3)
	if up != nil {
		out = append(out, deviceSample(MetricDeviceUp, id, boolToFloat(*up), tsMs))
	}
	if snmpReachable != nil {
		out = append(out, deviceSample(MetricDeviceSNMPReachable, id, boolToFloat(*snmpReachable), tsMs))
	}
	if networkReachable != nil {
		out = append(out, deviceSample(MetricDeviceNetworkReachable, id, boolToFloat(*networkReachable), tsMs))
	}
	return out
}

// BuildDeviceMetricsSamples emits device uptime, CPU, memory, temperature,
// voltage, and multi-sensor series for all populated fields.
func BuildDeviceMetricsSamples(id DeviceIdentity, in DeviceMetricsInput, ts time.Time) []Sample {
	tsMs := normalizeTimestampMs(ts)
	out := make([]Sample, 0, 5+len(in.Sensors))
	if in.UptimeSeconds != nil {
		out = append(out, deviceSample(MetricDeviceUptimeSeconds, id, *in.UptimeSeconds, tsMs))
	}
	if in.CPUPercent != nil {
		out = append(out, deviceSample(MetricDeviceCPUUtilizationPercent, id, *in.CPUPercent, tsMs))
	}
	if in.MemoryPercent != nil {
		out = append(out, deviceSample(MetricDeviceMemoryUtilizationPercent, id, *in.MemoryPercent, tsMs))
	}
	if in.TemperatureCelsius != nil {
		out = append(out, deviceSample(MetricDeviceTemperatureCelsius, id, *in.TemperatureCelsius, tsMs))
	}
	if in.VoltageVolts != nil {
		out = append(out, deviceSample(MetricDeviceVoltageVolts, id, *in.VoltageVolts, tsMs))
	}
	for _, sensor := range in.Sensors {
		name := truncateLabel(sensor.Name, maxSensorLabelBytes)
		unit := strings.ToLower(truncateLabel(sensor.Unit, maxSensorLabelBytes))
		if name == "" || unit == "" {
			continue
		}
		labels := make([]Label, 0, 7)
		labels = append(labels, Label{Name: "__name__", Value: MetricDeviceSensorValue})
		labels = appendDeviceBaseLabels(labels, id)
		labels = append(labels,
			Label{Name: "sensor_name", Value: name},
			Label{Name: "sensor_unit", Value: unit},
		)
		out = append(out, Sample{Labels: labels, Value: sensor.Value, TimestampMs: tsMs})
	}
	return out
}

// BuildInterfaceCounterSamples emits rx/tx byte counters, speed (when > 0),
// link downs, and Rx/Tx FCS error counters for one interface.
func BuildInterfaceCounterSamples(id DeviceIdentity, in InterfaceCounterInput, ts time.Time) []Sample {
	tsMs := normalizeTimestampMs(ts)
	ifName := ResolveInterfaceName(in.IfName, in.IfDescr, in.IfIndex)
	ifType := domain.IANAIfTypeName(in.IfType)

	out := make([]Sample, 0, 6)
	if in.RxBytes != nil {
		out = append(out, interfaceSample(MetricInterfaceRxBytesTotal, id, ifName, ifType, float64(*in.RxBytes), tsMs))
	}
	if in.TxBytes != nil {
		out = append(out, interfaceSample(MetricInterfaceTxBytesTotal, id, ifName, ifType, float64(*in.TxBytes), tsMs))
	}
	if in.SpeedBps != nil && *in.SpeedBps > 0 {
		out = append(out, interfaceSample(MetricInterfaceSpeedBps, id, ifName, ifType, float64(*in.SpeedBps), tsMs))
	}
	if in.LinkDowns != nil {
		out = append(out, interfaceSample(MetricInterfaceLinkDownsTotal, id, ifName, ifType, float64(*in.LinkDowns), tsMs))
	}
	if in.RxFCSError != nil {
		out = append(out, interfaceSample(MetricInterfaceRxFCSErrorsTotal, id, ifName, ifType, float64(*in.RxFCSError), tsMs))
	}
	if in.TxFCSError != nil {
		out = append(out, interfaceSample(MetricInterfaceTxFCSErrorsTotal, id, ifName, ifType, float64(*in.TxFCSError), tsMs))
	}
	return out
}

// BuildInterfaceStatusSamples emits RFC 2863 oper_status, admin_status, and
// speed (when > 0) gauges for one interface.
func BuildInterfaceStatusSamples(id DeviceIdentity, in InterfaceStatusInput, ts time.Time) []Sample {
	tsMs := normalizeTimestampMs(ts)
	ifName := ResolveInterfaceName(in.IfName, in.IfDescr, in.IfIndex)
	ifType := domain.IANAIfTypeName(in.IfType)

	out := make([]Sample, 0, 3)
	if code := RFC2863OperStatusCode(in.OperStatus, in.OperStatusCode); code > 0 {
		out = append(out, interfaceSample(MetricInterfaceOperStatus, id, ifName, ifType, float64(code), tsMs))
	}
	if code := RFC2863AdminStatusCode(in.AdminStatus, in.AdminStatusCode); code > 0 {
		out = append(out, interfaceSample(MetricInterfaceAdminStatus, id, ifName, ifType, float64(code), tsMs))
	}
	if in.SpeedBps != nil && *in.SpeedBps > 0 {
		out = append(out, interfaceSample(MetricInterfaceSpeedBps, id, ifName, ifType, float64(*in.SpeedBps), tsMs))
	}
	return out
}

// ResolveInterfaceName picks the canonical if_name label value without emitting if_index separately.
func ResolveInterfaceName(ifName, ifDescr string, ifIndex int) string {
	if v := sanitizeInterfaceName(ifName); v != "" {
		return v
	}
	if v := sanitizeInterfaceName(ifDescr); v != "" {
		return v
	}
	if ifIndex > 0 {
		return fmt.Sprintf("ifIndex-%d", ifIndex)
	}
	return "unknown"
}

func sanitizeInterfaceName(s string) string {
	if strings.ContainsAny(s, "\r\n\x00") {
		s = controlCharReplacer.Replace(s)
	}
	return truncateLabel(s, maxInfoLabelBytes)
}

// RFC2863OperStatusCode maps an interface operational status string or code to 1..7 (0 if unknown/unset).
func RFC2863OperStatusCode(status string, code int) int {
	if code >= 1 && code <= 7 {
		return code
	}
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "up":
		return 1
	case "down":
		return 2
	case "testing":
		return 3
	case "unknown":
		return 4
	case "dormant":
		return 5
	case "notpresent", "not_present":
		return 6
	case "lowerlayerdown", "lower_layer_down":
		return 7
	default:
		return 0
	}
}

// RFC2863AdminStatusCode maps an interface admin status string or code to 1..4 (0 if unknown/unset).
func RFC2863AdminStatusCode(status string, code int) int {
	if code >= 1 && code <= 4 {
		return code
	}
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "up":
		return 1
	case "down":
		return 2
	case "testing":
		return 3
	case "unknown":
		return 4
	default:
		return 0
	}
}

func deviceSample(metric string, id DeviceIdentity, value float64, tsMs int64) Sample {
	labels := make([]Label, 0, 5)
	labels = append(labels, Label{Name: "__name__", Value: metric})
	labels = appendDeviceBaseLabels(labels, id)
	return Sample{Labels: labels, Value: value, TimestampMs: tsMs}
}

func interfaceSample(metric string, id DeviceIdentity, ifName, ifType string, value float64, tsMs int64) Sample {
	labels := make([]Label, 0, 7)
	labels = append(labels, Label{Name: "__name__", Value: metric})
	labels = appendDeviceBaseLabels(labels, id)
	labels = append(labels,
		Label{Name: "if_name", Value: ifName},
		Label{Name: "if_type", Value: ifType},
	)
	return Sample{Labels: labels, Value: value, TimestampMs: tsMs}
}

func appendDeviceBaseLabels(dst []Label, id DeviceIdentity) []Label {
	deviceID := strings.TrimSpace(id.DeviceID)
	ip := strings.TrimSpace(id.IP)
	hostname := firstNonEmpty(id.Hostname, id.SysName, ip)
	vendor := strings.ToLower(strings.TrimSpace(id.Vendor))
	if vendor == "" {
		vendor = "default"
	}
	return append(dst,
		Label{Name: "device_id", Value: deviceID},
		Label{Name: "hostname", Value: hostname},
		Label{Name: "ip", Value: ip},
		Label{Name: "vendor", Value: vendor},
	)
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func truncateLabel(s string, maxBytes int) string {
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "\uFFFD")
	}
	s = strings.TrimSpace(s)
	if len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

func boolToFloat(v bool) float64 {
	if v {
		return 1
	}
	return 0
}

func normalizeTimestampMs(ts time.Time) int64 {
	if ts.IsZero() {
		return time.Now().UnixMilli()
	}
	return ts.UnixMilli()
}
