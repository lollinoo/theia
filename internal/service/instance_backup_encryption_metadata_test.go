package service

// This file verifies that instance backup credential metadata collection and
// VerifyStoredCredentials include monitoring_datasources.encrypted_secret envelopes.

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"reflect"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/lollinoo/theia/internal/crypto"
)

type credMetaStubQuery struct {
	queries                           []string
	tables                            map[string][]string
	monitoringDatasourcesErr          error
	monitoringNotificationChannelsErr error
	schemaVersion                     int
	schemaVersionErr                  error
}

func newCredMetaStubDB(t *testing.T, tables map[string][]string) (*sql.DB, *credMetaStubQuery) {
	t.Helper()
	state := &credMetaStubQuery{tables: tables}
	db := sql.OpenDB(&credMetaStubConnector{state: state})
	t.Cleanup(func() { _ = db.Close() })
	return db, state
}

type credMetaStubConnector struct {
	state *credMetaStubQuery
}

func (c *credMetaStubConnector) Connect(context.Context) (driver.Conn, error) {
	return &credMetaStubConn{state: c.state}, nil
}

func (c *credMetaStubConnector) Driver() driver.Driver { return credMetaStubDriver{} }

type credMetaStubDriver struct{}

func (credMetaStubDriver) Open(string) (driver.Conn, error) {
	return nil, errors.New("credMetaStubDriver requires OpenDB")
}

type credMetaStubConn struct {
	state *credMetaStubQuery
}

func (c *credMetaStubConn) Prepare(string) (driver.Stmt, error) { return nil, driver.ErrSkip }
func (c *credMetaStubConn) Close() error                        { return nil }
func (c *credMetaStubConn) Begin() (driver.Tx, error)           { return nil, driver.ErrSkip }

func (c *credMetaStubConn) QueryContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Rows, error) {
	c.state.queries = append(c.state.queries, query)
	var rows []string
	switch {
	case strings.Contains(query, "FROM devices"):
		rows = c.state.tables["devices"]
	case strings.Contains(query, "FROM snmp_profiles"):
		rows = c.state.tables["snmp_profiles"]
	case strings.Contains(query, "FROM credential_profiles"):
		rows = c.state.tables["credential_profiles"]
	case strings.Contains(query, "FROM monitoring_datasources"):
		if c.state.monitoringDatasourcesErr != nil {
			return nil, c.state.monitoringDatasourcesErr
		}
		rows = c.state.tables["monitoring_datasources"]
	case strings.Contains(query, "FROM monitoring_notification_channels"):
		if c.state.monitoringNotificationChannelsErr != nil {
			return nil, c.state.monitoringNotificationChannelsErr
		}
		rows = c.state.tables["monitoring_notification_channels"]
	case strings.Contains(query, "FROM schema_migrations"):
		if c.state.schemaVersionErr != nil {
			return nil, c.state.schemaVersionErr
		}
		return &credMetaStubIntRows{value: c.state.schemaVersion}, nil
	default:
		return nil, errors.New("unexpected query: " + query)
	}
	return &credMetaStubRows{values: rows}, nil
}

type credMetaStubIntRows struct {
	value int
	done  bool
}

func (r *credMetaStubIntRows) Columns() []string { return []string{"version"} }
func (r *credMetaStubIntRows) Close() error      { return nil }
func (r *credMetaStubIntRows) Next(dest []driver.Value) error {
	if r.done {
		return io.EOF
	}
	dest[0] = int64(r.value)
	r.done = true
	return nil
}

type credMetaStubRows struct {
	values []string
	idx    int
}

func (r *credMetaStubRows) Columns() []string { return []string{"value"} }
func (r *credMetaStubRows) Close() error      { return nil }
func (r *credMetaStubRows) Next(dest []driver.Value) error {
	if r.idx >= len(r.values) {
		return io.EOF
	}
	dest[0] = r.values[r.idx]
	r.idx++
	return nil
}

