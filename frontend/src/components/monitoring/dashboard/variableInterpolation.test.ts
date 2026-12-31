/**
 * Unit tests for dashboard variable interpolation, PromQL/LogsQL escaping, empty textbox
 * omission, topological DAG chained resolution (with mocked label-values API), and
 * legend template formatting.
 */
// biome-ignore-all lint/suspicious/noTemplateCurlyInString: Tests verify literal ${var} dashboard interpolation syntax.
import { beforeEach, describe, expect, it, vi } from 'vitest';
import type { DashboardVariable } from '../../../api/monitoringDashboards';
import * as monitoringDatasources from '../../../api/monitoringDatasources';
import type { Area, CanvasMap, Device } from '../../../types/api';
import {
  ALL_VARIABLE_SENTINEL,
  computeIntervalVariables,
  escapeLogsQLRegex,
  escapeLogsQLString,
  extractVariableDependencies,
  formatLegendTemplate,
  interpolateTemplate,
  isAllSentinel,
  isEmptyVariableValue,
  normalizeVariableSentinel,
  omitIfEmpty,
  resolveDashboardVariables,
  topologicalSortVariables,
} from './variableInterpolation';

vi.mock('../../../api/monitoringDatasources', async (importOriginal) => {
  const actual = await importOriginal<typeof monitoringDatasources>();
  return {
    ...actual,
    fetchMonitoringMetricLabelValues: vi.fn(),
  };
});

const timeCtx = {
  startIso: '2026-12-31T00:00:00.000Z',
  endIso: '2026-12-31T01:00:00.000Z',
};

describe('escapeLogsQLString and escapeLogsQLRegex', () => {
  it('escapes quotes, backslashes, control whitespace, and regex metacharacters', () => {
    expect(escapeLogsQLString('a\\b "c"\n\r\t')).toBe('a\\\\b \\"c\\"\\n\\r\\t');
    // Double-escaped: regex metacharacters first, then LogsQL string literal escaping.
    expect(escapeLogsQLRegex('<pppoe-user1> (wan)[0]')).toBe(
      '<pppoe-user1> \\\\(wan\\\\)\\\\[0\\\\]',
    );
    expect(escapeLogsQLRegex('a.b*c+\\d')).toBe('a\\\\.b\\\\*c\\\\+\\\\\\\\d');
  });
});

describe('computeIntervalVariables', () => {
  it('computes compact range, interval, and rate_interval with 1m floor', () => {
    expect(
      computeIntervalVariables('2026-12-31T00:00:00.000Z', '2026-12-31T01:00:00.000Z'),
    ).toEqual({ range: '1h', interval: '15s', rateInterval: '1m' });

    expect(
      computeIntervalVariables('2026-12-31T00:00:00.000Z', '2027-01-01T00:00:00.000Z', 120),
    ).toEqual({ range: '1d', interval: '2m', rateInterval: '2m' });

    expect(computeIntervalVariables('invalid', 'invalid')).toEqual({
      range: '1h',
      interval: '15s',
      rateInterval: '1m',
    });
  });
});

describe('empty textbox helpers', () => {
  it('detects empty values and omits blank strings', () => {
    expect(isEmptyVariableValue(undefined)).toBe(true);
    expect(isEmptyVariableValue('')).toBe(true);
    expect(isEmptyVariableValue('   ')).toBe(true);
    expect(isEmptyVariableValue([])).toBe(true);
    expect(isEmptyVariableValue(['', '  '])).toBe(true);
    expect(isEmptyVariableValue('bgp')).toBe(false);
    expect(isEmptyVariableValue(['', 'bgp'])).toBe(false);

    expect(omitIfEmpty(undefined)).toBeUndefined();
    expect(omitIfEmpty('   ')).toBeUndefined();
    expect(omitIfEmpty('  error  ')).toBe('error');
  });
});

