package api

// This file defines HTTP handlers for Declarative Monitoring Dashboards CRUD,
// built-in presets, clone, export, and import endpoints.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/lollinoo/theia/internal/domain"
	"github.com/lollinoo/theia/internal/monitoringdashboards/importer"
)

const (
	monitoringDashboardsPathPrefix        = "/api/v1/monitoring/dashboards/"
	dashboardImportMaxRequestBytes int64  = 4 << 20 // 4 MiB
)

// MonitoringDashboardListResponse is the GET /api/v1/monitoring/dashboards response payload.
type MonitoringDashboardListResponse struct {
	Items   []domain.DashboardSummary `json:"items"`
	Folders []string                  `json:"folders"`
}

// MonitoringDashboardPresetsResponse is the GET /api/v1/monitoring/dashboards/presets response payload.
type MonitoringDashboardPresetsResponse struct {
	Items []domain.DashboardSummary `json:"items"`
}

type createMonitoringDashboardRequest struct {
	UID                string               `json:"uid,omitempty"`
	Title              string               `json:"title"`
	Description        string               `json:"description,omitempty"`
	Folder             string               `json:"folder,omitempty"`
	Tags               []string             `json:"tags,omitempty"`
	RequiredPermission string               `json:"required_permission,omitempty"`
	SchemaVersion      int                  `json:"schema_version,omitempty"`
	Spec               domain.DashboardSpec `json:"spec"`
}

type updateMonitoringDashboardRequest struct {
	UID                *string               `json:"uid,omitempty"`
	Title              *string               `json:"title,omitempty"`
	Description        *string               `json:"description,omitempty"`
	Folder             *string               `json:"folder,omitempty"`
	Tags               *[]string             `json:"tags,omitempty"`
	RequiredPermission *string               `json:"required_permission,omitempty"`
	SchemaVersion      *int                  `json:"schema_version,omitempty"`
	Spec               *domain.DashboardSpec `json:"spec,omitempty"`
}

type cloneMonitoringDashboardRequest struct {
	Title       *string   `json:"title,omitempty"`
	UID         *string   `json:"uid,omitempty"`
	Folder      *string   `json:"folder,omitempty"`
	Description *string   `json:"description,omitempty"`
	Tags        *[]string `json:"tags,omitempty"`
}

type importMonitoringDashboardRequest struct {
	Format    string          `json:"format,omitempty"`
	Folder    string          `json:"folder,omitempty"`
	Title     string          `json:"title,omitempty"`
	UID       string          `json:"uid,omitempty"`
	Overwrite bool            `json:"overwrite,omitempty"`
	Payload   json.RawMessage `json:"payload,omitempty"`
}

type decodedDashboardImportRequest struct {
	RawPayload []byte
	Options    importer.ImportOptions
	Overwrite  bool
}

// MonitoringDashboardsHandler serves CRUD, presets, and clone routes for monitoring dashboards.
type MonitoringDashboardsHandler struct {
	repo      domain.MonitoringDashboardRepository
	auditLogs domain.AuditLogRepository
}

// NewMonitoringDashboardsHandler creates a MonitoringDashboardsHandler.
func NewMonitoringDashboardsHandler(
	repo domain.MonitoringDashboardRepository,
	auditLogs domain.AuditLogRepository,
) *MonitoringDashboardsHandler {
	return &MonitoringDashboardsHandler{
		repo:      repo,
		auditLogs: auditLogs,
	}
}

