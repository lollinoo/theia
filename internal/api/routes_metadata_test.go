package api

// This file exercises routes metadata behavior so refactors preserve the documented contract.

import (
	"net/http"
	"testing"

	"github.com/lollinoo/theia/internal/domain"
)

func TestProtectedPermissionRegistryIsDerivedFromAPIRouteSpecs(t *testing.T) {
	derived := protectedRoutePermissionSpecs(apiRouteSpecs)

	if len(protectedRoutePermissionRegistry.specs) != len(derived) {
		t.Fatalf("protected registry has %d specs, want %d derived route specs", len(protectedRoutePermissionRegistry.specs), len(derived))
	}
	for i, want := range derived {
		got := protectedRoutePermissionRegistry.specs[i]
		if got.pattern != want.pattern {
			t.Fatalf("registry spec %d pattern = %q, want derived pattern %q", i, got.pattern, want.pattern)
		}
	}
}

func TestProtectedRouteSpecsDeclareNonEmptyMethodPermissions(t *testing.T) {
	for _, spec := range apiRouteSpecs {
		if spec.authMode != routeAuthProtected && spec.authMode != routeAuthWebSocket {
			continue
		}
		if len(spec.methodPolicies) == 0 {
			t.Fatalf("protected route %s has no method policies", spec.pattern)
		}
		for method, permissions := range spec.methodPolicies {
			if method == "" {
				t.Fatalf("protected route %s has an empty method", spec.pattern)
			}
			if len(permissions) == 0 {
				t.Fatalf("protected route %s %s has no permissions", method, spec.pattern)
			}
		}
	}
}

