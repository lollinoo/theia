package api

// This file defines HTTP and SSE handlers for the Monitoring Log Explorer and Saved Log Queries.

import (
	"context"
	"database/sql"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/netip"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/lollinoo/theia/internal/domain"
	"github.com/lollinoo/theia/internal/monitoringquery"
	"github.com/lollinoo/theia/internal/service"
	"github.com/lollinoo/theia/internal/victorialogs"
)

const (
	monitoringLogsMaxRange            = 90 * 24 * time.Hour
	monitoringLogsDefaultRange        = 1 * time.Hour
	monitoringLogsMaxDeviceIDs        = 5000
	monitoringLogsMaxFilterItems      = 64
	monitoringLogsMaxFilterItemLen    = 64
	monitoringLogsMaxSearchRunes      = 256
	monitoringLogsMaxRegexLen         = 256
	monitoringLogsDefaultExportLimit  = 5000
	monitoringLogsMaxExportLimit      = 10000
	monitoringLogsExportBodyLimit     = 1 << 20 // 1 MiB
	monitoringLogsExportRateLimit     = 10
	monitoringLogsExportRateWindow    = time.Minute
	monitoringLogsMaxHistogramBuckets = 1000
	monitoringLogsDefaultMaxSeries    = 10
	monitoringLogsMaxHistogramSeries  = 20
	monitoringLogsDefaultTopLimit     = 10
	monitoringLogsMaxTopLimit         = 50
	monitoringLogsDefaultFacetLimit   = 50
	monitoringLogsMaxFacetLimit       = 200
	monitoringLogsMaxGlobalTail       = 32
	monitoringLogsMaxUserTail         = 4
	monitoringLogsTailHeartbeat       = 15 * time.Second
	monitoringLogsMaxPersonalQueries  = 50
	monitoringLogsSavedNameMaxRunes   = 120
	monitoringLogsSavedDescMaxRunes   = 500
)

var validLogTopicPattern = regexp.MustCompile(`^[a-z0-9._-]+$`)

var validLogSeverities = map[string]bool{
	victorialogs.SeverityCritical: true,
	victorialogs.SeverityError:    true,
	victorialogs.SeverityWarning:  true,
	victorialogs.SeverityInfo:     true,
	victorialogs.SeverityDebug:    true,
}

var histogramStepLadder = []time.Duration{
	10 * time.Second,
	30 * time.Second,
	1 * time.Minute,
	2 * time.Minute,
	5 * time.Minute,
	10 * time.Minute,
	15 * time.Minute,
	30 * time.Minute,
	1 * time.Hour,
	2 * time.Hour,
	6 * time.Hour,
	12 * time.Hour,
	24 * time.Hour,
}

// MonitoringLogsClient is the narrow VictoriaLogs query/tail contract required by HTTP handlers.
// *victorialogs.Client satisfies this interface automatically.
type MonitoringLogsClient interface {
	Configured() bool
	StreamQuery(ctx context.Context, req victorialogs.QueryRequest, onEntry func(victorialogs.LogEntry) error) (victorialogs.QueryMeta, error)
	Query(ctx context.Context, req victorialogs.QueryRequest) (*victorialogs.QueryResult, error)
	Hits(ctx context.Context, req victorialogs.HitsRequest) (*victorialogs.HitsResult, error)
	SeverityCounts(ctx context.Context, filter victorialogs.LogQueryFilter, start, end time.Time) (victorialogs.LogSummaryCounts, error)
	TopStats(ctx context.Context, req victorialogs.TopStatsRequest) ([]victorialogs.StatBucket, error)
	FieldValues(ctx context.Context, req victorialogs.FieldValuesRequest) ([]victorialogs.FacetValue, error)
	Tail(ctx context.Context, req victorialogs.TailRequest, onEntry func(victorialogs.LogEntry) error) error
}

// SavedLogQueryRepository aliases the domain repository contract for RouterOption ergonomics.
type SavedLogQueryRepository = domain.SavedLogQueryRepository

type monitoringLogsDeviceLister interface {
	GetAllDevices(ctx context.Context) ([]domain.Device, error)
}

type structuredVictoriaLogsResolver interface {
	ResolveStructuredVictoriaLogsClient(ctx context.Context, datasourceID string) (*victorialogs.Client, *domain.MonitoringDatasource, error)
}

// LogQueryFilterDTO matches the REST/SSE JSON filter contract.
type LogQueryFilterDTO struct {
	DatasourceID string   `json:"datasource_id,omitempty"`
	SourceType   string   `json:"source_type,omitempty"`
	DeviceIDs    []string `json:"device_ids,omitempty"`
	AreaIDs      []string `json:"area_ids,omitempty"`
	MapID        *string  `json:"map_id,omitempty"`
	Vendors      []string `json:"vendors,omitempty"`
	Severities   []string `json:"severities,omitempty"`
	Topics       []string `json:"topics,omitempty"`
	SourceIP     string   `json:"source_ip,omitempty"`
	Search       string   `json:"search,omitempty"`
	IncludeRegex string   `json:"include_regex,omitempty"`
	ExcludeRegex string   `json:"exclude_regex,omitempty"`
}

// LogEntryDTO is the API representation of a single VictoriaLogs entry.
type LogEntryDTO struct {
	Timestamp   string            `json:"timestamp"`
	Message     string            `json:"message"`
	SourceType  string            `json:"source_type"`
	Severity    string            `json:"severity"`
	Facility    string            `json:"facility"`
	Topic       string            `json:"topic"`
	Topics      []string          `json:"topics"`
	DeviceID    string            `json:"device_id,omitempty"`
	Hostname    string            `json:"hostname"`
	Vendor      string            `json:"vendor"`
	SourceIP    string            `json:"source_ip,omitempty"`
	AppName     string            `json:"app_name,omitempty"`
	Protocol    string            `json:"protocol,omitempty"`
	StreamID    string            `json:"stream_id,omitempty"`
	ExtraFields map[string]string `json:"extra_fields,omitempty"`
}

// LogQueryRequest is the request payload for POST /api/v1/monitoring/logs/query.
type LogQueryRequest struct {
	LogQueryFilterDTO
	Start          string `json:"start,omitempty"`
	End            string `json:"end,omitempty"`
	Limit          int    `json:"limit,omitempty"`
	Direction      string `json:"direction,omitempty"`
	IncludeSummary *bool  `json:"include_summary,omitempty"`
}

// LogQueryResponse is the response payload for POST /api/v1/monitoring/logs/query.
type LogQueryResponse struct {
	Entries    []LogEntryDTO                  `json:"entries"`
	Count      int                            `json:"count"`
	HasMore    bool                           `json:"has_more"`
	Truncated  bool                           `json:"truncated"`
	DurationMS int64                          `json:"duration_ms"`
	Start      string                         `json:"start"`
	End        string                         `json:"end"`
	Summary    *victorialogs.LogSummaryCounts `json:"summary,omitempty"`
}

// LogHistogramRequest is the request payload for POST /api/v1/monitoring/logs/histogram.
type LogHistogramRequest struct {
	LogQueryFilterDTO
	Start     string `json:"start,omitempty"`
	End       string `json:"end,omitempty"`
	Step      string `json:"step,omitempty"`
	GroupBy   string `json:"group_by,omitempty"`
	MaxSeries int    `json:"max_series,omitempty"`
}

// LogHistogramSeriesDTO is one grouped histogram series.
type LogHistogramSeriesDTO struct {
	Key    string  `json:"key"`
	Label  string  `json:"label"`
	Values []int64 `json:"values"`
	Total  int64   `json:"total"`
}

// LogHistogramResponse is the response payload for POST /api/v1/monitoring/logs/histogram.
type LogHistogramResponse struct {
	Start       string                        `json:"start"`
	End         string                        `json:"end"`
	StepSeconds int64                         `json:"step_seconds"`
	GroupBy     string                        `json:"group_by"`
	Timestamps  []string                      `json:"timestamps"`
	Series      []LogHistogramSeriesDTO       `json:"series"`
	Summary     victorialogs.LogSummaryCounts `json:"summary"`
}

// LogAggregationsRequest is the request payload for POST /api/v1/monitoring/logs/aggregations.
type LogAggregationsRequest struct {
	LogQueryFilterDTO
	Start      string `json:"start,omitempty"`
	End        string `json:"end,omitempty"`
	TopLimit   int    `json:"top_limit,omitempty"`
	FacetLimit int    `json:"facet_limit,omitempty"`
}

