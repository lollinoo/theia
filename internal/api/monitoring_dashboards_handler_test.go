package api

// This file tests MonitoringDashboardsHandler CRUD, presets, clone semantics,
// required_permission enforcement, built-in protection, and audit logging.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/lollinoo/theia/internal/domain"
)

type fakeMonitoringDashboardRepo struct {
	mu    sync.Mutex
	items map[string]domain.MonitoringDashboard
}

func newFakeMonitoringDashboardRepo(initial ...domain.MonitoringDashboard) *fakeMonitoringDashboardRepo {
	r := &fakeMonitoringDashboardRepo{items: make(map[string]domain.MonitoringDashboard)}
	for _, d := range initial {
		r.seed(d)
	}
	return r
}

func (r *fakeMonitoringDashboardRepo) seed(d domain.MonitoringDashboard) {
	r.mu.Lock()
	defer r.mu.Unlock()
	cp := cloneDashboard(d)
	cp.Normalize()
	if cp.ID == "" {
		cp.ID = cp.UID
		if cp.ID == "" {
			cp.ID = uuid.NewString()
		}
	}
	if cp.UID == "" {
		cp.UID = "dash-" + cp.ID
	}
	if cp.CreatedAt.IsZero() {
		cp.CreatedAt = time.Date(2026, 12, 31, 5, 0, 0, 0, time.UTC)
		cp.UpdatedAt = cp.CreatedAt
	}
	r.items[cp.ID] = cp
}

func (r *fakeMonitoringDashboardRepo) List(_ context.Context, filter domain.DashboardListFilter) ([]domain.DashboardSummary, []string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	folderSet := make(map[string]struct{})
	matched := make([]domain.MonitoringDashboard, 0)
	search := strings.ToLower(strings.TrimSpace(filter.Search))
	wantFolder := strings.TrimSpace(filter.Folder)
	wantTag := strings.ToLower(strings.TrimSpace(filter.Tag))

	for _, d := range r.items {
		if filter.AllowedPerms != nil && d.RequiredPermission != "" && !filter.AllowedPerms[d.RequiredPermission] {
			continue
		}
		if d.Folder != "" {
			folderSet[d.Folder] = struct{}{}
		}
		if wantFolder != "" && d.Folder != wantFolder {
			continue
		}
		if wantTag != "" {
			found := false
			for _, tag := range d.Tags {
				if strings.EqualFold(tag, wantTag) {
					found = true
					break
				}
			}
			if !found {
				continue
			}
		}
		if search != "" &&
			!strings.Contains(strings.ToLower(d.Title), search) &&
			!strings.Contains(strings.ToLower(d.Description), search) &&
			!strings.Contains(strings.ToLower(d.UID), search) {
			continue
		}
		if filter.IsBuiltin != nil && d.IsBuiltin != *filter.IsBuiltin {
			continue
		}
		matched = append(matched, d)
	}

	sort.Slice(matched, func(i, j int) bool {
		a, b := matched[i], matched[j]
		if a.IsBuiltin != b.IsBuiltin {
			return a.IsBuiltin
		}
		if a.Folder != b.Folder {
			return a.Folder < b.Folder
		}
		if a.Title != b.Title {
			return a.Title < b.Title
		}
		return a.ID < b.ID
	})

	summaries := make([]domain.DashboardSummary, 0, len(matched))
	for _, d := range matched {
		summaries = append(summaries, d.Summary())
	}
	folders := make([]string, 0, len(folderSet))
	for f := range folderSet {
		folders = append(folders, f)
	}
	sort.Strings(folders)
	return summaries, folders, nil
}

func (r *fakeMonitoringDashboardRepo) GetByID(_ context.Context, id string) (*domain.MonitoringDashboard, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	d, ok := r.items[strings.TrimSpace(id)]
	if !ok {
		return nil, domain.ErrMonitoringDashboardNotFound
	}
	cp := cloneDashboard(d)
	return &cp, nil
}

func (r *fakeMonitoringDashboardRepo) GetByUID(_ context.Context, uid string) (*domain.MonitoringDashboard, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	want := strings.ToLower(strings.TrimSpace(uid))
	for _, d := range r.items {
		if d.UID == want {
			cp := cloneDashboard(d)
			return &cp, nil
		}
	}
	return nil, domain.ErrMonitoringDashboardNotFound
}

