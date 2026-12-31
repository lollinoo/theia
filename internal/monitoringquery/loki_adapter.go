package monitoringquery

// This file implements the Loki HTTP query adapter for raw LogQL stream queries,
// label/value discovery, stream-label normalization, and connectivity probing.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/lollinoo/theia/internal/domain"
	"github.com/lollinoo/theia/internal/victorialogs"
)

const lokiMaxQueryWindow = 366 * 24 * time.Hour

var (
	// Safe UnixNano bounds (1970..2262) so time.Time.UnixNano() never overflows int64.
	lokiMinTimestamp = time.Date(1970, 1, 1, 0, 0, 0, 0, time.UTC)
	lokiMaxTimestamp = time.Date(2262, 4, 11, 23, 47, 16, 0, time.UTC)
)

func validateLokiTimeRange(start, end time.Time, required bool) error {
	if required && (start.IsZero() || end.IsZero()) {
		return fmt.Errorf("%w: start must be before end", ErrBadQuery)
	}
	if !start.IsZero() {
		u := start.UTC()
		if u.Before(lokiMinTimestamp) || u.After(lokiMaxTimestamp) {
			return fmt.Errorf("%w: start timestamp is outside supported range (1970-2262)", ErrBadQuery)
		}
	}
	if !end.IsZero() {
		u := end.UTC()
		if u.Before(lokiMinTimestamp) || u.After(lokiMaxTimestamp) {
			return fmt.Errorf("%w: end timestamp is outside supported range (1970-2262)", ErrBadQuery)
		}
	}
	if !start.IsZero() && !end.IsZero() {
		if !start.Before(end) {
			return fmt.Errorf("%w: start must be before end", ErrBadQuery)
		}
		if end.Sub(start) > lokiMaxQueryWindow {
			return fmt.Errorf("%w: query time range exceeds maximum of 366 days", ErrBadQuery)
		}
	}
	return nil
}

// LokiAdapter queries a Grafana Loki HTTP API.
type LokiAdapter struct {
	datasourceID   string
	baseURL        string
	client         *http.Client
	defaultTimeout time.Duration
}

// NewLokiAdapter constructs a LokiAdapter for an already-validated datasource base URL.
func NewLokiAdapter(
	datasourceID string,
	baseURL string,
	client *http.Client,
	defaultTimeout time.Duration,
) *LokiAdapter {
	if defaultTimeout <= 0 {
		defaultTimeout = time.Duration(DefaultTimeoutSeconds) * time.Second
	}
	return &LokiAdapter{
		datasourceID:   datasourceID,
		baseURL:        strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		client:         client,
		defaultTimeout: defaultTimeout,
	}
}

type lokiQueryRangeResponse struct {
	Status string `json:"status"`
	Data   struct {
		ResultType string          `json:"resultType"`
		Result     json.RawMessage `json:"result"`
	} `json:"data"`
}

type lokiStreamResult struct {
	Stream map[string]string `json:"stream"`
	Values [][2]string       `json:"values"`
}

type lokiStringListResponse struct {
	Status string   `json:"status"`
	Data   []string `json:"data"`
}

type timedLogEntry struct {
	tsNano int64
	entry  NormalizedLogEntry
}

