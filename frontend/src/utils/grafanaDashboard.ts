/**
 * Provides grafana dashboard utility behavior shared by frontend workflows.
 * Keeps non-UI policy and formatting rules reusable across components.
 */
import type { Device, GrafanaDashboardConfig, GrafanaVariableSource } from '../types/api';

export type { GrafanaDashboardConfig, GrafanaDashboardProfile } from '../types/api';

/** Describes the grafana map context contract used by the shared frontend utility layer. */
export interface GrafanaMapContext {
  mapId: string | null;
  mapName: string;
}

const placeholderPattern = /\{\{\s*(hostname|ip|map_name|map_id)\s*\}\}/g;

/**
 * Validates that a candidate URL uses an explicit http: or https: scheme with a non-empty host.
 * Returns the canonical URL string if valid, or '' otherwise.
 */
export function sanitizeHttpUrl(raw: string): string {
  const trimmed = raw.trim();
  if (!trimmed) {
    return '';
  }
  try {
    const parsed = new URL(trimmed);
    if ((parsed.protocol === 'http:' || parsed.protocol === 'https:') && parsed.hostname) {
      return parsed.toString();
    }
  } catch {
    return '';
  }
  return '';
}

/** Resolves grafana dashboard url for the shared frontend utility layer. */
export function resolveGrafanaDashboardUrl(
  config: GrafanaDashboardConfig | null,
  device: Device | undefined,
  mapContext: GrafanaMapContext,
  globalGrafanaUrl: string,
): string {
  if (!device) return sanitizeHttpUrl(globalGrafanaUrl);
  const override = config?.device_overrides[device.id];
  if (override?.custom_url.trim()) {
    return sanitizeHttpUrl(override.custom_url);
  }

  const profileId = override?.profile_id || config?.default_profile_id || '';
  const profile = config?.profiles.find((candidate) => candidate.id === profileId);
  if (profile) {
    return sanitizeHttpUrl(
      renderGrafanaDashboardTemplate(profile.url_template, device, mapContext),
    );
  }

  return sanitizeHttpUrl(globalGrafanaUrl);
}

/** Renders grafana dashboard template for the shared frontend utility layer. */
export function renderGrafanaDashboardTemplate(
  template: string,
  device: Device,
  mapContext: GrafanaMapContext,
): string {
  return template.replace(placeholderPattern, (_match, token: GrafanaVariableSource) =>
    encodeURIComponent(grafanaPlaceholderValue(token, device, mapContext)),
  );
}

function grafanaPlaceholderValue(
  token: GrafanaVariableSource,
  device: Device,
  mapContext: GrafanaMapContext,
): string {
  switch (token) {
    case 'hostname':
      return resolvedDeviceHostname(device);
    case 'ip':
      return device.ip || device.hostname || device.id;
    case 'map_name':
      return mapContext.mapName || 'Default';
    case 'map_id':
      return mapContext.mapId ?? 'default';
  }
}

function resolvedDeviceHostname(device: Device): string {
  const hostname = device.hostname.trim();
  const sysName = device.sys_name.trim();
  const ip = device.ip.trim();
  if (sysName && (!hostname || hostname === ip)) {
    return sysName;
  }
  return hostname || sysName || ip || device.id;
}
