/**
 * Telemetry unit formatting and series reduction helpers for Milestone 4 dashboard panels.
 * Supports all 14 canonical units plus common aliases with tabular numeric precision.
 */
import type { MetricsSeriesPoint } from '../../../api/monitoringDatasources';

export interface SeriesStats {
  last: number | null;
  lastNotNull: number | null;
  first: number | null;
  mean: number | null;
  max: number | null;
  min: number | null;
  sum: number | null;
  count: number;
}

function formatNumber(value: number, decimals?: number): string {
  if (!Number.isFinite(value)) return '—';
  if (typeof decimals === 'number' && Number.isFinite(decimals)) {
    const clamped = Math.max(0, Math.min(8, Math.trunc(decimals)));
    return value.toFixed(clamped);
  }
  const abs = Math.abs(value);
  if (abs === 0) return '0';
  if (abs >= 100) return value.toFixed(1).replace(/\.0$/, '');
  if (abs >= 10) return value.toFixed(2).replace(/\.?0+$/, '');
  return value.toFixed(3).replace(/\.?0+$/, '');
}

function formatScaled(
  value: number,
  base: number,
  units: readonly string[],
  decimals?: number,
): string {
  const sign = value < 0 ? '-' : '';
  let scaled = Math.abs(value);
  let idx = 0;
  while (scaled >= base && idx < units.length - 1) {
    scaled /= base;
    idx += 1;
  }
  const suffix = units[idx];
  const dec = decimals !== undefined ? decimals : idx === 0 && Number.isInteger(scaled) ? 0 : 2;
  const formatted = formatNumber(scaled, dec);
  return suffix ? `${sign}${formatted} ${suffix}` : `${sign}${formatted}`;
}

function formatDurationDHMS(totalSeconds: number): string {
  if (!Number.isFinite(totalSeconds)) return '—';
  const sign = totalSeconds < 0 ? '-' : '';
  const abs = Math.floor(Math.abs(totalSeconds));
  const days = Math.floor(abs / 86400);
  const hours = Math.floor((abs % 86400) / 3600);
  const minutes = Math.floor((abs % 3600) / 60);
  const seconds = abs % 60;

  if (days > 0) {
    return `${sign}${days}d ${hours}h ${minutes}m`;
  }
  if (hours > 0) {
    return `${sign}${hours}h ${minutes}m ${seconds}s`;
  }
  if (minutes > 0) {
    return `${sign}${minutes}m ${seconds}s`;
  }
  return `${sign}${seconds}s`;
}

function formatSeconds(value: number, decimals?: number): string {
  const sign = value < 0 ? '-' : '';
  const abs = Math.abs(value);
  if (abs === 0) return `0${decimals ? `.${'0'.repeat(Math.min(4, decimals))}` : ''} s`;
  if (abs < 1e-6) return `${sign}${formatNumber(abs * 1e9, decimals ?? 1)} ns`;
  if (abs < 1e-3) return `${sign}${formatNumber(abs * 1e6, decimals ?? 1)} µs`;
  if (abs < 1) return `${sign}${formatNumber(abs * 1e3, decimals ?? 1)} ms`;
  if (abs < 60) return `${sign}${formatNumber(abs, decimals ?? 2)} s`;
  if (abs < 3600) return `${sign}${formatNumber(abs / 60, decimals ?? 1)} m`;
  return `${sign}${formatNumber(abs / 3600, decimals ?? 1)} h`;
}

function formatMilliseconds(value: number, decimals?: number): string {
  const sign = value < 0 ? '-' : '';
  const abs = Math.abs(value);
  if (abs === 0) return `0${decimals ? `.${'0'.repeat(Math.min(4, decimals))}` : ''} ms`;
  if (abs < 1) return `${sign}${formatNumber(abs * 1e3, decimals ?? 1)} µs`;
  if (abs < 1000) return `${sign}${formatNumber(abs, decimals ?? 1)} ms`;
  if (abs < 60000) return `${sign}${formatNumber(abs / 1000, decimals ?? 2)} s`;
  return `${sign}${formatNumber(abs / 60000, decimals ?? 1)} m`;
}

/**
 * Formats a numeric telemetry sample according to its canonical unit identifier and optional
 * decimal precision. Returns `"—"` for null, undefined, NaN, or infinite inputs.
 */
