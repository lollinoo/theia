package postgres

// This file exercises device repo behavior so refactors preserve the documented contract.

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/lollinoo/theia/internal/domain"
)

func TestDeviceRepoGetBySysName_NormalizedLookup(t *testing.T) {
	db := newTestDB(t)
	repo := NewDeviceRepo(db, testKeyring, nil)

	first := &domain.Device{
		ID:       uuid.New(),
		Hostname: "dist-sw-01",
		IP:       "10.0.0.1",
		SysName:  "Dist-SW-01",
		Managed:  true,
		Status:   domain.DeviceStatusUp,
		Tags:     map[string]string{},
		SNMPCredentials: domain.SNMPCredentials{
			Version: domain.SNMPVersionV2c,
			V2c:     &domain.SNMPv2cCredentials{Community: "public"},
		},
	}
	if err := repo.Create(first); err != nil {
		t.Fatalf("Create first device failed: %v", err)
	}

	second := &domain.Device{
		ID:       uuid.New(),
		Hostname: "core-sw-02",
		IP:       "10.0.0.2",
		SysName:  "core-sw-02.example.net.",
		Managed:  true,
		Status:   domain.DeviceStatusUp,
		Tags:     map[string]string{},
		SNMPCredentials: domain.SNMPCredentials{
			Version: domain.SNMPVersionV2c,
			V2c:     &domain.SNMPv2cCredentials{Community: "public"},
		},
	}
	if err := repo.Create(second); err != nil {
		t.Fatalf("Create second device failed: %v", err)
	}

	tests := []struct {
		name       string
		lookup     string
		expectedID uuid.UUID
	}{
		{
			name:       "matches case and whitespace",
			lookup:     "  dist-sw-01  ",
			expectedID: first.ID,
		},
		{
			name:       "matches fqdn against short stored sysName",
			lookup:     "dist-sw-01.example.net.",
			expectedID: first.ID,
		},
		{
			name:       "matches short name against stored fqdn",
			lookup:     "CORE-SW-02",
			expectedID: second.ID,
		},
		{
			name:       "matches stored fqdn with different case",
			lookup:     "core-sw-02.EXAMPLE.NET.",
			expectedID: second.ID,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			device, err := repo.GetBySysName(tc.lookup)
			if err != nil {
				t.Fatalf("GetBySysName failed: %v", err)
			}
			if device == nil {
				t.Fatalf("expected device for lookup %q", tc.lookup)
			}
			if device.ID != tc.expectedID {
				t.Fatalf("expected device %s, got %s", tc.expectedID, device.ID)
			}
		})
	}
}

func TestDeviceRepoFindPhysicalVirtualIPConflictUsesScopedNormalizedLookup(t *testing.T) {
	db := newTestDB(t)
	repo := NewDeviceRepo(db, testKeyring, nil)

	virtual := &domain.Device{
		ID:         uuid.New(),
		Hostname:   "virtual-edge",
		IP:         " Example.Host ",
		DeviceType: domain.DeviceTypeVirtual,
		Managed:    true,
		Status:     domain.DeviceStatusUnknown,
		Tags:       map[string]string{},
	}
	if err := repo.Create(virtual); err != nil {
		t.Fatalf("Create virtual device failed: %v", err)
	}
	physical := &domain.Device{
		ID:         uuid.New(),
		Hostname:   "physical-edge",
		IP:         "10.0.0.10",
		DeviceType: domain.DeviceTypeRouter,
		Managed:    true,
		Status:     domain.DeviceStatusUp,
		Tags:       map[string]string{},
		SNMPCredentials: domain.SNMPCredentials{
			Version: domain.SNMPVersionV2c,
			V2c:     &domain.SNMPv2cCredentials{Community: "public"},
		},
	}
	if err := repo.Create(physical); err != nil {
		t.Fatalf("Create physical device failed: %v", err)
	}

	conflict, err := repo.FindPhysicalVirtualIPConflict("example.host", domain.DeviceTypeRouter, uuid.Nil)
	if err != nil {
		t.Fatalf("FindPhysicalVirtualIPConflict failed: %v", err)
	}
	if conflict == nil {
		t.Fatal("expected physical candidate to conflict with virtual device")
	}
	if conflict.ID != virtual.ID {
		t.Fatalf("conflict ID = %s, want %s", conflict.ID, virtual.ID)
	}
	if conflict.DeviceType != domain.DeviceTypeVirtual {
		t.Fatalf("conflict device type = %s, want virtual", conflict.DeviceType)
	}

	conflict, err = repo.FindPhysicalVirtualIPConflict("example.host", domain.DeviceTypeVirtual, uuid.Nil)
	if err != nil {
		t.Fatalf("FindPhysicalVirtualIPConflict same type failed: %v", err)
	}
	if conflict != nil {
		t.Fatalf("same-type virtual candidate returned conflict: %+v", conflict)
	}

	conflict, err = repo.FindPhysicalVirtualIPConflict("example.host", domain.DeviceTypeRouter, virtual.ID)
	if err != nil {
		t.Fatalf("FindPhysicalVirtualIPConflict excluded device failed: %v", err)
	}
	if conflict != nil {
		t.Fatalf("excluded device returned conflict: %+v", conflict)
	}
}

func TestDeviceRepoDatabaseRejectsPhysicalVirtualDuplicateIP(t *testing.T) {
	db := newTestDB(t)
	repo := NewDeviceRepo(db, testKeyring, nil)

	physical := &domain.Device{
		ID:         uuid.New(),
		Hostname:   "physical-edge",
		IP:         "10.0.0.99",
		DeviceType: domain.DeviceTypeRouter,
		Managed:    true,
		Status:     domain.DeviceStatusUp,
		Tags:       map[string]string{},
		SNMPCredentials: domain.SNMPCredentials{
			Version: domain.SNMPVersionV2c,
			V2c:     &domain.SNMPv2cCredentials{Community: "public"},
		},
	}
	if err := repo.Create(physical); err != nil {
		t.Fatalf("Create physical device failed: %v", err)
	}

	virtual := &domain.Device{
		ID:         uuid.New(),
		Hostname:   "virtual-edge",
		IP:         " 10.0.0.99 ",
		DeviceType: domain.DeviceTypeVirtual,
		Managed:    true,
		Status:     domain.DeviceStatusUnknown,
		Tags:       map[string]string{},
	}
	err := repo.Create(virtual)
	if err == nil {
		t.Fatal("expected database to reject physical/virtual duplicate IP")
	}
	if !isDeviceIPInvariantError(err) {
		t.Fatalf("Create duplicate error = %v, want device IP invariant error", err)
	}
}

func TestDeviceRepoCreateAllowsDuplicateVirtualAddress(t *testing.T) {
	db := newTestDB(t)
	repo := NewDeviceRepo(db, testKeyring, nil)
	first := &domain.Device{
		ID:         uuid.New(),
		Hostname:   "virtual-duplicate-first",
		IP:         "virtual-duplicate.example.net",
		DeviceType: domain.DeviceTypeVirtual,
		Status:     domain.DeviceStatusUnknown,
		Tags:       map[string]string{},
	}
	second := &domain.Device{
		ID:         uuid.New(),
		Hostname:   "virtual-duplicate-second",
		IP:         " VIRTUAL-DUPLICATE.EXAMPLE.NET ",
		DeviceType: domain.DeviceTypeVirtual,
		Status:     domain.DeviceStatusUnknown,
		Tags:       map[string]string{},
	}

	if err := repo.Create(first); err != nil {
		t.Fatalf("Create first virtual device failed: %v", err)
	}
	if err := repo.Create(second); err != nil {
		t.Fatalf("Create second virtual device failed: %v", err)
	}
	if got := importTestCount(t, db,
		`SELECT COUNT(*) FROM device_addresses WHERE normalized_address = $1`,
		"virtual-duplicate.example.net"); got != 2 {
		t.Fatalf("manual virtual address count = %d, want 2", got)
	}
}

