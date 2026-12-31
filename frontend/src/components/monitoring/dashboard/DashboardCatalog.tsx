/**
 * Filterable catalog of built-in and custom Monitoring Dashboards with RBAC-gated
 * Clone and Delete actions and Pine Spec Sheet hairline cards.
 */
import { useMemo, useState } from 'react';
import type { MonitoringDashboardSummary } from '../../../api/monitoringDashboards';
import { ConfirmDialog } from '../../ConfirmDialog';
import { MaterialIcon } from '../../MaterialIcon';
import {
  Badge,
  Button,
  EmptyState,
  IconButton,
  InlineNotice,
  Input,
  Sheet,
  Skeleton,
} from '../../ui';

type ScopeFilter = 'all' | 'builtin' | 'custom';

export interface DashboardCatalogProps {
  dashboards: MonitoringDashboardSummary[];
  folders: string[];
  loading: boolean;
  error: string | null;
  canReadSystemMetrics: boolean;
  canWriteDashboards: boolean;
  busyActionId?: string | null;
  onOpen: (dashboard: MonitoringDashboardSummary) => void;
  onClone: (dashboard: MonitoringDashboardSummary) => void;
  onCloneAndEdit?: (dashboard: MonitoringDashboardSummary) => void;
  onExport?: (dashboard: MonitoringDashboardSummary) => void;
  onNewDashboard?: () => void;
  onImportJson?: () => void;
  onDelete: (dashboard: MonitoringDashboardSummary) => Promise<void> | void;
  onRefresh: () => void;
}

