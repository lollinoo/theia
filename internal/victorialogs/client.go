package victorialogs

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	clientUserAgent      = "theia-victorialogs-client/1.0"
	maxQueryLineBytes    = 512 * 1024 // 512 KiB NDJSON line cap
	maxTailLineBytes     = 256 * 1024 // 256 KiB streaming tail line cap
	defaultHitsMaxSeries = 10
	maxHitsMaxSeries     = 50
	defaultFacetLimit    = 50
	maxFacetLimit        = 200
)

var errLineTooLong = errors.New("victorialogs response line exceeds maximum size")

// Client queries and tails logs from a VictoriaLogs instance over HTTP.
type Client struct {
	cfg         ClientConfig
	queryClient *http.Client
	tailClient  *http.Client
}

// NewClient validates cfg and constructs a VictoriaLogs HTTP client with
// separate bounded query and streaming tail transports.
func NewClient(cfg ClientConfig) (*Client, error) {
	cfg = cfg.WithDefaults()
	if err := cfg.Validate(); err != nil {
		return nil, err
	}

	noRedirect := func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}

	queryClient := cfg.HTTPClient
	if queryClient == nil {
		queryClient = &http.Client{
			Timeout:       cfg.QueryTimeout,
			CheckRedirect: noRedirect,
		}
	}

	tailClient := cfg.TailHTTPClient
	if tailClient == nil {
		var transport http.RoundTripper
		if dt, ok := http.DefaultTransport.(*http.Transport); ok {
			cloned := dt.Clone()
			cloned.ResponseHeaderTimeout = cfg.TailHeaderTimeout
			transport = cloned
		} else {
			transport = &http.Transport{
				ResponseHeaderTimeout: cfg.TailHeaderTimeout,
			}
		}
		tailClient = &http.Client{
			Transport:     transport,
			CheckRedirect: noRedirect,
		}
	}

	return &Client{
		cfg:         cfg,
		queryClient: queryClient,
		tailClient:  tailClient,
	}, nil
}

// Configured reports whether the client has a non-empty VictoriaLogs BaseURL.
func (c *Client) Configured() bool {
	return c != nil && strings.TrimSpace(c.cfg.BaseURL) != ""
}

// StreamQuery executes POST /select/logsql/query and streams decoded LogEntry
// rows to onEntry. It requests limit+1 rows to detect HasMore accurately.
func (c *Client) StreamQuery(ctx context.Context, req QueryRequest, onEntry func(LogEntry) error) (QueryMeta, error) {
	var meta QueryMeta
	if !c.Configured() {
		return meta, errors.New("victorialogs client is not configured")
	}
	if onEntry == nil {
		return meta, errors.New("onEntry callback is required")
	}
	if err := validateTimeRange(req.Start, req.End); err != nil {
		return meta, err
	}

	limit := req.Limit
	if limit <= 0 {
		limit = DefaultQueryLimit
	}
	queryStr, err := BuildQueryLogsQL(req.Filter, limit, req.Direction)
	if err != nil {
		return meta, err
	}

	form := url.Values{}
	form.Set("query", queryStr)
	form.Set("start", req.Start.UTC().Format(time.RFC3339Nano))
	form.Set("end", req.End.UTC().Format(time.RFC3339Nano))
	if secs := int(c.cfg.QueryTimeout.Seconds()); secs > 0 {
		form.Set("timeout", strconv.Itoa(secs)+"s")
	}

	startedAt := time.Now()
	resp, err := c.doFormPost(ctx, c.queryClient, "/select/logsql/query", form)
	if err != nil {
		return meta, err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return meta, fmt.Errorf("victorialogs query failed (status %d): %s", resp.StatusCode, readBodySnippet(resp.Body))
	}

	meta.DurationMS = parseDurationHeaderMS(resp.Header.Get("VL-Request-Duration-Seconds"), time.Since(startedAt))
	meta.Truncated = isTruthyHeader(resp.Header.Get("VL-Partial-Response"))

	limitedBody := io.LimitReader(resp.Body, c.cfg.MaxResponseBytes+1)
	br := bufio.NewReaderSize(limitedBody, 32*1024)

	var (
		totalRead int64
		emitted   int
	)
	for {
		line, n, readErr := readBoundedLine(br, maxQueryLineBytes)
		totalRead += int64(n)
		if totalRead > c.cfg.MaxResponseBytes {
			meta.Truncated = true
			return meta, nil
		}

		trimmed := bytes.TrimSpace(line)
		if len(trimmed) > 0 {
			entry, decErr := decodeLogEntry(trimmed)
			if decErr != nil {
				return meta, fmt.Errorf("decode victorialogs query row: %w", decErr)
			}
			if emitted >= limit {
				meta.HasMore = true
				return meta, nil
			}
			if cbErr := onEntry(entry); cbErr != nil {
				return meta, cbErr
			}
			emitted++
		}

		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				return meta, nil
			}
			return meta, readErr
		}
	}
}

