package vendor

// This file exercises registry behavior so refactors preserve the documented contract.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestRegistryLoadAndMatch(t *testing.T) {
	dir := t.TempDir()

	defaultYAML := `
vendor:
  name: default
  display_name: Generic SNMP

detection:
  sys_object_id_prefixes: []

metrics:
  prometheus:
    cpu: 'hrProcessorLoad{%label%}'
    memory: 'hrStorageUsed{%label%}'
    temperature: 'entPhySensorValue{%label%}'
    uptime: 'sysUpTime{%label%}'

snmp:
  static: {}
  operational:
    sys_uptime_oid: ".1.3.6.1.2.1.1.3.0"
    if_oper_status_oid: ".1.3.6.1.2.1.2.2.1.8"
  performance:
    cpu_oid: ".1.3.6.1.2.1.25.3.3.1.2"
    temperature_oid: ".1.3.6.1.2.1.99.1.1.1.4"
    temperature_scale: 1.0
`
	mikrotikYAML := `
vendor:
  name: mikrotik
  display_name: MikroTik

detection:
  sys_object_id_prefixes:
    - "1.3.6.1.4.1.14988"
  sys_descr_patterns:
    - "RouterOS"

device_type_rules:
  - match:
      sys_descr_contains: "RouterOS"
    type: router
  - match:
      sys_descr_contains: "SwOS"
    type: switch
  - type: unknown

model_extraction:
  sys_descr_regex: "RouterOS\\s+(\\S+)"
  capture_group: 1

metrics:
  prometheus:
    cpu: "mtxrHlCpuLoad{%label%}"

snmp:
  static:
    software_version_oid: ".1.3.6.1.4.1.14988.1.1.4.4"
  operational: {}
  performance:
    temperature_oid: ".1.3.6.1.4.1.14988.1.1.3.10.0"
    temperature_scale: 0.1
`

	os.WriteFile(filepath.Join(dir, "default.yaml"), []byte(defaultYAML), 0644)
	os.WriteFile(filepath.Join(dir, "mikrotik.yaml"), []byte(mikrotikYAML), 0644)

	reg, err := LoadRegistry(dir)
	if err != nil {
		t.Fatalf("LoadRegistry failed: %v", err)
	}

	// MikroTik matched by OID prefix
	v := reg.Match("1.3.6.1.4.1.14988.1.1.2", "RouterOS RB5009UG+S+")
	if v.Vendor.Name != "mikrotik" {
		t.Errorf("expected mikrotik, got %q", v.Vendor.Name)
	}

	// Unknown device falls back to default
	v = reg.Match("1.3.6.1.4.1.9.1.2500", "Cisco IOS whatever")
	if v.Vendor.Name != "default" {
		t.Errorf("expected default, got %q", v.Vendor.Name)
	}

	// sysDescr pattern fallback
	v = reg.Match("1.3.6.1.4.1.99999", "RouterOS something")
	if v.Vendor.Name != "mikrotik" {
		t.Errorf("expected mikrotik via sysDescr, got %q", v.Vendor.Name)
	}
}

