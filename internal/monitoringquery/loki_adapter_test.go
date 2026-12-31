package monitoringquery

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lollinoo/theia/internal/domain"
)

func TestLokiAdapter_QueryLogs_ParamsHeadersNormalizationAndSorting(t *testing.T) {
	t.Parallel()

	start := time.Date(2026, 5, 1, 10, 0, 0, 0, time.UTC)
	end := start.Add(15 * time.Minute)
	ts1 := start.Add(1 * time.Second).UnixNano()
	ts2 := start.Add(2 * time.Second).UnixNano()
	ts3 := start.Add(2 * time.Second).UnixNano() // Same ns as ts2 for deterministic tie-break.

	var (
		gotPath      string
		gotStart     string
		gotEnd       string
		gotDirection string
		gotLimit     string
		gotOrgID     string
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotStart = r.URL.Query().Get("start")
		gotEnd = r.URL.Query().Get("end")
		gotDirection = r.URL.Query().Get("direction")
		gotLimit = r.URL.Query().Get("limit")
		gotOrgID = r.Header.Get("X-Scope-OrgID")
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{
			"status": "success",
			"data": {
				"resultType": "streams",
				"result": [
					{
						"stream": {
							"host": "rtr-edge-2",
							"level": "warn",
							"job": "mikrotik",
							"topics": "system, warning",
							"env": "prod"
						},
						"values": [
							["%d", "interface flap"],
							["%d", "link restored"]
						]
					},
					{
						"stream": {
							"hostname": "rtr-core-1",
							"detected_level": "crit",
							"app": "routeros",
							"vendor": "mikrotik",
							"device_id": "dev-123",
							"source_ip": "10.0.0.1",
							"facility": "local0",
							"protocol": "udp",
							"topic": "bgp",
							"empty_label": "  "
						},
						"values": [
							["%d", "bgp session down"]
						]
					}
				]
			}
		}`, ts1, ts2, ts3)
	}))
	defer srv.Close()

	client := noRedirectClient(srv)
	client.Transport = NewAuthRoundTripper(client.Transport, domain.DatasourceAuthNone, "", domain.DatasourceAuthSecrets{}, "isp-tenant-7")
	adapter := NewLokiAdapter("ds-loki", srv.URL, client, 5*time.Second)

	// Descending (default -> backward) with limit=2 triggers has_more=true on 3 entries.
	resDesc, err := adapter.QueryLogs(context.Background(), RawLogsQueryRequest{
		Query:     `{job="mikrotik"}`,
		Start:     start,
		End:       end,
		Limit:     2,
		Direction: "desc",
	})
	if err != nil {
		t.Fatalf("QueryLogs desc failed: %v", err)
	}
	if gotPath != "/loki/api/v1/query_range" {
		t.Fatalf("path = %q, want /loki/api/v1/query_range", gotPath)
	}
	if gotStart != strconv.FormatInt(start.UnixNano(), 10) || gotEnd != strconv.FormatInt(end.UnixNano(), 10) {
		t.Fatalf("nanosecond start/end mismatch: start=%s end=%s", gotStart, gotEnd)
	}
	if gotDirection != "backward" || gotLimit != "3" {
		t.Fatalf("direction=%q limit=%q, want backward and 3", gotDirection, gotLimit)
	}
	if gotOrgID != "isp-tenant-7" {
		t.Fatalf("X-Scope-OrgID = %q, want isp-tenant-7", gotOrgID)
	}
	if resDesc.DatasourceType != domain.DatasourceTypeLoki || !resDesc.HasMore || resDesc.Count != 2 {
		t.Fatalf("unexpected desc meta: type=%s hasMore=%v count=%d", resDesc.DatasourceType, resDesc.HasMore, resDesc.Count)
	}

	// Tie-break at ts2/ts3 sorts rtr-core-1 before rtr-edge-2 by Hostname.
	first := resDesc.Entries[0]
	if first.Hostname != "rtr-core-1" || first.Severity != "critical" || first.SourceType != "loki" ||
		first.AppName != "routeros" || first.Vendor != "mikrotik" || first.DeviceID != "dev-123" ||
		first.SourceIP != "10.0.0.1" || first.Facility != "local0" || first.Protocol != "udp" ||
		first.Topic != "bgp" || len(first.Topics) != 1 || first.Topics[0] != "bgp" {
		t.Fatalf("unexpected normalized first entry: %+v", first)
	}
	if len(first.ExtraFields) != 0 {
		t.Fatalf("expected consumed/blank labels omitted from ExtraFields, got %+v", first.ExtraFields)
	}

	second := resDesc.Entries[1]
	if second.Hostname != "rtr-edge-2" || second.Severity != "warning" || second.Topic != "mikrotik" {
		t.Fatalf("unexpected normalized second entry: %+v", second)
	}
	if strings.Join(second.Topics, ",") != "system,warning" {
		t.Fatalf("second.Topics = %v, want [system warning]", second.Topics)
	}
	if second.ExtraFields["env"] != "prod" {
		t.Fatalf("expected unconsumed label env=prod in ExtraFields, got %+v", second.ExtraFields)
	}

	// Ascending -> forward direction, oldest entry first.
	resAsc, err := adapter.QueryLogs(context.Background(), RawLogsQueryRequest{
		Query:     `{job="mikrotik"}`,
		Start:     start,
		End:       end,
		Limit:     10,
		Direction: "asc",
	})
	if err != nil {
		t.Fatalf("QueryLogs asc failed: %v", err)
	}
	if gotDirection != "forward" {
		t.Fatalf("asc direction = %q, want forward", gotDirection)
	}
	if resAsc.HasMore || resAsc.Count != 3 {
		t.Fatalf("unexpected asc meta: hasMore=%v count=%d", resAsc.HasMore, resAsc.Count)
	}
	if resAsc.Entries[0].Message != "interface flap" || resAsc.Entries[1].Hostname != "rtr-core-1" || resAsc.Entries[2].Message != "link restored" {
		t.Fatalf("unexpected ascending sort order: %+v", resAsc.Entries)
	}
}

func TestLokiAdapter_QueryLogs_RejectsNonStreamsAndBadInputs(t *testing.T) {
	t.Parallel()

	start := time.Date(2026, 5, 1, 10, 0, 0, 0, time.UTC)
	end := start.Add(5 * time.Minute)

	for _, rt := range []string{"matrix", "vector", "scalar"} {
		t.Run("reject resultType "+rt, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				fmt.Fprintf(w, `{"status":"success","data":{"resultType":"%s","result":[]}}`, rt)
			}))
			defer srv.Close()

			a := NewLokiAdapter("ds-loki", srv.URL, noRedirectClient(srv), 5*time.Second)
			_, err := a.QueryLogs(context.Background(), RawLogsQueryRequest{
				Query: `count_over_time({job="a"}[5m])`,
				Start: start,
				End:   end,
			})
			if !errors.Is(err, ErrBadQuery) {
				t.Fatalf("resultType=%s: got err=%v, want ErrBadQuery", rt, err)
			}
		})
	}

	t.Run("empty query and invalid window", func(t *testing.T) {
		t.Parallel()
		a := NewLokiAdapter("ds-loki", "http://127.0.0.1:1", http.DefaultClient, time.Second)
		if _, err := a.QueryLogs(context.Background(), RawLogsQueryRequest{Query: " ", Start: start, End: end}); !errors.Is(err, ErrBadQuery) {
			t.Fatalf("expected ErrBadQuery for empty query, got %v", err)
		}
		if _, err := a.QueryLogs(context.Background(), RawLogsQueryRequest{Query: `{a="b"}`, Start: end, End: start}); !errors.Is(err, ErrBadQuery) {
			t.Fatalf("expected ErrBadQuery for start>=end, got %v", err)
		}
		// Extreme timestamps outside safe UnixNano range (1970..2262) and >366d window rejected.
		pre1970 := time.Date(1969, 12, 31, 23, 0, 0, 0, time.UTC)
		post2262 := time.Date(2263, 1, 1, 0, 0, 0, 0, time.UTC)
		if _, err := a.QueryLogs(context.Background(), RawLogsQueryRequest{Query: `{a="b"}`, Start: pre1970, End: pre1970.Add(time.Hour)}); !errors.Is(err, ErrBadQuery) {
			t.Fatalf("expected ErrBadQuery for pre-1970 start, got %v", err)
		}
		if _, err := a.QueryLogs(context.Background(), RawLogsQueryRequest{Query: `{a="b"}`, Start: post2262.Add(-time.Hour), End: post2262}); !errors.Is(err, ErrBadQuery) {
			t.Fatalf("expected ErrBadQuery for post-2262 end, got %v", err)
		}
		if _, err := a.QueryLogs(context.Background(), RawLogsQueryRequest{Query: `{a="b"}`, Start: start, End: start.Add(367 * 24 * time.Hour)}); !errors.Is(err, ErrBadQuery) {
			t.Fatalf("expected ErrBadQuery for >366d window, got %v", err)
		}
		if _, err := a.Labels(context.Background(), LabelsRequest{Start: pre1970}); !errors.Is(err, ErrBadQuery) {
			t.Fatalf("expected ErrBadQuery for Labels pre-1970 start, got %v", err)
		}
		if _, err := a.LabelValues(context.Background(), LabelValuesRequest{Label: "host", End: post2262}); !errors.Is(err, ErrBadQuery) {
			t.Fatalf("expected ErrBadQuery for LabelValues post-2262 end, got %v", err)
		}
	})

	t.Run("upstream 3xx 400 401 and 16 MiB cap", func(t *testing.T) {
		t.Parallel()
		chunk := []byte(strings.Repeat("z", 64*1024))
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			q := r.URL.Query().Get("query")
			switch {
			case strings.Contains(q, "redir"):
				http.Redirect(w, r, "http://127.0.0.1:1/", http.StatusMovedPermanently)
			case strings.Contains(q, "bad"):
				w.WriteHeader(http.StatusBadRequest)
				_, _ = io.WriteString(w, "parse error")
			case strings.Contains(q, "huge"):
				var written int64
				for written <= MaxResponseBytes {
					n, err := w.Write(chunk)
					if err != nil {
						return
					}
					written += int64(n)
				}
			default:
				w.WriteHeader(http.StatusUnauthorized)
			}
		}))
		defer srv.Close()

		a := NewLokiAdapter("ds-loki", srv.URL, noRedirectClient(srv), 10*time.Second)
		if _, err := a.QueryLogs(context.Background(), RawLogsQueryRequest{Query: `{q="redir"}`, Start: start, End: end}); !errors.Is(err, ErrUpstreamRedirectBlocked) {
			t.Fatalf("expected ErrUpstreamRedirectBlocked, got %v", err)
		}
		if _, err := a.QueryLogs(context.Background(), RawLogsQueryRequest{Query: `{q="bad"}`, Start: start, End: end}); !errors.Is(err, ErrBadQuery) {
			t.Fatalf("expected ErrBadQuery on 400, got %v", err)
		}
		if _, err := a.QueryLogs(context.Background(), RawLogsQueryRequest{Query: `{q="huge"}`, Start: start, End: end}); !errors.Is(err, ErrResponseTooLarge) {
			t.Fatalf("expected ErrResponseTooLarge on >16 MiB, got %v", err)
		}
		if _, err := a.QueryLogs(context.Background(), RawLogsQueryRequest{Query: `{q="auth"}`, Start: start, End: end}); !errors.Is(err, ErrUpstreamFailed) {
			t.Fatalf("expected ErrUpstreamFailed on 401, got %v", err)
		}
	})
}

func TestLokiAdapter_LabelsAndLabelValues(t *testing.T) {
	t.Parallel()

	start := time.Date(2026, 5, 1, 10, 0, 0, 0, time.UTC)
	end := start.Add(time.Hour)
	var gotEscaped string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Query().Get("start") != strconv.FormatInt(start.UnixNano(), 10) {
			t.Errorf("expected nanosecond start, got %q", r.URL.Query().Get("start"))
		}
		switch r.URL.Path {
		case "/loki/api/v1/labels":
			_, _ = io.WriteString(w, `{"status":"success","data":["severity","host","app"]}`)
		default:
			gotEscaped = r.URL.EscapedPath()
			_, _ = io.WriteString(w, `{"status":"success","data":["error","warning"]}`)
		}
	}))
	defer srv.Close()

	a := NewLokiAdapter("ds-loki", srv.URL, noRedirectClient(srv), 5*time.Second)

	labels, err := a.Labels(context.Background(), LabelsRequest{Start: start, End: end})
	if err != nil {
		t.Fatalf("Labels failed: %v", err)
	}
	if strings.Join(labels.Labels, ",") != "app,host,severity" {
		t.Fatalf("labels not sorted: %v", labels.Labels)
	}

	values, err := a.LabelValues(context.Background(), LabelValuesRequest{Label: "meta/severity", Start: start, End: end})
	if err != nil {
		t.Fatalf("LabelValues failed: %v", err)
	}
	if gotEscaped != "/loki/api/v1/label/meta%2Fseverity/values" {
		t.Fatalf("escaped path = %q", gotEscaped)
	}
	if strings.Join(values.Values, ",") != "error,warning" {
		t.Fatalf("values = %v", values.Values)
	}

	if _, err := a.LabelValues(context.Background(), LabelValuesRequest{Label: ""}); !errors.Is(err, ErrBadQuery) {
		t.Fatalf("expected ErrBadQuery for empty label, got %v", err)
	}
	for _, badLabel := range []string{".", "..", "bad\nlabel", "bad\rlabel", "bad\x00label"} {
		if _, err := a.LabelValues(context.Background(), LabelValuesRequest{Label: badLabel}); !errors.Is(err, ErrBadQuery) {
			t.Fatalf("label %q: expected ErrBadQuery, got %v", badLabel, err)
		}
	}
}

func TestLokiAdapter_TestConnection_FallbackAndAuthFastFail(t *testing.T) {
	t.Parallel()

	t.Run("ready 200 succeeds without fallback", func(t *testing.T) {
		t.Parallel()
		var paths []string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			paths = append(paths, r.URL.Path)
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, "ready")
		}))
		defer srv.Close()

		a := NewLokiAdapter("ds-loki", srv.URL, noRedirectClient(srv), 5*time.Second)
		res := a.TestConnection(context.Background())
		if !res.OK || res.Status != ConnectionTestOK {
			t.Fatalf("got %+v, want ok", res)
		}
		if strings.Join(paths, ",") != "/loki/api/v1/ready" {
			t.Fatalf("paths = %v", paths)
		}
	})

	for _, code := range []int{http.StatusNotFound, http.StatusMethodNotAllowed} {
		t.Run(fmt.Sprintf("ready %d falls back to labels", code), func(t *testing.T) {
			t.Parallel()
			var paths []string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				paths = append(paths, r.URL.Path)
				if r.URL.Path == "/loki/api/v1/ready" {
					w.WriteHeader(code)
					return
				}
				_, _ = io.WriteString(w, `{"status":"success","data":["job"]}`)
			}))
			defer srv.Close()

			a := NewLokiAdapter("ds-loki", srv.URL, noRedirectClient(srv), 5*time.Second)
			res := a.TestConnection(context.Background())
			if !res.OK || res.Status != ConnectionTestOK {
				t.Fatalf("got %+v, want ok via fallback", res)
			}
			if strings.Join(paths, ",") != "/loki/api/v1/ready,/loki/api/v1/labels" {
				t.Fatalf("paths = %v", paths)
			}
		})
	}

	for _, code := range []int{http.StatusUnauthorized, http.StatusForbidden} {
		t.Run(fmt.Sprintf("ready %d fast-fails auth_failed without fallback", code), func(t *testing.T) {
			t.Parallel()
			var hits int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				atomic.AddInt32(&hits, 1)
				w.WriteHeader(code)
			}))
			defer srv.Close()

			a := NewLokiAdapter("ds-loki", srv.URL, noRedirectClient(srv), 5*time.Second)
			res := a.TestConnection(context.Background())
			if res.OK || res.Status != ConnectionTestAuthFailed {
				t.Fatalf("got %+v, want auth_failed", res)
			}
			if atomic.LoadInt32(&hits) != 1 {
				t.Fatalf("expected 1 hit on %d, got %d", code, hits)
			}
		})
	}
}