// QueryLogs executes GET /loki/api/v1/query_range, rejecting non-streams resultType
// with ErrBadQuery, normalizing stream labels to NormalizedLogEntry, and sorting across streams.
func (a *LokiAdapter) QueryLogs(ctx context.Context, req RawLogsQueryRequest) (*RawLogsQueryResult, error) {
	query := strings.TrimSpace(req.Query)
	if query == "" {
		return nil, fmt.Errorf("%w: query is required", ErrBadQuery)
	}
	if err := validateLokiTimeRange(req.Start, req.End, true); err != nil {
		return nil, err
	}

	limit := clampRawLogsLimit(req.Limit)
	direction := strings.ToLower(strings.TrimSpace(req.Direction))
	lokiDirection := "backward"
	ascending := false
	if direction == "asc" {
		lokiDirection = "forward"
		ascending = true
	}

	timeout := effectiveTimeout(req.TimeoutSeconds, a.defaultTimeout)
	qCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	startUTC := req.Start.UTC()
	endUTC := req.End.UTC()

	params := url.Values{}
	params.Set("query", query)
	params.Set("start", strconv.FormatInt(startUTC.UnixNano(), 10))
	params.Set("end", strconv.FormatInt(endUTC.UnixNano(), 10))
	params.Set("limit", strconv.Itoa(limit+1))
	params.Set("direction", lokiDirection)

	started := time.Now()
	body, err := a.doLokiGET(qCtx, "/loki/api/v1/query_range", params)
	if err != nil {
		return nil, err
	}

	var payload lokiQueryRangeResponse
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("%w: decode loki query_range response: %v", ErrUpstreamFailed, err)
	}
	if payload.Status != "success" {
		return nil, fmt.Errorf("%w: loki returned status %q", ErrUpstreamFailed, payload.Status)
	}
	if payload.Data.ResultType != "streams" {
		return nil, fmt.Errorf(
			"%w: loki query returned resultType %q; only log stream queries are supported",
			ErrBadQuery,
			payload.Data.ResultType,
		)
	}

	var streams []lokiStreamResult
	if len(payload.Data.Result) > 0 {
		if err := json.Unmarshal(payload.Data.Result, &streams); err != nil {
			return nil, fmt.Errorf("%w: decode loki streams: %v", ErrUpstreamFailed, err)
		}
	}

	merged := make([]timedLogEntry, 0)
	for _, stream := range streams {
		for _, pair := range stream.Values {
			tsNano, err := strconv.ParseInt(strings.TrimSpace(pair[0]), 10, 64)
			if err != nil {
				return nil, fmt.Errorf("%w: invalid loki timestamp %q", ErrUpstreamFailed, pair[0])
			}
			entry := normalizeLokiEntry(tsNano, pair[1], stream.Stream)
			merged = append(merged, timedLogEntry{tsNano: tsNano, entry: entry})
		}
	}

	sort.Slice(merged, func(i, j int) bool {
		if merged[i].tsNano != merged[j].tsNano {
			if ascending {
				return merged[i].tsNano < merged[j].tsNano
			}
			return merged[i].tsNano > merged[j].tsNano
		}
		if merged[i].entry.Hostname != merged[j].entry.Hostname {
			return merged[i].entry.Hostname < merged[j].entry.Hostname
		}
		if merged[i].entry.Topic != merged[j].entry.Topic {
			return merged[i].entry.Topic < merged[j].entry.Topic
		}
		return merged[i].entry.Message < merged[j].entry.Message
	})

	hasMore := false
	if len(merged) > limit {
		hasMore = true
		merged = merged[:limit]
	}

	entries := make([]NormalizedLogEntry, len(merged))
	for i, item := range merged {
		entries[i] = item.entry
	}

	return &RawLogsQueryResult{
		DatasourceID:   a.datasourceID,
		DatasourceType: domain.DatasourceTypeLoki,
		Entries:        entries,
		Count:          len(entries),
		HasMore:        hasMore,
		Truncated:      false,
		DurationMS:     time.Since(started).Milliseconds(),
		Start:          startUTC.Format(time.RFC3339Nano),
		End:            endUTC.Format(time.RFC3339Nano),
	}, nil
}

// Labels executes GET /loki/api/v1/labels.
func (a *LokiAdapter) Labels(ctx context.Context, req LabelsRequest) (*LabelsResult, error) {
	if err := validateLokiTimeRange(req.Start, req.End, false); err != nil {
		return nil, err
	}
	qCtx, cancel := context.WithTimeout(ctx, a.defaultTimeout)
	defer cancel()

	params := url.Values{}
	if !req.Start.IsZero() {
		params.Set("start", strconv.FormatInt(req.Start.UTC().UnixNano(), 10))
	}
	if !req.End.IsZero() {
		params.Set("end", strconv.FormatInt(req.End.UTC().UnixNano(), 10))
	}

	started := time.Now()
	body, err := a.doLokiGET(qCtx, "/loki/api/v1/labels", params)
	if err != nil {
		return nil, err
	}

	var payload lokiStringListResponse
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("%w: decode loki labels response: %v", ErrUpstreamFailed, err)
	}
	if payload.Status != "success" {
		return nil, fmt.Errorf("%w: loki labels returned status %q", ErrUpstreamFailed, payload.Status)
	}

	labels := nonNilStrings(payload.Data)
	sort.Strings(labels)

	return &LabelsResult{
		DatasourceID: a.datasourceID,
		Labels:       labels,
		DurationMS:   time.Since(started).Milliseconds(),
	}, nil
}

