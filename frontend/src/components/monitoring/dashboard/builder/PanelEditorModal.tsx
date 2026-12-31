/**
 * Pine Spec Sheet modal editor for configuring a dashboard panel's queries,
 * visualization options, thresholds/value mappings, and overrides/transformations,
 * paired with a 350ms-debounced live DashboardPanelCard preview.
 */
import { useEffect, useId, useMemo, useRef, useState } from 'react';
import type {
  DashboardPanel,
  DashboardPanelType,
  DashboardVariable,
  PanelAxisSide,
  PanelFieldOverride,
  PanelFieldOverrideMatcher,
  PanelHeatmapScale,
  PanelLegendOptions,
  PanelLogGroupBy,
  PanelLogQuery,
  PanelLogQueryMode,
  PanelLogsOptions,
  PanelOptions,
  PanelTarget,
  PanelTargetFormat,
  PanelThresholdStep,
  PanelThresholds,
  PanelTooltipOptions,
  PanelTransformation,
  PanelTransformationId,
  PanelValueMapping,
  PanelYAxisOptions,
} from '../../../../api/monitoringDashboards';
import type { MonitoringDatasource } from '../../../../api/monitoringDatasources';
import { MaterialIcon } from '../../../MaterialIcon';
import { ModalDialog } from '../../../ModalDialog';
import {
  Badge,
  Button,
  FormField,
  IconButton,
  InlineNotice,
  Input,
  Select,
  type TabOption,
  Tabs,
  Textarea,
} from '../../../ui';
import {
  buildPromQLFromState,
  type PromQLAggregation,
  type PromQLBuilderState,
  type PromQLFilterOp,
  type PromQLLabelFilter,
  type PromQLRateFn,
  type PromQLRateWindow,
  parsePromQLToBuilderState,
} from '../../promqlBuilder';
import { DashboardPanelCard } from '../DashboardPanelCard';
import type { PanelDataContext } from '../panelDataFetcher';
import type { PanelQueryScheduler } from '../panelQueryScheduler';

export interface PanelEditorModalProps {
  open: boolean;
  panel: DashboardPanel | null;
  panelContext: PanelDataContext;
  variables?: DashboardVariable[];
  datasources?: MonitoringDatasource[];
  scheduler?: PanelQueryScheduler;
  canReadSystemMetrics?: boolean;
  onClose: () => void;
  onApply: (updatedPanel: DashboardPanel) => void;
}

type EditorTabId = 'query' | 'visualization' | 'thresholds' | 'overrides';
type DataPanelType = Exclude<DashboardPanelType, 'row'>;

const PREVIEW_DEBOUNCE_MS = 350;
const MAX_TARGETS = 12;
const MAX_THRESHOLD_STEPS = 16;
const MAX_VALUE_MAPPINGS = 32;
const MAX_OVERRIDES = 24;
const MAX_TRANSFORMATIONS = 16;
const TARGET_REF_IDS = ['A', 'B', 'C', 'D', 'E', 'F', 'G', 'H', 'I', 'J', 'K', 'L'] as const;

const DATA_PANEL_TYPES: ReadonlyArray<{ value: DataPanelType; label: string }> = [
  { value: 'timeseries', label: 'Time Series' },
  { value: 'stat', label: 'Stat' },
  { value: 'gauge', label: 'Gauge' },
  { value: 'state-timeline', label: 'State Timeline' },
  { value: 'table', label: 'Table' },
  { value: 'heatmap', label: 'Heatmap' },
  { value: 'barchart', label: 'Bar Chart' },
  { value: 'bargauge', label: 'Bar Gauge' },
  { value: 'logs', label: 'Logs' },
];

const CANONICAL_UNITS: ReadonlyArray<{ value: string; label: string }> = [
  { value: 'none', label: 'None' },
  { value: 'bps', label: 'Bits/sec (bps)' },
  { value: 'Bps', label: 'Bytes/sec (Bps)' },
  { value: 'bytes', label: 'Bytes (IEC)' },
  { value: 'percent', label: 'Percent (0-100)' },
  { value: 'percentunit', label: 'Percent (0.0-1.0)' },
  { value: 'celsius', label: 'Celsius (°C)' },
  { value: 'volt', label: 'Volts (V)' },
  { value: 'dtdhms', label: 'Duration (d h m s)' },
  { value: 's', label: 'Seconds (s)' },
  { value: 'ms', label: 'Milliseconds (ms)' },
  { value: 'ops', label: 'Ops/sec (ops)' },
  { value: 'mps', label: 'Messages/sec (mps)' },
  { value: 'Mbits', label: 'Megabits/sec (Mbits)' },
  { value: 'short', label: 'Short (K/M/G)' },
  { value: 'dec', label: 'Decimal (dec)' },
];

const SEMANTIC_COLORS: ReadonlyArray<{ value: string; label: string }> = [
  { value: 'ok', label: 'OK (Green)' },
  { value: 'warning', label: 'Warning (Amber)' },
  { value: 'critical', label: 'Critical (Red)' },
  { value: 'down', label: 'Down (Crimson)' },
  { value: 'probing', label: 'Probing (Cyan)' },
  { value: 'info', label: 'Info (Blue)' },
  { value: 'primary', label: 'Primary (Accent)' },
  { value: 'neutral', label: 'Neutral (Muted)' },
];

const REDUCE_CALCS: ReadonlyArray<{ value: string; label: string }> = [
  { value: 'lastNotNull', label: 'Last (non-null)' },
  { value: 'firstNotNull', label: 'First (non-null)' },
  { value: 'mean', label: 'Mean' },
  { value: 'max', label: 'Max' },
  { value: 'min', label: 'Min' },
  { value: 'sum', label: 'Sum' },
];

const LEGEND_CALCS: ReadonlyArray<{ value: string; label: string }> = [
  { value: 'lastNotNull', label: 'Last' },
  { value: 'mean', label: 'Mean' },
  { value: 'max', label: 'Max' },
  { value: 'min', label: 'Min' },
  { value: 'sum', label: 'Sum' },
];

const LOG_SEVERITIES = ['critical', 'error', 'warning', 'info', 'debug'] as const;

const TRANSFORMATION_TYPES: ReadonlyArray<{ value: PanelTransformationId; label: string }> = [
  { value: 'organize', label: 'Organize fields' },
  { value: 'renameByRegex', label: 'Rename by regex' },
  { value: 'sortBy', label: 'Sort by field' },
  { value: 'seriesToRows', label: 'Series to rows' },
  { value: 'limit', label: 'Limit rows' },
];

interface QueryPreviewSnapshot {
  type: DashboardPanelType;
  datasource_uid?: string;
  targets?: PanelTarget[];
  logsSortOrder?: 'desc' | 'asc';
  logsPageSize?: number;
}

function clonePanel(panel: DashboardPanel): DashboardPanel {
  return JSON.parse(JSON.stringify(panel)) as DashboardPanel;
}

function parseOptionalNumber(raw: string): number | undefined {
  const trimmed = raw.trim();
  if (!trimmed) return undefined;
  const num = Number(trimmed);
  return Number.isFinite(num) ? num : undefined;
}

function parseOptionalInt(raw: string, min?: number, max?: number): number | undefined {
  const trimmed = raw.trim();
  if (!trimmed) return undefined;
  const num = Number(trimmed);
  if (!Number.isFinite(num)) return undefined;
  let intVal = Math.trunc(num);
  if (min !== undefined && intVal < min) intVal = min;
  if (max !== undefined && intVal > max) intVal = max;
  return intVal;
}

function createEmptyVisualState(): PromQLBuilderState {
  return {
    metric: '',
    filters: [],
    rateFn: 'none',
    rateWindow: '5m',
    aggregation: 'none',
    groupBy: [],
  };
}

function buildInitialVisualStates(
  targets: ReadonlyArray<PanelTarget>,
): Record<string, PromQLBuilderState> {
  const states: Record<string, PromQLBuilderState> = {};
  for (const target of targets) {
    if (target.kind !== 'metrics') continue;
    const expr = (target.expr ?? '').trim();
    states[target.ref_id] =
      (expr ? parsePromQLToBuilderState(expr) : null) ?? createEmptyVisualState();
  }
  return states;
}

function buildInitialVisualUnparseable(
  targets: ReadonlyArray<PanelTarget>,
): Record<string, boolean> {
  const unparseable: Record<string, boolean> = {};
  for (const target of targets) {
    if (target.kind !== 'metrics') continue;
    const expr = (target.expr ?? '').trim();
    unparseable[target.ref_id] = expr.length > 0 && parsePromQLToBuilderState(expr) === null;
  }
  return unparseable;
}

function buildInitialLogsTopicsDrafts(targets: ReadonlyArray<PanelTarget>): Record<string, string> {
  const drafts: Record<string, string> = {};
  for (const target of targets) {
    if (target.kind !== 'logs') continue;
    drafts[target.ref_id] = normalizeTopicsList(target.log_query?.topics).join(', ');
  }
  return drafts;
}

function nextTargetRefId(targets: ReadonlyArray<PanelTarget>): string {
  const used = new Set(targets.map((t) => t.ref_id));
  for (const id of TARGET_REF_IDS) {
    if (!used.has(id)) return id;
  }
  return String.fromCharCode(65 + targets.length);
}

function normalizeTopicsList(topics: string | string[] | undefined): string[] {
  if (Array.isArray(topics)) {
    return topics.map((t) => t.trim()).filter(Boolean);
  }
  if (typeof topics === 'string') {
    return topics
      .split(',')
      .map((t) => t.trim())
      .filter(Boolean);
  }
  return [];
}

function isTargetValid(target: PanelTarget): boolean {
  if (target.kind === 'logs') {
    return Boolean(target.log_query) || Boolean(target.expr?.trim());
  }
  return Boolean(target.expr?.trim());
}

function extractQuerySnapshot(panel: DashboardPanel): QueryPreviewSnapshot {
  return {
    type: panel.type,
    datasource_uid: panel.datasource_uid,
    targets: panel.targets,
    logsSortOrder: panel.options?.logs_options?.sort_order,
    logsPageSize: panel.options?.logs_options?.page_size,
  };
}

function buildInitialMetricsMode(
  targets: ReadonlyArray<PanelTarget>,
): Record<string, 'visual' | 'raw'> {
  const modes: Record<string, 'visual' | 'raw'> = {};
  for (const target of targets) {
    if (target.kind !== 'metrics') continue;
    const expr = (target.expr ?? '').trim();
    modes[target.ref_id] = !expr || parsePromQLToBuilderState(expr) !== null ? 'visual' : 'raw';
  }
  return modes;
}

function buildInitialLogsMode(
  targets: ReadonlyArray<PanelTarget>,
): Record<string, 'structured' | 'raw'> {
  const modes: Record<string, 'structured' | 'raw'> = {};
  for (const target of targets) {
    if (target.kind !== 'logs') continue;
    modes[target.ref_id] = !target.log_query && target.expr?.trim() ? 'raw' : 'structured';
  }
  return modes;
}

function parseKeyValuePairs(raw: string): Record<string, string> {
  const out: Record<string, string> = {};
  for (const part of raw.split(',')) {
    const idx = part.indexOf('=');
    if (idx <= 0) continue;
    const key = part.slice(0, idx).trim();
    const val = part.slice(idx + 1).trim();
    if (key && val) out[key] = val;
  }
  return out;
}

function formatKeyValuePairs(record: unknown): string {
  if (!record || typeof record !== 'object') return '';
  return Object.entries(record as Record<string, unknown>)
    .filter(([, v]) => v !== undefined && v !== null && String(v).trim() !== '')
    .map(([k, v]) => `${k}=${String(v)}`)
    .join(', ');
}

function parseIndexPairs(raw: string): Record<string, number> {
  const out: Record<string, number> = {};
  for (const part of raw.split(',')) {
    const idx = part.indexOf('=');
    if (idx <= 0) continue;
    const key = part.slice(0, idx).trim();
    const num = Number(part.slice(idx + 1).trim());
    if (key && Number.isFinite(num)) out[key] = Math.trunc(num);
  }
  return out;
}

function createDefaultTransformation(id: PanelTransformationId): PanelTransformation {
  switch (id) {
    case 'organize':
      return { id, options: { excludeByName: {}, renameByName: {}, indexByName: {} } };
    case 'renameByRegex':
      return { id, options: { regex: '', renamePattern: '$1' } };
    case 'sortBy':
      return { id, options: { sort: [{ field: 'Value', desc: true }] } };
    case 'limit':
      return { id, options: { limitField: 20 } };
    default:
      return { id };
  }
}

/**
 * Renders the Panel Editor modal with a collapsible, 350ms-debounced live preview
 * and four structured configuration tabs (Query, Visualization, Thresholds & Mappings,
 * Overrides & Transforms).
 */
