/**
 * Monitoring Datasources Management panel (Milestone 3, gated on datasources:manage).
 * Groups Metrics & Logs datasources into flat Sheets with per-row live connection tests,
 * default switching, Create/Edit modal, ConfirmDialog deletion, and legacy Prometheus prefill.
 */
import { useMemo, useState } from 'react';
import {
  type ConnectionTestResult,
  type CreateDatasourceInput,
  type DatasourceAuthType,
  type DatasourceType,
  deleteMonitoringDatasource,
  type MonitoringDatasource,
  testMonitoringDatasource,
  updateMonitoringDatasource,
} from '../../api/monitoringDatasources';
import { ConfirmDialog } from '../ConfirmDialog';
import { MaterialIcon } from '../MaterialIcon';
import {
  Badge,
  Button,
  EmptyState,
  IconButton,
  InlineNotice,
  Sheet,
  SheetHeader,
  Skeleton,
  StatusBadge,
} from '../ui';
import { DatasourceFormModal } from './DatasourceFormModal';

export interface DatasourcesPanelProps {
  datasources: MonitoringDatasource[];
  legacyPrometheusUrl?: string;
  loading: boolean;
  error: string | null;
  onRefresh: () => Promise<void>;
  onOpenSyslogSettings?: () => void;
}

const TYPE_LABELS: Record<DatasourceType, string> = {
  victoriametrics: 'VictoriaMetrics',
  prometheus: 'Prometheus',
  victorialogs: 'VictoriaLogs',
  loki: 'Loki',
};

const AUTH_LABELS: Record<DatasourceAuthType, string> = {
  none: 'None',
  basic: 'Basic Auth',
  bearer: 'Bearer Token',
  header: 'Custom Headers',
};

