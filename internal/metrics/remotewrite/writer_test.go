package remotewrite

import (
	"context"
	"errors"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lollinoo/theia/internal/observability"
)

func testSample(name string, val float64, tsMs int64) Sample {
	return Sample{
		Labels: []Label{
			{Name: "__name__", Value: name},
			{Name: "device_id", Value: "dev-1"},
		},
		Value:       val,
		TimestampMs: tsMs,
	}
}

func metricValueFromRegistry(t *testing.T, reg *observability.Registry, needlePrefix string) float64 {
	t.Helper()
	body := string(reg.MarshalPrometheus())
	for _, line := range strings.Split(body, "\n") {
		if strings.HasPrefix(line, needlePrefix+" ") {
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

func waitForCondition(t *testing.T, timeout time.Duration, fn func() bool, msg string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if fn() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", msg)
}

func TestConfigValidateAndDefaults(t *testing.T) {
	if err := (Config{}).Validate(); err == nil {
		t.Fatal("expected error for empty endpoint URL")
	}
	if err := (Config{EndpointURL: "ftp://example.com/write"}).Validate(); err == nil {
		t.Fatal("expected error for non-http scheme")
	}
	if err := (Config{EndpointURL: "http:///api/v1/write"}).Validate(); err == nil {
		t.Fatal("expected error for missing host")
	}
	if err := (Config{EndpointURL: "http://:8428/api/v1/write"}).Validate(); err == nil {
		t.Fatal("expected error for empty hostname with port")
	}
	if err := (Config{EndpointURL: "http://127.0.0.1:8428/api/v1/write?token=secret"}).Validate(); err == nil {
		t.Fatal("expected error for query parameters")
	}
	if err := (Config{EndpointURL: "http://127.0.0.1:8428/api/v1/write?"}).Validate(); err == nil {
		t.Fatal("expected error for trailing empty query")
	}
	if err := (Config{EndpointURL: "http://127.0.0.1:8428/api/v1/write#frag"}).Validate(); err == nil {
		t.Fatal("expected error for URL fragment")
	}
	if err := (Config{EndpointURL: "http://127.0.0.1:8428/api/v1/write", MaxRetries: -1}).Validate(); err == nil {
		t.Fatal("expected error for negative max retries")
	}

	cfg := DefaultConfig("https://vm.example.com/api/v1/write")
	if err := cfg.Validate(); err != nil {
		t.Fatalf("DefaultConfig().Validate() error = %v", err)
	}
	cfg.ShutdownFlushTimeout = 30 * time.Second
	if got := cfg.withDefaults().ShutdownFlushTimeout; got != MaxShutdownFlushTimeout {
		t.Fatalf("ShutdownFlushTimeout = %v, want clamped %v", got, MaxShutdownFlushTimeout)
	}
}

func TestWriter_HeadersAndPayloadFormat(t *testing.T) {
	var (
		mu       sync.Mutex
		gotHdr   http.Header
		gotBody  []byte
		requests atomic.Int32
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		gotHdr = r.Header.Clone()
		gotBody = body
		mu.Unlock()
		requests.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	reg := observability.NewRegistry()
	cfg := DefaultConfig(srv.URL)
	cfg.BearerToken = "secret-tok"
	cfg.BatchSize = 1
	cfg.FlushInterval = time.Hour
	cfg.Registry = reg

	w, err := NewWriter(cfg)
	if err != nil {
		t.Fatalf("NewWriter: %v", err)
	}
	w.Start()
	w.Enqueue([]Sample{testSample("theia_device_up", 1, 1700000000000)})
	w.Stop()

	if requests.Load() != 1 {
		t.Fatalf("requests = %d, want 1", requests.Load())
	}
	mu.Lock()
	defer mu.Unlock()
	if got := gotHdr.Get("Content-Type"); got != "application/x-protobuf" {
		t.Fatalf("Content-Type = %q, want application/x-protobuf", got)
	}
	if got := gotHdr.Get("Content-Encoding"); got != "snappy" {
		t.Fatalf("Content-Encoding = %q, want snappy", got)
	}
	if got := gotHdr.Get("X-Prometheus-Remote-Write-Version"); got != "0.1.0" {
		t.Fatalf("X-Prometheus-Remote-Write-Version = %q, want 0.1.0", got)
	}
	if got := gotHdr.Get("Authorization"); got != "Bearer secret-tok" {
		t.Fatalf("Authorization = %q, want Bearer secret-tok", got)
	}
	decoded := decodeWriteRequestBatch(t, gotBody)
	if len(decoded) != 1 || decoded[0].Samples[0].Value != 1 {
		t.Fatalf("unexpected decoded payload: %+v", decoded)
	}
	if got := metricValueFromRegistry(t, reg, "theia_remote_write_samples_written_total"); got != 1 {
		t.Fatalf("written = %v, want 1", got)
	}
}

func TestWriter_FlushOnBatchSizeAndInterval(t *testing.T) {
	var received atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		decoded := decodeWriteRequestBatch(t, body)
		received.Add(int32(len(decoded)))
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	// Size-triggered flush with very long FlushInterval.
	cfg := DefaultConfig(srv.URL)
	cfg.BatchSize = 3
	cfg.FlushInterval = time.Hour
	cfg.Registry = observability.NewRegistry()

	w, err := NewWriter(cfg)
	if err != nil {
		t.Fatalf("NewWriter: %v", err)
	}
	w.Start()
	defer w.Stop()

	w.Enqueue([]Sample{
		testSample("theia_device_up", 1, 1000),
		testSample("theia_device_up", 1, 1001),
		testSample("theia_device_up", 1, 1002),
	})
	waitForCondition(t, time.Second, func() bool { return received.Load() == 3 }, "batch-size flush")

	// Interval-triggered flush for partial batch (< BatchSize).
	received.Store(0)
	cfg2 := DefaultConfig(srv.URL)
	cfg2.BatchSize = 100
	cfg2.FlushInterval = 25 * time.Millisecond
	cfg2.Registry = observability.NewRegistry()

	w2, err := NewWriter(cfg2)
	if err != nil {
		t.Fatalf("NewWriter(interval): %v", err)
	}
	w2.Start()
	defer w2.Stop()

	w2.Enqueue([]Sample{testSample("theia_device_up", 1, 2000)})
	waitForCondition(t, time.Second, func() bool { return received.Load() == 1 }, "interval flush")
}

func TestWriter_BackpressureQueueFullIsNonBlocking(t *testing.T) {
	reg := observability.NewRegistry()
	cfg := DefaultConfig("http://127.0.0.1:1/api/v1/write")
	cfg.QueueCapacity = 4
	cfg.BatchSize = 10
	cfg.Registry = reg

	w, err := NewWriter(cfg)
	if err != nil {
		t.Fatalf("NewWriter: %v", err)
	}
	// Do not start background loop so queue deterministically fills.
	done := make(chan struct{})
	go func() {
		samples := make([]Sample, 10)
		for i := range samples {
			samples[i] = testSample("theia_device_up", float64(i), int64(1000+i))
		}
		w.Enqueue(samples)
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(250 * time.Millisecond):
		t.Fatal("Enqueue blocked when queue was full")
	}

	if got := metricValueFromRegistry(t, reg, "theia_remote_write_queue_depth"); got != 4 {
		t.Fatalf("queue_depth = %v, want 4", got)
	}
	if got := metricValueFromRegistry(t, reg, `theia_remote_write_samples_dropped_total{reason="queue_full"}`); got != 6 {
		t.Fatalf("dropped(queue_full) = %v, want 6", got)
	}
}

func TestWriter_RetriesOn500_429_AndNetworkError(t *testing.T) {
	t.Run("500 retries then succeeds", func(t *testing.T) {
		var attempts atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if attempts.Add(1) <= 2 {
				http.Error(w, "temporary", http.StatusInternalServerError)
				return
			}
			w.WriteHeader(http.StatusOK)
		}))
		defer srv.Close()

		reg := observability.NewRegistry()
		cfg := DefaultConfig(srv.URL)
		cfg.MaxRetries = 3
		cfg.InitialBackoff = 5 * time.Millisecond
		cfg.MaxBackoff = 15 * time.Millisecond
		cfg.Registry = reg

		w, err := NewWriter(cfg)
		if err != nil {
			t.Fatalf("NewWriter: %v", err)
		}
		w.Start()
		w.Enqueue([]Sample{testSample("theia_device_up", 1, 1000)})
		w.Stop()

		if attempts.Load() != 3 {
			t.Fatalf("attempts = %d, want 3", attempts.Load())
		}
		if got := metricValueFromRegistry(t, reg, `theia_remote_write_retries_total{reason="server_error"}`); got != 2 {
			t.Fatalf("retries(server_error) = %v, want 2", got)
		}
		if got := metricValueFromRegistry(t, reg, "theia_remote_write_samples_written_total"); got != 1 {
			t.Fatalf("written = %v, want 1", got)
		}
	})

	t.Run("500 exhausted drops send_failed", func(t *testing.T) {
		var attempts atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			attempts.Add(1)
			http.Error(w, "down", http.StatusServiceUnavailable)
		}))
		defer srv.Close()

		reg := observability.NewRegistry()
		cfg := DefaultConfig(srv.URL)
		cfg.MaxRetries = 2
		cfg.InitialBackoff = 2 * time.Millisecond
		cfg.MaxBackoff = 5 * time.Millisecond
		cfg.Registry = reg

		w, err := NewWriter(cfg)
		if err != nil {
			t.Fatalf("NewWriter: %v", err)
		}
		w.Start()
		w.Enqueue([]Sample{testSample("theia_device_up", 1, 1000), testSample("theia_device_up", 1, 1001)})
		w.Stop()

		if attempts.Load() != 3 {
			t.Fatalf("attempts = %d, want 3", attempts.Load())
		}
		if got := metricValueFromRegistry(t, reg, `theia_remote_write_samples_dropped_total{reason="send_failed"}`); got != 2 {
			t.Fatalf("dropped(send_failed) = %v, want 2", got)
		}
		if got := metricValueFromRegistry(t, reg, `theia_remote_write_flush_total{result="error"}`); got != 1 {
			t.Fatalf("flush(error) = %v, want 1", got)
		}
	})

	t.Run("429 respects Retry-After capped by MaxBackoff", func(t *testing.T) {
		var attempts atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if attempts.Add(1) == 1 {
				w.Header().Set("Retry-After", "5")
				http.Error(w, "slow down", http.StatusTooManyRequests)
				return
			}
			w.WriteHeader(http.StatusOK)
		}))
		defer srv.Close()

		reg := observability.NewRegistry()
		cfg := DefaultConfig(srv.URL)
		cfg.MaxRetries = 2
		cfg.InitialBackoff = 5 * time.Millisecond
		cfg.MaxBackoff = 30 * time.Millisecond
		cfg.Registry = reg

		w, err := NewWriter(cfg)
		if err != nil {
			t.Fatalf("NewWriter: %v", err)
		}
		start := time.Now()
		w.Start()
		w.Enqueue([]Sample{testSample("theia_device_up", 1, 1000)})
		w.Stop()
		elapsed := time.Since(start)

		if attempts.Load() != 2 {
			t.Fatalf("attempts = %d, want 2", attempts.Load())
		}
		if elapsed < 25*time.Millisecond {
			t.Fatalf("elapsed = %v, expected Retry-After capped at ~30ms", elapsed)
		}
		if got := metricValueFromRegistry(t, reg, `theia_remote_write_retries_total{reason="rate_limited"}`); got != 1 {
			t.Fatalf("retries(rate_limited) = %v, want 1", got)
		}
		if got := metricValueFromRegistry(t, reg, "theia_remote_write_samples_written_total"); got != 1 {
			t.Fatalf("written = %v, want 1", got)
		}
	})

	t.Run("network error retries then succeeds", func(t *testing.T) {
		var attempts atomic.Int32
		client := &http.Client{
			Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				if attempts.Add(1) == 1 {
					return nil, errors.New("connection reset by peer")
				}
				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       io.NopCloser(strings.NewReader("")),
					Header:     make(http.Header),
				}, nil
			}),
		}

		reg := observability.NewRegistry()
		cfg := DefaultConfig("http://127.0.0.1:8428/api/v1/write")
		cfg.HTTPClient = client
		cfg.MaxRetries = 2
		cfg.InitialBackoff = 2 * time.Millisecond
		cfg.MaxBackoff = 10 * time.Millisecond
		cfg.Registry = reg

		w, err := NewWriter(cfg)
		if err != nil {
			t.Fatalf("NewWriter: %v", err)
		}
		w.Start()
		w.Enqueue([]Sample{testSample("theia_device_up", 1, 1000)})
		w.Stop()

		if attempts.Load() != 2 {
			t.Fatalf("attempts = %d, want 2", attempts.Load())
		}
		if got := metricValueFromRegistry(t, reg, `theia_remote_write_retries_total{reason="network"}`); got != 1 {
			t.Fatalf("retries(network) = %v, want 1", got)
		}
		if got := metricValueFromRegistry(t, reg, "theia_remote_write_samples_written_total"); got != 1 {
			t.Fatalf("written = %v, want 1", got)
		}
	})
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestWriter_NoRetryOn400ClientError(t *testing.T) {
	var attempts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts.Add(1)
		http.Error(w, "bad protobuf", http.StatusBadRequest)
	}))
	defer srv.Close()

	reg := observability.NewRegistry()
	cfg := DefaultConfig(srv.URL)
	cfg.MaxRetries = 3
	cfg.Registry = reg

	w, err := NewWriter(cfg)
	if err != nil {
		t.Fatalf("NewWriter: %v", err)
	}
	w.Start()
	w.Enqueue([]Sample{
		testSample("theia_device_up", 1, 1000),
		testSample("theia_device_up", 1, 1001),
		testSample("theia_device_up", 1, 1002),
	})
	w.Stop()

	if attempts.Load() != 1 {
		t.Fatalf("attempts = %d, want 1 (no retries on 400)", attempts.Load())
	}
	if got := metricValueFromRegistry(t, reg, `theia_remote_write_samples_dropped_total{reason="client_error"}`); got != 3 {
		t.Fatalf("dropped(client_error) = %v, want 3", got)
	}
	if got := metricValueFromRegistry(t, reg, `theia_remote_write_flush_total{result="client_error"}`); got != 1 {
		t.Fatalf("flush(client_error) = %v, want 1", got)
	}
	if got := metricValueFromRegistry(t, reg, `theia_remote_write_retries_total{reason="server_error"}`); got != 0 {
		t.Fatalf("unexpected retry count = %v", got)
	}
}

