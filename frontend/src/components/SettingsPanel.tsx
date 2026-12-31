/**
 * Renders settings panel UI behavior for the Theia frontend.
 * Keeps this component's state and interaction boundary explicit for maintainers.
 */
import { memo, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  fetchHealthRuntime,
  fetchSettingsWithMetadata,
  type HealthRuntime,
  updateSetting,
} from '../api/client';
import { useSettingAutosave } from '../hooks/useSettingAutosave';
import type { TopologyDiscoveryMode } from '../types/api';
import {
  formatTopologyDiscoveryMode,
  TOPOLOGY_DISCOVERY_DEFAULT_OPTIONS,
} from '../utils/topologyDiscovery';
import {
  validateIntervalAllowlist,
  validateRetentionCount,
  validateURL,
} from '../utils/validation';
import { CredentialProfileManager } from './CredentialProfileManager';
import { GrafanaDashboardProfileManager } from './GrafanaDashboardProfileManager';
import { InstanceBackupManager } from './InstanceBackupManager';
import { MaterialIcon } from './MaterialIcon';
import { SNMPProfileManager } from './SNMPProfileManager';
import { BridgeSettingsSection } from './settings-panel/BridgeSettingsSection';
import { DeviceBackupSettingsSection } from './settings-panel/DeviceBackupSettingsSection';
import { PollingSettingsSection } from './settings-panel/PollingSettingsSection';
import { PrometheusSettingsSection } from './settings-panel/PrometheusSettingsSection';
import { SavedIndicator } from './settings-panel/SavedIndicator';
import { SettingsSection } from './settings-panel/SettingsSection';
import { SNMPDebugSettingsSection } from './settings-panel/SNMPDebugSettingsSection';
import {
  DEFAULT_SNMP_DEBUG_SETTINGS,
  PRESET_VALUES,
  SNMP_DEBUG_SETTINGS,
  type SNMPDebugSetting,
  type SNMPDebugSettingKey,
  WORKER_SETTINGS,
  type WorkerSetting,
  type WorkerSettingKey,
} from './settings-panel/settingsConstants';
import { controlClass, fieldLabelClass } from './settings-panel/settingsPanelStyles';

const DEFAULT_NETWORK_PROBE_PORTS = '22,8291,80,443';
const SNMP_DEBUG_SETTING_MAP = new Map<SNMPDebugSettingKey, SNMPDebugSetting>(
  SNMP_DEBUG_SETTINGS.map((setting) => [setting.key, setting]),
);

/** Props for the admin settings container; changes notify parents that runtime config may need refresh. */
interface SettingsPanelProps {
  onSettingsChange?: (changed?: { timezone?: string }) => void;
}

function normalizeNetworkProbePorts(value: string): { value: string; error: string | null } {
  const trimmed = value.trim();
  if (trimmed === '') {
    return { value: '', error: 'Ports must be between 1 and 65535' };
  }

  const ports: number[] = [];
  const seen = new Set<number>();
  for (const part of trimmed.split(',')) {
    const segment = part.trim();
    if (!/^\d+$/.test(segment)) {
      return { value: '', error: 'Ports must be between 1 and 65535' };
    }
    const port = Number(segment);
    if (port < 1 || port > 65535) {
      return { value: '', error: 'Ports must be between 1 and 65535' };
    }
    if (!seen.has(port)) {
      seen.add(port);
      ports.push(port);
    }
  }

  return { value: ports.join(','), error: null };
}

/** Validates numeric tuning settings before scheduling an autosave request. */
function validateIntegerRange(value: string, min: number, max: number): string | null {
  const trimmed = value.trim();
  if (!/^\d+$/.test(trimmed)) return 'Must be a valid integer';
  const parsed = parseInt(trimmed, 10);
  if (parsed < min || parsed > max) return `Must be between ${min} and ${max}`;
  return null;
}

