package postgres

// This file tests MonitoringDashboardRepo CRUD, filtering, permission scoping,
// built-in protection, advisory-locked preset sync, and migration 000033 using an
// in-memory database/sql/driver fake matching the repository SQL contracts.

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
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/lollinoo/theia/internal/domain"
)

var stubDashboardSummaryColumns = []string{
	"id", "uid", "title", "description", "folder", "tags_json",
	"is_builtin", "builtin_version", "required_permission", "schema_version",
	"panel_count",
	"created_by", "created_by_username",
	"updated_by", "updated_by_username",
	"created_at", "updated_at",
}

var stubDashboardFullColumns = []string{
	"id", "uid", "title", "description", "folder", "tags_json",
	"is_builtin", "builtin_version", "required_permission", "schema_version",
	"spec_json",
	"created_by", "created_by_username",
	"updated_by", "updated_by_username",
	"created_at", "updated_at",
}

type dashMemRow struct {
	id                 string
	uid                string
	title              string
	description        string
	folder             string
	tagsJSON           []byte
	isBuiltin          bool
	builtinVersion     int64
	requiredPermission string
	schemaVersion      int64
	specJSON           []byte
	createdBy          any
	createdByUsername  string
	updatedBy          any
	updatedByUsername  string
	createdAt          time.Time
	updatedAt          time.Time
}

func (r *dashMemRow) panelCount() int64 {
	var spec domain.DashboardSpec
	if err := json.Unmarshal(r.specJSON, &spec); err != nil {
		return 0
	}
	var count int64
	for _, p := range spec.Panels {
		if p.Type != domain.DashboardPanelTypeRow {
			count++
		}
	}
	return count
}

func (r *dashMemRow) toSummaryValues() []driver.Value {
	return []driver.Value{
		r.id, r.uid, r.title, r.description, r.folder, append([]byte(nil), r.tagsJSON...),
		r.isBuiltin, r.builtinVersion, r.requiredPermission, r.schemaVersion,
		r.panelCount(),
		r.createdBy, r.createdByUsername,
		r.updatedBy, r.updatedByUsername,
		r.createdAt, r.updatedAt,
	}
}

func (r *dashMemRow) toFullValues() []driver.Value {
	return []driver.Value{
		r.id, r.uid, r.title, r.description, r.folder, append([]byte(nil), r.tagsJSON...),
		r.isBuiltin, r.builtinVersion, r.requiredPermission, r.schemaVersion,
		append([]byte(nil), r.specJSON...),
		r.createdBy, r.createdByUsername,
		r.updatedBy, r.updatedByUsername,
		r.createdAt, r.updatedAt,
	}
}

type dashMemStore struct {
	mu            sync.Mutex
	rows          map[string]*dashMemRow
	queryCalls    []recordedSQLCall
	execCalls     []recordedSQLCall
	events        []string
	advisoryLocks []string
	usernames     map[string]string
}

func newDashMemStore(t *testing.T) (*dashMemStore, *MonitoringDashboardRepo) {
	t.Helper()
	store := &dashMemStore{
		rows: make(map[string]*dashMemRow),
		usernames: map[string]string{
			"user-1": "alice",
			"user-2": "bob",
		},
	}
	handler := &stubSQLHandler{
		query: store.handleQuery,
		exec:  store.handleExec,
	}
	db := newStubSQLDB(t, handler)
	return store, NewMonitoringDashboardRepo(db)
}

func (s *dashMemStore) resetEvents() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.events = nil
	s.advisoryLocks = nil
}

func (s *dashMemStore) put(r dashMemRow) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := r
	if cp.tagsJSON == nil {
		cp.tagsJSON = []byte("[]")
	}
	if cp.specJSON == nil {
		cp.specJSON = []byte(`{"time_range":{"from":"now-1h","to":"now"},"timezone":"browser","variables":[],"panels":[]}`)
	}
	if cp.schemaVersion == 0 {
		cp.schemaVersion = domain.DashboardCurrentSchemaVersion
	}
	if cp.createdAt.IsZero() {
		cp.createdAt = time.Date(2026, 12, 31, 5, 0, 0, 0, time.UTC)
	}
	if cp.updatedAt.IsZero() {
		cp.updatedAt = cp.createdAt
	}
	if id, ok := cp.createdBy.(string); ok {
		cp.createdByUsername = s.usernames[id]
	}
	if id, ok := cp.updatedBy.(string); ok {
		cp.updatedByUsername = s.usernames[id]
	}
	s.rows[cp.id] = &cp
}

func (s *dashMemStore) get(id string) (dashMemRow, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.rows[id]
	if !ok {
		return dashMemRow{}, false
	}
	cp := *r
	cp.tagsJSON = append([]byte(nil), r.tagsJSON...)
	cp.specJSON = append([]byte(nil), r.specJSON...)
	return cp, true
}

func (s *dashMemStore) getByUID(uid string) (dashMemRow, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range s.rows {
		if r.uid == uid {
			cp := *r
			cp.tagsJSON = append([]byte(nil), r.tagsJSON...)
			cp.specJSON = append([]byte(nil), r.specJSON...)
			return cp, true
		}
	}
	return dashMemRow{}, false
}

