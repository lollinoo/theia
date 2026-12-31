package postgres

// This file exercises snmp profile repo behavior so refactors preserve the documented contract.

import (
	"database/sql/driver"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/lollinoo/theia/internal/domain"
)

func TestSNMPProfileRepoEncryptionRoundTrip(t *testing.T) {
	db := setupTestDB(t)
	repo := NewSNMPProfileRepo(db, testKeyring)

	profile := &domain.SNMPProfile{
		Name:        "test-profile-v3",
		Description: "Test SNMP v3 profile",
		Credentials: domain.SNMPCredentials{
			Version: domain.SNMPVersionV3,
			V3: &domain.SNMPv3Credentials{
				Username:      "admin",
				AuthProtocol:  "SHA",
				AuthPassword:  "profile-auth-secret",
				PrivProtocol:  "AES",
				PrivPassword:  "profile-priv-secret",
				SecurityLevel: "authPriv",
			},
		},
	}

	if err := repo.Create(profile); err != nil {
		t.Fatalf("Create: %v", err)
	}

	// Read back via repo (should decrypt transparently)
	got, err := repo.GetByID(profile.ID)
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}

	if got.Credentials.V3 == nil {
		t.Fatal("Expected V3 credentials to be non-nil")
	}
	if got.Credentials.V3.AuthPassword != "profile-auth-secret" {
		t.Errorf("AuthPassword = %q, want %q", got.Credentials.V3.AuthPassword, "profile-auth-secret")
	}
	if got.Credentials.V3.PrivPassword != "profile-priv-secret" {
		t.Errorf("PrivPassword = %q, want %q", got.Credentials.V3.PrivPassword, "profile-priv-secret")
	}
	// Non-sensitive fields should be unchanged
	if got.Credentials.V3.Username != "admin" {
		t.Errorf("Username = %q, want %q", got.Credentials.V3.Username, "admin")
	}

	// Verify raw DB value does NOT contain plaintext
	var rawJSON string
	err = db.QueryRow("SELECT credentials_json FROM snmp_profiles WHERE id = $1", profile.ID.String()).Scan(&rawJSON)
	if err != nil {
		t.Fatalf("querying raw JSON: %v", err)
	}
	if strings.Contains(rawJSON, "profile-auth-secret") {
		t.Error("Raw DB JSON contains plaintext 'profile-auth-secret' -- encryption failed")
	}
	if strings.Contains(rawJSON, "profile-priv-secret") {
		t.Error("Raw DB JSON contains plaintext 'profile-priv-secret' -- encryption failed")
	}
}

func TestSNMPProfileRepoV2cEncryptionRoundTrip(t *testing.T) {
	db := setupTestDB(t)
	repo := NewSNMPProfileRepo(db, testKeyring)

	profile := &domain.SNMPProfile{
		Name:        "test-profile-v2c",
		Description: "Test SNMP v2c profile",
		Credentials: domain.SNMPCredentials{
			Version: domain.SNMPVersionV2c,
			V2c:     &domain.SNMPv2cCredentials{Community: "profile-community"},
		},
	}

	if err := repo.Create(profile); err != nil {
		t.Fatalf("Create: %v", err)
	}

	got, err := repo.GetByID(profile.ID)
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}

	if got.Credentials.V2c == nil {
		t.Fatal("Expected V2c credentials to be non-nil")
	}
	if got.Credentials.V2c.Community != "profile-community" {
		t.Errorf("Community = %q, want %q", got.Credentials.V2c.Community, "profile-community")
	}

	// Verify raw DB value does NOT contain plaintext
	var rawJSON string
	err = db.QueryRow("SELECT credentials_json FROM snmp_profiles WHERE id = $1", profile.ID.String()).Scan(&rawJSON)
	if err != nil {
		t.Fatalf("querying raw JSON: %v", err)
	}
	if strings.Contains(rawJSON, "profile-community") {
		t.Error("Raw DB JSON contains plaintext 'profile-community' -- encryption failed")
	}
}

func TestSNMPProfileRepoGetAll(t *testing.T) {
	db := setupTestDB(t)
	repo := NewSNMPProfileRepo(db, testKeyring)

	// Create two profiles
	for _, name := range []string{"profile-A", "profile-B"} {
		p := &domain.SNMPProfile{
			Name:        name,
			Description: "Test",
			Credentials: domain.SNMPCredentials{
				Version: domain.SNMPVersionV2c,
				V2c:     &domain.SNMPv2cCredentials{Community: name + "-secret"},
			},
		}
		if err := repo.Create(p); err != nil {
			t.Fatalf("Create %s: %v", name, err)
		}
	}

	profiles, err := repo.GetAll()
	if err != nil {
		t.Fatalf("GetAll: %v", err)
	}
	if len(profiles) != 2 {
		t.Fatalf("GetAll returned %d profiles, want 2", len(profiles))
	}

	// Verify decrypted values (profiles sorted by name ASC)
	for _, p := range profiles {
		expected := p.Name + "-secret"
		if p.Credentials.V2c == nil || p.Credentials.V2c.Community != expected {
			t.Errorf("Profile %s: Community = %q, want %q",
				p.Name,
				p.Credentials.V2c.Community,
				expected)
		}
	}
}

