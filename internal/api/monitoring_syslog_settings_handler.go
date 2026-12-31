package api

// This file defines HTTP handlers for live-reloadable syslog and app-log runtime settings.

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/lollinoo/theia/internal/domain"
)

// SyslogRuntimeInfo exposes read-only runtime status for the syslog receiver and VictoriaLogs.
type SyslogRuntimeInfo struct {
	VictoriaLogsConfigured bool                         `json:"victorialogs_configured"`
	SyslogEnabled          bool                         `json:"syslog_enabled"`
	UDPListenAddr          string                       `json:"udp_listen_addr"`
	TCPListenAddr          string                       `json:"tcp_listen_addr"`
	Defaults               domain.SyslogRuntimeSettings `json:"-"`
}

// SyslogSettingsResponse is the GET/PUT response for /api/v1/monitoring/syslog/settings.
type SyslogSettingsResponse struct {
	UnknownIPPolicy string            `json:"unknown_ip_policy"`
	AllowedCIDRs    []string          `json:"allowed_cidrs"`
	RateLimitPerIP  int               `json:"rate_limit_per_ip"`
	RateBurstPerIP  int               `json:"rate_burst_per_ip"`
	AppLogsEnabled  bool              `json:"app_logs_enabled"`
	Runtime         SyslogRuntimeInfo `json:"runtime"`
}

// MonitoringSyslogSettingsHandler serves GET/PUT /api/v1/monitoring/syslog/settings.
type MonitoringSyslogSettingsHandler struct {
	settingsRepo domain.SettingsRepository
	auditLogs    domain.AuditLogRepository
	runtimeInfo  SyslogRuntimeInfo
	onUpdated    func(domain.SyslogRuntimeSettings)
}

// NewMonitoringSyslogSettingsHandler creates a handler for monitoring syslog runtime settings.
func NewMonitoringSyslogSettingsHandler(
	settingsRepo domain.SettingsRepository,
	auditLogs domain.AuditLogRepository,
	runtimeInfo SyslogRuntimeInfo,
	onUpdated func(domain.SyslogRuntimeSettings),
) *MonitoringSyslogSettingsHandler {
	return &MonitoringSyslogSettingsHandler{
		settingsRepo: settingsRepo,
		auditLogs:    auditLogs,
		runtimeInfo:  runtimeInfo,
		onUpdated:    onUpdated,
	}
}

// HandleGet handles GET /api/v1/monitoring/syslog/settings.
func (h *MonitoringSyslogSettingsHandler) HandleGet(w http.ResponseWriter, _ *http.Request) {
	if h.settingsRepo == nil {
		writeError(w, http.StatusServiceUnavailable, "settings repository not configured")
		return
	}
	settings, err := h.loadSettings()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to load syslog settings", err)
		return
	}
	json.NewEncoder(w).Encode(h.buildResponse(settings))
}

// HandleUpdate handles PUT /api/v1/monitoring/syslog/settings.
func (h *MonitoringSyslogSettingsHandler) HandleUpdate(w http.ResponseWriter, r *http.Request) {
	if h.settingsRepo == nil {
		writeError(w, http.StatusServiceUnavailable, "settings repository not configured")
		return
	}

	var req domain.SyslogRuntimeSettings
	if !decodeJSON(w, r, &req) {
		return
	}

	validated, err := req.Validate()
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	updates := []struct {
		key   string
		value string
	}{
		{domain.SettingMonitoringSyslogUnknownIPPolicy, validated.UnknownIPPolicy},
		{domain.SettingMonitoringSyslogAllowedCIDRs, domain.FormatSyslogAllowedCIDRsCSV(validated.AllowedCIDRs)},
		{domain.SettingMonitoringSyslogRateLimitPerIP, strconv.Itoa(validated.RateLimitPerIP)},
		{domain.SettingMonitoringSyslogRateBurstPerIP, strconv.Itoa(validated.RateBurstPerIP)},
		{domain.SettingMonitoringAppLogsEnabled, strconv.FormatBool(validated.AppLogsEnabled)},
	}
	for _, item := range updates {
		if err := h.settingsRepo.Set(item.key, item.value); err != nil {
			writeError(w, http.StatusInternalServerError, "failed to persist syslog settings", err)
			return
		}
	}

	if h.onUpdated != nil {
		h.onUpdated(validated)
	}
	h.recordAuditLog(r, validated)

	json.NewEncoder(w).Encode(h.buildResponse(validated))
}

