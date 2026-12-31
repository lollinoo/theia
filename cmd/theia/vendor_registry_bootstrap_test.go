package main

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/lollinoo/theia/internal/vendor"
)

func TestMergeMissingVendorConfigFields_BackfillsAllMonitoringOIDs(t *testing.T) {
	defaults := vendor.VendorConfig{
		SNMP: vendor.SNMPConfig{
			Static: vendor.StaticOIDs{
				SoftwareVersionOID: ".1.3.6.1.4.1.14988.1.1.4.4.0",
			},
			Operational: vendor.OperationalOIDs{
				HrSystemUptimeOID: ".1.3.6.1.2.1.25.1.1.0",
			},
			Performance: vendor.PerformanceOIDs{
				CPUOID:                      ".1.3.6.1.2.1.25.3.3.1.2",
				VoltageOID:                  ".1.3.6.1.4.1.14988.1.1.3.8.0",
				VoltageScale:                0.1,
				GaugeTableNameOID:           ".1.3.6.1.4.1.14988.1.1.3.100.1.2",
				GaugeTableValueOID:          ".1.3.6.1.4.1.14988.1.1.3.100.1.3",
				GaugeTableUnitOID:           ".1.3.6.1.4.1.14988.1.1.3.100.1.4",
				InterfaceStatsNameOID:       ".1.3.6.1.4.1.14988.1.1.14.1.1.2",
				InterfaceStatsLinkDownsOID:  ".1.3.6.1.4.1.14988.1.1.14.1.1.90",
				InterfaceStatsRxFCSErrorOID: ".1.3.6.1.4.1.14988.1.1.14.1.1.45",
				InterfaceStatsTxFCSErrorOID: ".1.3.6.1.4.1.14988.1.1.14.1.1.87",
			},
		},
	}

	legacy := vendor.VendorConfig{
		SNMP: vendor.SNMPConfig{
			Performance: vendor.PerformanceOIDs{
				CPUOID: deprecatedHrDeviceStatusCPUOID,
			},
		},
	}

	if changed := mergeMissingVendorConfigFields(&legacy, defaults); !changed {
		t.Fatal("mergeMissingVendorConfigFields() = false, want true for legacy row")
	}

	if legacy.SNMP.Static.SoftwareVersionOID != defaults.SNMP.Static.SoftwareVersionOID {
		t.Errorf("SoftwareVersionOID = %q, want %q", legacy.SNMP.Static.SoftwareVersionOID, defaults.SNMP.Static.SoftwareVersionOID)
	}
	if legacy.SNMP.Operational.HrSystemUptimeOID != defaults.SNMP.Operational.HrSystemUptimeOID {
		t.Errorf("HrSystemUptimeOID = %q, want %q", legacy.SNMP.Operational.HrSystemUptimeOID, defaults.SNMP.Operational.HrSystemUptimeOID)
	}
	if legacy.SNMP.Performance != defaults.SNMP.Performance {
		t.Errorf("Performance = %+v, want %+v", legacy.SNMP.Performance, defaults.SNMP.Performance)
	}

	// Re-running on an already backfilled record must be a no-op.
	if changed := mergeMissingVendorConfigFields(&legacy, defaults); changed {
		t.Fatal("second mergeMissingVendorConfigFields() = true, want false")
	}
}

