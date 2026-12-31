package snmp

// This file exercises discovery behavior so refactors preserve the documented contract.

import (
	"math"
	"slices"
	"strconv"
	"testing"

	"github.com/gosnmp/gosnmp"
	"github.com/lollinoo/theia/internal/domain"
	"github.com/lollinoo/theia/internal/vendor"
)

// Reuses the helper from detector_test.go (same package).
var testDiscoveryRegistry = testRegistry

func TestEmbeddedDefaultCPUOIDUsesHostResourcesProcessorLoad(t *testing.T) {
	registry, err := vendor.LoadRegistryFromEmbedded()
	if err != nil {
		t.Fatalf("LoadRegistryFromEmbedded() error = %v", err)
	}

	perfOIDs := registry.ResolvePerformanceOIDs("default")
	if OidHrProcessorLoad != ".1.3.6.1.2.1.25.3.3.1.2" {
		t.Fatalf("OidHrProcessorLoad = %q, want HOST-RESOURCES-MIB hrProcessorLoad", OidHrProcessorLoad)
	}
	if perfOIDs.CPUOID != OidHrProcessorLoad {
		t.Fatalf("embedded default cpu_oid = %q, want %q", perfOIDs.CPUOID, OidHrProcessorLoad)
	}
}

// MockClient implements ClientInterface for testing
type MockClient struct {
	GetFunc      func(oids []string) ([]gosnmp.SnmpPDU, error)
	BulkWalkFunc func(rootOid string) ([]gosnmp.SnmpPDU, error)
}

func (m *MockClient) Get(oids []string) ([]gosnmp.SnmpPDU, error) {
	if m.GetFunc != nil {
		return m.GetFunc(oids)
	}
	return nil, nil
}

func (m *MockClient) BulkWalk(rootOid string) ([]gosnmp.SnmpPDU, error) {
	if m.BulkWalkFunc != nil {
		return m.BulkWalkFunc(rootOid)
	}
	return nil, nil
}

func TestPollEssentialMetricsDoesNotWalkTemperatureOrCounters(t *testing.T) {
	t.Parallel()

	var getOIDs []string
	var walkedRoots []string
	client := &MockClient{
		GetFunc: func(oids []string) ([]gosnmp.SnmpPDU, error) {
			getOIDs = append(getOIDs, oids...)
			return []gosnmp.SnmpPDU{
				{Name: OidSysUpTime, Type: gosnmp.TimeTicks, Value: uint32(12000)},
			}, nil
		},
		BulkWalkFunc: func(rootOid string) ([]gosnmp.SnmpPDU, error) {
			walkedRoots = append(walkedRoots, rootOid)
			return nil, nil
		},
	}

	result := PollEssentialMetrics(client, vendor.PerformanceOIDs{
		CPUOID:           ".1.3.6.1.4.1.9999.1.0",
		MemoryUsedOID:    ".1.3.6.1.4.1.9999.2.0",
		MemoryTotalOID:   ".1.3.6.1.4.1.9999.3.0",
		TemperatureOID:   ".1.3.6.1.4.1.9999.4.0",
		TemperatureScale: 1,
	})

	if result.Uptime == nil || result.Uptime.State != "ok" {
		t.Fatalf("uptime = %#v, want ok", result.Uptime)
	}
	for _, oid := range getOIDs {
		if oid == ".1.3.6.1.4.1.9999.4.0" {
			t.Fatalf("essential helper requested temperature oid %q", oid)
		}
	}
	if len(walkedRoots) != 0 {
		t.Fatalf("essential helper walked roots %v, want none", walkedRoots)
	}
}

func TestPollEssentialMetricsScalarOIDsCanComplete(t *testing.T) {
	var walkedRoots []string
	client := &MockClient{
		GetFunc: func(oids []string) ([]gosnmp.SnmpPDU, error) {
			var pdus []gosnmp.SnmpPDU
			for _, oid := range oids {
				switch oid {
				case OidSysUpTime:
					pdus = append(pdus, gosnmp.SnmpPDU{Name: OidSysUpTime, Type: gosnmp.TimeTicks, Value: uint32(12300)})
				case ".1.3.6.1.4.1.9999.1.0":
					pdus = append(pdus, gosnmp.SnmpPDU{Name: ".1.3.6.1.4.1.9999.1.0", Type: gosnmp.Integer, Value: 25})
				case ".1.3.6.1.4.1.9999.2.7":
					pdus = append(pdus, gosnmp.SnmpPDU{Name: ".1.3.6.1.4.1.9999.2.7", Type: gosnmp.Integer, Value: 40})
				case ".1.3.6.1.4.1.9999.3.7":
					pdus = append(pdus, gosnmp.SnmpPDU{Name: ".1.3.6.1.4.1.9999.3.7", Type: gosnmp.Integer, Value: 80})
				}
			}
			return pdus, nil
		},
		BulkWalkFunc: func(rootOid string) ([]gosnmp.SnmpPDU, error) {
			walkedRoots = append(walkedRoots, rootOid)
			return nil, nil
		},
	}

	result := PollEssentialMetrics(client, vendor.PerformanceOIDs{
		CPUOID:         ".1.3.6.1.4.1.9999.1.0",
		MemoryUsedOID:  ".1.3.6.1.4.1.9999.2.7",
		MemoryTotalOID: ".1.3.6.1.4.1.9999.3.7",
	})

	assertEssentialField(t, result.Uptime, "ok", 123)
	assertEssentialField(t, result.CPU, "ok", 25)
	assertEssentialField(t, result.Memory, "ok", 50)
	if len(walkedRoots) != 0 {
		t.Fatalf("essential helper walked roots %v, want none", walkedRoots)
	}
}

func TestPollEssentialMetricsDefaultColumnRootsStayMissingWithoutWalks(t *testing.T) {
	registry, err := vendor.LoadRegistryFromEmbedded()
	if err != nil {
		t.Fatalf("LoadRegistryFromEmbedded() error = %v", err)
	}

	var getOIDs []string
	var walkedRoots []string
	client := &MockClient{
		GetFunc: func(oids []string) ([]gosnmp.SnmpPDU, error) {
			getOIDs = append(getOIDs, oids...)
			return []gosnmp.SnmpPDU{
				{Name: OidSysUpTime, Type: gosnmp.TimeTicks, Value: uint32(9000)},
			}, nil
		},
		BulkWalkFunc: func(rootOid string) ([]gosnmp.SnmpPDU, error) {
			walkedRoots = append(walkedRoots, rootOid)
			return nil, nil
		},
	}

	result := PollEssentialMetrics(client, registry.ResolvePerformanceOIDs("default"))

	assertEssentialField(t, result.Uptime, "ok", 90)
	assertEssentialField(t, result.CPU, "missing", 0)
	assertEssentialField(t, result.Memory, "missing", 0)
	if len(walkedRoots) != 0 {
		t.Fatalf("essential helper walked roots %v, want none", walkedRoots)
	}
	for _, oid := range getOIDs {
		switch oid {
		case OidHrProcessorLoad, OidHrStorageUsed, OidHrStorageSize:
			t.Fatalf("essential helper requested table column root %q", oid)
		}
	}
}

func TestPollEssentialMetricsMemoryGetErrorIsPreserved(t *testing.T) {
	client := &MockClient{
		GetFunc: func(oids []string) ([]gosnmp.SnmpPDU, error) {
			if len(oids) == 2 {
				return nil, assertiveError("memory timeout")
			}
			return []gosnmp.SnmpPDU{
				{Name: OidSysUpTime, Type: gosnmp.TimeTicks, Value: uint32(9000)},
			}, nil
		},
	}

	result := PollEssentialMetrics(client, vendor.PerformanceOIDs{
		MemoryUsedOID:  ".1.3.6.1.4.1.9999.2.0",
		MemoryTotalOID: ".1.3.6.1.4.1.9999.3.0",
	})

	if result.Memory == nil || result.Memory.State != "error" || result.Memory.Error != "memory timeout" {
		t.Fatalf("memory = %#v, want error with message", result.Memory)
	}
}

func TestPollDeviceMetricsSkipsMemoryValueWalksWhenNoRAMType(t *testing.T) {
	var walkedRoots []string
	client := &MockClient{
		GetFunc: func(oids []string) ([]gosnmp.SnmpPDU, error) {
			return []gosnmp.SnmpPDU{
				{Name: OidSysUpTime, Type: gosnmp.TimeTicks, Value: uint32(12300)},
			}, nil
		},
		BulkWalkFunc: func(rootOid string) ([]gosnmp.SnmpPDU, error) {
			walkedRoots = append(walkedRoots, rootOid)
			if rootOid == OidHrProcessorLoad {
				return []gosnmp.SnmpPDU{
					{Name: OidHrProcessorLoad + ".1", Type: gosnmp.Integer, Value: 25},
				}, nil
			}
			if rootOid == OidHrStorageType {
				return nil, nil
			}
			return nil, nil
		},
	}

	_, memPercent, _, _ := PollDeviceMetrics(client, vendor.PerformanceOIDs{
		CPUOID: OidHrProcessorLoad,
	})

	if memPercent != nil {
		t.Fatalf("memPercent = %v, want nil without RAM storage type", *memPercent)
	}
	for _, root := range []string{OidHrStorageAllocUnits, OidHrStorageSize, OidHrStorageUsed} {
		if walkedRoot(walkedRoots, root) {
			t.Fatalf("BulkWalk roots = %v, want no memory value walks without RAM storage type", walkedRoots)
		}
	}
}

func assertEssentialField(t *testing.T, field *EssentialMetricField, wantState string, wantValue float64) {
	t.Helper()
	if field == nil {
		t.Fatalf("field = nil, want state %q", wantState)
	}
	if field.State != wantState {
		t.Fatalf("field state = %q, want %q", field.State, wantState)
	}
	if wantState != "ok" {
		if field.Value != nil {
			t.Fatalf("field value = %v, want nil", *field.Value)
		}
		return
	}
	if field.Value == nil || *field.Value != wantValue {
		t.Fatalf("field value = %v, want %v", field.Value, wantValue)
	}
}

func walkedRoot(roots []string, needle string) bool {
	for _, root := range roots {
		if root == needle {
			return true
		}
	}
	return false
}

func TestPollOperationalStatus_Success(t *testing.T) {
	t.Parallel()

	client := &MockClient{
		GetFunc: func(oids []string) ([]gosnmp.SnmpPDU, error) {
			if len(oids) != 1 || oids[0] != ".1.3.6.1.4.1.9999.1.0" {
				t.Fatalf("Get oids = %v, want [%q]", oids, ".1.3.6.1.4.1.9999.1.0")
			}
			return []gosnmp.SnmpPDU{
				{Name: ".1.3.6.1.4.1.9999.1.0", Type: gosnmp.TimeTicks, Value: uint32(32100)},
			}, nil
		},
		BulkWalkFunc: func(rootOid string) ([]gosnmp.SnmpPDU, error) {
			switch rootOid {
			case OidIfName:
				return []gosnmp.SnmpPDU{
					{Name: OidIfName + ".1", Type: gosnmp.OctetString, Value: []byte("ether1")},
					{Name: OidIfName + ".2", Type: gosnmp.OctetString, Value: []byte("ether2")},
				}, nil
			case ".1.3.6.1.4.1.9999.2":
				return []gosnmp.SnmpPDU{
					{Name: ".1.3.6.1.4.1.9999.2.1", Type: gosnmp.Integer, Value: 1},
					{Name: ".1.3.6.1.4.1.9999.2.2", Type: gosnmp.Integer, Value: 2},
				}, nil
			default:
				return nil, nil
			}
		},
	}

	uptimeSecs, statuses, err := PollOperationalStatus(client, vendor.OperationalOIDs{
		SysUpTimeOID:    ".1.3.6.1.4.1.9999.1.0",
		IfOperStatusOID: ".1.3.6.1.4.1.9999.2",
	})
	if err != nil {
		t.Fatalf("PollOperationalStatus() error = %v", err)
	}
	if uptimeSecs == nil || *uptimeSecs != 321 {
		t.Fatalf("uptimeSecs = %v, want 321", uptimeSecs)
	}
	if len(statuses) != 2 {
		t.Fatalf("status count = %d, want 2", len(statuses))
	}
	if statuses["ether1"] != "up" {
		t.Fatalf("statuses[ether1] = %q, want %q", statuses["ether1"], "up")
	}
	if statuses["ether2"] != "down" {
		t.Fatalf("statuses[ether2] = %q, want %q", statuses["ether2"], "down")
	}
}