// Query executes a LogsQL query and materializes up to MaxQueryLimit entries.
func (c *Client) Query(ctx context.Context, req QueryRequest) (*QueryResult, error) {
	if req.Limit <= 0 {
		req.Limit = DefaultQueryLimit
	}
	if req.Limit > MaxQueryLimit {
		req.Limit = MaxQueryLimit
	}

	entries := make([]LogEntry, 0, min(req.Limit, DefaultQueryLimit))
	meta, err := c.StreamQuery(ctx, req, func(entry LogEntry) error {
		entries = append(entries, entry)
		return nil
	})
	if err != nil {
		return nil, err
	}

	return &QueryResult{
		Entries:    entries,
		DurationMS: meta.DurationMS,
		HasMore:    meta.HasMore,
		Truncated:  meta.Truncated,
	}, nil
}

type vlHitsResponse struct {
	Hits []struct {
		Fields     map[string]string `json:"fields"`
		Timestamps []string          `json:"timestamps"`
		Values     []flexInt64       `json:"values"`
		Total      flexInt64         `json:"total"`
	} `json:"hits"`
}

// Hits executes POST /select/logsql/hits for time-bucketed log histograms.
func (c *Client) Hits(ctx context.Context, req HitsRequest) (*HitsResult, error) {
	if !c.Configured() {
		return nil, errors.New("victorialogs client is not configured")
	}
	if err := validateTimeRange(req.Start, req.End); err != nil {
		return nil, err
	}
	if req.Step <= 0 {
		return nil, errors.New("hits step must be > 0")
	}
	groupBy, err := allowlistedGroupBy(req.GroupBy)
	if err != nil {
		return nil, err
	}
	filterExpr, err := BuildFilterLogsQL(req.Filter)
	if err != nil {
		return nil, err
	}

	maxSeries := req.MaxSeries
	if maxSeries <= 0 {
		maxSeries = defaultHitsMaxSeries
	}
	if maxSeries > maxHitsMaxSeries {
		maxSeries = maxHitsMaxSeries
	}

	form := url.Values{}
	form.Set("query", filterExpr)
	form.Set("start", req.Start.UTC().Format(time.RFC3339Nano))
	form.Set("end", req.End.UTC().Format(time.RFC3339Nano))
	form.Set("step", formatDurationParam(req.Step))
	form.Set("field", groupBy)
	form.Set("fields_limit", strconv.Itoa(maxSeries))

	var payload vlHitsResponse
	if err := c.doFormPostJSON(ctx, "/select/logsql/hits", form, &payload); err != nil {
		return nil, err
	}

	result := &HitsResult{
		Timestamps: []time.Time{},
		Series:     make([]HitsSeries, 0, len(payload.Hits)),
	}
	for i, hit := range payload.Hits {
		if i == 0 && len(hit.Timestamps) > 0 {
			result.Timestamps = make([]time.Time, 0, len(hit.Timestamps))
			for _, rawTS := range hit.Timestamps {
				ts, parseErr := parseVictoriaLogsTime(rawTS)
				if parseErr != nil {
					return nil, fmt.Errorf("parse hits timestamp %q: %w", rawTS, parseErr)
				}
				result.Timestamps = append(result.Timestamps, ts)
			}
		}

		values := make([]int64, len(hit.Values))
		var sum int64
		for j, v := range hit.Values {
			values[j] = int64(v)
			sum += int64(v)
		}
		total := int64(hit.Total)
		if total == 0 && sum > 0 {
			total = sum
		}
		key := strings.TrimSpace(hit.Fields[groupBy])
		if key == "" {
			key = "other"
		}
		result.Series = append(result.Series, HitsSeries{
			Key:    key,
			Values: values,
			Total:  total,
		})
	}
	return result, nil
}

