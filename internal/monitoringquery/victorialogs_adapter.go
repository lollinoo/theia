package monitoringquery

// This file implements the VictoriaLogs adapter wrapping victorialogs.NewClient
// with SSRF-safe + authenticated HTTP clients, raw LogsQL execution with 3-layer
// monitoring:system:read enforcement on bundled VictoriaLogs, and connectivity probing.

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

	"github.com/lollinoo/theia/internal/domain"
	"github.com/lollinoo/theia/internal/victorialogs"
)

// VictoriaLogsAdapter queries a bundled or external VictoriaLogs HTTP API.
type VictoriaLogsAdapter struct {
	datasourceID   string
	baseURL        string
	isSystem       bool
	client         *http.Client
	tailClient     *http.Client
	defaultTimeout time.Duration
}

// NewVictoriaLogsAdapter constructs a VictoriaLogsAdapter for an already-validated base URL.
func NewVictoriaLogsAdapter(
	datasourceID string,
	baseURL string,
	isSystem bool,
	client *http.Client,
	tailClient *http.Client,
	defaultTimeout time.Duration,
) *VictoriaLogsAdapter {
	if defaultTimeout <= 0 {
		defaultTimeout = time.Duration(DefaultTimeoutSeconds) * time.Second
	}
	return &VictoriaLogsAdapter{
		datasourceID:   datasourceID,
		baseURL:        strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		isSystem:       isSystem,
		client:         client,
		tailClient:     tailClient,
		defaultTimeout: defaultTimeout,
	}
}

// StructuredClient builds a *victorialogs.Client backed by this adapter's SSRF-safe,
// authenticated query and streaming tail HTTP clients.
func (a *VictoriaLogsAdapter) StructuredClient() (*victorialogs.Client, error) {
	return victorialogs.NewClient(victorialogs.ClientConfig{
		BaseURL:           a.baseURL,
		QueryTimeout:      a.defaultTimeout,
		TailHeaderTimeout: victorialogs.DefaultTailHeaderTimeout,
		MaxResponseBytes:  MaxResponseBytes,
		HTTPClient:        a.client,
		TailHTTPClient:    a.tailClient,
	})
}

// QueryRawLogs executes POST /select/logsql/query with a 16 MiB cap and enforces
// 3-layer monitoring:system:read protection on bundled VictoriaLogs.
func (a *VictoriaLogsAdapter) QueryRawLogs(ctx context.Context, req RawLogsQueryRequest) (*RawLogsQueryResult, error) {
	query := strings.TrimSpace(req.Query)
	if query == "" {
		return nil, fmt.Errorf("%w: query is required", ErrBadQuery)
	}
	if req.Start.IsZero() || req.End.IsZero() || !req.Start.Before(req.End) {
		return nil, fmt.Errorf("%w: start must be before end", ErrBadQuery)
	}

	enforceSyslogOnly := a.isSystem && !req.AllowSystemLogs

	// Layer 1: reject raw LogsQL explicitly referencing theia_backend without permission.
	if enforceSyslogOnly && strings.Contains(strings.ToLower(query), victorialogs.SourceTypeTheiaBackend) {
		return nil, fmt.Errorf("%w: monitoring:system:read permission is required to query %s logs", ErrPermissionDenied, victorialogs.SourceTypeTheiaBackend)
	}

	limit := clampRawLogsLimit(req.Limit)
	ascending := strings.EqualFold(strings.TrimSpace(req.Direction), "asc")

	timeout := effectiveTimeout(req.TimeoutSeconds, a.defaultTimeout)
	qCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	startUTC := req.Start.UTC()
	endUTC := req.End.UTC()

	form := url.Values{}
	form.Set("query", query)
	form.Set("start", startUTC.Format(time.RFC3339Nano))
	form.Set("end", endUTC.Format(time.RFC3339Nano))
	form.Set("limit", strconv.Itoa(limit+1))
	form.Set("timeout", formatTimeoutSeconds(timeout))

	// Layer 2: inject VictoriaLogs native extra_filters so OR/pipe precedence cannot bypass syslog scoping.
	if enforceSyslogOnly {
		form.Set("extra_filters", `source_type:="syslog"`)
	}

	started := time.Now()
	httpReq, err := http.NewRequestWithContext(
		qCtx,
		http.MethodPost,
		a.baseURL+"/select/logsql/query",
		strings.NewReader(form.Encode()),
	)
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := a.client.Do(httpReq)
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
		return nil, fmt.Errorf("%w: victorialogs returned status %d: %s", ErrUpstreamFailed, resp.StatusCode, sanitizeErrorSnippet(body))
	}

	truncated := isTruthyHeaderVal(resp.Header.Get("VL-Partial-Response"))

	type vlTimedEntry struct {
		ts    time.Time
		entry NormalizedLogEntry
	}
	parsed := make([]vlTimedEntry, 0)
	scanner := bufio.NewScanner(bytes.NewReader(body))
	// Allow single NDJSON lines up to MaxResponseBytes since body is already bounded.
	scanner.Buffer(make([]byte, 0, 64*1024), int(MaxResponseBytes))
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		ts, entry, decErr := decodeVictoriaLogsRow(line)
		if decErr != nil {
			return nil, fmt.Errorf("%w: decode victorialogs row: %v", ErrUpstreamFailed, decErr)
		}
		// Layer 3: post-parse defense-in-depth drop of any theia_backend entry.
		if enforceSyslogOnly && strings.EqualFold(entry.SourceType, victorialogs.SourceTypeTheiaBackend) {
			continue
		}
		parsed = append(parsed, vlTimedEntry{ts: ts, entry: entry})
	}
	if err := scanner.Err(); err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%w: scan victorialogs response: %v", ErrUpstreamFailed, err)
	}

	sort.Slice(parsed, func(i, j int) bool {
		if !parsed[i].ts.Equal(parsed[j].ts) {
			if ascending {
				return parsed[i].ts.Before(parsed[j].ts)
			}
			return parsed[i].ts.After(parsed[j].ts)
		}
		return parsed[i].entry.Message < parsed[j].entry.Message
	})

	hasMore := false
	if len(parsed) > limit {
		hasMore = true
		parsed = parsed[:limit]
	}

	entries := make([]NormalizedLogEntry, len(parsed))
	for i, item := range parsed {
		entries[i] = item.entry
	}

	return &RawLogsQueryResult{
		DatasourceID:   a.datasourceID,
		DatasourceType: domain.DatasourceTypeVictoriaLogs,
		Entries:        entries,
		Count:          len(entries),
		HasMore:        hasMore,
		Truncated:      truncated,
		DurationMS:     time.Since(started).Milliseconds(),
		Start:          startUTC.Format(time.RFC3339Nano),
		End:            endUTC.Format(time.RFC3339Nano),
	}, nil
}

