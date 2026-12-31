/**
 * Defines map summary card behavior for the topology hub.
 * Uses full-row tint selection (no one-sided stripe bar) and tabular numeric counters.
 */
import { type MouseEvent, memo } from 'react';
import type { CanvasMap } from '../../types/api';
import { MaterialIcon } from '../MaterialIcon';
import {
  BUILTIN_DASHBOARD_UIDS,
  type MonitoringAccess,
  type MonitoringDrilldownInput,
} from '../monitoring/drilldown';
import { Badge } from '../ui';

/** Defines the props contract for MapSummaryCard within the topology hub. */
export interface MapSummaryCardProps {
  map: CanvasMap;
  selected: boolean;
  onSelect: (map: CanvasMap) => void;
  onOpen: (map: CanvasMap) => void;
  onRename?: (map: CanvasMap) => void;
  onDuplicate: (map: CanvasMap) => void;
  onDelete: (map: CanvasMap) => void;
  onSetPrimary?: (map: CanvasMap) => void;
  onOpenMonitoring?: (target: MonitoringDrilldownInput) => void;
  monitoringAccess?: MonitoringAccess;
}

/** Renders the MapSummaryCard component within the topology hub. */
export const MapSummaryCard = memo(function MapSummaryCard({
  map,
  selected,
  onSelect,
  onOpen,
  onRename,
  onDuplicate,
  onDelete,
  onSetPrimary,
  onOpenMonitoring,
  monitoringAccess,
}: MapSummaryCardProps) {
  const selectMap = () => onSelect(map);
  const handleActionClick = (
    event: MouseEvent<HTMLButtonElement>,
    action: (map: CanvasMap) => void,
  ) => {
    event.stopPropagation();
    action(map);
  };

  return (
    <li
      aria-label={`Map ${map.name}`}
      className={`relative px-3.5 py-3 transition-colors duration-150 hover:bg-surface-container ${
        selected ? 'bg-primary-soft ring-1 ring-inset ring-primary-border' : ''
      }`}
    >
      <button
        type="button"
        aria-label={`Select map ${map.name}`}
        aria-pressed={selected}
        aria-current={selected ? 'true' : undefined}
        onClick={selectMap}
        className="absolute inset-0 z-10 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus-ring focus-visible:ring-inset"
      />
      <div className="pointer-events-none relative z-20 flex items-start justify-between gap-2.5">
        <div className="min-w-0">
          <div className="flex min-w-0 items-center gap-2">
            <h3 className="truncate text-sm font-semibold text-on-bg">{map.name}</h3>
            {map.is_default && <Badge tone="primary">Primary</Badge>}
          </div>
          {map.description && (
            <p className="mt-1 line-clamp-2 text-xs text-on-bg-secondary">{map.description}</p>
          )}
        </div>
        <div className="pointer-events-auto flex shrink-0 items-center gap-0.5">
          <button
            type="button"
            aria-label={`Open map ${map.name}`}
            title="Open"
            onClick={(event) => handleActionClick(event, onOpen)}
            className="inline-flex h-7 w-7 items-center justify-center rounded-md text-on-bg-secondary transition-colors hover:bg-surface-container-high hover:text-on-bg focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus-ring"
          >
            <MaterialIcon name="open_in_full" size={16} />
          </button>
          {onOpenMonitoring && (monitoringAccess?.metrics ?? true) && (
            <button
              type="button"
              aria-label={`Open dashboard for map ${map.name}`}
              title="Open Dashboard"
              onClick={(event) => {
                event.stopPropagation();
                onOpenMonitoring({
                  tab: 'dashboards',
                  dashboardUid: BUILTIN_DASHBOARD_UIDS.FLEET_OVERVIEW,
                  mapId: map.id,
                });
              }}
              className="inline-flex h-7 w-7 items-center justify-center rounded-md text-on-bg-secondary transition-colors hover:bg-surface-container-high hover:text-on-bg focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus-ring"
            >
              <MaterialIcon name="grid_4x4" size={16} />
            </button>
          )}
          {onOpenMonitoring && (monitoringAccess?.metrics ?? true) && (
            <button
              type="button"
              aria-label={`View metrics for map ${map.name}`}
              title="View metrics"
              onClick={(event) => {
                event.stopPropagation();
                onOpenMonitoring({ tab: 'metrics', mapId: map.id });
              }}
              className="inline-flex h-7 w-7 items-center justify-center rounded-md text-on-bg-secondary transition-colors hover:bg-surface-container-high hover:text-on-bg focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus-ring"
            >
              <MaterialIcon name="speed" size={16} />
            </button>
          )}
          {onOpenMonitoring && (monitoringAccess?.logs ?? true) && (
            <button
              type="button"
              aria-label={`View logs for map ${map.name}`}
              title="View logs"
              onClick={(event) => {
                event.stopPropagation();
                onOpenMonitoring({ tab: 'logs', mapId: map.id });
              }}
              className="inline-flex h-7 w-7 items-center justify-center rounded-md text-on-bg-secondary transition-colors hover:bg-surface-container-high hover:text-on-bg focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus-ring"
            >
              <MaterialIcon name="description" size={16} />
            </button>
          )}
          {onRename && (
            <button
              type="button"
              aria-label={`Rename ${map.name}`}
              title="Rename"
              onClick={(event) => handleActionClick(event, onRename)}
              className="inline-flex h-7 w-7 items-center justify-center rounded-md text-on-bg-secondary transition-colors hover:bg-surface-container-high hover:text-on-bg focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus-ring"
            >
              <MaterialIcon name="edit" size={16} />
            </button>
          )}
          <button
            type="button"
            aria-label={`Duplicate ${map.name}`}
            title="Duplicate"
            onClick={(event) => handleActionClick(event, onDuplicate)}
            className="inline-flex h-7 w-7 items-center justify-center rounded-md text-on-bg-secondary transition-colors hover:bg-surface-container-high hover:text-on-bg focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus-ring"
          >
            <MaterialIcon name="content_copy" size={16} />
          </button>
          {!map.is_default && onSetPrimary && (
            <button
              type="button"
              aria-label={`Set ${map.name} as primary`}
              title="Set as primary"
              onClick={(event) => handleActionClick(event, onSetPrimary)}
              className="inline-flex h-7 w-7 items-center justify-center rounded-md text-on-bg-secondary transition-colors hover:bg-surface-container-high hover:text-primary focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus-ring"
            >
              <MaterialIcon name="check_circle" size={16} />
            </button>
          )}
          {!map.is_default && (
            <button
              type="button"
              aria-label={`Delete ${map.name}`}
              title="Delete"
              onClick={(event) => handleActionClick(event, onDelete)}
              className="inline-flex h-7 w-7 items-center justify-center rounded-md text-on-bg-secondary transition-colors hover:bg-status-down/10 hover:text-status-down focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus-ring"
            >
              <MaterialIcon name="delete" size={16} />
            </button>
          )}
        </div>
      </div>

      <dl className="pointer-events-none relative z-20 mt-3 grid grid-cols-3 gap-2 border-t border-outline/70 pt-2.5 text-xs">
        <div>
          <dt className="text-[11px] text-on-bg-secondary">Devices</dt>
          <dd className="font-mono text-xs font-semibold theia-tabular text-on-bg">
            {map.device_count}
          </dd>
        </div>
        <div>
          <dt className="text-[11px] text-on-bg-secondary">Links</dt>
          <dd className="font-mono text-xs font-semibold theia-tabular text-on-bg">
            {map.link_count}
          </dd>
        </div>
        <div>
          <dt className="text-[11px] text-on-bg-secondary">Positions</dt>
          <dd className="font-mono text-xs font-semibold theia-tabular text-on-bg">
            {map.position_count}
          </dd>
        </div>
      </dl>
    </li>
  );
});