func TestPollOperationalStatus_UsesFallbackOIDsWhenEmpty(t *testing.T) {
	t.Parallel()

	var gotGetOIDs []string
	var walked []string

	client := &MockClient{
		GetFunc: func(oids []string) ([]gosnmp.SnmpPDU, error) {
			gotGetOIDs = append([]string(nil), oids...)
			return []gosnmp.SnmpPDU{
				{Name: OidSysUpTime, Type: gosnmp.TimeTicks, Value: uint32(12300)},
			}, nil
		},
		BulkWalkFunc: func(rootOid string) ([]gosnmp.SnmpPDU, error) {
			walked = append(walked, rootOid)
			switch rootOid {
			case OidIfName:
				return nil, nil
			case OidIfDescr:
				return []gosnmp.SnmpPDU{
					{Name: OidIfDescr + ".7", Type: gosnmp.OctetString, Value: []byte("port7")},
				}, nil
			case OidIfOperStatus:
				return []gosnmp.SnmpPDU{
					{Name: OidIfOperStatus + ".7", Type: gosnmp.Integer, Value: 3},
				}, nil
			default:
				return nil, nil
			}
		},
	}

	uptimeSecs, statuses, err := PollOperationalStatus(client, vendor.OperationalOIDs{})
	if err != nil {
		t.Fatalf("PollOperationalStatus() error = %v", err)
	}
	if len(gotGetOIDs) != 1 || gotGetOIDs[0] != OidSysUpTime {
		t.Fatalf("Get oids = %v, want [%q]", gotGetOIDs, OidSysUpTime)
	}
	if len(walked) != 3 || walked[0] != OidIfName || walked[1] != OidIfDescr || walked[2] != OidIfOperStatus {
		t.Fatalf("walked roots = %v, want [%q %q %q]", walked, OidIfName, OidIfDescr, OidIfOperStatus)
	}
	if uptimeSecs == nil || *uptimeSecs != 123 {
		t.Fatalf("uptimeSecs = %v, want 123", uptimeSecs)
	}
	if len(statuses) != 1 || statuses["port7"] != "testing" {
		t.Fatalf("statuses = %#v, want map[port7:testing]", statuses)
	}
}

func TestPollOperationalStatus_MissingFieldsStayPartial(t *testing.T) {
	t.Parallel()

	client := &MockClient{
		GetFunc: func(oids []string) ([]gosnmp.SnmpPDU, error) {
			return nil, nil
		},
		BulkWalkFunc: func(rootOid string) ([]gosnmp.SnmpPDU, error) {
			switch rootOid {
			case OidIfName:
				return nil, nil
			case OidIfDescr:
				return []gosnmp.SnmpPDU{
					{Name: OidIfDescr + ".1", Type: gosnmp.OctetString, Value: []byte("uplink")},
				}, nil
			case OidIfOperStatus:
				return []gosnmp.SnmpPDU{
					{Name: OidIfOperStatus + ".1", Type: gosnmp.Integer, Value: 1},
					{Name: OidIfOperStatus + ".99", Type: gosnmp.Integer, Value: 2},
				}, nil
			default:
				return nil, nil
			}
		},
	}

	uptimeSecs, statuses, err := PollOperationalStatus(client, vendor.OperationalOIDs{})
	if err != nil {
		t.Fatalf("PollOperationalStatus() error = %v", err)
	}
	if uptimeSecs != nil {
		t.Fatalf("uptimeSecs = %v, want nil", *uptimeSecs)
	}
	if len(statuses) != 1 {
		t.Fatalf("status count = %d, want 1", len(statuses))
	}
	if statuses["uplink"] != "up" {
		t.Fatalf("statuses[uplink] = %q, want %q", statuses["uplink"], "up")
	}
}

func TestPollOperationalStatus_StatusWalkErrorReturnsPartialUptime(t *testing.T) {
	t.Parallel()

	client := &MockClient{
		GetFunc: func(oids []string) ([]gosnmp.SnmpPDU, error) {
			return []gosnmp.SnmpPDU{
				{Name: OidSysUpTime, Type: gosnmp.TimeTicks, Value: uint32(100)},
			}, nil
		},
		BulkWalkFunc: func(rootOid string) ([]gosnmp.SnmpPDU, error) {
			if rootOid == OidIfName {
				return nil, nil
			}
			if rootOid == OidIfDescr {
				return []gosnmp.SnmpPDU{
					{Name: OidIfDescr + ".1", Type: gosnmp.OctetString, Value: []byte("port1")},
				}, nil
			}
			if rootOid == OidIfOperStatus {
				return nil, assertiveError("bulk walk failed")
			}
			return nil, nil
		},
	}

	uptimeSecs, statuses, err := PollOperationalStatus(client, vendor.OperationalOIDs{})
	if err != nil {
		t.Fatalf("PollOperationalStatus() error = %v, want partial success", err)
	}
	if uptimeSecs == nil || *uptimeSecs != 1 {
		t.Fatalf("uptimeSecs = %v, want 1", uptimeSecs)
	}
	if statuses != nil {
		t.Fatalf("statuses = %#v, want nil", statuses)
	}
}

type assertiveError string

func (e assertiveError) Error() string {
	return string(e)
}

func TestDiscoverDevice(t *testing.T) {
	reg := testDiscoveryRegistry(t)
	mock := &MockClient{
		GetFunc: func(oids []string) ([]gosnmp.SnmpPDU, error) {
			var pdus []gosnmp.SnmpPDU
			for _, oid := range oids {
				switch oid {
				case OidSysName:
					pdus = append(pdus, gosnmp.SnmpPDU{Name: OidSysName, Type: gosnmp.OctetString, Value: []byte("router1")})
				case OidSysDescr:
					pdus = append(pdus, gosnmp.SnmpPDU{Name: OidSysDescr, Type: gosnmp.OctetString, Value: []byte("RouterOS RB5009")})
				case OidSysObjectID:
					pdus = append(pdus, gosnmp.SnmpPDU{Name: OidSysObjectID, Type: gosnmp.ObjectIdentifier, Value: "1.3.6.1.4.1.14988.1"})
				case ".1.3.6.1.4.1.14988.1.1.4.4.0":
					pdus = append(pdus, gosnmp.SnmpPDU{Name: ".1.3.6.1.4.1.14988.1.1.4.4.0", Type: gosnmp.OctetString, Value: []byte("7.22.1")})
				}
			}
			return pdus, nil
		},
		BulkWalkFunc: func(rootOid string) ([]gosnmp.SnmpPDU, error) {
			switch rootOid {
			case OidIfDescr:
				return []gosnmp.SnmpPDU{
					{Name: OidIfDescr + ".1", Type: gosnmp.OctetString, Value: []byte("ether1")},
				}, nil
			case OidIfOperStatus:
				return []gosnmp.SnmpPDU{
					{Name: OidIfOperStatus + ".1", Type: gosnmp.Integer, Value: 1}, // up
				}, nil
			case OidIfName:
				return []gosnmp.SnmpPDU{
					{Name: OidIfName + ".1", Type: gosnmp.OctetString, Value: []byte("eth1")},
				}, nil
			case OidIfHighSpeed:
				return []gosnmp.SnmpPDU{
					{Name: OidIfHighSpeed + ".1", Type: gosnmp.Gauge32, Value: uint(1000)}, // 1 Gbps
				}, nil
			case OidLLDPLocPortIfIndex:
				// lldpPortNum 1 maps to ifIndex 1 — numbering happens to match on this test device
				return []gosnmp.SnmpPDU{
					{Name: OidLLDPLocPortIfIndex + ".1", Type: gosnmp.Integer, Value: 1},
				}, nil
			case OidLLDPRemChassisId:
				return []gosnmp.SnmpPDU{
					{Name: OidLLDPRemChassisId + ".1000.1.1", Type: gosnmp.OctetString, Value: []byte("00:11:22:33:44:55")},
				}, nil
			case OidLLDPRemPortId:
				return []gosnmp.SnmpPDU{
					{Name: OidLLDPRemPortId + ".1000.1.1", Type: gosnmp.OctetString, Value: []byte("ether2")},
				}, nil
			case OidLLDPRemSysName:
				return []gosnmp.SnmpPDU{
					{Name: OidLLDPRemSysName + ".1000.1.1", Type: gosnmp.OctetString, Value: []byte("switch1")},
				}, nil
			}
			return nil, nil // Empty slice for CDP
		},
	}

	res, err := DiscoverDevice(mock, reg)
	if err != nil {
		t.Fatalf("DiscoverDevice returned error: %v", err)
	}

	if res.SysName != "router1" {
		t.Errorf("expected SysName router1, got %s", res.SysName)
	}
	if res.DeviceType != domain.DeviceTypeRouter {
		t.Errorf("expected DeviceTypeRouter, got %s", res.DeviceType)
	}
	if res.HardwareModel != "RB5009" {
		t.Errorf("expected model RB5009, got %s", res.HardwareModel)
	}
	if res.OSVersion != "7.22.1" {
		t.Errorf("expected OSVersion 7.22.1, got %s", res.OSVersion)
	}

	// Interfaces check
	if len(res.Interfaces) != 1 {
		t.Fatalf("expected 1 interface, got %d", len(res.Interfaces))
	}
	iface := res.Interfaces[0]
	if iface.IfName != "eth1" { // Should be overridden by ifXTable name
		t.Errorf("expected ifName eth1, got %s", iface.IfName)
	}
	if iface.IfDescr != "ether1" {
		t.Errorf("expected ifDescr ether1, got %s", iface.IfDescr)
	}
	if iface.OperStatus != "up" {
		t.Errorf("expected OperStatus up, got %s", iface.OperStatus)
	}
	if iface.Speed != 1000_000_000 {
		t.Errorf("expected speed 1,000,000,000, got %d", iface.Speed)
	}

	// Neighbors check
	if len(res.Neighbors) != 1 {
		t.Fatalf("expected 1 neighbor, got %d", len(res.Neighbors))
	}
	nbr := res.Neighbors[0]
	if nbr.RemoteSysName != "switch1" {
		t.Errorf("expected neighbor sysName switch1, got %s", nbr.RemoteSysName)
	}
	if nbr.Protocol != domain.DiscoveryProtocolLLDP {
		t.Errorf("expected protocol LLDP, got %s", nbr.Protocol)
	}
	// 1000.1.1 means local port number = 1
	if nbr.LocalIfIndex != 1 {
		t.Errorf("expected localIfIndex 1, got %d", nbr.LocalIfIndex)
	}
	if nbr.LocalIfName != "eth1" { // Mapping should work via interfaces check
		t.Errorf("expected localIfName eth1, got %s", nbr.LocalIfName)
	}
}

func TestDiscoverDeviceWalksInterfaceColumnsInsteadOfWholeTables(t *testing.T) {
	reg := testDiscoveryRegistry(t)
	var walked []string
	mock := &MockClient{
		GetFunc: func(oids []string) ([]gosnmp.SnmpPDU, error) {
			var pdus []gosnmp.SnmpPDU
			for _, oid := range oids {
				switch oid {
				case OidSysName:
					pdus = append(pdus, gosnmp.SnmpPDU{Name: OidSysName, Type: gosnmp.OctetString, Value: []byte("switch-column")})
				case OidSysDescr:
					pdus = append(pdus, gosnmp.SnmpPDU{Name: OidSysDescr, Type: gosnmp.OctetString, Value: []byte("RouterOS CRS")})
				case OidSysObjectID:
					pdus = append(pdus, gosnmp.SnmpPDU{Name: OidSysObjectID, Type: gosnmp.ObjectIdentifier, Value: "1.3.6.1.4.1.14988.1"})
				}
			}
			return pdus, nil
		},
		BulkWalkFunc: func(rootOid string) ([]gosnmp.SnmpPDU, error) {
			walked = append(walked, rootOid)
			switch rootOid {
			case OidIfDescr:
				return []gosnmp.SnmpPDU{{Name: OidIfDescr + ".7", Type: gosnmp.OctetString, Value: []byte("sfp7-descr")}}, nil
			case OidIfSpeed:
				return []gosnmp.SnmpPDU{{Name: OidIfSpeed + ".7", Type: gosnmp.Gauge32, Value: uint(1_000_000_000)}}, nil
			case OidIfAdminStatus:
				return []gosnmp.SnmpPDU{{Name: OidIfAdminStatus + ".7", Type: gosnmp.Integer, Value: 1}}, nil
			case OidIfOperStatus:
				return []gosnmp.SnmpPDU{{Name: OidIfOperStatus + ".7", Type: gosnmp.Integer, Value: 1}}, nil
			case OidIfName:
				return []gosnmp.SnmpPDU{{Name: OidIfName + ".7", Type: gosnmp.OctetString, Value: []byte("sfp7")}}, nil
			case OidIfHighSpeed:
				return []gosnmp.SnmpPDU{{Name: OidIfHighSpeed + ".7", Type: gosnmp.Gauge32, Value: uint(1000)}}, nil
			default:
				return nil, nil
			}
		},
	}

	res, err := DiscoverDeviceWithPolicy(mock, reg, NeighborDiscoveryPolicy{})
	if err != nil {
		t.Fatalf("DiscoverDeviceWithPolicy returned error: %v", err)
	}
	for _, root := range walked {
		if root == OidIfTable || root == OidIfXTable {
			t.Fatalf("walked full interface table root %q; walked roots = %v", root, walked)
		}
	}
	if len(res.Interfaces) != 1 {
		t.Fatalf("interfaces = %#v, want one interface from column walks", res.Interfaces)
	}
	got := res.Interfaces[0]
	if got.IfIndex != 7 || got.IfName != "sfp7" || got.IfDescr != "sfp7-descr" || got.Speed != 1_000_000_000 || got.AdminStatus != "up" || got.OperStatus != "up" {
		t.Fatalf("interface = %#v, want column-derived interface", got)
	}
}

