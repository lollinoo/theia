/**
 * Defines device row behavior for the operations dashboard.
 * Keeps table, backup, and device-management responsibilities isolated by module.
 */
import { memo, useCallback } from 'react';
import type { ResolvedTheme } from '../../contexts/ThemeContext';
import { adaptAreaColor } from '../../contexts/ThemeContext';
import type { Area, Device } from '../../types/api';
import { MaterialIcon } from '../MaterialIcon';
import {
  BUILTIN_DASHBOARD_UIDS,
  type MonitoringAccess,
  type MonitoringDrilldownInput,
} from '../monitoring/drilldown';
import { AreaTag, StatusBadge } from '../ui';
import type { RuntimeDeviceRow } from './runtimeDeviceRows';

export interface DeviceRowProps {
  row: RuntimeDeviceRow;
  areaMap: Map<string, Area>;
  resolvedTheme: ResolvedTheme;
  onSSHCredentials: (device: Device) => void;
  onBackup: (device: Device) => void;
  onBackupHistory: (device: Device) => void;
  onViewConfig: (device: Device) => void;
  onDeletePermanently?: (device: Device) => void;
  onOpenMonitoring?: (target: MonitoringDrilldownInput) => void;
  monitoringAccess?: MonitoringAccess;
}

function areDeviceRowPropsEqual(prev: DeviceRowProps, next: DeviceRowProps): boolean {
  if (prev.row !== next.row) {
    if (
      prev.row.id !== next.row.id ||
      prev.row.deviceType !== next.row.deviceType ||
      prev.row.device !== next.row.device ||
      prev.row.displayName !== next.row.displayName ||
      prev.row.sysName !== next.row.sysName ||
      prev.row.ip !== next.row.ip ||
      prev.row.vendor !== next.row.vendor ||
      prev.row.modelLabel !== next.row.modelLabel ||
      prev.row.osVersion !== next.row.osVersion ||
      prev.row.uptimeLabel !== next.row.uptimeLabel ||
      prev.row.statusState.dotStatus !== next.row.statusState.dotStatus ||
      prev.row.statusState.label !== next.row.statusState.label ||
      prev.row.areaIds.length !== next.row.areaIds.length ||
      prev.row.areaIds.some((id, idx) => id !== next.row.areaIds[idx])
    ) {
      return false;
    }
  }
  return (
    prev.resolvedTheme === next.resolvedTheme &&
    prev.areaMap === next.areaMap &&
    prev.onSSHCredentials === next.onSSHCredentials &&
    prev.onBackup === next.onBackup &&
    prev.onBackupHistory === next.onBackupHistory &&
    prev.onViewConfig === next.onViewConfig &&
    prev.onDeletePermanently === next.onDeletePermanently &&
    prev.onOpenMonitoring === next.onOpenMonitoring &&
    prev.monitoringAccess?.metrics === next.monitoringAccess?.metrics &&
    prev.monitoringAccess?.logs === next.monitoringAccess?.logs
  );
}

