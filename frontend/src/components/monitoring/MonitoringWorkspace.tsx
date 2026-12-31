/**
 * Extensible top-level Monitoring workspace shell.
 * Starts with the Log Explorer tab (Milestone 2) and Syslog Settings drawer for datasources:manage,
 * structured so future milestones add Metrics, Dashboards, and Alerts tabs without refactoring.
 */
import { useEffect, useMemo, useState } from 'react';
import { fetchAreas, fetchDevices } from '../../api/client';
import { useAuth } from '../../contexts/AuthContext';
import type { Area, CanvasMap, Device } from '../../types/api';
import { MaterialIcon } from '../MaterialIcon';
import { Button, EmptyState, type TabOption, Tabs } from '../ui';
import { LogExplorer } from './LogExplorer';
import { SyslogSettingsDrawer } from './SyslogSettingsDrawer';

type MonitoringTab = 'logs';

export interface MonitoringWorkspaceProps {
  devices: Device[];
  areas: Area[];
  savedMaps: CanvasMap[];
  selectedAreaId: string | null;
  selectedMapId: string | null;
}

/** Renders the Monitoring workspace shell with RBAC-gated tabs and fleet inventory hydration. */
export function MonitoringWorkspace({
  devices,
  areas,
  savedMaps,
  selectedAreaId,
  selectedMapId,
}: MonitoringWorkspaceProps) {
  const { hasPermission } = useAuth();
  const canReadLogs = hasPermission('logs:read');
  const canManageDatasources = hasPermission('datasources:manage');
  const canReadDevices = hasPermission('devices:read');
  const canReadTopology = hasPermission('topology:read');

  const [activeTab, setActiveTab] = useState<MonitoringTab>('logs');
  const [syslogSettingsOpen, setSyslogSettingsOpen] = useState(false);
  const [fleetDevices, setFleetDevices] = useState<Device[] | null>(null);
  const [fleetAreas, setFleetAreas] = useState<Area[] | null>(null);

  // Hydrate full fleet devices/areas in background so scope pickers are not limited to the active map.
  useEffect(() => {
    let active = true;

    if (canReadDevices) {
      void fetchDevices()
        .then((allDevices) => {
          if (active && Array.isArray(allDevices)) {
            setFleetDevices(allDevices);
          }
        })
        .catch(() => {
          // Silently fall back to canvas-provided devices.
        });
    }

    if (canReadTopology) {
      void fetchAreas()
        .then((allAreas) => {
          if (active && Array.isArray(allAreas)) {
            setFleetAreas(allAreas);
          }
        })
        .catch(() => {
          // Silently fall back to map-provided areas.
        });
    }

    return () => {
      active = false;
    };
  }, [canReadDevices, canReadTopology]);

  const effectiveDevices = useMemo(
    () => (fleetDevices && fleetDevices.length > 0 ? fleetDevices : devices),
    [devices, fleetDevices],
  );
  const effectiveAreas = useMemo(
    () => (fleetAreas && fleetAreas.length > 0 ? fleetAreas : areas),
    [areas, fleetAreas],
  );

  const tabs = useMemo<TabOption<MonitoringTab>[]>(() => {
    const items: TabOption<MonitoringTab>[] = [];
    if (canReadLogs) {
      items.push({ id: 'logs', label: 'Log Explorer' });
    }
    return items;
  }, [canReadLogs]);

  return (
    <div
      data-testid="monitoring-workspace"
      className="flex h-full min-h-0 flex-col bg-bg text-on-bg"
    >
      <header className="flex shrink-0 flex-wrap items-center justify-between gap-3 border-b border-outline bg-surface px-4">
        <div className="flex min-w-0 items-center gap-4">
          <h1 className="py-2.5 text-lg font-semibold tracking-tight text-on-bg">Monitoring</h1>
          {tabs.length > 0 && (
            <Tabs
              tabs={tabs}
              activeId={activeTab}
              onChange={setActiveTab}
              ariaLabel="Monitoring sections"
              className="border-b-0"
            />
          )}
        </div>

        <div className="flex items-center gap-2 py-2">
          {canManageDatasources && (
            <Button
              variant="secondary"
              size="sm"
              leftIcon={<MaterialIcon name="settings" size={16} />}
              onClick={() => setSyslogSettingsOpen(true)}
            >
              Syslog Settings
            </Button>
          )}
        </div>
      </header>

      <div className="min-h-0 flex-1 overflow-y-auto">
        {canReadLogs && activeTab === 'logs' ? (
          <LogExplorer
            devices={effectiveDevices}
            areas={effectiveAreas}
            savedMaps={savedMaps}
            selectedAreaId={selectedAreaId}
            selectedMapId={selectedMapId}
          />
        ) : (
          <div className="mx-auto max-w-2xl p-6">
            <EmptyState
              icon="speed"
              title="Log Explorer unavailable"
              description="Your role includes monitoring:read without logs:read. Ask an administrator to grant logs:read to query and inspect logs."
            />
          </div>
        )}
      </div>

      {canManageDatasources && (
        <SyslogSettingsDrawer
          open={syslogSettingsOpen}
          onClose={() => setSyslogSettingsOpen(false)}
        />
      )}
    </div>
  );
}
