package api

// This file defines HTTP handlers for the Milestone 3 Monitoring Datasources CRUD
// and connectivity test endpoints.

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/lollinoo/theia/internal/domain"
	"github.com/lollinoo/theia/internal/monitoringquery"
	"github.com/lollinoo/theia/internal/security"
)

const monitoringDatasourcesPathPrefix = "/api/v1/monitoring/datasources/"

// monitoringDatasourceTester is the narrow query-service contract needed by datasource CRUD handlers.
type monitoringDatasourceTester interface {
	TestDatasourceByID(ctx context.Context, datasourceID string) (monitoringquery.ConnectionTestResult, error)
	TestDraftDatasource(ctx context.Context, input monitoringquery.DraftDatasourceTestInput) (monitoringquery.ConnectionTestResult, error)
	InvalidateDatasource(id string)
}

// MonitoringDatasourceListResponse is the GET /api/v1/monitoring/datasources response payload.
type MonitoringDatasourceListResponse struct {
	Items               []domain.DatasourcePublicView `json:"items"`
	LegacyPrometheusURL string                        `json:"legacy_prometheus_url,omitempty"`
}

type createMonitoringDatasourceRequest struct {
	UID            string                        `json:"uid,omitempty"`
	Name           string                        `json:"name"`
	Kind           domain.DatasourceKind         `json:"kind"`
	Type           domain.DatasourceType         `json:"type"`
	URL            string                        `json:"url"`
	IsDefault      bool                          `json:"is_default"`
	AuthType       domain.DatasourceAuthType     `json:"auth_type"`
	BasicUsername  string                        `json:"basic_username,omitempty"`
	TLSSkipVerify  bool                          `json:"tls_skip_verify"`
	TimeoutSeconds int                           `json:"timeout_seconds,omitempty"`
	Extra          domain.DatasourceExtraConfig  `json:"extra,omitempty"`
	Secrets        *domain.DatasourceAuthSecrets `json:"secrets,omitempty"`
}

type updateMonitoringDatasourceRequest struct {
	UID            *string                       `json:"uid,omitempty"`
	Name           *string                       `json:"name,omitempty"`
	Kind           *domain.DatasourceKind        `json:"kind,omitempty"`
	Type           *domain.DatasourceType        `json:"type,omitempty"`
	URL            *string                       `json:"url,omitempty"`
	IsDefault      *bool                         `json:"is_default,omitempty"`
	AuthType       *domain.DatasourceAuthType    `json:"auth_type,omitempty"`
	BasicUsername  *string                       `json:"basic_username,omitempty"`
	TLSSkipVerify  *bool                         `json:"tls_skip_verify,omitempty"`
	TimeoutSeconds *int                          `json:"timeout_seconds,omitempty"`
	Extra          *domain.DatasourceExtraConfig `json:"extra,omitempty"`
	Secrets        *domain.DatasourceAuthSecrets `json:"secrets,omitempty"`
	ClearSecret    bool                          `json:"clear_secret,omitempty"`
}

type testDraftDatasourceRequest struct {
	DatasourceID   string                        `json:"datasource_id,omitempty"`
	Name           string                        `json:"name,omitempty"`
	Kind           domain.DatasourceKind         `json:"kind"`
	Type           domain.DatasourceType         `json:"type"`
	URL            string                        `json:"url"`
	AuthType       domain.DatasourceAuthType     `json:"auth_type"`
	BasicUsername  string                        `json:"basic_username,omitempty"`
	TLSSkipVerify  bool                          `json:"tls_skip_verify"`
	TimeoutSeconds int                           `json:"timeout_seconds,omitempty"`
	Extra          domain.DatasourceExtraConfig  `json:"extra,omitempty"`
	Secrets        *domain.DatasourceAuthSecrets `json:"secrets,omitempty"`
	ClearSecret    bool                          `json:"clear_secret,omitempty"`
}

// MonitoringDatasourcesHandler serves CRUD and connection-test routes for monitoring datasources.
type MonitoringDatasourcesHandler struct {
	repo         domain.MonitoringDatasourceRepository
	querySvc     monitoringDatasourceTester
	settingsRepo domain.SettingsRepository
	auditLogs    domain.AuditLogRepository
}

