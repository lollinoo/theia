/**
 * Owns the one-time, label-blind node import workflow shown inside the Admin Area.
 */
import {
  type ChangeEvent,
  type FormEvent,
  memo,
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
} from 'react';
import {
  commitDeviceImport,
  type DeviceImportCommitResult,
  type DeviceImportConfiguration,
  type DeviceImportDiagnostic,
  type DeviceImportMetricsMode,
  DeviceImportPartialCommitError,
  type DeviceImportPreview,
  type DeviceImportPreviewTarget,
  type DeviceImportResult,
  type DeviceImportTopologyLayoutScope,
  fetchCanvasMapAreas,
  fetchCanvasMaps,
  fetchSNMPProfiles,
  previewDeviceImport,
} from '../api/client';
import type { Area, CanvasMap, SNMPProfile } from '../types/api';
import {
  buildImportedNodePlacementRequest,
  type ImportedNodePlacementRequest,
} from './canvas/importedNodePlacementRequest';

interface DeviceImportPanelProps {
  canReadCredentials: boolean;
  onOpenMap?: (map: CanvasMap, placementRequest?: ImportedNodePlacementRequest) => void;
}

type PendingAction = 'preview' | 'commit' | null;
type PreviewStatusFilter = 'all' | 'ready' | 'invalid' | 'skipped';
type ResultStatusFilter = 'all' | 'created' | 'failed' | 'skipped' | 'not_processed';

const MAX_IMPORT_FILE_BYTES = 2 * 1024 * 1024;
const TABLE_PAGE_SIZE = 100;

const metricsModes: Array<{
  value: DeviceImportMetricsMode;
  label: string;
  description: string;
  requiresCredentials: boolean;
}> = [
  {
    value: 'prometheus',
    label: 'Prometheus',
    description: 'Use each target as the Prometheus instance value.',
    requiresCredentials: false,
  },
  {
    value: 'prometheus_snmp_fallback',
    label: 'Prometheus with SNMP fallback',
    description: 'Prefer Prometheus and use the selected SNMP Profile as fallback.',
    requiresCredentials: true,
  },
  {
    value: 'snmp',
    label: 'SNMP Direct',
    description: 'Poll imported addresses directly with the selected SNMP Profile.',
    requiresCredentials: true,
  },
];

function errorMessage(error: unknown, fallback: string): string {
  return error instanceof Error ? error.message : fallback;
}

function profileVersion(profile: SNMPProfile): string {
  return `v${profile.snmp.version.replace(/^v/i, '')}`;
}

function statusLabel(status: DeviceImportPreviewTarget['status'] | DeviceImportResult['status']) {
  switch (status) {
    case 'ready':
      return 'Ready';
    case 'invalid':
      return 'Invalid';
    case 'skipped_duplicate_in_file':
      return 'Skipped duplicate in file';
    case 'skipped_existing':
      return 'Skipped existing';
    case 'created':
      return 'Created';
    case 'failed':
      return 'Failed';
    case 'not_processed':
      return 'Not processed';
  }
}

function statusClass(status: DeviceImportPreviewTarget['status'] | DeviceImportResult['status']) {
  switch (status) {
    case 'ready':
    case 'created':
      return 'border-success/40 bg-success/10 text-success';
    case 'invalid':
    case 'failed':
      return 'border-status-warning-border bg-status-warning-bg text-warning';
    case 'not_processed':
      return 'border-outline-strong bg-surface-container-high text-on-bg';
    default:
      return 'border-outline-subtle bg-surface-container text-on-bg-secondary';
  }
}

function SummaryGrid({
  testId,
  items,
}: {
  testId: string;
  items: Array<{ label: string; value: number }>;
}) {
  return (
    <dl data-testid={testId} className="grid gap-3 sm:grid-cols-2 lg:grid-cols-5">
      {items.map((item) => (
        <div
          key={item.label}
          className="rounded-lg border border-outline-subtle bg-surface-container px-4 py-3"
        >
          <dt className="text-xs font-medium text-on-bg-secondary">{item.label}</dt>
          <dd className="mt-1 text-2xl font-semibold tabular-nums text-on-bg">{item.value}</dd>
        </div>
      ))}
    </dl>
  );
}

function Diagnostics({ diagnostics }: { diagnostics: DeviceImportDiagnostic[] }) {
  if (diagnostics.length === 0) {
    return null;
  }
  return (
    <section
      aria-labelledby="device-import-diagnostics-title"
      className="rounded-lg border border-status-warning-border bg-status-warning-bg p-4"
    >
      <h3 id="device-import-diagnostics-title" className="text-sm font-semibold text-warning">
        File diagnostics
      </h3>
      <ul className="mt-2 list-disc space-y-1 pl-5 text-sm text-on-bg">
        {diagnostics.map((diagnostic) => (
          <li key={`${diagnostic.group_index}:${diagnostic.message}`}>
            Group {diagnostic.group_index + 1}: <span>{diagnostic.message}</span>
          </li>
        ))}
      </ul>
    </section>
  );
}

function matchesPreviewFilter(
  status: DeviceImportPreviewTarget['status'],
  filter: PreviewStatusFilter,
): boolean {
  switch (filter) {
    case 'all':
      return true;
    case 'ready':
      return status === 'ready';
    case 'invalid':
      return status === 'invalid';
    case 'skipped':
      return status === 'skipped_existing' || status === 'skipped_duplicate_in_file';
  }
}