func TestWriter_GracefulStopFlushesAfterRootContextCancel(t *testing.T) {
	var received atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		received.Add(int32(len(decodeWriteRequestBatch(t, body))))
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	rootCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if rootCtx.Err() == nil {
		t.Fatal("expected cancelled root context")
	}

	reg := observability.NewRegistry()
	cfg := DefaultConfig(srv.URL)
	cfg.BatchSize = 5
	cfg.FlushInterval = time.Hour
	cfg.Registry = reg

	w, err := NewWriter(cfg)
	if err != nil {
		t.Fatalf("NewWriter: %v", err)
	}
	w.Start()
	for i := range 12 {
		w.Enqueue([]Sample{testSample("theia_device_up", float64(i), int64(1000+i))})
	}
	// Stop() must ignore the already-cancelled root context and flush all 12 samples.
	w.Stop()

	if received.Load() != 12 {
		t.Fatalf("received = %d, want 12", received.Load())
	}
	if got := metricValueFromRegistry(t, reg, "theia_remote_write_samples_written_total"); got != 12 {
		t.Fatalf("written = %v, want 12", got)
	}

	// Enqueue after Stop drops with reason="closed".
	w.Enqueue([]Sample{testSample("theia_device_up", 99, 2000)})
	if got := metricValueFromRegistry(t, reg, `theia_remote_write_samples_dropped_total{reason="closed"}`); got != 1 {
		t.Fatalf("dropped(closed) = %v, want 1", got)
	}
}

