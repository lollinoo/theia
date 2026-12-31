package remotewrite

import (
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func sampleLabelMap(s Sample) map[string]string {
	m := make(map[string]string, len(s.Labels))
	for _, l := range s.Labels {
		m[l.Name] = l.Value
	}
	return m
}

func samplesByName(samples []Sample) map[string][]Sample {
	out := make(map[string][]Sample)
	for _, s := range samples {
		m := sampleLabelMap(s)
		out[m["__name__"]] = append(out[m["__name__"]], s)
	}
	return out
}

func ptrBool(v bool) *bool       { return &v }
func ptrFloat(v float64) *float64 { return &v }
func ptrUint(v uint64) *uint64   { return &v }

func TestSchema_AllCanonicalDeviceAndInterfaceSeries(t *testing.T) {
	ts := time.Date(2026, 12, 31, 1, 2, 3, 0, time.UTC)
	id := DeviceIdentity{
		DeviceID:      "dev-uuid-1",
		Hostname:      "rtr-edge-1",
		IP:            "192.0.2.10",
		Vendor:        "MikroTik",
		SysName:       "rtr-edge-1.lan",
		SysDescr:      "RouterOS CCR2004",
		OSVersion:     "7.16.2",
		HardwareModel: "CCR2004-16G-2S+",
	}

	var all []Sample
	all = append(all, BuildDeviceInfoSamples(id, ts)...)
	all = append(all, BuildDeviceReachabilitySamples(id, ptrBool(true), ptrBool(true), ptrBool(false), ts)...)
	all = append(all, BuildDeviceMetricsSamples(id, DeviceMetricsInput{
		UptimeSeconds:      ptrFloat(86400),
		CPUPercent:         ptrFloat(23.5),
		MemoryPercent:      ptrFloat(41.2),
		TemperatureCelsius: ptrFloat(-14.5),
		VoltageVolts:       ptrFloat(24.1),
		Sensors: []SensorReading{
			{Name: "cpu-temperature", Unit: "Celsius", Value: 52},
			{Name: "fan1-speed", Unit: "rpm", Value: 3200},
			{Name: "psu1-voltage", Unit: "volts", Value: 24.3},
			{Name: "psu1-current", Unit: "amps", Value: 1.4},
			{Name: "power-consumption", Unit: "watts", Value: 34.0},
			{Name: "psu1-state", Unit: "status", Value: 1},
		},
	}, ts)...)
	all = append(all, BuildInterfaceCounterSamples(id, InterfaceCounterInput{
		IfName:     "sfp-sfpplus1",
		IfDescr:    "SFP+ Uplink",
		IfIndex:    7,
		IfType:     6,
		RxBytes:    ptrUint(1000),
		TxBytes:    ptrUint(2000),
		SpeedBps:   ptrUint(10_000_000_000),
		LinkDowns:  ptrUint(2),
		RxFCSError: ptrUint(3),
		TxFCSError: ptrUint(4),
	}, ts)...)
	all = append(all, BuildInterfaceStatusSamples(id, InterfaceStatusInput{
		IfName:      "sfp-sfpplus1",
		IfIndex:     7,
		IfType:      6,
		OperStatus:  "up",
		AdminStatus: "down",
	}, ts)...)

	byName := samplesByName(all)

	wantDevice := []string{
		MetricDeviceInfo,
		MetricDeviceUp,
		MetricDeviceSNMPReachable,
		MetricDeviceNetworkReachable,
		MetricDeviceUptimeSeconds,
		MetricDeviceCPUUtilizationPercent,
		MetricDeviceMemoryUtilizationPercent,
		MetricDeviceTemperatureCelsius,
		MetricDeviceVoltageVolts,
		MetricDeviceSensorValue,
	}
	wantInterface := []string{
		MetricInterfaceRxBytesTotal,
		MetricInterfaceTxBytesTotal,
		MetricInterfaceOperStatus,
		MetricInterfaceAdminStatus,
		MetricInterfaceSpeedBps,
		MetricInterfaceLinkDownsTotal,
		MetricInterfaceRxFCSErrorsTotal,
		MetricInterfaceTxFCSErrorsTotal,
	}
	if len(wantDevice) != 10 || len(wantInterface) != 8 {
		t.Fatalf("expected 10 device and 8 interface metrics")
	}

	allowed := map[string]bool{
		"__name__":       true,
		"device_id":      true,
		"hostname":       true,
		"ip":             true,
		"vendor":         true,
		"if_name":        true,
		"if_type":        true,
		"sensor_name":    true,
		"sensor_unit":    true,
		"sys_name":       true,
		"sys_descr":      true,
		"os_version":     true,
		"hardware_model": true,
	}
	for _, s := range all {
		m := sampleLabelMap(s)
		if _, hasIfIndex := m["if_index"]; hasIfIndex {
			t.Fatalf("series %s emitted forbidden if_index label: %+v", m["__name__"], m)
		}
		for k := range m {
			if !allowed[k] {
				t.Fatalf("series %s emitted unexpected label %q", m["__name__"], k)
			}
		}
		if m["vendor"] != "mikrotik" {
			t.Fatalf("vendor = %q, want lowercase mikrotik", m["vendor"])
		}
		if s.TimestampMs != ts.UnixMilli() {
			t.Fatalf("timestamp = %d, want %d", s.TimestampMs, ts.UnixMilli())
		}
	}

	for _, name := range append(slices.Clone(wantDevice), wantInterface...) {
		if len(byName[name]) == 0 {
			t.Fatalf("missing canonical series %s", name)
		}
	}

	// Verify negative temperature and multi-sensor RouterOS v7 gauges.
	if got := byName[MetricDeviceTemperatureCelsius][0].Value; got != -14.5 {
		t.Fatalf("temperature = %v, want -14.5", got)
	}
	sensors := byName[MetricDeviceSensorValue]
	if len(sensors) != 6 {
		t.Fatalf("sensor series len = %d, want 6", len(sensors))
	}
	cpuSensor := sampleLabelMap(sensors[0])
	if cpuSensor["sensor_name"] != "cpu-temperature" || cpuSensor["sensor_unit"] != "celsius" {
		t.Fatalf("unexpected sensor labels: %+v", cpuSensor)
	}

	// Verify interface labels use IANA if_type and omit if_index.
	rxLabels := sampleLabelMap(byName[MetricInterfaceRxBytesTotal][0])
	if rxLabels["if_name"] != "sfp-sfpplus1" || rxLabels["if_type"] != "ethernetCsmacd" {
		t.Fatalf("unexpected interface labels: %+v", rxLabels)
	}
}

func TestSchema_DeviceInfoTruncationAndDefaults(t *testing.T) {
	// 255 ASCII bytes + a 2-byte rune ("é") = 257 bytes; must truncate cleanly to 255 bytes.
	longUTF8 := strings.Repeat("a", 255) + "é"
	samples := BuildDeviceInfoSamples(DeviceIdentity{
		DeviceID:      "dev-2",
		IP:            "198.51.100.1",
		SysDescr:      longUTF8,
		SysName:       strings.Repeat("s", 300),
		OSVersion:     strings.Repeat("7", 300),
		HardwareModel: strings.Repeat("m", 300),
	}, time.Time{})

	if len(samples) != 1 || samples[0].Value != 1 {
		t.Fatalf("unexpected info sample: %+v", samples)
	}
	if samples[0].TimestampMs <= 0 {
		t.Fatalf("expected positive fallback timestamp, got %d", samples[0].TimestampMs)
	}

	m := sampleLabelMap(samples[0])
	if m["vendor"] != "default" {
		t.Fatalf("vendor = %q, want default", m["vendor"])
	}
	if m["hostname"] != strings.Repeat("s", 300) {
		t.Fatalf("hostname fallback did not use SysName")
	}
	for _, k := range []string{"sys_name", "sys_descr", "os_version", "hardware_model"} {
		if len(m[k]) > maxInfoLabelBytes {
			t.Fatalf("%s len = %d > %d", k, len(m[k]), maxInfoLabelBytes)
		}
		if !utf8.ValidString(m[k]) {
			t.Fatalf("%s is not valid UTF-8 after truncation", k)
		}
	}
	if len(m["sys_descr"]) != 255 {
		t.Fatalf("sys_descr rune-safe truncation len = %d, want 255", len(m["sys_descr"]))
	}

	// Empty sensor name/unit skipped; long sensor labels truncated to 128 bytes.
	sensorSamples := BuildDeviceMetricsSamples(DeviceIdentity{DeviceID: "dev-2"}, DeviceMetricsInput{
		Sensors: []SensorReading{
			{Name: "", Unit: "celsius", Value: 10},
			{Name: "board", Unit: " ", Value: 20},
			{Name: strings.Repeat("x", 150), Unit: "CELSIUS", Value: -5},
		},
	}, time.Now())
	if len(sensorSamples) != 1 {
		t.Fatalf("sensorSamples len = %d, want 1", len(sensorSamples))
	}
	sm := sampleLabelMap(sensorSamples[0])
	if len(sm["sensor_name"]) != maxSensorLabelBytes || sm["sensor_unit"] != "celsius" || sensorSamples[0].Value != -5 {
		t.Fatalf("unexpected truncated sensor sample: labels=%+v val=%v", sm, sensorSamples[0].Value)
	}
}

func TestSchema_RFC2863StatusAndInterfaceNameFallback(t *testing.T) {
	operCases := []struct {
		status string
		code   int
		want   int
	}{
		{"down", 1, 1},
		{"up", 0, 1},
		{" DOWN ", 0, 2},
		{"testing", 0, 3},
		{"unknown", 0, 4},
		{"dormant", 0, 5},
		{"notPresent", 0, 6},
		{"not_present", 0, 6},
		{"lowerLayerDown", 0, 7},
		{"lower_layer_down", 0, 7},
		{"bogus", 9, 0},
	}
	for _, tc := range operCases {
		if got := RFC2863OperStatusCode(tc.status, tc.code); got != tc.want {
			t.Fatalf("RFC2863OperStatusCode(%q, %d) = %d, want %d", tc.status, tc.code, got, tc.want)
		}
	}

	adminCases := []struct {
		status string
		code   int
		want   int
	}{
		{"down", 1, 1},
		{"up", 0, 1},
		{"down", 0, 2},
		{"testing", 0, 3},
		{"unknown", 0, 4},
		{"bogus", 5, 0},
	}
	for _, tc := range adminCases {
		if got := RFC2863AdminStatusCode(tc.status, tc.code); got != tc.want {
			t.Fatalf("RFC2863AdminStatusCode(%q, %d) = %d, want %d", tc.status, tc.code, got, tc.want)
		}
	}

	if got := ResolveInterfaceName(" ether1 ", "desc", 5); got != "ether1" {
		t.Fatalf("got %q, want ether1", got)
	}
	if got := ResolveInterfaceName("", " FastEthernet0/1 ", 5); got != "FastEthernet0/1" {
		t.Fatalf("got %q, want FastEthernet0/1", got)
	}
	if got := ResolveInterfaceName("", "", 42); got != "ifIndex-42" {
		t.Fatalf("got %q, want ifIndex-42", got)
	}
	if got := ResolveInterfaceName("", "", 0); got != "unknown" {
		t.Fatalf("got %q, want unknown", got)
	}

	// Unknown statuses and zero speed omit series.
	zero := uint64(0)
	samples := BuildInterfaceStatusSamples(DeviceIdentity{DeviceID: "d"}, InterfaceStatusInput{
		IfIndex:     1,
		OperStatus:  "bogus",
		AdminStatus: "",
		SpeedBps:    &zero,
	}, time.Now())
	if len(samples) != 0 {
		t.Fatalf("expected 0 samples for unknown status and zero speed, got %d", len(samples))
	}

	// Reachability omits nil pointers and maps false->0, true->1.
	reach := BuildDeviceReachabilitySamples(DeviceIdentity{DeviceID: "d"}, ptrBool(false), nil, ptrBool(true), time.Now())
	byName := samplesByName(reach)
	if len(reach) != 2 || byName[MetricDeviceUp][0].Value != 0 || byName[MetricDeviceNetworkReachable][0].Value != 1 {
		t.Fatalf("unexpected reachability samples: %+v", reach)
	}
}

func TestSchema_AdversarialSNMPLabelHygiene(t *testing.T) {
	// Embedded CR/LF/NUL must be stripped so <pppoe-u1\n> cannot bypass dynamic regex.
	if got := ResolveInterfaceName("<pppoe-u1\r\n\x00>", "", 1); got != "<pppoe-u1>" {
		t.Fatalf("ResolveInterfaceName multiline = %q, want <pppoe-u1>", got)
	}
	// Control-only ifName falls back to sanitized ifDescr.
	if got := ResolveInterfaceName("\r\n\x00 ", "eth0\n", 1); got != "eth0" {
		t.Fatalf("ResolveInterfaceName fallback = %q, want eth0", got)
	}
	// Invalid UTF-8 and oversized interface names are sanitized and capped at maxInfoLabelBytes.
	adversarial := "eth-\xff\xfe-" + strings.Repeat("x", maxInfoLabelBytes+50)
	got := ResolveInterfaceName(adversarial, "", 1)
	if !utf8.ValidString(got) {
		t.Fatalf("ResolveInterfaceName produced invalid UTF-8: %q", got)
	}
	if len(got) > maxInfoLabelBytes {
		t.Fatalf("ResolveInterfaceName len = %d > %d", len(got), maxInfoLabelBytes)
	}

	// truncateLabel also sanitizes invalid UTF-8 cleanly.
	trunc := truncateLabel("bad-\xff\xfe-val", maxInfoLabelBytes)
	if !utf8.ValidString(trunc) || trunc != "bad-\uFFFD-val" {
		t.Fatalf("truncateLabel invalid UTF-8 = %q, want bad-\\uFFFD-val", trunc)
	}
}
