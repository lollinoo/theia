/**
 * Defines canvas context menus behavior for the topology canvas.
 * Documents how canonical topology data is projected into the interactive view layer.
 */
import { type Dispatch, memo, type SetStateAction, useCallback } from 'react';

import type { Device } from '../../types/api';
import { ContextMenu } from '../ContextMenu';
import type { LinkEdgeType } from '../LinkEdge';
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
}: CanvasContextMenusProps) {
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
          const sd = ml ? devices.find((d) => d.id === ml.source_device_id) : undefined;
          const gUrl = grafanaUrl(sd);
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