func TestCollectSensitiveCredentialValuesAndRequiredKeyIDs_IncludesMonitoringDatasources(t *testing.T) {
	oldKeyring := mustServiceTestKeyring(t, "kid-old", map[string]string{"kid-old": "old-backup-meta-secret"})
	activeKeyring := mustServiceTestKeyring(t, "kid-active", map[string]string{
		"kid-old":    "old-backup-meta-secret",
		"kid-active": "active-backup-meta-secret",
	})

	deviceEnv, err := activeKeyring.EncryptString("device-community")
	if err != nil {
		t.Fatal(err)
	}
	dsOldEnv, err := oldKeyring.EncryptString(`{"bearer_token":"historical-ds-token"}`)
	if err != nil {
		t.Fatal(err)
	}
	dsActiveEnv, err := activeKeyring.EncryptString(`{"basic_password":"active-ds-password"}`)
	if err != nil {
		t.Fatal(err)
	}

	db, state := newCredMetaStubDB(t, map[string][]string{
		"devices":                {`{"version":"v2c","v2c":{"community":"` + deviceEnv + `"}}`},
		"snmp_profiles":          nil,
		"credential_profiles":    nil,
		"monitoring_datasources": {dsOldEnv, dsActiveEnv},
	})

	svc := &InstanceBackupService{db: db, keyring: activeKeyring}
	ctx := context.Background()

	values, err := svc.collectSensitiveCredentialValues(ctx)
	if err != nil {
		t.Fatalf("collectSensitiveCredentialValues() error = %v", err)
	}
	wantValues := []string{deviceEnv, dsOldEnv, dsActiveEnv}
	if !reflect.DeepEqual(values, wantValues) {
		t.Fatalf("values = %#v, want %#v", values, wantValues)
	}

	foundDSQuery := false
	for _, q := range state.queries {
		if strings.Contains(q, "SELECT encrypted_secret FROM monitoring_datasources WHERE encrypted_secret != ''") {
			foundDSQuery = true
			break
		}
	}
	if !foundDSQuery {
		t.Fatalf("expected monitoring_datasources encrypted_secret query, got %v", state.queries)
	}

	keyIDs, err := svc.collectRequiredCredentialKeyIDs(ctx)
	if err != nil {
		t.Fatalf("collectRequiredCredentialKeyIDs() error = %v", err)
	}
	wantKeyIDs := []string{"kid-active", "kid-old"}
	if !reflect.DeepEqual(keyIDs, wantKeyIDs) {
		t.Fatalf("required_key_ids = %v, want %v", keyIDs, wantKeyIDs)
	}
}

