/**
 * Dashboard Logs panel renderer embedding the virtualized LogStreamTable with
 * Load more pagination and a direct Open in Log Explorer handoff button.
 */
import type { DashboardPanel } from '../../../../api/monitoringDashboards';
import type { LogDirection } from '../../../../api/monitoringLogs';
import { MaterialIcon } from '../../../MaterialIcon';
import { Button } from '../../../ui';
import { LogStreamTable } from '../../LogStreamTable';
import type { PanelDataResult } from '../panelDataFetcher';

export interface LogsPanelProps {
  panel: DashboardPanel;
  data: PanelDataResult;
  loading?: boolean;
  loadingMore?: boolean;
  direction?: LogDirection;
  onDirectionChange?: (direction: LogDirection) => void;
  onLoadMore?: () => void;
  onDrilldown?: (params: Record<string, string>) => void;
  onOpenLogExplorer?: () => void;
}

/** Renders an embedded virtualized NOC Log Stream panel inside a declarative dashboard. */
export function LogsPanel({
  panel,
  data,
  loading = false,
  loadingMore = false,
  direction = 'desc',
  onDirectionChange,
  onLoadMore,
  onDrilldown,
  onOpenLogExplorer,
}: LogsPanelProps) {
  const entries = data.logsEntries ?? [];
  const hasMore = Boolean(data.logsHasMore);

  return (
    <div data-testid={`panel-logs-${panel.id}`} className="flex flex-col gap-2">
      {onOpenLogExplorer && (
        <div className="flex justify-end">
          <Button
            variant="subtle"
            size="xs"
            rightIcon={<MaterialIcon name="open_in_new" size={14} />}
            onClick={onOpenLogExplorer}
          >
            Open in Log Explorer
          </Button>
        </div>
      )}

      <LogStreamTable
        entries={entries}
        loading={loading}
        loadingMore={loadingMore}
        hasMore={hasMore}
        liveTailActive={false}
        direction={direction}
        onDirectionChange={(nextDir) => onDirectionChange?.(nextDir)}
        onLoadMore={() => onLoadMore?.()}
        onFilterDevice={(deviceId) => onDrilldown?.({ device_id: deviceId })}
        onFilterSourceIp={(ip) => onDrilldown?.({ source_ip: ip })}
        onFilterTopic={(topic) => onDrilldown?.({ topic })}
      />
    </div>
  );
}
