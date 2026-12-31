/**
 * Unified drill-down contracts, PromQL escaping helpers, and canonical metric templates
 * shared across MonitoringWorkspace, MetricsExplorer, LogExplorer, and topology surfaces.
 */

/** Canonical built-in monitoring dashboard preset UIDs (Milestone 4). */
export const BUILTIN_DASHBOARD_UIDS = {
  DEVICE_OPERATIONS: 'builtin-device-operations',
  DEVICE_LOGS: 'builtin-device-logs',
  THEIA_METRICS: 'builtin-theia-metrics',
  FLEET_OVERVIEW: 'builtin-fleet-overview',
} as const;

export type BuiltinDashboardUid =
  (typeof BUILTIN_DASHBOARD_UIDS)[keyof typeof BUILTIN_DASHBOARD_UIDS];

export type AlertSubTab = 'active' | 'rules' | 'silences' | 'history' | 'channels';

export type MonitoringTab = 'dashboards' | 'metrics' | 'logs' | 'alerts' | 'datasources';

export interface MonitoringAccess {
  metrics: boolean;
  logs: boolean;
  alerts?: boolean;
  manageAlerts?: boolean;
}

export interface MonitoringDrilldownInput {
  tab: 'dashboards' | 'metrics' | 'logs' | 'alerts';
  dashboardUid?: string;
  deviceId?: string;
  deviceIds?: string[];
  hostname?: string;
  ip?: string;
  interfaceName?: string;
  areaId?: string;
  mapId?: string;
  vendor?: string;
  query?: string;
  start?: string;
  end?: string;
  alertSubTab?: AlertSubTab;
  silenceDeviceId?: string;
  silenceRuleId?: string;
  silenceAreaId?: string;
}

export interface MonitoringDrilldownTarget extends MonitoringDrilldownInput {
  requestId: number;
}

export type MetricsTemplateId =
  | 'device_cpu'
  | 'device_memory'
  | 'device_temperature'
  | 'device_voltage'
  | 'interface_rx_traffic'
  | 'interface_tx_traffic'
  | 'interface_fcs_errors'
  | 'interface_link_downs';

export interface MetricsTemplateDefinition {
  id: MetricsTemplateId;
  label: string;
  shortLabel: string;
  scope: 'device' | 'interface';
  metric: string;
  unit: string;
  buildPromQL: (selector: string) => string;
}