// LabelValues executes GET /loki/api/v1/label/{name}/values.
func (a *LokiAdapter) LabelValues(ctx context.Context, req LabelValuesRequest) (*LabelValuesResult, error) {
	label, err := validateLabelName(req.Label)
	if err != nil {
		return nil, err
	}
	if err := validateLokiTimeRange(req.Start, req.End, false); err != nil {
		return nil, err
	}

	qCtx, cancel := context.WithTimeout(ctx, a.defaultTimeout)
	defer cancel()

	params := url.Values{}
	if !req.Start.IsZero() {
		params.Set("start", strconv.FormatInt(req.Start.UTC().UnixNano(), 10))
	}
	if !req.End.IsZero() {
		params.Set("end", strconv.FormatInt(req.End.UTC().UnixNano(), 10))
	}

	path := "/loki/api/v1/label/" + url.PathEscape(label) + "/values"
	started := time.Now()
	body, err := a.doLokiGET(qCtx, path, params)
	if err != nil {
		return nil, err
	}

	var payload lokiStringListResponse
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("%w: decode loki label values response: %v", ErrUpstreamFailed, err)
	}
	if payload.Status != "success" {
		return nil, fmt.Errorf("%w: loki label values returned status %q", ErrUpstreamFailed, payload.Status)
	}

	return &LabelValuesResult{
		DatasourceID: a.datasourceID,
		Label:        label,
		Values:       nonNilStrings(payload.Data),
		DurationMS:   time.Since(started).Milliseconds(),
	}, nil
}

// TestConnection probes GET /loki/api/v1/ready and falls back on 404/405 to GET /loki/api/v1/labels.
func (a *LokiAdapter) TestConnection(ctx context.Context) ConnectionTestResult {
	started := time.Now()
	qCtx, cancel := context.WithTimeout(ctx, a.defaultTimeout)
	defer cancel()

	// Step 1: GET /loki/api/v1/ready
	resp, err := a.doRawGET(qCtx, "/loki/api/v1/ready", nil)
	if err != nil {
		return testResultFromTransportErr(err, started)
	}
	status := resp.StatusCode
	body, readErr := readBoundedBody(resp.Body, MaxResponseBytes)
	resp.Body.Close()
	if res, stop := checkProbeStatus(status, readErr, started, body); stop {
		return res
	}
	if status == http.StatusOK {
		return ConnectionTestResult{
			OK:        true,
			Status:    ConnectionTestOK,
			LatencyMS: time.Since(started).Milliseconds(),
			Message:   "Connected to Loki",
		}
	}
	if status != http.StatusNotFound && status != http.StatusMethodNotAllowed {
		return ConnectionTestResult{
			OK:        false,
			Status:    ConnectionTestError,
			LatencyMS: time.Since(started).Milliseconds(),
			Message:   fmt.Sprintf("Unexpected status %d from /loki/api/v1/ready", status),
		}
	}

	// Step 2: fallback GET /loki/api/v1/labels
	resp, err = a.doRawGET(qCtx, "/loki/api/v1/labels", nil)
	if err != nil {
		return testResultFromTransportErr(err, started)
	}
	status = resp.StatusCode
	body, readErr = readBoundedBody(resp.Body, MaxResponseBytes)
	resp.Body.Close()
	if res, stop := checkProbeStatus(status, readErr, started, body); stop {
		return res
	}
	if status == http.StatusOK {
		return ConnectionTestResult{
			OK:        true,
			Status:    ConnectionTestOK,
			LatencyMS: time.Since(started).Milliseconds(),
			Message:   "Connected to Loki",
		}
	}
	return ConnectionTestResult{
		OK:        false,
		Status:    ConnectionTestError,
		LatencyMS: time.Since(started).Milliseconds(),
		Message:   fmt.Sprintf("Unexpected status %d from /loki/api/v1/labels", status),
	}
}

