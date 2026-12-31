package api

// This file exercises router auth behavior so refactors preserve the documented contract.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/lollinoo/theia/internal/domain"
	"github.com/lollinoo/theia/internal/monitoringalerts/notifier"
	"github.com/lollinoo/theia/internal/monitoringquery"
	"github.com/lollinoo/theia/internal/service"
	"github.com/lollinoo/theia/internal/ws"
)

const (
	testSessionToken = "test-session-token"
	testCSRFToken    = "test-csrf-token"
)

func TestNewRouterRequiresUserSessionForProtectedSurface(t *testing.T) {
	router := newAuthTestRouter(newFakeAPIAuthProvider())

	tests := []struct {
		name   string
		method string
		path   string
	}{
		{name: "settings", method: http.MethodGet, path: "/api/v1/settings"},
		{name: "user settings", method: http.MethodGet, path: "/api/v1/settings/me"},
		{name: "bridge token", method: http.MethodPost, path: "/api/v1/bridge/token/00000000-0000-0000-0000-000000000001"},
		{name: "bridge launch request", method: http.MethodPost, path: "/api/v1/bridge/launch-requests/00000000-0000-0000-0000-000000000001"},
		{name: "health", method: http.MethodGet, path: "/api/v1/health"},
		{name: "websocket", method: http.MethodGet, path: "/api/v1/ws"},
		{name: "admin users", method: http.MethodGet, path: "/api/v1/admin/users"},
		{name: "monitoring dashboards list", method: http.MethodGet, path: "/api/v1/monitoring/dashboards"},
		{name: "monitoring dashboards create", method: http.MethodPost, path: "/api/v1/monitoring/dashboards"},
		{name: "monitoring dashboards presets", method: http.MethodGet, path: "/api/v1/monitoring/dashboards/presets"},
		{name: "monitoring dashboards import preview", method: http.MethodPost, path: "/api/v1/monitoring/dashboards/import/preview"},
		{name: "monitoring dashboards import", method: http.MethodPost, path: "/api/v1/monitoring/dashboards/import"},
		{name: "monitoring dashboard get", method: http.MethodGet, path: "/api/v1/monitoring/dashboards/dash-1"},
		{name: "monitoring dashboard export", method: http.MethodGet, path: "/api/v1/monitoring/dashboards/dash-1/export"},
		{name: "monitoring dashboard update", method: http.MethodPut, path: "/api/v1/monitoring/dashboards/dash-1"},
		{name: "monitoring dashboard delete", method: http.MethodDelete, path: "/api/v1/monitoring/dashboards/dash-1"},
		{name: "monitoring dashboard clone", method: http.MethodPost, path: "/api/v1/monitoring/dashboards/dash-1/clone"},
		{name: "monitoring datasources list", method: http.MethodGet, path: "/api/v1/monitoring/datasources"},
		{name: "monitoring datasources create", method: http.MethodPost, path: "/api/v1/monitoring/datasources"},
		{name: "monitoring datasources draft test", method: http.MethodPost, path: "/api/v1/monitoring/datasources/test"},
		{name: "monitoring datasource item test", method: http.MethodPost, path: "/api/v1/monitoring/datasources/ds-1/test"},
		{name: "monitoring query instant", method: http.MethodPost, path: "/api/v1/monitoring/query/instant"},
		{name: "monitoring query range", method: http.MethodPost, path: "/api/v1/monitoring/query/range"},
		{name: "monitoring query labels", method: http.MethodPost, path: "/api/v1/monitoring/query/labels"},
		{name: "monitoring query label values", method: http.MethodPost, path: "/api/v1/monitoring/query/label-values"},
		{name: "monitoring query series", method: http.MethodPost, path: "/api/v1/monitoring/query/series"},
		{name: "monitoring query logs", method: http.MethodPost, path: "/api/v1/monitoring/query/logs"},
		{name: "monitoring logs query", method: http.MethodPost, path: "/api/v1/monitoring/logs/query"},
		{name: "monitoring logs tail", method: http.MethodGet, path: "/api/v1/monitoring/logs/tail"},
		{name: "monitoring syslog settings", method: http.MethodGet, path: "/api/v1/monitoring/syslog/settings"},
		{name: "monitoring alerts active", method: http.MethodGet, path: "/api/v1/monitoring/alerts/active"},
		{name: "monitoring alerts history", method: http.MethodGet, path: "/api/v1/monitoring/alerts/history"},
		{name: "monitoring alert rules list", method: http.MethodGet, path: "/api/v1/monitoring/alerts/rules"},
		{name: "monitoring alert rules create", method: http.MethodPost, path: "/api/v1/monitoring/alerts/rules"},
		{name: "monitoring alert rules draft test", method: http.MethodPost, path: "/api/v1/monitoring/alerts/rules/test"},
		{name: "monitoring alert rule test", method: http.MethodPost, path: "/api/v1/monitoring/alerts/rules/r-1/test"},
		{name: "monitoring alert rule get", method: http.MethodGet, path: "/api/v1/monitoring/alerts/rules/r-1"},
		{name: "monitoring alert silences list", method: http.MethodGet, path: "/api/v1/monitoring/alerts/silences"},
		{name: "monitoring alert silences create", method: http.MethodPost, path: "/api/v1/monitoring/alerts/silences"},
		{name: "monitoring alert silence expire", method: http.MethodDelete, path: "/api/v1/monitoring/alerts/silences/s-1"},
		{name: "monitoring alert channels list", method: http.MethodGet, path: "/api/v1/monitoring/alerts/channels"},
		{name: "monitoring alert channels create", method: http.MethodPost, path: "/api/v1/monitoring/alerts/channels"},
		{name: "monitoring alert channels draft test", method: http.MethodPost, path: "/api/v1/monitoring/alerts/channels/test"},
		{name: "monitoring alert channel test", method: http.MethodPost, path: "/api/v1/monitoring/alerts/channels/c-1/test"},
		{name: "monitoring alert channel get", method: http.MethodGet, path: "/api/v1/monitoring/alerts/channels/c-1"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(tt.method, tt.path, nil)
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("status = %d, want 401", rec.Code)
			}
		})
	}
}