function matchesResultFilter(
  status: DeviceImportResult['status'],
  filter: ResultStatusFilter,
): boolean {
  switch (filter) {
    case 'all':
      return true;
    case 'created':
      return status === 'created';
    case 'failed':
      return status === 'failed';
    case 'skipped':
      return (
        status === 'skipped_existing' ||
        status === 'skipped_duplicate_in_file' ||
        status === 'invalid'
      );
    case 'not_processed':
      return status === 'not_processed';
  }
}

function TablePaginationBar({
  totalCount,
  page,
  totalPages,
  startIndex,
  endIndex,
  onPageChange,
}: {
  totalCount: number;
  page: number;
  totalPages: number;
  startIndex: number;
  endIndex: number;
  onPageChange: (nextPage: number) => void;
}) {
  if (totalPages <= 1) {
    return null;
  }

  return (
    <div className="flex flex-wrap items-center justify-between gap-2 border-t border-outline-subtle bg-surface-container px-3 py-2 text-xs text-on-bg-secondary">
      <span className="tabular-nums">
        Showing {startIndex + 1}–{endIndex} of {totalCount}
      </span>
      <div className="flex items-center gap-2">
        <button
          type="button"
          disabled={page <= 1}
          onClick={() => onPageChange(page - 1)}
          className="rounded-md border border-outline-subtle bg-surface px-2.5 py-1 text-xs font-medium text-on-bg hover:bg-surface-container-high disabled:cursor-not-allowed disabled:opacity-50"
        >
          Previous
        </button>
        <span className="tabular-nums">
          Page {page} of {totalPages}
        </span>
        <button
          type="button"
          disabled={page >= totalPages}
          onClick={() => onPageChange(page + 1)}
          className="rounded-md border border-outline-subtle bg-surface px-2.5 py-1 text-xs font-medium text-on-bg hover:bg-surface-container-high disabled:cursor-not-allowed disabled:opacity-50"
        >
          Next
        </button>
      </div>
    </div>
  );
}

const TargetTable = memo(function TargetTable({
  targets,
}: {
  targets: DeviceImportPreviewTarget[];
}) {
  const [statusFilter, setStatusFilter] = useState<PreviewStatusFilter>('all');
  const [page, setPage] = useState(1);

  useEffect(() => {
    setStatusFilter('all');
    setPage(1);
  }, [targets]);

  const counts = useMemo(() => {
    let ready = 0;
    let invalid = 0;
    let skipped = 0;
    for (const target of targets) {
      if (target.status === 'ready') ready += 1;
      else if (target.status === 'invalid') invalid += 1;
      else skipped += 1;
    }
    return { all: targets.length, ready, invalid, skipped };
  }, [targets]);

  const filteredTargets = useMemo(
    () =>
      statusFilter === 'all'
        ? targets
        : targets.filter((target) => matchesPreviewFilter(target.status, statusFilter)),
    [targets, statusFilter],
  );

  const totalPages = Math.max(1, Math.ceil(filteredTargets.length / TABLE_PAGE_SIZE));
  const safePage = Math.min(page, totalPages);
  const startIndex = (safePage - 1) * TABLE_PAGE_SIZE;
  const pageTargets = filteredTargets.slice(startIndex, startIndex + TABLE_PAGE_SIZE);
  const endIndex = startIndex + pageTargets.length;

  const filterOptions: Array<{ value: PreviewStatusFilter; label: string; count: number }> = [
    { value: 'all', label: 'All', count: counts.all },
    { value: 'ready', label: 'Ready', count: counts.ready },
    { value: 'invalid', label: 'Invalid', count: counts.invalid },
    { value: 'skipped', label: 'Skipped', count: counts.skipped },
  ];

  return (
    <div className="space-y-2">
      <div className="flex flex-wrap items-center gap-1.5" role="group" aria-label="Filter targets">
        {filterOptions.map((option) => (
          <button
            key={option.value}
            type="button"
            aria-pressed={statusFilter === option.value}
            onClick={() => {
              setStatusFilter(option.value);
              setPage(1);
            }}
            className={`rounded-full border px-2.5 py-1 text-xs font-medium transition-colors ${
              statusFilter === option.value
                ? 'border-primary-border bg-primary-soft text-primary'
                : 'border-outline-subtle bg-surface-container text-on-bg-secondary hover:bg-surface-container-high'
            }`}
          >
            {option.label} ({option.count})
          </button>
        ))}
      </div>
      <div className="overflow-x-auto rounded-lg border border-outline-subtle bg-surface">
        <table className="w-full min-w-[48rem] text-sm">
          <thead className="bg-surface-container text-left text-xs uppercase text-on-bg-secondary">
            <tr>
              <th className="px-3 py-2 font-semibold">Location</th>
              <th className="px-3 py-2 font-semibold">Target</th>
              <th className="px-3 py-2 font-semibold">Address</th>
              <th className="px-3 py-2 font-semibold">Status</th>
              <th className="px-3 py-2 font-semibold">Detail</th>
            </tr>
          </thead>
          <tbody>
            {pageTargets.length === 0 ? (
              <tr className="border-t border-outline-subtle">
                <td colSpan={5} className="px-3 py-4 text-center text-xs text-on-bg-secondary">
                  No targets match the selected filter.
                </td>
              </tr>
            ) : (
              pageTargets.map((target) => (
                <tr
                  key={`${target.group_index}:${target.item_index}`}
                  data-testid="device-import-preview-row"
                  className="border-t border-outline-subtle"
                >
                  <td className="px-3 py-3 text-xs tabular-nums text-on-bg-secondary">
                    {target.group_index + 1}:{target.item_index + 1}
                  </td>
                  <td data-testid="target-value" className="px-3 py-3 font-mono text-xs text-on-bg">
                    {target.target}
                  </td>
                  <td className="px-3 py-3 font-mono text-xs text-on-bg-secondary">
                    {target.address || '—'}
                  </td>
                  <td className="px-3 py-3">
                    <span
                      className={`inline-flex rounded-full border px-2 py-1 text-xs font-medium ${statusClass(
                        target.status,
                      )}`}
                    >
                      {statusLabel(target.status)}
                    </span>
                  </td>
                  <td className="px-3 py-3 text-on-bg-secondary">{target.message || '—'}</td>
                </tr>
              ))
            )}
          </tbody>
        </table>
        <TablePaginationBar
          totalCount={filteredTargets.length}
          page={safePage}
          totalPages={totalPages}
          startIndex={startIndex}
          endIndex={endIndex}
          onPageChange={setPage}
        />
      </div>
    </div>
  );
});

