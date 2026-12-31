package api

// This file exercises MonitoringSyslogSettingsHandler RBAC, validation, live callback, and audit logging.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/lollinoo/theia/internal/domain"
)

type fakeSyslogAuditLogRepo struct {
	mu      sync.Mutex
	entries []domain.AuditLog
}

func (r *fakeSyslogAuditLogRepo) AppendAuditLog(_ context.Context, entry *domain.AuditLog) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.entries = append(r.entries, *entry)
	return nil
}

func (r *fakeSyslogAuditLogRepo) ListAuditLogs(context.Context, domain.AuditLogFilter) ([]domain.AuditLog, error) {
	return nil, nil
}

func (r *fakeSyslogAuditLogRepo) DashboardStats(context.Context) (*domain.AdminDashboardStats, error) {
	return &domain.AdminDashboardStats{}, nil
}

func (r *fakeSyslogAuditLogRepo) list() []domain.AuditLog {
	r.mu.Lock()
	defer r.mu.Unlock()
	cp := make([]domain.AuditLog, len(r.entries))
	copy(cp, r.entries)
	return cp
}

func TestMonitoringSyslogSettingsRBAC(t *testing.T) {
	settingsRepo := newMockSettingsRepo()
	auditRepo := &fakeSyslogAuditLogRepo{}
	info := SyslogRuntimeInfo{
		VictoriaLogsConfigured: true,
		SyslogEnabled:          true,
		UDPListenAddr:          "0.0.0.0:5514",
		TCPListenAddr:          "0.0.0.0:5514",
	}

	auth := newFakeAPIAuthProvider()
	for _, tc := range []struct {
		token string
		csrf  string
		role  string
	}{
		{"mgr-tok", "mgr-csrf", domain.RoleManager},
		{"usr-tok", "usr-csrf", domain.RoleUser},
		{"vwr-tok", "vwr-csrf", domain.RoleViewer},
	} {
		auth.setSession(tc.token, tc.csrf, testAPIUser(tc.role, false, domain.SystemRolePermissionKeys(tc.role)...))
	}
	adminUser := testAPIUser("admin", false, domain.SystemRolePermissionKeys(domain.RoleAdmin)...)
	auth.setSession("adm-tok", "adm-csrf", adminUser)

	callbackCount := 0
	router := NewRouter(
		nil, nil, nil, nil, nil, nil, settingsRepo, nil, nil, nil, nil, nil, nil, nil, nil, nil, "", nil, nil,
		withAuthProvider(auth),
		WithAuditLogRepository(auditRepo),
		WithSyslogSettingsRuntime(info, func(domain.SyslogRuntimeSettings) { callbackCount++ }),
	)

	// manager, user, and viewer all lack datasources:manage and receive 403 on GET and PUT.
	for _, tc := range []struct {
		role  string
		token string
		csrf  string
	}{
		{domain.RoleManager, "mgr-tok", "mgr-csrf"},
		{domain.RoleUser, "usr-tok", "usr-csrf"},
		{domain.RoleViewer, "vwr-tok", "vwr-csrf"},
	} {
		t.Run("forbidden_"+tc.role, func(t *testing.T) {
			getReq := httptest.NewRequest(http.MethodGet, "/api/v1/monitoring/syslog/settings", nil)
			addSessionCookie(getReq, tc.token)
			getRec := httptest.NewRecorder()
			router.ServeHTTP(getRec, getReq)
			if getRec.Code != http.StatusForbidden {
				t.Fatalf("GET status for %s = %d, want 403", tc.role, getRec.Code)
			}

			putReq := httptest.NewRequest(http.MethodPut, "/api/v1/monitoring/syslog/settings", strings.NewReader(`{"unknown_ip_policy":"drop","allowed_cidrs":[],"rate_limit_per_ip":100,"rate_burst_per_ip":200}`))
			addSessionCookie(putReq, tc.token)
			addCSRFCookieAndHeader(putReq, tc.csrf)
			putRec := httptest.NewRecorder()
			router.ServeHTTP(putRec, putReq)
			if putRec.Code != http.StatusForbidden {
				t.Fatalf("PUT status for %s = %d, want 403", tc.role, putRec.Code)
			}
		})
	}
	if callbackCount != 0 || len(auditRepo.list()) != 0 {
		t.Fatalf("unauthorized requests triggered callback=%d audit=%d", callbackCount, len(auditRepo.list()))
	}

	// Admin (has datasources:manage) can GET defaults including runtime info.
	getReq := httptest.NewRequest(http.MethodGet, "/api/v1/monitoring/syslog/settings", nil)
	addSessionCookie(getReq, "adm-tok")
	getRec := httptest.NewRecorder()
	router.ServeHTTP(getRec, getReq)
	if getRec.Code != http.StatusOK {
		t.Fatalf("admin GET status = %d, want 200; body=%s", getRec.Code, getRec.Body.String())
	}
	var got SyslogSettingsResponse
	if err := json.Unmarshal(getRec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode GET response: %v", err)
	}
	if got.UnknownIPPolicy != domain.SyslogUnknownIPPolicyDrop ||
		got.Runtime.VictoriaLogsConfigured != info.VictoriaLogsConfigured ||
		got.Runtime.SyslogEnabled != info.SyslogEnabled ||
		got.Runtime.UDPListenAddr != info.UDPListenAddr ||
		got.Runtime.TCPListenAddr != info.TCPListenAddr {
		t.Fatalf("GET response = %+v", got)
	}
}

