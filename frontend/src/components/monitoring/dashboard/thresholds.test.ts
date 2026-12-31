/**
 * Unit tests for semantic color resolution (dark & light), ascending & inverted threshold
 * evaluation, value mappings (incl. comparison shorthand), and tabular transformations.
 */
import { describe, expect, it } from 'vitest';
import type { PanelThresholds, PanelValueMapping } from '../../../api/monitoringDashboards';
import type { MetricsSeries } from '../../../api/monitoringDatasources';
import { readEChartsThemeTokens } from '../charts/echartsTheme';
import {
  applyRenameByRegex,
  applyTransformations,
  applyValueMappings,
  evaluateThreshold,
  resolveSemanticColor,
} from './thresholds';

describe('resolveSemanticColor', () => {
  const darkTokens = readEChartsThemeTokens('dark');
  const lightTokens = readEChartsThemeTokens('light');

  it('resolves canonical tokens and Grafana color aliases for dark and light themes', () => {
    const cases: Array<{
      input: string | undefined;
      tone: string;
      glyph: string;
      cssVar: string;
      darkHex: string;
      lightHex: string;
    }> = [
      {
        input: 'ok',
        tone: 'ok',
        glyph: 'ok',
        cssVar: 'var(--theia-status-ok)',
        darkHex: darkTokens.statusOk,
        lightHex: lightTokens.statusOk,
      },
      {
        input: 'semi-dark-green',
        tone: 'ok',
        glyph: 'ok',
        cssVar: 'var(--theia-status-ok)',
        darkHex: darkTokens.statusOk,
        lightHex: lightTokens.statusOk,
      },
      {
        input: '  Degraded  ',
        tone: 'warning',
        glyph: 'warning',
        cssVar: 'var(--theia-status-warning)',
        darkHex: darkTokens.statusWarning,
        lightHex: lightTokens.statusWarning,
      },
      {
        input: 'semi-dark-orange',
        tone: 'warning',
        glyph: 'warning',
        cssVar: 'var(--theia-status-warning)',
        darkHex: darkTokens.statusWarning,
        lightHex: lightTokens.statusWarning,
      },
      {
        input: 'probing',
        tone: 'probing',
        glyph: 'probing',
        cssVar: 'var(--theia-status-probing)',
        darkHex: darkTokens.statusProbing,
        lightHex: lightTokens.statusProbing,
      },
      {
        input: 'RED',
        tone: 'critical',
        glyph: 'critical',
        cssVar: 'var(--theia-status-critical)',
        darkHex: darkTokens.statusCritical,
        lightHex: lightTokens.statusCritical,
      },
      {
        input: 'down',
        tone: 'down',
        glyph: 'down',
        cssVar: 'var(--theia-status-down)',
        darkHex: darkTokens.statusDown,
        lightHex: lightTokens.statusDown,
      },
      {
        input: 'blue',
        tone: 'primary',
        glyph: 'probing',
        cssVar: 'var(--theia-info)',
        darkHex: darkTokens.info,
        lightHex: lightTokens.info,
      },
      {
        input: 'primary',
        tone: 'primary',
        glyph: 'ok',
        cssVar: 'var(--theia-primary)',
        darkHex: darkTokens.primary,
        lightHex: lightTokens.primary,
      },
      {
        input: 'purple',
        tone: 'neutral',
        glyph: 'probing',
        cssVar: 'var(--theia-chart-4)',
        darkHex: darkTokens.chartPalette[3],
        lightHex: lightTokens.chartPalette[3],
      },
      {
        input: undefined,
        tone: 'neutral',
        glyph: 'unknown',
        cssVar: 'var(--theia-status-unknown)',
        darkHex: darkTokens.statusUnknown,
        lightHex: lightTokens.statusUnknown,
      },
    ];

    for (const c of cases) {
      const dark = resolveSemanticColor(c.input, darkTokens);
      const light = resolveSemanticColor(c.input, lightTokens);
      expect(dark).toMatchObject({
        hex: c.darkHex,
        cssVar: c.cssVar,
        tone: c.tone,
        glyph: c.glyph,
      });
      expect(light).toMatchObject({
        hex: c.lightHex,
        cssVar: c.cssVar,
        tone: c.tone,
        glyph: c.glyph,
      });
      expect(dark.hex).not.toBe(light.hex);
    }
  });
});

