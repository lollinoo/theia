package victorialogs

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/lollinoo/theia/internal/observability"
)

func vlMetric(t *testing.T, reg *observability.Registry, name string) float64 {
	t.Helper()
	for _, line := range strings.Split(string(reg.MarshalPrometheus()), "\n") {
		if strings.HasPrefix(line, name+" ") {
			parts := strings.Fields(line)
			if len(parts) != 2 {
				t.Fatalf("unexpected metric line %q", line)
			}
			v, err := strconv.ParseFloat(parts[1], 64)
			if err != nil {
				t.Fatalf("parse metric %q: %v", line, err)
			}
			return v
		}
	}
	return 0
}

func waitFor(t *testing.T, timeout time.Duration, cond func() bool, desc string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", desc)
}

func decodeGzipJSONLines(t *testing.T, compressed []byte) []LogEntry {
	t.Helper()
	gr, err := gzip.NewReader(bytes.NewReader(compressed))
	if err != nil {
		t.Fatalf("gzip.NewReader() error = %v", err)
	}
	defer gr.Close()
	raw, err := io.ReadAll(gr)
	if err != nil {
		t.Fatalf("gzip ReadAll() error = %v", err)
	}
	var out []LogEntry
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if line == "" {
			continue
		}
		var e LogEntry
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			t.Fatalf("unmarshal jsonline %q: %v", line, err)
		}
		out = append(out, e)
	}
	return out
}

func TestWriterConfig_ValidateAndDefaults(t *testing.T) {
	for _, bad := range []string{
		"",
		"ftp://example.com/insert/jsonline",
		"http:///insert/jsonline",
		"http://:9428/insert/jsonline",
		"http://127.0.0.1:9428/insert/jsonline?extra=1",
		"http://127.0.0.1:9428/insert/jsonline#frag",
	} {
		if err := (WriterConfig{EndpointURL: bad}).Validate(); err == nil {
			t.Errorf("Validate(%q) expected error", bad)
		}
	}
	if err := (WriterConfig{EndpointURL: "http://127.0.0.1:9428/insert/jsonline", MaxRetries: -1}).Validate(); err == nil {
		t.Fatal("expected error for negative MaxRetries")
	}

	cfg := DefaultWriterConfig("http://127.0.0.1:9428/insert/jsonline")
	cfg.ShutdownFlushTimeout = 30 * time.Second
	if got := cfg.WithDefaults().ShutdownFlushTimeout; got != MaxShutdownFlushTimeout {
		t.Fatalf("ShutdownFlushTimeout = %v, want %v", got, MaxShutdownFlushTimeout)
	}
}

func TestWriter_GzipJSONLineAndStreamFields(t *testing.T) {
	var (
		mu      sync.Mutex
		gotPath string
		gotQ    string
		gotHdr  http.Header
		gotBody []byte
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		gotPath = r.URL.Path
		gotQ = r.URL.RawQuery
		gotHdr = r.Header.Clone()
		gotBody = body
		mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	reg := observability.NewRegistry()
	cfg := DefaultWriterConfig(srv.URL + "/insert/jsonline")
	cfg.BatchSize = 2
	cfg.FlushInterval = time.Hour
	cfg.Registry = reg

	w, err := NewWriter(cfg)
	if err != nil {
		t.Fatalf("NewWriter() error = %v", err)
	}
	w.Start()

	badMsg := "ok\x00" + string([]byte{0xff, 0xfe}) + strings.Repeat("🚀", maxMessageBytes/4+20)
	w.Enqueue([]LogEntry{
		{
			Timestamp:  time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC),
			Message:    "first line",
			SourceType: SourceTypeSyslog,
			Vendor:     "mikrotik",
			DeviceID:   "dev-1",
			Severity:   SeverityError,
			Topic:      "bgp",
			Topics:     "bgp,error",
		},
		{
			Message:    badMsg,
			SourceType: SourceTypeTheiaBackend,
		},
	})
	w.Stop()

	mu.Lock()
	defer mu.Unlock()
	if gotPath != "/insert/jsonline" {
		t.Fatalf("path = %q, want /insert/jsonline", gotPath)
	}
	if !strings.Contains(gotQ, "_stream_fields=source_type,vendor,device_id") {
		t.Fatalf("query %q missing _stream_fields=source_type,vendor,device_id", gotQ)
	}
	if !strings.Contains(gotQ, "_time_field=_time") || !strings.Contains(gotQ, "_msg_field=_msg") {
		t.Fatalf("query %q missing _time_field/_msg_field", gotQ)
	}
	if gotHdr.Get("Content-Encoding") != "gzip" || gotHdr.Get("Content-Type") != "application/stream+json" {
		t.Fatalf("unexpected headers: encoding=%q type=%q", gotHdr.Get("Content-Encoding"), gotHdr.Get("Content-Type"))
	}

	entries := decodeGzipJSONLines(t, gotBody)
	if len(entries) != 2 {
		t.Fatalf("decoded %d entries, want 2", len(entries))
	}
	if entries[0].Message != "first line" || entries[0].Vendor != "mikrotik" || entries[0].DeviceID != "dev-1" {
		t.Fatalf("unexpected entry[0]: %+v", entries[0])
	}
	if entries[1].Timestamp.IsZero() {
		t.Fatal("expected zero timestamp to be defaulted")
	}
	if !utf8.ValidString(entries[1].Message) || strings.ContainsRune(entries[1].Message, 0) || len(entries[1].Message) > maxMessageBytes {
		t.Fatalf("entry[1].Message not properly sanitized/capped: valid=%v len=%d", utf8.ValidString(entries[1].Message), len(entries[1].Message))
	}
	if got := vlMetric(t, reg, "theia_victorialogs_entries_written_total"); got != 2 {
		t.Fatalf("written metric = %v, want 2", got)
	}
}