// NewMonitoringDatasourcesHandler creates a MonitoringDatasourcesHandler.
func NewMonitoringDatasourcesHandler(
	repo domain.MonitoringDatasourceRepository,
	querySvc *monitoringquery.Service,
	settingsRepo domain.SettingsRepository,
	auditLogs domain.AuditLogRepository,
) *MonitoringDatasourcesHandler {
	var tester monitoringDatasourceTester
	if querySvc != nil {
		tester = querySvc
	}
	return &MonitoringDatasourcesHandler{
		repo:         repo,
		querySvc:     tester,
		settingsRepo: settingsRepo,
		auditLogs:    auditLogs,
	}
}

// HandleList handles GET/HEAD /api/v1/monitoring/datasources.
func (h *MonitoringDatasourcesHandler) HandleList(w http.ResponseWriter, r *http.Request) {
	if h.repo == nil {
		writeDatasourceNotConfigured(w)
		return
	}

	rawKind := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("kind")))
	var kind domain.DatasourceKind
	switch rawKind {
	case "":
	case string(domain.DatasourceKindMetrics):
		kind = domain.DatasourceKindMetrics
	case string(domain.DatasourceKindLogs):
		kind = domain.DatasourceKindLogs
	default:
		writeMonitoringCodeError(w, http.StatusBadRequest, "invalid_request", "kind must be 'metrics' or 'logs'")
		return
	}

	rows, err := h.repo.List(r.Context(), kind)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to list monitoring datasources", err)
		return
	}

	items := make([]domain.DatasourcePublicView, 0, len(rows))
	for _, row := range rows {
		items = append(items, row.PublicView())
	}

	resp := MonitoringDatasourceListResponse{
		Items: items,
	}
	if kind == "" || kind == domain.DatasourceKindMetrics {
		resp.LegacyPrometheusURL = h.resolveLegacyPrometheusURL(rows)
	}

	json.NewEncoder(w).Encode(resp)
}

// HandleGet handles GET/HEAD /api/v1/monitoring/datasources/{datasourceID}.
func (h *MonitoringDatasourcesHandler) HandleGet(w http.ResponseWriter, r *http.Request) {
	if h.repo == nil {
		writeDatasourceNotConfigured(w)
		return
	}

	id, ok := extractMonitoringDatasourceID(w, r.URL.Path)
	if !ok {
		return
	}

	ds, err := h.lookupDatasource(r.Context(), id)
	if err != nil {
		h.writeRepoError(w, err, "failed to load monitoring datasource")
		return
	}

	json.NewEncoder(w).Encode(ds.PublicView())
}

// HandleCreate handles POST /api/v1/monitoring/datasources.
func (h *MonitoringDatasourcesHandler) HandleCreate(w http.ResponseWriter, r *http.Request) {
	if h.repo == nil {
		writeDatasourceNotConfigured(w)
		return
	}

	var req createMonitoringDatasourceRequest
	if !decodeJSON(w, r, &req) {
		return
	}

	parsedURL, err := security.ValidateHTTPURL(req.URL, security.ExternalDatasourceURLPolicy())
	if err != nil {
		writeSSRFValidationError(w, err)
		return
	}

	ds := domain.MonitoringDatasource{
		UID:            req.UID,
		Name:           req.Name,
		Kind:           req.Kind,
		Type:           req.Type,
		URL:            parsedURL.String(),
		IsSystem:       false,
		IsDefault:      req.IsDefault,
		AuthType:       req.AuthType,
		BasicUsername:  req.BasicUsername,
		TLSSkipVerify:  req.TLSSkipVerify,
		TimeoutSeconds: req.TimeoutSeconds,
		Extra:          req.Extra,
	}
	if user, ok := AuthenticatedUserFromRequest(r); ok && user.User.User.ID != uuid.Nil {
		actorID := user.User.User.ID.String()
		ds.CreatedBy = &actorID
	}

	if err := ds.Validate(); err != nil {
		writeMonitoringCodeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}

	if ds.AuthType != domain.DatasourceAuthNone {
		if req.Secrets == nil || req.Secrets.IsEmpty() {
			writeMonitoringCodeError(w, http.StatusBadRequest, "invalid_request", "secrets are required for the selected auth_type")
			return
		}
		if _, _, err := req.Secrets.NormalizeAndValidate(ds.AuthType); err != nil {
			writeMonitoringCodeError(w, http.StatusBadRequest, "invalid_request", err.Error())
			return
		}
	}

	created, err := h.repo.Create(r.Context(), domain.MonitoringDatasourceWrite{
		Datasource: ds,
		Secrets:    req.Secrets,
	})
	if err != nil {
		h.writeRepoError(w, err, "failed to create monitoring datasource")
		return
	}

	h.recordAuditLog(r, "monitoring.datasource_created", created)
	w.WriteHeader(http.StatusCreated)
	json.NewEncoder(w).Encode(created.PublicView())
}

