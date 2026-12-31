package victorialogs

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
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
	"unicode/utf8"

	"github.com/lollinoo/theia/internal/observability"
)

const (
	writerUserAgent     = "theia-victorialogs/1.0"
	warnLogMinInterval  = 15 * time.Second
	maxErrorBodySnippet = 256
	maxMessageBytes     = 16 * 1024 // 16 KiB UTF-8 safe cap on _msg
	maxPooledBufCap     = 2 << 20   // avoid retaining oversized pooled buffers
)

var (
	_ Sink = (*Writer)(nil)

	bufferPool = sync.Pool{
		New: func() any {
			return new(bytes.Buffer)
		},
	}

	gzipWriterPool = sync.Pool{
		New: func() any {
			w, _ := gzip.NewWriterLevel(io.Discard, gzip.BestSpeed)
			return w
		},
	}
)

type encodedBatch struct {
	payload    []byte
	entryCount int
}

// Writer buffers LogEntry records in a bounded non-blocking ring buffer and
// asynchronously flushes gzip-compressed JSONLine batches to VictoriaLogs.
// It uses log/slog directly for internal diagnostics to prevent recursive
// ingestion loops through internal/logging.
type Writer struct {
	cfg       WriterConfig
	insertURL string
	client    *http.Client
	registry  *observability.Registry

	mu       sync.Mutex
	buf      []LogEntry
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

// NewWriter validates cfg and constructs a ready-to-start VictoriaLogs Writer.
func NewWriter(cfg WriterConfig) (*Writer, error) {
	cfg = cfg.WithDefaults()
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
		insertURL:  buildInsertURL(cfg.EndpointURL),
		client:     client,
		registry:   cfg.Registry,
		buf:        make([]LogEntry, cfg.QueueCapacity),
		batchReady: make(chan struct{}, 1),
		stopCh:     make(chan struct{}),
		done:       make(chan struct{}),
		runCtx:     runCtx,
		runCancel:  runCancel,
	}
	w.registry.SetVictoriaLogsQueueCapacity(cfg.QueueCapacity)
	w.registry.SetVictoriaLogsQueueDepth(0)
	return w, nil
}

func buildInsertURL(endpointURL string) string {
	return endpointURL + "?_stream_fields=" + StreamFields + "&_time_field=" + TimeField + "&_msg_field=" + MsgField
}

// Start launches the background flush loop. It owns its own runCtx so
// Stop/StopWithContext can drain cleanly after process root context cancellation.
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

// Enqueue appends log entries to the ring buffer without blocking. Overflow
// entries are dropped and recorded under reason="queue_full".
func (w *Writer) Enqueue(entries []LogEntry) {
	if len(entries) == 0 {
		return
	}

	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		w.registry.AddVictoriaLogsEntriesDropped("closed", uint64(len(entries)))
		return
	}

	avail := len(w.buf) - w.count
	toCopy := min(len(entries), avail)
	for i := range toCopy {
		idx := (w.head + w.count) % len(w.buf)
		w.buf[idx] = entries[i]
		w.count++
	}
	dropped := len(entries) - toCopy
	depth := w.count
	w.registry.SetVictoriaLogsQueueDepth(depth)
	shouldNotify := depth >= w.cfg.BatchSize
	w.mu.Unlock()

	if dropped > 0 {
		w.registry.AddVictoriaLogsEntriesDropped("queue_full", uint64(dropped))
	}
	if shouldNotify {
		select {
		case w.batchReady <- struct{}{}:
		default:
		}
	}
}

// Stop implements the no-arg runtime stopper contract, draining buffered
// entries using the configured ShutdownFlushTimeout (<= 4s).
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

	// Cancel any in-flight non-drain request/backoff synchronously when the drain
	// deadline expires so stalled flushes cannot outlive StopWithContext.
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
				w.registry.AddVictoriaLogsEntriesDropped("shutdown_timeout", uint64(rem))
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

		entries := w.popBatch(w.cfg.BatchSize)
		if len(entries) == 0 {
			return
		}

		batches, encodeDropped := w.encodeBatches(entries)
		if encodeDropped > 0 {
			w.registry.AddVictoriaLogsEntriesDropped("encode_error", uint64(encodeDropped))
		}

		for i, batch := range batches {
			if parentCtx.Err() != nil {
				unsent := 0
				for _, b := range batches[i:] {
					unsent += b.entryCount
				}
				unsent += w.clearQueue()
				if unsent > 0 {
					w.registry.AddVictoriaLogsEntriesDropped("shutdown_timeout", uint64(unsent))
				}
				return
			}
			w.sendBatch(parentCtx, batch)
		}
	}
}