func TestDeviceRepoCreatePublishes(t *testing.T) {
	db := newTestDB(t)
	onChange := make(chan struct{}, 2)
	repo := NewDeviceRepo(db, testKeyring, onChange)
	changes := repo.SubscribeDeviceChanges(2)
	device := &domain.Device{
		ID:         uuid.New(),
		Hostname:   "create-publish",
		IP:         "10.0.0.200",
		DeviceType: domain.DeviceTypeRouter,
		Managed:    true,
		Status:     domain.DeviceStatusUp,
		Tags:       map[string]string{},
		SNMPCredentials: domain.SNMPCredentials{
			Version: domain.SNMPVersionV2c,
			V2c:     &domain.SNMPv2cCredentials{Community: "public"},
		},
	}

	if err := repo.Create(device); err != nil {
		t.Fatalf("Create failed: %v", err)
	}
	select {
	case <-onChange:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for Create cache invalidation")
	}
	select {
	case <-onChange:
		t.Fatal("Create emitted more than one cache invalidation")
	default:
	}
	select {
	case event := <-changes:
		if event.Kind != domain.ChangeKindCreated || event.DeviceID != device.ID {
			t.Fatalf("Create event = %#v, want created event for %s", event, device.ID)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for Create device event")
	}
	select {
	case event := <-changes:
		t.Fatalf("Create emitted extra event %#v", event)
	default:
	}
}

func TestDeviceRepoGetByIDsForTopologySkipsSNMPDecryption(t *testing.T) {
	db := newTestDB(t)
	repo := NewDeviceRepo(db, testKeyring, nil)

	device := &domain.Device{
		ID:       uuid.New(),
		Hostname: "router-topology",
		IP:       "10.0.0.10",
		Managed:  true,
		Status:   domain.DeviceStatusUp,
		Tags:     map[string]string{},
		SNMPCredentials: domain.SNMPCredentials{
			Version: domain.SNMPVersionV2c,
			V2c:     &domain.SNMPv2cCredentials{Community: "public"},
		},
	}
	if err := repo.Create(device); err != nil {
		t.Fatalf("Create failed: %v", err)
	}

	_, err := db.Exec(
		`UPDATE devices SET snmp_credentials_json = $1 WHERE id = $2`,
		`{"version":"2c","v2c":{"community":"plaintext-community"}}`,
		device.ID.String(),
	)
	if err != nil {
		t.Fatalf("corrupting stored credentials failed: %v", err)
	}

	if _, err := repo.GetByIDs([]uuid.UUID{device.ID}); err == nil {
		t.Fatal("GetByIDs should fail when strict credential decryption sees plaintext")
	}

	devices, err := repo.GetByIDsForTopology([]uuid.UUID{device.ID})
	if err != nil {
		t.Fatalf("GetByIDsForTopology failed: %v", err)
	}
	if len(devices) != 1 {
		t.Fatalf("device count = %d, want 1", len(devices))
	}
	if devices[0].SNMPCredentials != (domain.SNMPCredentials{}) {
		t.Fatalf("SNMP credentials = %+v, want empty topology projection", devices[0].SNMPCredentials)
	}

	var stored sql.NullString
	if err := db.QueryRow(`SELECT snmp_credentials_json FROM devices WHERE id = $1`, device.ID.String()).Scan(&stored); err != nil {
		t.Fatalf("reading stored credentials failed: %v", err)
	}
	if !stored.Valid || stored.String == "" {
		t.Fatal("stored credentials unexpectedly empty")
	}
}

func TestDeviceRepoUpdateStaticDiscoverySkipsSNMPCredentials(t *testing.T) {
	db := newTestDB(t)
	onChange := make(chan struct{}, 2)
	repo := NewDeviceRepo(db, testKeyring, onChange)

	pollingEnabled := false
	notes := "preserve notes"
	pollOverride := 45
	device := &domain.Device{
		ID:                          uuid.New(),
		Hostname:                    "router-static",
		IP:                          "10.0.0.10",
		DeviceType:                  domain.DeviceTypeRouter,
		Status:                      domain.DeviceStatusUp,
		Managed:                     true,
		Tags:                        map[string]string{"role": "edge"},
		MetricsSource:               domain.MetricsSourcePrometheusSNMPFallback,
		PrometheusLabelName:         "instance",
		PrometheusLabelValue:        "router-static",
		PollClass:                   domain.PollClassStandard,
		PollIntervalOverride:        &pollOverride,
		PollingEnabled:              &pollingEnabled,
		Notes:                       &notes,
		ProbePorts:                  []int{161, 9161},
		TopologyDiscoveryMode:       domain.TopologyDiscoveryModeLLDP,
		TopologyBootstrapState:      domain.TopologyBootstrapStatePending,
		LastTopologyDiscoveryResult: "ports_pending",
		SysName:                     "router-old",
		SysDescr:                    "old descr",
		SysObjectID:                 ".1.3.6.1.4.1.9.1.1",
		HardwareModel:               "old model",
		OSVersion:                   "1.0",
		Vendor:                      "cisco",
		Interfaces: []domain.Interface{
			{IfIndex: 1, IfName: "ge-0/0/0", IfDescr: "old uplink", Speed: 1_000_000_000, AdminStatus: "up", OperStatus: "up"},
		},
		SNMPCredentials: domain.SNMPCredentials{
			Version: domain.SNMPVersionV2c,
			V2c:     &domain.SNMPv2cCredentials{Community: "public"},
		},
	}
	if err := repo.Create(device); err != nil {
		t.Fatalf("Create failed: %v", err)
	}
	select {
	case <-onChange:
	default:
	}
	changes := repo.SubscribeDeviceChanges(1)

	rawCredentials := `{"version":"2c","v2c":{"community":"plaintext-community"}}`
	if _, err := db.Exec(
		`UPDATE devices SET snmp_credentials_json = $1 WHERE id = $2`,
		rawCredentials,
		device.ID.String(),
	); err != nil {
		t.Fatalf("corrupting stored credentials failed: %v", err)
	}

	if _, err := repo.GetByIDs([]uuid.UUID{device.ID}); err == nil {
		t.Fatal("GetByIDs should fail when strict credential decryption sees plaintext")
	}

	devices, err := repo.GetByIDsForTopology([]uuid.UUID{device.ID})
	if err != nil {
		t.Fatalf("GetByIDsForTopology failed: %v", err)
	}
	if len(devices) != 1 {
		t.Fatalf("device count = %d, want 1", len(devices))
	}

	staticDevice := devices[0]
	staticDevice.Hostname = "router-static-new"
	staticDevice.SysName = "router-new"
	staticDevice.SysDescr = "new descr"
	staticDevice.SysObjectID = ".1.3.6.1.4.1.14988.1"
	staticDevice.HardwareModel = "new model"
	staticDevice.OSVersion = "2.0"
	staticDevice.Vendor = "mikrotik"
	staticDevice.DeviceType = domain.DeviceTypeSwitch
	staticDevice.PollClass = domain.PollClassCore
	staticDevice.Interfaces = []domain.Interface{
		{IfIndex: 7, IfName: "ether7", IfDescr: "new uplink", Speed: 10_000_000_000, AdminStatus: "up", OperStatus: "down"},
	}
	if err := repo.UpdateStaticDiscovery(&staticDevice); err != nil {
		t.Fatalf("UpdateStaticDiscovery failed: %v", err)
	}
	select {
	case <-onChange:
	case <-time.After(time.Second):
		t.Fatal("expected static discovery update to notify repository change listeners")
	}
	select {
	case event := <-changes:
		if event.Kind != domain.ChangeKindUpdated || event.DeviceID != device.ID {
			t.Fatalf("device change event = %#v, want updated event for %s", event, device.ID)
		}
	case <-time.After(time.Second):
		t.Fatal("expected static discovery update to publish device change event")
	}

	var storedCreds, storedProbePorts, storedMetricsSource, storedTags, storedTopologyMode, storedTopologyResult string
	var storedPollingEnabled int
	var storedNotes sql.NullString
	if err := db.QueryRow(
		`SELECT snmp_credentials_json, probe_ports, metrics_source, polling_enabled, notes, tags_json,
			topology_discovery_mode, last_topology_discovery_result
		FROM devices WHERE id = $1`,
		device.ID.String(),
	).Scan(&storedCreds, &storedProbePorts, &storedMetricsSource, &storedPollingEnabled, &storedNotes, &storedTags, &storedTopologyMode, &storedTopologyResult); err != nil {
		t.Fatalf("reading raw device row failed: %v", err)
	}
	if storedCreds != rawCredentials {
		t.Fatalf("snmp_credentials_json changed to %q, want unchanged corrupted blob", storedCreds)
	}
	if storedProbePorts != domain.FormatProbePortsCSV(device.ProbePorts) {
		t.Fatalf("probe_ports = %q, want unchanged", storedProbePorts)
	}
	if storedMetricsSource != string(domain.MetricsSourcePrometheusSNMPFallback) {
		t.Fatalf("metrics_source = %q, want unchanged", storedMetricsSource)
	}
	if storedPollingEnabled != 0 {
		t.Fatalf("polling_enabled = %d, want unchanged disabled value", storedPollingEnabled)
	}
	if !storedNotes.Valid || storedNotes.String != notes {
		t.Fatalf("notes = %#v, want unchanged %q", storedNotes, notes)
	}
	if !strings.Contains(storedTags, `"role":"edge"`) {
		t.Fatalf("tags_json = %q, want unchanged role tag", storedTags)
	}
	if storedTopologyMode != string(domain.TopologyDiscoveryModeLLDP) {
		t.Fatalf("topology_discovery_mode = %q, want unchanged", storedTopologyMode)
	}
	if storedTopologyResult != "ports_pending" {
		t.Fatalf("last_topology_discovery_result = %q, want unchanged", storedTopologyResult)
	}

	updated, err := repo.GetByIDsForTopology([]uuid.UUID{device.ID})
	if err != nil {
		t.Fatalf("GetByIDsForTopology after update failed: %v", err)
	}
	if len(updated) != 1 {
		t.Fatalf("updated device count = %d, want 1", len(updated))
	}
	got := updated[0]
	if got.SNMPCredentials != (domain.SNMPCredentials{}) {
		t.Fatalf("SNMP credentials = %+v, want empty topology projection", got.SNMPCredentials)
	}
	if got.Hostname != "router-static-new" || got.SysName != "router-new" || got.DeviceType != domain.DeviceTypeSwitch || got.PollClass != domain.PollClassCore {
		t.Fatalf("static fields not updated: hostname=%q sysName=%q deviceType=%q pollClass=%q", got.Hostname, got.SysName, got.DeviceType, got.PollClass)
	}
	if len(got.Interfaces) != 1 || got.Interfaces[0].IfIndex != 7 || got.Interfaces[0].IfName != "ether7" {
		t.Fatalf("interfaces = %#v, want replaced static interface", got.Interfaces)
	}
}

func TestDeviceRepoGetByIDsLoadsOnlyRequestedDevicesWithInterfacesAndAreas(t *testing.T) {
	db := newTestDB(t)
	repo := NewDeviceRepo(db, testKeyring, nil)
	areaRepo := NewAreaRepo(db)

	area := &domain.Area{
		ID:    uuid.New(),
		Name:  "Backbone",
		Color: "#00AEEF",
	}
	if err := areaRepo.Create(area); err != nil {
		t.Fatalf("Create area failed: %v", err)
	}

	first := &domain.Device{
		ID:         uuid.New(),
		Hostname:   "router-a",
		IP:         "10.80.0.1",
		Managed:    true,
		Status:     domain.DeviceStatusUp,
		Tags:       map[string]string{},
		DeviceType: domain.DeviceTypeRouter,
		SNMPCredentials: domain.SNMPCredentials{
			Version: domain.SNMPVersionV2c,
			V2c:     &domain.SNMPv2cCredentials{Community: "public"},
		},
		Interfaces: []domain.Interface{{IfIndex: 1, IfName: "ether1", IfDescr: "uplink", Speed: 1000000000}},
		AreaIDs:    []uuid.UUID{area.ID},
	}
	second := &domain.Device{
		ID:         uuid.New(),
		Hostname:   "router-b",
		IP:         "10.80.0.2",
		Managed:    true,
		Status:     domain.DeviceStatusUp,
		Tags:       map[string]string{},
		DeviceType: domain.DeviceTypeRouter,
		SNMPCredentials: domain.SNMPCredentials{
			Version: domain.SNMPVersionV2c,
			V2c:     &domain.SNMPv2cCredentials{Community: "public"},
		},
	}
	third := &domain.Device{
		ID:         uuid.New(),
		Hostname:   "router-c",
		IP:         "10.80.0.3",
		Managed:    true,
		Status:     domain.DeviceStatusUp,
		Tags:       map[string]string{},
		DeviceType: domain.DeviceTypeRouter,
		SNMPCredentials: domain.SNMPCredentials{
			Version: domain.SNMPVersionV2c,
			V2c:     &domain.SNMPv2cCredentials{Community: "public"},
		},
	}
	for _, device := range []*domain.Device{first, second, third} {
		if err := repo.Create(device); err != nil {
			t.Fatalf("Create device %s failed: %v", device.Hostname, err)
		}
	}

	devices, err := repo.GetByIDs([]uuid.UUID{second.ID, first.ID, uuid.New()})
	if err != nil {
		t.Fatalf("GetByIDs failed: %v", err)
	}
	if len(devices) != 2 {
		t.Fatalf("GetByIDs returned %d devices, want 2: %#v", len(devices), devices)
	}
	byID := make(map[uuid.UUID]domain.Device, len(devices))
	for _, device := range devices {
		byID[device.ID] = device
	}
	if _, ok := byID[third.ID]; ok {
		t.Fatalf("GetByIDs returned unrequested device %s", third.ID)
	}
	gotFirst := byID[first.ID]
	if len(gotFirst.Interfaces) != 1 || gotFirst.Interfaces[0].IfName != "ether1" {
		t.Fatalf("first interfaces = %#v, want ether1", gotFirst.Interfaces)
	}
	if len(gotFirst.AreaIDs) != 1 || gotFirst.AreaIDs[0] != area.ID {
		t.Fatalf("first area IDs = %#v, want %s", gotFirst.AreaIDs, area.ID)
	}

	empty, err := repo.GetByIDs(nil)
	if err != nil {
		t.Fatalf("GetByIDs(nil) failed: %v", err)
	}
	if len(empty) != 0 {
		t.Fatalf("GetByIDs(nil) = %#v, want empty", empty)
	}
}

func TestDeviceRepoCreateHydratesLegacyPrimaryAddress(t *testing.T) {
	db := newTestDB(t)
	repo := NewDeviceRepo(db, testKeyring, nil)

	device := &domain.Device{
		ID:         uuid.New(),
		Hostname:   "router-addresses",
		IP:         " 10.90.0.1 ",
		Managed:    true,
		Status:     domain.DeviceStatusUp,
		Tags:       map[string]string{},
		DeviceType: domain.DeviceTypeRouter,
		SNMPCredentials: domain.SNMPCredentials{
			Version: domain.SNMPVersionV2c,
			V2c:     &domain.SNMPv2cCredentials{Community: "public"},
		},
	}
	if err := repo.Create(device); err != nil {
		t.Fatalf("Create failed: %v", err)
	}

	got, err := repo.GetByID(device.ID)
	if err != nil {
		t.Fatalf("GetByID failed: %v", err)
	}
	if got.IP != "10.90.0.1" {
		t.Fatalf("IP = %q, want trimmed legacy primary", got.IP)
	}
	assertDeviceAddresses(t, got.Addresses, []addressExpectation{
		{address: "10.90.0.1", label: "Primary", role: domain.DeviceAddressRolePrimary, isPrimary: true, priority: 0},
	})
}

func TestDeviceRepoCreateUpdateAndLookupDeviceAddresses(t *testing.T) {
	db := newTestDB(t)
	repo := NewDeviceRepo(db, testKeyring, nil)

	device := &domain.Device{
		ID:         uuid.New(),
		Hostname:   "router-multi-address",
		IP:         "10.91.0.1",
		Managed:    true,
		Status:     domain.DeviceStatusUp,
		Tags:       map[string]string{},
		DeviceType: domain.DeviceTypeRouter,
		SNMPCredentials: domain.SNMPCredentials{
			Version: domain.SNMPVersionV2c,
			V2c:     &domain.SNMPv2cCredentials{Community: "public"},
		},
		Addresses: []domain.DeviceAddress{
			{Address: "10.91.0.1", Label: "mgmt", Role: domain.DeviceAddressRolePrimary, IsPrimary: true},
			{Address: "198.51.100.91", Label: "backup link", Role: domain.DeviceAddressRoleBackup, Priority: 10},
		},
	}
	if err := repo.Create(device); err != nil {
		t.Fatalf("Create failed: %v", err)
	}

	byAddress, err := repo.GetByAddress(" 198.51.100.91 ")
	if err != nil {
		t.Fatalf("GetByAddress failed: %v", err)
	}
	if byAddress == nil || byAddress.ID != device.ID {
		t.Fatalf("GetByAddress returned %#v, want device %s", byAddress, device.ID)
	}
	assertDeviceAddresses(t, byAddress.Addresses, []addressExpectation{
		{address: "10.91.0.1", label: "mgmt", role: domain.DeviceAddressRolePrimary, isPrimary: true, priority: 0},
		{address: "198.51.100.91", label: "backup link", role: domain.DeviceAddressRoleBackup, priority: 10},
	})

	byAddress.IP = "10.91.0.2"
	byAddress.Addresses = []domain.DeviceAddress{
		{Address: "10.91.0.2", Label: "new mgmt", Role: domain.DeviceAddressRolePrimary, IsPrimary: true},
		{Address: "monitor.example.test", Label: "monitor", Role: domain.DeviceAddressRoleMonitoring, Priority: 20},
	}
	if err := repo.Update(byAddress); err != nil {
		t.Fatalf("Update failed: %v", err)
	}

	updated, err := repo.GetByID(device.ID)
	if err != nil {
		t.Fatalf("GetByID after update failed: %v", err)
	}
	if updated.IP != "10.91.0.2" {
		t.Fatalf("updated IP = %q, want new primary", updated.IP)
	}
	assertDeviceAddresses(t, updated.Addresses, []addressExpectation{
		{address: "10.91.0.2", label: "new mgmt", role: domain.DeviceAddressRolePrimary, isPrimary: true, priority: 0},
		{address: "monitor.example.test", label: "monitor", role: domain.DeviceAddressRoleMonitoring, priority: 20},
	})
	if stale, err := repo.GetByAddress("198.51.100.91"); err != nil {
		t.Fatalf("GetByAddress stale failed: %v", err)
	} else if stale != nil {
		t.Fatalf("old backup address still resolved to device: %#v", stale)
	}
}

func TestDeviceRepoCreateAndGetPersistsProbePorts(t *testing.T) {
	db := newTestDB(t)
	repo := NewDeviceRepo(db, testKeyring, nil)

	device := &domain.Device{
		ID:         uuid.New(),
		Hostname:   "router-probe-ports",
		IP:         "10.94.0.1",
		ProbePorts: []int{22, 8291},
		Managed:    true,
		Status:     domain.DeviceStatusUp,
		Tags:       map[string]string{},
		DeviceType: domain.DeviceTypeRouter,
		SNMPCredentials: domain.SNMPCredentials{
			Version: domain.SNMPVersionV2c,
			V2c:     &domain.SNMPv2cCredentials{Community: "public"},
		},
		Addresses: []domain.DeviceAddress{
			{Address: "10.94.0.1", Label: "mgmt", Role: domain.DeviceAddressRolePrimary, IsPrimary: true},
			{Address: "198.51.100.94", Label: "backup oob", Role: domain.DeviceAddressRoleBackup, Priority: 10, ProbePorts: []int{2222}},
		},
	}
	if err := repo.Create(device); err != nil {
		t.Fatalf("Create failed: %v", err)
	}

	got, err := repo.GetByID(device.ID)
	if err != nil {
		t.Fatalf("GetByID failed: %v", err)
	}
	if !slices.Equal(got.ProbePorts, []int{22, 8291}) {
		t.Fatalf("ProbePorts = %#v, want %#v", got.ProbePorts, []int{22, 8291})
	}

	var backup *domain.DeviceAddress
	for i := range got.Addresses {
		if got.Addresses[i].Address == "198.51.100.94" && got.Addresses[i].Role == domain.DeviceAddressRoleBackup {
			backup = &got.Addresses[i]
			break
		}
	}
	if backup == nil {
		t.Fatalf("backup address not loaded: %#v", got.Addresses)
	}
	if !slices.Equal(backup.ProbePorts, []int{2222}) {
		t.Fatalf("backup ProbePorts = %#v, want %#v", backup.ProbePorts, []int{2222})
	}
}

func TestDeviceRepoBatchReadsHydrateAddresses(t *testing.T) {
	db := newTestDB(t)
	repo := NewDeviceRepo(db, testKeyring, nil)

	first := &domain.Device{
		ID:         uuid.New(),
		Hostname:   "router-address-a",
		IP:         "10.92.0.1",
		Managed:    true,
		Status:     domain.DeviceStatusUp,
		Tags:       map[string]string{},
		DeviceType: domain.DeviceTypeRouter,
		SNMPCredentials: domain.SNMPCredentials{
			Version: domain.SNMPVersionV2c,
			V2c:     &domain.SNMPv2cCredentials{Community: "public"},
		},
		Addresses: []domain.DeviceAddress{
			{Address: "10.92.0.1", Role: domain.DeviceAddressRolePrimary, IsPrimary: true},
			{Address: "198.51.100.92", Role: domain.DeviceAddressRoleBackup, Priority: 5},
		},
	}
	second := &domain.Device{
		ID:         uuid.New(),
		Hostname:   "router-address-b",
		IP:         "10.92.0.2",
		Managed:    true,
		Status:     domain.DeviceStatusUp,
		Tags:       map[string]string{},
		DeviceType: domain.DeviceTypeRouter,
		SNMPCredentials: domain.SNMPCredentials{
			Version: domain.SNMPVersionV2c,
			V2c:     &domain.SNMPv2cCredentials{Community: "public"},
		},
	}
	for _, device := range []*domain.Device{first, second} {
		if err := repo.Create(device); err != nil {
			t.Fatalf("Create %s failed: %v", device.Hostname, err)
		}
	}

	all, err := repo.GetAll()
	if err != nil {
		t.Fatalf("GetAll failed: %v", err)
	}
	assertDeviceFromListHasAddress(t, all, first.ID, "198.51.100.92")

	selected, err := repo.GetByIDs([]uuid.UUID{first.ID})
	if err != nil {
		t.Fatalf("GetByIDs failed: %v", err)
	}
	assertDeviceFromListHasAddress(t, selected, first.ID, "198.51.100.92")

	topology, err := repo.GetByIDsForTopology([]uuid.UUID{first.ID})
	if err != nil {
		t.Fatalf("GetByIDsForTopology failed: %v", err)
	}
	assertDeviceFromListHasAddress(t, topology, first.ID, "198.51.100.92")

	orphans, err := repo.GetOrphans()
	if err != nil {
		t.Fatalf("GetOrphans failed: %v", err)
	}
	assertDeviceFromListHasAddress(t, orphans, first.ID, "198.51.100.92")
}

func TestDeviceRepoRejectsDuplicateAddressForSameDevice(t *testing.T) {
	db := newTestDB(t)
	repo := NewDeviceRepo(db, testKeyring, nil)

	device := &domain.Device{
		ID:         uuid.New(),
		Hostname:   "router-duplicate-address",
		IP:         "10.93.0.1",
		Managed:    true,
		Status:     domain.DeviceStatusUp,
		Tags:       map[string]string{},
		DeviceType: domain.DeviceTypeRouter,
		SNMPCredentials: domain.SNMPCredentials{
			Version: domain.SNMPVersionV2c,
			V2c:     &domain.SNMPv2cCredentials{Community: "public"},
		},
		Addresses: []domain.DeviceAddress{
			{Address: "10.93.0.1", Role: domain.DeviceAddressRolePrimary, IsPrimary: true},
			{Address: " 10.93.0.1 ", Role: domain.DeviceAddressRoleBackup},
		},
	}
	if err := repo.Create(device); err != nil {
		t.Fatalf("Create should normalize duplicate addresses instead of failing: %v", err)
	}

	err := repo.ReplaceDeviceAddresses(device.ID, []domain.DeviceAddress{
		{Address: "10.93.0.1", Role: domain.DeviceAddressRolePrimary, IsPrimary: true},
		{Address: "10.93.0.1", Role: domain.DeviceAddressRoleBackup},
	})
	if err == nil {
		t.Fatal("expected duplicate address replacement to fail")
	}
	if !strings.Contains(strings.ToLower(err.Error()), "duplicate") &&
		!strings.Contains(strings.ToLower(err.Error()), "unique") {
		t.Fatalf("duplicate replacement error = %v, want unique/duplicate failure", err)
	}
}

func TestDeviceRepoGetOrphansReturnsDevicesWithoutCanvasMapMembership(t *testing.T) {
	db := newTestDB(t)
	repo := NewDeviceRepo(db, testKeyring, nil)
	areaRepo := NewAreaRepo(db)
	mapRepo := NewCanvasMapRepo(db)

	area := &domain.Area{
		ID:    uuid.New(),
		Name:  "Staging",
		Color: "#2979FF",
	}
	if err := areaRepo.Create(area); err != nil {
		t.Fatalf("Create area failed: %v", err)
	}

	mapped := &domain.Device{
		ID:         uuid.New(),
		Hostname:   "mapped-router",
		IP:         "10.90.0.1",
		Managed:    true,
		Status:     domain.DeviceStatusUp,
		Tags:       map[string]string{},
		DeviceType: domain.DeviceTypeRouter,
		SNMPCredentials: domain.SNMPCredentials{
			Version: domain.SNMPVersionV2c,
			V2c:     &domain.SNMPv2cCredentials{Community: "public"},
		},
	}
	orphan := &domain.Device{
		ID:         uuid.New(),
		Hostname:   "orphan-switch",
		IP:         "10.90.0.2",
		Managed:    true,
		Status:     domain.DeviceStatusUnknown,
		Tags:       map[string]string{},
		DeviceType: domain.DeviceTypeSwitch,
		SNMPCredentials: domain.SNMPCredentials{
			Version: domain.SNMPVersionV2c,
			V2c:     &domain.SNMPv2cCredentials{Community: "public"},
		},
		Interfaces: []domain.Interface{{IfIndex: 7, IfName: "ether7", IfDescr: "orphan port", Speed: 1000000000}},
		AreaIDs:    []uuid.UUID{area.ID},
	}
	if err := repo.Create(mapped); err != nil {
		t.Fatalf("Create mapped device failed: %v", err)
	}
	if err := repo.Create(orphan); err != nil {
		t.Fatalf("Create orphan device failed: %v", err)
	}

	canvasMap, err := mapRepo.Create(domain.CanvasMapCreate{
		Name:   "Operations",
		Filter: domain.CanvasMapFilter{DeviceIDs: []uuid.UUID{}},
	})
	if err != nil {
		t.Fatalf("Create canvas map failed: %v", err)
	}
	if err := mapRepo.ReplaceMembership(canvasMap.ID, domain.CanvasMapMembership{
		Devices: []domain.CanvasMapDeviceMembership{{
			DeviceID: mapped.ID,
			Role:     domain.CanvasMapDeviceRoleBase,
		}},
	}); err != nil {
		t.Fatalf("ReplaceMembership failed: %v", err)
	}

	devices, err := repo.GetOrphans()
	if err != nil {
		t.Fatalf("GetOrphans failed: %v", err)
	}
	if len(devices) != 1 {
		t.Fatalf("expected 1 orphan device, got %d", len(devices))
	}
	if devices[0].ID != orphan.ID {
		t.Fatalf("expected orphan device %s, got %s", orphan.ID, devices[0].ID)
	}
	if len(devices[0].Interfaces) != 1 || devices[0].Interfaces[0].IfName != "ether7" {
		t.Fatalf("expected orphan interfaces to be loaded, got %#v", devices[0].Interfaces)
	}
	if len(devices[0].AreaIDs) != 1 || devices[0].AreaIDs[0] != area.ID {
		t.Fatalf("expected orphan area IDs to be loaded, got %#v", devices[0].AreaIDs)
	}
}

func TestDeviceRepoGetBySysName_EmptyOrUnknownLookup(t *testing.T) {
	db := newTestDB(t)
	repo := NewDeviceRepo(db, testKeyring, nil)

	device := &domain.Device{
		ID:       uuid.New(),
		Hostname: "edge-sw-01",
		IP:       "10.0.0.3",
		SysName:  "edge-sw-01",
		Managed:  true,
		Status:   domain.DeviceStatusUp,
		Tags:     map[string]string{},
		SNMPCredentials: domain.SNMPCredentials{
			Version: domain.SNMPVersionV2c,
			V2c:     &domain.SNMPv2cCredentials{Community: "public"},
		},
	}
	if err := repo.Create(device); err != nil {
		t.Fatalf("Create device failed: %v", err)
	}

	for _, lookup := range []string{"", "   ", ".", "unknown-host.example.net"} {
		result, err := repo.GetBySysName(lookup)
		if err != nil {
			t.Fatalf("GetBySysName(%q) failed: %v", lookup, err)
		}
		if lookup == "unknown-host.example.net" && result != nil {
			t.Fatalf("expected nil for unknown lookup %q, got %s", lookup, result.ID)
		}
		if lookup != "unknown-host.example.net" && result != nil {
			t.Fatalf("expected nil for blank-equivalent lookup %q, got %s", lookup, result.ID)
		}
	}
}

func TestDeviceRepoGetBySysName_UpdateRefreshesLookupIndex(t *testing.T) {
	db := newTestDB(t)
	repo := NewDeviceRepo(db, testKeyring, nil)

	device := &domain.Device{
		ID:       uuid.New(),
		Hostname: "agg-01",
		IP:       "10.0.0.4",
		SysName:  "agg-01.old.example.net",
		Managed:  true,
		Status:   domain.DeviceStatusUp,
		Tags:     map[string]string{},
		SNMPCredentials: domain.SNMPCredentials{
			Version: domain.SNMPVersionV2c,
			V2c:     &domain.SNMPv2cCredentials{Community: "public"},
		},
	}
	if err := repo.Create(device); err != nil {
		t.Fatalf("Create device failed: %v", err)
	}

	device.SysName = "agg-02.new.example.net."
	if err := repo.Update(device); err != nil {
		t.Fatalf("Update device failed: %v", err)
	}

	oldLookup, err := repo.GetBySysName("agg-01.old.example.net")
	if err != nil {
		t.Fatalf("GetBySysName(old) failed: %v", err)
	}
	if oldLookup != nil {
		t.Fatalf("expected old lookup to be empty, got %s", oldLookup.ID)
	}

	newLookup, err := repo.GetBySysName("AGG-02.NEW.EXAMPLE.NET")
	if err != nil {
		t.Fatalf("GetBySysName(new) failed: %v", err)
	}
	if newLookup == nil {
		t.Fatal("expected updated device to be found by new lookup")
	}
	if newLookup.ID != device.ID {
		t.Fatalf("expected device %s, got %s", device.ID, newLookup.ID)
	}
}

// intPtr is a local helper to create a *int from a literal int value.
func intPtr(i int) *int { return &i }

// ---------------------------------------------------------------------------
// TestDeviceRepo_PollClassRoundTrip (Phase 39 Plan 03)
// ---------------------------------------------------------------------------
// Verifies that PollClass=PollClassCore round-trips through Create → GetByID.
func TestDeviceRepo_PollClassRoundTrip(t *testing.T) {
	db := newTestDB(t)
	repo := NewDeviceRepo(db, testKeyring, nil)

	device := &domain.Device{
		ID:        uuid.New(),
		Hostname:  "core-router-01",
		IP:        "10.1.0.1",
		PollClass: domain.PollClassCore,
		Status:    domain.DeviceStatusUnknown,
		Tags:      map[string]string{},
		SNMPCredentials: domain.SNMPCredentials{
			Version: domain.SNMPVersionV2c,
			V2c:     &domain.SNMPv2cCredentials{Community: "public"},
		},
	}

	if err := repo.Create(device); err != nil {
		t.Fatalf("Create failed: %v", err)
	}

	got, err := repo.GetByID(device.ID)
	if err != nil {
		t.Fatalf("GetByID failed: %v", err)
	}

	if got.PollClass != domain.PollClassCore {
		t.Errorf("PollClass: got %q, want %q", got.PollClass, domain.PollClassCore)
	}
	if got.PollIntervalOverride != nil {
		t.Errorf("PollIntervalOverride: got %v, want nil", got.PollIntervalOverride)
	}
}

// ---------------------------------------------------------------------------
// TestDeviceRepo_PollIntervalOverrideRoundTrip (Phase 39 Plan 03)
// ---------------------------------------------------------------------------
// Verifies that a non-nil PollIntervalOverride persists and can be cleared.
func TestDeviceRepo_PollIntervalOverrideRoundTrip(t *testing.T) {
	db := newTestDB(t)
	repo := NewDeviceRepo(db, testKeyring, nil)

	device := &domain.Device{
		ID:                   uuid.New(),
		Hostname:             "standard-ap-01",
		IP:                   "10.1.0.2",
		PollClass:            domain.PollClassStandard,
		PollIntervalOverride: intPtr(15),
		Status:               domain.DeviceStatusUnknown,
		Tags:                 map[string]string{},
		SNMPCredentials: domain.SNMPCredentials{
			Version: domain.SNMPVersionV2c,
			V2c:     &domain.SNMPv2cCredentials{Community: "public"},
		},
	}

	if err := repo.Create(device); err != nil {
		t.Fatalf("Create failed: %v", err)
	}

	got, err := repo.GetByID(device.ID)
	if err != nil {
		t.Fatalf("GetByID after Create failed: %v", err)
	}
	if got.PollIntervalOverride == nil {
		t.Fatal("PollIntervalOverride: got nil, want non-nil")
	}
	if *got.PollIntervalOverride != 15 {
		t.Errorf("PollIntervalOverride: got %d, want 15", *got.PollIntervalOverride)
	}

	// Clear the override via Update.
	got.PollIntervalOverride = nil
	if err := repo.Update(got); err != nil {
		t.Fatalf("Update failed: %v", err)
	}

	updated, err := repo.GetByID(device.ID)
	if err != nil {
		t.Fatalf("GetByID after Update failed: %v", err)
	}
	if updated.PollIntervalOverride != nil {
		t.Errorf("PollIntervalOverride after clear: got %v, want nil", updated.PollIntervalOverride)
	}
}

func TestDeviceRepo_PollingEnabledDefaultsTrueAndRoundTripsFalse(t *testing.T) {
	db := newTestDB(t)
	repo := NewDeviceRepo(db, testKeyring, nil)

	device := &domain.Device{
		ID:        uuid.New(),
		Hostname:  "polling-router",
		IP:        "10.1.0.5",
		PollClass: domain.PollClassCore,
		Status:    domain.DeviceStatusUnknown,
		Managed:   true,
		Tags:      map[string]string{},
		SNMPCredentials: domain.SNMPCredentials{
			Version: domain.SNMPVersionV2c,
			V2c:     &domain.SNMPv2cCredentials{Community: "public"},
		},
	}

	if err := repo.Create(device); err != nil {
		t.Fatalf("Create failed: %v", err)
	}

	got, err := repo.GetByID(device.ID)
	if err != nil {
		t.Fatalf("GetByID after Create failed: %v", err)
	}
	if !domain.DevicePollingEnabled(*got) {
		t.Fatalf("PollingEnabled after Create = false, want true")
	}

	disabled := false
	got.PollingEnabled = &disabled
	if err := repo.Update(got); err != nil {
		t.Fatalf("Update failed: %v", err)
	}

	updated, err := repo.GetByID(device.ID)
	if err != nil {
		t.Fatalf("GetByID after Update failed: %v", err)
	}
	if domain.DevicePollingEnabled(*updated) {
		t.Fatalf("PollingEnabled after Update = true, want false")
	}

	all, err := repo.GetAll()
	if err != nil {
		t.Fatalf("GetAll failed: %v", err)
	}
	for _, candidate := range all {
		if candidate.ID == device.ID {
			if domain.DevicePollingEnabled(candidate) {
				t.Fatalf("PollingEnabled from GetAll = true, want false")
			}
			return
		}
	}
	t.Fatalf("device %s missing from GetAll", device.ID)
}

// ---------------------------------------------------------------------------
// TestDeviceRepo_PollClassEmptyDefaultsToStandard (Phase 39 Plan 03)
// ---------------------------------------------------------------------------
// Verifies that an empty PollClass is normalized to PollClassStandard by createOnce.
func TestDeviceRepo_PollClassEmptyDefaultsToStandard(t *testing.T) {
	db := newTestDB(t)
	repo := NewDeviceRepo(db, testKeyring, nil)

	device := &domain.Device{
		ID:        uuid.New(),
		Hostname:  "virtual-node-01",
		IP:        "10.1.0.3",
		PollClass: "", // zero value — should default to PollClassStandard
		Status:    domain.DeviceStatusUnknown,
		Tags:      map[string]string{},
		SNMPCredentials: domain.SNMPCredentials{
			Version: domain.SNMPVersionV2c,
			V2c:     &domain.SNMPv2cCredentials{Community: "public"},
		},
	}

	if err := repo.Create(device); err != nil {
		t.Fatalf("Create failed: %v", err)
	}

	got, err := repo.GetByID(device.ID)
	if err != nil {
		t.Fatalf("GetByID failed: %v", err)
	}
	if got.PollClass != domain.PollClassStandard {
		t.Errorf("PollClass: got %q, want %q (empty should default to standard)", got.PollClass, domain.PollClassStandard)
	}
}

func TestDeviceRepo_NotesRoundTrip(t *testing.T) {
	db := newTestDB(t)
	repo := NewDeviceRepo(db, testKeyring, nil)

	notes := "Installed in rack A3"
	device := &domain.Device{
		ID:       uuid.New(),
		Hostname: "notes-router",
		IP:       "10.1.0.4",
		Notes:    &notes,
		Status:   domain.DeviceStatusUnknown,
		Tags:     map[string]string{},
		SNMPCredentials: domain.SNMPCredentials{
			Version: domain.SNMPVersionV2c,
			V2c:     &domain.SNMPv2cCredentials{Community: "public"},
		},
	}

	if err := repo.Create(device); err != nil {
		t.Fatalf("Create failed: %v", err)
	}

	got, err := repo.GetByID(device.ID)
	if err != nil {
		t.Fatalf("GetByID failed: %v", err)
	}
	if got.Notes == nil || *got.Notes != notes {
		t.Fatalf("Notes after Create: got %#v, want %q", got.Notes, notes)
	}

	got.Notes = nil
	if err := repo.Update(got); err != nil {
		t.Fatalf("Update failed: %v", err)
	}

	updated, err := repo.GetByID(device.ID)
	if err != nil {
		t.Fatalf("GetByID after Update failed: %v", err)
	}
	if updated.Notes != nil {
		t.Fatalf("Notes after clear: got %#v, want nil", updated.Notes)
	}
}

type addressExpectation struct {
	address   string
	label     string
	role      domain.DeviceAddressRole
	isPrimary bool
	priority  int
}

func assertDeviceAddresses(t *testing.T, got []domain.DeviceAddress, want []addressExpectation) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("addresses len = %d, want %d: %#v", len(got), len(want), got)
	}
	for i := range want {
		if got[i].Address != want[i].address {
			t.Fatalf("address[%d].Address = %q, want %q", i, got[i].Address, want[i].address)
		}
		if got[i].Label != want[i].label {
			t.Fatalf("address[%d].Label = %q, want %q", i, got[i].Label, want[i].label)
		}
		if got[i].Role != want[i].role {
			t.Fatalf("address[%d].Role = %q, want %q", i, got[i].Role, want[i].role)
		}
		if got[i].IsPrimary != want[i].isPrimary {
			t.Fatalf("address[%d].IsPrimary = %v, want %v", i, got[i].IsPrimary, want[i].isPrimary)
		}
		if got[i].Priority != want[i].priority {
			t.Fatalf("address[%d].Priority = %d, want %d", i, got[i].Priority, want[i].priority)
		}
		if got[i].ID == uuid.Nil {
			t.Fatalf("address[%d].ID is nil", i)
		}
		if got[i].DeviceID == uuid.Nil {
			t.Fatalf("address[%d].DeviceID is nil", i)
		}
	}
}

