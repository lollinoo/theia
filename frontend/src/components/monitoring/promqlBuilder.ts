/**
 * Pure PromQL Visual Builder state serialization, parsing, formatting, query-plan
 * explanation, and metric grouping helpers for MetricsExplorer.
 */
import { escapePromQLLabelValue } from './drilldown';

export type PromQLFilterOp = '=' | '!=' | '=~' | '!~';

export interface PromQLLabelFilter {
  id: string;
  label: string;
  op: PromQLFilterOp;
  value: string;
}

export type PromQLRateFn = 'none' | 'rate' | 'irate' | 'increase';
export type PromQLRateWindow = '1m' | '5m' | '15m' | '1h';
export type PromQLAggregation = 'none' | 'avg' | 'sum' | 'max' | 'min';

export interface PromQLBuilderState {
  metric: string;
  filters: PromQLLabelFilter[];
  rateFn: PromQLRateFn;
  rateWindow: PromQLRateWindow;
  aggregation: PromQLAggregation;
  groupBy: string[];
  scaleMultiplier?: number;
}

export type MetricGroupName = 'Theia Device' | 'Theia Interface' | 'Theia Runtime' | 'Other';

export interface MetricNameGroup {
  group: MetricGroupName;
  names: string[];
}

export interface QueryPlanExplainInput {
  queryType: 'range' | 'instant';
  rangeMs?: number;
  step?: string;
  maxDataPoints?: number;
  time?: string;
}

const VALID_RATE_FNS = new Set<PromQLRateFn>(['rate', 'irate', 'increase']);
const VALID_RATE_WINDOWS = new Set<PromQLRateWindow>(['1m', '5m', '15m', '1h']);
const VALID_AGGREGATIONS = new Set<PromQLAggregation>(['avg', 'sum', 'max', 'min']);
const METRIC_NAME_RE = /^[a-zA-Z_:][a-zA-Z0-9_:]*$/;
const LABEL_NAME_RE = /^[a-zA-Z_][a-zA-Z0-9_]*$/;

// Matches backend RangeStepLadder (1s..24h) for accurate auto-step previews.
const STEP_LADDER_SECONDS = [
  1, 2, 5, 10, 15, 30, 60, 120, 300, 600, 900, 1800, 3600, 7200, 21600, 86400,
];

/** Builds a PromQL expression from Visual Builder state. */
export function buildPromQLFromState(state: PromQLBuilderState): string {
  const metric = state.metric.trim();
  if (!metric) {
    return '';
  }

  const matchers: string[] = [];
  for (const filter of state.filters) {
    const label = filter.label.trim();
    if (!label || !filter.value) {
      continue;
    }
    matchers.push(`${label}${filter.op}"${escapePromQLLabelValue(filter.value)}"`);
  }

  let expr = matchers.length > 0 ? `${metric}{${matchers.join(',')}}` : metric;

  if (state.rateFn !== 'none') {
    expr = `${state.rateFn}(${expr}[${state.rateWindow}])`;
  }

  if (state.aggregation !== 'none') {
    const groupByLabels = state.groupBy
      .map((label) => label.trim())
      .filter((label) => label.length > 0);
    const byClause = groupByLabels.length > 0 ? ` by (${groupByLabels.join(', ')})` : '';
    expr = `${state.aggregation}${byClause}(${expr})`;
  }

  if (
    typeof state.scaleMultiplier === 'number' &&
    Number.isFinite(state.scaleMultiplier) &&
    state.scaleMultiplier !== 1
  ) {
    expr = `${expr} * ${state.scaleMultiplier}`;
  }

  return expr;
}

function unescapePromQLString(raw: string): string | null {
  let out = '';
  for (let i = 0; i < raw.length; i += 1) {
    const ch = raw[i];
    if (ch !== '\\') {
      out += ch;
      continue;
    }
    if (i + 1 >= raw.length) {
      return null;
    }
    const next = raw[i + 1];
    i += 1;
    switch (next) {
      case '\\':
        out += '\\';
        break;
      case '"':
        out += '"';
        break;
      case 'n':
        out += '\n';
        break;
      case 'r':
        out += '\r';
        break;
      case 't':
        out += '\t';
        break;
      default:
        out += `\\${next}`;
        break;
    }
  }
  return out;
}