// HandleUpdate handles PUT /api/v1/monitoring/datasources/{datasourceID}.
func (h *MonitoringDatasourcesHandler) HandleUpdate(w http.ResponseWriter, r *http.Request) {
	if h.repo == nil {
		writeDatasourceNotConfigured(w)
		return
	}

	id, ok := extractMonitoringDatasourceID(w, r.URL.Path)
	if !ok {
		return
	}

	var req updateMonitoringDatasourceRequest
	if !decodeJSON(w, r, &req) {
		return
	}

	existing, err := h.lookupDatasource(r.Context(), id)
	if err != nil {
		h.writeRepoError(w, err, "failed to load monitoring datasource")
		return
	}

	if existing.IsSystem {
		h.handleUpdateSystemDatasource(w, r, existing, req)
		return
	}

	updated := *existing
	if req.UID != nil && strings.TrimSpace(*req.UID) != "" {
		updated.UID = *req.UID
	}
	if req.Name != nil {
		updated.Name = *req.Name
	}
	if req.Kind != nil && strings.TrimSpace(string(*req.Kind)) != "" {
		normalizedKind := domain.DatasourceKind(strings.ToLower(strings.TrimSpace(string(*req.Kind))))
		if normalizedKind != existing.Kind {
			writeMonitoringCodeError(w, http.StatusBadRequest, "invalid_request", "monitoring datasource kind cannot be changed")
			return
		}
		updated.Kind = normalizedKind
	}
	if req.Type != nil {
		updated.Type = *req.Type
	}
	if req.URL != nil {
		updated.URL = *req.URL
	}
	if req.IsDefault != nil {
		updated.IsDefault = *req.IsDefault
	}
	if req.AuthType != nil {
		updated.AuthType = *req.AuthType
	}
	if req.BasicUsername != nil {
		updated.BasicUsername = *req.BasicUsername
	}
	if req.TLSSkipVerify != nil {
		updated.TLSSkipVerify = *req.TLSSkipVerify
	}
	if req.TimeoutSeconds != nil {
		updated.TimeoutSeconds = *req.TimeoutSeconds
	}
	if req.Extra != nil {
		updated.Extra = *req.Extra
	}

	if existing.IsDefault && !updated.IsDefault {
		writeMonitoringCodeError(w, http.StatusBadRequest, "invalid_request", "cannot unset active default datasource directly; set another datasource as default instead")
		return
	}

	parsedURL, err := security.ValidateHTTPURL(updated.URL, security.ExternalDatasourceURLPolicy())
	if err != nil {
		writeSSRFValidationError(w, err)
		return
	}
	updated.URL = parsedURL.String()

	if err := updated.Validate(); err != nil {
		writeMonitoringCodeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}

	if updated.AuthType != domain.DatasourceAuthNone {
		if req.Secrets != nil && !req.Secrets.IsEmpty() {
			if _, _, err := req.Secrets.NormalizeAndValidate(updated.AuthType); err != nil {
				writeMonitoringCodeError(w, http.StatusBadRequest, "invalid_request", err.Error())
				return
			}
		} else if !req.ClearSecret {
			if updated.AuthType != existing.AuthType {
				writeMonitoringCodeError(w, http.StatusBadRequest, "invalid_request", "secrets are required when changing auth_type")
				return
			}
			if strings.TrimSpace(existing.EncryptedSecret) != "" && !security.SameHTTPOrigin(existing.URL, updated.URL) {
				writeMonitoringCodeError(w, http.StatusBadRequest, "invalid_request", "datasource URL origin changed; re-enter credentials to preserve authentication")
				return
			}
		}
	}

	saved, err := h.repo.Update(r.Context(), existing.ID, domain.MonitoringDatasourceWrite{
		Datasource:  updated,
		Secrets:     req.Secrets,
		ClearSecret: req.ClearSecret,
	})
	if err != nil {
		h.writeRepoError(w, err, "failed to update monitoring datasource")
		return
	}

	h.invalidateDatasourceCache(existing)
	h.recordAuditLog(r, "monitoring.datasource_updated", saved)
	json.NewEncoder(w).Encode(saved.PublicView())
}