func (a *LokiAdapter) doLokiGET(ctx context.Context, path string, params url.Values) ([]byte, error) {
	resp, err := a.doRawGET(ctx, path, params)
	if err != nil {
		return nil, classifyTransportError(err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		drainAndClose(resp.Body)
		return nil, ErrUpstreamRedirectBlocked
	}

	body, err := readBoundedBody(resp.Body, MaxResponseBytes)
	if err != nil {
		return nil, err
	}

	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, fmt.Errorf("%w: upstream authentication failed (status %d)", ErrUpstreamFailed, resp.StatusCode)
	}
	if resp.StatusCode == http.StatusBadRequest || resp.StatusCode == http.StatusUnprocessableEntity {
		return nil, fmt.Errorf("%w: %s", ErrBadQuery, sanitizeErrorSnippet(body))
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("%w: loki returned status %d: %s", ErrUpstreamFailed, resp.StatusCode, sanitizeErrorSnippet(body))
	}
	return body, nil
}

func (a *LokiAdapter) doRawGET(ctx context.Context, path string, params url.Values) (*http.Response, error) {
	endpoint := a.baseURL + path
	if len(params) > 0 {
		endpoint += "?" + params.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	return a.client.Do(req)
}

func normalizeLokiEntry(tsNano int64, line string, stream map[string]string) NormalizedLogEntry {
	entry := NormalizedLogEntry{
		Timestamp: time.Unix(0, tsNano).UTC().Format(time.RFC3339Nano),
		Message:   line,
		Topics:    []string{},
	}

	consumed := make(map[string]struct{}, 12)
	pick := func(keys ...string) string {
		for _, k := range keys {
			if v := strings.TrimSpace(stream[k]); v != "" {
				consumed[k] = struct{}{}
				return v
			}
		}
		return ""
	}

	entry.SourceType = pick("source_type")
	if entry.SourceType == "" {
		entry.SourceType = "loki"
	}
	entry.Severity = normalizeCanonicalSeverity(pick("severity", "level", "detected_level"))
	entry.Facility = pick("facility")
	entry.Hostname = pick("hostname", "host", "instance")
	entry.DeviceID = pick("device_id")
	entry.Vendor = pick("vendor")
	entry.SourceIP = pick("source_ip")
	entry.AppName = pick("app_name", "app", "service_name")
	entry.Protocol = pick("protocol")
	entry.Topic = pick("topic", "job")

	if rawTopics := pick("topics"); rawTopics != "" {
		for _, part := range strings.Split(rawTopics, ",") {
			if t := strings.TrimSpace(part); t != "" {
				entry.Topics = append(entry.Topics, t)
			}
		}
	} else if entry.Topic != "" {
		entry.Topics = []string{entry.Topic}
	}

	for k, v := range stream {
		if _, used := consumed[k]; used || strings.TrimSpace(v) == "" {
			continue
		}
		if entry.ExtraFields == nil {
			entry.ExtraFields = make(map[string]string)
		}
		entry.ExtraFields[k] = v
	}

	return entry
}

func normalizeCanonicalSeverity(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "critical", "crit", "fatal", "emerg", "emergency", "alert", "panic":
		return victorialogs.SeverityCritical
	case "error", "err", "severe":
		return victorialogs.SeverityError
	case "warning", "warn":
		return victorialogs.SeverityWarning
	case "debug", "dbg", "trace":
		return victorialogs.SeverityDebug
	case "info", "information", "informational", "notice", "":
		return victorialogs.SeverityInfo
	default:
		return victorialogs.SeverityInfo
	}
}