// LogStatBucketExtra carries optional device metadata for top_devices buckets.
type LogStatBucketExtra struct {
	IP     string `json:"ip,omitempty"`
	Vendor string `json:"vendor,omitempty"`
}

// LogStatBucketDTO is one top-N aggregation bucket.
type LogStatBucketDTO struct {
	Key   string              `json:"key"`
	Label string              `json:"label"`
	Count int64               `json:"count"`
	Extra *LogStatBucketExtra `json:"extra,omitempty"`
}

// LogAggregationsFacetsDTO carries distinct facet values for filter dropdowns.
type LogAggregationsFacetsDTO struct {
	Topics     []string `json:"topics"`
	Vendors    []string `json:"vendors"`
	Severities []string `json:"severities"`
}

// LogAggregationsResponse is the response payload for POST /api/v1/monitoring/logs/aggregations.
type LogAggregationsResponse struct {
	Start      string                        `json:"start"`
	End        string                        `json:"end"`
	Summary    victorialogs.LogSummaryCounts `json:"summary"`
	TopTopics  []LogStatBucketDTO            `json:"top_topics"`
	TopDevices []LogStatBucketDTO            `json:"top_devices"`
	Severities []LogStatBucketDTO            `json:"severities"`
	Facets     LogAggregationsFacetsDTO      `json:"facets"`
}

// LogExportRequest is the request payload for POST /api/v1/monitoring/logs/export.
type LogExportRequest struct {
	LogQueryFilterDTO
	Start     string `json:"start,omitempty"`
	End       string `json:"end,omitempty"`
	Format    string `json:"format"`
	Limit     int    `json:"limit,omitempty"`
	Direction string `json:"direction,omitempty"`
}

// SavedLogQueryFiltersDTO extends LogQueryFilterDTO with optional UI preset metadata
// persisted alongside saved log queries.
type SavedLogQueryFiltersDTO struct {
	LogQueryFilterDTO
	ScopeType   string `json:"scope_type,omitempty"`
	RangePreset string `json:"range_preset,omitempty"`
	Step        string `json:"step,omitempty"`
	GroupBy     string `json:"group_by,omitempty"`
}

// SaveLogQueryRequest is the request payload for creating or updating a saved log query.
type SaveLogQueryRequest struct {
	Name        string                  `json:"name"`
	Description string                  `json:"description,omitempty"`
	Filters     SavedLogQueryFiltersDTO `json:"filters"`
	IsShared    bool                    `json:"is_shared,omitempty"`
}

// SavedLogQueriesResponse wraps saved log queries for GET /api/v1/monitoring/logs/saved-queries.
type SavedLogQueriesResponse struct {
	Items []domain.SavedLogQuery `json:"items"`
}

type tailStreamTracker struct {
	mu           sync.Mutex
	globalLimit  int
	perUserLimit int
	total        int
	byUser       map[string]int
}

func newTailStreamTracker(globalLimit, perUserLimit int) *tailStreamTracker {
	return &tailStreamTracker{
		globalLimit:  globalLimit,
		perUserLimit: perUserLimit,
		byUser:       make(map[string]int),
	}
}

func (t *tailStreamTracker) acquire(userID string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.total >= t.globalLimit || t.byUser[userID] >= t.perUserLimit {
		return false
	}
	t.total++
	t.byUser[userID]++
	return true
}

func (t *tailStreamTracker) release(userID string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.total > 0 {
		t.total--
	}
	if current := t.byUser[userID]; current <= 1 {
		delete(t.byUser, userID)
	} else {
		t.byUser[userID] = current - 1
	}
}

// MonitoringLogsHandler serves Monitoring Log Explorer, Live Tail SSE, and Saved Query routes.
type MonitoringLogsHandler struct {
	client          MonitoringLogsClient
	querySvc        structuredVictoriaLogsResolver
	savedRepo       SavedLogQueryRepository
	deviceService   monitoringLogsDeviceLister
	canvasMapRepo   domain.CanvasMapRepository
	shutdownCh      <-chan struct{}
	exportLimiter   *bridgeRateLimiter
	tailTracker     *tailStreamTracker
	heartbeatPeriod time.Duration
	now             func() time.Time
}

// SetQueryService configures the optional Milestone 3 query proxy used when a request
// targets an external VictoriaLogs datasource via datasource_id.
func (h *MonitoringLogsHandler) SetQueryService(svc *monitoringquery.Service) {
	if svc == nil {
		h.querySvc = nil
		return
	}
	h.querySvc = svc
}

// NewMonitoringLogsHandler creates a MonitoringLogsHandler.
func NewMonitoringLogsHandler(
	client MonitoringLogsClient,
	savedRepo SavedLogQueryRepository,
	deviceService monitoringLogsDeviceLister,
	canvasMapRepo domain.CanvasMapRepository,
	shutdownCh <-chan struct{},
) *MonitoringLogsHandler {
	return &MonitoringLogsHandler{
		client:          client,
		savedRepo:       savedRepo,
		deviceService:   deviceService,
		canvasMapRepo:   canvasMapRepo,
		shutdownCh:      shutdownCh,
		exportLimiter:   newBridgeRateLimiter(monitoringLogsExportRateLimit, monitoringLogsExportRateWindow, nil),
		tailTracker:     newTailStreamTracker(monitoringLogsMaxGlobalTail, monitoringLogsMaxUserTail),
		heartbeatPeriod: monitoringLogsTailHeartbeat,
		now:             time.Now,
	}
}

// HandleQuery handles POST /api/v1/monitoring/logs/query.
func (h *MonitoringLogsHandler) HandleQuery(w http.ResponseWriter, r *http.Request) {
	user, ok := requireAuthenticatedUser(w, r, "monitoring logs query")
	if !ok {
		return
	}

	var req LogQueryRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	logsClient, ok := h.resolveLogsClient(w, r, req.DatasourceID)
	if !ok {
		return
	}
	start, end, ok := h.parseTimeRange(w, req.Start, req.End)
	if !ok {
		return
	}
	limit := req.Limit
	if limit == 0 {
		limit = victorialogs.DefaultQueryLimit
	}
	if limit < 1 || limit > victorialogs.MaxQueryLimit {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("limit must be between 1 and %d", victorialogs.MaxQueryLimit))
		return
	}
	direction, ok := parseLogDirection(w, req.Direction)
	if !ok {
		return
	}
	includeSummary := true
	if req.IncludeSummary != nil {
		includeSummary = *req.IncludeSummary
	}

	filter, emptyScope, ok := h.resolveFilter(w, r, user, req.LogQueryFilterDTO)
	if !ok {
		return
	}
	if emptyScope {
		resp := LogQueryResponse{
			Entries: []LogEntryDTO{},
			Start:   start.Format(time.RFC3339),
			End:     end.Format(time.RFC3339),
		}
		if includeSummary {
			summary := emptyLogSummaryCounts()
			resp.Summary = &summary
		}
		json.NewEncoder(w).Encode(resp)
		return
	}

	result, err := logsClient.Query(r.Context(), victorialogs.QueryRequest{
		Filter:    filter,
		Start:     start,
		End:       end,
		Limit:     limit,
		Direction: direction,
	})
	if err != nil {
		writeError(w, http.StatusBadGateway, "failed to query logs", err)
		return
	}

	entries := make([]LogEntryDTO, 0, len(result.Entries))
	for _, entry := range result.Entries {
		entries = append(entries, toLogEntryDTO(entry))
	}

	resp := LogQueryResponse{
		Entries:    entries,
		Count:      len(entries),
		HasMore:    result.HasMore,
		Truncated:  result.Truncated,
		DurationMS: result.DurationMS,
		Start:      start.Format(time.RFC3339),
		End:        end.Format(time.RFC3339),
	}
	if includeSummary {
		summary, err := logsClient.SeverityCounts(r.Context(), filter, start, end)
		if err != nil {
			writeError(w, http.StatusBadGateway, "failed to query log summary", err)
			return
		}
		summary = normalizeLogSummaryCounts(summary)
		resp.Summary = &summary
	}
	json.NewEncoder(w).Encode(resp)
}

