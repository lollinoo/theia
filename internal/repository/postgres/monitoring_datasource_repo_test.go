package postgres

// This file tests MonitoringDatasourceRepo CRUD, zero-decrypt reads, SecretCache
// coalescing/invalidation, system datasource protection, and key-rotation migrations
// using an in-memory database/sql/driver fake matching repo SQL contracts.

import (
	"context"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	theiacrypto "github.com/lollinoo/theia/internal/crypto"
	"github.com/lollinoo/theia/internal/domain"
)

var stubMonitoringDatasourceColumns = []string{
	"id", "uid", "name", "kind", "type", "url", "is_system", "is_default",
	"auth_type", "basic_username", "custom_header_names_json", "encrypted_secret",
	"tls_skip_verify", "timeout_seconds", "extra_json",
	"created_by", "created_by_username", "created_at", "updated_at",
}

type dsMemRow struct {
	id                string
	uid               string
	name              string
	kind              string
	dsType            string
	url               string
	isSystem          bool
	isDefault         bool
	authType          string
	basicUsername     string
	headerNamesJSON   []byte
	encryptedSecret   string
	tlsSkipVerify     bool
	timeoutSeconds    int64
	extraJSON         []byte
	createdBy         any
	createdByUsername string
	createdAt         time.Time
	updatedAt         time.Time
}

func (r *dsMemRow) toValues() []driver.Value {
	return []driver.Value{
		r.id, r.uid, r.name, r.kind, r.dsType, r.url, r.isSystem, r.isDefault,
		r.authType, r.basicUsername, append([]byte(nil), r.headerNamesJSON...), r.encryptedSecret,
		r.tlsSkipVerify, r.timeoutSeconds, append([]byte(nil), r.extraJSON...),
		r.createdBy, r.createdByUsername, r.createdAt, r.updatedAt,
	}
}

type dsMemStore struct {
	mu            sync.Mutex
	rows          map[string]*dsMemRow
	queryCalls    []recordedSQLCall
	execCalls     []recordedSQLCall
	events        []string
	advisoryLocks []int64
	nextExecErr   error
	usernames     map[string]string
}

func (s *dsMemStore) resetEvents() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.events = nil
	s.advisoryLocks = nil
}

func newDSMemStore(t *testing.T, keyring *theiacrypto.Keyring) (*dsMemStore, *MonitoringDatasourceRepo, *stubSQLHandler) {
	t.Helper()
	store := &dsMemStore{
		rows:      make(map[string]*dsMemRow),
		usernames: map[string]string{"user-1": "alice"},
	}
	handler := &stubSQLHandler{
		query: store.handleQuery,
		exec:  store.handleExec,
	}
	db := newStubSQLDB(t, handler)
	return store, NewMonitoringDatasourceRepo(db, keyring), handler
}

func (s *dsMemStore) put(r dsMemRow) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := r
	if cp.headerNamesJSON == nil {
		cp.headerNamesJSON = []byte("[]")
	}
	if cp.extraJSON == nil {
		cp.extraJSON = []byte("{}")
	}
	if cp.createdAt.IsZero() {
		cp.createdAt = time.Date(2026, 12, 31, 4, 0, 0, 0, time.UTC)
	}
	if cp.updatedAt.IsZero() {
		cp.updatedAt = cp.createdAt
	}
	if id, ok := cp.createdBy.(string); ok {
		cp.createdByUsername = s.usernames[id]
	}
	s.rows[cp.id] = &cp
}

func (s *dsMemStore) get(id string) (dsMemRow, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.rows[id]
	if !ok {
		return dsMemRow{}, false
	}
	cp := *r
	cp.headerNamesJSON = append([]byte(nil), r.headerNamesJSON...)
	cp.extraJSON = append([]byte(nil), r.extraJSON...)
	return cp, true
}

func (s *dsMemStore) getByUID(uid string) (dsMemRow, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range s.rows {
		if r.uid == uid {
			cp := *r
			cp.headerNamesJSON = append([]byte(nil), r.headerNamesJSON...)
			cp.extraJSON = append([]byte(nil), r.extraJSON...)
			return cp, true
		}
	}
	return dsMemRow{}, false
}

func (s *dsMemStore) handleQuery(query string, args []driver.Value) (stubSQLRowsData, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.queryCalls = append(s.queryCalls, recordedSQLCall{query: query, args: append([]driver.Value(nil), args...)})

	norm := strings.Join(strings.Fields(query), " ")
	s.events = append(s.events, "Q:"+norm)

	switch {
	case norm == "SELECT kind FROM monitoring_datasources WHERE id = $1":
		r, ok := s.rows[args[0].(string)]
		if !ok {
			return stubSQLRowsData{columns: []string{"kind"}}, nil
		}
		return stubSQLRowsData{
			columns: []string{"kind"},
			values:  [][]driver.Value{{r.kind}},
		}, nil

	case strings.Contains(norm, "SELECT EXISTS("):
		kind := args[0].(string)
		exists := false
		for _, r := range s.rows {
			if r.kind == kind && r.isDefault {
				exists = true
				break
			}
		}
		return stubSQLRowsData{
			columns: []string{"exists"},
			values:  [][]driver.Value{{exists}},
		}, nil

	case norm == "SELECT kind, is_system, is_default FROM monitoring_datasources WHERE id = $1 FOR UPDATE":
		r, ok := s.rows[args[0].(string)]
		if !ok {
			return stubSQLRowsData{columns: []string{"kind", "is_system", "is_default"}}, nil
		}
		return stubSQLRowsData{
			columns: []string{"kind", "is_system", "is_default"},
			values:  [][]driver.Value{{r.kind, r.isSystem, r.isDefault}},
		}, nil

	case norm == "SELECT id, encrypted_secret FROM monitoring_datasources WHERE encrypted_secret != ''":
		var vals [][]driver.Value
		for _, r := range s.rows {
			if r.encryptedSecret != "" {
				vals = append(vals, []driver.Value{r.id, r.encryptedSecret})
			}
		}
		sort.Slice(vals, func(i, j int) bool { return vals[i][0].(string) < vals[j][0].(string) })
		return stubSQLRowsData{
			columns: []string{"id", "encrypted_secret"},
			values:  vals,
		}, nil

	case strings.Contains(norm, "WHERE id = $1 FOR UPDATE"):
		r, ok := s.rows[args[0].(string)]
		if !ok {
			return stubSQLRowsData{columns: stubMonitoringDatasourceColumns}, nil
		}
		cp := *r
		cp.createdByUsername = ""
		return stubSQLRowsData{columns: stubMonitoringDatasourceColumns, values: [][]driver.Value{cp.toValues()}}, nil

	case strings.Contains(norm, "WHERE d.id = $1"):
		r, ok := s.rows[args[0].(string)]
		if !ok {
			return stubSQLRowsData{columns: stubMonitoringDatasourceColumns}, nil
		}
		return stubSQLRowsData{columns: stubMonitoringDatasourceColumns, values: [][]driver.Value{r.toValues()}}, nil

	case strings.Contains(norm, "WHERE d.uid = $1"):
		uid := args[0].(string)
		for _, r := range s.rows {
			if r.uid == uid {
				return stubSQLRowsData{columns: stubMonitoringDatasourceColumns, values: [][]driver.Value{r.toValues()}}, nil
			}
		}
		return stubSQLRowsData{columns: stubMonitoringDatasourceColumns}, nil

	case strings.Contains(norm, "WHERE d.kind = $1 AND d.is_default = TRUE"):
		kind := args[0].(string)
		for _, r := range s.rows {
			if r.kind == kind && r.isDefault {
				return stubSQLRowsData{columns: stubMonitoringDatasourceColumns, values: [][]driver.Value{r.toValues()}}, nil
			}
		}
		return stubSQLRowsData{columns: stubMonitoringDatasourceColumns}, nil

	case strings.Contains(norm, "FROM monitoring_datasources d"):
		filterKind := ""
		if strings.Contains(norm, "WHERE d.kind = $1") {
			filterKind = args[0].(string)
		}
		var list []*dsMemRow
		for _, r := range s.rows {
			if filterKind == "" || r.kind == filterKind {
				list = append(list, r)
			}
		}
		sort.Slice(list, func(i, j int) bool {
			a, b := list[i], list[j]
			if a.kind != b.kind {
				return a.kind < b.kind
			}
			if a.isDefault != b.isDefault {
				return a.isDefault
			}
			if a.isSystem != b.isSystem {
				return a.isSystem
			}
			return a.name < b.name
		})
		vals := make([][]driver.Value, 0, len(list))
		for _, r := range list {
			vals = append(vals, r.toValues())
		}
		return stubSQLRowsData{columns: stubMonitoringDatasourceColumns, values: vals}, nil

	default:
		return stubSQLRowsData{}, fmt.Errorf("unexpected query in dsMemStore: %s", norm)
	}
}