func (r *fakeMonitoringDashboardRepo) Create(_ context.Context, dashboard *domain.MonitoringDashboard) (*domain.MonitoringDashboard, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	cp := cloneDashboard(*dashboard)
	cp.IsBuiltin = false
	cp.BuiltinVersion = 0
	if strings.TrimSpace(cp.ID) == "" {
		cp.ID = uuid.NewString()
	}
	if strings.TrimSpace(cp.UID) == "" {
		cp.UID = "dash-" + strings.ReplaceAll(cp.ID, "-", "")[:12]
	}
	cp.Normalize()
	if err := cp.Validate(); err != nil {
		return nil, err
	}
	for _, existing := range r.items {
		if existing.UID == cp.UID {
			return nil, domain.ErrMonitoringDashboardConflict
		}
	}
	now := time.Now().UTC()
	cp.CreatedAt = now
	cp.UpdatedAt = now
	r.items[cp.ID] = cp
	out := cloneDashboard(cp)
	return &out, nil
}

func (r *fakeMonitoringDashboardRepo) Update(_ context.Context, id string, dashboard *domain.MonitoringDashboard) (*domain.MonitoringDashboard, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	existing, ok := r.items[strings.TrimSpace(id)]
	if !ok {
		return nil, domain.ErrMonitoringDashboardNotFound
	}
	if existing.IsBuiltin {
		return nil, domain.ErrMonitoringDashboardBuiltinProtected
	}
	cp := cloneDashboard(*dashboard)
	cp.ID = existing.ID
	cp.IsBuiltin = false
	cp.BuiltinVersion = 0
	cp.CreatedAt = existing.CreatedAt
	cp.UpdatedAt = time.Now().UTC()
	cp.Normalize()
	if err := cp.Validate(); err != nil {
		return nil, err
	}
	for otherID, other := range r.items {
		if otherID != existing.ID && other.UID == cp.UID {
			return nil, domain.ErrMonitoringDashboardConflict
		}
	}
	r.items[existing.ID] = cp
	out := cloneDashboard(cp)
	return &out, nil
}

func (r *fakeMonitoringDashboardRepo) Delete(_ context.Context, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	existing, ok := r.items[strings.TrimSpace(id)]
	if !ok {
		return domain.ErrMonitoringDashboardNotFound
	}
	if existing.IsBuiltin {
		return domain.ErrMonitoringDashboardBuiltinProtected
	}
	delete(r.items, existing.ID)
	return nil
}

func (r *fakeMonitoringDashboardRepo) SyncBuiltinDashboards(_ context.Context, builtins []domain.MonitoringDashboard) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, b := range builtins {
		cp := cloneDashboard(b)
		cp.Normalize()
		if cp.ID == "" {
			cp.ID = cp.UID
		}
		r.items[cp.ID] = cp
	}
	return nil
}

func cloneDashboard(d domain.MonitoringDashboard) domain.MonitoringDashboard {
	cp := d
	if d.Tags != nil {
		cp.Tags = append([]string(nil), d.Tags...)
	}
	if d.CreatedBy != nil {
		v := *d.CreatedBy
		cp.CreatedBy = &v
	}
	if d.UpdatedBy != nil {
		v := *d.UpdatedBy
		cp.UpdatedBy = &v
	}
	if d.Spec.Variables != nil {
		cp.Spec.Variables = append([]domain.DashboardVariable(nil), d.Spec.Variables...)
	}
	if d.Spec.Panels != nil {
		cp.Spec.Panels = append([]domain.DashboardPanel(nil), d.Spec.Panels...)
	}
	return cp
}

func testDashboardSpec() domain.DashboardSpec {
	return domain.DashboardSpec{
		TimeRange: domain.DashboardTimeRange{From: "now-1h", To: "now"},
		Timezone:  "browser",
		Variables: []domain.DashboardVariable{},
		Panels: []domain.DashboardPanel{
			{
				ID:      "p-1",
				Type:    domain.DashboardPanelTypeStat,
				Title:   "Devices Up",
				GridPos: domain.PanelGridPos{X: 0, Y: 0, W: 6, H: 4},
				Targets: []domain.PanelTarget{{RefID: "A", Kind: domain.PanelTargetKindMetrics, Expr: "sum(theia_device_up)"}},
			},
		},
	}
}

