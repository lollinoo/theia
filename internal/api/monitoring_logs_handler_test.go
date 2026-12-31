package api

// This file exercises MonitoringLogsHandler REST, export, SSE live tail, and saved query behavior.

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/lollinoo/theia/internal/domain"
	"github.com/lollinoo/theia/internal/service"
	"github.com/lollinoo/theia/internal/victorialogs"
)

type fakeMonitoringLogsClient struct {
	mu             sync.Mutex
	configured     bool
	queryCalls     []victorialogs.QueryRequest
	streamCalls    []victorialogs.QueryRequest
	hitsCalls      []victorialogs.HitsRequest
	severityCalls  []victorialogs.LogQueryFilter
	topStatsCalls  []victorialogs.TopStatsRequest
	facetCalls     []victorialogs.FieldValuesRequest
	tailCalls      []victorialogs.TailRequest
	queryFn        func(context.Context, victorialogs.QueryRequest) (*victorialogs.QueryResult, error)
	streamQueryFn  func(context.Context, victorialogs.QueryRequest, func(victorialogs.LogEntry) error) (victorialogs.QueryMeta, error)
	hitsFn         func(context.Context, victorialogs.HitsRequest) (*victorialogs.HitsResult, error)
	severityFn     func(context.Context, victorialogs.LogQueryFilter, time.Time, time.Time) (victorialogs.LogSummaryCounts, error)
	topStatsFn     func(context.Context, victorialogs.TopStatsRequest) ([]victorialogs.StatBucket, error)
	fieldValuesFn  func(context.Context, victorialogs.FieldValuesRequest) ([]victorialogs.FacetValue, error)
	tailFn         func(context.Context, victorialogs.TailRequest, func(victorialogs.LogEntry) error) error
}

func newFakeMonitoringLogsClient() *fakeMonitoringLogsClient {
	return &fakeMonitoringLogsClient{configured: true}
}

func (c *fakeMonitoringLogsClient) Configured() bool { return c.configured }

func (c *fakeMonitoringLogsClient) Query(ctx context.Context, req victorialogs.QueryRequest) (*victorialogs.QueryResult, error) {
	c.mu.Lock()
	c.queryCalls = append(c.queryCalls, req)
	fn := c.queryFn
	c.mu.Unlock()
	if fn != nil {
		return fn(ctx, req)
	}
	return &victorialogs.QueryResult{}, nil
}

func (c *fakeMonitoringLogsClient) StreamQuery(ctx context.Context, req victorialogs.QueryRequest, onEntry func(victorialogs.LogEntry) error) (victorialogs.QueryMeta, error) {
	c.mu.Lock()
	c.streamCalls = append(c.streamCalls, req)
	fn := c.streamQueryFn
	c.mu.Unlock()
	if fn != nil {
		return fn(ctx, req, onEntry)
	}
	return victorialogs.QueryMeta{}, nil
}

func (c *fakeMonitoringLogsClient) Hits(ctx context.Context, req victorialogs.HitsRequest) (*victorialogs.HitsResult, error) {
	c.mu.Lock()
	c.hitsCalls = append(c.hitsCalls, req)
	fn := c.hitsFn
	c.mu.Unlock()
	if fn != nil {
		return fn(ctx, req)
	}
	return &victorialogs.HitsResult{}, nil
}

func (c *fakeMonitoringLogsClient) SeverityCounts(ctx context.Context, filter victorialogs.LogQueryFilter, start, end time.Time) (victorialogs.LogSummaryCounts, error) {
	c.mu.Lock()
	c.severityCalls = append(c.severityCalls, filter)
	fn := c.severityFn
	c.mu.Unlock()
	if fn != nil {
		return fn(ctx, filter, start, end)
	}
	return victorialogs.LogSummaryCounts{}, nil
}

func (c *fakeMonitoringLogsClient) TopStats(ctx context.Context, req victorialogs.TopStatsRequest) ([]victorialogs.StatBucket, error) {
	c.mu.Lock()
	c.topStatsCalls = append(c.topStatsCalls, req)
	fn := c.topStatsFn
	c.mu.Unlock()
	if fn != nil {
		return fn(ctx, req)
	}
	return nil, nil
}

func (c *fakeMonitoringLogsClient) FieldValues(ctx context.Context, req victorialogs.FieldValuesRequest) ([]victorialogs.FacetValue, error) {
	c.mu.Lock()
	c.facetCalls = append(c.facetCalls, req)
	fn := c.fieldValuesFn
	c.mu.Unlock()
	if fn != nil {
		return fn(ctx, req)
	}
	return nil, nil
}

func (c *fakeMonitoringLogsClient) Tail(ctx context.Context, req victorialogs.TailRequest, onEntry func(victorialogs.LogEntry) error) error {
	c.mu.Lock()
	c.tailCalls = append(c.tailCalls, req)
	fn := c.tailFn
	c.mu.Unlock()
	if fn != nil {
		return fn(ctx, req, onEntry)
	}
	<-ctx.Done()
	return ctx.Err()
}

func (c *fakeMonitoringLogsClient) totalCalls() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.queryCalls) + len(c.streamCalls) + len(c.hitsCalls) +
		len(c.severityCalls) + len(c.topStatsCalls) + len(c.facetCalls) + len(c.tailCalls)
}

type fakeMonitoringDeviceLister struct {
	devices []domain.Device
	err     error
}

func (l *fakeMonitoringDeviceLister) GetAllDevices(context.Context) ([]domain.Device, error) {
	return l.devices, l.err
}

type fakeMonitoringCanvasMapRepo struct {
	domain.CanvasMapRepository
	maps        map[uuid.UUID]domain.CanvasMap
	memberships map[uuid.UUID]domain.CanvasMapMembership
}

func (r *fakeMonitoringCanvasMapRepo) GetByID(id uuid.UUID) (domain.CanvasMap, error) {
	m, ok := r.maps[id]
	if !ok {
		return domain.CanvasMap{}, errors.New("map not found")
	}
	return m, nil
}

func (r *fakeMonitoringCanvasMapRepo) GetMembership(id uuid.UUID) (domain.CanvasMapMembership, error) {
	mem, ok := r.memberships[id]
	if !ok {
		return domain.CanvasMapMembership{}, errors.New("membership not found")
	}
	return mem, nil
}

type fakeSavedLogQueryRepo struct {
	mu    sync.Mutex
	items map[string]domain.SavedLogQuery
	order []string
}

func newFakeSavedLogQueryRepo() *fakeSavedLogQueryRepo {
	return &fakeSavedLogQueryRepo{items: make(map[string]domain.SavedLogQuery)}
}

func (r *fakeSavedLogQueryRepo) ListVisible(_ context.Context, userID string) ([]domain.SavedLogQuery, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]domain.SavedLogQuery, 0)
	for _, id := range r.order {
		item, ok := r.items[id]
		if !ok {
			continue
		}
		if item.IsShared || (item.CreatedBy != nil && *item.CreatedBy == userID) {
			out = append(out, item)
		}
	}
	return out, nil
}