func TestPublicAndSpecialMiddlewareRoutesAreDeclaredInRouteMetadata(t *testing.T) {
	tests := []struct {
		name    string
		method  string
		path    string
		auth    routeAuthMode
		profile routeMiddlewareProfile
	}{
		{name: "auth login", method: http.MethodPost, path: "/api/v1/auth/login", auth: routeAuthPublic, profile: routeMiddlewarePublicJSONSmallBody},
		{name: "auth logout", method: http.MethodPost, path: "/api/v1/auth/logout", auth: routeAuthPublic, profile: routeMiddlewarePublicJSONSmallBody},
		{name: "auth me", method: http.MethodGet, path: "/api/v1/auth/me", auth: routeAuthPublic, profile: routeMiddlewarePublicJSONSmallBody},
		{name: "legacy me", method: http.MethodGet, path: "/api/v1/me", auth: routeAuthPublic, profile: routeMiddlewarePublicJSONSmallBody},
		{name: "password change", method: http.MethodPost, path: "/api/v1/auth/password/change", auth: routeAuthPublic, profile: routeMiddlewarePublicJSONSmallBody},
		{name: "password reset", method: http.MethodPost, path: "/api/v1/auth/password/reset", auth: routeAuthPublic, profile: routeMiddlewarePublicJSONSmallBody},
		{name: "legacy session", method: http.MethodGet, path: "/api/v1/session", auth: routeAuthPublic, profile: routeMiddlewarePublicJSONSmallBody},
		{name: "websocket", method: http.MethodGet, path: "/api/v1/ws", auth: routeAuthWebSocket, profile: routeMiddlewareWebSocketUpgrade},
		{name: "backup file download", method: http.MethodGet, path: "/api/v1/backup-files/file-1/download", auth: routeAuthProtected, profile: routeMiddlewareBinaryDownload},
		{name: "instance backup download", method: http.MethodGet, path: "/api/v1/instance-backups/backup-1/download", auth: routeAuthProtected, profile: routeMiddlewareBinaryDownload},
		{name: "bridge download", method: http.MethodGet, path: "/api/v1/bridge/download/linux/amd64", auth: routeAuthProtected, profile: routeMiddlewareBinaryDownload},
		{name: "restore upload", method: http.MethodPost, path: "/api/v1/instance-backups/restore", auth: routeAuthProtected, profile: routeMiddlewareRestoreUpload},
		{name: "device import preview", method: http.MethodPost, path: "/api/v1/admin/device-imports/preview", auth: routeAuthProtected, profile: routeMiddlewareDeviceImportUpload},
		{name: "device import commit", method: http.MethodPost, path: "/api/v1/admin/device-imports/commit", auth: routeAuthProtected, profile: routeMiddlewareDeviceImportUpload},
		{name: "device import topology active", method: http.MethodGet, path: "/api/v1/admin/device-imports/topology-runs/active", auth: routeAuthProtected, profile: routeMiddlewareNormalJSON},
		{name: "device import topology run", method: http.MethodGet, path: "/api/v1/admin/device-imports/topology-runs/00000000-0000-0000-0000-000000000001", auth: routeAuthProtected, profile: routeMiddlewareNormalJSON},
		{name: "device import topology retry", method: http.MethodPost, path: "/api/v1/admin/device-imports/topology-runs/00000000-0000-0000-0000-000000000001/retry", auth: routeAuthProtected, profile: routeMiddlewareNormalJSON},
		{name: "bridge connector launch", method: http.MethodPost, path: "/api/v1/bridge/connector/launch", auth: routeAuthPublic, profile: routeMiddlewarePublicJSONSmallBody},
		{name: "health", method: http.MethodGet, path: "/api/v1/health", auth: routeAuthProtected, profile: routeMiddlewareNormalJSON},
		{name: "prometheus health", method: http.MethodGet, path: "/api/v1/prometheus/health", auth: routeAuthProtected, profile: routeMiddlewareNormalJSON},
		{name: "runtime overview", method: http.MethodGet, path: "/api/v1/runtime/overview", auth: routeAuthProtected, profile: routeMiddlewareNormalJSON},
		{name: "monitoring dashboards collection", method: http.MethodGet, path: "/api/v1/monitoring/dashboards", auth: routeAuthProtected, profile: routeMiddlewareNormalJSON},
		{name: "monitoring dashboards presets", method: http.MethodGet, path: "/api/v1/monitoring/dashboards/presets", auth: routeAuthProtected, profile: routeMiddlewareNormalJSON},
		{name: "monitoring dashboards import preview", method: http.MethodPost, path: "/api/v1/monitoring/dashboards/import/preview", auth: routeAuthProtected, profile: routeMiddlewareDashboardImportJSON},
		{name: "monitoring dashboards import", method: http.MethodPost, path: "/api/v1/monitoring/dashboards/import", auth: routeAuthProtected, profile: routeMiddlewareDashboardImportJSON},
		{name: "monitoring dashboard clone", method: http.MethodPost, path: "/api/v1/monitoring/dashboards/dash-1/clone", auth: routeAuthProtected, profile: routeMiddlewareNormalJSON},
		{name: "monitoring dashboard export", method: http.MethodGet, path: "/api/v1/monitoring/dashboards/dash-1/export", auth: routeAuthProtected, profile: routeMiddlewareNormalJSON},
		{name: "monitoring dashboard item", method: http.MethodPut, path: "/api/v1/monitoring/dashboards/dash-1", auth: routeAuthProtected, profile: routeMiddlewareNormalJSON},
		{name: "monitoring datasources collection", method: http.MethodGet, path: "/api/v1/monitoring/datasources", auth: routeAuthProtected, profile: routeMiddlewareNormalJSON},
		{name: "monitoring datasources test", method: http.MethodPost, path: "/api/v1/monitoring/datasources/test", auth: routeAuthProtected, profile: routeMiddlewareNormalJSON},
		{name: "monitoring datasource test", method: http.MethodPost, path: "/api/v1/monitoring/datasources/ds-1/test", auth: routeAuthProtected, profile: routeMiddlewareNormalJSON},
		{name: "monitoring datasource item", method: http.MethodPut, path: "/api/v1/monitoring/datasources/ds-1", auth: routeAuthProtected, profile: routeMiddlewareNormalJSON},
		{name: "monitoring query instant", method: http.MethodPost, path: "/api/v1/monitoring/query/instant", auth: routeAuthProtected, profile: routeMiddlewareNormalJSON},
		{name: "monitoring query range", method: http.MethodPost, path: "/api/v1/monitoring/query/range", auth: routeAuthProtected, profile: routeMiddlewareNormalJSON},
		{name: "monitoring query labels", method: http.MethodPost, path: "/api/v1/monitoring/query/labels", auth: routeAuthProtected, profile: routeMiddlewareNormalJSON},
		{name: "monitoring query label values", method: http.MethodPost, path: "/api/v1/monitoring/query/label-values", auth: routeAuthProtected, profile: routeMiddlewareNormalJSON},
		{name: "monitoring query series", method: http.MethodPost, path: "/api/v1/monitoring/query/series", auth: routeAuthProtected, profile: routeMiddlewareNormalJSON},
		{name: "monitoring query logs", method: http.MethodPost, path: "/api/v1/monitoring/query/logs", auth: routeAuthProtected, profile: routeMiddlewareNormalJSON},
		{name: "monitoring logs query", method: http.MethodPost, path: "/api/v1/monitoring/logs/query", auth: routeAuthProtected, profile: routeMiddlewareNormalJSON},
		{name: "monitoring logs histogram", method: http.MethodPost, path: "/api/v1/monitoring/logs/histogram", auth: routeAuthProtected, profile: routeMiddlewareNormalJSON},
		{name: "monitoring logs aggregations", method: http.MethodPost, path: "/api/v1/monitoring/logs/aggregations", auth: routeAuthProtected, profile: routeMiddlewareNormalJSON},
		{name: "monitoring logs export", method: http.MethodPost, path: "/api/v1/monitoring/logs/export", auth: routeAuthProtected, profile: routeMiddlewareBinaryDownload},
		{name: "monitoring logs tail", method: http.MethodGet, path: "/api/v1/monitoring/logs/tail", auth: routeAuthProtected, profile: routeMiddlewareSSEStream},
		{name: "monitoring logs saved queries", method: http.MethodGet, path: "/api/v1/monitoring/logs/saved-queries", auth: routeAuthProtected, profile: routeMiddlewareNormalJSON},
		{name: "monitoring logs saved query item", method: http.MethodPut, path: "/api/v1/monitoring/logs/saved-queries/q-1", auth: routeAuthProtected, profile: routeMiddlewareNormalJSON},
		{name: "monitoring syslog settings", method: http.MethodPut, path: "/api/v1/monitoring/syslog/settings", auth: routeAuthProtected, profile: routeMiddlewareNormalJSON},
		{name: "monitoring alerts active", method: http.MethodGet, path: "/api/v1/monitoring/alerts/active", auth: routeAuthProtected, profile: routeMiddlewareNormalJSON},
		{name: "monitoring alerts history", method: http.MethodGet, path: "/api/v1/monitoring/alerts/history", auth: routeAuthProtected, profile: routeMiddlewareNormalJSON},
		{name: "monitoring alert rules collection", method: http.MethodGet, path: "/api/v1/monitoring/alerts/rules", auth: routeAuthProtected, profile: routeMiddlewareNormalJSON},
		{name: "monitoring alert rules draft test", method: http.MethodPost, path: "/api/v1/monitoring/alerts/rules/test", auth: routeAuthProtected, profile: routeMiddlewareNormalJSON},
		{name: "monitoring alert rule test", method: http.MethodPost, path: "/api/v1/monitoring/alerts/rules/r-1/test", auth: routeAuthProtected, profile: routeMiddlewareNormalJSON},
		{name: "monitoring alert rule item", method: http.MethodPut, path: "/api/v1/monitoring/alerts/rules/r-1", auth: routeAuthProtected, profile: routeMiddlewareNormalJSON},
		{name: "monitoring alert silences collection", method: http.MethodGet, path: "/api/v1/monitoring/alerts/silences", auth: routeAuthProtected, profile: routeMiddlewareNormalJSON},
		{name: "monitoring alert silence item", method: http.MethodDelete, path: "/api/v1/monitoring/alerts/silences/s-1", auth: routeAuthProtected, profile: routeMiddlewareNormalJSON},
		{name: "monitoring alert channels collection", method: http.MethodGet, path: "/api/v1/monitoring/alerts/channels", auth: routeAuthProtected, profile: routeMiddlewareNormalJSON},
		{name: "monitoring alert channels draft test", method: http.MethodPost, path: "/api/v1/monitoring/alerts/channels/test", auth: routeAuthProtected, profile: routeMiddlewareNormalJSON},
		{name: "monitoring alert channel test", method: http.MethodPost, path: "/api/v1/monitoring/alerts/channels/c-1/test", auth: routeAuthProtected, profile: routeMiddlewareNormalJSON},
		{name: "monitoring alert channel item", method: http.MethodPut, path: "/api/v1/monitoring/alerts/channels/c-1", auth: routeAuthProtected, profile: routeMiddlewareNormalJSON},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			spec, ok := apiRouteMetadata.match(tt.method, tt.path)
			if !ok {
				t.Fatalf("route metadata did not match %s %s", tt.method, tt.path)
			}
			if spec.authMode != tt.auth {
				t.Fatalf("authMode = %v, want %v", spec.authMode, tt.auth)
			}
			if spec.middlewareProfile != tt.profile {
				t.Fatalf("middlewareProfile = %v, want %v", spec.middlewareProfile, tt.profile)
			}
		})
	}
}

