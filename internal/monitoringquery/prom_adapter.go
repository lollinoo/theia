package monitoringquery

// This file implements the Prometheus / VictoriaMetrics HTTP query adapter
// with POST form-urlencoded + one-shot 405->GET fallback, 16 MiB response caps,
// NaN/Inf-safe SamplePoint decoding, deterministic series ordering, and probe fallback.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/lollinoo/theia/internal/domain"
)

// PromAdapter queries a VictoriaMetrics or Prometheus HTTP API.
type PromAdapter struct {
	datasourceID   string
	baseURL        string
	dsType         domain.DatasourceType
	client         *http.Client
	defaultTimeout time.Duration
}

// NewPromAdapter constructs a PromAdapter for an already-validated datasource base URL.
func NewPromAdapter(
	datasourceID string,
	baseURL string,
	dsType domain.DatasourceType,
	client *http.Client,
	defaultTimeout time.Duration,
) *PromAdapter {
	if defaultTimeout <= 0 {
		defaultTimeout = time.Duration(DefaultTimeoutSeconds) * time.Second
	}
	return &PromAdapter{
		datasourceID:   datasourceID,
		baseURL:        strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		dsType:         dsType,
		client:         client,
		defaultTimeout: defaultTimeout,
	}
}

type promEnvelope struct {
	Status    string          `json:"status"`
	Data      json.RawMessage `json:"data"`
	ErrorType string          `json:"errorType"`
	Error     string          `json:"error"`
	Warnings  []string        `json:"warnings"`
}

type promQueryData struct {
	ResultType string          `json:"resultType"`
	Result     json.RawMessage `json:"result"`
}

type promVectorItem struct {
	Metric map[string]string  `json:"metric"`
	Value  [2]json.RawMessage `json:"value"`
}

type promMatrixItem struct {
	Metric map[string]string    `json:"metric"`
	Values [][2]json.RawMessage `json:"values"`
}

// InstantQuery executes /api/v1/query via POST form-urlencoded with one-shot 405->GET fallback.
func (a *PromAdapter) InstantQuery(ctx context.Context, req InstantQueryRequest) (*InstantQueryResult, error) {
	query := strings.TrimSpace(req.Query)
	if query == "" {
		return nil, fmt.Errorf("%w: query is required", ErrBadQuery)
	}

	timeout := effectiveTimeout(req.TimeoutSeconds, a.defaultTimeout)
	qCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	form := url.Values{}
	form.Set("query", query)
	if !req.Time.IsZero() {
		form.Set("time", req.Time.UTC().Format(time.RFC3339Nano))
	}
	form.Set("timeout", formatTimeoutSeconds(timeout))

	started := time.Now()
	env, err := a.doPromForm(qCtx, "/api/v1/query", form)
	if err != nil {
		return nil, err
	}

	var data promQueryData
	if err := json.Unmarshal(env.Data, &data); err != nil {
		return nil, fmt.Errorf("%w: decode instant query response: %v", ErrUpstreamFailed, err)
	}

	series := make([]InstantSeries, 0)
	switch data.ResultType {
	case "vector":
		var items []promVectorItem
		if err := json.Unmarshal(data.Result, &items); err != nil {
			return nil, fmt.Errorf("%w: decode vector result: %v", ErrUpstreamFailed, err)
		}
		series = make([]InstantSeries, 0, len(items))
		for _, item := range items {
			pt, err := decodePromSample(item.Value)
			if err != nil {
				return nil, fmt.Errorf("%w: %v", ErrUpstreamFailed, err)
			}
			series = append(series, InstantSeries{
				Metric: nonNilStringMap(item.Metric),
				Value:  pt,
			})
		}
		sort.Slice(series, func(i, j int) bool {
			return canonicalMetricKey(series[i].Metric) < canonicalMetricKey(series[j].Metric)
		})

	case "scalar":
		var raw [2]json.RawMessage
		if err := json.Unmarshal(data.Result, &raw); err != nil {
			return nil, fmt.Errorf("%w: decode scalar result: %v", ErrUpstreamFailed, err)
		}
		pt, err := decodePromSample(raw)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrUpstreamFailed, err)
		}
		series = append(series, InstantSeries{
			Metric: map[string]string{},
			Value:  pt,
		})

	case "matrix":
		var items []promMatrixItem
		if err := json.Unmarshal(data.Result, &items); err != nil {
			return nil, fmt.Errorf("%w: decode matrix result: %v", ErrUpstreamFailed, err)
		}
		series = make([]InstantSeries, 0, len(items))
		for _, item := range items {
			if len(item.Values) == 0 {
				continue
			}
			pt, err := decodePromSample(item.Values[len(item.Values)-1])
			if err != nil {
				return nil, fmt.Errorf("%w: %v", ErrUpstreamFailed, err)
			}
			series = append(series, InstantSeries{
				Metric: nonNilStringMap(item.Metric),
				Value:  pt,
			})
		}
		sort.Slice(series, func(i, j int) bool {
			return canonicalMetricKey(series[i].Metric) < canonicalMetricKey(series[j].Metric)
		})

	default:
		return nil, fmt.Errorf("%w: unsupported instant query resultType %q", ErrBadQuery, data.ResultType)
	}

	return &InstantQueryResult{
		DatasourceID: a.datasourceID,
		ResultType:   data.ResultType,
		Series:       series,
		Warnings:     nonNilStrings(env.Warnings),
		DurationMS:   time.Since(started).Milliseconds(),
	}, nil
}