func TestWriter_QueueFullNonBlockingDrop(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		once.Do(func() { close(started) })
		<-release
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	reg := observability.NewRegistry()
	cfg := DefaultWriterConfig(srv.URL + "/insert/jsonline")
	cfg.QueueCapacity = 4
	cfg.BatchSize = 1
	cfg.FlushInterval = time.Hour
	cfg.Registry = reg

	w, err := NewWriter(cfg)
	if err != nil {
		t.Fatalf("NewWriter() error = %v", err)
	}
	w.Start()

	// Trigger blocked flush, then overflow the ring buffer without blocking.
	w.Enqueue([]LogEntry{{Message: "blocker", SourceType: SourceTypeSyslog}})
	<-started

	done := make(chan struct{})
	go func() {
		batch := make([]LogEntry, 10)
		for i := range batch {
			batch[i] = LogEntry{Message: "overflow", SourceType: SourceTypeSyslog}
		}
		w.Enqueue(batch)
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Enqueue blocked when queue was full")
	}

	if got := vlMetric(t, reg, `theia_victorialogs_entries_dropped_total{reason="queue_full"}`); got != 6 {
		t.Fatalf("queue_full dropped = %v, want 6", got)
	}
	if got := vlMetric(t, reg, "theia_victorialogs_queue_capacity"); got != 4 {
		t.Fatalf("queue_capacity = %v, want 4", got)
	}
	if got := vlMetric(t, reg, "theia_victorialogs_queue_depth"); got != 4 {
		t.Fatalf("queue_depth = %v, want 4", got)
	}

	close(release)
	w.Stop()
}

func TestWriter_ClientErrorNoRetryAndRedirectNotFollowed(t *testing.T) {
	t.Run("400 client_error is not retried", func(t *testing.T) {
		var attempts atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			attempts.Add(1)
			http.Error(w, "bad jsonline", http.StatusBadRequest)
		}))
		defer srv.Close()

		reg := observability.NewRegistry()
		cfg := DefaultWriterConfig(srv.URL + "/insert/jsonline")
		cfg.BatchSize = 1
		cfg.MaxRetries = 3
		cfg.InitialBackoff = 5 * time.Millisecond
		cfg.Registry = reg

		w, err := NewWriter(cfg)
		if err != nil {
			t.Fatalf("NewWriter() error = %v", err)
		}
		w.Start()
		w.Enqueue([]LogEntry{{Message: "bad", SourceType: SourceTypeSyslog}})
		w.Stop()

		if attempts.Load() != 1 {
			t.Fatalf("attempts = %d, want 1 (no retry on 400)", attempts.Load())
		}
		if got := vlMetric(t, reg, `theia_victorialogs_entries_dropped_total{reason="client_error"}`); got != 1 {
			t.Fatalf("client_error drops = %v, want 1", got)
		}
		if got := vlMetric(t, reg, `theia_victorialogs_flush_total{result="client_error"}`); got != 1 {
			t.Fatalf("client_error flush_total = %v, want 1", got)
		}
	})

	t.Run("3xx redirect is not followed", func(t *testing.T) {
		var targetHits atomic.Int32
		target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			targetHits.Add(1)
			w.WriteHeader(http.StatusNoContent)
		}))
		defer target.Close()

		var sourceHits atomic.Int32
		source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			sourceHits.Add(1)
			http.Redirect(w, r, target.URL+"/insert/jsonline", http.StatusFound)
		}))
		defer source.Close()

		reg := observability.NewRegistry()
		cfg := DefaultWriterConfig(source.URL + "/insert/jsonline")
		cfg.BatchSize = 1
		cfg.MaxRetries = 2
		cfg.Registry = reg

		w, err := NewWriter(cfg)
		if err != nil {
			t.Fatalf("NewWriter() error = %v", err)
		}
		w.Start()
		w.Enqueue([]LogEntry{{Message: "redir", SourceType: SourceTypeSyslog}})
		w.Stop()

		if sourceHits.Load() != 1 || targetHits.Load() != 0 {
			t.Fatalf("sourceHits=%d targetHits=%d, want 1 and 0", sourceHits.Load(), targetHits.Load())
		}
		if got := vlMetric(t, reg, `theia_victorialogs_entries_dropped_total{reason="client_error"}`); got != 1 {
			t.Fatalf("redirect dropped metric = %v, want 1", got)
		}
	})
}

