package collector

// This file exercises operational behavior so refactors preserve the documented contract.

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/gosnmp/gosnmp"

	"github.com/lollinoo/theia/internal/domain"
	"github.com/lollinoo/theia/internal/observability"
	"github.com/lollinoo/theia/internal/snmp"
	"github.com/lollinoo/theia/internal/vendor"
)

type scriptedCollectorClient struct {
	getResponses      map[string][]gosnmp.SnmpPDU
	getErrs           map[string]error
	bulkWalkResponses map[string][]gosnmp.SnmpPDU
	bulkWalkErrs      map[string]error
	bulkWalkDelays    map[string]time.Duration
	bulkWalkCalls     []string
	connectErr        error
	connectCalls      int
	closeCalls        int
}

func (c *scriptedCollectorClient) Get(oids []string) ([]gosnmp.SnmpPDU, error) {
	var pdus []gosnmp.SnmpPDU
	for _, oid := range oids {
		if err := c.getErrs[oid]; err != nil {
			return nil, err
		}
		pdus = append(pdus, c.getResponses[oid]...)
	}
	return pdus, nil
}

func (c *scriptedCollectorClient) BulkWalk(rootOID string) ([]gosnmp.SnmpPDU, error) {
	c.bulkWalkCalls = append(c.bulkWalkCalls, rootOID)
	if delay := c.bulkWalkDelays[rootOID]; delay > 0 {
		time.Sleep(delay)
	}
	if err := c.bulkWalkErrs[rootOID]; err != nil {
		return nil, err
	}
	return c.bulkWalkResponses[rootOID], nil
}

func (c *scriptedCollectorClient) Connect() error {
	c.connectCalls++
	return c.connectErr
}

func (c *scriptedCollectorClient) Close() error {
	c.closeCalls++
	return nil
}

type collectorCtorCall struct {
	target  string
	creds   domain.SNMPCredentials
	timeout time.Duration
	retries int
}