describe('interpolateTemplate', () => {
  const vars: DashboardVariable[] = [
    { name: 'if_name', type: 'query', multi: true, include_all: true, all_value: '.+' },
    { name: 'device', type: 'topology', topology_source: 'device', include_all: true },
    { name: 'search', type: 'textbox' },
  ];

  it('interpolates $var, ${var}, format modifiers, and built-in interval tokens', () => {
    const values = {
      if_name: ['<pppoe-user1>', 'ether1 (wan)'],
      device: 'rtr-1',
      search: 'link "down"\\now',
    };

    expect(
      interpolateTemplate(
        'rate(rx{device_id="$device",if_name=~"${if_name}"}[$__rate_interval]) # $__range / ${__interval}',
        values,
        vars,
        timeCtx,
        'promql',
      ),
    ).toBe(
      'rate(rx{device_id="rtr-1",if_name=~"<pppoe-user1>|ether1 \\\\(wan\\\\)"}[1m]) # 1h / 15s',
    );

    expect(interpolateTemplate('${if_name:regex}', values, vars, timeCtx, 'promql')).toBe(
      '<pppoe-user1>|ether1 \\\\(wan\\\\)',
    );
    expect(interpolateTemplate('${if_name:pipe}', values, vars, timeCtx, 'promql')).toBe(
      '<pppoe-user1>|ether1 (wan)',
    );
    expect(interpolateTemplate('${if_name:csv}', values, vars, timeCtx, 'promql')).toBe(
      '<pppoe-user1>,ether1 (wan)',
    );
    expect(interpolateTemplate('${search:raw}', values, vars, timeCtx, 'promql')).toBe(
      'link "down"\\now',
    );
  });

  it('escapes PromQL and LogsQL literals safely for MikroTik names, quotes, and backslashes', () => {
    const values = {
      device: '<pppoe-user1>"\\',
      if_name: '<pppoe-user1>"\\',
      search: 'say "hi"\\bye',
    };

    // Single-select variable uses label-value escaping; multi-select uses regex + string escaping.
    expect(interpolateTemplate('{device_id="$device"}', values, vars, timeCtx, 'promql')).toBe(
      '{device_id="<pppoe-user1>\\"\\\\"}',
    );
    expect(interpolateTemplate('{if_name=~"$if_name"}', values, vars, timeCtx, 'promql')).toBe(
      '{if_name=~"<pppoe-user1>\\"\\\\\\\\"}',
    );
    expect(
      interpolateTemplate(
        'if_name=~"${if_name:regex}" _msg:"$search"',
        values,
        vars,
        timeCtx,
        'logsql',
      ),
    ).toBe('if_name=~"<pppoe-user1>\\"\\\\\\\\" _msg:"say \\"hi\\"\\\\bye"');
  });

  it('maps __all__ to all_value (or default .*) and handles empty textbox/unknown vars', () => {
    const values = {
      if_name: [ALL_VARIABLE_SENTINEL],
      device: ALL_VARIABLE_SENTINEL,
      search: '',
    };

    expect(interpolateTemplate('${if_name}', values, vars, timeCtx, 'promql')).toBe('.+');
    expect(interpolateTemplate('${if_name:regex}', values, vars, timeCtx, 'promql')).toBe('.+');
    expect(interpolateTemplate('${if_name:raw}', values, vars, timeCtx, 'promql')).toBe('.+');
    expect(interpolateTemplate('${device}', values, vars, timeCtx, 'promql')).toBe('.*');
    expect(interpolateTemplate('${device}', values, vars, timeCtx, 'text')).toBe('All');
    expect(interpolateTemplate('${search}', values, vars, timeCtx, 'promql')).toBe('');
    expect(interpolateTemplate('$unknown ${also_unknown}', values, vars, timeCtx, 'promql')).toBe(
      '$unknown ${also_unknown}',
    );
    expect(
      interpolateTemplate('${if_name}', { if_name: ['eth0', 'eth1'] }, vars, timeCtx, 'text'),
    ).toBe('eth0, eth1');

    // Preset "$__all" sentinel is treated identically to "__all__".
    expect(isAllSentinel('__all__')).toBe(true);
    expect(isAllSentinel('$__all')).toBe(true);
    expect(isAllSentinel('ether1')).toBe(false);
    expect(normalizeVariableSentinel('$__all')).toBe(ALL_VARIABLE_SENTINEL);
    expect(interpolateTemplate('${if_name}', { if_name: '$__all' }, vars, timeCtx, 'promql')).toBe(
      '.+',
    );
    expect(interpolateTemplate('${device}', { device: '$__all' }, vars, timeCtx, 'text')).toBe(
      'All',
    );
  });
});