func TestDeviceImportTopologyRoutesUseDedicatedHandlerAndMethods(t *testing.T) {
	runID := "00000000-0000-0000-0000-000000000001"
	tests := []struct {
		method string
		path   string
	}{
		{method: http.MethodGet, path: "/api/v1/admin/device-imports/topology-runs/active"},
		{method: http.MethodGet, path: "/api/v1/admin/device-imports/topology-runs/" + runID},
		{method: http.MethodPost, path: "/api/v1/admin/device-imports/topology-runs/" + runID + "/retry"},
		{method: http.MethodPost, path: "/api/v1/admin/device-imports/topology-runs/" + runID + "/continue"},
		{method: http.MethodPost, path: "/api/v1/admin/device-imports/topology-runs/" + runID + "/manual-edit"},
		{method: http.MethodPost, path: "/api/v1/admin/device-imports/topology-runs/" + runID + "/layout"},
	}
	for _, tt := range tests {
		spec, ok := apiRouteMetadata.match(tt.method, tt.path)
		if !ok {
			t.Fatalf("route metadata did not match %s %s", tt.method, tt.path)
		}
		if spec.handlerKey != routeHandlerDeviceImportTopology || spec.middlewareProfile != routeMiddlewareNormalJSON {
			t.Fatalf("route %s %s = %#v", tt.method, tt.path, spec)
		}
		if got := spec.methodPolicies[tt.method]; len(got) != 1 || got[0] != domain.PermissionAdminDashboard {
			t.Fatalf("route %s %s static permissions = %#v", tt.method, tt.path, got)
		}
	}
}

func TestDeviceImportRoutesAreExactPostOnlyAndPrecedeBroadAdminPatterns(t *testing.T) {
	paths := []string{
		"/api/v1/admin/device-imports/preview",
		"/api/v1/admin/device-imports/commit",
	}
	for _, path := range paths {
		spec, ok := apiRouteMetadata.match(http.MethodPost, path)
		if !ok {
			t.Fatalf("POST route %s is missing", path)
		}
		if spec.handlerKey != routeHandlerDeviceImport || spec.serveMuxPattern != path {
			t.Fatalf("route %s = %#v", path, spec)
		}
		if got := spec.methodPolicies[http.MethodPost]; len(got) != 1 || got[0] != domain.PermissionAdminDashboard {
			t.Fatalf("route %s static permissions = %#v", path, got)
		}
		for _, method := range []string{http.MethodGet, http.MethodHead, http.MethodPut, http.MethodPatch, http.MethodDelete} {
			if _, matched := apiRouteMetadata.match(method, path); matched {
				t.Fatalf("%s unexpectedly matched %s", method, path)
			}
		}
	}

	firstBroadAdmin := len(apiRouteSpecs)
	for index, spec := range apiRouteSpecs {
		if spec.serveMuxPattern == "/api/v1/admin/" {
			firstBroadAdmin = index
			break
		}
	}
	for _, path := range paths {
		found := -1
		for index, spec := range apiRouteSpecs {
			if spec.pattern == path {
				found = index
				break
			}
		}
		if found < 0 || found >= firstBroadAdmin {
			t.Fatalf("route %s index=%d, broad admin index=%d", path, found, firstBroadAdmin)
		}
	}
}

func TestIsAuthRouteUsesRouteMetadata(t *testing.T) {
	for _, spec := range apiRouteSpecs {
		if spec.authMode != routeAuthPublic || spec.handlerKey != routeHandlerAuth {
			continue
		}
		if !isAuthRoute(spec.pattern) {
			t.Fatalf("isAuthRoute(%q) = false for public auth route spec", spec.pattern)
		}
	}
}

func TestAuthRoutesDeclareAuthEndpointDispatch(t *testing.T) {
	for _, spec := range apiRouteSpecs {
		if spec.handlerKey != routeHandlerAuth {
			continue
		}
		if spec.authEndpoint == routeAuthEndpointNone {
			t.Fatalf("auth route %s does not declare auth endpoint dispatch", spec.pattern)
		}
	}
}

func TestRouteMetadataBuildsServeMuxRegistrations(t *testing.T) {
	handlers := make(map[routeHandlerKey]http.Handler)
	for _, spec := range apiRouteSpecs {
		handlers[spec.handlerKey] = http.NotFoundHandler()
	}

	registrations, err := routeMuxRegistrations(apiRouteSpecs, handlers)
	if err != nil {
		t.Fatalf("routeMuxRegistrations() error = %v", err)
	}
	if len(registrations) == 0 {
		t.Fatal("routeMuxRegistrations() returned no registrations")
	}

	seenPatterns := make(map[string]struct{}, len(registrations))
	for _, registration := range registrations {
		if registration.pattern == "" {
			t.Fatal("registration has empty pattern")
		}
		if registration.handler == nil {
			t.Fatalf("registration %s has nil handler", registration.pattern)
		}
		if _, exists := seenPatterns[registration.pattern]; exists {
			t.Fatalf("duplicate mux registration for %s", registration.pattern)
		}
		seenPatterns[registration.pattern] = struct{}{}
	}

	for _, spec := range apiRouteSpecs {
		if _, ok := seenPatterns[spec.serveMuxPattern]; !ok {
			t.Fatalf("route %s serveMuxPattern %s was not registered", spec.name, spec.serveMuxPattern)
		}
	}
}