type vlFieldListResponse struct {
	Values []struct {
		Value string `json:"value"`
	} `json:"values"`
}

// Labels executes POST /select/logsql/field_names to list available log fields.
func (a *VictoriaLogsAdapter) Labels(ctx context.Context, req LabelsRequest) (*LabelsResult, error) {
	qCtx, cancel := context.WithTimeout(ctx, a.defaultTimeout)
	defer cancel()

	form := url.Values{}
	if a.isSystem && !req.AllowSystemLogs {
		form.Set("query", `source_type:="syslog"`)
		form.Set("extra_filters", `source_type:="syslog"`)
	} else {
		form.Set("query", "*")
	}
	if !req.Start.IsZero() {
		form.Set("start", req.Start.UTC().Format(time.RFC3339Nano))
	}
	if !req.End.IsZero() {
		form.Set("end", req.End.UTC().Format(time.RFC3339Nano))
	}

	started := time.Now()
	body, err := a.doVLFormPost(qCtx, "/select/logsql/field_names", form)
	if err != nil {
		return nil, err
	}

	var payload vlFieldListResponse
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("%w: decode victorialogs field_names: %v", ErrUpstreamFailed, err)
	}

	labels := make([]string, 0, len(payload.Values))
	for _, item := range payload.Values {
		if v := strings.TrimSpace(item.Value); v != "" {
			labels = append(labels, v)
		}
	}
	sort.Strings(labels)

	return &LabelsResult{
		DatasourceID: a.datasourceID,
		Labels:       labels,
		DurationMS:   time.Since(started).Milliseconds(),
	}, nil
}

// LabelValues executes POST /select/logsql/field_values to list distinct values for a field.
func (a *VictoriaLogsAdapter) LabelValues(ctx context.Context, req LabelValuesRequest) (*LabelValuesResult, error) {
	field := strings.TrimSpace(req.Label)
	if field == "" {
		return nil, fmt.Errorf("%w: label is required", ErrBadQuery)
	}

	qCtx, cancel := context.WithTimeout(ctx, a.defaultTimeout)
	defer cancel()

	limit := req.Limit
	if limit <= 0 {
		limit = 200
	}
	if limit > MaxSeriesLimit {
		limit = MaxSeriesLimit
	}

	form := url.Values{}
	if a.isSystem && !req.AllowSystemLogs {
		form.Set("query", `source_type:="syslog"`)
		form.Set("extra_filters", `source_type:="syslog"`)
	} else {
		form.Set("query", "*")
	}
	form.Set("field", field)
	form.Set("limit", strconv.Itoa(limit))
	if !req.Start.IsZero() {
		form.Set("start", req.Start.UTC().Format(time.RFC3339Nano))
	}
	if !req.End.IsZero() {
		form.Set("end", req.End.UTC().Format(time.RFC3339Nano))
	}

	started := time.Now()
	body, err := a.doVLFormPost(qCtx, "/select/logsql/field_values", form)
	if err != nil {
		return nil, err
	}

	var payload vlFieldListResponse
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("%w: decode victorialogs field_values: %v", ErrUpstreamFailed, err)
	}

	values := make([]string, 0, len(payload.Values))
	for _, item := range payload.Values {
		values = append(values, item.Value)
	}

	return &LabelValuesResult{
		DatasourceID: a.datasourceID,
		Label:        field,
		Values:       values,
		DurationMS:   time.Since(started).Milliseconds(),
	}, nil
}