func assertDeviceFromListHasAddress(t *testing.T, devices []domain.Device, deviceID uuid.UUID, address string) {
	t.Helper()
	for _, device := range devices {
		if device.ID != deviceID {
			continue
		}
		for _, candidate := range device.Addresses {
			if candidate.Address == address {
				return
			}
		}
		t.Fatalf("device %s addresses = %#v, want address %q", deviceID, device.Addresses, address)
	}
	t.Fatalf("device %s not found in list %#v", deviceID, devices)
}

func isDeviceIPInvariantError(err error) bool {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code == "23505" || pgErr.Code == "23P01"
	}
	message := strings.ToLower(err.Error())
	return strings.Contains(message, "idx_devices_ip") ||
		strings.Contains(message, "devices_ip_physical_virtual_excl") ||
		strings.Contains(message, "duplicate key") ||
		strings.Contains(message, "exclusion constraint")
}

// --- In-memory database/sql/driver stub for query/arg/scan alignment tests ---

type recordedSQLCall struct {
	query string
	args  []driver.Value
}

type stubSQLRowsData struct {
	columns []string
	values  [][]driver.Value
}

type stubSQLHandler struct {
	calls []recordedSQLCall
	query func(query string, args []driver.Value) (stubSQLRowsData, error)
	exec  func(query string, args []driver.Value) (int64, error)
}