func seedDashboardsForHandlerTests() *fakeMonitoringDashboardRepo {
	return newFakeMonitoringDashboardRepo(
		domain.MonitoringDashboard{
			ID:             domain.BuiltinDashboardUIDDeviceOperations,
			UID:            domain.BuiltinDashboardUIDDeviceOperations,
			Title:          "Device Operations",
			Description:    "Per-device SNMP & interface metrics",
			Folder:         "Devices",
			Tags:           []string{"devices", "snmp"},
			IsBuiltin:      true,
			BuiltinVersion: 1,
			SchemaVersion:  1,
			Spec:           testDashboardSpec(),
		},
		domain.MonitoringDashboard{
			ID:                 domain.BuiltinDashboardUIDTheiaMetrics,
			UID:                domain.BuiltinDashboardUIDTheiaMetrics,
			Title:              "Theia System Metrics",
			Description:        "Internal backend self-metrics",
			Folder:             "System",
			Tags:               []string{"system", "internal"},
			IsBuiltin:          true,
			BuiltinVersion:     1,
			RequiredPermission: domain.PermissionMonitoringSystemRead,
			SchemaVersion:      1,
			Spec:               testDashboardSpec(),
		},
		domain.MonitoringDashboard{
			ID:            "custom-core",
			UID:           "core-backbone",
			Title:         "Core Backbone",
			Description:   "Custom ISP core view",
			Folder:        "Operations",
			Tags:          []string{"core", "snmp"},
			IsBuiltin:     false,
			SchemaVersion: 1,
			Spec:          testDashboardSpec(),
		},
	)
}