func (w *Writer) popBatch(maxItems int) []LogEntry {
	w.mu.Lock()
	if w.count == 0 {
		w.mu.Unlock()
		return nil
	}
	n := min(w.count, maxItems)
	out := make([]LogEntry, n)
	for i := range n {
		idx := (w.head + i) % len(w.buf)
		out[i] = w.buf[idx]
		w.buf[idx] = LogEntry{}
	}
	w.head = (w.head + n) % len(w.buf)
	w.count -= n
	w.registry.SetVictoriaLogsQueueDepth(w.count)
	w.mu.Unlock()

	return out
}

func (w *Writer) clearQueue() int {
	w.mu.Lock()
	n := w.count
	for i := range n {
		idx := (w.head + i) % len(w.buf)
		w.buf[idx] = LogEntry{}
	}
	w.head = 0
	w.count = 0
	w.registry.SetVictoriaLogsQueueDepth(0)
	w.mu.Unlock()

	return n
}

func (w *Writer) encodeBatches(entries []LogEntry) ([]encodedBatch, int) {
	rawBuf := getPooledBuffer()
	defer putPooledBuffer(rawBuf)

	var (
		batches       []encodedBatch
		batchCount    int
		encodeDropped int
	)

	flushRaw := func() {
		if batchCount == 0 {
			return
		}
		payload, err := gzipCompress(rawBuf.Bytes())
		if err != nil {
			encodeDropped += batchCount
			w.warnRateLimited("victorialogs gzip encode failed", slog.String("error", err.Error()))
		} else {
			batches = append(batches, encodedBatch{
				payload:    payload,
				entryCount: batchCount,
			})
		}
		rawBuf.Reset()
		batchCount = 0
	}

	for _, entry := range entries {
		sanitized := sanitizeLogEntry(entry)
		line, err := json.Marshal(sanitized)
		if err != nil {
			encodeDropped++
			w.warnRateLimited("victorialogs json encode failed", slog.String("error", err.Error()))
			continue
		}

		// Split before exceeding MaxBatchBytes uncompressed JSONL ceiling.
		if batchCount > 0 && rawBuf.Len()+len(line)+1 > w.cfg.MaxBatchBytes {
			flushRaw()
		}

		rawBuf.Write(line)
		rawBuf.WriteByte('\n')
		batchCount++
	}
	flushRaw()

	return batches, encodeDropped
}

func sanitizeLogEntry(e LogEntry) LogEntry {
	if e.Timestamp.IsZero() {
		e.Timestamp = time.Now().UTC()
	} else {
		e.Timestamp = e.Timestamp.UTC()
	}
	e.Message = sanitizeUTF8Capped(e.Message, maxMessageBytes)
	e.SourceType = sanitizeUTF8(e.SourceType)
	e.Vendor = sanitizeUTF8(e.Vendor)
	e.DeviceID = sanitizeUTF8(e.DeviceID)
	e.Hostname = sanitizeUTF8(e.Hostname)
	e.SourceIP = sanitizeUTF8(e.SourceIP)
	e.Severity = sanitizeUTF8(e.Severity)
	e.Facility = sanitizeUTF8(e.Facility)
	e.Topic = sanitizeUTF8(e.Topic)
	e.Topics = sanitizeUTF8(e.Topics)
	e.AppName = sanitizeUTF8(e.AppName)
	e.Protocol = sanitizeUTF8(e.Protocol)
	e.Format = sanitizeUTF8(e.Format)
	return e
}

func sanitizeUTF8(s string) string {
	if s == "" {
		return ""
	}
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "\uFFFD")
	}
	if strings.IndexByte(s, 0) >= 0 {
		s = strings.ReplaceAll(s, "\x00", "")
	}
	return s
}

