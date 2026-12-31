package api

// This file defines HTTP handlers for Milestone 6 Monitoring Alerting:
// active incidents, 90-day alert history, alert rules CRUD & dry-run testing,
// silences CRUD, and notification channels CRUD & delivery testing.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/lollinoo/theia/internal/domain"
	"github.com/lollinoo/theia/internal/monitoringalerts/evaluator"
	"github.com/lollinoo/theia/internal/monitoringalerts/notifier"
	"github.com/lollinoo/theia/internal/security"
	"github.com/lollinoo/theia/internal/ws"
)

const (
	monitoringAlertRulesPathPrefix    = "/api/v1/monitoring/alerts/rules/"
	monitoringAlertSilencesPathPrefix = "/api/v1/monitoring/alerts/silences/"
	monitoringAlertChannelsPathPrefix = "/api/v1/monitoring/alerts/channels/"

	monitoringAlertsMaxBodyBytes    int64 = 1 << 20 // 1 MiB
	monitoringAlertHistoryDefault         = 50
	monitoringAlertHistoryMaxLimit        = 200
)

// MonitoringAlertsEvaluator is the narrow evaluator contract required by the alerts REST handler.
// *evaluator.Evaluator satisfies this interface directly.
type MonitoringAlertsEvaluator interface {
	DryRunRule(ctx context.Context, rule domain.AlertRule) (evaluator.DryRunResult, error)
	TriggerImmediateSync()
}

// MonitoringAlertsNotifier is the narrow notifier contract required by the alerts REST handler.
// *notifier.Dispatcher satisfies this interface directly.
type MonitoringAlertsNotifier interface {
	TestChannel(ctx context.Context, channelID string) (notifier.ChannelTestResult, error)
	TestDraftChannel(ctx context.Context, input notifier.DraftChannelTestInput) (notifier.ChannelTestResult, error)
}

// MonitoringAlertsDeviceLookup resolves device hostnames for external Prometheus alerts.
// *cache.DeviceLinkCache satisfies this interface directly.
type MonitoringAlertsDeviceLookup interface {
	GetDeviceByID(id uuid.UUID) (domain.Device, bool, error)
}

// MonitoringAlertsRouterDeps supplies alerting dependencies to NewRouter via WithMonitoringAlerts.
type MonitoringAlertsRouterDeps struct {
	Repo           domain.MonitoringAlertingRepository
	Evaluator      MonitoringAlertsEvaluator
	Notifier       MonitoringAlertsNotifier
	ExternalAlerts func() []domain.AlertState
	BroadcastEvent func(ws.Message)
	DeviceLookup   MonitoringAlertsDeviceLookup
	RetentionDays  int
}

// ExternalPrometheusAlertDTO represents a passive external Prometheus alert alongside native incidents.
type ExternalPrometheusAlertDTO struct {
	DeviceID  string `json:"device_id,omitempty"`
	Hostname  string `json:"hostname,omitempty"`
	Instance  string `json:"instance,omitempty"`
	Severity  string `json:"severity"`
	AlertName string `json:"alert_name"`
	State     string `json:"state"`
	Summary   string `json:"summary"`
	Source    string `json:"source,omitempty"`
}

// ActiveAlertsCountsDTO summarizes active native and external alert counts.
type ActiveAlertsCountsDTO struct {
	Firing         int `json:"firing"`
	Pending        int `json:"pending"`
	Silenced       int `json:"silenced"`
	ExternalFiring int `json:"external_firing"`
}

// ActiveAlertsResponseDTO is the GET /api/v1/monitoring/alerts/active response payload.
type ActiveAlertsResponseDTO struct {
	Native   []domain.AlertInstance       `json:"native"`
	External []ExternalPrometheusAlertDTO `json:"external"`
	Counts   ActiveAlertsCountsDTO        `json:"counts"`
}

// AlertHistoryResponseDTO is the GET /api/v1/monitoring/alerts/history response payload.
type AlertHistoryResponseDTO struct {
	Items         []domain.AlertHistoryEvent `json:"items"`
	Total         int                        `json:"total"`
	Limit         int                        `json:"limit"`
	Offset        int                        `json:"offset"`
	RetentionDays int                        `json:"retention_days"`
}

// AlertRulesListResponseDTO is the GET /api/v1/monitoring/alerts/rules response payload.
type AlertRulesListResponseDTO struct {
	Items []domain.AlertRule `json:"items"`
}

// AlertSilencesListResponseDTO is the GET /api/v1/monitoring/alerts/silences response payload.
type AlertSilencesListResponseDTO struct {
	Items []domain.AlertSilence `json:"items"`
}

type createAlertRuleRequest struct {
	UID                   string                `json:"uid,omitempty"`
	Name                  string                `json:"name"`
	Description           string                `json:"description,omitempty"`
	RuleGroup             string                `json:"rule_group,omitempty"`
	Kind                  domain.AlertRuleKind  `json:"kind"`
	DatasourceID          *string               `json:"datasource_id,omitempty"`
	QueryExpr             string                `json:"query_expr"`
	Condition             domain.AlertCondition `json:"condition"`
	EvalIntervalSeconds   int                   `json:"eval_interval_seconds,omitempty"`
	ForSeconds            int                   `json:"for_seconds,omitempty"`
	ResolveForSeconds     int                   `json:"resolve_for_seconds,omitempty"`
	RepeatIntervalSeconds *int                  `json:"repeat_interval_seconds,omitempty"`
	Severity              domain.AlertSeverity  `json:"severity"`
	Labels                map[string]string     `json:"labels,omitempty"`
	Annotations           map[string]string     `json:"annotations,omitempty"`
	ChannelIDs            []string              `json:"channel_ids,omitempty"`
	NotifyOnResolve       *bool                 `json:"notify_on_resolve,omitempty"`
	Enabled               *bool                 `json:"enabled,omitempty"`
	RequiredPermission    string                `json:"required_permission,omitempty"`
}

type updateAlertRuleRequest struct {
	UID                   *string                `json:"uid,omitempty"`
	Name                  *string                `json:"name,omitempty"`
	Description           *string                `json:"description,omitempty"`
	RuleGroup             *string                `json:"rule_group,omitempty"`
	Kind                  *domain.AlertRuleKind  `json:"kind,omitempty"`
	DatasourceID          *string                `json:"datasource_id,omitempty"`
	QueryExpr             *string                `json:"query_expr,omitempty"`
	Condition             *domain.AlertCondition `json:"condition,omitempty"`
	EvalIntervalSeconds   *int                   `json:"eval_interval_seconds,omitempty"`
	ForSeconds            *int                   `json:"for_seconds,omitempty"`
	ResolveForSeconds     *int                   `json:"resolve_for_seconds,omitempty"`
	RepeatIntervalSeconds *int                   `json:"repeat_interval_seconds,omitempty"`
	Severity              *domain.AlertSeverity  `json:"severity,omitempty"`
	Labels                *map[string]string     `json:"labels,omitempty"`
	Annotations           *map[string]string     `json:"annotations,omitempty"`
	ChannelIDs            *[]string              `json:"channel_ids,omitempty"`
	NotifyOnResolve       *bool                  `json:"notify_on_resolve,omitempty"`
	Enabled               *bool                  `json:"enabled,omitempty"`
	RequiredPermission    *string                `json:"required_permission,omitempty"`
}

type testAlertRuleDraftRequest struct {
	RuleID             string                `json:"rule_id,omitempty"`
	Name               string                `json:"name,omitempty"`
	Kind               domain.AlertRuleKind  `json:"kind"`
	DatasourceID       *string               `json:"datasource_id,omitempty"`
	QueryExpr          string                `json:"query_expr"`
	Condition          domain.AlertCondition `json:"condition"`
	Severity           domain.AlertSeverity  `json:"severity,omitempty"`
	Labels             map[string]string     `json:"labels,omitempty"`
	Annotations        map[string]string     `json:"annotations,omitempty"`
	RequiredPermission string                `json:"required_permission,omitempty"`
}

type createAlertSilenceRequest struct {
	Comment  string                     `json:"comment"`
	RuleID   *string                    `json:"rule_id,omitempty"`
	DeviceID *string                    `json:"device_id,omitempty"`
	AreaID   *string                    `json:"area_id,omitempty"`
	Matchers []domain.AlertLabelMatcher `json:"matchers,omitempty"`
	StartsAt *time.Time                 `json:"starts_at,omitempty"`
	EndsAt   time.Time                  `json:"ends_at"`
}

type createNotificationChannelRequest struct {
	Name    string                             `json:"name"`
	Type    domain.NotificationChannelType     `json:"type"`
	Enabled *bool                              `json:"enabled,omitempty"`
	Config  domain.NotificationChannelConfig   `json:"config"`
	Secrets *domain.NotificationChannelSecrets `json:"secrets,omitempty"`
}

