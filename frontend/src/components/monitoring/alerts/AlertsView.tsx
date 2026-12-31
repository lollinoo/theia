/**
 * Monitoring -> Alerts sub-workspace shell (Milestone 6).
 * Hosts 5 RBAC-gated sub-tabs (Active, Rules, Silences, History, and Channels for
 * datasources:manage), subscribes to debounced MONITORING_ALERT_EVENT live updates,
 * shares rules/channels across sub-tabs, and coordinates StrictMode-safe silence
 * prefill jumps from Active Incidents, Rules, and Canvas AlertsPanel.
 */
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { ApiHttpError } from '../../../api/errors';
import {
  type ActiveAlertIncident,
  type ActiveAlertsResponse,
  type AlertRule,
  fetchActiveMonitoringAlerts,
  listMonitoringAlertRules,
  listNotificationChannels,
  type NotificationChannel,
} from '../../../api/monitoringAlerts';
import type { MonitoringDatasource } from '../../../api/monitoringDatasources';
import { MONITORING_ALERT_EVENT } from '../../../events/backend';
import type { Area, Device } from '../../../types/api';
import { type TabOption, Tabs } from '../../ui';
import type {
  AlertSubTab,
  MonitoringDrilldownInput,
  MonitoringDrilldownTarget,
} from '../drilldown';
import { ActiveIncidentsTab } from './ActiveIncidentsTab';
import { AlertHistoryTab } from './AlertHistoryTab';
import { AlertRulesTab } from './AlertRulesTab';
import { AlertSilencesTab, type AlertSilencesTabPrefill } from './AlertSilencesTab';
import { NotificationChannelsTab } from './NotificationChannelsTab';

const LIVE_REFRESH_DEBOUNCE_MS = 300;

export interface AlertsViewProps {
  devices: Device[];
  areas: Area[];
  datasources: MonitoringDatasource[];
  datasourcesLoading?: boolean;
  canManageAlerts: boolean;
  canManageDatasources: boolean;
  canReadMetrics: boolean;
  canReadLogs: boolean;
  initialTarget?: MonitoringDrilldownTarget | null;
  onOpenMetrics?: (input: MonitoringDrilldownInput) => void;
  onOpenLogs?: (input: MonitoringDrilldownInput) => void;
}

function resolveInitialSubTab(target: MonitoringDrilldownTarget | null | undefined): AlertSubTab {
  if (target?.tab === 'alerts') {
    if (target.alertSubTab) {
      return target.alertSubTab;
    }
    if (target.silenceDeviceId || target.silenceRuleId || target.silenceAreaId) {
      return 'silences';
    }
  }
  return 'active';
}

