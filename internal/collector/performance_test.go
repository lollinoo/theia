package collector

// This file exercises performance behavior so refactors preserve the documented contract.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/gosnmp/gosnmp"

	"github.com/lollinoo/theia/internal/domain"
	"github.com/lollinoo/theia/internal/logging"
	"github.com/lollinoo/theia/internal/observability"
	"github.com/lollinoo/theia/internal/snmp"
	"github.com/lollinoo/theia/internal/vendor"
)

func captureCollectorDebugLogs(t *testing.T) *bytes.Buffer {
	t.Helper()

	var buf bytes.Buffer
	originalWriter := log.Writer()
	originalFlags := log.Flags()
	log.SetOutput(&buf)
	log.SetFlags(0)
	logging.Configure("debug")
	t.Cleanup(func() {
		logging.Configure("info")
		log.SetOutput(originalWriter)
		log.SetFlags(originalFlags)
	})
	return &buf
}

type scriptedPerformanceClient struct {
	getResponses      map[string][]gosnmp.SnmpPDU
	bulkWalkResponses map[string][]gosnmp.SnmpPDU
	bulkWalkErrs      map[string]error
	getErr            error
	bulkWalkErr       error
	getCalls          []string
	bulkWalkCalls     []string
	connectErr        error
	connectCalls      int
	closeCalls        int
}

func (c *scriptedPerformanceClient) Get(oids []string) ([]gosnmp.SnmpPDU, error) {
	c.getCalls = append(c.getCalls, oids...)
	if c.getErr != nil {
		return nil, c.getErr
	}
	var pdus []gosnmp.SnmpPDU
	for _, oid := range oids {
		pdus = append(pdus, c.getResponses[oid]...)
	}
	return pdus, nil
}

func (c *scriptedPerformanceClient) BulkWalk(rootOID string) ([]gosnmp.SnmpPDU, error) {
	c.bulkWalkCalls = append(c.bulkWalkCalls, rootOID)
	if err := c.bulkWalkErrs[rootOID]; err != nil {
		return nil, err
	}
	if c.bulkWalkErr != nil {
		return nil, c.bulkWalkErr
	}
	return c.bulkWalkResponses[rootOID], nil
}

func (c *scriptedPerformanceClient) Connect() error {
	c.connectCalls++
	return c.connectErr
}

func (c *scriptedPerformanceClient) Close() error {
	c.closeCalls++
	return nil
}