export function PanelEditorModal({
  open,
  panel,
  panelContext,
  variables,
  datasources,
  scheduler,
  canReadSystemMetrics = false,
  onClose,
  onApply,
}: PanelEditorModalProps) {
  const titleId = useId();
  const effectiveVariables = variables ?? panelContext.variables ?? [];
  const effectiveDatasources = datasources ?? panelContext.datasources ?? [];

  const [draft, setDraft] = useState<DashboardPanel | null>(() =>
    panel ? clonePanel(panel) : null,
  );
  const [activeTab, setActiveTab] = useState<EditorTabId>('query');
  const [previewCollapsed, setPreviewCollapsed] = useState(false);
  const [previewRefreshGen, setPreviewRefreshGen] = useState(0);
  const [metricsEditorMode, setMetricsEditorMode] = useState<Record<string, 'visual' | 'raw'>>({});
  const [logsEditorMode, setLogsEditorMode] = useState<Record<string, 'structured' | 'raw'>>({});
  const [visualStates, setVisualStates] = useState<Record<string, PromQLBuilderState>>(() =>
    buildInitialVisualStates(panel?.targets ?? []),
  );
  const [visualUnparseable, setVisualUnparseable] = useState<Record<string, boolean>>(() =>
    buildInitialVisualUnparseable(panel?.targets ?? []),
  );
  const [visualTextDrafts, setVisualTextDrafts] = useState<
    Record<string, { scaleMultiplier?: string; groupBy?: string }>
  >({});
  const [logsTopicsDrafts, setLogsTopicsDrafts] = useState<Record<string, string>>(() =>
    buildInitialLogsTopicsDrafts(panel?.targets ?? []),
  );
  const [organizeDrafts, setOrganizeDrafts] = useState<
    Record<string, { exclude?: string; rename?: string; index?: string }>
  >({});
  const [newTransformType, setNewTransformType] = useState<PanelTransformationId>('organize');
  const [debouncedQuery, setDebouncedQuery] = useState<QueryPreviewSnapshot | null>(() =>
    panel ? extractQuerySnapshot(panel) : null,
  );
  const keySeqRef = useRef(0);
  const nextRowKey = (prefix: string) => {
    keySeqRef.current += 1;
    return `${prefix}-${keySeqRef.current}`;
  };
  const makeRowKeys = (prefix: string, count: number) =>
    Array.from({ length: count }, () => nextRowKey(prefix));

  const [stepKeys, setStepKeys] = useState<string[]>(() =>
    makeRowKeys('step', panel?.options?.thresholds?.steps?.length ?? 1),
  );
  const [mappingKeys, setMappingKeys] = useState<string[]>(() =>
    makeRowKeys('map', panel?.options?.value_mappings?.length ?? 0),
  );
  const [overrideKeys, setOverrideKeys] = useState<string[]>(() =>
    makeRowKeys('ov', panel?.overrides?.length ?? 0),
  );
  const [transformKeys, setTransformKeys] = useState<string[]>(() =>
    makeRowKeys('tf', panel?.options?.transformations?.length ?? 0),
  );

  // Re-initialize editor draft whenever a panel is opened.
  useEffect(() => {
    if (!open || !panel) {
      return;
    }
    const cloned = clonePanel(panel);
    setDraft(cloned);
    setDebouncedQuery(extractQuerySnapshot(cloned));
    setMetricsEditorMode(buildInitialMetricsMode(cloned.targets ?? []));
    setLogsEditorMode(buildInitialLogsMode(cloned.targets ?? []));
    setVisualStates(buildInitialVisualStates(cloned.targets ?? []));
    setVisualUnparseable(buildInitialVisualUnparseable(cloned.targets ?? []));
    setVisualTextDrafts({});
    setLogsTopicsDrafts(buildInitialLogsTopicsDrafts(cloned.targets ?? []));
    setOrganizeDrafts({});
    setStepKeys(makeRowKeys('step', cloned.options?.thresholds?.steps?.length ?? 1));
    setMappingKeys(makeRowKeys('map', cloned.options?.value_mappings?.length ?? 0));
    setOverrideKeys(makeRowKeys('ov', cloned.overrides?.length ?? 0));
    setTransformKeys(makeRowKeys('tf', cloned.options?.transformations?.length ?? 0));
    setActiveTab('query');
    setPreviewCollapsed(false);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, panel]);

  const querySignature = useMemo(() => {
    if (!draft) return '';
    return JSON.stringify(extractQuerySnapshot(draft));
  }, [draft]);

  // Debounce query-affecting changes by 350ms so rapid typing does not spam queries,
  // while visual-only edits flow directly into previewPanel synchronously.
  useEffect(() => {
    if (!open || !draft) return;
    const snapshot = extractQuerySnapshot(draft);
    const timer = window.setTimeout(() => {
      setDebouncedQuery(snapshot);
    }, PREVIEW_DEBOUNCE_MS);
    return () => {
      window.clearTimeout(timer);
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, querySignature]);

  const previewPanel = useMemo<DashboardPanel | null>(() => {
    if (!draft) return null;
    const q = debouncedQuery ?? extractQuerySnapshot(draft);
    const mergedLogsOptions: PanelLogsOptions | undefined =
      draft.options?.logs_options || q.logsSortOrder !== undefined || q.logsPageSize !== undefined
        ? {
            ...draft.options?.logs_options,
            sort_order: q.logsSortOrder,
            page_size: q.logsPageSize,
          }
        : undefined;

    return {
      ...draft,
      type: q.type,
      datasource_uid: q.datasource_uid,
      targets: q.targets,
      grid_pos: { ...draft.grid_pos, h: 7 },
      options: draft.options
        ? {
            ...draft.options,
            ...(mergedLogsOptions ? { logs_options: mergedLogsOptions } : {}),
          }
        : undefined,
    };
  }, [debouncedQuery, draft]);

  const datasourceVariables = useMemo(
    () => effectiveVariables.filter((v) => v.type === 'datasource'),
    [effectiveVariables],
  );

  const validationError = useMemo(() => {
    if (!draft) return 'No panel selected.';
    if (!draft.title.trim()) return 'Panel title is required.';
    const targets = draft.targets ?? [];
    if (targets.length === 0) {
      return 'At least one valid target query is required.';
    }
    const invalidTarget = targets.find((t) => !isTargetValid(t));
    if (invalidTarget) {
      return targets.length === 1
        ? 'At least one valid target query is required.'
        : `Target ${invalidTarget.ref_id} requires a non-empty query.`;
    }
    const opts = draft.options;
    if (typeof opts?.min === 'number' && typeof opts?.max === 'number' && opts.min > opts.max) {
      return 'Panel Min must be less than or equal to Max.';
    }
    if (
      typeof opts?.left_y_axis?.min === 'number' &&
      typeof opts?.left_y_axis?.max === 'number' &&
      opts.left_y_axis.min > opts.left_y_axis.max
    ) {
      return 'Left Y-Axis Min must be less than or equal to Max.';
    }
    if (
      typeof opts?.right_y_axis?.min === 'number' &&
      typeof opts?.right_y_axis?.max === 'number' &&
      opts.right_y_axis.min > opts.right_y_axis.max
    ) {
      return 'Right Y-Axis Min must be less than or equal to Max.';
    }
    if (
      opts?.row_height !== undefined &&
      (!Number.isFinite(opts.row_height) || opts.row_height < 0.1 || opts.row_height > 1)
    ) {
      return 'Row height must be between 0.1 and 1.0.';
    }
    const mappings = opts?.value_mappings ?? [];
    for (let i = 0; i < mappings.length; i += 1) {
      const m = mappings[i];
      if (
        m.type === 'range' &&
        typeof m.from === 'number' &&
        typeof m.to === 'number' &&
        m.from > m.to
      ) {
        return `Value mapping #${i + 1} range From must be less than or equal to To.`;
      }
    }
    const overridesList = draft.overrides ?? [];
    for (let i = 0; i < overridesList.length; i += 1) {
      if (!overridesList[i].matcher.value.trim()) {
        return `Override #${i + 1} requires a matcher value.`;
      }
    }
    return null;
  }, [draft]);

  const editorTabs = useMemo<ReadonlyArray<TabOption<EditorTabId>>>(() => {
    const targetCount = draft?.targets?.length ?? 0;
    const thresholdCount =
      (draft?.options?.thresholds?.steps?.length ?? 0) +
      (draft?.options?.value_mappings?.length ?? 0);
    const overrideCount =
      (draft?.overrides?.length ?? 0) + (draft?.options?.transformations?.length ?? 0);

    return [
      { id: 'query', label: 'Query', badge: targetCount },
      { id: 'visualization', label: 'Visualization' },
      {
        id: 'thresholds',
        label: 'Thresholds & Mappings',
        ...(thresholdCount > 0 ? { badge: thresholdCount } : {}),
      },
      {
        id: 'overrides',
        label: 'Overrides & Transforms',
        ...(overrideCount > 0 ? { badge: overrideCount } : {}),
      },
    ];
  }, [draft]);

  if (!open || !draft || !previewPanel) {
    return null;
  }

  const targets = draft.targets ?? [];
  const options = draft.options ?? {};
  const overrides = draft.overrides ?? [];
  const thresholds: PanelThresholds = options.thresholds ?? {
    mode: 'absolute',
    style: 'off',
    steps: [{ value: null, color: 'ok' }],
  };
  const valueMappings = options.value_mappings ?? [];
  const transformations = options.transformations ?? [];

  const updateDraft = (updater: (prev: DashboardPanel) => DashboardPanel) => {
    setDraft((prev) => (prev ? updater(prev) : prev));
  };

  const updateOptions = (updater: (prev: PanelOptions) => PanelOptions) => {
    updateDraft((prev) => ({
      ...prev,
      options: updater(prev.options ?? {}),
    }));
  };

  const updateTarget = (index: number, updater: (prev: PanelTarget) => PanelTarget) => {
    updateDraft((prev) => {
      const list = [...(prev.targets ?? [])];
      if (!list[index]) return prev;
      list[index] = updater(list[index]);
      return { ...prev, targets: list };
    });
  };

  const handleAddTarget = () => {
    if (targets.length >= MAX_TARGETS) return;
    const refId = nextTargetRefId(targets);
    const kind: 'metrics' | 'logs' = draft.type === 'logs' ? 'logs' : 'metrics';
    const nextTarget: PanelTarget =
      kind === 'logs'
        ? { ref_id: refId, kind: 'logs', log_query: { mode: 'stream', source_type: 'syslog' } }
        : { ref_id: refId, kind: 'metrics', expr: '', format: 'time_series' };

    updateDraft((prev) => ({
      ...prev,
      targets: [...(prev.targets ?? []), nextTarget],
    }));
    if (kind === 'metrics') {
      setMetricsEditorMode((prev) => ({ ...prev, [refId]: 'visual' }));
      setVisualStates((prev) => ({ ...prev, [refId]: createEmptyVisualState() }));
      setVisualUnparseable((prev) => ({ ...prev, [refId]: false }));
      setVisualTextDrafts((prev) => ({ ...prev, [refId]: {} }));
    } else {
      setLogsEditorMode((prev) => ({ ...prev, [refId]: 'structured' }));
      setLogsTopicsDrafts((prev) => ({ ...prev, [refId]: '' }));
    }
  };

  const handleRemoveTarget = (index: number) => {
    if (targets.length <= 1) return;
    updateDraft((prev) => ({
      ...prev,
      targets: (prev.targets ?? []).filter((_, i) => i !== index),
    }));
  };

  const handleSwitchTargetKind = (index: number, nextKind: 'metrics' | 'logs') => {
    const target = targets[index];
    if (!target || target.kind === nextKind) return;

    if (nextKind === 'logs') {
      updateTarget(index, (prev) => ({
        ref_id: prev.ref_id,
        kind: 'logs',
        hide: prev.hide,
        log_query: prev.log_query ?? { mode: 'stream', source_type: 'syslog' },
      }));
      setLogsEditorMode((prev) => ({ ...prev, [target.ref_id]: 'structured' }));
      setLogsTopicsDrafts((prev) => ({
        ...prev,
        [target.ref_id]: normalizeTopicsList(target.log_query?.topics).join(', '),
      }));
    } else {
      updateTarget(index, (prev) => ({
        ref_id: prev.ref_id,
        kind: 'metrics',
        hide: prev.hide,
        expr: prev.expr ?? '',
        format: prev.format === 'logs' ? 'time_series' : (prev.format ?? 'time_series'),
      }));
      const expr = (target.expr ?? '').trim();
      const parsed = expr ? parsePromQLToBuilderState(expr) : null;
      const isUnparseable = expr.length > 0 && parsed === null;
      setMetricsEditorMode((prev) => ({
        ...prev,
        [target.ref_id]: isUnparseable ? 'raw' : 'visual',
      }));
      setVisualUnparseable((prev) => ({
        ...prev,
        [target.ref_id]: isUnparseable,
      }));
      setVisualStates((prev) => ({
        ...prev,
        [target.ref_id]: parsed ?? createEmptyVisualState(),
      }));
      setVisualTextDrafts((prev) => ({ ...prev, [target.ref_id]: {} }));
    }
  };

  const handleInsertVariable = (targetIndex: number, token: string) => {
    updateTarget(targetIndex, (prev) => {
      const current = prev.expr ?? '';
      const sep = current.length > 0 && !current.endsWith(' ') && !current.endsWith('"') ? ' ' : '';
      return { ...prev, expr: `${current}${sep}${token}` };
    });
  };

  const handleApply = () => {
    if (validationError) return;
    const sanitizedTargets = targets.map((t) => {
      if (t.kind === 'logs' && t.log_query) {
        const topics = normalizeTopicsList(t.log_query.topics);
        return {
          ...t,
          log_query: {
            ...t.log_query,
            topics: topics.length > 0 ? topics : undefined,
          },
        };
      }
      return t;
    });
    onApply({
      ...draft,
      title: draft.title.trim(),
      targets: sanitizedTargets,
    });
  };

  const renderVariableChips = (targetIndex: number) => {
    const tokens = [
      ...effectiveVariables.map((v) => `$${v.name}`),
      '$__rate_interval',
      '$__interval',
    ];
    return (
      <div className="flex flex-wrap items-center gap-1.5">
        <span className="text-[11px] font-medium text-on-bg-muted">Insert variable:</span>
        {tokens.map((token) => (
          <button
            key={token}
            type="button"
            onClick={() => handleInsertVariable(targetIndex, token)}
            className="rounded border border-outline bg-surface px-1.5 py-0.5 font-mono text-[11px] theia-tabular text-on-bg-secondary transition-colors hover:border-primary hover:text-primary"
          >
            {token}
          </button>
        ))}
      </div>
    );
  };

  const renderMetricsTargetEditor = (target: PanelTarget, index: number) => {
    const expr = target.expr ?? '';
    const mode = metricsEditorMode[target.ref_id] ?? 'raw';
    const isUnparseable = Boolean(visualUnparseable[target.ref_id]);

    const visualState: PromQLBuilderState = visualStates[target.ref_id] ?? createEmptyVisualState();
    const textDraft = visualTextDrafts[target.ref_id] ?? {};
    const scaleMultiplierValue =
      textDraft.scaleMultiplier !== undefined
        ? textDraft.scaleMultiplier
        : visualState.scaleMultiplier !== undefined
          ? String(visualState.scaleMultiplier)
          : '';
    const groupByValue =
      textDraft.groupBy !== undefined ? textDraft.groupBy : visualState.groupBy.join(', ');

    const applyVisualState = (nextState: PromQLBuilderState) => {
      setVisualStates((prev) => ({ ...prev, [target.ref_id]: nextState }));
      updateTarget(index, (prev) => ({
        ...prev,
        expr: buildPromQLFromState(nextState),
      }));
    };

    return (
      <div className="space-y-3">
        {mode === 'visual' ? (
          isUnparseable ? (
            <InlineNotice
              tone="warning"
              title="Expression cannot be edited in Visual mode"
              action={
                <Button
                  size="xs"
                  variant="secondary"
                  leftIcon={<MaterialIcon name="terminal" size={14} />}
                  onClick={() =>
                    setMetricsEditorMode((prev) => ({ ...prev, [target.ref_id]: 'raw' }))
                  }
                >
                  Edit in Raw Mode
                </Button>
              }
            >
              This PromQL expression uses constructs outside the visual builder (such as template
              intervals, ratios, or advanced functions). Your raw expression is preserved intact.
            </InlineNotice>
          ) : (
            <div className="space-y-3 rounded-lg border border-outline bg-surface p-3">
              <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
                <FormField label="Metric Name" className="sm:col-span-2">
                  <Input
                    mono
                    value={visualState.metric}
                    placeholder="theia_device_cpu_utilization_percent"
                    onChange={(e) => applyVisualState({ ...visualState, metric: e.target.value })}
                  />
                </FormField>
                <FormField label="Scale Multiplier">
                  <Input
                    mono
                    type="text"
                    inputMode="decimal"
                    value={scaleMultiplierValue}
                    placeholder="1"
                    onChange={(e) => {
                      const raw = e.target.value;
                      setVisualTextDrafts((prev) => ({
                        ...prev,
                        [target.ref_id]: {
                          ...(prev[target.ref_id] ?? {}),
                          scaleMultiplier: raw,
                        },
                      }));
                      applyVisualState({
                        ...visualState,
                        scaleMultiplier: parseOptionalNumber(raw),
                      });
                    }}
                  />
                </FormField>
              </div>

              <div className="grid grid-cols-1 gap-3 sm:grid-cols-4">
                <FormField label="Rate Function">
                  <Select
                    value={visualState.rateFn}
                    onChange={(e) =>
                      applyVisualState({
                        ...visualState,
                        rateFn: e.target.value as PromQLRateFn,
                      })
                    }
                  >
                    <option value="none">None</option>
                    <option value="rate">rate()</option>
                    <option value="irate">irate()</option>
                    <option value="increase">increase()</option>
                  </Select>
                </FormField>

                <FormField label="Rate Window">
                  <Select
                    mono
                    disabled={visualState.rateFn === 'none'}
                    value={visualState.rateWindow}
                    onChange={(e) =>
                      applyVisualState({
                        ...visualState,
                        rateWindow: e.target.value as PromQLRateWindow,
                      })
                    }
                  >
                    <option value="1m">1m</option>
                    <option value="5m">5m</option>
                    <option value="15m">15m</option>
                    <option value="1h">1h</option>
                  </Select>
                </FormField>

                <FormField label="Aggregation">
                  <Select
                    value={visualState.aggregation}
                    onChange={(e) =>
                      applyVisualState({
                        ...visualState,
                        aggregation: e.target.value as PromQLAggregation,
                      })
                    }
                  >
                    <option value="none">None</option>
                    <option value="avg">avg</option>
                    <option value="sum">sum</option>
                    <option value="max">max</option>
                    <option value="min">min</option>
                  </Select>
                </FormField>

                <FormField label="Group By Labels">
                  <Input
                    mono
                    disabled={visualState.aggregation === 'none'}
                    value={groupByValue}
                    placeholder="hostname, if_name"
                    onChange={(e) => {
                      const raw = e.target.value;
                      setVisualTextDrafts((prev) => ({
                        ...prev,
                        [target.ref_id]: {
                          ...(prev[target.ref_id] ?? {}),
                          groupBy: raw,
                        },
                      }));
                      applyVisualState({
                        ...visualState,
                        groupBy: raw
                          .split(',')
                          .map((s) => s.trim())
                          .filter(Boolean),
                      });
                    }}
                  />
                </FormField>
              </div>

              <div className="space-y-2">
                <div className="flex items-center justify-between">
                  <span className="text-xs font-medium text-on-bg-secondary">Label Filters</span>
                  <Button
                    size="xs"
                    variant="secondary"
                    leftIcon={<MaterialIcon name="add" size={14} />}
                    onClick={() => {
                      const nextFilter: PromQLLabelFilter = {
                        id: nextRowKey('flt'),
                        label: '',
                        op: '=',
                        value: '',
                      };
                      applyVisualState({
                        ...visualState,
                        filters: [...visualState.filters, nextFilter],
                      });
                    }}
                  >
                    Add Filter
                  </Button>
                </div>

                {visualState.filters.map((filter, filterIdx) => (
                  <div key={filter.id} className="grid grid-cols-12 items-center gap-2">
                    <div className="col-span-4">
                      <Input
                        mono
                        aria-label="Label name"
                        placeholder="device_id"
                        value={filter.label}
                        onChange={(e) => {
                          const next = [...visualState.filters];
                          next[filterIdx] = { ...filter, label: e.target.value };
                          applyVisualState({ ...visualState, filters: next });
                        }}
                      />
                    </div>
                    <div className="col-span-2">
                      <Select
                        mono
                        aria-label="Filter operator"
                        value={filter.op}
                        onChange={(e) => {
                          const next = [...visualState.filters];
                          next[filterIdx] = { ...filter, op: e.target.value as PromQLFilterOp };
                          applyVisualState({ ...visualState, filters: next });
                        }}
                      >
                        <option value="=">=</option>
                        <option value="!=">!=</option>
                        <option value="=~">=~</option>
                        <option value="!~">!~</option>
                      </Select>
                    </div>
                    <div className="col-span-5">
                      <Input
                        mono
                        aria-label="Label value"
                        placeholder="$device"
                        value={filter.value}
                        onChange={(e) => {
                          const next = [...visualState.filters];
                          next[filterIdx] = { ...filter, value: e.target.value };
                          applyVisualState({ ...visualState, filters: next });
                        }}
                      />
                    </div>
                    <div className="col-span-1 flex justify-end">
                      <IconButton
                        variant="ghost"
                        size="sm"
                        aria-label="Remove label filter"
                        onClick={() => {
                          applyVisualState({
                            ...visualState,
                            filters: visualState.filters.filter((_, i) => i !== filterIdx),
                          });
                        }}
                      >
                        <MaterialIcon name="delete" size={14} />
                      </IconButton>
                    </div>
                  </div>
                ))}
              </div>

              {expr.trim() && (
                <div className="rounded border border-outline bg-surface-container px-2.5 py-1.5 font-mono text-xs theia-tabular text-on-bg-secondary break-all">
                  {expr}
                </div>
              )}
            </div>
          )
        ) : (
          <div className="space-y-2">
            <FormField label="PromQL Expression">
              <Textarea
                mono
                rows={3}
                value={expr}
                placeholder='rate(theia_interface_rx_bytes_total{device_id=~"$device"}[$__rate_interval]) * 8'
                onChange={(e) => updateTarget(index, (prev) => ({ ...prev, expr: e.target.value }))}
              />
            </FormField>
            {renderVariableChips(index)}
          </div>
        )}

        <div className="grid grid-cols-1 gap-3 sm:grid-cols-4">
          <FormField label="Legend Format">
            <Input
              mono
              value={target.legend_format ?? ''}
              placeholder="{{hostname}} - {{if_name}}"
              onChange={(e) =>
                updateTarget(index, (prev) => ({
                  ...prev,
                  legend_format: e.target.value || undefined,
                }))
              }
            />
          </FormField>

          <FormField label="Format">
            <Select
              value={target.format ?? 'time_series'}
              onChange={(e) =>
                updateTarget(index, (prev) => ({
                  ...prev,
                  format: e.target.value as PanelTargetFormat,
                }))
              }
            >
              <option value="time_series">Time Series</option>
              <option value="table">Table</option>
              <option value="heatmap">Heatmap</option>
            </Select>
          </FormField>

          <FormField label="Axis Side">
            <Select
              value={target.axis_side ?? ''}
              onChange={(e) =>
                updateTarget(index, (prev) => ({
                  ...prev,
                  axis_side: (e.target.value || undefined) as PanelAxisSide | undefined,
                }))
              }
            >
              <option value="">Default (Left)</option>
              <option value="left">Left</option>
              <option value="right">Right</option>
            </Select>
          </FormField>

          <FormField label="Target Unit">
            <Select
              value={target.unit ?? ''}
              onChange={(e) =>
                updateTarget(index, (prev) => ({
                  ...prev,
                  unit: e.target.value || undefined,
                }))
              }
            >
              <option value="">Inherit Panel Unit</option>
              {CANONICAL_UNITS.map((u) => (
                <option key={u.value} value={u.value}>
                  {u.label}
                </option>
              ))}
            </Select>
          </FormField>
        </div>

        <label className="inline-flex cursor-pointer items-center gap-2 text-xs text-on-bg-secondary">
          <input
            type="checkbox"
            checked={Boolean(target.instant)}
            onChange={(e) =>
              updateTarget(index, (prev) => ({
                ...prev,
                instant: e.target.checked,
              }))
            }
            className="h-3.5 w-3.5 rounded border-outline accent-primary"
          />
          <span>Instant query (evaluate latest sample only)</span>
        </label>
      </div>
    );
  };

  const renderLogsTargetEditor = (target: PanelTarget, index: number) => {
    const mode = logsEditorMode[target.ref_id] ?? 'structured';
    const logQuery: PanelLogQuery = target.log_query ?? { mode: 'stream', source_type: 'syslog' };
    const activeSeverities = new Set(logQuery.severities ?? []);
    const topicsStr =
      logsTopicsDrafts[target.ref_id] ?? normalizeTopicsList(logQuery.topics).join(', ');

    const updateLogQuery = (patch: Partial<PanelLogQuery>) => {
      updateTarget(index, (prev) => ({
        ...prev,
        log_query: {
          ...(prev.log_query ?? { mode: 'stream', source_type: 'syslog' }),
          ...patch,
        },
      }));
    };

    if (mode === 'raw') {
      return (
        <div className="space-y-2">
          <FormField label="Raw LogsQL Expression">
            <Textarea
              mono
              rows={3}
              value={target.expr ?? ''}
              placeholder='_stream:{source_type="syslog"} | severity:error'
              onChange={(e) =>
                updateTarget(index, (prev) => ({
                  ...prev,
                  log_query: undefined,
                  expr: e.target.value,
                }))
              }
            />
          </FormField>
          {renderVariableChips(index)}
        </div>
      );
    }

    return (
      <div className="space-y-3 rounded-lg border border-outline bg-surface p-3">
        <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
          <FormField label="Log Query Mode">
            <Select
              value={logQuery.mode}
              onChange={(e) => updateLogQuery({ mode: e.target.value as PanelLogQueryMode })}
            >
              <option value="stream">Stream</option>
              <option value="histogram">Histogram</option>
              <option value="count">Count</option>
              <option value="top_stats">Top Stats</option>
            </Select>
          </FormField>

          <FormField label="Source Type">
            <Select
              value={
                !canReadSystemMetrics && logQuery.source_type !== 'syslog'
                  ? 'syslog'
                  : (logQuery.source_type ?? 'syslog')
              }
              onChange={(e) =>
                updateLogQuery({
                  source_type: e.target.value as PanelLogQuery['source_type'],
                })
              }
            >
              <option value="syslog">Device Syslog</option>
              {canReadSystemMetrics && <option value="theia_backend">Theia Backend</option>}
              {canReadSystemMetrics && <option value="all">All Sources</option>}
            </Select>
          </FormField>

          <FormField label="Limit">
            <Input
              mono
              type="number"
              min={1}
              max={2000}
              value={logQuery.limit ?? ''}
              placeholder="200"
              onChange={(e) => updateLogQuery({ limit: parseOptionalInt(e.target.value, 1, 2000) })}
            />
          </FormField>
        </div>

        <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
          <FormField label="Device ID">
            <Input
              mono
              value={logQuery.device_id ?? ''}
              placeholder="$device"
              onChange={(e) => updateLogQuery({ device_id: e.target.value || undefined })}
            />
          </FormField>
          <FormField label="Area ID">
            <Input
              mono
              value={logQuery.area_id ?? ''}
              placeholder="$area"
              onChange={(e) => updateLogQuery({ area_id: e.target.value || undefined })}
            />
          </FormField>
          <FormField label="Vendor">
            <Input
              mono
              value={logQuery.vendor ?? ''}
              placeholder="$vendor"
              onChange={(e) => updateLogQuery({ vendor: e.target.value || undefined })}
            />
          </FormField>
        </div>

        <div className="space-y-1.5">
          <span className="text-xs font-medium text-on-bg-secondary">Severities</span>
          <div className="flex flex-wrap gap-2">
            {LOG_SEVERITIES.map((sev) => {
              const checked = activeSeverities.has(sev);
              return (
                <label
                  key={sev}
                  className="inline-flex cursor-pointer items-center gap-1.5 rounded-md border border-outline bg-surface-container px-2 py-1 text-xs text-on-bg-secondary"
                >
                  <input
                    type="checkbox"
                    checked={checked}
                    onChange={() => {
                      const next = new Set(activeSeverities);
                      if (checked) {
                        next.delete(sev);
                      } else {
                        next.add(sev);
                      }
                      const arr = Array.from(next);
                      updateLogQuery({ severities: arr.length > 0 ? arr : undefined });
                    }}
                    className="h-3.5 w-3.5 rounded border-outline accent-primary"
                  />
                  <span className="capitalize">{sev}</span>
                </label>
              );
            })}
          </div>
        </div>

        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
          <FormField label="Topics (comma-separated)">
            <Input
              mono
              value={topicsStr}
              placeholder="system, interface, bgp"
              onChange={(e) => {
                const raw = e.target.value;
                setLogsTopicsDrafts((prev) => ({ ...prev, [target.ref_id]: raw }));
                const parsed = raw
                  .split(',')
                  .map((s) => s.trim())
                  .filter(Boolean);
                updateLogQuery({ topics: parsed.length > 0 ? parsed : undefined });
              }}
            />
          </FormField>
          <FormField label="Text Search">
            <Input
              value={logQuery.search ?? ''}
              placeholder="link down"
              onChange={(e) => updateLogQuery({ search: e.target.value || undefined })}
            />
          </FormField>
        </div>

        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
          <FormField label="Include Regex">
            <Input
              mono
              value={logQuery.include_regex ?? ''}
              placeholder="ether[0-9]+"
              onChange={(e) => updateLogQuery({ include_regex: e.target.value || undefined })}
            />
          </FormField>
          <FormField label="Exclude Regex">
            <Input
              mono
              value={logQuery.exclude_regex ?? ''}
              placeholder="dhcp-client"
              onChange={(e) => updateLogQuery({ exclude_regex: e.target.value || undefined })}
            />
          </FormField>
        </div>

        {(logQuery.mode === 'histogram' || logQuery.mode === 'top_stats') && (
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <FormField label="Group By">
              <Select
                value={logQuery.group_by ?? 'topic'}
                onChange={(e) => updateLogQuery({ group_by: e.target.value as PanelLogGroupBy })}
              >
                <option value="topic">Topic</option>
                <option value="severity">Severity</option>
                <option value="device_id">Device</option>
                <option value="vendor">Vendor</option>
              </Select>
            </FormField>

            {logQuery.mode === 'histogram' && (
              <FormField label="Bucket Step">
                <Input
                  mono
                  value={logQuery.step ?? ''}
                  placeholder="auto (e.g. 1m, 5m)"
                  onChange={(e) => updateLogQuery({ step: e.target.value || undefined })}
                />
              </FormField>
            )}
          </div>
        )}
      </div>
    );
  };

  const renderQueryTab = () => (
    <div className="space-y-4">
      <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
        <FormField label="Datasource">
          <Select
            value={draft.datasource_uid ?? ''}
            onChange={(e) =>
              updateDraft((prev) => ({
                ...prev,
                datasource_uid: e.target.value || undefined,
              }))
            }
          >
            <option value="">Default Datasource</option>
            {datasourceVariables.map((v) => (
              <option key={`var-${v.name}`} value={`$${v.name}`}>
                ${v.name} (variable)
              </option>
            ))}
            {effectiveDatasources.map((ds) => (
              <option key={ds.id} value={ds.uid}>
                {ds.name} ({ds.kind})
              </option>
            ))}
          </Select>
        </FormField>
      </div>

      <div className="flex items-center justify-between">
        <div className="flex items-center gap-2">
          <h4 className="text-xs font-semibold uppercase tracking-wide text-on-bg-secondary">
            Targets
          </h4>
          <span className="font-mono text-xs theia-tabular text-on-bg-muted">
            {targets.length} / {MAX_TARGETS}
          </span>
        </div>
        <Button
          size="xs"
          variant="secondary"
          disabled={targets.length >= MAX_TARGETS}
          leftIcon={<MaterialIcon name="add" size={14} />}
          onClick={handleAddTarget}
        >
          Add Target
        </Button>
      </div>

      <div className="space-y-3">
        {targets.map((target, index) => {
          const isMetrics = target.kind === 'metrics';
          const mMode = metricsEditorMode[target.ref_id] ?? 'raw';
          const lMode = logsEditorMode[target.ref_id] ?? 'structured';

          return (
            <div
              key={target.ref_id}
              className={`rounded-lg border border-outline bg-surface-container/40 p-3 space-y-3 ${
                target.hide ? 'opacity-65' : ''
              }`}
            >
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div className="flex items-center gap-2">
                  <Badge tone="neutral" mono>
                    <span className="font-mono theia-tabular">{target.ref_id}</span>
                  </Badge>
                  <Select
                    aria-label={`Target ${target.ref_id} kind`}
                    className="!h-7 !w-auto !px-2 text-xs"
                    value={target.kind}
                    onChange={(e) =>
                      handleSwitchTargetKind(index, e.target.value as 'metrics' | 'logs')
                    }
                  >
                    <option value="metrics">Metrics</option>
                    <option value="logs">Logs</option>
                  </Select>
                </div>

                <div className="flex items-center gap-1">
                  {isMetrics ? (
                    <div className="inline-flex rounded-md border border-outline bg-surface p-0.5">
                      <button
                        type="button"
                        onClick={() => {
                          if (mMode === 'visual') return;
                          const trimmedExpr = (target.expr ?? '').trim();
                          const parsed = trimmedExpr
                            ? parsePromQLToBuilderState(trimmedExpr)
                            : null;
                          const isUnparseable = trimmedExpr.length > 0 && parsed === null;
                          setVisualUnparseable((prev) => ({
                            ...prev,
                            [target.ref_id]: isUnparseable,
                          }));
                          if (!isUnparseable) {
                            setVisualStates((prev) => ({
                              ...prev,
                              [target.ref_id]: parsed ?? createEmptyVisualState(),
                            }));
                            setVisualTextDrafts((prev) => ({ ...prev, [target.ref_id]: {} }));
                          }
                          setMetricsEditorMode((prev) => ({ ...prev, [target.ref_id]: 'visual' }));
                        }}
                        className={`inline-flex items-center gap-1 rounded px-2 py-0.5 text-xs font-medium transition-colors ${
                          mMode === 'visual'
                            ? 'bg-primary text-on-primary'
                            : 'text-on-bg-secondary hover:text-on-bg'
                        }`}
                      >
                        <MaterialIcon name="build" size={14} />
                        Visual
                      </button>
                      <button
                        type="button"
                        onClick={() =>
                          setMetricsEditorMode((prev) => ({ ...prev, [target.ref_id]: 'raw' }))
                        }
                        className={`inline-flex items-center gap-1 rounded px-2 py-0.5 text-xs font-medium transition-colors ${
                          mMode === 'raw'
                            ? 'bg-primary text-on-primary'
                            : 'text-on-bg-secondary hover:text-on-bg'
                        }`}
                      >
                        <MaterialIcon name="terminal" size={14} />
                        Raw
                      </button>
                    </div>
                  ) : (
                    <div className="inline-flex rounded-md border border-outline bg-surface p-0.5">
                      <button
                        type="button"
                        onClick={() => {
                          setLogsEditorMode((prev) => ({ ...prev, [target.ref_id]: 'structured' }));
                          setLogsTopicsDrafts((prev) => ({
                            ...prev,
                            [target.ref_id]: normalizeTopicsList(target.log_query?.topics).join(
                              ', ',
                            ),
                          }));
                          updateTarget(index, (prev) => ({
                            ...prev,
                            log_query: prev.log_query ?? { mode: 'stream', source_type: 'syslog' },
                          }));
                        }}
                        className={`inline-flex items-center gap-1 rounded px-2 py-0.5 text-xs font-medium transition-colors ${
                          lMode === 'structured'
                            ? 'bg-primary text-on-primary'
                            : 'text-on-bg-secondary hover:text-on-bg'
                        }`}
                      >
                        <MaterialIcon name="tune" size={14} />
                        Structured
                      </button>
                      <button
                        type="button"
                        onClick={() => {
                          setLogsEditorMode((prev) => ({ ...prev, [target.ref_id]: 'raw' }));
                          setLogsTopicsDrafts((prev) => ({ ...prev, [target.ref_id]: '' }));
                          updateTarget(index, (prev) => ({
                            ...prev,
                            log_query: undefined,
                            expr: prev.expr ?? '',
                          }));
                        }}
                        className={`inline-flex items-center gap-1 rounded px-2 py-0.5 text-xs font-medium transition-colors ${
                          lMode === 'raw'
                            ? 'bg-primary text-on-primary'
                            : 'text-on-bg-secondary hover:text-on-bg'
                        }`}
                      >
                        <MaterialIcon name="terminal" size={14} />
                        Raw
                      </button>
                    </div>
                  )}

                  <IconButton
                    variant="ghost"
                    size="sm"
                    aria-label={
                      target.hide ? `Show target ${target.ref_id}` : `Hide target ${target.ref_id}`
                    }
                    title={target.hide ? 'Show target' : 'Hide target'}
                    onClick={() => updateTarget(index, (prev) => ({ ...prev, hide: !prev.hide }))}
                  >
                    <MaterialIcon name={target.hide ? 'visibility_off' : 'visibility'} size={16} />
                  </IconButton>

                  <IconButton
                    variant="ghost"
                    size="sm"
                    disabled={targets.length <= 1}
                    aria-label={`Remove target ${target.ref_id}`}
                    title="Remove target"
                    onClick={() => handleRemoveTarget(index)}
                  >
                    <MaterialIcon name="delete" size={16} />
                  </IconButton>
                </div>
              </div>

              {isMetrics
                ? renderMetricsTargetEditor(target, index)
                : renderLogsTargetEditor(target, index)}
            </div>
          );
        })}
      </div>
    </div>
  );

  const renderYAxisEditor = (axisKey: 'left_y_axis' | 'right_y_axis', heading: string) => {
    const axis: PanelYAxisOptions = options[axisKey] ?? {};
    const updateAxis = (patch: Partial<PanelYAxisOptions>) => {
      updateOptions((prev) => ({
        ...prev,
        [axisKey]: { ...(prev[axisKey] ?? {}), ...patch },
      }));
    };

    return (
      <div className="rounded-lg border border-outline bg-surface-container/30 p-3 space-y-2.5">
        <h5 className="text-xs font-semibold text-on-bg-secondary">{heading}</h5>
        <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-5">
          <FormField label="Label">
            <Input
              value={axis.label ?? ''}
              placeholder="Axis label"
              onChange={(e) => updateAxis({ label: e.target.value || undefined })}
            />
          </FormField>
          <FormField label="Unit">
            <Select
              value={axis.unit ?? ''}
              onChange={(e) => updateAxis({ unit: e.target.value || undefined })}
            >
              <option value="">Inherit</option>
              {CANONICAL_UNITS.map((u) => (
                <option key={u.value} value={u.value}>
                  {u.label}
                </option>
              ))}
            </Select>
          </FormField>
          <FormField label="Min">
            <Input
              mono
              type="number"
              step="any"
              value={axis.min ?? ''}
              placeholder="Auto"
              onChange={(e) => updateAxis({ min: parseOptionalNumber(e.target.value) })}
            />
          </FormField>
          <FormField label="Max">
            <Input
              mono
              type="number"
              step="any"
              value={axis.max ?? ''}
              placeholder="Auto"
              onChange={(e) => updateAxis({ max: parseOptionalNumber(e.target.value) })}
            />
          </FormField>
          <FormField label="Decimals">
            <Input
              mono
              type="number"
              min={0}
              max={6}
              value={axis.decimals ?? ''}
              placeholder="Auto"
              onChange={(e) => updateAxis({ decimals: parseOptionalInt(e.target.value, 0, 6) })}
            />
          </FormField>
        </div>
      </div>
    );
  };

  const renderLegendAndTooltipControls = () => {
    const legend: PanelLegendOptions = options.legend ?? {
      show: true,
      placement: 'bottom',
      display_mode: 'list',
      calcs: [],
    };
    const tooltip: PanelTooltipOptions = options.tooltip ?? { mode: 'multi', sort: 'none' };
    const selectedCalcs = new Set(legend.calcs ?? []);

    const updateLegend = (patch: Partial<PanelLegendOptions>) => {
      updateOptions((prev) => ({
        ...prev,
        legend: { show: true, ...(prev.legend ?? {}), ...patch },
      }));
    };

    const updateTooltip = (patch: Partial<PanelTooltipOptions>) => {
      updateOptions((prev) => ({
        ...prev,
        tooltip: { ...(prev.tooltip ?? {}), ...patch },
      }));
    };

    return (
      <div className="space-y-3 rounded-lg border border-outline bg-surface-container/30 p-3">
        <h5 className="text-xs font-semibold text-on-bg-secondary">Legend &amp; Tooltip</h5>
        <div className="grid grid-cols-1 gap-3 sm:grid-cols-4">
          <label className="inline-flex cursor-pointer items-center gap-2 self-end pb-2 text-xs text-on-bg-secondary">
            <input
              type="checkbox"
              checked={legend.show}
              onChange={(e) => updateLegend({ show: e.target.checked })}
              className="h-3.5 w-3.5 rounded border-outline accent-primary"
            />
            <span>Show legend</span>
          </label>

          <FormField label="Legend Placement">
            <Select
              value={legend.placement ?? 'bottom'}
              disabled={!legend.show}
              onChange={(e) =>
                updateLegend({ placement: e.target.value as PanelLegendOptions['placement'] })
              }
            >
              <option value="bottom">Bottom</option>
              <option value="right">Right</option>
            </Select>
          </FormField>

          <FormField label="Legend Mode">
            <Select
              value={legend.display_mode ?? 'list'}
              disabled={!legend.show}
              onChange={(e) =>
                updateLegend({ display_mode: e.target.value as PanelLegendOptions['display_mode'] })
              }
            >
              <option value="list">List</option>
              <option value="table">Table</option>
            </Select>
          </FormField>

          <FormField label="Tooltip Mode">
            <Select
              value={tooltip.mode ?? 'multi'}
              onChange={(e) =>
                updateTooltip({ mode: e.target.value as PanelTooltipOptions['mode'] })
              }
            >
              <option value="multi">All series</option>
              <option value="single">Single series</option>
              <option value="none">Hidden</option>
            </Select>
          </FormField>
        </div>

        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
          <div className="space-y-1.5">
            <span className="text-xs font-medium text-on-bg-secondary">Legend Calculations</span>
            <div className="flex flex-wrap gap-2">
              {LEGEND_CALCS.map((calc) => {
                const active = selectedCalcs.has(calc.value);
                return (
                  <label
                    key={calc.value}
                    className="inline-flex cursor-pointer items-center gap-1.5 rounded border border-outline bg-surface px-2 py-1 text-xs text-on-bg-secondary"
                  >
                    <input
                      type="checkbox"
                      disabled={!legend.show}
                      checked={active}
                      onChange={() => {
                        const next = new Set(selectedCalcs);
                        if (active) {
                          next.delete(calc.value);
                        } else {
                          next.add(calc.value);
                        }
                        updateLegend({ calcs: Array.from(next) });
                      }}
                      className="h-3.5 w-3.5 rounded border-outline accent-primary"
                    />
                    <span>{calc.label}</span>
                  </label>
                );
              })}
            </div>
          </div>

          <FormField label="Tooltip Sort">
            <Select
              value={tooltip.sort ?? 'none'}
              onChange={(e) =>
                updateTooltip({ sort: e.target.value as PanelTooltipOptions['sort'] })
              }
            >
              <option value="none">None</option>
              <option value="desc">Descending</option>
              <option value="asc">Ascending</option>
            </Select>
          </FormField>
        </div>
      </div>
    );
  };

  const renderVisualizationTab = () => {
    const type = draft.type;
    const isSeriesChart = type === 'timeseries' || type === 'barchart';
    const isSingleValue = type === 'stat' || type === 'gauge' || type === 'bargauge';
    const heatmapScale: PanelHeatmapScale = options.heatmap_scale ?? {};
    const logsOpts: PanelLogsOptions = options.logs_options ?? {};

    return (
      <div className="space-y-4">
        <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
          <FormField label="Panel Type">
            <Select
              value={type}
              onChange={(e) =>
                updateDraft((prev) => ({
                  ...prev,
                  type: e.target.value as DataPanelType,
                }))
              }
            >
              {DATA_PANEL_TYPES.map((pt) => (
                <option key={pt.value} value={pt.value}>
                  {pt.label}
                </option>
              ))}
            </Select>
          </FormField>

          <FormField
            label="Panel Title"
            required
            error={!draft.title.trim() ? 'Title is required' : null}
            className="sm:col-span-2"
          >
            <Input
              value={draft.title}
              hasError={!draft.title.trim()}
              placeholder="Interface Throughput"
              onChange={(e) => updateDraft((prev) => ({ ...prev, title: e.target.value }))}
            />
          </FormField>
        </div>

        <FormField label="Description">
          <Input
            value={draft.description ?? ''}
            placeholder="Optional subtitle or operator note shown in the panel info tooltip"
            onChange={(e) =>
              updateDraft((prev) => ({
                ...prev,
                description: e.target.value || undefined,
              }))
            }
          />
        </FormField>

        <div className="grid grid-cols-1 gap-3 sm:grid-cols-4">
          <FormField label="Unit">
            <Select
              value={options.unit ?? 'none'}
              onChange={(e) =>
                updateOptions((prev) => ({
                  ...prev,
                  unit: e.target.value === 'none' ? undefined : e.target.value,
                }))
              }
            >
              {CANONICAL_UNITS.map((u) => (
                <option key={u.value} value={u.value}>
                  {u.label}
                </option>
              ))}
            </Select>
          </FormField>

          <FormField label="Decimals">
            <Input
              mono
              type="number"
              min={0}
              max={6}
              value={options.decimals ?? ''}
              placeholder="Auto"
              onChange={(e) =>
                updateOptions((prev) => ({
                  ...prev,
                  decimals: parseOptionalInt(e.target.value, 0, 6),
                }))
              }
            />
          </FormField>

          <FormField label="Min">
            <Input
              mono
              type="number"
              step="any"
              value={options.min ?? ''}
              placeholder="Auto"
              onChange={(e) =>
                updateOptions((prev) => ({
                  ...prev,
                  min: parseOptionalNumber(e.target.value),
                }))
              }
            />
          </FormField>

          <FormField label="Max">
            <Input
              mono
              type="number"
              step="any"
              value={options.max ?? ''}
              placeholder="Auto"
              onChange={(e) =>
                updateOptions((prev) => ({
                  ...prev,
                  max: parseOptionalNumber(e.target.value),
                }))
              }
            />
          </FormField>
        </div>

        {isSeriesChart && (
          <div className="space-y-3">
            <div className="grid grid-cols-1 gap-3 rounded-lg border border-outline bg-surface-container/30 p-3 sm:grid-cols-5">
              <FormField label="Draw Style">
                <Select
                  value={options.draw_style ?? (type === 'barchart' ? 'bars' : 'line')}
                  onChange={(e) =>
                    updateOptions((prev) => ({
                      ...prev,
                      draw_style: e.target.value as PanelOptions['draw_style'],
                    }))
                  }
                >
                  <option value="line">Line</option>
                  <option value="bars">Bars</option>
                  <option value="points">Points</option>
                </Select>
              </FormField>

              <FormField label="Stacking">
                <Select
                  value={options.stacking ?? 'none'}
                  onChange={(e) =>
                    updateOptions((prev) => ({
                      ...prev,
                      stacking: e.target.value as PanelOptions['stacking'],
                    }))
                  }
                >
                  <option value="none">None</option>
                  <option value="normal">Normal</option>
                  <option value="percent">Percent</option>
                </Select>
              </FormField>

              <FormField label="Fill Opacity (%)">
                <Input
                  mono
                  type="number"
                  min={0}
                  max={100}
                  value={options.fill_opacity ?? ''}
                  placeholder="10"
                  onChange={(e) =>
                    updateOptions((prev) => ({
                      ...prev,
                      fill_opacity: parseOptionalInt(e.target.value, 0, 100),
                    }))
                  }
                />
              </FormField>

              <FormField label="Line Width">
                <Input
                  mono
                  type="number"
                  min={0}
                  max={10}
                  value={options.line_width ?? ''}
                  placeholder="2"
                  onChange={(e) =>
                    updateOptions((prev) => ({
                      ...prev,
                      line_width: parseOptionalInt(e.target.value, 0, 10),
                    }))
                  }
                />
              </FormField>

              <label className="inline-flex cursor-pointer items-center gap-2 self-end pb-2 text-xs text-on-bg-secondary">
                <input
                  type="checkbox"
                  checked={Boolean(options.span_nulls)}
                  onChange={(e) =>
                    updateOptions((prev) => ({ ...prev, span_nulls: e.target.checked }))
                  }
                  className="h-3.5 w-3.5 rounded border-outline accent-primary"
                />
                <span>Span nulls</span>
              </label>
            </div>

            {renderLegendAndTooltipControls()}
            {renderYAxisEditor('left_y_axis', 'Left Y-Axis')}
            {renderYAxisEditor('right_y_axis', 'Right Y-Axis')}
          </div>
        )}

        {isSingleValue && (
          <div className="space-y-3 rounded-lg border border-outline bg-surface-container/30 p-3">
            <h5 className="text-xs font-semibold text-on-bg-secondary">Display Options</h5>
            <div className="grid grid-cols-1 gap-3 sm:grid-cols-4">
              <FormField label="Reduce Calculation">
                <Select
                  value={options.reduce_calc ?? 'lastNotNull'}
                  onChange={(e) =>
                    updateOptions((prev) => ({ ...prev, reduce_calc: e.target.value }))
                  }
                >
                  {REDUCE_CALCS.map((c) => (
                    <option key={c.value} value={c.value}>
                      {c.label}
                    </option>
                  ))}
                </Select>
              </FormField>

              <FormField label="Text Mode">
                <Select
                  value={options.text_mode ?? 'auto'}
                  onChange={(e) =>
                    updateOptions((prev) => ({
                      ...prev,
                      text_mode: e.target.value as PanelOptions['text_mode'],
                    }))
                  }
                >
                  <option value="auto">Auto</option>
                  <option value="value">Value</option>
                  <option value="name">Name</option>
                  <option value="value_and_name">Value &amp; Name</option>
                </Select>
              </FormField>

              <FormField label="Label Field">
                <Input
                  mono
                  value={options.label_field ?? ''}
                  placeholder="hostname"
                  onChange={(e) =>
                    updateOptions((prev) => ({
                      ...prev,
                      label_field: e.target.value || undefined,
                    }))
                  }
                />
              </FormField>

              {type === 'stat' && (
                <FormField label="Graph Mode">
                  <Select
                    value={options.graph_mode ?? 'area'}
                    onChange={(e) =>
                      updateOptions((prev) => ({
                        ...prev,
                        graph_mode: e.target.value as PanelOptions['graph_mode'],
                      }))
                    }
                  >
                    <option value="area">Sparkline Area</option>
                    <option value="none">None</option>
                  </Select>
                </FormField>
              )}
            </div>

            {type === 'bargauge' && (
              <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
                <FormField label="Bar Orientation">
                  <Select
                    value={options.bar_orientation ?? 'horizontal'}
                    onChange={(e) =>
                      updateOptions((prev) => ({
                        ...prev,
                        bar_orientation: e.target.value as PanelOptions['bar_orientation'],
                      }))
                    }
                  >
                    <option value="auto">Auto</option>
                    <option value="horizontal">Horizontal</option>
                    <option value="vertical">Vertical</option>
                  </Select>
                </FormField>

                <FormField label="Display Mode">
                  <Select
                    value={options.bar_display_mode ?? 'basic'}
                    onChange={(e) =>
                      updateOptions((prev) => ({
                        ...prev,
                        bar_display_mode: e.target.value as PanelOptions['bar_display_mode'],
                      }))
                    }
                  >
                    <option value="basic">Basic</option>
                    <option value="gradient">Gradient</option>
                    <option value="lcd">LCD</option>
                  </Select>
                </FormField>

                <label className="inline-flex cursor-pointer items-center gap-2 self-end pb-2 text-xs text-on-bg-secondary">
                  <input
                    type="checkbox"
                    checked={options.show_unfilled ?? true}
                    onChange={(e) =>
                      updateOptions((prev) => ({ ...prev, show_unfilled: e.target.checked }))
                    }
                    className="h-3.5 w-3.5 rounded border-outline accent-primary"
                  />
                  <span>Show unfilled track</span>
                </label>
              </div>
            )}
          </div>
        )}

        {type === 'state-timeline' && (
          <div className="space-y-3">
            <div className="grid grid-cols-1 gap-3 rounded-lg border border-outline bg-surface-container/30 p-3 sm:grid-cols-2">
              <label className="inline-flex cursor-pointer items-center gap-2 self-end pb-2 text-xs text-on-bg-secondary">
                <input
                  type="checkbox"
                  checked={options.merge_values ?? true}
                  onChange={(e) =>
                    updateOptions((prev) => ({ ...prev, merge_values: e.target.checked }))
                  }
                  className="h-3.5 w-3.5 rounded border-outline accent-primary"
                />
                <span>Merge adjacent equal values</span>
              </label>

              <FormField label="Row Height (0.1 - 1.0)">
                <Input
                  mono
                  type="number"
                  min={0.1}
                  max={1}
                  step={0.05}
                  value={options.row_height ?? ''}
                  placeholder="0.8"
                  onChange={(e) =>
                    updateOptions((prev) => ({
                      ...prev,
                      row_height: parseOptionalNumber(e.target.value),
                    }))
                  }
                />
              </FormField>
            </div>
            {renderLegendAndTooltipControls()}
          </div>
        )}

        {type === 'table' && (
          <div className="grid grid-cols-1 gap-3 rounded-lg border border-outline bg-surface-container/30 p-3 sm:grid-cols-2">
            <FormField label="Value Reduce Calculation">
              <Select
                value={options.reduce_calc ?? 'lastNotNull'}
                onChange={(e) =>
                  updateOptions((prev) => ({ ...prev, reduce_calc: e.target.value }))
                }
              >
                {REDUCE_CALCS.map((c) => (
                  <option key={c.value} value={c.value}>
                    {c.label}
                  </option>
                ))}
              </Select>
            </FormField>
          </div>
        )}

        {type === 'heatmap' && (
          <div className="space-y-3 rounded-lg border border-outline bg-surface-container/30 p-3">
            <h5 className="text-xs font-semibold text-on-bg-secondary">Heatmap Scale</h5>
            <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
              <FormField label="Scale">
                <Select
                  value={heatmapScale.scale ?? 'linear'}
                  onChange={(e) =>
                    updateOptions((prev) => ({
                      ...prev,
                      heatmap_scale: {
                        ...(prev.heatmap_scale ?? {}),
                        scale: e.target.value as PanelHeatmapScale['scale'],
                      },
                    }))
                  }
                >
                  <option value="linear">Linear</option>
                  <option value="exponential">Exponential</option>
                  <option value="log">Logarithmic</option>
                </Select>
              </FormField>

              <FormField label="Exponent">
                <Input
                  mono
                  type="number"
                  step="any"
                  value={heatmapScale.exponent ?? ''}
                  placeholder="2"
                  onChange={(e) =>
                    updateOptions((prev) => ({
                      ...prev,
                      heatmap_scale: {
                        ...(prev.heatmap_scale ?? {}),
                        exponent: parseOptionalNumber(e.target.value),
                      },
                    }))
                  }
                />
              </FormField>

              <FormField label="Color Steps">
                <Input
                  mono
                  type="number"
                  min={1}
                  max={64}
                  value={heatmapScale.steps ?? ''}
                  placeholder="16"
                  onChange={(e) =>
                    updateOptions((prev) => ({
                      ...prev,
                      heatmap_scale: {
                        ...(prev.heatmap_scale ?? {}),
                        steps: parseOptionalInt(e.target.value, 1, 64),
                      },
                    }))
                  }
                />
              </FormField>

              <FormField label="Cell Gap (px)">
                <Input
                  mono
                  type="number"
                  min={0}
                  max={12}
                  value={heatmapScale.cell_gap ?? ''}
                  placeholder="1"
                  onChange={(e) =>
                    updateOptions((prev) => ({
                      ...prev,
                      heatmap_scale: {
                        ...(prev.heatmap_scale ?? {}),
                        cell_gap: parseOptionalInt(e.target.value, 0, 12),
                      },
                    }))
                  }
                />
              </FormField>

              <FormField label="Filter Values <=">
                <Input
                  mono
                  type="number"
                  step="any"
                  value={heatmapScale.filter_le ?? ''}
                  placeholder="0"
                  onChange={(e) =>
                    updateOptions((prev) => ({
                      ...prev,
                      heatmap_scale: {
                        ...(prev.heatmap_scale ?? {}),
                        filter_le: parseOptionalNumber(e.target.value),
                      },
                    }))
                  }
                />
              </FormField>

              <FormField label="Color Scheme">
                <Input
                  value={heatmapScale.color_scheme ?? ''}
                  placeholder="default"
                  onChange={(e) =>
                    updateOptions((prev) => ({
                      ...prev,
                      heatmap_scale: {
                        ...(prev.heatmap_scale ?? {}),
                        color_scheme: e.target.value || undefined,
                      },
                    }))
                  }
                />
              </FormField>
            </div>
          </div>
        )}

        {type === 'logs' && (
          <div className="space-y-3 rounded-lg border border-outline bg-surface-container/30 p-3">
            <h5 className="text-xs font-semibold text-on-bg-secondary">Logs Display Options</h5>
            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <FormField label="Sort Order">
                <Select
                  value={logsOpts.sort_order ?? 'desc'}
                  onChange={(e) =>
                    updateOptions((prev) => ({
                      ...prev,
                      logs_options: {
                        ...(prev.logs_options ?? {}),
                        sort_order: e.target.value as 'desc' | 'asc',
                      },
                    }))
                  }
                >
                  <option value="desc">Newest first</option>
                  <option value="asc">Oldest first</option>
                </Select>
              </FormField>

              <FormField label="Page Size">
                <Input
                  mono
                  type="number"
                  min={1}
                  max={2000}
                  value={logsOpts.page_size ?? ''}
                  placeholder="200"
                  onChange={(e) =>
                    updateOptions((prev) => ({
                      ...prev,
                      logs_options: {
                        ...(prev.logs_options ?? {}),
                        page_size: parseOptionalInt(e.target.value, 1, 2000),
                      },
                    }))
                  }
                />
              </FormField>
            </div>

            <div className="flex flex-wrap gap-4">
              {(
                [
                  ['show_time', 'Show timestamps', true],
                  ['show_labels', 'Show labels', true],
                  ['wrap_log_message', 'Wrap log lines', false],
                  ['enable_details', 'Enable row details', true],
                ] as const
              ).map(([key, label, fallback]) => (
                <label
                  key={key}
                  className="inline-flex cursor-pointer items-center gap-2 text-xs text-on-bg-secondary"
                >
                  <input
                    type="checkbox"
                    checked={logsOpts[key] ?? fallback}
                    onChange={(e) =>
                      updateOptions((prev) => ({
                        ...prev,
                        logs_options: {
                          ...(prev.logs_options ?? {}),
                          [key]: e.target.checked,
                        },
                      }))
                    }
                    className="h-3.5 w-3.5 rounded border-outline accent-primary"
                  />
                  <span>{label}</span>
                </label>
              ))}
            </div>
          </div>
        )}
      </div>
    );
  };

  const renderThresholdsTab = () => {
    const updateThresholds = (patch: Partial<PanelThresholds>) => {
      updateOptions((prev) => ({
        ...prev,
        thresholds: {
          mode: prev.thresholds?.mode ?? 'absolute',
          style: prev.thresholds?.style ?? 'off',
          steps: prev.thresholds?.steps ?? [{ value: null, color: 'ok' }],
          ...patch,
        },
      }));
    };

    const updateStep = (idx: number, patch: Partial<PanelThresholdStep>) => {
      const next = [...thresholds.steps];
      next[idx] = { ...next[idx], ...patch };
      updateThresholds({ steps: next });
    };

    const updateMapping = (idx: number, patch: Partial<PanelValueMapping>) => {
      const next = [...valueMappings];
      next[idx] = { ...next[idx], ...patch };
      updateOptions((prev) => ({ ...prev, value_mappings: next }));
    };

    return (
      <div className="space-y-6">
        <div className="space-y-3">
          <div className="flex items-center justify-between">
            <div className="flex items-center gap-2">
              <h4 className="text-xs font-semibold uppercase tracking-wide text-on-bg-secondary">
                Thresholds
              </h4>
              <span className="font-mono text-xs theia-tabular text-on-bg-muted">
                {thresholds.steps.length} / {MAX_THRESHOLD_STEPS}
              </span>
            </div>
            <Button
              size="xs"
              variant="secondary"
              disabled={thresholds.steps.length >= MAX_THRESHOLD_STEPS}
              leftIcon={<MaterialIcon name="add" size={14} />}
              onClick={() => {
                const numericSteps = thresholds.steps
                  .map((s) => s.value)
                  .filter((v): v is number => typeof v === 'number');
                const nextVal = numericSteps.length > 0 ? Math.max(...numericSteps) + 10 : 70;
                setStepKeys((prev) => [...prev, nextRowKey('step')]);
                updateThresholds({
                  steps: [...thresholds.steps, { value: nextVal, color: 'warning' }],
                });
              }}
            >
              Add Step
            </Button>
          </div>

          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <FormField label="Threshold Mode">
              <Select
                value={thresholds.mode ?? 'absolute'}
                onChange={(e) =>
                  updateThresholds({ mode: e.target.value as PanelThresholds['mode'] })
                }
              >
                <option value="absolute">Absolute</option>
                <option value="percentage">Percentage</option>
              </Select>
            </FormField>

            <FormField label="Chart Overlay Style">
              <Select
                value={thresholds.style ?? 'off'}
                onChange={(e) =>
                  updateThresholds({ style: e.target.value as PanelThresholds['style'] })
                }
              >
                <option value="off">Off</option>
                <option value="line">Dashed Line</option>
                <option value="area">Filled Area</option>
              </Select>
            </FormField>
          </div>

          <div className="space-y-2">
            {thresholds.steps.map((step, idx) => {
              const isBase = step.value === null;
              const rowKey = stepKeys[idx] ?? `step-fallback-${step.color}-${step.value ?? 'base'}`;
              return (
                <div
                  key={rowKey}
                  className="grid grid-cols-12 items-center gap-2 rounded-lg border border-outline bg-surface-container/30 p-2"
                >
                  <div className="col-span-5">
                    {isBase ? (
                      <div className="flex h-9 items-center rounded-md border border-outline bg-surface px-3 font-mono text-xs theia-tabular text-on-bg-muted">
                        Base (-∞)
                      </div>
                    ) : (
                      <Input
                        mono
                        type="number"
                        step="any"
                        aria-label={`Threshold step ${idx + 1} value`}
                        value={step.value ?? ''}
                        onChange={(e) => {
                          const parsed = parseOptionalNumber(e.target.value);
                          updateStep(idx, { value: parsed ?? 0 });
                        }}
                      />
                    )}
                  </div>

                  <div className="col-span-6">
                    <Select
                      aria-label={`Threshold step ${idx + 1} color`}
                      value={step.color}
                      onChange={(e) => updateStep(idx, { color: e.target.value })}
                    >
                      {SEMANTIC_COLORS.map((c) => (
                        <option key={c.value} value={c.value}>
                          {c.label}
                        </option>
                      ))}
                    </Select>
                  </div>

                  <div className="col-span-1 flex justify-end">
                    <IconButton
                      variant="ghost"
                      size="sm"
                      disabled={isBase && thresholds.steps.length === 1}
                      aria-label={`Remove threshold step ${idx + 1}`}
                      onClick={() => {
                        setStepKeys((prev) => prev.filter((_, i) => i !== idx));
                        updateThresholds({
                          steps: thresholds.steps.filter((_, i) => i !== idx),
                        });
                      }}
                    >
                      <MaterialIcon name="delete" size={14} />
                    </IconButton>
                  </div>
                </div>
              );
            })}
          </div>
        </div>

        <div className="space-y-3 border-t border-outline pt-4">
          <div className="flex items-center justify-between">
            <div className="flex items-center gap-2">
              <h4 className="text-xs font-semibold uppercase tracking-wide text-on-bg-secondary">
                Value Mappings
              </h4>
              <span className="font-mono text-xs theia-tabular text-on-bg-muted">
                {valueMappings.length} / {MAX_VALUE_MAPPINGS}
              </span>
            </div>
            <Button
              size="xs"
              variant="secondary"
              disabled={valueMappings.length >= MAX_VALUE_MAPPINGS}
              leftIcon={<MaterialIcon name="add" size={14} />}
              onClick={() => {
                setMappingKeys((prev) => [...prev, nextRowKey('map')]);
                updateOptions((prev) => ({
                  ...prev,
                  value_mappings: [
                    ...(prev.value_mappings ?? []),
                    { type: 'value', match: '', text: '' },
                  ],
                }));
              }}
            >
              Add Mapping
            </Button>
          </div>

          {valueMappings.length === 0 ? (
            <p className="text-xs text-on-bg-muted">
              No value mappings configured. Add a mapping to translate raw numbers or strings into
              status labels.
            </p>
          ) : (
            <div className="space-y-2">
              {valueMappings.map((mapping, idx) => (
                <div
                  key={mappingKeys[idx] ?? `map-fallback-${mapping.type}-${mapping.text}`}
                  className="grid grid-cols-12 items-end gap-2 rounded-lg border border-outline bg-surface-container/30 p-2.5"
                >
                  <div className="col-span-12 sm:col-span-2">
                    <FormField label="Type">
                      <Select
                        value={mapping.type}
                        onChange={(e) => {
                          const nextType = e.target.value as PanelValueMapping['type'];
                          updateMapping(idx, {
                            type: nextType,
                            match:
                              nextType === 'special'
                                ? 'null'
                                : nextType === 'range'
                                  ? undefined
                                  : '',
                            from: nextType === 'range' ? 0 : undefined,
                            to: nextType === 'range' ? 100 : undefined,
                          });
                        }}
                      >
                        <option value="value">Value</option>
                        <option value="range">Range</option>
                        <option value="special">Special</option>
                        <option value="regex">Regex</option>
                      </Select>
                    </FormField>
                  </div>

                  {mapping.type === 'range' ? (
                    <>
                      <div className="col-span-6 sm:col-span-2">
                        <FormField label="From">
                          <Input
                            mono
                            type="number"
                            step="any"
                            value={mapping.from ?? ''}
                            onChange={(e) =>
                              updateMapping(idx, {
                                from: parseOptionalNumber(e.target.value) ?? null,
                              })
                            }
                          />
                        </FormField>
                      </div>
                      <div className="col-span-6 sm:col-span-2">
                        <FormField label="To">
                          <Input
                            mono
                            type="number"
                            step="any"
                            value={mapping.to ?? ''}
                            onChange={(e) =>
                              updateMapping(idx, {
                                to: parseOptionalNumber(e.target.value) ?? null,
                              })
                            }
                          />
                        </FormField>
                      </div>
                    </>
                  ) : mapping.type === 'special' ? (
                    <div className="col-span-12 sm:col-span-4">
                      <FormField label="Match">
                        <Select
                          value={String(mapping.match ?? 'null')}
                          onChange={(e) => updateMapping(idx, { match: e.target.value })}
                        >
                          <option value="null">Null</option>
                          <option value="nan">NaN</option>
                          <option value="null+nan">Null or NaN</option>
                          <option value="empty">Empty string</option>
                          <option value="true">True</option>
                          <option value="false">False</option>
                        </Select>
                      </FormField>
                    </div>
                  ) : (
                    <div className="col-span-12 sm:col-span-4">
                      <FormField label={mapping.type === 'regex' ? 'Pattern' : 'Match'}>
                        <Input
                          mono
                          value={mapping.match ?? ''}
                          placeholder={mapping.type === 'regex' ? '^up$' : '1 or > 0'}
                          onChange={(e) => updateMapping(idx, { match: e.target.value })}
                        />
                      </FormField>
                    </div>
                  )}

                  <div className="col-span-6 sm:col-span-3">
                    <FormField label="Display Text">
                      <Input
                        value={mapping.text}
                        placeholder="UP"
                        onChange={(e) => updateMapping(idx, { text: e.target.value })}
                      />
                    </FormField>
                  </div>

                  <div className="col-span-5 sm:col-span-2">
                    <FormField label="Color">
                      <Select
                        value={mapping.color ?? ''}
                        onChange={(e) => updateMapping(idx, { color: e.target.value || undefined })}
                      >
                        <option value="">Default</option>
                        {SEMANTIC_COLORS.map((c) => (
                          <option key={c.value} value={c.value}>
                            {c.label}
                          </option>
                        ))}
                      </Select>
                    </FormField>
                  </div>

                  <div className="col-span-1 flex justify-end pb-1">
                    <IconButton
                      variant="ghost"
                      size="sm"
                      aria-label={`Remove value mapping ${idx + 1}`}
                      onClick={() => {
                        setMappingKeys((prev) => prev.filter((_, i) => i !== idx));
                        updateOptions((prev) => ({
                          ...prev,
                          value_mappings: (prev.value_mappings ?? []).filter((_, i) => i !== idx),
                        }));
                      }}
                    >
                      <MaterialIcon name="delete" size={14} />
                    </IconButton>
                  </div>
                </div>
              ))}
            </div>
          )}
        </div>
      </div>
    );
  };

  const renderOverridesTab = () => {
    const updateOverride = (idx: number, patch: Partial<PanelFieldOverride>) => {
      updateDraft((prev) => {
        const list = [...(prev.overrides ?? [])];
        if (!list[idx]) return prev;
        list[idx] = { ...list[idx], ...patch };
        return { ...prev, overrides: list };
      });
    };

    const updateTransform = (idx: number, next: PanelTransformation) => {
      updateOptions((prev) => {
        const list = [...(prev.transformations ?? [])];
        list[idx] = next;
        return { ...prev, transformations: list };
      });
    };

    const moveTransform = (idx: number, delta: -1 | 1) => {
      const targetIdx = idx + delta;
      if (targetIdx < 0 || targetIdx >= transformations.length) return;
      setTransformKeys((prev) => {
        const next = [...prev];
        const [k] = next.splice(idx, 1);
        next.splice(targetIdx, 0, k);
        return next;
      });
      updateOptions((prev) => {
        const list = [...(prev.transformations ?? [])];
        const [item] = list.splice(idx, 1);
        list.splice(targetIdx, 0, item);
        return { ...prev, transformations: list };
      });
    };

    return (
      <div className="space-y-6">
        <div className="space-y-3">
          <div className="flex items-center justify-between">
            <div className="flex items-center gap-2">
              <h4 className="text-xs font-semibold uppercase tracking-wide text-on-bg-secondary">
                Field Overrides
              </h4>
              <span className="font-mono text-xs theia-tabular text-on-bg-muted">
                {overrides.length} / {MAX_OVERRIDES}
              </span>
            </div>
            <Button
              size="xs"
              variant="secondary"
              disabled={overrides.length >= MAX_OVERRIDES}
              leftIcon={<MaterialIcon name="add" size={14} />}
              onClick={() => {
                setOverrideKeys((prev) => [...prev, nextRowKey('ov')]);
                updateDraft((prev) => ({
                  ...prev,
                  overrides: [...(prev.overrides ?? []), { matcher: { id: 'byName', value: '' } }],
                }));
              }}
            >
              Add Override
            </Button>
          </div>

          {overrides.length === 0 ? (
            <p className="text-xs text-on-bg-muted">
              No field overrides configured. Use overrides to assign a series to the right Y-axis,
              override units, or apply a specific color.
            </p>
          ) : (
            <div className="space-y-2.5">
              {overrides.map((ov, idx) => (
                <div
                  key={overrideKeys[idx] ?? `ov-fallback-${ov.matcher.id}-${ov.matcher.value}`}
                  className="space-y-2.5 rounded-lg border border-outline bg-surface-container/30 p-3"
                >
                  <div className="flex items-end justify-between gap-2">
                    <div className="grid flex-1 grid-cols-1 gap-2.5 sm:grid-cols-2">
                      <FormField label="Matcher Type">
                        <Select
                          value={ov.matcher.id}
                          onChange={(e) =>
                            updateOverride(idx, {
                              matcher: {
                                ...ov.matcher,
                                id: e.target.value as PanelFieldOverrideMatcher['id'],
                              },
                            })
                          }
                        >
                          <option value="byName">By Field Name</option>
                          <option value="byFrameRefID">By Target Ref ID</option>
                          <option value="byRegexp">By Regex</option>
                        </Select>
                      </FormField>

                      <FormField label="Matcher Value">
                        <Input
                          mono
                          value={ov.matcher.value}
                          placeholder={ov.matcher.id === 'byFrameRefID' ? 'B' : 'tx_bps'}
                          onChange={(e) =>
                            updateOverride(idx, {
                              matcher: { ...ov.matcher, value: e.target.value },
                            })
                          }
                        />
                      </FormField>
                    </div>

                    <IconButton
                      variant="ghost"
                      size="sm"
                      aria-label={`Remove override ${idx + 1}`}
                      onClick={() => {
                        setOverrideKeys((prev) => prev.filter((_, i) => i !== idx));
                        updateDraft((prev) => ({
                          ...prev,
                          overrides: (prev.overrides ?? []).filter((_, i) => i !== idx),
                        }));
                      }}
                    >
                      <MaterialIcon name="delete" size={14} />
                    </IconButton>
                  </div>

                  <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-5">
                    <FormField label="Axis Side">
                      <Select
                        value={ov.axis_side ?? ''}
                        onChange={(e) =>
                          updateOverride(idx, {
                            axis_side: (e.target.value || undefined) as PanelAxisSide | undefined,
                          })
                        }
                      >
                        <option value="">Default</option>
                        <option value="left">Left</option>
                        <option value="right">Right</option>
                      </Select>
                    </FormField>

                    <FormField label="Unit">
                      <Select
                        value={ov.unit ?? ''}
                        onChange={(e) => updateOverride(idx, { unit: e.target.value || undefined })}
                      >
                        <option value="">Inherit</option>
                        {CANONICAL_UNITS.map((u) => (
                          <option key={u.value} value={u.value}>
                            {u.label}
                          </option>
                        ))}
                      </Select>
                    </FormField>

                    <FormField label="Color">
                      <Select
                        value={ov.color ?? ''}
                        onChange={(e) =>
                          updateOverride(idx, { color: e.target.value || undefined })
                        }
                      >
                        <option value="">Default</option>
                        {SEMANTIC_COLORS.map((c) => (
                          <option key={c.value} value={c.value}>
                            {c.label}
                          </option>
                        ))}
                      </Select>
                    </FormField>

                    <FormField label="Display Title">
                      <Input
                        value={ov.title ?? ''}
                        placeholder="Custom label"
                        onChange={(e) =>
                          updateOverride(idx, { title: e.target.value || undefined })
                        }
                      />
                    </FormField>

                    <FormField label="Decimals">
                      <Input
                        mono
                        type="number"
                        min={0}
                        max={6}
                        value={ov.decimals ?? ''}
                        placeholder="Auto"
                        onChange={(e) =>
                          updateOverride(idx, { decimals: parseOptionalInt(e.target.value, 0, 6) })
                        }
                      />
                    </FormField>
                  </div>
                </div>
              ))}
            </div>
          )}
        </div>

        <div className="space-y-3 border-t border-outline pt-4">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex items-center gap-2">
              <h4 className="text-xs font-semibold uppercase tracking-wide text-on-bg-secondary">
                Transformations
              </h4>
              <span className="font-mono text-xs theia-tabular text-on-bg-muted">
                {transformations.length} / {MAX_TRANSFORMATIONS}
              </span>
            </div>

            <div className="flex items-center gap-2">
              <Select
                aria-label="Transformation type to add"
                className="!h-7 !w-auto !px-2 text-xs"
                value={newTransformType}
                onChange={(e) => setNewTransformType(e.target.value as PanelTransformationId)}
              >
                {TRANSFORMATION_TYPES.map((tf) => (
                  <option key={tf.value} value={tf.value}>
                    {tf.label}
                  </option>
                ))}
              </Select>
              <Button
                size="xs"
                variant="secondary"
                disabled={transformations.length >= MAX_TRANSFORMATIONS}
                leftIcon={<MaterialIcon name="add" size={14} />}
                onClick={() => {
                  setTransformKeys((prev) => [...prev, nextRowKey('tf')]);
                  updateOptions((prev) => ({
                    ...prev,
                    transformations: [
                      ...(prev.transformations ?? []),
                      createDefaultTransformation(newTransformType),
                    ],
                  }));
                }}
              >
                Add Transform
              </Button>
            </div>
          </div>

          {transformations.length === 0 ? (
            <p className="text-xs text-on-bg-muted">
              No transformations configured. Transformations run sequentially on tabular and series
              data.
            </p>
          ) : (
            <div className="space-y-2.5">
              {transformations.map((tf, idx) => {
                const tfOpts = tf.options ?? {};
                const sortList = Array.isArray(tfOpts.sort)
                  ? (tfOpts.sort as Array<{ field?: string; desc?: boolean }>)
                  : [];
                const sortEntry = sortList[0] ?? {
                  field: typeof tfOpts.field === 'string' ? tfOpts.field : 'Value',
                  desc: Boolean(tfOpts.desc),
                };

                const tfKey = transformKeys[idx] ?? `tf-fallback-${tf.id}`;
                const orgDraft = organizeDrafts[tfKey];
                const excludeKeys =
                  tfOpts.excludeByName && typeof tfOpts.excludeByName === 'object'
                    ? Object.entries(tfOpts.excludeByName as Record<string, boolean>)
                        .filter(([, hidden]) => Boolean(hidden))
                        .map(([k]) => k)
                        .join(', ')
                    : '';
                const excludeInputValue = orgDraft?.exclude ?? excludeKeys;
                const renameInputValue =
                  orgDraft?.rename ?? formatKeyValuePairs(tfOpts.renameByName);
                const indexInputValue = orgDraft?.index ?? formatKeyValuePairs(tfOpts.indexByName);

                return (
                  <div
                    key={tfKey}
                    className="space-y-2.5 rounded-lg border border-outline bg-surface-container/30 p-3"
                  >
                    <div className="flex items-center justify-between gap-2">
                      <div className="flex items-center gap-2">
                        <span className="font-mono text-xs theia-tabular text-on-bg-muted">
                          #{idx + 1}
                        </span>
                        <Badge tone="neutral" mono>
                          {tf.id}
                        </Badge>
                      </div>

                      <div className="flex items-center gap-1">
                        <IconButton
                          variant="ghost"
                          size="sm"
                          disabled={idx === 0}
                          aria-label={`Move transformation ${idx + 1} up`}
                          onClick={() => moveTransform(idx, -1)}
                        >
                          <MaterialIcon name="expand_less" size={16} />
                        </IconButton>
                        <IconButton
                          variant="ghost"
                          size="sm"
                          disabled={idx === transformations.length - 1}
                          aria-label={`Move transformation ${idx + 1} down`}
                          onClick={() => moveTransform(idx, 1)}
                        >
                          <MaterialIcon name="expand_more" size={16} />
                        </IconButton>
                        <IconButton
                          variant="ghost"
                          size="sm"
                          aria-label={`Remove transformation ${idx + 1}`}
                          onClick={() => {
                            setTransformKeys((prev) => prev.filter((_, i) => i !== idx));
                            updateOptions((prev) => ({
                              ...prev,
                              transformations: (prev.transformations ?? []).filter(
                                (_, i) => i !== idx,
                              ),
                            }));
                          }}
                        >
                          <MaterialIcon name="delete" size={14} />
                        </IconButton>
                      </div>
                    </div>

                    {tf.id === 'organize' && (
                      <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-3">
                        <FormField label="Exclude Columns (comma-separated)">
                          <Input
                            mono
                            value={excludeInputValue}
                            placeholder="instance, job"
                            onChange={(e) => {
                              const raw = e.target.value;
                              setOrganizeDrafts((prev) => ({
                                ...prev,
                                [tfKey]: { ...(prev[tfKey] ?? {}), exclude: raw },
                              }));
                              const excludeByName: Record<string, boolean> = {};
                              for (const col of raw
                                .split(',')
                                .map((s) => s.trim())
                                .filter(Boolean)) {
                                excludeByName[col] = true;
                              }
                              updateTransform(idx, {
                                ...tf,
                                options: { ...tfOpts, excludeByName },
                              });
                            }}
                          />
                        </FormField>

                        <FormField label="Rename Columns (old=new)">
                          <Input
                            mono
                            value={renameInputValue}
                            placeholder="hostname=Device, Value=CPU"
                            onChange={(e) => {
                              const raw = e.target.value;
                              setOrganizeDrafts((prev) => ({
                                ...prev,
                                [tfKey]: { ...(prev[tfKey] ?? {}), rename: raw },
                              }));
                              updateTransform(idx, {
                                ...tf,
                                options: {
                                  ...tfOpts,
                                  renameByName: parseKeyValuePairs(raw),
                                },
                              });
                            }}
                          />
                        </FormField>

                        <FormField label="Column Order (col=index)">
                          <Input
                            mono
                            value={indexInputValue}
                            placeholder="hostname=0, Value=1"
                            onChange={(e) => {
                              const raw = e.target.value;
                              setOrganizeDrafts((prev) => ({
                                ...prev,
                                [tfKey]: { ...(prev[tfKey] ?? {}), index: raw },
                              }));
                              updateTransform(idx, {
                                ...tf,
                                options: {
                                  ...tfOpts,
                                  indexByName: parseIndexPairs(raw),
                                },
                              });
                            }}
                          />
                        </FormField>
                      </div>
                    )}

                    {tf.id === 'renameByRegex' && (
                      <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-2">
                        <FormField label="Match Regex">
                          <Input
                            mono
                            value={typeof tfOpts.regex === 'string' ? tfOpts.regex : ''}
                            placeholder="^theia_(.+)$"
                            onChange={(e) =>
                              updateTransform(idx, {
                                ...tf,
                                options: { ...tfOpts, regex: e.target.value },
                              })
                            }
                          />
                        </FormField>

                        <FormField label="Replace Pattern">
                          <Input
                            mono
                            value={
                              typeof tfOpts.renamePattern === 'string' ? tfOpts.renamePattern : '$1'
                            }
                            placeholder="$1"
                            onChange={(e) =>
                              updateTransform(idx, {
                                ...tf,
                                options: { ...tfOpts, renamePattern: e.target.value },
                              })
                            }
                          />
                        </FormField>
                      </div>
                    )}

                    {tf.id === 'sortBy' && (
                      <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-2">
                        <FormField label="Sort Field">
                          <Input
                            mono
                            value={sortEntry.field ?? ''}
                            placeholder="Value"
                            onChange={(e) =>
                              updateTransform(idx, {
                                ...tf,
                                options: {
                                  sort: [{ field: e.target.value, desc: Boolean(sortEntry.desc) }],
                                },
                              })
                            }
                          />
                        </FormField>

                        <label className="inline-flex cursor-pointer items-center gap-2 self-end pb-2 text-xs text-on-bg-secondary">
                          <input
                            type="checkbox"
                            checked={Boolean(sortEntry.desc)}
                            onChange={(e) =>
                              updateTransform(idx, {
                                ...tf,
                                options: {
                                  sort: [
                                    { field: sortEntry.field ?? 'Value', desc: e.target.checked },
                                  ],
                                },
                              })
                            }
                            className="h-3.5 w-3.5 rounded border-outline accent-primary"
                          />
                          <span>Sort descending</span>
                        </label>
                      </div>
                    )}

                    {tf.id === 'limit' && (
                      <div className="max-w-xs">
                        <FormField label="Maximum Rows">
                          <Input
                            mono
                            type="number"
                            min={1}
                            value={
                              typeof tfOpts.limitField === 'number'
                                ? tfOpts.limitField
                                : typeof tfOpts.limit === 'number'
                                  ? tfOpts.limit
                                  : ''
                            }
                            placeholder="20"
                            onChange={(e) =>
                              updateTransform(idx, {
                                ...tf,
                                options: {
                                  limitField: parseOptionalInt(e.target.value, 1),
                                },
                              })
                            }
                          />
                        </FormField>
                      </div>
                    )}

                    {tf.id === 'seriesToRows' && (
                      <p className="text-xs text-on-bg-muted">
                        Converts each metric series into a tabular row with label columns and a
                        reduced Value column.
                      </p>
                    )}
                  </div>
                );
              })}
            </div>
          )}
        </div>
      </div>
    );
  };

  return (
    <ModalDialog
      open={open}
      onClose={onClose}
      titleId={titleId}
      panelClassName="flex max-h-[92vh] w-full max-w-5xl flex-col overflow-hidden rounded-xl border border-outline-strong bg-surface shadow-panel outline-none"
    >
      {/* Sticky Header */}
      <div className="flex shrink-0 items-center justify-between gap-3 border-b border-outline px-4 py-3">
        <div className="flex min-w-0 items-center gap-2">
          <h2 id={titleId} className="truncate text-sm font-semibold text-on-bg">
            {draft.title.trim() || 'Edit Panel'}
          </h2>
          <Badge tone="neutral" mono>
            {draft.type}
          </Badge>
        </div>

        <div className="flex shrink-0 items-center gap-1.5">
          <Button
            size="xs"
            variant="secondary"
            leftIcon={<MaterialIcon name="refresh" size={14} />}
            onClick={() => setPreviewRefreshGen((g) => g + 1)}
          >
            Refresh Preview
          </Button>
          <Button
            size="xs"
            variant="ghost"
            aria-expanded={!previewCollapsed}
            leftIcon={
              <MaterialIcon name={previewCollapsed ? 'expand_more' : 'expand_less'} size={16} />
            }
            onClick={() => setPreviewCollapsed((c) => !c)}
          >
            {previewCollapsed ? 'Show Preview' : 'Hide Preview'}
          </Button>
          <IconButton variant="ghost" size="sm" aria-label="Close panel editor" onClick={onClose}>
            <MaterialIcon name="close" size={16} />
          </IconButton>
        </div>
      </div>

      {/* Collapsible Live Preview Pane */}
      {!previewCollapsed && (
        <div className="shrink-0 border-b border-outline bg-surface-container/40 px-4 py-3">
          <div className="h-[260px]" data-testid="panel-editor-live-preview">
            <DashboardPanelCard
              panel={previewPanel}
              context={panelContext}
              scheduler={scheduler}
              refreshGeneration={previewRefreshGen}
            />
          </div>
        </div>
      )}

      {/* Scrollable Editor Body */}
      <div className="min-h-0 flex-1 overflow-y-auto px-4 py-3">
        <Tabs
          tabs={editorTabs}
          activeId={activeTab}
          onChange={setActiveTab}
          ariaLabel="Panel editor tabs"
          className="mb-4"
        />

        {activeTab === 'query' && renderQueryTab()}
        {activeTab === 'visualization' && renderVisualizationTab()}
        {activeTab === 'thresholds' && renderThresholdsTab()}
        {activeTab === 'overrides' && renderOverridesTab()}
      </div>

      {/* Sticky Footer */}
      <div className="flex shrink-0 items-center justify-between gap-3 border-t border-outline bg-surface px-4 py-3">
        <div className="min-w-0">
          {validationError && (
            <p role="alert" className="truncate text-xs font-medium text-status-down">
              {validationError}
            </p>
          )}
        </div>
        <div className="flex shrink-0 items-center gap-2">
          <Button variant="secondary" size="sm" onClick={onClose}>
            Cancel
          </Button>
          <Button
            variant="primary"
            size="sm"
            disabled={Boolean(validationError)}
            leftIcon={<MaterialIcon name="check" size={16} />}
            onClick={handleApply}
          >
            Apply Panel
          </Button>
        </div>
      </div>
    </ModalDialog>
  );
}

export default PanelEditorModal;
