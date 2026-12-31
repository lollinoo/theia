package monitoringquery

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lollinoo/theia/internal/domain"
	"github.com/lollinoo/theia/internal/victorialogs"
)

func TestVictoriaLogsAdapter_QueryRawLogs_NDJSONAndSorting(t *testing.T) {
	t.Parallel()

	start := time.Date(2026, 5, 1, 10, 0, 0, 0, time.UTC)
	end := start.Add(30 * time.Minute)

	var gotExtraFilters string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/select/logsql/query" || r.Method != http.MethodPost {
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
		if err := r.ParseForm(); err != nil {
			t.Errorf("ParseForm: %v", err)
		}
		gotExtraFilters = r.PostForm.Get("extra_filters")
		w.Header().Set("VL-Partial-Response", "true")
		_, _ = io.WriteString(w, strings.Join([]string{
			`{"_time":"2026-05-01T10:01:00Z","_msg":"older line","source_type":"syslog","hostname":"rtr-1","vendor":"mikrotik","severity":"info","topic":"system","_stream_id":"sid-1","_stream":"{source_type=\"syslog\"}","vlan":100}`,
			"",
			`{"_time":"2026-05-01T10:02:00.500Z","_msg":"newer line","source_type":"syslog","hostname":"rtr-2","vendor":"mikrotik","severity":"error","topic":"bgp","topics":"bgp,routing","device_id":"dev-2","source_ip":"10.0.0.2","app_name":"ros","facility":"local0","protocol":"udp","custom_tag":"core","_internal":"skip"}`,
			`{"_time":"2026-05-01T10:03:00Z","_msg":"newest line","source_type":"syslog","hostname":"rtr-3","severity":"warning","topic":"dns"}`,
		}, "\n"))
	}))
	defer srv.Close()

	// External VL adapter: no system guard injected.
	adapter := NewVictoriaLogsAdapter("ext-vl", srv.URL, false, noRedirectClient(srv), nil, 5*time.Second)

	res, err := adapter.QueryRawLogs(context.Background(), RawLogsQueryRequest{
		Query:     `severity:="error"`,
		Start:     start,
		End:       end,
		Limit:     2,
		Direction: "desc",
	})
	if err != nil {
		t.Fatalf("QueryRawLogs failed: %v", err)
	}
	if gotExtraFilters != "" {
		t.Fatalf("external VL should not inject extra_filters, got %q", gotExtraFilters)
	}
	if res.DatasourceType != domain.DatasourceTypeVictoriaLogs || !res.Truncated || !res.HasMore || res.Count != 2 {
		t.Fatalf("unexpected metadata: type=%s truncated=%v hasMore=%v count=%d",
			res.DatasourceType, res.Truncated, res.HasMore, res.Count)
	}
	if res.Entries[0].Message != "newest line" || res.Entries[1].Message != "newer line" {
		t.Fatalf("unexpected desc order: %+v", res.Entries)
	}
	newer := res.Entries[1]
	if newer.DeviceID != "dev-2" || newer.SourceIP != "10.0.0.2" || newer.AppName != "ros" ||
		newer.Facility != "local0" || newer.Protocol != "udp" || strings.Join(newer.Topics, ",") != "bgp,routing" {
		t.Fatalf("unexpected field mapping: %+v", newer)
	}
	if newer.ExtraFields["custom_tag"] != "core" {
		t.Fatalf("expected custom_tag in ExtraFields, got %+v", newer.ExtraFields)
	}
	if _, leaked := newer.ExtraFields["_internal"]; leaked {
		t.Fatalf("underscore field should be omitted from ExtraFields")
	}

	// Verify ascending sort keeps numeric extra field ("100") and drops _stream.
	resAsc, err := adapter.QueryRawLogs(context.Background(), RawLogsQueryRequest{
		Query:     `*`,
		Start:     start,
		End:       end,
		Limit:     10,
		Direction: "asc",
	})
	if err != nil {
		t.Fatalf("QueryRawLogs asc failed: %v", err)
	}
	if resAsc.Entries[0].Message != "older line" || resAsc.Entries[0].ExtraFields["vlan"] != "100" || resAsc.Entries[0].StreamID != "sid-1" {
		t.Fatalf("unexpected first asc entry: %+v", resAsc.Entries[0])
	}
	if _, leaked := resAsc.Entries[0].ExtraFields["_stream"]; leaked {
		t.Fatalf("_stream must be omitted from ExtraFields")
	}
}