func (s *dashMemStore) handleQuery(query string, args []driver.Value) (stubSQLRowsData, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.queryCalls = append(s.queryCalls, recordedSQLCall{query: query, args: append([]driver.Value(nil), args...)})

	norm := strings.Join(strings.Fields(query), " ")
	s.events = append(s.events, "Q:"+norm)

	if max := countMaxPlaceholder(norm); max != len(args) {
		return stubSQLRowsData{}, fmt.Errorf("query placeholder mismatch: max=%d args=%d query=%s", max, len(args), norm)
	}

	switch {
	case norm == "SELECT is_builtin, uid FROM monitoring_dashboards WHERE id = $1":
		r, ok := s.rows[args[0].(string)]
		if !ok {
			return stubSQLRowsData{columns: []string{"is_builtin", "uid"}}, nil
		}
		return stubSQLRowsData{
			columns: []string{"is_builtin", "uid"},
			values:  [][]driver.Value{{r.isBuiltin, r.uid}},
		}, nil

	case norm == "SELECT is_builtin FROM monitoring_dashboards WHERE id = $1":
		r, ok := s.rows[args[0].(string)]
		if !ok {
			return stubSQLRowsData{columns: []string{"is_builtin"}}, nil
		}
		return stubSQLRowsData{
			columns: []string{"is_builtin"},
			values:  [][]driver.Value{{r.isBuiltin}},
		}, nil

	case strings.HasPrefix(norm, "SELECT DISTINCT d.folder FROM monitoring_dashboards d"):
		allowedPerms := parseAllowedPermsFromSQL(norm, args)
		seen := make(map[string]struct{})
		for _, r := range s.rows {
			if !dashboardRowPermitted(r.requiredPermission, allowedPerms) {
				continue
			}
			if r.folder != "" {
				seen[r.folder] = struct{}{}
			}
		}
		folders := make([]string, 0, len(seen))
		for f := range seen {
			folders = append(folders, f)
		}
		sort.Strings(folders)
		vals := make([][]driver.Value, 0, len(folders))
		for _, f := range folders {
			vals = append(vals, []driver.Value{f})
		}
		return stubSQLRowsData{columns: []string{"folder"}, values: vals}, nil

	case strings.Contains(norm, "WHERE d.id = $1"):
		r, ok := s.rows[args[0].(string)]
		if !ok {
			return stubSQLRowsData{columns: stubDashboardFullColumns}, nil
		}
		return stubSQLRowsData{columns: stubDashboardFullColumns, values: [][]driver.Value{r.toFullValues()}}, nil

	case strings.Contains(norm, "WHERE d.uid = $1"):
		uid := args[0].(string)
		for _, r := range s.rows {
			if r.uid == uid {
				return stubSQLRowsData{columns: stubDashboardFullColumns, values: [][]driver.Value{r.toFullValues()}}, nil
			}
		}
		return stubSQLRowsData{columns: stubDashboardFullColumns}, nil

	case strings.Contains(norm, "AS panel_count"):
		filter, err := parseListFiltersFromSQL(norm, args)
		if err != nil {
			return stubSQLRowsData{}, err
		}
		var list []*dashMemRow
		for _, r := range s.rows {
			if !dashboardRowMatchesFilter(r, filter) {
				continue
			}
			list = append(list, r)
		}
		sort.Slice(list, func(i, j int) bool {
			a, b := list[i], list[j]
			if a.isBuiltin != b.isBuiltin {
				return a.isBuiltin
			}
			if a.folder != b.folder {
				return a.folder < b.folder
			}
			if a.title != b.title {
				return a.title < b.title
			}
			return a.id < b.id
		})
		vals := make([][]driver.Value, 0, len(list))
		for _, r := range list {
			vals = append(vals, r.toSummaryValues())
		}
		return stubSQLRowsData{columns: stubDashboardSummaryColumns, values: vals}, nil

	default:
		return stubSQLRowsData{}, fmt.Errorf("unexpected query in dashMemStore: %s", norm)
	}
}