func TestWriter_ShutdownTimeoutDropsWhenServerStalls(t *testing.T) {
	inHandler := make(chan struct{}, 1)
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case inHandler <- struct{}{}:
		default:
		}
		select {
		case <-release:
		case <-r.Context().Done():
		}
		w.WriteHeader(http.StatusOK)
	}))
	// Release blocked handler before shutting down httptest.Server.
	defer srv.Close()
	defer close(release)

	reg := observability.NewRegistry()
	cfg := DefaultConfig(srv.URL)
	// Keep BatchSize above sample count so the stalled HTTP request occurs during
	// StopWithContext drain (draining=true), with MaxRawBytes splitting into multiple batches.
	cfg.BatchSize = 10
	cfg.MaxBatchBytes = 60
	cfg.FlushInterval = time.Hour
	cfg.RequestTimeout = 2 * time.Second
	cfg.MaxRetries = 0
	cfg.Registry = reg

	w, err := NewWriter(cfg)
	if err != nil {
		t.Fatalf("NewWriter: %v", err)
	}
	w.Start()
	for i := range 5 {
		w.Enqueue([]Sample{testSample("theia_device_up", float64(i), int64(1000+i))})
	}

	stopDone := make(chan error, 1)
	go func() {
		stopCtx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
		defer cancel()
		stopDone <- w.StopWithContext(stopCtx)
	}()

	select {
	case <-inHandler:
	case <-time.After(time.Second):
		t.Fatal("first drain batch never reached stalled server")
	}

	if err := <-stopDone; err != nil && !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("StopWithContext err = %v, want DeadlineExceeded or nil", err)
	}

	waitForCondition(t, time.Second, func() bool {
		return metricValueFromRegistry(t, reg, `theia_remote_write_samples_dropped_total{reason="shutdown_timeout"}`) == 5
	}, "shutdown_timeout drop accounting for all 5 samples")
}

