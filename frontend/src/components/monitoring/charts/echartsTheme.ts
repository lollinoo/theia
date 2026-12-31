/**
 * Reads Pine Spec Sheet CSS custom properties into concrete Canvas-safe tokens for ECharts,
 * with deterministic Mineral Slate / Birch Paper fallbacks for jsdom and SSR environments.
 */
import type { ResolvedTheme } from '../../../contexts/ThemeContext';
import type { TheiaChartOption } from './echartsCore';

export const CHART_PALETTE_DARK = [
  '#3cc496',
  '#66aeff',
  '#f2b729',
  '#c49cf2',
  '#ff7e8b',
  '#49c6e5',
  '#f59352',
  '#a4c639',
] as const;

export const CHART_PALETTE_LIGHT = [
  '#0c6e50',
  '#1858b8',
  '#8a5600',
  '#7334a0',
  '#ad2439',
  '#0b6e82',
  '#a84308',
  '#4d6b10',
] as const;

export interface EChartsResolvedTokens {
  resolvedTheme: ResolvedTheme;
  surface: string;
  surfaceContainer: string;
  elevated: string;
  textPrimary: string;
  textSecondary: string;
  textMuted: string;
  outline: string;
  outlineStrong: string;
  primary: string;
  info: string;
  statusOk: string;
  statusWarning: string;
  statusProbing: string;
  statusCritical: string;
  statusDown: string;
  statusUnknown: string;
  fontSans: string;
  fontMono: string;
  chartPalette: readonly string[];
}

const DARK_FALLBACKS: Omit<EChartsResolvedTokens, 'resolvedTheme'> = {
  surface: '#151b19',
  surfaceContainer: '#1b2320',
  elevated: '#26312d',
  textPrimary: '#eef3f1',
  textSecondary: '#b3c2bc',
  textMuted: '#859891',
  outline: '#2a3632',
  outlineStrong: '#485b54',
  primary: '#3cc496',
  info: '#66aeff',
  statusOk: '#43d19e',
  statusWarning: '#f2b729',
  statusProbing: '#f0d848',
  statusCritical: '#ff7e8b',
  statusDown: '#f85b66',
  statusUnknown: '#92a39d',
  fontSans: '"Inter Variable", "Inter", system-ui, sans-serif',
  fontMono: '"JetBrains Mono Variable", "JetBrains Mono", ui-monospace, monospace',
  chartPalette: CHART_PALETTE_DARK,
};

const LIGHT_FALLBACKS: Omit<EChartsResolvedTokens, 'resolvedTheme'> = {
  surface: '#ffffff',
  surfaceContainer: '#f4f6f3',
  elevated: '#ffffff',
  textPrimary: '#121c18',
  textSecondary: '#3d4f48',
  textMuted: '#53665f',
  outline: '#ccd5cf',
  outlineStrong: '#879991',
  primary: '#0c6e50',
  info: '#1858b8',
  statusOk: '#0c6e50',
  statusWarning: '#8a5600',
  statusProbing: '#735f00',
  statusCritical: '#ad2439',
  statusDown: '#b81d2b',
  statusUnknown: '#51625c',
  fontSans: '"Inter Variable", "Inter", system-ui, sans-serif',
  fontMono: '"JetBrains Mono Variable", "JetBrains Mono", ui-monospace, monospace',
  chartPalette: CHART_PALETTE_LIGHT,
};

function readCssVar(style: CSSStyleDeclaration | null, name: string, fallback: string): string {
  if (!style) return fallback;
  const value = style.getPropertyValue(name).trim();
  return value.length > 0 ? value : fallback;
}