func TestVictoriaLogsAdapter_ThreeLayerSystemReadGuard(t *testing.T) {
	t.Parallel()

	start := time.Date(2026, 5, 1, 10, 0, 0, 0, time.UTC)
	end := start.Add(15 * time.Minute)

	var (
		hits            int32
		gotExtraFilters string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		_ = r.ParseForm()
		gotExtraFilters = r.PostForm.Get("extra_filters")
		// Intentionally ignore extra_filters and return mixed syslog + theia_backend rows
		// to prove Layer 3 post-parse filtering drops theia_backend entries.
		_, _ = io.WriteString(w, strings.Join([]string{
			`{"_time":"2026-05-01T10:01:00Z","_msg":"secret backend log","source_type":"theia_backend","severity":"info"}`,
			`{"_time":"2026-05-01T10:02:00Z","_msg":"mixed-case backend log","source_type":"THEIA_BACKEND","severity":"error"}`,
			`{"_time":"2026-05-01T10:03:00Z","_msg":"router syslog ok","source_type":"syslog","severity":"info"}`,
		}, "\n"))
	}))
	defer srv.Close()

	sysAdapter := NewVictoriaLogsAdapter("bundled-vl", srv.URL, true, noRedirectClient(srv), nil, 5*time.Second)

	// Layer 1: explicit reference to theia_backend (even uppercase) rejected before hitting upstream.
	for _, q := range []string{`source_type:="theia_backend"`, `source_type:="THEIA_BACKEND" | stats count()`} {
		_, err := sysAdapter.QueryRawLogs(context.Background(), RawLogsQueryRequest{
			Query:           q,
			Start:           start,
			End:             end,
			AllowSystemLogs: false,
		})
		if !errors.Is(err, ErrPermissionDenied) {
			t.Fatalf("query %q: got err=%v, want ErrPermissionDenied", q, err)
		}
	}
	if got := atomic.LoadInt32(&hits); got != 0 {
		t.Fatalf("Layer 1 should reject before upstream call, got %d hits", got)
	}

	// Layer 2 & Layer 3: extra_filters injected AND upstream theia_backend rows stripped post-parse.
	resNoPerm, err := sysAdapter.QueryRawLogs(context.Background(), RawLogsQueryRequest{
		Query:           `*`,
		Start:           start,
		End:             end,
		Limit:           10,
		AllowSystemLogs: false,
	})
	if err != nil {
		t.Fatalf("QueryRawLogs without system perm failed: %v", err)
	}
	if gotExtraFilters != `source_type:="syslog"` {
		t.Fatalf("Layer 2 extra_filters = %q, want source_type:=\"syslog\"", gotExtraFilters)
	}
	if resNoPerm.Count != 1 || resNoPerm.Entries[0].SourceType != victorialogs.SourceTypeSyslog {
		t.Fatalf("Layer 3 failed to drop theia_backend rows: %+v", resNoPerm.Entries)
	}

	// With monitoring:system:read (AllowSystemLogs=true): explicit query allowed, no extra_filters, all 3 rows kept.
	resPerm, err := sysAdapter.QueryRawLogs(context.Background(), RawLogsQueryRequest{
		Query:           `source_type:="theia_backend"`,
		Start:           start,
		End:             end,
		Limit:           10,
		AllowSystemLogs: true,
	})
	if err != nil {
		t.Fatalf("QueryRawLogs with system perm failed: %v", err)
	}
	if gotExtraFilters != "" {
		t.Fatalf("extra_filters must not be injected when AllowSystemLogs=true, got %q", gotExtraFilters)
	}
	if resPerm.Count != 3 {
		t.Fatalf("expected all 3 rows when AllowSystemLogs=true, got %d", resPerm.Count)
	}
}