type vlStatsResponse struct {
	Status string `json:"status"`
	Data   struct {
		ResultType string `json:"resultType"`
		Result     []struct {
			Metric map[string]string `json:"metric"`
			Value  []json.RawMessage `json:"value"`
		} `json:"result"`
	} `json:"data"`
}

// SeverityCounts queries /select/logsql/stats_query grouped by severity for a
// time window and returns aggregate summary counts.
func (c *Client) SeverityCounts(ctx context.Context, filter LogQueryFilter, start, end time.Time) (LogSummaryCounts, error) {
	counts := LogSummaryCounts{
		BySeverity: map[string]int64{
			SeverityCritical: 0,
			SeverityError:    0,
			SeverityWarning:  0,
			SeverityInfo:     0,
			SeverityDebug:    0,
		},
	}
	if !c.Configured() {
		return counts, errors.New("victorialogs client is not configured")
	}
	if err := validateTimeRange(start, end); err != nil {
		return counts, err
	}

	statsQuery, err := BuildSeverityStatsLogsQL(filter)
	if err != nil {
		return counts, err
	}

	resp, err := c.execStatsQuery(ctx, statsQuery, start, end)
	if err != nil {
		return counts, err
	}

	for _, item := range resp.Data.Result {
		val, err := parsePromVectorValue(item.Value)
		if err != nil {
			return counts, err
		}
		counts.Filtered += val
		sev := strings.ToLower(strings.TrimSpace(item.Metric["severity"]))
		if _, ok := counts.BySeverity[sev]; ok {
			counts.BySeverity[sev] += val
		}
	}
	counts.CriticalError = counts.BySeverity[SeverityCritical] + counts.BySeverity[SeverityError]
	counts.Warning = counts.BySeverity[SeverityWarning]
	return counts, nil
}

// TopStats queries /select/logsql/stats_query for top-N counts over an allowlisted field.
func (c *Client) TopStats(ctx context.Context, req TopStatsRequest) ([]StatBucket, error) {
	if !c.Configured() {
		return nil, errors.New("victorialogs client is not configured")
	}
	if err := validateTimeRange(req.Start, req.End); err != nil {
		return nil, err
	}
	safeField, err := allowlistedField(req.Field)
	if err != nil {
		return nil, err
	}
	statsQuery, err := BuildTopStatsLogsQL(req.Filter, safeField, req.Limit)
	if err != nil {
		return nil, err
	}

	resp, err := c.execStatsQuery(ctx, statsQuery, req.Start, req.End)
	if err != nil {
		return nil, err
	}

	buckets := make([]StatBucket, 0, len(resp.Data.Result))
	for _, item := range resp.Data.Result {
		val, err := parsePromVectorValue(item.Value)
		if err != nil {
			return nil, err
		}
		buckets = append(buckets, StatBucket{
			Key:   strings.TrimSpace(item.Metric[safeField]),
			Count: val,
		})
	}

	sort.Slice(buckets, func(i, j int) bool {
		if buckets[i].Count != buckets[j].Count {
			return buckets[i].Count > buckets[j].Count
		}
		return buckets[i].Key < buckets[j].Key
	})
	return buckets, nil
}