func TestResolveMetrics(t *testing.T) {
	dir := t.TempDir()

	defaultYAML := `
vendor:
  name: default
  display_name: Generic SNMP

metrics:
  prometheus:
    cpu: "hrProcessorLoad{%label%}"
    memory: "hrStorageUsed{%label%}"
    temperature: "entPhySensorValue{%label%}"
    uptime: "sysUpTime{%label%}"
`
	mikrotikYAML := `
vendor:
  name: mikrotik
  display_name: MikroTik

detection:
  sys_object_id_prefixes:
    - "1.3.6.1.4.1.14988"

metrics:
  prometheus:
    cpu: "mtxrHlCpuLoad{%label%}"
`
	os.WriteFile(filepath.Join(dir, "default.yaml"), []byte(defaultYAML), 0644)
	os.WriteFile(filepath.Join(dir, "mikrotik.yaml"), []byte(mikrotikYAML), 0644)

	reg, err := LoadRegistry(dir)
	if err != nil {
		t.Fatalf("LoadRegistry failed: %v", err)
	}

	m := reg.ResolvePrometheusMetrics("mikrotik")
	if m.CPU != "mtxrHlCpuLoad{%label%}" {
		t.Errorf("expected mikrotik cpu, got %q", m.CPU)
	}
	if m.Memory != "hrStorageUsed{%label%}" {
		t.Errorf("expected default memory, got %q", m.Memory)
	}
	if m.Temperature != "entPhySensorValue{%label%}" {
		t.Errorf("expected default temperature, got %q", m.Temperature)
	}

	m = reg.ResolvePrometheusMetrics("unknown_vendor")
	if m.CPU != "hrProcessorLoad{%label%}" {
		t.Errorf("expected default cpu, got %q", m.CPU)
	}
}

func TestResolveDeviceType(t *testing.T) {
	dir := t.TempDir()

	defaultYAML := `
vendor:
  name: default
  display_name: Generic SNMP

device_type_rules:
  - match:
      sys_descr_contains: "router"
    type: router
  - match:
      sys_descr_contains: "switch"
    type: switch
  - match:
      sys_descr_contains: "access point"
    type: ap
  - type: unknown
`
	mikrotikYAML := `
vendor:
  name: mikrotik
  display_name: MikroTik

detection:
  sys_object_id_prefixes:
    - "1.3.6.1.4.1.14988"

device_type_rules:
  - match:
      sys_descr_contains: "RouterOS"
    type: router
  - match:
      sys_descr_contains: "SwOS"
    type: switch
  - type: unknown
`
	os.WriteFile(filepath.Join(dir, "default.yaml"), []byte(defaultYAML), 0644)
	os.WriteFile(filepath.Join(dir, "mikrotik.yaml"), []byte(mikrotikYAML), 0644)

	reg, err := LoadRegistry(dir)
	if err != nil {
		t.Fatalf("LoadRegistry failed: %v", err)
	}

	if dt := reg.ResolveDeviceType("mikrotik", "RouterOS RB5009"); dt != "router" {
		t.Errorf("expected router, got %q", dt)
	}
	if dt := reg.ResolveDeviceType("mikrotik", "SwOS 2.14"); dt != "switch" {
		t.Errorf("expected switch, got %q", dt)
	}
	if dt := reg.ResolveDeviceType("default", "Some random router"); dt != "router" {
		t.Errorf("expected router, got %q", dt)
	}
}

func TestExtractModel(t *testing.T) {
	dir := t.TempDir()

	defaultYAML := `
vendor:
  name: default
  display_name: Generic SNMP
`
	mikrotikYAML := `
vendor:
  name: mikrotik
  display_name: MikroTik

detection:
  sys_object_id_prefixes:
    - "1.3.6.1.4.1.14988"

model_extraction:
  sys_descr_regex: "RouterOS\\s+(\\S+)"
  capture_group: 1
`
	os.WriteFile(filepath.Join(dir, "default.yaml"), []byte(defaultYAML), 0644)
	os.WriteFile(filepath.Join(dir, "mikrotik.yaml"), []byte(mikrotikYAML), 0644)

	reg, err := LoadRegistry(dir)
	if err != nil {
		t.Fatalf("LoadRegistry failed: %v", err)
	}

	if model := reg.ExtractModel("mikrotik", "RouterOS RB5009UG+S+ (stable)"); model != "RB5009UG+S+" {
		t.Errorf("expected RB5009UG+S+, got %q", model)
	}
	if model := reg.ExtractModel("default", "Some device"); model != "Unknown" {
		t.Errorf("expected Unknown, got %q", model)
	}
}