func TestDiscoverDeviceUsesPartialInterfaceColumnDataAfterTimeout(t *testing.T) {
	reg := testDiscoveryRegistry(t)
	mock := &MockClient{
		GetFunc: func(oids []string) ([]gosnmp.SnmpPDU, error) {
			var pdus []gosnmp.SnmpPDU
			for _, oid := range oids {
				switch oid {
				case OidSysName:
					pdus = append(pdus, gosnmp.SnmpPDU{Name: OidSysName, Type: gosnmp.OctetString, Value: []byte("switch-partial")})
				case OidSysDescr:
					pdus = append(pdus, gosnmp.SnmpPDU{Name: OidSysDescr, Type: gosnmp.OctetString, Value: []byte("RouterOS CRS")})
				case OidSysObjectID:
					pdus = append(pdus, gosnmp.SnmpPDU{Name: OidSysObjectID, Type: gosnmp.ObjectIdentifier, Value: "1.3.6.1.4.1.14988.1"})
				}
			}
			return pdus, nil
		},
		BulkWalkFunc: func(rootOid string) ([]gosnmp.SnmpPDU, error) {
			switch rootOid {
			case OidIfDescr:
				return []gosnmp.SnmpPDU{{Name: OidIfDescr + ".7", Type: gosnmp.OctetString, Value: []byte("sfp7-descr")}}, assertiveError("request timeout")
			case OidIfSpeed:
				return []gosnmp.SnmpPDU{{Name: OidIfSpeed + ".7", Type: gosnmp.Gauge32, Value: uint(100_000_000)}}, nil
			case OidIfAdminStatus:
				return []gosnmp.SnmpPDU{{Name: OidIfAdminStatus + ".7", Type: gosnmp.Integer, Value: 1}}, nil
			case OidIfOperStatus:
				return []gosnmp.SnmpPDU{{Name: OidIfOperStatus + ".7", Type: gosnmp.Integer, Value: 1}}, nil
			case OidIfName:
				return []gosnmp.SnmpPDU{{Name: OidIfName + ".7", Type: gosnmp.OctetString, Value: []byte("sfp7")}}, nil
			case OidIfHighSpeed:
				return []gosnmp.SnmpPDU{{Name: OidIfHighSpeed + ".7", Type: gosnmp.Gauge32, Value: uint(1000)}}, assertiveError("request timeout")
			default:
				return nil, nil
			}
		},
	}

	res, err := DiscoverDeviceWithPolicy(mock, reg, NeighborDiscoveryPolicy{})
	if err != nil {
		t.Fatalf("DiscoverDeviceWithPolicy returned error: %v", err)
	}
	if len(res.Interfaces) != 1 {
		t.Fatalf("interfaces = %#v, want one interface from partial column walks", res.Interfaces)
	}
	got := res.Interfaces[0]
	if got.IfIndex != 7 || got.IfName != "sfp7" || got.IfDescr != "sfp7-descr" || got.Speed != 1_000_000_000 {
		t.Fatalf("interface = %#v, want partial timeout rows applied", got)
	}
}

func TestDiscoverDeviceWithOptions_UsesCachedInterfaceNamesForNeighborContextOnly(t *testing.T) {
	reg := testDiscoveryRegistry(t)
	mock := &MockClient{
		GetFunc: func(oids []string) ([]gosnmp.SnmpPDU, error) {
			var pdus []gosnmp.SnmpPDU
			for _, oid := range oids {
				switch oid {
				case OidSysName:
					pdus = append(pdus, gosnmp.SnmpPDU{Name: OidSysName, Type: gosnmp.OctetString, Value: []byte("switch-cached-context")})
				case OidSysDescr:
					pdus = append(pdus, gosnmp.SnmpPDU{Name: OidSysDescr, Type: gosnmp.OctetString, Value: []byte("RouterOS CRS")})
				case OidSysObjectID:
					pdus = append(pdus, gosnmp.SnmpPDU{Name: OidSysObjectID, Type: gosnmp.ObjectIdentifier, Value: "1.3.6.1.4.1.14988.1"})
				}
			}
			return pdus, nil
		},
		BulkWalkFunc: func(rootOid string) ([]gosnmp.SnmpPDU, error) {
			switch rootOid {
			case OidIfOperStatus:
				return []gosnmp.SnmpPDU{{Name: OidIfOperStatus + ".7", Type: gosnmp.Integer, Value: 1}}, nil
			case OidLLDPLocPortIfIndex:
				return []gosnmp.SnmpPDU{{Name: OidLLDPLocPortIfIndex + ".1", Type: gosnmp.Integer, Value: 7}}, nil
			case OidLLDPRemChassisId:
				return []gosnmp.SnmpPDU{{Name: OidLLDPRemChassisId + ".1000.1.1", Type: gosnmp.OctetString, Value: []byte("00:aa:bb:cc:dd:ee")}}, nil
			case OidLLDPRemPortId:
				return []gosnmp.SnmpPDU{{Name: OidLLDPRemPortId + ".1000.1.1", Type: gosnmp.OctetString, Value: []byte("ether48")}}, nil
			case OidLLDPRemSysName:
				return []gosnmp.SnmpPDU{{Name: OidLLDPRemSysName + ".1000.1.1", Type: gosnmp.OctetString, Value: []byte("dist-01")}}, nil
			default:
				return nil, nil
			}
		},
	}

	res, err := DiscoverDeviceWithOptions(mock, reg, DiscoveryOptions{
		NeighborPolicy: NeighborDiscoveryPolicy{LLDP: true},
		CachedInterfaces: []domain.Interface{
			{IfIndex: 7, IfName: "cached-sfp7"},
			{IfIndex: 9, IfName: "cached-extra"},
		},
	})
	if err != nil {
		t.Fatalf("DiscoverDeviceWithOptions returned error: %v", err)
	}
	if len(res.Interfaces) != 1 {
		t.Fatalf("interfaces = %#v, want only one live-observed interface", res.Interfaces)
	}
	if got := res.Interfaces[0]; got.IfIndex != 7 || got.IfName != "" || got.OperStatus != "up" {
		t.Fatalf("live interface = %#v, want partial live data without cached name", got)
	}
	if len(res.Neighbors) != 1 {
		t.Fatalf("neighbors = %#v, want one LLDP neighbor", res.Neighbors)
	}
	if res.Neighbors[0].LocalIfName != "cached-sfp7" {
		t.Fatalf("neighbor LocalIfName = %q, want cached-sfp7", res.Neighbors[0].LocalIfName)
	}
}

func TestPollOperationalStatusUsesPartialStatusesAfterTimeout(t *testing.T) {
	client := &MockClient{
		GetFunc: func(oids []string) ([]gosnmp.SnmpPDU, error) {
			return []gosnmp.SnmpPDU{{Name: OidSysUpTime, Type: gosnmp.TimeTicks, Value: uint32(9000)}}, nil
		},
		BulkWalkFunc: func(rootOid string) ([]gosnmp.SnmpPDU, error) {
			switch rootOid {
			case OidIfName:
				return []gosnmp.SnmpPDU{{Name: OidIfName + ".7", Type: gosnmp.OctetString, Value: []byte("sfp7")}}, nil
			case OidIfOperStatus:
				return []gosnmp.SnmpPDU{{Name: OidIfOperStatus + ".7", Type: gosnmp.Integer, Value: 1}}, assertiveError("request timeout")
			default:
				return nil, nil
			}
		},
	}

	uptimeSecs, statuses, err := PollOperationalStatus(client, vendor.OperationalOIDs{})
	if err != nil {
		t.Fatalf("PollOperationalStatus() error = %v, want partial success", err)
	}
	if uptimeSecs == nil || *uptimeSecs != 90 {
		t.Fatalf("uptimeSecs = %v, want 90", uptimeSecs)
	}
	if statuses["sfp7"] != "up" {
		t.Fatalf("statuses[sfp7] = %q, want up from partial timeout data", statuses["sfp7"])
	}
}

func TestDiscoverDeviceWithPolicyRecordsCriticalNeighborDiscoveryFailures(t *testing.T) {
	tests := []struct {
		name         string
		policy       NeighborDiscoveryPolicy
		failOID      string
		wantProtocol domain.DiscoveryProtocol
	}{
		{
			name:         "lldp remote chassis failure",
			policy:       NeighborDiscoveryPolicy{LLDP: true},
			failOID:      OidLLDPRemChassisId,
			wantProtocol: domain.DiscoveryProtocolLLDP,
		},
		{
			name:         "cdp device id failure",
			policy:       NeighborDiscoveryPolicy{CDP: true},
			failOID:      OidCDPDeviceID,
			wantProtocol: domain.DiscoveryProtocolCDP,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reg := testDiscoveryRegistry(t)
			mock := &MockClient{
				GetFunc: func(oids []string) ([]gosnmp.SnmpPDU, error) {
					var pdus []gosnmp.SnmpPDU
					for _, oid := range oids {
						switch oid {
						case OidSysName:
							pdus = append(pdus, gosnmp.SnmpPDU{Name: OidSysName, Type: gosnmp.OctetString, Value: []byte("router1")})
						case OidSysDescr:
							pdus = append(pdus, gosnmp.SnmpPDU{Name: OidSysDescr, Type: gosnmp.OctetString, Value: []byte("RouterOS RB5009")})
						case OidSysObjectID:
							pdus = append(pdus, gosnmp.SnmpPDU{Name: OidSysObjectID, Type: gosnmp.ObjectIdentifier, Value: "1.3.6.1.4.1.14988.1"})
						}
					}
					return pdus, nil
				},
				BulkWalkFunc: func(rootOid string) ([]gosnmp.SnmpPDU, error) {
					switch rootOid {
					case OidIfDescr:
						return []gosnmp.SnmpPDU{
							{Name: OidIfDescr + ".1", Type: gosnmp.OctetString, Value: []byte("ether1")},
						}, nil
					case OidIfOperStatus:
						return []gosnmp.SnmpPDU{
							{Name: OidIfOperStatus + ".1", Type: gosnmp.Integer, Value: 1},
						}, nil
					case OidIfName:
						return []gosnmp.SnmpPDU{
							{Name: OidIfName + ".1", Type: gosnmp.OctetString, Value: []byte("ether1")},
						}, nil
					case tt.failOID:
						return nil, assertiveError("neighbor walk timeout")
					default:
						return nil, nil
					}
				},
			}

			res, err := DiscoverDeviceWithPolicy(mock, reg, tt.policy)
			if err != nil {
				t.Fatalf("DiscoverDeviceWithPolicy returned error: %v", err)
			}
			if res.SysName != "router1" {
				t.Fatalf("SysName = %q, want router1", res.SysName)
			}
			if len(res.Interfaces) != 1 {
				t.Fatalf("interface count = %d, want 1", len(res.Interfaces))
			}
			if len(res.Neighbors) != 0 {
				t.Fatalf("neighbor count = %d, want 0", len(res.Neighbors))
			}

			failure := findNeighborDiscoveryFailure(res.NeighborDiscoveryFailures, tt.wantProtocol, tt.failOID)
			if failure == nil {
				t.Fatalf("expected critical %s failure for %s, got %#v", tt.wantProtocol, tt.failOID, res.NeighborDiscoveryFailures)
			}
			if !failure.Critical {
				t.Fatalf("failure Critical = false, want true")
			}
			if failure.Error != "neighbor walk timeout" {
				t.Fatalf("failure Error = %q, want neighbor walk timeout", failure.Error)
			}
		})
	}
}

