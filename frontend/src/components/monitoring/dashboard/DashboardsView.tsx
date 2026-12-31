/**
 * Lazy-loaded Dashboards workspace view orchestrating the Dashboard Catalog,
 * declarative Dashboard Viewer, RBAC-gated cloning/deletion, and StrictMode-safe
 * external deep-link hydration via initialTarget.requestId.
 */
import { lazy, Suspense, useCallback, useEffect, useRef, useState } from 'react';
import {
  cloneMonitoringDashboard,
  createMonitoringDashboard,
  type DashboardImportWarning,
  deleteMonitoringDashboard,
  exportMonitoringDashboard,
  getMonitoringDashboard,
  type ImportDashboardResult,
  listMonitoringDashboards,
  type MonitoringDashboard,
  type MonitoringDashboardSummary,
  updateMonitoringDashboard,
} from '../../../api/monitoringDashboards';
import type { MonitoringDatasource } from '../../../api/monitoringDatasources';
import { useAuth } from '../../../contexts/AuthContext';
import type { Area, CanvasMap, Device } from '../../../types/api';
import { Button, InlineNotice, Sheet, Skeleton } from '../../ui';
import {
  BUILTIN_DASHBOARD_UIDS,
  type MonitoringDrilldownInput,
  type MonitoringDrilldownTarget,
} from '../drilldown';
import { createBlankDashboardDraft, downloadDashboardEnvelope } from './builder/builderLayout';
import { DashboardCatalog } from './DashboardCatalog';
import {
  type DashboardInitialScope,
  type DashboardSaveDraft,
  DashboardViewer,
} from './DashboardViewer';

const LazyDashboardImportModal = lazy(() => import('./builder/DashboardImportModal'));

export interface DashboardsViewProps {
  devices: Device[];
  areas: Area[];
  savedMaps: CanvasMap[];
  datasources: MonitoringDatasource[];
  datasourcesLoading: boolean;
  initialTarget?: MonitoringDrilldownTarget | null;
  canReadLogs: boolean;
  onOpenMetrics?: (target: MonitoringDrilldownInput) => void;
  onOpenLogs?: (target: MonitoringDrilldownInput) => void;
}

function isAbortError(err: unknown): boolean {
  return (
    typeof err === 'object' &&
    err !== null &&
    'name' in err &&
    (err as { name?: unknown }).name === 'AbortError'
  );
}

