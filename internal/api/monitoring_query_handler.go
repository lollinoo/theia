package api

// This file defines HTTP handlers for the Milestone 3 unified monitoring query proxy
// endpoints (instant, range, labels, label-values, series, and raw logs).

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/lollinoo/theia/internal/domain"
	"github.com/lollinoo/theia/internal/monitoringquery"
	"github.com/lollinoo/theia/internal/security"
	"github.com/lollinoo/theia/internal/service"
)

const monitoringQueryDefaultRange = 1 * time.Hour

// monitoringQueryExecutor is the narrow query-proxy contract required by query HTTP handlers.
type monitoringQueryExecutor interface {
	InstantQuery(ctx context.Context, req monitoringquery.InstantQueryRequest) (*monitoringquery.InstantQueryResult, error)
	RangeQuery(ctx context.Context, req monitoringquery.RangeQueryRequest) (*monitoringquery.RangeQueryResult, error)
	Labels(ctx context.Context, req monitoringquery.LabelsRequest) (*monitoringquery.LabelsResult, error)
	LabelValues(ctx context.Context, req monitoringquery.LabelValuesRequest) (*monitoringquery.LabelValuesResult, error)
	Series(ctx context.Context, req monitoringquery.SeriesRequest) (*monitoringquery.SeriesResult, error)
	QueryRawLogs(ctx context.Context, req monitoringquery.RawLogsQueryRequest) (*monitoringquery.RawLogsQueryResult, error)
}

type instantQueryHTTPRequest struct {
	DatasourceID   string `json:"datasource_id,omitempty"`
	Query          string `json:"query"`
	Time           string `json:"time,omitempty"`
	TimeoutSeconds int    `json:"timeout_seconds,omitempty"`
}

type rangeQueryHTTPRequest struct {
	DatasourceID   string `json:"datasource_id,omitempty"`
	Query          string `json:"query"`
	Start          string `json:"start,omitempty"`
	End            string `json:"end,omitempty"`
	Step           string `json:"step,omitempty"`
	MaxDataPoints  int    `json:"max_data_points,omitempty"`
	TimeoutSeconds int    `json:"timeout_seconds,omitempty"`
}

type labelsHTTPRequest struct {
	DatasourceID string                `json:"datasource_id,omitempty"`
	Kind         domain.DatasourceKind `json:"kind,omitempty"`
	Match        []string              `json:"match,omitempty"`
	Start        string                `json:"start,omitempty"`
	End          string                `json:"end,omitempty"`
}

type labelValuesHTTPRequest struct {
	DatasourceID string                `json:"datasource_id,omitempty"`
	Kind         domain.DatasourceKind `json:"kind,omitempty"`
	Label        string                `json:"label"`
	Match        []string              `json:"match,omitempty"`
	Start        string                `json:"start,omitempty"`
	End          string                `json:"end,omitempty"`
	Limit        int                   `json:"limit,omitempty"`
}

type seriesHTTPRequest struct {
	DatasourceID string   `json:"datasource_id,omitempty"`
	Match        []string `json:"match"`
	Start        string   `json:"start,omitempty"`
	End          string   `json:"end,omitempty"`
	Limit        int      `json:"limit,omitempty"`
}

type rawLogsHTTPRequest struct {
	DatasourceID   string `json:"datasource_id,omitempty"`
	Query          string `json:"query"`
	Start          string `json:"start,omitempty"`
	End            string `json:"end,omitempty"`
	Limit          int    `json:"limit,omitempty"`
	Direction      string `json:"direction,omitempty"`
	TimeoutSeconds int    `json:"timeout_seconds,omitempty"`
}

// MonitoringQueryHandler serves unified PromQL/MetricsQL/LogQL/LogsQL proxy routes.
type MonitoringQueryHandler struct {
	querySvc monitoringQueryExecutor
	repo     domain.MonitoringDatasourceRepository
	now      func() time.Time
}

// NewMonitoringQueryHandler creates a MonitoringQueryHandler.
func NewMonitoringQueryHandler(
	querySvc *monitoringquery.Service,
	repo domain.MonitoringDatasourceRepository,
) *MonitoringQueryHandler {
	var executor monitoringQueryExecutor
	if querySvc != nil {
		executor = querySvc
	}
	return &MonitoringQueryHandler{
		querySvc: executor,
		repo:     repo,
		now:      time.Now,
	}
}