// RangeQuery executes /api/v1/query_range via POST form-urlencoded with one-shot 405->GET fallback.
func (a *PromAdapter) RangeQuery(ctx context.Context, req RangeQueryRequest) (*RangeQueryResult, error) {
	query := strings.TrimSpace(req.Query)
	if query == "" {
		return nil, fmt.Errorf("%w: query is required", ErrBadQuery)
	}

	step, err := ComputeRangeStep(req.Start, req.End, req.Step, req.MaxDataPoints)
	if err != nil {
		return nil, err
	}

	timeout := effectiveTimeout(req.TimeoutSeconds, a.defaultTimeout)
	qCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	startUTC := req.Start.UTC()
	endUTC := req.End.UTC()

	form := url.Values{}
	form.Set("query", query)
	form.Set("start", startUTC.Format(time.RFC3339Nano))
	form.Set("end", endUTC.Format(time.RFC3339Nano))
	form.Set("step", formatStepForUpstream(step))
	form.Set("timeout", formatTimeoutSeconds(timeout))

	started := time.Now()
	env, err := a.doPromForm(qCtx, "/api/v1/query_range", form)
	if err != nil {
		return nil, err
	}

	var data promQueryData
	if err := json.Unmarshal(env.Data, &data); err != nil {
		return nil, fmt.Errorf("%w: decode range query response: %v", ErrUpstreamFailed, err)
	}
	if data.ResultType != "matrix" {
		return nil, fmt.Errorf("%w: expected matrix resultType from query_range, got %q", ErrUpstreamFailed, data.ResultType)
	}

	var items []promMatrixItem
	if err := json.Unmarshal(data.Result, &items); err != nil {
		return nil, fmt.Errorf("%w: decode matrix result: %v", ErrUpstreamFailed, err)
	}

	series := make([]RangeSeries, 0, len(items))
	for _, item := range items {
		points := make([]SamplePoint, 0, len(item.Values))
		for _, rawPt := range item.Values {
			pt, err := decodePromSample(rawPt)
			if err != nil {
				return nil, fmt.Errorf("%w: %v", ErrUpstreamFailed, err)
			}
			points = append(points, pt)
		}
		series = append(series, RangeSeries{
			Metric: nonNilStringMap(item.Metric),
			Values: points,
		})
	}
	sort.Slice(series, func(i, j int) bool {
		return canonicalMetricKey(series[i].Metric) < canonicalMetricKey(series[j].Metric)
	})

	stepSecs := int64(step / time.Second)
	if stepSecs < 1 {
		stepSecs = 1
	}

	return &RangeQueryResult{
		DatasourceID: a.datasourceID,
		ResultType:   data.ResultType,
		StepSeconds:  stepSecs,
		Start:        startUTC.Format(time.RFC3339),
		End:          endUTC.Format(time.RFC3339),
		Series:       series,
		Warnings:     nonNilStrings(env.Warnings),
		DurationMS:   time.Since(started).Milliseconds(),
	}, nil
}

// Labels executes /api/v1/labels via POST form-urlencoded with one-shot 405->GET fallback.
func (a *PromAdapter) Labels(ctx context.Context, req LabelsRequest) (*LabelsResult, error) {
	qCtx, cancel := context.WithTimeout(ctx, a.defaultTimeout)
	defer cancel()

	form := url.Values{}
	for _, m := range req.Match {
		if trimmed := strings.TrimSpace(m); trimmed != "" {
			form.Add("match[]", trimmed)
		}
	}
	if !req.Start.IsZero() {
		form.Set("start", req.Start.UTC().Format(time.RFC3339Nano))
	}
	if !req.End.IsZero() {
		form.Set("end", req.End.UTC().Format(time.RFC3339Nano))
	}

	started := time.Now()
	env, err := a.doPromForm(qCtx, "/api/v1/labels", form)
	if err != nil {
		return nil, err
	}

	var labels []string
	if err := json.Unmarshal(env.Data, &labels); err != nil {
		return nil, fmt.Errorf("%w: decode labels response: %v", ErrUpstreamFailed, err)
	}
	labels = nonNilStrings(labels)
	sort.Strings(labels)

	return &LabelsResult{
		DatasourceID: a.datasourceID,
		Labels:       labels,
		DurationMS:   time.Since(started).Milliseconds(),
	}, nil
}