func TestDiscoverDeviceWithPolicyRecordsAttemptedNeighborDiscoveryProtocols(t *testing.T) {
	tests := []struct {
		name   string
		policy NeighborDiscoveryPolicy
		want   []domain.DiscoveryProtocol
	}{
		{
			name:   "lldp and cdp",
			policy: NeighborDiscoveryPolicy{LLDP: true, CDP: true},
			want:   []domain.DiscoveryProtocol{domain.DiscoveryProtocolLLDP, domain.DiscoveryProtocolCDP},
		},
		{
			name:   "lldp only",
			policy: NeighborDiscoveryPolicy{LLDP: true},
			want:   []domain.DiscoveryProtocol{domain.DiscoveryProtocolLLDP},
		},
		{
			name:   "cdp only",
			policy: NeighborDiscoveryPolicy{CDP: true},
			want:   []domain.DiscoveryProtocol{domain.DiscoveryProtocolCDP},
		},
		{
			name:   "off",
			policy: NeighborDiscoveryPolicy{},
			want:   nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res, err := DiscoverDeviceWithPolicy(minimalDiscoveryClient(), testDiscoveryRegistry(t), tt.policy)
			if err != nil {
				t.Fatalf("DiscoverDeviceWithPolicy returned error: %v", err)
			}
			if !discoveryProtocolsEqual(res.NeighborDiscoveryProtocols, tt.want) {
				t.Fatalf("NeighborDiscoveryProtocols = %v, want %v", res.NeighborDiscoveryProtocols, tt.want)
			}
		})
	}
}

func findNeighborDiscoveryFailure(failures []NeighborDiscoveryFailure, protocol domain.DiscoveryProtocol, oid string) *NeighborDiscoveryFailure {
	for i := range failures {
		if failures[i].Protocol == protocol && failures[i].OID == oid {
			return &failures[i]
		}
	}
	return nil
}

func discoveryProtocolsEqual(got, want []domain.DiscoveryProtocol) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

func minimalDiscoveryClient() ClientInterface {
	return &MockClient{
		GetFunc: func(oids []string) ([]gosnmp.SnmpPDU, error) {
			var pdus []gosnmp.SnmpPDU
			for _, oid := range oids {
				switch oid {
				case OidSysName:
					pdus = append(pdus, gosnmp.SnmpPDU{Name: OidSysName, Type: gosnmp.OctetString, Value: []byte("router1")})
				case OidSysDescr:
					pdus = append(pdus, gosnmp.SnmpPDU{Name: OidSysDescr, Type: gosnmp.OctetString, Value: []byte("RouterOS RB5009")})
				case OidSysObjectID:
					pdus = append(pdus, gosnmp.SnmpPDU{Name: OidSysObjectID, Type: gosnmp.ObjectIdentifier, Value: "1.3.6.1.4.1.14988.1"})
				}
			}
			return pdus, nil
		},
		BulkWalkFunc: func(rootOid string) ([]gosnmp.SnmpPDU, error) {
			switch rootOid {
			case OidIfDescr:
				return []gosnmp.SnmpPDU{
					{Name: OidIfDescr + ".1", Type: gosnmp.OctetString, Value: []byte("ether1")},
				}, nil
			case OidIfName:
				return []gosnmp.SnmpPDU{
					{Name: OidIfName + ".1", Type: gosnmp.OctetString, Value: []byte("ether1")},
				}, nil
			default:
				return nil, nil
			}
		},
	}
}

func TestDiscoverSoftwareVersion_AppendsScalarInstanceSuffix(t *testing.T) {
	t.Parallel()

	var getCalls []string
	client := &MockClient{
		GetFunc: func(oids []string) ([]gosnmp.SnmpPDU, error) {
			if len(oids) != 1 {
				t.Fatalf("Get oids len = %d, want 1", len(oids))
			}
			getCalls = append(getCalls, oids[0])
			if oids[0] == ".1.3.6.1.4.1.14988.1.1.4.4.0" {
				return []gosnmp.SnmpPDU{
					{Name: ".1.3.6.1.4.1.14988.1.1.4.4.0", Type: gosnmp.OctetString, Value: []byte("7.22.1")},
				}, nil
			}
			return nil, assertiveError("no such object")
		},
	}

	got := discoverSoftwareVersion(client, vendor.StaticOIDs{
		SoftwareVersionOID: ".1.3.6.1.4.1.14988.1.1.4.4",
	})
	if got != "7.22.1" {
		t.Fatalf("discoverSoftwareVersion() = %q, want %q", got, "7.22.1")
	}
	if len(getCalls) != 2 || getCalls[0] != ".1.3.6.1.4.1.14988.1.1.4.4" || getCalls[1] != ".1.3.6.1.4.1.14988.1.1.4.4.0" {
		t.Fatalf("Get calls = %v, want fallback to scalar instance OID", getCalls)
	}
}

func TestParseLLDPNeighbors(t *testing.T) {
	reg := testDiscoveryRegistry(t)
	// Tests that LLDP neighbor parsing correctly extracts chassis ID, port ID, and system name
	mock := &MockClient{
		GetFunc: func(oids []string) ([]gosnmp.SnmpPDU, error) {
			return []gosnmp.SnmpPDU{
				{Name: OidSysName, Type: gosnmp.OctetString, Value: []byte("core-sw")},
				{Name: OidSysDescr, Type: gosnmp.OctetString, Value: []byte("RouterOS RB4011")},
				{Name: OidSysObjectID, Type: gosnmp.ObjectIdentifier, Value: "1.3.6.1.4.1.14988.1"},
			}, nil
		},
		BulkWalkFunc: func(rootOid string) ([]gosnmp.SnmpPDU, error) {
			switch rootOid {
			case OidIfDescr:
				return []gosnmp.SnmpPDU{
					{Name: OidIfDescr + ".1", Type: gosnmp.OctetString, Value: []byte("ether1")},
					{Name: OidIfDescr + ".2", Type: gosnmp.OctetString, Value: []byte("ether2")},
				}, nil
			case OidIfName:
				return []gosnmp.SnmpPDU{
					{Name: OidIfName + ".1", Type: gosnmp.OctetString, Value: []byte("eth1")},
					{Name: OidIfName + ".2", Type: gosnmp.OctetString, Value: []byte("eth2")},
				}, nil
			case OidLLDPRemChassisId:
				return []gosnmp.SnmpPDU{
					{Name: OidLLDPRemChassisId + ".0.1.1", Type: gosnmp.OctetString, Value: []byte("AA:BB:CC:DD:EE:01")},
					{Name: OidLLDPRemChassisId + ".0.2.1", Type: gosnmp.OctetString, Value: []byte("AA:BB:CC:DD:EE:02")},
				}, nil
			case OidLLDPRemPortId:
				return []gosnmp.SnmpPDU{
					{Name: OidLLDPRemPortId + ".0.1.1", Type: gosnmp.OctetString, Value: []byte("ge-0/0/0")},
					{Name: OidLLDPRemPortId + ".0.2.1", Type: gosnmp.OctetString, Value: []byte("ge-0/0/1")},
				}, nil
			case OidLLDPRemSysName:
				return []gosnmp.SnmpPDU{
					{Name: OidLLDPRemSysName + ".0.1.1", Type: gosnmp.OctetString, Value: []byte("neighbor-sw1")},
					{Name: OidLLDPRemSysName + ".0.2.1", Type: gosnmp.OctetString, Value: []byte("neighbor-sw2")},
				}, nil
			}
			return nil, nil
		},
	}

	res, err := DiscoverDevice(mock, reg)
	if err != nil {
		t.Fatalf("DiscoverDevice returned error: %v", err)
	}

	// Filter LLDP neighbors
	var lldpNeighbors []NeighborInfo
	for _, n := range res.Neighbors {
		if n.Protocol == domain.DiscoveryProtocolLLDP {
			lldpNeighbors = append(lldpNeighbors, n)
		}
	}

	if len(lldpNeighbors) != 2 {
		t.Fatalf("expected 2 LLDP neighbors, got %d", len(lldpNeighbors))
	}

	// Build lookup by chassis ID
	nbrByChassisID := make(map[string]NeighborInfo)
	for _, n := range lldpNeighbors {
		nbrByChassisID[n.RemoteChassisID] = n
	}

	n1, ok := nbrByChassisID["AA:BB:CC:DD:EE:01"]
	if !ok {
		t.Fatal("neighbor with chassis AA:BB:CC:DD:EE:01 not found")
	}
	if n1.RemotePortID != "ge-0/0/0" {
		t.Errorf("expected RemotePortID ge-0/0/0, got %s", n1.RemotePortID)
	}
	if n1.RemoteSysName != "neighbor-sw1" {
		t.Errorf("expected RemoteSysName neighbor-sw1, got %s", n1.RemoteSysName)
	}
	if n1.LocalIfIndex != 1 {
		t.Errorf("expected LocalIfIndex 1, got %d", n1.LocalIfIndex)
	}

	n2, ok := nbrByChassisID["AA:BB:CC:DD:EE:02"]
	if !ok {
		t.Fatal("neighbor with chassis AA:BB:CC:DD:EE:02 not found")
	}
	if n2.RemotePortID != "ge-0/0/1" {
		t.Errorf("expected RemotePortID ge-0/0/1, got %s", n2.RemotePortID)
	}
	if n2.RemoteSysName != "neighbor-sw2" {
		t.Errorf("expected RemoteSysName neighbor-sw2, got %s", n2.RemoteSysName)
	}
	if n2.LocalIfIndex != 2 {
		t.Errorf("expected LocalIfIndex 2, got %d", n2.LocalIfIndex)
	}
}

func TestParseCDPNeighbors(t *testing.T) {
	reg := testDiscoveryRegistry(t)
	// Tests that CDP neighbor parsing correctly extracts device ID and port
	mock := &MockClient{
		GetFunc: func(oids []string) ([]gosnmp.SnmpPDU, error) {
			return []gosnmp.SnmpPDU{
				{Name: OidSysName, Type: gosnmp.OctetString, Value: []byte("cisco-sw")},
				{Name: OidSysDescr, Type: gosnmp.OctetString, Value: []byte("Cisco IOS Software, Catalyst C2960")},
				{Name: OidSysObjectID, Type: gosnmp.ObjectIdentifier, Value: "1.3.6.1.4.1.9.1.1208"},
			}, nil
		},
		BulkWalkFunc: func(rootOid string) ([]gosnmp.SnmpPDU, error) {
			switch rootOid {
			case OidIfDescr:
				return []gosnmp.SnmpPDU{
					{Name: OidIfDescr + ".1", Type: gosnmp.OctetString, Value: []byte("GigabitEthernet0/1")},
				}, nil
			case OidIfName:
				return []gosnmp.SnmpPDU{
					{Name: OidIfName + ".1", Type: gosnmp.OctetString, Value: []byte("Gi0/1")},
				}, nil
			case OidLLDPRemChassisId:
				return nil, nil // No LLDP
			case OidLLDPRemPortId:
				return nil, nil
			case OidLLDPRemSysName:
				return nil, nil
			case OidCDPDeviceID:
				return []gosnmp.SnmpPDU{
					{Name: OidCDPDeviceID + ".1.5", Type: gosnmp.OctetString, Value: []byte("remote-cisco-rtr.example.com")},
				}, nil
			case OidCDPPortID:
				return []gosnmp.SnmpPDU{
					{Name: OidCDPPortID + ".1.5", Type: gosnmp.OctetString, Value: []byte("GigabitEthernet0/2")},
				}, nil
			}
			return nil, nil
		},
	}

	res, err := DiscoverDevice(mock, reg)
	if err != nil {
		t.Fatalf("DiscoverDevice returned error: %v", err)
	}

	// Filter CDP neighbors
	var cdpNeighbors []NeighborInfo
	for _, n := range res.Neighbors {
		if n.Protocol == domain.DiscoveryProtocolCDP {
			cdpNeighbors = append(cdpNeighbors, n)
		}
	}

	if len(cdpNeighbors) != 1 {
		t.Fatalf("expected 1 CDP neighbor, got %d", len(cdpNeighbors))
	}

	nbr := cdpNeighbors[0]
	if nbr.RemoteSysName != "remote-cisco-rtr.example.com" {
		t.Errorf("expected CDP device ID remote-cisco-rtr.example.com, got %s", nbr.RemoteSysName)
	}
	if nbr.RemotePortID != "GigabitEthernet0/2" {
		t.Errorf("expected CDP port GigabitEthernet0/2, got %s", nbr.RemotePortID)
	}
	if nbr.LocalIfIndex != 1 {
		t.Errorf("expected LocalIfIndex 1, got %d", nbr.LocalIfIndex)
	}
	if nbr.LocalIfName != "Gi0/1" {
		t.Errorf("expected LocalIfName Gi0/1, got %s", nbr.LocalIfName)
	}
	if nbr.Protocol != domain.DiscoveryProtocolCDP {
		t.Errorf("expected protocol CDP, got %s", nbr.Protocol)
	}
}