func (c *Client) execStatsQuery(ctx context.Context, statsQuery string, start, end time.Time) (*vlStatsResponse, error) {
	startStr := start.UTC().Format(time.RFC3339Nano)
	endStr := end.UTC().Format(time.RFC3339Nano)

	// VictoriaLogs /select/logsql/stats_query scopes time ranges via _time:[start, end]
	// inside the query; start/end/time are also passed for endpoint compatibility.
	scopedQuery := fmt.Sprintf("_time:[%s, %s] %s", startStr, endStr, statsQuery)

	form := url.Values{}
	form.Set("query", scopedQuery)
	form.Set("start", startStr)
	form.Set("end", endStr)
	form.Set("time", endStr)

	var resp vlStatsResponse
	if err := c.doFormPostJSON(ctx, "/select/logsql/stats_query", form, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

type vlFieldValuesResponse struct {
	Values []struct {
		Value string    `json:"value"`
		Hits  flexInt64 `json:"hits"`
	} `json:"values"`
}

// FieldValues queries POST /select/logsql/field_values for distinct facet values.
func (c *Client) FieldValues(ctx context.Context, req FieldValuesRequest) ([]FacetValue, error) {
	if !c.Configured() {
		return nil, errors.New("victorialogs client is not configured")
	}
	if err := validateTimeRange(req.Start, req.End); err != nil {
		return nil, err
	}
	safeField, err := allowlistedField(req.Field)
	if err != nil {
		return nil, err
	}
	filterExpr, err := BuildFilterLogsQL(req.Filter)
	if err != nil {
		return nil, err
	}

	limit := req.Limit
	if limit <= 0 {
		limit = defaultFacetLimit
	}
	if limit > maxFacetLimit {
		limit = maxFacetLimit
	}

	form := url.Values{}
	form.Set("query", filterExpr)
	form.Set("field", safeField)
	form.Set("start", req.Start.UTC().Format(time.RFC3339Nano))
	form.Set("end", req.End.UTC().Format(time.RFC3339Nano))
	form.Set("limit", strconv.Itoa(limit))

	var payload vlFieldValuesResponse
	if err := c.doFormPostJSON(ctx, "/select/logsql/field_values", form, &payload); err != nil {
		return nil, err
	}

	out := make([]FacetValue, 0, len(payload.Values))
	for _, item := range payload.Values {
		out = append(out, FacetValue{
			Value: item.Value,
			Hits:  int64(item.Hits),
		})
	}
	return out, nil
}

// Tail streams live log entries from POST /select/logsql/tail until ctx is
// cancelled, the server closes the stream, or onEntry returns an error.
func (c *Client) Tail(ctx context.Context, req TailRequest, onEntry func(LogEntry) error) error {
	if !c.Configured() {
		return errors.New("victorialogs client is not configured")
	}
	if onEntry == nil {
		return errors.New("onEntry callback is required")
	}
	filterExpr, err := BuildFilterLogsQL(req.Filter)
	if err != nil {
		return err
	}

	startOffset := req.StartOffset
	if startOffset <= 0 {
		startOffset = DefaultTailStartOffset
	}
	if startOffset > MaxTailStartOffset {
		startOffset = MaxTailStartOffset
	}

	refreshInterval := req.RefreshInterval
	if refreshInterval <= 0 {
		refreshInterval = DefaultTailRefreshInterval
	}
	if refreshInterval < MinTailRefreshInterval {
		refreshInterval = MinTailRefreshInterval
	}
	if refreshInterval > MaxTailRefreshInterval {
		refreshInterval = MaxTailRefreshInterval
	}

	form := url.Values{}
	form.Set("query", filterExpr)
	form.Set("start_offset", formatDurationParam(startOffset))
	form.Set("refresh_interval", formatDurationParam(refreshInterval))

	resp, err := c.doFormPost(ctx, c.tailClient, "/select/logsql/tail", form)
	if err != nil {
		return err
	}

	// Ensure resp.Body is closed immediately on ctx.Done() so blocked reads unblock promptly.
	stopClose := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = resp.Body.Close()
		case <-stopClose:
		}
	}()
	defer func() {
		close(stopClose)
		_ = resp.Body.Close()
	}()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("victorialogs tail failed (status %d): %s", resp.StatusCode, readBodySnippet(resp.Body))
	}

	br := bufio.NewReaderSize(resp.Body, 32*1024)
	for {
		line, _, readErr := readBoundedLine(br, maxTailLineBytes)
		trimmed := bytes.TrimSpace(line)
		if len(trimmed) > 0 {
			entry, decErr := decodeLogEntry(trimmed)
			if decErr != nil {
				return fmt.Errorf("decode victorialogs tail row: %w", decErr)
			}
			if cbErr := onEntry(entry); cbErr != nil {
				return cbErr
			}
		}

		if readErr != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if errors.Is(readErr, io.EOF) {
				return nil
			}
			return readErr
		}
	}
}

func (c *Client) doFormPost(ctx context.Context, httpClient *http.Client, path string, form url.Values) (*http.Response, error) {
	endpoint := c.cfg.BaseURL + path
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("User-Agent", clientUserAgent)
	return httpClient.Do(req)
}

func (c *Client) doFormPostJSON(ctx context.Context, path string, form url.Values, dest any) error {
	resp, err := c.doFormPost(ctx, c.queryClient, path, form)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("victorialogs %s failed (status %d): %s", path, resp.StatusCode, readBodySnippet(resp.Body))
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, c.cfg.MaxResponseBytes+1))
	if err != nil {
		return err
	}
	if int64(len(body)) > c.cfg.MaxResponseBytes {
		return fmt.Errorf("victorialogs %s response exceeded %d bytes", path, c.cfg.MaxResponseBytes)
	}
	if err := json.Unmarshal(body, dest); err != nil {
		return fmt.Errorf("decode victorialogs %s response: %w", path, err)
	}
	return nil
}

