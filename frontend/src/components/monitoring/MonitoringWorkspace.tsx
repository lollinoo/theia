/**
 * Top-level Monitoring workspace shell (Milestone 3).
 * Hosts RBAC-gated tabs for Metrics Explorer (monitoring:read), Log Explorer (logs:read),
 * and Datasources (datasources:manage), shares the fetched datasources registry across tabs,
 * and routes contextual drill-downs and cross-tab Metrics -> Logs jumps via requestId.
 */
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { fetchAreas, fetchDevices } from '../../api/client';
import {
  listMonitoringDatasources,
  type MonitoringDatasource,
} from '../../api/monitoringDatasources';
import { useAuth } from '../../contexts/AuthContext';
import type { Area, CanvasMap, Device } from '../../types/api';
import { MaterialIcon } from '../MaterialIcon';
import { Button, EmptyState, type TabOption, Tabs } from '../ui';
import { DatasourcesPanel } from './DatasourcesPanel';
import type {
  MonitoringDrilldownInput,
  MonitoringDrilldownTarget,
  MonitoringTab,
} from './drilldown';
import { LogExplorer } from './LogExplorer';
import { MetricsExplorer } from './MetricsExplorer';
import { SyslogSettingsDrawer } from './SyslogSettingsDrawer';

export interface MonitoringWorkspaceProps {
  devices: Device[];
  areas: Area[];
  savedMaps: CanvasMap[];
  selectedAreaId: string | null;
  selectedMapId: string | null;
  initialTarget?: MonitoringDrilldownTarget | null;
}

function resolveInitialTab(
  initialTarget: MonitoringDrilldownTarget | null | undefined,
  canReadMetrics: boolean,
  canReadLogs: boolean,
  canManageDatasources: boolean,
): MonitoringTab {
  if (initialTarget?.tab === 'metrics' && canReadMetrics) return 'metrics';
  if (initialTarget?.tab === 'logs' && canReadLogs) return 'logs';
  if (canReadMetrics) return 'metrics';
  if (canReadLogs) return 'logs';
  if (canManageDatasources) return 'datasources';
  return 'metrics';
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
  const canReadLogs = hasPermission('logs:read');
  const canManageDatasources = hasPermission('datasources:manage');
  const canReadDevices = hasPermission('devices:read');
  const canReadTopology = hasPermission('topology:read');
  const hasAnyMonitoringAccess = canReadMetrics || canReadLogs || canManageDatasources;

  const [activeTab, setActiveTab] = useState<MonitoringTab>(() =>
    resolveInitialTab(initialTarget, canReadMetrics, canReadLogs, canManageDatasources),
  );
  const [workspaceTarget, setWorkspaceTarget] = useState<MonitoringDrilldownTarget | null>(
    initialTarget,
  );
  const lastExternalRequestIdRef = useRef<number | null>(initialTarget?.requestId ?? null);
  const localTargetSeqRef = useRef<number>(0);

  const [syslogSettingsOpen, setSyslogSettingsOpen] = useState(false);
  const [fleetDevices, setFleetDevices] = useState<Device[] | null>(null);
  const [fleetAreas, setFleetAreas] = useState<Area[] | null>(null);

  const [datasources, setDatasources] = useState<MonitoringDatasource[]>([]);
  const [legacyPrometheusUrl, setLegacyPrometheusUrl] = useState<string | undefined>(undefined);
  const [datasourcesLoading, setDatasourcesLoading] = useState(hasAnyMonitoringAccess);
  const [datasourcesError, setDatasourcesError] = useState<string | null>(null);
  const datasourcesAbortRef = useRef<AbortController | null>(null);

  const loadDatasources = useCallback(async () => {
    if (!hasAnyMonitoringAccess) {
      setDatasources([]);
      setLegacyPrometheusUrl(undefined);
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
      setDatasourcesError(err instanceof Error ? err.message : 'Failed to load datasources');
    } finally {
      if (!controller.signal.aborted) {
        setDatasourcesLoading(false);
      }
    }
  }, [hasAnyMonitoringAccess]);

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
      items.push({ id: 'metrics', label: 'Metrics Explorer' });
    }
    if (canReadLogs) {
      items.push({ id: 'logs', label: 'Log Explorer' });
    }
    if (canManageDatasources) {
      items.push({ id: 'datasources', label: 'Datasources' });
    }
    return items;
  }, [canManageDatasources, canReadLogs, canReadMetrics]);

  // Auto-reconcile activeTab when permissions change.
  useEffect(() => {
    if (tabs.length > 0 && !tabs.some((tab) => tab.id === activeTab)) {
      setActiveTab(tabs[0].id);
    }
  }, [activeTab, tabs]);

  // React to new external drill-down targets by monotonic requestId.
  useEffect(() => {
    if (!initialTarget) return;
    if (lastExternalRequestIdRef.current === initialTarget.requestId) return;
    lastExternalRequestIdRef.current = initialTarget.requestId;

    if (initialTarget.tab === 'metrics' && canReadMetrics) {
      setWorkspaceTarget(initialTarget);
      setActiveTab('metrics');
    } else if (initialTarget.tab === 'logs' && canReadLogs) {
      setWorkspaceTarget(initialTarget);
      setActiveTab('logs');
    }
  }, [canReadLogs, canReadMetrics, initialTarget]);

  // Cross-tab jump from Metrics Explorer -> Log Explorer.
  const handleOpenLogsFromMetrics = useCallback(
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
              onChange={setActiveTab}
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
              description="Your role does not include monitoring:read, logs:read, or datasources:manage. Ask an administrator to grant access to Monitoring."
            />
          </div>
        ) : activeTab === 'metrics' && canReadMetrics ? (
          <MetricsExplorer
            devices={effectiveDevices}
            areas={effectiveAreas}
            savedMaps={savedMaps}
            datasources={datasources}
            datasourcesLoading={datasourcesLoading}
            initialTarget={workspaceTarget}
            canReadLogs={canReadLogs}
            onOpenLogs={canReadLogs ? handleOpenLogsFromMetrics : undefined}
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