func TestRequiredPermissionsForRegisteredProtectedRoutes(t *testing.T) {
	id := "00000000-0000-0000-0000-000000000001"
	roleID := "viewer"
	routeTests := []struct {
		name   string
		method string
		path   string
		want   []string
	}{
		{name: "websocket", method: http.MethodGet, path: "/api/v1/ws", want: []string{domain.PermissionTopologyRead}},
		{name: "health", method: http.MethodGet, path: "/api/v1/health", want: []string{domain.PermissionSettingsRead}},
		{name: "prometheus health", method: http.MethodGet, path: "/api/v1/prometheus/health", want: []string{domain.PermissionSettingsRead}},
		{name: "runtime overview", method: http.MethodGet, path: "/api/v1/runtime/overview", want: []string{domain.PermissionTopologyRead}},

		{name: "settings list", method: http.MethodGet, path: "/api/v1/settings", want: []string{domain.PermissionSettingsRead}},
		{name: "settings key read", method: http.MethodGet, path: "/api/v1/settings/" + domain.SettingBridgePort, want: []string{domain.PermissionSettingsRead}},
		{name: "settings key update", method: http.MethodPut, path: "/api/v1/settings/" + domain.SettingBridgePort, want: []string{domain.PermissionSettingsUpdate}},
		{name: "account settings read", method: http.MethodGet, path: "/api/v1/settings/me", want: []string{domain.PermissionAccountManage}},
		{name: "account settings update", method: http.MethodPatch, path: "/api/v1/settings/me", want: []string{domain.PermissionAccountManage}},
		{name: "bridge settings read", method: http.MethodGet, path: "/api/v1/settings/bridge", want: []string{domain.PermissionAccountManage}},
		{name: "bridge secret create", method: http.MethodPost, path: "/api/v1/settings/bridge/secret", want: []string{domain.PermissionAccountManage}},
		{name: "bridge secret rotate", method: http.MethodPost, path: "/api/v1/settings/bridge/secret/rotate", want: []string{domain.PermissionAccountManage}},
		{name: "bridge secret revoke", method: http.MethodPost, path: "/api/v1/settings/bridge/secret/revoke", want: []string{domain.PermissionAccountManage}},
		{name: "bridge connector config", method: http.MethodGet, path: "/api/v1/settings/bridge/connector/config", want: []string{domain.PermissionAccountManage}},
		{name: "bridge connector download", method: http.MethodGet, path: "/api/v1/settings/bridge/connector/download/linux/amd64", want: []string{domain.PermissionAccountManage}},

		{name: "topology canvas", method: http.MethodGet, path: "/api/v1/topology/canvas", want: []string{domain.PermissionTopologyRead}},
		{name: "canvas legacy", method: http.MethodGet, path: "/api/v1/canvas", want: []string{domain.PermissionTopologyRead}},
		{name: "canvas maps list", method: http.MethodGet, path: "/api/v1/canvas/maps", want: []string{domain.PermissionTopologyRead}},
		{name: "canvas maps create", method: http.MethodPost, path: "/api/v1/canvas/maps", want: []string{domain.PermissionTopologyUpdate}},
		{name: "canvas map get", method: http.MethodGet, path: "/api/v1/canvas/maps/" + id, want: []string{domain.PermissionTopologyRead}},
		{name: "canvas map patch", method: http.MethodPatch, path: "/api/v1/canvas/maps/" + id, want: []string{domain.PermissionTopologyUpdate}},
		{name: "canvas map delete", method: http.MethodDelete, path: "/api/v1/canvas/maps/" + id, want: []string{domain.PermissionTopologyUpdate}},
		{name: "canvas map duplicate", method: http.MethodPost, path: "/api/v1/canvas/maps/" + id + "/duplicate", want: []string{domain.PermissionTopologyUpdate}},
		{name: "canvas map primary", method: http.MethodPost, path: "/api/v1/canvas/maps/" + id + "/primary", want: []string{domain.PermissionTopologyUpdate}},
		{name: "canvas map topology", method: http.MethodGet, path: "/api/v1/canvas/maps/" + id + "/topology", want: []string{domain.PermissionTopologyRead}},
		{name: "canvas map bootstrap", method: http.MethodGet, path: "/api/v1/canvas/maps/" + id + "/bootstrap", want: []string{domain.PermissionTopologyRead}},
		{name: "canvas map positions read", method: http.MethodGet, path: "/api/v1/canvas/maps/" + id + "/positions", want: []string{domain.PermissionTopologyRead}},
		{name: "canvas map positions update", method: http.MethodPut, path: "/api/v1/canvas/maps/" + id + "/positions", want: []string{domain.PermissionTopologyUpdate}},
		{name: "canvas map device areas update", method: http.MethodPut, path: "/api/v1/canvas/maps/" + id + "/device-areas", want: []string{domain.PermissionTopologyUpdate}},
		{name: "canvas map areas list", method: http.MethodGet, path: "/api/v1/canvas/maps/" + id + "/areas", want: []string{domain.PermissionTopologyRead}},
		{name: "canvas map areas create", method: http.MethodPost, path: "/api/v1/canvas/maps/" + id + "/areas", want: []string{domain.PermissionTopologyUpdate}},
		{name: "canvas map area update", method: http.MethodPut, path: "/api/v1/canvas/maps/" + id + "/areas/" + id, want: []string{domain.PermissionTopologyUpdate}},
		{name: "canvas map area delete", method: http.MethodDelete, path: "/api/v1/canvas/maps/" + id + "/areas/" + id, want: []string{domain.PermissionTopologyUpdate}},
		{name: "canvas map device add", method: http.MethodPost, path: "/api/v1/canvas/maps/" + id + "/devices/" + id, want: []string{domain.PermissionTopologyUpdate}},
		{name: "canvas map device patch", method: http.MethodPatch, path: "/api/v1/canvas/maps/" + id + "/devices/" + id, want: []string{domain.PermissionTopologyUpdate}},
		{name: "canvas map device remove", method: http.MethodDelete, path: "/api/v1/canvas/maps/" + id + "/devices/" + id, want: []string{domain.PermissionTopologyUpdate}},
		{name: "canvas map link route update", method: http.MethodPut, path: "/api/v1/canvas/maps/" + id + "/link-routes/" + id, want: []string{domain.PermissionTopologyUpdate}},
		{name: "canvas map link route delete", method: http.MethodDelete, path: "/api/v1/canvas/maps/" + id + "/link-routes/" + id, want: []string{domain.PermissionTopologyUpdate}},

		{name: "devices list", method: http.MethodGet, path: "/api/v1/devices", want: []string{domain.PermissionDevicesRead}},
		{name: "devices create", method: http.MethodPost, path: "/api/v1/devices", want: []string{domain.PermissionDevicesCreate, domain.PermissionDevicesUpdate}},
		{name: "devices batch", method: http.MethodPost, path: "/api/v1/devices/batch", want: []string{domain.PermissionDevicesCreate, domain.PermissionDevicesUpdate}},
		{name: "devices orphans", method: http.MethodGet, path: "/api/v1/devices/orphans", want: []string{domain.PermissionDevicesRead}},
		{name: "device read", method: http.MethodGet, path: "/api/v1/devices/" + id, want: []string{domain.PermissionDevicesRead}},
		{name: "device update", method: http.MethodPut, path: "/api/v1/devices/" + id, want: []string{domain.PermissionDevicesUpdate}},
		{name: "device delete", method: http.MethodDelete, path: "/api/v1/devices/" + id, want: []string{domain.PermissionDevicesDelete}},
		{name: "device interfaces", method: http.MethodGet, path: "/api/v1/devices/" + id + "/interfaces", want: []string{domain.PermissionTopologyRead}},
		{name: "device probe", method: http.MethodPost, path: "/api/v1/devices/" + id + "/probe", want: []string{domain.PermissionDevicesUpdate}},
		{name: "device snmp test", method: http.MethodPost, path: "/api/v1/devices/" + id + "/snmp-test", want: []string{domain.PermissionDevicesUpdate}},
		{name: "device topology discovery", method: http.MethodPost, path: "/api/v1/devices/" + id + "/topology-discovery", want: []string{domain.PermissionTopologyUpdate}},
		{name: "device address reachability", method: http.MethodPost, path: "/api/v1/devices/" + id + "/addresses/reachability", want: []string{domain.PermissionDevicesUpdate}},
		{name: "device ssh test", method: http.MethodPost, path: "/api/v1/devices/" + id + "/ssh-credentials/test", want: []string{domain.PermissionDevicesCreate, domain.PermissionDevicesUpdate}},
		{name: "device ssh host key reset", method: http.MethodPost, path: "/api/v1/devices/" + id + "/ssh-host-key/reset", want: []string{domain.PermissionBackupsUpdate}},
		{name: "device backup list", method: http.MethodGet, path: "/api/v1/devices/" + id + "/backups", want: []string{domain.PermissionBackupsRead}},
		{name: "device backup trigger", method: http.MethodPost, path: "/api/v1/devices/" + id + "/backups", want: []string{domain.PermissionBackupsUpdate}},
		{name: "device backup latest", method: http.MethodGet, path: "/api/v1/devices/" + id + "/backups/latest", want: []string{domain.PermissionBackupsRead}},
		{name: "device credential assignments", method: http.MethodGet, path: "/api/v1/devices/" + id + "/credential-profiles", want: []string{domain.PermissionCredentialsRead}},
		{name: "device credential assign", method: http.MethodPost, path: "/api/v1/devices/" + id + "/credential-profiles", want: []string{domain.PermissionCredentialsUpdate}},
		{name: "device credential unassign", method: http.MethodDelete, path: "/api/v1/devices/" + id + "/credential-profiles/" + id, want: []string{domain.PermissionCredentialsUpdate}},
		{name: "device winbox set", method: http.MethodPut, path: "/api/v1/devices/" + id + "/winbox-profile", want: []string{domain.PermissionCredentialsUpdate}},
		{name: "device winbox clear", method: http.MethodDelete, path: "/api/v1/devices/" + id + "/winbox-profile", want: []string{domain.PermissionCredentialsUpdate}},
		{name: "device winbox credentials legacy", method: http.MethodGet, path: "/api/v1/devices/" + id + "/winbox-credentials", want: []string{domain.PermissionCredentialsRead}},
		{name: "device winbox credentials reveal", method: http.MethodPost, path: "/api/v1/devices/" + id + "/winbox-credentials/reveal", want: []string{domain.PermissionCredentialsReveal}},

		{name: "links list", method: http.MethodGet, path: "/api/v1/links", want: []string{domain.PermissionTopologyRead}},
		{name: "links create", method: http.MethodPost, path: "/api/v1/links", want: []string{domain.PermissionTopologyUpdate}},
		{name: "link update", method: http.MethodPut, path: "/api/v1/links/" + id, want: []string{domain.PermissionTopologyUpdate}},
		{name: "link delete", method: http.MethodDelete, path: "/api/v1/links/" + id, want: []string{domain.PermissionTopologyUpdate}},
		{name: "positions list", method: http.MethodGet, path: "/api/v1/positions", want: []string{domain.PermissionTopologyRead}},
		{name: "positions update", method: http.MethodPut, path: "/api/v1/positions", want: []string{domain.PermissionTopologyUpdate}},

		{name: "grafana profiles list", method: http.MethodGet, path: "/api/v1/grafana/dashboard-profiles", want: []string{domain.PermissionSettingsRead}},
		{name: "grafana profiles create", method: http.MethodPost, path: "/api/v1/grafana/dashboard-profiles", want: []string{domain.PermissionSettingsUpdate}},
		{name: "grafana profile update", method: http.MethodPut, path: "/api/v1/grafana/dashboard-profiles/" + id, want: []string{domain.PermissionSettingsUpdate}},
		{name: "grafana profile delete", method: http.MethodDelete, path: "/api/v1/grafana/dashboard-profiles/" + id, want: []string{domain.PermissionSettingsUpdate}},
		{name: "grafana override update", method: http.MethodPut, path: "/api/v1/grafana/device-overrides/" + id, want: []string{domain.PermissionSettingsUpdate}},

		{name: "snmp profiles list", method: http.MethodGet, path: "/api/v1/snmp-profiles", want: []string{domain.PermissionCredentialsRead}},
		{name: "snmp profiles create", method: http.MethodPost, path: "/api/v1/snmp-profiles", want: []string{domain.PermissionCredentialsUpdate}},
		{name: "snmp profile read", method: http.MethodGet, path: "/api/v1/snmp-profiles/" + id, want: []string{domain.PermissionCredentialsRead}},
		{name: "snmp profile update", method: http.MethodPut, path: "/api/v1/snmp-profiles/" + id, want: []string{domain.PermissionCredentialsUpdate}},
		{name: "snmp profile delete", method: http.MethodDelete, path: "/api/v1/snmp-profiles/" + id, want: []string{domain.PermissionCredentialsUpdate}},
		{name: "snmp profile reveal", method: http.MethodPost, path: "/api/v1/snmp-profiles/" + id + "/reveal", want: []string{domain.PermissionCredentialsReveal}},
		{name: "credential profiles list", method: http.MethodGet, path: "/api/v1/credential-profiles", want: []string{domain.PermissionCredentialsRead}},
		{name: "credential profiles create", method: http.MethodPost, path: "/api/v1/credential-profiles", want: []string{domain.PermissionCredentialsUpdate}},
		{name: "credential profile read", method: http.MethodGet, path: "/api/v1/credential-profiles/" + id, want: []string{domain.PermissionCredentialsRead}},
		{name: "credential profile update", method: http.MethodPut, path: "/api/v1/credential-profiles/" + id, want: []string{domain.PermissionCredentialsUpdate}},
		{name: "credential profile delete", method: http.MethodDelete, path: "/api/v1/credential-profiles/" + id, want: []string{domain.PermissionCredentialsUpdate}},
		{name: "credential profile test", method: http.MethodPost, path: "/api/v1/credential-profiles/" + id + "/test", want: []string{domain.PermissionCredentialsUpdate}},

		{name: "areas list", method: http.MethodGet, path: "/api/v1/areas", want: []string{domain.PermissionTopologyRead}},
		{name: "areas create", method: http.MethodPost, path: "/api/v1/areas", want: []string{domain.PermissionTopologyUpdate}},
		{name: "area read", method: http.MethodGet, path: "/api/v1/areas/" + id, want: []string{domain.PermissionTopologyRead}},
		{name: "area update", method: http.MethodPut, path: "/api/v1/areas/" + id, want: []string{domain.PermissionTopologyUpdate}},
		{name: "area delete", method: http.MethodDelete, path: "/api/v1/areas/" + id, want: []string{domain.PermissionTopologyUpdate}},

		{name: "backup bulk status", method: http.MethodGet, path: "/api/v1/backups/bulk/status", want: []string{domain.PermissionBackupsRead}},
		{name: "backup bulk run latest", method: http.MethodGet, path: "/api/v1/backups/bulk-runs/latest", want: []string{domain.PermissionBackupsRead}},
		{name: "backup bulk run start", method: http.MethodPost, path: "/api/v1/backups/bulk-runs", want: []string{domain.PermissionBackupsUpdate}},
		{name: "backup bulk run get", method: http.MethodGet, path: "/api/v1/backups/bulk-runs/" + id, want: []string{domain.PermissionBackupsRead}},
		{name: "backup bulk run pause", method: http.MethodPost, path: "/api/v1/backups/bulk-runs/" + id + "/pause", want: []string{domain.PermissionBackupsUpdate}},
		{name: "backup bulk run resume", method: http.MethodPost, path: "/api/v1/backups/bulk-runs/" + id + "/resume", want: []string{domain.PermissionBackupsUpdate}},
		{name: "backup bulk run cancel", method: http.MethodPost, path: "/api/v1/backups/bulk-runs/" + id + "/cancel", want: []string{domain.PermissionBackupsUpdate}},
		{name: "backup bulk download", method: http.MethodPost, path: "/api/v1/backups/bulk-download", want: []string{domain.PermissionBackupsUpdate}},
		{name: "backup job get", method: http.MethodGet, path: "/api/v1/backup-jobs/" + id, want: []string{domain.PermissionBackupsRead}},
		{name: "backup job delete", method: http.MethodDelete, path: "/api/v1/backup-jobs/" + id, want: []string{domain.PermissionBackupsUpdate}},
		{name: "backup file download", method: http.MethodGet, path: "/api/v1/backup-files/" + id + "/download", want: []string{domain.PermissionBackupsRead}},
		{name: "backup file content", method: http.MethodGet, path: "/api/v1/backup-files/" + id + "/content", want: []string{domain.PermissionBackupsRead}},

		{name: "vendors list", method: http.MethodGet, path: "/api/v1/vendors", want: []string{domain.PermissionSettingsRead}},
		{name: "vendor read", method: http.MethodGet, path: "/api/v1/vendors/mikrotik", want: []string{domain.PermissionSettingsRead}},
		{name: "vendor update", method: http.MethodPut, path: "/api/v1/vendors/mikrotik", want: []string{domain.PermissionSettingsUpdate}},

		{name: "instance backups list", method: http.MethodGet, path: "/api/v1/instance-backups", want: []string{domain.PermissionBackupsRead}},
		{name: "instance backup create", method: http.MethodPost, path: "/api/v1/instance-backups", want: []string{domain.PermissionBackupsUpdate}},
		{name: "instance backup restore", method: http.MethodPost, path: "/api/v1/instance-backups/restore", want: []string{domain.PermissionBackupsUpdate}},
		{name: "instance backup get", method: http.MethodGet, path: "/api/v1/instance-backups/" + id, want: []string{domain.PermissionBackupsRead}},
		{name: "instance backup delete", method: http.MethodDelete, path: "/api/v1/instance-backups/" + id, want: []string{domain.PermissionBackupsUpdate}},
		{name: "instance backup download", method: http.MethodGet, path: "/api/v1/instance-backups/" + id + "/download", want: []string{domain.PermissionBackupsRead}},
		{name: "instance backup cancel", method: http.MethodPost, path: "/api/v1/instance-backups/" + id + "/cancel", want: []string{domain.PermissionBackupsUpdate}},

		{name: "bridge binary download", method: http.MethodGet, path: "/api/v1/bridge/download/linux/amd64", want: []string{domain.PermissionSettingsRead}},
		{name: "bridge launch request", method: http.MethodPost, path: "/api/v1/bridge/launch-requests/" + id, want: []string{domain.PermissionBridgeTokenCreate}},
		{name: "bridge legacy token", method: http.MethodPost, path: "/api/v1/bridge/token/" + id, want: []string{domain.PermissionBridgeTokenCreate}},

		{name: "admin dashboard", method: http.MethodGet, path: "/api/v1/admin/dashboard", want: []string{domain.PermissionAdminDashboard}},
		{name: "admin users list", method: http.MethodGet, path: "/api/v1/admin/users", want: []string{domain.PermissionUsersRead}},
		{name: "admin users create", method: http.MethodPost, path: "/api/v1/admin/users", want: []string{domain.PermissionUsersCreate, domain.PermissionUsersUpdate}},
		{name: "admin user read", method: http.MethodGet, path: "/api/v1/admin/users/" + id, want: []string{domain.PermissionUsersRead}},
		{name: "admin user update", method: http.MethodPatch, path: "/api/v1/admin/users/" + id, want: []string{domain.PermissionUsersUpdate}},
		{name: "admin user status", method: http.MethodPatch, path: "/api/v1/admin/users/" + id + "/status", want: []string{domain.PermissionUsersUpdate}},
		{name: "admin user role assign", method: http.MethodPost, path: "/api/v1/admin/users/" + id + "/roles", want: []string{domain.PermissionRolesAssign}},
		{name: "admin user role remove", method: http.MethodDelete, path: "/api/v1/admin/users/" + id + "/roles/" + roleID, want: []string{domain.PermissionRolesAssign}},
		{name: "admin user password reset", method: http.MethodPost, path: "/api/v1/admin/users/" + id + "/password-reset", want: []string{domain.PermissionUsersUpdate}},
		{name: "admin roles list", method: http.MethodGet, path: "/api/v1/admin/roles", want: []string{domain.PermissionRolesRead}},
		{name: "admin role permissions update", method: http.MethodPatch, path: "/api/v1/admin/roles/" + roleID + "/permissions", want: []string{domain.PermissionRolesUpdate}},
		{name: "admin permissions list", method: http.MethodGet, path: "/api/v1/admin/permissions", want: []string{domain.PermissionRolesRead}},
		{name: "admin audit logs", method: http.MethodGet, path: "/api/v1/admin/audit-logs", want: []string{domain.PermissionAuditLogsRead}},

		{name: "monitoring dashboards get", method: http.MethodGet, path: "/api/v1/monitoring/dashboards", want: []string{domain.PermissionMonitoringRead}},
		{name: "monitoring dashboards head", method: http.MethodHead, path: "/api/v1/monitoring/dashboards", want: []string{domain.PermissionMonitoringRead}},
		{name: "monitoring dashboards create", method: http.MethodPost, path: "/api/v1/monitoring/dashboards", want: []string{domain.PermissionDashboardsWrite}},
		{name: "monitoring dashboards presets get", method: http.MethodGet, path: "/api/v1/monitoring/dashboards/presets", want: []string{domain.PermissionMonitoringRead}},
		{name: "monitoring dashboards presets head", method: http.MethodHead, path: "/api/v1/monitoring/dashboards/presets", want: []string{domain.PermissionMonitoringRead}},
		{name: "monitoring dashboards import preview", method: http.MethodPost, path: "/api/v1/monitoring/dashboards/import/preview", want: []string{domain.PermissionDashboardsWrite}},
		{name: "monitoring dashboards import", method: http.MethodPost, path: "/api/v1/monitoring/dashboards/import", want: []string{domain.PermissionDashboardsWrite}},
		{name: "monitoring dashboard clone", method: http.MethodPost, path: "/api/v1/monitoring/dashboards/" + id + "/clone", want: []string{domain.PermissionDashboardsWrite}},
		{name: "monitoring dashboard export get", method: http.MethodGet, path: "/api/v1/monitoring/dashboards/" + id + "/export", want: []string{domain.PermissionMonitoringRead}},
		{name: "monitoring dashboard export head", method: http.MethodHead, path: "/api/v1/monitoring/dashboards/" + id + "/export", want: []string{domain.PermissionMonitoringRead}},
		{name: "monitoring dashboard get", method: http.MethodGet, path: "/api/v1/monitoring/dashboards/" + id, want: []string{domain.PermissionMonitoringRead}},
		{name: "monitoring dashboard head", method: http.MethodHead, path: "/api/v1/monitoring/dashboards/" + id, want: []string{domain.PermissionMonitoringRead}},
		{name: "monitoring dashboard put", method: http.MethodPut, path: "/api/v1/monitoring/dashboards/" + id, want: []string{domain.PermissionDashboardsWrite}},
		{name: "monitoring dashboard delete", method: http.MethodDelete, path: "/api/v1/monitoring/dashboards/" + id, want: []string{domain.PermissionDashboardsWrite}},
		{name: "monitoring datasources get", method: http.MethodGet, path: "/api/v1/monitoring/datasources", want: []string{domain.PermissionMonitoringRead, domain.PermissionLogsRead, domain.PermissionDatasourcesManage}},
		{name: "monitoring datasources head", method: http.MethodHead, path: "/api/v1/monitoring/datasources", want: []string{domain.PermissionMonitoringRead, domain.PermissionLogsRead, domain.PermissionDatasourcesManage}},
		{name: "monitoring datasources create", method: http.MethodPost, path: "/api/v1/monitoring/datasources", want: []string{domain.PermissionDatasourcesManage}},
		{name: "monitoring datasources draft test", method: http.MethodPost, path: "/api/v1/monitoring/datasources/test", want: []string{domain.PermissionDatasourcesManage}},
		{name: "monitoring datasource item test", method: http.MethodPost, path: "/api/v1/monitoring/datasources/" + id + "/test", want: []string{domain.PermissionDatasourcesManage}},
		{name: "monitoring datasource get", method: http.MethodGet, path: "/api/v1/monitoring/datasources/" + id, want: []string{domain.PermissionMonitoringRead, domain.PermissionLogsRead, domain.PermissionDatasourcesManage}},
		{name: "monitoring datasource head", method: http.MethodHead, path: "/api/v1/monitoring/datasources/" + id, want: []string{domain.PermissionMonitoringRead, domain.PermissionLogsRead, domain.PermissionDatasourcesManage}},
		{name: "monitoring datasource put", method: http.MethodPut, path: "/api/v1/monitoring/datasources/" + id, want: []string{domain.PermissionDatasourcesManage}},
		{name: "monitoring datasource delete", method: http.MethodDelete, path: "/api/v1/monitoring/datasources/" + id, want: []string{domain.PermissionDatasourcesManage}},
		{name: "monitoring query instant", method: http.MethodPost, path: "/api/v1/monitoring/query/instant", want: []string{domain.PermissionMonitoringRead}},
		{name: "monitoring query range", method: http.MethodPost, path: "/api/v1/monitoring/query/range", want: []string{domain.PermissionMonitoringRead}},
		{name: "monitoring query labels", method: http.MethodPost, path: "/api/v1/monitoring/query/labels", want: []string{domain.PermissionMonitoringRead, domain.PermissionLogsRead}},
		{name: "monitoring query label values", method: http.MethodPost, path: "/api/v1/monitoring/query/label-values", want: []string{domain.PermissionMonitoringRead, domain.PermissionLogsRead}},
		{name: "monitoring query series", method: http.MethodPost, path: "/api/v1/monitoring/query/series", want: []string{domain.PermissionMonitoringRead}},
		{name: "monitoring query logs", method: http.MethodPost, path: "/api/v1/monitoring/query/logs", want: []string{domain.PermissionLogsRead}},
		{name: "monitoring logs query", method: http.MethodPost, path: "/api/v1/monitoring/logs/query", want: []string{domain.PermissionLogsRead}},
		{name: "monitoring logs histogram", method: http.MethodPost, path: "/api/v1/monitoring/logs/histogram", want: []string{domain.PermissionLogsRead}},
		{name: "monitoring logs aggregations", method: http.MethodPost, path: "/api/v1/monitoring/logs/aggregations", want: []string{domain.PermissionLogsRead}},
		{name: "monitoring logs export", method: http.MethodPost, path: "/api/v1/monitoring/logs/export", want: []string{domain.PermissionLogsRead}},
		{name: "monitoring logs tail", method: http.MethodGet, path: "/api/v1/monitoring/logs/tail", want: []string{domain.PermissionLogsRead}},
		{name: "monitoring saved queries list", method: http.MethodGet, path: "/api/v1/monitoring/logs/saved-queries", want: []string{domain.PermissionLogsRead}},
		{name: "monitoring saved queries head", method: http.MethodHead, path: "/api/v1/monitoring/logs/saved-queries", want: []string{domain.PermissionLogsRead}},
		{name: "monitoring saved queries create", method: http.MethodPost, path: "/api/v1/monitoring/logs/saved-queries", want: []string{domain.PermissionLogsRead}},
		{name: "monitoring saved query update", method: http.MethodPut, path: "/api/v1/monitoring/logs/saved-queries/" + id, want: []string{domain.PermissionLogsRead}},
		{name: "monitoring saved query delete", method: http.MethodDelete, path: "/api/v1/monitoring/logs/saved-queries/" + id, want: []string{domain.PermissionLogsRead}},
		{name: "monitoring syslog settings get", method: http.MethodGet, path: "/api/v1/monitoring/syslog/settings", want: []string{domain.PermissionDatasourcesManage}},
		{name: "monitoring syslog settings head", method: http.MethodHead, path: "/api/v1/monitoring/syslog/settings", want: []string{domain.PermissionDatasourcesManage}},
		{name: "monitoring syslog settings put", method: http.MethodPut, path: "/api/v1/monitoring/syslog/settings", want: []string{domain.PermissionDatasourcesManage}},
		{name: "monitoring alerts active get", method: http.MethodGet, path: "/api/v1/monitoring/alerts/active", want: []string{domain.PermissionMonitoringRead, domain.PermissionAlertsManage, domain.PermissionDatasourcesManage}},
		{name: "monitoring alerts active head", method: http.MethodHead, path: "/api/v1/monitoring/alerts/active", want: []string{domain.PermissionMonitoringRead, domain.PermissionAlertsManage, domain.PermissionDatasourcesManage}},
		{name: "monitoring alerts history get", method: http.MethodGet, path: "/api/v1/monitoring/alerts/history", want: []string{domain.PermissionMonitoringRead, domain.PermissionAlertsManage, domain.PermissionDatasourcesManage}},
		{name: "monitoring alerts history head", method: http.MethodHead, path: "/api/v1/monitoring/alerts/history", want: []string{domain.PermissionMonitoringRead, domain.PermissionAlertsManage, domain.PermissionDatasourcesManage}},
		{name: "monitoring alert rules list", method: http.MethodGet, path: "/api/v1/monitoring/alerts/rules", want: []string{domain.PermissionMonitoringRead, domain.PermissionAlertsManage, domain.PermissionDatasourcesManage}},
		{name: "monitoring alert rules head", method: http.MethodHead, path: "/api/v1/monitoring/alerts/rules", want: []string{domain.PermissionMonitoringRead, domain.PermissionAlertsManage, domain.PermissionDatasourcesManage}},
		{name: "monitoring alert rules create", method: http.MethodPost, path: "/api/v1/monitoring/alerts/rules", want: []string{domain.PermissionAlertsManage}},
		{name: "monitoring alert rules draft test", method: http.MethodPost, path: "/api/v1/monitoring/alerts/rules/test", want: []string{domain.PermissionAlertsManage}},
		{name: "monitoring alert rule item test", method: http.MethodPost, path: "/api/v1/monitoring/alerts/rules/" + id + "/test", want: []string{domain.PermissionAlertsManage}},
		{name: "monitoring alert rule get", method: http.MethodGet, path: "/api/v1/monitoring/alerts/rules/" + id, want: []string{domain.PermissionMonitoringRead, domain.PermissionAlertsManage, domain.PermissionDatasourcesManage}},
		{name: "monitoring alert rule head", method: http.MethodHead, path: "/api/v1/monitoring/alerts/rules/" + id, want: []string{domain.PermissionMonitoringRead, domain.PermissionAlertsManage, domain.PermissionDatasourcesManage}},
		{name: "monitoring alert rule put", method: http.MethodPut, path: "/api/v1/monitoring/alerts/rules/" + id, want: []string{domain.PermissionAlertsManage}},
		{name: "monitoring alert rule delete", method: http.MethodDelete, path: "/api/v1/monitoring/alerts/rules/" + id, want: []string{domain.PermissionAlertsManage}},
		{name: "monitoring alert silences list", method: http.MethodGet, path: "/api/v1/monitoring/alerts/silences", want: []string{domain.PermissionMonitoringRead, domain.PermissionAlertsManage, domain.PermissionDatasourcesManage}},
		{name: "monitoring alert silences head", method: http.MethodHead, path: "/api/v1/monitoring/alerts/silences", want: []string{domain.PermissionMonitoringRead, domain.PermissionAlertsManage, domain.PermissionDatasourcesManage}},
		{name: "monitoring alert silences create", method: http.MethodPost, path: "/api/v1/monitoring/alerts/silences", want: []string{domain.PermissionAlertsManage}},
		{name: "monitoring alert silence delete", method: http.MethodDelete, path: "/api/v1/monitoring/alerts/silences/" + id, want: []string{domain.PermissionAlertsManage}},
		{name: "monitoring alert channels list", method: http.MethodGet, path: "/api/v1/monitoring/alerts/channels", want: []string{domain.PermissionDatasourcesManage, domain.PermissionAlertsManage}},
		{name: "monitoring alert channels head", method: http.MethodHead, path: "/api/v1/monitoring/alerts/channels", want: []string{domain.PermissionDatasourcesManage, domain.PermissionAlertsManage}},
		{name: "monitoring alert channels create", method: http.MethodPost, path: "/api/v1/monitoring/alerts/channels", want: []string{domain.PermissionDatasourcesManage}},
		{name: "monitoring alert channels draft test", method: http.MethodPost, path: "/api/v1/monitoring/alerts/channels/test", want: []string{domain.PermissionDatasourcesManage}},
		{name: "monitoring alert channel item test", method: http.MethodPost, path: "/api/v1/monitoring/alerts/channels/" + id + "/test", want: []string{domain.PermissionDatasourcesManage}},
		{name: "monitoring alert channel get", method: http.MethodGet, path: "/api/v1/monitoring/alerts/channels/" + id, want: []string{domain.PermissionDatasourcesManage}},
		{name: "monitoring alert channel head", method: http.MethodHead, path: "/api/v1/monitoring/alerts/channels/" + id, want: []string{domain.PermissionDatasourcesManage}},
		{name: "monitoring alert channel put", method: http.MethodPut, path: "/api/v1/monitoring/alerts/channels/" + id, want: []string{domain.PermissionDatasourcesManage}},
		{name: "monitoring alert channel delete", method: http.MethodDelete, path: "/api/v1/monitoring/alerts/channels/" + id, want: []string{domain.PermissionDatasourcesManage}},
	}

	for _, tt := range routeTests {
		t.Run(tt.name, func(t *testing.T) {
			got, known := requiredPermissionsForRoute(tt.method, tt.path)
			if !known {
				t.Fatalf("route %s %s was not known", tt.method, tt.path)
			}
			if !sameStringSlice(got, tt.want) {
				t.Fatalf("permissions = %#v, want %#v", got, tt.want)
			}
		})
	}
}