func TestVictoriaLogsAdapter_ResponseCapRedirectAndInvalidNDJSON(t *testing.T) {
	t.Parallel()

	start := time.Date(2026, 5, 1, 10, 0, 0, 0, time.UTC)
	end := start.Add(5 * time.Minute)

	t.Run("16 MiB cap returns ErrResponseTooLarge", func(t *testing.T) {
		t.Parallel()
		chunk := []byte(strings.Repeat("x", 64*1024))
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var written int64
			for written <= MaxResponseBytes {
				n, err := w.Write(chunk)
				if err != nil {
					return
				}
				written += int64(n)
			}
		}))
		defer srv.Close()

		a := NewVictoriaLogsAdapter("ext-vl", srv.URL, false, noRedirectClient(srv), nil, 10*time.Second)
		_, err := a.QueryRawLogs(context.Background(), RawLogsQueryRequest{Query: "*", Start: start, End: end})
		if !errors.Is(err, ErrResponseTooLarge) {
			t.Fatalf("got err=%v, want ErrResponseTooLarge", err)
		}
	})

	t.Run("3xx redirect returns ErrUpstreamRedirectBlocked", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "http://127.0.0.1:1/", http.StatusFound)
		}))
		defer srv.Close()

		a := NewVictoriaLogsAdapter("ext-vl", srv.URL, false, noRedirectClient(srv), nil, 5*time.Second)
		_, err := a.QueryRawLogs(context.Background(), RawLogsQueryRequest{Query: "*", Start: start, End: end})
		if !errors.Is(err, ErrUpstreamRedirectBlocked) {
			t.Fatalf("got err=%v, want ErrUpstreamRedirectBlocked", err)
		}
	})

	t.Run("malformed NDJSON returns ErrUpstreamFailed", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, "{not-valid-json}\n")
		}))
		defer srv.Close()

		a := NewVictoriaLogsAdapter("ext-vl", srv.URL, false, noRedirectClient(srv), nil, 5*time.Second)
		_, err := a.QueryRawLogs(context.Background(), RawLogsQueryRequest{Query: "*", Start: start, End: end})
		if !errors.Is(err, ErrUpstreamFailed) {
			t.Fatalf("got err=%v, want ErrUpstreamFailed", err)
		}
	})

	t.Run("HTTP 400 401 500 on query and field_names", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			status  int
			wantErr error
		}{
			{status: http.StatusBadRequest, wantErr: ErrBadQuery},
			{status: http.StatusUnauthorized, wantErr: ErrUpstreamFailed},
			{status: http.StatusInternalServerError, wantErr: ErrUpstreamFailed},
		} {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
			}))
			a := NewVictoriaLogsAdapter("ext-vl", srv.URL, false, noRedirectClient(srv), nil, 5*time.Second)
			_, qErr := a.QueryRawLogs(context.Background(), RawLogsQueryRequest{Query: "*", Start: start, End: end})
			_, lErr := a.Labels(context.Background(), LabelsRequest{})
			srv.Close()
			if !errors.Is(qErr, tc.wantErr) {
				t.Fatalf("query status %d: got %v, want %v", tc.status, qErr, tc.wantErr)
			}
			if !errors.Is(lErr, tc.wantErr) {
				t.Fatalf("labels status %d: got %v, want %v", tc.status, lErr, tc.wantErr)
			}
		}
	})
}