func newStubSQLDB(t *testing.T, handler *stubSQLHandler) *sql.DB {
	t.Helper()
	db := sql.OpenDB(&stubSQLConnector{handler: handler})
	t.Cleanup(func() { _ = db.Close() })
	return db
}

type stubSQLConnector struct {
	handler *stubSQLHandler
}

func (c *stubSQLConnector) Connect(context.Context) (driver.Conn, error) {
	return &stubSQLConn{handler: c.handler}, nil
}

func (c *stubSQLConnector) Driver() driver.Driver { return stubSQLDriver{} }

type stubSQLDriver struct{}

func (stubSQLDriver) Open(string) (driver.Conn, error) {
	return nil, errors.New("stubSQLDriver requires OpenDB")
}

type stubSQLConn struct {
	handler *stubSQLHandler
}

func (c *stubSQLConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("Prepare not implemented in stub")
}
func (c *stubSQLConn) Close() error              { return nil }
func (c *stubSQLConn) Begin() (driver.Tx, error) { return stubSQLTx{}, nil }
func (c *stubSQLConn) BeginTx(context.Context, driver.TxOptions) (driver.Tx, error) {
	return stubSQLTx{}, nil
}

func (c *stubSQLConn) ExecContext(_ context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	vals := namedValuesToValues(args)
	c.handler.calls = append(c.handler.calls, recordedSQLCall{query: query, args: vals})
	if c.handler.exec != nil {
		n, err := c.handler.exec(query, vals)
		if err != nil {
			return nil, err
		}
		return stubSQLResult(n), nil
	}
	return stubSQLResult(1), nil
}