func TestResolveSNMPConfig(t *testing.T) {
	dir := t.TempDir()

	defaultYAML := `
vendor:
  name: default
  display_name: Generic SNMP

snmp:
  static: {}
  operational:
    sys_uptime_oid: ".1.3.6.1.2.1.1.3.0"
    if_oper_status_oid: ".1.3.6.1.2.1.2.2.1.8"
  performance:
    temperature_oid: ".1.3.6.1.2.1.99.1.1.1.4"
    temperature_scale: 1.0
    cpu_oid: ".1.3.6.1.2.1.25.3.3.1.2"
`
	mikrotikYAML := `
vendor:
  name: mikrotik
  display_name: MikroTik

detection:
  sys_object_id_prefixes:
    - "1.3.6.1.4.1.14988"

snmp:
  static:
    software_version_oid: ".1.3.6.1.4.1.14988.1.1.4.4"
  operational: {}
  performance:
    temperature_oid: ".1.3.6.1.4.1.14988.1.1.3.10.0"
    temperature_scale: 0.1
`
	os.WriteFile(filepath.Join(dir, "default.yaml"), []byte(defaultYAML), 0644)
	os.WriteFile(filepath.Join(dir, "mikrotik.yaml"), []byte(mikrotikYAML), 0644)

	reg, err := LoadRegistry(dir)
	if err != nil {
		t.Fatalf("LoadRegistry failed: %v", err)
	}

	s := reg.ResolveSNMPConfig("mikrotik")
	if s.Static.SoftwareVersionOID != ".1.3.6.1.4.1.14988.1.1.4.4" {
		t.Errorf("expected mikrotik software version OID, got %q", s.Static.SoftwareVersionOID)
	}
	if s.Performance.TemperatureOID != ".1.3.6.1.4.1.14988.1.1.3.10.0" {
		t.Errorf("expected mikrotik temp OID, got %q", s.Performance.TemperatureOID)
	}
	if s.Performance.TemperatureScale != 0.1 {
		t.Errorf("expected 0.1 scale, got %f", s.Performance.TemperatureScale)
	}
	if s.Performance.CPUOID != ".1.3.6.1.2.1.25.3.3.1.2" {
		t.Errorf("expected default cpu OID, got %q", s.Performance.CPUOID)
	}
}