func (s *dsMemStore) handleExec(query string, args []driver.Value) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.execCalls = append(s.execCalls, recordedSQLCall{query: query, args: append([]driver.Value(nil), args...)})

	if s.nextExecErr != nil {
		err := s.nextExecErr
		s.nextExecErr = nil
		return 0, err
	}

	norm := strings.Join(strings.Fields(query), " ")
	s.events = append(s.events, "E:"+norm)

	switch {
	case norm == "SELECT pg_advisory_xact_lock($1)":
		if len(args) != 1 {
			return 0, fmt.Errorf("advisory lock expected 1 arg, got %d", len(args))
		}
		s.advisoryLocks = append(s.advisoryLocks, args[0].(int64))
		return 0, nil

	case strings.Contains(norm, "ON CONFLICT (uid) DO UPDATE SET"):
		if max := countMaxPlaceholder(norm); max != len(args) {
			return 0, fmt.Errorf("system upsert placeholders=%d args=%d", max, len(args))
		}
		uid := args[1].(string)
		for _, r := range s.rows {
			if r.uid == uid {
				r.url = args[5].(string)
				r.isSystem = true
				r.updatedAt = args[9].(time.Time)
				return 1, nil
			}
		}
		s.rows[args[0].(string)] = &dsMemRow{
			id:              args[0].(string),
			uid:             uid,
			name:            args[2].(string),
			kind:            args[3].(string),
			dsType:          args[4].(string),
			url:             args[5].(string),
			isSystem:        true,
			isDefault:       args[6].(bool),
			authType:        "none",
			basicUsername:   "",
			headerNamesJSON: []byte("[]"),
			encryptedSecret: "",
			tlsSkipVerify:   false,
			timeoutSeconds:  args[7].(int64),
			extraJSON:       []byte("{}"),
			createdBy:       nil,
			createdAt:       args[8].(time.Time),
			updatedAt:       args[9].(time.Time),
		}
		return 1, nil

	case strings.HasPrefix(norm, "INSERT INTO monitoring_datasources"):
		if max := countMaxPlaceholder(norm); max != len(args) {
			return 0, fmt.Errorf("insert placeholders=%d args=%d", max, len(args))
		}
		uid := args[1].(string)
		name := args[2].(string)
		for _, existing := range s.rows {
			if existing.uid == uid {
				return 0, &pgconn.PgError{Code: "23505", ConstraintName: "monitoring_datasources_uid_key"}
			}
			if existing.name == name {
				return 0, &pgconn.PgError{Code: "23505", ConstraintName: "monitoring_datasources_name_key"}
			}
		}
		row := &dsMemRow{
			id:              args[0].(string),
			uid:             uid,
			name:            name,
			kind:            args[3].(string),
			dsType:          args[4].(string),
			url:             args[5].(string),
			isSystem:        false,
			isDefault:       args[6].(bool),
			authType:        args[7].(string),
			basicUsername:   args[8].(string),
			headerNamesJSON: []byte(args[9].(string)),
			encryptedSecret: args[10].(string),
			tlsSkipVerify:   args[11].(bool),
			timeoutSeconds:  args[12].(int64),
			extraJSON:       []byte(args[13].(string)),
			createdBy:       args[14],
			createdAt:       args[15].(time.Time),
			updatedAt:       args[16].(time.Time),
		}
		if id, ok := row.createdBy.(string); ok {
			row.createdByUsername = s.usernames[id]
		}
		s.rows[row.id] = row
		return 1, nil

	case norm == "UPDATE monitoring_datasources SET is_default = FALSE, updated_at = $1 WHERE kind = $2 AND is_default = TRUE":
		var n int64
		for _, r := range s.rows {
			if r.kind == args[1].(string) && r.isDefault {
				r.isDefault = false
				r.updatedAt = args[0].(time.Time)
				n++
			}
		}
		return n, nil

	case norm == "UPDATE monitoring_datasources SET is_default = FALSE, updated_at = $1 WHERE kind = $2 AND id != $3 AND is_default = TRUE":
		var n int64
		for _, r := range s.rows {
			if r.kind == args[1].(string) && r.id != args[2].(string) && r.isDefault {
				r.isDefault = false
				r.updatedAt = args[0].(time.Time)
				n++
			}
		}
		return n, nil

	case norm == "UPDATE monitoring_datasources SET is_default = TRUE, updated_at = $1 WHERE uid = $2 AND is_default = FALSE":
		for _, r := range s.rows {
			if r.uid == args[1].(string) && !r.isDefault {
				r.isDefault = true
				r.updatedAt = args[0].(time.Time)
				return 1, nil
			}
		}
		return 0, nil

	case norm == "UPDATE monitoring_datasources SET is_default = TRUE, updated_at = $1 WHERE uid = $2":
		for _, r := range s.rows {
			if r.uid == args[1].(string) {
				r.isDefault = true
				r.updatedAt = args[0].(time.Time)
				return 1, nil
			}
		}
		return 0, nil

	case norm == "UPDATE monitoring_datasources SET is_default = TRUE, updated_at = $1 WHERE id = $2":
		r, ok := s.rows[args[1].(string)]
		if !ok {
			return 0, nil
		}
		r.isDefault = true
		r.updatedAt = args[0].(time.Time)
		return 1, nil

	case norm == "UPDATE monitoring_datasources SET encrypted_secret = $1 WHERE id = $2":
		r, ok := s.rows[args[1].(string)]
		if !ok {
			return 0, nil
		}
		r.encryptedSecret = args[0].(string)
		return 1, nil

	case strings.HasPrefix(norm, "UPDATE monitoring_datasources SET uid = $1"):
		if max := countMaxPlaceholder(norm); max != len(args) {
			return 0, fmt.Errorf("update placeholders=%d args=%d", max, len(args))
		}
		id := args[13].(string)
		r, ok := s.rows[id]
		if !ok {
			return 0, nil
		}
		r.uid = args[0].(string)
		r.name = args[1].(string)
		r.dsType = args[2].(string)
		r.url = args[3].(string)
		r.isDefault = args[4].(bool)
		r.authType = args[5].(string)
		r.basicUsername = args[6].(string)
		r.headerNamesJSON = []byte(args[7].(string))
		r.encryptedSecret = args[8].(string)
		r.tlsSkipVerify = args[9].(bool)
		r.timeoutSeconds = args[10].(int64)
		r.extraJSON = []byte(args[11].(string))
		r.updatedAt = args[12].(time.Time)
		return 1, nil

	case norm == "DELETE FROM monitoring_datasources WHERE id = $1":
		id := args[0].(string)
		if _, ok := s.rows[id]; !ok {
			return 0, nil
		}
		delete(s.rows, id)
		return 1, nil

	default:
		return 0, fmt.Errorf("unexpected exec in dsMemStore: %s", norm)
	}
}

