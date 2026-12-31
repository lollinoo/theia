/**
 * Unit tests for pure PromQL Visual Builder serialization, round-trip parsing,
 * safe fallback on complex expressions, formatting, query plan explanation, and metric grouping.
 */
import { describe, expect, it } from 'vitest';
import { METRICS_TEMPLATES } from './drilldown';
import {
  buildPromQLFromState,
  explainQueryPlan,
  formatPromQL,
  groupMetricNames,
  type PromQLBuilderState,
  parsePromQLToBuilderState,
} from './promqlBuilder';

describe('promqlBuilder helpers', () => {
  describe('buildPromQLFromState', () => {
    it('returns empty string for blank metric names', () => {
      expect(
        buildPromQLFromState({
          metric: '   ',
          filters: [{ id: '1', label: 'hostname', op: '=', value: 'core-1' }],
          rateFn: 'rate',
          rateWindow: '5m',
          aggregation: 'avg',
          groupBy: ['hostname'],
        }),
      ).toBe('');
    });

    it('serializes filters, range function, aggregation with groupBy, and scale multiplier', () => {
      const state: PromQLBuilderState = {
        metric: 'theia_interface_rx_bytes_total',
        filters: [
          { id: '1', label: 'device_id', op: '=', value: 'dev-1' },
          { id: '2', label: 'if_name', op: '!=', value: 'ether1 "backup"' },
          { id: '3', label: 'hostname', op: '=~', value: 'core-.*' },
          { id: '4', label: 'vendor', op: '!~', value: 'cisco|juniper' },
          { id: '5', label: '   ', op: '=', value: 'ignored' },
          { id: '6', label: 'empty_val', op: '=', value: '' },
        ],
        rateFn: 'rate',
        rateWindow: '5m',
        aggregation: 'sum',
        groupBy: ['hostname', '  ', 'if_name'],
        scaleMultiplier: 8,
      };

      expect(buildPromQLFromState(state)).toBe(
        'sum by (hostname, if_name)(rate(theia_interface_rx_bytes_total{device_id="dev-1",if_name!="ether1 \\"backup\\"",hostname=~"core-.*",vendor!~"cisco|juniper"}[5m])) * 8',
      );
    });

    it('omits scale multiplier when undefined, NaN, or 1', () => {
      const base: PromQLBuilderState = {
        metric: 'theia_device_up',
        filters: [],
        rateFn: 'none',
        rateWindow: '5m',
        aggregation: 'none',
        groupBy: [],
      };
      expect(buildPromQLFromState({ ...base, scaleMultiplier: 1 })).toBe('theia_device_up');
      expect(buildPromQLFromState({ ...base, scaleMultiplier: Number.NaN })).toBe(
        'theia_device_up',
      );
    });
  });

  describe('parsePromQLToBuilderState', () => {
    it('round-trips builder-generated expressions and MikroTik escaped values', () => {
      const state: PromQLBuilderState = {
        metric: 'theia_interface_rx_bytes_total',
        filters: [
          { id: 'f-1', label: 'if_name', op: '=', value: '<pppoe-user1>' },
          { id: 'f-2', label: 'desc', op: '=~', value: 'ether1 \\ (wan) "main"\n' },
        ],
        rateFn: 'irate',
        rateWindow: '15m',
        aggregation: 'max',
        groupBy: ['hostname', 'if_name'],
        scaleMultiplier: 8,
      };

      const compiled = buildPromQLFromState(state);
      const parsed = parsePromQLToBuilderState(compiled);

      expect(parsed).toEqual(state);
      expect(buildPromQLFromState(parsed!)).toBe(compiled);
    });

    it('parses trailing by (...) aggregation syntax and all 8 canonical templates', () => {
      expect(
        parsePromQLToBuilderState('avg(rate(theia_interface_tx_bytes_total[1h])) by (hostname)'),
      ).toEqual({
        metric: 'theia_interface_tx_bytes_total',
        filters: [],
        rateFn: 'rate',
        rateWindow: '1h',
        aggregation: 'avg',
        groupBy: ['hostname'],
      });

      for (const tpl of METRICS_TEMPLATES) {
        const expr = tpl.buildPromQL('{device_id="dev-1"}');
        const parsed = parsePromQLToBuilderState(expr);
        expect(parsed).not.toBeNull();
        expect(parsed?.metric).toBe(tpl.metric);
      }
    });

    it('returns null without throwing on complex binary, subquery, or malformed expressions', () => {
      const unparseable = [
        '',
        '   ',
        'theia_device_cpu_utilization_percent / theia_device_memory_utilization_percent',
        'rate(theia_interface_rx_bytes_total[5m]) + rate(theia_interface_tx_bytes_total[5m])',
        'max_over_time(rate(theia_interface_rx_bytes_total[5m])[1h:1m])',
        'histogram_quantile(0.95, sum(rate(http_bucket[5m])) by (le))',
        'rate(theia_interface_rx_bytes_total[2m])',
        'theia_device_cpu_utilization_percent{hostname="unterminated}',
        'theia_device_cpu_utilization_percent{hostname="ok"} offset 5m',
        'sum by (a) (theia_device_up) by (b)',
        'sum by (bad-label) (theia_device_up)',
        '123invalid_metric',
      ];

      for (const expr of unparseable) {
        expect(() => parsePromQLToBuilderState(expr)).not.toThrow();
        expect(parsePromQLToBuilderState(expr)).toBeNull();
      }
    });
  });

  describe('formatPromQL', () => {
    it('returns empty string for blank input and normalizes builder-parseable queries', () => {
      expect(formatPromQL('   ')).toBe('');
      expect(
        formatPromQL(
          '  sum   by( hostname , if_name )(  rate( theia_interface_rx_bytes_total { device_id = "d1" , if_name = "ether1" } [5m] ) )*8 ',
        ),
      ).toBe(
        'sum by (hostname, if_name)(rate(theia_interface_rx_bytes_total{device_id="d1",if_name="ether1"}[5m])) * 8',
      );
    });

    it('collapses outer whitespace on complex expressions while preserving quoted string literals verbatim', () => {
      expect(
        formatPromQL(
          '  rate( foo_bytes { note = "a \\"b\\"  c" } [5m] )   +   rate( bar_bytes [5m] )  ',
        ),
      ).toBe('rate(foo_bytes {note = "a \\"b\\"  c"} [5m]) + rate(bar_bytes [5m])');

      expect(
        formatPromQL(
          '  rate( theia_interface_rx_bytes_total { if_name = "ether1   (wan)" , note = "a { b }" } [5m] )  +  (  1  )  ',
        ),
      ).toBe(
        'rate(theia_interface_rx_bytes_total {if_name = "ether1   (wan)", note = "a { b }"} [5m]) + (1)',
      );
    });
  });

  describe('explainQueryPlan', () => {
    it('explains instant and range execution plans accurately', () => {
      expect(explainQueryPlan({ queryType: 'instant' })).toBe('Instant vector evaluation at now');
      expect(explainQueryPlan({ queryType: 'instant', time: ' 2026-12-31T00:00:00Z ' })).toBe(
        'Instant vector evaluation at 2026-12-31T00:00:00Z',
      );

      expect(
        explainQueryPlan({
          queryType: 'range',
          rangeMs: 3600_000,
          step: '30s',
          maxDataPoints: 600,
        }),
      ).toBe('Range query over 1h • step 30s • max 600 pts');

      expect(
        explainQueryPlan({
          queryType: 'range',
          rangeMs: 7 * 86400_000,
          step: 'auto',
          maxDataPoints: 5000,
        }),
      ).toBe('Range query over 7d • auto step (~10m) • max 2000 pts');

      expect(
        explainQueryPlan({
          queryType: 'range',
          step: 'auto',
          maxDataPoints: 2,
        }),
      ).toBe('Range query over 1h • auto step (~10m) • max 10 pts');
    });
  });

  describe('groupMetricNames', () => {
    it('deduplicates, sorts, groups into canonical buckets, and drops empty groups', () => {
      const grouped = groupMetricNames([
        '  theia_remote_write_queue_depth ',
        'up',
        'theia_interface_rx_bytes_total',
        'theia_device_cpu_utilization_percent',
        'theia_device_cpu_utilization_percent',
        'process_cpu_seconds_total',
        'theia_interface_link_downs_total',
        '',
      ]);

      expect(grouped).toEqual([
        { group: 'Theia Device', names: ['theia_device_cpu_utilization_percent'] },
        {
          group: 'Theia Interface',
          names: ['theia_interface_link_downs_total', 'theia_interface_rx_bytes_total'],
        },
        { group: 'Theia Runtime', names: ['theia_remote_write_queue_depth'] },
        { group: 'Other', names: ['process_cpu_seconds_total', 'up'] },
      ]);

      expect(groupMetricNames(['theia_device_up'])).toEqual([
        { group: 'Theia Device', names: ['theia_device_up'] },
      ]);
    });
  });
});