describe('evaluateThreshold', () => {
  it('returns null when config is missing or has no steps', () => {
    expect(evaluateThreshold(10)).toBeNull();
    expect(evaluateThreshold(10, { steps: [] })).toBeNull();
  });

  it('evaluates normal ascending thresholds including unsorted input and boundaries', () => {
    const cfg: PanelThresholds = {
      mode: 'absolute',
      steps: [
        { value: 90, color: 'red' },
        { value: null, color: 'green' },
        { value: 70, color: 'yellow' },
      ],
    };

    expect(evaluateThreshold(null, cfg)?.color).toBe('green');
    expect(evaluateThreshold(Number.NaN, cfg)?.color).toBe('green');
    expect(evaluateThreshold(-5, cfg)?.color).toBe('green');
    expect(evaluateThreshold(69.9, cfg)?.color).toBe('green');
    expect(evaluateThreshold(70, cfg)?.color).toBe('yellow');
    expect(evaluateThreshold(89.9, cfg)?.color).toBe('yellow');
    expect(evaluateThreshold(90, cfg)?.color).toBe('red');
    expect(evaluateThreshold(150, cfg)?.color).toBe('red');
  });

  it('evaluates inverted P65 thresholds (0:red / 1:green)', () => {
    const inverted: PanelThresholds = {
      mode: 'absolute',
      steps: [
        { value: 1, color: 'green' },
        { value: 0, color: 'red' },
      ],
    };

    expect(evaluateThreshold(0, inverted)?.color).toBe('red');
    expect(evaluateThreshold(0.5, inverted)?.color).toBe('red');
    expect(evaluateThreshold(-1, inverted)?.color).toBe('red');
    expect(evaluateThreshold(null, inverted)?.color).toBe('red');
    expect(evaluateThreshold(Number.NaN, inverted)?.color).toBe('red');
    expect(evaluateThreshold(1, inverted)?.color).toBe('green');
    expect(evaluateThreshold(2, inverted)?.color).toBe('green');
  });
});

