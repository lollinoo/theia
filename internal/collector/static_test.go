package collector

// This file exercises static behavior so refactors preserve the documented contract.

import (
	"context"
	"errors"
	"reflect"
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

func TestStaticCollectorPoll(t *testing.T) {
	t.Parallel()

	registry, err := vendor.LoadRegistryFromEmbedded()
	if err != nil {
		t.Fatalf("LoadRegistryFromEmbedded() error = %v", err)
	}

	collectedAt := time.Date(2026, 4, 12, 15, 10, 0, 0, time.FixedZone("plus2", 2*60*60))
	timeout := 11 * time.Second
	retries := 1

	tests := []struct {
		name      string
		device    domain.Device
		mode      domain.TopologyDiscoveryMode
		newClient func() *scriptedCollectorClient
		assert    func(t *testing.T, result StaticResult, client *scriptedCollectorClient, calls []collectorCtorCall)
	}{
		{
			name: "happy path returns typed discovery data",
			device: domain.Device{
				ID: uuid.New(),
				IP: "192.0.2.31",
				SNMPCredentials: domain.SNMPCredentials{
					Version: domain.SNMPVersionV2c,
					V2c:     &domain.SNMPv2cCredentials{Community: "public"},
				},
			},
			mode: domain.TopologyDiscoveryModeLLDPCDP,
			newClient: func() *scriptedCollectorClient {
				return &scriptedCollectorClient{
					getResponses: map[string][]gosnmp.SnmpPDU{
						snmp.OidSysName: {
							{Name: snmp.OidSysName, Type: gosnmp.OctetString, Value: []byte("router1")},
						},
						snmp.OidSysDescr: {
							{Name: snmp.OidSysDescr, Type: gosnmp.OctetString, Value: []byte("RouterOS RB5009")},
						},
						snmp.OidSysObjectID: {
							{Name: snmp.OidSysObjectID, Type: gosnmp.ObjectIdentifier, Value: "1.3.6.1.4.1.14988.1"},
						},
						".1.3.6.1.4.1.14988.1.1.4.4.0": {
							{Name: ".1.3.6.1.4.1.14988.1.1.4.4.0", Type: gosnmp.OctetString, Value: []byte("7.22.1")},
						},
						".1.3.6.1.4.1.14988.1.1.3.10.0": {
							{Name: ".1.3.6.1.4.1.14988.1.1.3.10.0", Type: gosnmp.Integer, Value: 481},
						},
					},
					bulkWalkResponses: map[string][]gosnmp.SnmpPDU{
						snmp.OidHrProcessorLoad: {
							{Name: snmp.OidHrProcessorLoad + ".1", Type: gosnmp.Integer, Value: 20},
							{Name: snmp.OidHrProcessorLoad + ".2", Type: gosnmp.Integer, Value: 40},
						},
						snmp.OidHrStorageType: {
							{Name: snmp.OidHrStorageType + ".1", Type: gosnmp.ObjectIdentifier, Value: snmp.OidHrStorageRam},
						},
						snmp.OidHrStorageAllocUnits: {
							{Name: snmp.OidHrStorageAllocUnits + ".1", Type: gosnmp.Integer, Value: 1},
						},
						snmp.OidHrStorageSize: {
							{Name: snmp.OidHrStorageSize + ".1", Type: gosnmp.Integer, Value: 200},
						},
						snmp.OidHrStorageUsed: {
							{Name: snmp.OidHrStorageUsed + ".1", Type: gosnmp.Integer, Value: 100},
						},
						snmp.OidIfDescr: {
							{Name: snmp.OidIfDescr + ".1", Type: gosnmp.OctetString, Value: []byte("ether1")},
						},
						snmp.OidIfOperStatus: {
							{Name: snmp.OidIfOperStatus + ".1", Type: gosnmp.Integer, Value: 1},
						},
						snmp.OidIfName: {
							{Name: snmp.OidIfName + ".1", Type: gosnmp.OctetString, Value: []byte("eth1")},
						},
						snmp.OidIfHighSpeed: {
							{Name: snmp.OidIfHighSpeed + ".1", Type: gosnmp.Gauge32, Value: uint(1000)},
						},
						snmp.OidLLDPLocPortIfIndex: {
							{Name: snmp.OidLLDPLocPortIfIndex + ".1", Type: gosnmp.Integer, Value: 1},
						},
						snmp.OidLLDPRemChassisId: {
							{Name: snmp.OidLLDPRemChassisId + ".1000.1.1", Type: gosnmp.OctetString, Value: []byte("00:11:22:33:44:55")},
						},
						snmp.OidLLDPRemPortId: {
							{Name: snmp.OidLLDPRemPortId + ".1000.1.1", Type: gosnmp.OctetString, Value: []byte("ether2")},
						},
						snmp.OidLLDPRemSysName: {
							{Name: snmp.OidLLDPRemSysName + ".1000.1.1", Type: gosnmp.OctetString, Value: []byte("switch1")},
						},
					},
				}
			},
			assert: func(t *testing.T, result StaticResult, client *scriptedCollectorClient, calls []collectorCtorCall) {
				t.Helper()

				if len(calls) != 1 {
					t.Fatalf("newClient calls = %d, want 1", len(calls))
				}
				if calls[0].target != "192.0.2.31" {
					t.Fatalf("target = %q, want %q", calls[0].target, "192.0.2.31")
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
				if result.SysName != "router1" {
					t.Fatalf("SysName = %q, want %q", result.SysName, "router1")
				}
				if result.HardwareModel != "RB5009" {
					t.Fatalf("HardwareModel = %q, want %q", result.HardwareModel, "RB5009")
				}
				if result.OSVersion != "7.22.1" {
					t.Fatalf("OSVersion = %q, want %q", result.OSVersion, "7.22.1")
				}
				if result.Vendor != "mikrotik" {
					t.Fatalf("Vendor = %q, want %q", result.Vendor, "mikrotik")
				}
				if result.DeviceType != domain.DeviceTypeRouter {
					t.Fatalf("DeviceType = %q, want %q", result.DeviceType, domain.DeviceTypeRouter)
				}
				assertFloatPtrEqual(t, result.Metrics.CPUPercent, 30, "CPUPercent")
				assertFloatPtrEqual(t, result.Metrics.MemPercent, 50, "MemPercent")
				assertFloatPtrEqual(t, result.Metrics.TempCelsius, 48.1, "TempCelsius")
				if len(result.Interfaces) != 1 {
					t.Fatalf("interface count = %d, want 1", len(result.Interfaces))
				}
				if result.Interfaces[0].IfName != "eth1" {
					t.Fatalf("Interfaces[0].IfName = %q, want %q", result.Interfaces[0].IfName, "eth1")
				}
				if len(result.Neighbors) != 1 {
					t.Fatalf("neighbor count = %d, want 1", len(result.Neighbors))
				}
				if result.Neighbors[0].RemoteSysName != "switch1" {
					t.Fatalf("Neighbors[0].RemoteSysName = %q, want %q", result.Neighbors[0].RemoteSysName, "switch1")
				}
				if !slices.Equal(result.NeighborDiscoveryProtocols, []domain.DiscoveryProtocol{domain.DiscoveryProtocolLLDP, domain.DiscoveryProtocolCDP}) {
					t.Fatalf("NeighborDiscoveryProtocols = %v, want [lldp cdp]", result.NeighborDiscoveryProtocols)
				}
				if !slices.Contains(client.bulkWalkCalls, snmp.OidLLDPRemChassisId) {
					t.Fatalf("expected LLDP walks when topology mode is enabled, got %v", client.bulkWalkCalls)
				}
				if !slices.Contains(client.bulkWalkCalls, snmp.OidCDPDeviceID) {
					t.Fatalf("expected CDP walks when topology mode is lldp_cdp, got %v", client.bulkWalkCalls)
				}
			},
		},
		{
			name: "off mode skips topology walks but still returns inventory",
			device: domain.Device{
				ID: uuid.New(),
				IP: "192.0.2.33",
				SNMPCredentials: domain.SNMPCredentials{
					Version: domain.SNMPVersionV2c,
					V2c:     &domain.SNMPv2cCredentials{Community: "public"},
				},
			},
			mode: domain.TopologyDiscoveryModeOff,
			newClient: func() *scriptedCollectorClient {
				return &scriptedCollectorClient{
					getResponses: map[string][]gosnmp.SnmpPDU{
						snmp.OidSysName: {
							{Name: snmp.OidSysName, Type: gosnmp.OctetString, Value: []byte("router-off")},
						},
						snmp.OidSysDescr: {
							{Name: snmp.OidSysDescr, Type: gosnmp.OctetString, Value: []byte("RouterOS")},
						},
						snmp.OidSysObjectID: {
							{Name: snmp.OidSysObjectID, Type: gosnmp.ObjectIdentifier, Value: "1.3.6.1.4.1.14988.1"},
						},
					},
					bulkWalkResponses: map[string][]gosnmp.SnmpPDU{
						snmp.OidIfDescr: {
							{Name: snmp.OidIfDescr + ".1", Type: gosnmp.OctetString, Value: []byte("ether1")},
						},
						snmp.OidIfName: {
							{Name: snmp.OidIfName + ".1", Type: gosnmp.OctetString, Value: []byte("ether1")},
						},
					},
				}
			},
			assert: func(t *testing.T, result StaticResult, client *scriptedCollectorClient, _ []collectorCtorCall) {
				t.Helper()

				if result.Err != nil {
					t.Fatalf("Err = %v, want nil", result.Err)
				}
				if result.SysName != "router-off" {
					t.Fatalf("SysName = %q, want %q", result.SysName, "router-off")
				}
				if len(result.Neighbors) != 0 {
					t.Fatalf("neighbor count = %d, want 0", len(result.Neighbors))
				}
				if len(result.NeighborDiscoveryProtocols) != 0 {
					t.Fatalf("NeighborDiscoveryProtocols = %v, want none", result.NeighborDiscoveryProtocols)
				}
				if slices.Contains(client.bulkWalkCalls, snmp.OidLLDPRemChassisId) || slices.Contains(client.bulkWalkCalls, snmp.OidCDPDeviceID) {
					t.Fatalf("expected no LLDP/CDP walks when topology mode is off, got %v", client.bulkWalkCalls)
				}
			},
		},
		{
			name: "discovery error returns typed error result",
			device: domain.Device{
				ID: uuid.New(),
				IP: "192.0.2.32",
				SNMPCredentials: domain.SNMPCredentials{
					Version: domain.SNMPVersionV2c,
					V2c:     &domain.SNMPv2cCredentials{Community: "public"},
				},
			},
			mode: domain.TopologyDiscoveryModeOff,
			newClient: func() *scriptedCollectorClient {
				return &scriptedCollectorClient{
					getErrs: map[string]error{
						snmp.OidSysName: errors.New("get failed"),
					},
				}
			},
			assert: func(t *testing.T, result StaticResult, client *scriptedCollectorClient, _ []collectorCtorCall) {
				t.Helper()

				if result.Err == nil {
					t.Fatal("expected error")
				}
				if result.SysName != "" || result.SysDescr != "" || result.SysObjectID != "" {
					t.Fatalf("discovery fields = %#v, want zero values", result)
				}
				if len(result.Interfaces) != 0 {
					t.Fatalf("interface count = %d, want 0", len(result.Interfaces))
				}
				if len(result.Neighbors) != 0 {
					t.Fatalf("neighbor count = %d, want 0", len(result.Neighbors))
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

			collector := NewStaticCollector(registry, func(target string, creds domain.SNMPCredentials, gotTimeout time.Duration, gotRetries int) (SNMPClient, error) {
				calls = append(calls, collectorCtorCall{
					target:  target,
					creds:   creds,
					timeout: gotTimeout,
					retries: gotRetries,
				})
				return client, nil
			})
			collector.now = func() time.Time { return collectedAt }

			result := collector.Poll(context.Background(), tt.device, timeout, retries, tt.mode)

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

func TestStaticCollectorPoll_SkipsOptionalHealthWalksWhenDiscoveryConsumesBudget(t *testing.T) {
	registry, err := vendor.LoadRegistryFromEmbedded()
	if err != nil {
		t.Fatalf("LoadRegistryFromEmbedded() error = %v", err)
	}

	client := &scriptedCollectorClient{
		getResponses: map[string][]gosnmp.SnmpPDU{
			snmp.OidSysName: {
				{Name: snmp.OidSysName, Type: gosnmp.OctetString, Value: []byte("slow-static")},
			},
			snmp.OidSysDescr: {
				{Name: snmp.OidSysDescr, Type: gosnmp.OctetString, Value: []byte("Generic switch")},
			},
			snmp.OidSysObjectID: {
				{Name: snmp.OidSysObjectID, Type: gosnmp.ObjectIdentifier, Value: "1.3.6.1.4.1.99999.1"},
			},
		},
		bulkWalkResponses: map[string][]gosnmp.SnmpPDU{
			snmp.OidIfDescr: {
				{Name: snmp.OidIfDescr + ".7", Type: gosnmp.OctetString, Value: []byte("sfp7-descr")},
			},
			snmp.OidIfName: {
				{Name: snmp.OidIfName + ".7", Type: gosnmp.OctetString, Value: []byte("sfp7")},
			},
			snmp.OidHrProcessorLoad: {
				{Name: snmp.OidHrProcessorLoad + ".1", Type: gosnmp.Integer, Value: 64},
			},
			snmp.OidHrStorageType: {
				{Name: snmp.OidHrStorageType + ".1", Type: gosnmp.ObjectIdentifier, Value: snmp.OidHrStorageRam},
			},
		},
		bulkWalkDelays: map[string]time.Duration{
			snmp.OidIfDescr: 25 * time.Millisecond,
		},
	}
	collector := NewStaticCollector(registry, func(string, domain.SNMPCredentials, time.Duration, int) (SNMPClient, error) {
		return client, nil
	})

	result := collector.Poll(context.Background(), domain.Device{
		ID: uuid.New(),
		IP: "192.0.2.61",
		SNMPCredentials: domain.SNMPCredentials{
			Version: domain.SNMPVersionV2c,
			V2c:     &domain.SNMPv2cCredentials{Community: "public"},
		},
	}, 10*time.Millisecond, 0, domain.TopologyDiscoveryModeOff)

	if result.Err != nil {
		t.Fatalf("Err = %v, want nil because optional health walks are skippable", result.Err)
	}
	if len(result.Interfaces) != 1 || result.Interfaces[0].IfName != "sfp7" {
		t.Fatalf("Interfaces = %#v, want core static discovery to complete", result.Interfaces)
	}
	for _, oid := range []string{
		snmp.OidHrProcessorLoad,
		snmp.OidHrStorageType,
		snmp.OidHrStorageAllocUnits,
		snmp.OidHrStorageSize,
		snmp.OidHrStorageUsed,
		snmp.OidEntPhySensorType,
		snmp.OidEntPhySensorValue,
	} {
		if slices.Contains(client.bulkWalkCalls, oid) {
			t.Fatalf("BulkWalk calls = %v, want optional health walk %s skipped after slow discovery", client.bulkWalkCalls, oid)
		}
	}
	if result.Metrics.CPUPercent != nil || result.Metrics.MemPercent != nil || result.Metrics.TempCelsius != nil {
		t.Fatalf("Metrics = %#v, want no optional health metrics when health walks are skipped", result.Metrics)
	}
}

func TestStaticCollectorPoll_CooldownsTimedOutOptionalHealthWalks(t *testing.T) {
	registry, err := vendor.LoadRegistryFromEmbedded()
	if err != nil {
		t.Fatalf("LoadRegistryFromEmbedded() error = %v", err)
	}

	deviceID := uuid.New()
	clients := []*scriptedCollectorClient{
		{
			getResponses:      staticDiscoveryGetResponses(),
			bulkWalkResponses: staticDiscoveryWalkResponses(),
			bulkWalkErrs: map[string]error{
				snmp.OidHrProcessorLoad: errors.New("request timeout"),
			},
		},
		{
			getResponses:      staticDiscoveryGetResponses(),
			bulkWalkResponses: staticDiscoveryWalkResponses(),
		},
	}
	clients[1].bulkWalkResponses[snmp.OidHrProcessorLoad] = []gosnmp.SnmpPDU{
		{Name: snmp.OidHrProcessorLoad + ".1", Type: gosnmp.Integer, Value: 77},
	}
	call := 0
	collector := NewStaticCollector(registry, func(string, domain.SNMPCredentials, time.Duration, int) (SNMPClient, error) {
		client := clients[call]
		call++
		return client, nil
	})
	device := domain.Device{
		ID: deviceID,
		IP: "192.0.2.62",
		SNMPCredentials: domain.SNMPCredentials{
			Version: domain.SNMPVersionV2c,
			V2c:     &domain.SNMPv2cCredentials{Community: "public"},
		},
	}

	first := collector.Poll(context.Background(), device, time.Second, 0, domain.TopologyDiscoveryModeOff)
	if first.Err != nil {
		t.Fatalf("first Err = %v, want nil because optional health timeout is non-fatal", first.Err)
	}
	if !slices.Contains(clients[0].bulkWalkCalls, snmp.OidHrProcessorLoad) {
		t.Fatalf("first BulkWalk calls = %v, want initial CPU health attempt", clients[0].bulkWalkCalls)
	}

	second := collector.Poll(context.Background(), device, time.Second, 0, domain.TopologyDiscoveryModeOff)
	if second.Err != nil {
		t.Fatalf("second Err = %v, want nil", second.Err)
	}
	if slices.Contains(clients[1].bulkWalkCalls, snmp.OidHrProcessorLoad) {
		t.Fatalf("second BulkWalk calls = %v, want CPU health walk skipped during cooldown", clients[1].bulkWalkCalls)
	}
	if second.Metrics.CPUPercent != nil {
		t.Fatalf("second CPUPercent = %v, want nil while CPU health walk is cooling down", *second.Metrics.CPUPercent)
	}
}

func TestStaticCollectorPoll_CooldownsTimedOutStaticInterfaceWalks(t *testing.T) {
	registry, err := vendor.LoadRegistryFromEmbedded()
	if err != nil {
		t.Fatalf("LoadRegistryFromEmbedded() error = %v", err)
	}
	metrics := observability.ResetDefaultForTest()
	t.Cleanup(func() {
		observability.ResetDefaultForTest()
	})

	deviceID := uuid.New()
	clients := []*scriptedCollectorClient{
		{
			getResponses:      staticDiscoveryGetResponses(),
			bulkWalkResponses: staticDiscoveryWalkResponses(),
			bulkWalkErrs: map[string]error{
				snmp.OidIfDescr: errors.New("request timeout"),
			},
		},
		{
			getResponses:      staticDiscoveryGetResponses(),
			bulkWalkResponses: staticDiscoveryWalkResponses(),
		},
	}
	call := 0
	collector := NewStaticCollector(registry, func(string, domain.SNMPCredentials, time.Duration, int) (SNMPClient, error) {
		client := clients[call]
		call++
		return client, nil
	})
	now := time.Date(2026, 6, 17, 12, 0, 0, 0, time.UTC)
	collector.now = func() time.Time { return now }
	device := domain.Device{
		ID: deviceID,
		IP: "192.0.2.63",
		SNMPCredentials: domain.SNMPCredentials{
			Version: domain.SNMPVersionV2c,
			V2c:     &domain.SNMPv2cCredentials{Community: "public"},
		},
	}

	first := collector.Poll(context.Background(), device, time.Second, 0, domain.TopologyDiscoveryModeOff)
	if first.Err != nil {
		t.Fatalf("first Err = %v, want nil because interface column timeout is non-fatal", first.Err)
	}
	if !slices.Contains(clients[0].bulkWalkCalls, snmp.OidIfDescr) {
		t.Fatalf("first BulkWalk calls = %v, want initial ifDescr attempt", clients[0].bulkWalkCalls)
	}

	now = now.Add(time.Minute)
	second := collector.Poll(context.Background(), device, time.Second, 0, domain.TopologyDiscoveryModeOff)
	if second.Err != nil {
		t.Fatalf("second Err = %v, want nil", second.Err)
	}
	if slices.Contains(clients[1].bulkWalkCalls, snmp.OidIfDescr) {
		t.Fatalf("second BulkWalk calls = %v, want ifDescr skipped during cooldown", clients[1].bulkWalkCalls)
	}
	for _, oid := range []string{snmp.OidIfSpeed, snmp.OidIfAdminStatus, snmp.OidIfOperStatus, snmp.OidIfName, snmp.OidIfHighSpeed} {
		if !slices.Contains(clients[1].bulkWalkCalls, oid) {
			t.Fatalf("second BulkWalk calls = %v, want non-cooled interface column %s attempted", clients[1].bulkWalkCalls, oid)
		}
	}
	body := string(metrics.MarshalPrometheus())
	assertContainsCollectorMetric(t, body, `theia_snmp_collector_operations_total{collector="static",operation="if_descr_walk",result="skipped_cooldown"} 1`)
	if !strings.Contains(body, `theia_static_collection_skips_total{operation="if_descr_walk",reason="cooldown"} 1`) {
		t.Fatalf("expected static collection cooldown skip metric, got:\n%s", body)
	}
}

func TestStaticInterfaceCooldownClient_ExpiredCooldownAllowsWalk(t *testing.T) {
	state := newStaticHealthWalkState()
	now := time.Date(2026, 6, 19, 12, 0, 0, 0, time.UTC)
	state.cooldown("device-1", "if_descr_walk", now.Add(time.Minute))
	delegate := &scriptedCollectorClient{
		bulkWalkResponses: map[string][]gosnmp.SnmpPDU{
			snmp.OidIfDescr: {{Name: snmp.OidIfDescr + ".7", Type: gosnmp.OctetString, Value: []byte("sfp7")}},
		},
	}
	client := staticInterfaceCooldownClient{
		delegate:  delegate,
		state:     state,
		deviceKey: "device-1",
		now:       func() time.Time { return now.Add(2 * time.Minute) },
		cooldown:  time.Minute,
	}

	pdus, err := client.BulkWalk(snmp.OidIfDescr)
	if err != nil {
		t.Fatalf("BulkWalk() error = %v", err)
	}
	if len(pdus) != 1 {
		t.Fatalf("pdus = %d, want 1", len(pdus))
	}
	if state.coolingDown("device-1", "if_descr_walk", now.Add(2*time.Minute)) {
		t.Fatal("successful interface walk did not clear cooldown state")
	}
}

func TestStaticCollectorPoll_StaticInterfaceCooldownDoesNotSuppressBootstrapDiscovery(t *testing.T) {
	registry, err := vendor.LoadRegistryFromEmbedded()
	if err != nil {
		t.Fatalf("LoadRegistryFromEmbedded() error = %v", err)
	}

	deviceID := uuid.New()
	clients := []*scriptedCollectorClient{
		{
			getResponses:      staticDiscoveryGetResponses(),
			bulkWalkResponses: staticDiscoveryWalkResponses(),
			bulkWalkErrs: map[string]error{
				snmp.OidIfDescr: errors.New("request timeout"),
			},
		},
		{
			getResponses:      staticDiscoveryGetResponses(),
			bulkWalkResponses: staticDiscoveryWalkResponses(),
		},
	}
	call := 0
	collector := NewStaticCollector(registry, func(string, domain.SNMPCredentials, time.Duration, int) (SNMPClient, error) {
		client := clients[call]
		call++
		return client, nil
	})
	now := time.Date(2026, 6, 17, 12, 0, 0, 0, time.UTC)
	collector.now = func() time.Time { return now }
	device := domain.Device{
		ID: deviceID,
		IP: "192.0.2.64",
		SNMPCredentials: domain.SNMPCredentials{
			Version: domain.SNMPVersionV2c,
			V2c:     &domain.SNMPv2cCredentials{Community: "public"},
		},
	}

	first := collector.Poll(context.Background(), device, time.Second, 0, domain.TopologyDiscoveryModeOff)
	if first.Err != nil {
		t.Fatalf("first Err = %v, want nil", first.Err)
	}

	now = now.Add(time.Minute)
	second := collector.Poll(context.Background(), device, time.Second, 0, domain.TopologyDiscoveryModeBootstrapOnce)
	if second.Err != nil {
		t.Fatalf("bootstrap Err = %v, want nil", second.Err)
	}
	if !slices.Contains(clients[1].bulkWalkCalls, snmp.OidIfDescr) {
		t.Fatalf("bootstrap BulkWalk calls = %v, want ifDescr attempted despite regular cooldown", clients[1].bulkWalkCalls)
	}
}

func TestOptionalStaticHealthClient_NonTimeoutErrorDoesNotStartCooldown(t *testing.T) {
	state := newStaticHealthWalkState()
	first := &scriptedCollectorClient{
		bulkWalkErrs: map[string]error{
			snmp.OidHrProcessorLoad: errors.New("no such name"),
		},
	}
	client := optionalStaticHealthClient{
		delegate:  first,
		state:     state,
		deviceKey: "device-1",
		startedAt: time.Now(),
		budget:    time.Second,
		cooldown:  staticOptionalHealthCooldown,
		cpuOID:    snmp.OidHrProcessorLoad,
	}

	if _, err := client.BulkWalk(snmp.OidHrProcessorLoad); err == nil {
		t.Fatal("first BulkWalk error = nil, want non-timeout error")
	}

	second := &scriptedCollectorClient{
		bulkWalkResponses: map[string][]gosnmp.SnmpPDU{
			snmp.OidHrProcessorLoad: {{Name: snmp.OidHrProcessorLoad + ".1", Type: gosnmp.Integer, Value: 60}},
		},
	}
	client.delegate = second
	if _, err := client.BulkWalk(snmp.OidHrProcessorLoad); err != nil {
		t.Fatalf("second BulkWalk error = %v, want nil because non-timeout must not cool down", err)
	}
	if !slices.Contains(second.bulkWalkCalls, snmp.OidHrProcessorLoad) {
		t.Fatalf("second BulkWalk calls = %v, want retry after non-timeout error", second.bulkWalkCalls)
	}
}

func TestOptionalStaticHealthClient_BulkWalkEachSkipsExpiredOptionalHealthBudget(t *testing.T) {
	delegate := &scriptedCollectorClient{
		bulkWalkResponses: map[string][]gosnmp.SnmpPDU{
			snmp.OidHrProcessorLoad: {{Name: snmp.OidHrProcessorLoad + ".1", Type: gosnmp.Integer, Value: 70}},
		},
	}
	client := optionalStaticHealthClient{
		delegate:  delegate,
		state:     newStaticHealthWalkState(),
		deviceKey: "device-1",
		startedAt: time.Now().Add(-time.Second),
		budget:    time.Millisecond,
		cpuOID:    snmp.OidHrProcessorLoad,
	}

	visited := 0
	if err := client.BulkWalkEach(snmp.OidHrProcessorLoad, func(gosnmp.SnmpPDU) error {
		visited++
		return nil
	}); err != nil {
		t.Fatalf("BulkWalkEach() error = %v", err)
	}
	if visited != 0 {
		t.Fatalf("visited PDUs = %d, want none after optional health budget expires", visited)
	}
	if len(delegate.bulkWalkCalls) != 0 {
		t.Fatalf("BulkWalk calls = %v, want skipped optional health walk", delegate.bulkWalkCalls)
	}
}

func TestOptionalStaticHealthClient_BulkWalkEachHonorsCooldown(t *testing.T) {
	state := newStaticHealthWalkState()
	firstDelegate := &scriptedCollectorClient{
		bulkWalkErrs: map[string]error{snmp.OidHrProcessorLoad: errors.New("request timeout")},
	}
	first := optionalStaticHealthClient{
		delegate:  firstDelegate,
		state:     state,
		deviceKey: "device-1",
		cooldown:  time.Minute,
		cpuOID:    snmp.OidHrProcessorLoad,
	}

	if err := first.BulkWalkEach(snmp.OidHrProcessorLoad, func(gosnmp.SnmpPDU) error {
		return nil
	}); err == nil {
		t.Fatal("first BulkWalkEach error = nil, want timeout")
	}
	if !slices.Contains(firstDelegate.bulkWalkCalls, snmp.OidHrProcessorLoad) {
		t.Fatalf("first BulkWalk calls = %v, want initial CPU health attempt", firstDelegate.bulkWalkCalls)
	}

	secondDelegate := &scriptedCollectorClient{
		bulkWalkResponses: map[string][]gosnmp.SnmpPDU{
			snmp.OidHrProcessorLoad: {{Name: snmp.OidHrProcessorLoad + ".1", Type: gosnmp.Integer, Value: 70}},
		},
	}
	second := optionalStaticHealthClient{
		delegate:  secondDelegate,
		state:     state,
		deviceKey: "device-1",
		cooldown:  time.Minute,
		cpuOID:    snmp.OidHrProcessorLoad,
	}

	visited := 0
	if err := second.BulkWalkEach(snmp.OidHrProcessorLoad, func(gosnmp.SnmpPDU) error {
		visited++
		return nil
	}); err != nil {
		t.Fatalf("second BulkWalkEach() error = %v", err)
	}
	if visited != 0 {
		t.Fatalf("visited PDUs = %d, want none while CPU health walk is cooling down", visited)
	}
	if slices.Contains(secondDelegate.bulkWalkCalls, snmp.OidHrProcessorLoad) {
		t.Fatalf("second BulkWalk calls = %v, want CPU health walk skipped during cooldown", secondDelegate.bulkWalkCalls)
	}
}

func TestOptionalStaticHealthClient_BulkWalkEachCallbackErrorDoesNotStartCooldown(t *testing.T) {
	state := newStaticHealthWalkState()
	firstDelegate := &scriptedCollectorClient{
		bulkWalkResponses: map[string][]gosnmp.SnmpPDU{
			snmp.OidHrProcessorLoad: {{Name: snmp.OidHrProcessorLoad + ".1", Type: gosnmp.Integer, Value: 70}},
		},
	}
	first := optionalStaticHealthClient{
		delegate:  firstDelegate,
		state:     state,
		deviceKey: "device-1",
		cooldown:  time.Minute,
		cpuOID:    snmp.OidHrProcessorLoad,
	}

	sentinel := errors.New("stop visiting")
	if err := first.BulkWalkEach(snmp.OidHrProcessorLoad, func(gosnmp.SnmpPDU) error {
		return sentinel
	}); !errors.Is(err, sentinel) {
		t.Fatalf("first BulkWalkEach error = %v, want sentinel", err)
	}

	secondDelegate := &scriptedCollectorClient{
		bulkWalkResponses: map[string][]gosnmp.SnmpPDU{
			snmp.OidHrProcessorLoad: {{Name: snmp.OidHrProcessorLoad + ".1", Type: gosnmp.Integer, Value: 71}},
		},
	}
	second := optionalStaticHealthClient{
		delegate:  secondDelegate,
		state:     state,
		deviceKey: "device-1",
		cooldown:  time.Minute,
		cpuOID:    snmp.OidHrProcessorLoad,
	}

	visited := 0
	if err := second.BulkWalkEach(snmp.OidHrProcessorLoad, func(gosnmp.SnmpPDU) error {
		visited++
		return nil
	}); err != nil {
		t.Fatalf("second BulkWalkEach() error = %v", err)
	}
	if visited != 1 {
		t.Fatalf("visited PDUs = %d, want health walk to run after callback error", visited)
	}
	if !slices.Contains(secondDelegate.bulkWalkCalls, snmp.OidHrProcessorLoad) {
		t.Fatalf("second BulkWalk calls = %v, want CPU health walk not cooling down", secondDelegate.bulkWalkCalls)
	}
}

func staticDiscoveryGetResponses() map[string][]gosnmp.SnmpPDU {
	return map[string][]gosnmp.SnmpPDU{
		snmp.OidSysName: {
			{Name: snmp.OidSysName, Type: gosnmp.OctetString, Value: []byte("cooldown-static")},
		},
		snmp.OidSysDescr: {
			{Name: snmp.OidSysDescr, Type: gosnmp.OctetString, Value: []byte("Generic switch")},
		},
		snmp.OidSysObjectID: {
			{Name: snmp.OidSysObjectID, Type: gosnmp.ObjectIdentifier, Value: "1.3.6.1.4.1.99999.1"},
		},
	}
}

func staticDiscoveryWalkResponses() map[string][]gosnmp.SnmpPDU {
	return map[string][]gosnmp.SnmpPDU{
		snmp.OidIfDescr: {
			{Name: snmp.OidIfDescr + ".7", Type: gosnmp.OctetString, Value: []byte("sfp7-descr")},
		},
		snmp.OidIfName: {
			{Name: snmp.OidIfName + ".7", Type: gosnmp.OctetString, Value: []byte("sfp7")},
		},
	}
}

func TestStaticResultImplementsStateUpdate(t *testing.T) {
	t.Parallel()

	var _ StateUpdate = StaticResult{}
}

func TestStaticCollectorPoll_PropagatesNeighborDiscoveryFailures(t *testing.T) {
	registry, err := vendor.LoadRegistryFromEmbedded()
	if err != nil {
		t.Fatalf("LoadRegistryFromEmbedded() error = %v", err)
	}

	client := &scriptedCollectorClient{
		getResponses: map[string][]gosnmp.SnmpPDU{
			snmp.OidSysName: {
				{Name: snmp.OidSysName, Type: gosnmp.OctetString, Value: []byte("router-static")},
			},
			snmp.OidSysDescr: {
				{Name: snmp.OidSysDescr, Type: gosnmp.OctetString, Value: []byte("RouterOS RB5009")},
			},
			snmp.OidSysObjectID: {
				{Name: snmp.OidSysObjectID, Type: gosnmp.ObjectIdentifier, Value: "1.3.6.1.4.1.14988.1"},
			},
		},
		bulkWalkResponses: map[string][]gosnmp.SnmpPDU{
			snmp.OidHrProcessorLoad: {
				{Name: snmp.OidHrProcessorLoad + ".1", Type: gosnmp.Integer, Value: 30},
			},
			snmp.OidHrStorageType: {
				{Name: snmp.OidHrStorageType + ".1", Type: gosnmp.ObjectIdentifier, Value: snmp.OidHrStorageRam},
			},
			snmp.OidHrStorageAllocUnits: {
				{Name: snmp.OidHrStorageAllocUnits + ".1", Type: gosnmp.Integer, Value: 1},
			},
			snmp.OidHrStorageSize: {
				{Name: snmp.OidHrStorageSize + ".1", Type: gosnmp.Integer, Value: 200},
			},
			snmp.OidHrStorageUsed: {
				{Name: snmp.OidHrStorageUsed + ".1", Type: gosnmp.Integer, Value: 100},
			},
			snmp.OidEntPhySensorType: {
				{Name: snmp.OidEntPhySensorType + ".1", Type: gosnmp.Integer, Value: 8},
			},
			snmp.OidEntPhySensorValue: {
				{Name: snmp.OidEntPhySensorValue + ".1", Type: gosnmp.Integer, Value: 47},
			},
			snmp.OidIfDescr: {
				{Name: snmp.OidIfDescr + ".1", Type: gosnmp.OctetString, Value: []byte("ether1")},
			},
			snmp.OidIfName: {
				{Name: snmp.OidIfName + ".1", Type: gosnmp.OctetString, Value: []byte("ether1")},
			},
		},
		bulkWalkErrs: map[string]error{
			snmp.OidLLDPRemChassisId: errors.New("lldp walk failed"),
		},
	}
	collector := NewStaticCollector(registry, func(string, domain.SNMPCredentials, time.Duration, int) (SNMPClient, error) {
		return client, nil
	})

	result := collector.Poll(context.Background(), domain.Device{
		ID: uuid.New(),
		IP: "192.0.2.52",
		SNMPCredentials: domain.SNMPCredentials{
			Version: domain.SNMPVersionV2c,
			V2c:     &domain.SNMPv2cCredentials{Community: "public"},
		},
	}, time.Second, 1, domain.TopologyDiscoveryModeLLDP)

	if result.Err != nil {
		t.Fatalf("Err = %v, want nil", result.Err)
	}
	if len(result.Neighbors) != 0 {
		t.Fatalf("neighbor count = %d, want 0", len(result.Neighbors))
	}
	if !slices.Equal(result.NeighborDiscoveryProtocols, []domain.DiscoveryProtocol{domain.DiscoveryProtocolLLDP}) {
		t.Fatalf("NeighborDiscoveryProtocols = %v, want [lldp]", result.NeighborDiscoveryProtocols)
	}
	failure := findStaticNeighborDiscoveryFailure(result.NeighborDiscoveryFailures, domain.DiscoveryProtocolLLDP, snmp.OidLLDPRemChassisId)
	if failure == nil {
		t.Fatalf("expected propagated LLDP failure, got %#v", result.NeighborDiscoveryFailures)
	}
	if !failure.Critical {
		t.Fatalf("failure Critical = false, want true")
	}
	if failure.Error != "lldp walk failed" {
		t.Fatalf("failure Error = %q, want lldp walk failed", failure.Error)
	}
}

func TestStaticCollectorHasNoServiceOrRepositoryCollaborators(t *testing.T) {
	t.Parallel()

	typ := reflect.TypeOf(StaticCollector{})
	if typ.NumField() != 5 {
		t.Fatalf("field count = %d, want 5", typ.NumField())
	}

	wantFields := []string{"registry", "newClient", "now", "healthWalks", "staticWalks"}
	for i, want := range wantFields {
		if typ.Field(i).Name != want {
			t.Fatalf("field %d = %q, want %q", i, typ.Field(i).Name, want)
		}
		fieldType := strings.ToLower(typ.Field(i).Type.String())
		if strings.Contains(fieldType, "service") || strings.Contains(fieldType, "repo") {
			t.Fatalf("field %q type = %q, want no service or repository collaborator", typ.Field(i).Name, typ.Field(i).Type)
		}
	}
}

func findStaticNeighborDiscoveryFailure(failures []snmp.NeighborDiscoveryFailure, protocol domain.DiscoveryProtocol, oid string) *snmp.NeighborDiscoveryFailure {
	for i := range failures {
		if failures[i].Protocol == protocol && failures[i].OID == oid {
			return &failures[i]
		}
	}
	return nil
}

func TestStaticCollectorPoll_RecordsBulkWalkMetrics(t *testing.T) {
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
			snmp.OidSysName: {
				{Name: snmp.OidSysName, Type: gosnmp.OctetString, Value: []byte("router-static")},
			},
			snmp.OidSysDescr: {
				{Name: snmp.OidSysDescr, Type: gosnmp.OctetString, Value: []byte("RouterOS")},
			},
			snmp.OidSysObjectID: {
				{Name: snmp.OidSysObjectID, Type: gosnmp.ObjectIdentifier, Value: "1.3.6.1.4.1.14988.1"},
			},
		},
		bulkWalkResponses: map[string][]gosnmp.SnmpPDU{
			snmp.OidHrProcessorLoad: {
				{Name: snmp.OidHrProcessorLoad + ".1", Type: gosnmp.Integer, Value: 30},
			},
			snmp.OidHrStorageType: {
				{Name: snmp.OidHrStorageType + ".1", Type: gosnmp.ObjectIdentifier, Value: snmp.OidHrStorageRam},
			},
			snmp.OidHrStorageAllocUnits: {
				{Name: snmp.OidHrStorageAllocUnits + ".1", Type: gosnmp.Integer, Value: 1},
			},
			snmp.OidHrStorageSize: {
				{Name: snmp.OidHrStorageSize + ".1", Type: gosnmp.Integer, Value: 200},
			},
			snmp.OidHrStorageUsed: {
				{Name: snmp.OidHrStorageUsed + ".1", Type: gosnmp.Integer, Value: 100},
			},
			snmp.OidEntPhySensorType: {
				{Name: snmp.OidEntPhySensorType + ".1", Type: gosnmp.Integer, Value: 8},
			},
			snmp.OidEntPhySensorValue: {
				{Name: snmp.OidEntPhySensorValue + ".1", Type: gosnmp.Integer, Value: 47},
			},
			snmp.OidIfDescr: {
				{Name: snmp.OidIfDescr + ".1", Type: gosnmp.OctetString, Value: []byte("ether1")},
			},
			snmp.OidIfName: {
				{Name: snmp.OidIfName + ".1", Type: gosnmp.OctetString, Value: []byte("ether1")},
			},
		},
	}
	collector := NewStaticCollector(registry, func(string, domain.SNMPCredentials, time.Duration, int) (SNMPClient, error) {
		return client, nil
	})

	result := collector.Poll(context.Background(), domain.Device{
		ID: uuid.New(),
		IP: "192.0.2.51",
		SNMPCredentials: domain.SNMPCredentials{
			Version: domain.SNMPVersionV2c,
			V2c:     &domain.SNMPv2cCredentials{Community: "public"},
		},
	}, time.Second, 1, domain.TopologyDiscoveryModeOff)

	if result.Err != nil {
		t.Fatalf("Err = %v, want nil", result.Err)
	}
	if len(client.bulkWalkCalls) == 0 {
		t.Fatal("BulkWalk calls = 0, want static discovery walk attempts")
	}

	body := string(metrics.MarshalPrometheus())
	assertContainsCollectorMetric(t, body, `theia_snmp_collector_operations_total{collector="static",operation="if_descr_walk",result="success"} 1`)
	assertContainsCollectorMetric(t, body, `theia_snmp_collector_operation_seconds_count{collector="static",operation="if_descr_walk",result="success"} 1`)
	assertContainsCollectorMetric(t, body, `theia_snmp_collector_operations_total{collector="static",operation="if_speed_walk",result="success"} 1`)
	assertContainsCollectorMetric(t, body, `theia_snmp_collector_operation_seconds_count{collector="static",operation="if_speed_walk",result="success"} 1`)
	assertContainsCollectorMetric(t, body, `theia_snmp_collector_operations_total{collector="static",operation="if_admin_status_walk",result="success"} 1`)
	assertContainsCollectorMetric(t, body, `theia_snmp_collector_operation_seconds_count{collector="static",operation="if_admin_status_walk",result="success"} 1`)
	assertContainsCollectorMetric(t, body, `theia_snmp_collector_operations_total{collector="static",operation="if_oper_status_walk",result="success"} 1`)
	assertContainsCollectorMetric(t, body, `theia_snmp_collector_operation_seconds_count{collector="static",operation="if_oper_status_walk",result="success"} 1`)
	assertContainsCollectorMetric(t, body, `theia_snmp_collector_operations_total{collector="static",operation="if_name_walk",result="success"} 1`)
	assertContainsCollectorMetric(t, body, `theia_snmp_collector_operation_seconds_count{collector="static",operation="if_name_walk",result="success"} 1`)
	assertContainsCollectorMetric(t, body, `theia_snmp_collector_operations_total{collector="static",operation="if_high_speed_walk",result="success"} 1`)
	assertContainsCollectorMetric(t, body, `theia_snmp_collector_operation_seconds_count{collector="static",operation="if_high_speed_walk",result="success"} 1`)
	assertContainsCollectorMetric(t, body, `theia_snmp_collector_operations_total{collector="static",operation="cpu_walk",result="success"} 1`)
	assertContainsCollectorMetric(t, body, `theia_snmp_collector_operation_seconds_count{collector="static",operation="cpu_walk",result="success"} 1`)
	assertContainsCollectorMetric(t, body, `theia_snmp_collector_operations_total{collector="static",operation="memory_type_walk",result="success"} 1`)
	assertContainsCollectorMetric(t, body, `theia_snmp_collector_operations_total{collector="static",operation="memory_alloc_units_walk",result="success"} 1`)
	assertContainsCollectorMetric(t, body, `theia_snmp_collector_operations_total{collector="static",operation="memory_size_walk",result="success"} 1`)
	assertContainsCollectorMetric(t, body, `theia_snmp_collector_operations_total{collector="static",operation="memory_used_walk",result="success"} 1`)
	assertContainsCollectorMetric(t, body, `theia_snmp_collector_operations_total{collector="static",operation="temperature_sensor_type_walk",result="success"} 1`)
	assertContainsCollectorMetric(t, body, `theia_snmp_collector_operations_total{collector="static",operation="temperature_sensor_value_walk",result="success"} 1`)
	if strings.Contains(body, `collector="static",operation="if_table_walk"`) || strings.Contains(body, `collector="static",operation="if_x_table_walk"`) {
		t.Fatalf("metrics output unexpectedly recorded full interface table walks:\n%s", body)
	}
	if strings.Contains(body, `collector="static",operation="bulk_walk"`) {
		t.Fatalf("metrics output unexpectedly recorded bulk_walk for mapped static walks:\n%s", body)
	}
	if strings.Contains(body, `collector="static",operation="sysuptime_probe"`) {
		t.Fatalf("metrics output unexpectedly recorded static sysuptime_probe:\n%s", body)
	}
}

func TestStaticCollectorPoll_DiscoversIfTypeAndHydratesBootstrapVoltageAndSensors(t *testing.T) {
	registry, err := vendor.LoadRegistryFromEmbedded()
	if err != nil {
		t.Fatalf("LoadRegistryFromEmbedded() error = %v", err)
	}
	metrics := observability.ResetDefaultForTest()
	t.Cleanup(func() {
		observability.ResetDefaultForTest()
	})
	mikrotikOIDs := registry.ResolvePerformanceOIDs("mikrotik")

	t.Run("RouterOS v6 scalar voltage and temperature with ifType", func(t *testing.T) {
		client := &scriptedCollectorClient{
			getResponses: map[string][]gosnmp.SnmpPDU{
				snmp.OidSysName:               {{Name: snmp.OidSysName, Type: gosnmp.OctetString, Value: []byte("rb5009-v6")}},
				snmp.OidSysDescr:              {{Name: snmp.OidSysDescr, Type: gosnmp.OctetString, Value: []byte("RouterOS RB5009")}},
				snmp.OidSysObjectID:           {{Name: snmp.OidSysObjectID, Type: gosnmp.ObjectIdentifier, Value: "1.3.6.1.4.1.14988.1"}},
				mikrotikOIDs.TemperatureOID:   {{Name: mikrotikOIDs.TemperatureOID, Type: gosnmp.Integer, Value: -50}},
				mikrotikOIDs.VoltageOID:       {{Name: mikrotikOIDs.VoltageOID, Type: gosnmp.Integer, Value: 243}},
			},
			bulkWalkResponses: map[string][]gosnmp.SnmpPDU{
				snmp.OidIfDescr: {{Name: snmp.OidIfDescr + ".1", Type: gosnmp.OctetString, Value: []byte("ether1")}},
				snmp.OidIfType:  {{Name: snmp.OidIfType + ".1", Type: gosnmp.Integer, Value: 6}},
				snmp.OidIfName:  {{Name: snmp.OidIfName + ".1", Type: gosnmp.OctetString, Value: []byte("ether1")}},
			},
		}
		collector := NewStaticCollector(registry, func(string, domain.SNMPCredentials, time.Duration, int) (SNMPClient, error) {
			return client, nil
		})

		result := collector.Poll(context.Background(), domain.Device{
			ID: uuid.New(),
			IP: "192.0.2.80",
			SNMPCredentials: domain.SNMPCredentials{
				Version: domain.SNMPVersionV2c,
				V2c:     &domain.SNMPv2cCredentials{Community: "public"},
			},
		}, 2*time.Second, 0, domain.TopologyDiscoveryModeBootstrapOnce)

		if result.Err != nil {
			t.Fatalf("Err = %v, want nil", result.Err)
		}
		if len(result.Interfaces) != 1 || result.Interfaces[0].IfType != 6 {
			t.Fatalf("Interfaces = %#v, want IfType=6", result.Interfaces)
		}
		assertFloatPtrEqual(t, result.Metrics.TempCelsius, -5.0, "TempCelsius")
		assertFloatPtrEqual(t, result.Metrics.VoltageVolts, 24.3, "VoltageVolts")

		body := string(metrics.MarshalPrometheus())
		assertContainsCollectorMetric(t, body, `theia_snmp_collector_operations_total{collector="static",operation="if_type_walk",result="success"} 1`)
	})

	t.Run("RouterOS v7 mtxrGaugeTable hydrates sensors and voltage", func(t *testing.T) {
		client := &scriptedCollectorClient{
			getResponses: map[string][]gosnmp.SnmpPDU{
				snmp.OidSysName:             {{Name: snmp.OidSysName, Type: gosnmp.OctetString, Value: []byte("ccr-v7")}},
				snmp.OidSysDescr:            {{Name: snmp.OidSysDescr, Type: gosnmp.OctetString, Value: []byte("RouterOS CCR2004")}},
				snmp.OidSysObjectID:         {{Name: snmp.OidSysObjectID, Type: gosnmp.ObjectIdentifier, Value: "1.3.6.1.4.1.14988.1"}},
				mikrotikOIDs.TemperatureOID: {{Name: mikrotikOIDs.TemperatureOID, Type: gosnmp.NoSuchObject}},
				mikrotikOIDs.VoltageOID:     {{Name: mikrotikOIDs.VoltageOID, Type: gosnmp.NoSuchObject}},
			},
			bulkWalkResponses: map[string][]gosnmp.SnmpPDU{
				snmp.OidIfDescr: {{Name: snmp.OidIfDescr + ".1", Type: gosnmp.OctetString, Value: []byte("sfp-sfpplus1")}},
				snmp.OidIfType:  {{Name: snmp.OidIfType + ".1", Type: gosnmp.Integer, Value: 161}},
				snmp.OidIfName:  {{Name: snmp.OidIfName + ".1", Type: gosnmp.OctetString, Value: []byte("lag1")}},
				mikrotikOIDs.GaugeTableNameOID: {
					{Name: mikrotikOIDs.GaugeTableNameOID + ".1", Type: gosnmp.OctetString, Value: []byte("cpu-temperature")},
					{Name: mikrotikOIDs.GaugeTableNameOID + ".2", Type: gosnmp.OctetString, Value: []byte("voltage")},
				},
				mikrotikOIDs.GaugeTableValueOID: {
					{Name: mikrotikOIDs.GaugeTableValueOID + ".1", Type: gosnmp.Integer, Value: 49},
					{Name: mikrotikOIDs.GaugeTableValueOID + ".2", Type: gosnmp.Integer, Value: 245},
				},
				mikrotikOIDs.GaugeTableUnitOID: {
					{Name: mikrotikOIDs.GaugeTableUnitOID + ".1", Type: gosnmp.Integer, Value: 1},
					{Name: mikrotikOIDs.GaugeTableUnitOID + ".2", Type: gosnmp.Integer, Value: 3},
				},
			},
		}
		collector := NewStaticCollector(registry, func(string, domain.SNMPCredentials, time.Duration, int) (SNMPClient, error) {
			return client, nil
		})

		result := collector.Poll(context.Background(), domain.Device{
			ID: uuid.New(),
			IP: "192.0.2.81",
			SNMPCredentials: domain.SNMPCredentials{
				Version: domain.SNMPVersionV2c,
				V2c:     &domain.SNMPv2cCredentials{Community: "public"},
			},
		}, 2*time.Second, 0, domain.TopologyDiscoveryModeBootstrapOnce)

		if result.Err != nil {
			t.Fatalf("Err = %v, want nil", result.Err)
		}
		if len(result.Interfaces) != 1 || result.Interfaces[0].IfType != 161 {
			t.Fatalf("Interfaces = %#v, want IfType=161", result.Interfaces)
		}
		assertFloatPtrEqual(t, result.Metrics.TempCelsius, 49, "TempCelsius")
		assertFloatPtrEqual(t, result.Metrics.VoltageVolts, 24.5, "VoltageVolts")
		if len(result.Metrics.Sensors) != 2 {
			t.Fatalf("Sensors = %#v, want 2 sensors", result.Metrics.Sensors)
		}
	})
}