func TestMonitoringDashboardsListAndPresetsPermissionAndFilters(t *testing.T) {
	repo := seedDashboardsForHandlerTests()
	h := NewMonitoringDashboardsHandler(repo, nil)
	viewer := testAPIUser("viewer", false, domain.PermissionMonitoringRead)
	sysReader := testAPIUser("sys", false, domain.PermissionMonitoringRead, domain.PermissionMonitoringSystemRead)

	// Viewer without monitoring:system:read cannot see builtin-theia-metrics or System folder.
	rec := httptest.NewRecorder()
	h.HandleList(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodGet, "/api/v1/monitoring/dashboards", nil), viewer))
	if rec.Code != http.StatusOK {
		t.Fatalf("list status=%d body=%s", rec.Code, rec.Body.String())
	}
	var listResp MonitoringDashboardListResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &listResp); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if len(listResp.Items) != 2 {
		t.Fatalf("viewer items len=%d, want 2: %+v", len(listResp.Items), listResp.Items)
	}
	if !sameStringSlice(listResp.Folders, []string{"Devices", "Operations"}) {
		t.Fatalf("viewer folders=%v, want [Devices Operations]", listResp.Folders)
	}

	// Caller with monitoring:system:read sees builtin-theia-metrics and System folder.
	rec = httptest.NewRecorder()
	h.HandleList(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodGet, "/api/v1/monitoring/dashboards", nil), sysReader))
	if rec.Code != http.StatusOK {
		t.Fatalf("sysReader list status=%d body=%s", rec.Code, rec.Body.String())
	}
	listResp = MonitoringDashboardListResponse{}
	_ = json.Unmarshal(rec.Body.Bytes(), &listResp)
	if len(listResp.Items) != 3 || !sameStringSlice(listResp.Folders, []string{"Devices", "Operations", "System"}) {
		t.Fatalf("sysReader list=%+v", listResp)
	}

	// Query filters: ?folder, ?tag, ?search, ?builtin=true|false.
	cases := []struct {
		query string
		want  []string
	}{
		{"?folder=Operations", []string{"core-backbone"}},
		{"?tag=snmp", []string{domain.BuiltinDashboardUIDDeviceOperations, "core-backbone"}},
		{"?search=backbone", []string{"core-backbone"}},
		{"?builtin=true", []string{domain.BuiltinDashboardUIDDeviceOperations, domain.BuiltinDashboardUIDTheiaMetrics}},
		{"?builtin=false", []string{"core-backbone"}},
	}
	for _, tc := range cases {
		rec = httptest.NewRecorder()
		h.HandleList(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodGet, "/api/v1/monitoring/dashboards"+tc.query, nil), sysReader))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s status=%d body=%s", tc.query, rec.Code, rec.Body.String())
		}
		var resp MonitoringDashboardListResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("decode %s: %v", tc.query, err)
		}
		got := make([]string, 0, len(resp.Items))
		for _, item := range resp.Items {
			got = append(got, item.UID)
		}
		if !sameStringSlice(got, tc.want) {
			t.Fatalf("%s uids=%v, want %v", tc.query, got, tc.want)
		}
	}

	// Invalid ?builtin returns 400 invalid_request.
	rec = httptest.NewRecorder()
	h.HandleList(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodGet, "/api/v1/monitoring/dashboards?builtin=maybe", nil), viewer))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"code":"invalid_request"`) {
		t.Fatalf("invalid builtin status=%d body=%s", rec.Code, rec.Body.String())
	}

	// /presets hides builtin-theia-metrics without monitoring:system:read and exposes it with it.
	rec = httptest.NewRecorder()
	h.HandlePresets(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodGet, "/api/v1/monitoring/dashboards/presets", nil), viewer))
	if rec.Code != http.StatusOK {
		t.Fatalf("viewer presets status=%d body=%s", rec.Code, rec.Body.String())
	}
	var presetsResp MonitoringDashboardPresetsResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &presetsResp)
	if len(presetsResp.Items) != 1 || presetsResp.Items[0].UID != domain.BuiltinDashboardUIDDeviceOperations {
		t.Fatalf("viewer presets=%+v", presetsResp.Items)
	}

	rec = httptest.NewRecorder()
	h.HandlePresets(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodGet, "/api/v1/monitoring/dashboards/presets", nil), sysReader))
	presetsResp = MonitoringDashboardPresetsResponse{}
	_ = json.Unmarshal(rec.Body.Bytes(), &presetsResp)
	if len(presetsResp.Items) != 2 {
		t.Fatalf("sysReader presets len=%d, want 2", len(presetsResp.Items))
	}

	// Unconfigured store returns 503 configured:false.
	unconfigured := NewMonitoringDashboardsHandler(nil, nil)
	rec = httptest.NewRecorder()
	unconfigured.HandleList(rec, httptest.NewRequest(http.MethodGet, "/api/v1/monitoring/dashboards", nil))
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"configured":false`) {
		t.Fatalf("unconfigured status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestMonitoringDashboardsGetByIDOrUIDAndRBAC(t *testing.T) {
	repo := seedDashboardsForHandlerTests()
	h := NewMonitoringDashboardsHandler(repo, nil)
	viewer := testAPIUser("viewer", false, domain.PermissionMonitoringRead)
	sysReader := testAPIUser("sys", false, domain.PermissionMonitoringRead, domain.PermissionMonitoringSystemRead)

	// Resolves custom dashboard by ID and by UID.
	for _, key := range []string{"custom-core", "core-backbone"} {
		rec := httptest.NewRecorder()
		h.HandleGet(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodGet, "/api/v1/monitoring/dashboards/"+key, nil), viewer))
		if rec.Code != http.StatusOK {
			t.Fatalf("get(%s) status=%d body=%s", key, rec.Code, rec.Body.String())
		}
		var got domain.MonitoringDashboard
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatalf("decode get(%s): %v", key, err)
		}
		if got.ID != "custom-core" || got.UID != "core-backbone" {
			t.Fatalf("get(%s) = %+v", key, got)
		}
	}

	// builtin-theia-metrics returns 403 without monitoring:system:read and 200 with it.
	rec := httptest.NewRecorder()
	h.HandleGet(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodGet, "/api/v1/monitoring/dashboards/"+domain.BuiltinDashboardUIDTheiaMetrics, nil), viewer))
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), `"code":"insufficient_permissions"`) {
		t.Fatalf("system dashboard without perm status=%d body=%s", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	h.HandleGet(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodGet, "/api/v1/monitoring/dashboards/"+domain.BuiltinDashboardUIDTheiaMetrics, nil), sysReader))
	if rec.Code != http.StatusOK {
		t.Fatalf("system dashboard with perm status=%d body=%s", rec.Code, rec.Body.String())
	}

	// Missing dashboard or extra path segment returns 404.
	for _, path := range []string{
		"/api/v1/monitoring/dashboards/does-not-exist",
		"/api/v1/monitoring/dashboards/custom-core/extra",
	} {
		rec = httptest.NewRecorder()
		h.HandleGet(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodGet, path, nil), viewer))
		if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), `"code":"dashboard_not_found"`) {
			t.Fatalf("get(%s) status=%d body=%s", path, rec.Code, rec.Body.String())
		}
	}
}