func TestMonitoringDatasourceRepo_ListAndGetZeroDecrypt(t *testing.T) {
	// Deliberately pass nil keyring: List/Get must never attempt decryption.
	store, repo, _ := newDSMemStore(t, nil)
	ctx := context.Background()

	store.put(dsMemRow{
		id:              "ds-metrics",
		uid:             "ext-vm",
		name:            "External VM",
		kind:            string(domain.DatasourceKindMetrics),
		dsType:          string(domain.DatasourceTypeVictoriaMetrics),
		url:             "https://vm.example.com",
		isDefault:       true,
		authType:        string(domain.DatasourceAuthHeader),
		headerNamesJSON: []byte("null"), // verify null JSON normalizes to non-nil empty slice
		encryptedSecret: "theia:v1:opaque-ciphertext-never-decrypted",
		timeoutSeconds:  20,
		extraJSON:       []byte("{}"),
		createdBy:       "user-1",
	})
	store.put(dsMemRow{
		id:              "ds-logs",
		uid:             "ext-loki",
		name:            "External Loki",
		kind:            string(domain.DatasourceKindLogs),
		dsType:          string(domain.DatasourceTypeLoki),
		url:             "https://loki.example.com",
		isDefault:       true,
		authType:        string(domain.DatasourceAuthNone),
		headerNamesJSON: []byte("[]"),
		timeoutSeconds:  15,
		extraJSON:       []byte(`{"org_id":"tenant-42"}`),
	})

	all, err := repo.List(ctx, "")
	if err != nil {
		t.Fatalf("List(\"\") error = %v", err)
	}
	if len(all) != 2 {
		t.Fatalf("len(all) = %d, want 2", len(all))
	}

	metricsOnly, err := repo.List(ctx, domain.DatasourceKindMetrics)
	if err != nil || len(metricsOnly) != 1 || metricsOnly[0].ID != "ds-metrics" {
		t.Fatalf("List(metrics) = (%+v, %v)", metricsOnly, err)
	}
	if metricsOnly[0].CustomHeaderNames == nil || len(metricsOnly[0].CustomHeaderNames) != 0 {
		t.Fatalf("CustomHeaderNames = %#v, want non-nil empty slice", metricsOnly[0].CustomHeaderNames)
	}
	if metricsOnly[0].EncryptedSecret != "theia:v1:opaque-ciphertext-never-decrypted" {
		t.Fatalf("EncryptedSecret altered: %q", metricsOnly[0].EncryptedSecret)
	}
	if metricsOnly[0].CreatedBy == nil || *metricsOnly[0].CreatedBy != "user-1" || metricsOnly[0].CreatedByUsername != "alice" {
		t.Fatalf("creator metadata mismatch: %+v", metricsOnly[0])
	}

	if _, err := repo.List(ctx, "traces"); err == nil {
		t.Fatal("List(invalid kind) error = nil, want error")
	}

	byID, err := repo.GetByID(ctx, "  ds-metrics  ")
	if err != nil || byID.UID != "ext-vm" {
		t.Fatalf("GetByID() = (%+v, %v)", byID, err)
	}
	byUID, err := repo.GetByUID(ctx, " EXT-LOKI ")
	if err != nil || byUID.Extra.OrgID != "tenant-42" {
		t.Fatalf("GetByUID() = (%+v, %v)", byUID, err)
	}
	defLogs, err := repo.GetDefaultByKind(ctx, domain.DatasourceKindLogs)
	if err != nil || defLogs.ID != "ds-logs" {
		t.Fatalf("GetDefaultByKind(logs) = (%+v, %v)", defLogs, err)
	}

	if _, err := repo.GetByID(ctx, "missing"); !errors.Is(err, domain.ErrMonitoringDatasourceNotFound) {
		t.Fatalf("GetByID(missing) error = %v, want ErrMonitoringDatasourceNotFound", err)
	}
	if _, err := repo.GetByUID(ctx, "missing"); !errors.Is(err, domain.ErrMonitoringDatasourceNotFound) {
		t.Fatalf("GetByUID(missing) error = %v, want ErrMonitoringDatasourceNotFound", err)
	}
	if _, err := repo.GetDefaultByKind(ctx, "invalid"); err == nil {
		t.Fatal("GetDefaultByKind(invalid) error = nil, want error")
	}
}