// HandleHistogram handles POST /api/v1/monitoring/logs/histogram.
func (h *MonitoringLogsHandler) HandleHistogram(w http.ResponseWriter, r *http.Request) {
	user, ok := requireAuthenticatedUser(w, r, "monitoring logs histogram")
	if !ok {
		return
	}

	var req LogHistogramRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	logsClient, ok := h.resolveLogsClient(w, r, req.DatasourceID)
	if !ok {
		return
	}
	start, end, ok := h.parseTimeRange(w, req.Start, req.End)
	if !ok {
		return
	}
	groupBy := strings.TrimSpace(req.GroupBy)
	if groupBy == "" {
		groupBy = "topic"
	}
	switch groupBy {
	case "topic", "severity", "device_id", "vendor":
	default:
		writeError(w, http.StatusBadRequest, "group_by must be one of: topic, severity, device_id, vendor")
		return
	}
	maxSeries := req.MaxSeries
	if maxSeries == 0 {
		maxSeries = monitoringLogsDefaultMaxSeries
	}
	if maxSeries < 1 || maxSeries > monitoringLogsMaxHistogramSeries {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("max_series must be between 1 and %d", monitoringLogsMaxHistogramSeries))
		return
	}
	step, err := resolveHistogramStep(req.Step, end.Sub(start))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	filter, emptyScope, ok := h.resolveFilter(w, r, user, req.LogQueryFilterDTO)
	if !ok {
		return
	}
	if emptyScope {
		json.NewEncoder(w).Encode(LogHistogramResponse{
			Start:       start.Format(time.RFC3339),
			End:         end.Format(time.RFC3339),
			StepSeconds: int64(step / time.Second),
			GroupBy:     groupBy,
			Timestamps:  []string{},
			Series:      []LogHistogramSeriesDTO{},
			Summary:     emptyLogSummaryCounts(),
		})
		return
	}

	hits, err := logsClient.Hits(r.Context(), victorialogs.HitsRequest{
		Filter:    filter,
		Start:     start,
		End:       end,
		Step:      step,
		GroupBy:   groupBy,
		MaxSeries: maxSeries,
	})
	if err != nil {
		writeError(w, http.StatusBadGateway, "failed to query log histogram", err)
		return
	}
	summary, err := logsClient.SeverityCounts(r.Context(), filter, start, end)
	if err != nil {
		writeError(w, http.StatusBadGateway, "failed to query log summary", err)
		return
	}

	var deviceMap map[string]domain.Device
	if groupBy == "device_id" {
		deviceMap = h.loadDeviceLookup(r.Context())
	}

	timestamps := make([]string, 0, len(hits.Timestamps))
	for _, ts := range hits.Timestamps {
		timestamps = append(timestamps, ts.UTC().Format(time.RFC3339))
	}
	series := make([]LogHistogramSeriesDTO, 0, len(hits.Series))
	for _, item := range hits.Series {
		label := item.Key
		if groupBy == "device_id" {
			if dev, found := deviceMap[item.Key]; found && strings.TrimSpace(dev.Hostname) != "" {
				label = dev.Hostname
			}
		}
		if label == "" {
			label = "unknown"
		}
		values := item.Values
		if values == nil {
			values = []int64{}
		}
		series = append(series, LogHistogramSeriesDTO{
			Key:    item.Key,
			Label:  label,
			Values: values,
			Total:  item.Total,
		})
	}

	json.NewEncoder(w).Encode(LogHistogramResponse{
		Start:       start.Format(time.RFC3339),
		End:         end.Format(time.RFC3339),
		StepSeconds: int64(step / time.Second),
		GroupBy:     groupBy,
		Timestamps:  timestamps,
		Series:      series,
		Summary:     normalizeLogSummaryCounts(summary),
	})
}

// HandleAggregations handles POST /api/v1/monitoring/logs/aggregations.
func (h *MonitoringLogsHandler) HandleAggregations(w http.ResponseWriter, r *http.Request) {
	user, ok := requireAuthenticatedUser(w, r, "monitoring logs aggregations")
	if !ok {
		return
	}

	var req LogAggregationsRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	logsClient, ok := h.resolveLogsClient(w, r, req.DatasourceID)
	if !ok {
		return
	}
	start, end, ok := h.parseTimeRange(w, req.Start, req.End)
	if !ok {
		return
	}
	topLimit := req.TopLimit
	if topLimit == 0 {
		topLimit = monitoringLogsDefaultTopLimit
	}
	if topLimit < 1 || topLimit > monitoringLogsMaxTopLimit {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("top_limit must be between 1 and %d", monitoringLogsMaxTopLimit))
		return
	}
	facetLimit := req.FacetLimit
	if facetLimit == 0 {
		facetLimit = monitoringLogsDefaultFacetLimit
	}
	if facetLimit < 1 || facetLimit > monitoringLogsMaxFacetLimit {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("facet_limit must be between 1 and %d", monitoringLogsMaxFacetLimit))
		return
	}

	filter, emptyScope, ok := h.resolveFilter(w, r, user, req.LogQueryFilterDTO)
	if !ok {
		return
	}
	if emptyScope {
		json.NewEncoder(w).Encode(LogAggregationsResponse{
			Start:      start.Format(time.RFC3339),
			End:        end.Format(time.RFC3339),
			Summary:    emptyLogSummaryCounts(),
			TopTopics:  []LogStatBucketDTO{},
			TopDevices: []LogStatBucketDTO{},
			Severities: []LogStatBucketDTO{},
			Facets: LogAggregationsFacetsDTO{
				Topics:     []string{},
				Vendors:    []string{},
				Severities: []string{},
			},
		})
		return
	}

	ctx := r.Context()
	summary, err := logsClient.SeverityCounts(ctx, filter, start, end)
	if err != nil {
		writeError(w, http.StatusBadGateway, "failed to query log summary", err)
		return
	}
	topTopicsRaw, err := logsClient.TopStats(ctx, victorialogs.TopStatsRequest{
		Filter: filter,
		Start:  start,
		End:    end,
		Field:  "topic",
		Limit:  topLimit,
	})
	if err != nil {
		writeError(w, http.StatusBadGateway, "failed to query top topics", err)
		return
	}
	topDevicesRaw, err := logsClient.TopStats(ctx, victorialogs.TopStatsRequest{
		Filter: filter,
		Start:  start,
		End:    end,
		Field:  "device_id",
		Limit:  topLimit,
	})
	if err != nil {
		writeError(w, http.StatusBadGateway, "failed to query top devices", err)
		return
	}
	topicFacetsRaw, err := logsClient.FieldValues(ctx, victorialogs.FieldValuesRequest{
		Filter: filter,
		Start:  start,
		End:    end,
		Field:  "topic",
		Limit:  facetLimit,
	})
	if err != nil {
		writeError(w, http.StatusBadGateway, "failed to query topic facets", err)
		return
	}
	vendorFacetsRaw, err := logsClient.FieldValues(ctx, victorialogs.FieldValuesRequest{
		Filter: filter,
		Start:  start,
		End:    end,
		Field:  "vendor",
		Limit:  facetLimit,
	})
	if err != nil {
		writeError(w, http.StatusBadGateway, "failed to query vendor facets", err)
		return
	}

	summary = normalizeLogSummaryCounts(summary)
	deviceMap := h.loadDeviceLookup(ctx)

	topTopics := make([]LogStatBucketDTO, 0, len(topTopicsRaw))
	for _, b := range topTopicsRaw {
		label := b.Key
		if label == "" {
			label = "unknown"
		}
		topTopics = append(topTopics, LogStatBucketDTO{Key: b.Key, Label: label, Count: b.Count})
	}

	topDevices := make([]LogStatBucketDTO, 0, len(topDevicesRaw))
	for _, b := range topDevicesRaw {
		label := b.Key
		var extra *LogStatBucketExtra
		if dev, found := deviceMap[b.Key]; found {
			if strings.TrimSpace(dev.Hostname) != "" {
				label = dev.Hostname
			}
			extra = &LogStatBucketExtra{IP: dev.IP, Vendor: dev.Vendor}
		}
		if label == "" {
			label = "unknown"
		}
		topDevices = append(topDevices, LogStatBucketDTO{
			Key:   b.Key,
			Label: label,
			Count: b.Count,
			Extra: extra,
		})
	}

	severityOrder := []string{
		victorialogs.SeverityCritical,
		victorialogs.SeverityError,
		victorialogs.SeverityWarning,
		victorialogs.SeverityInfo,
		victorialogs.SeverityDebug,
	}
	severities := make([]LogStatBucketDTO, 0, len(severityOrder))
	severityFacets := make([]string, 0, len(severityOrder))
	for _, sev := range severityOrder {
		count := summary.BySeverity[sev]
		severities = append(severities, LogStatBucketDTO{Key: sev, Label: sev, Count: count})
		if count > 0 {
			severityFacets = append(severityFacets, sev)
		}
	}

	json.NewEncoder(w).Encode(LogAggregationsResponse{
		Start:      start.Format(time.RFC3339),
		End:        end.Format(time.RFC3339),
		Summary:    summary,
		TopTopics:  topTopics,
		TopDevices: topDevices,
		Severities: severities,
		Facets: LogAggregationsFacetsDTO{
			Topics:     extractFacetValues(topicFacetsRaw),
			Vendors:    extractFacetValues(vendorFacetsRaw),
			Severities: severityFacets,
		},
	})
}