/** Orchestrates Monitoring Dashboard catalog browsing, viewing, cloning, deleting, and deep-links. */
export function DashboardsView({
  devices,
  areas,
  savedMaps,
  datasources,
  initialTarget = null,
  canReadLogs,
  onOpenMetrics,
  onOpenLogs,
}: DashboardsViewProps) {
  const { hasPermission } = useAuth();
  const canWriteDashboards = hasPermission('dashboards:write');
  const canReadSystemMetrics = hasPermission('monitoring:system:read');

  const [dashboards, setDashboards] = useState<MonitoringDashboardSummary[]>([]);
  const [folders, setFolders] = useState<string[]>([]);
  const [catalogLoading, setCatalogLoading] = useState(true);
  const [catalogError, setCatalogError] = useState<string | null>(null);

  const [activeDashboard, setActiveDashboard] = useState<MonitoringDashboard | null>(null);
  const [activeScope, setActiveScope] = useState<DashboardInitialScope | null>(null);
  const [startEditing, setStartEditing] = useState(false);
  const [isNewDraft, setIsNewDraft] = useState(false);
  const [importModalOpen, setImportModalOpen] = useState(false);
  const [importNoticeWarnings, setImportNoticeWarnings] = useState<DashboardImportWarning[]>([]);
  const [saving, setSaving] = useState(false);
  const [openingDashboard, setOpeningDashboard] = useState(false);
  const [openError, setOpenError] = useState<string | null>(null);
  const [busyActionId, setBusyActionId] = useState<string | null>(null);
  const [actionError, setActionError] = useState<string | null>(null);

  const catalogAbortRef = useRef<AbortController | null>(null);
  const openAbortRef = useRef<AbortController | null>(null);
  const lastAppliedRequestIdRef = useRef<number | null>(null);

  const loadCatalog = useCallback(async () => {
    catalogAbortRef.current?.abort();
    const controller = new AbortController();
    catalogAbortRef.current = controller;

    setCatalogLoading(true);
    setCatalogError(null);
    try {
      const response = await listMonitoringDashboards(undefined, { signal: controller.signal });
      if (controller.signal.aborted) return;
      setDashboards(response.items ?? []);
      setFolders(response.folders ?? []);
    } catch (err: unknown) {
      if (controller.signal.aborted || isAbortError(err)) return;
      setCatalogError(err instanceof Error ? err.message : 'Failed to load monitoring dashboards');
    } finally {
      if (!controller.signal.aborted) {
        setCatalogLoading(false);
      }
    }
  }, []);

  useEffect(() => {
    void loadCatalog();
    return () => {
      catalogAbortRef.current?.abort();
      openAbortRef.current?.abort();
    };
  }, [loadCatalog]);

  const openDashboardByIdOrUid = useCallback(
    async (idOrUid: string, scope?: DashboardInitialScope | null) => {
      if (idOrUid === BUILTIN_DASHBOARD_UIDS.THEIA_METRICS && !canReadSystemMetrics) {
        setOpenError('You do not have permission to view system metrics dashboards.');
        return;
      }

      openAbortRef.current?.abort();
      const controller = new AbortController();
      openAbortRef.current = controller;

      setOpeningDashboard(true);
      setOpenError(null);
      setActionError(null);
      setActiveScope(scope ?? null);
      setIsNewDraft(false);
      setStartEditing(false);
      setImportNoticeWarnings([]);

      try {
        const full = await getMonitoringDashboard(idOrUid, { signal: controller.signal });
        if (controller.signal.aborted) return;
        if (full.required_permission === 'monitoring:system:read' && !canReadSystemMetrics) {
          setActiveDashboard(null);
          setOpenError('You do not have permission to view this dashboard.');
          return;
        }
        setActiveDashboard(full);
      } catch (err: unknown) {
        if (controller.signal.aborted || isAbortError(err)) return;
        setActiveDashboard(null);
        setOpenError(err instanceof Error ? err.message : 'Failed to open monitoring dashboard');
      } finally {
        if (!controller.signal.aborted) {
          setOpeningDashboard(false);
        }
      }
    },
    [canReadSystemMetrics],
  );

  // StrictMode-safe unmount reset so double-mount never swallows an external drill-down requestId.
  useEffect(() => {
    return () => {
      lastAppliedRequestIdRef.current = null;
    };
  }, []);

  // Hydrate incoming deep-link targets (e.g. AdminDashboard -> Theia Metrics, Inspector -> Device Operations).
  useEffect(() => {
    if (initialTarget?.tab !== 'dashboards') return;
    if (!initialTarget.dashboardUid) return;
    if (lastAppliedRequestIdRef.current === initialTarget.requestId) return;

    if (
      initialTarget.dashboardUid === BUILTIN_DASHBOARD_UIDS.THEIA_METRICS &&
      !canReadSystemMetrics
    ) {
      lastAppliedRequestIdRef.current = initialTarget.requestId;
      return;
    }

    lastAppliedRequestIdRef.current = initialTarget.requestId;
    void openDashboardByIdOrUid(initialTarget.dashboardUid, {
      deviceId: initialTarget.deviceId,
      areaId: initialTarget.areaId,
      vendor: initialTarget.vendor,
      mapId: initialTarget.mapId,
      start: initialTarget.start,
      end: initialTarget.end,
    });
  }, [canReadSystemMetrics, initialTarget, openDashboardByIdOrUid]);

  const handleOpenFromCatalog = useCallback(
    (summary: MonitoringDashboardSummary) => {
      void openDashboardByIdOrUid(summary.uid || summary.id, null);
    },
    [openDashboardByIdOrUid],
  );

  const handleBackToCatalog = useCallback(() => {
    openAbortRef.current?.abort();
    setActiveDashboard(null);
    setActiveScope(null);
    setIsNewDraft(false);
    setStartEditing(false);
    setImportNoticeWarnings([]);
    setOpeningDashboard(false);
    setOpenError(null);
  }, []);

  const handleNewDashboard = useCallback(() => {
    if (!canWriteDashboards) return;
    openAbortRef.current?.abort();
    setOpeningDashboard(false);
    setOpenError(null);
    setActionError(null);
    setImportNoticeWarnings([]);
    setActiveScope(null);
    setIsNewDraft(true);
    setStartEditing(true);
    setActiveDashboard(createBlankDashboardDraft());
  }, [canWriteDashboards]);

  const handleDiscardNew = useCallback(() => {
    setActiveDashboard(null);
    setActiveScope(null);
    setIsNewDraft(false);
    setStartEditing(false);
    setActionError(null);
    setImportNoticeWarnings([]);
  }, []);

  const handleCloneDashboard = useCallback(
    async (dashboard: MonitoringDashboardSummary | MonitoringDashboard, enterEdit = false) => {
      if (!canWriteDashboards) return;
      setBusyActionId(dashboard.id);
      setActionError(null);
      try {
        const cloned = await cloneMonitoringDashboard(dashboard.id);
        await loadCatalog();
        setImportNoticeWarnings([]);
        setActiveScope(null);
        setIsNewDraft(false);
        setStartEditing(enterEdit);
        setActiveDashboard(cloned);
      } catch (err: unknown) {
        setActionError(err instanceof Error ? err.message : 'Failed to clone dashboard');
      } finally {
        setBusyActionId(null);
      }
    },
    [canWriteDashboards, loadCatalog],
  );

  const handleExportDashboard = useCallback(
    async (dashboard: MonitoringDashboardSummary | MonitoringDashboard) => {
      setBusyActionId(dashboard.id);
      setActionError(null);
      try {
        const envelope = await exportMonitoringDashboard(dashboard.uid || dashboard.id);
        downloadDashboardEnvelope(envelope, dashboard.uid || dashboard.title);
      } catch (err: unknown) {
        setActionError(err instanceof Error ? err.message : 'Failed to export dashboard');
      } finally {
        setBusyActionId(null);
      }
    },
    [],
  );

  const handleSaveDashboard = useCallback(
    async (draft: DashboardSaveDraft): Promise<boolean> => {
      if (!canWriteDashboards || !activeDashboard) return false;
      setSaving(true);
      setActionError(null);
      try {
        if (isNewDraft) {
          const created = await createMonitoringDashboard({
            ...(draft.uid?.trim() ? { uid: draft.uid.trim() } : {}),
            title: draft.title,
            description: draft.description,
            folder: draft.folder,
            tags: draft.tags,
            ...(canReadSystemMetrics && draft.required_permission
              ? { required_permission: draft.required_permission }
              : {}),
            schema_version: activeDashboard.schema_version || 1,
            spec: draft.spec,
          });
          setActiveDashboard(created);
          setIsNewDraft(false);
          setStartEditing(false);
          await loadCatalog();
          return true;
        }

        const updated = await updateMonitoringDashboard(activeDashboard.id, {
          title: draft.title,
          description: draft.description,
          folder: draft.folder,
          tags: draft.tags,
          ...(canReadSystemMetrics ? { required_permission: draft.required_permission ?? '' } : {}),
          schema_version: activeDashboard.schema_version || 1,
          spec: draft.spec,
        });
        setActiveDashboard(updated);
        setStartEditing(false);
        await loadCatalog();
        return true;
      } catch (err: unknown) {
        setActionError(err instanceof Error ? err.message : 'Failed to save dashboard');
        return false;
      } finally {
        setSaving(false);
      }
    },
    [activeDashboard, canReadSystemMetrics, canWriteDashboards, isNewDraft, loadCatalog],
  );

  const handleImported = useCallback(
    (result: ImportDashboardResult) => {
      setImportModalOpen(false);
      setActionError(null);
      setOpenError(null);
      setActiveScope(null);
      setIsNewDraft(false);
      setStartEditing(false);
      setActiveDashboard(result.dashboard);
      setImportNoticeWarnings(result.warnings ?? []);
      void loadCatalog();
    },
    [loadCatalog],
  );

  const handleDeleteDashboard = useCallback(
    async (dashboard: MonitoringDashboardSummary) => {
      if (!canWriteDashboards || dashboard.is_builtin) return;
      setBusyActionId(dashboard.id);
      setActionError(null);
      try {
        await deleteMonitoringDashboard(dashboard.id);
        if (activeDashboard?.id === dashboard.id) {
          setActiveDashboard(null);
          setActiveScope(null);
        }
        await loadCatalog();
      } catch (err: unknown) {
        setActionError(err instanceof Error ? err.message : 'Failed to delete dashboard');
      } finally {
        setBusyActionId(null);
      }
    },
    [activeDashboard?.id, canWriteDashboards, loadCatalog],
  );

  const handleOpenDashboardFromViewer = useCallback(
    (dashboardUid: string, scope?: DashboardInitialScope) => {
      void openDashboardByIdOrUid(dashboardUid, scope ?? null);
    },
    [openDashboardByIdOrUid],
  );

  if (openingDashboard) {
    return (
      <div className="mx-auto flex w-full max-w-7xl flex-col gap-4 p-4 sm:p-6">
        <div className="flex items-center gap-2">
          <Button variant="secondary" size="xs" onClick={handleBackToCatalog}>
            Back
          </Button>
          <span className="text-xs font-medium text-on-bg-secondary">Loading dashboard…</span>
        </div>
        <div className="grid grid-cols-1 gap-3 lg:grid-cols-2">
          <Sheet className="p-4">
            <Skeleton className="mb-3 h-5 w-1/3" />
            <Skeleton className="h-44 w-full" />
          </Sheet>
          <Sheet className="p-4">
            <Skeleton className="mb-3 h-5 w-1/3" />
            <Skeleton className="h-44 w-full" />
          </Sheet>
        </div>
      </div>
    );
  }

  if (openError && !activeDashboard) {
    return (
      <div className="mx-auto flex w-full max-w-3xl flex-col gap-3 p-4 sm:p-6">
        <InlineNotice
          tone="error"
          title="Unable to open dashboard"
          action={
            <Button variant="secondary" size="xs" onClick={handleBackToCatalog}>
              Back to Catalog
            </Button>
          }
        >
          {openError}
        </InlineNotice>
      </div>
    );
  }

  if (activeDashboard) {
    return (
      <div className="flex min-h-full flex-col">
        {actionError && (
          <div className="px-4 pt-3">
            <InlineNotice tone="error" title="Dashboard action failed">
              {actionError}
            </InlineNotice>
          </div>
        )}
        {importNoticeWarnings.length > 0 && (
          <div className="px-4 pt-3">
            <InlineNotice
              tone="warning"
              title={`Imported with ${importNoticeWarnings.length} ${
                importNoticeWarnings.length === 1 ? 'warning' : 'warnings'
              }`}
              action={
                <Button variant="secondary" size="xs" onClick={() => setImportNoticeWarnings([])}>
                  Dismiss
                </Button>
              }
            >
              <ul className="mt-1 list-disc space-y-0.5 pl-4 text-xs">
                {importNoticeWarnings.slice(0, 8).map((warning) => (
                  <li
                    key={`${warning.code}-${warning.path}-${warning.panel_id ?? ''}-${warning.message}`}
                  >
                    {warning.panel_title ? `${warning.panel_title}: ` : ''}
                    {warning.message}
                  </li>
                ))}
                {importNoticeWarnings.length > 8 && (
                  <li>
                    And {importNoticeWarnings.length - 8} more{' '}
                    {importNoticeWarnings.length - 8 === 1 ? 'warning' : 'warnings'}.
                  </li>
                )}
              </ul>
            </InlineNotice>
          </div>
        )}
        <DashboardViewer
          dashboard={activeDashboard}
          devices={devices}
          areas={areas}
          savedMaps={savedMaps}
          datasources={datasources}
          canReadLogs={canReadLogs}
          canWriteDashboards={canWriteDashboards}
          canReadSystemMetrics={canReadSystemMetrics}
          cloning={busyActionId === activeDashboard.id}
          saving={saving}
          startEditing={startEditing}
          isNewDraft={isNewDraft}
          initialScope={activeScope}
          onBack={handleBackToCatalog}
          onClone={(d) => {
            void handleCloneDashboard(d, false);
          }}
          onCloneAndEdit={(d) => {
            void handleCloneDashboard(d, true);
          }}
          onExport={(d) => {
            void handleExportDashboard(d);
          }}
          onSave={handleSaveDashboard}
          onDiscardNew={handleDiscardNew}
          onOpenDashboard={handleOpenDashboardFromViewer}
          onOpenLogs={onOpenLogs}
          onOpenMetrics={onOpenMetrics}
        />
      </div>
    );
  }

  return (
    <div className="flex flex-col">
      {actionError && (
        <div className="mx-auto w-full max-w-7xl px-4 pt-4 sm:px-6">
          <InlineNotice tone="error" title="Dashboard action failed">
            {actionError}
          </InlineNotice>
        </div>
      )}
      <DashboardCatalog
        dashboards={dashboards}
        folders={folders}
        loading={catalogLoading}
        error={catalogError}
        canReadSystemMetrics={canReadSystemMetrics}
        canWriteDashboards={canWriteDashboards}
        busyActionId={busyActionId}
        onOpen={handleOpenFromCatalog}
        onClone={(d) => {
          void handleCloneDashboard(d, false);
        }}
        onCloneAndEdit={(d) => {
          void handleCloneDashboard(d, true);
        }}
        onExport={(d) => {
          void handleExportDashboard(d);
        }}
        onNewDashboard={handleNewDashboard}
        onImportJson={() => setImportModalOpen(true)}
        onDelete={handleDeleteDashboard}
        onRefresh={() => {
          void loadCatalog();
        }}
      />
      {importModalOpen && (
        <Suspense fallback={null}>
          <LazyDashboardImportModal
            open={importModalOpen}
            onClose={() => setImportModalOpen(false)}
            onImported={handleImported}
          />
        </Suspense>
      )}
    </div>
  );
}