func TestMonitoringDatasourceRepo_CreateUpdateEncryptionLifecycle(t *testing.T) {
	keyring := mustTestKeyring(t, "kid-active", map[string]string{
		"kid-active": "monitoring-datasource-active-secret",
	})
	store, repo, _ := newDSMemStore(t, keyring)
	ctx := context.Background()

	// Create rejects system flag and secret-bearing auth without secrets.
	if _, err := repo.Create(ctx, domain.MonitoringDatasourceWrite{
		Datasource: domain.MonitoringDatasource{
			Name: "bad-sys", Kind: domain.DatasourceKindMetrics, Type: domain.DatasourceTypeVictoriaMetrics,
			URL: "https://vm.example.com", IsSystem: true,
		},
	}); !errors.Is(err, domain.ErrMonitoringDatasourceSystemProtected) {
		t.Fatalf("Create(IsSystem) error = %v, want ErrMonitoringDatasourceSystemProtected", err)
	}
	if _, err := repo.Create(ctx, domain.MonitoringDatasourceWrite{
		Datasource: domain.MonitoringDatasource{
			Name: "no-secret", Kind: domain.DatasourceKindMetrics, Type: domain.DatasourceTypePrometheus,
			URL: "https://prom.example.com", AuthType: domain.DatasourceAuthBearer,
		},
	}); err == nil {
		t.Fatal("Create(bearer without secret) error = nil, want error")
	}

	createdBy := "user-1"
	created, err := repo.Create(ctx, domain.MonitoringDatasourceWrite{
		Datasource: domain.MonitoringDatasource{
			ID:        "ds-hdr",
			UID:       "prom-hdr",
			Name:      "Prom Header",
			Kind:      domain.DatasourceKindMetrics,
			Type:      domain.DatasourceTypePrometheus,
			URL:       "https://prom.example.com/",
			IsDefault: true,
			AuthType:  domain.DatasourceAuthHeader,
			CreatedBy: &createdBy,
		},
		Secrets: &domain.DatasourceAuthSecrets{
			CustomHeaders: map[string]string{
				"X-Tenant":      "isp-core",
				"Authorization": "ApiKey super-secret-value",
			},
		},
	})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	assertEnvelopeWithKeyID(t, created.EncryptedSecret, "kid-active")
	if strings.Contains(created.EncryptedSecret, "super-secret-value") {
		t.Fatal("EncryptedSecret leaked plaintext secret")
	}
	if !reflect.DeepEqual(created.CustomHeaderNames, []string{"Authorization", "X-Tenant"}) {
		t.Fatalf("CustomHeaderNames = %v, want sorted header names", created.CustomHeaderNames)
	}

	decrypted, err := repo.DecryptSecrets(ctx, created)
	if err != nil {
		t.Fatalf("DecryptSecrets() error = %v", err)
	}
	if decrypted.CustomHeaders["Authorization"] != "ApiKey super-secret-value" || decrypted.CustomHeaders["X-Tenant"] != "isp-core" {
		t.Fatalf("decrypted secrets mismatch: %+v", decrypted)
	}

	// Duplicate UID/name maps pgconn 23505 to ErrMonitoringDatasourceConflict.
	if _, err := repo.Create(ctx, domain.MonitoringDatasourceWrite{
		Datasource: domain.MonitoringDatasource{
			UID: "prom-hdr", Name: "Prom Duplicate", Kind: domain.DatasourceKindMetrics,
			Type: domain.DatasourceTypePrometheus, URL: "https://prom2.example.com",
		},
	}); !errors.Is(err, domain.ErrMonitoringDatasourceConflict) {
		t.Fatalf("Create(duplicate) error = %v, want ErrMonitoringDatasourceConflict", err)
	}

	// Update with unchanged auth_type and omitted secrets preserves ciphertext byte-for-byte.
	preserved, err := repo.Update(ctx, created.ID, domain.MonitoringDatasourceWrite{
		Datasource: domain.MonitoringDatasource{
			Name:      "Prom Header Renamed",
			Type:      domain.DatasourceTypePrometheus,
			URL:       "https://prom-new.example.com",
			IsDefault: true,
			AuthType:  domain.DatasourceAuthHeader,
		},
	})
	if err != nil {
		t.Fatalf("Update(preserve secret) error = %v", err)
	}
	if preserved.EncryptedSecret != created.EncryptedSecret {
		t.Fatal("Update unexpectedly rewrote EncryptedSecret when omitted on unchanged auth_type")
	}
	if !reflect.DeepEqual(preserved.CustomHeaderNames, created.CustomHeaderNames) {
		t.Fatalf("preserved CustomHeaderNames = %v, want %v", preserved.CustomHeaderNames, created.CustomHeaderNames)
	}

	// Switching auth_type to another secret-bearing scheme without secrets fails.
	if _, err := repo.Update(ctx, created.ID, domain.MonitoringDatasourceWrite{
		Datasource: domain.MonitoringDatasource{
			Name:          "Prom Header Renamed",
			Type:          domain.DatasourceTypePrometheus,
			URL:           "https://prom-new.example.com",
			IsDefault:     true,
			AuthType:      domain.DatasourceAuthBasic,
			BasicUsername: "reader",
		},
	}); err == nil {
		t.Fatal("Update(auth_type change without secrets) error = nil, want error")
	}

	// Changing kind is rejected.
	if _, err := repo.Update(ctx, created.ID, domain.MonitoringDatasourceWrite{
		Datasource: domain.MonitoringDatasource{
			Name: "Prom Header Renamed", Kind: domain.DatasourceKindLogs, Type: domain.DatasourceTypeLoki,
			URL: "https://prom-new.example.com", IsDefault: true, AuthType: domain.DatasourceAuthHeader,
		},
	}); err == nil {
		t.Fatal("Update(kind change) error = nil, want error")
	}

	// ClearSecret wipes encrypted_secret and header names.
	cleared, err := repo.Update(ctx, created.ID, domain.MonitoringDatasourceWrite{
		Datasource: domain.MonitoringDatasource{
			Name:      "Prom Header Cleared",
			Type:      domain.DatasourceTypePrometheus,
			URL:       "https://prom-new.example.com",
			IsDefault: true,
			AuthType:  domain.DatasourceAuthHeader,
		},
		ClearSecret: true,
	})
	if err != nil {
		t.Fatalf("Update(ClearSecret) error = %v", err)
	}
	if cleared.EncryptedSecret != "" || len(cleared.CustomHeaderNames) != 0 {
		t.Fatalf("ClearSecret did not wipe secret/headers: %+v", cleared)
	}
	row, _ := store.get(created.ID)
	if row.encryptedSecret != "" || string(row.headerNamesJSON) != "[]" {
		t.Fatalf("persisted cleared row = secret:%q headers:%s", row.encryptedSecret, string(row.headerNamesJSON))
	}
}

func TestSecretCache_HitCoalescingInvalidationHashMissAndEviction(t *testing.T) {
	ctx := context.Background()

	t.Run("hit and clone isolation", func(t *testing.T) {
		cache := newDatasourceSecretCache(4)
		var calls atomic.Int32
		decrypt := func() (domain.DatasourceAuthSecrets, error) {
			calls.Add(1)
			return domain.DatasourceAuthSecrets{CustomHeaders: map[string]string{"X-Key": "secret-1"}}, nil
		}

		first, err := cache.GetOrDecrypt(ctx, "ds-1", "cipher-v1", decrypt)
		if err != nil {
			t.Fatalf("first GetOrDecrypt: %v", err)
		}
		first.CustomHeaders["X-Key"] = "mutated"

		second, err := cache.GetOrDecrypt(ctx, "ds-1", "cipher-v1", decrypt)
		if err != nil {
			t.Fatalf("second GetOrDecrypt: %v", err)
		}
		if calls.Load() != 1 {
			t.Fatalf("decrypt calls = %d, want 1", calls.Load())
		}
		if second.CustomHeaders["X-Key"] != "secret-1" {
			t.Fatalf("cache was mutated by caller: %+v", second)
		}
	})

	t.Run("concurrent thundering-herd coalescing", func(t *testing.T) {
		cache := newDatasourceSecretCache(4)
		var calls atomic.Int32
		started := make(chan struct{})
		release := make(chan struct{})

		decrypt := func() (domain.DatasourceAuthSecrets, error) {
			if calls.Add(1) == 1 {
				close(started)
			}
			<-release
			return domain.DatasourceAuthSecrets{BearerToken: "shared-token"}, nil
		}

		const callers = 16
		var wg sync.WaitGroup
		results := make([]string, callers)
		errs := make([]error, callers)

		for i := 0; i < callers; i++ {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				s, err := cache.GetOrDecrypt(ctx, "ds-herd", "cipher-herd", decrypt)
				results[idx] = s.BearerToken
				errs[idx] = err
			}(i)
		}

		<-started
		// Add a canceled waiter while flight is active; it must return ctx.Err() without poisoning others.
		canceledCtx, cancel := context.WithCancel(ctx)
		cancel()
		if _, err := cache.GetOrDecrypt(canceledCtx, "ds-herd", "cipher-herd", decrypt); !errors.Is(err, context.Canceled) {
			close(release)
			wg.Wait()
			t.Fatalf("canceled waiter error = %v, want context.Canceled", err)
		}

		close(release)
		wg.Wait()

		if calls.Load() != 1 {
			t.Fatalf("thundering-herd decrypt calls = %d, want 1", calls.Load())
		}
		for i := 0; i < callers; i++ {
			if errs[i] != nil || results[i] != "shared-token" {
				t.Fatalf("caller %d = (%q, %v), want (shared-token, nil)", i, results[i], errs[i])
			}
		}
	})

	t.Run("ciphertext-hash miss on rotated ciphertext and invalidation", func(t *testing.T) {
		cache := newDatasourceSecretCache(2)
		var calls atomic.Int32
		makeDecrypt := func(val string) func() (domain.DatasourceAuthSecrets, error) {
			return func() (domain.DatasourceAuthSecrets, error) {
				calls.Add(1)
				return domain.DatasourceAuthSecrets{BearerToken: val}, nil
			}
		}

		if _, err := cache.GetOrDecrypt(ctx, "ds-1", "cipher-old", makeDecrypt("tok-old")); err != nil {
			t.Fatal(err)
		}
		gotRotated, err := cache.GetOrDecrypt(ctx, "ds-1", "cipher-new", makeDecrypt("tok-new"))
		if err != nil {
			t.Fatal(err)
		}
		if calls.Load() != 2 || gotRotated.BearerToken != "tok-new" {
			t.Fatalf("rotated ciphertext did not miss cache: calls=%d got=%q", calls.Load(), gotRotated.BearerToken)
		}

		// Eviction: maxEntries=2 currently holds (ds-1, cipher-old) and (ds-1, cipher-new).
		// Inserting ds-2 evicts (ds-1, cipher-old).
		if _, err := cache.GetOrDecrypt(ctx, "ds-2", "cipher-2", makeDecrypt("tok-2")); err != nil {
			t.Fatal(err)
		}
		if _, err := cache.GetOrDecrypt(ctx, "ds-1", "cipher-old", makeDecrypt("tok-old-reloaded")); err != nil {
			t.Fatal(err)
		}
		if calls.Load() != 4 {
			t.Fatalf("expected evicted entry to recompute: calls=%d want=4", calls.Load())
		}

		// InvalidateDatasource clears only target datasource entries.
		cache.InvalidateDatasource("ds-1")
		if _, err := cache.GetOrDecrypt(ctx, "ds-2", "cipher-2", makeDecrypt("should-not-run")); err != nil {
			t.Fatal(err)
		}
		if calls.Load() != 4 {
			t.Fatalf("unrelated ds-2 was invalidated: calls=%d want=4", calls.Load())
		}
		if _, err := cache.GetOrDecrypt(ctx, "ds-1", "cipher-old", makeDecrypt("tok-after-inv")); err != nil {
			t.Fatal(err)
		}
		if calls.Load() != 5 {
			t.Fatalf("invalidated ds-1 was not cleared: calls=%d want=5", calls.Load())
		}
	})
}