// HandleExport handles POST /api/v1/monitoring/logs/export.
func (h *MonitoringLogsHandler) HandleExport(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	user, ok := requireAuthenticatedUser(w, r, "monitoring logs export")
	if !ok {
		return
	}

	// BinaryDownload profile omits MaxBodySize, so enforce explicit 1 MiB body limit here.
	r.Body = http.MaxBytesReader(w, r.Body, monitoringLogsExportBodyLimit)

	var req LogExportRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	logsClient, ok := h.resolveLogsClient(w, r, req.DatasourceID)
	if !ok {
		return
	}

	format := strings.ToLower(strings.TrimSpace(req.Format))
	if format != "csv" && format != "json" {
		w.Header().Set("Content-Type", "application/json")
		writeError(w, http.StatusBadRequest, "format must be csv or json")
		return
	}
	limit := req.Limit
	if limit == 0 {
		limit = monitoringLogsDefaultExportLimit
	}
	if limit < 1 || limit > monitoringLogsMaxExportLimit {
		w.Header().Set("Content-Type", "application/json")
		writeError(w, http.StatusBadRequest, fmt.Sprintf("limit must be between 1 and %d", monitoringLogsMaxExportLimit))
		return
	}
	direction, ok := parseLogDirection(w, req.Direction)
	if !ok {
		return
	}
	start, end, ok := h.parseTimeRange(w, req.Start, req.End)
	if !ok {
		return
	}
	filter, emptyScope, ok := h.resolveFilter(w, r, user, req.LogQueryFilterDTO)
	if !ok {
		return
	}

	if !h.exportLimiter.allow(user.User.User.ID.String()) {
		w.Header().Set("Content-Type", "application/json")
		writeAuthCodeError(w, http.StatusTooManyRequests, "export_rate_limited", "export rate limit exceeded")
		return
	}

	filename := fmt.Sprintf("theia-logs-%s.%s", h.now().UTC().Format("20060102-150405"), format)
	headersWritten := false
	var csvWriter *csv.Writer

	startExport := func() {
		if headersWritten {
			return
		}
		headersWritten = true
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, sanitizeFilename(filename)))
		if format == "csv" {
			w.Header().Set("Content-Type", "text/csv; charset=utf-8")
			w.WriteHeader(http.StatusOK)
			csvWriter = csv.NewWriter(w)
			_ = csvWriter.Write([]string{
				"timestamp", "source_type", "severity", "facility", "topic", "topics",
				"hostname", "device_id", "vendor", "source_ip", "app_name", "protocol", "message",
			})
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("["))
	}

	if format == "csv" {
		if emptyScope {
			startExport()
			csvWriter.Flush()
			return
		}
		written := 0
		_, err := logsClient.StreamQuery(r.Context(), victorialogs.QueryRequest{
			Filter:    filter,
			Start:     start,
			End:       end,
			Limit:     limit,
			Direction: direction,
		}, func(entry victorialogs.LogEntry) error {
			if written >= limit {
				return nil
			}
			startExport()
			written++
			dto := toLogEntryDTO(entry)
			return csvWriter.Write([]string{
				sanitizeCSVCell(dto.Timestamp),
				sanitizeCSVCell(dto.SourceType),
				sanitizeCSVCell(dto.Severity),
				sanitizeCSVCell(dto.Facility),
				sanitizeCSVCell(dto.Topic),
				sanitizeCSVCell(strings.Join(dto.Topics, ",")),
				sanitizeCSVCell(dto.Hostname),
				sanitizeCSVCell(dto.DeviceID),
				sanitizeCSVCell(dto.Vendor),
				sanitizeCSVCell(dto.SourceIP),
				sanitizeCSVCell(dto.AppName),
				sanitizeCSVCell(dto.Protocol),
				sanitizeCSVCell(dto.Message),
			})
		})
		if err != nil {
			if !headersWritten {
				w.Header().Set("Content-Type", "application/json")
				writeError(w, http.StatusBadGateway, "failed to export logs", err)
				return
			}
			log.Printf("monitoring logs csv export stream error after %d rows: %v", written, err)
			csvWriter.Flush()
			return
		}
		startExport()
		csvWriter.Flush()
		return
	}

	if emptyScope {
		startExport()
		_, _ = w.Write([]byte("]\n"))
		return
	}
	written := 0
	_, err := logsClient.StreamQuery(r.Context(), victorialogs.QueryRequest{
		Filter:    filter,
		Start:     start,
		End:       end,
		Limit:     limit,
		Direction: direction,
	}, func(entry victorialogs.LogEntry) error {
		if written >= limit {
			return nil
		}
		encoded, err := json.Marshal(toLogEntryDTO(entry))
		if err != nil {
			return err
		}
		startExport()
		if written > 0 {
			if _, err := w.Write([]byte(",")); err != nil {
				return err
			}
		}
		written++
		_, err = w.Write(encoded)
		return err
	})
	if err != nil {
		if !headersWritten {
			w.Header().Set("Content-Type", "application/json")
			writeError(w, http.StatusBadGateway, "failed to export logs", err)
			return
		}
		log.Printf("monitoring logs json export stream error after %d rows: %v", written, err)
		return
	}
	startExport()
	_, _ = w.Write([]byte("]\n"))
}

// HandleTail handles GET /api/v1/monitoring/logs/tail as a Server-Sent Events stream.
func (h *MonitoringLogsHandler) HandleTail(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	user, ok := requireAuthenticatedUser(w, r, "monitoring logs tail")
	if !ok {
		return
	}
	logsClient, ok := h.resolveLogsClient(w, r, "")
	if !ok {
		return
	}

	flusher, ok := w.(http.Flusher)
	if !ok {
		w.Header().Set("Content-Type", "application/json")
		writeError(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}

	q := r.URL.Query()
	var mapID *string
	if rawMap := strings.TrimSpace(q.Get("map_id")); rawMap != "" {
		mapID = &rawMap
	}
	filterDTO := LogQueryFilterDTO{
		SourceType:   q.Get("source_type"),
		DeviceIDs:    splitCSVParam(q.Get("device_ids")),
		AreaIDs:      splitCSVParam(q.Get("area_ids")),
		MapID:        mapID,
		Vendors:      splitCSVParam(q.Get("vendors")),
		Severities:   splitCSVParam(q.Get("severities")),
		Topics:       splitCSVParam(q.Get("topics")),
		SourceIP:     q.Get("source_ip"),
		Search:       q.Get("search"),
		IncludeRegex: q.Get("include_regex"),
		ExcludeRegex: q.Get("exclude_regex"),
	}

	startOffset := victorialogs.DefaultTailStartOffset
	if raw := strings.TrimSpace(q.Get("start_offset")); raw != "" {
		parsed, err := time.ParseDuration(raw)
		if err != nil || parsed <= 0 || parsed > victorialogs.MaxTailStartOffset {
			w.Header().Set("Content-Type", "application/json")
			writeError(w, http.StatusBadRequest, fmt.Sprintf("start_offset must be between 1s and %s", victorialogs.MaxTailStartOffset))
			return
		}
		startOffset = parsed
	}
	refreshInterval := victorialogs.DefaultTailRefreshInterval
	if raw := strings.TrimSpace(q.Get("refresh_interval")); raw != "" {
		parsed, err := time.ParseDuration(raw)
		if err != nil || parsed < victorialogs.MinTailRefreshInterval || parsed > victorialogs.MaxTailRefreshInterval {
			w.Header().Set("Content-Type", "application/json")
			writeError(w, http.StatusBadRequest, fmt.Sprintf("refresh_interval must be between %s and %s", victorialogs.MinTailRefreshInterval, victorialogs.MaxTailRefreshInterval))
			return
		}
		refreshInterval = parsed
	}

	filter, emptyScope, ok := h.resolveFilter(w, r, user, filterDTO)
	if !ok {
		return
	}

	userID := user.User.User.ID.String()
	if !h.tailTracker.acquire(userID) {
		w.Header().Set("Content-Type", "application/json")
		writeAuthCodeError(w, http.StatusTooManyRequests, "tail_limit_exceeded", "too many concurrent live tail streams")
		return
	}
	defer h.tailTracker.release(userID)

	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache, no-transform")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	var writeMu sync.Mutex
	writeEvent := func(event string, payload any) error {
		data, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		writeMu.Lock()
		defer writeMu.Unlock()
		if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, data); err != nil {
			return err
		}
		flusher.Flush()
		return nil
	}

	if err := writeEvent("connected", map[string]string{
		"timestamp": h.now().UTC().Format(time.RFC3339Nano),
	}); err != nil {
		return
	}

	tailCtx, cancel := context.WithCancel(r.Context())
	defer cancel()

	if h.shutdownCh != nil {
		go func() {
			select {
			case <-h.shutdownCh:
				cancel()
			case <-tailCtx.Done():
			}
		}()
	}

	heartbeatDone := make(chan struct{})
	go func() {
		defer close(heartbeatDone)
		ticker := time.NewTicker(h.heartbeatPeriod)
		defer ticker.Stop()
		for {
			select {
			case <-tailCtx.Done():
				return
			case <-ticker.C:
				if err := writeEvent("heartbeat", map[string]string{
					"timestamp": h.now().UTC().Format(time.RFC3339Nano),
				}); err != nil {
					cancel()
					return
				}
			}
		}
	}()
	defer func() {
		cancel()
		<-heartbeatDone
	}()

	if emptyScope {
		<-tailCtx.Done()
		return
	}

	err := logsClient.Tail(tailCtx, victorialogs.TailRequest{
		Filter:          filter,
		StartOffset:     startOffset,
		RefreshInterval: refreshInterval,
	}, func(entry victorialogs.LogEntry) error {
		return writeEvent("log", toLogEntryDTO(entry))
	})
	if err != nil && tailCtx.Err() == nil {
		_ = writeEvent("error", map[string]string{
			"code":    "tail_stream_error",
			"message": "log tail stream interrupted",
		})
	}
}