func TestWriter_RetryRecoveryOn500And429RetryAfter(t *testing.T) {
	t.Run("500 retries until 204", func(t *testing.T) {
		var attempts atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if attempts.Add(1) < 3 {
				http.Error(w, "temporary", http.StatusInternalServerError)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		}))
		defer srv.Close()

		reg := observability.NewRegistry()
		cfg := DefaultWriterConfig(srv.URL + "/insert/jsonline")
		cfg.BatchSize = 1
		cfg.MaxRetries = 3
		cfg.InitialBackoff = 5 * time.Millisecond
		cfg.MaxBackoff = 20 * time.Millisecond
		cfg.Registry = reg

		w, err := NewWriter(cfg)
		if err != nil {
			t.Fatalf("NewWriter() error = %v", err)
		}
		w.Start()
		w.Enqueue([]LogEntry{{Message: "retry-500", SourceType: SourceTypeSyslog}})
		w.Stop()

		if attempts.Load() != 3 {
			t.Fatalf("attempts = %d, want 3", attempts.Load())
		}
		if got := vlMetric(t, reg, "theia_victorialogs_entries_written_total"); got != 1 {
			t.Fatalf("written = %v, want 1", got)
		}
	})

	t.Run("429 honors Retry-After and recovers", func(t *testing.T) {
		var (
			attempts atomic.Int32
			mu       sync.Mutex
			times    []time.Time
		)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			times = append(times, time.Now())
			mu.Unlock()
			if attempts.Add(1) == 1 {
				w.Header().Set("Retry-After", "1")
				w.WriteHeader(http.StatusTooManyRequests)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		}))
		defer srv.Close()

		reg := observability.NewRegistry()
		cfg := DefaultWriterConfig(srv.URL + "/insert/jsonline")
		cfg.BatchSize = 1
		cfg.MaxRetries = 2
		cfg.InitialBackoff = 5 * time.Millisecond
		// Cap wait to 80ms so Retry-After=1 is visibly honored while keeping tests fast.
		cfg.MaxBackoff = 80 * time.Millisecond
		cfg.Registry = reg

		w, err := NewWriter(cfg)
		if err != nil {
			t.Fatalf("NewWriter() error = %v", err)
		}
		w.Start()
		w.Enqueue([]LogEntry{{Message: "retry-429", SourceType: SourceTypeSyslog}})
		w.Stop()

		if attempts.Load() != 2 {
			t.Fatalf("attempts = %d, want 2", attempts.Load())
		}
		mu.Lock()
		gap := times[1].Sub(times[0])
		mu.Unlock()
		if gap < 60*time.Millisecond {
			t.Fatalf("Retry-After wait = %v, want ~80ms capped backoff", gap)
		}
		if got := vlMetric(t, reg, "theia_victorialogs_entries_written_total"); got != 1 {
			t.Fatalf("written = %v, want 1", got)
		}
	})
}

func TestWriter_GracefulStopAfterRootCtxCancel(t *testing.T) {
	var received atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		received.Add(int32(len(decodeGzipJSONLines(t, body))))
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	rootCtx, rootCancel := context.WithCancel(context.Background())
	rootCancel() // Simulate runtime cancelling root ctx before Stop().

	reg := observability.NewRegistry()
	cfg := DefaultWriterConfig(srv.URL + "/insert/jsonline")
	cfg.BatchSize = 100
	cfg.FlushInterval = time.Hour
	cfg.Registry = reg

	w, err := NewWriter(cfg)
	if err != nil {
		t.Fatalf("NewWriter() error = %v", err)
	}
	w.Start()

	if rootCtx.Err() == nil {
		t.Fatal("expected cancelled root context")
	}
	w.Enqueue([]LogEntry{
		{Message: "drain-1", SourceType: SourceTypeSyslog},
		{Message: "drain-2", SourceType: SourceTypeSyslog},
		{Message: "drain-3", SourceType: SourceTypeSyslog},
	})
	w.Stop()

	if received.Load() != 3 {
		t.Fatalf("received = %d, want 3 drained entries", received.Load())
	}
}