func TestWriter_InvalidValueDroppedDuringFlush(t *testing.T) {
	var received atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		received.Add(int32(len(decodeWriteRequestBatch(t, body))))
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	reg := observability.NewRegistry()
	cfg := DefaultConfig(srv.URL)
	cfg.FlushInterval = time.Hour
	cfg.Registry = reg

	w, err := NewWriter(cfg)
	if err != nil {
		t.Fatalf("NewWriter: %v", err)
	}
	w.Start()
	w.Enqueue([]Sample{
		testSample("theia_device_up", math.NaN(), 1000),
		testSample("theia_device_up", 1, 1001),
	})
	w.Stop()

	if received.Load() != 1 {
		t.Fatalf("received = %d, want 1", received.Load())
	}
	if got := metricValueFromRegistry(t, reg, `theia_remote_write_samples_dropped_total{reason="invalid_value"}`); got != 1 {
		t.Fatalf("dropped(invalid_value) = %v, want 1", got)
	}
}

func TestWriter_ConcurrentEnqueueRaceSafe(t *testing.T) {
	var received atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		received.Add(int64(len(decodeWriteRequestBatch(t, body))))
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	reg := observability.NewRegistry()
	cfg := DefaultConfig(srv.URL)
	cfg.BatchSize = 25
	cfg.QueueCapacity = 128
	cfg.FlushInterval = 5 * time.Millisecond
	cfg.Registry = reg

	w, err := NewWriter(cfg)
	if err != nil {
		t.Fatalf("NewWriter: %v", err)
	}
	w.Start()

	const (
		producers   = 12
		perProducer = 40
	)
	var wg sync.WaitGroup
	wg.Add(producers)
	for p := range producers {
		go func(id int) {
			defer wg.Done()
			for i := range perProducer {
				w.Enqueue([]Sample{testSample("theia_device_up", float64(id), int64(1000+id*1000+i))})
			}
		}(p)
	}
	wg.Wait()
	w.Stop()

	written := int64(metricValueFromRegistry(t, reg, "theia_remote_write_samples_written_total"))
	droppedFull := int64(metricValueFromRegistry(t, reg, `theia_remote_write_samples_dropped_total{reason="queue_full"}`))
	if written != received.Load() {
		t.Fatalf("written metric = %d, server received = %d", written, received.Load())
	}
	if written+droppedFull != producers*perProducer {
		t.Fatalf("written(%d) + dropped(%d) = %d, want %d", written, droppedFull, written+droppedFull, producers*perProducer)
	}
}

