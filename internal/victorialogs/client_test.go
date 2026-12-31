package victorialogs

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestClientConfig_AndTopicsList(t *testing.T) {
	var nilClient *Client
	if nilClient.Configured() {
		t.Fatal("nil client should not be configured")
	}
	for _, bad := range []string{"", "ftp://host", "http://:9428", "http://host:9428?x=1", "http://host:9428#f"} {
		if err := (ClientConfig{BaseURL: bad}).Validate(); err == nil {
			t.Errorf("Validate(%q) expected error", bad)
		}
	}
	cfg := DefaultClientConfig("http://127.0.0.1:9428/")
	cfg.QueryTimeout = 5 * time.Minute
	def := cfg.WithDefaults()
	if def.BaseURL != "http://127.0.0.1:9428" || def.QueryTimeout != MaxQueryTimeout {
		t.Fatalf("unexpected defaults: %+v", def)
	}

	if got := (LogEntry{}).TopicsList(); len(got) != 0 {
		t.Fatalf("empty TopicsList() = %v", got)
	}
	if got := (LogEntry{Topic: "bgp"}).TopicsList(); strings.Join(got, ",") != "bgp" {
		t.Fatalf("fallback TopicsList() = %v", got)
	}
	if got := (LogEntry{Topics: "system, error, ,critical"}).TopicsList(); strings.Join(got, ",") != "system,error,critical" {
		t.Fatalf("parsed TopicsList() = %v", got)
	}
}

func TestClient_QueryAndStreamQuery(t *testing.T) {
	var gotForm url.Values
	var mu sync.Mutex
	partial := "true"

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/select/logsql/query" || r.Method != http.MethodPost {
			http.Error(w, "bad route", http.StatusNotFound)
			return
		}
		_ = r.ParseForm()
		mu.Lock()
		gotForm = r.PostForm
		partialHdr := partial
		mu.Unlock()

		w.Header().Set("VL-Request-Duration-Seconds", "0.123")
		w.Header().Set("VL-Partial-Response", partialHdr)
		w.WriteHeader(http.StatusOK)
		// Return 3 rows for limit=2 to trigger HasMore=true.
		_, _ = fmt.Fprintln(w, `{"_time":"2026-06-15T12:00:02Z","_msg":"row-1","source_type":"syslog","topic":"bgp","custom":"val1","_stream":"{a=\"1\"}"}`)
		_, _ = fmt.Fprintln(w, `{"_time":"2026-06-15T12:00:01Z","_msg":"row-2","source_type":"syslog","topic":"system"}`)
		_, _ = fmt.Fprintln(w, `{"_time":"2026-06-15T12:00:00Z","_msg":"row-3","source_type":"syslog","topic":"system"}`)
	}))
	defer srv.Close()

	client, err := NewClient(DefaultClientConfig(srv.URL))
	if err != nil {
		t.Fatalf("NewClient() error = %v", err)
	}
	if !client.Configured() {
		t.Fatal("expected Configured() == true")
	}

	start := time.Date(2026, 6, 15, 11, 0, 0, 0, time.UTC)
	end := time.Date(2026, 6, 15, 12, 5, 0, 0, time.UTC)
	res, err := client.Query(context.Background(), QueryRequest{
		Filter: LogQueryFilter{SourceTypes: []string{SourceTypeSyslog}},
		Start:  start,
		End:    end,
		Limit:  2,
	})
	if err != nil {
		t.Fatalf("Query() error = %v", err)
	}
	if !res.HasMore {
		t.Fatal("expected HasMore == true when limit+1 rows returned")
	}
	if !res.Truncated {
		t.Fatal("expected Truncated == true from VL-Partial-Response")
	}
	if res.DurationMS != 123 {
		t.Fatalf("DurationMS = %d, want 123", res.DurationMS)
	}
	if len(res.Entries) != 2 {
		t.Fatalf("len(Entries) = %d, want 2", len(res.Entries))
	}
	if res.Entries[0].ExtraFields["custom"] != "val1" {
		t.Fatalf("missing custom ExtraField: %+v", res.Entries[0].ExtraFields)
	}
	if _, leaked := res.Entries[0].ExtraFields["_stream"]; leaked {
		t.Fatal("_stream must not leak into ExtraFields")
	}

	mu.Lock()
	qStr := gotForm.Get("query")
	mu.Unlock()
	if !strings.Contains(qStr, "limit 3") {
		t.Fatalf("expected limit+1 (3) in query form param, got %q", qStr)
	}

	// Verify MaxResponseBytes marks Truncated without crashing.
	smallCfg := DefaultClientConfig(srv.URL)
	smallCfg.MaxResponseBytes = 40
	smallClient, err := NewClient(smallCfg)
	if err != nil {
		t.Fatalf("NewClient() error = %v", err)
	}
	meta, err := smallClient.StreamQuery(context.Background(), QueryRequest{
		Filter: LogQueryFilter{SourceTypes: []string{SourceTypeSyslog}},
		Start:  start,
		End:    end,
		Limit:  10,
	}, func(LogEntry) error { return nil })
	if err != nil {
		t.Fatalf("StreamQuery() error = %v", err)
	}
	if !meta.Truncated {
		t.Fatal("expected Truncated == true when response exceeds MaxResponseBytes")
	}
}