func TestRouteMetadataRestrictsCanvasMapLinkRouteMethods(t *testing.T) {
	id := "00000000-0000-0000-0000-000000000001"
	path := "/api/v1/canvas/maps/" + id + "/link-routes/" + id
	tests := []struct {
		method string
		want   bool
	}{
		{method: http.MethodPut, want: true},
		{method: http.MethodDelete, want: true},
		{method: http.MethodGet, want: false},
		{method: http.MethodPost, want: false},
	}

	for _, tt := range tests {
		t.Run(tt.method, func(t *testing.T) {
			_, got := apiRouteMetadata.match(tt.method, path)
			if got != tt.want {
				t.Fatalf("route metadata match(%s, %s) = %t, want %t", tt.method, path, got, tt.want)
			}
		})
	}
}

func TestRouteMetadataMonitoringMethodPoliciesAndHandlerKeys(t *testing.T) {
	tests := []struct {
		name        string
		path        string
		handlerKey  routeHandlerKey
		profile     routeMiddlewareProfile
		allowed     map[string]string
		disallowed  []string
	}{
		{
			name:       "query",
			path:       "/api/v1/monitoring/logs/query",
			handlerKey: routeHandlerMonitoringLogsQuery,
			profile:    routeMiddlewareNormalJSON,
			allowed:    map[string]string{http.MethodPost: domain.PermissionLogsRead},
			disallowed: []string{http.MethodGet, http.MethodPut, http.MethodDelete},
		},
		{
			name:       "histogram",
			path:       "/api/v1/monitoring/logs/histogram",
			handlerKey: routeHandlerMonitoringLogsHistogram,
			profile:    routeMiddlewareNormalJSON,
			allowed:    map[string]string{http.MethodPost: domain.PermissionLogsRead},
			disallowed: []string{http.MethodGet, http.MethodPut, http.MethodDelete},
		},
		{
			name:       "aggregations",
			path:       "/api/v1/monitoring/logs/aggregations",
			handlerKey: routeHandlerMonitoringLogsAggregations,
			profile:    routeMiddlewareNormalJSON,
			allowed:    map[string]string{http.MethodPost: domain.PermissionLogsRead},
			disallowed: []string{http.MethodGet, http.MethodPut, http.MethodDelete},
		},
		{
			name:       "export",
			path:       "/api/v1/monitoring/logs/export",
			handlerKey: routeHandlerMonitoringLogsExport,
			profile:    routeMiddlewareBinaryDownload,
			allowed:    map[string]string{http.MethodPost: domain.PermissionLogsRead},
			disallowed: []string{http.MethodGet, http.MethodPut, http.MethodDelete},
		},
		{
			name:       "tail",
			path:       "/api/v1/monitoring/logs/tail",
			handlerKey: routeHandlerMonitoringLogsTail,
			profile:    routeMiddlewareSSEStream,
			allowed:    map[string]string{http.MethodGet: domain.PermissionLogsRead},
			disallowed: []string{http.MethodHead, http.MethodPost, http.MethodPut, http.MethodDelete},
		},
		{
			name:       "saved queries collection",
			path:       "/api/v1/monitoring/logs/saved-queries",
			handlerKey: routeHandlerMonitoringSavedLogQueries,
			profile:    routeMiddlewareNormalJSON,
			allowed: map[string]string{
				http.MethodGet:  domain.PermissionLogsRead,
				http.MethodHead: domain.PermissionLogsRead,
				http.MethodPost: domain.PermissionLogsRead,
			},
			disallowed: []string{http.MethodPut, http.MethodPatch, http.MethodDelete},
		},
		{
			name:       "saved query item",
			path:       "/api/v1/monitoring/logs/saved-queries/q-1",
			handlerKey: routeHandlerMonitoringSavedLogQueryItem,
			profile:    routeMiddlewareNormalJSON,
			allowed: map[string]string{
				http.MethodPut:    domain.PermissionLogsRead,
				http.MethodDelete: domain.PermissionLogsRead,
			},
			disallowed: []string{http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPatch},
		},
		{
			name:       "syslog settings",
			path:       "/api/v1/monitoring/syslog/settings",
			handlerKey: routeHandlerMonitoringSyslogSettings,
			profile:    routeMiddlewareNormalJSON,
			allowed: map[string]string{
				http.MethodGet:  domain.PermissionDatasourcesManage,
				http.MethodHead: domain.PermissionDatasourcesManage,
				http.MethodPut:  domain.PermissionDatasourcesManage,
			},
			disallowed: []string{http.MethodPost, http.MethodPatch, http.MethodDelete},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for method, wantPerm := range tt.allowed {
				spec, ok := apiRouteMetadata.match(method, tt.path)
				if !ok {
					t.Fatalf("route metadata did not match %s %s", method, tt.path)
				}
				if spec.handlerKey != tt.handlerKey || spec.middlewareProfile != tt.profile {
					t.Fatalf("%s %s = handler:%s profile:%v, want %s / %v", method, tt.path, spec.handlerKey, spec.middlewareProfile, tt.handlerKey, tt.profile)
				}
				if got := spec.methodPolicies[method]; len(got) != 1 || got[0] != wantPerm {
					t.Fatalf("%s %s permissions = %#v, want [%s]", method, tt.path, got, wantPerm)
				}
			}
			spec, ok := apiRouteMetadata.matchPath(tt.path)
			if !ok {
				t.Fatalf("route metadata did not match path %s", tt.path)
			}
			for _, method := range tt.disallowed {
				if spec.supportsMethod(method) {
					t.Fatalf("route %s unexpectedly allows disallowed method %s", spec.pattern, method)
				}
			}
		})
	}
}
func TestRouteMetadataMonitoringM3OrderingAndPolicies(t *testing.T) {
	if err := apiRouteMetadata.validate(); err != nil {
		t.Fatalf("apiRouteMetadata.validate() error = %v", err)
	}

	// Ensure /datasources/test and /datasources/{datasourceID}/test precede /datasources/{datasourceID}.
	indexByPattern := make(map[string]int, len(apiRouteSpecs))
	for i, spec := range apiRouteSpecs {
		indexByPattern[spec.pattern] = i
	}
	itemIdx := indexByPattern["/api/v1/monitoring/datasources/{datasourceID}"]
	if testIdx := indexByPattern["/api/v1/monitoring/datasources/test"]; testIdx >= itemIdx {
		t.Fatalf("/datasources/test index=%d must precede item index=%d", testIdx, itemIdx)
	}
	if itemTestIdx := indexByPattern["/api/v1/monitoring/datasources/{datasourceID}/test"]; itemTestIdx >= itemIdx {
		t.Fatalf("/datasources/{datasourceID}/test index=%d must precede item index=%d", itemTestIdx, itemIdx)
	}

	tests := []struct {
		name       string
		path       string
		handlerKey routeHandlerKey
		allowed    map[string][]string
		disallowed []string
	}{
		{
			name:       "datasources collection",
			path:       "/api/v1/monitoring/datasources",
			handlerKey: routeHandlerMonitoringDatasourcesCollection,
			allowed: map[string][]string{
				http.MethodGet:  {domain.PermissionMonitoringRead, domain.PermissionLogsRead, domain.PermissionDatasourcesManage},
				http.MethodHead: {domain.PermissionMonitoringRead, domain.PermissionLogsRead, domain.PermissionDatasourcesManage},
				http.MethodPost: {domain.PermissionDatasourcesManage},
			},
			disallowed: []string{http.MethodPut, http.MethodPatch, http.MethodDelete},
		},
		{
			name:       "datasources draft test",
			path:       "/api/v1/monitoring/datasources/test",
			handlerKey: routeHandlerMonitoringDatasourcesTest,
			allowed:    map[string][]string{http.MethodPost: {domain.PermissionDatasourcesManage}},
			disallowed: []string{http.MethodGet, http.MethodHead, http.MethodPut, http.MethodDelete},
		},
		{
			name:       "datasource item test",
			path:       "/api/v1/monitoring/datasources/ds-1/test",
			handlerKey: routeHandlerMonitoringDatasourcesItem,
			allowed:    map[string][]string{http.MethodPost: {domain.PermissionDatasourcesManage}},
			disallowed: []string{http.MethodGet, http.MethodHead, http.MethodPut, http.MethodDelete},
		},
		{
			name:       "datasource item",
			path:       "/api/v1/monitoring/datasources/ds-1",
			handlerKey: routeHandlerMonitoringDatasourcesItem,
			allowed: map[string][]string{
				http.MethodGet:    {domain.PermissionMonitoringRead, domain.PermissionLogsRead, domain.PermissionDatasourcesManage},
				http.MethodHead:   {domain.PermissionMonitoringRead, domain.PermissionLogsRead, domain.PermissionDatasourcesManage},
				http.MethodPut:    {domain.PermissionDatasourcesManage},
				http.MethodDelete: {domain.PermissionDatasourcesManage},
			},
			disallowed: []string{http.MethodPost, http.MethodPatch},
		},
		{
			name:       "query instant",
			path:       "/api/v1/monitoring/query/instant",
			handlerKey: routeHandlerMonitoringQueryInstant,
			allowed:    map[string][]string{http.MethodPost: {domain.PermissionMonitoringRead}},
			disallowed: []string{http.MethodGet, http.MethodPut, http.MethodDelete},
		},
		{
			name:       "query range",
			path:       "/api/v1/monitoring/query/range",
			handlerKey: routeHandlerMonitoringQueryRange,
			allowed:    map[string][]string{http.MethodPost: {domain.PermissionMonitoringRead}},
			disallowed: []string{http.MethodGet, http.MethodPut, http.MethodDelete},
		},
		{
			name:       "query labels",
			path:       "/api/v1/monitoring/query/labels",
			handlerKey: routeHandlerMonitoringQueryLabels,
			allowed:    map[string][]string{http.MethodPost: {domain.PermissionMonitoringRead, domain.PermissionLogsRead}},
			disallowed: []string{http.MethodGet, http.MethodPut, http.MethodDelete},
		},
		{
			name:       "query label values",
			path:       "/api/v1/monitoring/query/label-values",
			handlerKey: routeHandlerMonitoringQueryLabelValues,
			allowed:    map[string][]string{http.MethodPost: {domain.PermissionMonitoringRead, domain.PermissionLogsRead}},
			disallowed: []string{http.MethodGet, http.MethodPut, http.MethodDelete},
		},
		{
			name:       "query series",
			path:       "/api/v1/monitoring/query/series",
			handlerKey: routeHandlerMonitoringQuerySeries,
			allowed:    map[string][]string{http.MethodPost: {domain.PermissionMonitoringRead}},
			disallowed: []string{http.MethodGet, http.MethodPut, http.MethodDelete},
		},
		{
			name:       "query logs",
			path:       "/api/v1/monitoring/query/logs",
			handlerKey: routeHandlerMonitoringQueryLogs,
			allowed:    map[string][]string{http.MethodPost: {domain.PermissionLogsRead}},
			disallowed: []string{http.MethodGet, http.MethodPut, http.MethodDelete},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for method, wantPerms := range tt.allowed {
				spec, ok := apiRouteMetadata.match(method, tt.path)
				if !ok {
					t.Fatalf("route metadata did not match %s %s", method, tt.path)
				}
				if spec.handlerKey != tt.handlerKey || spec.middlewareProfile != routeMiddlewareNormalJSON {
					t.Fatalf("%s %s = handler:%s profile:%v, want %s / normalJSON", method, tt.path, spec.handlerKey, spec.middlewareProfile, tt.handlerKey)
				}
				got := spec.methodPolicies[method]
				if len(got) != len(wantPerms) {
					t.Fatalf("%s %s permissions = %#v, want %#v", method, tt.path, got, wantPerms)
				}
				for i := range wantPerms {
					if got[i] != wantPerms[i] {
						t.Fatalf("%s %s permissions = %#v, want %#v", method, tt.path, got, wantPerms)
					}
				}
			}
			spec, ok := apiRouteMetadata.matchPath(tt.path)
			if !ok {
				t.Fatalf("route metadata did not match path %s", tt.path)
			}
			for _, method := range tt.disallowed {
				if spec.supportsMethod(method) {
					t.Fatalf("route %s unexpectedly allows disallowed method %s", spec.pattern, method)
				}
			}
		})
	}
}
func TestRouteMetadataMonitoringM4OrderingAndPolicies(t *testing.T) {
	if err := apiRouteMetadata.validate(); err != nil {
		t.Fatalf("apiRouteMetadata.validate() error = %v", err)
	}

	// Ensure /dashboards/presets and /dashboards/{dashboardID}/clone precede /dashboards/{dashboardID}.
	indexByPattern := make(map[string]int, len(apiRouteSpecs))
	for i, spec := range apiRouteSpecs {
		indexByPattern[spec.pattern] = i
	}
	itemIdx := indexByPattern["/api/v1/monitoring/dashboards/{dashboardID}"]
	if presetsIdx := indexByPattern["/api/v1/monitoring/dashboards/presets"]; presetsIdx >= itemIdx {
		t.Fatalf("/dashboards/presets index=%d must precede item index=%d", presetsIdx, itemIdx)
	}
	if cloneIdx := indexByPattern["/api/v1/monitoring/dashboards/{dashboardID}/clone"]; cloneIdx >= itemIdx {
		t.Fatalf("/dashboards/{dashboardID}/clone index=%d must precede item index=%d", cloneIdx, itemIdx)
	}

	tests := []struct {
		name       string
		path       string
		handlerKey routeHandlerKey
		allowed    map[string][]string
		disallowed []string
	}{
		{
			name:       "dashboards collection",
			path:       "/api/v1/monitoring/dashboards",
			handlerKey: routeHandlerMonitoringDashboardsCollection,
			allowed: map[string][]string{
				http.MethodGet:  {domain.PermissionMonitoringRead},
				http.MethodHead: {domain.PermissionMonitoringRead},
				http.MethodPost: {domain.PermissionDashboardsWrite},
			},
			disallowed: []string{http.MethodPut, http.MethodPatch, http.MethodDelete},
		},
		{
			name:       "dashboards presets",
			path:       "/api/v1/monitoring/dashboards/presets",
			handlerKey: routeHandlerMonitoringDashboardsPresets,
			allowed: map[string][]string{
				http.MethodGet:  {domain.PermissionMonitoringRead},
				http.MethodHead: {domain.PermissionMonitoringRead},
			},
			disallowed: []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete},
		},
		{
			name:       "dashboard clone",
			path:       "/api/v1/monitoring/dashboards/dash-1/clone",
			handlerKey: routeHandlerMonitoringDashboardsItem,
			allowed:    map[string][]string{http.MethodPost: {domain.PermissionDashboardsWrite}},
			disallowed: []string{http.MethodGet, http.MethodHead, http.MethodPut, http.MethodPatch, http.MethodDelete},
		},
		{
			name:       "dashboard item",
			path:       "/api/v1/monitoring/dashboards/dash-1",
			handlerKey: routeHandlerMonitoringDashboardsItem,
			allowed: map[string][]string{
				http.MethodGet:    {domain.PermissionMonitoringRead},
				http.MethodHead:   {domain.PermissionMonitoringRead},
				http.MethodPut:    {domain.PermissionDashboardsWrite},
				http.MethodDelete: {domain.PermissionDashboardsWrite},
			},
			disallowed: []string{http.MethodPost, http.MethodPatch},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for method, wantPerms := range tt.allowed {
				spec, ok := apiRouteMetadata.match(method, tt.path)
				if !ok {
					t.Fatalf("route metadata did not match %s %s", method, tt.path)
				}
				if spec.handlerKey != tt.handlerKey || spec.middlewareProfile != routeMiddlewareNormalJSON {
					t.Fatalf("%s %s = handler:%s profile:%v, want %s / normalJSON", method, tt.path, spec.handlerKey, spec.middlewareProfile, tt.handlerKey)
				}
				got := spec.methodPolicies[method]
				if len(got) != len(wantPerms) {
					t.Fatalf("%s %s permissions = %#v, want %#v", method, tt.path, got, wantPerms)
				}
				for i := range wantPerms {
					if got[i] != wantPerms[i] {
						t.Fatalf("%s %s permissions = %#v, want %#v", method, tt.path, got, wantPerms)
					}
				}
			}
			spec, ok := apiRouteMetadata.matchPath(tt.path)
			if !ok {
				t.Fatalf("route metadata did not match path %s", tt.path)
			}
			for _, method := range tt.disallowed {
				if spec.supportsMethod(method) {
					t.Fatalf("route %s unexpectedly allows disallowed method %s", spec.pattern, method)
				}
			}
		})
	}
}
func TestRouteMetadataMonitoringM5OrderingAndPolicies(t *testing.T) {
	if err := apiRouteMetadata.validate(); err != nil {
		t.Fatalf("apiRouteMetadata.validate() error = %v", err)
	}

	indexByPattern := make(map[string]int, len(apiRouteSpecs))
	for i, spec := range apiRouteSpecs {
		indexByPattern[spec.pattern] = i
	}
	itemIdx := indexByPattern["/api/v1/monitoring/dashboards/{dashboardID}"]
	for _, specific := range []string{
		"/api/v1/monitoring/dashboards/import/preview",
		"/api/v1/monitoring/dashboards/import",
		"/api/v1/monitoring/dashboards/{dashboardID}/export",
	} {
		if idx, ok := indexByPattern[specific]; !ok || idx >= itemIdx {
			t.Fatalf("%s index=%d (present=%v) must precede item index=%d", specific, idx, ok, itemIdx)
		}
	}

	tests := []struct {
		name       string
		path       string
		handlerKey routeHandlerKey
		profile    routeMiddlewareProfile
		allowed    map[string][]string
		disallowed []string
	}{
		{
			name:       "dashboards import preview",
			path:       "/api/v1/monitoring/dashboards/import/preview",
			handlerKey: routeHandlerMonitoringDashboardsImportPreview,
			profile:    routeMiddlewareDashboardImportJSON,
			allowed:    map[string][]string{http.MethodPost: {domain.PermissionDashboardsWrite}},
			disallowed: []string{http.MethodGet, http.MethodHead, http.MethodPut, http.MethodPatch, http.MethodDelete},
		},
		{
			name:       "dashboards import",
			path:       "/api/v1/monitoring/dashboards/import",
			handlerKey: routeHandlerMonitoringDashboardsImport,
			profile:    routeMiddlewareDashboardImportJSON,
			allowed:    map[string][]string{http.MethodPost: {domain.PermissionDashboardsWrite}},
			disallowed: []string{http.MethodGet, http.MethodHead, http.MethodPut, http.MethodPatch, http.MethodDelete},
		},
		{
			name:       "dashboard export",
			path:       "/api/v1/monitoring/dashboards/dash-1/export",
			handlerKey: routeHandlerMonitoringDashboardsItem,
			profile:    routeMiddlewareNormalJSON,
			allowed: map[string][]string{
				http.MethodGet:  {domain.PermissionMonitoringRead},
				http.MethodHead: {domain.PermissionMonitoringRead},
			},
			disallowed: []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete},
		},
		{
			name:       "custom uid export item route not shadowed",
			path:       "/api/v1/monitoring/dashboards/export",
			handlerKey: routeHandlerMonitoringDashboardsItem,
			profile:    routeMiddlewareNormalJSON,
			allowed: map[string][]string{
				http.MethodGet:    {domain.PermissionMonitoringRead},
				http.MethodHead:   {domain.PermissionMonitoringRead},
				http.MethodPut:    {domain.PermissionDashboardsWrite},
				http.MethodDelete: {domain.PermissionDashboardsWrite},
			},
			disallowed: []string{http.MethodPost, http.MethodPatch},
		},
		{
			name:       "custom uid export sub-route export",
			path:       "/api/v1/monitoring/dashboards/export/export",
			handlerKey: routeHandlerMonitoringDashboardsItem,
			profile:    routeMiddlewareNormalJSON,
			allowed: map[string][]string{
				http.MethodGet:  {domain.PermissionMonitoringRead},
				http.MethodHead: {domain.PermissionMonitoringRead},
			},
			disallowed: []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for method, wantPerms := range tt.allowed {
				spec, ok := apiRouteMetadata.match(method, tt.path)
				if !ok {
					t.Fatalf("route metadata did not match %s %s", method, tt.path)
				}
				if spec.handlerKey != tt.handlerKey || spec.middlewareProfile != tt.profile {
					t.Fatalf("%s %s = handler:%s profile:%v, want %s / %v", method, tt.path, spec.handlerKey, spec.middlewareProfile, tt.handlerKey, tt.profile)
				}
				got := spec.methodPolicies[method]
				if len(got) != len(wantPerms) {
					t.Fatalf("%s %s permissions = %#v, want %#v", method, tt.path, got, wantPerms)
				}
				for i := range wantPerms {
					if got[i] != wantPerms[i] {
						t.Fatalf("%s %s permissions = %#v, want %#v", method, tt.path, got, wantPerms)
					}
				}
			}
			spec, ok := apiRouteMetadata.matchPath(tt.path)
			if !ok {
				t.Fatalf("route metadata did not match path %s", tt.path)
			}
			for _, method := range tt.disallowed {
				if spec.supportsMethod(method) {
					t.Fatalf("route %s unexpectedly allows disallowed method %s", spec.pattern, method)
				}
			}
		})
	}
}