func TestVerifyStoredCredentials_MonitoringDatasources(t *testing.T) {
	oldKeyring := mustServiceTestKeyring(t, "kid-old", map[string]string{"kid-old": "old-verify-secret"})
	activeKeyring := mustServiceTestKeyring(t, "kid-active", map[string]string{
		"kid-old":    "old-verify-secret",
		"kid-active": "active-verify-secret",
	})
	unknownKeyring := mustServiceTestKeyring(t, "kid-unknown", map[string]string{"kid-unknown": "unknown-verify-secret"})

	activeEnv, err := activeKeyring.EncryptString(`{"bearer_token":"active"}`)
	if err != nil {
		t.Fatal(err)
	}
	oldEnv, err := oldKeyring.EncryptString(`{"bearer_token":"old"}`)
	if err != nil {
		t.Fatal(err)
	}
	unknownEnv, err := unknownKeyring.EncryptString(`{"bearer_token":"unknown"}`)
	if err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()

	t.Run("nil keyring fails", func(t *testing.T) {
		db, _ := newCredMetaStubDB(t, nil)
		if err := VerifyStoredCredentials(ctx, db, nil, false); err == nil {
			t.Fatal("VerifyStoredCredentials(nil keyring) error = nil, want error")
		}
	})

	t.Run("active key envelope passes both modes", func(t *testing.T) {
		db, _ := newCredMetaStubDB(t, map[string][]string{
			"monitoring_datasources": {activeEnv},
		})
		if err := VerifyStoredCredentials(ctx, db, activeKeyring, false); err != nil {
			t.Fatalf("requireActive=false error = %v", err)
		}
		if err := VerifyStoredCredentials(ctx, db, activeKeyring, true); err != nil {
			t.Fatalf("requireActive=true error = %v", err)
		}
	})

	t.Run("historical key passes requireActive=false and fails requireActive=true", func(t *testing.T) {
		db, _ := newCredMetaStubDB(t, map[string][]string{
			"monitoring_datasources": {oldEnv},
		})
		if err := VerifyStoredCredentials(ctx, db, activeKeyring, false); err != nil {
			t.Fatalf("requireActive=false error = %v, want nil", err)
		}
		err := VerifyStoredCredentials(ctx, db, activeKeyring, true)
		if err == nil || !strings.Contains(err.Error(), "rewrapping is incomplete") {
			t.Fatalf("requireActive=true error = %v, want rewrapping incomplete", err)
		}
	})

	t.Run("unknown key fails both modes", func(t *testing.T) {
		db, _ := newCredMetaStubDB(t, map[string][]string{
			"monitoring_datasources": {unknownEnv},
		})
		if err := VerifyStoredCredentials(ctx, db, activeKeyring, false); err == nil {
			t.Fatal("requireActive=false error = nil, want error for unknown key")
		}
		if err := VerifyStoredCredentials(ctx, db, activeKeyring, true); err == nil {
			t.Fatal("requireActive=true error = nil, want error for unknown key")
		}
	})

	t.Run("corrupt non-envelope value fails", func(t *testing.T) {
		db, _ := newCredMetaStubDB(t, map[string][]string{
			"monitoring_datasources": {"plaintext-or-corrupt"},
		})
		err := VerifyStoredCredentials(ctx, db, activeKeyring, false)
		if err == nil || !strings.Contains(err.Error(), "managed encryption envelope") {
			t.Fatalf("corrupt non-envelope error = %v, want managed encryption envelope error", err)
		}
	})

	t.Run("malformed envelope fails decryption", func(t *testing.T) {
		db, _ := newCredMetaStubDB(t, map[string][]string{
			"monitoring_datasources": {crypto.EnvelopePrefix + "not-valid-base64-or-json"},
		})
		if err := VerifyStoredCredentials(ctx, db, activeKeyring, false); err == nil {
			t.Fatal("malformed envelope error = nil, want error")
		}
	})
}