func TestClient_HitsSeverityTopStatsAndFieldValues(t *testing.T) {
	var (
		mu          sync.Mutex
		statsQuery  string
		hitsField   string
		facetsField string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		switch r.URL.Path {
		case "/select/logsql/hits":
			mu.Lock()
			hitsField = r.PostForm.Get("field")
			mu.Unlock()
			_, _ = fmt.Fprint(w, `{
				"hits": [
					{
						"fields": {"topic": "bgp"},
						"timestamps": ["2026-06-15T12:00:00Z", "2026-06-15T12:01:00Z"],
						"values": [2, "5"],
						"total": 0
					},
					{
						"fields": {},
						"timestamps": ["2026-06-15T12:00:00Z", "2026-06-15T12:01:00Z"],
						"values": [1, 1],
						"total": "2"
					}
				]
			}`)
		case "/select/logsql/stats_query":
			mu.Lock()
			statsQuery = r.PostForm.Get("query")
			mu.Unlock()
			if strings.Contains(r.PostForm.Get("query"), "stats by (severity)") {
				_, _ = fmt.Fprint(w, `{
					"status": "success",
					"data": {
						"resultType": "vector",
						"result": [
							{"metric": {"severity": "critical"}, "value": [1781524800, "3"]},
							{"metric": {"severity": "error"}, "value": [1781524800, "7"]},
							{"metric": {"severity": "warning"}, "value": [1781524800, "4"]},
							{"metric": {"severity": "info"}, "value": [1781524800, "10"]}
						]
					}
				}`)
			} else {
				_, _ = fmt.Fprint(w, `{
					"status": "success",
					"data": {
						"resultType": "vector",
						"result": [
							{"metric": {"topic": "system"}, "value": [1781524800, "12"]},
							{"metric": {"topic": "bgp"}, "value": [1781524800, "25"]},
							{"metric": {"topic": "firewall"}, "value": [1781524800, "12"]}
						]
					}
				}`)
			}
		case "/select/logsql/field_values":
			mu.Lock()
			facetsField = r.PostForm.Get("field")
			mu.Unlock()
			_, _ = fmt.Fprint(w, `{
				"values": [
					{"value": "bgp", "hits": "15"},
					{"value": "system", "hits": 8}
				]
			}`)
		default:
			http.Error(w, "unknown path", http.StatusNotFound)
		}
	}))
	defer srv.Close()

	client, err := NewClient(DefaultClientConfig(srv.URL))
	if err != nil {
		t.Fatalf("NewClient() error = %v", err)
	}
	ctx := context.Background()
	start := time.Date(2026, 6, 15, 11, 0, 0, 0, time.UTC)
	end := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)
	filter := LogQueryFilter{SourceTypes: []string{SourceTypeSyslog}}

	hits, err := client.Hits(ctx, HitsRequest{Filter: filter, Start: start, End: end, Step: time.Minute, GroupBy: "topic"})
	if err != nil {
		t.Fatalf("Hits() error = %v", err)
	}
	if hitsField != "topic" || len(hits.Timestamps) != 2 || len(hits.Series) != 2 {
		t.Fatalf("unexpected hits: field=%q %+v", hitsField, hits)
	}
	if hits.Series[0].Key != "bgp" || hits.Series[0].Total != 7 || hits.Series[0].Values[1] != 5 {
		t.Fatalf("unexpected series[0]: %+v", hits.Series[0])
	}
	if hits.Series[1].Key != "other" || hits.Series[1].Total != 2 {
		t.Fatalf("unexpected series[1]: %+v", hits.Series[1])
	}

	sev, err := client.SeverityCounts(ctx, filter, start, end)
	if err != nil {
		t.Fatalf("SeverityCounts() error = %v", err)
	}
	if !strings.HasPrefix(statsQuery, "_time:[") {
		t.Fatalf("stats_query missing _time range prefix: %q", statsQuery)
	}
	if sev.Filtered != 24 || sev.CriticalError != 10 || sev.Warning != 4 || sev.BySeverity[SeverityDebug] != 0 {
		t.Fatalf("unexpected SeverityCounts: %+v", sev)
	}

	top, err := client.TopStats(ctx, TopStatsRequest{Filter: filter, Start: start, End: end, Field: "topic", Limit: 5})
	if err != nil {
		t.Fatalf("TopStats() error = %v", err)
	}
	if len(top) != 3 || top[0].Key != "bgp" || top[0].Count != 25 || top[1].Key != "firewall" || top[2].Key != "system" {
		t.Fatalf("unexpected TopStats ordering: %+v", top)
	}

	facets, err := client.FieldValues(ctx, FieldValuesRequest{Filter: filter, Start: start, End: end, Field: "topic", Limit: 10})
	if err != nil {
		t.Fatalf("FieldValues() error = %v", err)
	}
	if facetsField != "topic" || len(facets) != 2 || facets[0].Value != "bgp" || facets[0].Hits != 15 || facets[1].Hits != 8 {
		t.Fatalf("unexpected FieldValues: field=%q %+v", facetsField, facets)
	}
}