/** Renders the Metrics & Logs Datasources management workspace. */
export function DatasourcesPanel({
  datasources,
  legacyPrometheusUrl,
  loading,
  error,
  onRefresh,
  onOpenSyslogSettings,
}: DatasourcesPanelProps) {
  const [modalOpen, setModalOpen] = useState(false);
  const [editing, setEditing] = useState<MonitoringDatasource | null>(null);
  const [prefill, setPrefill] = useState<Partial<CreateDatasourceInput> | null>(null);

  const [deleting, setDeleting] = useState<MonitoringDatasource | null>(null);
  const [deleteBusy, setDeleteBusy] = useState(false);
  const [actionError, setActionError] = useState<string | null>(null);
  const [settingDefaultId, setSettingDefaultId] = useState<string | null>(null);
  const [testingIds, setTestingIds] = useState<Set<string>>(() => new Set());
  const [testResults, setTestResults] = useState<Record<string, ConnectionTestResult>>({});

  const metricsDatasources = useMemo(
    () => datasources.filter((d) => d.kind === 'metrics'),
    [datasources],
  );
  const logsDatasources = useMemo(
    () => datasources.filter((d) => d.kind === 'logs'),
    [datasources],
  );

  const showLegacyBanner = useMemo(() => {
    const trimmed = legacyPrometheusUrl?.trim().replace(/\/+$/, '');
    if (!trimmed) return false;
    return !metricsDatasources.some(
      (ds) => ds.url.trim().replace(/\/+$/, '').toLowerCase() === trimmed.toLowerCase(),
    );
  }, [legacyPrometheusUrl, metricsDatasources]);

  const handleOpenCreate = (nextPrefill: Partial<CreateDatasourceInput> | null = null) => {
    setEditing(null);
    setPrefill(nextPrefill);
    setModalOpen(true);
  };

  const handleOpenEdit = (ds: MonitoringDatasource) => {
    setPrefill(null);
    setEditing(ds);
    setModalOpen(true);
  };

  const handleTestRow = async (ds: MonitoringDatasource) => {
    setActionError(null);
    setTestingIds((prev) => new Set(prev).add(ds.id));
    try {
      const result = await testMonitoringDatasource(ds.id);
      setTestResults((prev) => ({ ...prev, [ds.id]: result }));
    } catch (err: unknown) {
      setTestResults((prev) => ({
        ...prev,
        [ds.id]: {
          ok: false,
          status: 'error',
          latency_ms: 0,
          message: err instanceof Error ? err.message : 'Connection test failed',
        },
      }));
    } finally {
      setTestingIds((prev) => {
        const next = new Set(prev);
        next.delete(ds.id);
        return next;
      });
    }
  };

  const handleSetDefault = async (ds: MonitoringDatasource) => {
    setActionError(null);
    setSettingDefaultId(ds.id);
    try {
      await updateMonitoringDatasource(ds.id, { is_default: true });
      await onRefresh();
    } catch (err: unknown) {
      setActionError(err instanceof Error ? err.message : 'Failed to update default datasource');
    } finally {
      setSettingDefaultId(null);
    }
  };

  const handleConfirmDelete = async () => {
    if (!deleting) return;
    setActionError(null);
    setDeleteBusy(true);
    try {
      await deleteMonitoringDatasource(deleting.id);
      setDeleting(null);
      await onRefresh();
    } catch (err: unknown) {
      setActionError(err instanceof Error ? err.message : 'Failed to delete datasource');
    } finally {
      setDeleteBusy(false);
    }
  };

  const renderDatasourceList = (items: MonitoringDatasource[], emptyTitle: string) => {
    if (loading && items.length === 0) {
      return (
        <div className="space-y-2 p-4">
          <Skeleton className="h-14 w-full" />
          <Skeleton className="h-14 w-full" />
        </div>
      );
    }

    if (items.length === 0) {
      return (
        <div className="p-4">
          <EmptyState
            icon="dns"
            title={emptyTitle}
            description="Add an external datasource or configure the bundled backend URL in server settings."
          />
        </div>
      );
    }

    return (
      <div className="divide-y divide-outline">
        {items.map((ds) => {
          const testing = testingIds.has(ds.id);
          const testRes = testResults[ds.id];
          return (
            <div key={ds.id} className="space-y-2 px-4 py-3">
              <div className="flex flex-wrap items-center justify-between gap-3">
                <div className="min-w-0 flex-1 space-y-1">
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="text-on-bg-secondary">
                      <MaterialIcon
                        name={ds.kind === 'metrics' ? 'speed' : 'description'}
                        size={16}
                      />
                    </span>
                    <span className="text-sm font-semibold text-on-bg">{ds.name}</span>
                    <Badge tone="neutral">{TYPE_LABELS[ds.type]}</Badge>
                    {ds.is_system && <Badge tone="neutral">System (Bundled)</Badge>}
                    {ds.is_default && <Badge tone="primary">Default</Badge>}
                    {!ds.configured && <Badge tone="warning">Unconfigured</Badge>}
                  </div>

                  <div className="flex flex-wrap items-center gap-2.5 text-xs text-on-bg-secondary">
                    <span className="max-w-md truncate font-mono">
                      {ds.url || 'Not configured'}
                    </span>
                    <Badge tone="neutral">{AUTH_LABELS[ds.auth_type]}</Badge>
                    {ds.has_secret && (
                      <span className="inline-flex items-center gap-1 text-[11px] text-on-bg-muted">
                        <MaterialIcon name="lock" size={12} />
                        <span>Credentials saved</span>
                      </span>
                    )}
                    {ds.is_system && (
                      <span className="text-[11px] text-on-bg-muted">
                        Managed by server configuration
                      </span>
                    )}
                  </div>
                </div>

                <div className="flex flex-wrap items-center gap-1.5">
                  <Button
                    variant="secondary"
                    size="xs"
                    loading={testing}
                    leftIcon={<MaterialIcon name="sync" size={14} />}
                    onClick={() => void handleTestRow(ds)}
                  >
                    Test Connection
                  </Button>

                  {!ds.is_default && (
                    <Button
                      variant="ghost"
                      size="xs"
                      loading={settingDefaultId === ds.id}
                      onClick={() => void handleSetDefault(ds)}
                    >
                      Set Default
                    </Button>
                  )}

                  {!ds.is_system && (
                    <>
                      <IconButton
                        variant="ghost"
                        size="sm"
                        aria-label={`Edit datasource ${ds.name}`}
                        title="Edit datasource"
                        onClick={() => handleOpenEdit(ds)}
                      >
                        <MaterialIcon name="edit" size={16} />
                      </IconButton>
                      <IconButton
                        variant="ghost"
                        size="sm"
                        aria-label={`Delete datasource ${ds.name}`}
                        title="Delete datasource"
                        onClick={() => setDeleting(ds)}
                      >
                        <MaterialIcon name="delete" size={16} />
                      </IconButton>
                    </>
                  )}
                </div>
              </div>

              {testRes && (
                <div className="flex flex-wrap items-center gap-2 rounded-md border border-outline bg-surface-container px-2.5 py-1.5 text-xs">
                  <StatusBadge
                    status={testRes.ok ? 'ok' : 'down'}
                    label={testRes.ok ? 'Healthy' : 'Failed'}
                  />
                  <span className="font-mono theia-tabular text-on-bg-secondary">
                    {testRes.latency_ms} ms
                  </span>
                  {testRes.version && (
                    <Badge tone="neutral" mono>
                      v{testRes.version}
                    </Badge>
                  )}
                  {testRes.message && (
                    <span className="min-w-0 truncate text-on-bg-secondary">{testRes.message}</span>
                  )}
                </div>
              )}
            </div>
          );
        })}
      </div>
    );
  };

  return (
    <div className="mx-auto flex w-full max-w-[1240px] flex-col gap-4 p-4">
      {/* Header action strip */}
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h2 className="text-base font-semibold text-on-bg">Monitoring Datasources</h2>
          <p className="mt-0.5 text-xs text-on-bg-secondary">
            Manage bundled VictoriaMetrics/VictoriaLogs and external Prometheus, VictoriaMetrics,
            VictoriaLogs, or Loki endpoints.
          </p>
        </div>

        <div className="flex flex-wrap items-center gap-2">
          <Button
            variant="primary"
            size="sm"
            leftIcon={<MaterialIcon name="add" size={16} />}
            onClick={() => handleOpenCreate()}
          >
            Add Datasource
          </Button>
          <Button
            variant="secondary"
            size="sm"
            loading={loading}
            leftIcon={<MaterialIcon name="refresh" size={16} />}
            onClick={() => void onRefresh()}
          >
            Refresh
          </Button>
          {onOpenSyslogSettings && (
            <Button
              variant="secondary"
              size="sm"
              leftIcon={<MaterialIcon name="settings" size={16} />}
              onClick={onOpenSyslogSettings}
            >
              Syslog Settings
            </Button>
          )}
        </div>
      </div>

      {error && (
        <InlineNotice tone="error" title="Could not load datasources">
          {error}
        </InlineNotice>
      )}
      {actionError && (
        <InlineNotice tone="error" title="Datasource action failed">
          {actionError}
        </InlineNotice>
      )}

      {/* Optional legacy Prometheus URL one-click prefill banner */}
      {showLegacyBanner && legacyPrometheusUrl && (
        <InlineNotice
          tone="info"
          title="Legacy Prometheus URL detected"
          action={
            <Button
              variant="secondary"
              size="xs"
              leftIcon={<MaterialIcon name="add" size={14} />}
              onClick={() =>
                handleOpenCreate({
                  name: 'Legacy Prometheus',
                  kind: 'metrics',
                  type: 'prometheus',
                  url: legacyPrometheusUrl,
                  auth_type: 'none',
                })
              }
            >
              Add as Datasource
            </Button>
          }
        >
          Found legacy Prometheus setting{' '}
          <span className="font-mono text-on-bg">{legacyPrometheusUrl}</span>. Import it as a
          managed Metrics datasource to query it directly in Metrics Explorer.
        </InlineNotice>
      )}

      {/* Metrics Datasources Sheet */}
      <Sheet>
        <SheetHeader
          title="Metrics Datasources"
          description="PromQL backends used by Metrics Explorer and topology metric drill-downs."
          actions={<Badge mono>{metricsDatasources.length}</Badge>}
        />
        {renderDatasourceList(metricsDatasources, 'No metrics datasources configured')}
      </Sheet>

      {/* Logs Datasources Sheet */}
      <Sheet>
        <SheetHeader
          title="Logs Datasources"
          description="VictoriaLogs and Loki backends used by Log Explorer."
          actions={<Badge mono>{logsDatasources.length}</Badge>}
        />
        {renderDatasourceList(logsDatasources, 'No logs datasources configured')}
      </Sheet>

      <DatasourceFormModal
        open={modalOpen}
        editing={editing}
        initialPrefill={prefill}
        onClose={() => {
          setModalOpen(false);
          setEditing(null);
          setPrefill(null);
        }}
        onSaved={onRefresh}
      />

      <ConfirmDialog
        open={deleting !== null}
        title="Delete Datasource"
        message={
          deleting
            ? `Delete "${deleting.name}" (${deleting.url})? If this datasource is currently the default, Theia will automatically fall back to the bundled system datasource.`
            : ''
        }
        confirmLabel="Delete Datasource"
        tone="danger"
        busy={deleteBusy}
        onCancel={() => {
          if (!deleteBusy) setDeleting(null);
        }}
        onConfirm={() => void handleConfirmDelete()}
      />
    </div>
  );
}