const ProfilesSectionContent = memo(function ProfilesSectionContent() {
  return (
    <div className="grid gap-5">
      <div data-testid="snmp-profile-well" className="rounded-lg bg-surface-container-high p-3">
        <SNMPProfileManager />
      </div>
      <div
        data-testid="credential-profile-well"
        className="rounded-lg bg-surface-container-high p-3"
      >
        <CredentialProfileManager />
      </div>
      <div
        data-testid="grafana-profile-well"
        className="min-w-0 overflow-hidden rounded-lg bg-surface-container-high p-3"
      >
        <GrafanaDashboardProfileManager />
      </div>
    </div>
  );
});

const InstanceBackupCollapsibleSection = memo(function InstanceBackupCollapsibleSection({
  open,
  onToggle,
}: {
  open: boolean;
  onToggle: () => void;
}) {
  return (
    <div className="rounded-lg bg-surface-container-high p-3">
      <button
        type="button"
        aria-expanded={open}
        onClick={onToggle}
        className="flex w-full items-center justify-between gap-3 rounded-md px-1 py-1 text-left transition-colors hover:text-on-bg"
      >
        <span>
          <span className="block text-sm font-semibold text-on-bg">Instance Backups</span>
          <span className="block text-xs text-on-bg-secondary">
            Export and restore application-level backup archives.
          </span>
        </span>
        <MaterialIcon
          name={open ? 'expand_less' : 'expand_more'}
          className="text-on-bg-secondary"
        />
      </button>
      {open && (
        <div className="mt-4">
          <InstanceBackupManager />
        </div>
      )}
    </div>
  );
});

/**
 * Renders admin-level settings and owns fetch, validation, debounced autosave, and saved indicators.
 * Profile managers and section components handle presentation while this container persists setting keys.
 */
