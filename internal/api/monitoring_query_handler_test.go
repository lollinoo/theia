package api

// This file exercises MonitoringQueryHandler proxy endpoints, error mappings, kind-aware
// RBAC on labels/label-values, monitoring:system:read enforcement on raw logs, and the
// optional datasource_id hook on Milestone 2 structured logs endpoints.

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lollinoo/theia/internal/domain"
	"github.com/lollinoo/theia/internal/monitoringquery"
	"github.com/lollinoo/theia/internal/service"
	"github.com/lollinoo/theia/internal/victorialogs"
)

type m3UpstreamState struct {
	mu               sync.Mutex
	mode             string // "ok" | "redirect" | "oversized" | "error" | "timeout"
	lastVLForm       map[string]string
	lastAuthHeader   string
	lastQueryPath    string
	vlStructuredHits int
}

func (s *m3UpstreamState) setMode(mode string) {
	s.mu.Lock()
	s.mode = mode
	s.mu.Unlock()
}

func (s *m3UpstreamState) maybeFault(w http.ResponseWriter, r *http.Request) bool {
	s.mu.Lock()
	mode := s.mode
	s.mu.Unlock()
	switch mode {
	case "redirect":
		http.Redirect(w, r, "http://169.254.169.254/latest/meta-data", http.StatusFound)
		return true
	case "oversized":
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(bytes.Repeat([]byte("a"), int(monitoringquery.MaxResponseBytes)+1))
		return true
	case "error":
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte("boom upstream"))
		return true
	case "timeout":
		select {
		case <-time.After(2 * time.Second):
		case <-r.Context().Done():
		}
		return true
	default:
		return false
	}
}