describe('applyValueMappings', () => {
  it('returns raw text unmatched when mappings are absent', () => {
    expect(applyValueMappings(42)).toEqual({ matched: false, text: '42' });
    expect(applyValueMappings(null, [])).toEqual({ matched: false, text: '' });
  });

  it('handles value, range, regex, and special mappings in declared order', () => {
    const mappings: PanelValueMapping[] = [
      { type: 'special', match: 'null+nan', text: 'N/A', color: 'unknown' },
      { type: 'special', match: 'empty', text: 'Empty' },
      { type: 'special', match: 'true', text: 'Enabled', color: 'green' },
      { type: 'special', match: 'false', text: 'Disabled', color: 'red' },
      { type: 'value', match: 2, text: 'Degraded', color: 'yellow' },
      { type: 'value', match: 'ok', text: 'Healthy', color: 'green' },
      { type: 'range', from: 10, to: 20, text: 'Warm', color: 'orange' },
      { type: 'range', from: 21, to: null, text: 'Hot', color: 'red' },
      { type: 'regex', match: '^err_\\d+$', text: 'Error Code', color: 'red' },
    ];

    expect(applyValueMappings(null, mappings)).toEqual({
      matched: true,
      text: 'N/A',
      color: 'unknown',
    });
    expect(applyValueMappings(Number.NaN, mappings)).toEqual({
      matched: true,
      text: 'N/A',
      color: 'unknown',
    });
    expect(applyValueMappings('', mappings)).toEqual({ matched: true, text: 'Empty' });
    expect(applyValueMappings(1, mappings)).toEqual({
      matched: true,
      text: 'Enabled',
      color: 'green',
    });
    expect(applyValueMappings('false', mappings)).toEqual({
      matched: true,
      text: 'Disabled',
      color: 'red',
    });
    expect(applyValueMappings(2, mappings)).toEqual({
      matched: true,
      text: 'Degraded',
      color: 'yellow',
    });
    expect(applyValueMappings('ok', mappings)).toEqual({
      matched: true,
      text: 'Healthy',
      color: 'green',
    });
    expect(applyValueMappings(15, mappings)).toEqual({
      matched: true,
      text: 'Warm',
      color: 'orange',
    });
    expect(applyValueMappings(99, mappings)).toEqual({
      matched: true,
      text: 'Hot',
      color: 'red',
    });
    expect(applyValueMappings('err_503', mappings)).toEqual({
      matched: true,
      text: 'Error Code',
      color: 'red',
    });
    expect(applyValueMappings('other', mappings)).toEqual({ matched: false, text: 'other' });
  });

  it('normalizes non-standard comparison shorthand (> 0, >= 1, < 0, <= 5)', () => {
    const mappings: PanelValueMapping[] = [
      { type: 'value', match: '> 0', text: 'DROPPED', color: 'red' },
      { type: 'value', match: '>= 1', text: 'ACTIVE', color: 'green' },
      { type: 'value', match: '< 0', text: 'NEGATIVE', color: 'yellow' },
      { type: 'value', match: '  <=  0  ', text: 'ZERO', color: 'green' },
    ];

    expect(applyValueMappings(1, mappings)).toEqual({
      matched: true,
      text: 'DROPPED',
      color: 'red',
    });
    expect(applyValueMappings(0.5, mappings)).toEqual({
      matched: true,
      text: 'DROPPED',
      color: 'red',
    });
    expect(applyValueMappings(-2, mappings)).toEqual({
      matched: true,
      text: 'NEGATIVE',
      color: 'yellow',
    });
    expect(applyValueMappings(0, mappings)).toEqual({
      matched: true,
      text: 'ZERO',
      color: 'green',
    });

    const gteOnly: PanelValueMapping[] = [
      { type: 'value', match: '>= 1', text: 'UP', color: 'green' },
    ];
    expect(applyValueMappings(0.99, gteOnly)).toEqual({ matched: false, text: '0.99' });
    expect(applyValueMappings(1, gteOnly)).toEqual({ matched: true, text: 'UP', color: 'green' });
    expect(applyValueMappings('not-a-number', gteOnly)).toEqual({
      matched: false,
      text: 'not-a-number',
    });
    expect(applyValueMappings(null, gteOnly)).toEqual({ matched: false, text: '' });
  });

  it('handles separate null, nan, and invalid/oversized regex safely', () => {
    const mappings: PanelValueMapping[] = [
      { type: 'special', match: 'null', text: 'Missing' },
      { type: 'special', match: 'nan', text: 'NotNum' },
      { type: 'regex', match: '[unclosed', text: 'Bad' },
      { type: 'regex', match: 'a'.repeat(257), text: 'TooLong' },
      { type: 'regex', match: '^ok$', text: 'Exact' },
    ];

    expect(applyValueMappings(undefined, mappings)).toEqual({ matched: true, text: 'Missing' });
    expect(applyValueMappings(Number.NaN, mappings)).toEqual({ matched: true, text: 'NotNum' });
    expect(applyValueMappings('ok', mappings)).toEqual({ matched: true, text: 'Exact' });
    expect(applyValueMappings('a'.repeat(257), mappings)).toEqual({
      matched: false,
      text: 'a'.repeat(257),
    });
  });
});

