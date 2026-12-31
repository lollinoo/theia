/**
 * Defines topology hub behavior for the topology hub.
 * Uses the Pine Spec Sheet grammar: hairline-ruled summary strip, Saved Maps list,
 * and map-local Area territory management with zero overlap from docked shell chrome.
 */
import { useMemo } from 'react';
import type { Area, CanvasMap, Device, Link } from '../../types/api';
import type { SnapshotPayload } from '../../types/metrics';
import { AreaManager } from '../AreaManager';
import { MaterialIcon } from '../MaterialIcon';
import type { MonitoringAccess, MonitoringDrilldownInput } from '../monitoring/drilldown';
import { Button, EmptyState, PageHeader, Sheet } from '../ui';
import { AreaSummaryCard } from './AreaSummaryCard';
import { SavedMapsSection } from './SavedMapsSection';
import { buildTopologyHubModel } from './topologyHubModel';

/** Defines the props contract for TopologyHub within the topology hub. */
export interface TopologyHubProps {
  devices: Device[];
  areas: Area[];
  links: Link[];
  snapshot: SnapshotPayload | null;
  maps: CanvasMap[];
  mapsLoading: boolean;
  mapsError: string | null;
  selectedMapId: string | null;
  selectedMapName: string;
  onOpenArea: (areaId: string) => void;
  onSelectMap: (map: CanvasMap) => void;
  onOpenMap: (map: CanvasMap) => void;
  onCreateEmptyMap: () => void;
  onCreateMapFromArea: (area: Area) => void;
  onAreasChange?: () => void | Promise<void>;
  onRenameMap?: (map: CanvasMap) => void;
  onDuplicateMap: (map: CanvasMap) => void;
  onDeleteMap: (map: CanvasMap) => void;
  onSetPrimaryMap?: (map: CanvasMap) => void;
  canOpenSettings?: boolean;
  onOpenSettings: () => void;
  onOpenMonitoring?: (target: MonitoringDrilldownInput) => void;
  monitoringAccess?: MonitoringAccess;
}

function StatBlock({
  label,
  value,
  tone,
  className = '',
}: {
  label: string;
  value: string | number;
  tone?: 'critical' | 'normal';
  className?: string;
}) {
  return (
    <div className={`px-4 py-3.5 ${className}`.trim()}>
      <p className="text-xs font-medium text-on-bg-secondary">{label}</p>
      <p
        className={`mt-1.5 font-mono text-2xl font-semibold theia-tabular ${
          tone === 'critical' ? 'text-status-down' : 'text-on-bg'
        }`}
      >
        {value}
      </p>
    </div>
  );
}