func TestClient_TailStreamingClampAndCancel(t *testing.T) {
	var (
		mu       sync.Mutex
		gotForms []url.Values
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		mu.Lock()
		gotForms = append(gotForms, r.PostForm)
		mu.Unlock()

		w.Header().Set("Content-Type", "application/stream+json")
		w.WriteHeader(http.StatusOK)
		flusher, _ := w.(http.Flusher)
		_, _ = fmt.Fprintln(w, `{"_time":"2026-06-15T12:00:00Z","_msg":"live-1","source_type":"syslog"}`)
		if flusher != nil {
			flusher.Flush()
		}
		<-r.Context().Done()
	}))
	defer srv.Close()

	client, err := NewClient(DefaultClientConfig(srv.URL))
	if err != nil {
		t.Fatalf("NewClient() error = %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	gotFirst := make(chan struct{})
	var firstOnce sync.Once
	var received []LogEntry
	errCh := make(chan error, 1)
	go func() {
		errCh <- client.Tail(ctx, TailRequest{
			Filter:          LogQueryFilter{SourceTypes: []string{SourceTypeSyslog}},
			StartOffset:     time.Hour,           // clamps to 15m (900s)
			RefreshInterval: 50 * time.Millisecond, // clamps to 500ms
		}, func(e LogEntry) error {
			received = append(received, e)
			firstOnce.Do(func() { close(gotFirst) })
			return nil
		})
	}()

	select {
	case <-gotFirst:
	case <-time.After(2 * time.Second):
		cancel()
		t.Fatal("Tail() did not deliver the initial live entry")
	}
	cancel()

	select {
	case err := <-errCh:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Tail() error = %v, want context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Tail() did not return promptly after ctx cancellation")
	}

	if len(received) != 1 || received[0].Message != "live-1" {
		t.Fatalf("unexpected received tail entries: %+v", received)
	}
	mu.Lock()
	form := gotForms[0]
	mu.Unlock()
	if got := form.Get("refresh_interval"); got != "500ms" {
		t.Fatalf("refresh_interval = %q, want clamped 500ms", got)
	}
	if got := form.Get("start_offset"); got != "900s" {
		t.Fatalf("start_offset = %q, want clamped 900s", got)
	}
}

func TestClient_RejectsRedirectsAcrossEndpoints(t *testing.T) {
	var targetHits atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		targetHits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer target.Close()

	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+r.URL.Path, http.StatusFound)
	}))
	defer source.Close()

	client, err := NewClient(DefaultClientConfig(source.URL))
	if err != nil {
		t.Fatalf("NewClient() error = %v", err)
	}
	ctx := context.Background()
	start := time.Date(2026, 6, 15, 11, 0, 0, 0, time.UTC)
	end := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)
	filter := LogQueryFilter{SourceTypes: []string{SourceTypeSyslog}}

	if _, err := client.Query(ctx, QueryRequest{Filter: filter, Start: start, End: end}); err == nil {
		t.Error("Query should reject 302 redirect")
	}
	if _, err := client.Hits(ctx, HitsRequest{Filter: filter, Start: start, End: end, Step: time.Minute}); err == nil {
		t.Error("Hits should reject 302 redirect")
	}
	if _, err := client.SeverityCounts(ctx, filter, start, end); err == nil {
		t.Error("SeverityCounts should reject 302 redirect")
	}
	if _, err := client.TopStats(ctx, TopStatsRequest{Filter: filter, Start: start, End: end, Field: "topic"}); err == nil {
		t.Error("TopStats should reject 302 redirect")
	}
	if _, err := client.FieldValues(ctx, FieldValuesRequest{Filter: filter, Start: start, End: end, Field: "topic"}); err == nil {
		t.Error("FieldValues should reject 302 redirect")
	}
	if err := client.Tail(ctx, TailRequest{Filter: filter}, func(LogEntry) error { return nil }); err == nil {
		t.Error("Tail should reject 302 redirect")
	}
	if targetHits.Load() != 0 {
		t.Fatalf("redirect target was hit %d times, want 0", targetHits.Load())
	}
}