/** Renders the searchable, filterable catalog of built-in presets and custom dashboards. */
export function DashboardCatalog({
  dashboards,
  folders,
  loading,
  error,
  canReadSystemMetrics,
  canWriteDashboards,
  busyActionId = null,
  onOpen,
  onClone,
  onCloneAndEdit,
  onExport,
  onNewDashboard,
  onImportJson,
  onDelete,
  onRefresh,
}: DashboardCatalogProps) {
  const [search, setSearch] = useState('');
  const [scope, setScope] = useState<ScopeFilter>('all');
  const [selectedFolder, setSelectedFolder] = useState<string>('all');
  const [deleteTarget, setDeleteTarget] = useState<MonitoringDashboardSummary | null>(null);
  const [deleting, setDeleting] = useState(false);

  const visibleDashboards = useMemo(
    () =>
      dashboards.filter(
        (item) => item.required_permission !== 'monitoring:system:read' || canReadSystemMetrics,
      ),
    [canReadSystemMetrics, dashboards],
  );

  const availableFolders = useMemo(() => {
    const folderSet = new Set<string>();
    for (const item of visibleDashboards) {
      if (item.folder?.trim()) {
        folderSet.add(item.folder.trim());
      }
    }
    for (const folder of folders) {
      const trimmed = folder.trim();
      if (trimmed && visibleDashboards.some((d) => d.folder === trimmed)) {
        folderSet.add(trimmed);
      }
    }
    return Array.from(folderSet).sort((a, b) => a.localeCompare(b));
  }, [folders, visibleDashboards]);

  const filteredDashboards = useMemo(() => {
    const query = search.trim().toLowerCase();
    return visibleDashboards.filter((item) => {
      if (scope === 'builtin' && !item.is_builtin) return false;
      if (scope === 'custom' && item.is_builtin) return false;
      if (selectedFolder !== 'all' && item.folder !== selectedFolder) return false;
      if (!query) return true;
      const haystacks = [item.title, item.description, item.folder, item.uid, ...(item.tags ?? [])];
      return haystacks.some((val) => val?.toLowerCase().includes(query));
    });
  }, [scope, search, selectedFolder, visibleDashboards]);

  const handleConfirmDelete = async () => {
    if (!deleteTarget) return;
    setDeleting(true);
    try {
      await onDelete(deleteTarget);
      setDeleteTarget(null);
    } finally {
      setDeleting(false);
    }
  };

  const pillClass = (active: boolean) =>
    `inline-flex items-center rounded-md border px-2.5 py-1 text-xs font-medium transition-colors ${
      active
        ? 'border-primary-border bg-primary-soft text-primary'
        : 'border-outline bg-surface text-on-bg-secondary hover:border-outline-strong hover:text-on-bg'
    }`;

  return (
    <div className="mx-auto flex w-full max-w-7xl flex-col gap-4 p-4 sm:p-6">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h2 className="text-base font-semibold tracking-tight text-on-bg">
            Monitoring Dashboards
          </h2>
          <p className="mt-0.5 text-xs text-on-bg-secondary">
            Built-in operational presets and custom telemetry views.
          </p>
        </div>

        <div className="flex flex-wrap items-center gap-2">
          <Button
            variant="secondary"
            size="sm"
            leftIcon={<MaterialIcon name="refresh" size={15} />}
            onClick={onRefresh}
            disabled={loading}
          >
            Refresh
          </Button>

          {canWriteDashboards && onImportJson && (
            <Button
              variant="secondary"
              size="sm"
              leftIcon={<MaterialIcon name="description" size={15} />}
              onClick={onImportJson}
            >
              Import JSON
            </Button>
          )}

          {canWriteDashboards && onNewDashboard && (
            <Button
              variant="primary"
              size="sm"
              leftIcon={<MaterialIcon name="add" size={15} />}
              onClick={onNewDashboard}
            >
              New Dashboard
            </Button>
          )}
        </div>
      </div>

      <Sheet className="flex flex-col gap-3 p-3.5">
        <div className="flex flex-wrap items-center gap-3">
          <div className="relative min-w-[220px] flex-1">
            <span className="pointer-events-none absolute inset-y-0 left-2.5 flex items-center text-on-bg-muted">
              <MaterialIcon name="search" size={16} />
            </span>
            <Input
              aria-label="Search dashboards"
              value={search}
              onChange={(e) => setSearch(e.target.value)}
              placeholder="Search dashboards by title, tag, or folder…"
              className="pl-8 pr-8"
            />
            {search && (
              <button
                type="button"
                aria-label="Clear search"
                onClick={() => setSearch('')}
                className="absolute inset-y-0 right-2 flex items-center text-on-bg-muted hover:text-on-bg"
              >
                <MaterialIcon name="close" size={15} />
              </button>
            )}
          </div>

          <div role="group" aria-label="Dashboard scope" className="flex items-center gap-1.5">
            {(
              [
                { id: 'all', label: 'All' },
                { id: 'builtin', label: 'Built-in' },
                { id: 'custom', label: 'Custom' },
              ] as const
            ).map((option) => (
              <button
                key={option.id}
                type="button"
                aria-pressed={scope === option.id}
                onClick={() => setScope(option.id)}
                className={pillClass(scope === option.id)}
              >
                {option.label}
              </button>
            ))}
          </div>
        </div>

        {availableFolders.length > 0 && (
          <div
            role="group"
            aria-label="Dashboard folders"
            className="flex flex-wrap items-center gap-1.5 border-t border-outline/70 pt-2.5"
          >
            <span className="mr-1 text-[11px] font-medium text-on-bg-muted">Folders:</span>
            <button
              type="button"
              aria-pressed={selectedFolder === 'all'}
              onClick={() => setSelectedFolder('all')}
              className={pillClass(selectedFolder === 'all')}
            >
              All folders
            </button>
            {availableFolders.map((folder) => (
              <button
                key={folder}
                type="button"
                aria-pressed={selectedFolder === folder}
                onClick={() => setSelectedFolder(folder)}
                className={pillClass(selectedFolder === folder)}
              >
                {folder}
              </button>
            ))}
          </div>
        )}
      </Sheet>

      {error && (
        <InlineNotice
          tone="error"
          title="Failed to load dashboards"
          action={
            <Button variant="secondary" size="xs" onClick={onRefresh}>
              Retry
            </Button>
          }
        >
          {error}
        </InlineNotice>
      )}

      {loading && dashboards.length === 0 ? (
        <div className="grid grid-cols-1 gap-3 md:grid-cols-2 xl:grid-cols-3">
          {[0, 1, 2, 3].map((slot) => (
            <Sheet key={slot} className="flex flex-col gap-3 p-4">
              <Skeleton className="h-5 w-2/3" />
              <Skeleton className="h-10 w-full" />
              <Skeleton className="h-6 w-1/2" />
            </Sheet>
          ))}
        </div>
      ) : filteredDashboards.length === 0 ? (
        <EmptyState
          icon="grid_4x4"
          title={
            visibleDashboards.length === 0 ? 'No dashboards available' : 'No matching dashboards'
          }
          description={
            visibleDashboards.length === 0
              ? 'Built-in operational dashboards will appear here once initialized.'
              : 'Try clearing your search term or switching scope and folder filters.'
          }
        />
      ) : (
        <div className="grid grid-cols-1 gap-3 md:grid-cols-2 xl:grid-cols-3">
          {filteredDashboards.map((dashboard) => {
            const isBusy = busyActionId === dashboard.id || busyActionId === dashboard.uid;
            const panelCount = dashboard.panel_count ?? 0;

            return (
              <Sheet
                key={dashboard.id}
                className="flex flex-col justify-between gap-3 p-4 transition-colors hover:border-outline-strong"
              >
                <div className="flex flex-col gap-2">
                  <div className="flex items-start justify-between gap-2">
                    <div className="min-w-0">
                      <h3 className="truncate text-sm font-semibold text-on-bg">
                        {dashboard.title}
                      </h3>
                      <p className="mt-0.5 text-[11px] text-on-bg-muted">{dashboard.folder}</p>
                    </div>
                    <Badge tone={dashboard.is_builtin ? 'primary' : 'neutral'}>
                      {dashboard.is_builtin ? 'Built-in' : 'Custom'}
                    </Badge>
                  </div>

                  {dashboard.description && (
                    <p className="line-clamp-2 text-xs leading-relaxed text-on-bg-secondary">
                      {dashboard.description}
                    </p>
                  )}

                  <div className="flex flex-wrap items-center gap-1.5 pt-0.5">
                    <Badge tone="neutral" mono>
                      {panelCount} {panelCount === 1 ? 'panel' : 'panels'}
                    </Badge>
                    {(dashboard.tags ?? []).slice(0, 4).map((tag) => (
                      <Badge key={tag} tone="neutral">
                        {tag}
                      </Badge>
                    ))}
                  </div>
                </div>

                <div className="flex items-center justify-between gap-2 border-t border-outline/70 pt-3">
                  <Button
                    variant="primary"
                    size="xs"
                    leftIcon={<MaterialIcon name="grid_4x4" size={14} />}
                    onClick={() => onOpen(dashboard)}
                    disabled={isBusy}
                  >
                    Open
                  </Button>

                  <div className="flex flex-wrap items-center gap-1.5">
                    {onExport && (
                      <IconButton
                        variant="secondary"
                        size="sm"
                        aria-label="Export JSON"
                        title="Export JSON"
                        onClick={() => onExport(dashboard)}
                        disabled={isBusy}
                      >
                        <MaterialIcon name="download" size={15} />
                      </IconButton>
                    )}

                    {canWriteDashboards && dashboard.is_builtin && onCloneAndEdit && (
                      <Button
                        variant="secondary"
                        size="xs"
                        leftIcon={<MaterialIcon name="edit" size={14} />}
                        onClick={() => onCloneAndEdit(dashboard)}
                        disabled={isBusy}
                      >
                        Clone & Edit
                      </Button>
                    )}

                    {canWriteDashboards && (
                      <Button
                        variant="secondary"
                        size="xs"
                        leftIcon={<MaterialIcon name="content_copy" size={14} />}
                        onClick={() => onClone(dashboard)}
                        disabled={isBusy}
                        loading={isBusy}
                      >
                        Clone
                      </Button>
                    )}

                    {canWriteDashboards && !dashboard.is_builtin && (
                      <Button
                        variant="danger"
                        size="xs"
                        leftIcon={<MaterialIcon name="delete" size={14} />}
                        onClick={() => setDeleteTarget(dashboard)}
                        disabled={isBusy}
                      >
                        Delete
                      </Button>
                    )}
                  </div>
                </div>
              </Sheet>
            );
          })}
        </div>
      )}

      <ConfirmDialog
        open={deleteTarget !== null}
        title="Delete custom dashboard"
        message={
          deleteTarget ? `Delete "${deleteTarget.title}"? This action cannot be undone.` : ''
        }
        confirmLabel="Delete"
        tone="danger"
        busy={deleting}
        onConfirm={() => {
          void handleConfirmDelete();
        }}
        onCancel={() => {
          if (!deleting) setDeleteTarget(null);
        }}
      />
    </div>
  );
}
