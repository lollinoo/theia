package postgres

import (
	"database/sql/driver"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/lollinoo/theia/internal/domain"
)

func TestDeviceConfigurationPreservesConcurrentFieldsAndRelations(t *testing.T) {
	db := setupTestDB(t)
	repo := NewDeviceRepo(db, testKeyring, nil)
	device := &domain.Device{ID: uuid.New(), IP: "192.0.2.1", Hostname: "before", Status: domain.DeviceStatusDown,
		MetricsSource: domain.MetricsSourceSNMP, Tags: map[string]string{},
		SNMPCredentials: domain.SNMPCredentials{Version: domain.SNMPVersionV2c, V2c: &domain.SNMPv2cCredentials{Community: "secret"}},
		Interfaces:      []domain.Interface{{IfIndex: 1, IfName: "eth0"}},
	}
	if err := repo.Create(device); err != nil {
		t.Fatal(err)
	}
	before, err := repo.GetByID(device.ID)
	if err != nil {
		t.Fatal(err)
	}
	var secretBefore string
	if err := db.QueryRow("SELECT snmp_credentials_json::text FROM devices WHERE id=$1", device.ID).Scan(&secretBefore); err != nil {
		t.Fatal(err)
	}
	// A stale PATCH view must never write a later probe's status or unrelated edits.
	patch, err := repo.GetDeviceForUpdate(device.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(patch.Interfaces) != 0 || patch.SNMPCredentials.V2c != nil {
		t.Fatal("PATCH projection loaded interfaces or secrets")
	}
	if _, err := db.Exec("UPDATE devices SET status='up', vendor='concurrent' WHERE id=$1", device.ID); err != nil {
		t.Fatal(err)
	}
	patch.Hostname = "after"
	if err := repo.UpdateConfiguration(patch, domain.DeviceConfigurationFields{Hostname: true}); err != nil {
		t.Fatal(err)
	}
	after, err := repo.GetByID(device.ID)
	if err != nil {
		t.Fatal(err)
	}
	var secretAfter string
	if err := db.QueryRow("SELECT snmp_credentials_json::text FROM devices WHERE id=$1", device.ID).Scan(&secretAfter); err != nil {
		t.Fatal(err)
	}
	if after.Hostname != "after" || after.Status != domain.DeviceStatusUp || after.Vendor != "concurrent" || secretBefore != secretAfter {
		t.Fatalf("overwrote unrelated fields: %+v", after)
	}
	if after.Interfaces[0].ID != before.Interfaces[0].ID || after.Addresses[0].ID != before.Addresses[0].ID {
		t.Fatal("replaced unchanged relationships")
	}
	patch.Notes = nil
	patch.PollIntervalOverride = nil
	if err := repo.UpdateConfiguration(patch, domain.DeviceConfigurationFields{Notes: true, PollIntervalOverride: true}); err != nil {
		t.Fatal(err)
	}
	if err := repo.UpdateConfiguration(&domain.Device{ID: uuid.New()}, domain.DeviceConfigurationFields{Hostname: true}); err == nil {
		t.Fatal("missing device update succeeded")
	}
}

func TestDeviceConfigurationNormalizationUsesCurrentVirtualAddress(t *testing.T) {
	db := setupTestDB(t)
	repo := NewDeviceRepo(db, testKeyring, nil)
	device := &domain.Device{ID: uuid.New(), DeviceType: domain.DeviceTypeVirtual}
	if err := repo.Create(device); err != nil {
		t.Fatal(err)
	}
	// The PATCH started against a legacy placeholder while another request
	// assigned an IP and the probe recorded a live status.
	patch, err := repo.GetDeviceForUpdate(device.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("UPDATE devices SET ip='192.0.2.4',status='up' WHERE id=$1", device.ID); err != nil {
		t.Fatal(err)
	}
	patch.Status = domain.DeviceStatusUnknown
	patch.Hostname = "renamed"
	if err := repo.UpdateConfiguration(patch, domain.DeviceConfigurationFields{Hostname: true, Status: true}); err != nil {
		t.Fatal(err)
	}
	var status string
	if err := db.QueryRow("SELECT status FROM devices WHERE id=$1", device.ID).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != "up" {
		t.Fatalf("stale normalization overwrote live status: %s", status)
	}
}

func TestDeviceConfigurationQueryAndScanAlignment_DynamicPolicy(t *testing.T) {
	deviceID := uuid.New()
	var rowEnabled any = false
	handler := &stubSQLHandler{
		query: func(query string, _ []driver.Value) (stubSQLRowsData, error) {
			switch {
			case strings.Contains(query, "FROM devices"):
				return stubSQLRowsData{
					columns: stubDeviceColumns,
					values:  [][]driver.Value{stubDeviceRow(deviceID, rowEnabled, "^ovpn-.*", 128)},
				}, nil
			case strings.Contains(query, "FROM device_addresses"):
				return stubSQLRowsData{columns: []string{"id", "device_id", "address", "label", "role", "is_primary", "priority", "probe_ports", "created_at", "updated_at"}}, nil
			case strings.Contains(query, "FROM device_areas"):
				return stubSQLRowsData{columns: []string{"area_id"}}, nil
			default:
				return stubSQLRowsData{}, nil
			}
		},
	}
	repo := NewDeviceRepo(newStubSQLDB(t, handler), testKeyring, nil)

	patch, err := repo.GetDeviceForUpdate(deviceID)
	if err != nil {
		t.Fatalf("GetDeviceForUpdate: %v", err)
	}
	if patch.DynamicInterfacesEnabled == nil || *patch.DynamicInterfacesEnabled || patch.DynamicInterfaceRegex != "^ovpn-.*" || patch.MaxInterfaceSeries != 128 {
		t.Fatalf("GetDeviceForUpdate policy mismatch: %+v", patch)
	}
	selCall, ok := findRecordedCall(handler.calls, "FROM devices")
	if !ok {
		t.Fatal("missing GetDeviceForUpdate SELECT")
	}
	for _, col := range []string{"dynamic_interfaces_enabled", "dynamic_interface_regex", "max_interface_series"} {
		if !strings.Contains(selCall.query, col) {
			t.Fatalf("GetDeviceForUpdate SELECT missing %s: %s", col, selCall.query)
		}
	}

	// Clearing via explicit field flags passes NULL for enabled and empty/0 for regex/max.
	handler.calls = nil
	patch.DynamicInterfacesEnabled = nil
	patch.DynamicInterfaceRegex = ""
	patch.MaxInterfaceSeries = 0
	if err := repo.UpdateConfiguration(patch, domain.DeviceConfigurationFields{
		DynamicInterfacesEnabled: true,
		DynamicInterfaceRegex:    true,
		MaxInterfaceSeries:       true,
	}); err != nil {
		t.Fatalf("UpdateConfiguration(clear): %v", err)
	}
	updCall, ok := findRecordedCall(handler.calls, "UPDATE devices SET")
	if !ok {
		t.Fatal("missing UPDATE devices call")
	}
	if got := countMaxPlaceholder(updCall.query); got != len(updCall.args) {
		t.Fatalf("UPDATE placeholders = %d, args = %d", got, len(updCall.args))
	}
	if updCall.args[1] != nil || updCall.args[2] != "" || updCall.args[3] != int64(0) {
		t.Fatalf("UpdateConfiguration clear args = %#v, want [now nil \"\" 0 id]", updCall.args)
	}

	// Updating unrelated fields must NOT touch dynamic policy columns.
	handler.calls = nil
	patch.Hostname = "renamed"
	if err := repo.UpdateConfiguration(patch, domain.DeviceConfigurationFields{Hostname: true}); err != nil {
		t.Fatalf("UpdateConfiguration(hostname): %v", err)
	}
	hostCall, ok := findRecordedCall(handler.calls, "UPDATE devices SET")
	if !ok {
		t.Fatal("missing hostname UPDATE call")
	}
	for _, col := range []string{"dynamic_interfaces_enabled", "dynamic_interface_regex", "max_interface_series"} {
		if strings.Contains(hostCall.query, col) {
			t.Fatalf("unrelated UpdateConfiguration unexpectedly set %s: %s", col, hostCall.query)
		}
	}

	// NULL dynamic_interfaces_enabled scans back as nil (inherit).
	rowEnabled = nil
	patchNil, err := repo.GetDeviceForUpdate(deviceID)
	if err != nil {
		t.Fatalf("GetDeviceForUpdate(nil): %v", err)
	}
	if patchNil.DynamicInterfacesEnabled != nil {
		t.Fatalf("expected nil DynamicInterfacesEnabled for NULL column, got %v", *patchNil.DynamicInterfacesEnabled)
	}
}

func TestDeviceConfiguration_DynamicInterfacePolicyRoundTrip(t *testing.T) {
	db := setupTestDB(t)
	repo := NewDeviceRepo(db, testKeyring, nil)
	device := &domain.Device{ID: uuid.New(), IP: "192.0.2.55", Hostname: "cfg-policy", Tags: map[string]string{}}
	if err := repo.Create(device); err != nil {
		t.Fatal(err)
	}

	patch, err := repo.GetDeviceForUpdate(device.ID)
	if err != nil {
		t.Fatal(err)
	}
	enabled := true
	patch.DynamicInterfacesEnabled = &enabled
	patch.DynamicInterfaceRegex = "^sstp-.*"
	patch.MaxInterfaceSeries = 64
	if err := repo.UpdateConfiguration(patch, domain.DeviceConfigurationFields{
		DynamicInterfacesEnabled: true,
		DynamicInterfaceRegex:    true,
		MaxInterfaceSeries:       true,
	}); err != nil {
		t.Fatal(err)
	}
	got, err := repo.GetDeviceForUpdate(device.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.DynamicInterfacesEnabled == nil || !*got.DynamicInterfacesEnabled || got.DynamicInterfaceRegex != "^sstp-.*" || got.MaxInterfaceSeries != 64 {
		t.Fatalf("policy after set = %+v", got)
	}

	got.DynamicInterfacesEnabled = nil
	if err := repo.UpdateConfiguration(got, domain.DeviceConfigurationFields{DynamicInterfacesEnabled: true}); err != nil {
		t.Fatal(err)
	}
	cleared, err := repo.GetDeviceForUpdate(device.ID)
	if err != nil {
		t.Fatal(err)
	}
	if cleared.DynamicInterfacesEnabled != nil || cleared.DynamicInterfaceRegex != "^sstp-.*" || cleared.MaxInterfaceSeries != 64 {
		t.Fatalf("policy after clear = %+v", cleared)
	}
}