func TestLoadRealVendors(t *testing.T) {
	reg, err := LoadRegistryFromEmbedded()
	if err != nil {
		t.Fatalf("LoadRegistryFromEmbedded failed: %v", err)
	}

	v := reg.Match("1.3.6.1.4.1.14988.1.1.2", "RouterOS RB5009")
	if v.Vendor.Name != "mikrotik" {
		t.Errorf("expected mikrotik, got %q", v.Vendor.Name)
	}

	// Unknown device gets default
	v = reg.Match("1.3.6.1.4.1.9.1.2500", "Cisco IOS")
	if v.Vendor.Name != "default" {
		t.Errorf("expected default, got %q", v.Vendor.Name)
	}

	// Verify embedded default hrSystemUptime and MikroTik extended OIDs resolve cleanly.
	opDefault := reg.ResolveOperationalOIDs("default")
	if opDefault.HrSystemUptimeOID != ".1.3.6.1.2.1.25.1.1.0" {
		t.Errorf("default HrSystemUptimeOID = %q, want .1.3.6.1.2.1.25.1.1.0", opDefault.HrSystemUptimeOID)
	}
	opMikroTik := reg.ResolveOperationalOIDs("mikrotik")
	if opMikroTik.HrSystemUptimeOID != ".1.3.6.1.2.1.25.1.1.0" {
		t.Errorf("mikrotik inherited HrSystemUptimeOID = %q, want .1.3.6.1.2.1.25.1.1.0", opMikroTik.HrSystemUptimeOID)
	}

	perfDefault := reg.ResolvePerformanceOIDs("default")
	if perfDefault.VoltageOID != "" || perfDefault.GaugeTableNameOID != "" || perfDefault.InterfaceStatsNameOID != "" {
		t.Errorf("default vendor should leave MikroTik-specific OIDs empty, got %+v", perfDefault)
	}

	perfMikroTik := reg.ResolvePerformanceOIDs("mikrotik")
	if perfMikroTik.VoltageOID != ".1.3.6.1.4.1.14988.1.1.3.8.0" || perfMikroTik.VoltageScale != 0.1 {
		t.Errorf("mikrotik voltage config = (%q, %v), want (.1.3.6.1.4.1.14988.1.1.3.8.0, 0.1)", perfMikroTik.VoltageOID, perfMikroTik.VoltageScale)
	}
	if perfMikroTik.GaugeTableNameOID != ".1.3.6.1.4.1.14988.1.1.3.100.1.2" ||
		perfMikroTik.GaugeTableValueOID != ".1.3.6.1.4.1.14988.1.1.3.100.1.3" ||
		perfMikroTik.GaugeTableUnitOID != ".1.3.6.1.4.1.14988.1.1.3.100.1.4" {
		t.Errorf("unexpected mikrotik gauge table OIDs: %+v", perfMikroTik)
	}
	if perfMikroTik.InterfaceStatsNameOID != ".1.3.6.1.4.1.14988.1.1.14.1.1.2" ||
		perfMikroTik.InterfaceStatsRxFCSErrorOID != ".1.3.6.1.4.1.14988.1.1.14.1.1.45" ||
		perfMikroTik.InterfaceStatsTxFCSErrorOID != ".1.3.6.1.4.1.14988.1.1.14.1.1.87" ||
		perfMikroTik.InterfaceStatsLinkDownsOID != ".1.3.6.1.4.1.14988.1.1.14.1.1.90" {
		t.Errorf("unexpected mikrotik interface stats OIDs: %+v", perfMikroTik)
	}
}

// ---------------------------------------------------------------------------
// TestRegistryConcurrency (DEBT-09)
// ---------------------------------------------------------------------------
// Verifies that the Registry is safe for concurrent read and write access.
// Without mutex protection, the race detector will flag data races on the
// vendors slice and fallback struct fields.
//
// This test is designed to be run with -race. It will PASS without -race
// even on unprotected code, but FAIL with -race when the Registry lacks
// synchronization.
func TestRegistryConcurrency(t *testing.T) {
	dir := t.TempDir()

	defaultYAML := `
vendor:
  name: default
  display_name: Generic SNMP

detection:
  sys_object_id_prefixes: []

metrics:
  prometheus:
    cpu: 'hrProcessorLoad{%label%}'
    memory: 'hrStorageUsed{%label%}'
    temperature: 'entPhySensorValue{%label%}'
    uptime: 'sysUpTime{%label%}'

snmp:
  static: {}
  operational:
    sys_uptime_oid: ".1.3.6.1.2.1.1.3.0"
    if_oper_status_oid: ".1.3.6.1.2.1.2.2.1.8"
  performance:
    cpu_oid: ".1.3.6.1.2.1.25.3.3.1.2"
    temperature_oid: ".1.3.6.1.2.1.99.1.1.1.4"
    temperature_scale: 1.0

backup:
  supported: false
`
	mikrotikYAML := `
vendor:
  name: mikrotik
  display_name: MikroTik

detection:
  sys_object_id_prefixes:
    - "1.3.6.1.4.1.14988"
  sys_descr_patterns:
    - "RouterOS"

backup:
  supported: true
  methods:
    - ssh
  ssh_commands:
    export_running: "/export"
`

	os.WriteFile(filepath.Join(dir, "default.yaml"), []byte(defaultYAML), 0644)
	os.WriteFile(filepath.Join(dir, "mikrotik.yaml"), []byte(mikrotikYAML), 0644)

	reg, err := LoadRegistry(dir)
	if err != nil {
		t.Fatalf("LoadRegistry failed: %v", err)
	}

	var wg sync.WaitGroup

	// 10 reader goroutines doing concurrent reads
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				_ = reg.Match("1.3.6.1.4.1.14988.1.1.2", "RouterOS RB5009")
				_ = reg.ResolveBackupConfig("mikrotik")
				_ = reg.ResolvePrometheusMetrics("mikrotik")
				_ = reg.ResolveSNMPConfig("mikrotik")
				_ = reg.ResolvePerformanceOIDs("mikrotik")
				_ = reg.ResolveOperationalOIDs("mikrotik")
				_ = reg.ResolveDeviceType("mikrotik", "RouterOS RB5009")
				_ = reg.ExtractModel("mikrotik", "RouterOS RB5009")
				_ = reg.GetAllVendorNames()
				_ = reg.GetDisplayName("mikrotik")
				_ = reg.VendorCount()
			}
		}()
	}

	// 2 writer goroutines doing concurrent config updates
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				cfg := VendorConfig{
					Vendor: VendorInfo{Name: "mikrotik", DisplayName: "MikroTik Updated"},
					Detection: Detection{
						SysObjectIDPrefixes: []string{"1.3.6.1.4.1.14988"},
						SysDescrPatterns:    []string{"RouterOS"},
					},
					Backup: BackupConfig{Supported: true},
				}
				data, _ := json.Marshal(cfg)
				_ = reg.UpdateConfig("mikrotik", data)
			}
		}()
	}

	wg.Wait()

	// Verify registry is still functional after concurrent operations
	v := reg.Match("1.3.6.1.4.1.14988.1.1.2", "RouterOS RB5009")
	if v.Vendor.Name != "mikrotik" {
		t.Errorf("expected mikrotik after concurrent ops, got %q", v.Vendor.Name)
	}

	if reg.VendorCount() < 2 {
		t.Errorf("expected at least 2 vendors (default + mikrotik), got %d", reg.VendorCount())
	}
}