func TestMergeMissingVendorConfigFields_NeverOverwritesOperatorCustomizations(t *testing.T) {
	defaults := vendor.VendorConfig{
		SNMP: vendor.SNMPConfig{
			Static: vendor.StaticOIDs{
				SoftwareVersionOID: ".1.3.6.1.4.1.14988.1.1.4.4.0",
			},
			Operational: vendor.OperationalOIDs{
				HrSystemUptimeOID: ".1.3.6.1.2.1.25.1.1.0",
			},
			Performance: vendor.PerformanceOIDs{
				CPUOID:                      ".1.3.6.1.2.1.25.3.3.1.2",
				VoltageOID:                  ".1.3.6.1.4.1.14988.1.1.3.8.0",
				VoltageScale:                0.1,
				GaugeTableNameOID:           ".1.3.6.1.4.1.14988.1.1.3.100.1.2",
				GaugeTableValueOID:          ".1.3.6.1.4.1.14988.1.1.3.100.1.3",
				GaugeTableUnitOID:           ".1.3.6.1.4.1.14988.1.1.3.100.1.4",
				InterfaceStatsNameOID:       ".1.3.6.1.4.1.14988.1.1.14.1.1.2",
				InterfaceStatsLinkDownsOID:  ".1.3.6.1.4.1.14988.1.1.14.1.1.90",
				InterfaceStatsRxFCSErrorOID: ".1.3.6.1.4.1.14988.1.1.14.1.1.45",
				InterfaceStatsTxFCSErrorOID: ".1.3.6.1.4.1.14988.1.1.14.1.1.87",
			},
		},
	}

	custom := vendor.VendorConfig{
		SNMP: vendor.SNMPConfig{
			Static: vendor.StaticOIDs{
				SoftwareVersionOID: ".1.3.6.1.4.1.99999.1.1",
			},
			Operational: vendor.OperationalOIDs{
				HrSystemUptimeOID: ".1.3.6.1.4.1.99999.1.2",
			},
			Performance: vendor.PerformanceOIDs{
				CPUOID:                      ".1.3.6.1.4.1.99999.2.1",
				VoltageOID:                  ".1.3.6.1.4.1.99999.2.2",
				VoltageScale:                0.01,
				GaugeTableNameOID:           ".1.3.6.1.4.1.99999.3.2",
				GaugeTableValueOID:          ".1.3.6.1.4.1.99999.3.3",
				GaugeTableUnitOID:           ".1.3.6.1.4.1.99999.3.4",
				InterfaceStatsNameOID:       ".1.3.6.1.4.1.99999.4.2",
				InterfaceStatsLinkDownsOID:  ".1.3.6.1.4.1.99999.4.90",
				InterfaceStatsRxFCSErrorOID: ".1.3.6.1.4.1.99999.4.45",
				InterfaceStatsTxFCSErrorOID: ".1.3.6.1.4.1.99999.4.87",
			},
		},
	}
	want := custom

	if changed := mergeMissingVendorConfigFields(&custom, defaults); changed {
		t.Fatal("mergeMissingVendorConfigFields() = true, want false when all operator fields are set")
	}
	if !reflect.DeepEqual(custom, want) {
		t.Fatalf("custom vendor config mutated:\ngot:  %+v\nwant: %+v", custom, want)
	}
}

func TestMergeMissingVendorConfigFields_PartialBackfillAndNilDst(t *testing.T) {
	if mergeMissingVendorConfigFields(nil, vendor.VendorConfig{}) {
		t.Fatal("mergeMissingVendorConfigFields(nil) = true, want false")
	}

	defaults := vendor.VendorConfig{
		SNMP: vendor.SNMPConfig{
			Operational: vendor.OperationalOIDs{HrSystemUptimeOID: ".1.3.6.1.2.1.25.1.1.0"},
			Performance: vendor.PerformanceOIDs{
				VoltageOID:   ".1.3.6.1.4.1.14988.1.1.3.8.0",
				VoltageScale: 0.1,
			},
		},
	}
	partial := vendor.VendorConfig{
		SNMP: vendor.SNMPConfig{
			Performance: vendor.PerformanceOIDs{
				VoltageOID: ".1.3.6.1.4.1.99999.8.0",
			},
		},
	}

	if changed := mergeMissingVendorConfigFields(&partial, defaults); !changed {
		t.Fatal("mergeMissingVendorConfigFields() = false, want true for missing fields")
	}
	if partial.SNMP.Operational.HrSystemUptimeOID != ".1.3.6.1.2.1.25.1.1.0" {
		t.Errorf("HrSystemUptimeOID = %q, want backfilled default", partial.SNMP.Operational.HrSystemUptimeOID)
	}
	if partial.SNMP.Performance.VoltageOID != ".1.3.6.1.4.1.99999.8.0" {
		t.Errorf("VoltageOID = %q, want preserved custom OID", partial.SNMP.Performance.VoltageOID)
	}
	if partial.SNMP.Performance.VoltageScale != 0.1 {
		t.Errorf("VoltageScale = %v, want backfilled 0.1", partial.SNMP.Performance.VoltageScale)
	}
}

