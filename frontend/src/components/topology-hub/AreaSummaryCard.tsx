/**
 * Defines area summary card behavior for the topology hub.
 * Uses hairline card geometry (no drop shadow), explicit Area territory marker,
 * color-blind-safe status badge, and tabular device/link counts.
 */
import { memo } from 'react';
import { adaptAreaColor, useTheme } from '../../contexts/ThemeContext';
import type { Area } from '../../types/api';
import { MaterialIcon } from '../MaterialIcon';
import {
  BUILTIN_DASHBOARD_UIDS,
  type MonitoringAccess,
  type MonitoringDrilldownInput,
} from '../monitoring/drilldown';
import { Button, StatusBadge } from '../ui';
import type { TopologyHubAreaModel } from './topologyHubModel';

/** Defines the props contract for AreaSummaryCard within the topology hub. */
export interface AreaSummaryCardProps {
  areaModel: TopologyHubAreaModel;
  deviceIds?: string[];
  onOpenArea: (areaId: string) => void;
  onCreateMapFromArea: (area: Area) => void;
  onOpenMonitoring?: (target: MonitoringDrilldownInput) => void;
  monitoringAccess?: MonitoringAccess;
}

/** Renders the AreaSummaryCard component within the topology hub. */
export const AreaSummaryCard = memo(function AreaSummaryCard({
  areaModel,
  deviceIds,
  onOpenArea,
  onCreateMapFromArea,
  onOpenMonitoring,
  monitoringAccess,
}: AreaSummaryCardProps) {
  const { resolvedTheme } = useTheme();
  const { area } = areaModel;
  const needsAttention = areaModel.degradedDeviceCount > 0 || areaModel.degradedLinkCount > 0;
  const areaDotColor = adaptAreaColor(area.color, resolvedTheme);
  const canOpenMetrics = Boolean(onOpenMonitoring && (monitoringAccess?.metrics ?? true));
  const canOpenLogs = Boolean(onOpenMonitoring && (monitoringAccess?.logs ?? true));

  return (
    <article className="flex flex-col justify-between rounded-xl border border-outline bg-surface p-4 transition-colors hover:border-outline-strong">
      <div>
        <div className="flex items-start justify-between gap-2.5">
          <div className="min-w-0">
            <div className="flex items-center gap-2">
              <span
                aria-hidden="true"
                className="h-2.5 w-2.5 shrink-0 rounded-[3px]"
                style={{ backgroundColor: areaDotColor }}
              />
              <h3 className="truncate text-sm font-semibold text-on-bg">{area.name}</h3>
            </div>
            {area.description && (
              <p className="mt-1 line-clamp-2 text-xs text-on-bg-secondary">{area.description}</p>
            )}
          </div>
          <button
            type="button"
            aria-label={`Create map from area ${area.name}`}
            title="Create map"
            onClick={() => onCreateMapFromArea(area)}
            className="inline-flex h-7 w-7 shrink-0 items-center justify-center rounded-md text-on-bg-secondary transition-colors hover:bg-surface-container-high hover:text-on-bg focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus-ring"
          >
            <MaterialIcon name="add_location_alt" size={16} />
          </button>
        </div>

        <dl className="mt-4 grid grid-cols-3 gap-2 border-t border-outline/70 pt-3 text-xs">
          <div>
            <dt className="text-[11px] text-on-bg-secondary">Health</dt>
            <dd className="mt-1">
              <StatusBadge status={needsAttention ? 'down' : 'up'} label={areaModel.healthLabel} />
            </dd>
          </div>
          <div>
            <dt className="text-[11px] text-on-bg-secondary">Devices</dt>
            <dd className="mt-1 font-mono text-sm font-semibold theia-tabular text-on-bg">
              {areaModel.deviceCount}
            </dd>
          </div>
          <div>
            <dt className="text-[11px] text-on-bg-secondary">Links</dt>
            <dd className="mt-1 font-mono text-sm font-semibold theia-tabular text-on-bg">
              {areaModel.activeLinkCount}
            </dd>
          </div>
        </dl>
      </div>

      <div className="mt-4 flex items-center justify-between gap-2 border-t border-outline/70 pt-3">
        <Button
          variant="secondary"
          size="xs"
          aria-label={`Open area ${area.name}`}
          leftIcon={<MaterialIcon name="hub" size={14} />}
          onClick={() => onOpenArea(area.id)}
        >
          Open
        </Button>
        {(canOpenMetrics || canOpenLogs) && onOpenMonitoring && (
          <div className="flex items-center gap-0.5">
            {canOpenMetrics && (
              <button
                type="button"
                aria-label={`Open dashboard for area ${area.name}`}
                title="Open Dashboard"
                onClick={() =>
                  onOpenMonitoring({
                    tab: 'dashboards',
                    dashboardUid: BUILTIN_DASHBOARD_UIDS.FLEET_OVERVIEW,
                    areaId: area.id,
                  })
                }
                className="inline-flex h-7 w-7 items-center justify-center rounded-md text-on-bg-secondary transition-colors hover:bg-surface-container-high hover:text-on-bg focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus-ring"
              >
                <MaterialIcon name="grid_4x4" size={16} />
              </button>
            )}
            {canOpenMetrics && (
              <button
                type="button"
                aria-label={`View metrics for area ${area.name}`}
                title="View metrics"
                onClick={() =>
                  onOpenMonitoring({
                    tab: 'metrics',
                    areaId: area.id,
                    deviceIds: deviceIds && deviceIds.length > 0 ? deviceIds : undefined,
                  })
                }
                className="inline-flex h-7 w-7 items-center justify-center rounded-md text-on-bg-secondary transition-colors hover:bg-surface-container-high hover:text-on-bg focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus-ring"
              >
                <MaterialIcon name="speed" size={16} />
              </button>
            )}
            {canOpenLogs && (
              <button
                type="button"
                aria-label={`View logs for area ${area.name}`}
                title="View logs"
                onClick={() =>
                  onOpenMonitoring({
                    tab: 'logs',
                    areaId: area.id,
                  })
                }
                className="inline-flex h-7 w-7 items-center justify-center rounded-md text-on-bg-secondary transition-colors hover:bg-surface-container-high hover:text-on-bg focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus-ring"
              >
                <MaterialIcon name="description" size={16} />
              </button>
            )}
          </div>
        )}
      </div>
    </article>
  );
});