func TestDiscoverNeighbors_PrefersLLDPOverCDPForSameConnection(t *testing.T) {
	neighbors := discoverNeighbors(&MockClient{
		BulkWalkFunc: func(rootOid string) ([]gosnmp.SnmpPDU, error) {
			switch rootOid {
			case OidLLDPLocPortIfIndex:
				return []gosnmp.SnmpPDU{{Name: OidLLDPLocPortIfIndex + ".1", Type: gosnmp.Integer, Value: 1}}, nil
			case OidLLDPRemChassisId:
				return []gosnmp.SnmpPDU{{Name: OidLLDPRemChassisId + ".0.1.1", Type: gosnmp.OctetString, Value: []byte("AA:BB:CC:DD:EE:FF")}}, nil
			case OidLLDPRemPortId:
				return []gosnmp.SnmpPDU{{Name: OidLLDPRemPortId + ".0.1.1", Type: gosnmp.OctetString, Value: []byte("ether2")}}, nil
			case OidLLDPRemSysName:
				return []gosnmp.SnmpPDU{{Name: OidLLDPRemSysName + ".0.1.1", Type: gosnmp.OctetString, Value: []byte("switch-b")}}, nil
			case OidCDPDeviceID:
				return []gosnmp.SnmpPDU{{Name: OidCDPDeviceID + ".1.7", Type: gosnmp.OctetString, Value: []byte("switch-b-cdp")}}, nil
			case OidCDPPortID:
				return []gosnmp.SnmpPDU{{Name: OidCDPPortID + ".1.7", Type: gosnmp.OctetString, Value: []byte("ether2")}}, nil
			default:
				return nil, nil
			}
		},
	}, map[int]string{1: "ether1"}, NeighborDiscoveryPolicy{LLDP: true, CDP: true})

	if len(neighbors) != 1 {
		t.Fatalf("expected 1 merged neighbor, got %d", len(neighbors))
	}

	nbr := neighbors[0]
	if nbr.Protocol != domain.DiscoveryProtocolLLDP {
		t.Fatalf("expected LLDP to remain canonical, got %s", nbr.Protocol)
	}
	if nbr.RemoteSysName != "switch-b" {
		t.Fatalf("expected LLDP sysName to win, got %q", nbr.RemoteSysName)
	}
	if nbr.RemotePortID != "ether2" {
		t.Fatalf("expected remote port ether2, got %q", nbr.RemotePortID)
	}
}

func TestDiscoverNeighbors_UsesCDPToFillMissingLLDPFields(t *testing.T) {
	neighbors := discoverNeighbors(&MockClient{
		BulkWalkFunc: func(rootOid string) ([]gosnmp.SnmpPDU, error) {
			switch rootOid {
			case OidLLDPLocPortIfIndex:
				return []gosnmp.SnmpPDU{{Name: OidLLDPLocPortIfIndex + ".1", Type: gosnmp.Integer, Value: 1}}, nil
			case OidLLDPRemChassisId:
				return []gosnmp.SnmpPDU{{Name: OidLLDPRemChassisId + ".0.1.1", Type: gosnmp.OctetString, Value: []byte("AA:BB:CC:DD:EE:FF")}}, nil
			case OidLLDPRemPortId:
				return nil, nil
			case OidLLDPRemSysName:
				return nil, nil
			case OidCDPDeviceID:
				return []gosnmp.SnmpPDU{{Name: OidCDPDeviceID + ".1.7", Type: gosnmp.OctetString, Value: []byte("switch-b")}}, nil
			case OidCDPPortID:
				return []gosnmp.SnmpPDU{{Name: OidCDPPortID + ".1.7", Type: gosnmp.OctetString, Value: []byte("ether2")}}, nil
			default:
				return nil, nil
			}
		},
	}, map[int]string{1: "ether1"}, NeighborDiscoveryPolicy{LLDP: true, CDP: true})

	if len(neighbors) != 1 {
		t.Fatalf("expected 1 merged neighbor, got %d", len(neighbors))
	}

	nbr := neighbors[0]
	if nbr.Protocol != domain.DiscoveryProtocolLLDP {
		t.Fatalf("expected merged neighbor to stay LLDP, got %s", nbr.Protocol)
	}
	if nbr.RemoteSysName != "switch-b" {
		t.Fatalf("expected CDP to fill missing remote sysName, got %q", nbr.RemoteSysName)
	}
	if nbr.RemotePortID != "ether2" {
		t.Fatalf("expected CDP to fill missing remote port, got %q", nbr.RemotePortID)
	}
}

func TestDiscoverNeighbors_PrefersPhysicalInterfacesWhenVirtualVariantsExist(t *testing.T) {
	neighbors := dedupePreferredNeighbors([]NeighborInfo{
		{
			RemoteSysName:   "border-botte",
			RemotePortID:    "VLAN-99-MGMT-ETH6",
			LocalIfName:     "",
			Protocol:        domain.DiscoveryProtocolLLDP,
			RemoteChassisID: "aa:bb:cc:dd:ee:ff",
		},
		{
			RemoteSysName:   "border-botte",
			RemotePortID:    "ether6-link_new_apparati",
			LocalIfName:     "ether2-verso-border-botte",
			Protocol:        domain.DiscoveryProtocolLLDP,
			RemoteChassisID: "aa:bb:cc:dd:ee:ff",
		},
		{
			RemoteSysName:   "border-botte",
			RemotePortID:    "ether6-link_new_apparati",
			LocalIfName:     "",
			Protocol:        domain.DiscoveryProtocolLLDP,
			RemoteChassisID: "aa:bb:cc:dd:ee:ff",
		},
	})

	if len(neighbors) != 1 {
		t.Fatalf("expected 1 preferred neighbor, got %d", len(neighbors))
	}

	nbr := neighbors[0]
	if nbr.LocalIfName != "ether2-verso-border-botte" {
		t.Fatalf("expected physical local interface to win, got %q", nbr.LocalIfName)
	}
	if nbr.RemotePortID != "ether6-link_new_apparati" {
		t.Fatalf("expected physical remote port to win, got %q", nbr.RemotePortID)
	}
}

func TestDiscoverNeighbors_PrefersPhysicalRemotePortWhenLocalInterfaceIsMissingOnAllVariants(t *testing.T) {
	neighbors := dedupePreferredNeighbors([]NeighborInfo{
		{
			RemoteSysName:   "gallitello",
			RemotePortID:    "br_eoip_radius_vlan/eoip_gallitello_uff",
			LocalIfName:     "",
			Protocol:        domain.DiscoveryProtocolLLDP,
			RemoteChassisID: "aa:bb:cc:dd:ee:ff",
		},
		{
			RemoteSysName:   "gallitello",
			RemotePortID:    "ether6-Link_Ufficio",
			LocalIfName:     "",
			Protocol:        domain.DiscoveryProtocolLLDP,
			RemoteChassisID: "aa:bb:cc:dd:ee:ff",
		},
	})

	if len(neighbors) != 1 {
		t.Fatalf("expected only the physical variant to remain, got %d neighbors", len(neighbors))
	}

	if neighbors[0].RemotePortID != "ether6-Link_Ufficio" {
		t.Fatalf("expected physical remote port to survive, got %q", neighbors[0].RemotePortID)
	}
}

// TestDiscoverDevice_LLDPLocPortIfIndex verifies that when lldpLocPortIfIndex maps
// lldpPortNum 3 to ifIndex 5, and ifIndex 5 has ifName "ether5", the discovered
// neighbor gets LocalIfName == "ether5" and LocalIfIndex == 5.
func TestDiscoverDevice_LLDPLocPortIfIndex(t *testing.T) {
	reg := testDiscoveryRegistry(t)
	mock := &MockClient{
		GetFunc: func(oids []string) ([]gosnmp.SnmpPDU, error) {
			var pdus []gosnmp.SnmpPDU
			for _, oid := range oids {
				switch oid {
				case OidSysName:
					pdus = append(pdus, gosnmp.SnmpPDU{Name: OidSysName, Type: gosnmp.OctetString, Value: []byte("router-lldp")})
				case OidSysDescr:
					pdus = append(pdus, gosnmp.SnmpPDU{Name: OidSysDescr, Type: gosnmp.OctetString, Value: []byte("RouterOS RB5009")})
				case OidSysObjectID:
					pdus = append(pdus, gosnmp.SnmpPDU{Name: OidSysObjectID, Type: gosnmp.ObjectIdentifier, Value: "1.3.6.1.4.1.14988.1"})
				}
			}
			return pdus, nil
		},
		BulkWalkFunc: func(rootOid string) ([]gosnmp.SnmpPDU, error) {
			switch rootOid {
			case OidIfDescr:
				return []gosnmp.SnmpPDU{
					{Name: OidIfDescr + ".5", Type: gosnmp.OctetString, Value: []byte("ether5-descr")},
				}, nil
			case OidIfOperStatus:
				return []gosnmp.SnmpPDU{
					{Name: OidIfOperStatus + ".5", Type: gosnmp.Integer, Value: 1},
				}, nil
			case OidIfName:
				return []gosnmp.SnmpPDU{
					{Name: OidIfName + ".5", Type: gosnmp.OctetString, Value: []byte("ether5")},
				}, nil
			case OidLLDPLocPortIfIndex:
				// lldpPortNum 3 maps to ifIndex 5
				return []gosnmp.SnmpPDU{
					{Name: OidLLDPLocPortIfIndex + ".3", Type: gosnmp.Integer, Value: 5},
				}, nil
			case OidLLDPRemChassisId:
				// Index: timeMark=0, localPortNum=3, remoteIndex=1 => "0.3.1"
				return []gosnmp.SnmpPDU{
					{Name: OidLLDPRemChassisId + ".0.3.1", Type: gosnmp.OctetString, Value: []byte("AA:BB:CC:DD:EE:FF")},
				}, nil
			case OidLLDPRemPortId:
				return []gosnmp.SnmpPDU{
					{Name: OidLLDPRemPortId + ".0.3.1", Type: gosnmp.OctetString, Value: []byte("eth0")},
				}, nil
			case OidLLDPRemSysName:
				return []gosnmp.SnmpPDU{
					{Name: OidLLDPRemSysName + ".0.3.1", Type: gosnmp.OctetString, Value: []byte("neighbor-a")},
				}, nil
			}
			return nil, nil
		},
	}

	res, err := DiscoverDevice(mock, reg)
	if err != nil {
		t.Fatalf("DiscoverDevice returned error: %v", err)
	}

	var lldpNeighbors []NeighborInfo
	for _, n := range res.Neighbors {
		if n.Protocol == domain.DiscoveryProtocolLLDP {
			lldpNeighbors = append(lldpNeighbors, n)
		}
	}
	if len(lldpNeighbors) != 1 {
		t.Fatalf("expected 1 LLDP neighbor, got %d", len(lldpNeighbors))
	}

	nbr := lldpNeighbors[0]
	if nbr.LocalIfName != "ether5" {
		t.Errorf("expected LocalIfName 'ether5' via lldpLocPortIfIndex two-step lookup, got %q", nbr.LocalIfName)
	}
	if nbr.LocalIfIndex != 5 {
		t.Errorf("expected LocalIfIndex 5, got %d", nbr.LocalIfIndex)
	}
}

// TestDiscoverDevice_LLDPLocPortIfIndex_Fallback verifies that when lldpLocPortIfIndex
// returns empty, the code falls back to treating lldpPortNum directly as ifIndex.
func TestDiscoverDevice_LLDPLocPortIfIndex_Fallback(t *testing.T) {
	reg := testDiscoveryRegistry(t)
	mock := &MockClient{
		GetFunc: func(oids []string) ([]gosnmp.SnmpPDU, error) {
			var pdus []gosnmp.SnmpPDU
			for _, oid := range oids {
				switch oid {
				case OidSysName:
					pdus = append(pdus, gosnmp.SnmpPDU{Name: OidSysName, Type: gosnmp.OctetString, Value: []byte("router-fallback")})
				case OidSysDescr:
					pdus = append(pdus, gosnmp.SnmpPDU{Name: OidSysDescr, Type: gosnmp.OctetString, Value: []byte("RouterOS RB4011")})
				case OidSysObjectID:
					pdus = append(pdus, gosnmp.SnmpPDU{Name: OidSysObjectID, Type: gosnmp.ObjectIdentifier, Value: "1.3.6.1.4.1.14988.1"})
				}
			}
			return pdus, nil
		},
		BulkWalkFunc: func(rootOid string) ([]gosnmp.SnmpPDU, error) {
			switch rootOid {
			case OidIfDescr:
				return []gosnmp.SnmpPDU{
					{Name: OidIfDescr + ".1", Type: gosnmp.OctetString, Value: []byte("eth1-descr")},
				}, nil
			case OidIfOperStatus:
				return []gosnmp.SnmpPDU{
					{Name: OidIfOperStatus + ".1", Type: gosnmp.Integer, Value: 1},
				}, nil
			case OidIfName:
				return []gosnmp.SnmpPDU{
					{Name: OidIfName + ".1", Type: gosnmp.OctetString, Value: []byte("eth1")},
				}, nil
			case OidLLDPLocPortIfIndex:
				// Empty — device does not support lldpLocPortIfIndex
				return nil, nil
			case OidLLDPRemChassisId:
				// Index: timeMark=0, localPortNum=1, remoteIndex=1 => "0.1.1"
				// lldpPortNum=1 happens to equal ifIndex=1 on this device
				return []gosnmp.SnmpPDU{
					{Name: OidLLDPRemChassisId + ".0.1.1", Type: gosnmp.OctetString, Value: []byte("11:22:33:44:55:66")},
				}, nil
			case OidLLDPRemPortId:
				return []gosnmp.SnmpPDU{
					{Name: OidLLDPRemPortId + ".0.1.1", Type: gosnmp.OctetString, Value: []byte("eth0")},
				}, nil
			case OidLLDPRemSysName:
				return []gosnmp.SnmpPDU{
					{Name: OidLLDPRemSysName + ".0.1.1", Type: gosnmp.OctetString, Value: []byte("neighbor-b")},
				}, nil
			}
			return nil, nil
		},
	}

	res, err := DiscoverDevice(mock, reg)
	if err != nil {
		t.Fatalf("DiscoverDevice returned error: %v", err)
	}

	var lldpNeighbors []NeighborInfo
	for _, n := range res.Neighbors {
		if n.Protocol == domain.DiscoveryProtocolLLDP {
			lldpNeighbors = append(lldpNeighbors, n)
		}
	}
	if len(lldpNeighbors) != 1 {
		t.Fatalf("expected 1 LLDP neighbor, got %d", len(lldpNeighbors))
	}

	nbr := lldpNeighbors[0]
	// Fallback: lldpPortNum=1 used directly as ifIndex=1 => "eth1"
	if nbr.LocalIfName != "eth1" {
		t.Errorf("expected LocalIfName 'eth1' via fallback lookup, got %q", nbr.LocalIfName)
	}
}