export function formatUnitValue(
  value: number | null | undefined,
  unit?: string,
  decimals?: number,
): string {
  if (value === null || value === undefined || !Number.isFinite(value)) {
    return '—';
  }

  const normalized = (unit ?? '').trim();
  switch (normalized) {
    case 'bps':
      return formatScaled(value, 1000, ['bps', 'Kbps', 'Mbps', 'Gbps', 'Tbps'], decimals);
    case 'Bps':
      return formatScaled(value, 1024, ['B/s', 'KiB/s', 'MiB/s', 'GiB/s', 'TiB/s'], decimals);
    case 'bytes':
      return formatScaled(value, 1024, ['B', 'KiB', 'MiB', 'GiB', 'TiB'], decimals);
    case 'percent':
      return `${formatNumber(value, decimals ?? 1)}%`;
    case 'percentunit':
      return `${formatNumber(value * 100, decimals ?? 1)}%`;
    case 'celsius':
      return `${formatNumber(value, decimals ?? 1)} °C`;
    case 'volt':
    case 'volts':
      return `${formatNumber(value, decimals ?? 2)} V`;
    case 'dtdhms':
      return formatDurationDHMS(value);
    case 's':
      return formatSeconds(value, decimals);
    case 'ms':
      return formatMilliseconds(value, decimals);
    case 'ops':
      return formatScaled(value, 1000, ['ops/s', 'K ops/s', 'M ops/s', 'G ops/s'], decimals);
    case 'mps':
      return formatScaled(value, 1000, ['msg/s', 'K msg/s', 'M msg/s', 'G msg/s'], decimals);
    case 'Mbits': {
      const sign = value < 0 ? '-' : '';
      const abs = Math.abs(value);
      if (abs >= 1000) {
        return `${sign}${formatNumber(abs / 1000, decimals ?? 2)} Gbps`;
      }
      return `${sign}${formatNumber(abs, decimals ?? 1)} Mbps`;
    }
    case 'short': {
      const sign = value < 0 ? '-' : '';
      const abs = Math.abs(value);
      if (abs < 1000) {
        return `${sign}${formatNumber(abs, decimals ?? (Number.isInteger(abs) ? 0 : 2))}`;
      }
      return formatScaled(value, 1000, ['', 'K', 'M', 'G', 'T'], decimals ?? 2);
    }
    case 'dec':
      return formatNumber(value, decimals ?? 0);
    case 'none':
    case '':
      return formatNumber(value, decimals);
    default:
      return `${formatNumber(value, decimals)} ${normalized}`;
  }
}

/** Computes summary statistics for a time-series point array, ignoring null and non-finite values. */
export function computeSeriesStats(points: MetricsSeriesPoint[]): SeriesStats {
  let first: number | null = null;
  let last: number | null = null;
  let lastNotNull: number | null = null;
  let min = Number.POSITIVE_INFINITY;
  let max = Number.NEGATIVE_INFINITY;
  let sum = 0;
  let count = 0;

  for (let i = 0; i < points.length; i += 1) {
    const val = points[i]?.value;
    if (i === points.length - 1) {
      last = typeof val === 'number' && Number.isFinite(val) ? val : null;
    }
    if (typeof val !== 'number' || !Number.isFinite(val)) {
      continue;
    }
    if (first === null) {
      first = val;
    }
    lastNotNull = val;
    if (val < min) min = val;
    if (val > max) max = val;
    sum += val;
    count += 1;
  }

  return {
    last,
    lastNotNull,
    first,
    mean: count > 0 ? sum / count : null,
    max: count > 0 ? max : null,
    min: count > 0 ? min : null,
    sum: count > 0 ? sum : null,
    count,
  };
}

/** Reduces a time-series point array to a single scalar using a Grafana-compatible reducer name. */
export function reduceSeriesValue(
  points: MetricsSeriesPoint[],
  calc = 'lastNotNull',
): number | null {
  const stats = computeSeriesStats(points);
  switch (calc) {
    case 'last':
      return stats.last;
    case 'first':
    case 'firstNotNull':
      return stats.first;
    case 'mean':
    case 'avg':
      return stats.mean;
    case 'max':
      return stats.max;
    case 'min':
      return stats.min;
    case 'sum':
    case 'total':
      return stats.sum;
    case 'count':
      return stats.count;
    default:
      return stats.lastNotNull;
  }
}