// TestResolvePerformanceOIDs_VendorOverride verifies that per-tier resolution
// merges vendor-specific OIDs over defaults, respecting empty-string semantics:
// a vendor's empty CPUOID does NOT clobber the default.
func TestResolvePerformanceOIDs_VendorOverride(t *testing.T) {
	dir := t.TempDir()

	defaultYAML := `
vendor:
  name: default
  display_name: Generic SNMP

snmp:
  static: {}
  operational:
    sys_uptime_oid: ".1.3.6.1.2.1.1.3.0"
    if_oper_status_oid: ".1.3.6.1.2.1.2.2.1.8"
  performance:
    cpu_oid: ".1.3.6.1.2.1.25.3.3.1.2"
    memory_used_oid: ".1.3.6.1.2.1.25.2.3.1.6"
    memory_total_oid: ".1.3.6.1.2.1.25.2.3.1.5"
    temperature_oid: ".1.3.6.1.2.1.99.1.1.1.4"
    temperature_scale: 1.0
`
	mikrotikYAML := `
vendor:
  name: mikrotik
  display_name: MikroTik

detection:
  sys_object_id_prefixes:
    - "1.3.6.1.4.1.14988"

snmp:
  static: {}
  operational: {}
  performance:
    temperature_oid: ".1.3.6.1.4.1.14988.1.1.3.10.0"
    temperature_scale: 0.1
`
	os.WriteFile(filepath.Join(dir, "default.yaml"), []byte(defaultYAML), 0644)
	os.WriteFile(filepath.Join(dir, "mikrotik.yaml"), []byte(mikrotikYAML), 0644)

	reg, err := LoadRegistry(dir)
	if err != nil {
		t.Fatalf("LoadRegistry failed: %v", err)
	}

	// mikrotik does not set CPUOID — must fall back to default's value
	p := reg.ResolvePerformanceOIDs("mikrotik")
	if p.CPUOID != ".1.3.6.1.2.1.25.3.3.1.2" {
		t.Errorf("expected default CPUOID for mikrotik (fallback), got %q", p.CPUOID)
	}
	// mikrotik overrides TemperatureOID
	if p.TemperatureOID != ".1.3.6.1.4.1.14988.1.1.3.10.0" {
		t.Errorf("expected mikrotik TemperatureOID override, got %q", p.TemperatureOID)
	}
	// mikrotik overrides TemperatureScale
	if p.TemperatureScale != 0.1 {
		t.Errorf("expected mikrotik TemperatureScale 0.1, got %f", p.TemperatureScale)
	}

	// Non-existent vendor — must return default values without panic
	pDefault := reg.ResolvePerformanceOIDs("nonexistent")
	if pDefault.CPUOID != ".1.3.6.1.2.1.25.3.3.1.2" {
		t.Errorf("expected default CPUOID for nonexistent vendor, got %q", pDefault.CPUOID)
	}
	if pDefault.TemperatureOID != ".1.3.6.1.2.1.99.1.1.1.4" {
		t.Errorf("expected default TemperatureOID for nonexistent vendor, got %q", pDefault.TemperatureOID)
	}

	// Default vendor — returns default performance group untouched
	pExplicitDefault := reg.ResolvePerformanceOIDs("default")
	if pExplicitDefault.CPUOID != ".1.3.6.1.2.1.25.3.3.1.2" {
		t.Errorf("expected default CPUOID for explicit default vendor, got %q", pExplicitDefault.CPUOID)
	}
}