func TestRouterRuntimeOverviewRequiresTopologyReadForGETAndHEAD(t *testing.T) {
	stateFunc := func() ws.RuntimeOverviewState {
		return ws.RuntimeOverviewState{
			Snapshot: ws.EmptySnapshot(),
			Version:  9,
			StreamID: "runtime-stream-9",
		}
	}

	t.Run("unauthenticated", func(t *testing.T) {
		router := newRuntimeOverviewAuthTestRouter(newFakeAPIAuthProvider(), stateFunc)
		response := httptest.NewRecorder()
		router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/v1/runtime/overview", nil))
		if response.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want 401", response.Code)
		}
	})

	t.Run("permission denied", func(t *testing.T) {
		auth := newFakeAPIAuthProvider()
		auth.setSession(testSessionToken, testCSRFToken, testAPIUser("alice", false, domain.PermissionSettingsRead))
		router := newRuntimeOverviewAuthTestRouter(auth, stateFunc)
		request := httptest.NewRequest(http.MethodGet, "/api/v1/runtime/overview", nil)
		addSessionCookie(request, testSessionToken)
		response := httptest.NewRecorder()
		router.ServeHTTP(response, request)
		if response.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403; body=%s", response.Code, response.Body.String())
		}
	})

	for _, method := range []string{http.MethodGet, http.MethodHead} {
		t.Run(method, func(t *testing.T) {
			auth := newFakeAPIAuthProvider()
			auth.setSession(testSessionToken, testCSRFToken, testAPIUser("alice", false, domain.PermissionTopologyRead))
			router := newRuntimeOverviewAuthTestRouter(auth, stateFunc)
			request := httptest.NewRequest(method, "/api/v1/runtime/overview", nil)
			addSessionCookie(request, testSessionToken)
			response := httptest.NewRecorder()
			router.ServeHTTP(response, request)
			if response.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200; body=%s", response.Code, response.Body.String())
			}
		})
	}
}

func TestRequiredPermissionsForUnknownProtectedRoutesFailClosed(t *testing.T) {
	id := "00000000-0000-0000-0000-000000000001"
	tests := []struct {
		name   string
		method string
		path   string
	}{
		{name: "canvas unknown map action", method: http.MethodGet, path: "/api/v1/canvas/maps/" + id + "/unknown"},
		{name: "canvas unknown area child", method: http.MethodPut, path: "/api/v1/canvas/maps/" + id + "/areas/" + id + "/children"},
		{name: "device backup latest child", method: http.MethodGet, path: "/api/v1/devices/" + id + "/backups/latest/extra"},
		{name: "device credential assignment child", method: http.MethodDelete, path: "/api/v1/devices/" + id + "/credential-profiles/" + id + "/extra"},
		{name: "settings bridge unknown child", method: http.MethodPost, path: "/api/v1/settings/bridge/secret/extra"},
		{name: "grafana profile child", method: http.MethodPut, path: "/api/v1/grafana/dashboard-profiles/" + id + "/extra"},
		{name: "backup run unknown action", method: http.MethodPost, path: "/api/v1/backups/bulk-runs/" + id + "/unknown"},
		{name: "backup file unknown action", method: http.MethodGet, path: "/api/v1/backup-files/" + id + "/metadata"},
		{name: "instance backup download child", method: http.MethodGet, path: "/api/v1/instance-backups/" + id + "/download/extra"},
		{name: "bridge download child", method: http.MethodGet, path: "/api/v1/bridge/download/linux/amd64/sha256"},
		{name: "admin user role child", method: http.MethodDelete, path: "/api/v1/admin/users/" + id + "/roles/viewer/extra"},
		{name: "top level users not registered", method: http.MethodGet, path: "/api/v1/users"},
		{name: "top level users prefix", method: http.MethodGet, path: "/api/v1/usersettings"},
		{name: "top level roles not registered", method: http.MethodGet, path: "/api/v1/roles"},
		{name: "monitoring dashboard extra child", method: http.MethodGet, path: "/api/v1/monitoring/dashboards/" + id + "/extra"},
		{name: "monitoring dashboard export extra child", method: http.MethodGet, path: "/api/v1/monitoring/dashboards/" + id + "/export/extra"},
		{name: "monitoring dashboards import extra child", method: http.MethodPost, path: "/api/v1/monitoring/dashboards/import/extra"},
		{name: "monitoring datasource extra child", method: http.MethodGet, path: "/api/v1/monitoring/datasources/" + id + "/extra"},
		{name: "monitoring query unknown", method: http.MethodPost, path: "/api/v1/monitoring/query/unknown"},
		{name: "monitoring alert rule extra child", method: http.MethodGet, path: "/api/v1/monitoring/alerts/rules/" + id + "/extra"},
		{name: "monitoring alert silence extra child", method: http.MethodDelete, path: "/api/v1/monitoring/alerts/silences/" + id + "/extra"},
		{name: "monitoring alert channel extra child", method: http.MethodGet, path: "/api/v1/monitoring/alerts/channels/" + id + "/extra"},
		{name: "top level roles prefix", method: http.MethodGet, path: "/api/v1/roles-extra"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got, known := requiredPermissionsForRoute(tt.method, tt.path); known {
				t.Fatalf("permissions = %#v known=true for unknown route %s %s", got, tt.method, tt.path)
			}
		})
	}
}

// TestRequiredPermissionsForUnsupportedRouteMethodsFailClosed prevents fixed path policies from granting unrelated methods.
func TestRequiredPermissionsForUnsupportedRouteMethodsFailClosed(t *testing.T) {
	id := "00000000-0000-0000-0000-000000000001"
	tests := []struct {
		name   string
		method string
		path   string
	}{
		{name: "topology canvas post", method: http.MethodPost, path: "/api/v1/topology/canvas"},
		{name: "settings me delete", method: http.MethodDelete, path: "/api/v1/settings/me"},
		{name: "settings bridge secret delete", method: http.MethodDelete, path: "/api/v1/settings/bridge/secret"},
		{name: "device backup latest post", method: http.MethodPost, path: "/api/v1/devices/" + id + "/backups/latest"},
		{name: "link read by id", method: http.MethodGet, path: "/api/v1/links/" + id},
		{name: "instance backup download post", method: http.MethodPost, path: "/api/v1/instance-backups/" + id + "/download"},
		{name: "bridge download post", method: http.MethodPost, path: "/api/v1/bridge/download/linux/amd64"},
		{name: "bridge launch request get", method: http.MethodGet, path: "/api/v1/bridge/launch-requests/" + id},
		{name: "bridge token get", method: http.MethodGet, path: "/api/v1/bridge/token/" + id},
		{name: "admin user roles get", method: http.MethodGet, path: "/api/v1/admin/users/" + id + "/roles"},
		{name: "monitoring logs query get", method: http.MethodGet, path: "/api/v1/monitoring/logs/query"},
		{name: "monitoring logs tail post", method: http.MethodPost, path: "/api/v1/monitoring/logs/tail"},
		{name: "monitoring saved query get", method: http.MethodGet, path: "/api/v1/monitoring/logs/saved-queries/" + id},
		{name: "monitoring dashboards presets post", method: http.MethodPost, path: "/api/v1/monitoring/dashboards/presets"},
		{name: "monitoring dashboards import preview get", method: http.MethodGet, path: "/api/v1/monitoring/dashboards/import/preview"},
		{name: "monitoring dashboards import get", method: http.MethodGet, path: "/api/v1/monitoring/dashboards/import"},
		{name: "monitoring dashboard clone get", method: http.MethodGet, path: "/api/v1/monitoring/dashboards/" + id + "/clone"},
		{name: "monitoring dashboard export post", method: http.MethodPost, path: "/api/v1/monitoring/dashboards/" + id + "/export"},
		{name: "monitoring dashboard item post", method: http.MethodPost, path: "/api/v1/monitoring/dashboards/" + id},
		{name: "monitoring dashboard item patch", method: http.MethodPatch, path: "/api/v1/monitoring/dashboards/" + id},
		{name: "monitoring datasources draft test get", method: http.MethodGet, path: "/api/v1/monitoring/datasources/test"},
		{name: "monitoring datasource item post", method: http.MethodPost, path: "/api/v1/monitoring/datasources/" + id},
		{name: "monitoring datasource item test put", method: http.MethodPut, path: "/api/v1/monitoring/datasources/" + id + "/test"},
		{name: "monitoring query instant get", method: http.MethodGet, path: "/api/v1/monitoring/query/instant"},
		{name: "monitoring query logs get", method: http.MethodGet, path: "/api/v1/monitoring/query/logs"},
		{name: "monitoring syslog settings post", method: http.MethodPost, path: "/api/v1/monitoring/syslog/settings"},
		{name: "monitoring alerts active post", method: http.MethodPost, path: "/api/v1/monitoring/alerts/active"},
		{name: "monitoring alerts history post", method: http.MethodPost, path: "/api/v1/monitoring/alerts/history"},
		{name: "monitoring alert rules draft test get", method: http.MethodGet, path: "/api/v1/monitoring/alerts/rules/test"},
		{name: "monitoring alert rule item test get", method: http.MethodGet, path: "/api/v1/monitoring/alerts/rules/" + id + "/test"},
		{name: "monitoring alert silence item get", method: http.MethodGet, path: "/api/v1/monitoring/alerts/silences/" + id},
		{name: "monitoring alert silence item put", method: http.MethodPut, path: "/api/v1/monitoring/alerts/silences/" + id},
		{name: "monitoring alert channels draft test get", method: http.MethodGet, path: "/api/v1/monitoring/alerts/channels/test"},
		{name: "monitoring alert channel item test get", method: http.MethodGet, path: "/api/v1/monitoring/alerts/channels/" + id + "/test"},
		{name: "monitoring alert channel item post", method: http.MethodPost, path: "/api/v1/monitoring/alerts/channels/" + id},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, known := requiredPermissionsForRoute(tt.method, tt.path)
			if !known {
				t.Fatalf("route %s %s was not known", tt.method, tt.path)
			}
			if len(got) != 0 {
				t.Fatalf("permissions = %#v, want none for unsupported method", got)
			}
		})
	}
}