func sanitizeUTF8Capped(s string, maxBytes int) string {
	s = sanitizeUTF8(s)
	if maxBytes <= 0 || len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

func gzipCompress(raw []byte) ([]byte, error) {
	compBuf := getPooledBuffer()
	defer putPooledBuffer(compBuf)

	gz := gzipWriterPool.Get().(*gzip.Writer)
	gz.Reset(compBuf)
	defer func() {
		gz.Reset(io.Discard)
		gzipWriterPool.Put(gz)
	}()

	if _, err := gz.Write(raw); err != nil {
		return nil, err
	}
	if err := gz.Close(); err != nil {
		return nil, err
	}

	out := make([]byte, compBuf.Len())
	copy(out, compBuf.Bytes())
	return out, nil
}

func getPooledBuffer() *bytes.Buffer {
	buf := bufferPool.Get().(*bytes.Buffer)
	buf.Reset()
	return buf
}

func putPooledBuffer(buf *bytes.Buffer) {
	if buf == nil || buf.Cap() > maxPooledBufCap {
		return
	}
	buf.Reset()
	bufferPool.Put(buf)
}

func (w *Writer) sendBatch(parentCtx context.Context, batch encodedBatch) {
	start := time.Now()

	for attempt := 0; attempt <= w.cfg.MaxRetries; attempt++ {
		reqCtx, cancel := context.WithTimeout(parentCtx, w.cfg.RequestTimeout)
		req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, w.insertURL, bytes.NewReader(batch.payload))
		if err != nil {
			cancel()
			w.registry.ObserveVictoriaLogsFlush("error", time.Since(start))
			w.registry.AddVictoriaLogsEntriesDropped("send_failed", uint64(batch.entryCount))
			w.warnRateLimited("victorialogs request build failed", slog.String("error", err.Error()))
			return
		}
		req.Header.Set("Content-Type", "application/stream+json")
		req.Header.Set("Content-Encoding", "gzip")
		req.Header.Set("User-Agent", writerUserAgent)

		resp, err := w.client.Do(req)
		if err != nil {
			cancel()
			if parentCtx.Err() != nil {
				w.registry.ObserveVictoriaLogsFlush("timeout", time.Since(start))
				w.registry.AddVictoriaLogsEntriesDropped("shutdown_timeout", uint64(batch.entryCount))
				return
			}
			if attempt < w.cfg.MaxRetries {
				if !w.sleepBackoff(parentCtx, w.jitteredBackoff(attempt)) {
					w.registry.ObserveVictoriaLogsFlush("timeout", time.Since(start))
					w.registry.AddVictoriaLogsEntriesDropped("shutdown_timeout", uint64(batch.entryCount))
					return
				}
				continue
			}
			result := "error"
			if isTimeoutErr(err) {
				result = "timeout"
			}
			w.registry.ObserveVictoriaLogsFlush(result, time.Since(start))
			w.registry.AddVictoriaLogsEntriesDropped("send_failed", uint64(batch.entryCount))
			w.warnRateLimited("victorialogs send failed", slog.String("error", err.Error()))
			return
		}

		bodySnippet := readBodySnippet(resp.Body)
		cancel()

		switch {
		case resp.StatusCode >= 200 && resp.StatusCode < 300:
			w.registry.ObserveVictoriaLogsFlush("success", time.Since(start))
			w.registry.AddVictoriaLogsEntriesWritten(uint64(batch.entryCount))
			return

		case resp.StatusCode == http.StatusTooManyRequests:
			if attempt < w.cfg.MaxRetries {
				wait := parseRetryAfter(resp.Header.Get("Retry-After"), w.cfg.MaxBackoff)
				if wait <= 0 {
					wait = w.jitteredBackoff(attempt)
				}
				if !w.sleepBackoff(parentCtx, wait) {
					w.registry.ObserveVictoriaLogsFlush("timeout", time.Since(start))
					w.registry.AddVictoriaLogsEntriesDropped("shutdown_timeout", uint64(batch.entryCount))
					return
				}
				continue
			}
			w.registry.ObserveVictoriaLogsFlush("error", time.Since(start))
			w.registry.AddVictoriaLogsEntriesDropped("send_failed", uint64(batch.entryCount))
			w.warnRateLimited("victorialogs rate limited after retries", slog.Int("status", resp.StatusCode), slog.String("body", bodySnippet))
			return

		case resp.StatusCode >= 500:
			if attempt < w.cfg.MaxRetries {
				if !w.sleepBackoff(parentCtx, w.jitteredBackoff(attempt)) {
					w.registry.ObserveVictoriaLogsFlush("timeout", time.Since(start))
					w.registry.AddVictoriaLogsEntriesDropped("shutdown_timeout", uint64(batch.entryCount))
					return
				}
				continue
			}
			w.registry.ObserveVictoriaLogsFlush("error", time.Since(start))
			w.registry.AddVictoriaLogsEntriesDropped("send_failed", uint64(batch.entryCount))
			w.warnRateLimited("victorialogs server error after retries", slog.Int("status", resp.StatusCode), slog.String("body", bodySnippet))
			return

		default:
			// 4xx (other than 429) is non-retryable.
			w.registry.ObserveVictoriaLogsFlush("client_error", time.Since(start))
			w.registry.AddVictoriaLogsEntriesDropped("client_error", uint64(batch.entryCount))
			w.warnRateLimited("victorialogs rejected batch", slog.Int("status", resp.StatusCode), slog.String("body", bodySnippet))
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