func TestParseRetryAfter(t *testing.T) {
	if got := parseRetryAfter("", time.Second); got != 0 {
		t.Fatalf("empty = %v, want 0", got)
	}
	if got := parseRetryAfter("-2", time.Second); got != 0 {
		t.Fatalf("negative = %v, want 0", got)
	}
	if got := parseRetryAfter("3", 2*time.Second); got != 2*time.Second {
		t.Fatalf("capped seconds = %v, want 2s", got)
	}
	if got := parseRetryAfter("invalid", time.Second); got != 0 {
		t.Fatalf("invalid = %v, want 0", got)
	}
	future := time.Now().Add(10 * time.Second).UTC().Format(http.TimeFormat)
	if got := parseRetryAfter(future, 500*time.Millisecond); got != 500*time.Millisecond {
		t.Fatalf("future HTTP-date = %v, want capped 500ms", got)
	}
}

func TestWriter_NonDrainStalledFlushAbortsOnStopWithContext(t *testing.T) {
	inHandler := make(chan struct{}, 1)
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case inHandler <- struct{}{}:
		default:
		}
		select {
		case <-release:
		case <-r.Context().Done():
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	defer close(release)

	reg := observability.NewRegistry()
	cfg := DefaultConfig(srv.URL)
	// BatchSize=2 triggers an immediate non-drain flush via batchReady while
	// MaxBatchBytes=60 splits the popped batch into multiple sub-batches.
	cfg.BatchSize = 2
	cfg.MaxBatchBytes = 60
	cfg.FlushInterval = time.Hour
	cfg.RequestTimeout = 5 * time.Second
	cfg.MaxRetries = 2
	cfg.Registry = reg

	w, err := NewWriter(cfg)
	if err != nil {
		t.Fatalf("NewWriter: %v", err)
	}
	w.Start()

	// Enqueue 4 samples: 2 trigger non-drain flush (split into sub-batches), 2 remain queued.
	w.Enqueue([]Sample{
		testSample("theia_device_up", 1, 1000),
		testSample("theia_device_up", 2, 1001),
		testSample("theia_device_up", 3, 1002),
		testSample("theia_device_up", 4, 1003),
	})

	select {
	case <-inHandler:
	case <-time.After(time.Second):
		t.Fatal("non-drain flush never reached stalled server")
	}

	stopCtx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	if err := w.StopWithContext(stopCtx); err != nil && !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("StopWithContext err = %v, want nil or DeadlineExceeded", err)
	}

	// loop() must exit promptly after runCancel fires, well before RequestTimeout (5s).
	select {
	case <-w.done:
	case <-time.After(500 * time.Millisecond):
		t.Fatalf("writer loop leaked past StopWithContext (elapsed %v)", time.Since(start))
	}

	if got := metricValueFromRegistry(t, reg, `theia_remote_write_samples_dropped_total{reason="shutdown_timeout"}`); got != 4 {
		t.Fatalf("dropped(shutdown_timeout) = %v, want 4", got)
	}
	if got := metricValueFromRegistry(t, reg, "theia_remote_write_queue_depth"); got != 0 {
		t.Fatalf("queue_depth = %v, want 0", got)
	}
}