func (h *MonitoringSyslogSettingsHandler) baselineSettings() domain.SyslogRuntimeSettings {
	d := h.runtimeInfo.Defaults
	if d.UnknownIPPolicy == "" && len(d.AllowedCIDRs) == 0 && d.RateLimitPerIP == 0 && d.RateBurstPerIP == 0 && !d.AppLogsEnabled {
		return domain.DefaultSyslogRuntimeSettings()
	}
	settings := d
	if policy, err := domain.NormalizeSyslogUnknownIPPolicy(settings.UnknownIPPolicy); err == nil {
		settings.UnknownIPPolicy = policy
	} else {
		settings.UnknownIPPolicy = domain.SyslogUnknownIPPolicyDrop
	}
	if len(d.AllowedCIDRs) > 0 {
		settings.AllowedCIDRs = append([]string(nil), d.AllowedCIDRs...)
	} else {
		settings.AllowedCIDRs = []string{}
	}
	return settings
}

func (h *MonitoringSyslogSettingsHandler) loadSettings() (domain.SyslogRuntimeSettings, error) {
	all, err := h.settingsRepo.GetAll()
	if err != nil {
		return domain.SyslogRuntimeSettings{}, err
	}
	settings := h.baselineSettings()

	if raw, ok := all[domain.SettingMonitoringSyslogUnknownIPPolicy]; ok && strings.TrimSpace(raw) != "" {
		if policy, err := domain.NormalizeSyslogUnknownIPPolicy(raw); err == nil {
			settings.UnknownIPPolicy = policy
		}
	}
	if raw, ok := all[domain.SettingMonitoringSyslogAllowedCIDRs]; ok {
		if cidrs, _, err := domain.ParseSyslogAllowedCIDRsCSV(raw); err == nil {
			settings.AllowedCIDRs = cidrs
		}
	}
	if raw, ok := all[domain.SettingMonitoringSyslogRateLimitPerIP]; ok && strings.TrimSpace(raw) != "" {
		if parsed, err := strconv.Atoi(strings.TrimSpace(raw)); err == nil && parsed >= 0 && parsed <= domain.SyslogMaxRateLimitPerIP {
			settings.RateLimitPerIP = parsed
		}
	}
	if raw, ok := all[domain.SettingMonitoringSyslogRateBurstPerIP]; ok && strings.TrimSpace(raw) != "" {
		if parsed, err := strconv.Atoi(strings.TrimSpace(raw)); err == nil && parsed >= 0 && parsed <= domain.SyslogMaxRateBurstPerIP {
			settings.RateBurstPerIP = parsed
		}
	}
	if raw, ok := all[domain.SettingMonitoringAppLogsEnabled]; ok && strings.TrimSpace(raw) != "" {
		if parsed, err := strconv.ParseBool(strings.TrimSpace(raw)); err == nil {
			settings.AppLogsEnabled = parsed
		}
	}
	if settings.AllowedCIDRs == nil {
		settings.AllowedCIDRs = []string{}
	}
	return settings, nil
}

func (h *MonitoringSyslogSettingsHandler) buildResponse(settings domain.SyslogRuntimeSettings) SyslogSettingsResponse {
	cidrs := settings.AllowedCIDRs
	if cidrs == nil {
		cidrs = []string{}
	}
	return SyslogSettingsResponse{
		UnknownIPPolicy: settings.UnknownIPPolicy,
		AllowedCIDRs:    cidrs,
		RateLimitPerIP:  settings.RateLimitPerIP,
		RateBurstPerIP:  settings.RateBurstPerIP,
		AppLogsEnabled:  settings.AppLogsEnabled,
		Runtime:         h.runtimeInfo,
	}
}

func (h *MonitoringSyslogSettingsHandler) recordAuditLog(r *http.Request, settings domain.SyslogRuntimeSettings) {
	if h.auditLogs == nil {
		return
	}
	metadataBytes, err := json.Marshal(settings)
	if err != nil {
		log.Printf("monitoring syslog settings audit metadata marshal failed: %v", err)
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
		Action:       "monitoring.syslog_settings_updated",
		Resource:     "monitoring_syslog_settings",
		ResourceID:   "global",
		MetadataJSON: string(metadataBytes),
		IPAddress:    clientIPAddress(r),
		UserAgent:    r.UserAgent(),
		CreatedAt:    time.Now().UTC(),
	}
	if err := h.auditLogs.AppendAuditLog(context.WithoutCancel(r.Context()), &entry); err != nil {
		log.Printf("monitoring syslog settings audit log write failed: %v", err)
	}
}