// TestDiscoverDevice_LLDPPartialNeighborData verifies that a neighbor with a
// malformed LLDP index (no dot — cannot parse localPortNum) results in
// LocalIfName="" without crashing, while a valid neighbor is still discovered.
func TestDiscoverDevice_LLDPPartialNeighborData(t *testing.T) {
	reg := testDiscoveryRegistry(t)
	mock := &MockClient{
		GetFunc: func(oids []string) ([]gosnmp.SnmpPDU, error) {
			var pdus []gosnmp.SnmpPDU
			for _, oid := range oids {
				switch oid {
				case OidSysName:
					pdus = append(pdus, gosnmp.SnmpPDU{Name: OidSysName, Type: gosnmp.OctetString, Value: []byte("router-partial")})
				case OidSysDescr:
					pdus = append(pdus, gosnmp.SnmpPDU{Name: OidSysDescr, Type: gosnmp.OctetString, Value: []byte("RouterOS")})
				case OidSysObjectID:
					pdus = append(pdus, gosnmp.SnmpPDU{Name: OidSysObjectID, Type: gosnmp.ObjectIdentifier, Value: "1.3.6.1.4.1.14988.1"})
				}
			}
			return pdus, nil
		},
		BulkWalkFunc: func(rootOid string) ([]gosnmp.SnmpPDU, error) {
			switch rootOid {
			case OidIfDescr:
				return []gosnmp.SnmpPDU{
					{Name: OidIfDescr + ".1", Type: gosnmp.OctetString, Value: []byte("ether1")},
				}, nil
			case OidIfName:
				return []gosnmp.SnmpPDU{
					{Name: OidIfName + ".1", Type: gosnmp.OctetString, Value: []byte("ether1")},
				}, nil
			case OidLLDPLocPortIfIndex:
				return nil, nil
			case OidLLDPRemChassisId:
				return []gosnmp.SnmpPDU{
					// Valid neighbor: index "0.1.1"
					{Name: OidLLDPRemChassisId + ".0.1.1", Type: gosnmp.OctetString, Value: []byte("AA:AA:AA:AA:AA:01")},
					// Malformed neighbor: single-component index (no dot — cannot split to get localPortNum)
					{Name: OidLLDPRemChassisId + ".99", Type: gosnmp.OctetString, Value: []byte("BB:BB:BB:BB:BB:02")},
				}, nil
			case OidLLDPRemPortId:
				return []gosnmp.SnmpPDU{
					{Name: OidLLDPRemPortId + ".0.1.1", Type: gosnmp.OctetString, Value: []byte("eth0")},
					{Name: OidLLDPRemPortId + ".99", Type: gosnmp.OctetString, Value: []byte("eth1")},
				}, nil
			case OidLLDPRemSysName:
				return []gosnmp.SnmpPDU{
					{Name: OidLLDPRemSysName + ".0.1.1", Type: gosnmp.OctetString, Value: []byte("valid-neighbor")},
					{Name: OidLLDPRemSysName + ".99", Type: gosnmp.OctetString, Value: []byte("malformed-neighbor")},
				}, nil
			}
			return nil, nil
		},
	}

	res, err := DiscoverDevice(mock, reg)
	if err != nil {
		t.Fatalf("DiscoverDevice should not return error for partial LLDP data, got: %v", err)
	}

	var lldpNeighbors []NeighborInfo
	for _, n := range res.Neighbors {
		if n.Protocol == domain.DiscoveryProtocolLLDP {
			lldpNeighbors = append(lldpNeighbors, n)
		}
	}

	if len(lldpNeighbors) != 2 {
		t.Fatalf("expected 2 LLDP neighbors (valid + malformed), got %d", len(lldpNeighbors))
	}

	// Find the valid neighbor and verify LocalIfName is populated
	validFound := false
	malformedFound := false
	for _, n := range lldpNeighbors {
		switch n.RemoteChassisID {
		case "AA:AA:AA:AA:AA:01":
			validFound = true
			if n.LocalIfName != "ether1" {
				t.Errorf("valid neighbor: expected LocalIfName 'ether1', got %q", n.LocalIfName)
			}
		case "BB:BB:BB:BB:BB:02":
			malformedFound = true
			if n.LocalIfName != "" {
				t.Errorf("malformed neighbor: expected empty LocalIfName, got %q", n.LocalIfName)
			}
		}
	}
	if !validFound {
		t.Error("valid neighbor (AA:AA:AA:AA:AA:01) not found in results")
	}
	if !malformedFound {
		t.Error("malformed neighbor (BB:BB:BB:BB:BB:02) not found in results")
	}
}

type streamingBenchmarkClient struct {
	walks map[string][]gosnmp.SnmpPDU
}

func newStreamingBenchmarkClient(rows int) *streamingBenchmarkClient {
	client := &streamingBenchmarkClient{walks: make(map[string][]gosnmp.SnmpPDU)}
	for _, oid := range []string{
		OidIfDescr,
		OidIfSpeed,
		OidIfAdminStatus,
		OidIfOperStatus,
		OidIfName,
		OidIfHighSpeed,
		OidIfHCInOctets,
		OidIfHCOutOctets,
	} {
		client.walks[oid] = make([]gosnmp.SnmpPDU, 0, rows)
	}

	for i := 1; i <= rows; i++ {
		suffix := "." + strconv.Itoa(i)
		ifName := "if" + strconv.Itoa(i)
		client.walks[OidIfDescr] = append(client.walks[OidIfDescr], gosnmp.SnmpPDU{Name: OidIfDescr + suffix, Type: gosnmp.OctetString, Value: []byte(ifName)})
		client.walks[OidIfSpeed] = append(client.walks[OidIfSpeed], gosnmp.SnmpPDU{Name: OidIfSpeed + suffix, Type: gosnmp.Gauge32, Value: uint32(1_000_000_000)})
		client.walks[OidIfAdminStatus] = append(client.walks[OidIfAdminStatus], gosnmp.SnmpPDU{Name: OidIfAdminStatus + suffix, Type: gosnmp.Integer, Value: 1})
		client.walks[OidIfOperStatus] = append(client.walks[OidIfOperStatus], gosnmp.SnmpPDU{Name: OidIfOperStatus + suffix, Type: gosnmp.Integer, Value: 1})
		client.walks[OidIfName] = append(client.walks[OidIfName], gosnmp.SnmpPDU{Name: OidIfName + suffix, Type: gosnmp.OctetString, Value: []byte(ifName)})
		client.walks[OidIfHighSpeed] = append(client.walks[OidIfHighSpeed], gosnmp.SnmpPDU{Name: OidIfHighSpeed + suffix, Type: gosnmp.Gauge32, Value: uint32(1000)})
		client.walks[OidIfHCInOctets] = append(client.walks[OidIfHCInOctets], gosnmp.SnmpPDU{Name: OidIfHCInOctets + suffix, Type: gosnmp.Counter64, Value: uint64(i * 1000)})
		client.walks[OidIfHCOutOctets] = append(client.walks[OidIfHCOutOctets], gosnmp.SnmpPDU{Name: OidIfHCOutOctets + suffix, Type: gosnmp.Counter64, Value: uint64(i * 2000)})
	}
	return client
}

func (c *streamingBenchmarkClient) Get(oids []string) ([]gosnmp.SnmpPDU, error) {
	pdus := make([]gosnmp.SnmpPDU, 0, len(oids))
	for _, oid := range oids {
		if oid == OidSysUpTime {
			pdus = append(pdus, gosnmp.SnmpPDU{Name: OidSysUpTime, Type: gosnmp.TimeTicks, Value: uint32(123456)})
		}
	}
	return pdus, nil
}

func (c *streamingBenchmarkClient) BulkWalk(rootOID string) ([]gosnmp.SnmpPDU, error) {
	return c.walks[rootOID], nil
}

func (c *streamingBenchmarkClient) BulkWalkEach(rootOID string, visit func(gosnmp.SnmpPDU) error) error {
	for _, pdu := range c.walks[rootOID] {
		if err := visit(pdu); err != nil {
			return err
		}
	}
	return nil
}

func benchmarkInterfaces(rows int) []domain.Interface {
	interfaces := make([]domain.Interface, 0, rows)
	for i := 1; i <= rows; i++ {
		interfaces = append(interfaces, domain.Interface{
			IfIndex: i,
			IfName:  "if" + strconv.Itoa(i),
		})
	}
	return interfaces
}

func BenchmarkPollInterfaceCountersWithInterfacesStreaming(b *testing.B) {
	client := newStreamingBenchmarkClient(5000)
	interfaces := benchmarkInterfaces(5000)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		counters := PollInterfaceCountersWithInterfaces(client, interfaces)
		if len(counters) != len(interfaces) {
			b.Fatalf("counters = %d, want %d", len(counters), len(interfaces))
		}
	}
}

func BenchmarkPollOperationalStatusStreaming(b *testing.B) {
	client := newStreamingBenchmarkClient(5000)
	interfaces := benchmarkInterfaces(5000)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, statuses, err := PollOperationalStatusWithInterfaces(client, vendor.OperationalOIDs{}, interfaces)
		if err != nil {
			b.Fatalf("PollOperationalStatusWithInterfaces() error = %v", err)
		}
		if len(statuses) != len(interfaces) {
			b.Fatalf("statuses = %d, want %d", len(statuses), len(interfaces))
		}
	}
}

func BenchmarkDiscoverInterfacesStreamingLargeTable(b *testing.B) {
	client := newStreamingBenchmarkClient(5000)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		interfaces := discoverInterfaces(client)
		if len(interfaces) != 5000 {
			b.Fatalf("interfaces = %d, want 5000", len(interfaces))
		}
	}
}