func (c *stubSQLConn) QueryContext(_ context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	vals := namedValuesToValues(args)
	c.handler.calls = append(c.handler.calls, recordedSQLCall{query: query, args: vals})
	if c.handler.query != nil {
		data, err := c.handler.query(query, vals)
		if err != nil {
			return nil, err
		}
		return &stubSQLRows{columns: data.columns, values: data.values}, nil
	}
	return &stubSQLRows{}, nil
}

type stubSQLTx struct{}

func (stubSQLTx) Commit() error   { return nil }
func (stubSQLTx) Rollback() error { return nil }

type stubSQLResult int64

func (r stubSQLResult) LastInsertId() (int64, error) { return 0, nil }
func (r stubSQLResult) RowsAffected() (int64, error) { return int64(r), nil }

type stubSQLRows struct {
	columns []string
	values  [][]driver.Value
	idx     int
}

func (r *stubSQLRows) Columns() []string { return r.columns }
func (r *stubSQLRows) Close() error      { return nil }
func (r *stubSQLRows) Next(dest []driver.Value) error {
	if r.idx >= len(r.values) {
		return io.EOF
	}
	row := r.values[r.idx]
	r.idx++
	if len(dest) != len(row) {
		return errors.New("stub column/dest count mismatch")
	}
	copy(dest, row)
	return nil
}