/** Renders the DeviceRow component within the operations dashboard. */
export const DeviceRow = memo(function DeviceRow({
  row,
  areaMap,
  resolvedTheme,
  onSSHCredentials,
  onBackup,
  onBackupHistory,
  onViewConfig,
  onDeletePermanently,
  onOpenMonitoring,
  monitoringAccess,
}: DeviceRowProps) {
  const deviceAreas = row.areaIds.map((id) => areaMap.get(id)).filter((a): a is Area => !!a);

  const handleSSHCredentials = useCallback(() => {
    onSSHCredentials(row.device);
  }, [onSSHCredentials, row.device]);

  const handleBackup = useCallback(() => {
    onBackup(row.device);
  }, [onBackup, row.device]);

  const handleBackupHistory = useCallback(() => {
    onBackupHistory(row.device);
  }, [onBackupHistory, row.device]);

  const handleViewConfig = useCallback(() => {
    onViewConfig(row.device);
  }, [onViewConfig, row.device]);

  const handleDeletePermanently = useCallback(() => {
    onDeletePermanently?.(row.device);
  }, [onDeletePermanently, row.device]);

  const handleOpenDashboard = useCallback(() => {
    onOpenMonitoring?.({
      tab: 'dashboards',
      dashboardUid: BUILTIN_DASHBOARD_UIDS.DEVICE_OPERATIONS,
      deviceId: row.device.id,
      hostname: row.device.hostname,
      ip: row.device.ip,
      vendor: row.device.vendor,
    });
  }, [onOpenMonitoring, row.device]);

  const handleViewMetrics = useCallback(() => {
    onOpenMonitoring?.({
      tab: 'metrics',
      deviceId: row.device.id,
      hostname: row.device.hostname,
      ip: row.device.ip,
      vendor: row.device.vendor,
    });
  }, [onOpenMonitoring, row.device]);

  const handleViewLogs = useCallback(() => {
    onOpenMonitoring?.({
      tab: 'logs',
      deviceId: row.device.id,
      hostname: row.device.hostname,
      ip: row.device.ip,
      vendor: row.device.vendor,
    });
  }, [onOpenMonitoring, row.device]);

  return (
    <tr className="border-b border-outline/70 last:border-b-0 [&:nth-child(even)]:bg-surface-container/45 hover:bg-surface-container-high/65 transition-colors duration-150">
      {/* Name */}
      <td className="px-3 py-2.5">
        <div className="font-medium text-on-bg">{row.displayName}</div>
        {row.sysName && row.sysName !== row.displayName && (
          <div className="mt-0.5 font-mono text-[11px] text-on-bg-secondary">{row.sysName}</div>
        )}
      </td>
      {/* IP Address -- monospace tabular */}
      <td className="px-3 py-2.5 font-mono text-[11px] font-semibold theia-tabular text-on-bg whitespace-nowrap">
        {row.ip}
      </td>
      {/* Status -- color-blind-safe geometric glyph + operational label */}
      <td className="px-3 py-2.5">
        <StatusBadge status={row.statusState.dotStatus} label={row.statusState.label} />
      </td>
      {/* Area -- territory marker + name */}
      <td className="px-3 py-2.5">
        {deviceAreas.length > 0 ? (
          <div className="flex flex-wrap items-center gap-1.5">
            {deviceAreas.map((area) => (
              <AreaTag
                key={area.id}
                name={area.name}
                color={adaptAreaColor(area.color, resolvedTheme)}
              />
            ))}
          </div>
        ) : (
          <span className="text-[11px] text-on-bg-muted">{'\u2014'}</span>
        )}
      </td>
      {/* Vendor */}
      <td className="px-3 py-2.5 text-[11px] capitalize text-on-bg-secondary">
        {row.vendor || '\u2014'}
      </td>
      {/* Model */}
      <td className="px-3 py-2.5 font-mono text-[11px] text-on-bg-secondary">
        {row.modelLabel
          ? row.modelLabel.length > 30
            ? `${row.modelLabel.slice(0, 29)}\u2026`
            : row.modelLabel
          : '\u2014'}
      </td>
      {/* OS Version */}
      <td className="px-3 py-2.5 font-mono text-[11px] theia-tabular text-on-bg-secondary whitespace-nowrap">
        {row.osVersion || '\u2014'}
      </td>
      {/* Uptime */}
      <td className="px-3 py-2.5 font-mono text-[11px] theia-tabular text-on-bg-secondary whitespace-nowrap">
        {row.uptimeLabel || '\u2014'}
      </td>
      {/* Actions -- icon buttons per D-08; virtual nodes have no SSH/backup */}
      <td className="px-3 py-2.5">
        <div className="flex items-center justify-end gap-0.5">
          {row.deviceType !== 'virtual' && (
            <>
              <IconAction icon="terminal" title="SSH Credentials" onClick={handleSSHCredentials} />
              <IconAction icon="backup" title="Backup Now" onClick={handleBackup} />
              <IconAction icon="history" title="Backup History" onClick={handleBackupHistory} />
              <IconAction icon="description" title="View Config" onClick={handleViewConfig} />
              {onOpenMonitoring && (monitoringAccess?.metrics ?? true) && (
                <>
                  <IconAction
                    icon="grid_4x4"
                    title="Open Dashboard"
                    onClick={handleOpenDashboard}
                  />
                  <IconAction icon="speed" title="View Metrics" onClick={handleViewMetrics} />
                </>
              )}
              {onOpenMonitoring && (monitoringAccess?.logs ?? true) && (
                <IconAction icon="description" title="View Logs" onClick={handleViewLogs} />
              )}
            </>
          )}
          {onDeletePermanently && (
            <IconAction
              icon="delete"
              title="Delete permanently"
              onClick={handleDeletePermanently}
              danger
            />
          )}
        </div>
      </td>
    </tr>
  );
}, areDeviceRowPropsEqual);

function IconAction({
  icon,
  title,
  onClick,
  disabled,
  danger,
}: {
  icon: string;
  title: string;
  onClick: () => void;
  disabled?: boolean;
  danger?: boolean;
}) {
  return (
    <button
      type="button"
      onClick={(e) => {
        e.stopPropagation();
        if (!disabled) onClick();
      }}
      title={title}
      aria-label={title}
      disabled={disabled}
      className={`p-1.5 rounded-md transition-colors ${
        disabled
          ? 'text-on-bg-muted cursor-not-allowed opacity-40'
          : danger
            ? 'text-status-down hover:bg-status-down/10'
            : 'text-on-bg-secondary hover:text-on-bg hover:bg-surface-high'
      }`}
    >
      <MaterialIcon name={icon} size={16} />
    </button>
  );
}