func TestCollectSensitiveCredentialValues_PreV32MissingTableHandling(t *testing.T) {
	keyring := mustServiceTestKeyring(t, "kid-active", map[string]string{
		"kid-active": "pre-v32-resume-test-secret",
	})
	deviceEnv, err := keyring.EncryptString("device-community")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	errUndefinedTable := &pgconn.PgError{Code: "42P01", Message: `relation "monitoring_datasources" does not exist`}

	t.Run("42P01 on pre-v32 database treats missing table as zero rows", func(t *testing.T) {
		db, state := newCredMetaStubDB(t, map[string][]string{
			"devices": {`{"version":"v2c","v2c":{"community":"` + deviceEnv + `"}}`},
		})
		state.monitoringDatasourcesErr = errUndefinedTable
		state.schemaVersion = 31

		svc := &InstanceBackupService{db: db, keyring: keyring}
		values, err := svc.collectSensitiveCredentialValues(ctx)
		if err != nil {
			t.Fatalf("collectSensitiveCredentialValues(v31) error = %v, want nil", err)
		}
		if !reflect.DeepEqual(values, []string{deviceEnv}) {
			t.Fatalf("values = %#v, want [%q]", values, deviceEnv)
		}
		if err := VerifyStoredCredentials(ctx, db, keyring, false); err != nil {
			t.Fatalf("VerifyStoredCredentials(v31) error = %v, want nil", err)
		}
	})

	t.Run("42P01 on v32+ database fails loudly", func(t *testing.T) {
		db, state := newCredMetaStubDB(t, map[string][]string{
			"devices": {`{"version":"v2c","v2c":{"community":"` + deviceEnv + `"}}`},
		})
		state.monitoringDatasourcesErr = errUndefinedTable
		state.schemaVersion = 32

		svc := &InstanceBackupService{db: db, keyring: keyring}
		if _, err := svc.collectSensitiveCredentialValues(ctx); err == nil {
			t.Fatal("collectSensitiveCredentialValues(v32) error = nil, want error")
		}
		if err := VerifyStoredCredentials(ctx, db, keyring, false); err == nil {
			t.Fatal("VerifyStoredCredentials(v32) error = nil, want error")
		}
	})

	t.Run("non-42P01 error fails loudly even on pre-v32 database", func(t *testing.T) {
		db, state := newCredMetaStubDB(t, nil)
		state.monitoringDatasourcesErr = &pgconn.PgError{Code: "42501", Message: "permission denied"}
		state.schemaVersion = 31

		svc := &InstanceBackupService{db: db, keyring: keyring}
		if _, err := svc.collectSensitiveCredentialValues(ctx); err == nil {
			t.Fatal("collectSensitiveCredentialValues(42501) error = nil, want error")
		}
	})

	t.Run("42P01 fails loudly if schema_migrations cannot be queried", func(t *testing.T) {
		db, state := newCredMetaStubDB(t, nil)
		state.monitoringDatasourcesErr = errUndefinedTable
		state.schemaVersionErr = errors.New("schema_migrations unavailable")

		svc := &InstanceBackupService{db: db, keyring: keyring}
		if _, err := svc.collectSensitiveCredentialValues(ctx); err == nil {
			t.Fatal("collectSensitiveCredentialValues(schema_migrations err) error = nil, want error")
		}
	})
}