/** Renders the TopologyHub component within the topology hub. */
export function TopologyHub({
  devices,
  areas,
  links,
  snapshot,
  maps,
  mapsLoading,
  mapsError,
  selectedMapId,
  selectedMapName,
  onOpenArea,
  onSelectMap,
  onOpenMap,
  onCreateEmptyMap,
  onCreateMapFromArea,
  onAreasChange,
  onRenameMap,
  onDuplicateMap,
  onDeleteMap,
  onSetPrimaryMap,
  canOpenSettings = false,
  onOpenSettings,
  onOpenMonitoring,
  monitoringAccess,
}: TopologyHubProps) {
  const model = useMemo(
    () => buildTopologyHubModel({ devices, areas, links, snapshot, maps }),
    [devices, areas, links, snapshot, maps],
  );
  const selectedMap =
    maps.find((map) => map.id === selectedMapId) ??
    maps.find((map) => selectedMapId === null && map.is_default) ??
    maps.find((map) => map.is_default) ??
    maps[0] ??
    null;
  const selectedMapDisplayName = selectedMap?.name ?? selectedMapName;
  const selectedMapContextId = selectedMap?.id ?? null;
  const selectedMapContextName = selectedMap?.name ?? null;
  const mapContext = useMemo(
    () =>
      selectedMapContextId !== null && selectedMapContextName !== null
        ? { mapId: selectedMapContextId, mapName: selectedMapContextName }
        : undefined,
    [selectedMapContextId, selectedMapContextName],
  );
  const areaMetrics = useMemo(
    () =>
      Object.fromEntries(
        model.areas.map((areaModel) => [
          areaModel.area.id,
          {
            healthLabel: areaModel.healthLabel,
            activeLinkCount: areaModel.activeLinkCount,
            degradedDeviceCount: areaModel.degradedDeviceCount,
            degradedLinkCount: areaModel.degradedLinkCount,
          },
        ]),
      ),
    [model.areas],
  );
  const areaDeviceIdsByArea = useMemo(() => {
    const map = new Map<string, string[]>();
    for (const device of devices) {
      if (!device.area_ids) continue;
      for (const areaId of device.area_ids) {
        const list = map.get(areaId);
        if (list) {
          list.push(device.id);
        } else {
          map.set(areaId, [device.id]);
        }
      }
    }
    return map;
  }, [devices]);

  return (
    <div className="mx-auto flex w-full max-w-[1240px] flex-col gap-6 px-4 py-6 sm:px-6 lg:px-8">
      <PageHeader
        title="Topology Hub"
        description="Saved maps, map-local areas, and topology health"
      />

      <div className="grid grid-cols-1 gap-6 lg:grid-cols-[minmax(19rem,24rem)_1fr]">
        <SavedMapsSection
          maps={model.maps}
          selectedMapId={selectedMap?.id ?? selectedMapId}
          loading={mapsLoading}
          error={mapsError}
          onCreateEmptyMap={onCreateEmptyMap}
          onSelectMap={onSelectMap}
          onOpenMap={onOpenMap}
          onRenameMap={onRenameMap}
          onDuplicateMap={onDuplicateMap}
          onDeleteMap={onDeleteMap}
          onSetPrimaryMap={onSetPrimaryMap}
          onOpenMonitoring={onOpenMonitoring}
          monitoringAccess={monitoringAccess}
        />

        <section className="flex min-w-0 flex-col gap-6" aria-labelledby="selected-map-heading">
          <Sheet>
            <div className="flex flex-wrap items-center justify-between gap-3 border-b border-outline px-4 py-3.5">
              <div className="min-w-0">
                <h2
                  id="selected-map-heading"
                  className="truncate text-lg font-semibold tracking-tight text-on-bg"
                >
                  {selectedMapDisplayName}
                </h2>
                <p className="mt-0.5 text-xs text-on-bg-secondary">Selected map summary</p>
              </div>
              <Button
                variant="primary"
                size="sm"
                aria-label="Open selected map"
                disabled={!selectedMap}
                leftIcon={<MaterialIcon name="open_in_full" size={16} />}
                onClick={() => {
                  if (selectedMap) {
                    onOpenMap(selectedMap);
                  }
                }}
              >
                Open selected map
              </Button>
            </div>

            <section
              className="grid grid-cols-2 divide-x divide-y divide-outline sm:grid-cols-5 sm:divide-y-0"
              aria-label="Topology summary"
            >
              <StatBlock label="Health" value={`${model.aggregate.healthPercentage}%`} />
              <StatBlock label="Devices" value={model.aggregate.totalDevices} />
              <StatBlock label="Links" value={model.aggregate.activeLinks} />
              <StatBlock
                label="Attention"
                value={model.aggregate.degradedDevices}
                tone={model.aggregate.degradedDevices > 0 ? 'critical' : 'normal'}
              />
              <StatBlock
                label="Unassigned"
                value={model.unassignedDevices.length}
                className="col-span-2 sm:col-span-1"
              />
            </section>
          </Sheet>

          <section className="flex flex-col gap-3" aria-labelledby="areas-heading">
            {mapContext ? (
              <AreaManager
                title="Map-local areas"
                titleId="areas-heading"
                mapContext={mapContext}
                areas={areas}
                devices={devices}
                areaMetrics={areaMetrics}
                onAreasChange={onAreasChange}
                onOpenArea={onOpenArea}
                onCreateMapFromArea={onCreateMapFromArea}
                onOpenMonitoring={onOpenMonitoring}
                monitoringAccess={monitoringAccess}
              />
            ) : model.areas.length > 0 ? (
              <>
                <div className="flex items-center justify-between gap-3 border-b border-outline pb-2">
                  <h3 id="areas-heading" className="text-sm font-semibold text-on-bg">
                    Map-local areas
                  </h3>
                  <span className="font-mono text-xs theia-tabular text-on-bg-secondary">
                    {model.areas.length}
                  </span>
                </div>
                <div className="grid grid-cols-1 gap-3 md:grid-cols-2 xl:grid-cols-3">
                  {model.areas.map((areaModel) => (
                    <AreaSummaryCard
                      key={areaModel.area.id}
                      areaModel={areaModel}
                      deviceIds={areaDeviceIdsByArea.get(areaModel.area.id)}
                      onOpenArea={onOpenArea}
                      onCreateMapFromArea={onCreateMapFromArea}
                      onOpenMonitoring={onOpenMonitoring}
                      monitoringAccess={monitoringAccess}
                    />
                  ))}
                </div>
              </>
            ) : (
              <EmptyState
                icon="hub"
                title="Map-local areas"
                description="No areas"
                action={
                  canOpenSettings ? (
                    <Button
                      variant="secondary"
                      size="sm"
                      leftIcon={<MaterialIcon name="settings" size={16} />}
                      onClick={onOpenSettings}
                    >
                      Settings
                    </Button>
                  ) : undefined
                }
              />
            )}
          </section>
        </section>
      </div>
    </div>
  );
}