func TestRoutePermissionRegistryRejectsShadowedStaticPatterns(t *testing.T) {
	registry := newRoutePermissionRegistry([]routePermissionSpec{
		{
			pattern:     "/api/v1/devices/{deviceID}",
			permissions: fixedRoutePermissions(domain.PermissionDevicesRead),
		},
		{
			pattern:     "/api/v1/devices/batch",
			permissions: fixedRoutePermissions(domain.PermissionDevicesCreate),
		},
	})

	err := registry.validate()
	if err == nil {
		t.Fatal("registry.validate() error = nil, want shadowed pattern error")
	}
	if got, want := err.Error(), "route permission pattern /api/v1/devices/batch is shadowed by earlier pattern /api/v1/devices/{deviceID}"; got != want {
		t.Fatalf("registry.validate() error = %q, want %q", got, want)
	}
}

func TestRoutePermissionRegistryRejectsMissingPermissionPolicy(t *testing.T) {
	registry := newRoutePermissionRegistry([]routePermissionSpec{
		{pattern: "/api/v1/broken"},
	})

	err := registry.validate()
	if err == nil {
		t.Fatal("registry.validate() error = nil, want missing policy error")
	}
	if got, want := err.Error(), "route permission pattern /api/v1/broken has no permission policy"; got != want {
		t.Fatalf("registry.validate() error = %q, want %q", got, want)
	}
}

func TestRouteMiddlewareSSEStreamContract(t *testing.T) {
	spec, ok := apiRouteMetadata.match(http.MethodGet, "/api/v1/monitoring/logs/tail")
	if !ok {
		t.Fatal("tail route spec missing")
	}
	auth := newFakeAPIAuthProvider()
	auth.setSession("valid-tok", "csrf-tok", testAPIUser("reader", false, domain.PermissionLogsRead))
	auth.setSession("change-tok", "csrf-change", testAPIUser("forced", true, domain.PermissionLogsRead))
	auth.setSession("denied-tok", "csrf-denied", testAPIUser("denied", false, domain.PermissionMonitoringRead))

	var receivedWriter http.ResponseWriter
	mw := routerMiddlewareSet{
		sseByHandler: map[routeHandlerKey]http.Handler{
			routeHandlerMonitoringLogsTail: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				receivedWriter = w
				if _, ok := w.(http.Flusher); !ok {
					t.Error("SSE handler ResponseWriter lost http.Flusher")
				}
				w.WriteHeader(http.StatusOK)
			}),
		},
	}
	opts := routerOptions{
		auth:     auth,
		security: SecurityConfig{AllowedOrigins: []string{"https://ops.example"}},
	}

	// Cross-origin request is rejected with 403 before reaching the handler.
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/monitoring/logs/tail", nil)
	req.Header.Set("Origin", "https://evil.example")
	addSessionCookie(req, "valid-tok")
	if !mw.serveSSEStreamRoute(rec, req, spec, opts) || rec.Code != http.StatusForbidden {
		t.Fatalf("cross-origin status = %d, want 403", rec.Code)
	}

	// Non-GET method is rejected with 405.
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/logs/tail", nil)
	addSessionCookie(req, "valid-tok")
	if !mw.serveSSEStreamRoute(rec, req, spec, opts) || rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST status = %d, want 405", rec.Code)
	}

	// Unauthenticated GET is rejected with 401.
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/monitoring/logs/tail", nil)
	if !mw.serveSSEStreamRoute(rec, req, spec, opts) || rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status = %d, want 401", rec.Code)
	}

	// MustChangePassword is rejected with 403 password_change_required.
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/monitoring/logs/tail", nil)
	addSessionCookie(req, "change-tok")
	if !mw.serveSSEStreamRoute(rec, req, spec, opts) || rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "password_change_required") {
		t.Fatalf("must_change_password status=%d body=%s", rec.Code, rec.Body.String())
	}

	// Missing logs:read is rejected with 403 permission_denied.
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/monitoring/logs/tail", nil)
	addSessionCookie(req, "denied-tok")
	if !mw.serveSSEStreamRoute(rec, req, spec, opts) || rec.Code != http.StatusForbidden {
		t.Fatalf("missing logs:read status=%d body=%s", rec.Code, rec.Body.String())
	}

	// Authorized allowed-origin GET preserves exact unwrapped ResponseWriter (http.Flusher).
	origWriter := httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/monitoring/logs/tail", nil)
	req.Header.Set("Origin", "https://ops.example")
	addSessionCookie(req, "valid-tok")
	if !mw.serveSSEStreamRoute(origWriter, req, spec, opts) || origWriter.Code != http.StatusOK {
		t.Fatalf("authorized GET status=%d body=%s", origWriter.Code, origWriter.Body.String())
	}
	if receivedWriter != origWriter {
		t.Fatal("serveSSEStreamRoute wrapped ResponseWriter instead of passing it through unwrapped")
	}
	if origWriter.Header().Get("Access-Control-Allow-Origin") != "https://ops.example" {
		t.Fatalf("ACAO = %q, want https://ops.example", origWriter.Header().Get("Access-Control-Allow-Origin"))
	}
	if origWriter.Header().Get("Access-Control-Allow-Credentials") != "true" {
		t.Fatalf("ACAC = %q, want true", origWriter.Header().Get("Access-Control-Allow-Credentials"))
	}
	if origWriter.Header().Get("Vary") != "Origin" {
		t.Fatalf("Vary = %q, want Origin", origWriter.Header().Get("Vary"))
	}
}

func TestProtectedRoutePermissionRegistryMetadataIsValid(t *testing.T) {
	if err := apiRouteMetadata.validate(); err != nil {
		t.Fatalf("api route metadata invalid: %v", err)
	}
	if err := protectedRoutePermissionRegistry.validate(); err != nil {
		t.Fatalf("protected route permission registry invalid: %v", err)
	}
}

func TestUserAuthRejectsUnknownProtectedRouteBeforeHandler(t *testing.T) {
	auth := newFakeAPIAuthProvider()
	auth.setSession(testSessionToken, testCSRFToken, testAPIUser("alice", false, allSystemPermissionKeys()...))
	served := false
	handler := UserAuth(auth)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		served = true
		w.WriteHeader(http.StatusOK)
	}))

	req := httptest.NewRequest(http.MethodGet, "/api/v1/users", nil)
	addSessionCookie(req, testSessionToken)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if served {
		t.Fatal("handler was called for an unknown protected route")
	}
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403; body=%s", rec.Code, rec.Body.String())
	}
	var body map[string]string
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if body["code"] != "permission_denied" {
		t.Fatalf("code = %q, want permission_denied", body["code"])
	}
}

func TestUserSettingsRequiresAccountManagePermission(t *testing.T) {
	auth := newFakeAPIAuthProvider()
	auth.setSession(testSessionToken, testCSRFToken, testAPIUser("alice", false, domain.PermissionSettingsRead))
	router := newAuthTestRouter(auth)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/settings/me", nil)
	addSessionCookie(req, testSessionToken)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403; body=%s", rec.Code, rec.Body.String())
	}
}

func TestNewRouterRejectsAuthorizationHeaderWithoutSession(t *testing.T) {
	router := newAuthTestRouter(newFakeAPIAuthProvider())

	req := httptest.NewRequest(http.MethodGet, "/api/v1/settings", nil)
	req.Header.Set("Authorization", "Bearer 0123456789abcdef0123456789abcdef")
	req.Header.Set("X-Theia-Operator", "alice")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}

func TestNewRouterRejectsAuthenticatedUserMissingPermission(t *testing.T) {
	auth := newFakeAPIAuthProvider()
	auth.setSession(testSessionToken, testCSRFToken, testAPIUser("alice", false))
	router := newAuthTestRouter(auth)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/settings", nil)
	addSessionCookie(req, testSessionToken)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403; body=%s", rec.Code, rec.Body.String())
	}
}

func TestAdminUsersListDeniedWithoutUsersRead(t *testing.T) {
	auth := newFakeAPIAuthProvider()
	auth.setSession(testSessionToken, testCSRFToken, testAPIUser("alice", false, domain.PermissionAdminDashboard))
	router := newAuthTestRouter(auth)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/admin/users", nil)
	addSessionCookie(req, testSessionToken)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403; body=%s", rec.Code, rec.Body.String())
	}
	if auth.listAdminUsersCalled {
		t.Fatal("ListAdminUsers was called despite missing users:read")
	}
}

func TestAdminUsersListReturnsSafePayload(t *testing.T) {
	auth := newFakeAPIAuthProvider()
	auth.setSession(testSessionToken, testCSRFToken, testAPIUser("admin", false, domain.PermissionUsersRead))
	auth.adminUsers = []domain.UserWithRolesAndPermissions{{
		User: domain.User{
			ID:           uuid.New(),
			Username:     "operator",
			Email:        "operator@example.test",
			DisplayName:  "Operator",
			Status:       domain.UserStatusActive,
			PasswordHash: "secret-password-hash",
		},
		Roles: []domain.Role{{ID: domain.RoleViewer, Name: domain.RoleViewer}},
	}}
	router := newAuthTestRouter(auth)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/admin/users", nil)
	addSessionCookie(req, testSessionToken)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	for _, forbidden := range []string{"password_hash", "secret-password-hash", "token_hash", "reset_token_hash"} {
		if strings.Contains(body, forbidden) {
			t.Fatalf("admin users response leaked %q in %s", forbidden, body)
		}
	}
	var parsed struct {
		Users []safeUserResponse `json:"users"`
	}
	if err := json.NewDecoder(strings.NewReader(body)).Decode(&parsed); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if len(parsed.Users) != 1 || parsed.Users[0].Username != "operator" {
		t.Fatalf("users response = %+v, want operator", parsed.Users)
	}
	if !auth.listAdminUsersCalled {
		t.Fatal("ListAdminUsers was not called")
	}
}

func TestAdminUsersCreateReturnsSafePayload(t *testing.T) {
	auth := newFakeAPIAuthProvider()
	auth.setSession(testSessionToken, testCSRFToken, testAPIUser("admin", false, domain.PermissionUsersCreate))
	auth.createdAdminUser = &domain.UserWithRolesAndPermissions{
		User: domain.User{
			ID:                 uuid.New(),
			Username:           "created",
			Email:              "created@example.test",
			DisplayName:        "Created User",
			Status:             domain.UserStatusActive,
			MustChangePassword: true,
			PasswordHash:       "secret-password-hash",
		},
		Roles: []domain.Role{{ID: domain.RoleUser, Name: domain.RoleUser}},
	}
	router := newAuthTestRouter(auth)

	req := httptest.NewRequest(
		http.MethodPost,
		"/api/v1/admin/users",
		strings.NewReader(`{"username":"created","email":"created@example.test","display_name":"Created User","password":"short","must_change_password":true,"roles":["user"]}`),
	)
	addSessionCookie(req, testSessionToken)
	addCSRFCookieAndHeader(req, testCSRFToken)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201; body=%s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	for _, forbidden := range []string{"password_hash", "secret-password-hash", "token_hash", "reset_token_hash"} {
		if strings.Contains(body, forbidden) {
			t.Fatalf("admin user create response leaked %q in %s", forbidden, body)
		}
	}
	var parsed struct {
		User safeUserResponse `json:"user"`
	}
	if err := json.NewDecoder(strings.NewReader(body)).Decode(&parsed); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if parsed.User.Username != "created" || !parsed.User.MustChangePassword {
		t.Fatalf("created user response = %+v, want safe created user", parsed.User)
	}
	if !auth.createAdminUserCalled {
		t.Fatal("CreateAdminUser was not called")
	}
	if !auth.createdAdminUserInput.MustChangePassword {
		t.Fatal("CreateAdminUser input MustChangePassword = false, want true")
	}
}

func TestAdminUsersCreateReturnsClearPasswordPolicyError(t *testing.T) {
	auth := newFakeAPIAuthProvider()
	auth.setSession(testSessionToken, testCSRFToken, testAPIUser("admin", false, domain.PermissionUsersCreate))
	auth.createAdminUserErr = service.ErrPasswordPolicyViolation
	router := newAuthTestRouter(auth)

	req := httptest.NewRequest(
		http.MethodPost,
		"/api/v1/admin/users",
		strings.NewReader(`{"username":"created","email":"created@example.test","password":"short"}`),
	)
	addSessionCookie(req, testSessionToken)
	addCSRFCookieAndHeader(req, testCSRFToken)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400; body=%s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if strings.Contains(body, "invalid request") {
		t.Fatalf("body = %s, should not use generic invalid request", body)
	}
	if !strings.Contains(body, "Password must be 10 to 24 characters") {
		t.Fatalf("body = %s, want password policy detail", body)
	}
}

func TestAdminRolePermissionsUpdateReturnsUpdatedRole(t *testing.T) {
	auth := newFakeAPIAuthProvider()
	auth.setSession(testSessionToken, testCSRFToken, testAPIUser("admin", false, domain.PermissionRolesUpdate))
	auth.updatedAdminRole = &service.AdminRole{
		Role:           domain.Role{ID: domain.RoleUser, Name: domain.RoleUser, Description: "Standard operator access", IsSystemRole: true},
		PermissionKeys: []string{domain.PermissionAccountManage, domain.PermissionBridgeTokenCreate},
	}
	router := newAuthTestRouter(auth)

	req := httptest.NewRequest(
		http.MethodPatch,
		"/api/v1/admin/roles/user/permissions",
		strings.NewReader(`{"permissions":["account:manage","bridge:token:create"]}`),
	)
	addSessionCookie(req, testSessionToken)
	addCSRFCookieAndHeader(req, testCSRFToken)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	if !auth.updateAdminRolePermissionsCalled {
		t.Fatal("UpdateAdminRolePermissions was not called")
	}
	if auth.updatedAdminRolePermissionsInput.RoleID != domain.RoleUser {
		t.Fatalf("RoleID = %q, want user", auth.updatedAdminRolePermissionsInput.RoleID)
	}
	if !sameStringSlice(auth.updatedAdminRolePermissionsInput.Permissions, []string{domain.PermissionAccountManage, domain.PermissionBridgeTokenCreate}) {
		t.Fatalf("permissions input = %#v", auth.updatedAdminRolePermissionsInput.Permissions)
	}
	if !strings.Contains(rec.Body.String(), domain.PermissionBridgeTokenCreate) {
		t.Fatalf("response body = %s, want bridge token permission", rec.Body.String())
	}
}

