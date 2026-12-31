package api

// This file tests MonitoringDashboardsHandler CRUD, presets, clone semantics,
// required_permission enforcement, built-in protection, and audit logging.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/lollinoo/theia/internal/domain"
	"github.com/lollinoo/theia/internal/monitoringdashboards/importer"
	"github.com/lollinoo/theia/internal/service"
)

type fakeMonitoringDashboardRepo struct {
	mu          sync.Mutex
	items       map[string]domain.MonitoringDashboard
	createCalls int
	updateCalls int
	deleteCalls int
}

func (r *fakeMonitoringDashboardRepo) mutationCounts() (creates, updates, deletes int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.createCalls, r.updateCalls, r.deleteCalls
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
	r.createCalls++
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
	r.updateCalls++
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
	r.deleteCalls++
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

func testNativeExportEnvelopeJSON(t *testing.T, uid, title, requiredPerm string) string {
	t.Helper()
	env := importer.ExportEnvelope{
		Format:     importer.NativeExportFormat,
		Version:    importer.NativeExportVersion,
		ExportedAt: time.Date(2026, 12, 31, 6, 0, 0, 0, time.UTC),
		Dashboard: importer.ExportedDashboard{
			UID:                uid,
			Title:              title,
			Description:        "Portable dashboard export",
			Folder:             "Operations",
			Tags:               []string{"noc", "edge"},
			RequiredPermission: requiredPerm,
			SchemaVersion:      1,
			Spec:               testDashboardSpec(),
		},
	}
	raw, err := json.Marshal(env)
	if err != nil {
		t.Fatalf("marshal native export envelope: %v", err)
	}
	return string(raw)
}

func loadMikrotikGraphsFixture(t *testing.T) []byte {
	t.Helper()
	path := filepath.Join("..", "..", "grafana", "mikrotik-metrics", "mikrotik-graphs.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return raw
}

func TestMonitoringDashboardsExport(t *testing.T) {
	actorID := uuid.NewString()
	repo := seedDashboardsForHandlerTests()
	repo.seed(domain.MonitoringDashboard{
		ID:                "custom-with-actor",
		UID:               "core-with-actor",
		Title:             "Core With Actor",
		Description:       "Has DB and actor fields",
		Folder:            "Operations",
		Tags:              []string{"core"},
		IsBuiltin:         false,
		BuiltinVersion:    0,
		SchemaVersion:     1,
		CreatedBy:         &actorID,
		CreatedByUsername: "alice",
		UpdatedBy:         &actorID,
		UpdatedByUsername: "alice",
		CreatedAt:         time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC),
		UpdatedAt:         time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC),
		Spec:              testDashboardSpec(),
	})
	repo.seed(domain.MonitoringDashboard{
		ID:            "custom-weird-uid",
		UID:           "Bad/UID\"Name\r\nTest",
		Title:         "Weird UID",
		Folder:        "Operations",
		SchemaVersion: 1,
		Spec:          testDashboardSpec(),
	})
	auditRepo := &fakeSyslogAuditLogRepo{}
	h := NewMonitoringDashboardsHandler(repo, auditRepo)
	viewer := testAPIUser("viewer", false, domain.PermissionMonitoringRead)
	sysReader := testAPIUser("sys", false, domain.PermissionMonitoringRead, domain.PermissionMonitoringSystemRead)

	// Resolves by ID and UID, returns valid Native Export Envelope, strips DB/actor fields.
	for _, key := range []string{"custom-with-actor", "core-with-actor"} {
		rec := httptest.NewRecorder()
		h.HandleExport(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodGet, "/api/v1/monitoring/dashboards/"+key+"/export", nil), viewer))
		if rec.Code != http.StatusOK {
			t.Fatalf("export(%s) status=%d body=%s", key, rec.Code, rec.Body.String())
		}
		if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
			t.Fatalf("export(%s) Content-Type=%q, want application/json", key, ct)
		}
		if cd := rec.Header().Get("Content-Disposition"); cd != "" {
			t.Fatalf("export(%s) unexpected Content-Disposition=%q without download=1", key, cd)
		}

		var env importer.ExportEnvelope
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatalf("decode envelope(%s): %v", key, err)
		}
		if env.Format != importer.NativeExportFormat || env.Version != importer.NativeExportVersion || env.ExportedAt.IsZero() {
			t.Fatalf("envelope metadata mismatch: %+v", env)
		}
		if env.Dashboard.UID != "core-with-actor" || env.Dashboard.Title != "Core With Actor" || len(env.Dashboard.Spec.Panels) != 1 {
			t.Fatalf("envelope dashboard mismatch: %+v", env.Dashboard)
		}

		var rawEnvelope struct {
			Dashboard map[string]any `json:"dashboard"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &rawEnvelope); err != nil {
			t.Fatalf("decode raw envelope(%s): %v", key, err)
		}
		for _, stripped := range []string{
			"id",
			"is_builtin",
			"builtin_version",
			"created_by",
			"created_by_username",
			"updated_by",
			"updated_by_username",
			"created_at",
			"updated_at",
		} {
			if _, exists := rawEnvelope.Dashboard[stripped]; exists {
				t.Fatalf("export(%s) leaked stripped field %q in dashboard JSON: %s", key, stripped, rec.Body.String())
			}
		}
	}

	// ?download=1 and ?download=true set Content-Disposition and X-Content-Type-Options: nosniff.
	for _, query := range []string{"?download=1", "?download=true"} {
		rec := httptest.NewRecorder()
		h.HandleExport(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodGet, "/api/v1/monitoring/dashboards/core-backbone/export"+query, nil), viewer))
		if rec.Code != http.StatusOK {
			t.Fatalf("download(%s) status=%d body=%s", query, rec.Code, rec.Body.String())
		}
		if got, want := rec.Header().Get("Content-Disposition"), `attachment; filename="core-backbone.theia-dashboard.json"`; got != want {
			t.Fatalf("download(%s) Content-Disposition=%q, want %q", query, got, want)
		}
		if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
			t.Fatalf("download(%s) X-Content-Type-Options=%q, want nosniff", query, got)
		}
	}

	// Filename sanitization removes slashes, quotes, and CRLF.
	rec := httptest.NewRecorder()
	h.HandleExport(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodGet, "/api/v1/monitoring/dashboards/custom-weird-uid/export?download=1", nil), viewer))
	if rec.Code != http.StatusOK {
		t.Fatalf("sanitized export status=%d body=%s", rec.Code, rec.Body.String())
	}
	if cd := rec.Header().Get("Content-Disposition"); cd != `attachment; filename="bad-uid-name-test.theia-dashboard.json"` {
		t.Fatalf("sanitized Content-Disposition=%q", cd)
	}

	// HEAD returns 200 with headers and an empty body.
	rec = httptest.NewRecorder()
	h.HandleExport(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodHead, "/api/v1/monitoring/dashboards/core-backbone/export?download=1", nil), viewer))
	if rec.Code != http.StatusOK {
		t.Fatalf("HEAD export status=%d", rec.Code)
	}
	if rec.Body.Len() != 0 {
		t.Fatalf("HEAD export body len=%d, want 0", rec.Body.Len())
	}
	if rec.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("HEAD Content-Type=%q, want application/json", rec.Header().Get("Content-Type"))
	}
	if rec.Header().Get("Content-Disposition") != `attachment; filename="core-backbone.theia-dashboard.json"` {
		t.Fatalf("HEAD Content-Disposition=%q", rec.Header().Get("Content-Disposition"))
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("HEAD X-Content-Type-Options=%q, want nosniff", rec.Header().Get("X-Content-Type-Options"))
	}

	// builtin-theia-metrics returns 403 insufficient_permissions without monitoring:system:read and 200 with it.
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		rec = httptest.NewRecorder()
		h.HandleExport(rec, withAuthenticatedRequest(httptest.NewRequest(method, "/api/v1/monitoring/dashboards/"+domain.BuiltinDashboardUIDTheiaMetrics+"/export", nil), viewer))
		if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), `"code":"insufficient_permissions"`) {
			t.Fatalf("%s restricted export without perm status=%d body=%s", method, rec.Code, rec.Body.String())
		}
		rec = httptest.NewRecorder()
		h.HandleExport(rec, withAuthenticatedRequest(httptest.NewRequest(method, "/api/v1/monitoring/dashboards/"+domain.BuiltinDashboardUIDTheiaMetrics+"/export", nil), sysReader))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s restricted export with perm status=%d body=%s", method, rec.Code, rec.Body.String())
		}
	}

	// Missing dashboard and extra path segment return 404 dashboard_not_found.
	for _, path := range []string{
		"/api/v1/monitoring/dashboards/does-not-exist/export",
		"/api/v1/monitoring/dashboards/core-backbone/export/extra",
	} {
		rec = httptest.NewRecorder()
		h.HandleExport(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodGet, path, nil), viewer))
		if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), `"code":"dashboard_not_found"`) {
			t.Fatalf("export(%s) status=%d body=%s", path, rec.Code, rec.Body.String())
		}
	}

	// Disallowed method returns 405; unconfigured store returns 503.
	rec = httptest.NewRecorder()
	h.HandleExport(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/dashboards/core-backbone/export", nil), viewer))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST export status=%d, want 405", rec.Code)
	}
	unconfigured := NewMonitoringDashboardsHandler(nil, nil)
	rec = httptest.NewRecorder()
	unconfigured.HandleExport(rec, httptest.NewRequest(http.MethodGet, "/api/v1/monitoring/dashboards/core-backbone/export", nil))
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"configured":false`) {
		t.Fatalf("unconfigured export status=%d body=%s", rec.Code, rec.Body.String())
	}

	if creates, updates, deletes := repo.mutationCounts(); creates != 0 || updates != 0 || deletes != 0 || len(auditRepo.list()) != 0 {
		t.Fatalf("export caused mutations creates=%d updates=%d deletes=%d audits=%d", creates, updates, deletes, len(auditRepo.list()))
	}
}

