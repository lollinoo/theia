package api

// This file defines router API routing, middleware, and permission policy behavior.

import (
	"database/sql"
	"net/http"
	"strings"

	"github.com/google/uuid"
	"github.com/lollinoo/theia/internal/domain"
	"github.com/lollinoo/theia/internal/monitoringquery"
	"github.com/lollinoo/theia/internal/repository/postgres"
	"github.com/lollinoo/theia/internal/service"
	"github.com/lollinoo/theia/internal/vendor"
	"github.com/lollinoo/theia/internal/ws"
)

// routerOptions collects optional services that alter middleware or route behavior.
type routerOptions struct {
	security                SecurityConfig
	auth                    authProvider
	bridgeService           *service.BridgeService
	deviceImport            deviceImportProvider
	deviceImportTopology    deviceImportTopologyProvider
	auditLogs               domain.AuditLogRepository
	bulkDownloadLeases      domain.BulkOperationLeaseRepository
	runtimeEnvironment      string
	monitoringLogsClient     MonitoringLogsClient
	monitoringDashboardRepo  domain.MonitoringDashboardRepository
	monitoringDatasourceRepo domain.MonitoringDatasourceRepository
	monitoringQueryService   *monitoringquery.Service
	monitoringAlerts         MonitoringAlertsRouterDeps
	savedLogQueryRepo        SavedLogQueryRepository
	syslogRuntimeInfo       SyslogRuntimeInfo
	onSyslogSettingsUpdated func(domain.SyslogRuntimeSettings)
	shutdownSignal          <-chan struct{}
}

// WithDeviceImportTopologyCoordinator configures resumable Bootstrap-Once controls.
func WithDeviceImportTopologyCoordinator(coordinator *service.DeviceImportTopologyCoordinator) RouterOption {
	return func(options *routerOptions) {
		options.deviceImportTopology = coordinator
	}
}

// RouterOption customizes router middleware behavior.
type RouterOption func(*routerOptions)

// WithBulkDownloadLeases supplies a lease repository backed by an isolated pool.
func WithBulkDownloadLeases(repo domain.BulkOperationLeaseRepository) RouterOption {
	return func(options *routerOptions) { options.bulkDownloadLeases = repo }
}

// WithSecurity configures operator authentication and browser origin policy.
func WithSecurity(config SecurityConfig) RouterOption {
	return func(options *routerOptions) {
		options.security = config
	}
}

// WithAuthService configures password-session authentication and RBAC.
func WithAuthService(authService *service.AuthService) RouterOption {
	return func(options *routerOptions) {
		options.auth = authService
	}
}

// WithBridgeService configures bridge launch and connector endpoints.
func WithBridgeService(bridgeService *service.BridgeService) RouterOption {
	return func(options *routerOptions) {
		options.bridgeService = bridgeService
	}
}

// WithDeviceImportService configures the Admin Area one-time node import endpoints.
func WithDeviceImportService(importer *service.DeviceImportService) RouterOption {
	return func(options *routerOptions) {
		options.deviceImport = importer
	}
}

// WithAuditLogRepository configures audit logging for backup routes.
func WithAuditLogRepository(auditLogs domain.AuditLogRepository) RouterOption {
	return func(options *routerOptions) {
		options.auditLogs = auditLogs
	}
}

// WithRuntimeEnvironment exposes the configured deployment environment to runtime endpoints.
func WithRuntimeEnvironment(environment string) RouterOption {
	return func(options *routerOptions) {
		options.runtimeEnvironment = environment
	}
}

// WithMonitoringLogsClient configures the VictoriaLogs query and live tail client.
func WithMonitoringLogsClient(client MonitoringLogsClient) RouterOption {
	return func(options *routerOptions) {
		options.monitoringLogsClient = client
	}
}

// WithMonitoringDashboardRepository configures persistence for monitoring dashboards.
func WithMonitoringDashboardRepository(repo domain.MonitoringDashboardRepository) RouterOption {
	return func(options *routerOptions) {
		options.monitoringDashboardRepo = repo
	}
}

// WithMonitoringDatasourceRepository configures persistence for monitoring datasources.
func WithMonitoringDatasourceRepository(repo domain.MonitoringDatasourceRepository) RouterOption {
	return func(options *routerOptions) {
		options.monitoringDatasourceRepo = repo
	}
}

// WithMonitoringQueryService configures the unified monitoring query proxy and connection tester.
func WithMonitoringQueryService(svc *monitoringquery.Service) RouterOption {
	return func(options *routerOptions) {
		options.monitoringQueryService = svc
	}
}

// WithMonitoringAlerts configures native alerting repositories, evaluator, notifier, and realtime hooks.
func WithMonitoringAlerts(deps MonitoringAlertsRouterDeps) RouterOption {
	return func(options *routerOptions) {
		options.monitoringAlerts = deps
	}
}

// WithSavedLogQueryRepository configures persistence for Log Explorer saved queries.
func WithSavedLogQueryRepository(repo SavedLogQueryRepository) RouterOption {
	return func(options *routerOptions) {
		options.savedLogQueryRepo = repo
	}
}

// WithSyslogSettingsRuntime configures read-only syslog runtime metadata and the live-reload callback.
func WithSyslogSettingsRuntime(info SyslogRuntimeInfo, onUpdated func(domain.SyslogRuntimeSettings)) RouterOption {
	return func(options *routerOptions) {
		options.syslogRuntimeInfo = info
		options.onSyslogSettingsUpdated = onUpdated
	}
}

// WithShutdownSignal supplies a channel closed on server shutdown so SSE streams terminate immediately.
func WithShutdownSignal(shutdownCh <-chan struct{}) RouterOption {
	return func(options *routerOptions) {
		options.shutdownSignal = shutdownCh
	}
}

