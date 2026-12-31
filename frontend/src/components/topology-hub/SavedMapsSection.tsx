/**
 * Defines saved maps section behavior for the topology hub.
 * Uses hairline Sheet framing, standardized Button/Badge/InlineNotice primitives.
 */
import { memo, useEffect, useState } from 'react';
import type { CanvasMap } from '../../types/api';
import { MaterialIcon } from '../MaterialIcon';
import type { MonitoringAccess, MonitoringDrilldownInput } from '../monitoring/drilldown';
import { Badge, Button, InlineNotice } from '../ui';
import { MapSummaryCard } from './MapSummaryCard';

/** Defines the props contract for SavedMapsSection within the topology hub. */
export interface SavedMapsSectionProps {
  maps: CanvasMap[];
  selectedMapId: string | null;
  loading: boolean;
  error: string | null;
  onDismissError?: () => void;
  onCreateEmptyMap: () => void;
  onSelectMap: (map: CanvasMap) => void;
  onOpenMap: (map: CanvasMap) => void;
  onRenameMap?: (map: CanvasMap) => void;
  onDuplicateMap: (map: CanvasMap) => void;
  onDeleteMap: (map: CanvasMap) => void;
  onSetPrimaryMap?: (map: CanvasMap) => void;
  onOpenMonitoring?: (target: MonitoringDrilldownInput) => void;
  monitoringAccess?: MonitoringAccess;
}

/** Renders the SavedMapsSection component within the topology hub. */
export const SavedMapsSection = memo(function SavedMapsSection({
  maps,
  selectedMapId,
  loading,
  error,
  onDismissError,
  onCreateEmptyMap,
  onSelectMap,
  onOpenMap,
  onRenameMap,
  onDuplicateMap,
  onDeleteMap,
  onSetPrimaryMap,
  onOpenMonitoring,
  monitoringAccess,
}: SavedMapsSectionProps) {
  const hasMaps = maps.length > 0;
  const [dismissedError, setDismissedError] = useState<string | null>(null);

  useEffect(() => {
    if (error === null) {
      setDismissedError(null);
    }
  }, [error]);

  const visibleError = error && error !== dismissedError ? error : null;

  const handleDismissError = () => {
    setDismissedError(error);
    onDismissError?.();
  };

  return (
    <section className="flex flex-col gap-3" aria-labelledby="saved-maps-heading">
      <div className="flex items-center justify-between gap-3">
        <div className="flex items-center gap-2">
          <h2 id="saved-maps-heading" className="text-sm font-semibold text-on-bg">
            Saved maps
          </h2>
          <Badge mono>{maps.length}</Badge>
        </div>
        <div className="flex items-center gap-2">
          {loading && hasMaps && <Badge tone="probing">Refreshing</Badge>}
          <Button
            variant="secondary"
            size="sm"
            aria-label="Create empty map"
            leftIcon={<MaterialIcon name="add" size={16} />}
            onClick={onCreateEmptyMap}
          >
            New
          </Button>
        </div>
      </div>

      {hasMaps && visibleError && (
        <InlineNotice
          tone="error"
          action={
            <button
              type="button"
              aria-label="Dismiss map error"
              onClick={handleDismissError}
              className="rounded-md p-1 text-on-bg-secondary transition-colors hover:bg-surface-container hover:text-on-bg focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus-ring"
            >
              <MaterialIcon name="close" size={14} />
            </button>
          }
        >
          {visibleError}
        </InlineNotice>
      )}

      {loading && !hasMaps ? (
        <div className="rounded-xl border border-outline bg-surface p-4 text-xs text-on-bg-secondary">
          Loading maps
        </div>
      ) : !hasMaps && error ? (
        <InlineNotice tone="error">{error}</InlineNotice>
      ) : maps.length === 0 ? (
        <div className="rounded-xl border border-dashed border-outline bg-surface p-5 text-center text-xs text-on-bg-secondary">
          No saved maps
        </div>
      ) : (
        <ul
          aria-label="Saved maps list"
          className="flex flex-col divide-y divide-outline overflow-hidden rounded-xl border border-outline bg-surface"
        >
          {maps.map((map) => (
            <MapSummaryCard
              key={map.id}
              map={map}
              selected={
                map.id === selectedMapId || (selectedMapId === null && map.is_default === true)
              }
              onSelect={onSelectMap}
              onOpen={onOpenMap}
              onRename={onRenameMap}
              onDuplicate={onDuplicateMap}
              onDelete={onDeleteMap}
              onSetPrimary={onSetPrimaryMap}
              onOpenMonitoring={onOpenMonitoring}
              monitoringAccess={monitoringAccess}
            />
          ))}
        </ul>
      )}
    </section>
  );
});