func readBoundedLine(br *bufio.Reader, maxBytes int) ([]byte, int, error) {
	var (
		out   []byte
		total int
	)
	for {
		chunk, err := br.ReadSlice('\n')
		total += len(chunk)
		if total > maxBytes {
			return nil, total, errLineTooLong
		}
		out = append(out, chunk...)
		if err == nil {
			return out, total, nil
		}
		if !errors.Is(err, bufio.ErrBufferFull) {
			return out, total, err
		}
	}
}

func decodeLogEntry(raw []byte) (LogEntry, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return LogEntry{}, err
	}

	var entry LogEntry
	for k, v := range fields {
		s := decodeJSONStringValue(v)
		switch k {
		case TimeField:
			if s != "" {
				if ts, err := parseVictoriaLogsTime(s); err == nil {
					entry.Timestamp = ts
				}
			}
		case MsgField:
			entry.Message = s
		case "source_type":
			entry.SourceType = s
		case "vendor":
			entry.Vendor = s
		case "device_id":
			entry.DeviceID = s
		case "hostname":
			entry.Hostname = s
		case "source_ip":
			entry.SourceIP = s
		case "severity":
			entry.Severity = s
		case "facility":
			entry.Facility = s
		case "topic":
			entry.Topic = s
		case "topics":
			entry.Topics = s
		case "app_name":
			entry.AppName = s
		case "protocol":
			entry.Protocol = s
		case "format":
			entry.Format = s
		case "_stream_id":
			entry.StreamID = s
		case "_stream":
			// Internal VictoriaLogs stream label representation; omitted from ExtraFields.
		default:
			if strings.HasPrefix(k, "_") || s == "" {
				continue
			}
			if entry.ExtraFields == nil {
				entry.ExtraFields = make(map[string]string)
			}
			entry.ExtraFields[k] = s
		}
	}
	return entry, nil
}

func decodeJSONStringValue(raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return ""
	}
	var s string
	if err := json.Unmarshal(trimmed, &s); err == nil {
		return s
	}
	return string(trimmed)
}

func parseVictoriaLogsTime(s string) (time.Time, error) {
	if ts, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return ts.UTC(), nil
	}
	ts, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return time.Time{}, err
	}
	return ts.UTC(), nil
}

func parseDurationHeaderMS(val string, fallback time.Duration) int64 {
	val = strings.TrimSpace(val)
	if val != "" {
		if secs, err := strconv.ParseFloat(val, 64); err == nil && secs >= 0 {
			return int64(secs * 1000)
		}
	}
	return fallback.Milliseconds()
}

func isTruthyHeader(val string) bool {
	switch strings.ToLower(strings.TrimSpace(val)) {
	case "true", "1", "yes":
		return true
	default:
		return false
	}
}

func validateTimeRange(start, end time.Time) error {
	if start.IsZero() || end.IsZero() {
		return errors.New("start and end timestamps are required")
	}
	if !start.Before(end) {
		return errors.New("start must be before end")
	}
	return nil
}

func formatDurationParam(d time.Duration) string {
	if d%time.Second == 0 {
		return strconv.FormatInt(int64(d/time.Second), 10) + "s"
	}
	ms := d.Milliseconds()
	if ms <= 0 {
		ms = 1
	}
	return strconv.FormatInt(ms, 10) + "ms"
}

func parsePromVectorValue(value []json.RawMessage) (int64, error) {
	if len(value) < 2 {
		return 0, errors.New("invalid victorialogs stats_query value tuple")
	}
	s := decodeJSONStringValue(value[1])
	if i, err := strconv.ParseInt(s, 10, 64); err == nil {
		return i, nil
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0, fmt.Errorf("parse stats_query count %q: %w", s, err)
	}
	return int64(f), nil
}

type flexInt64 int64

func (f *flexInt64) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		*f = 0
		return nil
	}
	var n int64
	if err := json.Unmarshal(trimmed, &n); err == nil {
		*f = flexInt64(n)
		return nil
	}
	var s string
	if err := json.Unmarshal(trimmed, &s); err == nil {
		parsed, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
		if err != nil {
			return err
		}
		*f = flexInt64(parsed)
		return nil
	}
	return fmt.Errorf("cannot unmarshal %s into int64", string(trimmed))
}