func TestAdminRolePermissionsUpdateAcceptsExplicitEmptyPermissions(t *testing.T) {
	auth := newFakeAPIAuthProvider()
	auth.setSession(testSessionToken, testCSRFToken, testAPIUser("admin", false, domain.PermissionRolesUpdate))
	auth.updatedAdminRole = &service.AdminRole{
		Role:           domain.Role{ID: domain.RoleUser, Name: domain.RoleUser, Description: "Standard operator access", IsSystemRole: true},
		PermissionKeys: []string{},
	}
	router := newAuthTestRouter(auth)

	req := httptest.NewRequest(
		http.MethodPatch,
		"/api/v1/admin/roles/user/permissions",
		strings.NewReader(`{"permissions":[]}`),
	)
	addSessionCookie(req, testSessionToken)
	addCSRFCookieAndHeader(req, testCSRFToken)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	if !auth.updateAdminRolePermissionsCalled {
		t.Fatal("UpdateAdminRolePermissions was not called")
	}
	if auth.updatedAdminRolePermissionsInput.Permissions == nil {
		t.Fatal("permissions input = nil, want empty non-nil slice")
	}
	if len(auth.updatedAdminRolePermissionsInput.Permissions) != 0 {
		t.Fatalf("permissions input = %#v, want empty slice", auth.updatedAdminRolePermissionsInput.Permissions)
	}
}

func TestAdminRolePermissionsUpdateRejectsMissingPermissionsPayload(t *testing.T) {
	tests := []struct {
		name string
		body string
	}{
		{name: "missing", body: `{}`},
		{name: "null", body: `{"permissions":null}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			auth := newFakeAPIAuthProvider()
			auth.setSession(testSessionToken, testCSRFToken, testAPIUser("admin", false, domain.PermissionRolesUpdate))
			auth.updatedAdminRole = &service.AdminRole{
				Role:           domain.Role{ID: domain.RoleUser, Name: domain.RoleUser, Description: "Standard operator access", IsSystemRole: true},
				PermissionKeys: []string{domain.PermissionAccountManage},
			}
			router := newAuthTestRouter(auth)

			req := httptest.NewRequest(http.MethodPatch, "/api/v1/admin/roles/user/permissions", strings.NewReader(tt.body))
			addSessionCookie(req, testSessionToken)
			addCSRFCookieAndHeader(req, testCSRFToken)
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)

			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400; body=%s", rec.Code, rec.Body.String())
			}
			if auth.updateAdminRolePermissionsCalled {
				t.Fatal("UpdateAdminRolePermissions was called")
			}
		})
	}
}

func TestAdminRolePermissionsUpdateMapsErrors(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want int
	}{
		{name: "invalid", err: service.ErrAdminInvalidInput, want: http.StatusBadRequest},
		{name: "forbidden", err: service.ErrPermissionDenied, want: http.StatusForbidden},
		{name: "not_found", err: domain.ErrAuthRoleNotFound, want: http.StatusNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			auth := newFakeAPIAuthProvider()
			auth.setSession(testSessionToken, testCSRFToken, testAPIUser("admin", false, domain.PermissionRolesUpdate))
			auth.updateAdminRolePermissionsErr = tt.err
			router := newAuthTestRouter(auth)

			req := httptest.NewRequest(http.MethodPatch, "/api/v1/admin/roles/user/permissions", strings.NewReader(`{"permissions":["account:manage"]}`))
			addSessionCookie(req, testSessionToken)
			addCSRFCookieAndHeader(req, testCSRFToken)
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)

			if rec.Code != tt.want {
				t.Fatalf("status = %d, want %d; body=%s", rec.Code, tt.want, rec.Body.String())
			}
		})
	}
}

func TestNewRouterRejectsNormalRoutesUntilPasswordChanged(t *testing.T) {
	auth := newFakeAPIAuthProvider()
	auth.setSession(
		testSessionToken,
		testCSRFToken,
		testAPIUser("bootstrap", true, domain.PermissionSettingsRead),
	)
	router := newAuthTestRouter(auth)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/settings", nil)
	addSessionCookie(req, testSessionToken)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403; body=%s", rec.Code, rec.Body.String())
	}
	var body map[string]string
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if body["code"] != "password_change_required" {
		t.Fatalf("code = %q, want password_change_required", body["code"])
	}
}

func TestAuthPasswordChangeAllowedWhilePasswordChangeRequired(t *testing.T) {
	auth := newFakeAPIAuthProvider()
	user := testAPIUser("bootstrap", true, domain.PermissionSettingsRead)
	auth.setSession(testSessionToken, testCSRFToken, user)
	router := newAuthTestRouter(auth)

	req := httptest.NewRequest(
		http.MethodPost,
		"/api/v1/auth/password/change",
		strings.NewReader(`{"current_password":"theia","new_password":"NewPass123!"}`),
	)
	addSessionCookie(req, testSessionToken)
	addCSRFCookieAndHeader(req, testCSRFToken)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	var body struct {
		Authenticated bool `json:"authenticated"`
		User          struct {
			MustChangePassword bool `json:"must_change_password"`
		} `json:"user"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if !body.Authenticated || body.User.MustChangePassword {
		t.Fatalf("response = %+v, want authenticated user with must_change_password=false", body)
	}
	if !auth.changePasswordCalled {
		t.Fatal("ChangePassword was not called")
	}
}

func TestAuthPasswordChangeReturnsClearPasswordReuseError(t *testing.T) {
	auth := newFakeAPIAuthProvider()
	user := testAPIUser("bootstrap", true, domain.PermissionSettingsRead)
	auth.setSession(testSessionToken, testCSRFToken, user)
	auth.changeErr = service.ErrPasswordReuse
	router := newAuthTestRouter(auth)

	req := httptest.NewRequest(
		http.MethodPost,
		"/api/v1/auth/password/change",
		strings.NewReader(`{"current_password":"NewPass123!","new_password":"NewPass123!"}`),
	)
	addSessionCookie(req, testSessionToken)
	addCSRFCookieAndHeader(req, testCSRFToken)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400; body=%s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if !strings.Contains(body, "password_reuse") {
		t.Fatalf("body = %s, want password_reuse code", body)
	}
	if !strings.Contains(body, "New password must be different from the current password.") {
		t.Fatalf("body = %s, want password reuse detail", body)
	}
}

func TestAuthPasswordResetPublicRouteCompletesWithoutSessionOrCSRF(t *testing.T) {
	auth := newFakeAPIAuthProvider()
	router := newAuthTestRouter(auth)

	req := httptest.NewRequest(
		http.MethodPost,
		"/api/v1/auth/password/reset",
		strings.NewReader(`{"token":"raw-reset-token","new_password":"Correct Horse Battery Staple Reset 2026!"}`),
	)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204; body=%s", rec.Code, rec.Body.String())
	}
	if !auth.completePasswordResetCalled {
		t.Fatal("CompletePasswordReset was not called")
	}
	if auth.completedPasswordReset.Token != "raw-reset-token" {
		t.Fatalf("reset token = %q, want raw-reset-token", auth.completedPasswordReset.Token)
	}
	if auth.completedPasswordReset.NewPassword != "Correct Horse Battery Staple Reset 2026!" {
		t.Fatalf("new password = %q", auth.completedPasswordReset.NewPassword)
	}
}

func TestAuthPasswordResetMapsServiceErrorsWithoutTokenLeak(t *testing.T) {
	tests := []struct {
		name       string
		err        error
		wantStatus int
		wantCode   string
	}{
		{
			name:       "invalid token",
			err:        service.ErrInvalidCredentials,
			wantStatus: http.StatusUnauthorized,
			wantCode:   "invalid_credentials",
		},
		{
			name:       "expired token",
			err:        service.ErrPasswordResetExpired,
			wantStatus: http.StatusGone,
			wantCode:   "password_reset_expired",
		},
		{
			name:       "password policy",
			err:        service.ErrPasswordPolicyViolation,
			wantStatus: http.StatusBadRequest,
			wantCode:   "password_policy_violation",
		},
		{
			name:       "password reuse",
			err:        service.ErrPasswordReuse,
			wantStatus: http.StatusBadRequest,
			wantCode:   "password_reuse",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			auth := newFakeAPIAuthProvider()
			auth.completePasswordResetErr = tt.err
			router := newAuthTestRouter(auth)

			req := httptest.NewRequest(
				http.MethodPost,
				"/api/v1/auth/password/reset",
				strings.NewReader(`{"token":"sensitive-reset-token","new_password":"short"}`),
			)
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)

			if rec.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d; body=%s", rec.Code, tt.wantStatus, rec.Body.String())
			}
			body := rec.Body.String()
			if strings.Contains(body, "sensitive-reset-token") || strings.Contains(body, "token_hash") {
				t.Fatalf("password reset error response leaked token material: %s", body)
			}
			var parsed map[string]string
			if err := json.NewDecoder(strings.NewReader(body)).Decode(&parsed); err != nil {
				t.Fatalf("decode response: %v", err)
			}
			if parsed["code"] != tt.wantCode {
				t.Fatalf("code = %q, want %q", parsed["code"], tt.wantCode)
			}
			if tt.wantCode == "password_policy_violation" &&
				!strings.Contains(parsed["error"], "Password must be 10 to 24 characters") {
				t.Fatalf("error = %q, want password policy detail", parsed["error"])
			}
			if tt.wantCode == "password_reuse" &&
				parsed["error"] != "New password must be different from the current password." {
				t.Fatalf("error = %q, want password reuse detail", parsed["error"])
			}
		})
	}
}

func TestAuthPasswordResetPublicRouteUsesOriginGuard(t *testing.T) {
	auth := newFakeAPIAuthProvider()
	router := NewRouter(
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		"",
		nil,
		nil,
		WithSecurity(SecurityConfig{AllowedOrigins: []string{"https://ops.example"}}),
		withAuthProvider(auth),
	)

	req := httptest.NewRequest(
		http.MethodPost,
		"/api/v1/auth/password/reset",
		strings.NewReader(`{"token":"raw-reset-token","new_password":"Correct Horse Battery Staple Reset 2026!"}`),
	)
	req.Header.Set("Origin", "https://evil.example")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403; body=%s", rec.Code, rec.Body.String())
	}
	if auth.completePasswordResetCalled {
		t.Fatal("CompletePasswordReset was called despite rejected origin")
	}
}

func TestAuthLoginSetsSessionAndCSRFCookies(t *testing.T) {
	auth := newFakeAPIAuthProvider()
	auth.login = &service.LoginResult{
		User:         testAPIUser("alice", false, domain.PermissionSettingsRead).User,
		SessionToken: testSessionToken,
		CSRFToken:    testCSRFToken,
		ExpiresAt:    time.Now().UTC().Add(time.Hour),
	}
	router := newAuthTestRouter(auth)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(`{"identifier":"alice","password":"password"}`))
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	sessionCookie := findCookie(t, rec.Result().Cookies(), authSessionCookieName)
	if !sessionCookie.HttpOnly || sessionCookie.Value != testSessionToken {
		t.Fatalf("session cookie = %+v, want HttpOnly session token", sessionCookie)
	}
	csrfCookie := findCookie(t, rec.Result().Cookies(), authCSRFCookieName)
	if csrfCookie.HttpOnly || csrfCookie.Value != testCSRFToken {
		t.Fatalf("csrf cookie = %+v, want readable csrf token", csrfCookie)
	}
	body := rec.Body.String()
	for _, forbidden := range []string{"password_hash", "token_hash", testSessionToken, testCSRFToken} {
		if strings.Contains(body, forbidden) {
			t.Fatalf("login response leaked %q in %s", forbidden, body)
		}
	}
}

func TestAuthMeReturnsSafeCurrentUserPayload(t *testing.T) {
	auth := newFakeAPIAuthProvider()
	auth.setSession(
		testSessionToken,
		testCSRFToken,
		testAPIUser("alice", false, domain.PermissionSettingsRead, domain.PermissionTopologyRead),
	)
	router := newAuthTestRouter(auth)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
	addSessionCookie(req, testSessionToken)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if strings.Contains(body, "password_hash") || strings.Contains(body, "token_hash") {
		t.Fatalf("me response exposed secret-bearing fields: %s", body)
	}
	var parsed struct {
		Authenticated bool `json:"authenticated"`
		User          struct {
			Username           string   `json:"username"`
			Status             string   `json:"status"`
			MustChangePassword bool     `json:"must_change_password"`
			Permissions        []string `json:"permissions"`
		} `json:"user"`
	}
	if err := json.NewDecoder(strings.NewReader(body)).Decode(&parsed); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if !parsed.Authenticated || parsed.User.Username != "alice" || parsed.User.Status != string(domain.UserStatusActive) {
		t.Fatalf("response = %+v, want authenticated alice", parsed)
	}
	if len(parsed.User.Permissions) != 2 {
		t.Fatalf("permissions = %#v, want 2 entries", parsed.User.Permissions)
	}
}

func TestAuthMeReturnsUnauthenticatedWithoutSession(t *testing.T) {
	router := newAuthTestRouter(newFakeAPIAuthProvider())

	req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	var body struct {
		Authenticated bool `json:"authenticated"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if body.Authenticated {
		t.Fatalf("authenticated = true, want false")
	}
}

func TestAuthMeClearsInvalidSessionCookies(t *testing.T) {
	router := newAuthTestRouter(newFakeAPIAuthProvider())

	req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
	addSessionCookie(req, "revoked-restored-session")
	req.AddCookie(&http.Cookie{Name: authCSRFCookieName, Value: "stale-restored-csrf"})
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	for _, name := range []string{authSessionCookieName, authCSRFCookieName} {
		cookie := findCookie(t, rec.Result().Cookies(), name)
		if cookie.Value != "" || cookie.MaxAge >= 0 {
			t.Fatalf("cleared cookie %s = %+v, want empty expired cookie", name, cookie)
		}
	}
}

func TestLegacyAuthMeAliasReturnsUnauthenticatedWithoutSession(t *testing.T) {
	router := newAuthTestRouter(newFakeAPIAuthProvider())

	req := httptest.NewRequest(http.MethodGet, "/api/v1/me", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	var body struct {
		Authenticated bool `json:"authenticated"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if body.Authenticated {
		t.Fatalf("authenticated = true, want false")
	}
}

func TestCSRFRequiredForMutatingProtectedRequests(t *testing.T) {
	auth := newFakeAPIAuthProvider()
	auth.setSession(
		testSessionToken,
		testCSRFToken,
		testAPIUser("alice", false, domain.PermissionSettingsUpdate),
	)
	router := newAuthTestRouter(auth)

	req := httptest.NewRequest(http.MethodPut, "/api/v1/settings/bridge.secret", strings.NewReader(`{"value":"redacted"}`))
	addSessionCookie(req, testSessionToken)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403; body=%s", rec.Code, rec.Body.String())
	}
	var body map[string]string
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if body["code"] != "csrf_required" {
		t.Fatalf("code = %q, want csrf_required", body["code"])
	}
}

func newAuthTestRouter(auth *fakeAPIAuthProvider) http.Handler {
	return NewRouter(
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		"",
		nil,
		nil,
		withAuthProvider(auth),
	)
}

func newRuntimeOverviewAuthTestRouter(auth *fakeAPIAuthProvider, stateFunc ws.RuntimeOverviewStateFunc) http.Handler {
	return NewRouter(
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		"",
		stateFunc,
		nil,
		withAuthProvider(auth),
	)
}

type fakeAPIAuthProvider struct {
	login                            *service.LoginResult
	loginErr                         error
	changeErr                        error
	completePasswordResetErr         error
	usersByToken                     map[string]*service.AuthenticatedUser
	csrfByToken                      map[string]string
	logoutTokens                     []string
	changePasswordCalled             bool
	completePasswordResetCalled      bool
	completedPasswordReset           service.PasswordResetCompleteInput
	adminUsers                       []domain.UserWithRolesAndPermissions
	createdAdminUser                 *domain.UserWithRolesAndPermissions
	createdAdminUserInput            service.AdminCreateUserInput
	createAdminUserErr               error
	updateAdminRolePermissionsCalled bool
	updatedAdminRolePermissionsInput service.AdminRolePermissionsInput
	updateAdminRolePermissionsErr    error
	updatedAdminRole                 *service.AdminRole
	listAdminUsersCalled             bool
	createAdminUserCalled            bool
}

