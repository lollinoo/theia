package remotewrite

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"math/rand/v2"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/lollinoo/theia/internal/observability"
)

const (
	remoteWriteUserAgent = "theia-remote-write/1.0"
	warnLogMinInterval   = 15 * time.Second
	maxErrorBodySnippet  = 256
)

// Writer buffers metric samples in a bounded non-blocking ring buffer and
// asynchronously flushes Snappy-compressed Remote Write v1 batches.
type Writer struct {
	cfg      Config
	client   *http.Client
	registry *observability.Registry

	mu       sync.Mutex
	buf      []Sample
	head     int
	count    int
	started  bool
	closed   bool
	drainCtx context.Context

	batchReady chan struct{}
	stopCh     chan struct{}
	stopOnce   sync.Once
	done       chan struct{}
	runCtx     context.Context
	runCancel  context.CancelFunc

	warnMu     sync.Mutex
	lastWarnAt time.Time
}

// NewWriter validates cfg and constructs a ready-to-start Writer.
func NewWriter(cfg Config) (*Writer, error) {
	cfg = cfg.withDefaults()
	if err := cfg.Validate(); err != nil {
		return nil, err
	}

	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{
			Timeout: cfg.RequestTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
	}

	runCtx, runCancel := context.WithCancel(context.Background())

	w := &Writer{
		cfg:        cfg,
		client:     client,
		registry:   cfg.Registry,
		buf:        make([]Sample, cfg.QueueCapacity),
		batchReady: make(chan struct{}, 1),
		stopCh:     make(chan struct{}),
		done:       make(chan struct{}),
		runCtx:     runCtx,
		runCancel:  runCancel,
	}
	w.registry.SetRemoteWriteQueueCapacity(cfg.QueueCapacity)
	w.registry.SetRemoteWriteQueueDepth(0)
	return w, nil
}

// Start launches the background flush loop. It intentionally does not accept
// or listen on the process root context so Stop/StopWithContext can drain
// cleanly after the root context has been cancelled during shutdown.
func (w *Writer) Start() {
	w.mu.Lock()
	if w.started || w.closed {
		w.mu.Unlock()
		return
	}
	w.started = true
	w.mu.Unlock()

	go w.loop()
}

// Enqueue appends samples to the ring buffer without blocking. Overflow samples
// are dropped and counted under reason="queue_full".
func (w *Writer) Enqueue(samples []Sample) {
	if len(samples) == 0 {
		return
	}

	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		w.registry.AddRemoteWriteSamplesDropped("closed", uint64(len(samples)))
		return
	}

	avail := len(w.buf) - w.count
	toCopy := min(len(samples), avail)
	for i := range toCopy {
		idx := (w.head + w.count) % len(w.buf)
		w.buf[idx] = samples[i]
		w.count++
	}
	dropped := len(samples) - toCopy
	depth := w.count
	w.registry.SetRemoteWriteQueueDepth(depth)
	shouldNotify := depth >= w.cfg.BatchSize
	w.mu.Unlock()

	if dropped > 0 {
		w.registry.AddRemoteWriteSamplesDropped("queue_full", uint64(dropped))
	}
	if shouldNotify {
		select {
		case w.batchReady <- struct{}{}:
		default:
		}
	}
}

// Stop implements the no-arg runtimeChild.stopper contract, draining buffered
// samples using the configured ShutdownFlushTimeout (<= 4s).
func (w *Writer) Stop() {
	_ = w.StopWithContext(nil)
}

// StopWithContext closes ingestion and drains remaining buffered batches until
// empty or ctx expires. When ctx is nil, a fresh timeout of ShutdownFlushTimeout
// (<= 4s) is used.
func (w *Writer) StopWithContext(ctx context.Context) error {
	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.Background(), w.cfg.ShutdownFlushTimeout)
		defer cancel()
	}

	w.mu.Lock()
	w.closed = true
	wasStarted := w.started
	if w.drainCtx == nil {
		w.drainCtx = ctx
	}
	w.mu.Unlock()

	w.stopOnce.Do(func() {
		close(w.stopCh)
		if !wasStarted {
			defer close(w.done)
			defer w.runCancel()
			w.flushAvailable(ctx, true)
		}
	})

	if !wasStarted {
		return ctx.Err()
	}

	// Cancel any in-flight non-drain request/backoff synchronously when the drain deadline
	// expires, while still allowing healthy in-flight batches to finish inside the drain window.
	select {
	case <-w.done:
		return nil
	case <-ctx.Done():
		w.runCancel()
		return ctx.Err()
	}
}

func (w *Writer) loop() {
	defer close(w.done)
	defer w.runCancel()

	ticker := time.NewTicker(w.cfg.FlushInterval)
	defer ticker.Stop()

	for {
		select {
		case <-w.stopCh:
			w.drainOnStop()
			return
		default:
		}

		select {
		case <-w.batchReady:
			w.flushAvailable(w.runCtx, false)
		case <-ticker.C:
			w.flushAvailable(w.runCtx, false)
		case <-w.stopCh:
			w.drainOnStop()
			return
		}
	}
}