// TestConnection probes GET /health and falls back on 404/405 to POST /select/logsql/field_names.
func (a *VictoriaLogsAdapter) TestConnection(ctx context.Context) ConnectionTestResult {
	started := time.Now()
	qCtx, cancel := context.WithTimeout(ctx, a.defaultTimeout)
	defer cancel()

	// Step 1: GET /health
	req, err := http.NewRequestWithContext(qCtx, http.MethodGet, a.baseURL+"/health", nil)
	if err != nil {
		return testResultFromTransportErr(err, started)
	}
	resp, err := a.client.Do(req)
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
			Message:   "Connected to VictoriaLogs",
		}
	}
	if status != http.StatusNotFound && status != http.StatusMethodNotAllowed {
		return ConnectionTestResult{
			OK:        false,
			Status:    ConnectionTestError,
			LatencyMS: time.Since(started).Milliseconds(),
			Message:   fmt.Sprintf("Unexpected status %d from /health", status),
		}
	}

	// Step 2: fallback POST /select/logsql/field_names
	form := url.Values{}
	form.Set("query", "*")
	form.Set("limit", "1")
	req, err = http.NewRequestWithContext(
		qCtx,
		http.MethodPost,
		a.baseURL+"/select/logsql/field_names",
		strings.NewReader(form.Encode()),
	)
	if err != nil {
		return testResultFromTransportErr(err, started)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err = a.client.Do(req)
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
			Message:   "Connected to VictoriaLogs",
		}
	}
	return ConnectionTestResult{
		OK:        false,
		Status:    ConnectionTestError,
		LatencyMS: time.Since(started).Milliseconds(),
		Message:   fmt.Sprintf("Unexpected status %d from /select/logsql/field_names", status),
	}
}

func (a *VictoriaLogsAdapter) doVLFormPost(ctx context.Context, path string, form url.Values) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.baseURL+path, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := a.client.Do(req)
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
		return nil, fmt.Errorf("%w: victorialogs returned status %d: %s", ErrUpstreamFailed, resp.StatusCode, sanitizeErrorSnippet(body))
	}
	return body, nil
}

func decodeVictoriaLogsRow(raw []byte) (time.Time, NormalizedLogEntry, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return time.Time{}, NormalizedLogEntry{}, err
	}

	var (
		ts         time.Time
		topicsRaw  string
		entry      = NormalizedLogEntry{Topics: []string{}}
	)

	for k, v := range fields {
		s := decodeVLFieldString(v)
		switch k {
		case victorialogs.TimeField:
			if s != "" {
				if parsed, err := parseVLTimestamp(s); err == nil {
					ts = parsed
					entry.Timestamp = parsed.UTC().Format(time.RFC3339Nano)
				} else {
					entry.Timestamp = s
				}
			}
		case victorialogs.MsgField:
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
			topicsRaw = s
		case "app_name":
			entry.AppName = s
		case "protocol":
			entry.Protocol = s
		case "_stream_id":
			entry.StreamID = s
		case "_stream":
			// Internal VictoriaLogs stream representation; omitted from ExtraFields.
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

	if strings.TrimSpace(topicsRaw) != "" {
		for _, part := range strings.Split(topicsRaw, ",") {
			if t := strings.TrimSpace(part); t != "" {
				entry.Topics = append(entry.Topics, t)
			}
		}
	} else if t := strings.TrimSpace(entry.Topic); t != "" {
		entry.Topics = []string{t}
	}

	return ts, entry, nil
}

func decodeVLFieldString(raw json.RawMessage) string {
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

func parseVLTimestamp(s string) (time.Time, error) {
	if ts, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return ts.UTC(), nil
	}
	ts, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return time.Time{}, err
	}
	return ts.UTC(), nil
}

func isTruthyHeaderVal(val string) bool {
	switch strings.ToLower(strings.TrimSpace(val)) {
	case "true", "1", "yes":
		return true
	default:
		return false
	}
}