func newFakeAPIAuthProvider() *fakeAPIAuthProvider {
	return &fakeAPIAuthProvider{
		usersByToken: make(map[string]*service.AuthenticatedUser),
		csrfByToken:  make(map[string]string),
	}
}

func (f *fakeAPIAuthProvider) setSession(token, csrf string, user *service.AuthenticatedUser) {
	f.usersByToken[token] = user
	f.csrfByToken[token] = csrf
}

func (f *fakeAPIAuthProvider) Login(context.Context, service.LoginInput) (*service.LoginResult, error) {
	if f.loginErr != nil {
		return nil, f.loginErr
	}
	if f.login == nil {
		return nil, service.ErrInvalidCredentials
	}
	user := &service.AuthenticatedUser{
		User:    f.login.User,
		Session: f.login.Session,
	}
	f.setSession(f.login.SessionToken, f.login.CSRFToken, user)
	return f.login, nil
}

func (f *fakeAPIAuthProvider) CurrentUser(_ context.Context, rawSessionToken string) (*service.AuthenticatedUser, error) {
	user, ok := f.usersByToken[strings.TrimSpace(rawSessionToken)]
	if !ok {
		return nil, service.ErrInvalidSession
	}
	return user, nil
}

func (f *fakeAPIAuthProvider) Logout(_ context.Context, rawSessionToken string) error {
	rawSessionToken = strings.TrimSpace(rawSessionToken)
	if _, ok := f.usersByToken[rawSessionToken]; !ok {
		return service.ErrInvalidSession
	}
	f.logoutTokens = append(f.logoutTokens, rawSessionToken)
	delete(f.usersByToken, rawSessionToken)
	return nil
}

func (f *fakeAPIAuthProvider) ChangePassword(_ context.Context, input service.PasswordChangeInput) error {
	if f.changeErr != nil {
		return f.changeErr
	}
	f.changePasswordCalled = true
	for _, user := range f.usersByToken {
		if user.User.User.ID == input.UserID {
			user.User.User.MustChangePassword = false
			return nil
		}
	}
	return service.ErrInvalidSession
}

func (f *fakeAPIAuthProvider) CompletePasswordReset(_ context.Context, input service.PasswordResetCompleteInput) error {
	f.completePasswordResetCalled = true
	f.completedPasswordReset = input
	return f.completePasswordResetErr
}

func (f *fakeAPIAuthProvider) ValidateCSRF(_ context.Context, rawSessionToken, csrfToken string) error {
	want, ok := f.csrfByToken[strings.TrimSpace(rawSessionToken)]
	if !ok {
		return service.ErrInvalidSession
	}
	if strings.TrimSpace(csrfToken) == "" {
		return errAPICSRFRequired
	}
	if csrfToken != want {
		return service.ErrInvalidSession
	}
	return nil
}

func (f *fakeAPIAuthProvider) RequirePermission(user *service.AuthenticatedUser, permissionKey string) error {
	if user != nil && user.HasPermission(permissionKey) {
		return nil
	}
	return service.ErrPermissionDenied
}

func (f *fakeAPIAuthProvider) RequireRole(user *service.AuthenticatedUser, roleID string) error {
	if user != nil && user.HasRole(roleID) {
		return nil
	}
	return service.ErrPermissionDenied
}

func (f *fakeAPIAuthProvider) AdminDashboard(context.Context, *service.AuthenticatedUser) (*service.AdminDashboardResult, error) {
	return &service.AdminDashboardResult{}, nil
}

func (f *fakeAPIAuthProvider) ListAdminUsers(context.Context, *service.AuthenticatedUser, domain.UserListFilter) ([]domain.UserWithRolesAndPermissions, error) {
	f.listAdminUsersCalled = true
	return f.adminUsers, nil
}

func (f *fakeAPIAuthProvider) CreateAdminUser(_ context.Context, _ *service.AuthenticatedUser, input service.AdminCreateUserInput) (*domain.UserWithRolesAndPermissions, error) {
	f.createAdminUserCalled = true
	f.createdAdminUserInput = input
	if f.createAdminUserErr != nil {
		return nil, f.createAdminUserErr
	}
	if f.createdAdminUser == nil {
		return nil, domain.ErrAuthUserNotFound
	}
	return f.createdAdminUser, nil
}

func (f *fakeAPIAuthProvider) GetAdminUser(_ context.Context, _ *service.AuthenticatedUser, id uuid.UUID) (*domain.UserWithRolesAndPermissions, error) {
	for _, user := range f.adminUsers {
		if user.User.ID == id {
			return &user, nil
		}
	}
	return nil, domain.ErrAuthUserNotFound
}

func (f *fakeAPIAuthProvider) UpdateAdminUser(context.Context, *service.AuthenticatedUser, service.AdminUpdateUserInput) (*domain.UserWithRolesAndPermissions, error) {
	return f.createdAdminUser, nil
}

func (f *fakeAPIAuthProvider) SetAdminUserStatus(context.Context, *service.AuthenticatedUser, service.AdminUserStatusInput) (*domain.UserWithRolesAndPermissions, error) {
	return f.createdAdminUser, nil
}

func (f *fakeAPIAuthProvider) AssignAdminUserRole(context.Context, *service.AuthenticatedUser, service.AdminUserRoleInput) (*domain.UserWithRolesAndPermissions, error) {
	return f.createdAdminUser, nil
}

func (f *fakeAPIAuthProvider) RemoveAdminUserRole(context.Context, *service.AuthenticatedUser, service.AdminUserRoleInput) (*domain.UserWithRolesAndPermissions, error) {
	return f.createdAdminUser, nil
}

func (f *fakeAPIAuthProvider) CreateAdminPasswordResetToken(context.Context, *service.AuthenticatedUser, uuid.UUID) (*service.PasswordResetTokenResult, error) {
	return &service.PasswordResetTokenResult{Token: "raw-reset-token", ExpiresAt: time.Now().UTC().Add(time.Minute)}, nil
}

func (f *fakeAPIAuthProvider) ListAdminRoles(context.Context, *service.AuthenticatedUser) ([]service.AdminRole, error) {
	return nil, nil
}

func (f *fakeAPIAuthProvider) UpdateAdminRolePermissions(_ context.Context, _ *service.AuthenticatedUser, input service.AdminRolePermissionsInput) (*service.AdminRole, error) {
	f.updateAdminRolePermissionsCalled = true
	f.updatedAdminRolePermissionsInput = input
	if f.updateAdminRolePermissionsErr != nil {
		return nil, f.updateAdminRolePermissionsErr
	}
	if f.updatedAdminRole == nil {
		return nil, domain.ErrAuthRoleNotFound
	}
	return f.updatedAdminRole, nil
}

func (f *fakeAPIAuthProvider) ListAdminPermissions(context.Context, *service.AuthenticatedUser) ([]domain.Permission, error) {
	return nil, nil
}

func (f *fakeAPIAuthProvider) ListAdminAuditLogs(context.Context, *service.AuthenticatedUser, domain.AuditLogFilter) ([]domain.AuditLog, error) {
	return nil, nil
}

func testAPIUser(username string, mustChange bool, permissions ...string) *service.AuthenticatedUser {
	userID := uuid.New()
	grants := make([]domain.Permission, 0, len(permissions))
	for _, permission := range permissions {
		grants = append(grants, domain.Permission{ID: permission, Key: permission})
	}
	return &service.AuthenticatedUser{
		User: domain.UserWithRolesAndPermissions{
			User: domain.User{
				ID:                 userID,
				Username:           username,
				Email:              username + "@example.test",
				DisplayName:        username,
				Status:             domain.UserStatusActive,
				MustChangePassword: mustChange,
			},
			Roles:       []domain.Role{{ID: domain.RoleUser, Name: domain.RoleUser}},
			Permissions: grants,
		},
		Session: service.AuthenticatedSession{
			ID:     uuid.New(),
			UserID: userID,
		},
	}
}

func addSessionCookie(req *http.Request, token string) {
	req.AddCookie(&http.Cookie{Name: authSessionCookieName, Value: token})
}

func addCSRFCookieAndHeader(req *http.Request, token string) {
	req.AddCookie(&http.Cookie{Name: authCSRFCookieName, Value: token})
	req.Header.Set(csrfHeaderName, token)
}

func allSystemPermissionKeys() []string {
	permissions := domain.SystemPermissions()
	keys := make([]string, 0, len(permissions))
	for _, permission := range permissions {
		keys = append(keys, permission.Key)
	}
	return keys
}

func sameStringSlice(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func findCookie(t *testing.T, cookies []*http.Cookie, name string) *http.Cookie {
	t.Helper()
	for _, cookie := range cookies {
		if cookie.Name == name {
			return cookie
		}
	}
	t.Fatalf("cookie %s not found in %#v", name, cookies)
	return nil
}

var errAPICSRFRequired = errors.New("csrf token required")

func TestSSEMiddlewareJSONErrorContentTypeAndOptionsPreflight(t *testing.T) {
	auth := newFakeAPIAuthProvider()
	auth.setSession("no-logs", "csrf-no-logs", testAPIUser("nologs", false, domain.PermissionMonitoringRead))

	router := NewRouter(
		nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, "", nil, nil,
		WithSecurity(SecurityConfig{AllowedOrigins: []string{"https://ops.example"}}),
		withAuthProvider(auth),
		WithMonitoringLogsClient(&fakeMonitoringLogsClient{configured: true}),
	)

	// 401 unauthorized response sets Content-Type: application/json.
	req401 := httptest.NewRequest(http.MethodGet, "/api/v1/monitoring/logs/tail", nil)
	rec401 := httptest.NewRecorder()
	router.ServeHTTP(rec401, req401)
	if rec401.Code != http.StatusUnauthorized {
		t.Fatalf("unauth SSE status = %d, want 401", rec401.Code)
	}
	if ct := rec401.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Fatalf("401 SSE Content-Type = %q, want application/json", ct)
	}

	// 403 missing permission response sets Content-Type: application/json.
	req403 := httptest.NewRequest(http.MethodGet, "/api/v1/monitoring/logs/tail", nil)
	addSessionCookie(req403, "no-logs")
	rec403 := httptest.NewRecorder()
	router.ServeHTTP(rec403, req403)
	if rec403.Code != http.StatusForbidden {
		t.Fatalf("forbidden SSE status = %d, want 403", rec403.Code)
	}
	if ct := rec403.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Fatalf("403 SSE Content-Type = %q, want application/json", ct)
	}

	// OPTIONS preflight from allowed origin returns 204 No Content with GET, OPTIONS.
	reqOpt := httptest.NewRequest(http.MethodOptions, "/api/v1/monitoring/logs/tail", nil)
	reqOpt.Header.Set("Origin", "https://ops.example")
	recOpt := httptest.NewRecorder()
	router.ServeHTTP(recOpt, reqOpt)
	if recOpt.Code != http.StatusNoContent {
		t.Fatalf("OPTIONS SSE status = %d, want 204; body=%s", recOpt.Code, recOpt.Body.String())
	}
	if got := recOpt.Header().Get("Access-Control-Allow-Methods"); got != "GET, OPTIONS" {
		t.Fatalf("Access-Control-Allow-Methods = %q, want GET, OPTIONS", got)
	}
	if got := recOpt.Header().Get("Access-Control-Allow-Origin"); got != "https://ops.example" {
		t.Fatalf("Access-Control-Allow-Origin = %q, want https://ops.example", got)
	}

	// OPTIONS preflight from disallowed origin is rejected with 403 JSON.
	reqBadOpt := httptest.NewRequest(http.MethodOptions, "/api/v1/monitoring/logs/tail", nil)
	reqBadOpt.Header.Set("Origin", "https://evil.example")
	recBadOpt := httptest.NewRecorder()
	router.ServeHTTP(recBadOpt, reqBadOpt)
	if recBadOpt.Code != http.StatusForbidden {
		t.Fatalf("disallowed OPTIONS SSE status = %d, want 403", recBadOpt.Code)
	}
	if ct := recBadOpt.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Fatalf("disallowed OPTIONS Content-Type = %q, want application/json", ct)
	}
}