// HandleInstantQuery handles POST /api/v1/monitoring/query/instant.
func (h *MonitoringQueryHandler) HandleInstantQuery(w http.ResponseWriter, r *http.Request) {
	if h.querySvc == nil {
		writeDatasourceNotConfigured(w)
		return
	}

	var req instantQueryHTTPRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if strings.TrimSpace(req.Query) == "" {
		writeMonitoringCodeError(w, http.StatusBadRequest, "invalid_query", "query is required")
		return
	}

	evalTime, ok := parseOptionalRFC3339(w, req.Time, "time")
	if !ok {
		return
	}

	result, err := h.querySvc.InstantQuery(r.Context(), monitoringquery.InstantQueryRequest{
		DatasourceID:   strings.TrimSpace(req.DatasourceID),
		Query:          req.Query,
		Time:           evalTime,
		TimeoutSeconds: req.TimeoutSeconds,
	})
	if err != nil {
		writeMonitoringQueryError(w, err)
		return
	}
	json.NewEncoder(w).Encode(result)
}

// HandleRangeQuery handles POST /api/v1/monitoring/query/range.
func (h *MonitoringQueryHandler) HandleRangeQuery(w http.ResponseWriter, r *http.Request) {
	if h.querySvc == nil {
		writeDatasourceNotConfigured(w)
		return
	}

	var req rangeQueryHTTPRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if strings.TrimSpace(req.Query) == "" {
		writeMonitoringCodeError(w, http.StatusBadRequest, "invalid_query", "query is required")
		return
	}

	start, end, ok := h.parseQueryRange(w, req.Start, req.End)
	if !ok {
		return
	}

	step, err := monitoringquery.ParseStepParam(req.Step)
	if err != nil {
		writeMonitoringCodeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}

	result, err := h.querySvc.RangeQuery(r.Context(), monitoringquery.RangeQueryRequest{
		DatasourceID:   strings.TrimSpace(req.DatasourceID),
		Query:          req.Query,
		Start:          start,
		End:            end,
		Step:           step,
		MaxDataPoints:  req.MaxDataPoints,
		TimeoutSeconds: req.TimeoutSeconds,
	})
	if err != nil {
		writeMonitoringQueryError(w, err)
		return
	}
	json.NewEncoder(w).Encode(result)
}

// HandleLabels handles POST /api/v1/monitoring/query/labels.
func (h *MonitoringQueryHandler) HandleLabels(w http.ResponseWriter, r *http.Request) {
	user, ok := requireAuthenticatedUser(w, r, "monitoring query labels")
	if !ok {
		return
	}
	if h.querySvc == nil {
		writeDatasourceNotConfigured(w)
		return
	}

	var req labelsHTTPRequest
	if !decodeJSON(w, r, &req) {
		return
	}

	start, end, ok := parseOptionalRange(w, req.Start, req.End)
	if !ok {
		return
	}

	kind, ok := h.resolveKindAndEnforcePermission(w, r, user, req.DatasourceID, req.Kind)
	if !ok {
		return
	}

	result, err := h.querySvc.Labels(r.Context(), monitoringquery.LabelsRequest{
		DatasourceID:    strings.TrimSpace(req.DatasourceID),
		Kind:            kind,
		Match:           req.Match,
		Start:           start,
		End:             end,
		AllowSystemLogs: user.User.HasPermission(domain.PermissionMonitoringSystemRead),
	})
	if err != nil {
		writeMonitoringQueryError(w, err)
		return
	}
	json.NewEncoder(w).Encode(result)
}

// HandleLabelValues handles POST /api/v1/monitoring/query/label-values.
func (h *MonitoringQueryHandler) HandleLabelValues(w http.ResponseWriter, r *http.Request) {
	user, ok := requireAuthenticatedUser(w, r, "monitoring query label-values")
	if !ok {
		return
	}
	if h.querySvc == nil {
		writeDatasourceNotConfigured(w)
		return
	}

	var req labelValuesHTTPRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if strings.TrimSpace(req.Label) == "" {
		writeMonitoringCodeError(w, http.StatusBadRequest, "invalid_request", "label is required")
		return
	}

	start, end, ok := parseOptionalRange(w, req.Start, req.End)
	if !ok {
		return
	}

	kind, ok := h.resolveKindAndEnforcePermission(w, r, user, req.DatasourceID, req.Kind)
	if !ok {
		return
	}

	result, err := h.querySvc.LabelValues(r.Context(), monitoringquery.LabelValuesRequest{
		DatasourceID:    strings.TrimSpace(req.DatasourceID),
		Kind:            kind,
		Label:           strings.TrimSpace(req.Label),
		Match:           req.Match,
		Start:           start,
		End:             end,
		Limit:           req.Limit,
		AllowSystemLogs: user.User.HasPermission(domain.PermissionMonitoringSystemRead),
	})
	if err != nil {
		writeMonitoringQueryError(w, err)
		return
	}
	json.NewEncoder(w).Encode(result)
}