func TestMonitoringDatasourceRepo_CacheInvalidationOnUpdateAndDelete(t *testing.T) {
	keyring := mustTestKeyring(t, "kid-1", map[string]string{"kid-1": "cache-invalidation-test-secret"})
	_, repo, _ := newDSMemStore(t, keyring)
	ctx := context.Background()

	ds, err := repo.Create(ctx, domain.MonitoringDatasourceWrite{
		Datasource: domain.MonitoringDatasource{
			ID: "ds-cache", UID: "ds-cache", Name: "Cached DS",
			Kind: domain.DatasourceKindMetrics, Type: domain.DatasourceTypeVictoriaMetrics,
			URL: "https://vm.example.com", AuthType: domain.DatasourceAuthBearer,
		},
		Secrets: &domain.DatasourceAuthSecrets{BearerToken: "token-v1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.DecryptSecrets(ctx, ds); err != nil {
		t.Fatal(err)
	}
	if len(repo.secrets.entries) != 1 {
		t.Fatalf("expected 1 cached entry, got %d", len(repo.secrets.entries))
	}

	if _, err := repo.Update(ctx, ds.ID, domain.MonitoringDatasourceWrite{
		Datasource: domain.MonitoringDatasource{
			Name: "Cached DS Updated", Type: domain.DatasourceTypeVictoriaMetrics,
			URL: "https://vm.example.com", AuthType: domain.DatasourceAuthBearer,
		},
	}); err != nil {
		t.Fatal(err)
	}
	if len(repo.secrets.entries) != 0 {
		t.Fatalf("Update did not invalidate SecretCache: %d entries remain", len(repo.secrets.entries))
	}

	if _, err := repo.DecryptSecrets(ctx, ds); err != nil {
		t.Fatal(err)
	}
	if len(repo.secrets.entries) != 1 {
		t.Fatalf("expected cache repopulated, got %d", len(repo.secrets.entries))
	}

	if err := repo.Delete(ctx, ds.ID); err != nil {
		t.Fatal(err)
	}
	if len(repo.secrets.entries) != 0 {
		t.Fatalf("Delete did not invalidate SecretCache: %d entries remain", len(repo.secrets.entries))
	}

	// DecryptSecrets guardrails.
	if _, err := repo.DecryptSecrets(ctx, nil); err == nil {
		t.Fatal("DecryptSecrets(nil) error = nil, want error")
	}
	if empty, err := repo.DecryptSecrets(ctx, &domain.MonitoringDatasource{ID: "no-secret"}); err != nil || !empty.IsEmpty() {
		t.Fatalf("DecryptSecrets(empty) = (%+v, %v), want empty nil", empty, err)
	}
	if _, err := repo.DecryptSecrets(ctx, &domain.MonitoringDatasource{ID: "bad", EncryptedSecret: "not-an-envelope"}); err == nil {
		t.Fatal("DecryptSecrets(non-envelope) error = nil, want error")
	}
	nilKeyRepo := NewMonitoringDatasourceRepo(newStubSQLDB(t, &stubSQLHandler{}), nil)
	if _, err := nilKeyRepo.DecryptSecrets(ctx, ds); err == nil {
		t.Fatal("DecryptSecrets(nil keyring) error = nil, want error")
	}
}

func TestMonitoringDatasourceRepo_SystemProtectionEnsureAndDeletePromotion(t *testing.T) {
	store, repo, _ := newDSMemStore(t, nil)
	ctx := context.Background()

	// First EnsureSystemDatasources creates both bundled rows as defaults.
	if err := repo.EnsureSystemDatasources(ctx, "http://vm:8428/", "http://vl:9428/"); err != nil {
		t.Fatalf("EnsureSystemDatasources() error = %v", err)
	}
	vmSys, err := repo.GetByUID(ctx, domain.SystemDatasourceUIDVictoriaMetrics)
	if err != nil || !vmSys.IsSystem || !vmSys.IsDefault || vmSys.URL != "http://vm:8428" {
		t.Fatalf("bundled VM = (%+v, %v)", vmSys, err)
	}
	vlSys, err := repo.GetByUID(ctx, domain.SystemDatasourceUIDVictoriaLogs)
	if err != nil || !vlSys.IsSystem || !vlSys.IsDefault || vlSys.URL != "http://vl:9428" {
		t.Fatalf("bundled VL = (%+v, %v)", vlSys, err)
	}

	// System datasource cannot be deleted or structurally modified.
	if err := repo.Delete(ctx, vmSys.ID); !errors.Is(err, domain.ErrMonitoringDatasourceSystemProtected) {
		t.Fatalf("Delete(system) error = %v, want ErrMonitoringDatasourceSystemProtected", err)
	}
	structuralEdits := []domain.MonitoringDatasourceWrite{
		{Datasource: domain.MonitoringDatasource{UID: "other-uid", IsDefault: true}},
		{Datasource: domain.MonitoringDatasource{Name: "Renamed", IsDefault: true}},
		{Datasource: domain.MonitoringDatasource{Kind: domain.DatasourceKindLogs, IsDefault: true}},
		{Datasource: domain.MonitoringDatasource{Type: domain.DatasourceTypePrometheus, IsDefault: true}},
		{Datasource: domain.MonitoringDatasource{URL: "http://evil:8428", IsDefault: true}},
		{Datasource: domain.MonitoringDatasource{AuthType: domain.DatasourceAuthBearer, IsDefault: true}},
		{Datasource: domain.MonitoringDatasource{BasicUsername: "admin", IsDefault: true}},
		{Datasource: domain.MonitoringDatasource{CustomHeaderNames: []string{"X-Custom"}, IsDefault: true}},
		{Datasource: domain.MonitoringDatasource{TLSSkipVerify: true, IsDefault: true}},
		{Datasource: domain.MonitoringDatasource{TimeoutSeconds: 30, IsDefault: true}},
		{Datasource: domain.MonitoringDatasource{Extra: domain.DatasourceExtraConfig{OrgID: "t1"}, IsDefault: true}},
		{Datasource: domain.MonitoringDatasource{IsDefault: true}, ClearSecret: true},
		{Datasource: domain.MonitoringDatasource{IsDefault: true}, Secrets: &domain.DatasourceAuthSecrets{BearerToken: "x"}},
	}
	for i, edit := range structuralEdits {
		if _, err := repo.Update(ctx, vmSys.ID, edit); !errors.Is(err, domain.ErrMonitoringDatasourceSystemProtected) {
			t.Fatalf("structural edit #%d error = %v, want ErrMonitoringDatasourceSystemProtected", i, err)
		}
	}

	// Directly unsetting active system default fails.
	if _, err := repo.Update(ctx, vmSys.ID, domain.MonitoringDatasourceWrite{
		Datasource: domain.MonitoringDatasource{IsDefault: false},
	}); err == nil {
		t.Fatal("unsetting active system default directly succeeded")
	}

	// Create custom metrics default (clears bundled VM default).
	customDefault, err := repo.Create(ctx, domain.MonitoringDatasourceWrite{
		Datasource: domain.MonitoringDatasource{
			ID: "ds-custom-def", UID: "custom-vm", Name: "Custom VM",
			Kind: domain.DatasourceKindMetrics, Type: domain.DatasourceTypeVictoriaMetrics,
			URL: "https://custom-vm.example.com", IsDefault: true,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Create a second non-default custom metrics datasource.
	customOther, err := repo.Create(ctx, domain.MonitoringDatasourceWrite{
		Datasource: domain.MonitoringDatasource{
			ID: "ds-custom-other", UID: "custom-vm-2", Name: "Custom VM 2",
			Kind: domain.DatasourceKindMetrics, Type: domain.DatasourceTypePrometheus,
			URL: "https://custom-vm-2.example.com", IsDefault: false,
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	// EnsureSystemDatasources updates bundled URLs while preserving existing custom default.
	if err := repo.EnsureSystemDatasources(ctx, "http://vm-new:8428", "http://vl-new:9428"); err != nil {
		t.Fatal(err)
	}
	gotDef, err := repo.GetDefaultByKind(ctx, domain.DatasourceKindMetrics)
	if err != nil || gotDef.ID != customDefault.ID {
		t.Fatalf("EnsureSystemDatasources did not preserve custom default: (%+v, %v)", gotDef, err)
	}
	vmSys, _ = repo.GetByUID(ctx, domain.SystemDatasourceUIDVictoriaMetrics)
	if vmSys.URL != "http://vm-new:8428" || vmSys.IsDefault {
		t.Fatalf("bundled VM after re-ensure = %+v", vmSys)
	}

	// System datasource can be promoted back via Update(is_default=true) and SetDefault.
	if _, err := repo.Update(ctx, vmSys.ID, domain.MonitoringDatasourceWrite{
		Datasource: domain.MonitoringDatasource{IsDefault: true},
	}); err != nil {
		t.Fatalf("Update(system is_default=true) error = %v", err)
	}
	if _, err := repo.SetDefault(ctx, customDefault.ID); err != nil {
		t.Fatalf("SetDefault(customDefault) error = %v", err)
	}

	// Directly unsetting active custom default fails.
	if _, err := repo.Update(ctx, customDefault.ID, domain.MonitoringDatasourceWrite{
		Datasource: domain.MonitoringDatasource{
			Name: "Custom VM", Type: domain.DatasourceTypeVictoriaMetrics,
			URL: "https://custom-vm.example.com", IsDefault: false,
		},
	}); err == nil {
		t.Fatal("unsetting active custom default directly succeeded")
	}

	// Deleting a non-default custom datasource leaves customDefault active.
	if err := repo.Delete(ctx, customOther.ID); err != nil {
		t.Fatal(err)
	}
	gotDef, _ = repo.GetDefaultByKind(ctx, domain.DatasourceKindMetrics)
	if gotDef.ID != customDefault.ID {
		t.Fatalf("deleting non-default changed active default to %s", gotDef.ID)
	}

	// Deleting the active default custom datasource auto-promotes bundled VM.
	if err := repo.Delete(ctx, customDefault.ID); err != nil {
		t.Fatal(err)
	}
	gotDef, err = repo.GetDefaultByKind(ctx, domain.DatasourceKindMetrics)
	if err != nil || gotDef.UID != domain.SystemDatasourceUIDVictoriaMetrics {
		t.Fatalf("Delete(active default) did not auto-promote bundled VM: (%+v, %v)", gotDef, err)
	}

	// If bundled row exists with is_default=false and no default exists for its kind, Ensure promotes it.
	store.mu.Lock()
	store.rows[vmSys.ID].isDefault = false
	store.mu.Unlock()
	if err := repo.EnsureSystemDatasources(ctx, "http://vm-new:8428", "http://vl-new:9428"); err != nil {
		t.Fatal(err)
	}
	gotDef, err = repo.GetDefaultByKind(ctx, domain.DatasourceKindMetrics)
	if err != nil || gotDef.UID != domain.SystemDatasourceUIDVictoriaMetrics {
		t.Fatalf("EnsureSystemDatasources did not promote bundled VM when no default existed: (%+v, %v)", gotDef, err)
	}

	// Delete missing datasource returns ErrMonitoringDatasourceNotFound.
	if err := repo.Delete(ctx, "does-not-exist"); !errors.Is(err, domain.ErrMonitoringDatasourceNotFound) {
		t.Fatalf("Delete(missing) error = %v, want ErrMonitoringDatasourceNotFound", err)
	}
}

func TestMigrateMonitoringDatasourceSecrets_KeyRotation(t *testing.T) {
	oldKeyring := mustTestKeyring(t, "kid-old", map[string]string{
		"kid-old": "old-datasource-rotation-secret",
	})
	newKeyring := mustTestKeyring(t, "kid-new", map[string]string{
		"kid-old": "old-datasource-rotation-secret",
		"kid-new": "new-datasource-rotation-secret",
	})

	payloadJSON := `{"bearer_token":"rotated-secret-token"}`
	oldEnvelope, err := oldKeyring.EncryptString(payloadJSON)
	if err != nil {
		t.Fatalf("EncryptString(old) failed: %v", err)
	}
	activeEnvelope, err := newKeyring.EncryptString(`{"basic_password":"already-active"}`)
	if err != nil {
		t.Fatalf("EncryptString(new) failed: %v", err)
	}

	store, _, handler := newDSMemStore(t, newKeyring)
	db := newStubSQLDB(t, handler)
	store.put(dsMemRow{
		id: "ds-old", uid: "ds-old", name: "Old", kind: "metrics", dsType: "prometheus",
		url: "https://old.example.com", authType: "bearer", encryptedSecret: oldEnvelope, timeoutSeconds: 15,
	})
	store.put(dsMemRow{
		id: "ds-active", uid: "ds-active", name: "Active", kind: "metrics", dsType: "prometheus",
		url: "https://active.example.com", authType: "basic", encryptedSecret: activeEnvelope, timeoutSeconds: 15,
	})
	store.put(dsMemRow{
		id: "ds-none", uid: "ds-none", name: "None", kind: "metrics", dsType: "victoriametrics",
		url: "https://none.example.com", authType: "none", encryptedSecret: "", timeoutSeconds: 15,
	})

	updated, err := migrateMonitoringDatasourceSecrets(db, newKeyring)
	if err != nil {
		t.Fatalf("migrateMonitoringDatasourceSecrets() error = %v", err)
	}
	if updated != 1 {
		t.Fatalf("updated = %d, want 1", updated)
	}

	rotatedRow, _ := store.get("ds-old")
	assertEnvelopeWithKeyID(t, rotatedRow.encryptedSecret, "kid-new")
	plaintext, err := newKeyring.DecryptString(rotatedRow.encryptedSecret)
	if err != nil {
		t.Fatalf("DecryptString(rotated) failed: %v", err)
	}
	if plaintext != payloadJSON {
		t.Fatalf("rotated plaintext = %s, want %s", plaintext, payloadJSON)
	}
	var decoded domain.DatasourceAuthSecrets
	if err := json.Unmarshal([]byte(plaintext), &decoded); err != nil || decoded.BearerToken != "rotated-secret-token" {
		t.Fatalf("rotated payload decode = (%+v, %v)", decoded, err)
	}

	activeRow, _ := store.get("ds-active")
	if activeRow.encryptedSecret != activeEnvelope {
		t.Fatal("already-active envelope was unexpectedly rewritten")
	}

	// Re-running migration is idempotent.
	updatedSecond, err := migrateMonitoringDatasourceSecrets(db, newKeyring)
	if err != nil || updatedSecond != 0 {
		t.Fatalf("second migrateMonitoringDatasourceSecrets() = (%d, %v), want (0, nil)", updatedSecond, err)
	}

	// Corrupt/unknown-key envelope returns an error without overwriting.
	unknownKeyring := mustTestKeyring(t, "kid-unknown", map[string]string{"kid-unknown": "unknown-secret"})
	unknownEnv, err := unknownKeyring.EncryptString(`{"bearer_token":"cant-decrypt"}`)
	if err != nil {
		t.Fatal(err)
	}
	store.put(dsMemRow{
		id: "ds-corrupt", uid: "ds-corrupt", name: "Corrupt", kind: "logs", dsType: "loki",
		url: "https://loki.example.com", authType: "bearer", encryptedSecret: unknownEnv, timeoutSeconds: 15,
	})
	if _, err := migrateMonitoringDatasourceSecrets(db, newKeyring); err == nil {
		t.Fatal("expected error when rotating envelope encrypted with unknown key")
	}
	corruptRow, _ := store.get("ds-corrupt")
	if corruptRow.encryptedSecret != unknownEnv {
		t.Fatal("failed migration overwrote row ciphertext")
	}
}

func TestMonitoringDatasourceRepo_AdvisoryLocksAndConflictMapping(t *testing.T) {
	store, repo, _ := newDSMemStore(t, nil)
	ctx := context.Background()

	metricsLock := monitoringDatasourceKindLockKey(domain.DatasourceKindMetrics)
	logsLock := monitoringDatasourceKindLockKey(domain.DatasourceKindLogs)
	if metricsLock == logsLock {
		t.Fatalf("expected distinct advisory lock keys for metrics and logs, got %d", metricsLock)
	}

	// EnsureSystemDatasources acquires per-kind advisory locks before checking defaults/upserting.
	store.resetEvents()
	if err := repo.EnsureSystemDatasources(ctx, "http://vm:8428", "http://vl:9428"); err != nil {
		t.Fatalf("EnsureSystemDatasources() error = %v", err)
	}
	if !reflect.DeepEqual(store.advisoryLocks, []int64{metricsLock, logsLock}) {
		t.Fatalf("EnsureSystemDatasources advisoryLocks = %v, want [%d %d]", store.advisoryLocks, metricsLock, logsLock)
	}
	if len(store.events) == 0 || store.events[0] != "E:SELECT pg_advisory_xact_lock($1)" {
		t.Fatalf("EnsureSystemDatasources first event = %v, want advisory lock", store.events)
	}

	// Create(IsDefault: false) does not acquire per-kind advisory lock.
	store.resetEvents()
	nonDef, err := repo.Create(ctx, domain.MonitoringDatasourceWrite{
		Datasource: domain.MonitoringDatasource{
			ID: "ds-nondef", UID: "ds-nondef", Name: "Non Default",
			Kind: domain.DatasourceKindMetrics, Type: domain.DatasourceTypePrometheus,
			URL: "https://prom.example.com", IsDefault: false,
		},
	})
	if err != nil {
		t.Fatalf("Create(non-default) error = %v", err)
	}
	if len(store.advisoryLocks) != 0 {
		t.Fatalf("Create(non-default) unexpectedly acquired advisory locks: %v", store.advisoryLocks)
	}

	// Create(IsDefault: true) acquires per-kind advisory lock before clearing previous default.
	store.resetEvents()
	defDS, err := repo.Create(ctx, domain.MonitoringDatasourceWrite{
		Datasource: domain.MonitoringDatasource{
			ID: "ds-def", UID: "ds-def", Name: "Default Prom",
			Kind: domain.DatasourceKindMetrics, Type: domain.DatasourceTypePrometheus,
			URL: "https://prom-def.example.com", IsDefault: true,
		},
	})
	if err != nil {
		t.Fatalf("Create(default) error = %v", err)
	}
	if !reflect.DeepEqual(store.advisoryLocks, []int64{metricsLock}) {
		t.Fatalf("Create(default) advisoryLocks = %v, want [%d]", store.advisoryLocks, metricsLock)
	}
	if len(store.events) == 0 || store.events[0] != "E:SELECT pg_advisory_xact_lock($1)" {
		t.Fatalf("Create(default) first event = %v, want advisory lock", store.events)
	}

	assertKindThenAdvisoryBeforeForUpdate := func(opName string, wantLock int64) {
		t.Helper()
		if !reflect.DeepEqual(store.advisoryLocks, []int64{wantLock}) {
			t.Fatalf("%s advisoryLocks = %v, want [%d]", opName, store.advisoryLocks, wantLock)
		}
		kindIdx, lockIdx, forUpdateIdx := -1, -1, -1
		for i, ev := range store.events {
			switch {
			case ev == "Q:SELECT kind FROM monitoring_datasources WHERE id = $1" && kindIdx == -1:
				kindIdx = i
			case ev == "E:SELECT pg_advisory_xact_lock($1)" && lockIdx == -1:
				lockIdx = i
			case strings.Contains(ev, "FOR UPDATE") && forUpdateIdx == -1:
				forUpdateIdx = i
			}
		}
		if kindIdx == -1 || lockIdx == -1 || forUpdateIdx == -1 || !(kindIdx < lockIdx && lockIdx < forUpdateIdx) {
			t.Fatalf("%s lock ordering invalid (kind=%d lock=%d forUpdate=%d): %v", opName, kindIdx, lockIdx, forUpdateIdx, store.events)
		}
	}

	// Update reads immutable kind, takes advisory lock, then takes FOR UPDATE.
	store.resetEvents()
	if _, err := repo.Update(ctx, nonDef.ID, domain.MonitoringDatasourceWrite{
		Datasource: domain.MonitoringDatasource{
			Name: "Non Default Updated", Type: domain.DatasourceTypePrometheus,
			URL: "https://prom.example.com", IsDefault: false,
		},
	}); err != nil {
		t.Fatalf("Update() error = %v", err)
	}
	assertKindThenAdvisoryBeforeForUpdate("Update", metricsLock)

	// SetDefault reads immutable kind, takes advisory lock, then takes FOR UPDATE.
	store.resetEvents()
	if _, err := repo.SetDefault(ctx, nonDef.ID); err != nil {
		t.Fatalf("SetDefault() error = %v", err)
	}
	assertKindThenAdvisoryBeforeForUpdate("SetDefault", metricsLock)

	// Delete reads immutable kind, takes advisory lock, then takes FOR UPDATE.
	store.resetEvents()
	if err := repo.Delete(ctx, defDS.ID); err != nil {
		t.Fatalf("Delete() error = %v", err)
	}
	assertKindThenAdvisoryBeforeForUpdate("Delete", metricsLock)

	// Constraint-specific conflict mapping: name/uid/pkey map to conflict, default index does NOT.
	for _, constraint := range []string{
		"monitoring_datasources_name_key",
		"monitoring_datasources_uid_key",
		"monitoring_datasources_pkey",
	} {
		err := &pgconn.PgError{Code: "23505", ConstraintName: constraint}
		if !isMonitoringDatasourceConflictViolation(err) {
			t.Fatalf("expected %s to map to conflict violation", constraint)
		}
	}
	for _, constraint := range []string{
		"uq_monitoring_datasources_default_per_kind",
		"",
		"some_other_unique_idx",
	} {
		err := &pgconn.PgError{Code: "23505", ConstraintName: constraint}
		if isMonitoringDatasourceConflictViolation(err) {
			t.Fatalf("expected %q NOT to map to conflict violation", constraint)
		}
	}

	// Verify Create surfaces uq_monitoring_datasources_default_per_kind 23505 without misreporting it as ErrMonitoringDatasourceConflict.
	store.mu.Lock()
	store.nextExecErr = &pgconn.PgError{Code: "23505", ConstraintName: "uq_monitoring_datasources_default_per_kind"}
	store.mu.Unlock()
	_, err = repo.Create(ctx, domain.MonitoringDatasourceWrite{
		Datasource: domain.MonitoringDatasource{
			ID: "ds-race", UID: "ds-race", Name: "Race Test",
			Kind: domain.DatasourceKindMetrics, Type: domain.DatasourceTypePrometheus,
			URL: "https://prom-race.example.com", IsDefault: false,
		},
	})
	if err == nil || errors.Is(err, domain.ErrMonitoringDatasourceConflict) {
		t.Fatalf("Create(default_per_kind 23505) error = %v, want non-conflict error", err)
	}
}

func TestSecretCache_InFlightInvalidationCancelAndPanicSafety(t *testing.T) {
	ctx := context.Background()

	t.Run("InvalidateDatasource prevents in-flight decrypt from repopulating cache", func(t *testing.T) {
		cache := newDatasourceSecretCache(4)
		started := make(chan struct{})
		release := make(chan struct{})
		var calls atomic.Int32

		decrypt := func() (domain.DatasourceAuthSecrets, error) {
			calls.Add(1)
			close(started)
			<-release
			return domain.DatasourceAuthSecrets{BearerToken: "stale-secret"}, nil
		}

		done := make(chan error, 1)
		go func() {
			_, err := cache.GetOrDecrypt(ctx, "ds-inv", "cipher-1", decrypt)
			done <- err
		}()

		<-started
		cache.InvalidateDatasource("ds-inv")
		close(release)

		if err := <-done; err != nil {
			t.Fatalf("in-flight GetOrDecrypt() error = %v", err)
		}
		if len(cache.entries) != 0 {
			t.Fatalf("expected invalidated in-flight decrypt not to populate cache, got %d entries", len(cache.entries))
		}
	})

	t.Run("Clear prevents in-flight decrypt from repopulating cache", func(t *testing.T) {
		cache := newDatasourceSecretCache(4)
		started := make(chan struct{})
		release := make(chan struct{})

		done := make(chan error, 1)
		go func() {
			_, err := cache.GetOrDecrypt(ctx, "ds-clear", "cipher-2", func() (domain.DatasourceAuthSecrets, error) {
				close(started)
				<-release
				return domain.DatasourceAuthSecrets{BearerToken: "stale-after-clear"}, nil
			})
			done <- err
		}()

		<-started
		cache.Clear()
		close(release)

		if err := <-done; err != nil {
			t.Fatalf("in-flight GetOrDecrypt() error = %v", err)
		}
		if len(cache.entries) != 0 {
			t.Fatalf("expected cleared in-flight decrypt not to populate cache, got %d entries", len(cache.entries))
		}
	})

	t.Run("canceled context on cache miss skips decryptFn", func(t *testing.T) {
		cache := newDatasourceSecretCache(4)
		canceledCtx, cancel := context.WithCancel(ctx)
		cancel()

		var called atomic.Bool
		_, err := cache.GetOrDecrypt(canceledCtx, "ds-canceled", "cipher-3", func() (domain.DatasourceAuthSecrets, error) {
			called.Store(true)
			return domain.DatasourceAuthSecrets{BearerToken: "never"}, nil
		})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("GetOrDecrypt(canceled) error = %v, want context.Canceled", err)
		}
		if called.Load() {
			t.Fatal("decryptFn was invoked despite already-canceled context")
		}
	})

	t.Run("panic in decryptFn cleans up inflight and unblocks waiters", func(t *testing.T) {
		cache := newDatasourceSecretCache(4)
		started := make(chan struct{})
		proceed := make(chan struct{})

		leaderDone := make(chan any, 1)
		go func() {
			defer func() {
				leaderDone <- recover()
			}()
			_, _ = cache.GetOrDecrypt(ctx, "ds-panic", "cipher-panic", func() (domain.DatasourceAuthSecrets, error) {
				close(started)
				<-proceed
				panic("boom")
			})
		}()

		<-started
		waiterDone := make(chan error, 1)
		go func() {
			_, err := cache.GetOrDecrypt(ctx, "ds-panic", "cipher-panic", func() (domain.DatasourceAuthSecrets, error) {
				return domain.DatasourceAuthSecrets{BearerToken: "should-not-run"}, nil
			})
			waiterDone <- err
		}()

		// Give the waiter a moment to attach to the inflight entry before triggering panic.
		time.Sleep(15 * time.Millisecond)
		close(proceed)

		if r := <-leaderDone; r != "boom" {
			t.Fatalf("leader panic = %v, want boom", r)
		}
		select {
		case err := <-waiterDone:
			if err == nil {
				t.Fatal("waiter error = nil after leader panic, want error")
			}
		case <-time.After(2 * time.Second):
			t.Fatal("waiter wedged after leader panic")
		}

		// Subsequent call must succeed cleanly (inflight entry was removed).
		got, err := cache.GetOrDecrypt(ctx, "ds-panic", "cipher-panic", func() (domain.DatasourceAuthSecrets, error) {
			return domain.DatasourceAuthSecrets{BearerToken: "recovered"}, nil
		})
		if err != nil || got.BearerToken != "recovered" {
			t.Fatalf("post-panic GetOrDecrypt = (%+v, %v), want recovered", got, err)
		}
	})
}

func TestMonitoringDatasourcesMigration000032(t *testing.T) {
	if got := SupportedSchemaVersion(); got < 32 {
		t.Fatalf("SupportedSchemaVersion() = %d, want >= 32", got)
	}

	upBytes, err := migrationsFS.ReadFile("migrations/000032_monitoring_datasources.up.sql")
	if err != nil {
		t.Fatalf("reading embedded 000032 up migration: %v", err)
	}
	upSQL := string(upBytes)
	for _, needle := range []string{
		"CREATE TABLE IF NOT EXISTS monitoring_datasources",
		"uq_monitoring_datasources_default_per_kind",
		"encrypted_secret",
	} {
		if !strings.Contains(upSQL, needle) {
			t.Fatalf("000032 up SQL missing %q", needle)
		}
	}

	downBytes, err := migrationsFS.ReadFile("migrations/000032_monitoring_datasources.down.sql")
	if err != nil {
		t.Fatalf("reading embedded 000032 down migration: %v", err)
	}
	downSQL := string(downBytes)
	if !strings.Contains(downSQL, "DROP TABLE IF EXISTS monitoring_datasources") {
		t.Fatalf("000032 down SQL missing DROP TABLE IF EXISTS monitoring_datasources: %s", downSQL)
	}
}
