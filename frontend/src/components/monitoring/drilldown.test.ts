/**
 * Unit tests for Monitoring drill-down escaping helpers, selector builders,
 * and all 8 canonical PromQL metric templates.
 */
import { describe, expect, it } from 'vitest';
import {
  buildDeviceMetricsPromQL,
  buildScopedSelector,
  escapePromQLLabelValue,
  escapePromQLRegex,
  escapeRegexLiteral,
  METRICS_TEMPLATES,
} from './drilldown';

describe('monitoring drilldown helpers', () => {
  describe('escaping helpers', () => {
    it('escapes PromQL double-quoted label values', () => {
      expect(escapePromQLLabelValue('core-rtr-1')).toBe('core-rtr-1');
      expect(escapePromQLLabelValue('a\\b"c\nd\re\tf')).toBe('a\\\\b\\"c\\nd\\re\\tf');
    });

    it('escapes regex metacharacters including MikroTik interface names', () => {
      expect(escapeRegexLiteral('<pppoe-user1>')).toBe('<pppoe-user1>');
      expect(escapeRegexLiteral('ether1 (wan)')).toBe('ether1 \\(wan\\)');
      const specialChars = ['a.*+?^$', '{}()|[]\\b'].join('');
      expect(escapeRegexLiteral(specialChars)).toBe(
        'a\\.\\*\\+\\?\\^\\$\\{\\}\\(\\)\\|\\[\\]\\\\b',
      );
    });

    it('double-escapes regex metacharacters safely for PromQL regex matchers', () => {
      expect(escapePromQLRegex('<pppoe-user1>')).toBe('<pppoe-user1>');
      expect(escapePromQLRegex('ether1 (wan)')).toBe('ether1 \\\\(wan\\\\)');
      expect(escapePromQLRegex('pppoe-1.2+a\\b"c\n')).toBe('pppoe-1\\\\.2\\\\+a\\\\\\\\b\\"c\\n');
    });
  });

  describe('buildScopedSelector', () => {
    it('returns empty string when target has no scope', () => {
      expect(buildScopedSelector({})).toBe('');
      expect(buildScopedSelector({ deviceId: '   ', deviceIds: ['', '  '] })).toBe('');
    });

    it('builds exact device_id matcher for single deviceId or deduplicated single deviceIds entry', () => {
      expect(buildScopedSelector({ deviceId: ' dev-1 ' })).toBe('{device_id="dev-1"}');
      expect(buildScopedSelector({ deviceIds: ['dev-1', ' dev-1 ', ''] })).toBe(
        '{device_id="dev-1"}',
      );
    });

    it('builds regex device_id matcher for multiple unique deviceIds and prefers deviceIds over deviceId', () => {
      expect(
        buildScopedSelector({
          deviceId: 'fallback-id',
          deviceIds: ['dev-1', 'dev-2(a)', 'dev-1'],
        }),
      ).toBe('{device_id=~"dev-1|dev-2\\\\(a\\\\)"}');
    });

    it('includes interfaceName and omits vendor when device scope is present', () => {
      expect(
        buildScopedSelector({
          deviceId: 'dev-1',
          interfaceName: '<pppoe-user1>',
          vendor: 'mikrotik',
        }),
      ).toBe('{device_id="dev-1",if_name="<pppoe-user1>"}');

      expect(
        buildScopedSelector({
          interfaceName: 'ether1 (wan)',
          vendor: 'mikrotik',
        }),
      ).toBe('{if_name="ether1 (wan)",vendor="mikrotik"}');
    });

    it('appends non-empty extraMatchers', () => {
      expect(buildScopedSelector({ vendor: 'mikrotik' }, ['  ', 'oper_status="up"'])).toBe(
        '{vendor="mikrotik",oper_status="up"}',
      );
    });
  });

  describe('buildDeviceMetricsPromQL', () => {
    it('defines and builds all 8 canonical metric templates correctly', () => {
      expect(METRICS_TEMPLATES).toHaveLength(8);

      const expectedByTemplate: Record<string, string> = {
        device_cpu: 'theia_device_cpu_utilization_percent{device_id="dev-1"}',
        device_memory: 'theia_device_memory_utilization_percent{device_id="dev-1"}',
        device_temperature: 'theia_device_temperature_celsius{device_id="dev-1"}',
        device_voltage: 'theia_device_voltage_volts{device_id="dev-1"}',
        interface_rx_traffic:
          'rate(theia_interface_rx_bytes_total{device_id="dev-1",if_name="ether1 (wan)"}[5m]) * 8',
        interface_tx_traffic:
          'rate(theia_interface_tx_bytes_total{device_id="dev-1",if_name="ether1 (wan)"}[5m]) * 8',
        interface_fcs_errors:
          'rate(theia_interface_rx_fcs_errors_total{device_id="dev-1",if_name="ether1 (wan)"}[5m])',
        interface_link_downs:
          'increase(theia_interface_link_downs_total{device_id="dev-1",if_name="ether1 (wan)"}[1h])',
      };

      for (const tpl of METRICS_TEMPLATES) {
        const expr = buildDeviceMetricsPromQL(
          { deviceId: 'dev-1', interfaceName: 'ether1 (wan)' },
          tpl.id,
        );
        expect(expr).toBe(expectedByTemplate[tpl.id]);
      }
    });

    it('preserves explicit query when templateId is omitted, and lets templateId override it', () => {
      const explicit = 'avg(theia_device_cpu_utilization_percent{vendor="mikrotik"})';
      expect(buildDeviceMetricsPromQL({ deviceId: 'dev-1', query: `  ${explicit}  ` })).toBe(
        explicit,
      );

      expect(
        buildDeviceMetricsPromQL({ deviceId: 'dev-1', query: explicit }, 'device_memory'),
      ).toBe('theia_device_memory_utilization_percent{device_id="dev-1"}');
    });

    it('defaults to interface_rx_traffic when interfaceName is set and device_cpu otherwise', () => {
      expect(buildDeviceMetricsPromQL({ deviceId: 'dev-1', interfaceName: '<pppoe-user1>' })).toBe(
        'rate(theia_interface_rx_bytes_total{device_id="dev-1",if_name="<pppoe-user1>"}[5m]) * 8',
      );
      expect(buildDeviceMetricsPromQL({ deviceId: 'dev-1' })).toBe(
        'theia_device_cpu_utilization_percent{device_id="dev-1"}',
      );
      expect(buildDeviceMetricsPromQL({})).toBe('theia_device_cpu_utilization_percent');
    });
  });
});