func (h *MonitoringDatasourcesHandler) handleUpdateSystemDatasource(
	w http.ResponseWriter,
	r *http.Request,
	existing *domain.MonitoringDatasource,
	req updateMonitoringDatasourceRequest,
) {
	if systemDatasourceMutationDisallowed(existing, req) {
		writeMonitoringCodeError(
			w,
			http.StatusBadRequest,
			"system_datasource_protected",
			"bundled system datasources cannot be modified except setting is_default=true",
		)
		return
	}

	if req.IsDefault != nil && !*req.IsDefault {
		if existing.IsDefault {
			writeMonitoringCodeError(
				w,
				http.StatusBadRequest,
				"system_datasource_protected",
				"cannot unset active default datasource directly; set another datasource as default instead",
			)
			return
		}
		json.NewEncoder(w).Encode(existing.PublicView())
		return
	}

	if req.IsDefault == nil {
		json.NewEncoder(w).Encode(existing.PublicView())
		return
	}

	saved, err := h.repo.SetDefault(r.Context(), existing.ID)
	if err != nil {
		h.writeRepoError(w, err, "failed to set default monitoring datasource")
		return
	}

	h.invalidateDatasourceCache(existing)
	h.recordAuditLog(r, "monitoring.datasource_updated", saved)
	json.NewEncoder(w).Encode(saved.PublicView())
}

// HandleDelete handles DELETE /api/v1/monitoring/datasources/{datasourceID}.
func (h *MonitoringDatasourcesHandler) HandleDelete(w http.ResponseWriter, r *http.Request) {
	if h.repo == nil {
		writeDatasourceNotConfigured(w)
		return
	}

	id, ok := extractMonitoringDatasourceID(w, r.URL.Path)
	if !ok {
		return
	}

	existing, err := h.lookupDatasource(r.Context(), id)
	if err != nil {
		h.writeRepoError(w, err, "failed to load monitoring datasource")
		return
	}
	if existing.IsSystem {
		writeMonitoringCodeError(w, http.StatusBadRequest, "system_datasource_protected", "bundled system datasources cannot be deleted")
		return
	}

	if err := h.repo.Delete(r.Context(), existing.ID); err != nil {
		h.writeRepoError(w, err, "failed to delete monitoring datasource")
		return
	}

	h.invalidateDatasourceCache(existing)
	h.recordAuditLog(r, "monitoring.datasource_deleted", existing)
	w.WriteHeader(http.StatusNoContent)
}