func TestPerformanceCollectorPoll(t *testing.T) {
	t.Parallel()

	registry, err := vendor.LoadRegistryFromEmbedded()
	if err != nil {
		t.Fatalf("LoadRegistryFromEmbedded() error = %v", err)
	}

	collectedAt := time.Date(2026, 4, 12, 14, 10, 0, 0, time.FixedZone("plus2", 2*60*60))
	timeout := 7 * time.Second
	retries := 3

	type ctorCall struct {
		target  string
		creds   domain.SNMPCredentials
		timeout time.Duration
		retries int
	}

	tests := []struct {
		name      string
		device    domain.Device
		newClient func() *scriptedPerformanceClient
		assert    func(t *testing.T, result PerformanceResult, client *scriptedPerformanceClient, calls []ctorCall)
	}{
		{
			name: "happy path returns metrics and counters",
			device: domain.Device{
				ID:     uuid.New(),
				IP:     "192.0.2.10",
				Vendor: "",
				SNMPCredentials: domain.SNMPCredentials{
					Version: domain.SNMPVersionV2c,
					V2c:     &domain.SNMPv2cCredentials{Community: "public"},
				},
				Interfaces: []domain.Interface{
					{IfIndex: 1, IfName: "ether1", Speed: 1_000_000_000},
					{IfIndex: 2, IfDescr: "Ethernet2", Speed: 2_000_000_000},
					{IfIndex: 3, IfName: "loopback0"},
				},
			},
			newClient: func() *scriptedPerformanceClient {
				return newMetricsClient(registry, true)
			},
			assert: func(t *testing.T, result PerformanceResult, client *scriptedPerformanceClient, calls []ctorCall) {
				t.Helper()

				if len(calls) != 1 {
					t.Fatalf("newClient calls = %d, want 1", len(calls))
				}
				if calls[0].target != "192.0.2.10" {
					t.Fatalf("target = %q, want %q", calls[0].target, "192.0.2.10")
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
				if result.Metrics.UptimeSecs != nil {
					t.Fatalf("UptimeSecs = %v, want nil", *result.Metrics.UptimeSecs)
				}
				if len(client.getCalls) != 0 {
					t.Fatalf("Get calls = %v, want none from performance poll", client.getCalls)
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
						t.Fatalf("BulkWalk calls = %v, want no performance device-health walk %s", client.bulkWalkCalls, oid)
					}
				}
				if len(result.Counters) != 3 {
					t.Fatalf("counter count = %d, want 3", len(result.Counters))
				}
				countersByName := make(map[string]InterfaceCounterSnapshot, len(result.Counters))
				for _, counter := range result.Counters {
					countersByName[counter.IfName] = counter
				}
				if countersByName["ether1"].SpeedBps != 1_000_000_000 {
					t.Fatalf("ether1 SpeedBps = %d, want %d", countersByName["ether1"].SpeedBps, int64(1_000_000_000))
				}
				if countersByName["Ethernet2"].SpeedBps != 2_000_000_000 {
					t.Fatalf("Ethernet2 SpeedBps = %d, want %d", countersByName["Ethernet2"].SpeedBps, int64(2_000_000_000))
				}
				if countersByName["loopback0"].SpeedBps != 0 {
					t.Fatalf("loopback0 SpeedBps = %d, want 0", countersByName["loopback0"].SpeedBps)
				}
				if !isZeroPrometheusEnrichment(result.Enrichment) {
					t.Fatalf("Enrichment = %#v, want zero value", result.Enrichment)
				}
			},
		},
		{
			name: "partial results leave missing metrics nil",
			device: domain.Device{
				ID:     uuid.New(),
				IP:     "192.0.2.11",
				Vendor: "default",
				SNMPCredentials: domain.SNMPCredentials{
					Version: domain.SNMPVersionV2c,
					V2c:     &domain.SNMPv2cCredentials{Community: "public"},
				},
			},
			newClient: func() *scriptedPerformanceClient {
				return newPartialMetricsClient(registry)
			},
			assert: func(t *testing.T, result PerformanceResult, client *scriptedPerformanceClient, _ []ctorCall) {
				t.Helper()

				if result.Err != nil {
					t.Fatalf("Err = %v, want nil", result.Err)
				}
				if result.Metrics.CPUPercent != nil {
					t.Fatalf("CPUPercent = %v, want nil", *result.Metrics.CPUPercent)
				}
				if result.Metrics.MemPercent != nil {
					t.Fatalf("MemPercent = %v, want nil", *result.Metrics.MemPercent)
				}
				if result.Metrics.TempCelsius != nil {
					t.Fatalf("TempCelsius = %v, want nil", *result.Metrics.TempCelsius)
				}
				if result.Metrics.UptimeSecs != nil {
					t.Fatalf("UptimeSecs = %v, want nil", *result.Metrics.UptimeSecs)
				}
				if client.closeCalls != 1 {
					t.Fatalf("close calls = %d, want 1", client.closeCalls)
				}
			},
		},
		{
			name: "connect failure returns error without fabricated data",
			device: domain.Device{
				ID:     uuid.New(),
				IP:     "192.0.2.12",
				Vendor: "default",
				SNMPCredentials: domain.SNMPCredentials{
					Version: domain.SNMPVersionV2c,
					V2c:     &domain.SNMPv2cCredentials{Community: "public"},
				},
			},
			newClient: func() *scriptedPerformanceClient {
				return &scriptedPerformanceClient{connectErr: errors.New("connect failed")}
			},
			assert: func(t *testing.T, result PerformanceResult, client *scriptedPerformanceClient, _ []ctorCall) {
				t.Helper()

				if result.Err == nil {
					t.Fatal("expected error")
				}
				if result.Metrics.CPUPercent != nil || result.Metrics.MemPercent != nil || result.Metrics.TempCelsius != nil || result.Metrics.UptimeSecs != nil {
					t.Fatalf("Metrics = %#v, want zero value pointers", result.Metrics)
				}
				if len(result.Counters) != 0 {
					t.Fatalf("counter count = %d, want 0", len(result.Counters))
				}
				if client.closeCalls != 0 {
					t.Fatalf("close calls = %d, want 0", client.closeCalls)
				}
			},
		},
		{
			name: "all SNMP reads failing returns error instead of no data success",
			device: domain.Device{
				ID:     uuid.New(),
				IP:     "192.0.2.14",
				Vendor: "default",
				SNMPCredentials: domain.SNMPCredentials{
					Version: domain.SNMPVersionV2c,
					V2c:     &domain.SNMPv2cCredentials{Community: "public"},
				},
				Interfaces: []domain.Interface{
					{IfIndex: 1, IfName: "ether1"},
				},
			},
			newClient: func() *scriptedPerformanceClient {
				return &scriptedPerformanceClient{
					bulkWalkErr: errors.New("walk timeout"),
				}
			},
			assert: func(t *testing.T, result PerformanceResult, client *scriptedPerformanceClient, _ []ctorCall) {
				t.Helper()

				if result.Err == nil {
					t.Fatal("Err = nil, want all-read failure")
				}
				if result.Metrics.CPUPercent != nil || result.Metrics.MemPercent != nil || result.Metrics.TempCelsius != nil || result.Metrics.UptimeSecs != nil {
					t.Fatalf("Metrics = %#v, want zero value pointers", result.Metrics)
				}
				if len(result.Counters) != 0 {
					t.Fatalf("counter count = %d, want 0", len(result.Counters))
				}
				if len(client.getCalls) != 0 {
					t.Fatalf("Get calls = %v, want none from performance poll", client.getCalls)
				}
				if !slices.Contains(client.bulkWalkCalls, snmp.OidIfHCInOctets) || !slices.Contains(client.bulkWalkCalls, snmp.OidIfHCOutOctets) {
					t.Fatalf("BulkWalk calls = %v, want counter walk attempts", client.bulkWalkCalls)
				}
				if client.closeCalls != 1 {
					t.Fatalf("close calls = %d, want 1", client.closeCalls)
				}
			},
		},
		{
			name: "enrichment stays zero value",
			device: domain.Device{
				ID:     uuid.New(),
				IP:     "192.0.2.13",
				Vendor: "default",
				SNMPCredentials: domain.SNMPCredentials{
					Version: domain.SNMPVersionV2c,
					V2c:     &domain.SNMPv2cCredentials{Community: "public"},
				},
			},
			newClient: func() *scriptedPerformanceClient {
				return newPartialMetricsClient(registry)
			},
			assert: func(t *testing.T, result PerformanceResult, _ *scriptedPerformanceClient, _ []ctorCall) {
				t.Helper()

				if !isZeroPrometheusEnrichment(result.Enrichment) {
					t.Fatalf("Enrichment = %#v, want zero value", result.Enrichment)
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := tt.newClient()
			var calls []ctorCall

			collector := NewPerformanceCollector(registry, func(target string, creds domain.SNMPCredentials, gotTimeout time.Duration, gotRetries int) (SNMPClient, error) {
				calls = append(calls, ctorCall{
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
			if result.Metrics.DeviceID != tt.device.ID {
				t.Fatalf("Metrics.DeviceID = %s, want %s", result.Metrics.DeviceID, tt.device.ID)
			}
			if !result.Metrics.CollectedAt.Equal(collectedAt.UTC()) {
				t.Fatalf("Metrics.CollectedAt = %s, want %s", result.Metrics.CollectedAt, collectedAt.UTC())
			}

			tt.assert(t, result, client, calls)
		})
	}
}

func TestInstrumentedSNMPBulkWalkClient_DebugLogsFailedOperation(t *testing.T) {
	logs := captureCollectorDebugLogs(t)
	client := instrumentedSNMPBulkWalkClient{
		delegate:  &scriptedPerformanceClient{bulkWalkErr: errors.New("timeout waiting for response")},
		collector: "performance",
	}

	_, err := client.BulkWalk(".1.3.6.1.2.1.2")

	if err == nil {
		t.Fatal("expected bulk walk error")
	}
	output := logs.String()
	if !strings.Contains(output, "DEBUG snmp collector operation collector=performance operation=bulk_walk result=timeout") {
		t.Fatalf("debug output missing failed SNMP operation: %q", output)
	}
	if strings.Contains(output, ".1.3.6.1.2.1.2") {
		t.Fatalf("debug output should not include raw OID: %q", output)
	}
}

func TestInstrumentedSNMPBulkWalkClient_RecordsDeviceOperationMetrics(t *testing.T) {
	metrics := observability.ResetDefaultForTest()
	t.Cleanup(func() {
		observability.ResetDefaultForTest()
	})

	client := instrumentedSNMPBulkWalkClient{
		delegate: &scriptedPerformanceClient{
			bulkWalkResponses: map[string][]gosnmp.SnmpPDU{
				".1.3.6.1.2.1.2.2.1.10": {{Name: ".1.3.6.1.2.1.2.2.1.10.1", Value: uint64(42)}},
			},
		},
		collector:          "performance",
		bulkWalkOperations: map[string]string{".1.3.6.1.2.1.2.2.1.10": "if_hc_in_octets_walk"},
		deviceLabels: snmpCollectorDeviceLabels{
			ID:     "4f1eedbe-fd7d-4de4-ab30-68f2cf4c78c9",
			Name:   "edge-router-01",
			Target: "192.0.2.31",
		},
		slowThreshold: time.Nanosecond,
	}

	if _, err := client.BulkWalk(".1.3.6.1.2.1.2.2.1.10"); err != nil {
		t.Fatalf("BulkWalk() error = %v", err)
	}

	body := string(metrics.MarshalPrometheus())
	assertContainsCollectorMetric(t, body, `theia_snmp_collector_device_operation_last_duration_seconds{collector="performance",device="edge-router-01",device_id="4f1eedbe-fd7d-4de4-ab30-68f2cf4c78c9",operation="if_hc_in_octets_walk",result="success",target="192.0.2.31"}`)
	assertContainsCollectorMetric(t, body, `theia_snmp_collector_device_slow_operations_total{collector="performance",device="edge-router-01",device_id="4f1eedbe-fd7d-4de4-ab30-68f2cf4c78c9",operation="if_hc_in_octets_walk",result="success",target="192.0.2.31"} 1`)
	assertContainsCollectorMetric(t, body, `theia_snmp_collector_operations_total{collector="performance",operation="if_hc_in_octets_walk",result="success"} 1`)
}

func TestInstrumentedSNMPBulkWalkClient_BulkWalkEachRecordsDeviceOperationMetrics(t *testing.T) {
	metrics := observability.ResetDefaultForTest()
	t.Cleanup(func() {
		observability.ResetDefaultForTest()
	})

	client := instrumentedSNMPBulkWalkClient{
		delegate: &scriptedPerformanceClient{
			bulkWalkResponses: map[string][]gosnmp.SnmpPDU{
				".1.3.6.1.2.1.2.2.1.10": {{Name: ".1.3.6.1.2.1.2.2.1.10.1", Value: uint64(42)}},
			},
		},
		collector:          "performance",
		bulkWalkOperations: map[string]string{".1.3.6.1.2.1.2.2.1.10": "if_hc_in_octets_walk"},
		deviceLabels: snmpCollectorDeviceLabels{
			ID:     "4f1eedbe-fd7d-4de4-ab30-68f2cf4c78c9",
			Name:   "edge-router-01",
			Target: "192.0.2.31",
		},
		slowThreshold: time.Nanosecond,
	}

	visited := 0
	if err := client.BulkWalkEach(".1.3.6.1.2.1.2.2.1.10", func(gosnmp.SnmpPDU) error {
		visited++
		return nil
	}); err != nil {
		t.Fatalf("BulkWalkEach() error = %v", err)
	}
	if visited != 1 {
		t.Fatalf("visited PDUs = %d, want 1", visited)
	}

	body := string(metrics.MarshalPrometheus())
	assertContainsCollectorMetric(t, body, `theia_snmp_collector_device_operation_last_duration_seconds{collector="performance",device="edge-router-01",device_id="4f1eedbe-fd7d-4de4-ab30-68f2cf4c78c9",operation="if_hc_in_octets_walk",result="success",target="192.0.2.31"}`)
	assertContainsCollectorMetric(t, body, `theia_snmp_collector_device_slow_operations_total{collector="performance",device="edge-router-01",device_id="4f1eedbe-fd7d-4de4-ab30-68f2cf4c78c9",operation="if_hc_in_octets_walk",result="success",target="192.0.2.31"} 1`)
	assertContainsCollectorMetric(t, body, `theia_snmp_collector_operations_total{collector="performance",operation="if_hc_in_octets_walk",result="success"} 1`)
}

func TestPerformanceCollectorPoll_DoesNotProbeSysUpTime(t *testing.T) {
	registry, err := vendor.LoadRegistryFromEmbedded()
	if err != nil {
		t.Fatalf("LoadRegistryFromEmbedded() error = %v", err)
	}
	metrics := observability.ResetDefaultForTest()
	t.Cleanup(func() {
		observability.ResetDefaultForTest()
	})

	client := newMetricsClient(registry, false)
	collector := NewPerformanceCollector(registry, func(string, domain.SNMPCredentials, time.Duration, int) (SNMPClient, error) {
		return client, nil
	})

	result := collector.Poll(context.Background(), domain.Device{
		ID:     uuid.New(),
		IP:     "192.0.2.30",
		Vendor: "default",
		SNMPCredentials: domain.SNMPCredentials{
			Version: domain.SNMPVersionV2c,
			V2c:     &domain.SNMPv2cCredentials{Community: "public"},
		},
		Interfaces: []domain.Interface{
			{IfIndex: 1, IfName: "ether1"},
		},
	}, time.Second, 1)

	if result.Err != nil {
		t.Fatalf("Err = %v, want nil", result.Err)
	}
	if len(client.getCalls) != 0 {
		t.Fatalf("Get calls = %v, want none from performance poll", client.getCalls)
	}

	body := string(metrics.MarshalPrometheus())
	if strings.Contains(body, `collector="performance",operation="sysuptime_probe"`) {
		t.Fatalf("metrics output unexpectedly recorded performance sysuptime_probe:\n%s", body)
	}
	if strings.Contains(body, `theia_snmp_collector_early_exit_total{collector="performance",reason="sysuptime_probe_failed"}`) {
		t.Fatalf("metrics output unexpectedly recorded performance sysUpTime early exit:\n%s", body)
	}
	assertContainsCollectorMetric(t, body, `theia_snmp_collector_operations_total{collector="performance",operation="if_hc_in_octets_walk",result="success"} 1`)
}

func TestPerformanceCollectorPoll_RecordsBulkWalkMetrics(t *testing.T) {
	registry, err := vendor.LoadRegistryFromEmbedded()
	if err != nil {
		t.Fatalf("LoadRegistryFromEmbedded() error = %v", err)
	}
	metrics := observability.ResetDefaultForTest()
	t.Cleanup(func() {
		observability.ResetDefaultForTest()
	})

	client := newMetricsClient(registry, true)
	collector := NewPerformanceCollector(registry, func(string, domain.SNMPCredentials, time.Duration, int) (SNMPClient, error) {
		return client, nil
	})

	result := collector.Poll(context.Background(), domain.Device{
		ID:     uuid.New(),
		IP:     "192.0.2.31",
		Vendor: "default",
		SNMPCredentials: domain.SNMPCredentials{
			Version: domain.SNMPVersionV2c,
			V2c:     &domain.SNMPv2cCredentials{Community: "public"},
		},
		Interfaces: []domain.Interface{
			{IfIndex: 1, IfName: "ether1"},
			{IfIndex: 2, IfName: "Ethernet2"},
			{IfIndex: 3, IfName: "loopback0"},
		},
	}, time.Second, 1)

	if result.Err != nil {
		t.Fatalf("Err = %v, want nil", result.Err)
	}
	if len(client.bulkWalkCalls) == 0 {
		t.Fatal("BulkWalk calls = 0, want full performance poll attempts")
	}

	body := string(metrics.MarshalPrometheus())
	if strings.Contains(body, `collector="performance",operation="sysuptime_probe"`) {
		t.Fatalf("metrics output unexpectedly recorded performance sysuptime_probe:\n%s", body)
	}
	assertContainsCollectorMetric(t, body, `theia_snmp_collector_operations_total{collector="performance",operation="if_hc_in_octets_walk",result="success"} 1`)
	assertContainsCollectorMetric(t, body, `theia_snmp_collector_operation_seconds_count{collector="performance",operation="if_hc_in_octets_walk",result="success"} 1`)
	if strings.Contains(body, `collector="performance",operation="bulk_walk"`) {
		t.Fatalf("metrics output unexpectedly recorded bulk_walk for mapped performance walks:\n%s", body)
	}
}

func TestPerformanceCollectorPoll_SkipsResolvedCPUWalkOperation(t *testing.T) {
	const customCPUOID = ".1.3.6.1.4.1.9999.100.1"

	registry := performanceTestRegistry(t, "custom", vendor.PerformanceOIDs{
		CPUOID: customCPUOID,
	})
	metrics := observability.ResetDefaultForTest()
	t.Cleanup(func() {
		observability.ResetDefaultForTest()
	})

	client := newMetricsClientForVendor(registry, "custom", false)
	collector := NewPerformanceCollector(registry, func(string, domain.SNMPCredentials, time.Duration, int) (SNMPClient, error) {
		return client, nil
	})

	result := collector.Poll(context.Background(), domain.Device{
		ID:     uuid.New(),
		IP:     "192.0.2.32",
		Vendor: "custom",
		SNMPCredentials: domain.SNMPCredentials{
			Version: domain.SNMPVersionV2c,
			V2c:     &domain.SNMPv2cCredentials{Community: "public"},
		},
	}, time.Second, 1)

	if result.Err != nil {
		t.Fatalf("Err = %v, want nil", result.Err)
	}
	if slices.Contains(client.bulkWalkCalls, customCPUOID) {
		t.Fatalf("BulkWalk calls = %v, want no custom CPU walk in performance", client.bulkWalkCalls)
	}
	if result.Metrics.CPUPercent != nil || result.Metrics.MemPercent != nil || result.Metrics.TempCelsius != nil {
		t.Fatalf("device-health metrics = %#v, want nil values from performance poll", result.Metrics)
	}

	body := string(metrics.MarshalPrometheus())
	if strings.Contains(body, `collector="performance",operation="cpu_walk"`) {
		t.Fatalf("metrics output unexpectedly recorded performance cpu_walk:\n%s", body)
	}
	if strings.Contains(body, `collector="performance",operation="bulk_walk"`) {
		t.Fatalf("metrics output unexpectedly recorded bulk_walk for mapped performance walks:\n%s", body)
	}
}

func TestPerformanceCollectorPoll_UsesCachedInterfaceNamesForCounters(t *testing.T) {
	registry, err := vendor.LoadRegistryFromEmbedded()
	if err != nil {
		t.Fatalf("LoadRegistryFromEmbedded() error = %v", err)
	}

	client := newMetricsClient(registry, false)
	delete(client.bulkWalkResponses, snmp.OidIfName)
	delete(client.bulkWalkResponses, snmp.OidIfDescr)
	client.bulkWalkResponses[snmp.OidIfHCInOctets] = []gosnmp.SnmpPDU{
		{Name: snmp.OidIfHCInOctets + ".7", Value: uint64(777)},
		{Name: snmp.OidIfHCInOctets + ".9", Value: uint64(999)},
	}
	client.bulkWalkResponses[snmp.OidIfHCOutOctets] = []gosnmp.SnmpPDU{
		{Name: snmp.OidIfHCOutOctets + ".7", Value: uint64(1777)},
		{Name: snmp.OidIfHCOutOctets + ".9", Value: uint64(1999)},
	}

	collector := NewPerformanceCollector(registry, func(string, domain.SNMPCredentials, time.Duration, int) (SNMPClient, error) {
		return client, nil
	})

	result := collector.Poll(context.Background(), domain.Device{
		ID:     uuid.New(),
		IP:     "192.0.2.33",
		Vendor: "default",
		SNMPCredentials: domain.SNMPCredentials{
			Version: domain.SNMPVersionV2c,
			V2c:     &domain.SNMPv2cCredentials{Community: "public"},
		},
		Interfaces: []domain.Interface{
			{IfIndex: 7, IfName: "sfp7", Speed: 10_000_000_000},
			{IfIndex: 9, IfDescr: "ether9", Speed: 1_000_000_000},
		},
	}, time.Second, 1)

	if result.Err != nil {
		t.Fatalf("Err = %v, want nil", result.Err)
	}
	if slices.Contains(client.bulkWalkCalls, snmp.OidIfName) || slices.Contains(client.bulkWalkCalls, snmp.OidIfDescr) {
		t.Fatalf("BulkWalk calls = %v, want cached interface names without ifName/ifDescr walks", client.bulkWalkCalls)
	}
	if !slices.Contains(client.bulkWalkCalls, snmp.OidIfHCInOctets) || !slices.Contains(client.bulkWalkCalls, snmp.OidIfHCOutOctets) {
		t.Fatalf("BulkWalk calls = %v, want octet counter walks", client.bulkWalkCalls)
	}
	if len(result.Counters) != 2 {
		t.Fatalf("counter count = %d, want 2", len(result.Counters))
	}
	countersByName := make(map[string]InterfaceCounterSnapshot, len(result.Counters))
	for _, counter := range result.Counters {
		countersByName[counter.IfName] = counter
	}
	if countersByName["sfp7"].InOctets != 777 || countersByName["sfp7"].OutOctets != 1777 || countersByName["sfp7"].SpeedBps != 10_000_000_000 {
		t.Fatalf("sfp7 counter = %#v, want cached name, counters, and speed", countersByName["sfp7"])
	}
	if countersByName["ether9"].InOctets != 999 || countersByName["ether9"].OutOctets != 1999 || countersByName["ether9"].SpeedBps != 1_000_000_000 {
		t.Fatalf("ether9 counter = %#v, want cached descr fallback, counters, and speed", countersByName["ether9"])
	}
}

func TestPerformanceCollectorPoll_SkipsInterfaceCountersWithoutCachedIndexes(t *testing.T) {
	registry, err := vendor.LoadRegistryFromEmbedded()
	if err != nil {
		t.Fatalf("LoadRegistryFromEmbedded() error = %v", err)
	}

	client := newMetricsClient(registry, false)
	collector := NewPerformanceCollector(registry, func(string, domain.SNMPCredentials, time.Duration, int) (SNMPClient, error) {
		return client, nil
	})

	result := collector.Poll(context.Background(), domain.Device{
		ID:     uuid.New(),
		IP:     "192.0.2.34",
		Vendor: "default",
		SNMPCredentials: domain.SNMPCredentials{
			Version: domain.SNMPVersionV2c,
			V2c:     &domain.SNMPv2cCredentials{Community: "public"},
		},
		Interfaces: []domain.Interface{
			{IfName: "ether1", Speed: 1_000_000_000},
			{IfDescr: "ether2", Speed: 1_000_000_000},
		},
	}, time.Second, 1)

	if result.Err != nil {
		t.Fatalf("Err = %v, want nil from counter-only no-op", result.Err)
	}
	if len(result.Counters) != 0 {
		t.Fatalf("counter count = %d, want none without cached ifIndex mappings", len(result.Counters))
	}
	for _, oid := range []string{snmp.OidIfName, snmp.OidIfDescr, snmp.OidIfHCInOctets, snmp.OidIfHCOutOctets} {
		if slices.Contains(client.bulkWalkCalls, oid) {
			t.Fatalf("BulkWalk calls = %v, want no interface walks without cached ifIndex mappings", client.bulkWalkCalls)
		}
	}
}

func TestPerformanceCollectorPoll_SkipsDeviceHealthWalksWhenCountersAreAvailable(t *testing.T) {
	registry, err := vendor.LoadRegistryFromEmbedded()
	if err != nil {
		t.Fatalf("LoadRegistryFromEmbedded() error = %v", err)
	}

	client := newMetricsClient(registry, true)
	collector := NewPerformanceCollector(registry, func(string, domain.SNMPCredentials, time.Duration, int) (SNMPClient, error) {
		return client, nil
	})

	result := collector.Poll(context.Background(), domain.Device{
		ID:     uuid.New(),
		IP:     "192.0.2.35",
		Vendor: "default",
		SNMPCredentials: domain.SNMPCredentials{
			Version: domain.SNMPVersionV2c,
			V2c:     &domain.SNMPv2cCredentials{Community: "public"},
		},
		Interfaces: []domain.Interface{
			{IfIndex: 1, IfName: "ether1", Speed: 1_000_000_000},
		},
	}, time.Second, 1)

	if result.Err != nil {
		t.Fatalf("Err = %v, want nil from counter data", result.Err)
	}
	if result.Metrics.CPUPercent != nil || result.Metrics.MemPercent != nil || result.Metrics.TempCelsius != nil {
		t.Fatalf("device-health metrics = %#v, want nil values from performance poll", result.Metrics)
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
			t.Fatalf("BulkWalk calls = %v, want no performance device-health walk %s", client.bulkWalkCalls, oid)
		}
	}
	if !slices.Contains(client.bulkWalkCalls, snmp.OidIfHCInOctets) || !slices.Contains(client.bulkWalkCalls, snmp.OidIfHCOutOctets) {
		t.Fatalf("BulkWalk calls = %v, want interface counter walks to remain in performance", client.bulkWalkCalls)
	}
}

type scriptedCounterCooldownPolicy struct {
	skipOperations map[string]bool
	shouldSkipOps  []string
	records        []counterCooldownRecord
}

type counterCooldownRecord struct {
	deviceID         uuid.UUID
	operation        string
	result           string
	expectedInterval time.Duration
}

func (p *scriptedCounterCooldownPolicy) ShouldSkipCounterWalk(_ uuid.UUID, operation string, _ time.Time) bool {
	p.shouldSkipOps = append(p.shouldSkipOps, operation)
	return p.skipOperations[operation]
}

func (p *scriptedCounterCooldownPolicy) RecordCounterWalkResult(deviceID uuid.UUID, operation string, result string, _ time.Time, expectedInterval time.Duration) {
	p.records = append(p.records, counterCooldownRecord{
		deviceID:         deviceID,
		operation:        operation,
		result:           result,
		expectedInterval: expectedInterval,
	})
}

func TestPerformanceCollectorPollWithOptions_CounterTimeoutArmsCooldown(t *testing.T) {
	registry, err := vendor.LoadRegistryFromEmbedded()
	if err != nil {
		t.Fatalf("LoadRegistryFromEmbedded() error = %v", err)
	}

	deviceID := uuid.New()
	client := newMetricsClient(registry, false)
	client.bulkWalkErrs = map[string]error{
		snmp.OidIfHCInOctets:  errors.New("timeout waiting for ifHCInOctets"),
		snmp.OidIfHCOutOctets: errors.New("timeout waiting for ifHCOutOctets"),
	}
	policy := &scriptedCounterCooldownPolicy{}
	collector := NewPerformanceCollector(registry, func(string, domain.SNMPCredentials, time.Duration, int) (SNMPClient, error) {
		return client, nil
	})

	result := collector.PollWithOptions(context.Background(), counterCooldownTestDevice(deviceID), time.Second, 1, PerformancePollOptions{
		ExpectedInterval: 30 * time.Second,
		CounterCooldown:  policy,
	})

	if result.Err == nil {
		t.Fatal("Err = nil, want timeout error")
	}
	if len(result.Counters) != 0 {
		t.Fatalf("counter count = %d, want 0 after failed counter walks", len(result.Counters))
	}
	if len(client.getCalls) != 0 {
		t.Fatalf("Get calls = %v, want none from performance poll", client.getCalls)
	}
	if !slices.Contains(client.bulkWalkCalls, snmp.OidIfHCInOctets) || !slices.Contains(client.bulkWalkCalls, snmp.OidIfHCOutOctets) {
		t.Fatalf("BulkWalk calls = %v, want both HC counter walks attempted", client.bulkWalkCalls)
	}
	assertCounterCooldownRecord(t, policy.records, deviceID, "if_hc_in_octets_walk", "timeout", 30*time.Second)
	assertCounterCooldownRecord(t, policy.records, deviceID, "if_hc_out_octets_walk", "timeout", 30*time.Second)
}

func TestPerformanceCollectorPollWithOptions_CooldownSkipReturnsSuccessWithoutReads(t *testing.T) {
	registry, err := vendor.LoadRegistryFromEmbedded()
	if err != nil {
		t.Fatalf("LoadRegistryFromEmbedded() error = %v", err)
	}
	metrics := observability.ResetDefaultForTest()
	t.Cleanup(func() {
		observability.ResetDefaultForTest()
	})

	deviceID := uuid.New()
	client := newMetricsClient(registry, false)
	policy := &scriptedCounterCooldownPolicy{
		skipOperations: map[string]bool{
			"if_hc_in_octets_walk": true,
		},
	}
	collector := NewPerformanceCollector(registry, func(string, domain.SNMPCredentials, time.Duration, int) (SNMPClient, error) {
		return client, nil
	})

	result := collector.PollWithOptions(context.Background(), counterCooldownTestDevice(deviceID), time.Second, 1, PerformancePollOptions{
		ExpectedInterval: 30 * time.Second,
		CounterCooldown:  policy,
	})

	if result.Err != nil {
		t.Fatalf("Err = %v, want nil during cooldown skip", result.Err)
	}
	if len(result.Counters) != 0 {
		t.Fatalf("counter count = %d, want 0 during cooldown skip", len(result.Counters))
	}
	if len(client.getCalls) != 0 {
		t.Fatalf("Get calls = %v, want none from performance poll", client.getCalls)
	}
	if len(client.bulkWalkCalls) != 0 {
		t.Fatalf("BulkWalk calls = %v, want no HC walks during cooldown", client.bulkWalkCalls)
	}
	assertCounterCooldownRecord(t, policy.records, deviceID, "if_hc_in_octets_walk", "skipped_cooldown", 30*time.Second)
	assertCounterCooldownRecord(t, policy.records, deviceID, "if_hc_out_octets_walk", "skipped_cooldown", 30*time.Second)

	body := string(metrics.MarshalPrometheus())
	if strings.Contains(body, `collector="performance",operation="sysuptime_probe"`) {
		t.Fatalf("metrics output unexpectedly recorded performance sysuptime_probe:\n%s", body)
	}
	assertContainsCollectorMetric(t, body, `theia_snmp_collector_operations_total{collector="performance",operation="if_hc_in_octets_walk",result="skipped_cooldown"} 1`)
	assertContainsCollectorMetric(t, body, `theia_snmp_collector_operations_total{collector="performance",operation="if_hc_out_octets_walk",result="skipped_cooldown"} 1`)
	assertContainsCollectorMetric(t, body, `theia_snmp_collector_early_exit_total{collector="performance",reason="if_hc_counter_walk_cooldown"} 1`)
}

func TestPerformanceCollectorPollWithOptions_CounterSuccessClearsCooldown(t *testing.T) {
	registry, err := vendor.LoadRegistryFromEmbedded()
	if err != nil {
		t.Fatalf("LoadRegistryFromEmbedded() error = %v", err)
	}

	deviceID := uuid.New()
	client := newMetricsClient(registry, false)
	policy := &scriptedCounterCooldownPolicy{}
	collector := NewPerformanceCollector(registry, func(string, domain.SNMPCredentials, time.Duration, int) (SNMPClient, error) {
		return client, nil
	})

	result := collector.PollWithOptions(context.Background(), counterCooldownTestDevice(deviceID), time.Second, 1, PerformancePollOptions{
		ExpectedInterval: 30 * time.Second,
		CounterCooldown:  policy,
	})

	if result.Err != nil {
		t.Fatalf("Err = %v, want nil", result.Err)
	}
	if len(result.Counters) != 1 {
		t.Fatalf("counter count = %d, want 1", len(result.Counters))
	}
	assertCounterCooldownRecord(t, policy.records, deviceID, "if_hc_in_octets_walk", "success", 30*time.Second)
	assertCounterCooldownRecord(t, policy.records, deviceID, "if_hc_out_octets_walk", "success", 30*time.Second)
}

func TestPerformanceCollectorPollWithOptions_NonTimeoutErrorDoesNotArmCooldown(t *testing.T) {
	registry, err := vendor.LoadRegistryFromEmbedded()
	if err != nil {
		t.Fatalf("LoadRegistryFromEmbedded() error = %v", err)
	}

	deviceID := uuid.New()
	client := newMetricsClient(registry, false)
	client.bulkWalkErrs = map[string]error{
		snmp.OidIfHCInOctets: errors.New("authorization failed"),
	}
	policy := &scriptedCounterCooldownPolicy{}
	collector := NewPerformanceCollector(registry, func(string, domain.SNMPCredentials, time.Duration, int) (SNMPClient, error) {
		return client, nil
	})

	result := collector.PollWithOptions(context.Background(), counterCooldownTestDevice(deviceID), time.Second, 1, PerformancePollOptions{
		ExpectedInterval: 30 * time.Second,
		CounterCooldown:  policy,
	})

	if result.Err == nil {
		t.Fatal("Err = nil, want non-timeout walk error")
	}
	if len(result.Counters) != 0 {
		t.Fatalf("counter count = %d, want 0 after failed counter walk", len(result.Counters))
	}
	assertCounterCooldownRecord(t, policy.records, deviceID, "if_hc_in_octets_walk", "error", 30*time.Second)
	assertCounterCooldownRecord(t, policy.records, deviceID, "if_hc_out_octets_walk", "success", 30*time.Second)
}

func TestPerformanceCollectorPollWithOptions_NoCachedIndexesDoesNotUseCooldown(t *testing.T) {
	registry, err := vendor.LoadRegistryFromEmbedded()
	if err != nil {
		t.Fatalf("LoadRegistryFromEmbedded() error = %v", err)
	}

	client := newMetricsClient(registry, false)
	policy := &scriptedCounterCooldownPolicy{
		skipOperations: map[string]bool{
			"if_hc_in_octets_walk":  true,
			"if_hc_out_octets_walk": true,
		},
	}
	collector := NewPerformanceCollector(registry, func(string, domain.SNMPCredentials, time.Duration, int) (SNMPClient, error) {
		return client, nil
	})

	result := collector.PollWithOptions(context.Background(), domain.Device{
		ID:     uuid.New(),
		IP:     "192.0.2.41",
		Vendor: "default",
		SNMPCredentials: domain.SNMPCredentials{
			Version: domain.SNMPVersionV2c,
			V2c:     &domain.SNMPv2cCredentials{Community: "public"},
		},
		Interfaces: []domain.Interface{
			{IfName: "ether1", Speed: 1_000_000_000},
		},
	}, time.Second, 1, PerformancePollOptions{
		ExpectedInterval: 30 * time.Second,
		CounterCooldown:  policy,
	})

	if result.Err != nil {
		t.Fatalf("Err = %v, want nil from counter-only no-op", result.Err)
	}
	if len(result.Counters) != 0 {
		t.Fatalf("counter count = %d, want 0 without cached indexes", len(result.Counters))
	}
	if len(policy.shouldSkipOps) != 0 || len(policy.records) != 0 {
		t.Fatalf("cooldown policy used without cached indexes: shouldSkip=%v records=%v", policy.shouldSkipOps, policy.records)
	}
	if len(client.getCalls) != 0 {
		t.Fatalf("Get calls = %v, want none from performance poll", client.getCalls)
	}
	if len(client.bulkWalkCalls) != 0 {
		t.Fatalf("BulkWalk calls = %v, want no interface walks without cached indexes", client.bulkWalkCalls)
	}
}

func assertContainsCollectorMetric(t *testing.T, body, needle string) {
	t.Helper()
	if !strings.Contains(body, needle) {
		t.Fatalf("metrics output missing %q\n%s", needle, body)
	}
}

func assertCounterCooldownRecord(t *testing.T, records []counterCooldownRecord, deviceID uuid.UUID, operation string, result string, expectedInterval time.Duration) {
	t.Helper()
	for _, record := range records {
		if record.deviceID == deviceID &&
			record.operation == operation &&
			record.result == result &&
			record.expectedInterval == expectedInterval {
			return
		}
	}
	t.Fatalf("cooldown records = %#v, want device=%s operation=%s result=%s expectedInterval=%s", records, deviceID, operation, result, expectedInterval)
}

func counterCooldownTestDevice(deviceID uuid.UUID) domain.Device {
	return domain.Device{
		ID:     deviceID,
		IP:     "192.0.2.40",
		Vendor: "default",
		SNMPCredentials: domain.SNMPCredentials{
			Version: domain.SNMPVersionV2c,
			V2c:     &domain.SNMPv2cCredentials{Community: "public"},
		},
		Interfaces: []domain.Interface{
			{IfIndex: 1, IfName: "ether1", Speed: 1_000_000_000},
		},
	}
}

func newMetricsClient(registry *vendor.Registry, includeTemperature bool) *scriptedPerformanceClient {
	return newMetricsClientForVendor(registry, "default", includeTemperature)
}

func newMetricsClientForVendor(registry *vendor.Registry, vendorName string, includeTemperature bool) *scriptedPerformanceClient {
	perfOIDs := registry.ResolvePerformanceOIDs(vendorName)
	cpuOID := perfOIDs.CPUOID
	if cpuOID == "" {
		cpuOID = snmp.OidHrProcessorLoad
	}

	client := &scriptedPerformanceClient{
		getResponses: map[string][]gosnmp.SnmpPDU{
			snmp.OidSysUpTime: {
				{Name: snmp.OidSysUpTime, Value: uint32(123400)},
			},
		},
		bulkWalkResponses: map[string][]gosnmp.SnmpPDU{
			cpuOID: {
				{Name: cpuOID + ".1", Value: int(20)},
				{Name: cpuOID + ".2", Value: int(40)},
			},
			snmp.OidHrStorageType: {
				{Name: snmp.OidHrStorageType + ".1", Value: snmp.OidHrStorageRam},
			},
			snmp.OidHrStorageAllocUnits: {
				{Name: snmp.OidHrStorageAllocUnits + ".1", Value: int64(1)},
			},
			snmp.OidHrStorageSize: {
				{Name: snmp.OidHrStorageSize + ".1", Value: int64(200)},
			},
			snmp.OidHrStorageUsed: {
				{Name: snmp.OidHrStorageUsed + ".1", Value: int64(100)},
			},
			snmp.OidIfName: {
				{Name: snmp.OidIfName + ".1", Value: "ether1"},
				{Name: snmp.OidIfName + ".2", Value: "Ethernet2"},
				{Name: snmp.OidIfName + ".3", Value: "loopback0"},
			},
			snmp.OidIfHCInOctets: {
				{Name: snmp.OidIfHCInOctets + ".1", Value: uint64(111)},
				{Name: snmp.OidIfHCInOctets + ".2", Value: uint64(222)},
				{Name: snmp.OidIfHCInOctets + ".3", Value: uint64(333)},
			},
			snmp.OidIfHCOutOctets: {
				{Name: snmp.OidIfHCOutOctets + ".1", Value: uint64(444)},
				{Name: snmp.OidIfHCOutOctets + ".2", Value: uint64(555)},
				{Name: snmp.OidIfHCOutOctets + ".3", Value: uint64(666)},
			},
		},
	}

	if includeTemperature {
		client.bulkWalkResponses[snmp.OidEntPhySensorType] = []gosnmp.SnmpPDU{
			{Name: snmp.OidEntPhySensorType + ".1", Value: int64(8)},
		}
		client.bulkWalkResponses[snmp.OidEntPhySensorValue] = []gosnmp.SnmpPDU{
			{Name: snmp.OidEntPhySensorValue + ".1", Value: int64(48)},
		}
	}

	return client
}

func performanceTestRegistry(t *testing.T, vendorName string, perfOIDs vendor.PerformanceOIDs) *vendor.Registry {
	t.Helper()

	defaultConfig := vendor.VendorConfig{
		Vendor: vendor.VendorInfo{Name: "default", DisplayName: "Default"},
		SNMP: vendor.SNMPConfig{
			Performance: vendor.PerformanceOIDs{
				CPUOID: snmp.OidHrProcessorLoad,
			},
		},
	}
	vendorConfig := vendor.VendorConfig{
		Vendor: vendor.VendorInfo{Name: vendorName, DisplayName: "Custom"},
		SNMP: vendor.SNMPConfig{
			Performance: perfOIDs,
		},
	}
	defaultJSON, err := json.Marshal(defaultConfig)
	if err != nil {
		t.Fatalf("Marshal default registry config error = %v", err)
	}
	vendorJSON, err := json.Marshal(vendorConfig)
	if err != nil {
		t.Fatalf("Marshal vendor registry config error = %v", err)
	}
	registry, err := vendor.LoadRegistryFromDB([]vendor.DBVendorRecord{
		{Name: "default", ConfigJSON: string(defaultJSON)},
		{Name: vendorName, ConfigJSON: string(vendorJSON)},
	})
	if err != nil {
		t.Fatalf("LoadRegistryFromDB() error = %v", err)
	}
	return registry
}

func newPartialMetricsClient(registry *vendor.Registry) *scriptedPerformanceClient {
	client := newMetricsClient(registry, false)
	delete(client.bulkWalkResponses, snmp.OidHrStorageType)
	delete(client.bulkWalkResponses, snmp.OidHrStorageAllocUnits)
	delete(client.bulkWalkResponses, snmp.OidHrStorageSize)
	delete(client.bulkWalkResponses, snmp.OidHrStorageUsed)

	perfOIDs := registry.ResolvePerformanceOIDs("default")
	cpuOID := perfOIDs.CPUOID
	if cpuOID == "" {
		cpuOID = snmp.OidHrProcessorLoad
	}
	delete(client.bulkWalkResponses, cpuOID)

	return client
}

func isZeroPrometheusEnrichment(enrichment PrometheusEnrichment) bool {
	return enrichment.DeviceID == uuid.Nil &&
		enrichment.Hostname == "" &&
		enrichment.ProbeReachable == nil &&
		len(enrichment.Alerts) == 0 &&
		enrichment.CollectedAt.IsZero() &&
		enrichment.Error == ""
}

type delayingPerformanceClient struct {
	*scriptedPerformanceClient
	walkDelays map[string]time.Duration
}

func (c *delayingPerformanceClient) BulkWalk(rootOID string) ([]gosnmp.SnmpPDU, error) {
	if delay := c.walkDelays[rootOID]; delay > 0 {
		time.Sleep(delay)
	}
	return c.scriptedPerformanceClient.BulkWalk(rootOID)
}

func TestPerformanceCollectorPollWithOptions_MikroTikV6HealthAndInterfaceStatsJoin(t *testing.T) {
	registry, err := vendor.LoadRegistryFromEmbedded()
	if err != nil {
		t.Fatalf("LoadRegistryFromEmbedded() error = %v", err)
	}
	mikrotikOIDs := registry.ResolvePerformanceOIDs("mikrotik")

	client := &scriptedPerformanceClient{
		getResponses: map[string][]gosnmp.SnmpPDU{
			mikrotikOIDs.TemperatureOID: {
				{Name: mikrotikOIDs.TemperatureOID, Type: gosnmp.Integer, Value: -155},
			},
			mikrotikOIDs.VoltageOID: {
				{Name: mikrotikOIDs.VoltageOID, Type: gosnmp.Integer, Value: 243},
			},
		},
		bulkWalkResponses: map[string][]gosnmp.SnmpPDU{
			snmp.OidIfHCInOctets: {
				{Name: snmp.OidIfHCInOctets + ".1", Value: uint64(1000)},
				{Name: snmp.OidIfHCInOctets + ".2", Value: uint64(2000)},
			},
			snmp.OidIfHCOutOctets: {
				{Name: snmp.OidIfHCOutOctets + ".1", Value: uint64(3000)},
				{Name: snmp.OidIfHCOutOctets + ".2", Value: uint64(4000)},
			},
			snmp.OidHrProcessorLoad: {
				{Name: snmp.OidHrProcessorLoad + ".1", Type: gosnmp.Integer, Value: 25},
				{Name: snmp.OidHrProcessorLoad + ".2", Type: gosnmp.Integer, Value: 55},
			},
			snmp.OidHrStorageType: {
				{Name: snmp.OidHrStorageType + ".1", Type: gosnmp.ObjectIdentifier, Value: snmp.OidHrStorageRam},
			},
			snmp.OidHrStorageAllocUnits: {
				{Name: snmp.OidHrStorageAllocUnits + ".1", Type: gosnmp.Integer, Value: 1},
			},
			snmp.OidHrStorageSize: {
				{Name: snmp.OidHrStorageSize + ".1", Type: gosnmp.Integer, Value: 1000},
			},
			snmp.OidHrStorageUsed: {
				{Name: snmp.OidHrStorageUsed + ".1", Type: gosnmp.Integer, Value: 400},
			},
			mikrotikOIDs.InterfaceStatsNameOID: {
				{Name: mikrotikOIDs.InterfaceStatsNameOID + ".1", Type: gosnmp.OctetString, Value: []byte("ether1")},
				{Name: mikrotikOIDs.InterfaceStatsNameOID + ".2", Type: gosnmp.OctetString, Value: []byte("ether2-descr")},
			},
			mikrotikOIDs.InterfaceStatsLinkDownsOID: {
				{Name: mikrotikOIDs.InterfaceStatsLinkDownsOID + ".1", Type: gosnmp.Counter32, Value: uint32(4)},
				{Name: mikrotikOIDs.InterfaceStatsLinkDownsOID + ".2", Type: gosnmp.Counter32, Value: uint32(9)},
			},
			mikrotikOIDs.InterfaceStatsRxFCSErrorOID: {
				{Name: mikrotikOIDs.InterfaceStatsRxFCSErrorOID + ".1", Type: gosnmp.Counter64, Value: uint64(12)},
			},
			mikrotikOIDs.InterfaceStatsTxFCSErrorOID: {
				{Name: mikrotikOIDs.InterfaceStatsTxFCSErrorOID + ".2", Type: gosnmp.Counter64, Value: uint64(5)},
			},
		},
	}

	collector := NewPerformanceCollector(registry, func(string, domain.SNMPCredentials, time.Duration, int) (SNMPClient, error) {
		return client, nil
	})

	result := collector.PollWithOptions(context.Background(), domain.Device{
		ID:     uuid.New(),
		IP:     "192.0.2.70",
		Vendor: "mikrotik",
		SNMPCredentials: domain.SNMPCredentials{
			Version: domain.SNMPVersionV2c,
			V2c:     &domain.SNMPv2cCredentials{Community: "public"},
		},
		Interfaces: []domain.Interface{
			{IfIndex: 1, IfName: "ether1", IfDescr: "port1", IfType: 6, Speed: 1_000_000_000},
			{IfIndex: 2, IfName: "wan-uplink", IfDescr: "ether2-descr", IfType: 161, Speed: 10_000_000_000},
		},
	}, 2*time.Second, 0, PerformancePollOptions{
		ExpectedInterval:      30 * time.Second,
		CollectDeviceHealth:   true,
		CollectInterfaceStats: true,
	})

	if result.Err != nil {
		t.Fatalf("Err = %v, want nil", result.Err)
	}
	assertFloatPtrEqual(t, result.Metrics.CPUPercent, 40, "CPUPercent")
	assertFloatPtrEqual(t, result.Metrics.MemPercent, 40, "MemPercent")
	assertFloatPtrEqual(t, result.Metrics.TempCelsius, -15.5, "TempCelsius")
	assertFloatPtrEqual(t, result.Metrics.VoltageVolts, 24.3, "VoltageVolts")
	if slices.Contains(client.bulkWalkCalls, mikrotikOIDs.GaugeTableNameOID) {
		t.Fatalf("BulkWalk calls = %v, want no gauge table walk when v6 scalars succeeded", client.bulkWalkCalls)
	}

	byName := make(map[string]InterfaceCounterSnapshot, len(result.Counters))
	for _, counter := range result.Counters {
		byName[counter.IfName] = counter
	}
	if len(byName) != 2 {
		t.Fatalf("counters = %#v, want 2", result.Counters)
	}

	eth1 := byName["ether1"]
	if eth1.IfIndex != 1 || eth1.IfDescr != "port1" || eth1.IfType != 6 || eth1.SpeedBps != 1_000_000_000 {
		t.Fatalf("ether1 metadata = %#v, want IfIndex=1 IfDescr=port1 IfType=6 Speed=1G", eth1)
	}
	if eth1.LinkDowns == nil || *eth1.LinkDowns != 4 || eth1.RxFCSError == nil || *eth1.RxFCSError != 12 || eth1.TxFCSError != nil {
		t.Fatalf("ether1 vendor stats = %#v, want LinkDowns=4 RxFCS=12 TxFCS=nil", eth1)
	}

	wan := byName["wan-uplink"]
	if wan.IfIndex != 2 || wan.IfDescr != "ether2-descr" || wan.IfType != 161 || wan.SpeedBps != 10_000_000_000 {
		t.Fatalf("wan-uplink metadata = %#v, want IfIndex=2 IfDescr=ether2-descr IfType=161 Speed=10G", wan)
	}
	if wan.LinkDowns == nil || *wan.LinkDowns != 9 || wan.RxFCSError != nil || wan.TxFCSError == nil || *wan.TxFCSError != 5 {
		t.Fatalf("wan-uplink vendor stats (IfDescr fallback) = %#v, want LinkDowns=9 RxFCS=nil TxFCS=5", wan)
	}
}

func TestPerformanceCollectorPollWithOptions_MikroTikV7GaugeTableSensors(t *testing.T) {
	registry, err := vendor.LoadRegistryFromEmbedded()
	if err != nil {
		t.Fatalf("LoadRegistryFromEmbedded() error = %v", err)
	}
	mikrotikOIDs := registry.ResolvePerformanceOIDs("mikrotik")

	client := &scriptedPerformanceClient{
		getResponses: map[string][]gosnmp.SnmpPDU{
			mikrotikOIDs.TemperatureOID: {{Name: mikrotikOIDs.TemperatureOID, Type: gosnmp.NoSuchObject}},
			mikrotikOIDs.VoltageOID:     {{Name: mikrotikOIDs.VoltageOID, Type: gosnmp.NoSuchObject}},
		},
		bulkWalkResponses: map[string][]gosnmp.SnmpPDU{
			snmp.OidIfHCInOctets:  {{Name: snmp.OidIfHCInOctets + ".1", Value: uint64(50)}},
			snmp.OidIfHCOutOctets: {{Name: snmp.OidIfHCOutOctets + ".1", Value: uint64(75)}},
			mikrotikOIDs.GaugeTableNameOID: {
				{Name: mikrotikOIDs.GaugeTableNameOID + ".1", Type: gosnmp.OctetString, Value: []byte("cpu-temperature")},
				{Name: mikrotikOIDs.GaugeTableNameOID + ".2", Type: gosnmp.OctetString, Value: []byte("psu2-voltage")},
				{Name: mikrotikOIDs.GaugeTableNameOID + ".3", Type: gosnmp.OctetString, Value: []byte("voltage")},
				{Name: mikrotikOIDs.GaugeTableNameOID + ".4", Type: gosnmp.OctetString, Value: []byte("fan1-speed")},
			},
			mikrotikOIDs.GaugeTableValueOID: {
				{Name: mikrotikOIDs.GaugeTableValueOID + ".1", Type: gosnmp.Integer, Value: 52},
				{Name: mikrotikOIDs.GaugeTableValueOID + ".2", Type: gosnmp.Integer, Value: 0},
				{Name: mikrotikOIDs.GaugeTableValueOID + ".3", Type: gosnmp.Integer, Value: 241},
				{Name: mikrotikOIDs.GaugeTableValueOID + ".4", Type: gosnmp.Integer, Value: 2800},
			},
			mikrotikOIDs.GaugeTableUnitOID: {
				{Name: mikrotikOIDs.GaugeTableUnitOID + ".1", Type: gosnmp.Integer, Value: 1},
				{Name: mikrotikOIDs.GaugeTableUnitOID + ".2", Type: gosnmp.Integer, Value: 3},
				{Name: mikrotikOIDs.GaugeTableUnitOID + ".3", Type: gosnmp.Integer, Value: 3},
				{Name: mikrotikOIDs.GaugeTableUnitOID + ".4", Type: gosnmp.Integer, Value: 2},
			},
		},
	}

	collector := NewPerformanceCollector(registry, func(string, domain.SNMPCredentials, time.Duration, int) (SNMPClient, error) {
		return client, nil
	})

	result := collector.PollWithOptions(context.Background(), domain.Device{
		ID:     uuid.New(),
		IP:     "192.0.2.71",
		Vendor: "mikrotik",
		SNMPCredentials: domain.SNMPCredentials{
			Version: domain.SNMPVersionV2c,
			V2c:     &domain.SNMPv2cCredentials{Community: "public"},
		},
		Interfaces: []domain.Interface{{IfIndex: 1, IfName: "ether1", IfType: 6}},
	}, 2*time.Second, 0, PerformancePollOptions{
		ExpectedInterval:      30 * time.Second,
		CollectDeviceHealth:   true,
		CollectInterfaceStats: true,
	})

	if result.Err != nil {
		t.Fatalf("Err = %v, want nil", result.Err)
	}
	assertFloatPtrEqual(t, result.Metrics.TempCelsius, 52, "TempCelsius")
	if result.Metrics.VoltageVolts == nil || math.Abs(*result.Metrics.VoltageVolts-24.1) > 1e-9 {
		t.Fatalf("VoltageVolts = %v, want 24.1", result.Metrics.VoltageVolts)
	}
	if len(result.Metrics.Sensors) != 4 {
		t.Fatalf("Sensors len = %d, want 4: %#v", len(result.Metrics.Sensors), result.Metrics.Sensors)
	}
}

func TestPerformanceCollectorPollWithOptions_NonMikroTikSkipsVendorWalks(t *testing.T) {
	registry, err := vendor.LoadRegistryFromEmbedded()
	if err != nil {
		t.Fatalf("LoadRegistryFromEmbedded() error = %v", err)
	}

	client := newMetricsClient(registry, true)
	collector := NewPerformanceCollector(registry, func(string, domain.SNMPCredentials, time.Duration, int) (SNMPClient, error) {
		return client, nil
	})

	result := collector.PollWithOptions(context.Background(), domain.Device{
		ID:     uuid.New(),
		IP:     "192.0.2.72",
		Vendor: "default",
		SNMPCredentials: domain.SNMPCredentials{
			Version: domain.SNMPVersionV2c,
			V2c:     &domain.SNMPv2cCredentials{Community: "public"},
		},
		Interfaces: []domain.Interface{
			{IfIndex: 1, IfName: "ether1", IfDescr: "Ethernet1", IfType: 6, Speed: 1_000_000_000},
		},
	}, 2*time.Second, 0, PerformancePollOptions{
		ExpectedInterval:      30 * time.Second,
		CollectDeviceHealth:   true,
		CollectInterfaceStats: true,
	})

	if result.Err != nil {
		t.Fatalf("Err = %v, want nil", result.Err)
	}
	for _, oid := range client.getCalls {
		if strings.Contains(oid, ".14988.") {
			t.Fatalf("non-MikroTik poll issued vendor Get OID %s (all=%v)", oid, client.getCalls)
		}
	}
	for _, oid := range client.bulkWalkCalls {
		if strings.Contains(oid, ".14988.") {
			t.Fatalf("non-MikroTik poll issued vendor BulkWalk OID %s (all=%v)", oid, client.bulkWalkCalls)
		}
	}
	assertFloatPtrEqual(t, result.Metrics.CPUPercent, 30, "CPUPercent")
	assertFloatPtrEqual(t, result.Metrics.MemPercent, 50, "MemPercent")
	assertFloatPtrEqual(t, result.Metrics.TempCelsius, 48, "TempCelsius")
}

func TestPerformanceCollectorPollWithOptions_HealthBudgetCapSkipsRemainingWalks(t *testing.T) {
	registry, err := vendor.LoadRegistryFromEmbedded()
	if err != nil {
		t.Fatalf("LoadRegistryFromEmbedded() error = %v", err)
	}

	if got := staticOptionalHealthBudget(10 * time.Second); got != 2*time.Second {
		t.Fatalf("staticOptionalHealthBudget(10s) = %s, want 2s cap", got)
	}
	if got := staticOptionalHealthBudget(20 * time.Millisecond); got != 10*time.Millisecond {
		t.Fatalf("staticOptionalHealthBudget(20ms) = %s, want 10ms", got)
	}

	base := newMetricsClient(registry, true)
	client := &delayingPerformanceClient{
		scriptedPerformanceClient: base,
		walkDelays: map[string]time.Duration{
			snmp.OidHrProcessorLoad: 25 * time.Millisecond,
		},
	}
	collector := NewPerformanceCollector(registry, func(string, domain.SNMPCredentials, time.Duration, int) (SNMPClient, error) {
		return client, nil
	})

	result := collector.PollWithOptions(context.Background(), domain.Device{
		ID:     uuid.New(),
		IP:     "192.0.2.73",
		Vendor: "default",
		SNMPCredentials: domain.SNMPCredentials{
			Version: domain.SNMPVersionV2c,
			V2c:     &domain.SNMPv2cCredentials{Community: "public"},
		},
		Interfaces: []domain.Interface{{IfIndex: 1, IfName: "ether1", IfType: 6}},
	}, 20*time.Millisecond, 0, PerformancePollOptions{
		ExpectedInterval:    30 * time.Second,
		CollectDeviceHealth: true,
	})

	if result.Err != nil {
		t.Fatalf("Err = %v, want nil when optional health budget expires", result.Err)
	}
	if len(result.Counters) != 1 {
		t.Fatalf("counters = %d, want 1 (counters unaffected by health budget)", len(result.Counters))
	}
	for _, skippedOID := range []string{
		snmp.OidHrStorageType,
		snmp.OidHrStorageAllocUnits,
		snmp.OidHrStorageSize,
		snmp.OidHrStorageUsed,
		snmp.OidEntPhySensorType,
		snmp.OidEntPhySensorValue,
	} {
		if slices.Contains(base.bulkWalkCalls, skippedOID) {
			t.Fatalf("BulkWalk calls = %v, want %s skipped after health budget expired", base.bulkWalkCalls, skippedOID)
		}
	}
	if result.Metrics.MemPercent != nil || result.Metrics.TempCelsius != nil {
		t.Fatalf("Metrics = %#v, want nil memory/temp after health budget expired", result.Metrics)
	}
}

func TestPerformanceCollectorPollWithOptions_OptionalCooldownIsolationKeepsCounters(t *testing.T) {
	registry, err := vendor.LoadRegistryFromEmbedded()
	if err != nil {
		t.Fatalf("LoadRegistryFromEmbedded() error = %v", err)
	}
	mikrotikOIDs := registry.ResolvePerformanceOIDs("mikrotik")

	t.Run("interface stats timeout does not fail poll or skip counters", func(t *testing.T) {
		deviceID := uuid.New()
		client := &scriptedPerformanceClient{
			getResponses: map[string][]gosnmp.SnmpPDU{
				mikrotikOIDs.TemperatureOID: {{Name: mikrotikOIDs.TemperatureOID, Type: gosnmp.Integer, Value: 410}},
				mikrotikOIDs.VoltageOID:     {{Name: mikrotikOIDs.VoltageOID, Type: gosnmp.Integer, Value: 240}},
			},
			bulkWalkResponses: map[string][]gosnmp.SnmpPDU{
				snmp.OidIfHCInOctets:  {{Name: snmp.OidIfHCInOctets + ".1", Value: uint64(111)}},
				snmp.OidIfHCOutOctets: {{Name: snmp.OidIfHCOutOctets + ".1", Value: uint64(222)}},
			},
			bulkWalkErrs: map[string]error{
				mikrotikOIDs.InterfaceStatsNameOID: errors.New("request timeout"),
				snmp.OidHrProcessorLoad:            errors.New("deadline exceeded"),
			},
		}
		policy := &scriptedCounterCooldownPolicy{}
		collector := NewPerformanceCollector(registry, func(string, domain.SNMPCredentials, time.Duration, int) (SNMPClient, error) {
			return client, nil
		})

		result := collector.PollWithOptions(context.Background(), domain.Device{
			ID:     deviceID,
			IP:     "192.0.2.74",
			Vendor: "mikrotik",
			SNMPCredentials: domain.SNMPCredentials{
				Version: domain.SNMPVersionV2c,
				V2c:     &domain.SNMPv2cCredentials{Community: "public"},
			},
			Interfaces: []domain.Interface{{IfIndex: 1, IfName: "ether1", IfType: 6}},
		}, time.Second, 0, PerformancePollOptions{
			ExpectedInterval:      30 * time.Second,
			CounterCooldown:       policy,
			CollectDeviceHealth:   true,
			CollectInterfaceStats: true,
		})

		if result.Err != nil {
			t.Fatalf("Err = %v, want nil when optional stats/health timeout", result.Err)
		}
		if len(result.Counters) != 1 || result.Counters[0].InOctets != 111 || result.Counters[0].OutOctets != 222 {
			t.Fatalf("Counters = %#v, want ether1 counters preserved", result.Counters)
		}
		assertFloatPtrEqual(t, result.Metrics.TempCelsius, 41, "TempCelsius")
		assertFloatPtrEqual(t, result.Metrics.VoltageVolts, 24, "VoltageVolts")
		assertCounterCooldownRecord(t, policy.records, deviceID, performanceIfHCInOctetsWalkOperation, "success", 30*time.Second)
		assertCounterCooldownRecord(t, policy.records, deviceID, performanceIfHCOutOctetsWalkOperation, "success", 30*time.Second)
		assertCounterCooldownRecord(t, policy.records, deviceID, "interface_stats_name_walk", "timeout", 30*time.Second)
		assertCounterCooldownRecord(t, policy.records, deviceID, "cpu_walk", "timeout", 30*time.Second)
	})

	t.Run("cooling down optional ops still collects counters", func(t *testing.T) {
		deviceID := uuid.New()
		client := &scriptedPerformanceClient{
			bulkWalkResponses: map[string][]gosnmp.SnmpPDU{
				snmp.OidIfHCInOctets:  {{Name: snmp.OidIfHCInOctets + ".1", Value: uint64(333)}},
				snmp.OidIfHCOutOctets: {{Name: snmp.OidIfHCOutOctets + ".1", Value: uint64(444)}},
			},
		}
		policy := &scriptedCounterCooldownPolicy{
			skipOperations: map[string]bool{
				"interface_stats_name_walk":    true,
				"gauge_table_name_walk":        true,
				"cpu_walk":                     true,
				"memory_type_walk":             true,
				"temperature_probe":            true,
				"voltage_probe":                true,
				"temperature_sensor_type_walk": true,
			},
		}
		collector := NewPerformanceCollector(registry, func(string, domain.SNMPCredentials, time.Duration, int) (SNMPClient, error) {
			return client, nil
		})

		result := collector.PollWithOptions(context.Background(), domain.Device{
			ID:     deviceID,
			IP:     "192.0.2.75",
			Vendor: "mikrotik",
			SNMPCredentials: domain.SNMPCredentials{
				Version: domain.SNMPVersionV2c,
				V2c:     &domain.SNMPv2cCredentials{Community: "public"},
			},
			Interfaces: []domain.Interface{{IfIndex: 1, IfName: "ether1", IfType: 6}},
		}, time.Second, 0, PerformancePollOptions{
			ExpectedInterval:      30 * time.Second,
			CounterCooldown:       policy,
			CollectDeviceHealth:   true,
			CollectInterfaceStats: true,
		})

		if result.Err != nil {
			t.Fatalf("Err = %v, want nil", result.Err)
		}
		if len(result.Counters) != 1 || result.Counters[0].InOctets != 333 || result.Counters[0].OutOctets != 444 {
			t.Fatalf("Counters = %#v, want ether1 counters collected", result.Counters)
		}
		if slices.Contains(client.bulkWalkCalls, mikrotikOIDs.InterfaceStatsNameOID) || slices.Contains(client.bulkWalkCalls, mikrotikOIDs.GaugeTableNameOID) {
			t.Fatalf("BulkWalk calls = %v, want cooled-down optional ops skipped", client.bulkWalkCalls)
		}
		assertCounterCooldownRecord(t, policy.records, deviceID, "interface_stats_name_walk", "skipped_cooldown", 30*time.Second)
		assertCounterCooldownRecord(t, policy.records, deviceID, "gauge_table_name_walk", "skipped_cooldown", 30*time.Second)
	})
}

func TestPerformanceCollectorPollWithOptions_SkipsHealthAndStatsWhenCounterWalkErrors(t *testing.T) {
	registry, err := vendor.LoadRegistryFromEmbedded()
	if err != nil {
		t.Fatalf("LoadRegistryFromEmbedded() error = %v", err)
	}

	client := &scriptedPerformanceClient{
		bulkWalkErrs: map[string]error{
			snmp.OidIfHCInOctets:  errors.New("request timeout"),
			snmp.OidIfHCOutOctets: errors.New("request timeout"),
		},
	}
	collector := NewPerformanceCollector(registry, func(string, domain.SNMPCredentials, time.Duration, int) (SNMPClient, error) {
		return client, nil
	})

	result := collector.PollWithOptions(context.Background(), domain.Device{
		ID:     uuid.New(),
		IP:     "192.0.2.76",
		Vendor: "mikrotik",
		SNMPCredentials: domain.SNMPCredentials{
			Version: domain.SNMPVersionV2c,
			V2c:     &domain.SNMPv2cCredentials{Community: "public"},
		},
		Interfaces: []domain.Interface{{IfIndex: 1, IfName: "ether1", IfType: 6}},
	}, time.Second, 0, PerformancePollOptions{
		ExpectedInterval:      30 * time.Second,
		CollectDeviceHealth:   true,
		CollectInterfaceStats: true,
	})

	if result.Err == nil {
		t.Fatal("Err = nil, want counter walk timeout error")
	}
	if len(client.getCalls) != 0 {
		t.Fatalf("Get calls = %v, want none when counter walk errored", client.getCalls)
	}
	wantWalks := []string{snmp.OidIfHCInOctets, snmp.OidIfHCOutOctets}
	if !slices.Equal(client.bulkWalkCalls, wantWalks) {
		t.Fatalf("BulkWalk calls = %v, want only %v when counter walk errored", client.bulkWalkCalls, wantWalks)
	}
}

type consecutiveTimeoutCooldownPolicy struct {
	threshold           int
	consecutiveTimeouts map[string]int
	armed               map[string]bool
}

func newConsecutiveTimeoutCooldownPolicy(threshold int) *consecutiveTimeoutCooldownPolicy {
	return &consecutiveTimeoutCooldownPolicy{
		threshold:           threshold,
		consecutiveTimeouts: make(map[string]int),
		armed:               make(map[string]bool),
	}
}

func (p *consecutiveTimeoutCooldownPolicy) ShouldSkipCounterWalk(_ uuid.UUID, operation string, _ time.Time) bool {
	return p.armed[operation]
}

func (p *consecutiveTimeoutCooldownPolicy) RecordCounterWalkResult(_ uuid.UUID, operation string, result string, _ time.Time, _ time.Duration) {
	switch result {
	case "timeout":
		p.consecutiveTimeouts[operation]++
		if p.consecutiveTimeouts[operation] >= p.threshold {
			p.armed[operation] = true
		}
	case "success":
		p.consecutiveTimeouts[operation] = 0
		p.armed[operation] = false
	}
}

func TestPerformanceCollectorPollWithOptions_PartialColumnTimeoutArmsCooldownWithoutSiblingReset(t *testing.T) {
	registry, err := vendor.LoadRegistryFromEmbedded()
	if err != nil {
		t.Fatalf("LoadRegistryFromEmbedded() error = %v", err)
	}
	mikrotikOIDs := registry.ResolvePerformanceOIDs("mikrotik")

	device := domain.Device{
		ID:     uuid.New(),
		IP:     "192.0.2.77",
		Vendor: "mikrotik",
		SNMPCredentials: domain.SNMPCredentials{
			Version: domain.SNMPVersionV2c,
			V2c:     &domain.SNMPv2cCredentials{Community: "public"},
		},
		Interfaces: []domain.Interface{{IfIndex: 1, IfName: "ether1", IfType: 6}},
	}

	policy := newConsecutiveTimeoutCooldownPolicy(2)
	var lastClient *scriptedPerformanceClient
	collector := NewPerformanceCollector(registry, func(string, domain.SNMPCredentials, time.Duration, int) (SNMPClient, error) {
		lastClient = &scriptedPerformanceClient{
			getResponses: map[string][]gosnmp.SnmpPDU{
				mikrotikOIDs.TemperatureOID: {{Name: mikrotikOIDs.TemperatureOID, Type: gosnmp.Integer, Value: 400}},
				mikrotikOIDs.VoltageOID:     {{Name: mikrotikOIDs.VoltageOID, Type: gosnmp.Integer, Value: 240}},
			},
			bulkWalkResponses: map[string][]gosnmp.SnmpPDU{
				snmp.OidIfHCInOctets:  {{Name: snmp.OidIfHCInOctets + ".1", Value: uint64(100)}},
				snmp.OidIfHCOutOctets: {{Name: snmp.OidIfHCOutOctets + ".1", Value: uint64(200)}},
				// Sibling memory columns succeed while memory_used_walk times out.
				snmp.OidHrStorageType:       {{Name: snmp.OidHrStorageType + ".1", Type: gosnmp.ObjectIdentifier, Value: snmp.OidHrStorageRam}},
				snmp.OidHrStorageAllocUnits: {{Name: snmp.OidHrStorageAllocUnits + ".1", Type: gosnmp.Integer, Value: 1}},
				snmp.OidHrStorageSize:       {{Name: snmp.OidHrStorageSize + ".1", Type: gosnmp.Integer, Value: 100}},
				// Sibling interface stats columns succeed while rx_fcs_error times out.
				mikrotikOIDs.InterfaceStatsNameOID:       {{Name: mikrotikOIDs.InterfaceStatsNameOID + ".1", Type: gosnmp.OctetString, Value: []byte("ether1")}},
				mikrotikOIDs.InterfaceStatsLinkDownsOID:  {{Name: mikrotikOIDs.InterfaceStatsLinkDownsOID + ".1", Type: gosnmp.Counter32, Value: uint32(2)}},
				mikrotikOIDs.InterfaceStatsTxFCSErrorOID: {{Name: mikrotikOIDs.InterfaceStatsTxFCSErrorOID + ".1", Type: gosnmp.Counter64, Value: uint64(1)}},
			},
			bulkWalkErrs: map[string]error{
				snmp.OidHrStorageUsed:                    errors.New("request timeout"),
				mikrotikOIDs.InterfaceStatsRxFCSErrorOID: errors.New("request timeout"),
			},
		}
		return lastClient, nil
	})

	opts := PerformancePollOptions{
		ExpectedInterval:      30 * time.Second,
		CounterCooldown:       policy,
		CollectDeviceHealth:   true,
		CollectInterfaceStats: true,
	}

	// Poll 1: failing columns record 1 timeout each, NOT wiped by succeeding siblings.
	res1 := collector.PollWithOptions(context.Background(), device, time.Second, 0, opts)
	if res1.Err != nil {
		t.Fatalf("poll 1 Err = %v, want nil", res1.Err)
	}
	if got := policy.consecutiveTimeouts["memory_used_walk"]; got != 1 {
		t.Fatalf("poll 1 memory_used_walk consecutive timeouts = %d, want 1", got)
	}
	if got := policy.consecutiveTimeouts["interface_stats_rx_fcs_error_walk"]; got != 1 {
		t.Fatalf("poll 1 interface_stats_rx_fcs_error_walk consecutive timeouts = %d, want 1", got)
	}

	// Poll 2: failing columns reach threshold=2 and arm cooldown.
	res2 := collector.PollWithOptions(context.Background(), device, time.Second, 0, opts)
	if res2.Err != nil {
		t.Fatalf("poll 2 Err = %v, want nil", res2.Err)
	}
	if !policy.armed["memory_used_walk"] {
		t.Fatal("poll 2 memory_used_walk cooldown not armed")
	}
	if !policy.armed["interface_stats_rx_fcs_error_walk"] {
		t.Fatal("poll 2 interface_stats_rx_fcs_error_walk cooldown not armed")
	}

	// Poll 3: failing columns are skipped while sibling columns continue working.
	res3 := collector.PollWithOptions(context.Background(), device, time.Second, 0, opts)
	if res3.Err != nil {
		t.Fatalf("poll 3 Err = %v, want nil", res3.Err)
	}
	if slices.Contains(lastClient.bulkWalkCalls, snmp.OidHrStorageUsed) {
		t.Fatalf("poll 3 BulkWalk calls = %v, want %s skipped on cooldown", lastClient.bulkWalkCalls, snmp.OidHrStorageUsed)
	}
	if slices.Contains(lastClient.bulkWalkCalls, mikrotikOIDs.InterfaceStatsRxFCSErrorOID) {
		t.Fatalf("poll 3 BulkWalk calls = %v, want %s skipped on cooldown", lastClient.bulkWalkCalls, mikrotikOIDs.InterfaceStatsRxFCSErrorOID)
	}
	if !slices.Contains(lastClient.bulkWalkCalls, mikrotikOIDs.InterfaceStatsLinkDownsOID) {
		t.Fatalf("poll 3 BulkWalk calls = %v, want healthy sibling %s still walked", lastClient.bulkWalkCalls, mikrotikOIDs.InterfaceStatsLinkDownsOID)
	}
}

func TestPerformanceCollectorPollWithOptions_InterfaceStatsBudgetCapSkipsRemainingWalks(t *testing.T) {
	registry, err := vendor.LoadRegistryFromEmbedded()
	if err != nil {
		t.Fatalf("LoadRegistryFromEmbedded() error = %v", err)
	}
	mikrotikOIDs := registry.ResolvePerformanceOIDs("mikrotik")

	base := &scriptedPerformanceClient{
		bulkWalkResponses: map[string][]gosnmp.SnmpPDU{
			snmp.OidIfHCInOctets:                    {{Name: snmp.OidIfHCInOctets + ".1", Value: uint64(10)}},
			snmp.OidIfHCOutOctets:                   {{Name: snmp.OidIfHCOutOctets + ".1", Value: uint64(20)}},
			mikrotikOIDs.InterfaceStatsNameOID:      {{Name: mikrotikOIDs.InterfaceStatsNameOID + ".1", Type: gosnmp.OctetString, Value: []byte("ether1")}},
			mikrotikOIDs.InterfaceStatsLinkDownsOID: {{Name: mikrotikOIDs.InterfaceStatsLinkDownsOID + ".1", Type: gosnmp.Counter32, Value: uint32(1)}},
		},
	}
	client := &delayingPerformanceClient{
		scriptedPerformanceClient: base,
		walkDelays: map[string]time.Duration{
			mikrotikOIDs.InterfaceStatsNameOID: 25 * time.Millisecond,
		},
	}
	collector := NewPerformanceCollector(registry, func(string, domain.SNMPCredentials, time.Duration, int) (SNMPClient, error) {
		return client, nil
	})

	result := collector.PollWithOptions(context.Background(), domain.Device{
		ID:     uuid.New(),
		IP:     "192.0.2.78",
		Vendor: "mikrotik",
		SNMPCredentials: domain.SNMPCredentials{
			Version: domain.SNMPVersionV2c,
			V2c:     &domain.SNMPv2cCredentials{Community: "public"},
		},
		Interfaces: []domain.Interface{{IfIndex: 1, IfName: "ether1", IfType: 6}},
	}, 20*time.Millisecond, 0, PerformancePollOptions{
		ExpectedInterval:      30 * time.Second,
		CollectInterfaceStats: true,
	})

	if result.Err != nil {
		t.Fatalf("Err = %v, want nil when optional stats budget expires", result.Err)
	}
	for _, skippedOID := range []string{
		mikrotikOIDs.InterfaceStatsLinkDownsOID,
		mikrotikOIDs.InterfaceStatsRxFCSErrorOID,
		mikrotikOIDs.InterfaceStatsTxFCSErrorOID,
	} {
		if slices.Contains(base.bulkWalkCalls, skippedOID) {
			t.Fatalf("BulkWalk calls = %v, want %s skipped after stats budget expired", base.bulkWalkCalls, skippedOID)
		}
	}
}
