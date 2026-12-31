/**
 * Unit tests for telemetry unit formatting (all canonical units, edge values, decimals=0)
 * and time-series summary reduction helpers.
 */
import { describe, expect, it } from 'vitest';
import type { MetricsSeriesPoint } from '../../../api/monitoringDatasources';
import { computeSeriesStats, formatUnitValue, reduceSeriesValue } from './unitFormat';

describe('formatUnitValue', () => {
  it('returns em-dash for null, undefined, NaN, and infinities', () => {
    const units = [
      'bps',
      'Bps',
      'bytes',
      'percent',
      'percentunit',
      'celsius',
      'volt',
      'dtdhms',
      's',
      'ms',
      'ops',
      'mps',
      'Mbits',
      'short',
      'dec',
    ];
    for (const unit of units) {
      expect(formatUnitValue(null, unit)).toBe('—');
      expect(formatUnitValue(undefined, unit)).toBe('—');
      expect(formatUnitValue(Number.NaN, unit)).toBe('—');
      expect(formatUnitValue(Number.POSITIVE_INFINITY, unit)).toBe('—');
      expect(formatUnitValue(Number.NEGATIVE_INFINITY, unit)).toBe('—');
    }
  });

  it('formats bps with base-1000 scaling, zero, negative, and decimals=0', () => {
    expect(formatUnitValue(0, 'bps')).toBe('0 bps');
    expect(formatUnitValue(500, 'bps')).toBe('500 bps');
    expect(formatUnitValue(1500, 'bps')).toBe('1.50 Kbps');
    expect(formatUnitValue(2_500_000, 'bps')).toBe('2.50 Mbps');
    expect(formatUnitValue(10_000_000_000, 'bps')).toBe('10.00 Gbps');
    expect(formatUnitValue(1_200_000_000_000, 'bps', 1)).toBe('1.2 Tbps');
    expect(formatUnitValue(-2500, 'bps')).toBe('-2.50 Kbps');
    expect(formatUnitValue(1500, 'bps', 0)).toBe('2 Kbps');
  });

  it('formats Bps and bytes with base-1024 binary scaling', () => {
    expect(formatUnitValue(0, 'Bps')).toBe('0 B/s');
    expect(formatUnitValue(1024, 'Bps')).toBe('1.00 KiB/s');
    expect(formatUnitValue(1024 ** 2 * 3.5, 'Bps')).toBe('3.50 MiB/s');
    expect(formatUnitValue(-2048, 'Bps', 0)).toBe('-2 KiB/s');

    expect(formatUnitValue(0, 'bytes')).toBe('0 B');
    expect(formatUnitValue(512, 'bytes')).toBe('512 B');
    expect(formatUnitValue(1536, 'bytes')).toBe('1.50 KiB');
    expect(formatUnitValue(1536, 'bytes', 0)).toBe('2 KiB');
    expect(formatUnitValue(1024 ** 3 * 2, 'bytes')).toBe('2.00 GiB');
    expect(formatUnitValue(1024 ** 4, 'bytes', 1)).toBe('1.0 TiB');
    expect(formatUnitValue(-1024, 'bytes')).toBe('-1.00 KiB');
  });

  it('formats percent and percentunit including zero, negative, and decimals=0', () => {
    expect(formatUnitValue(0, 'percent')).toBe('0.0%');
    expect(formatUnitValue(42.56, 'percent')).toBe('42.6%');
    expect(formatUnitValue(42.56, 'percent', 0)).toBe('43%');
    expect(formatUnitValue(-3.2, 'percent')).toBe('-3.2%');

    expect(formatUnitValue(0, 'percentunit')).toBe('0.0%');
    expect(formatUnitValue(0.753, 'percentunit')).toBe('75.3%');
    expect(formatUnitValue(0.753, 'percentunit', 0)).toBe('75%');
    expect(formatUnitValue(-0.125, 'percentunit')).toBe('-12.5%');
  });

  it('formats celsius, volt, and volts alias', () => {
    expect(formatUnitValue(0, 'celsius')).toBe('0.0 °C');
    expect(formatUnitValue(54.26, 'celsius')).toBe('54.3 °C');
    expect(formatUnitValue(54.6, 'celsius', 0)).toBe('55 °C');
    expect(formatUnitValue(-5.5, 'celsius')).toBe('-5.5 °C');

    expect(formatUnitValue(0, 'volt')).toBe('0.00 V');
    expect(formatUnitValue(24.136, 'volt')).toBe('24.14 V');
    expect(formatUnitValue(24.6, 'volt', 0)).toBe('25 V');
    expect(formatUnitValue(-12.3, 'volts')).toBe('-12.30 V');
  });

  it('formats dtdhms duration from seconds to days/hours/minutes/seconds', () => {
    expect(formatUnitValue(0, 'dtdhms')).toBe('0s');
    expect(formatUnitValue(45.9, 'dtdhms')).toBe('45s');
    expect(formatUnitValue(125, 'dtdhms')).toBe('2m 5s');
    expect(formatUnitValue(3661, 'dtdhms')).toBe('1h 1m 1s');
    expect(formatUnitValue(90061, 'dtdhms')).toBe('1d 1h 1m');
    expect(formatUnitValue(-125, 'dtdhms')).toBe('-2m 5s');
  });

  it('formats s and ms across sub-millisecond to multi-hour magnitudes', () => {
    expect(formatUnitValue(0, 's')).toBe('0 s');
    expect(formatUnitValue(0, 's', 0)).toBe('0 s');
    expect(formatUnitValue(0, 's', 2)).toBe('0.00 s');
    expect(formatUnitValue(5e-7, 's')).toBe('500.0 ns');
    expect(formatUnitValue(2e-4, 's')).toBe('200.0 µs');
    expect(formatUnitValue(0.25, 's')).toBe('250.0 ms');
    expect(formatUnitValue(12.345, 's')).toBe('12.35 s');
    expect(formatUnitValue(12.6, 's', 0)).toBe('13 s');
    expect(formatUnitValue(120, 's')).toBe('2.0 m');
    expect(formatUnitValue(7200, 's')).toBe('2.0 h');
    expect(formatUnitValue(-0.5, 's')).toBe('-500.0 ms');

    expect(formatUnitValue(0, 'ms')).toBe('0 ms');
    expect(formatUnitValue(0, 'ms', 0)).toBe('0 ms');
    expect(formatUnitValue(0, 'ms', 2)).toBe('0.00 ms');
    expect(formatUnitValue(0.4, 'ms')).toBe('400.0 µs');
    expect(formatUnitValue(42.34, 'ms')).toBe('42.3 ms');
    expect(formatUnitValue(42.6, 'ms', 0)).toBe('43 ms');
    expect(formatUnitValue(1500, 'ms')).toBe('1.50 s');
    expect(formatUnitValue(120_000, 'ms')).toBe('2.0 m');
    expect(formatUnitValue(-250, 'ms')).toBe('-250.0 ms');
  });

  it('formats ops, mps, and Mbits', () => {
    expect(formatUnitValue(0, 'ops')).toBe('0 ops/s');
    expect(formatUnitValue(1200, 'ops')).toBe('1.20 K ops/s');
    expect(formatUnitValue(2_500_000, 'ops', 0)).toBe('3 M ops/s');
    expect(formatUnitValue(-50, 'ops')).toBe('-50 ops/s');

    expect(formatUnitValue(0, 'mps')).toBe('0 msg/s');
    expect(formatUnitValue(3400, 'mps')).toBe('3.40 K msg/s');
    expect(formatUnitValue(1_000_000_000, 'mps', 1)).toBe('1.0 G msg/s');
    expect(formatUnitValue(-15, 'mps')).toBe('-15 msg/s');

    expect(formatUnitValue(0, 'Mbits')).toBe('0.0 Mbps');
    expect(formatUnitValue(100, 'Mbits')).toBe('100.0 Mbps');
    expect(formatUnitValue(100, 'Mbits', 0)).toBe('100 Mbps');
    expect(formatUnitValue(1000, 'Mbits')).toBe('1.00 Gbps');
    expect(formatUnitValue(10_000, 'Mbits', 0)).toBe('10 Gbps');
    expect(formatUnitValue(-2500, 'Mbits')).toBe('-2.50 Gbps');
  });

  it('formats short, dec, none/empty, and unknown custom units', () => {
    expect(formatUnitValue(0, 'short')).toBe('0');
    expect(formatUnitValue(42, 'short')).toBe('42');
    expect(formatUnitValue(12.345, 'short')).toBe('12.35');
    expect(formatUnitValue(12.6, 'short', 0)).toBe('13');
    expect(formatUnitValue(1500, 'short')).toBe('1.50 K');
    expect(formatUnitValue(2_500_000, 'short', 1)).toBe('2.5 M');
    expect(formatUnitValue(-1500, 'short')).toBe('-1.50 K');

    expect(formatUnitValue(0, 'dec')).toBe('0');
    expect(formatUnitValue(12.7, 'dec')).toBe('13');
    expect(formatUnitValue(12.74, 'dec', 2)).toBe('12.74');
    expect(formatUnitValue(-4.2, 'dec')).toBe('-4');

    expect(formatUnitValue(123.44, 'none')).toBe('123.4');
    expect(formatUnitValue(12.34, '')).toBe('12.34');
    expect(formatUnitValue(1200, 'rpm', 0)).toBe('1200 rpm');
  });
});