function parseLabelMatchers(body: string): PromQLLabelFilter[] | null {
  const filters: PromQLLabelFilter[] = [];
  let pos = 0;
  const len = body.length;

  while (pos < len) {
    while (pos < len && /\s/.test(body[pos])) pos += 1;
    if (pos >= len) break;

    const labelStart = pos;
    while (pos < len && /[a-zA-Z0-9_]/.test(body[pos])) pos += 1;
    const label = body.slice(labelStart, pos);
    if (!LABEL_NAME_RE.test(label)) {
      return null;
    }

    while (pos < len && /\s/.test(body[pos])) pos += 1;

    let op: PromQLFilterOp | null = null;
    const twoChar = body.slice(pos, pos + 2);
    if (twoChar === '!=' || twoChar === '=~' || twoChar === '!~') {
      op = twoChar;
      pos += 2;
    } else if (body[pos] === '=') {
      op = '=';
      pos += 1;
    }
    if (!op) {
      return null;
    }

    while (pos < len && /\s/.test(body[pos])) pos += 1;
    if (body[pos] !== '"') {
      return null;
    }
    pos += 1; // skip opening quote

    const valueStart = pos;
    let closed = false;
    while (pos < len) {
      if (body[pos] === '\\') {
        pos += 2;
        continue;
      }
      if (body[pos] === '"') {
        closed = true;
        break;
      }
      pos += 1;
    }
    if (!closed) {
      return null;
    }

    const unescaped = unescapePromQLString(body.slice(valueStart, pos));
    if (unescaped === null) {
      return null;
    }
    pos += 1; // skip closing quote

    filters.push({
      id: `f-${filters.length + 1}`,
      label,
      op,
      value: unescaped,
    });

    while (pos < len && /\s/.test(body[pos])) pos += 1;
    if (pos < len) {
      if (body[pos] !== ',') {
        return null;
      }
      pos += 1;
    }
  }

  return filters;
}

/** Finds matching closing parenthesis index for `str[openIdx] === '('`, ignoring strings. */
function findMatchingParen(str: string, openIdx: number): number {
  let depth = 0;
  let quote: '"' | "'" | '`' | null = null;
  for (let i = openIdx; i < str.length; i += 1) {
    const ch = str[i];
    if (quote) {
      if (ch === '\\' && quote !== '`') {
        i += 1;
        continue;
      }
      if (ch === quote) {
        quote = null;
      }
      continue;
    }
    if (ch === '"' || ch === "'" || ch === '`') {
      quote = ch;
    } else if (ch === '(') {
      depth += 1;
    } else if (ch === ')') {
      depth -= 1;
      if (depth === 0) {
        return i;
      }
    }
  }
  return -1;
}

/**
 * Parses standard builder-generated and canonical PromQL expressions into Visual Builder state.
 * Returns `null` for complex binary/subquery expressions so callers can warn without clobbering raw PromQL.
 */