describe('topological DAG and resolveDashboardVariables', () => {
  const fetchLabelValuesMock = vi.mocked(monitoringDatasources.fetchMonitoringMetricLabelValues);

  beforeEach(() => {
    fetchLabelValuesMock.mockReset();
  });

  it('extracts dependencies, sorts chains topologically, and survives cycles', () => {
    const vars: DashboardVariable[] = [
      { name: 'iface', type: 'query', query: 'label_values(m{device_id="$device"}, if_name)' },
      { name: 'device', type: 'query', query: 'label_values(m{vendor="${vendor}"}, device_id)' },
      { name: 'vendor', type: 'topology', topology_source: 'vendor' },
    ];
    const known = new Set(vars.map((v) => v.name));
    expect(extractVariableDependencies(vars[0].query, known)).toEqual(['device']);
    expect(extractVariableDependencies(vars[1].query, known)).toEqual(['vendor']);
    expect(topologicalSortVariables(vars).map((v) => v.name)).toEqual([
      'vendor',
      'device',
      'iface',
    ]);

    const cyclic: DashboardVariable[] = [
      { name: 'a', type: 'query', query: 'label_values(m{b="$b",self="$a"}, a)' },
      { name: 'b', type: 'query', query: 'label_values(m{a="$a"}, b)' },
    ];
    const sortedCycle = topologicalSortVariables(cyclic).map((v) => v.name);
    expect(sortedCycle).toHaveLength(2);
    expect(new Set(sortedCycle)).toEqual(new Set(['a', 'b']));
  });

  it('resolves topology, datasource, custom, textbox, and chained query variables', async () => {
    const devices = [
      { id: 'd2', hostname: 'core-2', ip: '10.0.0.2', vendor: 'cisco' },
      { id: 'd1', hostname: 'edge-1', ip: '10.0.0.1', vendor: 'mikrotik' },
      { id: 'd3', hostname: 'no-ip', ip: '', vendor: 'mikrotik' },
      { id: 'd4', hostname: 'blank-vendor', ip: '10.0.0.4', vendor: '  ' },
    ] as Device[];
    const areas = [
      { id: 'a2', name: 'West' },
      { id: 'a1', name: 'East' },
    ] as Area[];
    const savedMaps = [
      { id: 'm2', name: 'Backbone' },
      { id: 'm1', name: 'Access' },
    ] as CanvasMap[];
    const datasources = [
      {
        id: 'ds-sys',
        uid: 'bundled-vm',
        name: 'VictoriaMetrics (Bundled)',
        kind: 'metrics',
        is_system: true,
        is_default: true,
      },
      {
        id: 'ds-ext',
        uid: 'ext-prom',
        name: 'External Prom',
        kind: 'metrics',
        is_system: false,
        is_default: false,
      },
      {
        id: 'ds-logs',
        uid: 'bundled-vl',
        name: 'VictoriaLogs',
        kind: 'logs',
        is_system: true,
        is_default: true,
      },
    ] as monitoringDatasources.MonitoringDatasource[];

    fetchLabelValuesMock
      .mockResolvedValueOnce({
        datasource_id: 'ds-sys',
        label: 'device_id',
        values: ['d3', 'd1'],
        duration_ms: 5,
      })
      .mockResolvedValueOnce({
        datasource_id: 'ds-ext',
        label: 'if_name',
        values: ['ether1', '<pppoe-user1>'],
        duration_ms: 4,
      });

    const variables: DashboardVariable[] = [
      {
        name: 'if_name',
        type: 'query',
        datasource_uid: 'ext-prom',
        query: 'label_values(theia_interface_rx_bytes_total{device_id="$device_q"}, if_name)',
      },
      {
        name: 'device_q',
        type: 'query',
        datasource_uid: 'bundled-vm',
        query: 'label_values(theia_device_info{vendor="$vendor"}, device_id)',
      },
      { name: 'vendor', type: 'topology', topology_source: 'vendor' },
      { name: 'device', type: 'topology', topology_source: 'device' },
      { name: 'area', type: 'topology', topology_source: 'area' },
      { name: 'map', type: 'topology', topology_source: 'map' },
      { name: 'ds', type: 'datasource', datasource_kind: 'metrics' },
      { name: 'interval', type: 'custom', options: [{ label: '1m', value: '1m' }] },
      { name: 'search', type: 'textbox' },
    ];

    const controller = new AbortController();
    const resolved = await resolveDashboardVariables(
      variables,
      {},
      { devices, areas, savedMaps, datasources },
      timeCtx,
      controller.signal,
    );

    expect(resolved.vendor).toEqual([
      { label: 'cisco', value: 'cisco' },
      { label: 'mikrotik', value: 'mikrotik' },
    ]);
    expect(resolved.device.map((o) => o.value)).toEqual(['d4', 'd2', 'd1', 'd3']);
    expect(resolved.device[1].label).toBe('core-2 (10.0.0.2)');
    expect(resolved.device[3].label).toBe('no-ip');
    expect(resolved.area.map((o) => o.label)).toEqual(['East', 'West']);
    expect(resolved.map.map((o) => o.label)).toEqual(['Access', 'Backbone']);
    expect(resolved.ds.map((o) => o.value)).toEqual(['bundled-vm', 'ext-prom']);
    expect(resolved.interval).toEqual([{ label: '1m', value: '1m' }]);
    expect(resolved.search).toEqual([]);

    // Bundled system+default datasource omits datasource_id; chained vendor seeds device_q query.
    expect(fetchLabelValuesMock).toHaveBeenNthCalledWith(
      1,
      {
        datasource_id: undefined,
        label: 'device_id',
        match: ['theia_device_info{vendor="cisco"}'],
        start: timeCtx.startIso,
        end: timeCtx.endIso,
      },
      { signal: controller.signal },
    );
    // device_q seeded with its first sorted option ('d1') for dependent if_name query.
    expect(fetchLabelValuesMock).toHaveBeenNthCalledWith(
      2,
      {
        datasource_id: 'ds-ext',
        label: 'if_name',
        match: ['theia_interface_rx_bytes_total{device_id="d1"}'],
        start: timeCtx.startIso,
        end: timeCtx.endIso,
      },
      { signal: controller.signal },
    );
    expect(resolved.if_name.map((o) => o.value)).toEqual(['<pppoe-user1>', 'ether1']);
  });

  it('handles query errors and aborted signals gracefully', async () => {
    fetchLabelValuesMock.mockRejectedValueOnce(new Error('timeout'));
    const vars: DashboardVariable[] = [
      { name: 'host', type: 'query', query: 'label_values(hostname)' },
      { name: 'extra', type: 'custom', options: [{ label: 'A', value: 'a' }] },
    ];

    const res = await resolveDashboardVariables(vars, {}, {}, timeCtx);
    expect(res.host).toEqual([]);
    expect(res.extra).toEqual([{ label: 'A', value: 'a' }]);

    const aborted = new AbortController();
    aborted.abort();
    const resAborted = await resolveDashboardVariables(vars, {}, {}, timeCtx, aborted.signal);
    expect(resAborted).toEqual({});
  });

  it('sorts datasource_uid refs first, interpolates $datasource, and seeds empty chained query vars', async () => {
    const datasources = [
      {
        id: 'ds-sys',
        uid: 'bundled-vm',
        name: 'VictoriaMetrics',
        kind: 'metrics',
        is_system: true,
        is_default: true,
      },
      {
        id: 'ds-ext',
        uid: 'ext-prom',
        name: 'External Prom',
        kind: 'metrics',
        is_system: false,
        is_default: false,
      },
    ] as monitoringDatasources.MonitoringDatasource[];

    const vars: DashboardVariable[] = [
      {
        name: 'instance',
        type: 'query',
        datasource_uid: '$datasource',
        query: 'label_values(up{job="$job"}, instance)',
      },
      {
        name: 'job',
        type: 'query',
        datasource_uid: '$datasource',
        query: 'label_values(up, job)',
      },
      {
        name: 'datasource',
        type: 'datasource',
        datasource_kind: 'metrics',
      },
    ];

    expect(topologicalSortVariables(vars).map((v) => v.name)).toEqual([
      'datasource',
      'job',
      'instance',
    ]);

    fetchLabelValuesMock
      .mockResolvedValueOnce({
        datasource_id: 'ds-ext',
        label: 'job',
        values: ['theia-backend'],
        duration_ms: 2,
      })
      .mockResolvedValueOnce({
        datasource_id: 'ds-ext',
        label: 'instance',
        values: ['localhost:8080'],
        duration_ms: 2,
      });

    // Empty strings "" for job & instance must still seed workingValues so instance queries job="theia-backend".
    const resolved = await resolveDashboardVariables(
      vars,
      { datasource: 'ext-prom', job: '', instance: '' },
      { datasources },
      timeCtx,
    );

    expect(fetchLabelValuesMock).toHaveBeenNthCalledWith(
      1,
      expect.objectContaining({ datasource_id: 'ds-ext', label: 'job' }),
      expect.anything(),
    );
    expect(fetchLabelValuesMock).toHaveBeenNthCalledWith(
      2,
      expect.objectContaining({
        datasource_id: 'ds-ext',
        label: 'instance',
        match: ['up{job="theia-backend"}'],
      }),
      expect.anything(),
    );
    expect(resolved.instance).toEqual([{ label: 'localhost:8080', value: 'localhost:8080' }]);
  });

  it('propagates kind="logs" for logs query variables against bundled default VictoriaLogs', async () => {
    const datasources = [
      {
        id: 'ds-vm',
        uid: 'bundled-vm',
        name: 'VictoriaMetrics (Bundled)',
        kind: 'metrics',
        is_system: true,
        is_default: true,
      },
      {
        id: 'ds-vl',
        uid: 'bundled-vl',
        name: 'VictoriaLogs (Bundled)',
        kind: 'logs',
        is_system: true,
        is_default: true,
      },
    ] as monitoringDatasources.MonitoringDatasource[];

    const vars: DashboardVariable[] = [
      {
        name: 'routerboard',
        type: 'query',
        datasource_kind: 'logs',
        datasource_uid: '$DS_LOKI',
        query: 'label_values(hostname)',
      },
      {
        name: 'DS_LOKI',
        type: 'datasource',
        datasource_kind: 'logs',
      },
    ];

    fetchLabelValuesMock.mockResolvedValueOnce({
      datasource_id: 'ds-vl',
      label: 'hostname',
      values: ['edge-rtr-2', 'core-rtr-1'],
      duration_ms: 3,
    });

    const resolved = await resolveDashboardVariables(vars, {}, { datasources }, timeCtx);

    expect(fetchLabelValuesMock).toHaveBeenCalledWith(
      {
        datasource_id: undefined,
        kind: 'logs',
        label: 'hostname',
        match: undefined,
        start: timeCtx.startIso,
        end: timeCtx.endIso,
      },
      { signal: undefined },
    );
    expect(resolved.routerboard).toEqual([
      { label: 'core-rtr-1', value: 'core-rtr-1' },
      { label: 'edge-rtr-2', value: 'edge-rtr-2' },
    ]);
  });

  it('resolves non-system default logs datasource when logs query variable datasource_uid is All', async () => {
    const datasources = [
      {
        id: 'ds-vm-ext',
        uid: 'ext-vm',
        name: 'External VM',
        kind: 'metrics',
        is_system: false,
        is_default: true,
      },
      {
        id: 'ds-loki-ext',
        uid: 'ext-loki',
        name: 'External Loki',
        kind: 'logs',
        is_system: false,
        is_default: true,
      },
    ] as monitoringDatasources.MonitoringDatasource[];

    const vars: DashboardVariable[] = [
      {
        name: 'routerboard',
        type: 'query',
        datasource_kind: 'logs',
        datasource_uid: ALL_VARIABLE_SENTINEL,
        query: 'label_values(hostname)',
      },
    ];

    fetchLabelValuesMock.mockResolvedValueOnce({
      datasource_id: 'ds-loki-ext',
      label: 'hostname',
      values: ['mikrotik-1'],
      duration_ms: 2,
    });

    const resolved = await resolveDashboardVariables(vars, {}, { datasources }, timeCtx);

    expect(fetchLabelValuesMock).toHaveBeenCalledWith(
      expect.objectContaining({
        datasource_id: 'ds-loki-ext',
        kind: 'logs',
        label: 'hostname',
      }),
      expect.anything(),
    );
    expect(resolved.routerboard).toEqual([{ label: 'mikrotik-1', value: 'mikrotik-1' }]);
  });
});

describe('formatLegendTemplate', () => {
  it('substitutes known placeholders, strips unresolved {{outcome}}, and cleans dangling separators', () => {
    expect(formatLegendTemplate('{{if_name}} RX', { if_name: 'ether1' }, 0)).toBe('ether1 RX');

    expect(formatLegendTemplate('{{collector}} - {{outcome}}', { collector: 'snmp' }, 0)).toBe(
      'snmp',
    );

    expect(
      formatLegendTemplate(
        '{{collector}} - {{outcome}} - {{result}}',
        { collector: 'snmp', result: 'ok' },
        0,
      ),
    ).toBe('snmp - ok');

    expect(
      formatLegendTemplate('{{outcome}} / {{collector}} ({{missing}})', { collector: 'icmp' }, 0),
    ).toBe('icmp');

    expect(formatLegendTemplate('{{outcome}} - {{other}}', { device: 'rtr-1' }, 0)).toBe(
      'device=rtr-1',
    );

    expect(formatLegendTemplate(undefined, { __name__: 'up' }, 0)).toBe('up');
    expect(formatLegendTemplate(undefined, {}, 2)).toBe('Series 3');
  });
});