func TestMonitoringDashboardsCreateValidationConflictPermAndAudit(t *testing.T) {
	repo := seedDashboardsForHandlerTests()
	auditRepo := &fakeSyslogAuditLogRepo{}
	h := NewMonitoringDashboardsHandler(repo, auditRepo)
	writer := testAPIUser("manager", false, domain.PermissionMonitoringRead, domain.PermissionDashboardsWrite)
	sysWriter := testAPIUser("admin", false, domain.PermissionMonitoringRead, domain.PermissionDashboardsWrite, domain.PermissionMonitoringSystemRead)

	specJSON, _ := json.Marshal(testDashboardSpec())
	createBody := `{"uid":"noc-edge","title":"NOC Edge","description":"Edge metrics","folder":"Edge","tags":["Edge","edge"],"is_builtin":true,"builtin_version":5,"spec":` + string(specJSON) + `}`
	rec := httptest.NewRecorder()
	h.HandleCreate(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/dashboards", strings.NewReader(createBody)), writer))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create status=%d body=%s", rec.Code, rec.Body.String())
	}
	var created domain.MonitoringDashboard
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode create: %v", err)
	}
	if created.IsBuiltin || created.BuiltinVersion != 0 || created.UID != "noc-edge" {
		t.Fatalf("created unexpected flags/uid: %+v", created)
	}
	if created.CreatedBy == nil || *created.CreatedBy != writer.User.User.ID.String() {
		t.Fatalf("created_by=%v, want %s", created.CreatedBy, writer.User.User.ID)
	}

	logs := auditRepo.list()
	if len(logs) != 1 || logs[0].Action != "monitoring.dashboard_created" || logs[0].Resource != "monitoring_dashboard" || logs[0].ResourceID != created.ID {
		t.Fatalf("create audit logs=%+v", logs)
	}

	// Duplicate UID returns 409 dashboard_conflict.
	rec = httptest.NewRecorder()
	h.HandleCreate(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/dashboards", strings.NewReader(createBody)), writer))
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), `"code":"dashboard_conflict"`) {
		t.Fatalf("conflict status=%d body=%s", rec.Code, rec.Body.String())
	}

	// Validation error returns 400 invalid_request (missing title, reserved builtin- prefix).
	for _, body := range []string{
		`{"title":"","spec":` + string(specJSON) + `}`,
		`{"uid":"builtin-spoof","title":"Spoof","spec":` + string(specJSON) + `}`,
	} {
		rec = httptest.NewRecorder()
		h.HandleCreate(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/dashboards", strings.NewReader(body)), writer))
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"code":"invalid_request"`) {
			t.Fatalf("validation status=%d body=%s", rec.Code, rec.Body.String())
		}
	}

	// Setting a required_permission the caller lacks returns 403 insufficient_permissions.
	restrictedBody := `{"uid":"sys-only","title":"Sys Only","required_permission":"monitoring:system:read","spec":` + string(specJSON) + `}`
	rec = httptest.NewRecorder()
	h.HandleCreate(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/dashboards", strings.NewReader(restrictedBody)), writer))
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), `"code":"insufficient_permissions"`) {
		t.Fatalf("restricted create without perm status=%d body=%s", rec.Code, rec.Body.String())
	}

	// Caller holding monitoring:system:read succeeds.
	rec = httptest.NewRecorder()
	h.HandleCreate(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/dashboards", strings.NewReader(restrictedBody)), sysWriter))
	if rec.Code != http.StatusCreated {
		t.Fatalf("restricted create with perm status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestMonitoringDashboardsUpdateAndDelete(t *testing.T) {
	repo := seedDashboardsForHandlerTests()
	auditRepo := &fakeSyslogAuditLogRepo{}
	h := NewMonitoringDashboardsHandler(repo, auditRepo)
	writer := testAPIUser("manager", false, domain.PermissionMonitoringRead, domain.PermissionDashboardsWrite)
	sysWriter := testAPIUser("admin", false, domain.PermissionMonitoringRead, domain.PermissionDashboardsWrite, domain.PermissionMonitoringSystemRead)

	// Unauthorized user attempting PUT/DELETE on restricted built-in receives 403 BEFORE 400 builtin protection.
	rec := httptest.NewRecorder()
	h.HandleUpdate(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodPut, "/api/v1/monitoring/dashboards/"+domain.BuiltinDashboardUIDTheiaMetrics, strings.NewReader(`{"title":"Nope"}`)), writer))
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), `"code":"insufficient_permissions"`) {
		t.Fatalf("unauthorized update restricted builtin status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	h.HandleDelete(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodDelete, "/api/v1/monitoring/dashboards/"+domain.BuiltinDashboardUIDTheiaMetrics, nil), writer))
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), `"code":"insufficient_permissions"`) {
		t.Fatalf("unauthorized delete restricted builtin status=%d body=%s", rec.Code, rec.Body.String())
	}

	// Authorized user attempting PUT/DELETE on restricted built-in receives 400 builtin_dashboard_protected.
	rec = httptest.NewRecorder()
	h.HandleUpdate(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodPut, "/api/v1/monitoring/dashboards/"+domain.BuiltinDashboardUIDTheiaMetrics, strings.NewReader(`{"title":"Nope"}`)), sysWriter))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"code":"builtin_dashboard_protected"`) {
		t.Fatalf("authorized update restricted builtin status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	h.HandleDelete(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodDelete, "/api/v1/monitoring/dashboards/"+domain.BuiltinDashboardUIDTheiaMetrics, nil), sysWriter))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"code":"builtin_dashboard_protected"`) {
		t.Fatalf("authorized delete restricted builtin status=%d body=%s", rec.Code, rec.Body.String())
	}

	// Updating built-in returns 400 builtin_dashboard_protected with no audit log.
	rec = httptest.NewRecorder()
	h.HandleUpdate(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodPut, "/api/v1/monitoring/dashboards/"+domain.BuiltinDashboardUIDDeviceOperations, strings.NewReader(`{"title":"Nope"}`)), writer))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"code":"builtin_dashboard_protected"`) {
		t.Fatalf("update builtin status=%d body=%s", rec.Code, rec.Body.String())
	}

	// Deleting built-in returns 400 builtin_dashboard_protected with no audit log.
	rec = httptest.NewRecorder()
	h.HandleDelete(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodDelete, "/api/v1/monitoring/dashboards/"+domain.BuiltinDashboardUIDDeviceOperations, nil), writer))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"code":"builtin_dashboard_protected"`) {
		t.Fatalf("delete builtin status=%d body=%s", rec.Code, rec.Body.String())
	}
	if len(auditRepo.list()) != 0 {
		t.Fatalf("unexpected audit logs on protected built-in ops: %+v", auditRepo.list())
	}

	// Partial update preserves omitted fields (uid, description, folder, tags, spec).
	rec = httptest.NewRecorder()
	h.HandleUpdate(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodPut, "/api/v1/monitoring/dashboards/custom-core", strings.NewReader(`{"title":"Core Backbone v2"}`)), writer))
	if rec.Code != http.StatusOK {
		t.Fatalf("partial update status=%d body=%s", rec.Code, rec.Body.String())
	}
	var updated domain.MonitoringDashboard
	if err := json.Unmarshal(rec.Body.Bytes(), &updated); err != nil {
		t.Fatalf("decode update: %v", err)
	}
	if updated.Title != "Core Backbone v2" ||
		updated.UID != "core-backbone" ||
		updated.Description != "Custom ISP core view" ||
		updated.Folder != "Operations" ||
		!sameStringSlice(updated.Tags, []string{"core", "snmp"}) ||
		len(updated.Spec.Panels) != 1 {
		t.Fatalf("partial update did not preserve omitted fields: %+v", updated)
	}

	// Attempting to elevate required_permission beyond caller grants returns 403.
	rec = httptest.NewRecorder()
	h.HandleUpdate(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodPut, "/api/v1/monitoring/dashboards/custom-core", strings.NewReader(`{"required_permission":"monitoring:system:read"}`)), writer))
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), `"code":"insufficient_permissions"`) {
		t.Fatalf("update escalate perm status=%d body=%s", rec.Code, rec.Body.String())
	}

	// Deleting custom returns 204 and emits monitoring.dashboard_deleted.
	rec = httptest.NewRecorder()
	h.HandleDelete(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodDelete, "/api/v1/monitoring/dashboards/custom-core", nil), writer))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete custom status=%d body=%s", rec.Code, rec.Body.String())
	}
	if _, err := repo.GetByID(context.Background(), "custom-core"); err != domain.ErrMonitoringDashboardNotFound {
		t.Fatalf("expected custom-core deleted, got err=%v", err)
	}

	logs := auditRepo.list()
	if len(logs) != 2 || logs[0].Action != "monitoring.dashboard_updated" || logs[1].Action != "monitoring.dashboard_deleted" {
		t.Fatalf("unexpected audit logs: %+v", logs)
	}
}