type updateNotificationChannelRequest struct {
	Name        *string                            `json:"name,omitempty"`
	Enabled     *bool                              `json:"enabled,omitempty"`
	Config      *domain.NotificationChannelConfig  `json:"config,omitempty"`
	Secrets     *domain.NotificationChannelSecrets `json:"secrets,omitempty"`
	ClearSecret bool                               `json:"clear_secret,omitempty"`
}

type testNotificationChannelDraftRequest struct {
	ChannelID   string                             `json:"channel_id,omitempty"`
	Name        string                             `json:"name,omitempty"`
	Type        domain.NotificationChannelType     `json:"type"`
	Config      domain.NotificationChannelConfig   `json:"config"`
	Secrets     *domain.NotificationChannelSecrets `json:"secrets,omitempty"`
	ClearSecret bool                               `json:"clear_secret,omitempty"`
}

// MonitoringAlertsHandler serves all /api/v1/monitoring/alerts* REST endpoints.
type MonitoringAlertsHandler struct {
	repo           domain.MonitoringAlertingRepository
	evaluator      MonitoringAlertsEvaluator
	notifier       MonitoringAlertsNotifier
	externalAlerts func() []domain.AlertState
	broadcastEvent func(ws.Message)
	deviceLookup   MonitoringAlertsDeviceLookup
	auditLogs      domain.AuditLogRepository
	retentionDays  int
}

// NewMonitoringAlertsHandler constructs a MonitoringAlertsHandler from router deps and audit repo.
func NewMonitoringAlertsHandler(
	deps MonitoringAlertsRouterDeps,
	auditLogs domain.AuditLogRepository,
) *MonitoringAlertsHandler {
	retentionDays := deps.RetentionDays
	if retentionDays <= 0 {
		retentionDays = domain.AlertHistoryDefaultRetentionDays
	}
	return &MonitoringAlertsHandler{
		repo:           deps.Repo,
		evaluator:      deps.Evaluator,
		notifier:       deps.Notifier,
		externalAlerts: deps.ExternalAlerts,
		broadcastEvent: deps.BroadcastEvent,
		deviceLookup:   deps.DeviceLookup,
		auditLogs:      auditLogs,
		retentionDays:  retentionDays,
	}
}

// --- Active Incidents & History ---