func TestOperationalCollectorPoll(t *testing.T) {
	t.Parallel()

	registry, err := vendor.LoadRegistryFromEmbedded()
	if err != nil {
		t.Fatalf("LoadRegistryFromEmbedded() error = %v", err)
	}

	collectedAt := time.Date(2026, 4, 12, 15, 0, 0, 0, time.FixedZone("plus2", 2*60*60))
	timeout := 9 * time.Second
	retries := 2

	tests := []struct {
		name      string
		device    domain.Device
		newClient func() *scriptedCollectorClient
		assert    func(t *testing.T, result OperationalResult, client *scriptedCollectorClient, calls []collectorCtorCall)
	}{
		{
			name: "happy path returns typed operational result",
			device: domain.Device{
				ID:     uuid.New(),
				IP:     "192.0.2.21",
				Vendor: "",
				SNMPCredentials: domain.SNMPCredentials{
					Version: domain.SNMPVersionV2c,
					V2c:     &domain.SNMPv2cCredentials{Community: "public"},
				},
			},
			newClient: func() *scriptedCollectorClient {
				return &scriptedCollectorClient{
					getResponses: map[string][]gosnmp.SnmpPDU{
						snmp.OidSysUpTime: {
							{Name: snmp.OidSysUpTime, Value: uint32(6000)},
						},
					},
					bulkWalkResponses: map[string][]gosnmp.SnmpPDU{
						snmp.OidIfName: {
							{Name: snmp.OidIfName + ".1", Value: "ether1"},
							{Name: snmp.OidIfName + ".2", Value: "ether2"},
						},
						snmp.OidIfOperStatus: {
							{Name: snmp.OidIfOperStatus + ".1", Value: int(1)},
							{Name: snmp.OidIfOperStatus + ".2", Value: int(2)},
						},
					},
				}
			},
			assert: func(t *testing.T, result OperationalResult, client *scriptedCollectorClient, calls []collectorCtorCall) {
				t.Helper()

				if len(calls) != 1 {
					t.Fatalf("newClient calls = %d, want 1", len(calls))
				}
				if calls[0].target != "192.0.2.21" {
					t.Fatalf("target = %q, want %q", calls[0].target, "192.0.2.21")
				}
				if calls[0].timeout != timeout {
					t.Fatalf("timeout = %s, want %s", calls[0].timeout, timeout)
				}
				if calls[0].retries != retries {
					t.Fatalf("retries = %d, want %d", calls[0].retries, retries)
				}
				if client.connectCalls != 1 {
					t.Fatalf("connect calls = %d, want 1", client.connectCalls)
				}
				if client.closeCalls != 1 {
					t.Fatalf("close calls = %d, want 1", client.closeCalls)
				}
				if result.Err != nil {
					t.Fatalf("Err = %v, want nil", result.Err)
				}
				if !result.Reachable {
					t.Fatal("Reachable = false, want true")
				}
				assertFloatPtrEqual(t, result.UptimeSecs, 60, "UptimeSecs")
				if len(result.InterfaceStatuses) != 2 {
					t.Fatalf("status count = %d, want 2", len(result.InterfaceStatuses))
				}
				if result.InterfaceStatuses["ether1"] != "up" {
					t.Fatalf("InterfaceStatuses[ether1] = %q, want %q", result.InterfaceStatuses["ether1"], "up")
				}
				if result.InterfaceStatuses["ether2"] != "down" {
					t.Fatalf("InterfaceStatuses[ether2] = %q, want %q", result.InterfaceStatuses["ether2"], "down")
				}
			},
		},
		{
			name: "partial result keeps collector reachable",
			device: domain.Device{
				ID:     uuid.New(),
				IP:     "192.0.2.22",
				Vendor: "default",
				SNMPCredentials: domain.SNMPCredentials{
					Version: domain.SNMPVersionV2c,
					V2c:     &domain.SNMPv2cCredentials{Community: "public"},
				},
			},
			newClient: func() *scriptedCollectorClient {
				return &scriptedCollectorClient{
					bulkWalkResponses: map[string][]gosnmp.SnmpPDU{
						snmp.OidIfDescr: {
							{Name: snmp.OidIfDescr + ".7", Value: "uplink"},
						},
						snmp.OidIfOperStatus: {
							{Name: snmp.OidIfOperStatus + ".7", Value: int(1)},
						},
					},
				}
			},
			assert: func(t *testing.T, result OperationalResult, client *scriptedCollectorClient, _ []collectorCtorCall) {
				t.Helper()

				if result.Err != nil {
					t.Fatalf("Err = %v, want nil", result.Err)
				}
				if !result.Reachable {
					t.Fatal("Reachable = false, want true")
				}
				if result.UptimeSecs != nil {
					t.Fatalf("UptimeSecs = %v, want nil", *result.UptimeSecs)
				}
				if len(result.InterfaceStatuses) != 1 {
					t.Fatalf("status count = %d, want 1", len(result.InterfaceStatuses))
				}
				if result.InterfaceStatuses["uplink"] != "up" {
					t.Fatalf("InterfaceStatuses[uplink] = %q, want %q", result.InterfaceStatuses["uplink"], "up")
				}
				if client.closeCalls != 1 {
					t.Fatalf("close calls = %d, want 1", client.closeCalls)
				}
			},
		},
		{
			name: "status walk error keeps uptime partial result",
			device: domain.Device{
				ID:     uuid.New(),
				IP:     "192.0.2.23",
				Vendor: "default",
				SNMPCredentials: domain.SNMPCredentials{
					Version: domain.SNMPVersionV2c,
					V2c:     &domain.SNMPv2cCredentials{Community: "public"},
				},
			},
			newClient: func() *scriptedCollectorClient {
				return &scriptedCollectorClient{
					getResponses: map[string][]gosnmp.SnmpPDU{
						snmp.OidSysUpTime: {
							{Name: snmp.OidSysUpTime, Value: uint32(1200)},
						},
					},
					bulkWalkErrs: map[string]error{
						snmp.OidIfOperStatus: errors.New("walk failed"),
					},
				}
			},
			assert: func(t *testing.T, result OperationalResult, client *scriptedCollectorClient, _ []collectorCtorCall) {
				t.Helper()

				if result.Err != nil {
					t.Fatalf("Err = %v, want nil", result.Err)
				}
				if !result.Reachable {
					t.Fatal("Reachable = false, want true")
				}
				if result.UptimeSecs == nil || *result.UptimeSecs != 12 {
					t.Fatalf("UptimeSecs = %v, want 12", result.UptimeSecs)
				}
				if result.InterfaceStatuses != nil {
					t.Fatalf("InterfaceStatuses = %#v, want nil", result.InterfaceStatuses)
				}
				if client.connectCalls != 1 {
					t.Fatalf("connect calls = %d, want 1", client.connectCalls)
				}
				if client.closeCalls != 1 {
					t.Fatalf("close calls = %d, want 1", client.closeCalls)
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := tt.newClient()
			var calls []collectorCtorCall

			collector := NewOperationalCollector(registry, func(target string, creds domain.SNMPCredentials, gotTimeout time.Duration, gotRetries int) (SNMPClient, error) {
				calls = append(calls, collectorCtorCall{
					target:  target,
					creds:   creds,
					timeout: gotTimeout,
					retries: gotRetries,
				})
				return client, nil
			})
			collector.now = func() time.Time { return collectedAt }

			result := collector.Poll(context.Background(), tt.device, timeout, retries)

			if result.DeviceID != tt.device.ID {
				t.Fatalf("DeviceID = %s, want %s", result.DeviceID, tt.device.ID)
			}
			if !result.CollectedAt.Equal(collectedAt.UTC()) {
				t.Fatalf("CollectedAt = %s, want %s", result.CollectedAt, collectedAt.UTC())
			}

			tt.assert(t, result, client, calls)
		})
	}
}

func TestOperationalResultImplementsStateUpdate(t *testing.T) {
	t.Parallel()

	var _ StateUpdate = OperationalResult{}
}

func TestOperationalCollectorPoll_KeepsStatusesWhenSysUpTimeFails(t *testing.T) {
	registry, err := vendor.LoadRegistryFromEmbedded()
	if err != nil {
		t.Fatalf("LoadRegistryFromEmbedded() error = %v", err)
	}
	metrics := observability.ResetDefaultForTest()
	t.Cleanup(func() {
		observability.ResetDefaultForTest()
	})

	client := &scriptedCollectorClient{
		getErrs: map[string]error{
			snmp.OidSysUpTime: errors.New("deadline exceeded"),
		},
		bulkWalkResponses: map[string][]gosnmp.SnmpPDU{
			snmp.OidIfName: {
				{Name: snmp.OidIfName + ".1", Value: "ether1"},
			},
			snmp.OidIfOperStatus: {
				{Name: snmp.OidIfOperStatus + ".1", Value: int(1)},
			},
		},
	}
	collector := NewOperationalCollector(registry, func(string, domain.SNMPCredentials, time.Duration, int) (SNMPClient, error) {
		return client, nil
	})

	result := collector.Poll(context.Background(), domain.Device{
		ID:     uuid.New(),
		IP:     "192.0.2.41",
		Vendor: "default",
		SNMPCredentials: domain.SNMPCredentials{
			Version: domain.SNMPVersionV2c,
			V2c:     &domain.SNMPv2cCredentials{Community: "public"},
		},
	}, time.Second, 1)

	if result.Err != nil {
		t.Fatalf("Err = %v, want nil from interface status data", result.Err)
	}
	if !result.Reachable {
		t.Fatal("Reachable = false, want true")
	}
	if result.UptimeSecs != nil {
		t.Fatalf("UptimeSecs = %v, want nil", *result.UptimeSecs)
	}
	if result.InterfaceStatuses["ether1"] != "up" {
		t.Fatalf("InterfaceStatuses[ether1] = %q, want up", result.InterfaceStatuses["ether1"])
	}
	if !slices.Contains(client.bulkWalkCalls, snmp.OidIfName) || !slices.Contains(client.bulkWalkCalls, snmp.OidIfOperStatus) {
		t.Fatalf("BulkWalk calls = %v, want operational walk attempts after sysUpTime timeout", client.bulkWalkCalls)
	}

	body := string(metrics.MarshalPrometheus())
	assertContainsCollectorMetric(t, body, `theia_snmp_collector_operations_total{collector="operational",operation="sysuptime_probe",result="timeout"} 1`)
	assertContainsCollectorMetric(t, body, `theia_snmp_collector_operation_seconds_count{collector="operational",operation="sysuptime_probe",result="timeout"} 1`)
	assertContainsCollectorMetric(t, body, `theia_snmp_collector_operations_total{collector="operational",operation="if_name_walk",result="success"} 1`)
	assertContainsCollectorMetric(t, body, `theia_snmp_collector_operations_total{collector="operational",operation="if_oper_status_walk",result="success"} 1`)
	if strings.Contains(body, `theia_snmp_collector_early_exit_total{collector="operational",reason="sysuptime_probe_failed"}`) {
		t.Fatalf("metrics output unexpectedly recorded operational sysUpTime early exit:\n%s", body)
	}
	if strings.Contains(body, `collector="operational",operation="bulk_walk"`) {
		t.Fatalf("metrics output unexpectedly recorded operational bulk_walk for mapped walks:\n%s", body)
	}
}

func TestOperationalCollectorPoll_ReturnsErrorWhenSysUpTimeAndStatusesFail(t *testing.T) {
	registry, err := vendor.LoadRegistryFromEmbedded()
	if err != nil {
		t.Fatalf("LoadRegistryFromEmbedded() error = %v", err)
	}

	client := &scriptedCollectorClient{
		getErrs: map[string]error{
			snmp.OidSysUpTime: errors.New("deadline exceeded"),
		},
		bulkWalkErrs: map[string]error{
			snmp.OidIfName:       errors.New("name walk timeout"),
			snmp.OidIfDescr:      errors.New("descr walk timeout"),
			snmp.OidIfOperStatus: errors.New("status walk timeout"),
		},
	}
	collector := NewOperationalCollector(registry, func(string, domain.SNMPCredentials, time.Duration, int) (SNMPClient, error) {
		return client, nil
	})

	result := collector.Poll(context.Background(), domain.Device{
		ID:     uuid.New(),
		IP:     "192.0.2.44",
		Vendor: "default",
		SNMPCredentials: domain.SNMPCredentials{
			Version: domain.SNMPVersionV2c,
			V2c:     &domain.SNMPv2cCredentials{Community: "public"},
		},
	}, time.Second, 1)

	if result.Err == nil {
		t.Fatal("Err = nil, want all operational SNMP data failure")
	}
	if result.Reachable {
		t.Fatal("Reachable = true, want false")
	}
	if !slices.Contains(client.bulkWalkCalls, snmp.OidIfName) || !slices.Contains(client.bulkWalkCalls, snmp.OidIfDescr) || !slices.Contains(client.bulkWalkCalls, snmp.OidIfOperStatus) {
		t.Fatalf("BulkWalk calls = %v, want name, descr, and status attempts", client.bulkWalkCalls)
	}
}

func TestOperationalCollectorPoll_RecordsBulkWalkMetricsAfterSysUpTimeSuccess(t *testing.T) {
	registry, err := vendor.LoadRegistryFromEmbedded()
	if err != nil {
		t.Fatalf("LoadRegistryFromEmbedded() error = %v", err)
	}
	metrics := observability.ResetDefaultForTest()
	t.Cleanup(func() {
		observability.ResetDefaultForTest()
	})

	client := &scriptedCollectorClient{
		getResponses: map[string][]gosnmp.SnmpPDU{
			snmp.OidSysUpTime: {
				{Name: snmp.OidSysUpTime, Value: uint32(9000)},
			},
		},
		bulkWalkResponses: map[string][]gosnmp.SnmpPDU{
			snmp.OidIfName: {
				{Name: snmp.OidIfName + ".1", Value: "ether1"},
			},
			snmp.OidIfOperStatus: {
				{Name: snmp.OidIfOperStatus + ".1", Value: int(1)},
			},
		},
	}
	collector := NewOperationalCollector(registry, func(string, domain.SNMPCredentials, time.Duration, int) (SNMPClient, error) {
		return client, nil
	})

	result := collector.Poll(context.Background(), domain.Device{
		ID:     uuid.New(),
		IP:     "192.0.2.42",
		Vendor: "default",
		SNMPCredentials: domain.SNMPCredentials{
			Version: domain.SNMPVersionV2c,
			V2c:     &domain.SNMPv2cCredentials{Community: "public"},
		},
	}, time.Second, 1)

	if result.Err != nil {
		t.Fatalf("Err = %v, want nil", result.Err)
	}
	if len(client.bulkWalkCalls) == 0 {
		t.Fatal("BulkWalk calls = 0, want operational walk attempts")
	}

	body := string(metrics.MarshalPrometheus())
	assertContainsCollectorMetric(t, body, `theia_snmp_collector_operations_total{collector="operational",operation="sysuptime_probe",result="success"} 1`)
	assertContainsCollectorMetric(t, body, `theia_snmp_collector_operation_seconds_count{collector="operational",operation="sysuptime_probe",result="success"} 1`)
	assertContainsCollectorMetric(t, body, `theia_snmp_collector_operations_total{collector="operational",operation="if_name_walk",result="success"} 1`)
	assertContainsCollectorMetric(t, body, `theia_snmp_collector_operation_seconds_count{collector="operational",operation="if_name_walk",result="success"} 1`)
	assertContainsCollectorMetric(t, body, `theia_snmp_collector_operations_total{collector="operational",operation="if_oper_status_walk",result="success"} 1`)
	assertContainsCollectorMetric(t, body, `theia_snmp_collector_operation_seconds_count{collector="operational",operation="if_oper_status_walk",result="success"} 1`)
	if strings.Contains(body, `collector="operational",operation="bulk_walk"`) {
		t.Fatalf("metrics output unexpectedly recorded bulk_walk for mapped operational walks:\n%s", body)
	}
}

func TestOperationalCollectorPoll_UsesCachedInterfaceNamesForStatuses(t *testing.T) {
	registry, err := vendor.LoadRegistryFromEmbedded()
	if err != nil {
		t.Fatalf("LoadRegistryFromEmbedded() error = %v", err)
	}

	client := &scriptedCollectorClient{
		getResponses: map[string][]gosnmp.SnmpPDU{
			snmp.OidSysUpTime: {
				{Name: snmp.OidSysUpTime, Value: uint32(9000)},
			},
		},
		bulkWalkResponses: map[string][]gosnmp.SnmpPDU{
			snmp.OidIfOperStatus: {
				{Name: snmp.OidIfOperStatus + ".7", Value: int(1)},
				{Name: snmp.OidIfOperStatus + ".9", Value: int(2)},
			},
		},
	}
	collector := NewOperationalCollector(registry, func(string, domain.SNMPCredentials, time.Duration, int) (SNMPClient, error) {
		return client, nil
	})

	result := collector.Poll(context.Background(), domain.Device{
		ID:     uuid.New(),
		IP:     "192.0.2.43",
		Vendor: "default",
		SNMPCredentials: domain.SNMPCredentials{
			Version: domain.SNMPVersionV2c,
			V2c:     &domain.SNMPv2cCredentials{Community: "public"},
		},
		Interfaces: []domain.Interface{
			{IfIndex: 7, IfName: "sfp7"},
			{IfIndex: 9, IfDescr: "ether9"},
		},
	}, time.Second, 1)

	if result.Err != nil {
		t.Fatalf("Err = %v, want nil", result.Err)
	}
	if slices.Contains(client.bulkWalkCalls, snmp.OidIfName) || slices.Contains(client.bulkWalkCalls, snmp.OidIfDescr) {
		t.Fatalf("BulkWalk calls = %v, want cached interface names without ifName/ifDescr walks", client.bulkWalkCalls)
	}
	if !slices.Contains(client.bulkWalkCalls, snmp.OidIfOperStatus) {
		t.Fatalf("BulkWalk calls = %v, want ifOperStatus walk", client.bulkWalkCalls)
	}
	if result.InterfaceStatuses["sfp7"] != "up" {
		t.Fatalf("InterfaceStatuses[sfp7] = %q, want up", result.InterfaceStatuses["sfp7"])
	}
	if result.InterfaceStatuses["ether9"] != "down" {
		t.Fatalf("InterfaceStatuses[ether9] = %q, want down", result.InterfaceStatuses["ether9"])
	}
}

type batchRecordingOperationalClient struct {
	*scriptedCollectorClient
	getBatches [][]string
}

func (c *batchRecordingOperationalClient) Get(oids []string) ([]gosnmp.SnmpPDU, error) {
	c.getBatches = append(c.getBatches, append([]string(nil), oids...))
	return c.scriptedCollectorClient.Get(oids)
}

func TestOperationalCollectorPoll_PopulatesInterfaceStatusSnapshots(t *testing.T) {
	t.Parallel()

	registry, err := vendor.LoadRegistryFromEmbedded()
	if err != nil {
		t.Fatalf("LoadRegistryFromEmbedded() error = %v", err)
	}

	client := &scriptedCollectorClient{
		getResponses: map[string][]gosnmp.SnmpPDU{
			snmp.OidSysUpTime: {{Name: snmp.OidSysUpTime, Value: uint32(5000)}},
		},
		bulkWalkResponses: map[string][]gosnmp.SnmpPDU{
			snmp.OidIfOperStatus: {
				{Name: snmp.OidIfOperStatus + ".7", Value: int(1)},
				{Name: snmp.OidIfOperStatus + ".9", Value: int(2)},
				{Name: snmp.OidIfOperStatus + ".11", Value: int(3)},
				{Name: snmp.OidIfOperStatus + ".12", Value: int(99)},
				{Name: snmp.OidIfOperStatus + ".13", Value: int(5)},
				{Name: snmp.OidIfOperStatus + ".14", Value: int(6)},
				{Name: snmp.OidIfOperStatus + ".15", Value: int(7)},
			},
		},
	}
	collector := NewOperationalCollector(registry, func(string, domain.SNMPCredentials, time.Duration, int) (SNMPClient, error) {
		return client, nil
	})

	result := collector.Poll(context.Background(), domain.Device{
		ID:     uuid.New(),
		IP:     "192.0.2.45",
		Vendor: "default",
		SNMPCredentials: domain.SNMPCredentials{
			Version: domain.SNMPVersionV2c,
			V2c:     &domain.SNMPv2cCredentials{Community: "public"},
		},
		Interfaces: []domain.Interface{
			{IfIndex: 7, IfName: "sfp7", IfDescr: "SFP+ 7", IfType: 6, Speed: 10_000_000_000},
			{IfIndex: 9, IfDescr: "ether9", IfType: 161, Speed: 1_000_000_000},
			{IfIndex: 11, IfName: "diag1", IfDescr: "Diagnostic", IfType: 24, Speed: 0},
			{IfIndex: 12, IfName: "aux1", IfDescr: "Aux", IfType: 6, Speed: 100_000_000},
			{IfIndex: 13, IfName: "dormant1", IfDescr: "Dormant", IfType: 131, Speed: 0},
			{IfIndex: 14, IfName: "absent1", IfDescr: "NotPresent", IfType: 6, Speed: 0},
			{IfIndex: 15, IfName: "vlan10", IfDescr: "LowerLayerDown", IfType: 135, Speed: 1_000_000_000},
		},
	}, time.Second, 0)

	if result.Err != nil {
		t.Fatalf("Err = %v, want nil", result.Err)
	}
	want := []InterfaceStatusSnapshot{
		{IfIndex: 7, IfName: "sfp7", IfDescr: "SFP+ 7", IfType: 6, OperStatus: "up", OperStatusCode: 1, SpeedBps: 10_000_000_000},
		{IfIndex: 9, IfName: "ether9", IfDescr: "ether9", IfType: 161, OperStatus: "down", OperStatusCode: 2, SpeedBps: 1_000_000_000},
		{IfIndex: 11, IfName: "diag1", IfDescr: "Diagnostic", IfType: 24, OperStatus: "testing", OperStatusCode: 3, SpeedBps: 0},
		{IfIndex: 12, IfName: "aux1", IfDescr: "Aux", IfType: 6, OperStatus: "unknown", OperStatusCode: 0, SpeedBps: 100_000_000},
		{IfIndex: 13, IfName: "dormant1", IfDescr: "Dormant", IfType: 131, OperStatus: "unknown", OperStatusCode: 5, SpeedBps: 0},
		{IfIndex: 14, IfName: "absent1", IfDescr: "NotPresent", IfType: 6, OperStatus: "unknown", OperStatusCode: 6, SpeedBps: 0},
		{IfIndex: 15, IfName: "vlan10", IfDescr: "LowerLayerDown", IfType: 135, OperStatus: "unknown", OperStatusCode: 7, SpeedBps: 1_000_000_000},
	}
	if !slices.Equal(result.InterfaceStatusSnapshots, want) {
		t.Fatalf("InterfaceStatusSnapshots = %#v, want %#v", result.InterfaceStatusSnapshots, want)
	}
	if result.InterfaceStatuses["dormant1"] != "unknown" || result.InterfaceStatuses["absent1"] != "unknown" || result.InterfaceStatuses["vlan10"] != "unknown" {
		t.Fatalf("InterfaceStatuses = %#v, want legacy string 'unknown' for codes 5..7", result.InterfaceStatuses)
	}
}

func TestOperationalCollectorPoll_BatchesHrSystemUptimeAsSingleProbe(t *testing.T) {
	registry, err := vendor.LoadRegistryFromEmbedded()
	if err != nil {
		t.Fatalf("LoadRegistryFromEmbedded() error = %v", err)
	}
	metrics := observability.ResetDefaultForTest()
	t.Cleanup(func() {
		observability.ResetDefaultForTest()
	})

	client := &batchRecordingOperationalClient{
		scriptedCollectorClient: &scriptedCollectorClient{
			getResponses: map[string][]gosnmp.SnmpPDU{
				snmp.OidHrSystemUptime: {{Name: snmp.OidHrSystemUptime, Type: gosnmp.TimeTicks, Value: uint32(99000)}},
				snmp.OidSysUpTime:      {{Name: snmp.OidSysUpTime, Type: gosnmp.TimeTicks, Value: uint32(12000)}},
			},
			bulkWalkResponses: map[string][]gosnmp.SnmpPDU{
				snmp.OidIfName:       {{Name: snmp.OidIfName + ".1", Value: "ether1"}},
				snmp.OidIfOperStatus: {{Name: snmp.OidIfOperStatus + ".1", Value: int(1)}},
			},
		},
	}
	collector := NewOperationalCollector(registry, func(string, domain.SNMPCredentials, time.Duration, int) (SNMPClient, error) {
		return client, nil
	})

	result := collector.Poll(context.Background(), domain.Device{
		ID:     uuid.New(),
		IP:     "192.0.2.46",
		Vendor: "default",
		SNMPCredentials: domain.SNMPCredentials{
			Version: domain.SNMPVersionV2c,
			V2c:     &domain.SNMPv2cCredentials{Community: "public"},
		},
	}, time.Second, 0)

	if result.Err != nil {
		t.Fatalf("Err = %v, want nil", result.Err)
	}
	if len(client.getBatches) != 1 || !slices.Equal(client.getBatches[0], []string{snmp.OidHrSystemUptime, snmp.OidSysUpTime}) {
		t.Fatalf("Get batches = %v, want single [%s %s] batch", client.getBatches, snmp.OidHrSystemUptime, snmp.OidSysUpTime)
	}
	assertFloatPtrEqual(t, result.UptimeSecs, 990, "UptimeSecs")

	body := string(metrics.MarshalPrometheus())
	assertContainsCollectorMetric(t, body, `theia_snmp_collector_operations_total{collector="operational",operation="sysuptime_probe",result="success"} 1`)
	assertContainsCollectorMetric(t, body, `theia_snmp_collector_operation_seconds_count{collector="operational",operation="sysuptime_probe",result="success"} 1`)
}