func TestRouteMetadataMonitoringM6OrderingAndPolicies(t *testing.T) {
	if err := apiRouteMetadata.validate(); err != nil {
		t.Fatalf("apiRouteMetadata.validate() error = %v", err)
	}

	indexByPattern := make(map[string]int, len(apiRouteSpecs))
	for i, spec := range apiRouteSpecs {
		indexByPattern[spec.pattern] = i
	}
	ruleItemIdx := indexByPattern["/api/v1/monitoring/alerts/rules/{ruleID}"]
	for _, specific := range []string{
		"/api/v1/monitoring/alerts/rules/test",
		"/api/v1/monitoring/alerts/rules/{ruleID}/test",
	} {
		if idx, ok := indexByPattern[specific]; !ok || idx >= ruleItemIdx {
			t.Fatalf("%s index=%d (present=%v) must precede rule item index=%d", specific, idx, ok, ruleItemIdx)
		}
	}
	channelItemIdx := indexByPattern["/api/v1/monitoring/alerts/channels/{channelID}"]
	for _, specific := range []string{
		"/api/v1/monitoring/alerts/channels/test",
		"/api/v1/monitoring/alerts/channels/{channelID}/test",
	} {
		if idx, ok := indexByPattern[specific]; !ok || idx >= channelItemIdx {
			t.Fatalf("%s index=%d (present=%v) must precede channel item index=%d", specific, idx, ok, channelItemIdx)
		}
	}

	readAlertPerms := []string{domain.PermissionMonitoringRead, domain.PermissionAlertsManage, domain.PermissionDatasourcesManage}
	tests := []struct {
		name       string
		path       string
		handlerKey routeHandlerKey
		allowed    map[string][]string
		disallowed []string
	}{
		{
			name:       "alerts active",
			path:       "/api/v1/monitoring/alerts/active",
			handlerKey: routeHandlerMonitoringAlertsActive,
			allowed: map[string][]string{
				http.MethodGet:  readAlertPerms,
				http.MethodHead: readAlertPerms,
			},
			disallowed: []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete},
		},
		{
			name:       "alerts history",
			path:       "/api/v1/monitoring/alerts/history",
			handlerKey: routeHandlerMonitoringAlertsHistory,
			allowed: map[string][]string{
				http.MethodGet:  readAlertPerms,
				http.MethodHead: readAlertPerms,
			},
			disallowed: []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete},
		},
		{
			name:       "alert rules collection",
			path:       "/api/v1/monitoring/alerts/rules",
			handlerKey: routeHandlerMonitoringAlertRulesCollection,
			allowed: map[string][]string{
				http.MethodGet:  readAlertPerms,
				http.MethodHead: readAlertPerms,
				http.MethodPost: {domain.PermissionAlertsManage},
			},
			disallowed: []string{http.MethodPut, http.MethodPatch, http.MethodDelete},
		},
		{
			name:       "alert rules draft test",
			path:       "/api/v1/monitoring/alerts/rules/test",
			handlerKey: routeHandlerMonitoringAlertRulesTest,
			allowed:    map[string][]string{http.MethodPost: {domain.PermissionAlertsManage}},
			disallowed: []string{http.MethodGet, http.MethodHead, http.MethodPut, http.MethodPatch, http.MethodDelete},
		},
		{
			name:       "alert rule item test",
			path:       "/api/v1/monitoring/alerts/rules/r-1/test",
			handlerKey: routeHandlerMonitoringAlertRuleItem,
			allowed:    map[string][]string{http.MethodPost: {domain.PermissionAlertsManage}},
			disallowed: []string{http.MethodGet, http.MethodHead, http.MethodPut, http.MethodPatch, http.MethodDelete},
		},
		{
			name:       "alert rule item",
			path:       "/api/v1/monitoring/alerts/rules/r-1",
			handlerKey: routeHandlerMonitoringAlertRuleItem,
			allowed: map[string][]string{
				http.MethodGet:    readAlertPerms,
				http.MethodHead:   readAlertPerms,
				http.MethodPut:    {domain.PermissionAlertsManage},
				http.MethodDelete: {domain.PermissionAlertsManage},
			},
			disallowed: []string{http.MethodPost, http.MethodPatch},
		},
		{
			name:       "alert silences collection",
			path:       "/api/v1/monitoring/alerts/silences",
			handlerKey: routeHandlerMonitoringAlertSilencesCollection,
			allowed: map[string][]string{
				http.MethodGet:  readAlertPerms,
				http.MethodHead: readAlertPerms,
				http.MethodPost: {domain.PermissionAlertsManage},
			},
			disallowed: []string{http.MethodPut, http.MethodPatch, http.MethodDelete},
		},
		{
			name:       "alert silence item",
			path:       "/api/v1/monitoring/alerts/silences/s-1",
			handlerKey: routeHandlerMonitoringAlertSilenceItem,
			allowed:    map[string][]string{http.MethodDelete: {domain.PermissionAlertsManage}},
			disallowed: []string{http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch},
		},
		{
			name:       "alert channels collection",
			path:       "/api/v1/monitoring/alerts/channels",
			handlerKey: routeHandlerMonitoringAlertChannelsCollection,
			allowed: map[string][]string{
				http.MethodGet:  {domain.PermissionDatasourcesManage, domain.PermissionAlertsManage},
				http.MethodHead: {domain.PermissionDatasourcesManage, domain.PermissionAlertsManage},
				http.MethodPost: {domain.PermissionDatasourcesManage},
			},
			disallowed: []string{http.MethodPut, http.MethodPatch, http.MethodDelete},
		},
		{
			name:       "alert channels draft test",
			path:       "/api/v1/monitoring/alerts/channels/test",
			handlerKey: routeHandlerMonitoringAlertChannelsTest,
			allowed:    map[string][]string{http.MethodPost: {domain.PermissionDatasourcesManage}},
			disallowed: []string{http.MethodGet, http.MethodHead, http.MethodPut, http.MethodPatch, http.MethodDelete},
		},
		{
			name:       "alert channel item test",
			path:       "/api/v1/monitoring/alerts/channels/c-1/test",
			handlerKey: routeHandlerMonitoringAlertChannelItem,
			allowed:    map[string][]string{http.MethodPost: {domain.PermissionDatasourcesManage}},
			disallowed: []string{http.MethodGet, http.MethodHead, http.MethodPut, http.MethodPatch, http.MethodDelete},
		},
		{
			name:       "alert channel item",
			path:       "/api/v1/monitoring/alerts/channels/c-1",
			handlerKey: routeHandlerMonitoringAlertChannelItem,
			allowed: map[string][]string{
				http.MethodGet:    {domain.PermissionDatasourcesManage},
				http.MethodHead:   {domain.PermissionDatasourcesManage},
				http.MethodPut:    {domain.PermissionDatasourcesManage},
				http.MethodDelete: {domain.PermissionDatasourcesManage},
			},
			disallowed: []string{http.MethodPost, http.MethodPatch},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for method, wantPerms := range tt.allowed {
				spec, ok := apiRouteMetadata.match(method, tt.path)
				if !ok {
					t.Fatalf("route metadata did not match %s %s", method, tt.path)
				}
				if spec.handlerKey != tt.handlerKey || spec.middlewareProfile != routeMiddlewareNormalJSON {
					t.Fatalf("%s %s = handler:%s profile:%v, want %s / normalJSON", method, tt.path, spec.handlerKey, spec.middlewareProfile, tt.handlerKey)
				}
				got := spec.methodPolicies[method]
				if len(got) != len(wantPerms) {
					t.Fatalf("%s %s permissions = %#v, want %#v", method, tt.path, got, wantPerms)
				}
				for i := range wantPerms {
					if got[i] != wantPerms[i] {
						t.Fatalf("%s %s permissions = %#v, want %#v", method, tt.path, got, wantPerms)
					}
				}
			}
			spec, ok := apiRouteMetadata.matchPath(tt.path)
			if !ok {
				t.Fatalf("route metadata did not match path %s", tt.path)
			}
			for _, method := range tt.disallowed {
				if spec.supportsMethod(method) {
					t.Fatalf("route %s unexpectedly allows disallowed method %s", spec.pattern, method)
				}
			}
		})
	}
}