func TestMonitoringDashboardsClone(t *testing.T) {
	repo := seedDashboardsForHandlerTests()
	auditRepo := &fakeSyslogAuditLogRepo{}
	h := NewMonitoringDashboardsHandler(repo, auditRepo)
	writer := testAPIUser("manager", false, domain.PermissionMonitoringRead, domain.PermissionDashboardsWrite)
	sysWriter := testAPIUser("admin", false, domain.PermissionMonitoringRead, domain.PermissionDashboardsWrite, domain.PermissionMonitoringSystemRead)

	// Empty body clone of built-in defaults folder to "Custom", appends "(Copy)", sets is_builtin=false.
	rec := httptest.NewRecorder()
	h.HandleClone(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/dashboards/"+domain.BuiltinDashboardUIDDeviceOperations+"/clone", nil), writer))
	if rec.Code != http.StatusCreated {
		t.Fatalf("clone builtin status=%d body=%s", rec.Code, rec.Body.String())
	}
	var cloned domain.MonitoringDashboard
	if err := json.Unmarshal(rec.Body.Bytes(), &cloned); err != nil {
		t.Fatalf("decode clone: %v", err)
	}
	if cloned.IsBuiltin || cloned.BuiltinVersion != 0 || cloned.Folder != "Custom" || cloned.Title != "Device Operations (Copy)" {
		t.Fatalf("default builtin clone mismatch: %+v", cloned)
	}
	if cloned.ID == domain.BuiltinDashboardUIDDeviceOperations || strings.HasPrefix(cloned.UID, "builtin-") {
		t.Fatalf("cloned builtin reused id/builtin prefix: id=%q uid=%q", cloned.ID, cloned.UID)
	}

	// Cloning restricted built-in without source required_permission returns 403.
	rec = httptest.NewRecorder()
	h.HandleClone(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/dashboards/"+domain.BuiltinDashboardUIDTheiaMetrics+"/clone", nil), writer))
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), `"code":"insufficient_permissions"`) {
		t.Fatalf("clone restricted without perm status=%d body=%s", rec.Code, rec.Body.String())
	}

	// Cloning restricted built-in with perm inherits required_permission and applies custom title/folder.
	cloneBody := `{"title":"My Theia Metrics","folder":"NOC","uid":"my-theia-metrics"}`
	rec = httptest.NewRecorder()
	h.HandleClone(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/dashboards/"+domain.BuiltinDashboardUIDTheiaMetrics+"/clone", strings.NewReader(cloneBody)), sysWriter))
	if rec.Code != http.StatusCreated {
		t.Fatalf("clone restricted with perm status=%d body=%s", rec.Code, rec.Body.String())
	}
	var sysClone domain.MonitoringDashboard
	if err := json.Unmarshal(rec.Body.Bytes(), &sysClone); err != nil {
		t.Fatalf("decode sysClone: %v", err)
	}
	if sysClone.IsBuiltin || sysClone.RequiredPermission != domain.PermissionMonitoringSystemRead ||
		sysClone.Title != "My Theia Metrics" || sysClone.Folder != "NOC" || sysClone.UID != "my-theia-metrics" {
		t.Fatalf("sysClone mismatch: %+v", sysClone)
	}

	// Verify audit logs carry monitoring.dashboard_cloned and source_dashboard_id.
	logs := auditRepo.list()
	if len(logs) != 2 {
		t.Fatalf("clone audit logs len=%d, want 2", len(logs))
	}
	if logs[0].Action != "monitoring.dashboard_cloned" || !strings.Contains(logs[0].MetadataJSON, domain.BuiltinDashboardUIDDeviceOperations) {
		t.Fatalf("first clone audit mismatch: %+v", logs[0])
	}
	if logs[1].Action != "monitoring.dashboard_cloned" || !strings.Contains(logs[1].MetadataJSON, domain.BuiltinDashboardUIDTheiaMetrics) {
		t.Fatalf("second clone audit mismatch: %+v", logs[1])
	}

	// Invalid JSON body returns 400.
	rec = httptest.NewRecorder()
	h.HandleClone(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/dashboards/custom-core/clone", strings.NewReader(`{bad json`)), writer))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"code":"invalid_request"`) {
		t.Fatalf("clone bad json status=%d body=%s", rec.Code, rec.Body.String())
	}

	// Oversized JSON body returns 413 Request Entity Too Large.
	rec = httptest.NewRecorder()
	bigReq := withAuthenticatedRequest(
		httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/dashboards/custom-core/clone", strings.NewReader(`{"title":"`+strings.Repeat("a", 64)+`"}`)),
		writer,
	)
	bigReq.Body = http.MaxBytesReader(rec, bigReq.Body, 16)
	h.HandleClone(rec, bigReq)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("clone oversized body status=%d body=%s, want 413", rec.Code, rec.Body.String())
	}
}