// HandleListActive handles GET/HEAD /api/v1/monitoring/alerts/active.
func (h *MonitoringAlertsHandler) HandleListActive(w http.ResponseWriter, r *http.Request) {
	if h.repo == nil {
		writeAlertingNotConfigured(w)
		return
	}

	q := r.URL.Query()
	states, ok := parseAlertInstanceStatesParam(w, q.Get("state"))
	if !ok {
		return
	}
	if len(states) == 0 {
		states = []domain.AlertInstanceState{
			domain.AlertInstanceStatePending,
			domain.AlertInstanceStateFiring,
		}
	}

	severity, ok := parseAlertSeverityParam(w, q.Get("severity"))
	if !ok {
		return
	}

	silenced, ok := parseOptionalBoolParam(w, "silenced", q.Get("silenced"))
	if !ok {
		return
	}

	ruleID := strings.TrimSpace(q.Get("rule_id"))
	deviceID := strings.TrimSpace(q.Get("device_id"))
	search := strings.TrimSpace(q.Get("search"))

	instances, err := h.repo.ListAlertInstances(r.Context(), domain.AlertInstanceListFilter{
		States:       states,
		Severity:     severity,
		RuleID:       ruleID,
		DeviceID:     deviceID,
		Silenced:     silenced,
		Search:       search,
		AllowedPerms: callerAllowedPermissions(r),
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to list active alert incidents", err)
		return
	}

	now := time.Now().UTC()
	var compiledSilences []evaluator.CompiledSilence
	if len(instances) > 0 {
		if activeSilences, silenceErr := h.repo.ListActiveAlertSilences(r.Context(), now); silenceErr == nil && len(activeSilences) > 0 {
			compiledSilences = evaluator.CompileSilences(activeSilences)
		}
	}
	deviceAreasCache := make(map[string][]string)

	native := make([]domain.AlertInstance, 0, len(instances))
	counts := ActiveAlertsCountsDTO{}
	for _, inst := range instances {
		if inst.Labels == nil {
			inst.Labels = map[string]string{}
		}
		if inst.Annotations == nil {
			inst.Annotations = map[string]string{}
		}
		if len(inst.SilenceIDs) == 0 && len(compiledSilences) > 0 {
			var areaIDs []string
			if inst.DeviceID != nil && h.deviceLookup != nil {
				devKey := strings.TrimSpace(*inst.DeviceID)
				if devKey != "" {
					if cached, ok := deviceAreasCache[devKey]; ok {
						areaIDs = cached
					} else if parsedID, parseErr := uuid.Parse(devKey); parseErr == nil && parsedID != uuid.Nil {
						if dev, found, lookupErr := h.deviceLookup.GetDeviceByID(parsedID); lookupErr == nil && found {
							for _, areaID := range dev.AreaIDs {
								if areaID != uuid.Nil {
									areaIDs = append(areaIDs, areaID.String())
								}
							}
						}
						deviceAreasCache[devKey] = areaIDs
					}
				}
			}
			cand := evaluator.AlertEvaluationCandidate{
				Fingerprint: inst.Fingerprint,
				Labels:      inst.Labels,
				Value:       inst.Value,
				DeviceID:    inst.DeviceID,
				Hostname:    inst.Hostname,
			}
			if matched, silenceIDs := evaluator.MatchCompiledSilences(
				domain.AlertRule{ID: inst.RuleID, Labels: inst.Labels},
				cand,
				areaIDs,
				compiledSilences,
				now,
			); matched {
				inst.Silenced = true
				inst.SilenceIDs = silenceIDs
			}
		}
		if inst.SilenceIDs == nil {
			inst.SilenceIDs = []string{}
		}
		switch inst.State {
		case domain.AlertInstanceStateFiring:
			counts.Firing++
		case domain.AlertInstanceStatePending:
			counts.Pending++
		}
		if inst.Silenced {
			counts.Silenced++
		}
		native = append(native, inst)
	}

	external := make([]ExternalPrometheusAlertDTO, 0)
	if h.externalAlerts != nil && (silenced == nil || !*silenced) && ruleID == "" {
		rawExternal := h.externalAlerts()
		for _, alert := range rawExternal {
			if severity != "" && !strings.EqualFold(strings.TrimSpace(alert.Severity), string(severity)) {
				continue
			}
			alertDeviceID := ""
			if alert.DeviceID != uuid.Nil {
				alertDeviceID = alert.DeviceID.String()
			}
			if deviceID != "" && !strings.EqualFold(alertDeviceID, deviceID) {
				continue
			}
			hostname := ""
			if alert.DeviceID != uuid.Nil && h.deviceLookup != nil {
				if dev, found, lookupErr := h.deviceLookup.GetDeviceByID(alert.DeviceID); lookupErr == nil && found {
					hostname = strings.TrimSpace(dev.Hostname)
				}
			}
			dto := ExternalPrometheusAlertDTO{
				DeviceID:  alertDeviceID,
				Hostname:  hostname,
				Instance:  strings.TrimSpace(alert.Instance),
				Severity:  strings.TrimSpace(alert.Severity),
				AlertName: strings.TrimSpace(alert.AlertName),
				State:     strings.TrimSpace(alert.State),
				Summary:   strings.TrimSpace(alert.Summary),
				Source:    "prometheus",
			}
			if dto.State == "" || strings.EqualFold(dto.State, "firing") {
				counts.ExternalFiring++
			}
			external = append(external, dto)
		}
	}

	json.NewEncoder(w).Encode(ActiveAlertsResponseDTO{
		Native:   native,
		External: external,
		Counts:   counts,
	})
}

// HandleListHistory handles GET/HEAD /api/v1/monitoring/alerts/history.
func (h *MonitoringAlertsHandler) HandleListHistory(w http.ResponseWriter, r *http.Request) {
	if h.repo == nil {
		writeAlertingNotConfigured(w)
		return
	}

	q := r.URL.Query()
	severity, ok := parseAlertSeverityParam(w, q.Get("severity"))
	if !ok {
		return
	}
	eventType, ok := parseAlertHistoryEventTypeParam(w, q.Get("event_type"))
	if !ok {
		return
	}

	rawStart := strings.TrimSpace(q.Get("start"))
	if rawStart == "" {
		rawStart = strings.TrimSpace(q.Get("since"))
	}
	since, ok := parseOptionalTimeParam(w, "start", rawStart)
	if !ok {
		return
	}

	rawEnd := strings.TrimSpace(q.Get("end"))
	if rawEnd == "" {
		rawEnd = strings.TrimSpace(q.Get("until"))
	}
	until, ok := parseOptionalTimeParam(w, "end", rawEnd)
	if !ok {
		return
	}
	if since != nil && until != nil && until.Before(*since) {
		writeMonitoringCodeError(w, http.StatusBadRequest, "invalid_request", "end must not be before start")
		return
	}

	limit := monitoringAlertHistoryDefault
	if rawLimit := strings.TrimSpace(q.Get("limit")); rawLimit != "" {
		parsed, err := strconv.Atoi(rawLimit)
		if err != nil || parsed <= 0 {
			writeMonitoringCodeError(w, http.StatusBadRequest, "invalid_request", "limit must be a positive integer")
			return
		}
		if parsed > monitoringAlertHistoryMaxLimit {
			parsed = monitoringAlertHistoryMaxLimit
		}
		limit = parsed
	}

	offset := 0
	if rawOffset := strings.TrimSpace(q.Get("offset")); rawOffset != "" {
		parsed, err := strconv.Atoi(rawOffset)
		if err != nil || parsed < 0 {
			writeMonitoringCodeError(w, http.StatusBadRequest, "invalid_request", "offset must be a non-negative integer")
			return
		}
		offset = parsed
	}

	page, err := h.repo.ListAlertHistory(r.Context(), domain.AlertHistoryListFilter{
		RuleID:       strings.TrimSpace(q.Get("rule_id")),
		DeviceID:     strings.TrimSpace(q.Get("device_id")),
		EventType:    eventType,
		Severity:     severity,
		Since:        since,
		Until:        until,
		Search:       strings.TrimSpace(q.Get("search")),
		Limit:        limit,
		Offset:       offset,
		AllowedPerms: callerAllowedPermissions(r),
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to list alert history", err)
		return
	}

	items := make([]domain.AlertHistoryEvent, 0)
	total := 0
	if page != nil {
		total = page.Total
		limit = page.Limit
		offset = page.Offset
		if page.Items != nil {
			items = page.Items
		}
	}
	for i := range items {
		if items[i].Labels == nil {
			items[i].Labels = map[string]string{}
		}
		if items[i].Details == nil {
			items[i].Details = map[string]any{}
		}
	}

	json.NewEncoder(w).Encode(AlertHistoryResponseDTO{
		Items:         items,
		Total:         total,
		Limit:         limit,
		Offset:        offset,
		RetentionDays: h.retentionDays,
	})
}

// --- Alert Rules CRUD & Dry-Run ---

// HandleListRules handles GET/HEAD /api/v1/monitoring/alerts/rules.
func (h *MonitoringAlertsHandler) HandleListRules(w http.ResponseWriter, r *http.Request) {
	if h.repo == nil {
		writeAlertingNotConfigured(w)
		return
	}

	q := r.URL.Query()
	var kind domain.AlertRuleKind
	if rawKind := strings.ToLower(strings.TrimSpace(q.Get("kind"))); rawKind != "" {
		switch domain.AlertRuleKind(rawKind) {
		case domain.AlertRuleKindMetric, domain.AlertRuleKindLog:
			kind = domain.AlertRuleKind(rawKind)
		default:
			writeMonitoringCodeError(w, http.StatusBadRequest, "invalid_request", "kind must be 'metric' or 'log'")
			return
		}
	}

	enabled, ok := parseOptionalBoolParam(w, "enabled", q.Get("enabled"))
	if !ok {
		return
	}
	rawBuiltin := strings.TrimSpace(q.Get("is_builtin"))
	if rawBuiltin == "" {
		rawBuiltin = strings.TrimSpace(q.Get("builtin"))
	}
	isBuiltin, ok := parseOptionalBoolParam(w, "is_builtin", rawBuiltin)
	if !ok {
		return
	}

	rules, err := h.repo.ListAlertRules(r.Context(), domain.AlertRuleListFilter{
		Kind:         kind,
		Group:        strings.TrimSpace(q.Get("group")),
		Enabled:      enabled,
		IsBuiltin:    isBuiltin,
		Search:       strings.TrimSpace(q.Get("search")),
		AllowedPerms: callerAllowedPermissions(r),
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to list alert rules", err)
		return
	}
	if rules == nil {
		rules = []domain.AlertRule{}
	}
	for i := range rules {
		normalizeRuleCollections(&rules[i])
	}

	json.NewEncoder(w).Encode(AlertRulesListResponseDTO{Items: rules})
}

// HandleGetRule handles GET/HEAD /api/v1/monitoring/alerts/rules/{ruleID}.
func (h *MonitoringAlertsHandler) HandleGetRule(w http.ResponseWriter, r *http.Request) {
	if h.repo == nil {
		writeAlertingNotConfigured(w)
		return
	}

	id, ok := extractMonitoringAlertRuleID(w, r.URL.Path)
	if !ok {
		return
	}

	existing, err := h.lookupRule(r.Context(), id)
	if err != nil {
		h.writeAlertRepoError(w, err, "failed to load alert rule")
		return
	}
	if !callerHasPermission(r, existing.RequiredPermission) {
		writeMonitoringCodeError(w, http.StatusForbidden, "forbidden", "insufficient permissions to access this alert rule")
		return
	}

	normalizeRuleCollections(existing)
	json.NewEncoder(w).Encode(existing)
}

// HandleCreateRule handles POST /api/v1/monitoring/alerts/rules.
func (h *MonitoringAlertsHandler) HandleCreateRule(w http.ResponseWriter, r *http.Request) {
	if h.repo == nil {
		writeAlertingNotConfigured(w)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, monitoringAlertsMaxBodyBytes)
	var req createAlertRuleRequest
	if !decodeJSON(w, r, &req) {
		return
	}

	reqPerm := strings.TrimSpace(req.RequiredPermission)
	if reqPerm == domain.PermissionMonitoringSystemRead || isSystemLogSourceType(req.Condition.LogSourceType) {
		if !callerHasPermission(r, domain.PermissionMonitoringSystemRead) {
			writeMonitoringCodeError(w, http.StatusForbidden, "forbidden", "monitoring:system:read permission is required for system-scoped alert rules")
			return
		}
		if reqPerm == "" && isSystemLogSourceType(req.Condition.LogSourceType) {
			reqPerm = domain.PermissionMonitoringSystemRead
		}
	} else if reqPerm != "" && !callerHasPermission(r, reqPerm) {
		writeMonitoringCodeError(w, http.StatusForbidden, "forbidden", "caller lacks the requested required_permission")
		return
	}

	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	notifyOnResolve := true
	if req.NotifyOnResolve != nil {
		notifyOnResolve = *req.NotifyOnResolve
	}
	repeatInterval := domain.AlertRuleDefaultRepeatIntervalSeconds
	if req.RepeatIntervalSeconds != nil {
		repeatInterval = *req.RepeatIntervalSeconds
	}

	actorID := authenticatedActorID(r)
	rule := domain.AlertRule{
		UID:                   req.UID,
		Name:                  req.Name,
		Description:           req.Description,
		RuleGroup:             req.RuleGroup,
		Kind:                  req.Kind,
		DatasourceID:          req.DatasourceID,
		QueryExpr:             req.QueryExpr,
		Condition:             req.Condition,
		EvalIntervalSeconds:   req.EvalIntervalSeconds,
		ForSeconds:            req.ForSeconds,
		ResolveForSeconds:     req.ResolveForSeconds,
		RepeatIntervalSeconds: repeatInterval,
		Severity:              req.Severity,
		Labels:                req.Labels,
		Annotations:           req.Annotations,
		ChannelIDs:            req.ChannelIDs,
		NotifyOnResolve:       notifyOnResolve,
		Enabled:               enabled,
		IsBuiltin:             false,
		BuiltinVersion:        0,
		RequiredPermission:    reqPerm,
		CreatedBy:             actorID,
		UpdatedBy:             actorID,
	}

	if err := rule.Validate(); err != nil {
		writeMonitoringCodeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}

	created, err := h.repo.CreateAlertRule(r.Context(), &rule)
	if err != nil {
		h.writeAlertRepoError(w, err, "failed to create alert rule")
		return
	}

	normalizeRuleCollections(created)
	h.triggerSync()
	h.emitAlertEvent("rule_changed", created.ID, "", string(created.Severity), "")
	h.recordRuleAuditLog(r, "monitoring_alert_rule.created", created)

	w.WriteHeader(http.StatusCreated)
	json.NewEncoder(w).Encode(created)
}

// HandleUpdateRule handles PUT /api/v1/monitoring/alerts/rules/{ruleID}.
func (h *MonitoringAlertsHandler) HandleUpdateRule(w http.ResponseWriter, r *http.Request) {
	if h.repo == nil {
		writeAlertingNotConfigured(w)
		return
	}

	id, ok := extractMonitoringAlertRuleID(w, r.URL.Path)
	if !ok {
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, monitoringAlertsMaxBodyBytes)
	var req updateAlertRuleRequest
	if !decodeJSON(w, r, &req) {
		return
	}

	existing, err := h.lookupRule(r.Context(), id)
	if err != nil {
		h.writeAlertRepoError(w, err, "failed to load alert rule")
		return
	}

	// CRITICAL RBAC ORDER: check existing.RequiredPermission FIRST before checking existing.IsBuiltin
	// so unauthorized callers never learn whether a rule is built-in.
	if !callerHasPermission(r, existing.RequiredPermission) {
		writeMonitoringCodeError(w, http.StatusForbidden, "forbidden", "insufficient permissions to modify this alert rule")
		return
	}

	updated := *existing
	if req.UID != nil {
		updated.UID = *req.UID
	}
	if req.Name != nil {
		updated.Name = *req.Name
	}
	if req.Description != nil {
		updated.Description = *req.Description
	}
	if req.RuleGroup != nil {
		updated.RuleGroup = *req.RuleGroup
	}
	if req.Kind != nil {
		updated.Kind = *req.Kind
	}
	if req.DatasourceID != nil {
		v := strings.TrimSpace(*req.DatasourceID)
		if v == "" {
			updated.DatasourceID = nil
		} else {
			updated.DatasourceID = &v
		}
	}
	if req.QueryExpr != nil {
		updated.QueryExpr = *req.QueryExpr
	}
	if req.Condition != nil {
		nextCond := *req.Condition
		if existing.IsBuiltin && strings.TrimSpace(string(nextCond.Operator)) == "" {
			nextCond.Operator = existing.Condition.Operator
		}
		updated.Condition = nextCond
	}
	if req.EvalIntervalSeconds != nil {
		updated.EvalIntervalSeconds = *req.EvalIntervalSeconds
	}
	if req.ForSeconds != nil {
		updated.ForSeconds = *req.ForSeconds
	}
	if req.ResolveForSeconds != nil {
		updated.ResolveForSeconds = *req.ResolveForSeconds
	}
	if req.RepeatIntervalSeconds != nil {
		updated.RepeatIntervalSeconds = *req.RepeatIntervalSeconds
	}
	if req.Severity != nil {
		updated.Severity = *req.Severity
	}
	if req.Labels != nil {
		updated.Labels = *req.Labels
	}
	if req.Annotations != nil {
		updated.Annotations = *req.Annotations
	}
	if req.ChannelIDs != nil {
		updated.ChannelIDs = *req.ChannelIDs
	}
	if req.NotifyOnResolve != nil {
		updated.NotifyOnResolve = *req.NotifyOnResolve
	}
	if req.Enabled != nil {
		updated.Enabled = *req.Enabled
	}
	if req.RequiredPermission != nil {
		updated.RequiredPermission = strings.TrimSpace(*req.RequiredPermission)
	}

	// Enforce caller permission on target required_permission / system log source type.
	if updated.RequiredPermission == domain.PermissionMonitoringSystemRead || isSystemLogSourceType(updated.Condition.LogSourceType) {
		if !callerHasPermission(r, domain.PermissionMonitoringSystemRead) {
			writeMonitoringCodeError(w, http.StatusForbidden, "forbidden", "monitoring:system:read permission is required for system-scoped alert rules")
			return
		}
		if updated.RequiredPermission == "" && isSystemLogSourceType(updated.Condition.LogSourceType) {
			updated.RequiredPermission = domain.PermissionMonitoringSystemRead
		}
	} else if updated.RequiredPermission != "" && !callerHasPermission(r, updated.RequiredPermission) {
		writeMonitoringCodeError(w, http.StatusForbidden, "forbidden", "caller lacks the requested required_permission")
		return
	}

	if existing.IsBuiltin {
		if err := domain.ValidateBuiltinRuleUpdate(*existing, updated); err != nil {
			writeMonitoringCodeError(w, http.StatusBadRequest, "builtin_rule_protected", err.Error())
			return
		}
		updated.IsBuiltin = true
		updated.BuiltinVersion = existing.BuiltinVersion
	}

	updated.UpdatedBy = authenticatedActorID(r)
	if err := updated.Validate(); err != nil {
		writeMonitoringCodeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}

	saved, err := h.repo.UpdateAlertRule(r.Context(), existing.ID, &updated)
	if err != nil {
		h.writeAlertRepoError(w, err, "failed to update alert rule")
		return
	}

	normalizeRuleCollections(saved)
	h.triggerSync()
	h.emitAlertEvent("rule_changed", saved.ID, "", string(saved.Severity), "")
	h.recordRuleAuditLog(r, "monitoring_alert_rule.updated", saved)

	json.NewEncoder(w).Encode(saved)
}

// HandleDeleteRule handles DELETE /api/v1/monitoring/alerts/rules/{ruleID}.
func (h *MonitoringAlertsHandler) HandleDeleteRule(w http.ResponseWriter, r *http.Request) {
	if h.repo == nil {
		writeAlertingNotConfigured(w)
		return
	}

	id, ok := extractMonitoringAlertRuleID(w, r.URL.Path)
	if !ok {
		return
	}

	existing, err := h.lookupRule(r.Context(), id)
	if err != nil {
		h.writeAlertRepoError(w, err, "failed to load alert rule")
		return
	}

	// CRITICAL RBAC ORDER: check existing.RequiredPermission FIRST before checking existing.IsBuiltin.
	if !callerHasPermission(r, existing.RequiredPermission) {
		writeMonitoringCodeError(w, http.StatusForbidden, "forbidden", "insufficient permissions to delete this alert rule")
		return
	}
	if existing.IsBuiltin {
		writeMonitoringCodeError(w, http.StatusForbidden, "builtin_rule_protected", "built-in alert rules cannot be deleted")
		return
	}

	if err := h.repo.DeleteAlertRule(r.Context(), existing.ID); err != nil {
		h.writeAlertRepoError(w, err, "failed to delete alert rule")
		return
	}

	h.triggerSync()
	h.emitAlertEvent("rule_changed", existing.ID, "", string(existing.Severity), "")
	h.recordRuleAuditLog(r, "monitoring_alert_rule.deleted", existing)
	w.WriteHeader(http.StatusNoContent)
}

// HandleTestRuleDraft handles POST /api/v1/monitoring/alerts/rules/test.
func (h *MonitoringAlertsHandler) HandleTestRuleDraft(w http.ResponseWriter, r *http.Request) {
	if h.evaluator == nil {
		writeAlertingNotConfigured(w)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, monitoringAlertsMaxBodyBytes)
	var req testAlertRuleDraftRequest
	if !decodeJSON(w, r, &req) {
		return
	}

	reqPerm := strings.TrimSpace(req.RequiredPermission)
	if reqPerm == domain.PermissionMonitoringSystemRead || isSystemLogSourceType(req.Condition.LogSourceType) {
		if !callerHasPermission(r, domain.PermissionMonitoringSystemRead) {
			writeMonitoringCodeError(w, http.StatusForbidden, "forbidden", "monitoring:system:read permission is required to test system-scoped alert rules")
			return
		}
		if reqPerm == "" && isSystemLogSourceType(req.Condition.LogSourceType) {
			reqPerm = domain.PermissionMonitoringSystemRead
		}
	} else if reqPerm != "" && !callerHasPermission(r, reqPerm) {
		writeMonitoringCodeError(w, http.StatusForbidden, "forbidden", "caller lacks the requested required_permission")
		return
	}

	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = "Draft Alert Rule"
	}
	severity := req.Severity
	if strings.TrimSpace(string(severity)) == "" {
		severity = domain.AlertSeverityWarning
	}

	draft := domain.AlertRule{
		ID:                  strings.TrimSpace(req.RuleID),
		Name:                name,
		RuleGroup:           "custom",
		Kind:                req.Kind,
		DatasourceID:        req.DatasourceID,
		QueryExpr:           req.QueryExpr,
		Condition:           req.Condition,
		EvalIntervalSeconds: domain.AlertRuleDefaultEvalIntervalSeconds,
		Severity:            severity,
		Labels:              req.Labels,
		Annotations:         req.Annotations,
		RequiredPermission:  reqPerm,
	}
	if err := draft.Validate(); err != nil {
		writeMonitoringCodeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}

	result, _ := h.evaluator.DryRunRule(r.Context(), draft)
	if result.Samples == nil {
		result.Samples = []evaluator.DryRunSample{}
	}

	h.recordRuleAuditLog(r, "monitoring_alert_rule.tested", &draft)
	json.NewEncoder(w).Encode(result)
}

// HandleTestRuleByID handles POST /api/v1/monitoring/alerts/rules/{ruleID}/test.
func (h *MonitoringAlertsHandler) HandleTestRuleByID(w http.ResponseWriter, r *http.Request) {
	if h.repo == nil || h.evaluator == nil {
		writeAlertingNotConfigured(w)
		return
	}

	id, ok := extractMonitoringAlertRuleTestID(w, r.URL.Path)
	if !ok {
		return
	}

	existing, err := h.lookupRule(r.Context(), id)
	if err != nil {
		h.writeAlertRepoError(w, err, "failed to load alert rule")
		return
	}
	if !callerHasPermission(r, existing.RequiredPermission) {
		writeMonitoringCodeError(w, http.StatusForbidden, "forbidden", "insufficient permissions to test this alert rule")
		return
	}

	result, _ := h.evaluator.DryRunRule(r.Context(), *existing)
	result.RuleID = existing.ID
	if result.Samples == nil {
		result.Samples = []evaluator.DryRunSample{}
	}

	h.recordRuleAuditLog(r, "monitoring_alert_rule.tested", existing)
	json.NewEncoder(w).Encode(result)
}

// --- Alert Silences CRUD ---

// HandleListSilences handles GET/HEAD /api/v1/monitoring/alerts/silences.
func (h *MonitoringAlertsHandler) HandleListSilences(w http.ResponseWriter, r *http.Request) {
	if h.repo == nil {
		writeAlertingNotConfigured(w)
		return
	}

	q := r.URL.Query()
	status := strings.ToLower(strings.TrimSpace(q.Get("status")))
	activeOnlyParam, ok := parseOptionalBoolParam(w, "active_only", q.Get("active_only"))
	if !ok {
		return
	}

	filter := domain.AlertSilenceListFilter{
		RuleID:   strings.TrimSpace(q.Get("rule_id")),
		DeviceID: strings.TrimSpace(q.Get("device_id")),
		AreaID:   strings.TrimSpace(q.Get("area_id")),
	}

	switch status {
	case "":
		if activeOnlyParam != nil && *activeOnlyParam {
			filter.ActiveOnly = true
		} else {
			filter.IncludeExpired = true
		}
	case "active":
		filter.ActiveOnly = true
	case "expired", "all":
		filter.IncludeExpired = true
	default:
		writeMonitoringCodeError(w, http.StatusBadRequest, "invalid_request", "status must be 'active', 'expired', or 'all'")
		return
	}

	silences, err := h.repo.ListAlertSilences(r.Context(), filter)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to list alert silences", err)
		return
	}

	now := time.Now().UTC()
	allowedPerms := callerAllowedPermissions(r)
	ruleAllowedCache := make(map[string]bool)
	isSilenceRuleAllowed := func(ruleID *string) bool {
		if ruleID == nil || strings.TrimSpace(*ruleID) == "" {
			return true
		}
		id := strings.TrimSpace(*ruleID)
		if allowed, ok := ruleAllowedCache[id]; ok {
			return allowed
		}
		rule, ruleErr := h.repo.GetAlertRuleByID(r.Context(), id)
		if ruleErr != nil {
			allowed := errors.Is(ruleErr, domain.ErrAlertRuleNotFound)
			ruleAllowedCache[id] = allowed
			return allowed
		}
		reqPerm := strings.TrimSpace(rule.RequiredPermission)
		allowed := reqPerm == "" || allowedPerms[reqPerm]
		ruleAllowedCache[id] = allowed
		return allowed
	}

	items := make([]domain.AlertSilence, 0, len(silences))
	for _, s := range silences {
		if !isSilenceRuleAllowed(s.RuleID) {
			continue
		}
		if s.Matchers == nil {
			s.Matchers = []domain.AlertLabelMatcher{}
		}
		if status == "expired" && s.Status(now) != "expired" {
			continue
		}
		items = append(items, s)
	}

	json.NewEncoder(w).Encode(AlertSilencesListResponseDTO{Items: items})
}

// HandleCreateSilence handles POST /api/v1/monitoring/alerts/silences.
func (h *MonitoringAlertsHandler) HandleCreateSilence(w http.ResponseWriter, r *http.Request) {
	if h.repo == nil {
		writeAlertingNotConfigured(w)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, monitoringAlertsMaxBodyBytes)
	var req createAlertSilenceRequest
	if !decodeJSON(w, r, &req) {
		return
	}

	if req.RuleID != nil && strings.TrimSpace(*req.RuleID) != "" {
		rule, err := h.repo.GetAlertRuleByID(r.Context(), strings.TrimSpace(*req.RuleID))
		if err != nil {
			if errors.Is(err, domain.ErrAlertRuleNotFound) {
				writeMonitoringCodeError(w, http.StatusBadRequest, "invalid_request", "referenced alert rule does not exist")
				return
			}
			h.writeAlertRepoError(w, err, "failed to load alert rule")
			return
		}
		if !callerHasPermission(r, rule.RequiredPermission) {
			writeMonitoringCodeError(w, http.StatusForbidden, "forbidden", "insufficient permissions to silence this alert rule")
			return
		}
	}

	startsAt := time.Now().UTC()
	if req.StartsAt != nil && !req.StartsAt.IsZero() {
		startsAt = req.StartsAt.UTC()
	}

	silence := domain.AlertSilence{
		Comment:   req.Comment,
		RuleID:    req.RuleID,
		DeviceID:  req.DeviceID,
		AreaID:    req.AreaID,
		Matchers:  req.Matchers,
		StartsAt:  startsAt,
		EndsAt:    req.EndsAt.UTC(),
		CreatedBy: authenticatedActorID(r),
	}
	if err := silence.Validate(); err != nil {
		writeMonitoringCodeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}

	created, err := h.repo.CreateAlertSilence(r.Context(), &silence)
	if err != nil {
		h.writeAlertRepoError(w, err, "failed to create alert silence")
		return
	}
	if created.Matchers == nil {
		created.Matchers = []domain.AlertLabelMatcher{}
	}

	h.triggerSync()
	h.emitAlertEvent("silence_changed", derefString(created.RuleID), derefString(created.DeviceID), "", "")
	h.recordSilenceAuditLog(r, "monitoring_alert_silence.created", created)

	w.WriteHeader(http.StatusCreated)
	json.NewEncoder(w).Encode(created)
}

// HandleExpireSilence handles DELETE /api/v1/monitoring/alerts/silences/{silenceID}.
func (h *MonitoringAlertsHandler) HandleExpireSilence(w http.ResponseWriter, r *http.Request) {
	if h.repo == nil {
		writeAlertingNotConfigured(w)
		return
	}

	id, ok := extractMonitoringAlertSilenceID(w, r.URL.Path)
	if !ok {
		return
	}

	existing, err := h.repo.GetAlertSilenceByID(r.Context(), id)
	if err != nil {
		h.writeAlertRepoError(w, err, "failed to load alert silence")
		return
	}
	if existing.RuleID != nil && strings.TrimSpace(*existing.RuleID) != "" {
		rule, ruleErr := h.repo.GetAlertRuleByID(r.Context(), strings.TrimSpace(*existing.RuleID))
		if ruleErr != nil && !errors.Is(ruleErr, domain.ErrAlertRuleNotFound) {
			h.writeAlertRepoError(w, ruleErr, "failed to load alert rule")
			return
		}
		if rule != nil && !callerHasPermission(r, rule.RequiredPermission) {
			writeMonitoringCodeError(w, http.StatusForbidden, "forbidden", "insufficient permissions to expire silence for this alert rule")
			return
		}
	}

	expired, err := h.repo.ExpireAlertSilence(r.Context(), id, time.Now().UTC())
	if err != nil {
		h.writeAlertRepoError(w, err, "failed to expire alert silence")
		return
	}
	if expired.Matchers == nil {
		expired.Matchers = []domain.AlertLabelMatcher{}
	}

	h.triggerSync()
	h.emitAlertEvent("silence_changed", derefString(expired.RuleID), derefString(expired.DeviceID), "", "")
	h.recordSilenceAuditLog(r, "monitoring_alert_silence.expired", expired)

	json.NewEncoder(w).Encode(expired)
}

// --- Notification Channels CRUD & Test ---

// HandleListChannels handles GET/HEAD /api/v1/monitoring/alerts/channels.
// Callers with datasources:manage receive full NotificationChannelPublicView items (redacted: false);
// callers with alerts:manage only receive minimal NotificationChannelSummaryView items (redacted: true).
func (h *MonitoringAlertsHandler) HandleListChannels(w http.ResponseWriter, r *http.Request) {
	if h.repo == nil {
		writeAlertingNotConfigured(w)
		return
	}

	rows, err := h.repo.ListNotificationChannels(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to list notification channels", err)
		return
	}

	if callerHasPermission(r, domain.PermissionDatasourcesManage) {
		items := make([]domain.NotificationChannelPublicView, 0, len(rows))
		for _, row := range rows {
			items = append(items, row.PublicView())
		}
		json.NewEncoder(w).Encode(map[string]any{
			"items":    items,
			"redacted": false,
		})
		return
	}

	items := make([]domain.NotificationChannelSummaryView, 0, len(rows))
	for _, row := range rows {
		items = append(items, row.SummaryView())
	}
	json.NewEncoder(w).Encode(map[string]any{
		"items":    items,
		"redacted": true,
	})
}

// HandleGetChannel handles GET/HEAD /api/v1/monitoring/alerts/channels/{channelID}.
func (h *MonitoringAlertsHandler) HandleGetChannel(w http.ResponseWriter, r *http.Request) {
	if h.repo == nil {
		writeAlertingNotConfigured(w)
		return
	}

	id, ok := extractMonitoringAlertChannelID(w, r.URL.Path)
	if !ok {
		return
	}

	ch, err := h.repo.GetNotificationChannelByID(r.Context(), id)
	if err != nil {
		h.writeAlertRepoError(w, err, "failed to load notification channel")
		return
	}

	json.NewEncoder(w).Encode(ch.PublicView())
}

// HandleCreateChannel handles POST /api/v1/monitoring/alerts/channels.
func (h *MonitoringAlertsHandler) HandleCreateChannel(w http.ResponseWriter, r *http.Request) {
	if h.repo == nil {
		writeAlertingNotConfigured(w)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, monitoringAlertsMaxBodyBytes)
	var req createNotificationChannelRequest
	if !decodeJSON(w, r, &req) {
		return
	}

	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	actorID := authenticatedActorID(r)
	ch := domain.NotificationChannel{
		Name:      req.Name,
		Type:      req.Type,
		Enabled:   enabled,
		Config:    req.Config,
		CreatedBy: actorID,
		UpdatedBy: actorID,
	}

	if err := ch.Validate(); err != nil {
		writeMonitoringCodeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}

	var secrets domain.NotificationChannelSecrets
	if req.Secrets != nil {
		secrets = req.Secrets.Clone()
	}
	normalizedSecrets, err := secrets.NormalizeAndValidate(ch.Type)
	if err != nil {
		writeMonitoringCodeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	if err := normalizedSecrets.ValidateWithConfig(ch.Type, ch.Config); err != nil {
		writeMonitoringCodeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}

	if err := validateChannelSSRF(ch.Type, ch.Config, &normalizedSecrets); err != nil {
		writeSSRFValidationError(w, err)
		return
	}

	var secretsPtr *domain.NotificationChannelSecrets
	if !normalizedSecrets.IsEmpty() {
		secretsPtr = &normalizedSecrets
	}

	created, err := h.repo.CreateNotificationChannel(r.Context(), domain.NotificationChannelWrite{
		Channel: ch,
		Secrets: secretsPtr,
	})
	if err != nil {
		h.writeAlertRepoError(w, err, "failed to create notification channel")
		return
	}

	h.recordChannelAuditLog(r, "monitoring_notification_channel.created", created, nil)
	w.WriteHeader(http.StatusCreated)
	json.NewEncoder(w).Encode(created.PublicView())
}

// HandleUpdateChannel handles PUT /api/v1/monitoring/alerts/channels/{channelID}.
func (h *MonitoringAlertsHandler) HandleUpdateChannel(w http.ResponseWriter, r *http.Request) {
	if h.repo == nil {
		writeAlertingNotConfigured(w)
		return
	}

	id, ok := extractMonitoringAlertChannelID(w, r.URL.Path)
	if !ok {
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, monitoringAlertsMaxBodyBytes)
	var req updateNotificationChannelRequest
	if !decodeJSON(w, r, &req) {
		return
	}

	existing, err := h.repo.GetNotificationChannelByID(r.Context(), id)
	if err != nil {
		h.writeAlertRepoError(w, err, "failed to load notification channel")
		return
	}

	updated := *existing
	if req.Name != nil {
		updated.Name = *req.Name
	}
	if req.Enabled != nil {
		updated.Enabled = *req.Enabled
	}
	if req.Config != nil {
		updated.Config = *req.Config
	}
	updated.UpdatedBy = authenticatedActorID(r)

	if err := updated.Validate(); err != nil {
		writeMonitoringCodeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}

	hasIncomingSecrets := req.Secrets != nil && !req.Secrets.IsEmpty()
	if req.ClearSecret && hasIncomingSecrets {
		writeMonitoringCodeError(w, http.StatusBadRequest, "invalid_request", "clear_secret cannot be combined with non-empty secrets")
		return
	}

	var secretsPtr *domain.NotificationChannelSecrets
	if hasIncomingSecrets {
		normalizedSecrets, normErr := req.Secrets.NormalizeAndValidate(updated.Type)
		if normErr != nil {
			writeMonitoringCodeError(w, http.StatusBadRequest, "invalid_request", normErr.Error())
			return
		}
		if normalizedSecrets.IsEmpty() {
			writeMonitoringCodeError(w, http.StatusBadRequest, "invalid_request", "secrets payload contains no valid secret fields for channel type")
			return
		}
		if existing.Type == domain.NotificationChannelTypeWebhook &&
			updated.Type == domain.NotificationChannelTypeWebhook &&
			strings.TrimSpace(existing.EncryptedSecret) != "" &&
			!req.ClearSecret &&
			(normalizedSecrets.WebhookAuthHeader == "" || normalizedSecrets.WebhookSecret == "") {
			stored, decErr := h.repo.DecryptNotificationChannelSecrets(r.Context(), existing)
			if decErr != nil {
				writeError(w, http.StatusInternalServerError, "failed to decrypt existing notification channel secrets", decErr)
				return
			}
			reusesAuth := normalizedSecrets.WebhookAuthHeader == "" && stored.WebhookAuthHeader != ""
			reusesHMAC := normalizedSecrets.WebhookSecret == "" && stored.WebhookSecret != ""
			if reusesAuth || reusesHMAC {
				if err := notifier.CheckChannelSecretOriginBinding(*existing, updated.Type, updated.Config); err != nil {
					writeMonitoringCodeError(w, http.StatusBadRequest, "origin_changed", err.Error())
					return
				}
				if reusesAuth {
					normalizedSecrets.WebhookAuthHeader = stored.WebhookAuthHeader
				}
				if reusesHMAC {
					normalizedSecrets.WebhookSecret = stored.WebhookSecret
				}
			}
		}
		if cfgErr := normalizedSecrets.ValidateWithConfig(updated.Type, updated.Config); cfgErr != nil {
			writeMonitoringCodeError(w, http.StatusBadRequest, "invalid_request", cfgErr.Error())
			return
		}
		secretsPtr = &normalizedSecrets
	} else if req.ClearSecret {
		if updated.Type == domain.NotificationChannelTypeTelegram || updated.Type == domain.NotificationChannelTypeSlack {
			writeMonitoringCodeError(w, http.StatusBadRequest, "invalid_request", fmt.Sprintf("secret cannot be cleared for %s channels", updated.Type))
			return
		}
	} else if strings.TrimSpace(existing.EncryptedSecret) != "" {
		if err := notifier.CheckChannelSecretOriginBinding(*existing, updated.Type, updated.Config); err != nil {
			writeMonitoringCodeError(w, http.StatusBadRequest, "origin_changed", err.Error())
			return
		}
	}

	if err := validateChannelSSRF(updated.Type, updated.Config, secretsPtr); err != nil {
		writeSSRFValidationError(w, err)
		return
	}

	saved, err := h.repo.UpdateNotificationChannel(r.Context(), existing.ID, domain.NotificationChannelWrite{
		Channel:     updated,
		Secrets:     secretsPtr,
		ClearSecret: req.ClearSecret,
	})
	if err != nil {
		h.writeAlertRepoError(w, err, "failed to update notification channel")
		return
	}

	h.recordChannelAuditLog(r, "monitoring_notification_channel.updated", saved, nil)
	json.NewEncoder(w).Encode(saved.PublicView())
}

// HandleDeleteChannel handles DELETE /api/v1/monitoring/alerts/channels/{channelID}.
func (h *MonitoringAlertsHandler) HandleDeleteChannel(w http.ResponseWriter, r *http.Request) {
	if h.repo == nil {
		writeAlertingNotConfigured(w)
		return
	}

	id, ok := extractMonitoringAlertChannelID(w, r.URL.Path)
	if !ok {
		return
	}

	existing, err := h.repo.GetNotificationChannelByID(r.Context(), id)
	if err != nil {
		h.writeAlertRepoError(w, err, "failed to load notification channel")
		return
	}

	if err := h.repo.DeleteNotificationChannel(r.Context(), existing.ID); err != nil {
		h.writeAlertRepoError(w, err, "failed to delete notification channel")
		return
	}

	h.recordChannelAuditLog(r, "monitoring_notification_channel.deleted", existing, nil)
	w.WriteHeader(http.StatusNoContent)
}

// HandleTestChannelDraft handles POST /api/v1/monitoring/alerts/channels/test.
func (h *MonitoringAlertsHandler) HandleTestChannelDraft(w http.ResponseWriter, r *http.Request) {
	if h.notifier == nil {
		writeAlertingNotConfigured(w)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, monitoringAlertsMaxBodyBytes)
	var req testNotificationChannelDraftRequest
	if !decodeJSON(w, r, &req) {
		return
	}

	result, err := h.notifier.TestDraftChannel(r.Context(), notifier.DraftChannelTestInput{
		ChannelID:   strings.TrimSpace(req.ChannelID),
		Name:        req.Name,
		Type:        req.Type,
		Config:      req.Config,
		Secrets:     req.Secrets,
		ClearSecret: req.ClearSecret,
	})
	if err != nil {
		h.writeNotifierTestError(w, err, "failed to test notification channel draft")
		return
	}

	draftForAudit := &domain.NotificationChannel{
		ID:     strings.TrimSpace(req.ChannelID),
		Name:   strings.TrimSpace(req.Name),
		Type:   req.Type,
		Config: req.Config,
	}
	h.recordChannelAuditLog(r, "monitoring_notification_channel.draft_tested", draftForAudit, map[string]any{
		"ok":         result.OK,
		"status":     result.Status,
		"latency_ms": result.LatencyMS,
	})
	json.NewEncoder(w).Encode(result)
}

// HandleTestChannelByID handles POST /api/v1/monitoring/alerts/channels/{channelID}/test.
func (h *MonitoringAlertsHandler) HandleTestChannelByID(w http.ResponseWriter, r *http.Request) {
	if h.notifier == nil {
		writeAlertingNotConfigured(w)
		return
	}

	id, ok := extractMonitoringAlertChannelTestID(w, r.URL.Path)
	if !ok {
		return
	}

	result, err := h.notifier.TestChannel(r.Context(), id)
	if err != nil {
		h.writeNotifierTestError(w, err, "failed to test notification channel")
		return
	}

	var chForAudit *domain.NotificationChannel
	if h.repo != nil {
		if ch, getErr := h.repo.GetNotificationChannelByID(r.Context(), id); getErr == nil {
			chForAudit = ch
		}
	}
	if chForAudit == nil {
		chForAudit = &domain.NotificationChannel{ID: id}
	}
	h.recordChannelAuditLog(r, "monitoring_notification_channel.tested", chForAudit, map[string]any{
		"ok":         result.OK,
		"status":     result.Status,
		"latency_ms": result.LatencyMS,
	})
	json.NewEncoder(w).Encode(result)
}

// --- Helpers ---

func (h *MonitoringAlertsHandler) lookupRule(ctx context.Context, id string) (*domain.AlertRule, error) {
	rule, err := h.repo.GetAlertRuleByID(ctx, id)
	if err == nil {
		return rule, nil
	}
	if !errors.Is(err, domain.ErrAlertRuleNotFound) {
		return nil, err
	}
	return h.repo.GetAlertRuleByUID(ctx, id)
}

func (h *MonitoringAlertsHandler) triggerSync() {
	if h.evaluator != nil {
		h.evaluator.TriggerImmediateSync()
	}
}

func (h *MonitoringAlertsHandler) emitAlertEvent(eventType, ruleID, deviceID, severity, state string) {
	if h.broadcastEvent == nil {
		return
	}
	h.broadcastEvent(ws.NewMonitoringAlertEventMessage(ws.MonitoringAlertEventPayload{
		EventType:  eventType,
		RuleID:     ruleID,
		DeviceID:   deviceID,
		Severity:   severity,
		State:      state,
		OccurredAt: time.Now().UTC().Format(time.RFC3339),
	}))
}

func (h *MonitoringAlertsHandler) writeAlertRepoError(w http.ResponseWriter, err error, fallbackMsg string) {
	switch {
	case errors.Is(err, domain.ErrAlertRuleNotFound):
		writeMonitoringCodeError(w, http.StatusNotFound, "alert_rule_not_found", "alert rule not found")
	case errors.Is(err, domain.ErrAlertRuleConflict):
		writeMonitoringCodeError(w, http.StatusConflict, "alert_rule_conflict", "alert rule with this uid already exists")
	case errors.Is(err, domain.ErrAlertRuleBuiltinProtected):
		writeMonitoringCodeError(w, http.StatusBadRequest, "builtin_rule_protected", err.Error())
	case errors.Is(err, domain.ErrAlertSilenceNotFound):
		writeMonitoringCodeError(w, http.StatusNotFound, "silence_not_found", "alert silence not found")
	case errors.Is(err, domain.ErrNotificationChannelNotFound):
		writeMonitoringCodeError(w, http.StatusNotFound, "channel_not_found", "notification channel not found")
	case errors.Is(err, domain.ErrNotificationChannelConflict):
		writeMonitoringCodeError(w, http.StatusConflict, "channel_conflict", "notification channel with this name already exists")
	case errors.Is(err, domain.ErrAlertReferenceNotFound):
		writeMonitoringCodeError(w, http.StatusBadRequest, "invalid_request", err.Error())
	default:
		writeError(w, http.StatusInternalServerError, fallbackMsg, err)
	}
}

func (h *MonitoringAlertsHandler) writeNotifierTestError(w http.ResponseWriter, err error, fallbackMsg string) {
	switch {
	case errors.Is(err, notifier.ErrChannelNotFound), errors.Is(err, domain.ErrNotificationChannelNotFound):
		writeMonitoringCodeError(w, http.StatusNotFound, "channel_not_found", "notification channel not found")
	case errors.Is(err, notifier.ErrOriginChanged):
		writeMonitoringCodeError(w, http.StatusBadRequest, "origin_changed", err.Error())
	case errors.Is(err, notifier.ErrInvalidChannel):
		writeMonitoringCodeError(w, http.StatusBadRequest, "invalid_request", err.Error())
	case errors.Is(err, security.ErrBlockedHost), errors.Is(err, security.ErrInvalidURL):
		writeSSRFValidationError(w, err)
	default:
		writeError(w, http.StatusInternalServerError, fallbackMsg, err)
	}
}

func (h *MonitoringAlertsHandler) recordRuleAuditLog(r *http.Request, action string, rule *domain.AlertRule) {
	if h.auditLogs == nil || rule == nil {
		return
	}
	metadata := map[string]any{
		"id":            rule.ID,
		"uid":           rule.UID,
		"name":          rule.Name,
		"kind":          rule.Kind,
		"severity":      rule.Severity,
		"enabled":       rule.Enabled,
		"is_builtin":    rule.IsBuiltin,
		"channel_count": len(rule.ChannelIDs),
	}
	h.appendAuditLog(r, action, "monitoring_alert_rule", rule.ID, metadata)
}

func (h *MonitoringAlertsHandler) recordSilenceAuditLog(r *http.Request, action string, silence *domain.AlertSilence) {
	if h.auditLogs == nil || silence == nil {
		return
	}
	metadata := map[string]any{
		"id":            silence.ID,
		"rule_id":       derefString(silence.RuleID),
		"device_id":     derefString(silence.DeviceID),
		"area_id":       derefString(silence.AreaID),
		"matcher_count": len(silence.Matchers),
		"starts_at":     silence.StartsAt.UTC().Format(time.RFC3339),
		"ends_at":       silence.EndsAt.UTC().Format(time.RFC3339),
	}
	h.appendAuditLog(r, action, "monitoring_alert_silence", silence.ID, metadata)
}

func (h *MonitoringAlertsHandler) recordChannelAuditLog(
	r *http.Request,
	action string,
	ch *domain.NotificationChannel,
	extra map[string]any,
) {
	if h.auditLogs == nil || ch == nil {
		return
	}
	// Never include EncryptedSecret, raw query strings, tokens, passwords, HMAC secrets, or Slack URLs.
	metadata := map[string]any{
		"id":         ch.ID,
		"name":       ch.Name,
		"type":       ch.Type,
		"enabled":    ch.Enabled,
		"has_secret": strings.TrimSpace(ch.EncryptedSecret) != "",
	}
	switch ch.Type {
	case domain.NotificationChannelTypeWebhook:
		if strings.TrimSpace(ch.Config.WebhookURL) != "" {
			metadata["target_redacted"] = security.RedactURLForLog(ch.Config.WebhookURL)
		}
	case domain.NotificationChannelTypeTelegram:
		if strings.TrimSpace(ch.Config.TelegramAPIBaseURL) != "" {
			metadata["target_redacted"] = security.RedactURLForLog(ch.Config.TelegramAPIBaseURL)
		}
	case domain.NotificationChannelTypeEmail:
		if strings.TrimSpace(ch.Config.SMTPHost) != "" {
			metadata["smtp_host"] = ch.Config.SMTPHost
			metadata["smtp_port"] = ch.Config.SMTPPort
			metadata["smtp_tls_mode"] = ch.Config.SMTPTLSMode
		}
	}
	for k, v := range extra {
		metadata[k] = v
	}
	h.appendAuditLog(r, action, "monitoring_notification_channel", ch.ID, metadata)
}

func (h *MonitoringAlertsHandler) appendAuditLog(
	r *http.Request,
	action, resource, resourceID string,
	metadata map[string]any,
) {
	metadataBytes, err := json.Marshal(metadata)
	if err != nil {
		log.Printf("monitoring alerts audit metadata marshal failed: %v", err)
		return
	}
	var actorUserID *uuid.UUID
	if user, ok := AuthenticatedUserFromRequest(r); ok && user.User.User.ID != uuid.Nil {
		id := user.User.User.ID
		actorUserID = &id
	}
	entry := domain.AuditLog{
		ID:           uuid.New(),
		ActorUserID:  actorUserID,
		TargetUserID: actorUserID,
		Action:       action,
		Resource:     resource,
		ResourceID:   resourceID,
		MetadataJSON: string(metadataBytes),
		IPAddress:    clientIPAddress(r),
		UserAgent:    r.UserAgent(),
		CreatedAt:    time.Now().UTC(),
	}
	if err := h.auditLogs.AppendAuditLog(context.WithoutCancel(r.Context()), &entry); err != nil {
		log.Printf("monitoring alerts audit log write failed: %v", err)
	}
}

func validateChannelSSRF(
	chType domain.NotificationChannelType,
	cfg domain.NotificationChannelConfig,
	secrets *domain.NotificationChannelSecrets,
) error {
	policy := security.ExternalDatasourceURLPolicy()
	switch chType {
	case domain.NotificationChannelTypeWebhook:
		if _, err := security.ValidateWebhookURL(cfg.WebhookURL, policy); err != nil {
			return err
		}
	case domain.NotificationChannelTypeTelegram:
		if strings.TrimSpace(cfg.TelegramAPIBaseURL) != "" {
			if _, err := security.ValidateHTTPURL(cfg.TelegramAPIBaseURL, policy); err != nil {
				return err
			}
		}
	case domain.NotificationChannelTypeSlack:
		if secrets != nil && strings.TrimSpace(secrets.SlackWebhookURL) != "" {
			if _, err := security.ValidateWebhookURL(secrets.SlackWebhookURL, policy); err != nil {
				return err
			}
		}
	case domain.NotificationChannelTypeEmail:
		host := strings.TrimSpace(cfg.SMTPHost)
		if host != "" {
			port := cfg.SMTPPort
			if port <= 0 {
				port = domain.SMTPDefaultPort
			}
			probeURL := "http://" + net.JoinHostPort(host, strconv.Itoa(port))
			if _, err := security.ValidateHTTPURL(probeURL, policy); err != nil {
				return err
			}
		}
	}
	return nil
}

func isSystemLogSourceType(sourceType string) bool {
	switch strings.ToLower(strings.TrimSpace(sourceType)) {
	case "theia_backend", "all":
		return true
	default:
		return false
	}
}

func normalizeRuleCollections(rule *domain.AlertRule) {
	if rule == nil {
		return
	}
	if rule.Labels == nil {
		rule.Labels = map[string]string{}
	}
	if rule.Annotations == nil {
		rule.Annotations = map[string]string{}
	}
	if rule.ChannelIDs == nil {
		rule.ChannelIDs = []string{}
	}
}

func parseAlertInstanceStatesParam(w http.ResponseWriter, raw string) ([]domain.AlertInstanceState, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, true
	}
	parts := strings.Split(trimmed, ",")
	states := make([]domain.AlertInstanceState, 0, len(parts))
	for _, part := range parts {
		s := domain.AlertInstanceState(strings.ToLower(strings.TrimSpace(part)))
		if s == "" {
			continue
		}
		switch s {
		case domain.AlertInstanceStatePending, domain.AlertInstanceStateFiring, domain.AlertInstanceStateResolved:
			states = append(states, s)
		default:
			writeMonitoringCodeError(w, http.StatusBadRequest, "invalid_request", fmt.Sprintf("unsupported state %q", part))
			return nil, false
		}
	}
	return states, true
}

func parseAlertSeverityParam(w http.ResponseWriter, raw string) (domain.AlertSeverity, bool) {
	trimmed := strings.ToLower(strings.TrimSpace(raw))
	if trimmed == "" {
		return "", true
	}
	switch domain.AlertSeverity(trimmed) {
	case domain.AlertSeverityCritical, domain.AlertSeverityWarning, domain.AlertSeverityInfo:
		return domain.AlertSeverity(trimmed), true
	default:
		writeMonitoringCodeError(w, http.StatusBadRequest, "invalid_request", fmt.Sprintf("unsupported severity %q", raw))
		return "", false
	}
}

func parseAlertHistoryEventTypeParam(w http.ResponseWriter, raw string) (domain.AlertHistoryEventType, bool) {
	trimmed := strings.ToLower(strings.TrimSpace(raw))
	if trimmed == "" {
		return "", true
	}
	switch domain.AlertHistoryEventType(trimmed) {
	case domain.AlertHistoryEventFiring,
		domain.AlertHistoryEventResolved,
		domain.AlertHistoryEventSilenced,
		domain.AlertHistoryEventNotificationSent,
		domain.AlertHistoryEventNotificationFailed:
		return domain.AlertHistoryEventType(trimmed), true
	default:
		writeMonitoringCodeError(w, http.StatusBadRequest, "invalid_request", fmt.Sprintf("unsupported event_type %q", raw))
		return "", false
	}
}

func parseOptionalBoolParam(w http.ResponseWriter, name, raw string) (*bool, bool) {
	trimmed := strings.ToLower(strings.TrimSpace(raw))
	if trimmed == "" {
		return nil, true
	}
	switch trimmed {
	case "true", "1":
		v := true
		return &v, true
	case "false", "0":
		v := false
		return &v, true
	default:
		writeMonitoringCodeError(w, http.StatusBadRequest, "invalid_request", fmt.Sprintf("%s must be 'true' or 'false'", name))
		return nil, false
	}
}

func parseOptionalTimeParam(w http.ResponseWriter, name, raw string) (*time.Time, bool) {
	if raw == "" {
		return nil, true
	}
	if parsed, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		utc := parsed.UTC()
		return &utc, true
	}
	if parsed, err := time.Parse(time.RFC3339, raw); err == nil {
		utc := parsed.UTC()
		return &utc, true
	}
	writeMonitoringCodeError(w, http.StatusBadRequest, "invalid_request", fmt.Sprintf("%s must be an RFC3339 timestamp", name))
	return nil, false
}