export function SettingsPanel({ onSettingsChange }: SettingsPanelProps) {
  const [settingsLoading, setSettingsLoading] = useState(true);
  const [settingsLoadError, setSettingsLoadError] = useState<string | null>(null);
  const [pollingValue, setPollingValue] = useState('60');
  const [customPolling, setCustomPolling] = useState('');
  const [networkProbePorts, setNetworkProbePorts] = useState(DEFAULT_NETWORK_PROBE_PORTS);
  const [prometheusUrl, setPrometheusUrl] = useState('');
  const [timezone, setTimezone] = useState('UTC');
  const [topologyDiscoveryDefaultMode, setTopologyDiscoveryDefaultMode] =
    useState<TopologyDiscoveryMode>('lldp_cdp');
  const [runtimeInfo, setRuntimeInfo] = useState<HealthRuntime | null>(null);
  const [runtimeError, setRuntimeError] = useState(false);
  const [backupSectionOpen, setBackupSectionOpen] = useState(false);
  const [deviceBackupSectionOpen, setDeviceBackupSectionOpen] = useState(false);
  const [deviceBackupInterval, setDeviceBackupInterval] = useState('0');
  const [deviceBackupRetention, setDeviceBackupRetention] = useState('5');
  const [bridgePort, setBridgePort] = useState('1337');
  const [workerSectionOpen, setWorkerSectionOpen] = useState(false);
  const [snmpDebugSectionOpen, setSNMPDebugSectionOpen] = useState(false);
  const [tuningSettings, setTuningSettings] = useState<Record<SNMPDebugSettingKey, string>>(
    DEFAULT_SNMP_DEBUG_SETTINGS,
  );
  const [fieldErrors, setFieldErrors] = useState<Record<string, string>>({});
  const autosave = useSettingAutosave(updateSetting);
  const { save: autosaveSetting, cancel: cancelAutosaveSetting } = autosave;

  const controlsDisabled = settingsLoading || settingsLoadError !== null;
  const loadSeqRef = useRef(0);
  const mountedRef = useRef(false);
  const controlsDisabledRef = useRef(controlsDisabled);
  controlsDisabledRef.current = controlsDisabled;
  const customPollingRef = useRef(customPolling);
  customPollingRef.current = customPolling;
  const networkProbePortsRef = useRef(networkProbePorts);
  networkProbePortsRef.current = networkProbePorts;
  const prometheusUrlRef = useRef(prometheusUrl);
  prometheusUrlRef.current = prometheusUrl;
  const bridgePortRef = useRef(bridgePort);
  bridgePortRef.current = bridgePort;
  const tuningSettingsRef = useRef(tuningSettings);
  tuningSettingsRef.current = tuningSettings;
  const onSettingsChangeRef = useRef(onSettingsChange);
  onSettingsChangeRef.current = onSettingsChange;

  const isSaved = (key: string) => autosave.states[key]?.status === 'saved';

  const saveErrors = useMemo(() => {
    const errors: Array<{ key: string; message: string }> = [];
    for (const [key, state] of Object.entries(autosave.states)) {
      if (state.error) {
        errors.push({ key, message: state.error });
      }
    }
    return errors;
  }, [autosave.states]);

  const workerSettings = useMemo<Record<WorkerSettingKey, string>>(
    () => ({
      polling_essential_workers: tuningSettings.polling_essential_workers,
      snmp_worker_pool_performance_size: tuningSettings.snmp_worker_pool_performance_size,
      snmp_worker_pool_operational_size: tuningSettings.snmp_worker_pool_operational_size,
      snmp_worker_pool_static_size: tuningSettings.snmp_worker_pool_static_size,
      polling_max_workers_per_device: tuningSettings.polling_max_workers_per_device,
      polling_max_workers_per_site: tuningSettings.polling_max_workers_per_site,
      polling_max_workers_per_subnet: tuningSettings.polling_max_workers_per_subnet,
      polling_max_inflight_per_snmp_profile: tuningSettings.polling_max_inflight_per_snmp_profile,
    }),
    [
      tuningSettings.polling_essential_workers,
      tuningSettings.snmp_worker_pool_performance_size,
      tuningSettings.snmp_worker_pool_operational_size,
      tuningSettings.snmp_worker_pool_static_size,
      tuningSettings.polling_max_workers_per_device,
      tuningSettings.polling_max_workers_per_site,
      tuningSettings.polling_max_workers_per_subnet,
      tuningSettings.polling_max_inflight_per_snmp_profile,
    ],
  );

  const savedWorkerMask = WORKER_SETTINGS.map((setting) =>
    autosave.states[setting.key]?.status === 'saved' ? '1' : '0',
  ).join('');
  const savedWorkerSettings = useMemo(() => {
    const next = {} as Record<WorkerSettingKey, boolean>;
    for (let index = 0; index < WORKER_SETTINGS.length; index += 1) {
      next[WORKER_SETTINGS[index].key] = savedWorkerMask[index] === '1';
    }
    return next;
  }, [savedWorkerMask]);

  const savedSNMPDebugMask = SNMP_DEBUG_SETTINGS.map((setting) =>
    autosave.states[setting.key]?.status === 'saved' ? '1' : '0',
  ).join('');
  const savedSNMPDebugSettings = useMemo(() => {
    const next = {} as Record<SNMPDebugSettingKey, boolean>;
    for (let index = 0; index < SNMP_DEBUG_SETTINGS.length; index += 1) {
      next[SNMP_DEBUG_SETTINGS[index].key] = savedSNMPDebugMask[index] === '1';
    }
    return next;
  }, [savedSNMPDebugMask]);

  const workerFieldErrors = useMemo(() => {
    const next: Partial<Record<WorkerSettingKey, string>> = {};
    for (const setting of WORKER_SETTINGS) {
      if (fieldErrors[setting.key]) {
        next[setting.key] = fieldErrors[setting.key];
      }
    }
    return next;
  }, [fieldErrors]);

  const snmpDebugFieldErrors = useMemo(() => {
    const next: Partial<Record<SNMPDebugSettingKey, string>> = {};
    for (const setting of SNMP_DEBUG_SETTINGS) {
      if (fieldErrors[setting.key]) {
        next[setting.key] = fieldErrors[setting.key];
      }
    }
    return next;
  }, [fieldErrors]);

  const loadSettings = useCallback(() => {
    const seq = ++loadSeqRef.current;
    setSettingsLoading(true);
    setSettingsLoadError(null);

    fetchSettingsWithMetadata()
      .then(({ data: settings }) => {
        if (!mountedRef.current || seq !== loadSeqRef.current) return;
        const interval = settings['polling_interval_seconds'] ?? '60';
        if (PRESET_VALUES.has(interval)) {
          setPollingValue(interval);
          setCustomPolling('');
        } else {
          setPollingValue('custom');
          setCustomPolling(interval);
        }
        setNetworkProbePorts(settings['network_probe_ports'] ?? DEFAULT_NETWORK_PROBE_PORTS);
        setPrometheusUrl(settings['prometheus_url'] ?? '');
        setTimezone(settings['timezone'] || 'UTC');
        setTopologyDiscoveryDefaultMode(
          (settings['topology_discovery_default_mode'] as TopologyDiscoveryMode | undefined) ??
            'lldp_cdp',
        );
        setDeviceBackupInterval(settings['device_backup_interval_hours'] ?? '0');
        setDeviceBackupRetention(settings['device_backup_retention_count'] ?? '5');
        setBridgePort(settings['bridge_port'] ?? '1337');
        setTuningSettings(() => {
          const next = { ...DEFAULT_SNMP_DEBUG_SETTINGS };
          for (const setting of SNMP_DEBUG_SETTINGS) {
            next[setting.key] = settings[setting.key] ?? setting.defaultValue;
          }
          return next;
        });
        setSettingsLoading(false);
      })
      .catch((error: unknown) => {
        if (!mountedRef.current || seq !== loadSeqRef.current) return;
        setSettingsLoadError(
          error instanceof Error && error.message.trim()
            ? error.message
            : 'Failed to load settings. Please try again.',
        );
        setSettingsLoading(false);
      });
  }, []);

  useEffect(() => {
    mountedRef.current = true;
    loadSettings();
    let active = true;
    fetchHealthRuntime().then(
      (runtime) => {
        if (active) setRuntimeInfo(runtime);
      },
      () => {
        if (active) setRuntimeError(true);
      },
    );
    return () => {
      mountedRef.current = false;
      active = false;
      loadSeqRef.current += 1;
    };
  }, [loadSettings]);

  /** Stores validation errors by stable field key and removes entries when fields become valid. */
  const setFieldError = useCallback((field: string, error: string | null) => {
    setFieldErrors((prev) => {
      if (error) {
        if (prev[field] === error) return prev;
        return { ...prev, [field]: error };
      }
      if (!(field in prev)) return prev;
      const next = { ...prev };
      delete next[field];
      return next;
    });
  }, []);

  /** Debounces tuning setting persistence across the single shared worker/SNMP-debug map. */
  const handleTuningSettingChange = useCallback(
    (key: SNMPDebugSettingKey, value: string) => {
      if (controlsDisabledRef.current) return;
      const setting = SNMP_DEBUG_SETTING_MAP.get(key);
      if (!setting) return;
      setTuningSettings((prev) => ({ ...prev, [key]: value }));
      const err = validateIntegerRange(value, setting.min, setting.max);
      if (err) {
        cancelAutosaveSetting(key);
        setFieldError(key, err);
        return;
      }

      setFieldError(key, null);
      const normalized = String(parseInt(value.trim(), 10));
      autosaveSetting(key, normalized);
    },
    [autosaveSetting, cancelAutosaveSetting, setFieldError],
  );

  const handleWorkerSettingChange = useCallback(
    (key: WorkerSettingKey, value: string) => {
      handleTuningSettingChange(key, value);
    },
    [handleTuningSettingChange],
  );

  const handleTuningSettingBlur = useCallback(
    (setting: WorkerSetting | SNMPDebugSetting) => {
      setFieldError(
        setting.key,
        validateIntegerRange(tuningSettingsRef.current[setting.key], setting.min, setting.max),
      );
    },
    [setFieldError],
  );

  /** Debounces polling interval persistence after enforcing the global allowed range. */
  const schedulePollingUpdate = useCallback(
    (rawValue: string) => {
      const trimmed = rawValue.trim();
      const numVal = parseInt(trimmed, 10);
      if (!/^\d+$/.test(trimmed) || numVal < 5 || numVal > 3600) {
        cancelAutosaveSetting('polling_interval_seconds');
        return;
      }
      autosaveSetting('polling_interval_seconds', String(numVal));
    },
    [autosaveSetting, cancelAutosaveSetting],
  );

  /** Debounces trimmed Prometheus URL persistence while treating empty/whitespace as disabled. */
  const schedulePrometheusUpdate = useCallback(
    (value: string) => {
      const trimmed = value.trim();
      if (trimmed !== '') {
        const err = validateURL(trimmed, 'Prometheus URL');
        if (err) {
          cancelAutosaveSetting('prometheus_url');
          setFieldError('prometheusUrl', err);
          return;
        }
      }
      autosaveSetting('prometheus_url', trimmed);
    },
    [autosaveSetting, cancelAutosaveSetting, setFieldError],
  );

  /** Persists only supported device-backup interval values so the scheduler receives known cadences. */
  const handleDeviceIntervalChange = useCallback(
    (value: string) => {
      if (controlsDisabledRef.current) return;
      const err = validateIntervalAllowlist(value);
      if (err) {
        cancelAutosaveSetting('device_backup_interval_hours');
        setFieldError('deviceBackupInterval', err);
        setDeviceBackupInterval(value);
        return;
      }
      setFieldError('deviceBackupInterval', null);
      setDeviceBackupInterval(value);
      autosaveSetting('device_backup_interval_hours', value);
    },
    [autosaveSetting, cancelAutosaveSetting, setFieldError],
  );

  /** Debounces device-backup retention persistence after normalizing to an integer string. */
  const handleDeviceRetentionChange = useCallback(
    (value: string) => {
      if (controlsDisabledRef.current) return;
      const err = validateRetentionCount(value);
      if (err) {
        cancelAutosaveSetting('device_backup_retention_count');
        setFieldError('deviceBackupRetention', err);
        setDeviceBackupRetention(value);
        return;
      }
      setFieldError('deviceBackupRetention', null);
      setDeviceBackupRetention(value);
      const num = parseInt(value, 10);
      autosaveSetting('device_backup_retention_count', String(num));
    },
    [autosaveSetting, cancelAutosaveSetting, setFieldError],
  );

  /** Debounces bridge port persistence and keeps invalid port text visible for correction. */
  const handleBridgePortChange = useCallback(
    (value: string) => {
      if (controlsDisabledRef.current) return;
      setBridgePort(value);
      setFieldError('bridgePort', null);
      const trimmed = value.trim();
      const num = parseInt(trimmed, 10);
      if (!/^\d+$/.test(trimmed) || num < 1 || num > 65535) {
        cancelAutosaveSetting('bridge_port');
        setFieldError('bridgePort', 'Bridge port must be an integer between 1 and 65535');
        return;
      }
      autosaveSetting('bridge_port', String(num));
    },
    [autosaveSetting, cancelAutosaveSetting, setFieldError],
  );

  /** Applies a preset polling cadence immediately while custom values wait for the custom input. */
  const handlePollingPresetChange = useCallback(
    (value: string) => {
      if (controlsDisabledRef.current) return;
      setPollingValue(value);
      if (value !== 'custom') {
        setFieldError('customPolling', null);
        schedulePollingUpdate(value);
      } else {
        cancelAutosaveSetting('polling_interval_seconds');
      }
    },
    [cancelAutosaveSetting, schedulePollingUpdate, setFieldError],
  );

  const handleCustomPollingChange = useCallback(
    (value: string) => {
      if (controlsDisabledRef.current) return;
      setCustomPolling(value);
      const trimmed = value.trim();
      const num = parseInt(trimmed, 10);
      if (!/^\d+$/.test(trimmed) || num < 5 || num > 3600) {
        cancelAutosaveSetting('polling_interval_seconds');
        setFieldError('customPolling', 'Polling interval must be between 5 and 3600 seconds');
        return;
      }
      setFieldError('customPolling', null);
      autosaveSetting('polling_interval_seconds', String(num));
    },
    [autosaveSetting, cancelAutosaveSetting, setFieldError],
  );

  const handleNetworkProbePortsChange = useCallback(
    (value: string) => {
      if (controlsDisabledRef.current) return;
      setNetworkProbePorts(value);
      setFieldError('networkProbePorts', null);
      cancelAutosaveSetting('network_probe_ports');
    },
    [cancelAutosaveSetting, setFieldError],
  );

  const handleNetworkProbePortsBlur = useCallback(() => {
    if (controlsDisabledRef.current) return;
    const normalized = normalizeNetworkProbePorts(networkProbePortsRef.current);
    if (normalized.error) {
      setFieldError('networkProbePorts', normalized.error);
      return;
    }
    setFieldError('networkProbePorts', null);
    setNetworkProbePorts(normalized.value);
    autosaveSetting('network_probe_ports', normalized.value, { delayMs: 0 });
  }, [autosaveSetting, setFieldError]);

  /** Reports custom polling validation on blur without changing the debounced save contract. */
  const handleCustomPollingBlur = useCallback(() => {
    const trimmed = customPollingRef.current.trim();
    const num = parseInt(trimmed, 10);
    if (!/^\d+$/.test(trimmed) || num < 5 || num > 3600) {
      setFieldError('customPolling', 'Polling interval must be between 5 and 3600 seconds');
    } else {
      setFieldError('customPolling', null);
    }
  }, [setFieldError]);

  const handlePrometheusChange = useCallback(
    (value: string) => {
      if (controlsDisabledRef.current) return;
      setPrometheusUrl(value);
      setFieldError('prometheusUrl', null);
      schedulePrometheusUpdate(value);
    },
    [schedulePrometheusUpdate, setFieldError],
  );

  const handlePrometheusBlur = useCallback(() => {
    const trimmed = prometheusUrlRef.current.trim();
    if (trimmed === '') {
      setFieldError('prometheusUrl', null);
      return;
    }
    setFieldError('prometheusUrl', validateURL(trimmed, 'Prometheus URL'));
  }, [setFieldError]);

  /** Persists timezone immediately because the select only exposes valid IANA timezone values. */
  const handleTimezoneChange = useCallback(
    (value: string) => {
      if (controlsDisabledRef.current) return;
      setTimezone(value);
      autosaveSetting('timezone', value, {
        delayMs: 0,
        onSuccess: () => onSettingsChangeRef.current?.({ timezone: value }),
      });
    },
    [autosaveSetting],
  );

  const handleBridgePortBlur = useCallback(() => {
    const trimmed = bridgePortRef.current.trim();
    const num = parseInt(trimmed, 10);
    if (!/^\d+$/.test(trimmed) || num < 1 || num > 65535) {
      setFieldError('bridgePort', 'Bridge port must be an integer between 1 and 65535');
    } else {
      setFieldError('bridgePort', null);
    }
  }, [setFieldError]);

  const handleToggleWorkerSection = useCallback(() => {
    setWorkerSectionOpen((prev) => !prev);
  }, []);

  const handleToggleSNMPDebugSection = useCallback(() => {
    setSNMPDebugSectionOpen((prev) => !prev);
  }, []);

  const handleToggleDeviceBackupSection = useCallback(() => {
    setDeviceBackupSectionOpen((prev) => !prev);
  }, []);

  const handleToggleBackupSection = useCallback(() => {
    setBackupSectionOpen((prev) => !prev);
  }, []);

  return (
    <div
      data-testid="settings-panel-layout"
      aria-busy={settingsLoading}
      className="grid min-w-0 items-start gap-6 p-4 transition-colors duration-200 lg:grid-cols-2"
    >
      <div data-testid="settings-panel-left-column" className="grid min-w-0 content-start gap-6">
        {settingsLoadError && (
          <div
            role="alert"
            className="flex items-center justify-between gap-3 rounded-md border border-status-down/30 bg-status-down/10 px-3 py-2 text-sm text-status-down"
          >
            <span>{settingsLoadError}</span>
            <button
              type="button"
              onClick={loadSettings}
              className="shrink-0 rounded-md border border-status-down/40 px-2.5 py-1 text-xs font-medium text-status-down transition-colors hover:bg-status-down/10"
            >
              Retry
            </button>
          </div>
        )}
        {saveErrors.length > 0 && (
          <div
            role="alert"
            className="rounded-md bg-status-down/10 px-3 py-2 text-sm text-status-down"
          >
            {saveErrors.length === 1 ? (
              <p>{saveErrors[0].message}</p>
            ) : (
              <ul className="list-disc space-y-1 pl-4">
                {saveErrors.map((entry) => (
                  <li key={entry.key}>{entry.message}</li>
                ))}
              </ul>
            )}
          </div>
        )}
        <SettingsSection
          id="settings-polling-heading"
          title="Polling"
          description="Global collection cadence and worker capacity."
          icon="speed"
          accent="primary"
        >
          <PollingSettingsSection
            pollingValue={pollingValue}
            customPolling={customPolling}
            networkProbePorts={networkProbePorts}
            savedPolling={isSaved('polling_interval_seconds')}
            savedNetworkProbePorts={isSaved('network_probe_ports')}
            customPollingError={fieldErrors.customPolling}
            networkProbePortsError={fieldErrors.networkProbePorts}
            workerSectionOpen={workerSectionOpen}
            workerSettings={workerSettings}
            savedWorkerSettings={savedWorkerSettings}
            fieldErrors={workerFieldErrors}
            disabled={controlsDisabled}
            onPollingPresetChange={handlePollingPresetChange}
            onCustomPollingChange={handleCustomPollingChange}
            onCustomPollingBlur={handleCustomPollingBlur}
            onNetworkProbePortsChange={handleNetworkProbePortsChange}
            onNetworkProbePortsBlur={handleNetworkProbePortsBlur}
            onWorkerSectionToggle={handleToggleWorkerSection}
            onWorkerSettingChange={handleWorkerSettingChange}
            onWorkerSettingBlur={handleTuningSettingBlur}
          />
        </SettingsSection>

        <SettingsSection
          id="settings-snmp-debug-heading"
          title="SNMP Debug"
          description="Runtime SNMP collection timing and concurrency controls."
          icon="tune"
          accent="warning"
        >
          <SNMPDebugSettingsSection
            open={snmpDebugSectionOpen}
            settings={tuningSettings}
            savedSettings={savedSNMPDebugSettings}
            fieldErrors={snmpDebugFieldErrors}
            disabled={controlsDisabled}
            onToggle={handleToggleSNMPDebugSection}
            onSettingChange={handleTuningSettingChange}
            onSettingBlur={handleTuningSettingBlur}
          />
        </SettingsSection>

        <SettingsSection
          id="settings-topology-heading"
          title="Topology"
          description="Default discovery behavior for devices that inherit global policy."
          icon="account_tree"
          accent="secondary"
        >
          <label className="grid gap-1 text-sm" htmlFor="topology-discovery-default">
            <span className="flex items-center justify-between gap-3">
              <span className={fieldLabelClass}>Topology Discovery Default</span>
              <SavedIndicator visible={isSaved('topology_discovery_default_mode')} />
            </span>
            <select
              id="topology-discovery-default"
              aria-label="Topology Discovery Default"
              value={topologyDiscoveryDefaultMode}
              disabled={controlsDisabled}
              onChange={(e) => {
                if (controlsDisabledRef.current) return;
                const nextValue = e.target.value as TopologyDiscoveryMode;
                setTopologyDiscoveryDefaultMode(nextValue);
                autosaveSetting('topology_discovery_default_mode', nextValue, {
                  delayMs: 0,
                  onSuccess: () => onSettingsChangeRef.current?.(),
                });
              }}
              className={controlClass()}
            >
              {TOPOLOGY_DISCOVERY_DEFAULT_OPTIONS.map((option) => (
                <option key={option.value} value={option.value}>
                  {option.label}
                </option>
              ))}
            </select>
          </label>
          <p className="mt-2 text-xs text-on-bg-secondary">
            Applies to devices using the per-device{' '}
            <span className="font-medium">Use global default</span> mode. Current default:{' '}
            <span className="font-medium">
              {formatTopologyDiscoveryMode(topologyDiscoveryDefaultMode)}
            </span>
            .
          </p>
        </SettingsSection>

        <SettingsSection
          id="settings-integrations-heading"
          title="Integrations"
          description="External observability endpoints used by metrics integrations."
          icon="hub"
          accent="primary"
        >
          <PrometheusSettingsSection
            prometheusUrl={prometheusUrl}
            savedPrometheus={isSaved('prometheus_url')}
            prometheusError={fieldErrors.prometheusUrl}
            disabled={controlsDisabled}
            onPrometheusChange={handlePrometheusChange}
            onPrometheusBlur={handlePrometheusBlur}
          />
        </SettingsSection>
      </div>

      <div data-testid="settings-panel-right-column" className="grid min-w-0 content-start gap-6">
        <SettingsSection
          id="settings-bridge-heading"
          title="Bridge & Time"
          description="Local WinBox bridge listener and display timezone."
          icon="settings_ethernet"
          accent="warning"
        >
          <BridgeSettingsSection
            timezone={timezone}
            bridgePort={bridgePort}
            savedTimezone={isSaved('timezone')}
            savedBridgePort={isSaved('bridge_port')}
            bridgePortError={fieldErrors.bridgePort}
            disabled={controlsDisabled}
            onTimezoneChange={handleTimezoneChange}
            onBridgePortChange={handleBridgePortChange}
            onBridgePortBlur={handleBridgePortBlur}
          />
        </SettingsSection>

        <SettingsSection
          id="settings-profiles-heading"
          title="Profiles"
          description="Credential, SNMP, and optional legacy Grafana profiles available to managed devices."
          icon="badge"
          accent="primary"
        >
          <ProfilesSectionContent />
        </SettingsSection>

        <SettingsSection
          id="settings-backups-heading"
          title="Backups"
          description="Device configuration retention and full instance backup tools."
          icon="backup"
          accent="secondary"
        >
          <div className="grid gap-3">
            <DeviceBackupSettingsSection
              open={deviceBackupSectionOpen}
              deviceBackupInterval={deviceBackupInterval}
              deviceBackupRetention={deviceBackupRetention}
              savedDeviceInterval={isSaved('device_backup_interval_hours')}
              savedDeviceRetention={isSaved('device_backup_retention_count')}
              retentionError={fieldErrors.deviceBackupRetention}
              disabled={controlsDisabled}
              onToggle={handleToggleDeviceBackupSection}
              onDeviceIntervalChange={handleDeviceIntervalChange}
              onDeviceRetentionChange={handleDeviceRetentionChange}
            />

            <InstanceBackupCollapsibleSection
              open={backupSectionOpen}
              onToggle={handleToggleBackupSection}
            />
          </div>
        </SettingsSection>

        <SettingsSection
          id="settings-runtime-heading"
          title="Runtime"
          description="Deployment environment for this Theia instance."
          icon="info"
          accent={runtimeInfo?.environment === 'development' ? 'warning' : 'status-up'}
        >
          {runtimeInfo ? (
            <div className="grid gap-3 text-sm">
              <div className="flex flex-wrap items-center gap-2">
                <span
                  className={`rounded px-1.5 py-0.5 text-[10px] font-semibold uppercase tracking-wider ${
                    runtimeInfo.environment === 'development'
                      ? 'bg-warning/15 text-warning'
                      : 'bg-status-up/15 text-status-up'
                  }`}
                >
                  {runtimeInfo.environment}
                </span>
              </div>
            </div>
          ) : runtimeError ? (
            <p className="text-sm text-status-down">Runtime information unavailable</p>
          ) : (
            <p className="text-sm text-on-bg-secondary">Loading runtime information</p>
          )}
        </SettingsSection>
      </div>
    </div>
  );
}