/** Escapes HTML special characters so dynamic telemetry labels render safely inside ECharts tooltips. */
export function escapeHtml(value: string): string {
  return value
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')
    .replace(/'/g, '&#39;');
}

/**
 * Resolves live `--theia-*` CSS tokens for ECharts Canvas rendering.
 * Pass `resolvedTheme` so callers recompute tokens cleanly on Dark/Light theme switches.
 */
export function readEChartsThemeTokens(resolvedTheme: ResolvedTheme): EChartsResolvedTokens {
  const defaults = resolvedTheme === 'light' ? LIGHT_FALLBACKS : DARK_FALLBACKS;
  const domTheme =
    typeof document !== 'undefined' ? document.documentElement.getAttribute('data-theme') : null;
  const canReadDom =
    typeof document !== 'undefined' &&
    typeof getComputedStyle === 'function' &&
    (!domTheme || domTheme === resolvedTheme);
  const style = canReadDom ? getComputedStyle(document.documentElement) : null;

  const chartPalette = defaults.chartPalette.map((fallback, idx) =>
    readCssVar(style, `--theia-chart-${idx + 1}`, fallback),
  );

  return {
    resolvedTheme,
    surface: readCssVar(style, '--theia-surface', defaults.surface),
    surfaceContainer: readCssVar(style, '--theia-surface-container', defaults.surfaceContainer),
    elevated: readCssVar(style, '--theia-elevated', defaults.elevated),
    textPrimary: readCssVar(style, '--theia-text-primary', defaults.textPrimary),
    textSecondary: readCssVar(style, '--theia-text-secondary', defaults.textSecondary),
    textMuted: readCssVar(style, '--theia-text-muted', defaults.textMuted),
    outline: readCssVar(style, '--theia-outline', defaults.outline),
    outlineStrong: readCssVar(style, '--theia-outline-strong', defaults.outlineStrong),
    primary: readCssVar(style, '--theia-primary', defaults.primary),
    info: readCssVar(style, '--theia-info', defaults.info),
    statusOk: readCssVar(style, '--theia-status-ok', defaults.statusOk),
    statusWarning: readCssVar(style, '--theia-status-warning', defaults.statusWarning),
    statusProbing: readCssVar(style, '--theia-status-probing', defaults.statusProbing),
    statusCritical: readCssVar(style, '--theia-status-critical', defaults.statusCritical),
    statusDown: readCssVar(style, '--theia-status-down', defaults.statusDown),
    statusUnknown: readCssVar(style, '--theia-status-unknown', defaults.statusUnknown),
    fontSans: defaults.fontSans,
    fontMono: defaults.fontMono,
    chartPalette,
  };
}

/** Builds an opaque matte Pine Spec Sheet tooltip option with zero blur and tabular numerals. */
export function buildMatteTooltipOption(
  tokens: EChartsResolvedTokens,
): NonNullable<TheiaChartOption['tooltip']> {
  return {
    backgroundColor: tokens.elevated,
    borderColor: tokens.outlineStrong,
    borderWidth: 1,
    padding: [8, 10],
    confine: true,
    textStyle: {
      color: tokens.textPrimary,
      fontFamily: tokens.fontMono,
      fontSize: 11,
    },
    extraCssText:
      'box-shadow: var(--nt-shadow-floating); backdrop-filter: none; font-variant-numeric: tabular-nums;',
  };
}

/** Builds hairline axis styling using tabular JetBrains Mono labels and crisp outlines. */
export function buildAxisBaseStyle(tokens: EChartsResolvedTokens) {
  return {
    axisLine: {
      lineStyle: {
        color: tokens.outline,
        width: 1,
      },
    },
    axisTick: {
      lineStyle: {
        color: tokens.outline,
        width: 1,
      },
    },
    splitLine: {
      lineStyle: {
        color: tokens.outline,
        width: 1,
        type: 'dashed' as const,
      },
    },
    axisLabel: {
      color: tokens.textMuted,
      fontFamily: tokens.fontMono,
      fontSize: 10,
    },
    axisPointer: {
      lineStyle: {
        color: tokens.outlineStrong,
        width: 1,
        type: 'solid' as const,
      },
    },
  };
}

/** Returns a theme-safe sequential heatmap color ramp calibrated for Dark or Light mode. */
export function buildHeatmapColorRamp(resolvedTheme: ResolvedTheme): string[] {
  if (resolvedTheme === 'light') {
    return ['#f4f6f3', '#f9e3a8', '#e5a038', '#c86018', '#ad2439'];
  }
  return ['#1b2320', '#5e4a12', '#a86b08', '#f2b729', '#f59352', '#ff7e8b'];
}

/** Converts a 3-digit or 6-digit hex color into an `rgba(r, g, b, alpha)` string. */
export function withAlpha(hex: string, alpha: number): string {
  const clamped = Math.max(0, Math.min(1, Number.isFinite(alpha) ? alpha : 1));
  const cleaned = hex.trim().replace(/^#/, '');
  let expanded = cleaned;
  if (cleaned.length === 3 && /^[0-9a-fA-F]{3}$/.test(cleaned)) {
    expanded = `${cleaned[0]}${cleaned[0]}${cleaned[1]}${cleaned[1]}${cleaned[2]}${cleaned[2]}`;
  }
  if (!/^[0-9a-fA-F]{6}$/.test(expanded)) {
    return hex;
  }
  const r = Number.parseInt(expanded.slice(0, 2), 16);
  const g = Number.parseInt(expanded.slice(2, 4), 16);
  const b = Number.parseInt(expanded.slice(4, 6), 16);
  return `rgba(${r}, ${g}, ${b}, ${clamped})`;
}