// LabelValues executes GET /api/v1/label/{name}/values.
func (a *PromAdapter) LabelValues(ctx context.Context, req LabelValuesRequest) (*LabelValuesResult, error) {
	label, err := validateLabelName(req.Label)
	if err != nil {
		return nil, err
	}

	qCtx, cancel := context.WithTimeout(ctx, a.defaultTimeout)
	defer cancel()

	params := url.Values{}
	for _, m := range req.Match {
		if trimmed := strings.TrimSpace(m); trimmed != "" {
			params.Add("match[]", trimmed)
		}
	}
	if !req.Start.IsZero() {
		params.Set("start", req.Start.UTC().Format(time.RFC3339Nano))
	}
	if !req.End.IsZero() {
		params.Set("end", req.End.UTC().Format(time.RFC3339Nano))
	}
	if req.Limit > 0 {
		limit := req.Limit
		if limit > MaxSeriesLimit {
			limit = MaxSeriesLimit
		}
		params.Set("limit", strconv.Itoa(limit))
	}

	path := "/api/v1/label/" + url.PathEscape(label) + "/values"
	started := time.Now()
	env, err := a.doPromGET(qCtx, path, params)
	if err != nil {
		return nil, err
	}

	var values []string
	if err := json.Unmarshal(env.Data, &values); err != nil {
		return nil, fmt.Errorf("%w: decode label values response: %v", ErrUpstreamFailed, err)
	}
	values = nonNilStrings(values)

	return &LabelValuesResult{
		DatasourceID: a.datasourceID,
		Label:        label,
		Values:       values,
		DurationMS:   time.Since(started).Milliseconds(),
	}, nil
}

// Series executes /api/v1/series via POST form-urlencoded with one-shot 405->GET fallback,
// clamping limit to <= 2000 (default 500) and setting truncated when client-side truncation occurs.
func (a *PromAdapter) Series(ctx context.Context, req SeriesRequest) (*SeriesResult, error) {
	matchers := make([]string, 0, len(req.Match))
	for _, m := range req.Match {
		if trimmed := strings.TrimSpace(m); trimmed != "" {
			matchers = append(matchers, trimmed)
		}
	}
	if len(matchers) == 0 {
		return nil, fmt.Errorf("%w: at least one match selector is required", ErrBadQuery)
	}

	limit := req.Limit
	if limit <= 0 {
		limit = DefaultSeriesLimit
	}
	if limit > MaxSeriesLimit {
		limit = MaxSeriesLimit
	}

	qCtx, cancel := context.WithTimeout(ctx, a.defaultTimeout)
	defer cancel()

	form := url.Values{}
	for _, m := range matchers {
		form.Add("match[]", m)
	}
	if !req.Start.IsZero() {
		form.Set("start", req.Start.UTC().Format(time.RFC3339Nano))
	}
	if !req.End.IsZero() {
		form.Set("end", req.End.UTC().Format(time.RFC3339Nano))
	}
	form.Set("limit", strconv.Itoa(limit))

	started := time.Now()
	env, err := a.doPromForm(qCtx, "/api/v1/series", form)
	if err != nil {
		return nil, err
	}

	var rawSeries []map[string]string
	if err := json.Unmarshal(env.Data, &rawSeries); err != nil {
		return nil, fmt.Errorf("%w: decode series response: %v", ErrUpstreamFailed, err)
	}

	series := make([]map[string]string, 0, len(rawSeries))
	for _, s := range rawSeries {
		series = append(series, nonNilStringMap(s))
	}
	sort.Slice(series, func(i, j int) bool {
		return canonicalMetricKey(series[i]) < canonicalMetricKey(series[j])
	})

	truncated := false
	if len(series) > limit {
		series = series[:limit]
		truncated = true
	}

	return &SeriesResult{
		DatasourceID: a.datasourceID,
		Series:       series,
		Truncated:    truncated,
		DurationMS:   time.Since(started).Milliseconds(),
	}, nil
}