func (r *fakeSavedLogQueryRepo) GetByID(_ context.Context, id string) (*domain.SavedLogQuery, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	item, ok := r.items[id]
	if !ok {
		return nil, domain.ErrSavedLogQueryNotFound
	}
	cp := item
	return &cp, nil
}

func (r *fakeSavedLogQueryRepo) CountPersonalByUser(_ context.Context, userID string) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	count := 0
	for _, item := range r.items {
		if !item.IsShared && item.CreatedBy != nil && *item.CreatedBy == userID {
			count++
		}
	}
	return count, nil
}

func (r *fakeSavedLogQueryRepo) Create(_ context.Context, query *domain.SavedLogQuery) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if query.ID == "" {
		query.ID = uuid.NewString()
	}
	r.items[query.ID] = *query
	r.order = append(r.order, query.ID)
	return nil
}

func (r *fakeSavedLogQueryRepo) Update(_ context.Context, query *domain.SavedLogQuery) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.items[query.ID]; !ok {
		return domain.ErrSavedLogQueryNotFound
	}
	r.items[query.ID] = *query
	return nil
}

func (r *fakeSavedLogQueryRepo) Delete(_ context.Context, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.items[id]; !ok {
		return domain.ErrSavedLogQueryNotFound
	}
	delete(r.items, id)
	return nil
}

// sseTestResponseWriter is a mutex-guarded ResponseWriter implementing http.Flusher for race-free SSE assertions.
type sseTestResponseWriter struct {
	mu      sync.Mutex
	header  http.Header
	code    int
	buf     bytes.Buffer
	flushed chan struct{}
}

func newSSETestResponseWriter() *sseTestResponseWriter {
	return &sseTestResponseWriter{
		header:  make(http.Header),
		flushed: make(chan struct{}, 64),
	}
}

func (w *sseTestResponseWriter) Header() http.Header { return w.header }

func (w *sseTestResponseWriter) WriteHeader(code int) {
	w.mu.Lock()
	w.code = code
	w.mu.Unlock()
}

func (w *sseTestResponseWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.code == 0 {
		w.code = http.StatusOK
	}
	return w.buf.Write(p)
}

func (w *sseTestResponseWriter) Flush() {
	select {
	case w.flushed <- struct{}{}:
	default:
	}
}

func (w *sseTestResponseWriter) snapshot() (int, string, http.Header) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.code, w.buf.String(), w.header.Clone()
}

func (w *sseTestResponseWriter) waitFor(t *testing.T, substr string, timeout time.Duration) string {
	t.Helper()
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	for {
		w.mu.Lock()
		body := w.buf.String()
		w.mu.Unlock()
		if strings.Contains(body, substr) {
			return body
		}
		select {
		case <-w.flushed:
		case <-deadline.C:
			t.Fatalf("timed out waiting for %q in SSE body:\n%s", substr, body)
		}
	}
}

func newMonitoringLogsTestRouter(
	auth *fakeAPIAuthProvider,
	client MonitoringLogsClient,
	savedRepo SavedLogQueryRepository,
	shutdownCh <-chan struct{},
	allowedOrigins []string,
) http.Handler {
	return NewRouter(
		nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, "", nil, nil,
		WithSecurity(SecurityConfig{AllowedOrigins: allowedOrigins}),
		withAuthProvider(auth),
		WithMonitoringLogsClient(client),
		WithSavedLogQueryRepository(savedRepo),
		WithShutdownSignal(shutdownCh),
	)
}

func withAuthenticatedRequest(req *http.Request, user *service.AuthenticatedUser) *http.Request {
	return req.WithContext(withAuthenticatedUser(req.Context(), user))
}

func TestMonitoringLogsRouterRBACAndUnconfigured(t *testing.T) {
	client := newFakeMonitoringLogsClient()
	client.queryFn = func(_ context.Context, req victorialogs.QueryRequest) (*victorialogs.QueryResult, error) {
		return &victorialogs.QueryResult{
			Entries: []victorialogs.LogEntry{{
				Timestamp:  time.Date(2026, 12, 31, 3, 0, 0, 0, time.UTC),
				Message:    "link up",
				SourceType: req.Filter.SourceTypes[0],
				Severity:   victorialogs.SeverityInfo,
				Topic:      "interface",
			}},
		}, nil
	}

	auth := newFakeAPIAuthProvider()
	auth.setSession("no-logs", "csrf-no-logs", testAPIUser("nologs", false, domain.PermissionMonitoringRead))
	auth.setSession("logs-only", "csrf-logs", testAPIUser("reader", false, domain.PermissionLogsRead))
	auth.setSession("sys-reader", "csrf-sys", testAPIUser("sys", false, domain.PermissionLogsRead, domain.PermissionMonitoringSystemRead))
	router := newMonitoringLogsTestRouter(auth, client, newFakeSavedLogQueryRepo(), nil, nil)

	// Missing logs:read is rejected on all query endpoints.
	req := httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/logs/query", strings.NewReader(`{}`))
	addSessionCookie(req, "no-logs")
	addCSRFCookieAndHeader(req, "csrf-no-logs")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("missing logs:read status = %d, want 403; body=%s", rec.Code, rec.Body.String())
	}

	// Omitted source_type defaults to syslog.
	req = httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/logs/query", strings.NewReader(`{}`))
	addSessionCookie(req, "logs-only")
	addCSRFCookieAndHeader(req, "csrf-logs")
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("default query status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	if len(client.queryCalls) != 1 || !sameStringSlice(client.queryCalls[0].Filter.SourceTypes, []string{victorialogs.SourceTypeSyslog}) {
		t.Fatalf("default SourceTypes = %#v, want [syslog]", client.queryCalls)
	}

	// source_type=theia_backend or all returns 403 without monitoring:system:read.
	for _, st := range []string{"theia_backend", "all"} {
		req = httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/logs/query", strings.NewReader(fmt.Sprintf(`{"source_type":%q}`, st)))
		addSessionCookie(req, "logs-only")
		addCSRFCookieAndHeader(req, "csrf-logs")
		rec = httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("source_type=%s without monitoring:system:read status = %d, want 403; body=%s", st, rec.Code, rec.Body.String())
		}
	}

	// With monitoring:system:read both succeed and expand source types properly.
	for _, tc := range []struct {
		sourceType string
		want       []string
	}{
		{"theia_backend", []string{victorialogs.SourceTypeTheiaBackend}},
		{"all", []string{victorialogs.SourceTypeSyslog, victorialogs.SourceTypeTheiaBackend}},
	} {
		req = httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/logs/query", strings.NewReader(fmt.Sprintf(`{"source_type":%q}`, tc.sourceType)))
		addSessionCookie(req, "sys-reader")
		addCSRFCookieAndHeader(req, "csrf-sys")
		rec = httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("source_type=%s with monitoring:system:read status = %d, want 200; body=%s", tc.sourceType, rec.Code, rec.Body.String())
		}
		last := client.queryCalls[len(client.queryCalls)-1]
		if !sameStringSlice(last.Filter.SourceTypes, tc.want) {
			t.Fatalf("source_type=%s resolved = %#v, want %#v", tc.sourceType, last.Filter.SourceTypes, tc.want)
		}
	}

	// Unconfigured VictoriaLogs returns 503 with code & configured:false on REST and tail endpoints.
	unconfClient := &fakeMonitoringLogsClient{configured: false}
	unconfRouter := newMonitoringLogsTestRouter(auth, unconfClient, newFakeSavedLogQueryRepo(), nil, nil)
	for _, tc := range []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodPost, "/api/v1/monitoring/logs/query", `{}`},
		{http.MethodPost, "/api/v1/monitoring/logs/histogram", `{}`},
		{http.MethodPost, "/api/v1/monitoring/logs/aggregations", `{}`},
		{http.MethodPost, "/api/v1/monitoring/logs/export", `{"format":"csv"}`},
		{http.MethodGet, "/api/v1/monitoring/logs/tail", ""},
	} {
		t.Run("unconfigured_"+tc.path, func(t *testing.T) {
			var bodyReader *strings.Reader
			if tc.body != "" {
				bodyReader = strings.NewReader(tc.body)
			} else {
				bodyReader = strings.NewReader("")
			}
			r := httptest.NewRequest(tc.method, tc.path, bodyReader)
			addSessionCookie(r, "logs-only")
			if tc.method == http.MethodPost {
				addCSRFCookieAndHeader(r, "csrf-logs")
			}
			w := httptest.NewRecorder()
			unconfRouter.ServeHTTP(w, r)
			if w.Code != http.StatusServiceUnavailable {
				t.Fatalf("status = %d, want 503; body=%s", w.Code, w.Body.String())
			}
			var resp map[string]any
			if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
				t.Fatalf("decode 503 JSON: %v", err)
			}
			if resp["code"] != "victorialogs_not_configured" || resp["configured"] != false {
				t.Fatalf("503 payload = %#v", resp)
			}
		})
	}
}

