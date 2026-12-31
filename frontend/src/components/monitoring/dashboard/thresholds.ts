/**
 * Semantic color resolution, threshold evaluation (ascending and inverted),
 * value mapping (including comparison shorthand like `> 0`), and tabular transformations.
 */
import type {
  PanelThresholdStep,
  PanelThresholds,
  PanelTransformation,
  PanelValueMapping,
} from '../../../api/monitoringDashboards';
import type { MetricsSeries } from '../../../api/monitoringDatasources';
import type { BadgeTone, OperationalGlyphStatus } from '../../ui';
import type { EChartsResolvedTokens } from '../charts/echartsTheme';
import { reduceSeriesValue } from './unitFormat';

export interface ResolvedSemanticColor {
  hex: string;
  cssVar: string;
  bgVar: string;
  borderVar: string;
  tone: BadgeTone;
  glyph: OperationalGlyphStatus;
}

const MAX_REGEX_LENGTH = 256;

/**
 * Maps canonical semantic tokens and Grafana color keywords to Pine Spec Sheet CSS variables,
 * resolved Canvas hex colors, Badge tones, and color-blind-safe StatusGlyph shapes.
 */
export function resolveSemanticColor(
  color: string | undefined,
  tokens: EChartsResolvedTokens,
): ResolvedSemanticColor {
  const key = (color ?? '').trim().toLowerCase();
  switch (key) {
    case 'ok':
    case 'up':
    case 'green':
    case 'semi-dark-green':
    case 'dark-green':
    case 'light-green':
      return {
        hex: tokens.statusOk,
        cssVar: 'var(--theia-status-ok)',
        bgVar: 'var(--theia-status-ok-bg)',
        borderVar: 'var(--theia-status-ok-border)',
        tone: 'ok',
        glyph: 'ok',
      };
    case 'warning':
    case 'degraded':
    case 'yellow':
    case 'orange':
    case 'amber':
    case 'semi-dark-yellow':
    case 'semi-dark-orange':
      return {
        hex: tokens.statusWarning,
        cssVar: 'var(--theia-status-warning)',
        bgVar: 'var(--theia-status-warning-bg)',
        borderVar: 'var(--theia-status-warning-border)',
        tone: 'warning',
        glyph: 'warning',
      };
    case 'probing':
      return {
        hex: tokens.statusProbing,
        cssVar: 'var(--theia-status-probing)',
        bgVar: 'var(--theia-status-probing-bg)',
        borderVar: 'var(--theia-status-probing-border)',
        tone: 'probing',
        glyph: 'probing',
      };
    case 'critical':
    case 'red':
    case 'semi-dark-red':
    case 'dark-red':
    case 'light-red':
      return {
        hex: tokens.statusCritical,
        cssVar: 'var(--theia-status-critical)',
        bgVar: 'var(--theia-status-critical-bg)',
        borderVar: 'var(--theia-status-critical-border)',
        tone: 'critical',
        glyph: 'critical',
      };
    case 'down':
    case 'error':
      return {
        hex: tokens.statusDown,
        cssVar: 'var(--theia-status-down)',
        bgVar: 'var(--theia-status-down-bg)',
        borderVar: 'var(--theia-status-down-border)',
        tone: 'down',
        glyph: 'down',
      };
    case 'info':
    case 'blue':
    case 'semi-dark-blue':
      return {
        hex: tokens.info,
        cssVar: 'var(--theia-info)',
        bgVar: 'var(--theia-info-bg)',
        borderVar: 'var(--theia-info-border)',
        tone: 'primary',
        glyph: 'probing',
      };
    case 'primary':
      return {
        hex: tokens.primary,
        cssVar: 'var(--theia-primary)',
        bgVar: 'var(--theia-primary-soft)',
        borderVar: 'var(--theia-primary-border)',
        tone: 'primary',
        glyph: 'ok',
      };
    case 'purple':
    case 'semi-dark-purple':
      return {
        hex: tokens.chartPalette[3] ?? tokens.primary,
        cssVar: 'var(--theia-chart-4)',
        bgVar: 'var(--theia-surface-container)',
        borderVar: 'var(--theia-outline)',
        tone: 'neutral',
        glyph: 'probing',
      };
    default:
      return {
        hex: tokens.statusUnknown,
        cssVar: 'var(--theia-status-unknown)',
        bgVar: 'var(--theia-surface-container)',
        borderVar: 'var(--theia-outline)',
        tone: 'neutral',
        glyph: 'unknown',
      };
  }
}