func TestPollDeviceHealthMetricsDetailed_RouterOSV6ScalarsAndAbsentValues(t *testing.T) {
	t.Parallel()

	registry, err := vendor.LoadRegistryFromEmbedded()
	if err != nil {
		t.Fatalf("LoadRegistryFromEmbedded() error = %v", err)
	}
	mikrotikOIDs := registry.ResolvePerformanceOIDs("mikrotik")

	tests := []struct {
		name        string
		tempPDU     gosnmp.SnmpPDU
		voltagePDU  gosnmp.SnmpPDU
		wantTemp    *float64
		wantVoltage *float64
	}{
		{
			name:        "sub-zero temperature and positive voltage",
			tempPDU:     gosnmp.SnmpPDU{Name: mikrotikOIDs.TemperatureOID, Type: gosnmp.Integer, Value: -155},
			voltagePDU:  gosnmp.SnmpPDU{Name: mikrotikOIDs.VoltageOID, Type: gosnmp.Integer, Value: 243},
			wantTemp:    float64Ptr(-15.5),
			wantVoltage: float64Ptr(24.3),
		},
		{
			name:        "zero celsius preserved while zero voltage skipped",
			tempPDU:     gosnmp.SnmpPDU{Name: mikrotikOIDs.TemperatureOID, Type: gosnmp.Integer, Value: 0},
			voltagePDU:  gosnmp.SnmpPDU{Name: mikrotikOIDs.VoltageOID, Type: gosnmp.Integer, Value: 0},
			wantTemp:    float64Ptr(0.0),
			wantVoltage: nil,
		},
		{
			name:        "absent scalar PDUs ignored",
			tempPDU:     gosnmp.SnmpPDU{Name: mikrotikOIDs.TemperatureOID, Type: gosnmp.NoSuchObject, Value: nil},
			voltagePDU:  gosnmp.SnmpPDU{Name: mikrotikOIDs.VoltageOID, Type: gosnmp.NoSuchInstance, Value: nil},
			wantTemp:    nil,
			wantVoltage: nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var walked []string
			client := &MockClient{
				GetFunc: func(oids []string) ([]gosnmp.SnmpPDU, error) {
					var pdus []gosnmp.SnmpPDU
					for _, oid := range oids {
						switch oid {
						case mikrotikOIDs.TemperatureOID:
							pdus = append(pdus, tt.tempPDU)
						case mikrotikOIDs.VoltageOID:
							pdus = append(pdus, tt.voltagePDU)
						}
					}
					return pdus, nil
				},
				BulkWalkFunc: func(rootOid string) ([]gosnmp.SnmpPDU, error) {
					walked = append(walked, rootOid)
					return nil, nil
				},
			}

			got := PollDeviceHealthMetricsDetailed(client, mikrotikOIDs)
			assertOptionalFloatEqual(t, got.TempCelsius, tt.wantTemp, "TempCelsius")
			assertOptionalFloatEqual(t, got.VoltageVolts, tt.wantVoltage, "VoltageVolts")
			// When both v6 scalars succeed, v7 mtxrGaugeTable must not be walked.
			if tt.wantTemp != nil && tt.wantVoltage != nil {
				if walkedRoot(walked, mikrotikOIDs.GaugeTableNameOID) {
					t.Fatalf("unexpected mtxrGaugeTable walk when v6 scalars succeeded: %v", walked)
				}
			}
		})
	}
}

func TestPollDeviceHealthMetricsDetailed_RouterOSV7GaugeTableAllUnitsAndVoltagePreference(t *testing.T) {
	t.Parallel()

	registry, err := vendor.LoadRegistryFromEmbedded()
	if err != nil {
		t.Fatalf("LoadRegistryFromEmbedded() error = %v", err)
	}
	mikrotikOIDs := registry.ResolvePerformanceOIDs("mikrotik")

	client := &MockClient{
		GetFunc: func(oids []string) ([]gosnmp.SnmpPDU, error) {
			// Simulate RouterOS v7 returning NoSuchObject for legacy v6 scalars.
			var pdus []gosnmp.SnmpPDU
			for _, oid := range oids {
				pdus = append(pdus, gosnmp.SnmpPDU{Name: oid, Type: gosnmp.NoSuchObject})
			}
			return pdus, nil
		},
		BulkWalkFunc: func(rootOid string) ([]gosnmp.SnmpPDU, error) {
			switch rootOid {
			case mikrotikOIDs.GaugeTableNameOID:
				return []gosnmp.SnmpPDU{
					{Name: mikrotikOIDs.GaugeTableNameOID + ".1", Type: gosnmp.OctetString, Value: []byte("cpu-temperature")},
					{Name: mikrotikOIDs.GaugeTableNameOID + ".2", Type: gosnmp.OctetString, Value: []byte("fan1-speed")},
					{Name: mikrotikOIDs.GaugeTableNameOID + ".3", Type: gosnmp.OctetString, Value: []byte("psu2-voltage")},
					{Name: mikrotikOIDs.GaugeTableNameOID + ".4", Type: gosnmp.OctetString, Value: []byte("voltage")},
					{Name: mikrotikOIDs.GaugeTableNameOID + ".5", Type: gosnmp.OctetString, Value: []byte("psu1-voltage")},
					{Name: mikrotikOIDs.GaugeTableNameOID + ".6", Type: gosnmp.OctetString, Value: []byte("current")},
					{Name: mikrotikOIDs.GaugeTableNameOID + ".7", Type: gosnmp.OctetString, Value: []byte("power-consumption")},
					{Name: mikrotikOIDs.GaugeTableNameOID + ".8", Type: gosnmp.OctetString, Value: []byte("psu1-state")},
					{Name: mikrotikOIDs.GaugeTableNameOID + ".9", Type: gosnmp.OctetString, Value: []byte("unknown-unit")},
					{Name: mikrotikOIDs.GaugeTableNameOID + ".10", Type: gosnmp.NoSuchObject, Value: nil},
					{Name: mikrotikOIDs.GaugeTableNameOID + ".11", Type: gosnmp.OctetString, Value: []byte("board-temperature")},
				}, nil
			case mikrotikOIDs.GaugeTableValueOID:
				return []gosnmp.SnmpPDU{
					{Name: mikrotikOIDs.GaugeTableValueOID + ".1", Type: gosnmp.Integer, Value: 48},
					{Name: mikrotikOIDs.GaugeTableValueOID + ".2", Type: gosnmp.Integer, Value: 3200},
					{Name: mikrotikOIDs.GaugeTableValueOID + ".3", Type: gosnmp.Integer, Value: 0},
					{Name: mikrotikOIDs.GaugeTableValueOID + ".4", Type: gosnmp.Integer, Value: 243},
					{Name: mikrotikOIDs.GaugeTableValueOID + ".5", Type: gosnmp.Integer, Value: 481},
					{Name: mikrotikOIDs.GaugeTableValueOID + ".6", Type: gosnmp.Integer, Value: 15},
					{Name: mikrotikOIDs.GaugeTableValueOID + ".7", Type: gosnmp.Integer, Value: 365},
					{Name: mikrotikOIDs.GaugeTableValueOID + ".8", Type: gosnmp.Integer, Value: 1},
					{Name: mikrotikOIDs.GaugeTableValueOID + ".9", Type: gosnmp.Integer, Value: 99},
					{Name: mikrotikOIDs.GaugeTableValueOID + ".11", Type: gosnmp.Integer, Value: -5},
				}, nil
			case mikrotikOIDs.GaugeTableUnitOID:
				return []gosnmp.SnmpPDU{
					{Name: mikrotikOIDs.GaugeTableUnitOID + ".1", Type: gosnmp.Integer, Value: 1},  // celsius
					{Name: mikrotikOIDs.GaugeTableUnitOID + ".2", Type: gosnmp.Integer, Value: 2},  // rpm
					{Name: mikrotikOIDs.GaugeTableUnitOID + ".3", Type: gosnmp.Integer, Value: 3},  // dV
					{Name: mikrotikOIDs.GaugeTableUnitOID + ".4", Type: gosnmp.Integer, Value: 3},  // dV
					{Name: mikrotikOIDs.GaugeTableUnitOID + ".5", Type: gosnmp.Integer, Value: 3},  // dV
					{Name: mikrotikOIDs.GaugeTableUnitOID + ".6", Type: gosnmp.Integer, Value: 4},  // dA
					{Name: mikrotikOIDs.GaugeTableUnitOID + ".7", Type: gosnmp.Integer, Value: 5},  // dW
					{Name: mikrotikOIDs.GaugeTableUnitOID + ".8", Type: gosnmp.Integer, Value: 6},  // status
					{Name: mikrotikOIDs.GaugeTableUnitOID + ".9", Type: gosnmp.Integer, Value: 99}, // unknown
					{Name: mikrotikOIDs.GaugeTableUnitOID + ".11", Type: gosnmp.Integer, Value: 1}, // celsius
				}, nil
			default:
				return nil, nil
			}
		},
	}

	got := PollDeviceHealthMetricsDetailed(client, mikrotikOIDs)

	wantSensors := []domain.DeviceSensor{
		{Name: "cpu-temperature", Unit: "celsius", Value: 48},
		{Name: "fan1-speed", Unit: "rpm", Value: 3200},
		{Name: "psu2-voltage", Unit: "volts", Value: 0},
		{Name: "voltage", Unit: "volts", Value: 24.3},
		{Name: "psu1-voltage", Unit: "volts", Value: 48.1},
		{Name: "current", Unit: "amps", Value: 1.5},
		{Name: "power-consumption", Unit: "watts", Value: 36.5},
		{Name: "psu1-state", Unit: "status", Value: 1},
		{Name: "board-temperature", Unit: "celsius", Value: -5},
	}
	if len(got.Sensors) != len(wantSensors) {
		t.Fatalf("Sensors len = %d, want %d: %#v", len(got.Sensors), len(wantSensors), got.Sensors)
	}
	for i, want := range wantSensors {
		if got.Sensors[i].Name != want.Name || got.Sensors[i].Unit != want.Unit || math.Abs(got.Sensors[i].Value-want.Value) > 1e-9 {
			t.Fatalf("Sensors[%d] = %#v, want %#v", i, got.Sensors[i], want)
		}
	}
	assertOptionalFloatEqual(t, got.TempCelsius, float64Ptr(48), "TempCelsius")
	// Named "voltage" (24.3V) must win over psu2-voltage=0 and even higher psu1-voltage (48.1V).
	assertOptionalFloatEqual(t, got.VoltageVolts, float64Ptr(24.3), "VoltageVolts")
}

func TestPollDeviceHealthMetricsDetailed_GaugeTableEarlyExitWhenNameWalkEmpty(t *testing.T) {
	t.Parallel()

	registry, err := vendor.LoadRegistryFromEmbedded()
	if err != nil {
		t.Fatalf("LoadRegistryFromEmbedded() error = %v", err)
	}
	mikrotikOIDs := registry.ResolvePerformanceOIDs("mikrotik")

	var walked []string
	client := &MockClient{
		BulkWalkFunc: func(rootOid string) ([]gosnmp.SnmpPDU, error) {
			walked = append(walked, rootOid)
			return nil, nil
		},
	}

	got := PollDeviceHealthMetricsDetailed(client, mikrotikOIDs)
	if len(got.Sensors) != 0 {
		t.Fatalf("Sensors = %#v, want empty", got.Sensors)
	}
	if !walkedRoot(walked, mikrotikOIDs.GaugeTableNameOID) {
		t.Fatalf("expected gauge table name walk, got %v", walked)
	}
	for _, root := range []string{mikrotikOIDs.GaugeTableValueOID, mikrotikOIDs.GaugeTableUnitOID} {
		if walkedRoot(walked, root) {
			t.Fatalf("expected early exit without walking %s, got %v", root, walked)
		}
	}
}

func TestPreferredVoltageSensor_FallbackIgnoresZero(t *testing.T) {
	t.Parallel()

	got := preferredVoltageSensor([]domain.DeviceSensor{
		{Name: "psu2-voltage", Unit: "volts", Value: 0},
		{Name: "psu1-voltage", Unit: "volts", Value: 12.1},
		{Name: "aux-voltage", Unit: "volts", Value: 24.5},
	})
	assertOptionalFloatEqual(t, got, float64Ptr(24.5), "preferredVoltageSensor")

	onlyZero := preferredVoltageSensor([]domain.DeviceSensor{
		{Name: "voltage", Unit: "volts", Value: 0},
	})
	assertOptionalFloatEqual(t, onlyZero, nil, "preferredVoltageSensor(onlyZero)")
}

func TestPollDeviceHealthMetricsDetailed_EntitySensorSignedNegativeFallback(t *testing.T) {
	t.Parallel()

	client := &MockClient{
		BulkWalkFunc: func(rootOid string) ([]gosnmp.SnmpPDU, error) {
			switch rootOid {
			case OidEntPhySensorType:
				return []gosnmp.SnmpPDU{
					{Name: OidEntPhySensorType + ".1", Type: gosnmp.Integer, Value: 8}, // celsius
					{Name: OidEntPhySensorType + ".2", Type: gosnmp.Integer, Value: 8}, // celsius
					{Name: OidEntPhySensorType + ".3", Type: gosnmp.Integer, Value: 7}, // rpm (ignored)
				}, nil
			case OidEntPhySensorValue:
				return []gosnmp.SnmpPDU{
					{Name: OidEntPhySensorValue + ".1", Type: gosnmp.Integer, Value: -22},
					{Name: OidEntPhySensorValue + ".2", Type: gosnmp.Integer, Value: -12},
					{Name: OidEntPhySensorValue + ".3", Type: gosnmp.Integer, Value: 5000},
				}, nil
			default:
				return nil, nil
			}
		},
	}

	got := PollDeviceHealthMetricsDetailed(client, vendor.PerformanceOIDs{})
	assertOptionalFloatEqual(t, got.TempCelsius, float64Ptr(-12), "TempCelsius")
}

