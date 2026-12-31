/**
 * Dashboard variable interpolation, PromQL/LogsQL escaping, topological DAG chained
 * variable resolution, and legend template formatting.
 */
import type { DashboardVariable, DashboardVariableOption } from '../../../api/monitoringDashboards';
import {
  fetchMonitoringMetricLabelValues,
  type MonitoringDatasource,
} from '../../../api/monitoringDatasources';
import type { Area, CanvasMap, Device } from '../../../types/api';
import { escapePromQLLabelValue, escapePromQLRegex, escapeRegexLiteral } from '../drilldown';

export const ALL_VARIABLE_SENTINEL = '__all__';

/** Returns true when a variable value represents the canonical "All" sentinel (`__all__` or `$__all`). */
export function isAllSentinel(value: string): boolean {
  return value === ALL_VARIABLE_SENTINEL || value === '$__all';
}

/** Normalizes legacy/preset `$__all` sentinels into `ALL_VARIABLE_SENTINEL`. */
export function normalizeVariableSentinel(value: string): string {
  return isAllSentinel(value) ? ALL_VARIABLE_SENTINEL : value;
}

export type DashboardVariableValues = Record<string, string | string[]>;

export interface DashboardTimeContext {
  startIso: string;
  endIso: string;
  stepSeconds?: number;
}

export interface TopologyVariableContext {
  devices?: Device[];
  areas?: Area[];
  savedMaps?: CanvasMap[];
  datasources?: MonitoringDatasource[];
}

export type InterpolationMode = 'promql' | 'logsql' | 'text';