/**
 * Evaluates a numeric sample against threshold steps (supports both ascending and inverted
 * thresholds, such as `0:red / 1:green`). `value === null` is treated as `-Infinity`.
 */
export function evaluateThreshold(
  value: number | null | undefined,
  config?: PanelThresholds,
): PanelThresholdStep | null {
  if (!config || !Array.isArray(config.steps) || config.steps.length === 0) {
    return null;
  }

  const sorted = [...config.steps].sort((a, b) => {
    const av = a.value === null ? Number.NEGATIVE_INFINITY : a.value;
    const bv = b.value === null ? Number.NEGATIVE_INFINITY : b.value;
    return av - bv;
  });

  if (value === null || value === undefined || !Number.isFinite(value)) {
    return sorted[0] ?? null;
  }

  let matched: PanelThresholdStep | null = sorted[0] ?? null;
  for (const step of sorted) {
    const thresholdValue = step.value === null ? Number.NEGATIVE_INFINITY : step.value;
    if (value >= thresholdValue) {
      matched = step;
    } else {
      break;
    }
  }
  return matched;
}

export interface ValueMappingResult {
  matched: boolean;
  text: string;
  color?: string;
}

const COMPARISON_EXPR_RE = /^\s*(>=|<=|>|<)\s*(-?\d+(?:\.\d+)?)\s*$/;

function matchComparisonExpression(expr: string, numValue: number): boolean {
  const match = COMPARISON_EXPR_RE.exec(expr);
  if (!match) return false;
  const op = match[1];
  const bound = Number(match[2]);
  if (!Number.isFinite(bound)) return false;
  switch (op) {
    case '>':
      return numValue > bound;
    case '>=':
      return numValue >= bound;
    case '<':
      return numValue < bound;
    case '<=':
      return numValue <= bound;
    default:
      return false;
  }
}

/**
 * Applies panel value mappings in declared order: `special`, `value` (including comparison
 * shorthand such as `"> 0"`, `">= 1"`), `range`, and bounded `regex`.
 */