func TestMonitoringDashboardsRouter_CustomUIDExportDispatchesCleanly(t *testing.T) {
	repo := seedDashboardsForHandlerTests()
	repo.seed(domain.MonitoringDashboard{
		ID:            "custom-uid-export",
		UID:           "export",
		Title:         "Export Named Dashboard",
		Folder:        "Custom",
		IsBuiltin:     false,
		SchemaVersion: 1,
		Spec:          testDashboardSpec(),
	})

	handlers := buildRouteHandlers(routerDependencies{}, routerOptions{monitoringDashboardRepo: repo})
	itemHandler := handlers[routeHandlerMonitoringDashboardsItem]
	writer := testAPIUser("manager", false, domain.PermissionMonitoringRead, domain.PermissionDashboardsWrite)

	// GET /api/v1/monitoring/dashboards/export resolves uid:"export".
	rec := httptest.NewRecorder()
	itemHandler.ServeHTTP(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodGet, "/api/v1/monitoring/dashboards/export", nil), writer))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET uid=export status=%d body=%s", rec.Code, rec.Body.String())
	}
	var got domain.MonitoringDashboard
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode GET uid=export: %v", err)
	}
	if got.UID != "export" {
		t.Fatalf("GET uid=export got uid=%q", got.UID)
	}

	// PUT /api/v1/monitoring/dashboards/export updates uid:"export".
	rec = httptest.NewRecorder()
	itemHandler.ServeHTTP(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodPut, "/api/v1/monitoring/dashboards/export", strings.NewReader(`{"title":"Export Updated"}`)), writer))
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT uid=export status=%d body=%s", rec.Code, rec.Body.String())
	}

	// GET /api/v1/monitoring/dashboards/export/export exports uid:"export".
	rec = httptest.NewRecorder()
	itemHandler.ServeHTTP(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodGet, "/api/v1/monitoring/dashboards/export/export", nil), writer))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET uid=export/export status=%d body=%s", rec.Code, rec.Body.String())
	}
	var env importer.ExportEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode export envelope: %v", err)
	}
	if env.Format != importer.NativeExportFormat || env.Dashboard.UID != "export" || env.Dashboard.Title != "Export Updated" {
		t.Fatalf("GET uid=export/export envelope=%+v", env)
	}

	// HEAD /api/v1/monitoring/dashboards/export/export?download=1 returns headers and empty body.
	rec = httptest.NewRecorder()
	itemHandler.ServeHTTP(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodHead, "/api/v1/monitoring/dashboards/export/export?download=1", nil), writer))
	if rec.Code != http.StatusOK || rec.Body.Len() != 0 {
		t.Fatalf("HEAD uid=export/export status=%d bodyLen=%d", rec.Code, rec.Body.Len())
	}
	if cd := rec.Header().Get("Content-Disposition"); cd != `attachment; filename="export.theia-dashboard.json"` {
		t.Fatalf("HEAD uid=export/export Content-Disposition=%q", cd)
	}

	// DELETE /api/v1/monitoring/dashboards/export deletes uid:"export".
	rec = httptest.NewRecorder()
	itemHandler.ServeHTTP(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodDelete, "/api/v1/monitoring/dashboards/export", nil), writer))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE uid=export status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestMonitoringDashboardsImportPreview(t *testing.T) {
	repo := seedDashboardsForHandlerTests()
	// Seed non-prefixed built-in rows to exercise the handler's conflict and metadata-leak guards,
	// since domain validation forbids custom import UIDs starting with "builtin-".
	repo.seed(domain.MonitoringDashboard{
		ID:             "legacy-builtin-ops-id",
		UID:            "legacy-builtin-ops",
		Title:          "Legacy Built-in Ops",
		Folder:         "Devices",
		IsBuiltin:      true,
		BuiltinVersion: 1,
		SchemaVersion:  1,
		Spec:           testDashboardSpec(),
	})
	repo.seed(domain.MonitoringDashboard{
		ID:                 "legacy-builtin-metrics-id",
		UID:                "legacy-builtin-metrics",
		Title:              "Legacy Built-in Metrics",
		Folder:             "System",
		IsBuiltin:          true,
		BuiltinVersion:     1,
		RequiredPermission: domain.PermissionMonitoringSystemRead,
		SchemaVersion:      1,
		Spec:               testDashboardSpec(),
	})
	repo.seed(domain.MonitoringDashboard{
		ID:                 "restricted-custom-id",
		UID:                "restricted-custom-ops",
		Title:              "Restricted Custom Ops",
		Folder:             "System",
		IsBuiltin:          false,
		RequiredPermission: domain.PermissionMonitoringSystemRead,
		SchemaVersion:      1,
		Spec:               testDashboardSpec(),
	})
	auditRepo := &fakeSyslogAuditLogRepo{}
	h := NewMonitoringDashboardsHandler(repo, auditRepo)
	writer := testAPIUser("manager", false, domain.PermissionMonitoringRead, domain.PermissionDashboardsWrite)
	sysWriter := testAPIUser("admin", false, domain.PermissionMonitoringRead, domain.PermissionDashboardsWrite, domain.PermissionMonitoringSystemRead)

	// 1. Native export envelope (unwrapped).
	nativeEnv := testNativeExportEnvelopeJSON(t, "preview-native", "Preview Native", "")
	rec := httptest.NewRecorder()
	h.HandleImportPreview(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/dashboards/import/preview", strings.NewReader(nativeEnv)), writer))
	if rec.Code != http.StatusOK {
		t.Fatalf("preview native envelope status=%d body=%s", rec.Code, rec.Body.String())
	}
	var nativeRes importer.ImportResult
	if err := json.Unmarshal(rec.Body.Bytes(), &nativeRes); err != nil {
		t.Fatalf("decode native preview: %v", err)
	}
	if nativeRes.SourceFormat != importer.SourceFormatNative || nativeRes.GrafanaSchemaVersion != nil ||
		nativeRes.UIDConflict || nativeRes.ExistingDashboardIsBuiltin || nativeRes.Overwritten ||
		nativeRes.Summary.PanelsImported != 1 || nativeRes.Warnings == nil {
		t.Fatalf("unexpected native preview result: %+v", nativeRes)
	}

	// 2. Raw Theia dashboard JSON (has spec, no format envelope).
	specBytes, _ := json.Marshal(testDashboardSpec())
	rawTheia := `{"uid":"preview-raw","title":"Preview Raw","folder":"Custom","tags":["raw"],"schema_version":1,"spec":` + string(specBytes) + `}`
	rec = httptest.NewRecorder()
	h.HandleImportPreview(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/dashboards/import/preview", strings.NewReader(rawTheia)), writer))
	if rec.Code != http.StatusOK {
		t.Fatalf("preview raw json status=%d body=%s", rec.Code, rec.Body.String())
	}
	var rawRes importer.ImportResult
	if err := json.Unmarshal(rec.Body.Bytes(), &rawRes); err != nil {
		t.Fatalf("decode raw preview: %v", err)
	}
	if rawRes.SourceFormat != importer.SourceFormatNative || rawRes.Dashboard.UID != "preview-raw" || rawRes.Warnings == nil {
		t.Fatalf("unexpected raw preview result: %+v", rawRes)
	}

	// 3. Real Grafana JSON fixture (mikrotik-graphs.json).
	grafanaFixture := loadMikrotikGraphsFixture(t)
	rec = httptest.NewRecorder()
	h.HandleImportPreview(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/dashboards/import/preview", strings.NewReader(string(grafanaFixture))), writer))
	if rec.Code != http.StatusOK {
		t.Fatalf("preview grafana status=%d body=%s", rec.Code, rec.Body.String())
	}
	var grafanaRes importer.ImportResult
	if err := json.Unmarshal(rec.Body.Bytes(), &grafanaRes); err != nil {
		t.Fatalf("decode grafana preview: %v", err)
	}
	if grafanaRes.SourceFormat != importer.SourceFormatGrafana || grafanaRes.GrafanaSchemaVersion == nil || *grafanaRes.GrafanaSchemaVersion <= 0 {
		t.Fatalf("unexpected grafana preview metadata: format=%q schema=%v", grafanaRes.SourceFormat, grafanaRes.GrafanaSchemaVersion)
	}
	if grafanaRes.Summary.PanelsImported == 0 || grafanaRes.Summary.PanelsImported+grafanaRes.Summary.PanelsSkipped != grafanaRes.Summary.PanelsTotal || grafanaRes.Warnings == nil {
		t.Fatalf("unexpected grafana preview summary/warnings: summary=%+v warnings=%v", grafanaRes.Summary, grafanaRes.Warnings)
	}

	// 4. Wrapped payload as object and as JSON string with metadata overrides.
	wrappedObj := `{"title":"Override Title","folder":"NOC","uid":"wrapped-obj-uid","payload":` + nativeEnv + `}`
	rec = httptest.NewRecorder()
	h.HandleImportPreview(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/dashboards/import/preview", strings.NewReader(wrappedObj)), writer))
	if rec.Code != http.StatusOK {
		t.Fatalf("preview wrapped object status=%d body=%s", rec.Code, rec.Body.String())
	}
	var wrappedObjRes importer.ImportResult
	if err := json.Unmarshal(rec.Body.Bytes(), &wrappedObjRes); err != nil {
		t.Fatalf("decode wrapped obj preview: %v", err)
	}
	if wrappedObjRes.Dashboard.Title != "Override Title" || wrappedObjRes.Dashboard.Folder != "NOC" || wrappedObjRes.Dashboard.UID != "wrapped-obj-uid" {
		t.Fatalf("wrapped object overrides not applied: %+v", wrappedObjRes.Dashboard)
	}

	payloadStr, _ := json.Marshal(nativeEnv)
	wrappedStr := `{"uid":"wrapped-str-uid","payload":` + string(payloadStr) + `}`
	rec = httptest.NewRecorder()
	h.HandleImportPreview(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/dashboards/import/preview", strings.NewReader(wrappedStr)), writer))
	if rec.Code != http.StatusOK {
		t.Fatalf("preview wrapped string status=%d body=%s", rec.Code, rec.Body.String())
	}
	var wrappedStrRes importer.ImportResult
	if err := json.Unmarshal(rec.Body.Bytes(), &wrappedStrRes); err != nil {
		t.Fatalf("decode wrapped str preview: %v", err)
	}
	if wrappedStrRes.Dashboard.UID != "wrapped-str-uid" {
		t.Fatalf("wrapped string uid=%q, want wrapped-str-uid", wrappedStrRes.Dashboard.UID)
	}

	// 5. Conflict detection: custom, public built-in, and restricted dashboards (no existence or metadata leak).
	conflictCases := []struct {
		name         string
		uid          string
		user         *service.AuthenticatedUser
		wantConflict bool
		wantBuiltIn  bool
	}{
		{name: "custom conflict", uid: "core-backbone", user: writer, wantConflict: true, wantBuiltIn: false},
		{name: "public builtin conflict", uid: "legacy-builtin-ops", user: writer, wantConflict: true, wantBuiltIn: true},
		{name: "restricted builtin hides conflict and builtin without perm", uid: "legacy-builtin-metrics", user: writer, wantConflict: false, wantBuiltIn: false},
		{name: "restricted builtin shows conflict and builtin with perm", uid: "legacy-builtin-metrics", user: sysWriter, wantConflict: true, wantBuiltIn: true},
		{name: "restricted custom hides conflict without perm", uid: "restricted-custom-ops", user: writer, wantConflict: false, wantBuiltIn: false},
		{name: "restricted custom shows conflict with perm", uid: "restricted-custom-ops", user: sysWriter, wantConflict: true, wantBuiltIn: false},
	}
	for _, tc := range conflictCases {
		body := testNativeExportEnvelopeJSON(t, tc.uid, "Conflict Check", "")
		rec = httptest.NewRecorder()
		h.HandleImportPreview(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/dashboards/import/preview", strings.NewReader(body)), tc.user))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s status=%d body=%s", tc.name, rec.Code, rec.Body.String())
		}
		var res importer.ImportResult
		if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
			t.Fatalf("%s decode: %v", tc.name, err)
		}
		if res.UIDConflict != tc.wantConflict || res.ExistingDashboardIsBuiltin != tc.wantBuiltIn {
			t.Fatalf("%s uid_conflict=%v existing_builtin=%v, want %v/%v", tc.name, res.UIDConflict, res.ExistingDashboardIsBuiltin, tc.wantConflict, tc.wantBuiltIn)
		}
	}

	// 6. 400 on malformed JSON, invalid format, and reserved explicit UID overrides.
	badCases := []struct {
		name     string
		body     string
		wantCode string
	}{
		{name: "malformed json", body: `{bad json`, wantCode: "invalid_import_json"},
		{name: "empty body", body: `   `, wantCode: "invalid_import_json"},
		{name: "array root", body: `[]`, wantCode: "invalid_import_json"},
		{name: "null payload", body: `{"payload":null}`, wantCode: "invalid_import_json"},
		{name: "invalid format option", body: `{"format":"prometheus","payload":` + nativeEnv + `}`, wantCode: "unsupported_import_format"},
		{name: "unrecognized object", body: `{"foo":"bar"}`, wantCode: "unsupported_import_format"},
		{name: "reserved explicit uid import", body: `{"uid":"import","payload":` + nativeEnv + `}`, wantCode: "invalid_request"},
		{name: "reserved explicit uid presets", body: `{"uid":"presets","payload":` + nativeEnv + `}`, wantCode: "invalid_request"},
		{name: "reserved explicit uid builtin-x", body: `{"uid":"builtin-x","payload":` + nativeEnv + `}`, wantCode: "invalid_request"},
	}
	for _, tc := range badCases {
		rec = httptest.NewRecorder()
		h.HandleImportPreview(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/dashboards/import/preview", strings.NewReader(tc.body)), writer))
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"code":"`+tc.wantCode+`"`) {
			t.Fatalf("%s status=%d body=%s, want 400 %s", tc.name, rec.Code, rec.Body.String(), tc.wantCode)
		}
	}

	// 7. 403 on unpermitted required_permission.
	restrictedEnv := testNativeExportEnvelopeJSON(t, "restricted-preview", "Restricted Preview", domain.PermissionMonitoringSystemRead)
	rec = httptest.NewRecorder()
	h.HandleImportPreview(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/dashboards/import/preview", strings.NewReader(restrictedEnv)), writer))
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), `"code":"insufficient_permissions"`) {
		t.Fatalf("restricted preview status=%d body=%s, want 403 insufficient_permissions", rec.Code, rec.Body.String())
	}

	// 8. 413 on > 4 MiB payload.
	oversized := strings.Repeat(" ", int(dashboardImportMaxRequestBytes)+1)
	rec = httptest.NewRecorder()
	h.HandleImportPreview(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/dashboards/import/preview", strings.NewReader(oversized)), writer))
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized preview status=%d body=%s, want 413", rec.Code, rec.Body.String())
	}

	// Preview must perform zero DB writes and zero audit logs.
	if creates, updates, deletes := repo.mutationCounts(); creates != 0 || updates != 0 || deletes != 0 {
		t.Fatalf("preview mutated repo: creates=%d updates=%d deletes=%d", creates, updates, deletes)
	}
	if logs := auditRepo.list(); len(logs) != 0 {
		t.Fatalf("preview emitted unexpected audit logs: %+v", logs)
	}
}

func TestMonitoringDashboardsImportCommitAndRoundTrip(t *testing.T) {
	repo := seedDashboardsForHandlerTests()
	// Seed non-prefixed built-in rows to exercise overwrite protection and 403-before-400 ordering.
	repo.seed(domain.MonitoringDashboard{
		ID:             "legacy-builtin-ops-id",
		UID:            "legacy-builtin-ops",
		Title:          "Legacy Built-in Ops",
		Folder:         "Devices",
		IsBuiltin:      true,
		BuiltinVersion: 1,
		SchemaVersion:  1,
		Spec:           testDashboardSpec(),
	})
	repo.seed(domain.MonitoringDashboard{
		ID:                 "legacy-builtin-metrics-id",
		UID:                "legacy-builtin-metrics",
		Title:              "Legacy Built-in Metrics",
		Folder:             "System",
		IsBuiltin:          true,
		BuiltinVersion:     1,
		RequiredPermission: domain.PermissionMonitoringSystemRead,
		SchemaVersion:      1,
		Spec:               testDashboardSpec(),
	})
	repo.seed(domain.MonitoringDashboard{
		ID:                 "restricted-custom-id",
		UID:                "restricted-custom-ops",
		Title:              "Restricted Custom Ops",
		Folder:             "System",
		IsBuiltin:          false,
		RequiredPermission: domain.PermissionMonitoringSystemRead,
		SchemaVersion:      1,
		Spec:               testDashboardSpec(),
	})
	auditRepo := &fakeSyslogAuditLogRepo{}
	h := NewMonitoringDashboardsHandler(repo, auditRepo)
	writer := testAPIUser("manager", false, domain.PermissionMonitoringRead, domain.PermissionDashboardsWrite)
	sysWriter := testAPIUser("admin", false, domain.PermissionMonitoringRead, domain.PermissionDashboardsWrite, domain.PermissionMonitoringSystemRead)

	// 1. Export -> Import HTTP round-trip (wrapped payload as object with UID override).
	exportRec := httptest.NewRecorder()
	h.HandleExport(exportRec, withAuthenticatedRequest(httptest.NewRequest(http.MethodGet, "/api/v1/monitoring/dashboards/core-backbone/export", nil), writer))
	if exportRec.Code != http.StatusOK {
		t.Fatalf("export status=%d body=%s", exportRec.Code, exportRec.Body.String())
	}
	wrappedObjBody := `{"uid":"core-backbone-rt","title":"Core Backbone Roundtrip","payload":` + exportRec.Body.String() + `}`
	rec := httptest.NewRecorder()
	h.HandleImport(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/dashboards/import", strings.NewReader(wrappedObjBody)), writer))
	if rec.Code != http.StatusCreated {
		t.Fatalf("import round-trip status=%d body=%s", rec.Code, rec.Body.String())
	}
	var rtRes importer.ImportResult
	if err := json.Unmarshal(rec.Body.Bytes(), &rtRes); err != nil {
		t.Fatalf("decode round-trip import: %v", err)
	}
	if rtRes.SourceFormat != importer.SourceFormatNative || rtRes.Overwritten || rtRes.UIDConflict || rtRes.ExistingDashboardIsBuiltin ||
		rtRes.Dashboard.UID != "core-backbone-rt" || rtRes.Dashboard.Title != "Core Backbone Roundtrip" ||
		rtRes.Dashboard.IsBuiltin || rtRes.Dashboard.BuiltinVersion != 0 ||
		len(rtRes.Dashboard.Spec.Panels) != 1 ||
		rtRes.Dashboard.CreatedBy == nil || *rtRes.Dashboard.CreatedBy != writer.User.User.ID.String() {
		t.Fatalf("unexpected round-trip import result: %+v", rtRes)
	}

	// 2. Wrapped payload as JSON string.
	strPayloadEnv := testNativeExportEnvelopeJSON(t, "string-wrapped-uid", "String Wrapped", "")
	strPayloadEncoded, _ := json.Marshal(strPayloadEnv)
	rec = httptest.NewRecorder()
	h.HandleImport(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/dashboards/import", strings.NewReader(`{"payload":`+string(strPayloadEncoded)+`}`)), writer))
	if rec.Code != http.StatusCreated {
		t.Fatalf("import string payload status=%d body=%s", rec.Code, rec.Body.String())
	}

	// 3. Raw JSON import (unwrapped Native envelope).
	rawEnv := testNativeExportEnvelopeJSON(t, "raw-import-uid", "Raw Imported", "")
	rec = httptest.NewRecorder()
	h.HandleImport(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/dashboards/import", strings.NewReader(rawEnv)), writer))
	if rec.Code != http.StatusCreated {
		t.Fatalf("import raw json status=%d body=%s", rec.Code, rec.Body.String())
	}

	// 4. Grafana JSON import (mikrotik-graphs.json) returns 201 with summary, warnings, and audit log.
	grafanaFixture := loadMikrotikGraphsFixture(t)
	rec = httptest.NewRecorder()
	h.HandleImport(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/dashboards/import", strings.NewReader(string(grafanaFixture))), writer))
	if rec.Code != http.StatusCreated {
		t.Fatalf("import grafana status=%d body=%s", rec.Code, rec.Body.String())
	}
	var grafanaRes importer.ImportResult
	if err := json.Unmarshal(rec.Body.Bytes(), &grafanaRes); err != nil {
		t.Fatalf("decode grafana import: %v", err)
	}
	if grafanaRes.SourceFormat != importer.SourceFormatGrafana || grafanaRes.GrafanaSchemaVersion == nil ||
		grafanaRes.Summary.PanelsImported == 0 || grafanaRes.Warnings == nil || grafanaRes.Overwritten {
		t.Fatalf("unexpected grafana import result: %+v", grafanaRes)
	}

	// 5. overwrite: false on existing UID -> 409 dashboard_conflict.
	conflictBody := `{"overwrite":false,"payload":` + testNativeExportEnvelopeJSON(t, "core-backbone", "Conflict", "") + `}`
	rec = httptest.NewRecorder()
	h.HandleImport(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/dashboards/import", strings.NewReader(conflictBody)), writer))
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), `"code":"dashboard_conflict"`) {
		t.Fatalf("overwrite=false conflict status=%d body=%s, want 409 dashboard_conflict", rec.Code, rec.Body.String())
	}

	// 6. overwrite: true on custom dashboard -> 201 with overwritten: true, preserving ID.
	overwriteCustomBody := `{"overwrite":true,"payload":` + testNativeExportEnvelopeJSON(t, "core-backbone", "Core Backbone Overwritten", "") + `}`
	rec = httptest.NewRecorder()
	h.HandleImport(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/dashboards/import", strings.NewReader(overwriteCustomBody)), sysWriter))
	if rec.Code != http.StatusCreated {
		t.Fatalf("overwrite custom status=%d body=%s", rec.Code, rec.Body.String())
	}
	var overwrittenRes importer.ImportResult
	if err := json.Unmarshal(rec.Body.Bytes(), &overwrittenRes); err != nil {
		t.Fatalf("decode overwrite custom: %v", err)
	}
	if !overwrittenRes.Overwritten || overwrittenRes.Dashboard.ID != "custom-core" || overwrittenRes.Dashboard.Title != "Core Backbone Overwritten" {
		t.Fatalf("unexpected overwrite custom result: %+v", overwrittenRes)
	}

	// 7. overwrite: true on built-in -> 400 builtin_dashboard_protected.
	overwriteBuiltinBody := `{"overwrite":true,"payload":` + testNativeExportEnvelopeJSON(t, "legacy-builtin-ops", "Clobber Builtin", "") + `}`
	rec = httptest.NewRecorder()
	h.HandleImport(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/dashboards/import", strings.NewReader(overwriteBuiltinBody)), writer))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"code":"builtin_dashboard_protected"`) {
		t.Fatalf("overwrite builtin status=%d body=%s, want 400 builtin_dashboard_protected", rec.Code, rec.Body.String())
	}

	// 8. overwrite: true on restricted built-in without monitoring:system:read -> 403 BEFORE 400.
	overwriteRestrictedBody := `{"overwrite":true,"payload":` + testNativeExportEnvelopeJSON(t, "legacy-builtin-metrics", "Clobber Restricted", "") + `}`
	rec = httptest.NewRecorder()
	h.HandleImport(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/dashboards/import", strings.NewReader(overwriteRestrictedBody)), writer))
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), `"code":"insufficient_permissions"`) {
		t.Fatalf("overwrite restricted without perm status=%d body=%s, want 403 insufficient_permissions", rec.Code, rec.Body.String())
	}
	// With monitoring:system:read, hits 400 builtin_dashboard_protected.
	rec = httptest.NewRecorder()
	h.HandleImport(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/dashboards/import", strings.NewReader(overwriteRestrictedBody)), sysWriter))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"code":"builtin_dashboard_protected"`) {
		t.Fatalf("overwrite restricted with perm status=%d body=%s, want 400 builtin_dashboard_protected", rec.Code, rec.Body.String())
	}

	// 9. Explicit builtin-theia-metrics UID override is rejected before repo lookup as 400 invalid_request.
	explicitBuiltinBody := `{"overwrite":true,"uid":"` + domain.BuiltinDashboardUIDTheiaMetrics + `","payload":` + testNativeExportEnvelopeJSON(t, "safe-uid", "Safe", "") + `}`
	rec = httptest.NewRecorder()
	h.HandleImport(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/dashboards/import", strings.NewReader(explicitBuiltinBody)), writer))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"code":"invalid_request"`) {
		t.Fatalf("explicit builtin uid override status=%d body=%s, want 400 invalid_request", rec.Code, rec.Body.String())
	}

	// 10. Unpermitted required_permission in imported dashboard -> 403 insufficient_permissions.
	restrictedImport := testNativeExportEnvelopeJSON(t, "restricted-import-uid", "Restricted", domain.PermissionMonitoringSystemRead)
	rec = httptest.NewRecorder()
	h.HandleImport(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/dashboards/import", strings.NewReader(restrictedImport)), writer))
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), `"code":"insufficient_permissions"`) {
		t.Fatalf("restricted import status=%d body=%s, want 403 insufficient_permissions", rec.Code, rec.Body.String())
	}

	// 11. > 4 MiB payload -> 413 Request Entity Too Large.
	oversized := strings.Repeat(" ", int(dashboardImportMaxRequestBytes)+1)
	rec = httptest.NewRecorder()
	h.HandleImport(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/dashboards/import", strings.NewReader(oversized)), writer))
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized import status=%d body=%s, want 413", rec.Code, rec.Body.String())
	}

	// 12. Verify audit logs: exactly 5 successful imports (4 creates + 1 overwrite).
	logs := auditRepo.list()
	if len(logs) != 5 {
		t.Fatalf("import audit logs len=%d, want 5: %+v", len(logs), logs)
	}
	for i, entry := range logs {
		if entry.Action != "monitoring.dashboard_imported" || entry.Resource != "monitoring_dashboard" {
			t.Fatalf("audit[%d] unexpected action/resource: %+v", i, entry)
		}
	}
	if !strings.Contains(logs[3].MetadataJSON, `"source_format":"grafana"`) || !strings.Contains(logs[3].MetadataJSON, `"grafana_schema_version"`) {
		t.Fatalf("grafana audit metadata missing expected fields: %s", logs[3].MetadataJSON)
	}
	if !strings.Contains(logs[4].MetadataJSON, `"overwritten":true`) {
		t.Fatalf("overwrite audit metadata missing overwritten=true: %s", logs[4].MetadataJSON)
	}

	// 13. Unconfigured store returns 503.
	unconfigured := NewMonitoringDashboardsHandler(nil, nil)
	rec = httptest.NewRecorder()
	unconfigured.HandleImport(rec, httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/dashboards/import", strings.NewReader(rawEnv)))
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"configured":false`) {
		t.Fatalf("unconfigured import status=%d body=%s", rec.Code, rec.Body.String())
	}
}