// TestConnection probes /-/healthy (+ 1s best-effort buildinfo), falling back on 404/405
// to /api/v1/status/buildinfo and then vector(1). Fast-fails on 401/403, SSRF, redirect,
// timeout, or unreachable errors.
func (a *PromAdapter) TestConnection(ctx context.Context) ConnectionTestResult {
	started := time.Now()
	qCtx, cancel := context.WithTimeout(ctx, a.defaultTimeout)
	defer cancel()

	label := "Prometheus"
	if a.dsType == domain.DatasourceTypeVictoriaMetrics {
		label = "VictoriaMetrics"
	}

	// Step 1: GET /-/healthy
	resp, err := a.doRawGET(qCtx, "/-/healthy", nil)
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
		version := a.bestEffortBuildInfoVersion(qCtx)
		return ConnectionTestResult{
			OK:        true,
			Status:    ConnectionTestOK,
			LatencyMS: time.Since(started).Milliseconds(),
			Version:   version,
			Message:   "Connected to " + label,
		}
	}
	if status != http.StatusNotFound && status != http.StatusMethodNotAllowed {
		return ConnectionTestResult{
			OK:        false,
			Status:    ConnectionTestError,
			LatencyMS: time.Since(started).Milliseconds(),
			Message:   fmt.Sprintf("Unexpected status %d from /-/healthy", status),
		}
	}

	// Step 2: GET /api/v1/status/buildinfo
	resp, err = a.doRawGET(qCtx, "/api/v1/status/buildinfo", nil)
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
			Version:   extractBuildInfoVersion(body),
			Message:   "Connected to " + label,
		}
	}
	if status != http.StatusNotFound && status != http.StatusMethodNotAllowed {
		return ConnectionTestResult{
			OK:        false,
			Status:    ConnectionTestError,
			LatencyMS: time.Since(started).Milliseconds(),
			Message:   fmt.Sprintf("Unexpected status %d from /api/v1/status/buildinfo", status),
		}
	}

	// Step 3: POST /api/v1/query (query=vector(1)) with 405->GET fallback
	form := url.Values{}
	form.Set("query", "vector(1)")
	resp, err = a.doFormWithFallback(qCtx, "/api/v1/query", form)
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
		var env promEnvelope
		if json.Unmarshal(body, &env) == nil && env.Status == "success" {
			return ConnectionTestResult{
				OK:        true,
				Status:    ConnectionTestOK,
				LatencyMS: time.Since(started).Milliseconds(),
				Message:   "Connected to " + label,
			}
		}
		return ConnectionTestResult{
			OK:        false,
			Status:    ConnectionTestError,
			LatencyMS: time.Since(started).Milliseconds(),
			Message:   "Upstream did not return a valid Prometheus API response",
		}
	}
	return ConnectionTestResult{
		OK:        false,
		Status:    ConnectionTestError,
		LatencyMS: time.Since(started).Milliseconds(),
		Message:   fmt.Sprintf("Unexpected status %d from /api/v1/query", status),
	}
}

func (a *PromAdapter) bestEffortBuildInfoVersion(parent context.Context) string {
	budget := time.Second
	if deadline, ok := parent.Deadline(); ok {
		rem := time.Until(deadline)
		if rem <= 0 {
			return ""
		}
		if rem < budget {
			budget = rem
		}
	}
	bCtx, cancel := context.WithTimeout(parent, budget)
	defer cancel()

	resp, err := a.doRawGET(bCtx, "/api/v1/status/buildinfo", nil)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		drainAndClose(resp.Body)
		return ""
	}
	body, err := readBoundedBody(resp.Body, 1<<20)
	if err != nil {
		return ""
	}
	return extractBuildInfoVersion(body)
}