func TestWriter_StalledNonDrainFlushCancelledOnStopWithContext(t *testing.T) {
	inFlight := make(chan struct{})
	reqCancelled := make(chan struct{})
	release := make(chan struct{})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Drain request body so net/http starts backgroundRead and propagates client cancellation to r.Context().
		_, _ = io.Copy(io.Discard, r.Body)
		close(inFlight)
		select {
		case <-r.Context().Done():
			close(reqCancelled)
		case <-release:
		}
	}))
	defer srv.Close()
	defer close(release)

	reg := observability.NewRegistry()
	cfg := DefaultWriterConfig(srv.URL + "/insert/jsonline")
	cfg.BatchSize = 1
	cfg.FlushInterval = time.Hour
	cfg.RequestTimeout = 10 * time.Second
	cfg.MaxRetries = 0
	cfg.Registry = reg

	w, err := NewWriter(cfg)
	if err != nil {
		t.Fatalf("NewWriter() error = %v", err)
	}
	w.Start()

	// Entry 1 starts a non-drain flush that stalls inside client.Do.
	w.Enqueue([]LogEntry{{Message: "stalled", SourceType: SourceTypeSyslog}})
	<-inFlight
	// Entry 2 stays queued while entry 1 is stalled.
	w.Enqueue([]LogEntry{{Message: "queued-behind-stall", SourceType: SourceTypeSyslog}})

	stopCtx, cancel := context.WithTimeout(context.Background(), 80*time.Millisecond)
	defer cancel()

	start := time.Now()
	err = w.StopWithContext(stopCtx)
	elapsed := time.Since(start)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("StopWithContext() error = %v, want context.DeadlineExceeded", err)
	}
	if elapsed > time.Second {
		t.Fatalf("StopWithContext() took %v, expected prompt cancellation", elapsed)
	}

	select {
	case <-reqCancelled:
	case <-time.After(time.Second):
		t.Fatal("stalled non-drain HTTP request was not cancelled synchronously on StopWithContext timeout")
	}

	select {
	case <-w.done:
	case <-time.After(time.Second):
		t.Fatal("writer loop did not exit promptly after StopWithContext timeout")
	}

	if got := vlMetric(t, reg, `theia_victorialogs_entries_dropped_total{reason="shutdown_timeout"}`); got != 2 {
		t.Fatalf("shutdown_timeout dropped = %v, want 2", got)
	}
}

func TestWriter_DoubleStopUnstartedAndConcurrentEnqueue(t *testing.T) {
	t.Run("concurrent double Stop on unstarted writer", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusNoContent)
		}))
		defer srv.Close()

		reg := observability.NewRegistry()
		cfg := DefaultWriterConfig(srv.URL + "/insert/jsonline")
		cfg.Registry = reg

		w, err := NewWriter(cfg)
		if err != nil {
			t.Fatalf("NewWriter() error = %v", err)
		}
		w.Enqueue([]LogEntry{{Message: "unstarted-flush", SourceType: SourceTypeSyslog}})

		var wg sync.WaitGroup
		for range 4 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				w.Stop()
			}()
		}
		wg.Wait()

		w.Enqueue([]LogEntry{{Message: "after-stop", SourceType: SourceTypeSyslog}})
		if got := vlMetric(t, reg, `theia_victorialogs_entries_dropped_total{reason="closed"}`); got != 1 {
			t.Fatalf("closed drop metric = %v, want 1", got)
		}
	})

	t.Run("concurrent Enqueue while flushing and stopping", func(t *testing.T) {
		var written atomic.Int64
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			written.Add(int64(len(decodeGzipJSONLines(t, body))))
			w.WriteHeader(http.StatusNoContent)
		}))
		defer srv.Close()

		reg := observability.NewRegistry()
		cfg := DefaultWriterConfig(srv.URL + "/insert/jsonline")
		cfg.BatchSize = 16
		cfg.QueueCapacity = 512
		cfg.FlushInterval = 5 * time.Millisecond
		cfg.Registry = reg

		w, err := NewWriter(cfg)
		if err != nil {
			t.Fatalf("NewWriter() error = %v", err)
		}
		w.Start()

		var wg sync.WaitGroup
		for g := range 8 {
			wg.Add(1)
			go func(id int) {
				defer wg.Done()
				for i := range 100 {
					w.Enqueue([]LogEntry{{
						Message:    "msg-" + strconv.Itoa(id) + "-" + strconv.Itoa(i),
						SourceType: SourceTypeSyslog,
					}})
				}
			}(g)
		}
		wg.Wait()
		w.Stop()

		dropped := int64(vlMetric(t, reg, `theia_victorialogs_entries_dropped_total{reason="queue_full"}`))
		if written.Load()+dropped != 800 {
			t.Fatalf("written (%d) + dropped (%d) = %d, want 800", written.Load(), dropped, written.Load()+dropped)
		}
	})
}