func (s *dashMemStore) handleExec(query string, args []driver.Value) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.execCalls = append(s.execCalls, recordedSQLCall{query: query, args: append([]driver.Value(nil), args...)})

	norm := strings.Join(strings.Fields(query), " ")
	s.events = append(s.events, "E:"+norm)

	if max := countMaxPlaceholder(norm); max != len(args) {
		return 0, fmt.Errorf("exec placeholder mismatch: max=%d args=%d query=%s", max, len(args), norm)
	}

	switch {
	case norm == "SELECT pg_advisory_xact_lock(hashtext($1))":
		key := args[0].(string)
		s.advisoryLocks = append(s.advisoryLocks, key)
		return 0, nil

	case strings.Contains(norm, "ON CONFLICT (uid) DO UPDATE SET"):
		if !strings.Contains(norm, "WHERE monitoring_dashboards.is_builtin = TRUE AND monitoring_dashboards.builtin_version < EXCLUDED.builtin_version") {
			return 0, fmt.Errorf("sync builtin upsert missing version/builtin guard: %s", norm)
		}
		uid := args[1].(string)
		incomingVer := args[6].(int64)
		for _, existing := range s.rows {
			if existing.uid == uid {
				if existing.isBuiltin && existing.builtinVersion < incomingVer {
					existing.title = args[2].(string)
					existing.description = args[3].(string)
					existing.folder = args[4].(string)
					existing.tagsJSON = []byte(args[5].(string))
					existing.builtinVersion = incomingVer
					existing.requiredPermission = args[7].(string)
					existing.schemaVersion = args[8].(int64)
					existing.specJSON = []byte(args[9].(string))
					existing.updatedAt = args[11].(time.Time)
					return 1, nil
				}
				return 0, nil
			}
		}
		id := args[0].(string)
		s.rows[id] = &dashMemRow{
			id:                 id,
			uid:                uid,
			title:              args[2].(string),
			description:        args[3].(string),
			folder:             args[4].(string),
			tagsJSON:           []byte(args[5].(string)),
			isBuiltin:          true,
			builtinVersion:     incomingVer,
			requiredPermission: args[7].(string),
			schemaVersion:      args[8].(int64),
			specJSON:           []byte(args[9].(string)),
			createdAt:          args[10].(time.Time),
			updatedAt:          args[11].(time.Time),
		}
		return 1, nil

	case strings.HasPrefix(norm, "INSERT INTO monitoring_dashboards"):
		id := args[0].(string)
		uid := args[1].(string)
		for _, existing := range s.rows {
			if existing.uid == uid {
				return 0, &pgconn.PgError{Code: "23505", ConstraintName: "monitoring_dashboards_uid_key"}
			}
			if existing.id == id {
				return 0, &pgconn.PgError{Code: "23505", ConstraintName: "monitoring_dashboards_pkey"}
			}
		}
		row := &dashMemRow{
			id:                 id,
			uid:                uid,
			title:              args[2].(string),
			description:        args[3].(string),
			folder:             args[4].(string),
			tagsJSON:           []byte(args[5].(string)),
			isBuiltin:          false,
			builtinVersion:     0,
			requiredPermission: args[6].(string),
			schemaVersion:      args[7].(int64),
			specJSON:           []byte(args[8].(string)),
			createdBy:          args[9],
			updatedBy:          args[10],
			createdAt:          args[11].(time.Time),
			updatedAt:          args[12].(time.Time),
		}
		if uidStr, ok := row.createdBy.(string); ok {
			row.createdByUsername = s.usernames[uidStr]
		}
		if uidStr, ok := row.updatedBy.(string); ok {
			row.updatedByUsername = s.usernames[uidStr]
		}
		s.rows[row.id] = row
		return 1, nil

	case strings.HasPrefix(norm, "UPDATE monitoring_dashboards SET uid = $1"):
		id := args[10].(string)
		uid := args[0].(string)
		existing, ok := s.rows[id]
		if !ok || existing.isBuiltin {
			return 0, nil
		}
		for otherID, other := range s.rows {
			if otherID != id && other.uid == uid {
				return 0, &pgconn.PgError{Code: "23505", ConstraintName: "monitoring_dashboards_uid_key"}
			}
		}
		existing.uid = uid
		existing.title = args[1].(string)
		existing.description = args[2].(string)
		existing.folder = args[3].(string)
		existing.tagsJSON = []byte(args[4].(string))
		existing.requiredPermission = args[5].(string)
		existing.schemaVersion = args[6].(int64)
		existing.specJSON = []byte(args[7].(string))
		existing.updatedBy = args[8]
		existing.updatedAt = args[9].(time.Time)
		if uidStr, ok := existing.updatedBy.(string); ok {
			existing.updatedByUsername = s.usernames[uidStr]
		} else {
			existing.updatedByUsername = ""
		}
		return 1, nil

	case norm == "DELETE FROM monitoring_dashboards WHERE id = $1 AND is_builtin = FALSE":
		id := args[0].(string)
		existing, ok := s.rows[id]
		if !ok || existing.isBuiltin {
			return 0, nil
		}
		delete(s.rows, id)
		return 1, nil

	default:
		return 0, fmt.Errorf("unexpected exec in dashMemStore: %s", norm)
	}
}

type parsedDashListFilter struct {
	restrictPerms bool
	allowedPerms  map[string]bool
	folder        string
	tag           string
	searchLike    string
	hasIsBuiltin  bool
	isBuiltin     bool
}

func parseAllowedPermsFromSQL(norm string, args []driver.Value) map[string]bool {
	if strings.Contains(norm, "d.required_permission IN (") {
		perms := make(map[string]bool, len(args))
		for _, a := range args {
			perms[a.(string)] = true
		}
		return perms
	}
	if strings.Contains(norm, "d.required_permission = ''") {
		return map[string]bool{}
	}
	return nil
}