// TestResolveOperationalOIDs_DefaultStandardMIB verifies that standard-MIB
// operational OIDs from default.yaml are returned for all vendors that do not
// override them, including vendors with an empty operational block and
// non-existent vendors.
func TestResolveOperationalOIDs_DefaultStandardMIB(t *testing.T) {
	dir := t.TempDir()

	defaultYAML := `
vendor:
  name: default
  display_name: Generic SNMP

snmp:
  static: {}
  operational:
    sys_uptime_oid: ".1.3.6.1.2.1.1.3.0"
    if_oper_status_oid: ".1.3.6.1.2.1.2.2.1.8"
  performance:
    cpu_oid: ".1.3.6.1.2.1.25.3.3.1.2"
`
	mikrotikYAML := `
vendor:
  name: mikrotik
  display_name: MikroTik

detection:
  sys_object_id_prefixes:
    - "1.3.6.1.4.1.14988"

snmp:
  static: {}
  operational: {}
  performance:
    temperature_oid: ".1.3.6.1.4.1.14988.1.1.3.10.0"
    temperature_scale: 0.1
`
	os.WriteFile(filepath.Join(dir, "default.yaml"), []byte(defaultYAML), 0644)
	os.WriteFile(filepath.Join(dir, "mikrotik.yaml"), []byte(mikrotikYAML), 0644)

	reg, err := LoadRegistry(dir)
	if err != nil {
		t.Fatalf("LoadRegistry failed: %v", err)
	}

	// Vendor with empty operational block — must fall back to standard MIB OIDs
	op := reg.ResolveOperationalOIDs("mikrotik")
	if op.SysUpTimeOID != ".1.3.6.1.2.1.1.3.0" {
		t.Errorf("expected default SysUpTimeOID for mikrotik (empty operational), got %q", op.SysUpTimeOID)
	}
	if op.IfOperStatusOID != ".1.3.6.1.2.1.2.2.1.8" {
		t.Errorf("expected default IfOperStatusOID for mikrotik (empty operational), got %q", op.IfOperStatusOID)
	}

	// Non-existent vendor — must also fall back to standard MIB defaults
	opNonExistent := reg.ResolveOperationalOIDs("nonexistent")
	if opNonExistent.SysUpTimeOID != ".1.3.6.1.2.1.1.3.0" {
		t.Errorf("expected default SysUpTimeOID for nonexistent vendor, got %q", opNonExistent.SysUpTimeOID)
	}
}