func extractMonitoringAlertRuleID(w http.ResponseWriter, path string) (string, bool) {
	id := strings.TrimSpace(strings.TrimPrefix(path, monitoringAlertRulesPathPrefix))
	if id == "" || strings.Contains(id, "/") {
		writeMonitoringCodeError(w, http.StatusNotFound, "alert_rule_not_found", "alert rule not found")
		return "", false
	}
	return id, true
}

func extractMonitoringAlertRuleTestID(w http.ResponseWriter, path string) (string, bool) {
	rest := strings.TrimPrefix(path, monitoringAlertRulesPathPrefix)
	if !strings.HasSuffix(rest, "/test") {
		writeMonitoringCodeError(w, http.StatusNotFound, "alert_rule_not_found", "alert rule not found")
		return "", false
	}
	id := strings.TrimSpace(strings.TrimSuffix(rest, "/test"))
	if id == "" || strings.Contains(id, "/") {
		writeMonitoringCodeError(w, http.StatusNotFound, "alert_rule_not_found", "alert rule not found")
		return "", false
	}
	return id, true
}

func extractMonitoringAlertSilenceID(w http.ResponseWriter, path string) (string, bool) {
	id := strings.TrimSpace(strings.TrimPrefix(path, monitoringAlertSilencesPathPrefix))
	if id == "" || strings.Contains(id, "/") {
		writeMonitoringCodeError(w, http.StatusNotFound, "silence_not_found", "alert silence not found")
		return "", false
	}
	return id, true
}