func parseListFiltersFromSQL(norm string, args []driver.Value) (parsedDashListFilter, error) {
	var f parsedDashListFilter
	idx := 0
	if strings.Contains(norm, "d.required_permission IN (") {
		f.restrictPerms = true
		f.allowedPerms = make(map[string]bool)
		start := strings.Index(norm, "d.required_permission IN (") + len("d.required_permission IN (")
		end := strings.Index(norm[start:], ")")
		count := strings.Count(norm[start:start+end], "$")
		for i := 0; i < count; i++ {
			f.allowedPerms[args[idx].(string)] = true
			idx++
		}
	} else if strings.Contains(norm, "d.required_permission = ''") {
		f.restrictPerms = true
		f.allowedPerms = map[string]bool{}
	}
	if strings.Contains(norm, "d.folder = $") {
		f.folder = args[idx].(string)
		idx++
	}
	if strings.Contains(norm, "d.tags_json @> $") {
		var tags []string
		if err := json.Unmarshal([]byte(args[idx].(string)), &tags); err != nil {
			return f, err
		}
		if len(tags) > 0 {
			f.tag = tags[0]
		}
		idx++
	}
	if strings.Contains(norm, "d.title ILIKE $") {
		f.searchLike = args[idx].(string)
		idx += 3
	}
	if strings.Contains(norm, "d.is_builtin = $") {
		f.hasIsBuiltin = true
		f.isBuiltin = args[idx].(bool)
		idx++
	}
	if idx != len(args) {
		return f, fmt.Errorf("parsed %d filter args, got %d in SQL: %s", idx, len(args), norm)
	}
	return f, nil
}

func dashboardRowPermitted(reqPerm string, allowed map[string]bool) bool {
	if allowed == nil || reqPerm == "" {
		return true
	}
	return allowed[reqPerm]
}

