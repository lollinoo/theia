/**
 * Top-level Monitoring workspace shell (Milestone 4).
 * Hosts RBAC-gated tabs for Dashboards (monitoring:read, lazy-loaded), Metrics Explorer
 * (monitoring:read), Log Explorer (logs:read), and Datasources (datasources:manage),
 * shares the fetched datasources registry across tabs, and routes contextual drill-downs
 * and cross-tab Dashboards/Metrics <-> Logs jumps via monotonic requestId.
 */
import { lazy, Suspense, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { fetchAreas, fetchDevices } from '../../api/client';
import { ApiHttpError } from '../../api/errors';
import {
  listMonitoringDatasources,
  type MonitoringDatasource,
} from '../../api/monitoringDatasources';
import { useAuth } from '../../contexts/AuthContext';
import type { Area, CanvasMap, Device } from '../../types/api';
import { MaterialIcon } from '../MaterialIcon';
import { Button, EmptyState, Skeleton, type TabOption, Tabs } from '../ui';
import { DatasourcesPanel } from './DatasourcesPanel';
import {
  BUILTIN_DASHBOARD_UIDS,
  type MonitoringDrilldownInput,
  type MonitoringDrilldownTarget,
  type MonitoringTab,
} from './drilldown';
import { LogExplorer } from './LogExplorer';
import { MetricsExplorer } from './MetricsExplorer';
import { SyslogSettingsDrawer } from './SyslogSettingsDrawer';

const DashboardsView = lazy(() =>
  import('./dashboard/DashboardsView').then((m) => ({ default: m.DashboardsView })),
);
const AlertsView = lazy(() =>
  import('./alerts/AlertsView').then((m) => ({ default: m.AlertsView })),
);

export interface MonitoringWorkspaceProps {
  devices: Device[];
  areas: Area[];
  savedMaps: CanvasMap[];
  selectedAreaId: string | null;
  selectedMapId: string | null;
  initialTarget?: MonitoringDrilldownTarget | null;
}

function isBlockedSystemDashboardTarget(
  target: MonitoringDrilldownTarget | null | undefined,
  canReadSystemMetrics: boolean,
): boolean {
  return Boolean(
    target?.tab === 'dashboards' &&
      target.dashboardUid === BUILTIN_DASHBOARD_UIDS.THEIA_METRICS &&
      !canReadSystemMetrics,
  );
}

function resolveInitialTab(
  initialTarget: MonitoringDrilldownTarget | null | undefined,
  canReadMetrics: boolean,
  canReadLogs: boolean,
  canViewAlerts: boolean,
  canManageAlerts: boolean,
  canManageDatasources: boolean,
): MonitoringTab {
  if (initialTarget?.tab === 'dashboards' && canReadMetrics) return 'dashboards';
  if (initialTarget?.tab === 'metrics' && canReadMetrics) return 'metrics';
  if (initialTarget?.tab === 'logs' && canReadLogs) return 'logs';
  if (initialTarget?.tab === 'alerts' && canViewAlerts) return 'alerts';
  if (canReadMetrics) return 'dashboards';
  if (canReadLogs) return 'logs';
  if (canManageAlerts) return 'alerts';
  if (canManageDatasources) return 'datasources';
  return 'dashboards';
}

/** Renders the Monitoring workspace shell with RBAC-gated tabs and fleet/datasource hydration. */
export function MonitoringWorkspace({
  devices,
  areas,
  savedMaps,
  selectedAreaId,
  selectedMapId,
  initialTarget = null,
}: MonitoringWorkspaceProps) {
  const { hasPermission } = useAuth();
  const canReadMetrics = hasPermission('monitoring:read');
  const canReadSystemMetrics = hasPermission('monitoring:system:read');
  const canReadLogs = hasPermission('logs:read');
  const canManageAlerts = hasPermission('alerts:manage');
  const canManageDatasources = hasPermission('datasources:manage');
  const canViewAlerts = canReadMetrics || canManageAlerts || canManageDatasources;
  const canReadDevices = hasPermission('devices:read');
  const canReadTopology = hasPermission('topology:read');
  const canQueryDatasources = canReadMetrics || canReadLogs || canManageDatasources;
  const hasAnyMonitoringAccess = canQueryDatasources || canManageAlerts;

  const [activeTab, setActiveTab] = useState<MonitoringTab>(() =>
    resolveInitialTab(
      initialTarget,
      canReadMetrics,
      canReadLogs,
      canViewAlerts,
      canManageAlerts,
      canManageDatasources,
    ),
  );
  const [workspaceTarget, setWorkspaceTarget] = useState<MonitoringDrilldownTarget | null>(() =>
    isBlockedSystemDashboardTarget(initialTarget, canReadSystemMetrics) ? null : initialTarget,
  );
  const lastExternalRequestIdRef = useRef<number | null>(initialTarget?.requestId ?? null);
  const localTargetSeqRef = useRef<number>(0);

  const [syslogSettingsOpen, setSyslogSettingsOpen] = useState(false);
  const [fleetDevices, setFleetDevices] = useState<Device[] | null>(null);
  const [fleetAreas, setFleetAreas] = useState<Area[] | null>(null);

  const [datasources, setDatasources] = useState<MonitoringDatasource[]>([]);
  const [legacyPrometheusUrl, setLegacyPrometheusUrl] = useState<string | undefined>(undefined);
  const [datasourcesLoading, setDatasourcesLoading] = useState(canQueryDatasources);
  const [datasourcesError, setDatasourcesError] = useState<string | null>(null);
  const datasourcesAbortRef = useRef<AbortController | null>(null);

  const loadDatasources = useCallback(async () => {
    if (!canQueryDatasources) {
      setDatasources([]);
      setLegacyPrometheusUrl(undefined);
      setDatasourcesLoading(false);
      return;
    }
    datasourcesAbortRef.current?.abort();
    const controller = new AbortController();
    datasourcesAbortRef.current = controller;

    setDatasourcesLoading(true);
    setDatasourcesError(null);
    try {
      const res = await listMonitoringDatasources(undefined, { signal: controller.signal });
      if (controller.signal.aborted) return;
      setDatasources(res.items);
      setLegacyPrometheusUrl(res.legacy_prometheus_url);
    } catch (err: unknown) {
      if (controller.signal.aborted) return;
      if (err instanceof ApiHttpError && err.status === 403 && !canManageDatasources) {
        setDatasources([]);
        setLegacyPrometheusUrl(undefined);
        setDatasourcesError(null);
        return;
      }
      setDatasourcesError(err instanceof Error ? err.message : 'Failed to load datasources');
    } finally {
      if (!controller.signal.aborted) {
        setDatasourcesLoading(false);
      }
    }
  }, [canManageDatasources, canQueryDatasources]);

  // Fetch shared datasources registry once on mount / access change.
  useEffect(() => {
    void loadDatasources();
    return () => {
      datasourcesAbortRef.current?.abort();
    };
  }, [loadDatasources]);

  // Hydrate full fleet devices/areas in background so scope pickers are not limited to the active map.
  useEffect(() => {
    if (!hasAnyMonitoringAccess) return;
    let active = true;

    if (canReadDevices) {
      void fetchDevices()
        .then((allDevices) => {
          if (active && Array.isArray(allDevices)) {
            setFleetDevices(allDevices);
          }
        })
        .catch(() => {
          // Silently fall back to canvas-provided devices.
        });
    }

    if (canReadTopology) {
      void fetchAreas()
        .then((allAreas) => {
          if (active && Array.isArray(allAreas)) {
            setFleetAreas(allAreas);
          }
        })
        .catch(() => {
          // Silently fall back to map-provided areas.
        });
    }

    return () => {
      active = false;
    };
  }, [canReadDevices, canReadTopology, hasAnyMonitoringAccess]);

  const effectiveDevices = useMemo(
    () => (fleetDevices && fleetDevices.length > 0 ? fleetDevices : devices),
    [devices, fleetDevices],
  );
  const effectiveAreas = useMemo(
    () => (fleetAreas && fleetAreas.length > 0 ? fleetAreas : areas),
    [areas, fleetAreas],
  );

  const tabs = useMemo<TabOption<MonitoringTab>[]>(() => {
    const items: TabOption<MonitoringTab>[] = [];
    if (canReadMetrics) {
      items.push({ id: 'dashboards', label: 'Dashboards' });
      items.push({ id: 'metrics', label: 'Metrics Explorer' });
    }
    if (canReadLogs) {
      items.push({ id: 'logs', label: 'Log Explorer' });
    }
    if (canViewAlerts) {
      items.push({ id: 'alerts', label: 'Alerts' });
    }
    if (canManageDatasources) {
      items.push({ id: 'datasources', label: 'Datasources' });
    }
    return items;
  }, [canManageDatasources, canReadLogs, canReadMetrics, canViewAlerts]);

  // Auto-reconcile activeTab when permissions change.
  useEffect(() => {
    if (tabs.length > 0 && !tabs.some((tab) => tab.id === activeTab)) {
      setActiveTab(tabs[0].id);
    }
  }, [activeTab, tabs]);

  // StrictMode-safe unmount reset so double-mount never drops external drill-down targets.
  useEffect(() => {
    return () => {
      lastExternalRequestIdRef.current = null;
    };
  }, []);

  // React to new external drill-down targets by monotonic requestId.
  useEffect(() => {
    if (!initialTarget) return;
    if (lastExternalRequestIdRef.current === initialTarget.requestId) return;
    lastExternalRequestIdRef.current = initialTarget.requestId;

    if (initialTarget.tab === 'dashboards' && canReadMetrics) {
      if (isBlockedSystemDashboardTarget(initialTarget, canReadSystemMetrics)) {
        return;
      }
      setWorkspaceTarget(initialTarget);
      setActiveTab('dashboards');
    } else if (initialTarget.tab === 'metrics' && canReadMetrics) {
      setWorkspaceTarget(initialTarget);
      setActiveTab('metrics');
    } else if (initialTarget.tab === 'logs' && canReadLogs) {
      setWorkspaceTarget(initialTarget);
      setActiveTab('logs');
    } else if (initialTarget.tab === 'alerts' && canViewAlerts) {
      setWorkspaceTarget(initialTarget);
      setActiveTab('alerts');
    }
  }, [canReadLogs, canReadMetrics, canReadSystemMetrics, canViewAlerts, initialTarget]);

  // Clear any active drill-down target on manual tab switch so returning to a tab never replays it.
  const handleTabChange = useCallback((nextTab: MonitoringTab) => {
    setWorkspaceTarget(null);
    setActiveTab(nextTab);
  }, []);

  // Cross-tab jump from Dashboards / Metrics Explorer -> Log Explorer.
  const handleOpenLogs = useCallback(
    (input: MonitoringDrilldownInput) => {
      if (!canReadLogs) return;
      localTargetSeqRef.current -= 1;
      setWorkspaceTarget({
        ...input,
        tab: 'logs',
        requestId: localTargetSeqRef.current,
      });
      setActiveTab('logs');
    },
    [canReadLogs],
  );

  // Cross-tab jump from Dashboards -> Metrics Explorer.
  const handleOpenMetrics = useCallback(
    (input: MonitoringDrilldownInput) => {
      if (!canReadMetrics) return;
      localTargetSeqRef.current -= 1;
      setWorkspaceTarget({
        ...input,
        tab: 'metrics',
        requestId: localTargetSeqRef.current,
      });
      setActiveTab('metrics');
    },
    [canReadMetrics],
  );

  return (
    <div
      data-testid="monitoring-workspace"
      className="flex h-full min-h-0 flex-col bg-bg text-on-bg"
    >
      <header className="flex shrink-0 flex-wrap items-center justify-between gap-3 border-b border-outline bg-surface px-4">
        <div className="flex min-w-0 items-center gap-4">
          <h1 className="py-2.5 text-lg font-semibold tracking-tight text-on-bg">Monitoring</h1>
          {tabs.length > 0 && (
            <Tabs
              tabs={tabs}
              activeId={activeTab}
              onChange={handleTabChange}
              ariaLabel="Monitoring sections"
              className="border-b-0"
            />
          )}
        </div>

        <div className="flex items-center gap-2 py-2">
          {canManageDatasources && (
            <Button
              variant="secondary"
              size="sm"
              leftIcon={<MaterialIcon name="settings" size={16} />}
              onClick={() => setSyslogSettingsOpen(true)}
            >
              Syslog Settings
            </Button>
          )}
        </div>
      </header>

      <div className="min-h-0 flex-1 overflow-y-auto">
        {tabs.length === 0 ? (
          <div className="mx-auto max-w-2xl p-6">
            <EmptyState
              icon="speed"
              title="Monitoring unavailable"
              description="Your role does not include monitoring:read, logs:read, alerts:manage, or datasources:manage. Ask an administrator to grant access to Monitoring."
            />
          </div>
        ) : activeTab === 'dashboards' && canReadMetrics ? (
          <Suspense
            fallback={
              <div className="mx-auto flex w-full max-w-7xl flex-col gap-3 p-4 sm:p-6">
                <Skeleton className="h-6 w-48" />
                <Skeleton className="h-40 w-full" />
              </div>
            }
          >
            <DashboardsView
              devices={effectiveDevices}
              areas={effectiveAreas}
              savedMaps={savedMaps}
              datasources={datasources}
              datasourcesLoading={datasourcesLoading}
              initialTarget={workspaceTarget}
              canReadLogs={canReadLogs}
              onOpenMetrics={handleOpenMetrics}
              onOpenLogs={canReadLogs ? handleOpenLogs : undefined}
            />
          </Suspense>
        ) : activeTab === 'metrics' && canReadMetrics ? (
          <MetricsExplorer
            devices={effectiveDevices}
            areas={effectiveAreas}
            savedMaps={savedMaps}
            datasources={datasources}
            datasourcesLoading={datasourcesLoading}
            initialTarget={workspaceTarget}
            canReadLogs={canReadLogs}
            onOpenLogs={canReadLogs ? handleOpenLogs : undefined}
          />
        ) : activeTab === 'logs' && canReadLogs ? (
          <LogExplorer
            devices={effectiveDevices}
            areas={effectiveAreas}
            savedMaps={savedMaps}
            selectedAreaId={selectedAreaId}
            selectedMapId={selectedMapId}
            initialTarget={workspaceTarget}
            datasources={datasources}
          />
        ) : activeTab === 'alerts' && canViewAlerts ? (
          <Suspense
            fallback={
              <div className="mx-auto flex w-full max-w-7xl flex-col gap-3 p-4 sm:p-6">
                <Skeleton className="h-6 w-48" />
                <Skeleton className="h-40 w-full" />
              </div>
            }
          >
            <AlertsView
              devices={effectiveDevices}
              areas={effectiveAreas}
              datasources={datasources}
              datasourcesLoading={datasourcesLoading}
              canManageAlerts={canManageAlerts}
              canManageDatasources={canManageDatasources}
              canReadMetrics={canReadMetrics}
              canReadLogs={canReadLogs}
              initialTarget={workspaceTarget}
              onOpenMetrics={canReadMetrics ? handleOpenMetrics : undefined}
              onOpenLogs={canReadLogs ? handleOpenLogs : undefined}
            />
          </Suspense>
        ) : activeTab === 'datasources' && canManageDatasources ? (
          <DatasourcesPanel
            datasources={datasources}
            legacyPrometheusUrl={legacyPrometheusUrl}
            loading={datasourcesLoading}
            error={datasourcesError}
            onRefresh={loadDatasources}
            onOpenSyslogSettings={() => setSyslogSettingsOpen(true)}
          />
        ) : null}
      </div>

      {canManageDatasources && (
        <SyslogSettingsDrawer
          open={syslogSettingsOpen}
          onClose={() => setSyslogSettingsOpen(false)}
        />
      )}
    </div>
  );
}