export function parsePromQLToBuilderState(expr: string): PromQLBuilderState | null {
  let current = expr.trim();
  if (!current) {
    return null;
  }

  let scaleMultiplier: number | undefined;
  let aggregation: PromQLAggregation = 'none';
  let groupBy: string[] = [];
  let rateFn: PromQLRateFn = 'none';
  let rateWindow: PromQLRateWindow = '5m';

  // 1. Optional trailing scalar multiplier (`... * 8`).
  const scaleMatch = /^(.*\S)\s*\*\s*(\d+(?:\.\d+)?)$/.exec(current);
  if (scaleMatch) {
    const parsedScale = Number(scaleMatch[2]);
    if (!Number.isFinite(parsedScale)) {
      return null;
    }
    scaleMultiplier = parsedScale;
    current = scaleMatch[1].trim();
  }

  // 2. Optional outer aggregation (`sum by (a, b) (...)` or `sum(...) by (a, b)`).
  const aggPrefixMatch = /^(avg|sum|max|min)\s*(?:by\s*\(([^)]*)\)\s*)?\(/.exec(current);
  if (aggPrefixMatch) {
    const aggName = aggPrefixMatch[1] as PromQLAggregation;
    if (!VALID_AGGREGATIONS.has(aggName)) {
      return null;
    }
    const openIdx = aggPrefixMatch[0].length - 1;
    const closeIdx = findMatchingParen(current, openIdx);
    if (closeIdx < 0) {
      return null;
    }
    const inner = current.slice(openIdx + 1, closeIdx).trim();
    const trailing = current.slice(closeIdx + 1).trim();

    let rawGroupBy = aggPrefixMatch[2];
    if (trailing.length > 0) {
      const trailingByMatch = /^by\s*\(([^)]*)\)$/.exec(trailing);
      if (!trailingByMatch || rawGroupBy !== undefined) {
        return null;
      }
      rawGroupBy = trailingByMatch[1];
    }

    aggregation = aggName;
    if (rawGroupBy !== undefined) {
      const labels = rawGroupBy
        .split(',')
        .map((s) => s.trim())
        .filter((s) => s.length > 0);
      if (labels.some((label) => !LABEL_NAME_RE.test(label))) {
        return null;
      }
      groupBy = labels;
    }
    current = inner;
  }

  // 3. Optional rate/irate/increase wrapper (`rate(<vector>[5m])`).
  const ratePrefixMatch = /^(rate|irate|increase)\s*\(/.exec(current);
  if (ratePrefixMatch) {
    const fnName = ratePrefixMatch[1] as PromQLRateFn;
    if (!VALID_RATE_FNS.has(fnName)) {
      return null;
    }
    const openIdx = ratePrefixMatch[0].length - 1;
    const closeIdx = findMatchingParen(current, openIdx);
    if (closeIdx !== current.length - 1) {
      return null;
    }
    const insideRate = current.slice(openIdx + 1, closeIdx).trim();
    const rangeMatch = /^(.*\S)\s*\[([0-9]+[smhd])\]$/.exec(insideRate);
    if (!rangeMatch) {
      return null;
    }
    const windowVal = rangeMatch[2] as PromQLRateWindow;
    if (!VALID_RATE_WINDOWS.has(windowVal)) {
      return null;
    }
    rateFn = fnName;
    rateWindow = windowVal;
    current = rangeMatch[1].trim();
  }

  // 4. Instant vector selector: `metric_name` or `metric_name{...}`.
  let metric = current;
  let filters: PromQLLabelFilter[] = [];
  const braceOpen = current.indexOf('{');
  if (braceOpen >= 0) {
    if (!current.endsWith('}')) {
      return null;
    }
    metric = current.slice(0, braceOpen).trim();
    const parsedFilters = parseLabelMatchers(current.slice(braceOpen + 1, -1));
    if (parsedFilters === null) {
      return null;
    }
    filters = parsedFilters;
  }

  if (!METRIC_NAME_RE.test(metric)) {
    return null;
  }

  return {
    metric,
    filters,
    rateFn,
    rateWindow,
    aggregation,
    groupBy,
    ...(scaleMultiplier !== undefined ? { scaleMultiplier } : {}),
  };
}