func TestSNMPProfileRepoQueryAndScanAlignment_DynamicPolicy(t *testing.T) {
	profileID := uuid.New()
	now := time.Now().UTC()
	profileCols := []string{
		"id", "name", "description", "credentials_json",
		"dynamic_interfaces_enabled", "dynamic_interface_regex", "max_interface_series",
		"created_at", "updated_at",
	}
	handler := &stubSQLHandler{
		query: func(query string, _ []driver.Value) (stubSQLRowsData, error) {
			if strings.Contains(query, "FROM snmp_profiles") {
				return stubSQLRowsData{
					columns: profileCols,
					values: [][]driver.Value{{
						profileID.String(), "edge-v2c", "desc", `{"version":"2c","v2c":{"community":""}}`,
						true, "^pptp-.*", int64(250), now, now,
					}},
				}, nil
			}
			return stubSQLRowsData{}, nil
		},
	}
	repo := NewSNMPProfileRepo(newStubSQLDB(t, handler), testKeyring)

	p := &domain.SNMPProfile{
		ID:                       profileID,
		Name:                     "edge-v2c",
		Description:              "desc",
		Credentials:              domain.SNMPCredentials{Version: domain.SNMPVersionV2c, V2c: &domain.SNMPv2cCredentials{}},
		DynamicInterfacesEnabled: true,
		DynamicInterfaceRegex:    "^pptp-.*",
		MaxInterfaceSeries:       250,
	}
	if err := repo.Create(p); err != nil {
		t.Fatalf("Create: %v", err)
	}
	ins, ok := findRecordedCall(handler.calls, "INSERT INTO snmp_profiles")
	if !ok {
		t.Fatal("missing INSERT INTO snmp_profiles")
	}
	if got := countMaxPlaceholder(ins.query); got != len(ins.args) {
		t.Fatalf("INSERT placeholders = %d, args = %d", got, len(ins.args))
	}
	for _, col := range []string{"dynamic_interfaces_enabled", "dynamic_interface_regex", "max_interface_series"} {
		if !strings.Contains(ins.query, col) {
			t.Fatalf("INSERT missing %s: %s", col, ins.query)
		}
	}
	if ins.args[4] != true || ins.args[5] != "^pptp-.*" || ins.args[6] != int64(250) {
		t.Fatalf("INSERT policy args = %#v", ins.args[4:7])
	}

	got, err := repo.GetByID(profileID)
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}
	if !got.DynamicInterfacesEnabled || got.DynamicInterfaceRegex != "^pptp-.*" || got.MaxInterfaceSeries != 250 {
		t.Fatalf("GetByID policy mismatch: %+v", got)
	}

	all, err := repo.GetAll()
	if err != nil || len(all) != 1 {
		t.Fatalf("GetAll: len=%d err=%v", len(all), err)
	}
	if !all[0].DynamicInterfacesEnabled || all[0].DynamicInterfaceRegex != "^pptp-.*" || all[0].MaxInterfaceSeries != 250 {
		t.Fatalf("GetAll policy mismatch: %+v", all[0])
	}

	handler.calls = nil
	p.DynamicInterfacesEnabled = false
	p.DynamicInterfaceRegex = ""
	p.MaxInterfaceSeries = 0
	if err := repo.Update(p); err != nil {
		t.Fatalf("Update: %v", err)
	}
	upd, ok := findRecordedCall(handler.calls, "UPDATE snmp_profiles SET")
	if !ok {
		t.Fatal("missing UPDATE snmp_profiles")
	}
	if got := countMaxPlaceholder(upd.query); got != len(upd.args) {
		t.Fatalf("UPDATE placeholders = %d, args = %d", got, len(upd.args))
	}
	if upd.args[3] != false || upd.args[4] != "" || upd.args[5] != int64(0) {
		t.Fatalf("UPDATE policy args = %#v", upd.args[3:6])
	}
}

func TestSNMPProfileRepo_DynamicInterfacePolicyRoundTrip(t *testing.T) {
	db := setupTestDB(t)
	repo := NewSNMPProfileRepo(db, testKeyring)

	p := &domain.SNMPProfile{
		Name:                     "policy-profile",
		Description:              "roundtrip",
		Credentials:              domain.SNMPCredentials{Version: domain.SNMPVersionV2c, V2c: &domain.SNMPv2cCredentials{Community: "secret"}},
		DynamicInterfacesEnabled: true,
		DynamicInterfaceRegex:    "^l2tp-.*",
		MaxInterfaceSeries:       180,
	}
	if err := repo.Create(p); err != nil {
		t.Fatalf("Create: %v", err)
	}
	got, err := repo.GetByID(p.ID)
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}
	if !got.DynamicInterfacesEnabled || got.DynamicInterfaceRegex != "^l2tp-.*" || got.MaxInterfaceSeries != 180 {
		t.Fatalf("policy after create = %+v", got)
	}

	got.DynamicInterfacesEnabled = false
	got.DynamicInterfaceRegex = ""
	got.MaxInterfaceSeries = 0
	if err := repo.Update(got); err != nil {
		t.Fatalf("Update: %v", err)
	}
	updated, err := repo.GetByID(p.ID)
	if err != nil {
		t.Fatalf("GetByID after update: %v", err)
	}
	if updated.DynamicInterfacesEnabled || updated.DynamicInterfaceRegex != "" || updated.MaxInterfaceSeries != 0 {
		t.Fatalf("policy after update = %+v", updated)
	}
}