func extractBuildInfoVersion(body []byte) string {
	var payload struct {
		Status string `json:"status"`
		Data   struct {
			Version string `json:"version"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return ""
	}
	return strings.TrimSpace(payload.Data.Version)
}

func (a *PromAdapter) doPromForm(ctx context.Context, path string, form url.Values) (*promEnvelope, error) {
	resp, err := a.doFormWithFallback(ctx, path, form)
	if err != nil {
		return nil, classifyTransportError(err)
	}
	defer resp.Body.Close()
	return decodePromResponse(resp)
}

func (a *PromAdapter) doPromGET(ctx context.Context, path string, params url.Values) (*promEnvelope, error) {
	resp, err := a.doRawGET(ctx, path, params)
	if err != nil {
		return nil, classifyTransportError(err)
	}
	defer resp.Body.Close()
	return decodePromResponse(resp)
}

func (a *PromAdapter) doFormWithFallback(ctx context.Context, path string, form url.Values) (*http.Response, error) {
	encoded := form.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.baseURL+path, strings.NewReader(encoded))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")

	resp, err := a.client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusMethodNotAllowed {
		return resp, nil
	}

	// One-shot fallback to GET when upstream returns 405 Method Not Allowed.
	drainAndClose(resp.Body)
	return a.doRawGET(ctx, path, form)
}

func (a *PromAdapter) doRawGET(ctx context.Context, path string, params url.Values) (*http.Response, error) {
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

func decodePromResponse(resp *http.Response) (*promEnvelope, error) {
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

	var env promEnvelope
	unmarshalErr := json.Unmarshal(body, &env)

	if resp.StatusCode == http.StatusBadRequest || resp.StatusCode == http.StatusUnprocessableEntity {
		msg := strings.TrimSpace(env.Error)
		if msg == "" {
			msg = sanitizeErrorSnippet(body)
		} else {
			msg = sanitizeErrorSnippet([]byte(msg))
		}
		return nil, fmt.Errorf("%w: %s", ErrBadQuery, msg)
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg := strings.TrimSpace(env.Error)
		if msg == "" {
			msg = sanitizeErrorSnippet(body)
		} else {
			msg = sanitizeErrorSnippet([]byte(msg))
		}
		return nil, fmt.Errorf("%w: upstream returned status %d: %s", ErrUpstreamFailed, resp.StatusCode, msg)
	}

	if unmarshalErr != nil {
		return nil, fmt.Errorf("%w: invalid JSON from upstream: %v", ErrUpstreamFailed, unmarshalErr)
	}

	if env.Status != "success" {
		msg := strings.TrimSpace(env.Error)
		if msg == "" {
			msg = "upstream returned status " + env.Status
		} else {
			msg = sanitizeErrorSnippet([]byte(msg))
		}
		if strings.EqualFold(env.ErrorType, "bad_data") {
			return nil, fmt.Errorf("%w: %s", ErrBadQuery, msg)
		}
		return nil, fmt.Errorf("%w: %s", ErrUpstreamFailed, msg)
	}

	return &env, nil
}

func decodePromSample(raw [2]json.RawMessage) (SamplePoint, error) {
	var tsSeconds float64
	if err := json.Unmarshal(raw[0], &tsSeconds); err != nil {
		return SamplePoint{}, fmt.Errorf("invalid sample timestamp: %w", err)
	}
	if math.IsNaN(tsSeconds) || math.IsInf(tsSeconds, 0) {
		return SamplePoint{}, errors.New("non-finite sample timestamp")
	}
	tsMS := int64(math.Round(tsSeconds * 1000))

	var valStr string
	if err := json.Unmarshal(raw[1], &valStr); err != nil {
		// Fall back to numeric JSON value if an upstream emits raw numbers.
		var num float64
		if numErr := json.Unmarshal(raw[1], &num); numErr != nil {
			return SamplePoint{}, fmt.Errorf("invalid sample value: %w", err)
		}
		return NewSamplePoint(tsMS, num), nil
	}

	parsed, err := strconv.ParseFloat(strings.TrimSpace(valStr), 64)
	if err != nil {
		return SamplePoint{}, fmt.Errorf("invalid sample float %q: %w", valStr, err)
	}
	return NewSamplePoint(tsMS, parsed), nil
}

func canonicalMetricKey(metric map[string]string) string {
	if len(metric) == 0 {
		return ""
	}
	keys := make([]string, 0, len(metric))
	for k := range metric {
		if k == "__name__" {
			continue
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var b strings.Builder
	if name, ok := metric["__name__"]; ok {
		b.WriteString(name)
	}
	b.WriteByte('{')
	for i, k := range keys {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(k)
		b.WriteByte('=')
		b.WriteString(strconv.Quote(metric[k]))
	}
	b.WriteByte('}')
	return b.String()
}

func formatStepForUpstream(step time.Duration) string {
	if step%time.Second == 0 {
		secs := int64(step / time.Second)
		if secs < 1 {
			secs = 1
		}
		return strconv.FormatInt(secs, 10)
	}
	return strconv.FormatFloat(step.Seconds(), 'f', 3, 64)
}

func formatTimeoutSeconds(d time.Duration) string {
	secs := int(math.Ceil(d.Seconds()))
	if secs < 1 {
		secs = 1
	}
	return strconv.Itoa(secs) + "s"
}

func nonNilStringMap(m map[string]string) map[string]string {
	if m == nil {
		return map[string]string{}
	}
	return m
}

func nonNilStrings(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}