describe('computeSeriesStats and reduceSeriesValue', () => {
  it('computes stats while skipping null and non-finite points', () => {
    const points: MetricsSeriesPoint[] = [
      { timestampMs: 1, value: null },
      { timestampMs: 2, value: 10 },
      { timestampMs: 3, value: Number.NaN },
      { timestampMs: 4, value: 30 },
      { timestampMs: 5, value: Number.POSITIVE_INFINITY },
      { timestampMs: 6, value: 20 },
      { timestampMs: 7, value: null },
    ];

    expect(computeSeriesStats(points)).toEqual({
      first: 10,
      last: null,
      lastNotNull: 20,
      min: 10,
      max: 30,
      sum: 60,
      mean: 20,
      count: 3,
    });
  });

  it('returns null stats and count 0 for empty or all-invalid series', () => {
    const expected = {
      first: null,
      last: null,
      lastNotNull: null,
      min: null,
      max: null,
      sum: null,
      mean: null,
      count: 0,
    };
    expect(computeSeriesStats([])).toEqual(expected);
    expect(
      computeSeriesStats([
        { timestampMs: 1, value: null },
        { timestampMs: 2, value: Number.NaN },
      ]),
    ).toEqual(expected);
  });

  it('handles strictly negative series correctly', () => {
    const points: MetricsSeriesPoint[] = [
      { timestampMs: 1, value: -10 },
      { timestampMs: 2, value: -2 },
      { timestampMs: 3, value: -6 },
    ];
    expect(computeSeriesStats(points)).toEqual({
      first: -10,
      last: -6,
      lastNotNull: -6,
      min: -10,
      max: -2,
      sum: -18,
      mean: -6,
      count: 3,
    });
  });

  it('reduces series using Grafana-compatible reducer names', () => {
    const points: MetricsSeriesPoint[] = [
      { timestampMs: 1, value: 4 },
      { timestampMs: 2, value: 10 },
      { timestampMs: 3, value: 16 },
      { timestampMs: 4, value: null },
    ];

    expect(reduceSeriesValue(points, 'last')).toBeNull();
    expect(reduceSeriesValue(points, 'lastNotNull')).toBe(16);
    expect(reduceSeriesValue(points, 'first')).toBe(4);
    expect(reduceSeriesValue(points, 'firstNotNull')).toBe(4);
    expect(reduceSeriesValue(points, 'mean')).toBe(10);
    expect(reduceSeriesValue(points, 'avg')).toBe(10);
    expect(reduceSeriesValue(points, 'max')).toBe(16);
    expect(reduceSeriesValue(points, 'min')).toBe(4);
    expect(reduceSeriesValue(points, 'sum')).toBe(30);
    expect(reduceSeriesValue(points, 'total')).toBe(30);
    expect(reduceSeriesValue(points, 'count')).toBe(3);
    expect(reduceSeriesValue(points, 'unknownReducer')).toBe(16);
    expect(reduceSeriesValue(points)).toBe(16);
  });
});
