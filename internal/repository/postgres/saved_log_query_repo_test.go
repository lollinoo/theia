package postgres

// This file exercises SavedLogQueryRepo SQL queries, arguments, scans, and migration 000031.

import (
	"context"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/lollinoo/theia/internal/domain"
)

var stubSavedLogQueryColumns = []string{
	"id", "name", "description", "filters_json", "created_by",
	"username", "is_shared", "created_at", "updated_at",
}

func TestSavedLogQueryRepoListVisibleAndListForUser(t *testing.T) {
	now := time.Date(2026, 12, 31, 3, 0, 0, 0, time.UTC)
	handler := &stubSQLHandler{
		query: func(_ string, _ []driver.Value) (stubSQLRowsData, error) {
			return stubSQLRowsData{
				columns: stubSavedLogQueryColumns,
				values: [][]driver.Value{
					{"q-shared", "RouterOS Errors", "shared preset", []byte(`{"severities":["error"]}`), "user-1", "alice", true, now, now.Add(time.Minute)},
					{"q-personal", "Null Filters", "personal", []byte("null"), nil, "", false, now, now},
				},
			}, nil
		},
	}
	repo := NewSavedLogQueryRepo(newStubSQLDB(t, handler))
	ctx := context.Background()

	items, err := repo.ListVisible(ctx, "  user-1  ")
	if err != nil {
		t.Fatalf("ListVisible() error = %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("len(items) = %d, want 2", len(items))
	}
	call, ok := findRecordedCall(handler.calls, "FROM monitoring_saved_log_queries q")
	if !ok {
		t.Fatal("missing ListVisible SELECT")
	}
	for _, want := range []string{
		"LEFT JOIN users u ON u.id = q.created_by",
		"WHERE q.is_shared = TRUE OR (q.created_by IS NOT NULL AND q.created_by = $1)",
		"ORDER BY q.is_shared DESC, q.updated_at DESC",
	} {
		if !strings.Contains(call.query, want) {
			t.Fatalf("ListVisible SQL missing %q: %s", want, call.query)
		}
	}
	if countMaxPlaceholder(call.query) != len(call.args) || call.args[0] != "user-1" {
		t.Fatalf("ListVisible placeholders/args mismatch: query=%s args=%#v", call.query, call.args)
	}

	if items[0].ID != "q-shared" || !items[0].IsShared || items[0].CreatedBy == nil || *items[0].CreatedBy != "user-1" || items[0].CreatedByUsername != "alice" {
		t.Fatalf("items[0] = %+v", items[0])
	}
	if string(items[0].FiltersJSON) != `{"severities":["error"]}` {
		t.Fatalf("items[0].FiltersJSON = %s", string(items[0].FiltersJSON))
	}
	if items[1].ID != "q-personal" || items[1].IsShared || items[1].CreatedBy != nil || items[1].CreatedByUsername != "" {
		t.Fatalf("items[1] = %+v", items[1])
	}
	if string(items[1].FiltersJSON) != "{}" {
		t.Fatalf("items[1].FiltersJSON = %s, want {}", string(items[1].FiltersJSON))
	}

	// ListForUser must execute the same visible query.
	handler.calls = nil
	aliased, err := repo.ListForUser(ctx, "user-1")
	if err != nil {
		t.Fatalf("ListForUser() error = %v", err)
	}
	if len(aliased) != 2 {
		t.Fatalf("ListForUser len = %d, want 2", len(aliased))
	}
	if _, ok := findRecordedCall(handler.calls, "ORDER BY q.is_shared DESC, q.updated_at DESC"); !ok {
		t.Fatal("ListForUser did not execute ListVisible SQL")
	}
}

func TestSavedLogQueryRepoListVisibleEmpty(t *testing.T) {
	repo := NewSavedLogQueryRepo(newStubSQLDB(t, &stubSQLHandler{
		query: func(_ string, _ []driver.Value) (stubSQLRowsData, error) {
			return stubSQLRowsData{columns: stubSavedLogQueryColumns}, nil
		},
	}))
	items, err := repo.ListVisible(context.Background(), "user-empty")
	if err != nil {
		t.Fatalf("ListVisible() error = %v", err)
	}
	if items == nil || len(items) != 0 {
		t.Fatalf("items = %#v, want non-nil empty slice", items)
	}
}

func TestSavedLogQueryRepoGetByID(t *testing.T) {
	now := time.Date(2026, 12, 31, 3, 10, 0, 0, time.UTC)
	t.Run("found", func(t *testing.T) {
		handler := &stubSQLHandler{
			query: func(_ string, _ []driver.Value) (stubSQLRowsData, error) {
				return stubSQLRowsData{
					columns: stubSavedLogQueryColumns,
					values:  [][]driver.Value{{"q-1", "BGP Flaps", "desc", []byte(`{"topics":["bgp"]}`), "u-1", "bob", true, now, now}},
				}, nil
			},
		}
		repo := NewSavedLogQueryRepo(newStubSQLDB(t, handler))
		got, err := repo.GetByID(context.Background(), "  q-1  ")
		if err != nil {
			t.Fatalf("GetByID() error = %v", err)
		}
		if got.ID != "q-1" || got.Name != "BGP Flaps" || got.CreatedByUsername != "bob" || !got.IsShared {
			t.Fatalf("got = %+v", got)
		}
		call, ok := findRecordedCall(handler.calls, "WHERE q.id = $1")
		if !ok || countMaxPlaceholder(call.query) != len(call.args) || call.args[0] != "q-1" {
			t.Fatalf("GetByID SQL/args mismatch: %+v", call)
		}
	})

	t.Run("not found", func(t *testing.T) {
		repo := NewSavedLogQueryRepo(newStubSQLDB(t, &stubSQLHandler{
			query: func(_ string, _ []driver.Value) (stubSQLRowsData, error) {
				return stubSQLRowsData{columns: stubSavedLogQueryColumns}, nil
			},
		}))
		_, err := repo.GetByID(context.Background(), "missing")
		if !errors.Is(err, domain.ErrSavedLogQueryNotFound) {
			t.Fatalf("GetByID() error = %v, want ErrSavedLogQueryNotFound", err)
		}
	})
}

func TestSavedLogQueryRepoCountPersonalByUser(t *testing.T) {
	handler := &stubSQLHandler{
		query: func(_ string, _ []driver.Value) (stubSQLRowsData, error) {
			return stubSQLRowsData{
				columns: []string{"count"},
				values:  [][]driver.Value{{int64(7)}},
			}, nil
		},
	}
	repo := NewSavedLogQueryRepo(newStubSQLDB(t, handler))
	count, err := repo.CountPersonalByUser(context.Background(), "  user-42 ")
	if err != nil {
		t.Fatalf("CountPersonalByUser() error = %v", err)
	}
	if count != 7 {
		t.Fatalf("count = %d, want 7", count)
	}
	call, ok := findRecordedCall(handler.calls, "SELECT COUNT(*)")
	if !ok {
		t.Fatal("missing COUNT query")
	}
	if !strings.Contains(call.query, "WHERE created_by = $1 AND is_shared = FALSE") {
		t.Fatalf("unexpected SQL: %s", call.query)
	}
	if countMaxPlaceholder(call.query) != len(call.args) || call.args[0] != "user-42" {
		t.Fatalf("args mismatch: %#v", call.args)
	}
}

func TestSavedLogQueryRepoCreate(t *testing.T) {
	handler := &stubSQLHandler{}
	repo := NewSavedLogQueryRepo(newStubSQLDB(t, handler))
	ctx := context.Background()

	if err := repo.Create(ctx, nil); err == nil {
		t.Fatal("Create(nil) error = nil, want error")
	}

	creator := "  user-99  "
	query := &domain.SavedLogQuery{
		Name:        "Critical Auth",
		Description: "failed logins",
		FiltersJSON: nil,
		CreatedBy:   &creator,
		IsShared:    true,
	}
	if err := repo.Create(ctx, query); err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if query.ID == "" {
		t.Fatal("Create() did not assign ID")
	}
	if string(query.FiltersJSON) != "{}" {
		t.Fatalf("FiltersJSON = %s, want {}", string(query.FiltersJSON))
	}
	if query.CreatedAt.IsZero() || query.UpdatedAt.IsZero() {
		t.Fatalf("timestamps not initialized: %+v", query)
	}
	call, ok := findRecordedCall(handler.calls, "INSERT INTO monitoring_saved_log_queries")
	if !ok {
		t.Fatal("missing INSERT INTO monitoring_saved_log_queries")
	}
	if got := countMaxPlaceholder(call.query); got != 8 || got != len(call.args) {
		t.Fatalf("INSERT placeholders=%d args=%d", got, len(call.args))
	}
	if !strings.Contains(call.query, "$4::jsonb") {
		t.Fatalf("INSERT missing ::jsonb cast: %s", call.query)
	}
	if call.args[0] != query.ID || call.args[1] != "Critical Auth" || call.args[2] != "failed logins" || call.args[3] != "{}" || call.args[4] != "user-99" || call.args[5] != true {
		t.Fatalf("INSERT args mismatch: %#v", call.args)
	}

	// Blank CreatedBy should bind as SQL NULL.
	handler.calls = nil
	blank := "   "
	if err := repo.Create(ctx, &domain.SavedLogQuery{Name: "System", CreatedBy: &blank, FiltersJSON: json.RawMessage(`{"topics":["system"]}`)}); err != nil {
		t.Fatalf("Create(blank created_by) error = %v", err)
	}
	call, ok = findRecordedCall(handler.calls, "INSERT INTO monitoring_saved_log_queries")
	if !ok || call.args[4] != nil || call.args[3] != `{"topics":["system"]}` {
		t.Fatalf("blank CreatedBy INSERT args = %#v", call.args)
	}
}

func TestSavedLogQueryRepoUpdate(t *testing.T) {
	ctx := context.Background()
	t.Run("updates existing row", func(t *testing.T) {
		handler := &stubSQLHandler{
			exec: func(_ string, _ []driver.Value) (int64, error) { return 1, nil },
		}
		repo := NewSavedLogQueryRepo(newStubSQLDB(t, handler))
		if err := repo.Update(ctx, nil); err == nil {
			t.Fatal("Update(nil) error = nil, want error")
		}
		query := &domain.SavedLogQuery{
			ID:          "  q-1  ",
			Name:        "Renamed",
			Description: "updated",
			FiltersJSON: json.RawMessage(" "),
			IsShared:    false,
		}
		if err := repo.Update(ctx, query); err != nil {
			t.Fatalf("Update() error = %v", err)
		}
		if string(query.FiltersJSON) != "{}" {
			t.Fatalf("FiltersJSON = %s, want {}", string(query.FiltersJSON))
		}
		call, ok := findRecordedCall(handler.calls, "UPDATE monitoring_saved_log_queries")
		if !ok {
			t.Fatal("missing UPDATE SQL")
		}
		if got := countMaxPlaceholder(call.query); got != 6 || got != len(call.args) {
			t.Fatalf("UPDATE placeholders=%d args=%d", got, len(call.args))
		}
		if !strings.Contains(call.query, "filters_json = $3::jsonb") {
			t.Fatalf("UPDATE missing ::jsonb cast: %s", call.query)
		}
		if call.args[0] != "Renamed" || call.args[1] != "updated" || call.args[2] != "{}" || call.args[3] != false || call.args[5] != "q-1" {
			t.Fatalf("UPDATE args mismatch: %#v", call.args)
		}
	})

	t.Run("missing row returns ErrSavedLogQueryNotFound", func(t *testing.T) {
		repo := NewSavedLogQueryRepo(newStubSQLDB(t, &stubSQLHandler{
			exec: func(_ string, _ []driver.Value) (int64, error) { return 0, nil },
		}))
		err := repo.Update(ctx, &domain.SavedLogQuery{ID: "missing", Name: "X"})
		if !errors.Is(err, domain.ErrSavedLogQueryNotFound) {
			t.Fatalf("Update() error = %v, want ErrSavedLogQueryNotFound", err)
		}
	})
}

func TestSavedLogQueryRepoDelete(t *testing.T) {
	ctx := context.Background()
	t.Run("deletes existing row", func(t *testing.T) {
		handler := &stubSQLHandler{
			exec: func(_ string, _ []driver.Value) (int64, error) { return 1, nil },
		}
		repo := NewSavedLogQueryRepo(newStubSQLDB(t, handler))
		if err := repo.Delete(ctx, "  q-del  "); err != nil {
			t.Fatalf("Delete() error = %v", err)
		}
		call, ok := findRecordedCall(handler.calls, "DELETE FROM monitoring_saved_log_queries")
		if !ok || countMaxPlaceholder(call.query) != len(call.args) || call.args[0] != "q-del" {
			t.Fatalf("Delete SQL/args mismatch: %+v", call)
		}
	})

	t.Run("missing row returns ErrSavedLogQueryNotFound", func(t *testing.T) {
		repo := NewSavedLogQueryRepo(newStubSQLDB(t, &stubSQLHandler{
			exec: func(_ string, _ []driver.Value) (int64, error) { return 0, nil },
		}))
		err := repo.Delete(ctx, "missing")
		if !errors.Is(err, domain.ErrSavedLogQueryNotFound) {
			t.Fatalf("Delete() error = %v, want ErrSavedLogQueryNotFound", err)
		}
	})
}

func TestMigration000031MonitoringRBACAndLogs(t *testing.T) {
	if got := SupportedSchemaVersion(); got < 31 {
		t.Fatalf("SupportedSchemaVersion() = %d, want >= 31", got)
	}

	upBytes, err := migrationsFS.ReadFile("migrations/000031_monitoring_rbac_and_logs.up.sql")
	if err != nil {
		t.Fatalf("read 000031 up migration: %v", err)
	}
	upSQL := string(upBytes)
	for _, want := range []string{
		"'monitoring:read'",
		"'logs:read'",
		"'dashboards:write'",
		"'alerts:manage'",
		"'datasources:manage'",
		"'monitoring:system:read'",
		"ON CONFLICT (key) DO NOTHING;",
		"ON CONFLICT (role_id, permission_id) DO NOTHING;",
		"('super_admin', 'monitoring:system:read')",
		"('admin',       'monitoring:system:read')",
		"('manager',     'alerts:manage')",
		"('user',        'monitoring:read')",
		"('user',        'logs:read')",
		"('viewer',      'monitoring:read')",
		"('viewer',      'logs:read')",
		"CREATE TABLE IF NOT EXISTS monitoring_saved_log_queries",
		"id TEXT PRIMARY KEY",
		"filters_json JSONB NOT NULL DEFAULT '{}'::jsonb",
		"created_by TEXT NULL REFERENCES users(id) ON DELETE SET NULL",
		"idx_monitoring_saved_log_queries_created_by",
		"idx_monitoring_saved_log_queries_shared_updated",
	} {
		if !strings.Contains(upSQL, want) {
			t.Fatalf("000031 up migration missing %q", want)
		}
	}

	// Verify manager/user/viewer are not granted elevated ADR-0007 permissions in migration 000031.
	for _, forbidden := range []string{
		"('manager',     'datasources:manage')",
		"('manager',     'monitoring:system:read')",
		"('user',        'dashboards:write')",
		"('user',        'alerts:manage')",
		"('user',        'datasources:manage')",
		"('user',        'monitoring:system:read')",
		"('viewer',      'dashboards:write')",
		"('viewer',      'alerts:manage')",
		"('viewer',      'datasources:manage')",
		"('viewer',      'monitoring:system:read')",
	} {
		if strings.Contains(upSQL, forbidden) {
			t.Fatalf("000031 up migration unexpectedly contains %q", forbidden)
		}
	}

	downBytes, err := migrationsFS.ReadFile("migrations/000031_monitoring_rbac_and_logs.down.sql")
	if err != nil {
		t.Fatalf("read 000031 down migration: %v", err)
	}
	downSQL := string(downBytes)
	for _, want := range []string{
		"DROP TABLE IF EXISTS monitoring_saved_log_queries;",
		"DELETE FROM permissions",
		"'monitoring:read'",
		"'logs:read'",
		"'dashboards:write'",
		"'alerts:manage'",
		"'datasources:manage'",
		"'monitoring:system:read'",
	} {
		if !strings.Contains(downSQL, want) {
			t.Fatalf("000031 down migration missing %q", want)
		}
	}
}