const ResultTable = memo(function ResultTable({ results }: { results: DeviceImportResult[] }) {
  const [statusFilter, setStatusFilter] = useState<ResultStatusFilter>('all');
  const [page, setPage] = useState(1);

  useEffect(() => {
    setStatusFilter('all');
    setPage(1);
  }, [results]);

  const counts = useMemo(() => {
    let created = 0;
    let failed = 0;
    let skipped = 0;
    let notProcessed = 0;
    for (const row of results) {
      if (row.status === 'created') created += 1;
      else if (row.status === 'failed') failed += 1;
      else if (row.status === 'not_processed') notProcessed += 1;
      else skipped += 1;
    }
    return { all: results.length, created, failed, skipped, not_processed: notProcessed };
  }, [results]);

  const filteredResults = useMemo(
    () =>
      statusFilter === 'all'
        ? results
        : results.filter((row) => matchesResultFilter(row.status, statusFilter)),
    [results, statusFilter],
  );

  const totalPages = Math.max(1, Math.ceil(filteredResults.length / TABLE_PAGE_SIZE));
  const safePage = Math.min(page, totalPages);
  const startIndex = (safePage - 1) * TABLE_PAGE_SIZE;
  const pageResults = filteredResults.slice(startIndex, startIndex + TABLE_PAGE_SIZE);
  const endIndex = startIndex + pageResults.length;

  const filterOptions: Array<{ value: ResultStatusFilter; label: string; count: number }> = [
    { value: 'all', label: 'All', count: counts.all },
    { value: 'created', label: 'Created', count: counts.created },
    { value: 'failed', label: 'Failed', count: counts.failed },
    { value: 'skipped', label: 'Skipped', count: counts.skipped },
    { value: 'not_processed', label: 'Not processed', count: counts.not_processed },
  ];

  return (
    <div className="space-y-2">
      <div className="flex flex-wrap items-center gap-1.5" role="group" aria-label="Filter results">
        {filterOptions.map((option) => (
          <button
            key={option.value}
            type="button"
            aria-pressed={statusFilter === option.value}
            onClick={() => {
              setStatusFilter(option.value);
              setPage(1);
            }}
            className={`rounded-full border px-2.5 py-1 text-xs font-medium transition-colors ${
              statusFilter === option.value
                ? 'border-primary-border bg-primary-soft text-primary'
                : 'border-outline-subtle bg-surface-container text-on-bg-secondary hover:bg-surface-container-high'
            }`}
          >
            {option.label} ({option.count})
          </button>
        ))}
      </div>
      <div className="overflow-x-auto rounded-lg border border-outline-subtle bg-surface">
        <table className="w-full min-w-[48rem] text-sm">
          <thead className="bg-surface-container text-left text-xs uppercase text-on-bg-secondary">
            <tr>
              <th className="px-3 py-2 font-semibold">Location</th>
              <th className="px-3 py-2 font-semibold">Target</th>
              <th className="px-3 py-2 font-semibold">Address</th>
              <th className="px-3 py-2 font-semibold">Status</th>
              <th className="px-3 py-2 font-semibold">Detail</th>
            </tr>
          </thead>
          <tbody>
            {pageResults.length === 0 ? (
              <tr className="border-t border-outline-subtle">
                <td colSpan={5} className="px-3 py-4 text-center text-xs text-on-bg-secondary">
                  No results match the selected filter.
                </td>
              </tr>
            ) : (
              pageResults.map((result) => (
                <tr
                  key={`${result.group_index}:${result.item_index}`}
                  data-testid="device-import-result-row"
                  className="border-t border-outline-subtle"
                >
                  <td className="px-3 py-3 text-xs tabular-nums text-on-bg-secondary">
                    {result.group_index + 1}:{result.item_index + 1}
                  </td>
                  <td className="px-3 py-3 font-mono text-xs text-on-bg">{result.target}</td>
                  <td className="px-3 py-3 font-mono text-xs text-on-bg-secondary">
                    {result.address || '—'}
                  </td>
                  <td className="px-3 py-3">
                    <span
                      data-testid="result-status"
                      className={`inline-flex rounded-full border px-2 py-1 text-xs font-medium ${statusClass(
                        result.status,
                      )}`}
                    >
                      {statusLabel(result.status)}
                    </span>
                  </td>
                  <td className="px-3 py-3 text-on-bg-secondary">{result.message || '—'}</td>
                </tr>
              ))
            )}
          </tbody>
        </table>
        <TablePaginationBar
          totalCount={filteredResults.length}
          page={safePage}
          totalPages={totalPages}
          startIndex={startIndex}
          endIndex={endIndex}
          onPageChange={setPage}
        />
      </div>
    </div>
  );
});

