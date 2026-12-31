/**
 * Defines canvas context menus behavior for the topology canvas.
 * Documents how canonical topology data is projected into the interactive view layer.
 */
import { type Dispatch, memo, type SetStateAction, useCallback } from 'react';

import type { Device } from '../../types/api';
import { ContextMenu } from '../ContextMenu';
import type { LinkEdgeType } from '../LinkEdge';
import {
  BUILTIN_DASHBOARD_UIDS,
  type MonitoringAccess,
  type MonitoringDrilldownInput,
} from '../monitoring/drilldown';
import { buildDeviceContextMenuItems } from './canvasHelpers';
import type { CanvasDeviceMenu, CanvasEdgeMenu, CanvasPanelContent } from './useCanvasMenus';

interface CanvasContextMenusProps {
  deviceMenu: CanvasDeviceMenu | null;
  edgeMenu: CanvasEdgeMenu | null;
  devices: Device[];
  edges: LinkEdgeType[];
  bridgeChecked: boolean;
  bridgeRunning: boolean;
  deviceWinboxState: Record<string, boolean>;
  deviceWinboxErrors?: Record<string, string>;
  launchWinbox: (deviceId: string) => Promise<void>;
  grafanaUrl: (device?: Device) => string;
  setDeviceMenu: Dispatch<SetStateAction<CanvasDeviceMenu | null>>;
  setEdgeMenu: Dispatch<SetStateAction<CanvasEdgeMenu | null>>;
  setPanelContent: Dispatch<SetStateAction<CanvasPanelContent | null>>;
  editMode: boolean;
  resetLinkRoute: (edgeId: string) => void;
  onOpenMonitoring?: (target: MonitoringDrilldownInput) => void;
  monitoringAccess?: MonitoringAccess;
}