func dashboardRowMatchesFilter(r *dashMemRow, f parsedDashListFilter) bool {
	if f.restrictPerms && !dashboardRowPermitted(r.requiredPermission, f.allowedPerms) {
		return false
	}
	if f.folder != "" && r.folder != f.folder {
		return false
	}
	if f.tag != "" {
		var tags []string
		_ = json.Unmarshal(r.tagsJSON, &tags)
		found := false
		for _, tag := range tags {
			if tag == f.tag {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	if f.searchLike != "" {
		if !matchEscapedILIKE(r.title, f.searchLike) &&
			!matchEscapedILIKE(r.description, f.searchLike) &&
			!matchEscapedILIKE(r.uid, f.searchLike) {
			return false
		}
	}
	if f.hasIsBuiltin && r.isBuiltin != f.isBuiltin {
		return false
	}
	return true
}

func matchEscapedILIKE(haystack, pattern string) bool {
	if !strings.HasPrefix(pattern, "%") || !strings.HasSuffix(pattern, "%") {
		return false
	}
	inner := pattern[1 : len(pattern)-1]
	var literal strings.Builder
	escaped := false
	for i := 0; i < len(inner); i++ {
		ch := inner[i]
		if escaped {
			literal.WriteByte(ch)
			escaped = false
			continue
		}
		if ch == '\\' {
			escaped = true
			continue
		}
		literal.WriteByte(ch)
	}
	return strings.Contains(strings.ToLower(haystack), strings.ToLower(literal.String()))
}

func validTestDashboardSpec(panels ...domain.DashboardPanel) domain.DashboardSpec {
	if len(panels) == 0 {
		panels = []domain.DashboardPanel{
			{
				ID:      "p-1",
				Type:    domain.DashboardPanelTypeStat,
				Title:   "Devices Up",
				GridPos: domain.PanelGridPos{X: 0, Y: 0, W: 6, H: 4},
				Targets: []domain.PanelTarget{{RefID: "A", Kind: domain.PanelTargetKindMetrics, Expr: "sum(theia_device_up)"}},
			},
		}
	}
	return domain.DashboardSpec{
		TimeRange: domain.DashboardTimeRange{From: "now-1h", To: "now"},
		Timezone:  "browser",
		Variables: []domain.DashboardVariable{},
		Panels:    panels,
	}
}

func TestMonitoringDashboardsMigration000033(t *testing.T) {
	if got := SupportedSchemaVersion(); got < 33 {
		t.Fatalf("SupportedSchemaVersion() = %d, want >= 33", got)
	}

	upBytes, err := migrationsFS.ReadFile("migrations/000033_monitoring_dashboards.up.sql")
	if err != nil {
		t.Fatalf("reading embedded 000033 up migration: %v", err)
	}
	upSQL := string(upBytes)
	for _, needle := range []string{
		"CREATE TABLE IF NOT EXISTS monitoring_dashboards",
		"tags_json JSONB",
		"spec_json JSONB",
		"required_permission TEXT",
		"chk_monitoring_dashboards_builtin_uid",
		"idx_monitoring_dashboards_list",
		"idx_monitoring_dashboards_folder",
		"idx_monitoring_dashboards_tags_gin",
		"USING GIN (tags_json)",
	} {
		if !strings.Contains(upSQL, needle) {
			t.Fatalf("000033 up SQL missing %q", needle)
		}
	}

	downBytes, err := migrationsFS.ReadFile("migrations/000033_monitoring_dashboards.down.sql")
	if err != nil {
		t.Fatalf("reading embedded 000033 down migration: %v", err)
	}
	downSQL := string(downBytes)
	if !strings.Contains(downSQL, "DROP TABLE IF EXISTS monitoring_dashboards") {
		t.Fatalf("000033 down SQL missing DROP TABLE IF EXISTS monitoring_dashboards: %s", downSQL)
	}
}

func TestMonitoringDashboardRepo_ListFiltersAndVisibleFolders(t *testing.T) {
	store, repo := newDashMemStore(t)
	ctx := context.Background()

	specWithRow, _ := json.Marshal(validTestDashboardSpec(
		domain.DashboardPanel{ID: "row-1", Type: domain.DashboardPanelTypeRow, Title: "Overview", GridPos: domain.PanelGridPos{X: 0, Y: 0, W: 24, H: 1}},
		domain.DashboardPanel{ID: "p-1", Type: domain.DashboardPanelTypeStat, Title: "Up", GridPos: domain.PanelGridPos{X: 0, Y: 1, W: 6, H: 4}, Targets: []domain.PanelTarget{{RefID: "A", Kind: domain.PanelTargetKindMetrics, Expr: "up"}}},
		domain.DashboardPanel{ID: "p-2", Type: domain.DashboardPanelTypeStat, Title: "Down", GridPos: domain.PanelGridPos{X: 6, Y: 1, W: 6, H: 4}, Targets: []domain.PanelTarget{{RefID: "A", Kind: domain.PanelTargetKindMetrics, Expr: "1-up"}}},
	))

	store.put(dashMemRow{
		id: "builtin-fleet-overview", uid: "builtin-fleet-overview", title: "Fleet Overview",
		description: "ISP core & area rollups", folder: "Fleet", tagsJSON: []byte(`["fleet","mikrotik"]`),
		isBuiltin: true, builtinVersion: 1, specJSON: specWithRow,
	})
	store.put(dashMemRow{
		id: "builtin-theia-metrics", uid: "builtin-theia-metrics", title: "Theia System Metrics",
		description: "Internal self-metrics 100%_core\\a", folder: "System", tagsJSON: []byte(`["system","internal"]`),
		isBuiltin: true, builtinVersion: 1, requiredPermission: domain.PermissionMonitoringSystemRead,
		specJSON: specWithRow,
	})
	store.put(dashMemRow{
		id: "custom-1", uid: "core-links", title: "Core Links",
		description: "Backbone links", folder: "Custom", tagsJSON: []byte("null"),
		isBuiltin: false, builtinVersion: 0, createdBy: "user-1", updatedBy: "user-2",
		specJSON: specWithRow,
	})

	// nil AllowedPerms returns all dashboards and folders sorted; panel_count excludes rows.
	items, folders, err := repo.List(ctx, domain.DashboardListFilter{})
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if _, ok := findRecordedCall(store.queryCalls, "jsonb_typeof(d.spec_json->'panels') = 'array'"); !ok {
		t.Fatal("List() SQL must guard panel_count against JSONB null via jsonb_typeof(d.spec_json->'panels') = 'array'")
	}
	if len(items) != 3 {
		t.Fatalf("len(items) = %d, want 3", len(items))
	}
	if items[0].UID != "builtin-fleet-overview" || items[1].UID != "builtin-theia-metrics" || items[2].UID != "core-links" {
		t.Fatalf("unexpected ordering: %s, %s, %s", items[0].UID, items[1].UID, items[2].UID)
	}
	if items[0].PanelCount != 2 {
		t.Fatalf("PanelCount = %d, want 2 (excluding row divider)", items[0].PanelCount)
	}
	if items[2].Tags == nil || len(items[2].Tags) != 0 || items[2].CreatedByUsername != "alice" || items[2].UpdatedByUsername != "bob" {
		t.Fatalf("custom summary metadata mismatch: %+v", items[2])
	}
	if !reflect.DeepEqual(folders, []string{"Custom", "Fleet", "System"}) {
		t.Fatalf("folders = %v, want [Custom Fleet System]", folders)
	}

	// Empty AllowedPerms hides dashboards requiring any permission and excludes System folder.
	items, folders, err = repo.List(ctx, domain.DashboardListFilter{AllowedPerms: map[string]bool{}})
	if err != nil || len(items) != 2 {
		t.Fatalf("List(empty perms) = (%d items, %v), want 2", len(items), err)
	}
	if !reflect.DeepEqual(folders, []string{"Custom", "Fleet"}) {
		t.Fatalf("folders(empty perms) = %v, want [Custom Fleet]", folders)
	}

	// AllowedPerms with false entries ignores false values; true unlocks System folder.
	items, folders, err = repo.List(ctx, domain.DashboardListFilter{
		AllowedPerms: map[string]bool{
			domain.PermissionMonitoringSystemRead: true,
			domain.PermissionAlertsManage:         false,
		},
	})
	if err != nil || len(items) != 3 || !reflect.DeepEqual(folders, []string{"Custom", "Fleet", "System"}) {
		t.Fatalf("List(system perm) = (%d items, folders=%v, err=%v)", len(items), folders, err)
	}

	// Folder filter narrows items while keeping distinct visible folders intact.
	items, folders, err = repo.List(ctx, domain.DashboardListFilter{
		Folder:       "  Fleet ",
		AllowedPerms: map[string]bool{},
	})
	if err != nil || len(items) != 1 || items[0].UID != "builtin-fleet-overview" {
		t.Fatalf("List(folder=Fleet) = (%+v, %v)", items, err)
	}
	if !reflect.DeepEqual(folders, []string{"Custom", "Fleet"}) {
		t.Fatalf("visible folders after folder filter = %v, want [Custom Fleet]", folders)
	}

	// Tag filter normalizes case/whitespace.
	items, _, err = repo.List(ctx, domain.DashboardListFilter{Tag: "  MIKROTIK "})
	if err != nil || len(items) != 1 || items[0].UID != "builtin-fleet-overview" {
		t.Fatalf("List(tag=MIKROTIK) = (%+v, %v)", items, err)
	}

	// Search escapes %, _, and \ for ILIKE.
	store.queryCalls = nil
	items, _, err = repo.List(ctx, domain.DashboardListFilter{Search: `100%_core\a`})
	if err != nil || len(items) != 1 || items[0].UID != "builtin-theia-metrics" {
		t.Fatalf("List(escaped search) = (%+v, %v)", items, err)
	}
	if call, ok := findRecordedCall(store.queryCalls, "ESCAPE '\\'"); !ok {
		t.Fatal("List(search) SQL missing ESCAPE '\\'")
	} else if got := call.args[0].(string); got != `%100\%\_core\\a%` {
		t.Fatalf("escaped ILIKE pattern = %q, want %%100\\%%\\_core\\\\a%%", got)
	}

	// IsBuiltin filter separates built-ins from custom dashboards.
	isBuiltin := false
	items, _, err = repo.List(ctx, domain.DashboardListFilter{IsBuiltin: &isBuiltin})
	if err != nil || len(items) != 1 || items[0].UID != "core-links" {
		t.Fatalf("List(is_builtin=false) = (%+v, %v)", items, err)
	}
	isBuiltin = true
	items, _, err = repo.List(ctx, domain.DashboardListFilter{IsBuiltin: &isBuiltin})
	if err != nil || len(items) != 2 {
		t.Fatalf("List(is_builtin=true) = (%d items, %v), want 2", len(items), err)
	}
}

func TestMonitoringDashboardRepo_GetByIDAndUID(t *testing.T) {
	store, repo := newDashMemStore(t)
	ctx := context.Background()

	specRaw, _ := json.Marshal(validTestDashboardSpec())
	store.put(dashMemRow{
		id: "dash-1", uid: "noc-core", title: "NOC Core",
		description: "Core view", folder: "NOC", tagsJSON: []byte("null"),
		specJSON: specRaw, createdBy: "user-1", updatedBy: "user-1",
	})

	byID, err := repo.GetByID(ctx, "  dash-1 ")
	if err != nil {
		t.Fatalf("GetByID() error = %v", err)
	}
	if byID.UID != "noc-core" || byID.CreatedBy == nil || *byID.CreatedBy != "user-1" || byID.CreatedByUsername != "alice" {
		t.Fatalf("GetByID() mismatch: %+v", byID)
	}
	if byID.Tags == nil || len(byID.Tags) != 0 || len(byID.Spec.Panels) != 1 {
		t.Fatalf("GetByID() normalization mismatch: tags=%#v panels=%d", byID.Tags, len(byID.Spec.Panels))
	}

	byUID, err := repo.GetByUID(ctx, "  NOC-CORE ")
	if err != nil || byUID.ID != "dash-1" {
		t.Fatalf("GetByUID() = (%+v, %v)", byUID, err)
	}

	if _, err := repo.GetByID(ctx, "missing"); !errors.Is(err, domain.ErrMonitoringDashboardNotFound) {
		t.Fatalf("GetByID(missing) error = %v, want ErrMonitoringDashboardNotFound", err)
	}
	if _, err := repo.GetByUID(ctx, "missing"); !errors.Is(err, domain.ErrMonitoringDashboardNotFound) {
		t.Fatalf("GetByUID(missing) error = %v, want ErrMonitoringDashboardNotFound", err)
	}
}

func TestMonitoringDashboardRepo_CreateForcesCustomGeneratesIDUIDAndMapsConflict(t *testing.T) {
	_, repo := newDashMemStore(t)
	ctx := context.Background()

	if _, err := repo.Create(ctx, nil); err == nil {
		t.Fatal("Create(nil) error = nil, want error")
	}

	actor := "user-1"
	created, err := repo.Create(ctx, &domain.MonitoringDashboard{
		Title:          "Builtin Edge Routers",
		Description:    "  edge health  ",
		Tags:           []string{"Core", "core", "Edge"},
		IsBuiltin:      true, // must be forced false
		BuiltinVersion: 9,    // must be forced 0
		CreatedBy:      &actor,
		UpdatedBy:      &actor,
		Spec:           validTestDashboardSpec(),
	})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if created.ID == "" || created.UID == "" {
		t.Fatalf("expected auto-generated ID and UID, got id=%q uid=%q", created.ID, created.UID)
	}
	if strings.HasPrefix(created.UID, "builtin-") {
		t.Fatalf("auto-generated UID %q must not use reserved builtin- prefix", created.UID)
	}
	if created.IsBuiltin || created.BuiltinVersion != 0 {
		t.Fatalf("Create failed to force custom flags: is_builtin=%v version=%d", created.IsBuiltin, created.BuiltinVersion)
	}
	if created.Folder != domain.DashboardDefaultFolder || !reflect.DeepEqual(created.Tags, []string{"core", "edge"}) {
		t.Fatalf("Create normalization mismatch: folder=%q tags=%v", created.Folder, created.Tags)
	}

	// Explicit UID conflict maps pgconn 23505 -> ErrMonitoringDashboardConflict.
	if _, err := repo.Create(ctx, &domain.MonitoringDashboard{
		UID:   created.UID,
		Title: "Duplicate UID",
		Spec:  validTestDashboardSpec(),
	}); !errors.Is(err, domain.ErrMonitoringDashboardConflict) {
		t.Fatalf("Create(duplicate uid) error = %v, want ErrMonitoringDashboardConflict", err)
	}
}

func TestMonitoringDashboardRepo_UpdateAndDeleteProtection(t *testing.T) {
	store, repo := newDashMemStore(t)
	ctx := context.Background()

	store.put(dashMemRow{
		id: "builtin-device-logs", uid: "builtin-device-logs", title: "Device Logs",
		folder: "Logs", isBuiltin: true, builtinVersion: 1,
	})
	store.put(dashMemRow{
		id: "custom-a", uid: "custom-a", title: "Custom A",
		folder: "Custom", isBuiltin: false, builtinVersion: 0,
	})
	store.put(dashMemRow{
		id: "custom-b", uid: "custom-b", title: "Custom B",
		folder: "Custom", isBuiltin: false, builtinVersion: 0,
	})

	// Update on built-in is rejected without executing UPDATE.
	store.resetEvents()
	if _, err := repo.Update(ctx, "builtin-device-logs", &domain.MonitoringDashboard{
		UID: "builtin-device-logs", Title: "Hacked", Spec: validTestDashboardSpec(),
	}); !errors.Is(err, domain.ErrMonitoringDashboardBuiltinProtected) {
		t.Fatalf("Update(builtin) error = %v, want ErrMonitoringDashboardBuiltinProtected", err)
	}
	if len(store.execCalls) != 0 {
		t.Fatalf("Update(builtin) unexpectedly executed write SQL: %v", store.execCalls)
	}

	// Update on missing returns NotFound.
	if _, err := repo.Update(ctx, "missing", &domain.MonitoringDashboard{
		UID: "missing", Title: "Nope", Spec: validTestDashboardSpec(),
	}); !errors.Is(err, domain.ErrMonitoringDashboardNotFound) {
		t.Fatalf("Update(missing) error = %v, want ErrMonitoringDashboardNotFound", err)
	}

	// Update colliding UID returns Conflict.
	if _, err := repo.Update(ctx, "custom-a", &domain.MonitoringDashboard{
		UID: "custom-b", Title: "Collide", Spec: validTestDashboardSpec(),
	}); !errors.Is(err, domain.ErrMonitoringDashboardConflict) {
		t.Fatalf("Update(uid conflict) error = %v, want ErrMonitoringDashboardConflict", err)
	}

	// Update succeeds on custom dashboard and forces custom flags.
	editor := "user-2"
	updated, err := repo.Update(ctx, "custom-a", &domain.MonitoringDashboard{
		UID:            "custom-a-v2",
		Title:          "Custom A Updated",
		Description:    "new desc",
		Folder:         "Ops",
		Tags:           []string{"ops"},
		IsBuiltin:      true,
		BuiltinVersion: 4,
		UpdatedBy:      &editor,
		Spec:           validTestDashboardSpec(),
	})
	if err != nil {
		t.Fatalf("Update(custom) error = %v", err)
	}
	if updated.UID != "custom-a-v2" || updated.Title != "Custom A Updated" || updated.Folder != "Ops" ||
		updated.IsBuiltin || updated.BuiltinVersion != 0 || updated.UpdatedByUsername != "bob" {
		t.Fatalf("Update(custom) result mismatch: %+v", updated)
	}

	// Update with omitted/empty UID preserves existing UID rather than writing "".
	preserved, err := repo.Update(ctx, "custom-a", &domain.MonitoringDashboard{
		UID:   "   ",
		Title: "Custom A Preserved UID",
		Spec:  validTestDashboardSpec(),
	})
	if err != nil {
		t.Fatalf("Update(empty uid) error = %v", err)
	}
	if preserved.UID != "custom-a-v2" || preserved.Title != "Custom A Preserved UID" {
		t.Fatalf("Update(empty uid) did not preserve existing UID: %+v", preserved)
	}

	// Delete built-in returns BuiltinProtected without executing DELETE.
	beforeExecs := len(store.execCalls)
	if err := repo.Delete(ctx, "builtin-device-logs"); !errors.Is(err, domain.ErrMonitoringDashboardBuiltinProtected) {
		t.Fatalf("Delete(builtin) error = %v, want ErrMonitoringDashboardBuiltinProtected", err)
	}
	if len(store.execCalls) != beforeExecs {
		t.Fatal("Delete(builtin) unexpectedly executed write SQL")
	}

	// Delete missing returns NotFound.
	if err := repo.Delete(ctx, "missing"); !errors.Is(err, domain.ErrMonitoringDashboardNotFound) {
		t.Fatalf("Delete(missing) error = %v, want ErrMonitoringDashboardNotFound", err)
	}

	// Delete custom succeeds.
	if err := repo.Delete(ctx, "custom-a"); err != nil {
		t.Fatalf("Delete(custom) error = %v", err)
	}
	if _, ok := store.get("custom-a"); ok {
		t.Fatal("custom-a still present after Delete")
	}
}

func TestMonitoringDashboardRepo_SyncBuiltinDashboards(t *testing.T) {
	store, repo := newDashMemStore(t)
	ctx := context.Background()

	// Reject non-builtin payload before acquiring lock or writing.
	if err := repo.SyncBuiltinDashboards(ctx, []domain.MonitoringDashboard{
		{UID: "custom-oops", Title: "Oops", IsBuiltin: false, Spec: validTestDashboardSpec()},
	}); err == nil {
		t.Fatal("SyncBuiltinDashboards(non-builtin) error = nil, want error")
	}
	if len(store.execCalls) != 0 {
		t.Fatal("expected zero SQL execs when builtin validation fails")
	}

	// Seed a custom row with a colliding UID to verify sync never overwrites custom dashboards.
	store.put(dashMemRow{
		id: "custom-collide", uid: "builtin-custom-collision", title: "User Owned",
		folder: "Custom", isBuiltin: false, builtinVersion: 0,
	})

	initial := []domain.MonitoringDashboard{
		{
			UID: "builtin-fleet-overview", Title: "Fleet v1", Folder: "Fleet",
			Tags: []string{"fleet"}, IsBuiltin: true, BuiltinVersion: 1,
			Spec: validTestDashboardSpec(),
		},
		{
			UID: "builtin-custom-collision", Title: "Should Never Overwrite", Folder: "System",
			IsBuiltin: true, BuiltinVersion: 9, Spec: validTestDashboardSpec(),
		},
	}

	store.resetEvents()
	if err := repo.SyncBuiltinDashboards(ctx, initial); err != nil {
		t.Fatalf("SyncBuiltinDashboards(initial) error = %v", err)
	}
	if !reflect.DeepEqual(store.advisoryLocks, []string{monitoringDashboardsBuiltinSyncLockKey}) {
		t.Fatalf("advisoryLocks = %v, want [%s]", store.advisoryLocks, monitoringDashboardsBuiltinSyncLockKey)
	}
	if len(store.events) == 0 || store.events[0] != "E:SELECT pg_advisory_xact_lock(hashtext($1))" {
		t.Fatalf("expected advisory lock as first tx statement, got %v", store.events)
	}

	fleetV1, ok := store.getByUID("builtin-fleet-overview")
	if !ok || fleetV1.id != "builtin-fleet-overview" || fleetV1.title != "Fleet v1" || fleetV1.builtinVersion != 1 {
		t.Fatalf("inserted builtin mismatch: ok=%v row=%+v", ok, fleetV1)
	}
	customRow, _ := store.get("custom-collide")
	if customRow.isBuiltin || customRow.title != "User Owned" {
		t.Fatalf("SyncBuiltinDashboards overwrote custom dashboard: %+v", customRow)
	}

	// Same or lower builtin_version must NOT overwrite existing built-in.
	if err := repo.SyncBuiltinDashboards(ctx, []domain.MonitoringDashboard{
		{UID: "builtin-fleet-overview", Title: "Fleet v1 Altered", Folder: "Fleet", IsBuiltin: true, BuiltinVersion: 1, Spec: validTestDashboardSpec()},
	}); err != nil {
		t.Fatalf("SyncBuiltinDashboards(same version) error = %v", err)
	}
	fleetAfterSame, _ := store.getByUID("builtin-fleet-overview")
	if fleetAfterSame.title != "Fleet v1" || fleetAfterSame.updatedAt != fleetV1.updatedAt {
		t.Fatalf("same builtin_version unexpectedly updated row: %+v", fleetAfterSame)
	}

	// Strictly higher builtin_version MUST upgrade existing built-in.
	if err := repo.SyncBuiltinDashboards(ctx, []domain.MonitoringDashboard{
		{UID: "builtin-fleet-overview", Title: "Fleet v2", Folder: "Fleet", IsBuiltin: true, BuiltinVersion: 2, Spec: validTestDashboardSpec()},
	}); err != nil {
		t.Fatalf("SyncBuiltinDashboards(upgrade) error = %v", err)
	}
	fleetV2, _ := store.getByUID("builtin-fleet-overview")
	if fleetV2.title != "Fleet v2" || fleetV2.builtinVersion != 2 {
		t.Fatalf("higher builtin_version did not upgrade row: %+v", fleetV2)
	}
}