// withAuthProvider injects a test auth provider without requiring the concrete service.
func withAuthProvider(auth authProvider) RouterOption {
	return func(options *routerOptions) {
		options.auth = auth
	}
}

// withDeviceImportProvider injects the narrow import seam for HTTP tests.
func withDeviceImportProvider(importer deviceImportProvider) RouterOption {
	return func(options *routerOptions) {
		options.deviceImport = importer
	}
}

// withDeviceImportTopologyProvider injects the narrow topology-run seam for HTTP tests.
func withDeviceImportTopologyProvider(topology deviceImportTopologyProvider) RouterOption {
	return func(options *routerOptions) {
		options.deviceImportTopology = topology
	}
}

// NewRouter creates the HTTP handler with all /api/v1/ routes registered.
// Route metadata remains the source of truth for auth, middleware, and permissions;
// the returned handler only selects public, special-profile, or normal middleware.
func NewRouter(
	db *sql.DB,
	deviceService *service.DeviceService,
	linkRepo domain.LinkRepository,
	positionRepo domain.PositionRepository,
	canvasMapRepo domain.CanvasMapRepository,
	canvasMapPositionRepo domain.CanvasMapPositionRepository,
	settingsRepo domain.AtomicSettingsRepository,
	snmpProfileRepo domain.SNMPProfileRepository,
	credentialProfileRepo *postgres.CredentialProfileRepo,
	areaRepo domain.AreaRepository,
	backupService *service.BackupService,
	vendorRegistry *vendor.Registry,
	vendorConfigRepo domain.VendorConfigRepository,
	poller statusProvider,
	instanceBackupService *service.InstanceBackupService,
	restoreRestarter func(),
	bridgeBinariesDir string,
	runtimeStateFunc ws.RuntimeOverviewStateFunc,
	wsHandler *ws.Handler,
	opts ...RouterOption,
) http.Handler {
	routerOpts := routerOptions{}
	for _, opt := range opts {
		if opt != nil {
			opt(&routerOpts)
		}
	}
	var canvasMapLinkRouteRepo domain.CanvasMapLinkRouteRepository
	if db != nil {
		canvasMapLinkRouteRepo = postgres.NewCanvasMapLinkRouteRepo(db)
	}
	deps := routerDependencies{
		db:                     db,
		deviceService:          deviceService,
		linkRepo:               linkRepo,
		positionRepo:           positionRepo,
		canvasMapRepo:          canvasMapRepo,
		canvasMapPositionRepo:  canvasMapPositionRepo,
		canvasMapLinkRouteRepo: canvasMapLinkRouteRepo,
		settingsRepo:           settingsRepo,
		snmpProfileRepo:        snmpProfileRepo,
		credentialProfileRepo:  credentialProfileRepo,
		areaRepo:               areaRepo,
		backupService:          backupService,
		vendorRegistry:         vendorRegistry,
		vendorConfigRepo:       vendorConfigRepo,
		poller:                 poller,
		instanceBackupService:  instanceBackupService,
		restoreRestarter:       restoreRestarter,
		bridgeBinariesDir:      bridgeBinariesDir,
		runtimeStateFunc:       runtimeStateFunc,
		wsHandler:              wsHandler,
	}

	mux := http.NewServeMux()
	routeHandlers := buildRouteHandlers(deps, routerOpts)
	if err := registerAPIRouteHandlers(mux, apiRouteSpecs, routeHandlers); err != nil {
		panic(err)
	}
	middleware := buildRouterMiddlewareSet(mux, deps, routeHandlers, routerOpts)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if spec, ok := apiRouteMetadata.matchPath(r.URL.Path); ok && spec.authMode == routeAuthPublic {
			if middleware.servePublicRoute(w, r, spec) {
				return
			}
		}

		if spec, ok := apiRouteMetadata.matchPath(r.URL.Path); ok && spec.middlewareProfile == routeMiddlewareSSEStream {
			if middleware.serveRouteProfile(w, r, spec, deps, routerOpts) {
				return
			}
		}

		if spec, ok := apiRouteMetadata.match(r.Method, r.URL.Path); ok {
			if middleware.serveRouteProfile(w, r, spec, deps, routerOpts) {
				return
			}
		}

		middleware.normal.ServeHTTP(w, r)
	})
}

// isAuthRoute identifies public auth routes that bypass protected RBAC middleware.
func isAuthRoute(path string) bool {
	return apiRouteMetadata.isPublicAuthPath(path)
}

// parseCanvasMapRoute extracts the map ID and action suffix from saved-map routes.
func parseCanvasMapRoute(path string) (uuid.UUID, string, bool) {
	const prefix = "/api/v1/canvas/maps/"
	suffix, ok := strings.CutPrefix(path, prefix)
	if !ok || suffix == "" {
		return uuid.Nil, "", false
	}

	parts := strings.Split(suffix, "/")
	if len(parts) == 0 || parts[0] == "" {
		return uuid.Nil, "", false
	}
	mapID, err := uuid.Parse(parts[0])
	if err != nil {
		return uuid.Nil, "", false
	}
	action := strings.Join(parts[1:], "/")
	if strings.Contains(action, "//") {
		return uuid.Nil, "", false
	}
	return mapID, action, true
}

// isWinboxCredentialsRevealPath matches the explicit credential reveal endpoint shape.
func isWinboxCredentialsRevealPath(path string) bool {
	const prefix = "/api/v1/devices/"
	suffix, ok := strings.CutPrefix(path, prefix)
	if !ok {
		return false
	}
	parts := strings.Split(suffix, "/")
	return len(parts) == 3 &&
		parts[0] != "" &&
		parts[1] == "winbox-credentials" &&
		parts[2] == "reveal"
}