describe('applyTransformations and applyRenameByRegex', () => {
  const sampleSeries: MetricsSeries[] = [
    {
      metric: { __name__: 'theia_device_cpu', device: 'rtr-b', vendor: 'mikrotik' },
      values: [{ timestampMs: 1, value: 30 }],
    },
    {
      metric: { __name__: 'theia_device_cpu', device: 'rtr-a', vendor: 'cisco' },
      values: [{ timestampMs: 1, value: 85 }],
    },
    {
      metric: { __name__: 'theia_device_cpu', device: 'rtr-c', vendor: 'mikrotik' },
      values: [{ timestampMs: 1, value: null }],
    },
  ];

  it('builds sorted label columns without __name__ when no transformations are given', () => {
    const frame = applyTransformations(sampleSeries);
    expect(frame.columns).toEqual(['device', 'vendor', 'Value']);
    expect(frame.rows).toEqual([
      { device: 'rtr-b', vendor: 'mikrotik', Value: 30 },
      { device: 'rtr-a', vendor: 'cisco', Value: 85 },
      { device: 'rtr-c', vendor: 'mikrotik', Value: null },
    ]);
  });

  it('applies renameByRegex to display strings and table columns while skipping bad patterns', () => {
    expect(
      applyRenameByRegex('Value #A (cpu)', [
        { id: 'renameByRegex', options: { regex: '[broken', renamePattern: 'x' } },
        { id: 'renameByRegex', options: { regex: 'a'.repeat(257), renamePattern: 'x' } },
        {
          id: 'renameByRegex',
          options: { regex: '^Value #([A-Z]) \\((.+)\\)$', renamePattern: '$2-$1' },
        },
      ]),
    ).toBe('cpu-A');

    const frame = applyTransformations(sampleSeries, [
      { id: 'renameByRegex', options: { regex: '^(device)$', renamePattern: 'host_$1' } },
      { id: 'renameByRegex', options: { regex: '^(vendor)$' } },
    ]);
    expect(frame.columns).toEqual(['host_device', 'vendor', 'Value']);
    expect(frame.rows[0].host_device).toBe('rtr-b');
  });

  it('applies seriesToRows, organize (exclude/rename/order), sortBy, and limit', () => {
    const frame = applyTransformations(sampleSeries, [
      { id: 'seriesToRows' },
      {
        id: 'sortBy',
        options: { sort: [{ field: 'Value', desc: true }] },
      },
      { id: 'limit', options: { limitField: 2 } },
      {
        id: 'organize',
        options: {
          excludeByName: { vendor: true },
          renameByName: { device: 'Router', Value: 'CPU %' },
          indexByName: { Value: 0, device: 1 },
        },
      },
    ]);

    expect(frame.columns).toEqual(['CPU %', 'Router']);
    expect(frame.valueColumn).toBe('CPU %');
    expect(frame.rows).toEqual([
      { 'CPU %': 85, Router: 'rtr-a' },
      { 'CPU %': 30, Router: 'rtr-b' },
    ]);

    const regexRenamed = applyTransformations(sampleSeries, [
      { id: 'renameByRegex', options: { regex: '^Value$', renamePattern: 'Rate' } },
    ]);
    expect(regexRenamed.valueColumn).toBe('Rate');
  });

  it('supports legacy sortBy {field,desc}, null-last sorting, and limit option alias', () => {
    const sorted = applyTransformations(sampleSeries, [
      { id: 'sortBy', options: { field: 'Value', desc: false } },
    ]);
    expect(sorted.rows.map((r) => r.Value)).toEqual([30, 85, null]);

    const sortedByHost = applyTransformations(sampleSeries, [
      { id: 'sortBy', options: { field: 'device', desc: true } },
      { id: 'limit', options: { limit: 1.9 } },
    ]);
    expect(sortedByHost.rows).toEqual([{ device: 'rtr-c', vendor: 'mikrotik', Value: null }]);
  });
});