// HandleListSavedQueries handles GET /api/v1/monitoring/logs/saved-queries.
func (h *MonitoringLogsHandler) HandleListSavedQueries(w http.ResponseWriter, r *http.Request) {
	user, ok := requireAuthenticatedUser(w, r, "list saved log queries")
	if !ok {
		return
	}
	if h.savedRepo == nil {
		writeError(w, http.StatusServiceUnavailable, "saved log queries repository not configured")
		return
	}

	items, err := h.savedRepo.ListVisible(r.Context(), user.User.User.ID.String())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to list saved log queries", err)
		return
	}
	if items == nil {
		items = []domain.SavedLogQuery{}
	}
	for i := range items {
		items[i].CanEdit = canEditSavedLogQuery(user, items[i])
	}
	json.NewEncoder(w).Encode(SavedLogQueriesResponse{Items: items})
}

// HandleCreateSavedQuery handles POST /api/v1/monitoring/logs/saved-queries.
func (h *MonitoringLogsHandler) HandleCreateSavedQuery(w http.ResponseWriter, r *http.Request) {
	user, ok := requireAuthenticatedUser(w, r, "create saved log query")
	if !ok {
		return
	}
	if h.savedRepo == nil {
		writeError(w, http.StatusServiceUnavailable, "saved log queries repository not configured")
		return
	}

	var req SaveLogQueryRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if !h.validateSaveLogQueryRequest(w, user, &req) {
		return
	}

	if req.IsShared && !canShareSavedLogQuery(user) {
		writeAuthCodeError(w, http.StatusForbidden, "permission_denied", "sharing saved log queries requires dashboards:write or datasources:manage")
		return
	}

	userID := user.User.User.ID.String()
	if !req.IsShared {
		count, err := h.savedRepo.CountPersonalByUser(r.Context(), userID)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "failed to check personal saved query count", err)
			return
		}
		if count >= monitoringLogsMaxPersonalQueries {
			writeError(w, http.StatusConflict, fmt.Sprintf("personal saved log query limit (%d) reached", monitoringLogsMaxPersonalQueries))
			return
		}
	}

	filtersJSON, err := json.Marshal(req.Filters)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid filters payload")
		return
	}

	now := h.now().UTC()
	created := &domain.SavedLogQuery{
		ID:                uuid.NewString(),
		Name:              strings.TrimSpace(req.Name),
		Description:       strings.TrimSpace(req.Description),
		FiltersJSON:       filtersJSON,
		CreatedBy:         &userID,
		CreatedByUsername: user.User.User.Username,
		IsShared:          req.IsShared,
		CanEdit:           true,
		CreatedAt:         now,
		UpdatedAt:         now,
	}
	if err := h.savedRepo.Create(r.Context(), created); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to create saved log query", err)
		return
	}

	w.WriteHeader(http.StatusCreated)
	json.NewEncoder(w).Encode(created)
}

// HandleUpdateSavedQuery handles PUT /api/v1/monitoring/logs/saved-queries/{queryID}.
func (h *MonitoringLogsHandler) HandleUpdateSavedQuery(w http.ResponseWriter, r *http.Request) {
	user, ok := requireAuthenticatedUser(w, r, "update saved log query")
	if !ok {
		return
	}
	if h.savedRepo == nil {
		writeError(w, http.StatusServiceUnavailable, "saved log queries repository not configured")
		return
	}

	queryID, ok := extractSavedLogQueryID(w, r.URL.Path)
	if !ok {
		return
	}

	existing, err := h.savedRepo.GetByID(r.Context(), queryID)
	if err != nil {
		if errors.Is(err, domain.ErrSavedLogQueryNotFound) {
			writeError(w, http.StatusNotFound, "saved log query not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to load saved log query", err)
		return
	}
	if !canEditSavedLogQuery(user, *existing) {
		writeAuthCodeError(w, http.StatusForbidden, "permission_denied", "permission denied")
		return
	}

	var req SaveLogQueryRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if !h.validateSaveLogQueryRequest(w, user, &req) {
		return
	}

	if req.IsShared && !canShareSavedLogQuery(user) {
		writeAuthCodeError(w, http.StatusForbidden, "permission_denied", "sharing saved log queries requires dashboards:write or datasources:manage")
		return
	}
	if existing.IsShared && !req.IsShared {
		if existing.CreatedBy == nil || *existing.CreatedBy != user.User.User.ID.String() {
			writeError(w, http.StatusBadRequest, "only the query owner can convert a shared query to personal")
			return
		}
		count, err := h.savedRepo.CountPersonalByUser(r.Context(), *existing.CreatedBy)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "failed to check personal saved query count", err)
			return
		}
		if count >= monitoringLogsMaxPersonalQueries {
			writeError(w, http.StatusConflict, fmt.Sprintf("personal saved log query limit (%d) reached", monitoringLogsMaxPersonalQueries))
			return
		}
	}

	filtersJSON, err := json.Marshal(req.Filters)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid filters payload")
		return
	}

	existing.Name = strings.TrimSpace(req.Name)
	existing.Description = strings.TrimSpace(req.Description)
	existing.FiltersJSON = filtersJSON
	existing.IsShared = req.IsShared
	existing.UpdatedAt = h.now().UTC()
	existing.CanEdit = canEditSavedLogQuery(user, *existing)

	if err := h.savedRepo.Update(r.Context(), existing); err != nil {
		if errors.Is(err, domain.ErrSavedLogQueryNotFound) {
			writeError(w, http.StatusNotFound, "saved log query not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to update saved log query", err)
		return
	}
	json.NewEncoder(w).Encode(existing)
}