func TestMonitoringLogsHistogramAndAggregations(t *testing.T) {
	devID := uuid.New()
	client := newFakeMonitoringLogsClient()
	client.hitsFn = func(_ context.Context, req victorialogs.HitsRequest) (*victorialogs.HitsResult, error) {
		return &victorialogs.HitsResult{
			Timestamps: []time.Time{time.Date(2026, 12, 31, 2, 0, 0, 0, time.UTC)},
			Series: []victorialogs.HitsSeries{
				{Key: devID.String(), Values: []int64{4}, Total: 4},
			},
		}, nil
	}
	client.severityFn = func(_ context.Context, _ victorialogs.LogQueryFilter, _, _ time.Time) (victorialogs.LogSummaryCounts, error) {
		return victorialogs.LogSummaryCounts{
			Filtered:      4,
			CriticalError: 1,
			Warning:       1,
			BySeverity:    map[string]int64{victorialogs.SeverityError: 1, victorialogs.SeverityWarning: 1, victorialogs.SeverityInfo: 2},
		}, nil
	}
	client.topStatsFn = func(_ context.Context, req victorialogs.TopStatsRequest) ([]victorialogs.StatBucket, error) {
		if req.Field == "topic" {
			return []victorialogs.StatBucket{{Key: "bgp", Count: 3}}, nil
		}
		return []victorialogs.StatBucket{{Key: devID.String(), Count: 4}}, nil
	}
	client.fieldValuesFn = func(_ context.Context, req victorialogs.FieldValuesRequest) ([]victorialogs.FacetValue, error) {
		if req.Field == "topic" {
			return []victorialogs.FacetValue{{Value: "bgp", Hits: 3}, {Value: "system", Hits: 1}}, nil
		}
		return []victorialogs.FacetValue{{Value: "mikrotik", Hits: 4}}, nil
	}

	deviceLister := &fakeMonitoringDeviceLister{
		devices: []domain.Device{{ID: devID, Hostname: "core-r1", IP: "10.0.0.1", Vendor: "mikrotik"}},
	}
	handler := NewMonitoringLogsHandler(client, newFakeSavedLogQueryRepo(), deviceLister, nil, nil)
	user := testAPIUser("ops", false, domain.PermissionLogsRead)

	// Histogram with group_by=device_id resolves device hostname labels.
	req := withAuthenticatedRequest(
		httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/logs/histogram", strings.NewReader(`{"group_by":"device_id","step":"1m"}`)),
		user,
	)
	rec := httptest.NewRecorder()
	handler.HandleHistogram(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("HandleHistogram status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	var histResp LogHistogramResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &histResp); err != nil {
		t.Fatalf("decode histogram: %v", err)
	}
	if len(histResp.Series) != 1 || histResp.Series[0].Label != "core-r1" || histResp.StepSeconds != 60 {
		t.Fatalf("histogram response = %+v", histResp)
	}

	// Aggregations enriches top_devices with hostname, IP, and vendor.
	req = withAuthenticatedRequest(
		httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/logs/aggregations", strings.NewReader(`{"top_limit":5,"facet_limit":10}`)),
		user,
	)
	rec = httptest.NewRecorder()
	handler.HandleAggregations(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("HandleAggregations status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	var aggResp LogAggregationsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &aggResp); err != nil {
		t.Fatalf("decode aggregations: %v", err)
	}
	if len(aggResp.TopDevices) != 1 || aggResp.TopDevices[0].Label != "core-r1" || aggResp.TopDevices[0].Extra == nil || aggResp.TopDevices[0].Extra.IP != "10.0.0.1" {
		t.Fatalf("top_devices = %+v", aggResp.TopDevices)
	}
	if len(aggResp.TopTopics) != 1 || aggResp.TopTopics[0].Key != "bgp" {
		t.Fatalf("top_topics = %+v", aggResp.TopTopics)
	}
	if !sameStringSlice(aggResp.Facets.Vendors, []string{"mikrotik"}) {
		t.Fatalf("facets.vendors = %#v", aggResp.Facets.Vendors)
	}
	if !sameStringSlice(aggResp.Facets.Severities, []string{"error", "warning", "info"}) {
		t.Fatalf("facets.severities = %#v", aggResp.Facets.Severities)
	}
}

func TestMonitoringLogsDeviceScopeIntersectionAndEmptyShortCircuit(t *testing.T) {
	mapID := uuid.New()
	areaID := uuid.New()
	otherAreaID := uuid.New()
	devA := uuid.New()
	devB := uuid.New()
	devGhost := uuid.New()
	devOutside := uuid.New()

	canvasRepo := &fakeMonitoringCanvasMapRepo{
		maps: map[uuid.UUID]domain.CanvasMap{mapID: {ID: mapID, Name: "Core"}},
		memberships: map[uuid.UUID]domain.CanvasMapMembership{
			mapID: {
				Devices: []domain.CanvasMapDeviceMembership{
					{DeviceID: devA, Role: domain.CanvasMapDeviceRoleBase},
					{DeviceID: devB, Role: domain.CanvasMapDeviceRoleBase},
					{DeviceID: devGhost, Role: domain.CanvasMapDeviceRoleGhost},
				},
			},
		},
	}
	deviceLister := &fakeMonitoringDeviceLister{
		devices: []domain.Device{
			{ID: devA, Hostname: "a", AreaIDs: []uuid.UUID{areaID}},
			{ID: devB, Hostname: "b", AreaIDs: []uuid.UUID{otherAreaID}},
			{ID: devGhost, Hostname: "ghost", AreaIDs: []uuid.UUID{areaID}},
			{ID: devOutside, Hostname: "out", AreaIDs: []uuid.UUID{areaID}},
		},
	}

	client := newFakeMonitoringLogsClient()
	handler := NewMonitoringLogsHandler(client, newFakeSavedLogQueryRepo(), deviceLister, canvasRepo, nil)
	user := testAPIUser("ops", false, domain.PermissionLogsRead)

	// Disjoint map_id + area_ids + device_ids short-circuits cleanly without calling VictoriaLogs.
	body := fmt.Sprintf(`{"map_id":%q,"area_ids":[%q],"device_ids":[%q]}`, mapID, areaID, devB)
	for _, tc := range []struct {
		name string
		path string
		body string
		call func(http.ResponseWriter, *http.Request)
	}{
		{"query", "/api/v1/monitoring/logs/query", body, handler.HandleQuery},
		{"histogram", "/api/v1/monitoring/logs/histogram", body, handler.HandleHistogram},
		{"aggregations", "/api/v1/monitoring/logs/aggregations", body, handler.HandleAggregations},
		{"export", "/api/v1/monitoring/logs/export", fmt.Sprintf(`{"format":"json","map_id":%q,"area_ids":[%q],"device_ids":[%q]}`, mapID, areaID, devB), handler.HandleExport},
	} {
		t.Run("empty_"+tc.name, func(t *testing.T) {
			req := withAuthenticatedRequest(httptest.NewRequest(http.MethodPost, tc.path, strings.NewReader(tc.body)), user)
			rec := httptest.NewRecorder()
			tc.call(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
			}
		})
	}
	if calls := client.totalCalls(); calls != 0 {
		t.Fatalf("VictoriaLogs called %d times on empty scope intersection, want 0", calls)
	}

	// Non-empty intersection excludes ghost map members and devices outside the area/map.
	nonEmpty := fmt.Sprintf(`{"map_id":%q,"area_ids":[%q],"device_ids":[%q,%q,%q]}`, mapID, areaID, devA, devGhost, devOutside)
	req := withAuthenticatedRequest(httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/logs/query", strings.NewReader(nonEmpty)), user)
	rec := httptest.NewRecorder()
	handler.HandleQuery(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("non-empty intersection status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	if len(client.queryCalls) != 1 || !sameStringSlice(client.queryCalls[0].Filter.DeviceIDs, []string{devA.String()}) {
		t.Fatalf("resolved DeviceIDs = %#v, want [%s]", client.queryCalls, devA.String())
	}
}

func TestMonitoringLogsExportCSVFormulaNeutralizationJSONLimitAndRateLimit(t *testing.T) {
	now := time.Date(2026, 12, 31, 3, 15, 0, 0, time.UTC)
	entries := []victorialogs.LogEntry{
		{Timestamp: now, SourceType: victorialogs.SourceTypeSyslog, Severity: victorialogs.SeverityError, Topic: "system", Topics: "system,error", Hostname: "=CMD", Message: "=CMD|' /C calc'!A0"},
		{Timestamp: now, SourceType: victorialogs.SourceTypeSyslog, Severity: victorialogs.SeverityWarning, Topic: "system", Hostname: "+1", Message: "-1"},
		{Timestamp: now, SourceType: victorialogs.SourceTypeSyslog, Severity: victorialogs.SeverityInfo, Topic: "system", Hostname: "@SUM", Message: "\t=1"},
		{Timestamp: now, SourceType: victorialogs.SourceTypeSyslog, Severity: victorialogs.SeverityInfo, Topic: "system", Hostname: " =1", Message: "normal message"},
	}

	client := newFakeMonitoringLogsClient()
	client.streamQueryFn = func(_ context.Context, _ victorialogs.QueryRequest, onEntry func(victorialogs.LogEntry) error) (victorialogs.QueryMeta, error) {
		for _, e := range entries {
			if err := onEntry(e); err != nil {
				return victorialogs.QueryMeta{}, err
			}
		}
		return victorialogs.QueryMeta{}, nil
	}

	handler := NewMonitoringLogsHandler(client, newFakeSavedLogQueryRepo(), nil, nil, nil)
	handler.now = func() time.Time { return now }
	userA := testAPIUser("alice", false, domain.PermissionLogsRead)
	userB := testAPIUser("bob", false, domain.PermissionLogsRead)

	// CSV export neutralizes formula injection prefixes.
	req := withAuthenticatedRequest(httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/logs/export", strings.NewReader(`{"format":"csv","limit":10000}`)), userA)
	rec := httptest.NewRecorder()
	handler.HandleExport(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("CSV export status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/csv") {
		t.Fatalf("Content-Type = %q, want text/csv", ct)
	}
	if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Fatalf("X-Content-Type-Options = %q, want nosniff", got)
	}
	rows, err := csv.NewReader(strings.NewReader(rec.Body.String())).ReadAll()
	if err != nil {
		t.Fatalf("parse CSV: %v", err)
	}
	if len(rows) != 5 {
		t.Fatalf("CSV row count = %d, want 5", len(rows))
	}
	// Column 6 is hostname, column 12 is message.
	wantPairs := [][2]string{
		{"'=CMD", "'=CMD|' /C calc'!A0"},
		{"'+1", "'-1"},
		{"'@SUM", "'\t=1"},
		{"' =1", "normal message"},
	}
	for i, want := range wantPairs {
		if rows[i+1][6] != want[0] || rows[i+1][12] != want[1] {
			t.Fatalf("row %d hostname/message = %q / %q, want %q / %q", i+1, rows[i+1][6], rows[i+1][12], want[0], want[1])
		}
	}

	// JSON export returns raw entries (not CSV-quoted).
	req = withAuthenticatedRequest(httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/logs/export", strings.NewReader(`{"format":"json"}`)), userA)
	rec = httptest.NewRecorder()
	handler.HandleExport(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("JSON export status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Fatalf("Content-Type = %q, want application/json", ct)
	}
	var exported []LogEntryDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &exported); err != nil {
		t.Fatalf("decode JSON export: %v", err)
	}
	if len(exported) != 4 || exported[0].Hostname != "=CMD" {
		t.Fatalf("JSON export unexpected payload: %+v", exported)
	}

	// Limit above 10,000 is rejected with 400.
	req = withAuthenticatedRequest(httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/logs/export", strings.NewReader(`{"format":"csv","limit":10001}`)), userA)
	rec = httptest.NewRecorder()
	handler.HandleExport(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("limit=10001 status = %d, want 400; body=%s", rec.Code, rec.Body.String())
	}

	// Per-user rate limit: userA already used 2 valid exports; 8 more succeed, 11th returns 429.
	for i := 3; i <= monitoringLogsExportRateLimit; i++ {
		req = withAuthenticatedRequest(httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/logs/export", strings.NewReader(`{"format":"json"}`)), userA)
		rec = httptest.NewRecorder()
		handler.HandleExport(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("export #%d status = %d, want 200", i, rec.Code)
		}
	}
	req = withAuthenticatedRequest(httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/logs/export", strings.NewReader(`{"format":"json"}`)), userA)
	rec = httptest.NewRecorder()
	handler.HandleExport(rec, req)
	if rec.Code != http.StatusTooManyRequests || !strings.Contains(rec.Body.String(), "export_rate_limited") {
		t.Fatalf("11th export status=%d body=%s, want 429 export_rate_limited", rec.Code, rec.Body.String())
	}

	// Different user is unaffected by userA's export rate limit.
	req = withAuthenticatedRequest(httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/logs/export", strings.NewReader(`{"format":"json"}`)), userB)
	rec = httptest.NewRecorder()
	handler.HandleExport(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("userB export status = %d, want 200", rec.Code)
	}
}

func TestMonitoringLogsTailSSEEventsErrorShutdownCapAndOrigin(t *testing.T) {
	t.Run("connected log and error events plus content type", func(t *testing.T) {
		client := newFakeMonitoringLogsClient()
		client.tailFn = func(_ context.Context, _ victorialogs.TailRequest, onEntry func(victorialogs.LogEntry) error) error {
			if err := onEntry(victorialogs.LogEntry{
				Timestamp:  time.Date(2026, 12, 31, 3, 20, 0, 0, time.UTC),
				Message:    "bgp session up",
				SourceType: victorialogs.SourceTypeSyslog,
				Severity:   victorialogs.SeverityInfo,
				Topic:      "bgp",
			}); err != nil {
				return err
			}
			return errors.New("upstream closed")
		}
		auth := newFakeAPIAuthProvider()
		auth.setSession("tail-ok", "csrf-tail", testAPIUser("tail", false, domain.PermissionLogsRead))
		router := newMonitoringLogsTestRouter(auth, client, newFakeSavedLogQueryRepo(), nil, []string{"https://ops.example"})

		req := httptest.NewRequest(http.MethodGet, "/api/v1/monitoring/logs/tail?start_offset=10s&refresh_interval=1s", nil)
		req.Header.Set("Origin", "https://ops.example")
		addSessionCookie(req, "tail-ok")
		rec := newSSETestResponseWriter()
		router.ServeHTTP(rec, req)

		code, body, hdr := rec.snapshot()
		if code != http.StatusOK {
			t.Fatalf("status = %d, want 200; body=%s", code, body)
		}
		if ct := hdr.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
			t.Fatalf("Content-Type = %q, want text/event-stream", ct)
		}
		if hdr.Get("Access-Control-Allow-Origin") != "https://ops.example" {
			t.Fatalf("ACAO = %q, want https://ops.example", hdr.Get("Access-Control-Allow-Origin"))
		}
		for _, want := range []string{"event: connected\n", "event: log\n", "bgp session up", "event: error\n", "tail_stream_error"} {
			if !strings.Contains(body, want) {
				t.Fatalf("SSE body missing %q:\n%s", want, body)
			}
		}
	})

	t.Run("cross-origin request is rejected with 403", func(t *testing.T) {
		auth := newFakeAPIAuthProvider()
		auth.setSession("tail-ok", "csrf-tail", testAPIUser("tail", false, domain.PermissionLogsRead))
		router := newMonitoringLogsTestRouter(auth, newFakeMonitoringLogsClient(), newFakeSavedLogQueryRepo(), nil, []string{"https://ops.example"})

		req := httptest.NewRequest(http.MethodGet, "/api/v1/monitoring/logs/tail", nil)
		req.Header.Set("Origin", "https://evil.example")
		addSessionCookie(req, "tail-ok")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("cross-origin tail status = %d, want 403; body=%s", rec.Code, rec.Body.String())
		}
	})

	t.Run("immediate exit on shutdownCh", func(t *testing.T) {
		shutdownCh := make(chan struct{})
		client := newFakeMonitoringLogsClient()
		handler := NewMonitoringLogsHandler(client, newFakeSavedLogQueryRepo(), nil, nil, shutdownCh)
		user := testAPIUser("shutdown-user", false, domain.PermissionLogsRead)
		rec := newSSETestResponseWriter()
		done := make(chan struct{})

		go func() {
			defer close(done)
			req := withAuthenticatedRequest(httptest.NewRequest(http.MethodGet, "/api/v1/monitoring/logs/tail", nil), user)
			handler.HandleTail(rec, req)
		}()

		rec.waitFor(t, "event: connected\n", 2*time.Second)
		close(shutdownCh)
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatal("HandleTail did not exit promptly after shutdownCh closed")
		}
	})

	t.Run("concurrent per-user stream cap returns 429", func(t *testing.T) {
		shutdownCh := make(chan struct{})
		client := newFakeMonitoringLogsClient()
		handler := NewMonitoringLogsHandler(client, newFakeSavedLogQueryRepo(), nil, nil, shutdownCh)
		user := testAPIUser("cap-user", false, domain.PermissionLogsRead)

		var wg sync.WaitGroup
		for i := 0; i < monitoringLogsMaxUserTail; i++ {
			rec := newSSETestResponseWriter()
			wg.Add(1)
			go func(w *sseTestResponseWriter) {
				defer wg.Done()
				req := withAuthenticatedRequest(httptest.NewRequest(http.MethodGet, "/api/v1/monitoring/logs/tail", nil), user)
				handler.HandleTail(w, req)
			}(rec)
			rec.waitFor(t, "event: connected\n", 2*time.Second)
		}

		// The 5th concurrent stream for the same user must be rejected with 429.
		cappedRec := httptest.NewRecorder()
		cappedReq := withAuthenticatedRequest(httptest.NewRequest(http.MethodGet, "/api/v1/monitoring/logs/tail", nil), user)
		handler.HandleTail(cappedRec, cappedReq)
		if cappedRec.Code != http.StatusTooManyRequests || !strings.Contains(cappedRec.Body.String(), "tail_limit_exceeded") {
			t.Fatalf("5th stream status=%d body=%s, want 429 tail_limit_exceeded", cappedRec.Code, cappedRec.Body.String())
		}

		close(shutdownCh)
		wg.Wait()
	})
}

func TestMonitoringLogsSavedQueriesRBACOwnerAdminCapAndSourceType(t *testing.T) {
	repo := newFakeSavedLogQueryRepo()
	handler := NewMonitoringLogsHandler(newFakeMonitoringLogsClient(), repo, nil, nil, nil)

	owner := testAPIUser("owner", false, domain.PermissionLogsRead)
	other := testAPIUser("other", false, domain.PermissionLogsRead)
	manager := testAPIUser("manager", false, domain.PermissionLogsRead, domain.PermissionDashboardsWrite)
	admin := testAPIUser("admin", false, domain.PermissionLogsRead, domain.PermissionDatasourcesManage, domain.PermissionMonitoringSystemRead)

	// Personal query creation succeeds for logs:read user.
	req := withAuthenticatedRequest(
		httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/logs/saved-queries", strings.NewReader(`{"name":"My Errors","filters":{"severities":["error"]},"is_shared":false}`)),
		owner,
	)
	rec := httptest.NewRecorder()
	handler.HandleCreateSavedQuery(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create personal status = %d, want 201; body=%s", rec.Code, rec.Body.String())
	}
	var personal domain.SavedLogQuery
	if err := json.Unmarshal(rec.Body.Bytes(), &personal); err != nil {
		t.Fatalf("decode personal query: %v", err)
	}

	// Sharing requires dashboards:write or datasources:manage.
	req = withAuthenticatedRequest(
		httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/logs/saved-queries", strings.NewReader(`{"name":"Shared Denied","filters":{},"is_shared":true}`)),
		owner,
	)
	rec = httptest.NewRecorder()
	handler.HandleCreateSavedQuery(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("create shared without perm status = %d, want 403; body=%s", rec.Code, rec.Body.String())
	}

	// Rejects theia_backend filter without monitoring:system:read.
	req = withAuthenticatedRequest(
		httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/logs/saved-queries", strings.NewReader(`{"name":"Backend","filters":{"source_type":"theia_backend"}}`)),
		owner,
	)
	rec = httptest.NewRecorder()
	handler.HandleCreateSavedQuery(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("backend filter without perm status = %d, want 403; body=%s", rec.Code, rec.Body.String())
	}

	// Manager with dashboards:write can create shared query; admin can save theia_backend shared query.
	req = withAuthenticatedRequest(
		httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/logs/saved-queries", strings.NewReader(`{"name":"Team Shared","filters":{"topics":["bgp"]},"is_shared":true}`)),
		manager,
	)
	rec = httptest.NewRecorder()
	handler.HandleCreateSavedQuery(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("manager create shared status = %d, want 201; body=%s", rec.Code, rec.Body.String())
	}
	var shared domain.SavedLogQuery
	if err := json.Unmarshal(rec.Body.Bytes(), &shared); err != nil {
		t.Fatalf("decode shared query: %v", err)
	}

	// Another user cannot edit/delete owner's personal query or shared query.
	req = withAuthenticatedRequest(
		httptest.NewRequest(http.MethodPut, "/api/v1/monitoring/logs/saved-queries/"+personal.ID, strings.NewReader(`{"name":"Hijack","filters":{}}`)),
		other,
	)
	rec = httptest.NewRecorder()
	handler.HandleUpdateSavedQuery(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("other update personal status = %d, want 403", rec.Code)
	}
	req = withAuthenticatedRequest(
		httptest.NewRequest(http.MethodDelete, "/api/v1/monitoring/logs/saved-queries/"+shared.ID, nil),
		other,
	)
	rec = httptest.NewRecorder()
	handler.HandleDeleteSavedQuery(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("other delete shared status = %d, want 403", rec.Code)
	}

	// Manager cannot edit owner's personal query, but admin (datasources:manage) can edit/delete any query.
	req = withAuthenticatedRequest(
		httptest.NewRequest(http.MethodPut, "/api/v1/monitoring/logs/saved-queries/"+personal.ID, strings.NewReader(`{"name":"Mgr Edit","filters":{}}`)),
		manager,
	)
	rec = httptest.NewRecorder()
	handler.HandleUpdateSavedQuery(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("manager edit personal status = %d, want 403", rec.Code)
	}

	req = withAuthenticatedRequest(
		httptest.NewRequest(http.MethodPut, "/api/v1/monitoring/logs/saved-queries/"+personal.ID, strings.NewReader(`{"name":"Admin Edit","filters":{"source_type":"theia_backend"}}`)),
		admin,
	)
	rec = httptest.NewRecorder()
	handler.HandleUpdateSavedQuery(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("admin edit personal status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}

	// Owner can delete their own personal query.
	req = withAuthenticatedRequest(
		httptest.NewRequest(http.MethodDelete, "/api/v1/monitoring/logs/saved-queries/"+personal.ID, nil),
		owner,
	)
	rec = httptest.NewRecorder()
	handler.HandleDeleteSavedQuery(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("owner delete personal status = %d, want 204", rec.Code)
	}

	// Enforce 50-query personal cap.
	capUser := testAPIUser("cap", false, domain.PermissionLogsRead)
	capID := capUser.User.User.ID.String()
	for i := 0; i < monitoringLogsMaxPersonalQueries; i++ {
		if err := repo.Create(context.Background(), &domain.SavedLogQuery{
			ID:        fmt.Sprintf("cap-%d", i),
			Name:      fmt.Sprintf("Query %d", i),
			CreatedBy: &capID,
			IsShared:  false,
		}); err != nil {
			t.Fatalf("seed cap query %d: %v", i, err)
		}
	}
	req = withAuthenticatedRequest(
		httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/logs/saved-queries", strings.NewReader(`{"name":"Overflow","filters":{},"is_shared":false}`)),
		capUser,
	)
	rec = httptest.NewRecorder()
	handler.HandleCreateSavedQuery(rec, req)
	if rec.Code != http.StatusConflict {
		t.Fatalf("51st personal query status = %d, want 409; body=%s", rec.Code, rec.Body.String())
	}
}

func TestMonitoringLogsSavedQueriesRevokedCreatorAndUnshareProtection(t *testing.T) {
	repo := newFakeSavedLogQueryRepo()
	handler := NewMonitoringLogsHandler(newFakeMonitoringLogsClient(), repo, nil, nil, nil)

	creator := testAPIUser("promoted-op", false, domain.PermissionLogsRead, domain.PermissionDashboardsWrite)
	creatorID := creator.User.User.ID.String()

	// Creator creates an org-wide shared query while holding dashboards:write.
	req := withAuthenticatedRequest(
		httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/logs/saved-queries", strings.NewReader(`{"name":"Shared NOC","filters":{"topics":["bgp"]},"is_shared":true}`)),
		creator,
	)
	rec := httptest.NewRecorder()
	handler.HandleCreateSavedQuery(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create shared status = %d, want 201; body=%s", rec.Code, rec.Body.String())
	}
	var shared domain.SavedLogQuery
	if err := json.Unmarshal(rec.Body.Bytes(), &shared); err != nil {
		t.Fatalf("decode shared: %v", err)
	}

	// Simulate role demotion: same user ID now only has logs:read.
	demoted := testAPIUser("promoted-op", false, domain.PermissionLogsRead)
	demoted.User.User.ID = creator.User.User.ID

	// ListVisible must report CanEdit=false for the demoted creator.
	listReq := withAuthenticatedRequest(httptest.NewRequest(http.MethodGet, "/api/v1/monitoring/logs/saved-queries", nil), demoted)
	listRec := httptest.NewRecorder()
	handler.HandleListSavedQueries(listRec, listReq)
	if listRec.Code != http.StatusOK {
		t.Fatalf("list status = %d, want 200", listRec.Code)
	}
	var listResp SavedLogQueriesResponse
	if err := json.Unmarshal(listRec.Body.Bytes(), &listResp); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if len(listResp.Items) != 1 || listResp.Items[0].CanEdit {
		t.Fatalf("demoted creator CanEdit = %+v, want false", listResp.Items)
	}

	// Demoted creator cannot PUT or DELETE the org-wide shared query.
	putReq := withAuthenticatedRequest(
		httptest.NewRequest(http.MethodPut, "/api/v1/monitoring/logs/saved-queries/"+shared.ID, strings.NewReader(`{"name":"Tampered","filters":{},"is_shared":true}`)),
		demoted,
	)
	putRec := httptest.NewRecorder()
	handler.HandleUpdateSavedQuery(putRec, putReq)
	if putRec.Code != http.StatusForbidden {
		t.Fatalf("demoted creator PUT shared status = %d, want 403; body=%s", putRec.Code, putRec.Body.String())
	}

	delReq := withAuthenticatedRequest(
		httptest.NewRequest(http.MethodDelete, "/api/v1/monitoring/logs/saved-queries/"+shared.ID, nil),
		demoted,
	)
	delRec := httptest.NewRecorder()
	handler.HandleDeleteSavedQuery(delRec, delReq)
	if delRec.Code != http.StatusForbidden {
		t.Fatalf("demoted creator DELETE shared status = %d, want 403; body=%s", delRec.Code, delRec.Body.String())
	}

	// Another manager/admin cannot unshare someone else's shared query (prevents silent re-attribution).
	otherMgr := testAPIUser("other-mgr", false, domain.PermissionLogsRead, domain.PermissionDashboardsWrite)
	unshareReq := withAuthenticatedRequest(
		httptest.NewRequest(http.MethodPut, "/api/v1/monitoring/logs/saved-queries/"+shared.ID, strings.NewReader(`{"name":"Shared NOC","filters":{},"is_shared":false}`)),
		otherMgr,
	)
	unshareRec := httptest.NewRecorder()
	handler.HandleUpdateSavedQuery(unshareRec, unshareReq)
	if unshareRec.Code != http.StatusBadRequest {
		t.Fatalf("non-owner unshare status = %d, want 400; body=%s", unshareRec.Code, unshareRec.Body.String())
	}

	// Shared query whose creator was deleted (CreatedBy == nil) cannot be unshared (prevents orphaned hidden row).
	orphan := &domain.SavedLogQuery{
		ID:          "orphan-shared",
		Name:        "Orphan Shared",
		FiltersJSON: json.RawMessage(`{}`),
		CreatedBy:   nil,
		IsShared:    true,
	}
	_ = repo.Create(context.Background(), orphan)
	admin := testAPIUser("admin", false, domain.PermissionLogsRead, domain.PermissionDatasourcesManage)
	orphanReq := withAuthenticatedRequest(
		httptest.NewRequest(http.MethodPut, "/api/v1/monitoring/logs/saved-queries/orphan-shared", strings.NewReader(`{"name":"Orphan Shared","filters":{},"is_shared":false}`)),
		admin,
	)
	orphanRec := httptest.NewRecorder()
	handler.HandleUpdateSavedQuery(orphanRec, orphanReq)
	if orphanRec.Code != http.StatusBadRequest {
		t.Fatalf("orphan unshare status = %d, want 400; body=%s", orphanRec.Code, orphanRec.Body.String())
	}

	// Original owner with dashboards:write CAN convert their own shared query to personal.
	ownerUnshareReq := withAuthenticatedRequest(
		httptest.NewRequest(http.MethodPut, "/api/v1/monitoring/logs/saved-queries/"+shared.ID, strings.NewReader(`{"name":"Now Personal","filters":{},"is_shared":false}`)),
		creator,
	)
	ownerUnshareRec := httptest.NewRecorder()
	handler.HandleUpdateSavedQuery(ownerUnshareRec, ownerUnshareReq)
	if ownerUnshareRec.Code != http.StatusOK {
		t.Fatalf("owner unshare status = %d, want 200; body=%s", ownerUnshareRec.Code, ownerUnshareRec.Body.String())
	}
	var updated domain.SavedLogQuery
	if err := json.Unmarshal(ownerUnshareRec.Body.Bytes(), &updated); err != nil {
		t.Fatalf("decode updated: %v", err)
	}
	if updated.IsShared || updated.CreatedBy == nil || *updated.CreatedBy != creatorID {
		t.Fatalf("unexpected updated query = %+v", updated)
	}
}

func TestMonitoringLogsSavedQueriesPreserveUIPresetMetadata(t *testing.T) {
	repo := newFakeSavedLogQueryRepo()
	handler := NewMonitoringLogsHandler(newFakeMonitoringLogsClient(), repo, nil, nil, nil)
	user := testAPIUser("noc", false, domain.PermissionLogsRead)

	body := `{"name":"Preset Query","filters":{"severities":["error"],"scope_type":"areas","range_preset":"24h","step":"5m","group_by":"severity"}}`
	req := withAuthenticatedRequest(
		httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/logs/saved-queries", strings.NewReader(body)),
		user,
	)
	rec := httptest.NewRecorder()
	handler.HandleCreateSavedQuery(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d, want 201; body=%s", rec.Code, rec.Body.String())
	}
	var created domain.SavedLogQuery
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode created: %v", err)
	}
	var savedFilters SavedLogQueryFiltersDTO
	if err := json.Unmarshal(created.FiltersJSON, &savedFilters); err != nil {
		t.Fatalf("decode filters_json: %v", err)
	}
	if savedFilters.ScopeType != "areas" || savedFilters.RangePreset != "24h" || savedFilters.Step != "5m" || savedFilters.GroupBy != "severity" {
		t.Fatalf("saved UI preset metadata lost: %+v", savedFilters)
	}

	// Invalid UI preset fields are rejected with 400.
	for _, tc := range []struct {
		name string
		body string
	}{
		{"bad_scope_type", `{"name":"Bad","filters":{"scope_type":"global"}}`},
		{"bad_range_preset", `{"name":"Bad","filters":{"range_preset":"999d"}}`},
		{"bad_step", `{"name":"Bad","filters":{"step":"1ms"}}`},
		{"bad_group_by", `{"name":"Bad","filters":{"group_by":"hostname"}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := withAuthenticatedRequest(
				httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/logs/saved-queries", strings.NewReader(tc.body)),
				user,
			)
			w := httptest.NewRecorder()
			handler.HandleCreateSavedQuery(w, r)
			if w.Code != http.StatusBadRequest {
				t.Fatalf("%s status = %d, want 400; body=%s", tc.name, w.Code, w.Body.String())
			}
		})
	}
}

func TestSanitizeCSVCellNeutralizesNewlineAndWhitespaceControlPrefixes(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"\n=CMD|' /C calc'!A0", "'\n=CMD|' /C calc'!A0"},
		{" \t=CMD|' /C calc'!A0", "' \t=CMD|' /C calc'!A0"},
		{" \r=1+1", "' \r=1+1"},
		{" \n+1", "' \n+1"},
		{"normal log line", "normal log line"},
		{"", ""},
	}
	for _, tc := range cases {
		if got := sanitizeCSVCell(tc.in); got != tc.want {
			t.Errorf("sanitizeCSVCell(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestMonitoringLogsExportDeferredHeadersAndErrors(t *testing.T) {
	user := testAPIUser("exporter", false, domain.PermissionLogsRead)

	t.Run("upstream error before first row returns 502 JSON without attachment headers", func(t *testing.T) {
		for _, format := range []string{"csv", "json"} {
			t.Run(format, func(t *testing.T) {
				client := newFakeMonitoringLogsClient()
				client.streamQueryFn = func(context.Context, victorialogs.QueryRequest, func(victorialogs.LogEntry) error) (victorialogs.QueryMeta, error) {
					return victorialogs.QueryMeta{}, errors.New("victorialogs unavailable")
				}
				handler := NewMonitoringLogsHandler(client, newFakeSavedLogQueryRepo(), nil, nil, nil)
				req := withAuthenticatedRequest(
					httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/logs/export", strings.NewReader(fmt.Sprintf(`{"format":%q}`, format))),
					user,
				)
				rec := httptest.NewRecorder()
				handler.HandleExport(rec, req)
				if rec.Code != http.StatusBadGateway {
					t.Fatalf("status = %d, want 502; body=%s", rec.Code, rec.Body.String())
				}
				if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
					t.Fatalf("Content-Type = %q, want application/json", ct)
				}
				if cd := rec.Header().Get("Content-Disposition"); cd != "" {
					t.Fatalf("Content-Disposition should be empty on 502, got %q", cd)
				}
			})
		}
	})

	t.Run("mid-stream JSON error omits closing bracket", func(t *testing.T) {
		client := newFakeMonitoringLogsClient()
		client.streamQueryFn = func(_ context.Context, _ victorialogs.QueryRequest, onEntry func(victorialogs.LogEntry) error) (victorialogs.QueryMeta, error) {
			if err := onEntry(victorialogs.LogEntry{
				Timestamp:  time.Date(2026, 12, 31, 3, 0, 0, 0, time.UTC),
				Message:    "first entry",
				SourceType: victorialogs.SourceTypeSyslog,
				Severity:   victorialogs.SeverityInfo,
			}); err != nil {
				return victorialogs.QueryMeta{}, err
			}
			return victorialogs.QueryMeta{}, errors.New("stream reset")
		}
		handler := NewMonitoringLogsHandler(client, newFakeSavedLogQueryRepo(), nil, nil, nil)
		req := withAuthenticatedRequest(
			httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/logs/export", strings.NewReader(`{"format":"json"}`)),
			user,
		)
		rec := httptest.NewRecorder()
		handler.HandleExport(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		body := rec.Body.String()
		if !strings.Contains(body, "first entry") {
			t.Fatalf("body missing first entry: %s", body)
		}
		if strings.HasSuffix(body, "]\n") {
			t.Fatalf("truncated JSON export must not append closing bracket: %s", body)
		}
	})

	t.Run("zero matching rows with nil error still returns 200 with attachment", func(t *testing.T) {
		client := newFakeMonitoringLogsClient()
		handler := NewMonitoringLogsHandler(client, newFakeSavedLogQueryRepo(), nil, nil, nil)
		req := withAuthenticatedRequest(
			httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/logs/export", strings.NewReader(`{"format":"json"}`)),
			user,
		)
		rec := httptest.NewRecorder()
		handler.HandleExport(rec, req)
		if rec.Code != http.StatusOK || rec.Body.String() != "[]\n" || rec.Header().Get("Content-Disposition") == "" {
			t.Fatalf("empty json export code=%d body=%q cd=%q", rec.Code, rec.Body.String(), rec.Header().Get("Content-Disposition"))
		}
	})
}

type errCanvasMapRepo struct {
	domain.CanvasMapRepository
	membershipErr error
}

func (r *errCanvasMapRepo) GetMembership(uuid.UUID) (domain.CanvasMapMembership, error) {
	return domain.CanvasMapMembership{}, r.membershipErr
}

func TestMonitoringLogsMissingMapIDReturns404(t *testing.T) {
	user := testAPIUser("ops", false, domain.PermissionLogsRead)
	missingMapID := uuid.New()

	for _, tc := range []struct {
		name string
		err  error
	}{
		{"postgres_unwrapped_not_found", fmt.Errorf("canvas map not found: %s", missingMapID)},
		{"sql_err_no_rows", sql.ErrNoRows},
	} {
		t.Run(tc.name, func(t *testing.T) {
			handler := NewMonitoringLogsHandler(
				newFakeMonitoringLogsClient(),
				newFakeSavedLogQueryRepo(),
				nil,
				&errCanvasMapRepo{membershipErr: tc.err},
				nil,
			)
			req := withAuthenticatedRequest(
				httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/logs/query", strings.NewReader(fmt.Sprintf(`{"map_id":%q}`, missingMapID))),
				user,
			)
			rec := httptest.NewRecorder()
			handler.HandleQuery(rec, req)
			if rec.Code != http.StatusNotFound {
				t.Fatalf("%s status = %d, want 404; body=%s", tc.name, rec.Code, rec.Body.String())
			}
		})
	}
}