func newM3QueryTestEnv(t *testing.T) (
	*MonitoringQueryHandler,
	*monitoringquery.Service,
	*fakeMonitoringDatasourceRepo,
	*m3UpstreamState,
	*m3UpstreamState,
	*m3UpstreamState,
) {
	t.Helper()
	promState := &m3UpstreamState{mode: "ok"}
	promSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if promState.maybeFault(w, r) {
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/query":
			_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"vector","result":[{"metric":{"__name__":"theia_device_up","hostname":"r1"},"value":[1700000000,"1"]},{"metric":{"__name__":"theia_device_up","hostname":"r2"},"value":[1700000000,"NaN"]}]}}`))
		case "/api/v1/query_range":
			_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"matrix","result":[{"metric":{"hostname":"r1"},"values":[[1700000000,"42.5"],[1700000060,"+Inf"]]}]}}`))
		case "/api/v1/labels":
			_, _ = w.Write([]byte(`{"status":"success","data":["__name__","device_id","hostname"]}`))
		case "/api/v1/label/hostname/values":
			_, _ = w.Write([]byte(`{"status":"success","data":["r1","r2"]}`))
		case "/api/v1/series":
			_, _ = w.Write([]byte(`{"status":"success","data":[{"__name__":"theia_device_up","hostname":"r1"}]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(promSrv.Close)

	vlState := &m3UpstreamState{mode: "ok"}
	vlSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		vlState.mu.Lock()
		vlState.lastAuthHeader = r.Header.Get("Authorization")
		vlState.lastQueryPath = r.URL.Path
		vlState.mu.Unlock()
		if vlState.maybeFault(w, r) {
			return
		}
		switch r.URL.Path {
		case "/select/logsql/query":
			_ = r.ParseForm()
			vlState.mu.Lock()
			vlState.lastVLForm = map[string]string{
				"query":         r.FormValue("query"),
				"extra_filters": r.FormValue("extra_filters"),
			}
			vlState.mu.Unlock()
			w.Header().Set("Content-Type", "application/x-ndjson")
			_, _ = w.Write([]byte(
				`{"_time":"2026-12-31T04:00:00Z","_msg":"link down","source_type":"syslog","severity":"error","topic":"interface","hostname":"r1","vendor":"mikrotik"}` + "\n" +
					`{"_time":"2026-12-31T04:00:01Z","_msg":"internal job","source_type":"theia_backend","severity":"info","topic":"system","hostname":"theia"}` + "\n",
			))
		case "/select/logsql/field_names":
			_ = r.ParseForm()
			vlState.mu.Lock()
			vlState.lastVLForm = map[string]string{
				"query":         r.FormValue("query"),
				"extra_filters": r.FormValue("extra_filters"),
			}
			vlState.mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"values":[{"value":"severity","hits":10},{"value":"topic","hits":8}]}`))
		case "/select/logsql/field_values":
			_ = r.ParseForm()
			vlState.mu.Lock()
			vlState.lastVLForm = map[string]string{
				"query":         r.FormValue("query"),
				"extra_filters": r.FormValue("extra_filters"),
				"field":         r.FormValue("field"),
			}
			vlState.mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"values":[{"value":"error","hits":3},{"value":"info","hits":7}]}`))
		case "/select/logsql/stats_query":
			vlState.mu.Lock()
			vlState.vlStructuredHits++
			vlState.mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"vector","result":[]}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(vlSrv.Close)

	lokiState := &m3UpstreamState{mode: "ok"}
	lokiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lokiState.mu.Lock()
		lokiState.lastAuthHeader = r.Header.Get("X-Scope-OrgID")
		lokiState.mu.Unlock()
		if lokiState.maybeFault(w, r) {
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/loki/api/v1/query_range":
			_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"streams","result":[{"stream":{"severity":"warning","hostname":"edge-1"},"values":[["1700000000000000000","loki log line"]]}]}}`))
		case "/loki/api/v1/labels":
			_, _ = w.Write([]byte(`{"status":"success","data":["hostname","severity"]}`))
		case "/loki/api/v1/label/severity/values":
			_, _ = w.Write([]byte(`{"status":"success","data":["warning","error"]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(lokiSrv.Close)

	resolver := newFakeM3IPResolver()
	resolver.set("metrics.example.test", "203.0.113.20")
	resolver.set("vlogs.example.test", "203.0.113.21")
	resolver.set("loki.example.test", "203.0.113.22")
	dialer := newM3DialRouter()
	dialer.bind("203.0.113.20", promSrv)
	dialer.bind("203.0.113.21", vlSrv)
	dialer.bind("203.0.113.22", lokiSrv)

	extVLCipher, err := encryptFakeDatasourceSecret(domain.DatasourceAuthSecrets{BearerToken: "ext-vl-token"})
	if err != nil {
		t.Fatalf("encrypt ext vl: %v", err)
	}

	repo := newFakeMonitoringDatasourceRepo(
		domain.MonitoringDatasource{
			ID:             "ext-metrics",
			UID:            "ext-metrics",
			Name:           "Ext Metrics",
			Kind:           domain.DatasourceKindMetrics,
			Type:           domain.DatasourceTypeVictoriaMetrics,
			URL:            "http://metrics.example.test:8428",
			IsDefault:      true,
			AuthType:       domain.DatasourceAuthNone,
			TimeoutSeconds: 1,
		},
		domain.MonitoringDatasource{
			ID:             "sys-vl",
			UID:            domain.SystemDatasourceUIDVictoriaLogs,
			Name:           domain.SystemDatasourceNameVictoriaLogs,
			Kind:           domain.DatasourceKindLogs,
			Type:           domain.DatasourceTypeVictoriaLogs,
			URL:            vlSrv.URL,
			IsSystem:       true,
			IsDefault:      true,
			AuthType:       domain.DatasourceAuthNone,
			TimeoutSeconds: 1,
		},
		domain.MonitoringDatasource{
			ID:              "ext-vl",
			UID:             "ext-vl",
			Name:            "External VictoriaLogs",
			Kind:            domain.DatasourceKindLogs,
			Type:            domain.DatasourceTypeVictoriaLogs,
			URL:             "http://vlogs.example.test:9428",
			AuthType:        domain.DatasourceAuthBearer,
			EncryptedSecret: extVLCipher,
			TimeoutSeconds:  1,
		},
		domain.MonitoringDatasource{
			ID:             "ext-loki",
			UID:            "ext-loki",
			Name:           "External Loki",
			Kind:           domain.DatasourceKindLogs,
			Type:           domain.DatasourceTypeLoki,
			URL:            "http://loki.example.test:3100",
			AuthType:       domain.DatasourceAuthNone,
			Extra:          domain.DatasourceExtraConfig{OrgID: "noc-org"},
			TimeoutSeconds: 1,
		},
		domain.MonitoringDatasource{
			ID:       "sys-vm-empty",
			UID:      domain.SystemDatasourceUIDVictoriaMetrics,
			Name:     domain.SystemDatasourceNameVictoriaMetrics,
			Kind:     domain.DatasourceKindMetrics,
			Type:     domain.DatasourceTypeVictoriaMetrics,
			URL:      "",
			IsSystem: true,
			AuthType: domain.DatasourceAuthNone,
		},
	)

	svc := monitoringquery.NewService(repo, monitoringquery.ServiceConfig{
		Resolver:    resolver,
		DialContext: dialer.dialContext,
	})
	t.Cleanup(svc.Close)

	h := NewMonitoringQueryHandler(svc, repo)
	h.now = func() time.Time { return time.Date(2026, 12, 31, 4, 30, 0, 0, time.UTC) }
	return h, svc, repo, promState, vlState, lokiState
}

func TestMonitoringQueryHappyPaths(t *testing.T) {
	h, _, _, _, _, lokiState := newM3QueryTestEnv(t)
	fullUser := testAPIUser("full", false, domain.PermissionMonitoringRead, domain.PermissionLogsRead, domain.PermissionMonitoringSystemRead)

	// Instant query returns [tsMs, val|null] (NaN normalized to null).
	rec := httptest.NewRecorder()
	h.HandleInstantQuery(rec, httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/query/instant", strings.NewReader(`{"query":"theia_device_up"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("instant status=%d body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `[1700000000000,1]`) || !strings.Contains(rec.Body.String(), `[1700000000000,null]`) {
		t.Fatalf("instant unexpected SamplePoint encoding: %s", rec.Body.String())
	}

	// Range query returns matrix series with +Inf normalized to null.
	rec = httptest.NewRecorder()
	h.HandleRangeQuery(rec, httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/query/range", strings.NewReader(`{"query":"theia_device_cpu_utilization_percent","step":"1m"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("range status=%d body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `[1700000000000,42.5]`) || !strings.Contains(rec.Body.String(), `[1700000060000,null]`) {
		t.Fatalf("range unexpected SamplePoint encoding: %s", rec.Body.String())
	}

	// Labels and label-values on metrics datasource.
	rec = httptest.NewRecorder()
	h.HandleLabels(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/query/labels", strings.NewReader(`{"datasource_id":"ext-metrics"}`)), fullUser))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"hostname"`) {
		t.Fatalf("labels status=%d body=%s", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	h.HandleLabelValues(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/query/label-values", strings.NewReader(`{"datasource_id":"ext-metrics","label":"hostname"}`)), fullUser))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"r1"`) {
		t.Fatalf("label-values status=%d body=%s", rec.Code, rec.Body.String())
	}

	// Series query.
	rec = httptest.NewRecorder()
	h.HandleSeries(rec, httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/query/series", strings.NewReader(`{"match":["theia_device_up"]}`)))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"theia_device_up"`) {
		t.Fatalf("series status=%d body=%s", rec.Code, rec.Body.String())
	}

	// Raw logs query on Loki forwards X-Scope-OrgID and returns normalized entries.
	rec = httptest.NewRecorder()
	h.HandleRawLogs(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/query/logs", strings.NewReader(`{"datasource_id":"ext-loki","query":"{hostname=\"edge-1\"}"}`)), fullUser))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"loki log line"`) {
		t.Fatalf("raw logs loki status=%d body=%s", rec.Code, rec.Body.String())
	}
	lokiState.mu.Lock()
	orgID := lokiState.lastAuthHeader
	lokiState.mu.Unlock()
	if orgID != "noc-org" {
		t.Fatalf("Loki X-Scope-OrgID = %q, want noc-org", orgID)
	}
}

func TestMonitoringQueryValidationAndUpstreamErrors(t *testing.T) {
	h, _, _, promState, _, _ := newM3QueryTestEnv(t)
	fullUser := testAPIUser("full", false, domain.PermissionMonitoringRead, domain.PermissionLogsRead)

	// Malformed payloads return 400.
	badCases := []struct {
		name string
		call func() *httptest.ResponseRecorder
	}{
		{"instant_bad_json", func() *httptest.ResponseRecorder {
			rec := httptest.NewRecorder()
			h.HandleInstantQuery(rec, httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/query/instant", strings.NewReader(`{`)))
			return rec
		}},
		{"instant_empty_query", func() *httptest.ResponseRecorder {
			rec := httptest.NewRecorder()
			h.HandleInstantQuery(rec, httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/query/instant", strings.NewReader(`{"query":"   "}`)))
			return rec
		}},
		{"instant_bad_time", func() *httptest.ResponseRecorder {
			rec := httptest.NewRecorder()
			h.HandleInstantQuery(rec, httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/query/instant", strings.NewReader(`{"query":"up","time":"not-rfc3339"}`)))
			return rec
		}},
		{"range_start_after_end", func() *httptest.ResponseRecorder {
			rec := httptest.NewRecorder()
			h.HandleRangeQuery(rec, httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/query/range", strings.NewReader(`{"query":"up","start":"2026-12-31T05:00:00Z","end":"2026-12-31T04:00:00Z"}`)))
			return rec
		}},
		{"range_bad_step", func() *httptest.ResponseRecorder {
			rec := httptest.NewRecorder()
			h.HandleRangeQuery(rec, httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/query/range", strings.NewReader(`{"query":"up","step":"bogus"}`)))
			return rec
		}},
		{"labels_bad_kind", func() *httptest.ResponseRecorder {
			rec := httptest.NewRecorder()
			h.HandleLabels(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/query/labels", strings.NewReader(`{"kind":"traces"}`)), fullUser))
			return rec
		}},
		{"label_values_missing_label", func() *httptest.ResponseRecorder {
			rec := httptest.NewRecorder()
			h.HandleLabelValues(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/query/label-values", strings.NewReader(`{"datasource_id":"ext-metrics"}`)), fullUser))
			return rec
		}},
		{"series_missing_match", func() *httptest.ResponseRecorder {
			rec := httptest.NewRecorder()
			h.HandleSeries(rec, httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/query/series", strings.NewReader(`{"match":[]}`)))
			return rec
		}},
		{"logs_missing_query", func() *httptest.ResponseRecorder {
			rec := httptest.NewRecorder()
			h.HandleRawLogs(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/query/logs", strings.NewReader(`{"query":""}`)), fullUser))
			return rec
		}},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			rec := tc.call()
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("%s status=%d, want 400; body=%s", tc.name, rec.Code, rec.Body.String())
			}
		})
	}

	// Missing datasource returns 404 datasource_not_found.
	rec := httptest.NewRecorder()
	h.HandleInstantQuery(rec, httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/query/instant", strings.NewReader(`{"datasource_id":"no-such-ds","query":"up"}`)))
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), `"code":"datasource_not_found"`) {
		t.Fatalf("missing ds status=%d body=%s", rec.Code, rec.Body.String())
	}

	// Unconfigured bundled datasource (empty URL) returns 503 configured:false.
	rec = httptest.NewRecorder()
	h.HandleInstantQuery(rec, httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/query/instant", strings.NewReader(`{"datasource_id":"sys-vm-empty","query":"up"}`)))
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"configured":false`) {
		t.Fatalf("unconfigured ds status=%d body=%s", rec.Code, rec.Body.String())
	}

	// Nil query service returns 503 configured:false.
	nilH := NewMonitoringQueryHandler(nil, nil)
	rec = httptest.NewRecorder()
	nilH.HandleInstantQuery(rec, httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/query/instant", strings.NewReader(`{"query":"up"}`)))
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"configured":false`) {
		t.Fatalf("nil svc status=%d body=%s", rec.Code, rec.Body.String())
	}

	// Upstream fault mappings: timeout -> 504, redirect -> 502, oversized -> 502, error -> 502.
	faultCases := []struct {
		mode       string
		wantStatus int
		wantCode   string
	}{
		{"redirect", http.StatusBadGateway, "upstream_redirect_blocked"},
		{"oversized", http.StatusBadGateway, "upstream_response_too_large"},
		{"error", http.StatusBadGateway, "upstream_error"},
		{"timeout", http.StatusGatewayTimeout, "upstream_timeout"},
	}
	for _, tc := range faultCases {
		t.Run("upstream_"+tc.mode, func(t *testing.T) {
			promState.setMode(tc.mode)
			t.Cleanup(func() { promState.setMode("ok") })
			rec := httptest.NewRecorder()
			h.HandleInstantQuery(rec, httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/query/instant", strings.NewReader(`{"query":"up"}`)))
			if rec.Code != tc.wantStatus || !strings.Contains(rec.Body.String(), `"code":"`+tc.wantCode+`"`) {
				t.Fatalf("mode=%s status=%d body=%s, want %d %s", tc.mode, rec.Code, rec.Body.String(), tc.wantStatus, tc.wantCode)
			}
		})
	}
}

func TestMonitoringQueryLabelsKindAwareRBAC(t *testing.T) {
	h, _, _, _, _, _ := newM3QueryTestEnv(t)
	metricsOnly := testAPIUser("metrics-only", false, domain.PermissionMonitoringRead)
	logsOnly := testAPIUser("logs-only", false, domain.PermissionLogsRead)

	cases := []struct {
		name       string
		user       *service.AuthenticatedUser
		path       string
		body       string
		wantStatus int
	}{
		{"labels_metrics_user_metrics_ds", metricsOnly, "/labels", `{"datasource_id":"ext-metrics"}`, http.StatusOK},
		{"labels_metrics_user_logs_ds_forbidden", metricsOnly, "/labels", `{"datasource_id":"ext-loki"}`, http.StatusForbidden},
		{"labels_metrics_user_logs_kind_forbidden", metricsOnly, "/labels", `{"kind":"logs"}`, http.StatusForbidden},
		{"labels_logs_user_logs_ds", logsOnly, "/labels", `{"datasource_id":"ext-loki"}`, http.StatusOK},
		{"labels_logs_user_vl_ds", logsOnly, "/labels", `{"datasource_id":"sys-vl"}`, http.StatusOK},
		{"labels_logs_user_metrics_ds_forbidden", logsOnly, "/labels", `{"datasource_id":"ext-metrics"}`, http.StatusForbidden},
		{"labels_logs_user_default_metrics_forbidden", logsOnly, "/labels", `{}`, http.StatusForbidden},

		{"label_values_metrics_user_metrics_ds", metricsOnly, "/label-values", `{"datasource_id":"ext-metrics","label":"hostname"}`, http.StatusOK},
		{"label_values_metrics_user_logs_ds_forbidden", metricsOnly, "/label-values", `{"datasource_id":"ext-loki","label":"severity"}`, http.StatusForbidden},
		{"label_values_logs_user_logs_ds", logsOnly, "/label-values", `{"datasource_id":"ext-loki","label":"severity"}`, http.StatusOK},
		{"label_values_logs_user_metrics_ds_forbidden", logsOnly, "/label-values", `{"datasource_id":"ext-metrics","label":"hostname"}`, http.StatusForbidden},
		{"label_values_logs_user_metrics_kind_forbidden", logsOnly, "/label-values", `{"kind":"metrics","label":"hostname"}`, http.StatusForbidden},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			req := withAuthenticatedRequest(httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/query"+tc.path, strings.NewReader(tc.body)), tc.user)
			if tc.path == "/labels" {
				h.HandleLabels(rec, req)
			} else {
				h.HandleLabelValues(rec, req)
			}
			if rec.Code != tc.wantStatus {
				t.Fatalf("%s status=%d, want %d; body=%s", tc.name, rec.Code, tc.wantStatus, rec.Body.String())
			}
		})
	}
}

func TestMonitoringQueryRawLogsSystemReadEnforcement(t *testing.T) {
	h, _, _, _, vlState, _ := newM3QueryTestEnv(t)
	logsOnly := testAPIUser("logs-only", false, domain.PermissionLogsRead)
	sysReader := testAPIUser("sys-reader", false, domain.PermissionLogsRead, domain.PermissionMonitoringSystemRead)

	// Without monitoring:system:read, explicit theia_backend query is rejected with 403.
	rec := httptest.NewRecorder()
	req := withAuthenticatedRequest(httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/query/logs", strings.NewReader(`{"datasource_id":"sys-vl","query":"source_type:=\"theia_backend\""}`)), logsOnly)
	h.HandleRawLogs(rec, req)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), `"code":"permission_denied"`) {
		t.Fatalf("theia_backend without system:read status=%d body=%s", rec.Code, rec.Body.String())
	}

	// Without monitoring:system:read, wildcard query injects extra_filters and strips theia_backend rows.
	rec = httptest.NewRecorder()
	req = withAuthenticatedRequest(httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/query/logs", strings.NewReader(`{"datasource_id":"sys-vl","query":"*"}`)), logsOnly)
	h.HandleRawLogs(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("wildcard without system:read status=%d body=%s", rec.Code, rec.Body.String())
	}
	vlState.mu.Lock()
	extraFilter := vlState.lastVLForm["extra_filters"]
	vlState.mu.Unlock()
	if extraFilter != `source_type:="syslog"` {
		t.Fatalf("extra_filters = %q, want source_type:=\"syslog\"", extraFilter)
	}
	if strings.Contains(rec.Body.String(), "theia_backend") || !strings.Contains(rec.Body.String(), "link down") {
		t.Fatalf("unexpected filtered rows: %s", rec.Body.String())
	}

	// With monitoring:system:read, theia_backend query is allowed with no extra_filters restriction.
	rec = httptest.NewRecorder()
	req = withAuthenticatedRequest(httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/query/logs", strings.NewReader(`{"datasource_id":"sys-vl","query":"source_type:=\"theia_backend\""}`)), sysReader)
	h.HandleRawLogs(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("theia_backend with system:read status=%d body=%s", rec.Code, rec.Body.String())
	}
	vlState.mu.Lock()
	extraFilter = vlState.lastVLForm["extra_filters"]
	vlState.mu.Unlock()
	if extraFilter != "" {
		t.Fatalf("expected empty extra_filters with system:read, got %q", extraFilter)
	}
	if !strings.Contains(rec.Body.String(), "internal job") {
		t.Fatalf("expected theia_backend entry in response: %s", rec.Body.String())
	}

	// Bundled VictoriaLogs Labels and LabelValues propagate monitoring:system:read.
	rec = httptest.NewRecorder()
	req = withAuthenticatedRequest(httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/query/labels", strings.NewReader(`{"datasource_id":"sys-vl"}`)), logsOnly)
	h.HandleLabels(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("sys-vl labels without system:read status=%d body=%s", rec.Code, rec.Body.String())
	}
	vlState.mu.Lock()
	if vlState.lastVLForm["query"] != `source_type:="syslog"` || vlState.lastVLForm["extra_filters"] != `source_type:="syslog"` {
		t.Fatalf("sys-vl labels without system:read form=%+v", vlState.lastVLForm)
	}
	vlState.mu.Unlock()

	rec = httptest.NewRecorder()
	req = withAuthenticatedRequest(httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/query/label-values", strings.NewReader(`{"datasource_id":"sys-vl","label":"_msg"}`)), logsOnly)
	h.HandleLabelValues(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("sys-vl label-values without system:read status=%d body=%s", rec.Code, rec.Body.String())
	}
	vlState.mu.Lock()
	if vlState.lastVLForm["query"] != `source_type:="syslog"` || vlState.lastVLForm["extra_filters"] != `source_type:="syslog"` {
		t.Fatalf("sys-vl label-values without system:read form=%+v", vlState.lastVLForm)
	}
	vlState.mu.Unlock()

	rec = httptest.NewRecorder()
	req = withAuthenticatedRequest(httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/query/label-values", strings.NewReader(`{"datasource_id":"sys-vl","label":"_msg"}`)), sysReader)
	h.HandleLabelValues(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("sys-vl label-values with system:read status=%d body=%s", rec.Code, rec.Body.String())
	}
	vlState.mu.Lock()
	if vlState.lastVLForm["query"] != "*" || vlState.lastVLForm["extra_filters"] != "" {
		t.Fatalf("sys-vl label-values with system:read form=%+v", vlState.lastVLForm)
	}
	vlState.mu.Unlock()
}

func TestMonitoringLogsQueryOptionalDatasourceIDHook(t *testing.T) {
	_, svc, repo, _, vlState, _ := newM3QueryTestEnv(t)

	bundledClient := newFakeMonitoringLogsClient()
	bundledClient.queryFn = func(_ context.Context, _ victorialogs.QueryRequest) (*victorialogs.QueryResult, error) {
		return &victorialogs.QueryResult{
			Entries: []victorialogs.LogEntry{{
				Timestamp:  time.Date(2026, 12, 31, 4, 0, 0, 0, time.UTC),
				Message:    "from bundled client",
				SourceType: victorialogs.SourceTypeSyslog,
				Severity:   victorialogs.SeverityInfo,
				Topic:      "system",
			}},
		}, nil
	}

	logsHandler := NewMonitoringLogsHandler(bundledClient, newFakeSavedLogQueryRepo(), nil, nil, nil)
	logsHandler.SetQueryService(svc)
	logsHandler.now = func() time.Time { return time.Date(2026, 12, 31, 4, 30, 0, 0, time.UTC) }
	user := testAPIUser("reader", false, domain.PermissionLogsRead)

	// 1. Default omitted datasource_id uses bundled client unchanged.
	rec := httptest.NewRecorder()
	logsHandler.HandleQuery(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/logs/query", strings.NewReader(`{}`)), user))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "from bundled client") {
		t.Fatalf("default query status=%d body=%s", rec.Code, rec.Body.String())
	}
	if len(bundledClient.queryCalls) != 1 {
		t.Fatalf("bundled queryCalls = %d, want 1", len(bundledClient.queryCalls))
	}

	// 2. Explicit bundled-victorialogs UID also uses bundled client.
	rec = httptest.NewRecorder()
	logsHandler.HandleQuery(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/logs/query", strings.NewReader(`{"datasource_id":"bundled-victorialogs"}`)), user))
	if rec.Code != http.StatusOK || len(bundledClient.queryCalls) != 2 {
		t.Fatalf("bundled uid status=%d calls=%d", rec.Code, len(bundledClient.queryCalls))
	}

	// 3. External victorialogs datasource_id routes to external VL with Bearer auth; bundled client not called.
	vlState.mu.Lock()
	vlState.lastAuthHeader = ""
	vlState.mu.Unlock()
	rec = httptest.NewRecorder()
	logsHandler.HandleQuery(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/logs/query", strings.NewReader(`{"datasource_id":"ext-vl","include_summary":false}`)), user))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "link down") {
		t.Fatalf("external vl query status=%d body=%s", rec.Code, rec.Body.String())
	}
	if len(bundledClient.queryCalls) != 2 {
		t.Fatalf("expected bundled client untouched for external vl, calls=%d", len(bundledClient.queryCalls))
	}
	vlState.mu.Lock()
	gotAuth := vlState.lastAuthHeader
	vlState.mu.Unlock()
	if gotAuth != "Bearer ext-vl-token" {
		t.Fatalf("external vl Authorization = %q, want Bearer ext-vl-token", gotAuth)
	}

	// 4. Query param datasource_id overrides body and routes cleanly.
	vlState.mu.Lock()
	vlState.lastAuthHeader = ""
	vlState.mu.Unlock()
	rec = httptest.NewRecorder()
	logsHandler.HandleQuery(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/logs/query?datasource_id=ext-vl", strings.NewReader(`{"datasource_id":"bundled-victorialogs","include_summary":false}`)), user))
	if rec.Code != http.StatusOK || len(bundledClient.queryCalls) != 2 {
		t.Fatalf("query param override status=%d calls=%d body=%s", rec.Code, len(bundledClient.queryCalls), rec.Body.String())
	}

	// 5. Loki datasource returns 400 loki_use_raw_query.
	rec = httptest.NewRecorder()
	logsHandler.HandleQuery(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/logs/query", strings.NewReader(`{"datasource_id":"ext-loki"}`)), user))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"code":"loki_use_raw_query"`) {
		t.Fatalf("loki structured query status=%d body=%s", rec.Code, rec.Body.String())
	}

	// 6. Setting an external VictoriaLogs datasource as default routes omitted datasource_id to it
	// even when bundled client is unconfigured.
	if _, err := repo.SetDefault(context.Background(), "ext-vl"); err != nil {
		t.Fatalf("SetDefault ext-vl: %v", err)
	}
	vlState.mu.Lock()
	vlState.lastAuthHeader = ""
	vlState.mu.Unlock()
	noBundledHandler := NewMonitoringLogsHandler(nil, newFakeSavedLogQueryRepo(), nil, nil, nil)
	noBundledHandler.SetQueryService(svc)
	noBundledHandler.now = func() time.Time { return time.Date(2026, 12, 31, 4, 30, 0, 0, time.UTC) }
	rec = httptest.NewRecorder()
	noBundledHandler.HandleQuery(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/logs/query", strings.NewReader(`{"include_summary":false}`)), user))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "link down") {
		t.Fatalf("default ext-vl query status=%d body=%s", rec.Code, rec.Body.String())
	}
	vlState.mu.Lock()
	gotAuth = vlState.lastAuthHeader
	vlState.mu.Unlock()
	if gotAuth != "Bearer ext-vl-token" {
		t.Fatalf("default ext-vl Authorization = %q, want Bearer ext-vl-token", gotAuth)
	}

	// 7. Setting an external Loki datasource as default returns 400 loki_use_raw_query when datasource_id is omitted.
	if _, err := repo.SetDefault(context.Background(), "ext-loki"); err != nil {
		t.Fatalf("SetDefault ext-loki: %v", err)
	}
	rec = httptest.NewRecorder()
	noBundledHandler.HandleQuery(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/logs/query", strings.NewReader(`{}`)), user))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"code":"loki_use_raw_query"`) {
		t.Fatalf("default ext-loki query status=%d body=%s", rec.Code, rec.Body.String())
	}
}