/** Renders the permission-aware node import configuration, preview, and result stages. */
export function DeviceImportPanel({ canReadCredentials, onOpenMap }: DeviceImportPanelProps) {
  const [file, setFile] = useState<File | null>(null);
  const [fileInputRevision, setFileInputRevision] = useState(0);
  const [metricsMode, setMetricsMode] = useState<DeviceImportMetricsMode>('prometheus');
  const [mapId, setMapId] = useState('');
  const [areaId, setAreaId] = useState('');
  const [snmpProfileId, setSNMPProfileId] = useState('');
  const [topologyBootstrapEnabled, setTopologyBootstrapEnabled] = useState(true);
  const [topologyLayoutScope, setTopologyLayoutScope] =
    useState<DeviceImportTopologyLayoutScope>('preserve');
  const [maps, setMaps] = useState<CanvasMap[]>([]);
  const [areas, setAreas] = useState<Area[]>([]);
  const [profiles, setProfiles] = useState<SNMPProfile[]>([]);
  const [mapsLoading, setMapsLoading] = useState(true);
  const [areasLoading, setAreasLoading] = useState(false);
  const [profilesLoading, setProfilesLoading] = useState(canReadCredentials);
  const [mapsError, setMapsError] = useState<string | null>(null);
  const [profilesError, setProfilesError] = useState<string | null>(null);
  const [areasError, setAreasError] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [preview, setPreview] = useState<DeviceImportPreview | null>(null);
  const [result, setResult] = useState<DeviceImportCommitResult | null>(null);
  const [pendingAction, setPendingAction] = useState<PendingAction>(null);
  const requestInFlight = useRef(false);
  const configurationRevision = useRef(0);
  const mountedRef = useRef(true);
  const activeRequestControllerRef = useRef<AbortController | null>(null);

  const resourceError = mapsError ?? profilesError ?? areasError;
  const requiresSNMPProfile = metricsMode !== 'prometheus';
  const supportsTopologyBootstrap = metricsMode !== 'prometheus';
  const primaryMapId = maps.find((map) => map.is_default)?.id ?? '';
  const selectedMap = maps.find((map) => map.id === mapId) ?? null;

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      configurationRevision.current += 1;
      activeRequestControllerRef.current?.abort();
      activeRequestControllerRef.current = null;
      requestInFlight.current = false;
    };
  }, []);

  const invalidateOutcome = useCallback(() => {
    configurationRevision.current += 1;
    activeRequestControllerRef.current?.abort();
    activeRequestControllerRef.current = null;
    requestInFlight.current = false;
    setPendingAction(null);
    setPreview(null);
    setResult(null);
    setError(null);
  }, []);

  useEffect(() => {
    const controller = new AbortController();
    let ignore = false;
    setMapsLoading(true);
    setMapsError(null);
    void fetchCanvasMaps(controller.signal)
      .then((nextMaps) => {
        if (ignore || controller.signal.aborted) return;
        setMaps(nextMaps);
        setMapId(nextMaps.find((map) => map.is_default)?.id ?? '');
        setMapsError(null);
      })
      .catch((loadError) => {
        if (ignore || controller.signal.aborted) return;
        setMaps([]);
        setMapId('');
        setMapsError(errorMessage(loadError, 'Failed to load saved maps'));
      })
      .finally(() => {
        if (!ignore && !controller.signal.aborted) setMapsLoading(false);
      });
    return () => {
      ignore = true;
      controller.abort();
    };
  }, []);

  useEffect(() => {
    if (!canReadCredentials) {
      setProfiles([]);
      setProfilesLoading(false);
      setProfilesError(null);
      return;
    }
    const controller = new AbortController();
    let ignore = false;
    setProfilesLoading(true);
    setProfilesError(null);
    void fetchSNMPProfiles(controller.signal)
      .then((nextProfiles) => {
        if (ignore || controller.signal.aborted) return;
        setProfiles(nextProfiles);
        setProfilesError(null);
      })
      .catch((loadError) => {
        if (ignore || controller.signal.aborted) return;
        setProfiles([]);
        setProfilesError(errorMessage(loadError, 'Failed to load SNMP Profiles'));
      })
      .finally(() => {
        if (!ignore && !controller.signal.aborted) setProfilesLoading(false);
      });
    return () => {
      ignore = true;
      controller.abort();
    };
  }, [canReadCredentials]);

  useEffect(() => {
    if (!mapId) {
      setAreas([]);
      setAreasLoading(false);
      setAreasError(null);
      return;
    }
    const controller = new AbortController();
    let ignore = false;
    setAreasLoading(true);
    setAreasError(null);
    void fetchCanvasMapAreas(mapId, controller.signal)
      .then((nextAreas) => {
        if (ignore || controller.signal.aborted) return;
        setAreas(nextAreas);
        setAreasError(null);
      })
      .catch((loadError) => {
        if (ignore || controller.signal.aborted) return;
        setAreas([]);
        setAreasError(errorMessage(loadError, 'Failed to load map areas'));
      })
      .finally(() => {
        if (!ignore && !controller.signal.aborted) setAreasLoading(false);
      });
    return () => {
      ignore = true;
      controller.abort();
    };
  }, [mapId]);

  const configuration = useMemo<DeviceImportConfiguration | null>(() => {
    if (!file || !mapId || (requiresSNMPProfile && (!canReadCredentials || !snmpProfileId))) {
      return null;
    }
    return {
      file,
      metrics_mode: metricsMode,
      map_id: mapId,
      ...(areaId ? { area_id: areaId } : {}),
      ...(requiresSNMPProfile ? { snmp_profile_id: snmpProfileId } : {}),
      ...(supportsTopologyBootstrap
        ? {
            topology_bootstrap_enabled: topologyBootstrapEnabled,
            topology_layout_scope: topologyLayoutScope,
          }
        : {}),
    };
  }, [
    areaId,
    canReadCredentials,
    file,
    mapId,
    metricsMode,
    requiresSNMPProfile,
    snmpProfileId,
    topologyBootstrapEnabled,
    topologyLayoutScope,
    supportsTopologyBootstrap,
  ]);

  function handleFileChange(event: ChangeEvent<HTMLInputElement>) {
    invalidateOutcome();
    const selectedFile = event.target.files?.[0] ?? null;
    if (selectedFile && selectedFile.size > MAX_IMPORT_FILE_BYTES) {
      setFile(null);
      setFileInputRevision((revision) => revision + 1);
      setError('Selected file exceeds the 2 MiB size limit.');
      return;
    }
    setFile(selectedFile);
  }

  function handleModeChange(nextMode: DeviceImportMetricsMode) {
    invalidateOutcome();
    setMetricsMode(nextMode);
  }

  function handleMapChange(nextMapId: string) {
    invalidateOutcome();
    setMapId(nextMapId);
    setAreaId('');
    setAreas([]);
  }

  function handleAreaChange(nextAreaId: string) {
    invalidateOutcome();
    setAreaId(nextAreaId);
  }

  function handleProfileChange(nextProfileId: string) {
    invalidateOutcome();
    setSNMPProfileId(nextProfileId);
  }

  function handleTopologyBootstrapChange(enabled: boolean) {
    invalidateOutcome();
    setTopologyBootstrapEnabled(enabled);
  }

  function handleTopologyLayoutScopeChange(scope: DeviceImportTopologyLayoutScope) {
    invalidateOutcome();
    setTopologyLayoutScope(scope);
  }

  function placementRequestForResult(
    committedResult: DeviceImportCommitResult,
  ): { map: CanvasMap; request?: ImportedNodePlacementRequest } | null {
    const destinationMap = maps.find((map) => map.id === committedResult.configuration.map_id);
    if (!destinationMap) return null;
    const request = buildImportedNodePlacementRequest({
      fileDigest: committedResult.file_digest,
      mapId: destinationMap.id,
      deviceIds: committedResult.results.flatMap((row) =>
        row.status === 'created' && row.device_id ? [row.device_id] : [],
      ),
      ...(committedResult.topology_run_id
        ? {
            topologyRunId: committedResult.topology_run_id,
            topologyLayoutScope: committedResult.configuration.topology_layout_scope,
          }
        : {}),
    });
    return { map: destinationMap, ...(request ? { request } : {}) };
  }

  async function requestPreview() {
    if (!configuration || requestInFlight.current) {
      return;
    }
    const controller = new AbortController();
    activeRequestControllerRef.current = controller;
    requestInFlight.current = true;
    const revision = configurationRevision.current;
    setPendingAction('preview');
    setError(null);
    try {
      const nextPreview = await previewDeviceImport(configuration, controller.signal);
      if (
        mountedRef.current &&
        revision === configurationRevision.current &&
        !controller.signal.aborted
      ) {
        setPreview(nextPreview);
        setResult(null);
      }
    } catch (previewError) {
      if (
        mountedRef.current &&
        revision === configurationRevision.current &&
        !controller.signal.aborted
      ) {
        setError(errorMessage(previewError, 'Failed to preview node import'));
      }
    } finally {
      if (activeRequestControllerRef.current === controller) {
        activeRequestControllerRef.current = null;
        requestInFlight.current = false;
        if (mountedRef.current) {
          setPendingAction(null);
        }
      }
    }
  }

  function handlePreview(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    void requestPreview();
  }

  async function handleCommit() {
    if (!configuration || !preview || preview.summary.ready < 1 || requestInFlight.current) {
      return;
    }
    const controller = new AbortController();
    activeRequestControllerRef.current = controller;
    requestInFlight.current = true;
    const revision = configurationRevision.current;
    setPendingAction('commit');
    setError(null);
    try {
      const nextResult = await commitDeviceImport(
        configuration,
        preview.file_digest,
        controller.signal,
      );
      if (
        mountedRef.current &&
        revision === configurationRevision.current &&
        !controller.signal.aborted
      ) {
        setResult(nextResult);
        if (
          !nextResult.incomplete &&
          nextResult.summary.failed === 0 &&
          nextResult.summary.created > 0
        ) {
          const destination = placementRequestForResult(nextResult);
          if (destination) {
            onOpenMap?.(destination.map, destination.request);
          }
        }
      }
    } catch (commitError) {
      if (
        mountedRef.current &&
        revision === configurationRevision.current &&
        !controller.signal.aborted
      ) {
        if (commitError instanceof DeviceImportPartialCommitError) {
          setResult(commitError.result);
        }
        setError(errorMessage(commitError, 'Failed to commit node import'));
      }
    } finally {
      if (activeRequestControllerRef.current === controller) {
        activeRequestControllerRef.current = null;
        requestInFlight.current = false;
        if (mountedRef.current) {
          setPendingAction(null);
        }
      }
    }
  }

  function handleBack() {
    invalidateOutcome();
  }

  function handleRetry() {
    void requestPreview();
  }

  function handleReset() {
    activeRequestControllerRef.current?.abort();
    activeRequestControllerRef.current = null;
    requestInFlight.current = false;
    setPendingAction(null);
    configurationRevision.current += 1;
    setFile(null);
    setFileInputRevision((revision) => revision + 1);
    setMetricsMode('prometheus');
    setMapId(primaryMapId);
    setAreaId('');
    setSNMPProfileId('');
    setTopologyBootstrapEnabled(true);
    setTopologyLayoutScope('preserve');
    setPreview(null);
    setResult(null);
    setError(null);
  }

  return (
    <section aria-labelledby="device-import-title" className="flex flex-col gap-4">
      <div className="rounded-lg border border-outline-subtle bg-surface p-4">
        <h2 id="device-import-title" className="text-lg font-semibold text-on-bg">
          One-time node import
        </h2>
        <p className="mt-1 text-sm text-on-bg-secondary">
          Upload a Prometheus file-SD YAML document. Only values in targets are imported; every
          label is ignored.
        </p>
      </div>

      {(resourceError || error) && (
        <div
          role="alert"
          className="rounded-lg border border-status-warning-border bg-status-warning-bg px-4 py-3 text-sm text-on-bg"
        >
          {error ?? resourceError}
        </div>
      )}

      {!preview && !result && (
        <form
          onSubmit={handlePreview}
          noValidate
          aria-busy={pendingAction === 'preview'}
          className="flex flex-col gap-5 rounded-lg border border-outline-subtle bg-surface p-4"
        >
          <fieldset className="flex flex-col gap-3" disabled={pendingAction !== null}>
            <legend className="text-sm font-semibold text-on-bg">Metrics mode</legend>
            <div className="grid gap-3 lg:grid-cols-3">
              {metricsModes.map((mode) => {
                const disabled = mode.requiresCredentials && !canReadCredentials;
                return (
                  <label
                    key={mode.value}
                    className={`rounded-lg border p-3 ${
                      metricsMode === mode.value
                        ? 'border-primary-border bg-primary-soft'
                        : 'border-outline-subtle bg-surface-container'
                    } ${disabled ? 'cursor-not-allowed opacity-60' : 'cursor-pointer'}`}
                  >
                    <span className="flex items-center gap-2 text-sm font-medium text-on-bg">
                      <input
                        type="radio"
                        name="device-import-mode"
                        value={mode.value}
                        aria-label={mode.label}
                        checked={metricsMode === mode.value}
                        disabled={disabled}
                        onChange={() => handleModeChange(mode.value)}
                      />
                      {mode.label}
                    </span>
                    <span className="mt-1 block text-xs text-on-bg-secondary">
                      {mode.description}
                    </span>
                  </label>
                );
              })}
            </div>
            {!canReadCredentials && (
              <p className="text-xs text-on-bg-secondary">
                The credentials:read permission is required to select SNMP import modes.
              </p>
            )}
          </fieldset>

          {supportsTopologyBootstrap && (
            <fieldset
              className="flex flex-col gap-3 rounded-lg border border-outline-subtle bg-surface-container p-4"
              disabled={pendingAction !== null}
            >
              <legend className="px-1 text-sm font-semibold text-on-bg">
                Bootstrap-Once topology
              </legend>
              <label className="flex items-start gap-3 text-sm text-on-bg">
                <input
                  type="checkbox"
                  checked={topologyBootstrapEnabled}
                  aria-label="Discover links with LLDP/CDP (Bootstrap-Once)"
                  onChange={(event) => handleTopologyBootstrapChange(event.target.checked)}
                  className="mt-0.5"
                />
                <span>
                  <span className="block font-medium">
                    Discover links with LLDP/CDP (Bootstrap-Once)
                  </span>
                  <span className="mt-1 block text-xs text-on-bg-secondary">
                    The initial SNMP discovery creates links only between nodes already in this map.
                    Unknown neighbors remain available for manual review.
                  </span>
                </span>
              </label>
              <div
                className="grid gap-3 md:grid-cols-2"
                role="group"
                aria-label="Automatic layout scope"
              >
                <label
                  className={`rounded-md border p-3 ${
                    topologyLayoutScope === 'preserve'
                      ? 'border-primary-border bg-primary-soft'
                      : 'border-outline-subtle bg-bg'
                  } ${topologyBootstrapEnabled ? 'cursor-pointer' : 'opacity-50'}`}
                >
                  <span className="flex items-center gap-2 text-sm font-medium text-on-bg">
                    <input
                      type="radio"
                      name="device-import-topology-layout"
                      aria-label="Preserve existing layout"
                      checked={topologyLayoutScope === 'preserve'}
                      disabled={!topologyBootstrapEnabled}
                      onChange={() => handleTopologyLayoutScopeChange('preserve')}
                    />
                    Preserve existing layout
                  </span>
                  <span className="mt-1 block text-xs text-on-bg-secondary">
                    Keep existing nodes fixed and arrange imported nodes in free space.
                  </span>
                </label>
                <label
                  className={`rounded-md border p-3 ${
                    topologyLayoutScope === 'reorganize'
                      ? 'border-primary-border bg-primary-soft'
                      : 'border-outline-subtle bg-bg'
                  } ${topologyBootstrapEnabled ? 'cursor-pointer' : 'opacity-50'}`}
                >
                  <span className="flex items-center gap-2 text-sm font-medium text-on-bg">
                    <input
                      type="radio"
                      name="device-import-topology-layout"
                      aria-label="Reorganize entire map"
                      checked={topologyLayoutScope === 'reorganize'}
                      disabled={!topologyBootstrapEnabled}
                      onChange={() => handleTopologyLayoutScopeChange('reorganize')}
                    />
                    Reorganize entire map
                  </span>
                  <span className="mt-1 block text-xs text-on-bg-secondary">
                    Reflow all nodes and clear saved waypoints only on links whose endpoints move.
                  </span>
                </label>
              </div>
            </fieldset>
          )}

          <div className="grid gap-4 lg:grid-cols-2">
            <label className="grid gap-1.5 text-sm font-medium text-on-bg">
              <span>Prometheus file-SD YAML</span>
              <input
                key={fileInputRevision}
                type="file"
                aria-label="Prometheus file-SD YAML"
                accept=".yml,.yaml,application/yaml,text/yaml"
                required
                disabled={pendingAction !== null}
                onChange={handleFileChange}
                className="w-full rounded-md border border-outline-subtle bg-bg px-3 py-2 text-sm text-on-bg file:mr-3 file:rounded-md file:border-0 file:bg-surface-container-high file:px-3 file:py-1 file:text-on-bg"
              />
              <span className="text-xs font-normal text-on-bg-secondary">
                Maximum 2 MiB and 5,000 target entries.
              </span>
            </label>

            <label className="grid content-start gap-1.5 text-sm font-medium text-on-bg">
              <span>Destination map</span>
              <select
                required
                aria-label="Destination map"
                value={mapId}
                disabled={mapsLoading || pendingAction !== null}
                onChange={(event) => handleMapChange(event.target.value)}
                className="w-full rounded-md border border-outline-subtle bg-bg py-2 pl-3 pr-8 text-sm text-on-bg outline-none focus:border-primary disabled:opacity-60"
              >
                <option value="">
                  {mapsLoading ? 'Loading saved maps…' : 'Select a saved map'}
                </option>
                {maps.map((map) => (
                  <option key={map.id} value={map.id}>
                    {map.name}
                    {map.is_default ? ' (primary)' : ''}
                  </option>
                ))}
              </select>
            </label>

            <label className="grid content-start gap-1.5 text-sm font-medium text-on-bg">
              <span>Map area (optional)</span>
              <select
                value={areaId}
                aria-label="Map area (optional)"
                disabled={!mapId || areasLoading || pendingAction !== null}
                onChange={(event) => handleAreaChange(event.target.value)}
                className="w-full rounded-md border border-outline-subtle bg-bg py-2 pl-3 pr-8 text-sm text-on-bg outline-none focus:border-primary disabled:opacity-60"
              >
                <option value="">
                  {areasLoading ? 'Loading map areas…' : 'No area assignment'}
                </option>
                {areas.map((area) => (
                  <option key={area.id} value={area.id}>
                    {area.name}
                  </option>
                ))}
              </select>
            </label>

            {requiresSNMPProfile && (
              <label className="flex flex-col gap-1 text-sm font-medium text-on-bg">
                SNMP Profile
                <select
                  required
                  aria-label="SNMP Profile"
                  value={snmpProfileId}
                  disabled={profilesLoading || pendingAction !== null || !canReadCredentials}
                  onChange={(event) => handleProfileChange(event.target.value)}
                  className="rounded-md border border-outline-subtle bg-bg px-3 py-2 text-sm text-on-bg outline-none focus:border-primary disabled:opacity-60"
                >
                  <option value="">
                    {profilesLoading ? 'Loading redacted profiles…' : 'Select an SNMP Profile'}
                  </option>
                  {profiles.map((profile) => (
                    <option key={profile.id} value={profile.id}>
                      {profile.name} ({profileVersion(profile)})
                    </option>
                  ))}
                </select>
                <span className="text-xs font-normal text-on-bg-secondary">
                  Secret values remain on the server and are never revealed by this workflow.
                </span>
              </label>
            )}
          </div>

          <div className="flex flex-wrap items-center justify-between gap-3">
            <p className="text-xs text-on-bg-secondary">
              Existing addresses are skipped and never modified or remapped.
            </p>
            <button
              type="submit"
              disabled={!configuration || pendingAction !== null}
              className="shrink-0 whitespace-nowrap rounded-md bg-primary px-4 py-2 text-sm font-semibold text-on-primary transition-colors hover:bg-primary-hover disabled:cursor-not-allowed disabled:opacity-60"
            >
              {pendingAction === 'preview' ? 'Previewing…' : 'Preview import'}
            </button>
          </div>
        </form>
      )}

      {preview && !result && (
        <section aria-labelledby="device-import-preview-title" className="flex flex-col gap-4">
          <div className="flex flex-wrap items-start justify-between gap-3">
            <div>
              <h3 id="device-import-preview-title" className="text-lg font-semibold text-on-bg">
                Import preview
              </h3>
              <p className="text-sm text-on-bg-secondary">
                Review the ordered targets before creating any nodes.
              </p>
            </div>
            <span className="rounded-full border border-outline-subtle bg-surface-container px-3 py-1 font-mono text-xs text-on-bg-secondary">
              {preview.file_digest}
            </span>
          </div>
          <SummaryGrid
            testId="device-import-preview-summary"
            items={[
              { label: 'Total', value: preview.summary.total },
              { label: 'Ready', value: preview.summary.ready },
              { label: 'Invalid', value: preview.summary.invalid },
              { label: 'Existing', value: preview.summary.skipped_existing },
              { label: 'Duplicates', value: preview.summary.skipped_duplicate_in_file },
            ]}
          />
          <Diagnostics diagnostics={preview.diagnostics} />
          <TargetTable targets={preview.targets} />
          {preview.summary.ready === 0 && (
            <p role="status" className="text-sm text-on-bg-secondary">
              No ready targets can be committed. Return to the configuration or reset the import.
            </p>
          )}
          <div className="flex flex-wrap justify-end gap-2">
            <button
              type="button"
              disabled={pendingAction !== null}
              onClick={handleBack}
              className="rounded-md border border-outline-subtle bg-surface-container px-4 py-2 text-sm text-on-bg hover:bg-surface-container-high disabled:opacity-60"
            >
              Back to configuration
            </button>
            <button
              type="button"
              disabled={!configuration || preview.summary.ready < 1 || pendingAction !== null}
              onClick={() => void handleCommit()}
              className="shrink-0 whitespace-nowrap rounded-md bg-primary px-4 py-2 text-sm font-semibold text-on-primary transition-colors hover:bg-primary-hover disabled:cursor-not-allowed disabled:opacity-60"
            >
              {pendingAction === 'commit' ? 'Committing…' : 'Commit import'}
            </button>
          </div>
        </section>
      )}

      {result && (
        <section
          aria-labelledby="device-import-result-title"
          aria-busy={pendingAction === 'preview'}
          className="flex flex-col gap-4"
        >
          <div
            role="status"
            className={`rounded-lg border px-4 py-3 ${
              result.incomplete
                ? 'border-status-warning-border bg-status-warning-bg text-warning'
                : 'border-success/40 bg-success/10 text-success'
            }`}
          >
            <h3 id="device-import-result-title" className="font-semibold">
              {result.incomplete ? 'Import incomplete' : 'Import completed'}
            </h3>
            <p className="mt-1 text-sm">
              Every row below is the final outcome for that uploaded target.
            </p>
          </div>
          <SummaryGrid
            testId="device-import-result-summary"
            items={[
              { label: 'Total', value: result.summary.total },
              { label: 'Created', value: result.summary.created },
              { label: 'Skipped', value: result.summary.skipped },
              { label: 'Failed', value: result.summary.failed },
              { label: 'Not processed', value: result.summary.not_processed },
            ]}
          />
          <Diagnostics diagnostics={result.diagnostics} />
          <ResultTable results={result.results} />
          <div className="flex flex-wrap justify-end gap-2">
            <button
              type="button"
              disabled={pendingAction !== null}
              onClick={handleRetry}
              className="rounded-md border border-outline-subtle bg-surface-container px-4 py-2 text-sm text-on-bg hover:bg-surface-container-high disabled:cursor-not-allowed disabled:opacity-60"
            >
              {pendingAction === 'preview' ? 'Retrying…' : 'Retry import'}
            </button>
            <button
              type="button"
              onClick={handleReset}
              className="rounded-md border border-outline-subtle bg-surface-container px-4 py-2 text-sm text-on-bg hover:bg-surface-container-high"
            >
              Reset import
            </button>
            <button
              type="button"
              disabled={!selectedMap || !onOpenMap}
              onClick={() => {
                const destination = placementRequestForResult(result);
                if (!destination) return;
                onOpenMap?.(destination.map, destination.request);
              }}
              className="shrink-0 whitespace-nowrap rounded-md bg-primary px-4 py-2 text-sm font-semibold text-on-primary transition-colors hover:bg-primary-hover disabled:cursor-not-allowed disabled:opacity-60"
            >
              Open destination map
            </button>
          </div>
        </section>
      )}
    </section>
  );
}
