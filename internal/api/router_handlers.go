package api

// This file defines router handlers API routing, middleware, and permission policy behavior.

import (
	"net/http"
	"strings"

	"github.com/lollinoo/theia/internal/repository/postgres"
)

// buildRouteHandlers wires route metadata keys to their dispatch handlers.
func buildRouteHandlers(deps routerDependencies, routerOpts routerOptions) map[routeHandlerKey]http.Handler {
	authHandler := NewAuthHandler(routerOpts.auth)
	adminAuth, _ := routerOpts.auth.(adminProvider)
	adminHandler := NewAdminHandler(adminAuth)

	deviceHandler := NewDeviceHandler(
		deps.deviceService,
		deps.credentialProfileRepo,
		deps.vendorRegistry,
		WithPrimaryCanvasMapMembership(deps.canvasMapRepo, deps.areaRepo, deps.linkRepo),
	)
	deviceImportHandler := NewDeviceImportHandler(routerOpts.deviceImport, routerOpts.auth)
	deviceImportTopologyHandler := NewDeviceImportTopologyHandler(routerOpts.deviceImportTopology, routerOpts.auth)
	linkHandler := NewLinkHandler(deps.linkRepo, deps.deviceService)
	positionHandler := NewPositionHandler(deps.positionRepo, deps.canvasMapRepo, deps.canvasMapPositionRepo)
	canvasTopologyHandler := NewCanvasTopologyHandler(
		deps.deviceService,
		deps.linkRepo,
		deps.positionRepo,
		deps.areaRepo,
		deps.vendorRegistry,
		deps.runtimeStateFunc,
	)
	canvasMapHandler := NewCanvasMapHandler(
		deps.canvasMapRepo,
		deps.canvasMapPositionRepo,
		deps.positionRepo,
		canvasTopologyHandler,
		deps.deviceService,
		deps.linkRepo,
		deps.canvasMapLinkRouteRepo,
		deps.areaRepo,
		deps.runtimeStateFunc,
	)
	runtimeOverviewHandler := NewRuntimeOverviewHandler(deps.runtimeStateFunc)
	settingsHandler := NewSettingsHandler(deps.settingsRepo)
	grafanaDashboardHandler := NewGrafanaDashboardHandler(deps.settingsRepo)
	snmpProfileHandler := NewSNMPProfileHandler(deps.snmpProfileRepo)
	areaHandler := NewAreaHandler(deps.areaRepo)
	backupHandlerOptions := []BackupHandlerOption{WithBackupAuditLogs(routerOpts.auditLogs)}
	if routerOpts.bulkDownloadLeases != nil {
		backupHandlerOptions = append(backupHandlerOptions, WithBulkDownloadLeaseRepository(routerOpts.bulkDownloadLeases))
	} else if deps.db != nil {
		bulkOperationLeaseRepo := postgres.NewBulkOperationLeaseRepo(deps.db)
		backupHandlerOptions = append(backupHandlerOptions, WithBulkDownloadLeaseRepository(bulkOperationLeaseRepo))
	}
	backupHandler := NewBackupHandler(deps.backupService, deps.settingsRepo, backupHandlerOptions...)
	credentialProfileHandler := NewCredentialProfileHandler(deps.backupService, deps.credentialProfileRepo)
	deviceCredHandler := NewDeviceCredentialProfileHandler(deps.backupService, deps.credentialProfileRepo)
	vendorHandler := NewVendorHandler(deps.vendorRegistry, deps.vendorConfigRepo)
	healthHandler := NewHealthHandler(deps.db, deps.poller, routerOpts.runtimeEnvironment)
	prometheusHandler := NewPrometheusHandler(deps.settingsRepo)
	instanceBackupHandler := NewInstanceBackupHandlerWithRestarter(deps.instanceBackupService, deps.restoreRestarter)
	bridgeHandler := NewBridgeHandlerWithService(deps.bridgeBinariesDir, routerOpts.bridgeService)
	userSettingsHandler := NewUserSettingsHandler(routerOpts.bridgeService, deps.bridgeBinariesDir)
	savedLogQueryRepo := routerOpts.savedLogQueryRepo
	if savedLogQueryRepo == nil && deps.db != nil {
		savedLogQueryRepo = postgres.NewSavedLogQueryRepo(deps.db)
	}
	monitoringLogsHandler := NewMonitoringLogsHandler(
		routerOpts.monitoringLogsClient,
		savedLogQueryRepo,
		deps.deviceService,
		deps.canvasMapRepo,
		routerOpts.shutdownSignal,
	)
	monitoringLogsHandler.SetQueryService(routerOpts.monitoringQueryService)
	monitoringDashboardRepo := routerOpts.monitoringDashboardRepo
	if monitoringDashboardRepo == nil && deps.db != nil {
		monitoringDashboardRepo = postgres.NewMonitoringDashboardRepo(deps.db)
	}
	monitoringDashboardsHandler := NewMonitoringDashboardsHandler(
		monitoringDashboardRepo,
		routerOpts.auditLogs,
	)
	monitoringDatasourcesHandler := NewMonitoringDatasourcesHandler(
		routerOpts.monitoringDatasourceRepo,
		routerOpts.monitoringQueryService,
		deps.settingsRepo,
		routerOpts.auditLogs,
	)
	monitoringQueryHandler := NewMonitoringQueryHandler(
		routerOpts.monitoringQueryService,
		routerOpts.monitoringDatasourceRepo,
	)
	monitoringSyslogSettingsHandler := NewMonitoringSyslogSettingsHandler(
		deps.settingsRepo,
		routerOpts.auditLogs,
		routerOpts.syslogRuntimeInfo,
		routerOpts.onSyslogSettingsUpdated,
	)
	monitoringAlertsHandler := NewMonitoringAlertsHandler(
		routerOpts.monitoringAlerts,
		routerOpts.auditLogs,
	)

	webSocketHandler := http.NotFoundHandler()
	if deps.wsHandler != nil {
		webSocketHandler = deps.wsHandler
	}
	return map[routeHandlerKey]http.Handler{
		routeHandlerAdmin:                adminHandler,
		routeHandlerAuth:                 authHandler,
		routeHandlerDeviceImport:         deviceImportHandler,
		routeHandlerDeviceImportTopology: deviceImportTopologyHandler,
		routeHandlerTopologyCanvas: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet {
				writeError(w, http.StatusMethodNotAllowed, "method not allowed")
				return
			}
			canvasTopologyHandler.HandleGet(w, r)
		}),
		routeHandlerCanvas: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet {
				writeError(w, http.StatusMethodNotAllowed, "method not allowed")
				return
			}
			canvasTopologyHandler.HandleGetCanvas(w, r)
		}),
		routeHandlerRuntimeOverview: http.HandlerFunc(runtimeOverviewHandler.Handle),
		routeHandlerCanvasMapCollection: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.Method {
			case http.MethodGet:
				canvasMapHandler.HandleList(w, r)
			case http.MethodPost:
				canvasMapHandler.HandleCreate(w, r)
			default:
				writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			}
		}),
		routeHandlerCanvasMapItem: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, action, ok := parseCanvasMapRoute(r.URL.Path)
			if !ok {
				writeError(w, http.StatusNotFound, "not found")
				return
			}
			switch action {
			case "":
				switch r.Method {
				case http.MethodGet:
					canvasMapHandler.HandleGet(w, r)
				case http.MethodPatch:
					canvasMapHandler.HandlePatch(w, r)
				case http.MethodDelete:
					canvasMapHandler.HandleDelete(w, r)
				default:
					writeError(w, http.StatusMethodNotAllowed, "method not allowed")
				}
			case "duplicate":
				if r.Method != http.MethodPost {
					writeError(w, http.StatusMethodNotAllowed, "method not allowed")
					return
				}
				canvasMapHandler.HandleDuplicate(w, r)
			case "primary":
				if r.Method != http.MethodPost {
					writeError(w, http.StatusMethodNotAllowed, "method not allowed")
					return
				}
				canvasMapHandler.HandleSetPrimary(w, r)
			case "topology":
				if r.Method != http.MethodGet {
					writeError(w, http.StatusMethodNotAllowed, "method not allowed")
					return
				}
				canvasMapHandler.HandleTopology(w, r)
			case "bootstrap":
				if r.Method != http.MethodGet {
					writeError(w, http.StatusMethodNotAllowed, "method not allowed")
					return
				}
				canvasMapHandler.HandleBootstrap(w, r)
			case "positions":
				switch r.Method {
				case http.MethodGet:
					canvasMapHandler.HandleListPositions(w, r)
				case http.MethodPut:
					canvasMapHandler.HandleSavePositions(w, r)
				default:
					writeError(w, http.StatusMethodNotAllowed, "method not allowed")
				}
			case "device-areas":
				if r.Method != http.MethodPut {
					writeError(w, http.StatusMethodNotAllowed, "method not allowed")
					return
				}
				canvasMapHandler.HandleUpdateDeviceAreas(w, r)
			case "areas":
				switch r.Method {
				case http.MethodGet:
					canvasMapHandler.HandleListAreas(w, r)
				case http.MethodPost:
					canvasMapHandler.HandleCreateArea(w, r)
				default:
					writeError(w, http.StatusMethodNotAllowed, "method not allowed")
				}
			default:
				if strings.HasPrefix(action, "link-routes/") {
					switch r.Method {
					case http.MethodPut:
						canvasMapHandler.HandleSaveLinkRoute(w, r)
					case http.MethodDelete:
						canvasMapHandler.HandleDeleteLinkRoute(w, r)
					default:
						writeError(w, http.StatusMethodNotAllowed, "method not allowed")
					}
					return
				}
				if strings.HasPrefix(action, "areas/") {
					switch r.Method {
					case http.MethodPut:
						canvasMapHandler.HandleUpdateArea(w, r)
					case http.MethodDelete:
						canvasMapHandler.HandleDeleteArea(w, r)
					default:
						writeError(w, http.StatusMethodNotAllowed, "method not allowed")
					}
					return
				}
				if strings.HasPrefix(action, "devices/") {
					switch r.Method {
					case http.MethodDelete:
						canvasMapHandler.HandleRemoveDevice(w, r)
					case http.MethodPatch:
						canvasMapHandler.HandlePatchDevice(w, r)
					case http.MethodPost:
						canvasMapHandler.HandleAddDevice(w, r)
					default:
						writeError(w, http.StatusMethodNotAllowed, "method not allowed")
					}
					return
				}
				writeError(w, http.StatusNotFound, "not found")
			}
		}),
		routeHandlerDeviceCollection: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.Method {
			case http.MethodPost:
				deviceHandler.HandleCreate(w, r)
			case http.MethodGet:
				deviceHandler.HandleList(w, r)
			default:
				writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			}
		}),
		routeHandlerDeviceBatch: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPost {
				writeError(w, http.StatusMethodNotAllowed, "method not allowed")
				return
			}
			deviceHandler.HandleBatchAdd(w, r)
		}),
		routeHandlerDeviceOrphans: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet {
				writeError(w, http.StatusMethodNotAllowed, "method not allowed")
				return
			}
			deviceHandler.HandleListOrphans(w, r)
		}),
		routeHandlerDeviceItem: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, "/interfaces") && r.Method == http.MethodGet {
				linkHandler.HandleGetInterfaces(w, r)
				return
			}
			if len(r.URL.Path) > len("/api/v1/devices/") {
				pathSuffix := r.URL.Path[len("/api/v1/devices/"):]
				if strings.Contains(pathSuffix, "/probe") && r.Method == http.MethodPost {
					deviceHandler.HandleProbe(w, r)
					return
				}
			}
			if strings.HasSuffix(r.URL.Path, "/snmp-test") && r.Method == http.MethodPost {
				deviceHandler.HandleTestSNMP(w, r)
				return
			}
			if strings.HasSuffix(r.URL.Path, "/topology-discovery") && r.Method == http.MethodPost {
				deviceHandler.HandleRunTopologyDiscovery(w, r)
				return
			}
			if strings.HasSuffix(r.URL.Path, "/addresses/reachability") && r.Method == http.MethodPost {
				deviceHandler.HandleAddressReachability(w, r)
				return
			}
			if strings.HasSuffix(r.URL.Path, "/ssh-credentials/test") && r.Method == http.MethodPost {
				backupHandler.HandleTestSSH(w, r)
				return
			}
			if strings.HasSuffix(r.URL.Path, "/ssh-host-key/reset") && r.Method == http.MethodPost {
				backupHandler.HandleResetSSHHostKey(w, r)
				return
			}
			if strings.HasSuffix(r.URL.Path, "/backups/latest") && r.Method == http.MethodGet {
				backupHandler.HandleGetLatestBackup(w, r)
				return
			}
			if strings.HasSuffix(r.URL.Path, "/backups") {
				switch r.Method {
				case http.MethodGet:
					backupHandler.HandleListBackups(w, r)
				case http.MethodPost:
					backupHandler.HandleTriggerBackup(w, r)
				default:
					writeError(w, http.StatusMethodNotAllowed, "method not allowed")
				}
				return
			}
			if strings.HasSuffix(r.URL.Path, "/credential-profiles") {
				switch r.Method {
				case http.MethodGet:
					deviceCredHandler.HandleListAssignments(w, r)
				case http.MethodPost:
					deviceCredHandler.HandleAssign(w, r)
				default:
					writeError(w, http.StatusMethodNotAllowed, "method not allowed")
				}
				return
			}
			if strings.Contains(r.URL.Path, "/credential-profiles/") && r.Method == http.MethodDelete {
				deviceCredHandler.HandleUnassign(w, r)
				return
			}
			if strings.HasSuffix(r.URL.Path, "/winbox-profile") {
				switch r.Method {
				case http.MethodPut:
					deviceCredHandler.HandleSetWinbox(w, r)
				case http.MethodDelete:
					deviceCredHandler.HandleClearWinbox(w, r)
				default:
					writeError(w, http.StatusMethodNotAllowed, "method not allowed")
				}
				return
			}
			if isWinboxCredentialsRevealPath(r.URL.Path) {
				deviceCredHandler.HandleRevealWinboxCredentials(w, r)
				return
			}
			if strings.HasSuffix(r.URL.Path, "/winbox-credentials") && r.Method == http.MethodGet {
				deviceCredHandler.HandleGetWinboxCredentials(w, r)
				return
			}
			switch r.Method {
			case http.MethodGet:
				deviceHandler.HandleGet(w, r)
			case http.MethodPut:
				deviceHandler.HandleUpdate(w, r)
			case http.MethodDelete:
				deviceHandler.HandleDelete(w, r)
			default:
				writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			}
		}),
		routeHandlerLinkCollection: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.Method {
			case http.MethodGet:
				linkHandler.HandleList(w, r)
			case http.MethodPost:
				linkHandler.HandleCreate(w, r)
			default:
				writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			}
		}),
		routeHandlerLinkItem: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.Method {
			case http.MethodPut:
				linkHandler.HandleUpdate(w, r)
			case http.MethodDelete:
				linkHandler.HandleDelete(w, r)
			default:
				writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			}
		}),
		routeHandlerPositionCollection: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.Method {
			case http.MethodGet:
				positionHandler.HandleList(w, r)
			case http.MethodPut:
				positionHandler.HandleSaveAll(w, r)
			default:
				writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			}
		}),
		routeHandlerSettingsCollection: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet {
				writeError(w, http.StatusMethodNotAllowed, "method not allowed")
				return
			}
			settingsHandler.HandleGetAll(w, r)
		}),
		routeHandlerSettingsMe:                 http.HandlerFunc(userSettingsHandler.HandleMe),
		routeHandlerSettingsBridge:             http.HandlerFunc(userSettingsHandler.HandleBridge),
		routeHandlerSettingsBridgeSecret:       http.HandlerFunc(userSettingsHandler.HandleBridgeSecret),
		routeHandlerSettingsBridgeSecretRevoke: http.HandlerFunc(userSettingsHandler.HandleBridgeSecretRevoke),
		routeHandlerSettingsBridgeConnector:    http.HandlerFunc(userSettingsHandler.HandleConnectorConfig),
		routeHandlerSettingsBridgeDownload:     http.HandlerFunc(userSettingsHandler.HandleConnectorDownload),
		routeHandlerSettingsItem: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.Method {
			case http.MethodGet:
				settingsHandler.HandleGet(w, r)
			case http.MethodPut:
				settingsHandler.HandleUpdate(w, r)
			default:
				writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			}
		}),
		routeHandlerGrafanaProfileCollection: http.HandlerFunc(grafanaDashboardHandler.HandleProfiles),
		routeHandlerGrafanaProfileItem:       http.HandlerFunc(grafanaDashboardHandler.HandleProfile),
		routeHandlerGrafanaDeviceOverride:    http.HandlerFunc(grafanaDashboardHandler.HandleDeviceOverride),
		routeHandlerSNMPProfileCollection: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.Method {
			case http.MethodGet:
				snmpProfileHandler.HandleList(w, r)
			case http.MethodPost:
				snmpProfileHandler.HandleCreate(w, r)
			default:
				writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			}
		}),
		routeHandlerSNMPProfileItem: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, "/reveal") {
				snmpProfileHandler.HandleReveal(w, r)
				return
			}
			switch r.Method {
			case http.MethodGet:
				snmpProfileHandler.HandleGet(w, r)
			case http.MethodPut:
				snmpProfileHandler.HandleUpdate(w, r)
			case http.MethodDelete:
				snmpProfileHandler.HandleDelete(w, r)
			default:
				writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			}
		}),
		routeHandlerAreaCollection: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.Method {
			case http.MethodGet:
				areaHandler.HandleList(w, r)
			case http.MethodPost:
				areaHandler.HandleCreate(w, r)
			default:
				writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			}
		}),
		routeHandlerAreaItem: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.Method {
			case http.MethodGet:
				areaHandler.HandleGet(w, r)
			case http.MethodPut:
				areaHandler.HandleUpdate(w, r)
			case http.MethodDelete:
				areaHandler.HandleDelete(w, r)
			default:
				writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			}
		}),
		routeHandlerCredentialProfileCollection: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.Method {
			case http.MethodGet:
				credentialProfileHandler.HandleList(w, r)
			case http.MethodPost:
				credentialProfileHandler.HandleCreate(w, r)
			default:
				writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			}
		}),
		routeHandlerCredentialProfileItem: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, "/test") && r.Method == http.MethodPost {
				credentialProfileHandler.HandleTest(w, r)
				return
			}
			switch r.Method {
			case http.MethodGet:
				credentialProfileHandler.HandleGet(w, r)
			case http.MethodPut:
				credentialProfileHandler.HandleUpdate(w, r)
			case http.MethodDelete:
				credentialProfileHandler.HandleDelete(w, r)
			default:
				writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			}
		}),
		routeHandlerBackupBulkStatus: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet {
				writeError(w, http.StatusMethodNotAllowed, "method not allowed")
				return
			}
			backupHandler.HandleGetBulkOperationStatus(w, r)
		}),
		routeHandlerBackupBulkRunLatest: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet {
				writeError(w, http.StatusMethodNotAllowed, "method not allowed")
				return
			}
			backupHandler.HandleGetLatestBulkBackupRun(w, r)
		}),
		routeHandlerBackupBulkRunCollection: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPost {
				writeError(w, http.StatusMethodNotAllowed, "method not allowed")
				return
			}
			backupHandler.HandleStartBulkBackupRun(w, r)
		}),
		routeHandlerBackupBulkRunItem: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, "/pause") {
				if r.Method != http.MethodPost {
					writeError(w, http.StatusMethodNotAllowed, "method not allowed")
					return
				}
				backupHandler.HandlePauseBulkBackupRun(w, r)
				return
			}
			if strings.HasSuffix(r.URL.Path, "/resume") {
				if r.Method != http.MethodPost {
					writeError(w, http.StatusMethodNotAllowed, "method not allowed")
					return
				}
				backupHandler.HandleResumeBulkBackupRun(w, r)
				return
			}
			if strings.HasSuffix(r.URL.Path, "/cancel") {
				if r.Method != http.MethodPost {
					writeError(w, http.StatusMethodNotAllowed, "method not allowed")
					return
				}
				backupHandler.HandleCancelBulkBackupRun(w, r)
				return
			}
			if r.Method != http.MethodGet {
				writeError(w, http.StatusMethodNotAllowed, "method not allowed")
				return
			}
			backupHandler.HandleGetBulkBackupRun(w, r)
		}),
		routeHandlerBackupBulkDownload: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPost {
				writeError(w, http.StatusMethodNotAllowed, "method not allowed")
				return
			}
			backupHandler.HandleBulkDownload(w, r)
		}),
		routeHandlerBackupJob: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.Method {
			case http.MethodGet:
				backupHandler.HandleGetBackupJob(w, r)
			case http.MethodDelete:
				backupHandler.HandleDeleteBackupJob(w, r)
			default:
				writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			}
		}),
		routeHandlerBackupFile: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet {
				writeError(w, http.StatusMethodNotAllowed, "method not allowed")
				return
			}
			if strings.HasSuffix(r.URL.Path, "/download") {
				backupHandler.HandleDownloadBackupFile(w, r)
			} else if strings.HasSuffix(r.URL.Path, "/content") {
				backupHandler.HandleGetBackupFileContent(w, r)
			} else {
				writeError(w, http.StatusNotFound, "not found")
			}
		}),
		routeHandlerVendorCollection: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet {
				writeError(w, http.StatusMethodNotAllowed, "method not allowed")
				return
			}
			vendorHandler.HandleListVendors(w, r)
		}),
		routeHandlerVendorItem: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.Method {
			case http.MethodGet:
				vendorHandler.HandleGetVendor(w, r)
			case http.MethodPut:
				vendorHandler.HandleUpdateVendor(w, r)
			default:
				writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			}
		}),
		routeHandlerInstanceBackupCollection: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.Method {
			case http.MethodPost:
				instanceBackupHandler.HandleCreate(w, r)
			case http.MethodGet:
				instanceBackupHandler.HandleList(w, r)
			default:
				writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			}
		}),
		routeHandlerInstanceBackupEncryptionKey: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet {
				writeError(w, http.StatusMethodNotAllowed, "method not allowed")
				return
			}
			instanceBackupHandler.HandleGetEncryptionKeyStatus(w, r)
		}),
		routeHandlerInstanceBackupEncryptionKeyAck: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPost {
				writeError(w, http.StatusMethodNotAllowed, "method not allowed")
				return
			}
			instanceBackupHandler.HandleAcknowledgeEncryptionKey(w, r)
		}),
		routeHandlerInstanceBackupRestoreStatus: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet {
				writeError(w, http.StatusMethodNotAllowed, "method not allowed")
				return
			}
			instanceBackupHandler.HandleRestoreStatus(w, r)
		}),
		routeHandlerInstanceBackupRestore: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPost {
				writeError(w, http.StatusMethodNotAllowed, "method not allowed")
				return
			}
			instanceBackupHandler.HandleRestore(w, r)
		}),
		routeHandlerInstanceBackupItem: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			rest := strings.TrimPrefix(r.URL.Path, "/api/v1/instance-backups/")
			parts := strings.Split(rest, "/")
			if rest == "" || len(parts) > 2 || parts[0] == "" {
				writeError(w, http.StatusNotFound, "not found")
				return
			}
			if len(parts) == 2 {
				switch parts[1] {
				case "cancel":
					if r.Method != http.MethodPost {
						writeError(w, http.StatusMethodNotAllowed, "method not allowed")
						return
					}
					instanceBackupHandler.HandleCancel(w, r)
				case "download":
					if r.Method != http.MethodGet {
						writeError(w, http.StatusMethodNotAllowed, "method not allowed")
						return
					}
					instanceBackupHandler.HandleDownload(w, r)
				default:
					writeError(w, http.StatusNotFound, "not found")
				}
				return
			}
			switch r.Method {
			case http.MethodGet:
				instanceBackupHandler.HandleGet(w, r)
			case http.MethodDelete:
				instanceBackupHandler.HandleDelete(w, r)
			default:
				writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			}
		}),
		routeHandlerBridgeDownload: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet {
				writeError(w, http.StatusMethodNotAllowed, "method not allowed")
				return
			}
			bridgeHandler.HandleDownload(w, r)
		}),
		routeHandlerBridgeLaunchRequest:   http.HandlerFunc(bridgeHandler.HandleCreateLaunchRequest),
		routeHandlerBridgeConnectorLaunch: http.HandlerFunc(bridgeHandler.HandleConnectorLaunch),
		routeHandlerBridgeToken:           http.HandlerFunc(bridgeHandler.HandleBridgeToken),
		routeHandlerHealth:                http.HandlerFunc(healthHandler.HandleHealth),
		routeHandlerPrometheusHealth: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet {
				writeError(w, http.StatusMethodNotAllowed, "method not allowed")
				return
			}
			prometheusHandler.HandleHealth(w, r)
		}),
		routeHandlerMonitoringDashboardsCollection: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.Method {
			case http.MethodGet, http.MethodHead:
				monitoringDashboardsHandler.HandleList(w, r)
			case http.MethodPost:
				monitoringDashboardsHandler.HandleCreate(w, r)
			default:
				writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			}
		}),
		routeHandlerMonitoringDashboardsPresets: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.Method {
			case http.MethodGet, http.MethodHead:
				monitoringDashboardsHandler.HandlePresets(w, r)
			default:
				writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			}
		}),
		routeHandlerMonitoringDashboardsImportPreview: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPost {
				writeError(w, http.StatusMethodNotAllowed, "method not allowed")
				return
			}
			monitoringDashboardsHandler.HandleImportPreview(w, r)
		}),
		routeHandlerMonitoringDashboardsImport: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPost {
				writeError(w, http.StatusMethodNotAllowed, "method not allowed")
				return
			}
			monitoringDashboardsHandler.HandleImport(w, r)
		}),
		routeHandlerMonitoringDashboardsItem: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			rest := strings.TrimPrefix(r.URL.Path, monitoringDashboardsPathPrefix)
			if strings.HasSuffix(rest, "/clone") {
				if r.Method != http.MethodPost {
					writeError(w, http.StatusMethodNotAllowed, "method not allowed")
					return
				}
				monitoringDashboardsHandler.HandleClone(w, r)
				return
			}
			if strings.HasSuffix(rest, "/export") {
				if r.Method != http.MethodGet && r.Method != http.MethodHead {
					writeError(w, http.StatusMethodNotAllowed, "method not allowed")
					return
				}
				monitoringDashboardsHandler.HandleExport(w, r)
				return
			}
			switch r.Method {
			case http.MethodGet, http.MethodHead:
				monitoringDashboardsHandler.HandleGet(w, r)
			case http.MethodPut:
				monitoringDashboardsHandler.HandleUpdate(w, r)
			case http.MethodDelete:
				monitoringDashboardsHandler.HandleDelete(w, r)
			default:
				writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			}
		}),
		routeHandlerMonitoringDatasourcesCollection: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.Method {
			case http.MethodGet, http.MethodHead:
				monitoringDatasourcesHandler.HandleList(w, r)
			case http.MethodPost:
				monitoringDatasourcesHandler.HandleCreate(w, r)
			default:
				writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			}
		}),
		routeHandlerMonitoringDatasourcesTest: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPost {
				writeError(w, http.StatusMethodNotAllowed, "method not allowed")
				return
			}
			monitoringDatasourcesHandler.HandleTestDraft(w, r)
		}),
		routeHandlerMonitoringDatasourcesItem: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, "/test") {
				if r.Method != http.MethodPost {
					writeError(w, http.StatusMethodNotAllowed, "method not allowed")
					return
				}
				monitoringDatasourcesHandler.HandleTestByID(w, r)
				return
			}
			switch r.Method {
			case http.MethodGet, http.MethodHead:
				monitoringDatasourcesHandler.HandleGet(w, r)
			case http.MethodPut:
				monitoringDatasourcesHandler.HandleUpdate(w, r)
			case http.MethodDelete:
				monitoringDatasourcesHandler.HandleDelete(w, r)
			default:
				writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			}
		}),
		routeHandlerMonitoringQueryInstant: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPost {
				writeError(w, http.StatusMethodNotAllowed, "method not allowed")
				return
			}
			monitoringQueryHandler.HandleInstantQuery(w, r)
		}),
		routeHandlerMonitoringQueryRange: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPost {
				writeError(w, http.StatusMethodNotAllowed, "method not allowed")
				return
			}
			monitoringQueryHandler.HandleRangeQuery(w, r)
		}),
		routeHandlerMonitoringQueryLabels: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPost {
				writeError(w, http.StatusMethodNotAllowed, "method not allowed")
				return
			}
			monitoringQueryHandler.HandleLabels(w, r)
		}),
		routeHandlerMonitoringQueryLabelValues: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPost {
				writeError(w, http.StatusMethodNotAllowed, "method not allowed")
				return
			}
			monitoringQueryHandler.HandleLabelValues(w, r)
		}),
		routeHandlerMonitoringQuerySeries: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPost {
				writeError(w, http.StatusMethodNotAllowed, "method not allowed")
				return
			}
			monitoringQueryHandler.HandleSeries(w, r)
		}),
		routeHandlerMonitoringQueryLogs: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPost {
				writeError(w, http.StatusMethodNotAllowed, "method not allowed")
				return
			}
			monitoringQueryHandler.HandleRawLogs(w, r)
		}),
		routeHandlerMonitoringLogsQuery: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPost {
				writeError(w, http.StatusMethodNotAllowed, "method not allowed")
				return
			}
			monitoringLogsHandler.HandleQuery(w, r)
		}),
		routeHandlerMonitoringLogsHistogram: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPost {
				writeError(w, http.StatusMethodNotAllowed, "method not allowed")
				return
			}
			monitoringLogsHandler.HandleHistogram(w, r)
		}),
		routeHandlerMonitoringLogsAggregations: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPost {
				writeError(w, http.StatusMethodNotAllowed, "method not allowed")
				return
			}
			monitoringLogsHandler.HandleAggregations(w, r)
		}),
		routeHandlerMonitoringLogsExport: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPost {
				writeError(w, http.StatusMethodNotAllowed, "method not allowed")
				return
			}
			monitoringLogsHandler.HandleExport(w, r)
		}),
		routeHandlerMonitoringLogsTail: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet {
				writeError(w, http.StatusMethodNotAllowed, "method not allowed")
				return
			}
			monitoringLogsHandler.HandleTail(w, r)
		}),
		routeHandlerMonitoringSavedLogQueries: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.Method {
			case http.MethodGet, http.MethodHead:
				monitoringLogsHandler.HandleListSavedQueries(w, r)
			case http.MethodPost:
				monitoringLogsHandler.HandleCreateSavedQuery(w, r)
			default:
				writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			}
		}),
		routeHandlerMonitoringSavedLogQueryItem: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.Method {
			case http.MethodPut:
				monitoringLogsHandler.HandleUpdateSavedQuery(w, r)
			case http.MethodDelete:
				monitoringLogsHandler.HandleDeleteSavedQuery(w, r)
			default:
				writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			}
		}),
		routeHandlerMonitoringSyslogSettings: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.Method {
			case http.MethodGet, http.MethodHead:
				monitoringSyslogSettingsHandler.HandleGet(w, r)
			case http.MethodPut:
				monitoringSyslogSettingsHandler.HandleUpdate(w, r)
			default:
				writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			}
		}),
		routeHandlerMonitoringAlertsActive: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet && r.Method != http.MethodHead {
				writeError(w, http.StatusMethodNotAllowed, "method not allowed")
				return
			}
			monitoringAlertsHandler.HandleListActive(w, r)
		}),
		routeHandlerMonitoringAlertsHistory: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet && r.Method != http.MethodHead {
				writeError(w, http.StatusMethodNotAllowed, "method not allowed")
				return
			}
			monitoringAlertsHandler.HandleListHistory(w, r)
		}),
		routeHandlerMonitoringAlertRulesCollection: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.Method {
			case http.MethodGet, http.MethodHead:
				monitoringAlertsHandler.HandleListRules(w, r)
			case http.MethodPost:
				monitoringAlertsHandler.HandleCreateRule(w, r)
			default:
				writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			}
		}),
		routeHandlerMonitoringAlertRulesTest: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPost {
				writeError(w, http.StatusMethodNotAllowed, "method not allowed")
				return
			}
			monitoringAlertsHandler.HandleTestRuleDraft(w, r)
		}),
		routeHandlerMonitoringAlertRuleItem: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, "/test") {
				if r.Method != http.MethodPost {
					writeError(w, http.StatusMethodNotAllowed, "method not allowed")
					return
				}
				monitoringAlertsHandler.HandleTestRuleByID(w, r)
				return
			}
			switch r.Method {
			case http.MethodGet, http.MethodHead:
				monitoringAlertsHandler.HandleGetRule(w, r)
			case http.MethodPut:
				monitoringAlertsHandler.HandleUpdateRule(w, r)
			case http.MethodDelete:
				monitoringAlertsHandler.HandleDeleteRule(w, r)
			default:
				writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			}
		}),
		routeHandlerMonitoringAlertSilencesCollection: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.Method {
			case http.MethodGet, http.MethodHead:
				monitoringAlertsHandler.HandleListSilences(w, r)
			case http.MethodPost:
				monitoringAlertsHandler.HandleCreateSilence(w, r)
			default:
				writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			}
		}),
		routeHandlerMonitoringAlertSilenceItem: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodDelete {
				writeError(w, http.StatusMethodNotAllowed, "method not allowed")
				return
			}
			monitoringAlertsHandler.HandleExpireSilence(w, r)
		}),
		routeHandlerMonitoringAlertChannelsCollection: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.Method {
			case http.MethodGet, http.MethodHead:
				monitoringAlertsHandler.HandleListChannels(w, r)
			case http.MethodPost:
				monitoringAlertsHandler.HandleCreateChannel(w, r)
			default:
				writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			}
		}),
		routeHandlerMonitoringAlertChannelsTest: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPost {
				writeError(w, http.StatusMethodNotAllowed, "method not allowed")
				return
			}
			monitoringAlertsHandler.HandleTestChannelDraft(w, r)
		}),
		routeHandlerMonitoringAlertChannelItem: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, "/test") {
				if r.Method != http.MethodPost {
					writeError(w, http.StatusMethodNotAllowed, "method not allowed")
					return
				}
				monitoringAlertsHandler.HandleTestChannelByID(w, r)
				return
			}
			switch r.Method {
			case http.MethodGet, http.MethodHead:
				monitoringAlertsHandler.HandleGetChannel(w, r)
			case http.MethodPut:
				monitoringAlertsHandler.HandleUpdateChannel(w, r)
			case http.MethodDelete:
				monitoringAlertsHandler.HandleDeleteChannel(w, r)
			default:
				writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			}
		}),
		routeHandlerWebSocket: webSocketHandler,
	}
}