// HandleDeleteSavedQuery handles DELETE /api/v1/monitoring/logs/saved-queries/{queryID}.
func (h *MonitoringLogsHandler) HandleDeleteSavedQuery(w http.ResponseWriter, r *http.Request) {
	user, ok := requireAuthenticatedUser(w, r, "delete saved log query")
	if !ok {
		return
	}
	if h.savedRepo == nil {
		writeError(w, http.StatusServiceUnavailable, "saved log queries repository not configured")
		return
	}

	queryID, ok := extractSavedLogQueryID(w, r.URL.Path)
	if !ok {
		return
	}

	existing, err := h.savedRepo.GetByID(r.Context(), queryID)
	if err != nil {
		if errors.Is(err, domain.ErrSavedLogQueryNotFound) {
			writeError(w, http.StatusNotFound, "saved log query not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to load saved log query", err)
		return
	}
	if !canEditSavedLogQuery(user, *existing) {
		writeAuthCodeError(w, http.StatusForbidden, "permission_denied", "permission denied")
		return
	}

	if err := h.savedRepo.Delete(r.Context(), queryID); err != nil {
		if errors.Is(err, domain.ErrSavedLogQueryNotFound) {
			writeError(w, http.StatusNotFound, "saved log query not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to delete saved log query", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *MonitoringLogsHandler) resolveLogsClient(
	w http.ResponseWriter,
	r *http.Request,
	bodyDatasourceID string,
) (MonitoringLogsClient, bool) {
	dsID := strings.TrimSpace(r.URL.Query().Get("datasource_id"))
	if dsID == "" {
		dsID = strings.TrimSpace(bodyDatasourceID)
	}
	if strings.EqualFold(dsID, domain.SystemDatasourceUIDVictoriaLogs) {
		if !h.requireConfigured(w) {
			return nil, false
		}
		return h.client, true
	}

	if dsID == "" {
		if h.querySvc == nil {
			if !h.requireConfigured(w) {
				return nil, false
			}
			return h.client, true
		}

		vlClient, ds, err := h.querySvc.ResolveStructuredVictoriaLogsClient(r.Context(), "")
		if ds != nil && ds.Type == domain.DatasourceTypeLoki {
			writeMonitoringCodeError(
				w,
				http.StatusBadRequest,
				"loki_use_raw_query",
				"Loki datasources do not support structured VictoriaLogs endpoints; use POST /api/v1/monitoring/query/logs",
			)
			return nil, false
		}
		if ds != nil && ds.IsSystem {
			if h.client != nil && h.client.Configured() {
				return h.client, true
			}
			if err == nil && vlClient != nil && vlClient.Configured() {
				return vlClient, true
			}
			if !h.requireConfigured(w) {
				return nil, false
			}
			return h.client, true
		}
		if err != nil {
			if errors.Is(err, monitoringquery.ErrDatasourceNotConfigured) {
				if h.client != nil && h.client.Configured() {
					return h.client, true
				}
				if !h.requireConfigured(w) {
					return nil, false
				}
				return h.client, true
			}
			writeMonitoringQueryError(w, err)
			return nil, false
		}
		if vlClient == nil || !vlClient.Configured() {
			if !h.requireConfigured(w) {
				return nil, false
			}
			return h.client, true
		}
		return vlClient, true
	}

	if h.querySvc == nil {
		writeDatasourceNotConfigured(w)
		return nil, false
	}

	vlClient, ds, err := h.querySvc.ResolveStructuredVictoriaLogsClient(r.Context(), dsID)
	if ds != nil && ds.Type == domain.DatasourceTypeLoki {
		writeMonitoringCodeError(
			w,
			http.StatusBadRequest,
			"loki_use_raw_query",
			"Loki datasources do not support structured VictoriaLogs endpoints; use POST /api/v1/monitoring/query/logs",
		)
		return nil, false
	}
	if err != nil {
		writeMonitoringQueryError(w, err)
		return nil, false
	}
	if vlClient == nil || !vlClient.Configured() {
		writeDatasourceNotConfigured(w)
		return nil, false
	}
	return vlClient, true
}

func (h *MonitoringLogsHandler) requireConfigured(w http.ResponseWriter) bool {
	if h.client != nil && h.client.Configured() {
		return true
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusServiceUnavailable)
	json.NewEncoder(w).Encode(map[string]any{
		"error":      "VictoriaLogs is not configured",
		"code":       "victorialogs_not_configured",
		"configured": false,
	})
	return false
}

func (h *MonitoringLogsHandler) parseTimeRange(w http.ResponseWriter, startRaw, endRaw string) (time.Time, time.Time, bool) {
	now := h.now().UTC()
	end := now
	if trimmed := strings.TrimSpace(endRaw); trimmed != "" {
		parsed, err := time.Parse(time.RFC3339Nano, trimmed)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid end timestamp (expected RFC3339)")
			return time.Time{}, time.Time{}, false
		}
		end = parsed.UTC()
	}
	start := end.Add(-monitoringLogsDefaultRange)
	if trimmed := strings.TrimSpace(startRaw); trimmed != "" {
		parsed, err := time.Parse(time.RFC3339Nano, trimmed)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid start timestamp (expected RFC3339)")
			return time.Time{}, time.Time{}, false
		}
		start = parsed.UTC()
	}
	if !start.Before(end) {
		writeError(w, http.StatusBadRequest, "start must be before end")
		return time.Time{}, time.Time{}, false
	}
	if end.Sub(start) > monitoringLogsMaxRange {
		writeError(w, http.StatusBadRequest, "time range cannot exceed 90 days")
		return time.Time{}, time.Time{}, false
	}
	return start, end, true
}

func (h *MonitoringLogsHandler) resolveFilter(
	w http.ResponseWriter,
	r *http.Request,
	user *service.AuthenticatedUser,
	dto LogQueryFilterDTO,
) (victorialogs.LogQueryFilter, bool, bool) {
	sourceTypes, ok := resolveSourceTypes(w, user, dto.SourceType)
	if !ok {
		return victorialogs.LogQueryFilter{}, false, false
	}

	vendors, ok := validateVendors(w, dto.Vendors)
	if !ok {
		return victorialogs.LogQueryFilter{}, false, false
	}
	severities, ok := validateSeverities(w, dto.Severities)
	if !ok {
		return victorialogs.LogQueryFilter{}, false, false
	}
	topics, ok := validateTopics(w, dto.Topics)
	if !ok {
		return victorialogs.LogQueryFilter{}, false, false
	}

	sourceIP := strings.TrimSpace(dto.SourceIP)
	if sourceIP != "" {
		addr, err := netip.ParseAddr(sourceIP)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid source_ip")
			return victorialogs.LogQueryFilter{}, false, false
		}
		sourceIP = addr.Unmap().String()
	}

	search := strings.TrimSpace(dto.Search)
	if utf8.RuneCountInString(search) > monitoringLogsMaxSearchRunes {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("search cannot exceed %d characters", monitoringLogsMaxSearchRunes))
		return victorialogs.LogQueryFilter{}, false, false
	}

	includeRegex := strings.TrimSpace(dto.IncludeRegex)
	if includeRegex != "" {
		if len(includeRegex) > monitoringLogsMaxRegexLen {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("include_regex cannot exceed %d bytes", monitoringLogsMaxRegexLen))
			return victorialogs.LogQueryFilter{}, false, false
		}
		if _, err := regexp.Compile("(?i:" + includeRegex + ")"); err != nil {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("invalid include_regex: %v", err))
			return victorialogs.LogQueryFilter{}, false, false
		}
	}

	excludeRegex := strings.TrimSpace(dto.ExcludeRegex)
	if excludeRegex != "" {
		if len(excludeRegex) > monitoringLogsMaxRegexLen {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("exclude_regex cannot exceed %d bytes", monitoringLogsMaxRegexLen))
			return victorialogs.LogQueryFilter{}, false, false
		}
		if _, err := regexp.Compile("(?i:" + excludeRegex + ")"); err != nil {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("invalid exclude_regex: %v", err))
			return victorialogs.LogQueryFilter{}, false, false
		}
	}

	deviceIDs, emptyScope, ok := h.resolveDeviceScope(w, r.Context(), dto)
	if !ok {
		return victorialogs.LogQueryFilter{}, false, false
	}

	return victorialogs.LogQueryFilter{
		SourceTypes:  sourceTypes,
		DeviceIDs:    deviceIDs,
		Vendors:      vendors,
		Severities:   severities,
		Topics:       topics,
		SourceIP:     sourceIP,
		Search:       search,
		IncludeRegex: includeRegex,
		ExcludeRegex: excludeRegex,
	}, emptyScope, true
}