func namedValuesToValues(args []driver.NamedValue) []driver.Value {
	vals := make([]driver.Value, len(args))
	for i, arg := range args {
		vals[i] = arg.Value
	}
	return vals
}

var pgPlaceholderRe = regexp.MustCompile(`\$(\d+)`)

func countMaxPlaceholder(query string) int {
	maxIdx := 0
	for _, match := range pgPlaceholderRe.FindAllStringSubmatch(query, -1) {
		var idx int
		for _, ch := range match[1] {
			idx = idx*10 + int(ch-'0')
		}
		if idx > maxIdx {
			maxIdx = idx
		}
	}
	return maxIdx
}

func findRecordedCall(calls []recordedSQLCall, substr string) (recordedSQLCall, bool) {
	for _, call := range calls {
		if strings.Contains(call.query, substr) {
			return call, true
		}
	}
	return recordedSQLCall{}, false
}

func boolPtr(v bool) *bool { return &v }

func stubDeviceRow(id uuid.UUID, dynamicEnabled any, regex string, maxSeries int64) []driver.Value {
	now := time.Now().UTC()
	return []driver.Value{
		id.String(), "edge-01", "10.0.0.10", `{}`, "router", "up",
		"edge-01", "RouterOS", ".1.3.6.1.4.1.14988.1", "CCR2004", "7.15",
		"mikrotik", int64(1), `{}`, now, now,
		"snmp", "", "",
		"standard", nil, int64(1), nil,
		"", "inherit", "idle", nil, "",
		dynamicEnabled, regex, maxSeries,
	}
}