func TestVictoriaLogsAdapter_LabelsLabelValuesAndTestConnection(t *testing.T) {
	t.Parallel()

	t.Run("labels and label values", func(t *testing.T) {
		t.Parallel()
		var gotField, gotLimit string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = r.ParseForm()
			switch r.URL.Path {
			case "/select/logsql/field_names":
				_, _ = io.WriteString(w, `{"values":[{"value":"topic"},{"value":""},{"value":"severity"}]}`)
			case "/select/logsql/field_values":
				gotField = r.PostForm.Get("field")
				gotLimit = r.PostForm.Get("limit")
				_, _ = io.WriteString(w, `{"values":[{"value":"error"},{"value":"info"}]}`)
			default:
				http.NotFound(w, r)
			}
		}))
		defer srv.Close()

		a := NewVictoriaLogsAdapter("ext-vl", srv.URL, false, noRedirectClient(srv), nil, 5*time.Second)
		labels, err := a.Labels(context.Background(), LabelsRequest{})
		if err != nil {
			t.Fatalf("Labels failed: %v", err)
		}
		if strings.Join(labels.Labels, ",") != "severity,topic" {
			t.Fatalf("labels = %v, want [severity topic]", labels.Labels)
		}

		values, err := a.LabelValues(context.Background(), LabelValuesRequest{Label: "severity", Limit: 99999})
		if err != nil {
			t.Fatalf("LabelValues failed: %v", err)
		}
		if gotField != "severity" || gotLimit != fmt.Sprintf("%d", MaxSeriesLimit) {
			t.Fatalf("field=%q limit=%q", gotField, gotLimit)
		}
		if strings.Join(values.Values, ",") != "error,info" {
			t.Fatalf("values = %v", values.Values)
		}
		if _, err := a.LabelValues(context.Background(), LabelValuesRequest{Label: "  "}); !errors.Is(err, ErrBadQuery) {
			t.Fatalf("expected ErrBadQuery for blank label, got %v", err)
		}
	})

	t.Run("bundled system VL scopes Labels and LabelValues when AllowSystemLogs is false", func(t *testing.T) {
		t.Parallel()
		var gotQuery, gotExtraFilters string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = r.ParseForm()
			gotQuery = r.PostForm.Get("query")
			gotExtraFilters = r.PostForm.Get("extra_filters")
			switch r.URL.Path {
			case "/select/logsql/field_names":
				_, _ = io.WriteString(w, `{"values":[{"value":"severity"}]}`)
			case "/select/logsql/field_values":
				_, _ = io.WriteString(w, `{"values":[{"value":"info"}]}`)
			default:
				http.NotFound(w, r)
			}
		}))
		defer srv.Close()

		sysAdapter := NewVictoriaLogsAdapter("bundled-vl", srv.URL, true, noRedirectClient(srv), nil, 5*time.Second)

		if _, err := sysAdapter.Labels(context.Background(), LabelsRequest{AllowSystemLogs: false}); err != nil {
			t.Fatalf("Labels without system perm failed: %v", err)
		}
		if gotQuery != `source_type:="syslog"` || gotExtraFilters != `source_type:="syslog"` {
			t.Fatalf("Labels without system perm: query=%q extra_filters=%q", gotQuery, gotExtraFilters)
		}

		if _, err := sysAdapter.LabelValues(context.Background(), LabelValuesRequest{Label: "_msg", AllowSystemLogs: false}); err != nil {
			t.Fatalf("LabelValues without system perm failed: %v", err)
		}
		if gotQuery != `source_type:="syslog"` || gotExtraFilters != `source_type:="syslog"` {
			t.Fatalf("LabelValues without system perm: query=%q extra_filters=%q", gotQuery, gotExtraFilters)
		}

		if _, err := sysAdapter.Labels(context.Background(), LabelsRequest{AllowSystemLogs: true}); err != nil {
			t.Fatalf("Labels with system perm failed: %v", err)
		}
		if gotQuery != "*" || gotExtraFilters != "" {
			t.Fatalf("Labels with system perm: query=%q extra_filters=%q", gotQuery, gotExtraFilters)
		}

		if _, err := sysAdapter.LabelValues(context.Background(), LabelValuesRequest{Label: "_msg", AllowSystemLogs: true}); err != nil {
			t.Fatalf("LabelValues with system perm failed: %v", err)
		}
		if gotQuery != "*" || gotExtraFilters != "" {
			t.Fatalf("LabelValues with system perm: query=%q extra_filters=%q", gotQuery, gotExtraFilters)
		}
	})

	t.Run("TestConnection health ok", func(t *testing.T) {
		t.Parallel()
		var paths []string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			paths = append(paths, r.URL.Path)
			w.WriteHeader(http.StatusOK)
		}))
		defer srv.Close()

		a := NewVictoriaLogsAdapter("ext-vl", srv.URL, false, noRedirectClient(srv), nil, 5*time.Second)
		res := a.TestConnection(context.Background())
		if !res.OK || res.Status != ConnectionTestOK {
			t.Fatalf("got %+v, want ok", res)
		}
		if strings.Join(paths, ",") != "/health" {
			t.Fatalf("paths = %v", paths)
		}
	})

	for _, code := range []int{http.StatusNotFound, http.StatusMethodNotAllowed} {
		t.Run(fmt.Sprintf("TestConnection health %d falls back to field_names", code), func(t *testing.T) {
			t.Parallel()
			var trace []string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				trace = append(trace, r.Method+" "+r.URL.Path)
				if r.URL.Path == "/health" {
					w.WriteHeader(code)
					return
				}
				_ = r.ParseForm()
				if r.PostForm.Get("query") != "*" || r.PostForm.Get("limit") != "1" {
					t.Errorf("unexpected fallback form: %+v", r.PostForm)
				}
				_, _ = io.WriteString(w, `{"values":[]}`)
			}))
			defer srv.Close()

			a := NewVictoriaLogsAdapter("ext-vl", srv.URL, false, noRedirectClient(srv), nil, 5*time.Second)
			res := a.TestConnection(context.Background())
			if !res.OK || res.Status != ConnectionTestOK {
				t.Fatalf("got %+v, want ok via fallback", res)
			}
			want := "GET /health,POST /select/logsql/field_names"
			if strings.Join(trace, ",") != want {
				t.Fatalf("trace = %v, want %s", trace, want)
			}
		})
	}

	t.Run("TestConnection fast-fails on 401 without fallback", func(t *testing.T) {
		t.Parallel()
		var hits int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			atomic.AddInt32(&hits, 1)
			w.WriteHeader(http.StatusUnauthorized)
		}))
		defer srv.Close()

		a := NewVictoriaLogsAdapter("ext-vl", srv.URL, false, noRedirectClient(srv), nil, 5*time.Second)
		res := a.TestConnection(context.Background())
		if res.OK || res.Status != ConnectionTestAuthFailed {
			t.Fatalf("got %+v, want auth_failed", res)
		}
		if atomic.LoadInt32(&hits) != 1 {
			t.Fatalf("expected 1 hit, got %d", hits)
		}
	})
}