func TestMonitoringSyslogSettingsAtomicValidationCallbackAndAudit(t *testing.T) {
	settingsRepo := newMockSettingsRepo()
	auditRepo := &fakeSyslogAuditLogRepo{}
	info := SyslogRuntimeInfo{
		VictoriaLogsConfigured: true,
		SyslogEnabled:          true,
		UDPListenAddr:          ":5514",
		TCPListenAddr:          ":5514",
	}

	var callbackSettings *domain.SyslogRuntimeSettings
	auth := newFakeAPIAuthProvider()
	adminUser := testAPIUser("netadmin", false, domain.PermissionDatasourcesManage)
	auth.setSession("adm-tok", "adm-csrf", adminUser)

	router := NewRouter(
		nil, nil, nil, nil, nil, nil, settingsRepo, nil, nil, nil, nil, nil, nil, nil, nil, nil, "", nil, nil,
		withAuthProvider(auth),
		WithAuditLogRepository(auditRepo),
		WithSyslogSettingsRuntime(info, func(s domain.SyslogRuntimeSettings) {
			cp := s
			callbackSettings = &cp
		}),
	)

	// Invalid payloads fail atomically with 400 without mutating persisted settings, calling onUpdated, or auditing.
	for _, tc := range []struct {
		name string
		body string
	}{
		{"invalid_policy", `{"unknown_ip_policy":"invalid","allowed_cidrs":["10.0.0.0/8"],"rate_limit_per_ip":100,"rate_burst_per_ip":200,"app_logs_enabled":true}`},
		{"invalid_cidr", `{"unknown_ip_policy":"allowlist","allowed_cidrs":["not-a-cidr"],"rate_limit_per_ip":100,"rate_burst_per_ip":200,"app_logs_enabled":true}`},
		{"burst_below_rate", `{"unknown_ip_policy":"allowlist","allowed_cidrs":["10.0.0.0/8"],"rate_limit_per_ip":500,"rate_burst_per_ip":100,"app_logs_enabled":true}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPut, "/api/v1/monitoring/syslog/settings", strings.NewReader(tc.body))
			addSessionCookie(req, "adm-tok")
			addCSRFCookieAndHeader(req, "adm-csrf")
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400; body=%s", rec.Code, rec.Body.String())
			}
			if v, err := settingsRepo.Get(domain.SettingMonitoringSyslogUnknownIPPolicy); err == nil {
				t.Fatalf("setting mutated on invalid request: val=%q", v)
			}
			if v, err := settingsRepo.Get(domain.SettingMonitoringAppLogsEnabled); err == nil {
				t.Fatalf("app_logs_enabled mutated on invalid request: val=%q", v)
			}
			if callbackSettings != nil {
				t.Fatalf("onUpdated called on invalid request: %+v", callbackSettings)
			}
			if len(auditRepo.list()) != 0 {
				t.Fatalf("audit log emitted on invalid request: %+v", auditRepo.list())
			}
		})
	}

	// Valid PUT persists normalized values, invokes live callback, and writes audit log.
	validBody := `{"unknown_ip_policy":"ALLOWLIST","allowed_cidrs":["10.0.1.9/24","10.0.1.1/24","192.168.0.0/16"],"rate_limit_per_ip":300,"rate_burst_per_ip":600,"app_logs_enabled":true}`
	req := httptest.NewRequest(http.MethodPut, "/api/v1/monitoring/syslog/settings", strings.NewReader(validBody))
	req.Header.Set("User-Agent", "theia-test-agent")
	addSessionCookie(req, "adm-tok")
	addCSRFCookieAndHeader(req, "adm-csrf")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("valid PUT status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}

	var resp SyslogSettingsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode PUT response: %v", err)
	}
	if resp.UnknownIPPolicy != domain.SyslogUnknownIPPolicyAllowlist ||
		!sameStringSlice(resp.AllowedCIDRs, []string{"10.0.1.0/24", "192.168.0.0/16"}) ||
		resp.RateLimitPerIP != 300 || resp.RateBurstPerIP != 600 || !resp.AppLogsEnabled {
		t.Fatalf("PUT response = %+v", resp)
	}
	if callbackSettings == nil || callbackSettings.UnknownIPPolicy != domain.SyslogUnknownIPPolicyAllowlist || !callbackSettings.AppLogsEnabled {
		t.Fatalf("callbackSettings = %+v", callbackSettings)
	}
	if got, _ := settingsRepo.Get(domain.SettingMonitoringSyslogAllowedCIDRs); got != "10.0.1.0/24,192.168.0.0/16" {
		t.Fatalf("persisted allowed_cidrs = %q", got)
	}
	if got, _ := settingsRepo.Get(domain.SettingMonitoringSyslogRateLimitPerIP); got != "300" {
		t.Fatalf("persisted rate_limit_per_ip = %q", got)
	}
	if got, _ := settingsRepo.Get(domain.SettingMonitoringSyslogRateBurstPerIP); got != "600" {
		t.Fatalf("persisted rate_burst_per_ip = %q", got)
	}
	if got, _ := settingsRepo.Get(domain.SettingMonitoringAppLogsEnabled); got != "true" {
		t.Fatalf("persisted app_logs_enabled = %q", got)
	}

	logs := auditRepo.list()
	if len(logs) != 1 {
		t.Fatalf("audit log count = %d, want 1", len(logs))
	}
	if logs[0].Action != "monitoring.syslog_settings_updated" || logs[0].Resource != "monitoring_syslog_settings" || logs[0].ResourceID != "global" {
		t.Fatalf("audit entry = %+v", logs[0])
	}
	if logs[0].ActorUserID == nil || *logs[0].ActorUserID != adminUser.User.User.ID {
		t.Fatalf("audit ActorUserID = %v, want %s", logs[0].ActorUserID, adminUser.User.User.ID)
	}
	if !strings.Contains(logs[0].MetadataJSON, `"unknown_ip_policy":"allowlist"`) || !strings.Contains(logs[0].MetadataJSON, `"app_logs_enabled":true`) {
		t.Fatalf("audit MetadataJSON = %s", logs[0].MetadataJSON)
	}
}

func TestMonitoringSyslogSettingsUsesConfigBaselineUntilSavedInDB(t *testing.T) {
	defaults := domain.DefaultSettings()
	for _, key := range []string{
		domain.SettingMonitoringSyslogUnknownIPPolicy,
		domain.SettingMonitoringSyslogAllowedCIDRs,
		domain.SettingMonitoringSyslogRateLimitPerIP,
		domain.SettingMonitoringSyslogRateBurstPerIP,
		domain.SettingMonitoringAppLogsEnabled,
	} {
		if _, exists := defaults[key]; exists {
			t.Fatalf("domain.DefaultSettings() must not seed %q", key)
		}
	}

	settingsRepo := newMockSettingsRepo()
	baseline := domain.SyslogRuntimeSettings{
		UnknownIPPolicy: domain.SyslogUnknownIPPolicyAllowlist,
		AllowedCIDRs:    []string{"10.20.0.0/16"},
		RateLimitPerIP:  450,
		RateBurstPerIP:  900,
		AppLogsEnabled:  true,
	}
	info := SyslogRuntimeInfo{
		VictoriaLogsConfigured: true,
		SyslogEnabled:          true,
		UDPListenAddr:          "0.0.0.0:5514",
		TCPListenAddr:          "0.0.0.0:5514",
		Defaults:               baseline,
	}

	handler := NewMonitoringSyslogSettingsHandler(settingsRepo, nil, info, nil)
	rec := httptest.NewRecorder()
	handler.HandleGet(rec, httptest.NewRequest(http.MethodGet, "/api/v1/monitoring/syslog/settings", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), `"Defaults"`) {
		t.Fatalf("response unexpectedly serialized Defaults: %s", rec.Body.String())
	}

	var got SyslogSettingsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode GET response: %v", err)
	}
	if got.UnknownIPPolicy != domain.SyslogUnknownIPPolicyAllowlist ||
		!sameStringSlice(got.AllowedCIDRs, []string{"10.20.0.0/16"}) ||
		got.RateLimitPerIP != 450 || got.RateBurstPerIP != 900 || !got.AppLogsEnabled {
		t.Fatalf("GET baseline response = %+v, want %+v", got, baseline)
	}

	// Explicit DB override supersedes only the saved key while unsaved keys retain baseline.
	if err := settingsRepo.Set(domain.SettingMonitoringSyslogRateLimitPerIP, "120"); err != nil {
		t.Fatalf("Set rate limit: %v", err)
	}
	rec = httptest.NewRecorder()
	handler.HandleGet(rec, httptest.NewRequest(http.MethodGet, "/api/v1/monitoring/syslog/settings", nil))
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode GET response after partial override: %v", err)
	}
	if got.RateLimitPerIP != 120 || got.RateBurstPerIP != 900 || got.UnknownIPPolicy != domain.SyslogUnknownIPPolicyAllowlist || !got.AppLogsEnabled {
		t.Fatalf("GET partial override response = %+v", got)
	}
}