export function applyValueMappings(
  value: number | string | null | undefined,
  mappings?: PanelValueMapping[],
): ValueMappingResult {
  if (!mappings || mappings.length === 0) {
    return { matched: false, text: value === null || value === undefined ? '' : String(value) };
  }

  const isNullish = value === null || value === undefined;
  const isNaNVal = typeof value === 'number' && Number.isNaN(value);
  const strValue = isNullish ? '' : String(value);
  const numValue =
    typeof value === 'number'
      ? value
      : typeof value === 'string' && value.trim().length > 0
        ? Number(value)
        : Number.NaN;
  const hasFiniteNum = Number.isFinite(numValue);

  for (const mapping of mappings) {
    switch (mapping.type) {
      case 'special': {
        const target = String(mapping.match ?? '').toLowerCase();
        if (target === 'null' && isNullish) {
          return { matched: true, text: mapping.text, color: mapping.color };
        }
        if (target === 'nan' && isNaNVal) {
          return { matched: true, text: mapping.text, color: mapping.color };
        }
        if (target === 'null+nan' && (isNullish || isNaNVal)) {
          return { matched: true, text: mapping.text, color: mapping.color };
        }
        if (target === 'empty' && strValue === '') {
          return { matched: true, text: mapping.text, color: mapping.color };
        }
        if (target === 'true' && (strValue.toLowerCase() === 'true' || value === 1)) {
          return { matched: true, text: mapping.text, color: mapping.color };
        }
        if (target === 'false' && (strValue.toLowerCase() === 'false' || value === 0)) {
          return { matched: true, text: mapping.text, color: mapping.color };
        }
        break;
      }

      case 'value': {
        if (mapping.match === undefined || isNullish || isNaNVal) break;
        const matchStr = String(mapping.match);
        if (hasFiniteNum && matchComparisonExpression(matchStr, numValue)) {
          return { matched: true, text: mapping.text, color: mapping.color };
        }
        if (
          strValue === matchStr ||
          (hasFiniteNum && typeof mapping.match === 'number' && numValue === mapping.match)
        ) {
          return { matched: true, text: mapping.text, color: mapping.color };
        }
        break;
      }

      case 'range': {
        if (!hasFiniteNum) break;
        const from =
          mapping.from === null || mapping.from === undefined
            ? Number.NEGATIVE_INFINITY
            : mapping.from;
        const to =
          mapping.to === null || mapping.to === undefined ? Number.POSITIVE_INFINITY : mapping.to;
        if (numValue >= from && numValue <= to) {
          return { matched: true, text: mapping.text, color: mapping.color };
        }
        break;
      }

      case 'regex': {
        if (isNullish) break;
        const pattern = typeof mapping.match === 'string' ? mapping.match : '';
        if (!pattern || pattern.length > MAX_REGEX_LENGTH) break;
        try {
          const re = new RegExp(pattern);
          if (re.test(strValue)) {
            return { matched: true, text: mapping.text, color: mapping.color };
          }
        } catch {
          // Ignore invalid user-supplied regex patterns safely.
        }
        break;
      }
    }
  }

  return { matched: false, text: strValue };
}

export type TableCellValue = string | number | null;
export type TableFrameRow = Record<string, TableCellValue>;

export interface TableFrame {
  columns: string[];
  rows: TableFrameRow[];
  valueColumn: string;
}

/** Applies any `renameByRegex` transformations in sequence to a single display string. */
export function applyRenameByRegex(input: string, transformations?: PanelTransformation[]): string {
  if (!transformations || transformations.length === 0) return input;
  let current = input;
  for (const tf of transformations) {
    if (tf.id !== 'renameByRegex') continue;
    const regex = typeof tf.options?.regex === 'string' ? tf.options.regex : '';
    const renamePattern =
      typeof tf.options?.renamePattern === 'string' ? tf.options.renamePattern : '$1';
    if (!regex || regex.length > MAX_REGEX_LENGTH) continue;
    try {
      const re = new RegExp(regex);
      current = current.replace(re, renamePattern);
    } catch {
      // Skip malformed regex safely.
    }
  }
  return current;
}

function buildInitialTableFrame(series: MetricsSeries[], reduceCalc = 'lastNotNull'): TableFrame {
  const labelKeys = new Set<string>();
  for (const item of series) {
    for (const key of Object.keys(item.metric)) {
      if (key !== '__name__') {
        labelKeys.add(key);
      }
    }
  }
  const sortedLabels = Array.from(labelKeys).sort();
  const columns = [...sortedLabels, 'Value'];
  const rows: TableFrameRow[] = series.map((item) => {
    const row: TableFrameRow = {};
    for (const key of sortedLabels) {
      row[key] = item.metric[key] ?? '';
    }
    row.Value = reduceSeriesValue(item.values, reduceCalc);
    return row;
  });
  return { columns, rows, valueColumn: 'Value' };
}

/**
 * Transforms instant/range metric series into a tabular frame by applying
 * `seriesToRows`, `renameByRegex`, `organize`, `sortBy`, and `limit` in declared order.
 */