// HandleSeries handles POST /api/v1/monitoring/query/series.
func (h *MonitoringQueryHandler) HandleSeries(w http.ResponseWriter, r *http.Request) {
	if h.querySvc == nil {
		writeDatasourceNotConfigured(w)
		return
	}

	var req seriesHTTPRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if len(req.Match) == 0 {
		writeMonitoringCodeError(w, http.StatusBadRequest, "invalid_query", "match[] selector is required")
		return
	}

	start, end, ok := parseOptionalRange(w, req.Start, req.End)
	if !ok {
		return
	}

	result, err := h.querySvc.Series(r.Context(), monitoringquery.SeriesRequest{
		DatasourceID: strings.TrimSpace(req.DatasourceID),
		Match:        req.Match,
		Start:        start,
		End:          end,
		Limit:        req.Limit,
	})
	if err != nil {
		writeMonitoringQueryError(w, err)
		return
	}
	json.NewEncoder(w).Encode(result)
}

// HandleRawLogs handles POST /api/v1/monitoring/query/logs.
func (h *MonitoringQueryHandler) HandleRawLogs(w http.ResponseWriter, r *http.Request) {
	user, ok := requireAuthenticatedUser(w, r, "monitoring query logs")
	if !ok {
		return
	}
	if h.querySvc == nil {
		writeDatasourceNotConfigured(w)
		return
	}

	var req rawLogsHTTPRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if strings.TrimSpace(req.Query) == "" {
		writeMonitoringCodeError(w, http.StatusBadRequest, "invalid_query", "query is required")
		return
	}

	start, end, ok := h.parseQueryRange(w, req.Start, req.End)
	if !ok {
		return
	}

	result, err := h.querySvc.QueryRawLogs(r.Context(), monitoringquery.RawLogsQueryRequest{
		DatasourceID:    strings.TrimSpace(req.DatasourceID),
		Query:           req.Query,
		Start:           start,
		End:             end,
		Limit:           req.Limit,
		Direction:       req.Direction,
		AllowSystemLogs: user.User.HasPermission(domain.PermissionMonitoringSystemRead),
		TimeoutSeconds:  req.TimeoutSeconds,
	})
	if err != nil {
		writeMonitoringQueryError(w, err)
		return
	}
	json.NewEncoder(w).Encode(result)
}

// resolveKindAndEnforcePermission determines the target datasource kind for /labels and
// /label-values before executing any upstream query, enforcing monitoring:read for metrics
// datasources and logs:read for logs datasources.
func (h *MonitoringQueryHandler) resolveKindAndEnforcePermission(
	w http.ResponseWriter,
	r *http.Request,
	user *service.AuthenticatedUser,
	datasourceID string,
	requestedKind domain.DatasourceKind,
) (domain.DatasourceKind, bool) {
	normalizedKind := domain.DatasourceKind(strings.ToLower(strings.TrimSpace(string(requestedKind))))
	if normalizedKind != "" && normalizedKind != domain.DatasourceKindMetrics && normalizedKind != domain.DatasourceKindLogs {
		writeMonitoringCodeError(w, http.StatusBadRequest, "invalid_request", "kind must be 'metrics' or 'logs'")
		return "", false
	}

	id := strings.TrimSpace(datasourceID)
	targetKind := normalizedKind
	if id != "" {
		if h.repo != nil {
			ds, err := lookupMonitoringDatasourceByIDOrUID(r.Context(), h.repo, id)
			if err != nil {
				if errors.Is(err, domain.ErrMonitoringDatasourceNotFound) {
					writeMonitoringCodeError(w, http.StatusNotFound, "datasource_not_found", "monitoring datasource not found")
					return "", false
				}
				writeError(w, http.StatusInternalServerError, "failed to resolve monitoring datasource", err)
				return "", false
			}
			targetKind = ds.Kind
		} else if targetKind == "" {
			targetKind = domain.DatasourceKindMetrics
		}
	} else if targetKind == "" {
		targetKind = domain.DatasourceKindMetrics
	}

	switch targetKind {
	case domain.DatasourceKindMetrics:
		if !user.User.HasPermission(domain.PermissionMonitoringRead) {
			writeAuthCodeError(w, http.StatusForbidden, "permission_denied", "reading metrics labels requires monitoring:read")
			return "", false
		}
	case domain.DatasourceKindLogs:
		if !user.User.HasPermission(domain.PermissionLogsRead) {
			writeAuthCodeError(w, http.StatusForbidden, "permission_denied", "reading logs labels requires logs:read")
			return "", false
		}
	default:
		writeMonitoringCodeError(w, http.StatusBadRequest, "invalid_request", "unsupported datasource kind")
		return "", false
	}

	return targetKind, true
}