func TestMonitoringM3RouterRBACMatrix(t *testing.T) {
	auth := newFakeAPIAuthProvider()
	for _, role := range []string{domain.RoleViewer, domain.RoleUser, domain.RoleManager, domain.RoleAdmin, domain.RoleSuperAdmin} {
		auth.setSession("tok-"+role, "csrf-"+role, testAPIUser(role, false, domain.SystemRolePermissionKeys(role)...))
	}
	auth.setSession("tok-metrics", "csrf-metrics", testAPIUser("metrics", false, domain.PermissionMonitoringRead))
	auth.setSession("tok-logs", "csrf-logs", testAPIUser("logs", false, domain.PermissionLogsRead))
	auth.setSession("tok-manage", "csrf-manage", testAPIUser("manage", false, domain.PermissionDatasourcesManage))
	auth.setSession("tok-settings", "csrf-settings", testAPIUser("settings", false, domain.PermissionSettingsRead))

	dsRepo := newFakeMonitoringDatasourceRepo()
	querySvc := monitoringquery.NewService(dsRepo, monitoringquery.ServiceConfig{})
	defer querySvc.Close()

	router := NewRouter(
		nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, "", nil, nil,
		withAuthProvider(auth),
		WithMonitoringDatasourceRepository(dsRepo),
		WithMonitoringQueryService(querySvc),
	)

	endpoints := []struct {
		name      string
		method    string
		path      string
		body      string
		allowToks []string
		denyToks  []string
	}{
		{
			name:      "list_datasources",
			method:    http.MethodGet,
			path:      "/api/v1/monitoring/datasources",
			allowToks: []string{"tok-viewer", "tok-user", "tok-manager", "tok-admin", "tok-super_admin", "tok-metrics", "tok-logs", "tok-manage"},
			denyToks:  []string{"tok-settings"},
		},
		{
			name:      "create_datasource",
			method:    http.MethodPost,
			path:      "/api/v1/monitoring/datasources",
			body:      `{"name":"x","kind":"metrics","type":"prometheus","url":"http://127.0.0.1:9090","auth_type":"none"}`,
			allowToks: []string{"tok-admin", "tok-super_admin", "tok-manage"},
			denyToks:  []string{"tok-viewer", "tok-user", "tok-manager", "tok-metrics", "tok-logs", "tok-settings"},
		},
		{
			name:      "update_datasource",
			method:    http.MethodPut,
			path:      "/api/v1/monitoring/datasources/ds-1",
			body:      `{}`,
			allowToks: []string{"tok-admin", "tok-super_admin", "tok-manage"},
			denyToks:  []string{"tok-viewer", "tok-user", "tok-manager", "tok-metrics", "tok-logs", "tok-settings"},
		},
		{
			name:      "delete_datasource",
			method:    http.MethodDelete,
			path:      "/api/v1/monitoring/datasources/ds-1",
			allowToks: []string{"tok-admin", "tok-super_admin", "tok-manage"},
			denyToks:  []string{"tok-viewer", "tok-user", "tok-manager", "tok-metrics", "tok-logs", "tok-settings"},
		},
		{
			name:      "get_datasource",
			method:    http.MethodGet,
			path:      "/api/v1/monitoring/datasources/ds-1",
			allowToks: []string{"tok-viewer", "tok-user", "tok-manager", "tok-admin", "tok-super_admin", "tok-metrics", "tok-logs", "tok-manage"},
			denyToks:  []string{"tok-settings"},
		},
		{
			name:      "draft_test_datasource",
			method:    http.MethodPost,
			path:      "/api/v1/monitoring/datasources/test",
			body:      `{}`,
			allowToks: []string{"tok-admin", "tok-super_admin", "tok-manage"},
			denyToks:  []string{"tok-viewer", "tok-user", "tok-manager", "tok-metrics", "tok-logs", "tok-settings"},
		},
		{
			name:      "item_test_datasource",
			method:    http.MethodPost,
			path:      "/api/v1/monitoring/datasources/ds-1/test",
			allowToks: []string{"tok-admin", "tok-super_admin", "tok-manage"},
			denyToks:  []string{"tok-viewer", "tok-user", "tok-manager", "tok-metrics", "tok-logs", "tok-settings"},
		},
		{
			name:      "query_instant",
			method:    http.MethodPost,
			path:      "/api/v1/monitoring/query/instant",
			body:      `{"query":"up"}`,
			allowToks: []string{"tok-viewer", "tok-user", "tok-manager", "tok-admin", "tok-super_admin", "tok-metrics"},
			denyToks:  []string{"tok-logs", "tok-manage", "tok-settings"},
		},
		{
			name:      "query_range",
			method:    http.MethodPost,
			path:      "/api/v1/monitoring/query/range",
			body:      `{"query":"up"}`,
			allowToks: []string{"tok-viewer", "tok-user", "tok-manager", "tok-admin", "tok-super_admin", "tok-metrics"},
			denyToks:  []string{"tok-logs", "tok-manage", "tok-settings"},
		},
		{
			name:      "query_series",
			method:    http.MethodPost,
			path:      "/api/v1/monitoring/query/series",
			body:      `{"match":["up"]}`,
			allowToks: []string{"tok-viewer", "tok-user", "tok-manager", "tok-admin", "tok-super_admin", "tok-metrics"},
			denyToks:  []string{"tok-logs", "tok-manage", "tok-settings"},
		},
		{
			name:      "query_labels_metrics",
			method:    http.MethodPost,
			path:      "/api/v1/monitoring/query/labels",
			body:      `{"kind":"metrics"}`,
			allowToks: []string{"tok-viewer", "tok-user", "tok-manager", "tok-admin", "tok-super_admin", "tok-metrics"},
			denyToks:  []string{"tok-logs", "tok-manage", "tok-settings"},
		},
		{
			name:      "query_labels_logs",
			method:    http.MethodPost,
			path:      "/api/v1/monitoring/query/labels",
			body:      `{"kind":"logs"}`,
			allowToks: []string{"tok-viewer", "tok-user", "tok-manager", "tok-admin", "tok-super_admin", "tok-logs"},
			denyToks:  []string{"tok-metrics", "tok-manage", "tok-settings"},
		},
		{
			name:      "query_label_values_metrics",
			method:    http.MethodPost,
			path:      "/api/v1/monitoring/query/label-values",
			body:      `{"kind":"metrics","label":"hostname"}`,
			allowToks: []string{"tok-viewer", "tok-user", "tok-manager", "tok-admin", "tok-super_admin", "tok-metrics"},
			denyToks:  []string{"tok-logs", "tok-manage", "tok-settings"},
		},
		{
			name:      "query_label_values_logs",
			method:    http.MethodPost,
			path:      "/api/v1/monitoring/query/label-values",
			body:      `{"kind":"logs","label":"severity"}`,
			allowToks: []string{"tok-viewer", "tok-user", "tok-manager", "tok-admin", "tok-super_admin", "tok-logs"},
			denyToks:  []string{"tok-metrics", "tok-manage", "tok-settings"},
		},
		{
			name:      "query_logs",
			method:    http.MethodPost,
			path:      "/api/v1/monitoring/query/logs",
			body:      `{"query":"*"}`,
			allowToks: []string{"tok-viewer", "tok-user", "tok-manager", "tok-admin", "tok-super_admin", "tok-logs"},
			denyToks:  []string{"tok-metrics", "tok-manage", "tok-settings"},
		},
	}

	for _, ep := range endpoints {
		t.Run(ep.name, func(t *testing.T) {
			for _, tok := range ep.allowToks {
				req := httptest.NewRequest(ep.method, ep.path, strings.NewReader(ep.body))
				addSessionCookie(req, tok)
				if ep.method != http.MethodGet && ep.method != http.MethodHead {
					addCSRFCookieAndHeader(req, strings.Replace(tok, "tok-", "csrf-", 1))
				}
				rec := httptest.NewRecorder()
				router.ServeHTTP(rec, req)
				if rec.Code == http.StatusUnauthorized || rec.Code == http.StatusForbidden {
					t.Fatalf("%s %s with %s got %d, want allowed past RBAC; body=%s", ep.method, ep.path, tok, rec.Code, rec.Body.String())
				}
			}
			for _, tok := range ep.denyToks {
				req := httptest.NewRequest(ep.method, ep.path, strings.NewReader(ep.body))
				addSessionCookie(req, tok)
				if ep.method != http.MethodGet && ep.method != http.MethodHead {
					addCSRFCookieAndHeader(req, strings.Replace(tok, "tok-", "csrf-", 1))
				}
				rec := httptest.NewRecorder()
				router.ServeHTTP(rec, req)
				if rec.Code != http.StatusForbidden {
					t.Fatalf("%s %s with %s got %d, want 403; body=%s", ep.method, ep.path, tok, rec.Code, rec.Body.String())
				}
			}
		})
	}
}

func TestMonitoringM4RouterRBACMatrix(t *testing.T) {
	auth := newFakeAPIAuthProvider()
	for _, role := range []string{domain.RoleViewer, domain.RoleUser, domain.RoleManager, domain.RoleAdmin, domain.RoleSuperAdmin} {
		auth.setSession("tok-"+role, "csrf-"+role, testAPIUser(role, false, domain.SystemRolePermissionKeys(role)...))
	}
	auth.setSession("tok-read", "csrf-read", testAPIUser("read", false, domain.PermissionMonitoringRead))
	auth.setSession("tok-write", "csrf-write", testAPIUser("write", false, domain.PermissionDashboardsWrite))
	auth.setSession("tok-logs", "csrf-logs", testAPIUser("logs", false, domain.PermissionLogsRead))
	auth.setSession("tok-settings", "csrf-settings", testAPIUser("settings", false, domain.PermissionSettingsRead))

	dashRepo := seedDashboardsForHandlerTests()
	router := NewRouter(
		nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, "", nil, nil,
		withAuthProvider(auth),
		WithMonitoringDashboardRepository(dashRepo),
	)

	endpoints := []struct {
		name      string
		method    string
		path      string
		body      string
		allowToks []string
		denyToks  []string
	}{
		{
			name:      "list_dashboards",
			method:    http.MethodGet,
			path:      "/api/v1/monitoring/dashboards",
			allowToks: []string{"tok-viewer", "tok-user", "tok-manager", "tok-admin", "tok-super_admin", "tok-read"},
			denyToks:  []string{"tok-write", "tok-logs", "tok-settings"},
		},
		{
			name:      "list_presets",
			method:    http.MethodGet,
			path:      "/api/v1/monitoring/dashboards/presets",
			allowToks: []string{"tok-viewer", "tok-user", "tok-manager", "tok-admin", "tok-super_admin", "tok-read"},
			denyToks:  []string{"tok-write", "tok-logs", "tok-settings"},
		},
		{
			name:      "get_custom_dashboard",
			method:    http.MethodGet,
			path:      "/api/v1/monitoring/dashboards/custom-core",
			allowToks: []string{"tok-viewer", "tok-user", "tok-manager", "tok-admin", "tok-super_admin", "tok-read"},
			denyToks:  []string{"tok-write", "tok-logs", "tok-settings"},
		},
		{
			name:      "get_system_dashboard",
			method:    http.MethodGet,
			path:      "/api/v1/monitoring/dashboards/" + domain.BuiltinDashboardUIDTheiaMetrics,
			allowToks: []string{"tok-admin", "tok-super_admin"},
			denyToks:  []string{"tok-viewer", "tok-user", "tok-manager", "tok-read", "tok-write", "tok-logs", "tok-settings"},
		},
		{
			name:      "create_dashboard",
			method:    http.MethodPost,
			path:      "/api/v1/monitoring/dashboards",
			body:      `{}`,
			allowToks: []string{"tok-manager", "tok-admin", "tok-super_admin", "tok-write"},
			denyToks:  []string{"tok-viewer", "tok-user", "tok-read", "tok-logs", "tok-settings"},
		},
		{
			name:      "update_dashboard",
			method:    http.MethodPut,
			path:      "/api/v1/monitoring/dashboards/" + domain.BuiltinDashboardUIDDeviceOperations,
			body:      `{"title":"x"}`,
			allowToks: []string{"tok-manager", "tok-admin", "tok-super_admin", "tok-write"},
			denyToks:  []string{"tok-viewer", "tok-user", "tok-read", "tok-logs", "tok-settings"},
		},
		{
			name:      "delete_dashboard",
			method:    http.MethodDelete,
			path:      "/api/v1/monitoring/dashboards/" + domain.BuiltinDashboardUIDDeviceOperations,
			allowToks: []string{"tok-manager", "tok-admin", "tok-super_admin", "tok-write"},
			denyToks:  []string{"tok-viewer", "tok-user", "tok-read", "tok-logs", "tok-settings"},
		},
		{
			name:      "clone_dashboard",
			method:    http.MethodPost,
			path:      "/api/v1/monitoring/dashboards/" + domain.BuiltinDashboardUIDDeviceOperations + "/clone",
			body:      `{}`,
			allowToks: []string{"tok-manager", "tok-admin", "tok-super_admin", "tok-write"},
			denyToks:  []string{"tok-viewer", "tok-user", "tok-read", "tok-logs", "tok-settings"},
		},
	}

	for _, ep := range endpoints {
		t.Run(ep.name, func(t *testing.T) {
			unauthReq := httptest.NewRequest(ep.method, ep.path, strings.NewReader(ep.body))
			unauthRec := httptest.NewRecorder()
			router.ServeHTTP(unauthRec, unauthReq)
			if unauthRec.Code != http.StatusUnauthorized {
				t.Fatalf("unauthenticated %s %s got %d, want 401", ep.method, ep.path, unauthRec.Code)
			}

			for _, tok := range ep.allowToks {
				req := httptest.NewRequest(ep.method, ep.path, strings.NewReader(ep.body))
				addSessionCookie(req, tok)
				if ep.method != http.MethodGet && ep.method != http.MethodHead {
					addCSRFCookieAndHeader(req, strings.Replace(tok, "tok-", "csrf-", 1))
				}
				rec := httptest.NewRecorder()
				router.ServeHTTP(rec, req)
				if rec.Code == http.StatusUnauthorized || rec.Code == http.StatusForbidden {
					t.Fatalf("%s %s with %s got %d, want allowed past RBAC; body=%s", ep.method, ep.path, tok, rec.Code, rec.Body.String())
				}
			}
			for _, tok := range ep.denyToks {
				req := httptest.NewRequest(ep.method, ep.path, strings.NewReader(ep.body))
				addSessionCookie(req, tok)
				if ep.method != http.MethodGet && ep.method != http.MethodHead {
					addCSRFCookieAndHeader(req, strings.Replace(tok, "tok-", "csrf-", 1))
				}
				rec := httptest.NewRecorder()
				router.ServeHTTP(rec, req)
				if rec.Code != http.StatusForbidden {
					t.Fatalf("%s %s with %s got %d, want 403; body=%s", ep.method, ep.path, tok, rec.Code, rec.Body.String())
				}
			}
		})
	}
}

func TestMonitoringM5RouterRBACMatrix(t *testing.T) {
	auth := newFakeAPIAuthProvider()
	for _, role := range []string{domain.RoleViewer, domain.RoleUser, domain.RoleManager, domain.RoleAdmin, domain.RoleSuperAdmin} {
		auth.setSession("tok-"+role, "csrf-"+role, testAPIUser(role, false, domain.SystemRolePermissionKeys(role)...))
	}
	auth.setSession("tok-read", "csrf-read", testAPIUser("read", false, domain.PermissionMonitoringRead))
	auth.setSession("tok-write", "csrf-write", testAPIUser("write", false, domain.PermissionDashboardsWrite))
	auth.setSession("tok-logs", "csrf-logs", testAPIUser("logs", false, domain.PermissionLogsRead))
	auth.setSession("tok-settings", "csrf-settings", testAPIUser("settings", false, domain.PermissionSettingsRead))

	dashRepo := seedDashboardsForHandlerTests()
	router := NewRouter(
		nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, "", nil, nil,
		withAuthProvider(auth),
		WithMonitoringDashboardRepository(dashRepo),
	)

	endpoints := []struct {
		name      string
		method    string
		path      string
		body      string
		allowToks []string
		denyToks  []string
	}{
		{
			name:      "export_public_dashboard_get",
			method:    http.MethodGet,
			path:      "/api/v1/monitoring/dashboards/custom-core/export",
			allowToks: []string{"tok-viewer", "tok-user", "tok-manager", "tok-admin", "tok-super_admin", "tok-read"},
			denyToks:  []string{"tok-write", "tok-logs", "tok-settings"},
		},
		{
			name:      "export_public_dashboard_head",
			method:    http.MethodHead,
			path:      "/api/v1/monitoring/dashboards/custom-core/export?download=1",
			allowToks: []string{"tok-viewer", "tok-user", "tok-manager", "tok-admin", "tok-super_admin", "tok-read"},
			denyToks:  []string{"tok-write", "tok-logs", "tok-settings"},
		},
		{
			name:      "export_system_dashboard",
			method:    http.MethodGet,
			path:      "/api/v1/monitoring/dashboards/" + domain.BuiltinDashboardUIDTheiaMetrics + "/export",
			allowToks: []string{"tok-admin", "tok-super_admin"},
			denyToks:  []string{"tok-viewer", "tok-user", "tok-manager", "tok-read", "tok-write", "tok-logs", "tok-settings"},
		},
		{
			name:      "import_preview",
			method:    http.MethodPost,
			path:      "/api/v1/monitoring/dashboards/import/preview",
			body:      `{}`,
			allowToks: []string{"tok-manager", "tok-admin", "tok-super_admin", "tok-write"},
			denyToks:  []string{"tok-viewer", "tok-user", "tok-read", "tok-logs", "tok-settings"},
		},
		{
			name:      "import_commit",
			method:    http.MethodPost,
			path:      "/api/v1/monitoring/dashboards/import",
			body:      `{}`,
			allowToks: []string{"tok-manager", "tok-admin", "tok-super_admin", "tok-write"},
			denyToks:  []string{"tok-viewer", "tok-user", "tok-read", "tok-logs", "tok-settings"},
		},
	}

	for _, ep := range endpoints {
		t.Run(ep.name, func(t *testing.T) {
			unauthReq := httptest.NewRequest(ep.method, ep.path, strings.NewReader(ep.body))
			unauthRec := httptest.NewRecorder()
			router.ServeHTTP(unauthRec, unauthReq)
			if unauthRec.Code != http.StatusUnauthorized {
				t.Fatalf("unauthenticated %s %s got %d, want 401", ep.method, ep.path, unauthRec.Code)
			}

			for _, tok := range ep.allowToks {
				req := httptest.NewRequest(ep.method, ep.path, strings.NewReader(ep.body))
				addSessionCookie(req, tok)
				if ep.method != http.MethodGet && ep.method != http.MethodHead {
					addCSRFCookieAndHeader(req, strings.Replace(tok, "tok-", "csrf-", 1))
				}
				rec := httptest.NewRecorder()
				router.ServeHTTP(rec, req)
				if rec.Code == http.StatusUnauthorized || rec.Code == http.StatusForbidden {
					t.Fatalf("%s %s with %s got %d, want allowed past RBAC; body=%s", ep.method, ep.path, tok, rec.Code, rec.Body.String())
				}
			}
			for _, tok := range ep.denyToks {
				req := httptest.NewRequest(ep.method, ep.path, strings.NewReader(ep.body))
				addSessionCookie(req, tok)
				if ep.method != http.MethodGet && ep.method != http.MethodHead {
					addCSRFCookieAndHeader(req, strings.Replace(tok, "tok-", "csrf-", 1))
				}
				rec := httptest.NewRecorder()
				router.ServeHTTP(rec, req)
				if rec.Code != http.StatusForbidden {
					t.Fatalf("%s %s with %s got %d, want 403; body=%s", ep.method, ep.path, tok, rec.Code, rec.Body.String())
				}
			}
		})
	}

	t.Run("import_middleware_4mib_limit", func(t *testing.T) {
		validBody := testNativeExportEnvelopeJSON(t, "large-preview", "Large Preview", "")
		// > 1 MiB and < 4 MiB must succeed (proving normal 1 MiB cap is not applied).
		betweenLimit := validBody + strings.Repeat(" ", (1<<20)+1024-len(validBody))
		req := httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/dashboards/import/preview", strings.NewReader(betweenLimit))
		addSessionCookie(req, "tok-manager")
		addCSRFCookieAndHeader(req, "csrf-manager")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("preview 1MiB+ payload status=%d body=%s, want 200", rec.Code, rec.Body.String())
		}

		// > 4 MiB must return 413 on both preview and commit.
		overLimit := strings.Repeat(" ", int(dashboardImportMaxRequestBytes)+1)
		for _, path := range []string{"/api/v1/monitoring/dashboards/import/preview", "/api/v1/monitoring/dashboards/import"} {
			req = httptest.NewRequest(http.MethodPost, path, strings.NewReader(overLimit))
			addSessionCookie(req, "tok-manager")
			addCSRFCookieAndHeader(req, "csrf-manager")
			rec = httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			if rec.Code != http.StatusRequestEntityTooLarge {
				t.Fatalf("%s >4MiB status=%d body=%s, want 413", path, rec.Code, rec.Body.String())
			}
		}
	})
}