export function applyTransformations(
  series: MetricsSeries[],
  transformations?: PanelTransformation[],
  reduceCalc = 'lastNotNull',
): TableFrame {
  let frame = buildInitialTableFrame(series, reduceCalc);
  if (!transformations || transformations.length === 0) {
    return frame;
  }

  for (const tf of transformations) {
    const opts = tf.options ?? {};
    switch (tf.id) {
      case 'seriesToRows': {
        frame = buildInitialTableFrame(series, reduceCalc);
        break;
      }

      case 'renameByRegex': {
        const regex = typeof opts.regex === 'string' ? opts.regex : '';
        const renamePattern = typeof opts.renamePattern === 'string' ? opts.renamePattern : '$1';
        if (!regex || regex.length > MAX_REGEX_LENGTH) break;
        try {
          const re = new RegExp(regex);
          const colMap = new Map<string, string>();
          const nextCols = frame.columns.map((col) => {
            const renamed = col.replace(re, renamePattern);
            colMap.set(col, renamed);
            return renamed;
          });
          const nextRows = frame.rows.map((row) => {
            const nextRow: TableFrameRow = {};
            for (const [oldCol, newCol] of colMap.entries()) {
              nextRow[newCol] = row[oldCol] ?? null;
            }
            return nextRow;
          });
          const nextValueColumn = colMap.get(frame.valueColumn) ?? frame.valueColumn;
          frame = { columns: nextCols, rows: nextRows, valueColumn: nextValueColumn };
        } catch {
          // Ignore malformed regex.
        }
        break;
      }

      case 'organize': {
        const excludeByName =
          opts.excludeByName && typeof opts.excludeByName === 'object'
            ? (opts.excludeByName as Record<string, boolean>)
            : {};
        const renameByName =
          opts.renameByName && typeof opts.renameByName === 'object'
            ? (opts.renameByName as Record<string, string>)
            : {};
        const indexByName =
          opts.indexByName && typeof opts.indexByName === 'object'
            ? (opts.indexByName as Record<string, number>)
            : {};

        const kept = frame.columns.filter((col) => !excludeByName[col]);
        kept.sort((a, b) => {
          const ai = typeof indexByName[a] === 'number' ? indexByName[a] : Number.MAX_SAFE_INTEGER;
          const bi = typeof indexByName[b] === 'number' ? indexByName[b] : Number.MAX_SAFE_INTEGER;
          return ai - bi;
        });

        const nextCols = kept.map((col) => {
          const renamed = renameByName[col];
          return typeof renamed === 'string' && renamed.trim().length > 0 ? renamed.trim() : col;
        });

        const nextRows = frame.rows.map((row) => {
          const nextRow: TableFrameRow = {};
          kept.forEach((origCol, idx) => {
            nextRow[nextCols[idx]] = row[origCol] ?? null;
          });
          return nextRow;
        });
        const valueIdx = kept.indexOf(frame.valueColumn);
        const nextValueColumn = valueIdx >= 0 ? nextCols[valueIdx] : frame.valueColumn;
        frame = { columns: nextCols, rows: nextRows, valueColumn: nextValueColumn };
        break;
      }

      case 'sortBy': {
        const rawSort = Array.isArray(opts.sort)
          ? (opts.sort as Array<{ field?: string; desc?: boolean }>)
          : typeof opts.field === 'string'
            ? [{ field: opts.field, desc: Boolean(opts.desc) }]
            : [];
        const primary = rawSort[0];
        if (!primary?.field) break;
        const field = primary.field;
        const dir = primary.desc ? -1 : 1;
        const nextRows = [...frame.rows].sort((a, b) => {
          const av = a[field];
          const bv = b[field];
          if (av === bv) return 0;
          if (av === null || av === undefined) return 1;
          if (bv === null || bv === undefined) return -1;
          if (typeof av === 'number' && typeof bv === 'number') {
            return (av - bv) * dir;
          }
          return String(av).localeCompare(String(bv)) * dir;
        });
        frame = { columns: frame.columns, rows: nextRows, valueColumn: frame.valueColumn };
        break;
      }

      case 'limit': {
        const limitRaw = opts.limitField ?? opts.limit;
        const limit = typeof limitRaw === 'number' ? limitRaw : Number(limitRaw);
        if (Number.isFinite(limit) && limit >= 0) {
          frame = {
            columns: frame.columns,
            rows: frame.rows.slice(0, Math.trunc(limit)),
            valueColumn: frame.valueColumn,
          };
        }
        break;
      }
    }
  }

  return frame;
}