func TestCollectSensitiveCredentialValuesAndVerify_MonitoringNotificationChannels(t *testing.T) {
	oldKeyring := mustServiceTestKeyring(t, "kid-old", map[string]string{"kid-old": "old-channel-secret"})
	activeKeyring := mustServiceTestKeyring(t, "kid-active", map[string]string{
		"kid-old":    "old-channel-secret",
		"kid-active": "active-channel-secret",
	})
	unknownKeyring := mustServiceTestKeyring(t, "kid-unknown", map[string]string{"kid-unknown": "unknown-channel-secret"})

	activeEnv, err := activeKeyring.EncryptString(`{"telegram_bot_token":"123456:active-token"}`)
	if err != nil {
		t.Fatal(err)
	}
	oldEnv, err := oldKeyring.EncryptString(`{"slack_webhook_url":"https://hooks.slack.com/services/T/B/OLD"}`)
	if err != nil {
		t.Fatal(err)
	}
	unknownEnv, err := unknownKeyring.EncryptString(`{"smtp_password":"unknown"}`)
	if err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()

	t.Run("collects notification channel envelopes and key IDs", func(t *testing.T) {
		db, state := newCredMetaStubDB(t, map[string][]string{
			"monitoring_notification_channels": {oldEnv, activeEnv},
		})
		svc := &InstanceBackupService{db: db, keyring: activeKeyring}

		values, err := svc.collectSensitiveCredentialValues(ctx)
		if err != nil {
			t.Fatalf("collectSensitiveCredentialValues() error = %v", err)
		}
		if want := []string{oldEnv, activeEnv}; !reflect.DeepEqual(values, want) {
			t.Fatalf("values = %#v, want %#v", values, want)
		}

		foundQuery := false
		for _, q := range state.queries {
			if strings.Contains(q, "SELECT encrypted_secret FROM monitoring_notification_channels WHERE encrypted_secret != ''") {
				foundQuery = true
				break
			}
		}
		if !foundQuery {
			t.Fatalf("expected monitoring_notification_channels query, got %v", state.queries)
		}

		keyIDs, err := svc.collectRequiredCredentialKeyIDs(ctx)
		if err != nil {
			t.Fatalf("collectRequiredCredentialKeyIDs() error = %v", err)
		}
		if want := []string{"kid-active", "kid-old"}; !reflect.DeepEqual(keyIDs, want) {
			t.Fatalf("required_key_ids = %v, want %v", keyIDs, want)
		}
	})

	t.Run("VerifyStoredCredentials validates channel envelopes", func(t *testing.T) {
		dbActive, _ := newCredMetaStubDB(t, map[string][]string{
			"monitoring_notification_channels": {activeEnv},
		})
		if err := VerifyStoredCredentials(ctx, dbActive, activeKeyring, true); err != nil {
			t.Fatalf("active envelope requireActive=true error = %v", err)
		}

		dbOld, _ := newCredMetaStubDB(t, map[string][]string{
			"monitoring_notification_channels": {oldEnv},
		})
		if err := VerifyStoredCredentials(ctx, dbOld, activeKeyring, false); err != nil {
			t.Fatalf("historical envelope requireActive=false error = %v", err)
		}
		if err := VerifyStoredCredentials(ctx, dbOld, activeKeyring, true); err == nil {
			t.Fatal("historical envelope requireActive=true error = nil, want error")
		}

		dbUnknown, _ := newCredMetaStubDB(t, map[string][]string{
			"monitoring_notification_channels": {unknownEnv},
		})
		if err := VerifyStoredCredentials(ctx, dbUnknown, activeKeyring, false); err == nil {
			t.Fatal("unknown key envelope error = nil, want error")
		}

		dbCorrupt, _ := newCredMetaStubDB(t, map[string][]string{
			"monitoring_notification_channels": {"not-an-envelope"},
		})
		if err := VerifyStoredCredentials(ctx, dbCorrupt, activeKeyring, false); err == nil {
			t.Fatal("corrupt envelope error = nil, want error")
		}
	})

	t.Run("42P01 on pre-v34 treats missing table as zero rows, v34+ fails loudly", func(t *testing.T) {
		errUndefinedTable := &pgconn.PgError{Code: "42P01", Message: `relation "monitoring_notification_channels" does not exist`}

		dbPre34, statePre34 := newCredMetaStubDB(t, map[string][]string{
			"monitoring_datasources": {activeEnv},
		})
		statePre34.monitoringNotificationChannelsErr = errUndefinedTable
		statePre34.schemaVersion = 33

		svcPre34 := &InstanceBackupService{db: dbPre34, keyring: activeKeyring}
		values, err := svcPre34.collectSensitiveCredentialValues(ctx)
		if err != nil {
			t.Fatalf("collectSensitiveCredentialValues(v33) error = %v, want nil", err)
		}
		if !reflect.DeepEqual(values, []string{activeEnv}) {
			t.Fatalf("values = %#v, want [%q]", values, activeEnv)
		}

		dbV34, stateV34 := newCredMetaStubDB(t, map[string][]string{
			"monitoring_datasources": {activeEnv},
		})
		stateV34.monitoringNotificationChannelsErr = errUndefinedTable
		stateV34.schemaVersion = 34

		svcV34 := &InstanceBackupService{db: dbV34, keyring: activeKeyring}
		if _, err := svcV34.collectSensitiveCredentialValues(ctx); err == nil {
			t.Fatal("collectSensitiveCredentialValues(v34) error = nil, want error")
		}
		if err := VerifyStoredCredentials(ctx, dbV34, activeKeyring, false); err == nil {
			t.Fatal("VerifyStoredCredentials(v34) error = nil, want error")
		}
	})
}