// resolveDeviceScope intersects map_id, area_ids, and device_ids selectors.
// When any scope selector is provided and the intersection is empty, emptyScope=true
// tells callers to short-circuit with an empty result instead of querying the full fleet.
func (h *MonitoringLogsHandler) resolveDeviceScope(
	w http.ResponseWriter,
	ctx context.Context,
	dto LogQueryFilterDTO,
) ([]string, bool, bool) {
	var sets []map[string]struct{}

	if dto.MapID != nil && strings.TrimSpace(*dto.MapID) != "" {
		mapID, err := uuid.Parse(strings.TrimSpace(*dto.MapID))
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid map_id")
			return nil, false, false
		}
		if h.canvasMapRepo == nil {
			writeError(w, http.StatusServiceUnavailable, "canvas map repository not configured")
			return nil, false, false
		}
		membership, err := h.canvasMapRepo.GetMembership(mapID)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) || isCanvasMapNotFoundError(err) {
				writeError(w, http.StatusNotFound, "canvas map not found")
				return nil, false, false
			}
			writeError(w, http.StatusInternalServerError, "failed to load canvas map membership", err)
			return nil, false, false
		}
		mapSet := make(map[string]struct{}, len(membership.Devices))
		for _, member := range membership.Devices {
			if member.Role == domain.CanvasMapDeviceRoleBase {
				mapSet[member.DeviceID.String()] = struct{}{}
			}
		}
		sets = append(sets, mapSet)
	}

	if len(dto.AreaIDs) > 0 {
		areaSet := make(map[uuid.UUID]struct{}, len(dto.AreaIDs))
		for _, raw := range dto.AreaIDs {
			parsed, err := uuid.Parse(strings.TrimSpace(raw))
			if err != nil {
				writeError(w, http.StatusBadRequest, "invalid area_id")
				return nil, false, false
			}
			areaSet[parsed] = struct{}{}
		}
		if h.deviceService == nil {
			writeError(w, http.StatusServiceUnavailable, "device service not configured")
			return nil, false, false
		}
		devices, err := h.deviceService.GetAllDevices(ctx)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "failed to resolve area devices", err)
			return nil, false, false
		}
		matched := make(map[string]struct{})
		for _, dev := range devices {
			for _, devArea := range dev.AreaIDs {
				if _, ok := areaSet[devArea]; ok {
					matched[dev.ID.String()] = struct{}{}
					break
				}
			}
		}
		sets = append(sets, matched)
	}

	if len(dto.DeviceIDs) > 0 {
		if len(dto.DeviceIDs) > monitoringLogsMaxDeviceIDs {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("device_ids cannot exceed %d entries", monitoringLogsMaxDeviceIDs))
			return nil, false, false
		}
		devSet := make(map[string]struct{}, len(dto.DeviceIDs))
		for _, raw := range dto.DeviceIDs {
			parsed, err := uuid.Parse(strings.TrimSpace(raw))
			if err != nil {
				writeError(w, http.StatusBadRequest, "invalid device_id")
				return nil, false, false
			}
			devSet[parsed.String()] = struct{}{}
		}
		sets = append(sets, devSet)
	}

	if len(sets) == 0 {
		return nil, false, true
	}

	intersection := make(map[string]struct{}, len(sets[0]))
	for id := range sets[0] {
		intersection[id] = struct{}{}
	}
	for _, next := range sets[1:] {
		for id := range intersection {
			if _, ok := next[id]; !ok {
				delete(intersection, id)
			}
		}
	}

	if len(intersection) == 0 {
		return nil, true, true
	}
	if len(intersection) > monitoringLogsMaxDeviceIDs {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("resolved device scope exceeds %d devices", monitoringLogsMaxDeviceIDs))
		return nil, false, false
	}

	ids := make([]string, 0, len(intersection))
	for id := range intersection {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids, false, true
}

func (h *MonitoringLogsHandler) validateSaveLogQueryRequest(
	w http.ResponseWriter,
	user *service.AuthenticatedUser,
	req *SaveLogQueryRequest,
) bool {
	name := strings.TrimSpace(req.Name)
	if name == "" {
		writeError(w, http.StatusBadRequest, "name is required")
		return false
	}
	if utf8.RuneCountInString(name) > monitoringLogsSavedNameMaxRunes {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("name must be %d characters or fewer", monitoringLogsSavedNameMaxRunes))
		return false
	}
	if utf8.RuneCountInString(strings.TrimSpace(req.Description)) > monitoringLogsSavedDescMaxRunes {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("description must be %d characters or fewer", monitoringLogsSavedDescMaxRunes))
		return false
	}
	if _, ok := resolveSourceTypes(w, user, req.Filters.SourceType); !ok {
		return false
	}
	if _, ok := validateVendors(w, req.Filters.Vendors); !ok {
		return false
	}
	if _, ok := validateSeverities(w, req.Filters.Severities); !ok {
		return false
	}
	if _, ok := validateTopics(w, req.Filters.Topics); !ok {
		return false
	}
	if ip := strings.TrimSpace(req.Filters.SourceIP); ip != "" {
		if _, err := netip.ParseAddr(ip); err != nil {
			writeError(w, http.StatusBadRequest, "invalid source_ip")
			return false
		}
	}
	if utf8.RuneCountInString(strings.TrimSpace(req.Filters.Search)) > monitoringLogsMaxSearchRunes {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("search cannot exceed %d characters", monitoringLogsMaxSearchRunes))
		return false
	}
	for _, field := range []struct {
		name  string
		value string
	}{
		{"include_regex", strings.TrimSpace(req.Filters.IncludeRegex)},
		{"exclude_regex", strings.TrimSpace(req.Filters.ExcludeRegex)},
	} {
		if field.value == "" {
			continue
		}
		if len(field.value) > monitoringLogsMaxRegexLen {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("%s cannot exceed %d bytes", field.name, monitoringLogsMaxRegexLen))
			return false
		}
		if _, err := regexp.Compile("(?i:" + field.value + ")"); err != nil {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("invalid %s: %v", field.name, err))
			return false
		}
	}
	if req.Filters.MapID != nil && strings.TrimSpace(*req.Filters.MapID) != "" {
		if _, err := uuid.Parse(strings.TrimSpace(*req.Filters.MapID)); err != nil {
			writeError(w, http.StatusBadRequest, "invalid map_id")
			return false
		}
	}
	for _, id := range req.Filters.AreaIDs {
		if _, err := uuid.Parse(strings.TrimSpace(id)); err != nil {
			writeError(w, http.StatusBadRequest, "invalid area_id")
			return false
		}
	}
	if len(req.Filters.DeviceIDs) > monitoringLogsMaxDeviceIDs {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("device_ids cannot exceed %d entries", monitoringLogsMaxDeviceIDs))
		return false
	}
	for _, id := range req.Filters.DeviceIDs {
		if _, err := uuid.Parse(strings.TrimSpace(id)); err != nil {
			writeError(w, http.StatusBadRequest, "invalid device_id")
			return false
		}
	}
	if scopeType := strings.ToLower(strings.TrimSpace(req.Filters.ScopeType)); scopeType != "" {
		switch scopeType {
		case "fleet", "devices", "areas", "map", "vendor":
			req.Filters.ScopeType = scopeType
		default:
			writeError(w, http.StatusBadRequest, "scope_type must be one of: fleet, devices, areas, map, vendor")
			return false
		}
	} else {
		req.Filters.ScopeType = ""
	}
	if rangePreset := strings.ToLower(strings.TrimSpace(req.Filters.RangePreset)); rangePreset != "" {
		switch rangePreset {
		case "15m", "1h", "6h", "24h", "7d", "30d", "90d", "custom":
			req.Filters.RangePreset = rangePreset
		default:
			writeError(w, http.StatusBadRequest, "range_preset must be one of: 15m, 1h, 6h, 24h, 7d, 30d, 90d, custom")
			return false
		}
	} else {
		req.Filters.RangePreset = ""
	}
	if step := strings.ToLower(strings.TrimSpace(req.Filters.Step)); step != "" {
		if _, err := resolveHistogramStep(step, time.Hour); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return false
		}
		req.Filters.Step = step
	} else {
		req.Filters.Step = ""
	}
	if groupBy := strings.ToLower(strings.TrimSpace(req.Filters.GroupBy)); groupBy != "" {
		switch groupBy {
		case "topic", "severity", "device_id", "vendor":
			req.Filters.GroupBy = groupBy
		default:
			writeError(w, http.StatusBadRequest, "group_by must be one of: topic, severity, device_id, vendor")
			return false
		}
	} else {
		req.Filters.GroupBy = ""
	}
	return true
}