func stubDeviceTopologyRow(id uuid.UUID, dynamicEnabled any, regex string, maxSeries int64) []driver.Value {
	now := time.Now().UTC()
	return []driver.Value{
		id.String(), "edge-01", "10.0.0.10", "router", "up",
		"edge-01", "RouterOS", ".1.3.6.1.4.1.14988.1", "CCR2004", "7.15",
		"mikrotik", int64(1), `{}`, now, now,
		"snmp", "", "",
		"standard", nil, int64(1), nil,
		"inherit", "idle", nil, "",
		dynamicEnabled, regex, maxSeries,
	}
}

func stubInterfaceRow(deviceID uuid.UUID, ifIndex, ifType int64) []driver.Value {
	now := time.Now().UTC()
	return []driver.Value{
		uuid.New().String(), deviceID.String(), ifIndex, "ether1", "uplink", ifType,
		int64(1000000000), "up", "up", now, now,
	}
}

var stubDeviceColumns = []string{
	"id", "hostname", "ip", "snmp_credentials_json", "device_type", "status",
	"sys_name", "sys_descr", "sys_object_id", "hardware_model", "os_version",
	"vendor", "managed", "tags_json", "created_at", "updated_at",
	"metrics_source", "prometheus_label_name", "prometheus_label_value",
	"poll_class", "poll_interval_override", "polling_enabled", "notes",
	"probe_ports", "topology_discovery_mode", "topology_bootstrap_state", "last_topology_discovery_at", "last_topology_discovery_result",
	"dynamic_interfaces_enabled", "dynamic_interface_regex", "max_interface_series",
}

var stubDeviceTopologyColumns = []string{
	"id", "hostname", "ip", "device_type", "status",
	"sys_name", "sys_descr", "sys_object_id", "hardware_model", "os_version",
	"vendor", "managed", "tags_json", "created_at", "updated_at",
	"metrics_source", "prometheus_label_name", "prometheus_label_value",
	"poll_class", "poll_interval_override", "polling_enabled", "notes",
	"topology_discovery_mode", "topology_bootstrap_state", "last_topology_discovery_at", "last_topology_discovery_result",
	"dynamic_interfaces_enabled", "dynamic_interface_regex", "max_interface_series",
}

var stubInterfaceColumns = []string{
	"id", "device_id", "if_index", "if_name", "if_descr", "if_type",
	"speed", "admin_status", "oper_status", "created_at", "updated_at",
}

func TestMigration000030MonitoringSNMPCollection(t *testing.T) {
	if got := SupportedSchemaVersion(); got < 30 {
		t.Fatalf("SupportedSchemaVersion() = %d, want >= 30", got)
	}

	upBytes, err := migrationsFS.ReadFile("migrations/000030_monitoring_snmp_collection.up.sql")
	if err != nil {
		t.Fatalf("read 000030 up migration: %v", err)
	}
	upSQL := string(upBytes)
	for _, want := range []string{
		"ALTER TABLE interfaces ADD COLUMN IF NOT EXISTS if_type INTEGER NOT NULL DEFAULT 0;",
		"ALTER TABLE devices ADD COLUMN IF NOT EXISTS dynamic_interfaces_enabled BOOLEAN;",
		"ALTER TABLE devices ADD COLUMN IF NOT EXISTS dynamic_interface_regex TEXT NOT NULL DEFAULT '';",
		"ALTER TABLE devices ADD COLUMN IF NOT EXISTS max_interface_series INTEGER NOT NULL DEFAULT 0;",
		"ALTER TABLE snmp_profiles ADD COLUMN IF NOT EXISTS dynamic_interfaces_enabled BOOLEAN NOT NULL DEFAULT FALSE;",
		"ALTER TABLE snmp_profiles ADD COLUMN IF NOT EXISTS dynamic_interface_regex TEXT NOT NULL DEFAULT '';",
		"ALTER TABLE snmp_profiles ADD COLUMN IF NOT EXISTS max_interface_series INTEGER NOT NULL DEFAULT 0;",
	} {
		if !strings.Contains(upSQL, want) {
			t.Fatalf("000030 up migration missing %q", want)
		}
	}
	if strings.Contains(upSQL, "devices ADD COLUMN IF NOT EXISTS dynamic_interfaces_enabled BOOLEAN NOT NULL") {
		t.Fatal("devices.dynamic_interfaces_enabled must remain nullable to represent inherit")
	}

	downBytes, err := migrationsFS.ReadFile("migrations/000030_monitoring_snmp_collection.down.sql")
	if err != nil {
		t.Fatalf("read 000030 down migration: %v", err)
	}
	downSQL := string(downBytes)
	for _, want := range []string{
		"ALTER TABLE snmp_profiles DROP COLUMN IF EXISTS max_interface_series;",
		"ALTER TABLE snmp_profiles DROP COLUMN IF EXISTS dynamic_interface_regex;",
		"ALTER TABLE snmp_profiles DROP COLUMN IF EXISTS dynamic_interfaces_enabled;",
		"ALTER TABLE devices DROP COLUMN IF EXISTS max_interface_series;",
		"ALTER TABLE devices DROP COLUMN IF EXISTS dynamic_interface_regex;",
		"ALTER TABLE devices DROP COLUMN IF EXISTS dynamic_interfaces_enabled;",
		"ALTER TABLE interfaces DROP COLUMN IF EXISTS if_type;",
	} {
		if !strings.Contains(downSQL, want) {
			t.Fatalf("000030 down migration missing %q", want)
		}
	}

	// Verify RequireCurrentSchema matches the current schema version and rejects stale or dirty states.
	currentVersion := int64(SupportedSchemaVersion())
	for _, tc := range []struct {
		name    string
		version int64
		dirty   bool
		wantErr bool
	}{
		{name: "current version clean", version: currentVersion, dirty: false, wantErr: false},
		{name: "stale version", version: currentVersion - 1, dirty: false, wantErr: true},
		{name: "current version dirty", version: currentVersion, dirty: true, wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := newStubSQLDB(t, &stubSQLHandler{
				query: func(query string, _ []driver.Value) (stubSQLRowsData, error) {
					return stubSQLRowsData{
						columns: []string{"version", "dirty"},
						values:  [][]driver.Value{{tc.version, tc.dirty}},
					}, nil
				},
			})
			err := RequireCurrentSchema(context.Background(), db)
			if (err != nil) != tc.wantErr {
				t.Fatalf("RequireCurrentSchema() error = %v, wantErr=%v", err, tc.wantErr)
			}
		})
	}
}