// HandleList handles GET/HEAD /api/v1/monitoring/dashboards.
func (h *MonitoringDashboardsHandler) HandleList(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if h.repo == nil {
		writeDashboardStoreNotConfigured(w)
		return
	}

	q := r.URL.Query()
	var isBuiltin *bool
	if rawBuiltin := strings.ToLower(strings.TrimSpace(q.Get("builtin"))); rawBuiltin != "" {
		switch rawBuiltin {
		case "true":
			v := true
			isBuiltin = &v
		case "false":
			v := false
			isBuiltin = &v
		default:
			writeMonitoringCodeError(w, http.StatusBadRequest, "invalid_request", "builtin must be 'true' or 'false'")
			return
		}
	}

	items, folders, err := h.repo.List(r.Context(), domain.DashboardListFilter{
		Folder:       strings.TrimSpace(q.Get("folder")),
		Tag:          strings.TrimSpace(q.Get("tag")),
		Search:       strings.TrimSpace(q.Get("search")),
		IsBuiltin:    isBuiltin,
		AllowedPerms: callerAllowedPermissions(r),
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to list monitoring dashboards", err)
		return
	}
	if items == nil {
		items = []domain.DashboardSummary{}
	}
	if folders == nil {
		folders = []string{}
	}

	json.NewEncoder(w).Encode(MonitoringDashboardListResponse{
		Items:   items,
		Folders: folders,
	})
}

// HandlePresets handles GET/HEAD /api/v1/monitoring/dashboards/presets.
func (h *MonitoringDashboardsHandler) HandlePresets(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if h.repo == nil {
		writeDashboardStoreNotConfigured(w)
		return
	}

	isBuiltin := true
	items, _, err := h.repo.List(r.Context(), domain.DashboardListFilter{
		IsBuiltin:    &isBuiltin,
		AllowedPerms: callerAllowedPermissions(r),
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to list built-in monitoring dashboards", err)
		return
	}
	if items == nil {
		items = []domain.DashboardSummary{}
	}

	json.NewEncoder(w).Encode(MonitoringDashboardPresetsResponse{
		Items: items,
	})
}

// HandleGet handles GET/HEAD /api/v1/monitoring/dashboards/{dashboardID}.
func (h *MonitoringDashboardsHandler) HandleGet(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if h.repo == nil {
		writeDashboardStoreNotConfigured(w)
		return
	}

	id, ok := extractMonitoringDashboardID(w, r.URL.Path)
	if !ok {
		return
	}

	dashboard, err := h.lookupDashboard(r.Context(), id)
	if err != nil {
		h.writeRepoError(w, err, "failed to load monitoring dashboard")
		return
	}
	if !callerHasPermission(r, dashboard.RequiredPermission) {
		writeMonitoringCodeError(w, http.StatusForbidden, "insufficient_permissions", "insufficient permissions to access this monitoring dashboard")
		return
	}

	json.NewEncoder(w).Encode(dashboard)
}

// HandleCreate handles POST /api/v1/monitoring/dashboards.
func (h *MonitoringDashboardsHandler) HandleCreate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if h.repo == nil {
		writeDashboardStoreNotConfigured(w)
		return
	}

	var req createMonitoringDashboardRequest
	if !decodeJSON(w, r, &req) {
		return
	}

	dashboard := domain.MonitoringDashboard{
		UID:                req.UID,
		Title:              req.Title,
		Description:        req.Description,
		Folder:             req.Folder,
		Tags:               req.Tags,
		IsBuiltin:          false,
		BuiltinVersion:     0,
		RequiredPermission: req.RequiredPermission,
		SchemaVersion:      req.SchemaVersion,
		Spec:               req.Spec,
	}
	if actorID := authenticatedActorID(r); actorID != nil {
		dashboard.CreatedBy = actorID
		dashboard.UpdatedBy = actorID
	}

	if err := dashboard.Validate(); err != nil {
		writeMonitoringCodeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	if !callerHasPermission(r, dashboard.RequiredPermission) {
		writeMonitoringCodeError(w, http.StatusForbidden, "insufficient_permissions", "cannot assign a required_permission you do not hold")
		return
	}

	created, err := h.repo.Create(r.Context(), &dashboard)
	if err != nil {
		h.writeRepoError(w, err, "failed to create monitoring dashboard")
		return
	}

	h.recordAuditLog(r, "monitoring.dashboard_created", created, "")
	w.WriteHeader(http.StatusCreated)
	json.NewEncoder(w).Encode(created)
}

// HandleUpdate handles PUT /api/v1/monitoring/dashboards/{dashboardID}.
func (h *MonitoringDashboardsHandler) HandleUpdate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPut {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if h.repo == nil {
		writeDashboardStoreNotConfigured(w)
		return
	}

	id, ok := extractMonitoringDashboardID(w, r.URL.Path)
	if !ok {
		return
	}

	var req updateMonitoringDashboardRequest
	if !decodeJSON(w, r, &req) {
		return
	}

	existing, err := h.lookupDashboard(r.Context(), id)
	if err != nil {
		h.writeRepoError(w, err, "failed to load monitoring dashboard")
		return
	}
	if !callerHasPermission(r, existing.RequiredPermission) {
		writeMonitoringCodeError(w, http.StatusForbidden, "insufficient_permissions", "insufficient permissions to modify this monitoring dashboard")
		return
	}
	if existing.IsBuiltin {
		writeMonitoringCodeError(w, http.StatusBadRequest, "builtin_dashboard_protected", "built-in dashboards are read-only; clone the dashboard to customize it")
		return
	}

	updated := *existing
	updated.IsBuiltin = false
	updated.BuiltinVersion = 0

	if req.UID != nil && strings.TrimSpace(*req.UID) != "" {
		updated.UID = *req.UID
	}
	if req.Title != nil {
		updated.Title = *req.Title
	}
	if req.Description != nil {
		updated.Description = *req.Description
	}
	if req.Folder != nil {
		updated.Folder = *req.Folder
	}
	if req.Tags != nil {
		updated.Tags = append([]string(nil), (*req.Tags)...)
	}
	if req.RequiredPermission != nil {
		updated.RequiredPermission = *req.RequiredPermission
	}
	if req.SchemaVersion != nil {
		updated.SchemaVersion = *req.SchemaVersion
	}
	if req.Spec != nil {
		updated.Spec = *req.Spec
	}
	if actorID := authenticatedActorID(r); actorID != nil {
		updated.UpdatedBy = actorID
	}

	if err := updated.Validate(); err != nil {
		writeMonitoringCodeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	if !callerHasPermission(r, updated.RequiredPermission) {
		writeMonitoringCodeError(w, http.StatusForbidden, "insufficient_permissions", "cannot assign a required_permission you do not hold")
		return
	}

	saved, err := h.repo.Update(r.Context(), existing.ID, &updated)
	if err != nil {
		h.writeRepoError(w, err, "failed to update monitoring dashboard")
		return
	}

	h.recordAuditLog(r, "monitoring.dashboard_updated", saved, "")
	json.NewEncoder(w).Encode(saved)
}

// HandleDelete handles DELETE /api/v1/monitoring/dashboards/{dashboardID}.
func (h *MonitoringDashboardsHandler) HandleDelete(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if h.repo == nil {
		writeDashboardStoreNotConfigured(w)
		return
	}

	id, ok := extractMonitoringDashboardID(w, r.URL.Path)
	if !ok {
		return
	}

	existing, err := h.lookupDashboard(r.Context(), id)
	if err != nil {
		h.writeRepoError(w, err, "failed to load monitoring dashboard")
		return
	}
	if !callerHasPermission(r, existing.RequiredPermission) {
		writeMonitoringCodeError(w, http.StatusForbidden, "insufficient_permissions", "insufficient permissions to delete this monitoring dashboard")
		return
	}
	if existing.IsBuiltin {
		writeMonitoringCodeError(w, http.StatusBadRequest, "builtin_dashboard_protected", "built-in dashboards cannot be deleted")
		return
	}

	if err := h.repo.Delete(r.Context(), existing.ID); err != nil {
		h.writeRepoError(w, err, "failed to delete monitoring dashboard")
		return
	}

	h.recordAuditLog(r, "monitoring.dashboard_deleted", existing, "")
	w.WriteHeader(http.StatusNoContent)
}

// HandleClone handles POST /api/v1/monitoring/dashboards/{dashboardID}/clone.
func (h *MonitoringDashboardsHandler) HandleClone(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if h.repo == nil {
		writeDashboardStoreNotConfigured(w)
		return
	}

	id, ok := extractMonitoringDashboardCloneID(w, r.URL.Path)
	if !ok {
		return
	}

	var req cloneMonitoringDashboardRequest
	if r.Body != nil {
		dec := json.NewDecoder(r.Body)
		if err := dec.Decode(&req); err != nil && !errors.Is(err, io.EOF) {
			var maxBytesErr *http.MaxBytesError
			if errors.As(err, &maxBytesErr) {
				writeError(w, http.StatusRequestEntityTooLarge, "request body too large")
				return
			}
			writeMonitoringCodeError(w, http.StatusBadRequest, "invalid_request", "invalid JSON request body")
			return
		}
	}

	source, err := h.lookupDashboard(r.Context(), id)
	if err != nil {
		h.writeRepoError(w, err, "failed to load monitoring dashboard")
		return
	}
	if !callerHasPermission(r, source.RequiredPermission) {
		writeMonitoringCodeError(w, http.StatusForbidden, "insufficient_permissions", "insufficient permissions to clone this monitoring dashboard")
		return
	}

	title := defaultCloneDashboardTitle(source.Title)
	if req.Title != nil && strings.TrimSpace(*req.Title) != "" {
		title = *req.Title
	}

	folder := source.Folder
	if source.IsBuiltin {
		folder = "Custom"
	}
	if req.Folder != nil && strings.TrimSpace(*req.Folder) != "" {
		folder = *req.Folder
	}

	description := source.Description
	if req.Description != nil {
		description = *req.Description
	}

	tags := append([]string(nil), source.Tags...)
	if req.Tags != nil {
		tags = append([]string(nil), (*req.Tags)...)
	}

	uid := ""
	if req.UID != nil && strings.TrimSpace(*req.UID) != "" {
		uid = *req.UID
	}

	clone := domain.MonitoringDashboard{
		UID:                uid,
		Title:              title,
		Description:        description,
		Folder:             folder,
		Tags:               tags,
		IsBuiltin:          false,
		BuiltinVersion:     0,
		RequiredPermission: source.RequiredPermission,
		SchemaVersion:      source.SchemaVersion,
		Spec:               source.Spec,
	}
	if actorID := authenticatedActorID(r); actorID != nil {
		clone.CreatedBy = actorID
		clone.UpdatedBy = actorID
	}

	if err := clone.Validate(); err != nil {
		writeMonitoringCodeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}

	created, err := h.repo.Create(r.Context(), &clone)
	if err != nil {
		h.writeRepoError(w, err, "failed to clone monitoring dashboard")
		return
	}

	h.recordAuditLog(r, "monitoring.dashboard_cloned", created, source.ID)
	w.WriteHeader(http.StatusCreated)
	json.NewEncoder(w).Encode(created)
}

// HandleExport handles GET/HEAD /api/v1/monitoring/dashboards/{dashboardID}/export.
func (h *MonitoringDashboardsHandler) HandleExport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if h.repo == nil {
		writeDashboardStoreNotConfigured(w)
		return
	}

	id, ok := extractMonitoringDashboardExportID(w, r.URL.Path)
	if !ok {
		return
	}

	dashboard, err := h.lookupDashboard(r.Context(), id)
	if err != nil {
		h.writeRepoError(w, err, "failed to load monitoring dashboard")
		return
	}
	if !callerHasPermission(r, dashboard.RequiredPermission) {
		writeMonitoringCodeError(w, http.StatusForbidden, "insufficient_permissions", "insufficient permissions to export this monitoring dashboard")
		return
	}

	if isDownloadQueryEnabled(r.URL.Query().Get("download")) {
		filenameBase := importer.SanitizeDashboardUID(dashboard.UID)
		if filenameBase == "" {
			filenameBase = importer.SanitizeDashboardUID(dashboard.Title)
		}
		if filenameBase == "" {
			filenameBase = "dashboard"
		}
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s.theia-dashboard.json"`, filenameBase))
		w.Header().Set("X-Content-Type-Options", "nosniff")
	}

	w.Header().Set("Content-Type", "application/json")
	if r.Method == http.MethodHead {
		w.WriteHeader(http.StatusOK)
		return
	}

	envelope := importer.BuildExportEnvelope(dashboard, time.Now().UTC())
	w.WriteHeader(http.StatusOK)
	json.NewEncoder(w).Encode(envelope)
}

// HandleImportPreview handles POST /api/v1/monitoring/dashboards/import/preview.
func (h *MonitoringDashboardsHandler) HandleImportPreview(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	decoded, ok := decodeDashboardImportRequest(w, r)
	if !ok {
		return
	}

	result, err := importer.ImportDashboardJSON(decoded.RawPayload, decoded.Options)
	if err != nil {
		writeDashboardImportError(w, err)
		return
	}
	if !callerHasPermission(r, result.Dashboard.RequiredPermission) {
		writeMonitoringCodeError(w, http.StatusForbidden, "insufficient_permissions", "cannot import a dashboard requiring a permission you do not hold")
		return
	}

	if h.repo != nil && result.Dashboard.UID != "" {
		existing, lookupErr := h.repo.GetByUID(r.Context(), result.Dashboard.UID)
		if lookupErr == nil && existing != nil {
			// Only expose conflict and built-in metadata when the caller is permitted to view
			// the existing dashboard, preventing existence probing of restricted dashboards.
			if callerHasPermission(r, existing.RequiredPermission) {
				result.UIDConflict = true
				result.ExistingDashboardIsBuiltin = existing.IsBuiltin
			}
		} else if lookupErr != nil && !errors.Is(lookupErr, domain.ErrMonitoringDashboardNotFound) {
			writeError(w, http.StatusInternalServerError, "failed to check existing monitoring dashboard", lookupErr)
			return
		}
	}

	if result.Warnings == nil {
		result.Warnings = []importer.ImportWarning{}
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	json.NewEncoder(w).Encode(result)
}

// HandleImport handles POST /api/v1/monitoring/dashboards/import.
func (h *MonitoringDashboardsHandler) HandleImport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if h.repo == nil {
		writeDashboardStoreNotConfigured(w)
		return
	}

	decoded, ok := decodeDashboardImportRequest(w, r)
	if !ok {
		return
	}

	result, err := importer.ImportDashboardJSON(decoded.RawPayload, decoded.Options)
	if err != nil {
		writeDashboardImportError(w, err)
		return
	}
	if !callerHasPermission(r, result.Dashboard.RequiredPermission) {
		writeMonitoringCodeError(w, http.StatusForbidden, "insufficient_permissions", "cannot import a dashboard requiring a permission you do not hold")
		return
	}

	result.Dashboard.IsBuiltin = false
	result.Dashboard.BuiltinVersion = 0
	actorID := authenticatedActorID(r)
	result.Dashboard.UpdatedBy = actorID

	var saved *domain.MonitoringDashboard
	overwritten := false

	if decoded.Overwrite && result.Dashboard.UID != "" {
		existing, lookupErr := h.repo.GetByUID(r.Context(), result.Dashboard.UID)
		switch {
		case lookupErr == nil && existing != nil:
			// Enforce permission check before built-in check (403 before 400).
			if !callerHasPermission(r, existing.RequiredPermission) {
				writeMonitoringCodeError(w, http.StatusForbidden, "insufficient_permissions", "insufficient permissions to overwrite this monitoring dashboard")
				return
			}
			if existing.IsBuiltin {
				writeMonitoringCodeError(w, http.StatusBadRequest, "builtin_dashboard_protected", "built-in dashboards are read-only and cannot be overwritten")
				return
			}
			result.Dashboard.CreatedBy = existing.CreatedBy
			saved, err = h.repo.Update(r.Context(), existing.ID, &result.Dashboard)
			if err != nil {
				h.writeRepoError(w, err, "failed to overwrite monitoring dashboard")
				return
			}
			overwritten = true
		case errors.Is(lookupErr, domain.ErrMonitoringDashboardNotFound):
			result.Dashboard.CreatedBy = actorID
			saved, err = h.repo.Create(r.Context(), &result.Dashboard)
			if err != nil {
				h.writeRepoError(w, err, "failed to import monitoring dashboard")
				return
			}
		default:
			writeError(w, http.StatusInternalServerError, "failed to load existing monitoring dashboard", lookupErr)
			return
		}
	} else {
		result.Dashboard.CreatedBy = actorID
		saved, err = h.repo.Create(r.Context(), &result.Dashboard)
		if err != nil {
			h.writeRepoError(w, err, "failed to import monitoring dashboard")
			return
		}
	}

	result.Dashboard = *saved
	result.Overwritten = overwritten
	result.UIDConflict = false
	result.ExistingDashboardIsBuiltin = false
	if result.Warnings == nil {
		result.Warnings = []importer.ImportWarning{}
	}

	auditExtra := map[string]any{
		"source_format":  result.SourceFormat,
		"overwritten":    result.Overwritten,
		"warnings_count": len(result.Warnings),
	}
	if result.GrafanaSchemaVersion != nil {
		auditExtra["grafana_schema_version"] = *result.GrafanaSchemaVersion
	}
	h.recordAuditLogWithMetadata(r, "monitoring.dashboard_imported", saved, auditExtra)

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	json.NewEncoder(w).Encode(result)
}

func (h *MonitoringDashboardsHandler) lookupDashboard(ctx context.Context, id string) (*domain.MonitoringDashboard, error) {
	dashboard, err := h.repo.GetByID(ctx, id)
	if err == nil {
		return dashboard, nil
	}
	if !errors.Is(err, domain.ErrMonitoringDashboardNotFound) {
		return nil, err
	}
	return h.repo.GetByUID(ctx, id)
}

func (h *MonitoringDashboardsHandler) writeRepoError(w http.ResponseWriter, err error, fallbackMsg string) {
	switch {
	case errors.Is(err, domain.ErrMonitoringDashboardNotFound):
		writeMonitoringCodeError(w, http.StatusNotFound, "dashboard_not_found", "monitoring dashboard not found")
	case errors.Is(err, domain.ErrMonitoringDashboardConflict):
		writeMonitoringCodeError(w, http.StatusConflict, "dashboard_conflict", "monitoring dashboard with this uid already exists")
	case errors.Is(err, domain.ErrMonitoringDashboardBuiltinProtected):
		writeMonitoringCodeError(w, http.StatusBadRequest, "builtin_dashboard_protected", "built-in monitoring dashboard is read-only")
	default:
		writeError(w, http.StatusInternalServerError, fallbackMsg, err)
	}
}

func (h *MonitoringDashboardsHandler) recordAuditLog(r *http.Request, action string, dashboard *domain.MonitoringDashboard, sourceDashboardID string) {
	var extra map[string]any
	if sourceDashboardID != "" {
		extra = map[string]any{"source_dashboard_id": sourceDashboardID}
	}
	h.recordAuditLogWithMetadata(r, action, dashboard, extra)
}

func (h *MonitoringDashboardsHandler) recordAuditLogWithMetadata(r *http.Request, action string, dashboard *domain.MonitoringDashboard, extra map[string]any) {
	if h.auditLogs == nil || dashboard == nil {
		return
	}

	metadata := map[string]any{
		"id":          dashboard.ID,
		"uid":         dashboard.UID,
		"title":       dashboard.Title,
		"folder":      dashboard.Folder,
		"is_builtin":  dashboard.IsBuiltin,
		"panel_count": dashboard.PanelCount(),
	}
	for k, v := range extra {
		metadata[k] = v
	}

	metadataBytes, err := json.Marshal(metadata)
	if err != nil {
		log.Printf("monitoring dashboard audit metadata marshal failed: %v", err)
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
		Resource:     "monitoring_dashboard",
		ResourceID:   dashboard.ID,
		MetadataJSON: string(metadataBytes),
		IPAddress:    clientIPAddress(r),
		UserAgent:    r.UserAgent(),
		CreatedAt:    time.Now().UTC(),
	}
	if err := h.auditLogs.AppendAuditLog(context.WithoutCancel(r.Context()), &entry); err != nil {
		log.Printf("monitoring dashboard audit log write failed: %v", err)
	}
}

func authenticatedActorID(r *http.Request) *string {
	user, ok := AuthenticatedUserFromRequest(r)
	if !ok || user == nil || user.User.User.ID == uuid.Nil {
		return nil
	}
	id := user.User.User.ID.String()
	return &id
}

func callerAllowedPermissions(r *http.Request) map[string]bool {
	user, ok := AuthenticatedUserFromRequest(r)
	if !ok || user == nil {
		return map[string]bool{}
	}
	perms := make(map[string]bool, len(user.User.Permissions))
	for _, p := range user.User.Permissions {
		if k := strings.TrimSpace(p.Key); k != "" {
			perms[k] = true
		}
		if id := strings.TrimSpace(p.ID); id != "" {
			perms[id] = true
		}
	}
	return perms
}

func callerHasPermission(r *http.Request, permission string) bool {
	perm := strings.TrimSpace(permission)
	if perm == "" {
		return true
	}
	user, ok := AuthenticatedUserFromRequest(r)
	if !ok || user == nil {
		return false
	}
	return user.User.HasPermission(perm)
}

func defaultCloneDashboardTitle(sourceTitle string) string {
	const suffix = " (Copy)"
	base := strings.TrimSpace(sourceTitle)
	if base == "" {
		base = "Dashboard"
	}
	maxBaseRunes := domain.DashboardMaxTitleLength - utf8.RuneCountInString(suffix)
	if utf8.RuneCountInString(base) > maxBaseRunes {
		runes := []rune(base)
		base = strings.TrimSpace(string(runes[:maxBaseRunes]))
	}
	return base + suffix
}

func extractMonitoringDashboardID(w http.ResponseWriter, path string) (string, bool) {
	id := strings.TrimSpace(strings.TrimPrefix(path, monitoringDashboardsPathPrefix))
	if id == "" || strings.Contains(id, "/") {
		writeMonitoringCodeError(w, http.StatusNotFound, "dashboard_not_found", "monitoring dashboard not found")
		return "", false
	}
	return id, true
}

func extractMonitoringDashboardCloneID(w http.ResponseWriter, path string) (string, bool) {
	return extractMonitoringDashboardActionID(w, path, "/clone")
}

func extractMonitoringDashboardExportID(w http.ResponseWriter, path string) (string, bool) {
	return extractMonitoringDashboardActionID(w, path, "/export")
}

func extractMonitoringDashboardActionID(w http.ResponseWriter, path, suffix string) (string, bool) {
	rest := strings.TrimPrefix(path, monitoringDashboardsPathPrefix)
	if !strings.HasSuffix(rest, suffix) {
		writeMonitoringCodeError(w, http.StatusNotFound, "dashboard_not_found", "monitoring dashboard not found")
		return "", false
	}
	id := strings.TrimSpace(strings.TrimSuffix(rest, suffix))
	if id == "" || strings.Contains(id, "/") {
		writeMonitoringCodeError(w, http.StatusNotFound, "dashboard_not_found", "monitoring dashboard not found")
		return "", false
	}
	return id, true
}

func isDownloadQueryEnabled(raw string) bool {
	v := strings.ToLower(strings.TrimSpace(raw))
	return v == "1" || v == "true"
}

func decodeDashboardImportRequest(w http.ResponseWriter, r *http.Request) (decodedDashboardImportRequest, bool) {
	if r.Body == nil {
		writeMonitoringCodeError(w, http.StatusBadRequest, "invalid_import_json", "import payload is empty")
		return decodedDashboardImportRequest{}, false
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, dashboardImportMaxRequestBytes))
	if err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			writeError(w, http.StatusRequestEntityTooLarge, "request body too large")
			return decodedDashboardImportRequest{}, false
		}
		writeMonitoringCodeError(w, http.StatusBadRequest, "invalid_import_json", "failed to read import request body")
		return decodedDashboardImportRequest{}, false
	}

	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		writeMonitoringCodeError(w, http.StatusBadRequest, "invalid_import_json", "import payload is empty")
		return decodedDashboardImportRequest{}, false
	}
	if trimmed[0] != '{' {
		writeMonitoringCodeError(w, http.StatusBadRequest, "invalid_import_json", "import payload must be a JSON object")
		return decodedDashboardImportRequest{}, false
	}

	var root map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &root); err != nil {
		writeMonitoringCodeError(w, http.StatusBadRequest, "invalid_import_json", "invalid JSON request body")
		return decodedDashboardImportRequest{}, false
	}

	if _, hasPayload := root["payload"]; !hasPayload {
		return decodedDashboardImportRequest{
			RawPayload: trimmed,
			Options: importer.ImportOptions{
				Format: importer.SourceFormatAuto,
			},
		}, true
	}

	var req importMonitoringDashboardRequest
	if err := json.Unmarshal(trimmed, &req); err != nil {
		writeMonitoringCodeError(w, http.StatusBadRequest, "invalid_import_json", "invalid JSON request body")
		return decodedDashboardImportRequest{}, false
	}

	payloadBytes := bytes.TrimSpace(req.Payload)
	if len(payloadBytes) == 0 || bytes.Equal(payloadBytes, []byte("null")) {
		writeMonitoringCodeError(w, http.StatusBadRequest, "invalid_import_json", "import payload is empty")
		return decodedDashboardImportRequest{}, false
	}
	if payloadBytes[0] == '"' {
		var payloadStr string
		if err := json.Unmarshal(payloadBytes, &payloadStr); err != nil {
			writeMonitoringCodeError(w, http.StatusBadRequest, "invalid_import_json", "invalid JSON string in payload")
			return decodedDashboardImportRequest{}, false
		}
		payloadBytes = []byte(payloadStr)
	} else if payloadBytes[0] != '{' {
		writeMonitoringCodeError(w, http.StatusBadRequest, "invalid_import_json", "import payload must be a JSON object or JSON string")
		return decodedDashboardImportRequest{}, false
	}

	return decodedDashboardImportRequest{
		RawPayload: payloadBytes,
		Options: importer.ImportOptions{
			Format: req.Format,
			Folder: req.Folder,
			Title:  req.Title,
			UID:    req.UID,
		},
		Overwrite: req.Overwrite,
	}, true
}

func writeDashboardImportError(w http.ResponseWriter, err error) {
	var importErr *importer.ImportError
	if errors.As(err, &importErr) {
		writeMonitoringCodeError(w, http.StatusBadRequest, importErr.Code, importErr.Message)
		return
	}
	writeMonitoringCodeError(w, http.StatusBadRequest, "invalid_request", err.Error())
}

func writeDashboardStoreNotConfigured(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusServiceUnavailable)
	json.NewEncoder(w).Encode(map[string]any{
		"error":      "Monitoring dashboard store is not configured",
		"code":       "dashboard_store_not_configured",
		"configured": false,
	})
}