func (w *Writer) drainOnStop() {
	w.mu.Lock()
	drainCtx := w.drainCtx
	w.mu.Unlock()
	if drainCtx == nil {
		var cancel context.CancelFunc
		drainCtx, cancel = context.WithTimeout(context.Background(), w.cfg.ShutdownFlushTimeout)
		defer cancel()
	}
	w.flushAvailable(drainCtx, true)
}

func (w *Writer) flushAvailable(parentCtx context.Context, draining bool) {
	for {
		if parentCtx.Err() != nil {
			if rem := w.clearQueue(); rem > 0 {
				w.registry.AddRemoteWriteSamplesDropped("shutdown_timeout", uint64(rem))
			}
			return
		}
		if !draining {
			select {
			case <-w.stopCh:
				return
			default:
			}
		}

		samples := w.popBatch(w.cfg.BatchSize)
		if len(samples) == 0 {
			return
		}

		batches, droppedInvalid := EncodeBatches(samples, w.cfg.BatchSize, w.cfg.MaxBatchBytes)
		if droppedInvalid > 0 {
			w.registry.AddRemoteWriteSamplesDropped("invalid_value", uint64(droppedInvalid))
		}

		for i, batch := range batches {
			if parentCtx.Err() != nil {
				unsent := 0
				for _, b := range batches[i:] {
					unsent += b.SampleCount
				}
				unsent += w.clearQueue()
				if unsent > 0 {
					w.registry.AddRemoteWriteSamplesDropped("shutdown_timeout", uint64(unsent))
				}
				return
			}
			w.sendBatch(parentCtx, batch)
		}
	}
}

func (w *Writer) popBatch(maxItems int) []Sample {
	w.mu.Lock()
	if w.count == 0 {
		w.mu.Unlock()
		return nil
	}
	n := min(w.count, maxItems)
	out := make([]Sample, n)
	for i := range n {
		idx := (w.head + i) % len(w.buf)
		out[i] = w.buf[idx]
		w.buf[idx] = Sample{}
	}
	w.head = (w.head + n) % len(w.buf)
	w.count -= n
	w.registry.SetRemoteWriteQueueDepth(w.count)
	w.mu.Unlock()

	return out
}

func (w *Writer) clearQueue() int {
	w.mu.Lock()
	n := w.count
	for i := range n {
		idx := (w.head + i) % len(w.buf)
		w.buf[idx] = Sample{}
	}
	w.head = 0
	w.count = 0
	w.registry.SetRemoteWriteQueueDepth(0)
	w.mu.Unlock()

	return n
}