func (h *MonitoringQueryHandler) parseQueryRange(w http.ResponseWriter, startRaw, endRaw string) (time.Time, time.Time, bool) {
	now := h.now().UTC()
	end := now
	if trimmed := strings.TrimSpace(endRaw); trimmed != "" {
		parsed, err := time.Parse(time.RFC3339Nano, trimmed)
		if err != nil {
			writeMonitoringCodeError(w, http.StatusBadRequest, "invalid_request", "invalid end timestamp (expected RFC3339)")
			return time.Time{}, time.Time{}, false
		}
		end = parsed.UTC()
	}
	start := end.Add(-monitoringQueryDefaultRange)
	if trimmed := strings.TrimSpace(startRaw); trimmed != "" {
		parsed, err := time.Parse(time.RFC3339Nano, trimmed)
		if err != nil {
			writeMonitoringCodeError(w, http.StatusBadRequest, "invalid_request", "invalid start timestamp (expected RFC3339)")
			return time.Time{}, time.Time{}, false
		}
		start = parsed.UTC()
	}
	if !start.Before(end) {
		writeMonitoringCodeError(w, http.StatusBadRequest, "invalid_request", "start must be before end")
		return time.Time{}, time.Time{}, false
	}
	return start, end, true
}

func parseOptionalRFC3339(w http.ResponseWriter, raw, field string) (time.Time, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return time.Time{}, true
	}
	parsed, err := time.Parse(time.RFC3339Nano, trimmed)
	if err != nil {
		writeMonitoringCodeError(w, http.StatusBadRequest, "invalid_request", "invalid "+field+" timestamp (expected RFC3339)")
		return time.Time{}, false
	}
	return parsed.UTC(), true
}

func parseOptionalRange(w http.ResponseWriter, startRaw, endRaw string) (time.Time, time.Time, bool) {
	start, ok := parseOptionalRFC3339(w, startRaw, "start")
	if !ok {
		return time.Time{}, time.Time{}, false
	}
	end, ok := parseOptionalRFC3339(w, endRaw, "end")
	if !ok {
		return time.Time{}, time.Time{}, false
	}
	if !start.IsZero() && !end.IsZero() && !start.Before(end) {
		writeMonitoringCodeError(w, http.StatusBadRequest, "invalid_request", "start must be before end")
		return time.Time{}, time.Time{}, false
	}
	return start, end, true
}

func lookupMonitoringDatasourceByIDOrUID(
	ctx context.Context,
	repo domain.MonitoringDatasourceRepository,
	id string,
) (*domain.MonitoringDatasource, error) {
	ds, err := repo.GetByID(ctx, id)
	if err == nil {
		return ds, nil
	}
	if !errors.Is(err, domain.ErrMonitoringDatasourceNotFound) {
		return nil, err
	}
	return repo.GetByUID(ctx, id)
}

func writeMonitoringQueryError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, monitoringquery.ErrDatasourceNotConfigured):
		writeDatasourceNotConfigured(w)
	case errors.Is(err, domain.ErrMonitoringDatasourceNotFound):
		writeMonitoringCodeError(w, http.StatusNotFound, "datasource_not_found", "monitoring datasource not found")
	case errors.Is(err, monitoringquery.ErrPermissionDenied):
		writeMonitoringCodeError(w, http.StatusForbidden, "permission_denied", "permission denied")
	case errors.Is(err, security.ErrBlockedHost):
		writeMonitoringCodeError(w, http.StatusForbidden, "blocked_host", "Blocked host address")
	case errors.Is(err, security.ErrInvalidURL):
		writeMonitoringCodeError(w, http.StatusBadRequest, "invalid_url", "invalid datasource URL")
	case errors.Is(err, monitoringquery.ErrBadQuery):
		writeMonitoringCodeError(w, http.StatusBadRequest, "invalid_query", err.Error())
	case errors.Is(err, monitoringquery.ErrUpstreamRedirectBlocked):
		writeMonitoringCodeError(w, http.StatusBadGateway, "upstream_redirect_blocked", "upstream redirect blocked")
	case errors.Is(err, monitoringquery.ErrResponseTooLarge):
		writeMonitoringCodeError(w, http.StatusBadGateway, "upstream_response_too_large", "upstream response exceeded maximum size")
	case errors.Is(err, monitoringquery.ErrUpstreamTimeout):
		writeMonitoringCodeError(w, http.StatusGatewayTimeout, "upstream_timeout", "upstream request timed out")
	case errors.Is(err, monitoringquery.ErrUpstreamFailed):
		writeMonitoringCodeError(w, http.StatusBadGateway, "upstream_error", err.Error())
	default:
		writeMonitoringCodeError(w, http.StatusBadGateway, "upstream_error", "upstream query failed")
	}
}