/** Escapes a string literal for safe embedding inside LogsQL double quotes. */
export function escapeLogsQLString(value: string): string {
  return value
    .replace(/\\/g, '\\\\')
    .replace(/"/g, '\\"')
    .replace(/\n/g, '\\n')
    .replace(/\r/g, '\\r')
    .replace(/\t/g, '\\t');
}

/** Escapes regex metacharacters and LogsQL string escapes for safe regex filters. */
export function escapeLogsQLRegex(value: string): string {
  return escapeLogsQLString(escapeRegexLiteral(value));
}

function formatCompactDuration(seconds: number): string {
  const clamped = Math.max(1, Math.round(seconds));
  if (clamped % 86400 === 0) return `${clamped / 86400}d`;
  if (clamped % 3600 === 0) return `${clamped / 3600}h`;
  if (clamped % 60 === 0) return `${clamped / 60}m`;
  return `${clamped}s`;
}

/** Computes built-in `$__range`, `$__interval`, and `$__rate_interval` strings. */
export function computeIntervalVariables(
  startIso: string,
  endIso: string,
  stepSeconds?: number,
): { range: string; interval: string; rateInterval: string } {
  const startMs = Date.parse(startIso);
  const endMs = Date.parse(endIso);
  const rangeSec =
    Number.isFinite(startMs) && Number.isFinite(endMs) && endMs > startMs
      ? Math.max(1, Math.round((endMs - startMs) / 1000))
      : 3600;

  const computedStep =
    typeof stepSeconds === 'number' && Number.isFinite(stepSeconds) && stepSeconds > 0
      ? Math.round(stepSeconds)
      : Math.max(15, Math.round(rangeSec / 240));

  // Minimum 1m for 30s scrapes; otherwise max(4 * 15s, stepSeconds).
  const rateSec = Math.max(60, computedStep);

  return {
    range: formatCompactDuration(rangeSec),
    interval: formatCompactDuration(computedStep),
    rateInterval: formatCompactDuration(rateSec),
  };
}

/** Returns true when a textbox or single-select variable value is empty/unset. */
export function isEmptyVariableValue(value: string | string[] | undefined): boolean {
  if (value === undefined) return true;
  if (Array.isArray(value)) {
    return value.length === 0 || value.every((item) => item.trim().length === 0);
  }
  return value.trim().length === 0;
}

/** Returns `undefined` when a string is blank, enabling clean omission of empty textbox filters. */
export function omitIfEmpty(value: string | undefined): string | undefined {
  if (value === undefined) return undefined;
  const trimmed = value.trim();
  return trimmed.length > 0 ? trimmed : undefined;
}

function escapeSingleValue(value: string, mode: InterpolationMode): string {
  if (mode === 'promql') return escapePromQLLabelValue(value);
  if (mode === 'logsql') return escapeLogsQLString(value);
  return value;
}

function escapeRegexValue(value: string, mode: InterpolationMode): string {
  if (mode === 'promql') return escapePromQLRegex(value);
  if (mode === 'logsql') return escapeLogsQLRegex(value);
  return escapeRegexLiteral(value);
}

function formatVariableReplacement(
  rawValue: string | string[] | undefined,
  variable: DashboardVariable | undefined,
  format: string | undefined,
  mode: InterpolationMode,
): string {
  const allValue = variable?.all_value ?? '.*';
  const list = Array.isArray(rawValue)
    ? rawValue.filter((item) => item.length > 0)
    : typeof rawValue === 'string' && rawValue.length > 0
      ? [rawValue]
      : [];

  const isAll = list.length === 0 || list.some((item) => isAllSentinel(item));

  if (format === 'raw') {
    if (isAll) return variable?.include_all ? allValue : '';
    return list.join(',');
  }

  if (format === 'csv') {
    if (isAll) return variable?.include_all ? allValue : '';
    return list.map((item) => escapeSingleValue(item, mode)).join(',');
  }

  if (format === 'pipe') {
    if (isAll) return variable?.include_all ? allValue : '';
    return list.map((item) => escapeSingleValue(item, mode)).join('|');
  }

  if (format === 'regex') {
    if (isAll) return variable?.include_all ? allValue : '';
    if (list.length === 1) return escapeRegexValue(list[0], mode);
    return list.map((item) => escapeRegexValue(item, mode)).join('|');
  }

  // Default formatting (no explicit :format modifier)
  if (isAll) {
    if (variable?.include_all) {
      return mode === 'text' ? 'All' : allValue;
    }
    return '';
  }

  if (list.length === 1) {
    if (variable?.multi && mode !== 'text') {
      return escapeRegexValue(list[0], mode);
    }
    return escapeSingleValue(list[0], mode);
  }

  if (mode === 'text') {
    return list.join(', ');
  }
  return list.map((item) => escapeRegexValue(item, mode)).join('|');
}

const BRACED_VAR_RE = /\$\{([a-zA-Z_][a-zA-Z0-9_]*)(?::([a-zA-Z]+))?\}/g;
const BARE_VAR_RE = /\$([a-zA-Z_][a-zA-Z0-9_]*)/g;

/**
 * Interpolates `$var`, `${var}`, `${var:regex|pipe|csv|raw}`, `$__range`,
 * `$__rate_interval`, and `$__interval` with mode-appropriate escaping.
 */
export function interpolateTemplate(
  input: string,
  values: DashboardVariableValues,
  variables: DashboardVariable[],
  timeCtx: DashboardTimeContext,
  mode: InterpolationMode = 'promql',
): string {
  if (!input?.includes('$')) return input;

  const varByName = new Map<string, DashboardVariable>(
    variables.map((variable) => [variable.name, variable]),
  );
  const intervals = computeIntervalVariables(timeCtx.startIso, timeCtx.endIso, timeCtx.stepSeconds);

  const resolveToken = (name: string, format?: string): string | null => {
    if (name === '__range') return intervals.range;
    if (name === '__interval') return intervals.interval;
    if (name === '__rate_interval') return intervals.rateInterval;

    const variable = varByName.get(name);
    if (!variable && !(name in values)) {
      return null;
    }
    return formatVariableReplacement(values[name], variable, format, mode);
  };

  let out = input.replace(BRACED_VAR_RE, (full, name: string, format?: string) => {
    const resolved = resolveToken(name, format);
    return resolved === null ? full : resolved;
  });

  out = out.replace(BARE_VAR_RE, (full, name: string) => {
    const resolved = resolveToken(name);
    return resolved === null ? full : resolved;
  });

  return out;
}

/** Extracts referenced variable names from a query string for topological DAG ordering. */
export function extractVariableDependencies(
  query: string | undefined,
  knownNames: Set<string>,
): string[] {
  if (!query) return [];
  const deps = new Set<string>();
  for (const match of query.matchAll(BRACED_VAR_RE)) {
    const name = match[1];
    if (name && knownNames.has(name)) deps.add(name);
  }
  for (const match of query.matchAll(BARE_VAR_RE)) {
    const name = match[1];
    if (name && knownNames.has(name)) deps.add(name);
  }
  return Array.from(deps);
}

/** Topologically sorts dashboard variables so chained dependencies resolve before dependents. */
export function topologicalSortVariables(variables: DashboardVariable[]): DashboardVariable[] {
  const byName = new Map<string, DashboardVariable>(variables.map((v) => [v.name, v]));
  const knownNames = new Set(byName.keys());
  const visited = new Set<string>();
  const visiting = new Set<string>();
  const ordered: DashboardVariable[] = [];

  const visit = (name: string) => {
    if (visited.has(name) || visiting.has(name)) return;
    const variable = byName.get(name);
    if (!variable) return;
    visiting.add(name);
    const deps = new Set([
      ...extractVariableDependencies(variable.query, knownNames),
      ...extractVariableDependencies(variable.datasource_uid, knownNames),
    ]);
    for (const dep of deps) {
      if (dep !== name) {
        visit(dep);
      }
    }
    visiting.delete(name);
    visited.add(name);
    ordered.push(variable);
  };

  for (const variable of variables) {
    visit(variable.name);
  }
  return ordered;
}

interface ParsedLabelValuesQuery {
  label: string;
  match?: string;
}

const LABEL_VALUES_WITH_MATCH_RE =
  /^\s*label_values\s*\(\s*(.+?)\s*,\s*([a-zA-Z_][a-zA-Z0-9_]*)\s*\)\s*$/;
const LABEL_VALUES_SIMPLE_RE = /^\s*label_values\s*\(\s*([a-zA-Z_][a-zA-Z0-9_]*)\s*\)\s*$/;

function parseLabelValuesQuery(query: string): ParsedLabelValuesQuery | null {
  const withMatch = LABEL_VALUES_WITH_MATCH_RE.exec(query);
  if (withMatch) {
    return { match: withMatch[1].trim(), label: withMatch[2].trim() };
  }
  const simple = LABEL_VALUES_SIMPLE_RE.exec(query);
  if (simple) {
    return { label: simple[1].trim() };
  }
  return null;
}

function resolveTopologyOptions(
  variable: DashboardVariable,
  ctx: TopologyVariableContext,
): DashboardVariableOption[] {
  switch (variable.topology_source) {
    case 'device':
      return (ctx.devices ?? [])
        .map((device) => ({
          label: device.ip
            ? `${device.hostname || device.id} (${device.ip})`
            : device.hostname || device.id,
          value: device.id,
        }))
        .sort((a, b) => a.label.localeCompare(b.label));
    case 'area':
      return (ctx.areas ?? [])
        .map((area) => ({ label: area.name, value: area.id }))
        .sort((a, b) => a.label.localeCompare(b.label));
    case 'vendor': {
      const vendors = Array.from(
        new Set(
          (ctx.devices ?? [])
            .map((device) => device.vendor?.trim())
            .filter((vendor): vendor is string => Boolean(vendor)),
        ),
      ).sort((a, b) => a.localeCompare(b));
      return vendors.map((vendor) => ({ label: vendor, value: vendor }));
    }
    case 'map':
      return (ctx.savedMaps ?? [])
        .map((map) => ({ label: map.name, value: map.id }))
        .sort((a, b) => a.label.localeCompare(b.label));
    default:
      return [];
  }
}

function resolveDatasourceIdForVariable(
  variable: DashboardVariable,
  workingValues: DashboardVariableValues,
  variables: DashboardVariable[],
  timeCtx: DashboardTimeContext,
  datasources: MonitoringDatasource[] | undefined,
): string | undefined {
  if (!variable.datasource_uid?.trim() || !datasources) return undefined;
  const resolvedUid = interpolateTemplate(
    variable.datasource_uid,
    workingValues,
    variables,
    timeCtx,
    'text',
  ).trim();
  const targetKind = variable.datasource_kind ?? 'metrics';
  if (!resolvedUid || resolvedUid === 'All' || isAllSentinel(resolvedUid)) {
    const defaultDs = datasources.find((item) => item.kind === targetKind && item.is_default);
    if (!defaultDs || (defaultDs.is_system && defaultDs.is_default)) return undefined;
    return defaultDs.id;
  }
  const ds = datasources.find(
    (item) => item.uid === resolvedUid || item.id === resolvedUid || item.name === resolvedUid,
  );
  if (!ds) return undefined;
  if (ds.is_system && ds.is_default) return undefined;
  return ds.id;
}

/**
 * Resolves options for all dashboard variables in topological DAG order, supporting
 * `topology` (device/area/vendor/map), `query` (via label-values API), `datasource`,
 * `custom`, and `textbox` variable types.
 */
export async function resolveDashboardVariables(
  variables: DashboardVariable[],
  currentValues: DashboardVariableValues,
  topologyCtx: TopologyVariableContext,
  timeCtx: DashboardTimeContext,
  signal?: AbortSignal,
): Promise<Record<string, DashboardVariableOption[]>> {
  const sorted = topologicalSortVariables(variables);
  const resolvedOptions: Record<string, DashboardVariableOption[]> = {};
  const workingValues: DashboardVariableValues = { ...currentValues };

  for (const variable of sorted) {
    if (signal?.aborted) break;

    let options: DashboardVariableOption[] = [];

    switch (variable.type) {
      case 'topology':
        options = resolveTopologyOptions(variable, topologyCtx);
        break;

      case 'datasource':
        options = (topologyCtx.datasources ?? [])
          .filter((ds) => !variable.datasource_kind || ds.kind === variable.datasource_kind)
          .map((ds) => ({ label: ds.name, value: ds.uid }));
        break;

      case 'custom':
        options = Array.isArray(variable.options) ? [...variable.options] : [];
        break;

      case 'textbox':
        options = [];
        break;

      case 'query': {
        const interpolatedQuery = interpolateTemplate(
          variable.query ?? '',
          workingValues,
          variables,
          timeCtx,
          'promql',
        );
        const parsed = parseLabelValuesQuery(interpolatedQuery);
        if (parsed) {
          try {
            const response = await fetchMonitoringMetricLabelValues(
              {
                datasource_id: resolveDatasourceIdForVariable(
                  variable,
                  workingValues,
                  variables,
                  timeCtx,
                  topologyCtx.datasources,
                ),
                ...(variable.datasource_kind ? { kind: variable.datasource_kind } : {}),
                label: parsed.label,
                match: parsed.match ? [parsed.match] : undefined,
                start: timeCtx.startIso,
                end: timeCtx.endIso,
              },
              { signal },
            );
            options = response.values
              .filter((v) => v.length > 0)
              .sort((a, b) => a.localeCompare(b))
              .map((value) => ({ label: value, value }));
          } catch {
            options = [];
          }
        }
        break;
      }
    }

    resolvedOptions[variable.name] = options;

    // Seed workingValues when unset/empty or when a single-select option was invalidated by a parent change.
    const existing = workingValues[variable.name];
    const existingScalar = Array.isArray(existing) ? existing[0] : existing;
    const invalidatedSingle =
      !variable.multi &&
      !variable.include_all &&
      (variable.type === 'query' ||
        variable.type === 'topology' ||
        variable.type === 'datasource') &&
      options.length > 0 &&
      typeof existingScalar === 'string' &&
      existingScalar.trim().length > 0 &&
      !options.some((opt) => opt.value === existingScalar);

    if (isEmptyVariableValue(existing) || invalidatedSingle) {
      if (variable.type === 'datasource' && options.length > 0) {
        const defaultDs = (topologyCtx.datasources ?? []).find(
          (ds) =>
            (!variable.datasource_kind || ds.kind === variable.datasource_kind) && ds.is_default,
        );
        const preferredUid =
          defaultDs && options.some((opt) => opt.value === defaultDs.uid)
            ? defaultDs.uid
            : options[0].value;
        workingValues[variable.name] = preferredUid;
      } else if (variable.default_value !== undefined && variable.default_value.trim().length > 0) {
        workingValues[variable.name] = normalizeVariableSentinel(variable.default_value);
      } else if (variable.include_all) {
        workingValues[variable.name] = ALL_VARIABLE_SENTINEL;
      } else if (options.length > 0) {
        workingValues[variable.name] = options[0].value;
      }
    }
  }

  return resolvedOptions;
}

const LEGEND_PLACEHOLDER_RE = /\{\{\s*([a-zA-Z_][a-zA-Z0-9_]*)\s*\}\}/g;

/**
 * Formats a Grafana-style legend template (`{{if_name}} RX`) using series labels,
 * stripping unresolved `{{label}}` placeholders and any dangling separators.
 */
export function formatLegendTemplate(
  template: string | undefined,
  metric: Record<string, string>,
  fallbackIndex: number,
): string {
  const trimmed = template?.trim();
  if (trimmed) {
    const replaced = trimmed.replace(LEGEND_PLACEHOLDER_RE, (_full, key: string) => {
      const value = metric[key];
      return typeof value === 'string' && value.trim().length > 0 ? value.trim() : '';
    });

    const cleaned = replaced
      .replace(/\s+[-/:|]\s*(?=[-/:|])/g, ' ')
      .replace(/\s*[-/:|]\s*(?=[-/:|]|$)/g, '')
      .replace(/^\s*[-/:|]+\s*/, '')
      .replace(/\s*[-/:|]+\s*$/, '')
      .replace(/\(\s*\)/g, '')
      .replace(/\s{2,}/g, ' ')
      .trim();

    if (cleaned.length > 0) {
      return cleaned;
    }
  }

  const labelEntries = Object.entries(metric).filter(([k]) => k !== '__name__');
  if (labelEntries.length > 0) {
    return labelEntries.map(([k, v]) => `${k}=${v}`).join(', ');
  }
  if (metric.__name__) {
    return metric.__name__;
  }
  return `Series ${fallbackIndex + 1}`;
}