func (w *Writer) sendBatch(parentCtx context.Context, batch EncodedBatch) {
	start := time.Now()
	payloadBytes := len(batch.Payload)

	for attempt := 0; attempt <= w.cfg.MaxRetries; attempt++ {
		reqCtx, cancel := context.WithTimeout(parentCtx, w.cfg.RequestTimeout)
		req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, w.cfg.EndpointURL, bytes.NewReader(batch.Payload))
		if err != nil {
			cancel()
			w.registry.ObserveRemoteWriteFlush("error", time.Since(start), payloadBytes)
			w.registry.AddRemoteWriteSamplesDropped("send_failed", uint64(batch.SampleCount))
			w.warnRateLimited("remote_write request build failed", slog.String("error", err.Error()))
			return
		}
		req.Header.Set("Content-Type", "application/x-protobuf")
		req.Header.Set("Content-Encoding", "snappy")
		req.Header.Set("X-Prometheus-Remote-Write-Version", "0.1.0")
		req.Header.Set("User-Agent", remoteWriteUserAgent)
		if w.cfg.BearerToken != "" {
			req.Header.Set("Authorization", "Bearer "+w.cfg.BearerToken)
		}

		resp, err := w.client.Do(req)
		if err != nil {
			cancel()
			if parentCtx.Err() != nil {
				w.registry.ObserveRemoteWriteFlush("timeout", time.Since(start), payloadBytes)
				w.registry.AddRemoteWriteSamplesDropped("shutdown_timeout", uint64(batch.SampleCount))
				return
			}
			if attempt < w.cfg.MaxRetries {
				w.registry.IncRemoteWriteRetry("network")
				if !w.sleepBackoff(parentCtx, w.jitteredBackoff(attempt)) {
					w.registry.ObserveRemoteWriteFlush("timeout", time.Since(start), payloadBytes)
					w.registry.AddRemoteWriteSamplesDropped("shutdown_timeout", uint64(batch.SampleCount))
					return
				}
				continue
			}
			result := "error"
			if isTimeoutErr(err) {
				result = "timeout"
			}
			w.registry.ObserveRemoteWriteFlush(result, time.Since(start), payloadBytes)
			w.registry.AddRemoteWriteSamplesDropped("send_failed", uint64(batch.SampleCount))
			w.warnRateLimited("remote_write send failed", slog.String("error", err.Error()))
			return
		}

		bodySnippet := readBodySnippet(resp.Body)
		cancel()

		switch {
		case resp.StatusCode >= 200 && resp.StatusCode < 300:
			w.registry.ObserveRemoteWriteFlush("success", time.Since(start), payloadBytes)
			w.registry.AddRemoteWriteSamplesWritten(uint64(batch.SampleCount))
			return

		case resp.StatusCode == http.StatusTooManyRequests:
			if attempt < w.cfg.MaxRetries {
				w.registry.IncRemoteWriteRetry("rate_limited")
				wait := parseRetryAfter(resp.Header.Get("Retry-After"), w.cfg.MaxBackoff)
				if wait <= 0 {
					wait = w.jitteredBackoff(attempt)
				}
				if !w.sleepBackoff(parentCtx, wait) {
					w.registry.ObserveRemoteWriteFlush("timeout", time.Since(start), payloadBytes)
					w.registry.AddRemoteWriteSamplesDropped("shutdown_timeout", uint64(batch.SampleCount))
					return
				}
				continue
			}
			w.registry.ObserveRemoteWriteFlush("error", time.Since(start), payloadBytes)
			w.registry.AddRemoteWriteSamplesDropped("send_failed", uint64(batch.SampleCount))
			w.warnRateLimited("remote_write rate limited after retries", slog.Int("status", resp.StatusCode), slog.String("body", bodySnippet))
			return

		case resp.StatusCode >= 500:
			if attempt < w.cfg.MaxRetries {
				w.registry.IncRemoteWriteRetry("server_error")
				if !w.sleepBackoff(parentCtx, w.jitteredBackoff(attempt)) {
					w.registry.ObserveRemoteWriteFlush("timeout", time.Since(start), payloadBytes)
					w.registry.AddRemoteWriteSamplesDropped("shutdown_timeout", uint64(batch.SampleCount))
					return
				}
				continue
			}
			w.registry.ObserveRemoteWriteFlush("error", time.Since(start), payloadBytes)
			w.registry.AddRemoteWriteSamplesDropped("send_failed", uint64(batch.SampleCount))
			w.warnRateLimited("remote_write server error after retries", slog.Int("status", resp.StatusCode), slog.String("body", bodySnippet))
			return

		default:
			// 4xx (other than 429) is non-retryable.
			w.registry.ObserveRemoteWriteFlush("client_error", time.Since(start), payloadBytes)
			w.registry.AddRemoteWriteSamplesDropped("client_error", uint64(batch.SampleCount))
			w.warnRateLimited("remote_write rejected batch", slog.Int("status", resp.StatusCode), slog.String("body", bodySnippet))
			return
		}
	}
}

func (w *Writer) jitteredBackoff(attempt int) time.Duration {
	exp := w.cfg.InitialBackoff
	for range attempt {
		if exp >= w.cfg.MaxBackoff/2 {
			exp = w.cfg.MaxBackoff
			break
		}
		exp *= 2
	}
	if exp > w.cfg.MaxBackoff {
		exp = w.cfg.MaxBackoff
	}
	half := exp / 2
	if half <= 0 {
		return exp
	}
	return half + time.Duration(rand.Int64N(int64(exp-half)+1))
}

func (w *Writer) sleepBackoff(ctx context.Context, d time.Duration) bool {
	if ctx.Err() != nil {
		return false
	}
	if d <= 0 {
		return true
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return ctx.Err() == nil
	case <-ctx.Done():
		return false
	}
}

func (w *Writer) warnRateLimited(msg string, attrs ...any) {
	now := time.Now()
	w.warnMu.Lock()
	if now.Sub(w.lastWarnAt) < warnLogMinInterval {
		w.warnMu.Unlock()
		return
	}
	w.lastWarnAt = now
	w.warnMu.Unlock()
	slog.Warn(msg, attrs...)
}

func readBodySnippet(body io.ReadCloser) string {
	if body == nil {
		return ""
	}
	defer body.Close()
	buf, _ := io.ReadAll(io.LimitReader(body, maxErrorBodySnippet))
	_, _ = io.Copy(io.Discard, io.LimitReader(body, 4096))
	return strings.TrimSpace(string(buf))
}

func parseRetryAfter(val string, maxBackoff time.Duration) time.Duration {
	val = strings.TrimSpace(val)
	if val == "" {
		return 0
	}
	if secs, err := strconv.Atoi(val); err == nil {
		if secs <= 0 {
			return 0
		}
		d := time.Duration(secs) * time.Second
		if d > maxBackoff {
			return maxBackoff
		}
		return d
	}
	if t, err := http.ParseTime(val); err == nil {
		d := time.Until(t)
		if d <= 0 {
			return 0
		}
		if d > maxBackoff {
			return maxBackoff
		}
		return d
	}
	return 0
}

func isTimeoutErr(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var netErr net.Error
	return errors.As(err, &netErr) && netErr.Timeout()
}
