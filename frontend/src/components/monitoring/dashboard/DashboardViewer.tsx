/**
 * Declarative Monitoring Dashboard Viewer.
 * Renders the dashboard toolbar (time presets, brush-zoom Undo stack, visibility-aware
 * auto-refresh, Clone, Open Matching Logs correlation), DashboardVariableBar, and a
 * 24-column CSS grid grouping flat spec.panels[] under collapsible row headers with a
 * shared PanelQueryScheduler and synchronized ECharts crosshair group.
 */
import { lazy, Suspense, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type {
  DashboardPanel,
  DashboardSpec,
  DashboardVariable,
  MonitoringDashboard,
} from '../../../api/monitoringDashboards';
import type { MonitoringDatasource } from '../../../api/monitoringDatasources';
import type { Area, CanvasMap, Device } from '../../../types/api';
import { ConfirmDialog } from '../../ConfirmDialog';
import { MaterialIcon } from '../../MaterialIcon';
import { Badge, Button, Select, Sheet, Skeleton } from '../../ui';
import { BUILTIN_DASHBOARD_UIDS, type MonitoringDrilldownInput } from '../drilldown';
import {
  addPanelToLayout,
  addRowToLayout,
  createDefaultPanel,
  deletePanelFromLayout,
  duplicatePanelInLayout,
  MAX_PANELS,
  normalizePanelsForSave,
  renameRowInLayout,
  toggleRowCollapseInLayout,
  updatePanelInLayout,
} from './builder/builderLayout';
import {
  type DashboardSettingsDraft,
  DashboardSettingsModal,
} from './builder/DashboardSettingsModal';
import { PanelEditorModal } from './builder/PanelEditorModal';
import { VariablesEditorDrawer } from './builder/VariablesEditorDrawer';
import { DashboardPanelCard } from './DashboardPanelCard';
import { DashboardVariableBar } from './DashboardVariableBar';
import type { PanelDataContext } from './panelDataFetcher';
import { MAX_CONCURRENT_PANEL_QUERIES, PanelQueryScheduler } from './panelQueryScheduler';
import {
  ALL_VARIABLE_SENTINEL,
  type DashboardVariableValues,
  interpolateTemplate,
  isAllSentinel,
  normalizeVariableSentinel,
} from './variableInterpolation';

const LazyDashboardBuilderGrid = lazy(() => import('./builder/DashboardBuilderGrid'));

export type DashboardTimePreset = '15m' | '1h' | '6h' | '24h' | '7d' | '30d' | '90d';
export type DashboardRefreshInterval = '' | '10s' | '30s' | '1m' | '5m';

export interface DashboardInitialScope {
  deviceId?: string;
  areaId?: string;
  vendor?: string;
  mapId?: string;
  start?: string;
  end?: string;
}

export interface DashboardSaveDraft {
  uid?: string;
  title: string;
  description: string;
  folder: string;
  tags: string[];
  required_permission?: string;
  spec: DashboardSpec;
}

export interface DashboardViewerProps {
  dashboard: MonitoringDashboard;
  devices: Device[];
  areas: Area[];
  savedMaps: CanvasMap[];
  datasources: MonitoringDatasource[];
  canReadLogs: boolean;
  canWriteDashboards: boolean;
  canReadSystemMetrics?: boolean;
  cloning?: boolean;
  saving?: boolean;
  startEditing?: boolean;
  isNewDraft?: boolean;
  initialScope?: DashboardInitialScope | null;
  onBack: () => void;
  onClone: (dashboard: MonitoringDashboard) => void;
  onCloneAndEdit?: (dashboard: MonitoringDashboard) => void;
  onExport?: (dashboard: MonitoringDashboard) => void;
  onSave?: (draft: DashboardSaveDraft) => Promise<boolean> | Promise<void> | boolean | void;
  onDiscardNew?: () => void;
  onOpenDashboard: (dashboardUid: string, scope?: DashboardInitialScope) => void;
  onOpenLogs?: (target: MonitoringDrilldownInput) => void;
  onOpenMetrics?: (target: MonitoringDrilldownInput) => void;
}

const TIME_PRESETS: ReadonlyArray<{ id: DashboardTimePreset; label: string; ms: number }> = [
  { id: '15m', label: 'Last 15m', ms: 15 * 60_000 },
  { id: '1h', label: 'Last 1h', ms: 60 * 60_000 },
  { id: '6h', label: 'Last 6h', ms: 6 * 60 * 60_000 },
  { id: '24h', label: 'Last 24h', ms: 24 * 60 * 60_000 },
  { id: '7d', label: 'Last 7d', ms: 7 * 24 * 60 * 60_000 },
  { id: '30d', label: 'Last 30d', ms: 30 * 24 * 60 * 60_000 },
  { id: '90d', label: 'Last 90d', ms: 90 * 24 * 60 * 60_000 },
];

const REFRESH_OPTIONS: ReadonlyArray<{
  id: DashboardRefreshInterval;
  label: string;
  ms: number;
}> = [
  { id: '', label: 'Off', ms: 0 },
  { id: '10s', label: '10s', ms: 10_000 },
  { id: '30s', label: '30s', ms: 30_000 },
  { id: '1m', label: '1m', ms: 60_000 },
  { id: '5m', label: '5m', ms: 5 * 60_000 },
];

// Static Tailwind col-span lookup for 24-column desktop grid so Tailwind JIT emits every class.
const LG_COL_SPAN_CLASS: Record<number, string> = {
  1: 'lg:col-span-1',
  2: 'lg:col-span-2',
  3: 'lg:col-span-3',
  4: 'lg:col-span-4',
  5: 'lg:col-span-5',
  6: 'lg:col-span-6',
  7: 'lg:col-span-7',
  8: 'lg:col-span-8',
  9: 'lg:col-span-9',
  10: 'lg:col-span-10',
  11: 'lg:col-span-11',
  12: 'lg:col-span-12',
  13: 'lg:col-span-13',
  14: 'lg:col-span-14',
  15: 'lg:col-span-15',
  16: 'lg:col-span-16',
  17: 'lg:col-span-17',
  18: 'lg:col-span-18',
  19: 'lg:col-span-19',
  20: 'lg:col-span-20',
  21: 'lg:col-span-21',
  22: 'lg:col-span-22',
  23: 'lg:col-span-23',
  24: 'lg:col-span-24',
};

interface TimeWindowState {
  preset: DashboardTimePreset | 'custom';
  startIso: string;
  endIso: string;
}

interface TimeHistoryState {
  current: TimeWindowState;
  stack: TimeWindowState[];
}

interface PanelSection {
  id: string;
  rowPanel: DashboardPanel | null;
  panels: DashboardPanel[];
}

function parsePresetFromSpec(from: string | undefined): DashboardTimePreset {
  if (!from) return '1h';
  const normalized = from.trim().toLowerCase();
  if (normalized === 'now-15m') return '15m';
  if (normalized === 'now-1h') return '1h';
  if (normalized === 'now-6h') return '6h';
  if (normalized === 'now-24h' || normalized === 'now-1d') return '24h';
  if (normalized === 'now-7d') return '7d';
  if (normalized === 'now-30d') return '30d';
  if (normalized === 'now-90d') return '90d';
  return '1h';
}

function parseRefreshFromSpec(refresh: string | undefined): DashboardRefreshInterval {
  if (refresh === '10s' || refresh === '30s' || refresh === '1m' || refresh === '5m') {
    return refresh;
  }
  return '';
}

function computePresetWindow(preset: DashboardTimePreset, nowMs = Date.now()): TimeWindowState {
  const entry = TIME_PRESETS.find((p) => p.id === preset) ?? TIME_PRESETS[1];
  return {
    preset: entry.id,
    startIso: new Date(nowMs - entry.ms).toISOString(),
    endIso: new Date(nowMs).toISOString(),
  };
}

function computeStepSeconds(startIso: string, endIso: string): number {
  const startMs = Date.parse(startIso);
  const endMs = Date.parse(endIso);
  const rangeSec =
    Number.isFinite(startMs) && Number.isFinite(endMs) && endMs > startMs
      ? Math.max(60, Math.round((endMs - startMs) / 1000))
      : 3600;
  return Math.max(15, Math.round(rangeSec / 240));
}

function buildInitialVariableValues(
  variables: DashboardVariable[],
  scope: DashboardInitialScope | null | undefined,
  devices: Device[],
  datasources: MonitoringDatasource[] = [],
): DashboardVariableValues {
  const values: DashboardVariableValues = {};

  for (const variable of variables) {
    if (
      scope?.deviceId &&
      (variable.topology_source === 'device' ||
        variable.name === 'device_id' ||
        variable.name === 'device')
    ) {
      values[variable.name] = variable.multi ? [scope.deviceId] : scope.deviceId;
      continue;
    }
    if (
      scope?.areaId &&
      (variable.topology_source === 'area' ||
        variable.name === 'area_id' ||
        variable.name === 'area')
    ) {
      values[variable.name] = variable.multi ? [scope.areaId] : scope.areaId;
      continue;
    }
    if (scope?.vendor && (variable.topology_source === 'vendor' || variable.name === 'vendor')) {
      values[variable.name] = variable.multi ? [scope.vendor] : scope.vendor;
      continue;
    }
    if (
      scope?.mapId &&
      (variable.topology_source === 'map' || variable.name === 'map_id' || variable.name === 'map')
    ) {
      values[variable.name] = variable.multi ? [scope.mapId] : scope.mapId;
      continue;
    }

    if (variable.default_value !== undefined && variable.default_value.trim().length > 0) {
      values[variable.name] = normalizeVariableSentinel(variable.default_value);
    } else if (variable.include_all) {
      values[variable.name] = ALL_VARIABLE_SENTINEL;
    } else if (variable.type === 'datasource') {
      const matching = datasources.filter(
        (ds) => !variable.datasource_kind || ds.kind === variable.datasource_kind,
      );
      const defaultDs = matching.find((ds) => ds.is_default) ?? matching[0];
      values[variable.name] = defaultDs?.uid ?? '';
    } else if (
      variable.type === 'topology' &&
      variable.topology_source === 'device' &&
      devices.length > 0
    ) {
      values[variable.name] = devices[0].id;
    } else if (variable.type === 'custom' && variable.options && variable.options.length > 0) {
      values[variable.name] = variable.options[0].value;
    } else {
      values[variable.name] = '';
    }
  }

  return values;
}

function extractConcreteScalar(value: string | string[] | undefined): string | undefined {
  if (typeof value === 'string') {
    const trimmed = value.trim();
    if (!trimmed || isAllSentinel(trimmed) || trimmed === '.*') return undefined;
    return trimmed;
  }
  if (Array.isArray(value)) {
    const concrete = value.filter(
      (item) => item.trim().length > 0 && !isAllSentinel(item) && item !== '.*',
    );
    return concrete.length === 1 ? concrete[0] : undefined;
  }
  return undefined;
}

function extractActiveTopologyScope(
  variables: DashboardVariable[],
  values: DashboardVariableValues,
): { deviceId?: string; areaId?: string; vendor?: string; mapId?: string } {
  const scope: { deviceId?: string; areaId?: string; vendor?: string; mapId?: string } = {};

  for (const variable of variables) {
    const val = extractConcreteScalar(values[variable.name]);
    if (!val) continue;

    if (
      !scope.deviceId &&
      (variable.topology_source === 'device' ||
        variable.name === 'device_id' ||
        variable.name === 'device')
    ) {
      scope.deviceId = val;
    } else if (
      !scope.areaId &&
      (variable.topology_source === 'area' ||
        variable.name === 'area_id' ||
        variable.name === 'area')
    ) {
      scope.areaId = val;
    } else if (
      !scope.vendor &&
      (variable.topology_source === 'vendor' || variable.name === 'vendor')
    ) {
      scope.vendor = val;
    } else if (
      !scope.mapId &&
      (variable.topology_source === 'map' || variable.name === 'map_id' || variable.name === 'map')
    ) {
      scope.mapId = val;
    }
  }

  return scope;
}

function groupPanelsIntoSections(panels: DashboardPanel[]): PanelSection[] {
  const sections: PanelSection[] = [];
  let currentSection: PanelSection | null = null;

  for (const panel of panels) {
    if (panel.type === 'row') {
      currentSection = {
        id: panel.id,
        rowPanel: panel,
        panels: [],
      };
      sections.push(currentSection);
    } else {
      if (!currentSection) {
        currentSection = {
          id: '__top__',
          rowPanel: null,
          panels: [],
        };
        sections.push(currentSection);
      }
      currentSection.panels.push(panel);
    }
  }

  return sections;
}

interface DashboardDraftMeta {
  uid: string;
  title: string;
  description: string;
  folder: string;
  tags: string[];
  required_permission?: string;
}

function createDraftMetaFromDashboard(dashboard: MonitoringDashboard): DashboardDraftMeta {
  return {
    uid: dashboard.uid ?? '',
    title: dashboard.title ?? '',
    description: dashboard.description ?? '',
    folder: dashboard.folder ?? 'Custom',
    tags: [...(dashboard.tags ?? [])],
    required_permission: dashboard.required_permission,
  };
}

function cloneDashboardSpec(spec: DashboardSpec): DashboardSpec {
  return JSON.parse(JSON.stringify(spec)) as DashboardSpec;
}

function buildCollapsedRowsFromPanels(
  panels: ReadonlyArray<DashboardPanel>,
): Record<string, boolean> {
  const next: Record<string, boolean> = {};
  for (const panel of panels) {
    if (panel.type === 'row') {
      next[panel.id] = Boolean(panel.collapsed);
    }
  }
  return next;
}

function resolveColSpanClass(width: number | undefined): string {
  const clamped = Math.min(24, Math.max(1, Math.round(width ?? 12)));
  return LG_COL_SPAN_CLASS[clamped] ?? 'lg:col-span-12';
}

/** Renders an interactive declarative Monitoring Dashboard with collapsible rows and shared zoom/sync. */
export function DashboardViewer({
  dashboard,
  devices,
  areas,
  savedMaps,
  datasources,
  canReadLogs,
  canWriteDashboards,
  canReadSystemMetrics = false,
  cloning = false,
  saving = false,
  startEditing = false,
  isNewDraft = false,
  initialScope = null,
  onBack,
  onClone,
  onCloneAndEdit,
  onExport,
  onSave,
  onDiscardNew,
  onOpenDashboard,
  onOpenLogs,
  onOpenMetrics,
}: DashboardViewerProps) {
  const canEditThisDashboard = canWriteDashboards && !dashboard.is_builtin;
  const [isEditing, setIsEditing] = useState<boolean>(
    () => Boolean(startEditing) && canEditThisDashboard,
  );
  const [draftMeta, setDraftMeta] = useState<DashboardDraftMeta>(() =>
    createDraftMetaFromDashboard(dashboard),
  );
  const [draftSpec, setDraftSpec] = useState<DashboardSpec>(() =>
    cloneDashboardSpec(dashboard.spec),
  );
  const [isDirty, setIsDirty] = useState(false);
  const [editingPanel, setEditingPanel] = useState<{
    panel: DashboardPanel;
    isNew: boolean;
  } | null>(null);
  const [variablesOpen, setVariablesOpen] = useState(false);
  const [settingsOpen, setSettingsOpen] = useState(false);
  const [confirmDiscardAction, setConfirmDiscardAction] = useState<'discard' | 'back' | null>(null);
  const [deletingPanelId, setDeletingPanelId] = useState<string | null>(null);

  const activeSpec = isEditing ? draftSpec : dashboard.spec;
  const variables = activeSpec.variables ?? [];
  const panels = activeSpec.panels ?? [];

  const [timeHistory, setTimeHistory] = useState<TimeHistoryState>(() => ({
    current:
      initialScope?.start && initialScope?.end
        ? {
            preset: 'custom',
            startIso: initialScope.start,
            endIso: initialScope.end,
          }
        : computePresetWindow(parsePresetFromSpec(dashboard.spec.time_range?.from)),
    stack: [],
  }));
  const timeWindow = timeHistory.current;
  const zoomStack = timeHistory.stack;
  const [refreshInterval, setRefreshInterval] = useState<DashboardRefreshInterval>(() =>
    parseRefreshFromSpec(dashboard.spec.refresh),
  );
  const [refreshGeneration, setRefreshGeneration] = useState(0);

  const [variableValues, setVariableValues] = useState<DashboardVariableValues>(() =>
    buildInitialVariableValues(variables, initialScope, devices, datasources),
  );

  const [collapsedRows, setCollapsedRows] = useState<Record<string, boolean>>(() =>
    buildCollapsedRowsFromPanels(panels),
  );

  // Reset viewer state cleanly when switching to a different dashboard or incoming scope.
  const scopeKey = useMemo(
    () =>
      JSON.stringify({
        uid: dashboard.uid,
        id: dashboard.id,
        isNewDraft,
        startEditing: Boolean(startEditing && canEditThisDashboard),
        deviceId: initialScope?.deviceId,
        areaId: initialScope?.areaId,
        vendor: initialScope?.vendor,
        mapId: initialScope?.mapId,
        start: initialScope?.start,
        end: initialScope?.end,
      }),
    [
      canEditThisDashboard,
      dashboard.id,
      dashboard.uid,
      initialScope?.areaId,
      initialScope?.deviceId,
      initialScope?.end,
      initialScope?.mapId,
      initialScope?.start,
      initialScope?.vendor,
      isNewDraft,
      startEditing,
    ],
  );
  const lastScopeKeyRef = useRef<string>(scopeKey);

  useEffect(() => {
    if (lastScopeKeyRef.current === scopeKey) return;
    lastScopeKeyRef.current = scopeKey;

    const nextVars = dashboard.spec.variables ?? [];
    const nextPanels = dashboard.spec.panels ?? [];

    setIsEditing(Boolean(startEditing) && canEditThisDashboard);
    setDraftMeta(createDraftMetaFromDashboard(dashboard));
    setDraftSpec(cloneDashboardSpec(dashboard.spec));
    setIsDirty(false);
    setEditingPanel(null);
    setVariablesOpen(false);
    setSettingsOpen(false);
    setConfirmDiscardAction(null);
    setDeletingPanelId(null);

    setTimeHistory({
      current:
        initialScope?.start && initialScope?.end
          ? {
              preset: 'custom',
              startIso: initialScope.start,
              endIso: initialScope.end,
            }
          : computePresetWindow(parsePresetFromSpec(dashboard.spec.time_range?.from)),
      stack: [],
    });
    setRefreshInterval(parseRefreshFromSpec(dashboard.spec.refresh));
    setVariableValues(buildInitialVariableValues(nextVars, initialScope, devices, datasources));

    setCollapsedRows(buildCollapsedRowsFromPanels(nextPanels));
    setRefreshGeneration((g) => g + 1);
  }, [canEditThisDashboard, dashboard, datasources, devices, initialScope, scopeKey, startEditing]);

  // Shared bounded query scheduler per dashboard instance (max 6 concurrent panel queries).
  const scheduler = useMemo(
    () => new PanelQueryScheduler(MAX_CONCURRENT_PANEL_QUERIES),
    [dashboard.uid],
  );

  // Auto-refresh timer that pauses while document.hidden is true.
  useEffect(() => {
    const entry = REFRESH_OPTIONS.find((opt) => opt.id === refreshInterval);
    if (!entry || entry.ms <= 0) return;

    const tick = () => {
      if (typeof document !== 'undefined' && document.hidden) return;
      setTimeHistory((prev) =>
        prev.current.preset === 'custom'
          ? prev
          : { ...prev, current: computePresetWindow(prev.current.preset) },
      );
      setRefreshGeneration((g) => g + 1);
    };

    const timerId = window.setInterval(tick, entry.ms);
    return () => {
      window.clearInterval(timerId);
    };
  }, [refreshInterval]);

  const handlePresetChange = useCallback((nextPreset: DashboardTimePreset) => {
    setTimeHistory({
      current: computePresetWindow(nextPreset),
      stack: [],
    });
    setRefreshGeneration((g) => g + 1);
  }, []);

  const handleManualRefresh = useCallback(() => {
    setTimeHistory((prev) =>
      prev.current.preset === 'custom'
        ? prev
        : { ...prev, current: computePresetWindow(prev.current.preset) },
    );
    setRefreshGeneration((g) => g + 1);
  }, []);

  const handleBrushRange = useCallback((startIso: string, endIso: string) => {
    setTimeHistory((prev) => ({
      current: {
        preset: 'custom',
        startIso,
        endIso,
      },
      stack: [...prev.stack, prev.current],
    }));
  }, []);

  const handleUndoZoom = useCallback(() => {
    setTimeHistory((prev) => {
      if (prev.stack.length === 0) return prev;
      return {
        current: prev.stack[prev.stack.length - 1],
        stack: prev.stack.slice(0, -1),
      };
    });
  }, []);

  const handleVariableChange = useCallback((name: string, value: string | string[]) => {
    setVariableValues((prev) => ({ ...prev, [name]: value }));
  }, []);

  const toggleRow = useCallback((rowId: string) => {
    setCollapsedRows((prev) => ({ ...prev, [rowId]: !prev[rowId] }));
  }, []);

  const stepSeconds = useMemo(
    () => computeStepSeconds(timeWindow.startIso, timeWindow.endIso),
    [timeWindow.endIso, timeWindow.startIso],
  );

  const panelContext = useMemo<PanelDataContext>(
    () => ({
      startIso: timeWindow.startIso,
      endIso: timeWindow.endIso,
      stepSeconds,
      variables,
      variableValues,
      datasources,
    }),
    [datasources, stepSeconds, timeWindow.endIso, timeWindow.startIso, variableValues, variables],
  );

  const topologyCtx = useMemo(
    () => ({ devices, areas, savedMaps, datasources }),
    [areas, datasources, devices, savedMaps],
  );

  const activeScope = useMemo(
    () => extractActiveTopologyScope(variables, variableValues),
    [variableValues, variables],
  );

  const handleOpenMatchingLogs = useCallback(() => {
    if (!canReadLogs || !onOpenLogs) return;
    onOpenLogs({
      tab: 'logs',
      start: timeWindow.startIso,
      end: timeWindow.endIso,
      deviceId: activeScope.deviceId,
      areaId: activeScope.areaId,
      vendor: activeScope.vendor,
      mapId: activeScope.mapId,
    });
  }, [activeScope, canReadLogs, onOpenLogs, timeWindow.endIso, timeWindow.startIso]);

  const handleOpenPanelMetrics = useCallback(
    (panel: DashboardPanel) => {
      if (!onOpenMetrics) return;
      const target = (panel.targets ?? []).find((t) => !t.hide && t.kind === 'metrics' && t.expr);
      const interpolatedQuery = target?.expr
        ? interpolateTemplate(target.expr, variableValues, variables, panelContext, 'promql')
        : undefined;
      onOpenMetrics({
        tab: 'metrics',
        query: interpolatedQuery,
        start: timeWindow.startIso,
        end: timeWindow.endIso,
        deviceId: activeScope.deviceId,
        areaId: activeScope.areaId,
        vendor: activeScope.vendor,
        mapId: activeScope.mapId,
      });
    },
    [
      activeScope,
      onOpenMetrics,
      panelContext,
      timeWindow.endIso,
      timeWindow.startIso,
      variableValues,
      variables,
    ],
  );

  const handleOpenPanelLogs = useCallback(
    (_panel: DashboardPanel) => {
      handleOpenMatchingLogs();
    },
    [handleOpenMatchingLogs],
  );

  const handleLogsPanelFilter = useCallback(
    (params: Record<string, string>) => {
      setVariableValues((prev) => {
        const next = { ...prev };
        let changed = false;

        if (params.device_id) {
          const deviceVar = variables.find(
            (v) => v.topology_source === 'device' || v.name === 'device_id' || v.name === 'device',
          );
          if (deviceVar) {
            next[deviceVar.name] = deviceVar.multi ? [params.device_id] : params.device_id;
            changed = true;
          }
        }

        if (params.topic) {
          const topicsVar = variables.find((v) => v.name === 'topics' || v.name === 'topic');
          if (topicsVar) {
            next[topicsVar.name] = topicsVar.multi ? [params.topic] : params.topic;
            changed = true;
          }
        }

        if (params.source_ip) {
          const searchVar = variables.find((v) => v.name === 'search' || v.type === 'textbox');
          if (searchVar) {
            next[searchVar.name] = params.source_ip;
            changed = true;
          }
        }

        return changed ? next : prev;
      });
    },
    [variables],
  );

  const handlePanelDrilldown = useCallback(
    (panel: DashboardPanel, rowParams: Record<string, string>) => {
      const drilldown = panel.drilldown;
      if (!drilldown) return;

      const resolvedDrilldownParams: Record<string, string> = {};
      for (const [key, rawVal] of Object.entries(drilldown.params ?? {})) {
        const replaced = rawVal.replace(
          /\$\{label\.([a-zA-Z0-9_.-]+)\}/g,
          (_full, labelKey: string) => rowParams[labelKey] ?? '',
        );
        if (replaced.trim().length > 0 && !/\$\{label\.[^}]+\}/.test(replaced)) {
          resolvedDrilldownParams[key] = replaced.trim();
        }
      }

      const merged: Record<string, string> = {
        ...rowParams,
        ...resolvedDrilldownParams,
      };

      const deviceId = merged.device_id || merged.deviceId || activeScope.deviceId;
      const areaId = merged.area_id || merged.areaId || activeScope.areaId;
      const vendor = merged.vendor || activeScope.vendor;

      if (drilldown.target_tab === 'logs' && canReadLogs && onOpenLogs) {
        onOpenLogs({
          tab: 'logs',
          start: timeWindow.startIso,
          end: timeWindow.endIso,
          deviceId,
          areaId,
          vendor,
        });
        return;
      }

      if (drilldown.target_tab === 'metrics' && onOpenMetrics) {
        onOpenMetrics({
          tab: 'metrics',
          start: timeWindow.startIso,
          end: timeWindow.endIso,
          deviceId,
          areaId,
          vendor,
        });
        return;
      }

      const targetUid =
        drilldown.target_dashboard_uid ||
        (deviceId ? BUILTIN_DASHBOARD_UIDS.DEVICE_OPERATIONS : undefined);

      if (targetUid) {
        onOpenDashboard(targetUid, {
          deviceId,
          areaId,
          vendor,
          start: timeWindow.preset === 'custom' ? timeWindow.startIso : undefined,
          end: timeWindow.preset === 'custom' ? timeWindow.endIso : undefined,
        });
      }
    },
    [
      activeScope,
      canReadLogs,
      onOpenDashboard,
      onOpenLogs,
      onOpenMetrics,
      timeWindow.endIso,
      timeWindow.preset,
      timeWindow.startIso,
    ],
  );

  const sections = useMemo(() => groupPanelsIntoSections(panels), [panels]);

  const defaultMetricsDatasourceUid = useMemo(() => {
    const metricsDs = datasources.filter((ds) => ds.kind === 'metrics');
    return (metricsDs.find((ds) => ds.is_default) ?? metricsDs[0])?.uid;
  }, [datasources]);

  const deletingPanel = useMemo(
    () =>
      deletingPanelId ? (draftSpec.panels.find((p) => p.id === deletingPanelId) ?? null) : null,
    [deletingPanelId, draftSpec.panels],
  );

  const settingsDraftValue = useMemo<DashboardSettingsDraft>(
    () => ({
      title: draftMeta.title,
      description: draftMeta.description,
      folder: draftMeta.folder,
      tags: draftMeta.tags,
      uid: draftMeta.uid,
      required_permission: draftMeta.required_permission,
      time_range_from: draftSpec.time_range?.from || 'now-1h',
      refresh: draftSpec.refresh ?? '',
      timezone: draftSpec.timezone === 'utc' ? 'utc' : 'browser',
    }),
    [draftMeta, draftSpec.refresh, draftSpec.time_range?.from, draftSpec.timezone],
  );

  const handleEnterEditMode = useCallback(() => {
    if (!canEditThisDashboard) return;
    setDraftMeta(createDraftMetaFromDashboard(dashboard));
    setDraftSpec(cloneDashboardSpec(dashboard.spec));
    setIsDirty(false);
    setEditingPanel(null);
    setVariablesOpen(false);
    setSettingsOpen(false);
    setConfirmDiscardAction(null);
    setDeletingPanelId(null);
    setIsEditing(true);
  }, [canEditThisDashboard, dashboard]);

  const atPanelCap = draftSpec.panels.length >= MAX_PANELS;
  const panelCapTitle = atPanelCap ? `Maximum of ${MAX_PANELS} panels reached` : undefined;

  const handleBuilderLayoutChange = useCallback((nextPanels: DashboardPanel[]) => {
    setDraftSpec((prev) => ({ ...prev, panels: nextPanels }));
    setIsDirty(true);
  }, []);

  const handleAddPanel = useCallback(() => {
    if (draftSpec.panels.length >= MAX_PANELS) return;
    const nextPanel = createDefaultPanel(
      draftSpec.panels,
      'timeseries',
      defaultMetricsDatasourceUid,
    );
    setEditingPanel({ panel: nextPanel, isNew: true });
  }, [defaultMetricsDatasourceUid, draftSpec.panels]);

  const handleAddRow = useCallback(() => {
    if (draftSpec.panels.length >= MAX_PANELS) return;
    setDraftSpec((prev) => {
      const nextPanels = addRowToLayout(prev.panels);
      if (nextPanels.length === prev.panels.length) return prev;
      return { ...prev, panels: nextPanels };
    });
    setIsDirty(true);
  }, [draftSpec.panels.length]);

  const handleEditPanel = useCallback((panel: DashboardPanel) => {
    setEditingPanel({ panel, isNew: false });
  }, []);

  const handleApplyPanel = useCallback(
    (updatedPanel: DashboardPanel) => {
      if (editingPanel?.isNew && draftSpec.panels.length >= MAX_PANELS) {
        setEditingPanel(null);
        return;
      }
      setDraftSpec((prev) => ({
        ...prev,
        panels: editingPanel?.isNew
          ? addPanelToLayout(prev.panels, updatedPanel)
          : updatePanelInLayout(prev.panels, updatedPanel),
      }));
      setIsDirty(true);
      setEditingPanel(null);
    },
    [draftSpec.panels.length, editingPanel?.isNew],
  );

  const handleDuplicatePanel = useCallback(
    (panel: DashboardPanel) => {
      if (draftSpec.panels.length >= MAX_PANELS) return;
      setDraftSpec((prev) => {
        const nextPanels = duplicatePanelInLayout(prev.panels, panel.id);
        if (nextPanels.length === prev.panels.length) return prev;
        return { ...prev, panels: nextPanels };
      });
      setIsDirty(true);
    },
    [draftSpec.panels.length],
  );

  const handleConfirmDeletePanel = useCallback(() => {
    if (!deletingPanelId) return;
    setDraftSpec((prev) => ({
      ...prev,
      panels: deletePanelFromLayout(prev.panels, deletingPanelId),
    }));
    setIsDirty(true);
    setDeletingPanelId(null);
  }, [deletingPanelId]);

  const handleToggleRowCollapseInBuilder = useCallback((rowId: string) => {
    setDraftSpec((prev) => ({
      ...prev,
      panels: toggleRowCollapseInLayout(prev.panels, rowId),
    }));
    setIsDirty(true);
  }, []);

  const handleRenameRow = useCallback((rowId: string, title: string) => {
    setDraftSpec((prev) => ({
      ...prev,
      panels: renameRowInLayout(prev.panels, rowId, title),
    }));
    setIsDirty(true);
  }, []);

  const handleDeleteRow = useCallback((rowId: string) => {
    setDraftSpec((prev) => ({
      ...prev,
      panels: deletePanelFromLayout(prev.panels, rowId),
    }));
    setIsDirty(true);
  }, []);

  const handleApplyVariables = useCallback(
    (nextVariables: DashboardVariable[]) => {
      setDraftSpec((prev) => ({ ...prev, variables: nextVariables }));
      setVariableValues((prev) => {
        const defaults = buildInitialVariableValues(nextVariables, null, devices, datasources);
        const merged: DashboardVariableValues = {};
        for (const variable of nextVariables) {
          merged[variable.name] =
            prev[variable.name] !== undefined ? prev[variable.name] : defaults[variable.name];
        }
        return merged;
      });
      setIsDirty(true);
      setVariablesOpen(false);
    },
    [datasources, devices],
  );

  const handleApplySettings = useCallback((next: DashboardSettingsDraft) => {
    setDraftMeta({
      uid: next.uid,
      title: next.title,
      description: next.description,
      folder: next.folder,
      tags: next.tags,
      required_permission: next.required_permission,
    });
    setDraftSpec((prev) => ({
      ...prev,
      time_range: {
        from: next.time_range_from,
        to: prev.time_range?.to || 'now',
      },
      refresh: next.refresh,
      timezone: next.timezone,
    }));
    setRefreshInterval(parseRefreshFromSpec(next.refresh));
    setIsDirty(true);
    setSettingsOpen(false);
  }, []);

  const executeDiscard = useCallback(
    (action: 'discard' | 'back') => {
      setConfirmDiscardAction(null);
      setIsDirty(false);
      setEditingPanel(null);
      setVariablesOpen(false);
      setSettingsOpen(false);
      setDeletingPanelId(null);

      if (isNewDraft && onDiscardNew) {
        setIsEditing(false);
        onDiscardNew();
        return;
      }

      setDraftMeta(createDraftMetaFromDashboard(dashboard));
      setDraftSpec(cloneDashboardSpec(dashboard.spec));
      setRefreshInterval(parseRefreshFromSpec(dashboard.spec.refresh));
      setVariableValues((prev) => {
        const savedVars = dashboard.spec.variables ?? [];
        const defaults = buildInitialVariableValues(savedVars, initialScope, devices, datasources);
        const restored: DashboardVariableValues = {};
        for (const variable of savedVars) {
          restored[variable.name] =
            prev[variable.name] !== undefined ? prev[variable.name] : defaults[variable.name];
        }
        return restored;
      });
      setIsEditing(false);

      if (action === 'back') {
        onBack();
      }
    },
    [dashboard, datasources, devices, initialScope, isNewDraft, onBack, onDiscardNew],
  );

  const handleDiscardClick = useCallback(() => {
    if (isDirty) {
      setConfirmDiscardAction('discard');
      return;
    }
    executeDiscard('discard');
  }, [executeDiscard, isDirty]);

  const handleBackClick = useCallback(() => {
    if (isEditing && isDirty) {
      setConfirmDiscardAction('back');
      return;
    }
    if (isNewDraft && onDiscardNew) {
      onDiscardNew();
      return;
    }
    onBack();
  }, [isEditing, isDirty, isNewDraft, onBack, onDiscardNew]);

  const handleSaveClick = useCallback(async () => {
    if (!onSave || saving) return;
    const normalizedSpec: DashboardSpec = {
      ...draftSpec,
      panels: normalizePanelsForSave(draftSpec.panels),
    };
    const result = await onSave({
      uid: draftMeta.uid || undefined,
      title: draftMeta.title.trim() || 'Untitled Dashboard',
      description: draftMeta.description,
      folder: draftMeta.folder.trim() || 'Custom',
      tags: draftMeta.tags,
      required_permission: draftMeta.required_permission,
      spec: normalizedSpec,
    });
    if (result !== false) {
      setDraftSpec(normalizedSpec);
      setCollapsedRows(buildCollapsedRowsFromPanels(normalizedSpec.panels));
      setIsDirty(false);
      setIsEditing(false);
    }
  }, [draftMeta, draftSpec, onSave, saving]);

  const displayTitle = isEditing ? draftMeta.title || 'Untitled Dashboard' : dashboard.title;

  return (
    <div data-testid="dashboard-viewer" className="flex min-h-full flex-col bg-bg text-on-bg">
      <div className="flex flex-wrap items-center justify-between gap-2 border-b border-outline bg-surface px-4 py-2.5">
        <div className="flex min-w-0 items-center gap-2.5">
          <Button variant="secondary" size="xs" onClick={handleBackClick} disabled={saving}>
            Back
          </Button>
          <h2 className="truncate text-sm font-semibold tracking-tight text-on-bg">
            {displayTitle}
          </h2>
          {isNewDraft ? (
            <Badge tone="warning">Draft</Badge>
          ) : (
            <Badge tone={dashboard.is_builtin ? 'primary' : 'neutral'}>
              {dashboard.is_builtin ? 'Built-in' : 'Custom'}
            </Badge>
          )}
          {isEditing && isDirty && <Badge tone="warning">Unsaved</Badge>}
        </div>

        <div className="flex flex-wrap items-center gap-2">
          {isEditing ? (
            <>
              <Button
                variant="secondary"
                size="xs"
                leftIcon={<MaterialIcon name="add" size={14} />}
                onClick={handleAddPanel}
                disabled={saving || atPanelCap}
                title={panelCapTitle}
              >
                Add Panel
              </Button>
              <Button
                variant="secondary"
                size="xs"
                leftIcon={<MaterialIcon name="add" size={14} />}
                onClick={handleAddRow}
                disabled={saving || atPanelCap}
                title={panelCapTitle}
              >
                Add Row
              </Button>
              <Button
                variant="secondary"
                size="xs"
                leftIcon={<MaterialIcon name="tune" size={14} />}
                onClick={() => setVariablesOpen(true)}
                disabled={saving}
              >
                Variables
              </Button>
              <Button
                variant="secondary"
                size="xs"
                leftIcon={<MaterialIcon name="settings" size={14} />}
                onClick={() => setSettingsOpen(true)}
                disabled={saving}
              >
                Settings
              </Button>
            </>
          ) : (
            <>
              {onExport && (
                <Button
                  variant="secondary"
                  size="xs"
                  leftIcon={<MaterialIcon name="download" size={14} />}
                  onClick={() => onExport(dashboard)}
                  disabled={cloning}
                >
                  Export JSON
                </Button>
              )}

              {canWriteDashboards && (
                <Button
                  variant="secondary"
                  size="xs"
                  leftIcon={<MaterialIcon name="content_copy" size={14} />}
                  onClick={() => onClone(dashboard)}
                  loading={cloning}
                  disabled={cloning}
                >
                  Clone
                </Button>
              )}

              {canWriteDashboards && dashboard.is_builtin && onCloneAndEdit && (
                <Button
                  variant="secondary"
                  size="xs"
                  leftIcon={<MaterialIcon name="edit" size={14} />}
                  onClick={() => onCloneAndEdit(dashboard)}
                  disabled={cloning}
                >
                  Clone & Edit
                </Button>
              )}

              {canEditThisDashboard && (
                <Button
                  variant="primary"
                  size="xs"
                  leftIcon={<MaterialIcon name="edit" size={14} />}
                  onClick={handleEnterEditMode}
                  disabled={cloning}
                >
                  Edit Dashboard
                </Button>
              )}
            </>
          )}

          <Select
            aria-label="Time range"
            mono
            value={timeWindow.preset}
            onChange={(e) => {
              const val = e.target.value;
              if (val !== 'custom') {
                handlePresetChange(val as DashboardTimePreset);
              }
            }}
            className="h-8 w-auto min-w-[110px] py-0 text-xs"
          >
            {TIME_PRESETS.map((preset) => (
              <option key={preset.id} value={preset.id}>
                {preset.label}
              </option>
            ))}
            {timeWindow.preset === 'custom' && <option value="custom">Zoomed range</option>}
          </Select>

          {zoomStack.length > 0 && (
            <Button
              variant="secondary"
              size="xs"
              leftIcon={<MaterialIcon name="history" size={14} />}
              onClick={handleUndoZoom}
            >
              Undo Zoom
            </Button>
          )}

          <Select
            aria-label="Auto-refresh interval"
            mono
            value={refreshInterval}
            onChange={(e) => setRefreshInterval(e.target.value as DashboardRefreshInterval)}
            className="h-8 w-auto min-w-[82px] py-0 text-xs"
          >
            {REFRESH_OPTIONS.map((opt) => (
              <option key={opt.id || 'off'} value={opt.id}>
                {opt.label}
              </option>
            ))}
          </Select>

          <Button
            variant="secondary"
            size="xs"
            leftIcon={<MaterialIcon name="refresh" size={14} />}
            onClick={handleManualRefresh}
          >
            Refresh
          </Button>

          {!isEditing && canReadLogs && onOpenLogs && (
            <Button
              variant="secondary"
              size="xs"
              leftIcon={<MaterialIcon name="description" size={14} />}
              onClick={handleOpenMatchingLogs}
            >
              Open Matching Logs
            </Button>
          )}

          {isEditing && (
            <>
              <Button
                variant="secondary"
                size="xs"
                leftIcon={<MaterialIcon name="close" size={14} />}
                onClick={handleDiscardClick}
                disabled={saving}
              >
                Discard
              </Button>
              <Button
                variant="primary"
                size="xs"
                leftIcon={<MaterialIcon name="check" size={14} />}
                onClick={() => {
                  void handleSaveClick();
                }}
                disabled={(!isDirty && !isNewDraft) || saving}
                loading={saving}
              >
                Save
              </Button>
            </>
          )}
        </div>
      </div>

      <DashboardVariableBar
        variables={variables}
        values={variableValues}
        onChange={handleVariableChange}
        topologyCtx={topologyCtx}
        timeCtx={panelContext}
        refreshToken={refreshGeneration}
      />

      <div className="flex flex-1 flex-col gap-4 p-4">
        {isEditing ? (
          <Suspense
            fallback={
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
            }
          >
            <LazyDashboardBuilderGrid
              panels={draftSpec.panels}
              context={panelContext}
              refreshGeneration={refreshGeneration}
              syncGroup={dashboard.uid || 'draft-dashboard'}
              scheduler={scheduler}
              onBrushRange={handleBrushRange}
              onLayoutChange={handleBuilderLayoutChange}
              onEditPanel={handleEditPanel}
              onDuplicatePanel={handleDuplicatePanel}
              onDeletePanel={(panel) => setDeletingPanelId(panel.id)}
              onToggleRowCollapse={handleToggleRowCollapseInBuilder}
              onRenameRow={handleRenameRow}
              onDeleteRow={handleDeleteRow}
              onAddPanel={handleAddPanel}
              onAddRow={handleAddRow}
            />
          </Suspense>
        ) : (
          sections.map((section) => {
            const isCollapsed = section.rowPanel
              ? Boolean(collapsedRows[section.rowPanel.id])
              : false;

            return (
              <section key={section.id} className="flex flex-col gap-3">
                {section.rowPanel && (
                  <button
                    type="button"
                    aria-expanded={!isCollapsed}
                    onClick={() => toggleRow(section.rowPanel!.id)}
                    className="flex w-full items-center justify-between gap-2 rounded-lg border border-outline bg-surface px-3 py-2 text-left transition-colors hover:border-outline-strong"
                  >
                    <div className="flex items-center gap-2">
                      <MaterialIcon name={isCollapsed ? 'expand_more' : 'expand_less'} size={16} />
                      <span className="text-xs font-semibold tracking-tight text-on-bg">
                        {section.rowPanel.title}
                      </span>
                    </div>
                    <Badge tone="neutral" mono>
                      {section.panels.length} {section.panels.length === 1 ? 'panel' : 'panels'}
                    </Badge>
                  </button>
                )}

                {!isCollapsed && section.panels.length > 0 && (
                  <div className="grid grid-cols-1 gap-3 lg:grid-cols-24">
                    {section.panels.map((panel) => {
                      const minHeight = Math.max(160, (panel.grid_pos?.h ?? 6) * 32);
                      return (
                        <div
                          key={panel.id}
                          className={resolveColSpanClass(panel.grid_pos?.w)}
                          style={{ minHeight }}
                        >
                          <DashboardPanelCard
                            panel={panel}
                            context={panelContext}
                            refreshGeneration={refreshGeneration}
                            syncGroup={dashboard.uid}
                            scheduler={scheduler}
                            onBrushRange={handleBrushRange}
                            onOpenMetricsExplorer={
                              onOpenMetrics ? handleOpenPanelMetrics : undefined
                            }
                            onOpenLogsExplorer={
                              canReadLogs && onOpenLogs ? handleOpenPanelLogs : undefined
                            }
                            onDrilldown={panel.drilldown ? handlePanelDrilldown : undefined}
                            onLogsFilter={panel.type === 'logs' ? handleLogsPanelFilter : undefined}
                          />
                        </div>
                      );
                    })}
                  </div>
                )}
              </section>
            );
          })
        )}
      </div>

      {isEditing && (
        <>
          <PanelEditorModal
            open={editingPanel !== null}
            panel={editingPanel?.panel ?? null}
            panelContext={panelContext}
            variables={draftSpec.variables}
            datasources={datasources}
            scheduler={scheduler}
            canReadSystemMetrics={canReadSystemMetrics}
            onClose={() => setEditingPanel(null)}
            onApply={handleApplyPanel}
          />

          <VariablesEditorDrawer
            open={variablesOpen}
            variables={draftSpec.variables}
            datasources={datasources}
            onClose={() => setVariablesOpen(false)}
            onApply={handleApplyVariables}
          />

          <DashboardSettingsModal
            open={settingsOpen}
            isNewDraft={isNewDraft}
            canReadSystemMetrics={canReadSystemMetrics}
            value={settingsDraftValue}
            onClose={() => setSettingsOpen(false)}
            onApply={handleApplySettings}
          />

          <ConfirmDialog
            open={deletingPanel !== null}
            title="Delete panel"
            message={
              deletingPanel
                ? `Remove "${deletingPanel.title}" from this dashboard? You can discard unsaved changes before saving.`
                : ''
            }
            confirmLabel="Delete Panel"
            tone="danger"
            onConfirm={handleConfirmDeletePanel}
            onCancel={() => setDeletingPanelId(null)}
          />

          <ConfirmDialog
            open={confirmDiscardAction !== null}
            title="Discard unsaved changes"
            message="You have unsaved dashboard edits. Discard all changes?"
            confirmLabel="Discard"
            tone="danger"
            onConfirm={() => {
              if (confirmDiscardAction) {
                executeDiscard(confirmDiscardAction);
              }
            }}
            onCancel={() => setConfirmDiscardAction(null)}
          />
        </>
      )}
    </div>
  );
}