func TestPollVendorInterfaceStats_ParsesCountersAndEarlyExitsWhenNameEmpty(t *testing.T) {
	t.Parallel()

	registry, err := vendor.LoadRegistryFromEmbedded()
	if err != nil {
		t.Fatalf("LoadRegistryFromEmbedded() error = %v", err)
	}
	mikrotikOIDs := registry.ResolvePerformanceOIDs("mikrotik")

	t.Run("parses link downs and rx/tx FCS errors", func(t *testing.T) {
		client := &MockClient{
			BulkWalkFunc: func(rootOid string) ([]gosnmp.SnmpPDU, error) {
				switch rootOid {
				case mikrotikOIDs.InterfaceStatsNameOID:
					return []gosnmp.SnmpPDU{
						{Name: mikrotikOIDs.InterfaceStatsNameOID + ".1", Type: gosnmp.OctetString, Value: []byte("ether1")},
						{Name: mikrotikOIDs.InterfaceStatsNameOID + ".2", Type: gosnmp.OctetString, Value: []byte("ether2")},
						{Name: mikrotikOIDs.InterfaceStatsNameOID + ".3", Type: gosnmp.NoSuchObject, Value: nil},
					}, nil
				case mikrotikOIDs.InterfaceStatsLinkDownsOID:
					return []gosnmp.SnmpPDU{
						{Name: mikrotikOIDs.InterfaceStatsLinkDownsOID + ".1", Type: gosnmp.Counter32, Value: uint32(7)},
					}, nil
				case mikrotikOIDs.InterfaceStatsRxFCSErrorOID:
					return []gosnmp.SnmpPDU{
						{Name: mikrotikOIDs.InterfaceStatsRxFCSErrorOID + ".1", Type: gosnmp.Counter64, Value: uint64(11)},
					}, nil
				case mikrotikOIDs.InterfaceStatsTxFCSErrorOID:
					return []gosnmp.SnmpPDU{
						{Name: mikrotikOIDs.InterfaceStatsTxFCSErrorOID + ".1", Type: gosnmp.Counter64, Value: uint64(3)},
					}, nil
				default:
					return nil, nil
				}
			},
		}

		got := PollVendorInterfaceStats(client, mikrotikOIDs)
		if len(got) != 1 {
			t.Fatalf("stats len = %d, want 1 (ether2 has no stats, .3 absent): %#v", len(got), got)
		}
		if got[0].IfName != "ether1" {
			t.Fatalf("IfName = %q, want ether1", got[0].IfName)
		}
		assertOptionalUint64Equal(t, got[0].LinkDowns, 7, "LinkDowns")
		assertOptionalUint64Equal(t, got[0].RxFCSError, 11, "RxFCSError")
		assertOptionalUint64Equal(t, got[0].TxFCSError, 3, "TxFCSError")
	})

	t.Run("early exit when name walk empty", func(t *testing.T) {
		var walked []string
		client := &MockClient{
			BulkWalkFunc: func(rootOid string) ([]gosnmp.SnmpPDU, error) {
				walked = append(walked, rootOid)
				return nil, nil
			},
		}

		got := PollVendorInterfaceStats(client, mikrotikOIDs)
		if got != nil {
			t.Fatalf("stats = %#v, want nil", got)
		}
		if !slices.Equal(walked, []string{mikrotikOIDs.InterfaceStatsNameOID}) {
			t.Fatalf("walked = %v, want only name column %s", walked, mikrotikOIDs.InterfaceStatsNameOID)
		}
	})
}

func TestPollUptimeSecs_PrefersHrSystemUptimeAndHandlesSNMPv1NoSuchName(t *testing.T) {
	t.Parallel()

	t.Run("prefers hrSystemUptime from single batched GET", func(t *testing.T) {
		var batches [][]string
		client := &MockClient{
			GetFunc: func(oids []string) ([]gosnmp.SnmpPDU, error) {
				batches = append(batches, append([]string(nil), oids...))
				return []gosnmp.SnmpPDU{
					{Name: "1.3.6.1.2.1.25.1.1.0", Type: gosnmp.TimeTicks, Value: uint32(50000)},
					{Name: OidSysUpTime, Type: gosnmp.TimeTicks, Value: uint32(12000)},
				}, nil
			},
		}

		got, err := pollUptimeSecs(client, OidHrSystemUptime, OidSysUpTime)
		if err != nil {
			t.Fatalf("pollUptimeSecs() error = %v", err)
		}
		if len(batches) != 1 || !slices.Equal(batches[0], []string{OidHrSystemUptime, OidSysUpTime}) {
			t.Fatalf("Get batches = %v, want single [%s %s] batch", batches, OidHrSystemUptime, OidSysUpTime)
		}
		assertOptionalFloatEqual(t, got, float64Ptr(500), "uptimeSecs")
	})

	t.Run("falls back to sysUpTime when hrSystemUptime absent", func(t *testing.T) {
		client := &MockClient{
			GetFunc: func(oids []string) ([]gosnmp.SnmpPDU, error) {
				return []gosnmp.SnmpPDU{
					{Name: OidHrSystemUptime, Type: gosnmp.NoSuchObject},
					{Name: OidSysUpTime, Type: gosnmp.TimeTicks, Value: uint32(12300)},
				}, nil
			},
		}

		got, err := pollUptimeSecs(client, OidHrSystemUptime, OidSysUpTime)
		if err != nil {
			t.Fatalf("pollUptimeSecs() error = %v", err)
		}
		assertOptionalFloatEqual(t, got, float64Ptr(123), "uptimeSecs")
	})

	t.Run("retries sysUpTime alone on SNMPv1 noSuchName", func(t *testing.T) {
		var batches [][]string
		client := &MockClient{
			GetFunc: func(oids []string) ([]gosnmp.SnmpPDU, error) {
				batches = append(batches, append([]string(nil), oids...))
				if len(oids) == 2 {
					return nil, assertiveError("SNMPv1 error: noSuchName")
				}
				return []gosnmp.SnmpPDU{
					{Name: OidSysUpTime, Type: gosnmp.TimeTicks, Value: uint32(4500)},
				}, nil
			},
		}

		got, err := pollUptimeSecs(client, OidHrSystemUptime, OidSysUpTime)
		if err != nil {
			t.Fatalf("pollUptimeSecs() error = %v", err)
		}
		if len(batches) != 2 || !slices.Equal(batches[1], []string{OidSysUpTime}) {
			t.Fatalf("Get batches = %v, want fallback retry [%s]", batches, OidSysUpTime)
		}
		assertOptionalFloatEqual(t, got, float64Ptr(45), "uptimeSecs")
	})

	t.Run("does not retry on timeout", func(t *testing.T) {
		var batches [][]string
		client := &MockClient{
			GetFunc: func(oids []string) ([]gosnmp.SnmpPDU, error) {
				batches = append(batches, append([]string(nil), oids...))
				return nil, assertiveError("request timeout")
			},
		}

		got, err := pollUptimeSecs(client, OidHrSystemUptime, OidSysUpTime)
		if err == nil {
			t.Fatal("expected timeout error")
		}
		if got != nil {
			t.Fatalf("uptimeSecs = %v, want nil", *got)
		}
		if len(batches) != 1 {
			t.Fatalf("Get batches = %v, want no retry on timeout", batches)
		}
	})
}

func TestPollOperationalStatusDetailedWithInterfaces_PreservesRFC2863Codes(t *testing.T) {
	t.Parallel()

	client := &MockClient{
		GetFunc: func(oids []string) ([]gosnmp.SnmpPDU, error) {
			return []gosnmp.SnmpPDU{
				{Name: OidSysUpTime, Type: gosnmp.TimeTicks, Value: uint32(1000)},
			}, nil
		},
		BulkWalkFunc: func(rootOid string) ([]gosnmp.SnmpPDU, error) {
			if rootOid != OidIfOperStatus {
				return nil, nil
			}
			return []gosnmp.SnmpPDU{
				{Name: OidIfOperStatus + ".1", Type: gosnmp.Integer, Value: 1},
				{Name: OidIfOperStatus + ".2", Type: gosnmp.Integer, Value: 2},
				{Name: OidIfOperStatus + ".3", Type: gosnmp.Integer, Value: 3},
				{Name: OidIfOperStatus + ".4", Type: gosnmp.Integer, Value: 4},
				{Name: OidIfOperStatus + ".5", Type: gosnmp.Integer, Value: 5},
				{Name: OidIfOperStatus + ".6", Type: gosnmp.Integer, Value: 6},
				{Name: OidIfOperStatus + ".7", Type: gosnmp.Integer, Value: 7},
				{Name: OidIfOperStatus + ".8", Type: gosnmp.Integer, Value: 99},
			}, nil
		},
	}

	interfaces := []domain.Interface{
		{IfIndex: 1, IfName: "if1"},
		{IfIndex: 2, IfName: "if2"},
		{IfIndex: 3, IfName: "if3"},
		{IfIndex: 4, IfName: "if4"},
		{IfIndex: 5, IfName: "if5"},
		{IfIndex: 6, IfName: "if6"},
		{IfIndex: 7, IfName: "if7"},
		{IfIndex: 8, IfName: "if8"},
	}

	uptime, detailed, err := PollOperationalStatusDetailedWithInterfaces(client, vendor.OperationalOIDs{}, interfaces)
	if err != nil {
		t.Fatalf("PollOperationalStatusDetailedWithInterfaces() error = %v", err)
	}
	assertOptionalFloatEqual(t, uptime, float64Ptr(10), "uptime")

	want := map[string]InterfaceOperStatus{
		"if1": {Status: "up", Code: 1},
		"if2": {Status: "down", Code: 2},
		"if3": {Status: "testing", Code: 3},
		"if4": {Status: "unknown", Code: 4},
		"if5": {Status: "unknown", Code: 5},
		"if6": {Status: "unknown", Code: 6},
		"if7": {Status: "unknown", Code: 7},
		"if8": {Status: "unknown", Code: 0},
	}
	for name, wantEntry := range want {
		if got := detailed[name]; got != wantEntry {
			t.Errorf("detailed[%s] = %+v, want %+v", name, got, wantEntry)
		}
	}

	_, legacy, err := PollOperationalStatusWithInterfaces(client, vendor.OperationalOIDs{}, interfaces)
	if err != nil {
		t.Fatalf("PollOperationalStatusWithInterfaces() error = %v", err)
	}
	for name, wantEntry := range want {
		if got := legacy[name]; got != wantEntry.Status {
			t.Errorf("legacy[%s] = %q, want %q", name, got, wantEntry.Status)
		}
	}
}

func TestDiscoverInterfaces_PopulatesIfTypeAndIgnoresInvalidValues(t *testing.T) {
	t.Parallel()

	client := &MockClient{
		BulkWalkFunc: func(rootOid string) ([]gosnmp.SnmpPDU, error) {
			switch rootOid {
			case OidIfDescr:
				return []gosnmp.SnmpPDU{
					{Name: OidIfDescr + ".1", Type: gosnmp.OctetString, Value: []byte("ether1")},
					{Name: OidIfDescr + ".2", Type: gosnmp.OctetString, Value: []byte("bonding1")},
					{Name: OidIfDescr + ".3", Type: gosnmp.OctetString, Value: []byte("unknown0")},
				}, nil
			case OidIfType:
				return []gosnmp.SnmpPDU{
					{Name: OidIfType + ".1", Type: gosnmp.Integer, Value: 6},
					{Name: OidIfType + ".2", Type: gosnmp.Integer, Value: 161},
					{Name: OidIfType + ".3", Type: gosnmp.Integer, Value: 0},
					{Name: OidIfType + ".4", Type: gosnmp.NoSuchObject, Value: nil},
				}, nil
			default:
				return nil, nil
			}
		},
	}

	interfaces := discoverInterfaces(client)
	byIdx := make(map[int]domain.Interface, len(interfaces))
	for _, iface := range interfaces {
		byIdx[iface.IfIndex] = iface
	}
	if len(byIdx) != 3 {
		t.Fatalf("interfaces = %#v, want 3 valid interfaces (index 4 absent)", byIdx)
	}
	if byIdx[1].IfType != 6 {
		t.Fatalf("if1 IfType = %d, want 6", byIdx[1].IfType)
	}
	if byIdx[2].IfType != 161 {
		t.Fatalf("if2 IfType = %d, want 161", byIdx[2].IfType)
	}
	if byIdx[3].IfType != 0 {
		t.Fatalf("if3 IfType = %d, want 0", byIdx[3].IfType)
	}
}

func float64Ptr(v float64) *float64 {
	return &v
}

func assertOptionalFloatEqual(t *testing.T, got, want *float64, field string) {
	t.Helper()
	if want == nil {
		if got != nil {
			t.Fatalf("%s = %v, want nil", field, *got)
		}
		return
	}
	if got == nil {
		t.Fatalf("%s = nil, want %v", field, *want)
	}
	if math.Abs(*got-*want) > 1e-9 {
		t.Fatalf("%s = %v, want %v", field, *got, *want)
	}
}

func assertOptionalUint64Equal(t *testing.T, got *uint64, want uint64, field string) {
	t.Helper()
	if got == nil {
		t.Fatalf("%s = nil, want %d", field, want)
	}
	if *got != want {
		t.Fatalf("%s = %d, want %d", field, *got, want)
	}
}