/** Renders the Monitoring Alerts sub-workspace with live WS refresh and cross-tab workflows. */
export function AlertsView({
  devices,
  areas,
  datasources,
  canManageAlerts,
  canManageDatasources,
  canReadMetrics,
  canReadLogs,
  initialTarget = null,
  onOpenMetrics,
  onOpenLogs,
}: AlertsViewProps) {
  const [activeSubTab, setActiveSubTab] = useState<AlertSubTab>(() =>
    resolveInitialSubTab(initialTarget),
  );
  const [silencePrefill, setSilencePrefill] = useState<AlertSilencesTabPrefill | null>(null);
  const [historyRefreshToken, setHistoryRefreshToken] = useState(0);

  const lastAppliedRequestIdRef = useRef<number | null>(null);
  const localPrefillSeqRef = useRef(0);

  const [activeData, setActiveData] = useState<ActiveAlertsResponse | null>(null);
  const [activeLoading, setActiveLoading] = useState(true);
  const [activeError, setActiveError] = useState<string | null>(null);
  const activeAbortRef = useRef<AbortController | null>(null);

  const [rules, setRules] = useState<AlertRule[]>([]);
  const [rulesLoading, setRulesLoading] = useState(true);
  const [rulesError, setRulesError] = useState<string | null>(null);
  const rulesAbortRef = useRef<AbortController | null>(null);

  const [channels, setChannels] = useState<NotificationChannel[]>([]);
  const [channelsRedacted, setChannelsRedacted] = useState(false);
  const [channelsUnavailable, setChannelsUnavailable] = useState(false);
  const channelsAbortRef = useRef<AbortController | null>(null);

  const loadActiveAlerts = useCallback(async () => {
    activeAbortRef.current?.abort();
    const controller = new AbortController();
    activeAbortRef.current = controller;

    setActiveLoading(true);
    setActiveError(null);
    try {
      const response = await fetchActiveMonitoringAlerts({ signal: controller.signal });
      if (controller.signal.aborted) return;
      setActiveData(response);
    } catch (err: unknown) {
      if (controller.signal.aborted) return;
      setActiveError(err instanceof Error ? err.message : 'Failed to load active alerts.');
    } finally {
      if (!controller.signal.aborted) {
        setActiveLoading(false);
      }
    }
  }, []);

  const loadRules = useCallback(async () => {
    rulesAbortRef.current?.abort();
    const controller = new AbortController();
    rulesAbortRef.current = controller;

    setRulesLoading(true);
    setRulesError(null);
    try {
      const items = await listMonitoringAlertRules({ signal: controller.signal });
      if (controller.signal.aborted) return;
      setRules(items);
    } catch (err: unknown) {
      if (controller.signal.aborted) return;
      setRulesError(err instanceof Error ? err.message : 'Failed to load alert rules.');
    } finally {
      if (!controller.signal.aborted) {
        setRulesLoading(false);
      }
    }
  }, []);

  const canFetchChannels = canManageAlerts || canManageDatasources;

  const loadChannels = useCallback(async () => {
    channelsAbortRef.current?.abort();
    if (!canFetchChannels) {
      setChannels([]);
      setChannelsRedacted(false);
      setChannelsUnavailable(false);
      return;
    }

    const controller = new AbortController();
    channelsAbortRef.current = controller;

    try {
      const response = await listNotificationChannels({ signal: controller.signal });
      if (controller.signal.aborted) return;
      setChannels(response.items);
      setChannelsRedacted(response.redacted);
      setChannelsUnavailable(false);
    } catch (err: unknown) {
      if (controller.signal.aborted) return;
      if (err instanceof ApiHttpError && err.status === 403) {
        setChannels([]);
        setChannelsRedacted(false);
        setChannelsUnavailable(true);
        return;
      }
      setChannelsUnavailable(true);
    }
  }, [canFetchChannels]);

  useEffect(() => {
    void loadActiveAlerts();
    return () => {
      activeAbortRef.current?.abort();
    };
  }, [loadActiveAlerts]);

  useEffect(() => {
    void loadRules();
    return () => {
      rulesAbortRef.current?.abort();
    };
  }, [loadRules]);

  useEffect(() => {
    void loadChannels();
    return () => {
      channelsAbortRef.current?.abort();
    };
  }, [loadChannels]);

  // StrictMode-safe unmount reset so double-mount never drops external drill-down targets.
  useEffect(() => {
    return () => {
      lastAppliedRequestIdRef.current = null;
    };
  }, []);

  // Consume external drill-down targets (alertSubTab & silence prefill) by monotonic requestId.
  useEffect(() => {
    if (initialTarget?.tab !== 'alerts') return;
    if (lastAppliedRequestIdRef.current === initialTarget.requestId) return;
    lastAppliedRequestIdRef.current = initialTarget.requestId;

    const hasSilenceScope = Boolean(
      initialTarget.silenceDeviceId || initialTarget.silenceRuleId || initialTarget.silenceAreaId,
    );
    const nextSubTab: AlertSubTab =
      initialTarget.alertSubTab ?? (hasSilenceScope ? 'silences' : 'active');
    setActiveSubTab(nextSubTab);

    if (hasSilenceScope) {
      setSilencePrefill({
        silenceDeviceId: initialTarget.silenceDeviceId,
        silenceRuleId: initialTarget.silenceRuleId,
        silenceAreaId: initialTarget.silenceAreaId,
        prefillKey: `target-${initialTarget.requestId}`,
      });
    }
  }, [initialTarget]);

  // Debounced live refresh on WebSocket native alert transition events.
  useEffect(() => {
    let timerId: number | null = null;

    const handleAlertEvent = () => {
      if (timerId !== null) {
        window.clearTimeout(timerId);
      }
      timerId = window.setTimeout(() => {
        timerId = null;
        void loadActiveAlerts();
        setHistoryRefreshToken((token) => token + 1);
      }, LIVE_REFRESH_DEBOUNCE_MS);
    };

    window.addEventListener(MONITORING_ALERT_EVENT, handleAlertEvent);
    return () => {
      window.removeEventListener(MONITORING_ALERT_EVENT, handleAlertEvent);
      if (timerId !== null) {
        window.clearTimeout(timerId);
      }
    };
  }, [loadActiveAlerts]);

  const subTabs = useMemo<TabOption<AlertSubTab>[]>(() => {
    const items: TabOption<AlertSubTab>[] = [
      { id: 'active', label: 'Active' },
      { id: 'rules', label: 'Rules' },
      { id: 'silences', label: 'Silences' },
      { id: 'history', label: 'History' },
    ];
    if (canManageDatasources) {
      items.push({ id: 'channels', label: 'Channels' });
    }
    return items;
  }, [canManageDatasources]);

  const handleRefreshActive = useCallback(() => {
    void loadActiveAlerts();
  }, [loadActiveAlerts]);

  const handleRefreshRules = useCallback(async () => {
    await loadRules();
    void loadActiveAlerts();
  }, [loadActiveAlerts, loadRules]);

  const handleSilenceIncident = useCallback((incident: ActiveAlertIncident) => {
    localPrefillSeqRef.current += 1;
    setSilencePrefill({
      silenceRuleId: incident.rule_id,
      silenceDeviceId: incident.device_id,
      prefillKey: `local-${localPrefillSeqRef.current}`,
    });
    setActiveSubTab('silences');
  }, []);

  const handleSilenceRule = useCallback((rule: AlertRule) => {
    localPrefillSeqRef.current += 1;
    setSilencePrefill({
      silenceRuleId: rule.id,
      prefillKey: `local-${localPrefillSeqRef.current}`,
    });
    setActiveSubTab('silences');
  }, []);

  const handlePrefillConsumed = useCallback(() => {
    setSilencePrefill(null);
  }, []);

  const handleSilencesChanged = useCallback(() => {
    void loadActiveAlerts();
    setHistoryRefreshToken((token) => token + 1);
  }, [loadActiveAlerts]);

  const handleChannelsChanged = useCallback(() => {
    void loadChannels();
  }, [loadChannels]);

  const handleOpenMetricsFromIncident = useCallback(
    (input: Omit<MonitoringDrilldownInput, 'tab'>) => {
      onOpenMetrics?.({ ...input, tab: 'metrics' });
    },
    [onOpenMetrics],
  );

  const handleOpenLogsFromIncident = useCallback(
    (input: Omit<MonitoringDrilldownInput, 'tab'>) => {
      onOpenLogs?.({ ...input, tab: 'logs' });
    },
    [onOpenLogs],
  );

  return (
    <div
      data-testid="monitoring-alerts-view"
      className="mx-auto flex w-full max-w-7xl flex-col gap-4 p-4 sm:p-6"
    >
      <div className="border-b border-outline">
        <Tabs
          tabs={subTabs}
          activeId={activeSubTab}
          onChange={setActiveSubTab}
          ariaLabel="Alerting sections"
          className="border-b-0"
        />
      </div>

      {activeSubTab === 'active' && (
        <ActiveIncidentsTab
          data={activeData}
          loading={activeLoading}
          error={activeError}
          devices={devices}
          canManageAlerts={canManageAlerts}
          canReadMetrics={canReadMetrics}
          canReadLogs={canReadLogs}
          onRefresh={handleRefreshActive}
          onSilenceIncident={handleSilenceIncident}
          onOpenMetrics={onOpenMetrics ? handleOpenMetricsFromIncident : undefined}
          onOpenLogs={onOpenLogs ? handleOpenLogsFromIncident : undefined}
        />
      )}

      {activeSubTab === 'rules' && (
        <AlertRulesTab
          rules={rules}
          loading={rulesLoading}
          error={rulesError}
          datasources={datasources}
          channels={channels}
          channelsRedacted={channelsRedacted}
          channelsUnavailable={channelsUnavailable}
          devices={devices}
          canManageAlerts={canManageAlerts}
          onRefresh={handleRefreshRules}
          onSilenceRule={handleSilenceRule}
        />
      )}

      {activeSubTab === 'silences' && (
        <AlertSilencesTab
          rules={rules}
          devices={devices}
          areas={areas}
          canManageAlerts={canManageAlerts}
          prefill={silencePrefill}
          onPrefillConsumed={handlePrefillConsumed}
          onSilencesChanged={handleSilencesChanged}
        />
      )}

      {activeSubTab === 'history' && (
        <AlertHistoryTab devices={devices} refreshToken={historyRefreshToken} />
      )}

      {activeSubTab === 'channels' && (
        <NotificationChannelsTab
          canManageDatasources={canManageDatasources}
          onChannelsChanged={handleChannelsChanged}
        />
      )}
    </div>
  );
}

export default AlertsView;