/** Escapes a label value for use inside a PromQL double-quoted string literal. */
export function escapePromQLLabelValue(value: string): string {
  return value
    .replace(/\\/g, '\\\\')
    .replace(/"/g, '\\"')
    .replace(/\n/g, '\\n')
    .replace(/\r/g, '\\r')
    .replace(/\t/g, '\\t');
}

/** Escapes RE2/RegExp metacharacters so a string matches literally in regex filters. */
export function escapeRegexLiteral(value: string): string {
  return value.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
}

/**
 * Escapes RE2 metacharacters and then PromQL double-quoted string escapes.
 * Safe for MikroTik dynamic interface names such as `<pppoe-user>` or `ether1 (wan)`.
 */
export function escapePromQLRegex(value: string): string {
  return escapePromQLLabelValue(escapeRegexLiteral(value));
}

export type ScopedSelectorInput = Pick<
  MonitoringDrilldownInput,
  'deviceId' | 'deviceIds' | 'interfaceName' | 'vendor'
>;

/** Builds a PromQL label selector (`{...}` or `""`) from a drill-down scope target. */
export function buildScopedSelector(target: ScopedSelectorInput, extraMatchers?: string[]): string {
  const matchers: string[] = [];

  const uniqueDeviceIds = Array.from(
    new Set((target.deviceIds ?? []).map((id) => id.trim()).filter((id) => id.length > 0)),
  );

  let hasDeviceMatcher = false;
  if (uniqueDeviceIds.length === 1) {
    matchers.push(`device_id="${escapePromQLLabelValue(uniqueDeviceIds[0])}"`);
    hasDeviceMatcher = true;
  } else if (uniqueDeviceIds.length > 1) {
    const joined = uniqueDeviceIds.map(escapePromQLRegex).join('|');
    matchers.push(`device_id=~"${joined}"`);
    hasDeviceMatcher = true;
  } else if (target.deviceId?.trim()) {
    matchers.push(`device_id="${escapePromQLLabelValue(target.deviceId.trim())}"`);
    hasDeviceMatcher = true;
  }

  if (target.interfaceName?.trim()) {
    matchers.push(`if_name="${escapePromQLLabelValue(target.interfaceName.trim())}"`);
  }

  if (!hasDeviceMatcher && target.vendor?.trim()) {
    matchers.push(`vendor="${escapePromQLLabelValue(target.vendor.trim())}"`);
  }

  if (extraMatchers) {
    for (const matcher of extraMatchers) {
      const trimmed = matcher.trim();
      if (trimmed.length > 0) {
        matchers.push(trimmed);
      }
    }
  }

  return matchers.length > 0 ? `{${matchers.join(',')}}` : '';
}

/** Canonical Theia device and interface PromQL quick-select templates. */
export const METRICS_TEMPLATES: readonly MetricsTemplateDefinition[] = [
  {
    id: 'device_cpu',
    label: 'Device CPU',
    shortLabel: 'CPU',
    scope: 'device',
    metric: 'theia_device_cpu_utilization_percent',
    unit: '%',
    buildPromQL: (selector) => `theia_device_cpu_utilization_percent${selector}`,
  },
  {
    id: 'device_memory',
    label: 'Device Memory',
    shortLabel: 'Memory',
    scope: 'device',
    metric: 'theia_device_memory_utilization_percent',
    unit: '%',
    buildPromQL: (selector) => `theia_device_memory_utilization_percent${selector}`,
  },
  {
    id: 'device_temperature',
    label: 'Device Temperature',
    shortLabel: 'Temp',
    scope: 'device',
    metric: 'theia_device_temperature_celsius',
    unit: '°C',
    buildPromQL: (selector) => `theia_device_temperature_celsius${selector}`,
  },
  {
    id: 'device_voltage',
    label: 'Device Voltage',
    shortLabel: 'Voltage',
    scope: 'device',
    metric: 'theia_device_voltage_volts',
    unit: 'V',
    buildPromQL: (selector) => `theia_device_voltage_volts${selector}`,
  },
  {
    id: 'interface_rx_traffic',
    label: 'Interface Rx Traffic',
    shortLabel: 'Rx bps',
    scope: 'interface',
    metric: 'theia_interface_rx_bytes_total',
    unit: 'bps',
    buildPromQL: (selector) => `rate(theia_interface_rx_bytes_total${selector}[5m]) * 8`,
  },
  {
    id: 'interface_tx_traffic',
    label: 'Interface Tx Traffic',
    shortLabel: 'Tx bps',
    scope: 'interface',
    metric: 'theia_interface_tx_bytes_total',
    unit: 'bps',
    buildPromQL: (selector) => `rate(theia_interface_tx_bytes_total${selector}[5m]) * 8`,
  },
  {
    id: 'interface_fcs_errors',
    label: 'Interface FCS Errors',
    shortLabel: 'FCS Err',
    scope: 'interface',
    metric: 'theia_interface_rx_fcs_errors_total',
    unit: 'err/s',
    buildPromQL: (selector) => `rate(theia_interface_rx_fcs_errors_total${selector}[5m])`,
  },
  {
    id: 'interface_link_downs',
    label: 'Interface Link Downs',
    shortLabel: 'Link Downs',
    scope: 'interface',
    metric: 'theia_interface_link_downs_total',
    unit: 'count',
    buildPromQL: (selector) => `increase(theia_interface_link_downs_total${selector}[1h])`,
  },
] as const;

const METRICS_TEMPLATE_MAP = new Map<MetricsTemplateId, MetricsTemplateDefinition>(
  METRICS_TEMPLATES.map((tpl) => [tpl.id, tpl]),
);

/**
 * Builds a canonical PromQL query for a drill-down target and optional template preset.
 * An explicit `target.query` wins verbatim when no `templateId` override is supplied.
 */
export function buildDeviceMetricsPromQL(
  target: Pick<
    MonitoringDrilldownInput,
    'deviceId' | 'deviceIds' | 'interfaceName' | 'vendor' | 'query'
  >,
  templateId?: MetricsTemplateId,
): string {
  if (!templateId && target.query?.trim()) {
    return target.query.trim();
  }

  const resolvedId: MetricsTemplateId =
    templateId ?? (target.interfaceName?.trim() ? 'interface_rx_traffic' : 'device_cpu');
  const template = METRICS_TEMPLATE_MAP.get(resolvedId) ?? METRICS_TEMPLATES[0];

  // Device-level metrics do not carry an if_name label; strip interfaceName when switching to them.
  const selectorInput: ScopedSelectorInput =
    template.scope === 'device' ? { ...target, interfaceName: undefined } : target;
  const selector = buildScopedSelector(selectorInput);
  return template.buildPromQL(selector);
}