func TestWriter_ConcurrentDoubleStopOnUnstartedWriter(t *testing.T) {
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		time.Sleep(15 * time.Millisecond)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	reg := observability.NewRegistry()
	cfg := DefaultConfig(srv.URL)
	cfg.Registry = reg

	w, err := NewWriter(cfg)
	if err != nil {
		t.Fatalf("NewWriter: %v", err)
	}
	w.Enqueue([]Sample{testSample("theia_device_up", 1, 1000)})

	var wg sync.WaitGroup
	wg.Add(2)
	for range 2 {
		go func() {
			defer wg.Done()
			_ = w.StopWithContext(context.Background())
		}()
	}
	wg.Wait()

	if requests.Load() != 1 {
		t.Fatalf("requests = %d, want 1 (no double drain)", requests.Load())
	}
	select {
	case <-w.done:
	default:
		t.Fatal("expected w.done to be closed after unstarted StopWithContext")
	}
	if got := metricValueFromRegistry(t, reg, "theia_remote_write_samples_written_total"); got != 1 {
		t.Fatalf("written = %v, want 1", got)
	}
}

func TestWriter_DoesNotFollow3xxRedirect(t *testing.T) {
	var (
		sourceHits atomic.Int32
		targetHits atomic.Int32
	)
	targetSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		targetHits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer targetSrv.Close()

	sourceSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sourceHits.Add(1)
		http.Redirect(w, r, targetSrv.URL, http.StatusFound)
	}))
	defer sourceSrv.Close()

	reg := observability.NewRegistry()
	cfg := DefaultConfig(sourceSrv.URL)
	cfg.MaxRetries = 2
	cfg.Registry = reg

	w, err := NewWriter(cfg)
	if err != nil {
		t.Fatalf("NewWriter: %v", err)
	}
	w.Start()
	w.Enqueue([]Sample{testSample("theia_device_up", 1, 1000)})
	w.Stop()

	if sourceHits.Load() != 1 {
		t.Fatalf("sourceHits = %d, want 1", sourceHits.Load())
	}
	if targetHits.Load() != 0 {
		t.Fatalf("targetHits = %d, want 0 (3xx redirect must not be followed)", targetHits.Load())
	}
	if got := metricValueFromRegistry(t, reg, `theia_remote_write_samples_dropped_total{reason="client_error"}`); got != 1 {
		t.Fatalf("dropped(client_error) = %v, want 1", got)
	}
}