func TestMergeVendorConfigDefaults_EmbeddedDefaultAndMikrotik(t *testing.T) {
	registry, err := vendor.LoadRegistryFromEmbedded()
	if err != nil {
		t.Fatalf("LoadRegistryFromEmbedded: %v", err)
	}
	exported, err := registry.ExportAllConfigs()
	if err != nil {
		t.Fatalf("ExportAllConfigs: %v", err)
	}

	t.Run("default vendor backfills hr_system_uptime_oid", func(t *testing.T) {
		legacyJSON := []byte(`{"vendor":{"name":"default"},"snmp":{"operational":{"sys_uptime_oid":".1.3.6.1.2.1.1.3.0"}}}`)
		mergedJSON, changed, err := mergeVendorConfigDefaults(legacyJSON, exported["default"])
		if err != nil {
			t.Fatalf("mergeVendorConfigDefaults: %v", err)
		}
		if !changed {
			t.Fatal("expected legacy default vendor row to be updated")
		}
		var merged vendor.VendorConfig
		if err := json.Unmarshal(mergedJSON, &merged); err != nil {
			t.Fatalf("unmarshal merged default: %v", err)
		}
		if merged.SNMP.Operational.HrSystemUptimeOID != ".1.3.6.1.2.1.25.1.1.0" {
			t.Fatalf("HrSystemUptimeOID = %q, want .1.3.6.1.2.1.25.1.1.0", merged.SNMP.Operational.HrSystemUptimeOID)
		}
	})

	t.Run("mikrotik vendor backfills voltage, gauge table, and interface stats OIDs", func(t *testing.T) {
		legacyJSON := []byte(`{"vendor":{"name":"mikrotik"},"snmp":{"performance":{"temperature_oid":".1.3.6.1.4.1.99999.10.0","temperature_scale":0.5}}}`)
		mergedJSON, changed, err := mergeVendorConfigDefaults(legacyJSON, exported["mikrotik"])
		if err != nil {
			t.Fatalf("mergeVendorConfigDefaults: %v", err)
		}
		if !changed {
			t.Fatal("expected legacy mikrotik vendor row to be updated")
		}
		var merged vendor.VendorConfig
		if err := json.Unmarshal(mergedJSON, &merged); err != nil {
			t.Fatalf("unmarshal merged mikrotik: %v", err)
		}
		if merged.SNMP.Performance.TemperatureOID != ".1.3.6.1.4.1.99999.10.0" || merged.SNMP.Performance.TemperatureScale != 0.5 {
			t.Fatalf("custom temperature fields overwritten: %+v", merged.SNMP.Performance)
		}
		if merged.SNMP.Performance.VoltageOID == "" ||
			merged.SNMP.Performance.VoltageScale == 0 ||
			merged.SNMP.Performance.GaugeTableNameOID == "" ||
			merged.SNMP.Performance.GaugeTableValueOID == "" ||
			merged.SNMP.Performance.GaugeTableUnitOID == "" ||
			merged.SNMP.Performance.InterfaceStatsNameOID == "" ||
			merged.SNMP.Performance.InterfaceStatsLinkDownsOID == "" ||
			merged.SNMP.Performance.InterfaceStatsRxFCSErrorOID == "" ||
			merged.SNMP.Performance.InterfaceStatsTxFCSErrorOID == "" {
			t.Fatalf("mikrotik performance OIDs not fully backfilled: %+v", merged.SNMP.Performance)
		}
	})
}