func extractMonitoringAlertChannelID(w http.ResponseWriter, path string) (string, bool) {
	id := strings.TrimSpace(strings.TrimPrefix(path, monitoringAlertChannelsPathPrefix))
	if id == "" || strings.Contains(id, "/") {
		writeMonitoringCodeError(w, http.StatusNotFound, "channel_not_found", "notification channel not found")
		return "", false
	}
	return id, true
}

func extractMonitoringAlertChannelTestID(w http.ResponseWriter, path string) (string, bool) {
	rest := strings.TrimPrefix(path, monitoringAlertChannelsPathPrefix)
	if !strings.HasSuffix(rest, "/test") {
		writeMonitoringCodeError(w, http.StatusNotFound, "channel_not_found", "notification channel not found")
		return "", false
	}
	id := strings.TrimSpace(strings.TrimSuffix(rest, "/test"))
	if id == "" || strings.Contains(id, "/") {
		writeMonitoringCodeError(w, http.StatusNotFound, "channel_not_found", "notification channel not found")
		return "", false
	}
	return id, true
}

func writeAlertingNotConfigured(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusServiceUnavailable)
	json.NewEncoder(w).Encode(map[string]any{
		"error":      "Monitoring alerting is not configured",
		"code":       "alerting_not_configured",
		"configured": false,
	})
}