func TestDeviceRepoQueryAndScanAlignment_DynamicPolicyAndIfType(t *testing.T) {
	deviceID := uuid.New()
	handler := &stubSQLHandler{
		query: func(query string, _ []driver.Value) (stubSQLRowsData, error) {
			switch {
			case strings.Contains(query, "FROM device_addresses"):
				return stubSQLRowsData{columns: []string{"address", "id"}}, nil
			case strings.Contains(query, "FROM interfaces"):
				return stubSQLRowsData{
					columns: stubInterfaceColumns,
					values:  [][]driver.Value{stubInterfaceRow(deviceID, 1, 6)},
				}, nil
			case strings.Contains(query, "FROM device_areas"):
				return stubSQLRowsData{columns: []string{"device_id", "area_id"}}, nil
			case strings.Contains(query, "FROM devices") && !strings.Contains(query, "snmp_credentials_json"):
				return stubSQLRowsData{
					columns: stubDeviceTopologyColumns,
					values:  [][]driver.Value{stubDeviceTopologyRow(deviceID, nil, "^tun-.*", 64)},
				}, nil
			case strings.Contains(query, "FROM devices"):
				return stubSQLRowsData{
					columns: stubDeviceColumns,
					values:  [][]driver.Value{stubDeviceRow(deviceID, true, "^pppoe-.*", 512)},
				}, nil
			default:
				return stubSQLRowsData{}, nil
			}
		},
	}
	repo := NewDeviceRepo(newStubSQLDB(t, handler), testKeyring, nil)

	device := &domain.Device{
		ID:                       deviceID,
		Hostname:                 "edge-01",
		IP:                       "10.0.0.10",
		Tags:                     map[string]string{},
		DynamicInterfacesEnabled: boolPtr(true),
		DynamicInterfaceRegex:    "^pppoe-.*",
		MaxInterfaceSeries:       512,
		Interfaces:               []domain.Interface{{IfIndex: 1, IfName: "ether1", IfType: 6}},
	}
	if err := repo.Create(device); err != nil {
		t.Fatalf("Create: %v", err)
	}
	insertDev, ok := findRecordedCall(handler.calls, "INSERT INTO devices")
	if !ok {
		t.Fatal("missing INSERT INTO devices call")
	}
	if got := countMaxPlaceholder(insertDev.query); got != len(insertDev.args) {
		t.Fatalf("INSERT INTO devices placeholders = %d, args = %d", got, len(insertDev.args))
	}
	for _, col := range []string{"dynamic_interfaces_enabled", "dynamic_interface_regex", "max_interface_series"} {
		if !strings.Contains(insertDev.query, col) {
			t.Fatalf("INSERT INTO devices missing %s: %s", col, insertDev.query)
		}
	}
	if n := len(insertDev.args); insertDev.args[n-3] != true || insertDev.args[n-2] != "^pppoe-.*" || insertDev.args[n-1] != int64(512) {
		t.Fatalf("INSERT INTO devices trailing policy args = %#v", insertDev.args[n-3:])
	}

	insertIface, ok := findRecordedCall(handler.calls, "INSERT INTO interfaces")
	if !ok {
		t.Fatal("missing INSERT INTO interfaces call")
	}
	if got := countMaxPlaceholder(insertIface.query); got != len(insertIface.args) {
		t.Fatalf("INSERT INTO interfaces placeholders = %d, args = %d", got, len(insertIface.args))
	}
	if !strings.Contains(insertIface.query, "if_type") || insertIface.args[5] != int64(6) {
		t.Fatalf("INSERT INTO interfaces missing if_type arg: query=%s args=%#v", insertIface.query, insertIface.args)
	}

	handler.calls = nil
	device.DynamicInterfacesEnabled = nil
	device.DynamicInterfaceRegex = ""
	device.MaxInterfaceSeries = 0
	if err := repo.Update(device); err != nil {
		t.Fatalf("Update: %v", err)
	}
	updateDev, ok := findRecordedCall(handler.calls, "UPDATE devices SET")
	if !ok {
		t.Fatal("missing UPDATE devices call")
	}
	if got := countMaxPlaceholder(updateDev.query); got != len(updateDev.args) {
		t.Fatalf("UPDATE devices placeholders = %d, args = %d", got, len(updateDev.args))
	}
	if n := len(updateDev.args); updateDev.args[n-4] != nil || updateDev.args[n-3] != "" || updateDev.args[n-2] != int64(0) {
		t.Fatalf("UPDATE devices trailing policy args = %#v, want [nil \"\" 0]", updateDev.args[n-4:n-1])
	}
	updateIface, ok := findRecordedCall(handler.calls, "INSERT INTO interfaces")
	if !ok || !strings.Contains(updateIface.query, "if_type") || countMaxPlaceholder(updateIface.query) != len(updateIface.args) {
		t.Fatalf("replaceInterfacesTx INSERT INTO interfaces misaligned: %+v", updateIface)
	}

	// Verify every SELECT path scans all new columns cleanly.
	assertLoaded := func(label string, d *domain.Device, wantEnabled *bool, wantRegex string, wantMax int) {
		t.Helper()
		if (d.DynamicInterfacesEnabled == nil) != (wantEnabled == nil) ||
			(wantEnabled != nil && *d.DynamicInterfacesEnabled != *wantEnabled) ||
			d.DynamicInterfaceRegex != wantRegex ||
			d.MaxInterfaceSeries != wantMax {
			t.Fatalf("%s policy mismatch: enabled=%v regex=%q max=%d", label, d.DynamicInterfacesEnabled, d.DynamicInterfaceRegex, d.MaxInterfaceSeries)
		}
		if len(d.Interfaces) != 1 || d.Interfaces[0].IfType != 6 {
			t.Fatalf("%s interfaces if_type mismatch: %+v", label, d.Interfaces)
		}
	}

	got, err := repo.GetByID(deviceID)
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}
	assertLoaded("GetByID", got, boolPtr(true), "^pppoe-.*", 512)

	got, err = repo.GetByIP("10.0.0.10")
	if err != nil || got == nil {
		t.Fatalf("GetByIP: %v %v", got, err)
	}
	assertLoaded("GetByIP", got, boolPtr(true), "^pppoe-.*", 512)

	got, err = repo.GetBySysName("edge-01")
	if err != nil || got == nil {
		t.Fatalf("GetBySysName: %v %v", got, err)
	}
	assertLoaded("GetBySysName", got, boolPtr(true), "^pppoe-.*", 512)

	for name, fetch := range map[string]func() ([]domain.Device, error){
		"GetAll":     repo.GetAll,
		"GetOrphans": repo.GetOrphans,
		"GetByIDs":   func() ([]domain.Device, error) { return repo.GetByIDs([]uuid.UUID{deviceID}) },
	} {
		list, err := fetch()
		if err != nil || len(list) != 1 {
			t.Fatalf("%s: len=%d err=%v", name, len(list), err)
		}
		assertLoaded(name, &list[0], boolPtr(true), "^pppoe-.*", 512)
	}

	topo, err := repo.GetByIDsForTopology([]uuid.UUID{deviceID})
	if err != nil || len(topo) != 1 {
		t.Fatalf("GetByIDsForTopology: len=%d err=%v", len(topo), err)
	}
	assertLoaded("GetByIDsForTopology", &topo[0], nil, "^tun-.*", 64)
}

func TestDeviceRepo_DynamicInterfacePolicyAndIfTypeRoundTrip(t *testing.T) {
	db := newTestDB(t)
	repo := NewDeviceRepo(db, testKeyring, nil)

	device := &domain.Device{
		ID:                       uuid.New(),
		Hostname:                 "policy-router",
		IP:                       "10.1.0.9",
		Status:                   domain.DeviceStatusUnknown,
		Tags:                     map[string]string{},
		DynamicInterfacesEnabled: boolPtr(true),
		DynamicInterfaceRegex:    "^pppoe-.*",
		MaxInterfaceSeries:       320,
		Interfaces:               []domain.Interface{{IfIndex: 2, IfName: "ether2", IfType: 6}},
	}
	if err := repo.Create(device); err != nil {
		t.Fatalf("Create: %v", err)
	}
	got, err := repo.GetByID(device.ID)
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}
	if got.DynamicInterfacesEnabled == nil || !*got.DynamicInterfacesEnabled || got.DynamicInterfaceRegex != "^pppoe-.*" || got.MaxInterfaceSeries != 320 {
		t.Fatalf("policy mismatch after create: %+v", got)
	}
	if len(got.Interfaces) != 1 || got.Interfaces[0].IfType != 6 {
		t.Fatalf("if_type mismatch after create: %+v", got.Interfaces)
	}

	got.DynamicInterfacesEnabled = nil
	got.DynamicInterfaceRegex = ""
	got.MaxInterfaceSeries = 0
	if err := repo.Update(got); err != nil {
		t.Fatalf("Update: %v", err)
	}
	cleared, err := repo.GetByID(device.ID)
	if err != nil {
		t.Fatalf("GetByID after clear: %v", err)
	}
	if cleared.DynamicInterfacesEnabled != nil || cleared.DynamicInterfaceRegex != "" || cleared.MaxInterfaceSeries != 0 {
		t.Fatalf("policy mismatch after clear: %+v", cleared)
	}
}