func (h *MonitoringLogsHandler) loadDeviceLookup(ctx context.Context) map[string]domain.Device {
	if h.deviceService == nil {
		return nil
	}
	devices, err := h.deviceService.GetAllDevices(ctx)
	if err != nil {
		return nil
	}
	lookup := make(map[string]domain.Device, len(devices))
	for _, dev := range devices {
		lookup[dev.ID.String()] = dev
	}
	return lookup
}

func resolveSourceTypes(w http.ResponseWriter, user *service.AuthenticatedUser, raw string) ([]string, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", victorialogs.SourceTypeSyslog:
		return []string{victorialogs.SourceTypeSyslog}, true
	case victorialogs.SourceTypeTheiaBackend:
		if !user.User.HasPermission(domain.PermissionMonitoringSystemRead) {
			writeAuthCodeError(w, http.StatusForbidden, "permission_denied", "reading backend logs requires monitoring:system:read")
			return nil, false
		}
		return []string{victorialogs.SourceTypeTheiaBackend}, true
	case "all":
		if !user.User.HasPermission(domain.PermissionMonitoringSystemRead) {
			writeAuthCodeError(w, http.StatusForbidden, "permission_denied", "reading all log sources requires monitoring:system:read")
			return nil, false
		}
		return []string{victorialogs.SourceTypeSyslog, victorialogs.SourceTypeTheiaBackend}, true
	default:
		writeError(w, http.StatusBadRequest, "source_type must be one of: syslog, theia_backend, all")
		return nil, false
	}
}

func validateVendors(w http.ResponseWriter, raw []string) ([]string, bool) {
	if len(raw) > monitoringLogsMaxFilterItems {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("vendors cannot exceed %d items", monitoringLogsMaxFilterItems))
		return nil, false
	}
	out := make([]string, 0, len(raw))
	seen := make(map[string]struct{}, len(raw))
	for _, item := range raw {
		v := strings.ToLower(strings.TrimSpace(item))
		if v == "" {
			continue
		}
		if len(v) > monitoringLogsMaxFilterItemLen {
			writeError(w, http.StatusBadRequest, "vendor filter value too long")
			return nil, false
		}
		if _, ok := seen[v]; !ok {
			seen[v] = struct{}{}
			out = append(out, v)
		}
	}
	return out, true
}

func validateSeverities(w http.ResponseWriter, raw []string) ([]string, bool) {
	out := make([]string, 0, len(raw))
	seen := make(map[string]struct{}, len(raw))
	for _, item := range raw {
		s := strings.ToLower(strings.TrimSpace(item))
		if s == "" {
			continue
		}
		if !validLogSeverities[s] {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("invalid severity %q", item))
			return nil, false
		}
		if _, ok := seen[s]; !ok {
			seen[s] = struct{}{}
			out = append(out, s)
		}
	}
	return out, true
}

func validateTopics(w http.ResponseWriter, raw []string) ([]string, bool) {
	if len(raw) > monitoringLogsMaxFilterItems {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("topics cannot exceed %d items", monitoringLogsMaxFilterItems))
		return nil, false
	}
	out := make([]string, 0, len(raw))
	seen := make(map[string]struct{}, len(raw))
	for _, item := range raw {
		t := strings.ToLower(strings.TrimSpace(item))
		if t == "" {
			continue
		}
		if len(t) > monitoringLogsMaxFilterItemLen || !validLogTopicPattern.MatchString(t) {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("invalid topic %q", item))
			return nil, false
		}
		if _, ok := seen[t]; !ok {
			seen[t] = struct{}{}
			out = append(out, t)
		}
	}
	return out, true
}

func parseLogDirection(w http.ResponseWriter, raw string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "desc":
		return "desc", true
	case "asc":
		return "asc", true
	default:
		writeError(w, http.StatusBadRequest, "direction must be asc or desc")
		return "", false
	}
}

func resolveHistogramStep(raw string, window time.Duration) (time.Duration, error) {
	trimmed := strings.ToLower(strings.TrimSpace(raw))
	var step time.Duration
	if trimmed == "" || trimmed == "auto" {
		target := window / 60
		step = histogramStepLadder[len(histogramStepLadder)-1]
		for _, candidate := range histogramStepLadder {
			if candidate >= target {
				step = candidate
				break
			}
		}
	} else {
		var err error
		if trimmed == "1d" {
			step = 24 * time.Hour
		} else {
			step, err = time.ParseDuration(trimmed)
		}
		if err != nil || step < 10*time.Second || step > 24*time.Hour {
			return 0, errors.New("step must be 'auto' or a duration between 10s and 24h")
		}
	}
	// Clamp step upward so the histogram never exceeds 1000 buckets.
	minStep := window / monitoringLogsMaxHistogramBuckets
	if step < minStep {
		for _, candidate := range histogramStepLadder {
			if candidate >= minStep {
				step = candidate
				break
			}
		}
		if step < minStep {
			step = minStep
		}
	}
	return step, nil
}

func canShareSavedLogQuery(user *service.AuthenticatedUser) bool {
	return user.User.HasPermission(domain.PermissionDashboardsWrite) ||
		user.User.HasPermission(domain.PermissionDatasourcesManage)
}

func canEditSavedLogQuery(user *service.AuthenticatedUser, query domain.SavedLogQuery) bool {
	if user.User.HasPermission(domain.PermissionDatasourcesManage) {
		return true
	}
	if query.IsShared {
		return user.User.HasPermission(domain.PermissionDashboardsWrite)
	}
	return query.CreatedBy != nil && *query.CreatedBy == user.User.User.ID.String()
}

func extractSavedLogQueryID(w http.ResponseWriter, path string) (string, bool) {
	const prefix = "/api/v1/monitoring/logs/saved-queries/"
	id := strings.TrimSpace(strings.TrimPrefix(path, prefix))
	if id == "" || strings.Contains(id, "/") {
		writeError(w, http.StatusNotFound, "saved log query not found")
		return "", false
	}
	return id, true
}

func toLogEntryDTO(entry victorialogs.LogEntry) LogEntryDTO {
	ts := ""
	if !entry.Timestamp.IsZero() {
		ts = entry.Timestamp.UTC().Format(time.RFC3339Nano)
	}
	topics := entry.TopicsList()
	if topics == nil {
		topics = []string{}
	}
	return LogEntryDTO{
		Timestamp:   ts,
		Message:     entry.Message,
		SourceType:  entry.SourceType,
		Severity:    entry.Severity,
		Facility:    entry.Facility,
		Topic:       entry.Topic,
		Topics:      topics,
		DeviceID:    entry.DeviceID,
		Hostname:    entry.Hostname,
		Vendor:      entry.Vendor,
		SourceIP:    entry.SourceIP,
		AppName:     entry.AppName,
		Protocol:    entry.Protocol,
		StreamID:    entry.StreamID,
		ExtraFields: entry.ExtraFields,
	}
}

func emptyLogSummaryCounts() victorialogs.LogSummaryCounts {
	return victorialogs.LogSummaryCounts{
		BySeverity: map[string]int64{
			victorialogs.SeverityCritical: 0,
			victorialogs.SeverityError:    0,
			victorialogs.SeverityWarning:  0,
			victorialogs.SeverityInfo:     0,
			victorialogs.SeverityDebug:    0,
		},
	}
}

func normalizeLogSummaryCounts(in victorialogs.LogSummaryCounts) victorialogs.LogSummaryCounts {
	out := emptyLogSummaryCounts()
	out.Filtered = in.Filtered
	out.CriticalError = in.CriticalError
	out.Warning = in.Warning
	for k, v := range in.BySeverity {
		out.BySeverity[k] = v
	}
	return out
}

func extractFacetValues(items []victorialogs.FacetValue) []string {
	out := make([]string, 0, len(items))
	for _, item := range items {
		if trimmed := strings.TrimSpace(item.Value); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func splitCSVParam(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

// sanitizeCSVCell neutralizes spreadsheet formula injection (CSV/DDE) by prefixing
// values that begin with formula trigger characters or whitespace-padded triggers.
func sanitizeCSVCell(value string) string {
	if value == "" {
		return ""
	}
	switch value[0] {
	case '=', '+', '-', '@', '\t', '\r', '\n':
		return "'" + value
	}
	trimmed := strings.TrimLeft(value, " \t\r\n")
	if len(trimmed) > 0 {
		switch trimmed[0] {
		case '=', '+', '-', '@':
			return "'" + value
		}
	}
	return value
}