/** Renders the CanvasContextMenus component within the topology canvas. */
export const CanvasContextMenus = memo(function CanvasContextMenus({
  deviceMenu,
  edgeMenu,
  devices,
  edges,
  bridgeChecked,
  bridgeRunning,
  deviceWinboxState,
  deviceWinboxErrors,
  launchWinbox,
  grafanaUrl,
  setDeviceMenu,
  setEdgeMenu,
  setPanelContent,
  editMode,
  resetLinkRoute,
  onOpenMonitoring,
  monitoringAccess,
}: CanvasContextMenusProps) {
  const canOpenMetrics = Boolean(onOpenMonitoring && (monitoringAccess?.metrics ?? true));
  const canOpenLogs = Boolean(onOpenMonitoring && (monitoringAccess?.logs ?? true));
  const closeDeviceMenu = useCallback(() => {
    setDeviceMenu(null);
  }, [setDeviceMenu]);

  const closeEdgeMenu = useCallback(() => {
    setEdgeMenu(null);
  }, [setEdgeMenu]);

  return (
    <>
      {deviceMenu &&
        (() => {
          const d = devices.find((dev) => dev.id === deviceMenu.deviceId);
          const gUrl = grafanaUrl(d);
          const isVirtual = d?.device_type === 'virtual';
          const hasWinboxProfile = deviceWinboxState[deviceMenu.deviceId];
          const winboxError = deviceWinboxErrors?.[deviceMenu.deviceId];
          const winboxDisabled = hasWinboxProfile === false;
          const winboxTitle =
            hasWinboxProfile === false
              ? 'No WinBox profile designated'
              : winboxError
                ? `${winboxError} - click to try launch anyway`
                : bridgeChecked && !bridgeRunning
                  ? 'WinBox bridge appears unavailable - click to try launch anyway'
                  : undefined;
          const items = buildDeviceContextMenuItems({
            isVirtual,
            grafanaEnabled: Boolean(gUrl),
            winboxDisabled,
            winboxTitle,
            onOpenWinbox: () => {
              if (d) void launchWinbox(d.id);
              setDeviceMenu(null);
            },
            onOpenDashboard:
              canOpenMetrics && d && onOpenMonitoring
                ? () => {
                    onOpenMonitoring({
                      tab: 'dashboards',
                      dashboardUid: BUILTIN_DASHBOARD_UIDS.DEVICE_OPERATIONS,
                      deviceId: d.id,
                      hostname: d.hostname,
                      ip: d.ip,
                      vendor: d.vendor,
                    });
                    setDeviceMenu(null);
                  }
                : undefined,
            onOpenMetrics:
              canOpenMetrics && d && onOpenMonitoring
                ? () => {
                    onOpenMonitoring({
                      tab: 'metrics',
                      deviceId: d.id,
                      hostname: d.hostname,
                      ip: d.ip,
                      vendor: d.vendor,
                    });
                    setDeviceMenu(null);
                  }
                : undefined,
            onOpenLogs:
              canOpenLogs && d && onOpenMonitoring
                ? () => {
                    onOpenMonitoring({
                      tab: 'logs',
                      deviceId: d.id,
                      hostname: d.hostname,
                      ip: d.ip,
                      vendor: d.vendor,
                    });
                    setDeviceMenu(null);
                  }
                : undefined,
            onOpenGrafana: () => {
              if (gUrl) window.open(gUrl, '_blank', 'noopener,noreferrer');
              setDeviceMenu(null);
            },
            onConfigure: () => {
              if (d) {
                setPanelContent({
                  type: 'deviceConfig',
                  data: { deviceId: d.id },
                });
              }
              setDeviceMenu(null);
            },
          });
          return <ContextMenu position={deviceMenu} onClose={closeDeviceMenu} items={items} />;
        })()}

      {edgeMenu &&
        (() => {
          const me = edges.find((e) => e.id === edgeMenu.edgeID);
          const ml = me?.data?.link;
          const sourceDevice = ml ? devices.find((d) => d.id === ml.source_device_id) : undefined;
          const targetDevice = ml ? devices.find((d) => d.id === ml.target_device_id) : undefined;
          const sourceIsVirtual = sourceDevice?.device_type === 'virtual';
          const targetIsVirtual = targetDevice?.device_type === 'virtual';
          const drilldownDevice = !sourceIsVirtual
            ? sourceDevice
            : !targetIsVirtual
              ? targetDevice
              : undefined;
          const drilldownDeviceId = !sourceIsVirtual
            ? ml?.source_device_id
            : !targetIsVirtual
              ? ml?.target_device_id
              : undefined;
          const drilldownInterfaceName = !sourceIsVirtual
            ? ml?.source_if_name || undefined
            : ml?.target_if_name || undefined;
          const gUrl = grafanaUrl(drilldownDevice ?? sourceDevice);
          return (
            <ContextMenu
              position={edgeMenu}
              onClose={closeEdgeMenu}
              items={[
                {
                  label: 'Per-Interface Stats',
                  icon: 'devices',
                  onClick: () => {
                    if (ml) {
                      setPanelContent({
                        type: 'interfaceStats',
                        data: { linkId: ml.id },
                      });
                    }
                    setEdgeMenu(null);
                  },
                },
                ...(ml && drilldownDevice && drilldownDeviceId && onOpenMonitoring && canOpenMetrics
                  ? [
                      {
                        label: 'Open Dashboard',
                        icon: 'grid_4x4',
                        onClick: () => {
                          onOpenMonitoring({
                            tab: 'dashboards',
                            dashboardUid: BUILTIN_DASHBOARD_UIDS.DEVICE_OPERATIONS,
                            deviceId: drilldownDeviceId,
                            hostname: drilldownDevice.hostname,
                            ip: drilldownDevice.ip,
                            vendor: drilldownDevice.vendor,
                            interfaceName: drilldownInterfaceName,
                          });
                          setEdgeMenu(null);
                        },
                      },
                      {
                        label: 'View Metrics',
                        icon: 'speed',
                        onClick: () => {
                          onOpenMonitoring({
                            tab: 'metrics',
                            deviceId: drilldownDeviceId,
                            hostname: drilldownDevice.hostname,
                            ip: drilldownDevice.ip,
                            vendor: drilldownDevice.vendor,
                            interfaceName: drilldownInterfaceName,
                          });
                          setEdgeMenu(null);
                        },
                      },
                    ]
                  : []),
                ...(ml && drilldownDevice && drilldownDeviceId && onOpenMonitoring && canOpenLogs
                  ? [
                      {
                        label: 'View Logs',
                        icon: 'description',
                        onClick: () => {
                          onOpenMonitoring({
                            tab: 'logs',
                            deviceId: drilldownDeviceId,
                            hostname: drilldownDevice.hostname,
                            ip: drilldownDevice.ip,
                            vendor: drilldownDevice.vendor,
                            interfaceName: drilldownInterfaceName,
                          });
                          setEdgeMenu(null);
                        },
                      },
                    ]
                  : []),
                {
                  label: gUrl ? 'Open in Grafana' : 'Open in Grafana (not configured)',
                  icon: 'hub',
                  onClick: () => {
                    if (gUrl) window.open(gUrl, '_blank', 'noopener,noreferrer');
                    setEdgeMenu(null);
                  },
                },
                {
                  label: 'View Details',
                  icon: 'search',
                  onClick: () => {
                    const el = edges.find((e) => e.id === edgeMenu.edgeID)?.data?.link;
                    if (el) {
                      setPanelContent({
                        type: 'link-details',
                        data: { link: el },
                      });
                    }
                    setEdgeMenu(null);
                  },
                },
                ...(editMode && me?.data?.route !== undefined
                  ? [
                      {
                        label: 'Reset automatic route',
                        separator: true,
                        onClick: () => {
                          resetLinkRoute(me.id);
                        },
                      },
                    ]
                  : []),
              ]}
            />
          );
        })()}
    </>
  );
});