/** Normalizes PromQL whitespace and selector spacing without altering string literals. */
export function formatPromQL(expr: string): string {
  const trimmed = expr.trim();
  if (!trimmed) {
    return '';
  }

  const parsed = parsePromQLToBuilderState(trimmed);
  if (parsed) {
    return buildPromQLFromState(parsed);
  }

  // Fallback formatter for complex PromQL: collapse outer whitespace and normalize
  // brace/paren spacing strictly outside quoted string literals.
  let out = '';
  let quote: '"' | "'" | '`' | null = null;
  let lastWasSpace = false;

  for (let i = 0; i < trimmed.length; i += 1) {
    const ch = trimmed[i];
    if (quote) {
      out += ch;
      if (ch === '\\' && quote !== '`' && i + 1 < trimmed.length) {
        i += 1;
        out += trimmed[i];
      } else if (ch === quote) {
        quote = null;
      }
      lastWasSpace = false;
      continue;
    }
    if (ch === '"' || ch === "'" || ch === '`') {
      quote = ch;
      out += ch;
      lastWasSpace = false;
      continue;
    }
    if (/\s/.test(ch)) {
      const prevChar = out.length > 0 ? out[out.length - 1] : '';
      if (!lastWasSpace && prevChar !== '(' && prevChar !== '{') {
        out += ' ';
        lastWasSpace = true;
      }
      continue;
    }
    if ((ch === ',' || ch === ')' || ch === '}') && lastWasSpace) {
      out = out.slice(0, -1);
    }
    out += ch;
    lastWasSpace = false;
  }

  return out.trim();
}

function formatDurationSeconds(totalSeconds: number): string {
  const sec = Math.max(1, Math.round(totalSeconds));
  if (sec % 86400 === 0) return `${sec / 86400}d`;
  if (sec % 3600 === 0) return `${sec / 3600}h`;
  if (sec % 60 === 0) return `${sec / 60}m`;
  return `${sec}s`;
}

function estimateAutoStepSeconds(rangeMs: number, maxDataPoints: number): number {
  const rangeSec = Math.max(1, Math.ceil(rangeMs / 1000));
  const denom = Math.max(1, maxDataPoints - 1);
  const rawStep = Math.ceil(rangeSec / denom);
  for (const ladder of STEP_LADDER_SECONDS) {
    if (ladder >= rawStep) {
      return ladder;
    }
  }
  return Math.ceil(rawStep / 86400) * 86400;
}

/** Returns a concise human-readable summary of the active query execution plan. */
export function explainQueryPlan({
  queryType,
  rangeMs,
  step,
  maxDataPoints = 600,
  time,
}: QueryPlanExplainInput): string {
  if (queryType === 'instant') {
    return time?.trim()
      ? `Instant vector evaluation at ${time.trim()}`
      : 'Instant vector evaluation at now';
  }

  const clampedMaxPts = Math.min(2000, Math.max(10, Math.round(maxDataPoints)));
  const effectiveRangeMs = typeof rangeMs === 'number' && rangeMs > 0 ? rangeMs : 3600_000;
  const rangeLabel = formatDurationSeconds(effectiveRangeMs / 1000);
  const trimmedStep = step?.trim();
  const stepLabel =
    trimmedStep && trimmedStep !== 'auto'
      ? `step ${trimmedStep}`
      : `auto step (~${formatDurationSeconds(estimateAutoStepSeconds(effectiveRangeMs, clampedMaxPts))})`;

  return `Range query over ${rangeLabel} • ${stepLabel} • max ${clampedMaxPts} pts`;
}

/** Buckets metric names into Theia Device, Theia Interface, Theia Runtime, and Other groups. */
export function groupMetricNames(names: string[]): MetricNameGroup[] {
  const uniqueSorted = Array.from(
    new Set(names.map((n) => n.trim()).filter((n) => n.length > 0)),
  ).sort((a, b) => a.localeCompare(b));

  const device: string[] = [];
  const iface: string[] = [];
  const runtime: string[] = [];
  const other: string[] = [];

  for (const name of uniqueSorted) {
    if (name.startsWith('theia_device_')) {
      device.push(name);
    } else if (name.startsWith('theia_interface_')) {
      iface.push(name);
    } else if (name.startsWith('theia_')) {
      runtime.push(name);
    } else {
      other.push(name);
    }
  }

  const groups: MetricNameGroup[] = [
    { group: 'Theia Device', names: device },
    { group: 'Theia Interface', names: iface },
    { group: 'Theia Runtime', names: runtime },
    { group: 'Other', names: other },
  ];

  return groups.filter((entry) => entry.names.length > 0);
}