func TestMonitoringM6RouterRBACMatrix(t *testing.T) {
	auth := newFakeAPIAuthProvider()
	for _, role := range []string{domain.RoleViewer, domain.RoleUser, domain.RoleManager, domain.RoleAdmin, domain.RoleSuperAdmin} {
		auth.setSession("tok-"+role, "csrf-"+role, testAPIUser(role, false, domain.SystemRolePermissionKeys(role)...))
	}
	auth.setSession("tok-read", "csrf-read", testAPIUser("read", false, domain.PermissionMonitoringRead))
	auth.setSession("tok-alerts", "csrf-alerts", testAPIUser("alerts", false, domain.PermissionAlertsManage))
	auth.setSession("tok-ds", "csrf-ds", testAPIUser("ds", false, domain.PermissionDatasourcesManage))
	auth.setSession("tok-settings", "csrf-settings", testAPIUser("settings", false, domain.PermissionSettingsRead))

	repo := newFakeMonitoringAlertingRepo()
	pubRule := repo.seedRule(domain.AlertRule{
		ID:                    "pub-rule",
		UID:                   "pub-rule",
		Name:                  "Public Rule",
		RuleGroup:             "custom",
		Kind:                  domain.AlertRuleKindMetric,
		QueryExpr:             "up",
		Condition:             domain.AlertCondition{Operator: domain.AlertConditionOpEQ, Threshold: testFloatPtr(0)},
		EvalIntervalSeconds:   60,
		RepeatIntervalSeconds: 3600,
		Severity:              domain.AlertSeverityWarning,
		Enabled:               true,
	})
	sysRule := repo.seedRule(domain.AlertRule{
		ID:                    "sys-rule",
		UID:                   "builtin-sys-rule",
		Name:                  "System Builtin Rule",
		RuleGroup:             "system",
		Kind:                  domain.AlertRuleKindLog,
		Condition:             domain.AlertCondition{Operator: domain.AlertConditionOpGTE, Threshold: testFloatPtr(5), LogSourceType: "theia_backend", LogWindowSeconds: 300},
		EvalIntervalSeconds:   60,
		RepeatIntervalSeconds: 3600,
		Severity:              domain.AlertSeverityCritical,
		Enabled:               true,
		IsBuiltin:             true,
		BuiltinVersion:        1,
		RequiredPermission:    domain.PermissionMonitoringSystemRead,
	})
	sil := repo.seedSilence(domain.AlertSilence{
		ID:       "sil-1",
		Comment:  "Maint",
		RuleID:   testStringPtr(pubRule.ID),
		StartsAt: time.Now().UTC().Add(-time.Minute),
		EndsAt:   time.Now().UTC().Add(time.Hour),
	})
	ch := repo.seedChannel(domain.NotificationChannel{
		ID:      "ch-1",
		Name:    "Ops Webhook",
		Type:    domain.NotificationChannelTypeWebhook,
		Enabled: true,
		Config:  domain.NotificationChannelConfig{WebhookURL: "https://hooks.example.test/alerts", WebhookMethod: "POST"},
	}, &domain.NotificationChannelSecrets{WebhookAuthHeader: "Bearer secret-tok"})

	eval := &fakeMonitoringAlertsEvaluator{}
	disp := notifier.NewDispatcher(notifier.Config{Store: repo})

	router := NewRouter(
		nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, "", nil, nil,
		withAuthProvider(auth),
		WithMonitoringAlerts(MonitoringAlertsRouterDeps{
			Repo:      repo,
			Evaluator: eval,
			Notifier:  disp,
		}),
	)

	readers := []string{"tok-viewer", "tok-user", "tok-manager", "tok-admin", "tok-super_admin", "tok-read", "tok-alerts", "tok-ds"}
	managers := []string{"tok-manager", "tok-admin", "tok-super_admin", "tok-alerts"}
	admins := []string{"tok-admin", "tok-super_admin"}
	dsManagers := []string{"tok-admin", "tok-super_admin", "tok-ds"}

	endpoints := []struct {
		name      string
		method    string
		path      string
		body      string
		allowToks []string
		denyToks  []string
	}{
		{
			name:      "active_alerts",
			method:    http.MethodGet,
			path:      "/api/v1/monitoring/alerts/active",
			allowToks: readers,
			denyToks:  []string{"tok-settings"},
		},
		{
			name:      "history",
			method:    http.MethodGet,
			path:      "/api/v1/monitoring/alerts/history",
			allowToks: readers,
			denyToks:  []string{"tok-settings"},
		},
		{
			name:      "rules_list",
			method:    http.MethodGet,
			path:      "/api/v1/monitoring/alerts/rules",
			allowToks: readers,
			denyToks:  []string{"tok-settings"},
		},
		{
			name:      "rules_get_public",
			method:    http.MethodGet,
			path:      "/api/v1/monitoring/alerts/rules/" + pubRule.ID,
			allowToks: readers,
			denyToks:  []string{"tok-settings"},
		},
		{
			name:      "rules_get_system",
			method:    http.MethodGet,
			path:      "/api/v1/monitoring/alerts/rules/" + sysRule.ID,
			allowToks: admins,
			denyToks:  []string{"tok-viewer", "tok-user", "tok-manager", "tok-read", "tok-alerts", "tok-ds", "tok-settings"},
		},
		{
			name:      "rules_create",
			method:    http.MethodPost,
			path:      "/api/v1/monitoring/alerts/rules",
			body:      `{}`,
			allowToks: managers,
			denyToks:  []string{"tok-viewer", "tok-user", "tok-read", "tok-ds", "tok-settings"},
		},
		{
			name:      "rules_draft_test",
			method:    http.MethodPost,
			path:      "/api/v1/monitoring/alerts/rules/test",
			body:      `{}`,
			allowToks: managers,
			denyToks:  []string{"tok-viewer", "tok-user", "tok-read", "tok-ds", "tok-settings"},
		},
		{
			name:      "rules_saved_test_system",
			method:    http.MethodPost,
			path:      "/api/v1/monitoring/alerts/rules/" + sysRule.ID + "/test",
			body:      `{}`,
			allowToks: admins,
			denyToks:  []string{"tok-viewer", "tok-user", "tok-manager", "tok-read", "tok-alerts", "tok-ds", "tok-settings"},
		},
		{
			name:      "rules_put_system_immutable",
			method:    http.MethodPut,
			path:      "/api/v1/monitoring/alerts/rules/" + sysRule.ID,
			body:      `{"name":"Nope"}`,
			allowToks: admins,
			denyToks:  []string{"tok-viewer", "tok-user", "tok-manager", "tok-read", "tok-alerts", "tok-ds", "tok-settings"},
		},
		{
			name:      "rules_delete_system",
			method:    http.MethodDelete,
			path:      "/api/v1/monitoring/alerts/rules/" + sysRule.ID,
			allowToks: []string{},
			denyToks:  []string{"tok-viewer", "tok-user", "tok-manager", "tok-admin", "tok-super_admin", "tok-read", "tok-alerts", "tok-ds", "tok-settings"},
		},
		{
			name:      "silences_list",
			method:    http.MethodGet,
			path:      "/api/v1/monitoring/alerts/silences",
			allowToks: readers,
			denyToks:  []string{"tok-settings"},
		},
		{
			name:      "silences_create",
			method:    http.MethodPost,
			path:      "/api/v1/monitoring/alerts/silences",
			body:      `{}`,
			allowToks: managers,
			denyToks:  []string{"tok-viewer", "tok-user", "tok-read", "tok-ds", "tok-settings"},
		},
		{
			name:      "silences_expire",
			method:    http.MethodDelete,
			path:      "/api/v1/monitoring/alerts/silences/" + sil.ID,
			allowToks: managers,
			denyToks:  []string{"tok-viewer", "tok-user", "tok-read", "tok-ds", "tok-settings"},
		},
		{
			name:      "channels_list",
			method:    http.MethodGet,
			path:      "/api/v1/monitoring/alerts/channels",
			allowToks: []string{"tok-manager", "tok-admin", "tok-super_admin", "tok-alerts", "tok-ds"},
			denyToks:  []string{"tok-viewer", "tok-user", "tok-read", "tok-settings"},
		},
		{
			name:      "channels_get",
			method:    http.MethodGet,
			path:      "/api/v1/monitoring/alerts/channels/" + ch.ID,
			allowToks: dsManagers,
			denyToks:  []string{"tok-viewer", "tok-user", "tok-manager", "tok-read", "tok-alerts", "tok-settings"},
		},
		{
			name:      "channels_create",
			method:    http.MethodPost,
			path:      "/api/v1/monitoring/alerts/channels",
			body:      `{}`,
			allowToks: dsManagers,
			denyToks:  []string{"tok-viewer", "tok-user", "tok-manager", "tok-read", "tok-alerts", "tok-settings"},
		},
		{
			name:      "channels_update",
			method:    http.MethodPut,
			path:      "/api/v1/monitoring/alerts/channels/" + ch.ID,
			body:      `{}`,
			allowToks: dsManagers,
			denyToks:  []string{"tok-viewer", "tok-user", "tok-manager", "tok-read", "tok-alerts", "tok-settings"},
		},
		{
			name:      "channels_draft_test",
			method:    http.MethodPost,
			path:      "/api/v1/monitoring/alerts/channels/test",
			body:      `{}`,
			allowToks: dsManagers,
			denyToks:  []string{"tok-viewer", "tok-user", "tok-manager", "tok-read", "tok-alerts", "tok-settings"},
		},
		{
			name:      "channels_saved_test",
			method:    http.MethodPost,
			path:      "/api/v1/monitoring/alerts/channels/" + ch.ID + "/test",
			body:      `{}`,
			allowToks: dsManagers,
			denyToks:  []string{"tok-viewer", "tok-user", "tok-manager", "tok-read", "tok-alerts", "tok-settings"},
		},
	}

	for _, ep := range endpoints {
		t.Run(ep.name, func(t *testing.T) {
			unauthReq := httptest.NewRequest(ep.method, ep.path, strings.NewReader(ep.body))
			unauthRec := httptest.NewRecorder()
			router.ServeHTTP(unauthRec, unauthReq)
			if unauthRec.Code != http.StatusUnauthorized {
				t.Fatalf("unauthenticated %s %s got %d, want 401", ep.method, ep.path, unauthRec.Code)
			}

			for _, tok := range ep.allowToks {
				req := httptest.NewRequest(ep.method, ep.path, strings.NewReader(ep.body))
				addSessionCookie(req, tok)
				if ep.method != http.MethodGet && ep.method != http.MethodHead {
					addCSRFCookieAndHeader(req, strings.Replace(tok, "tok-", "csrf-", 1))
				}
				rec := httptest.NewRecorder()
				router.ServeHTTP(rec, req)
				if rec.Code == http.StatusUnauthorized || rec.Code == http.StatusForbidden {
					t.Fatalf("%s %s with %s got %d, want allowed past RBAC; body=%s", ep.method, ep.path, tok, rec.Code, rec.Body.String())
				}
			}
			for _, tok := range ep.denyToks {
				req := httptest.NewRequest(ep.method, ep.path, strings.NewReader(ep.body))
				addSessionCookie(req, tok)
				if ep.method != http.MethodGet && ep.method != http.MethodHead {
					addCSRFCookieAndHeader(req, strings.Replace(tok, "tok-", "csrf-", 1))
				}
				rec := httptest.NewRecorder()
				router.ServeHTTP(rec, req)
				if rec.Code != http.StatusForbidden {
					t.Fatalf("%s %s with %s got %d, want 403; body=%s", ep.method, ep.path, tok, rec.Code, rec.Body.String())
				}
			}
		})
	}

	// Verify GET /channels returns redacted:true for manager/alerts:manage and redacted:false for admin/datasources:manage.
	t.Run("channels_list_redaction_by_role", func(t *testing.T) {
		for _, tc := range []struct {
			tok          string
			wantRedacted bool
		}{
			{"tok-manager", true},
			{"tok-alerts", true},
			{"tok-admin", false},
			{"tok-ds", false},
		} {
			req := httptest.NewRequest(http.MethodGet, "/api/v1/monitoring/alerts/channels", nil)
			addSessionCookie(req, tc.tok)
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("%s status=%d body=%s", tc.tok, rec.Code, rec.Body.String())
			}
			var payload struct {
				Redacted bool             `json:"redacted"`
				Items    []map[string]any `json:"items"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
				t.Fatalf("%s decode: %v", tc.tok, err)
			}
			if payload.Redacted != tc.wantRedacted {
				t.Fatalf("%s redacted=%v, want %v", tc.tok, payload.Redacted, tc.wantRedacted)
			}
			if len(payload.Items) != 1 {
				t.Fatalf("%s items len=%d, want 1", tc.tok, len(payload.Items))
			}
			if tc.wantRedacted {
				if len(payload.Items[0]) != 4 {
					t.Fatalf("%s redacted item unexpected keys: %+v", tc.tok, payload.Items[0])
				}
			} else {
				if _, ok := payload.Items[0]["config"]; !ok {
					t.Fatalf("%s full item missing config: %+v", tc.tok, payload.Items[0])
				}
			}
		}
	})

	// Run channel delete RBAC checks after redaction assertions so ch-1 is still present.
	t.Run("channels_delete", func(t *testing.T) {
		unauthRec := httptest.NewRecorder()
		router.ServeHTTP(unauthRec, httptest.NewRequest(http.MethodDelete, "/api/v1/monitoring/alerts/channels/"+ch.ID, nil))
		if unauthRec.Code != http.StatusUnauthorized {
			t.Fatalf("unauthenticated DELETE got %d, want 401", unauthRec.Code)
		}
		for _, tok := range []string{"tok-viewer", "tok-user", "tok-manager", "tok-read", "tok-alerts", "tok-settings"} {
			req := httptest.NewRequest(http.MethodDelete, "/api/v1/monitoring/alerts/channels/"+ch.ID, nil)
			addSessionCookie(req, tok)
			addCSRFCookieAndHeader(req, strings.Replace(tok, "tok-", "csrf-", 1))
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			if rec.Code != http.StatusForbidden {
				t.Fatalf("DELETE with %s got %d, want 403", tok, rec.Code)
			}
		}
		for _, tok := range dsManagers {
			req := httptest.NewRequest(http.MethodDelete, "/api/v1/monitoring/alerts/channels/"+ch.ID, nil)
			addSessionCookie(req, tok)
			addCSRFCookieAndHeader(req, strings.Replace(tok, "tok-", "csrf-", 1))
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			if rec.Code == http.StatusUnauthorized || rec.Code == http.StatusForbidden {
				t.Fatalf("DELETE with %s got %d, want allowed past RBAC", tok, rec.Code)
			}
		}
	})
}