// HandleTestByID handles POST /api/v1/monitoring/datasources/{datasourceID}/test.
func (h *MonitoringDatasourcesHandler) HandleTestByID(w http.ResponseWriter, r *http.Request) {
	if h.querySvc == nil {
		writeDatasourceNotConfigured(w)
		return
	}

	id, ok := extractMonitoringDatasourceTestID(w, r.URL.Path)
	if !ok {
		return
	}

	result, err := h.querySvc.TestDatasourceByID(r.Context(), id)
	if err != nil {
		if errors.Is(err, domain.ErrMonitoringDatasourceNotFound) {
			writeMonitoringCodeError(w, http.StatusNotFound, "datasource_not_found", "monitoring datasource not found")
			return
		}
		if errors.Is(err, monitoringquery.ErrDatasourceNotConfigured) {
			writeDatasourceNotConfigured(w)
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to test monitoring datasource", err)
		return
	}

	json.NewEncoder(w).Encode(result)
}

// HandleTestDraft handles POST /api/v1/monitoring/datasources/test.
func (h *MonitoringDatasourcesHandler) HandleTestDraft(w http.ResponseWriter, r *http.Request) {
	if h.querySvc == nil {
		writeDatasourceNotConfigured(w)
		return
	}

	var req testDraftDatasourceRequest
	if !decodeJSON(w, r, &req) {
		return
	}

	result, err := h.querySvc.TestDraftDatasource(r.Context(), monitoringquery.DraftDatasourceTestInput{
		DatasourceID: strings.TrimSpace(req.DatasourceID),
		Datasource: domain.MonitoringDatasource{
			Name:           req.Name,
			Kind:           req.Kind,
			Type:           req.Type,
			URL:            req.URL,
			IsSystem:       false,
			AuthType:       req.AuthType,
			BasicUsername:  req.BasicUsername,
			TLSSkipVerify:  req.TLSSkipVerify,
			TimeoutSeconds: req.TimeoutSeconds,
			Extra:          req.Extra,
		},
		Secrets:     req.Secrets,
		ClearSecret: req.ClearSecret,
	})
	if err != nil {
		if errors.Is(err, domain.ErrMonitoringDatasourceNotFound) {
			writeMonitoringCodeError(w, http.StatusNotFound, "datasource_not_found", "monitoring datasource not found")
			return
		}
		if errors.Is(err, domain.ErrMonitoringDatasourceSystemProtected) {
			writeMonitoringCodeError(w, http.StatusBadRequest, "system_datasource_protected", "bundled system datasources cannot be tested as drafts")
			return
		}
		if errors.Is(err, monitoringquery.ErrBadQuery) {
			writeMonitoringCodeError(w, http.StatusBadRequest, "invalid_request", err.Error())
			return
		}
		if errors.Is(err, monitoringquery.ErrDatasourceNotConfigured) {
			writeDatasourceNotConfigured(w)
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to test monitoring datasource", err)
		return
	}

	json.NewEncoder(w).Encode(result)
}

func (h *MonitoringDatasourcesHandler) lookupDatasource(ctx context.Context, id string) (*domain.MonitoringDatasource, error) {
	ds, err := h.repo.GetByID(ctx, id)
	if err == nil {
		return ds, nil
	}
	if !errors.Is(err, domain.ErrMonitoringDatasourceNotFound) {
		return nil, err
	}
	return h.repo.GetByUID(ctx, id)
}

func (h *MonitoringDatasourcesHandler) resolveLegacyPrometheusURL(rows []domain.MonitoringDatasource) string {
	if h.settingsRepo == nil {
		return ""
	}
	raw, err := h.settingsRepo.Get(domain.SettingPrometheusURL)
	if err != nil {
		return ""
	}
	legacyURL := strings.TrimRight(strings.TrimSpace(raw), "/")
	if legacyURL == "" {
		return ""
	}
	for _, ds := range rows {
		if ds.IsSystem || ds.Type != domain.DatasourceTypePrometheus {
			continue
		}
		if strings.EqualFold(strings.TrimRight(strings.TrimSpace(ds.URL), "/"), legacyURL) {
			return ""
		}
	}
	return legacyURL
}

func (h *MonitoringDatasourcesHandler) invalidateDatasourceCache(ds *domain.MonitoringDatasource) {
	if h.querySvc == nil || ds == nil {
		return
	}
	h.querySvc.InvalidateDatasource(ds.ID)
	if ds.UID != "" && ds.UID != ds.ID {
		h.querySvc.InvalidateDatasource(ds.UID)
	}
}

func (h *MonitoringDatasourcesHandler) writeRepoError(w http.ResponseWriter, err error, fallbackMsg string) {
	switch {
	case errors.Is(err, domain.ErrMonitoringDatasourceNotFound):
		writeMonitoringCodeError(w, http.StatusNotFound, "datasource_not_found", "monitoring datasource not found")
	case errors.Is(err, domain.ErrMonitoringDatasourceConflict):
		writeMonitoringCodeError(w, http.StatusConflict, "datasource_conflict", "monitoring datasource with this name or uid already exists")
	case errors.Is(err, domain.ErrMonitoringDatasourceSystemProtected):
		writeMonitoringCodeError(w, http.StatusBadRequest, "system_datasource_protected", "bundled system datasource cannot be deleted or structurally modified")
	default:
		writeError(w, http.StatusInternalServerError, fallbackMsg, err)
	}
}

func (h *MonitoringDatasourcesHandler) recordAuditLog(r *http.Request, action string, ds *domain.MonitoringDatasource) {
	if h.auditLogs == nil || ds == nil {
		return
	}
	// Never include EncryptedSecret or plaintext secret values in audit metadata.
	pub := ds.PublicView()
	metadata := map[string]any{
		"id":                  pub.ID,
		"uid":                 pub.UID,
		"name":                pub.Name,
		"kind":                pub.Kind,
		"type":                pub.Type,
		"url":                 pub.URL,
		"is_system":           pub.IsSystem,
		"is_default":          pub.IsDefault,
		"auth_type":           pub.AuthType,
		"basic_username":      pub.BasicUsername,
		"custom_header_names": pub.CustomHeaderNames,
		"has_secret":          pub.HasSecret,
		"tls_skip_verify":     pub.TLSSkipVerify,
		"timeout_seconds":     pub.TimeoutSeconds,
		"org_id":              pub.Extra.OrgID,
	}
	metadataBytes, err := json.Marshal(metadata)
	if err != nil {
		log.Printf("monitoring datasource audit metadata marshal failed: %v", err)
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
		Resource:     "monitoring_datasource",
		ResourceID:   ds.ID,
		MetadataJSON: string(metadataBytes),
		IPAddress:    clientIPAddress(r),
		UserAgent:    r.UserAgent(),
		CreatedAt:    time.Now().UTC(),
	}
	if err := h.auditLogs.AppendAuditLog(context.WithoutCancel(r.Context()), &entry); err != nil {
		log.Printf("monitoring datasource audit log write failed: %v", err)
	}
}

func systemDatasourceMutationDisallowed(existing *domain.MonitoringDatasource, req updateMonitoringDatasourceRequest) bool {
	if req.ClearSecret || (req.Secrets != nil && !req.Secrets.IsEmpty()) {
		return true
	}
	if req.UID != nil {
		if uid := strings.ToLower(strings.TrimSpace(*req.UID)); uid != "" && uid != existing.UID {
			return true
		}
	}
	if req.Name != nil {
		if name := strings.TrimSpace(*req.Name); name != "" && name != existing.Name {
			return true
		}
	}
	if req.Kind != nil {
		if kind := domain.DatasourceKind(strings.ToLower(strings.TrimSpace(string(*req.Kind)))); kind != "" && kind != existing.Kind {
			return true
		}
	}
	if req.Type != nil {
		if dsType := domain.DatasourceType(strings.ToLower(strings.TrimSpace(string(*req.Type)))); dsType != "" && dsType != existing.Type {
			return true
		}
	}
	if req.URL != nil {
		if strings.TrimRight(strings.TrimSpace(*req.URL), "/") != strings.TrimRight(strings.TrimSpace(existing.URL), "/") {
			return true
		}
	}
	if req.AuthType != nil {
		if authType := domain.DatasourceAuthType(strings.ToLower(strings.TrimSpace(string(*req.AuthType)))); authType != "" && authType != existing.AuthType {
			return true
		}
	}
	if req.BasicUsername != nil && strings.TrimSpace(*req.BasicUsername) != existing.BasicUsername {
		return true
	}
	if req.TLSSkipVerify != nil && *req.TLSSkipVerify != existing.TLSSkipVerify {
		return true
	}
	if req.TimeoutSeconds != nil && *req.TimeoutSeconds != 0 && *req.TimeoutSeconds != existing.TimeoutSeconds {
		return true
	}
	if req.Extra != nil && strings.TrimSpace(req.Extra.OrgID) != existing.Extra.OrgID {
		return true
	}
	return false
}

func extractMonitoringDatasourceID(w http.ResponseWriter, path string) (string, bool) {
	id := strings.TrimSpace(strings.TrimPrefix(path, monitoringDatasourcesPathPrefix))
	if id == "" || strings.Contains(id, "/") {
		writeMonitoringCodeError(w, http.StatusNotFound, "datasource_not_found", "monitoring datasource not found")
		return "", false
	}
	return id, true
}

func extractMonitoringDatasourceTestID(w http.ResponseWriter, path string) (string, bool) {
	rest := strings.TrimPrefix(path, monitoringDatasourcesPathPrefix)
	if !strings.HasSuffix(rest, "/test") {
		writeMonitoringCodeError(w, http.StatusNotFound, "datasource_not_found", "monitoring datasource not found")
		return "", false
	}
	id := strings.TrimSpace(strings.TrimSuffix(rest, "/test"))
	if id == "" || strings.Contains(id, "/") {
		writeMonitoringCodeError(w, http.StatusNotFound, "datasource_not_found", "monitoring datasource not found")
		return "", false
	}
	return id, true
}

func writeMonitoringCodeError(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]string{
		"error": message,
		"code":  code,
	})
}

func writeDatasourceNotConfigured(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusServiceUnavailable)
	json.NewEncoder(w).Encode(map[string]any{
		"error":      "Monitoring datasource is not configured",
		"code":       "datasource_not_configured",
		"configured": false,
	})
}

func writeSSRFValidationError(w http.ResponseWriter, err error) {
	if errors.Is(err, security.ErrBlockedHost) {
		writeMonitoringCodeError(w, http.StatusBadRequest, "blocked_host", "Blocked host address")
		return
	}
	writeMonitoringCodeError(w, http.StatusBadRequest, "invalid_url", err.Error())
}