func TestMonitoringDashboardsRouter_CustomUIDCloneDispatchesCleanly(t *testing.T) {
	repo := seedDashboardsForHandlerTests()
	repo.seed(domain.MonitoringDashboard{
		ID:            "custom-uid-clone",
		UID:           "clone",
		Title:         "Clone Named Dashboard",
		Folder:        "Custom",
		IsBuiltin:     false,
		SchemaVersion: 1,
		Spec:          testDashboardSpec(),
	})

	handlers := buildRouteHandlers(routerDependencies{}, routerOptions{monitoringDashboardRepo: repo})
	itemHandler := handlers[routeHandlerMonitoringDashboardsItem]

	writer := testAPIUser("manager", false, domain.PermissionMonitoringRead, domain.PermissionDashboardsWrite)

	// GET /api/v1/monitoring/dashboards/clone resolves uid:"clone" (not 405).
	rec := httptest.NewRecorder()
	itemHandler.ServeHTTP(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodGet, "/api/v1/monitoring/dashboards/clone", nil), writer))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET uid=clone status=%d body=%s", rec.Code, rec.Body.String())
	}

	// PUT /api/v1/monitoring/dashboards/clone updates uid:"clone".
	rec = httptest.NewRecorder()
	itemHandler.ServeHTTP(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodPut, "/api/v1/monitoring/dashboards/clone", strings.NewReader(`{"title":"Clone Updated"}`)), writer))
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT uid=clone status=%d body=%s", rec.Code, rec.Body.String())
	}

	// POST /api/v1/monitoring/dashboards/clone/clone clones uid:"clone".
	rec = httptest.NewRecorder()
	itemHandler.ServeHTTP(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/dashboards/clone/clone", nil), writer))
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST uid=clone/clone status=%d body=%s", rec.Code, rec.Body.String())
	}

	// DELETE /api/v1/monitoring/dashboards/clone deletes uid:"clone".
	rec = httptest.NewRecorder()
	itemHandler.ServeHTTP(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodDelete, "/api/v1/monitoring/dashboards/clone", nil), writer))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE uid=clone status=%d body=%s", rec.Code, rec.Body.String())
	}
}
