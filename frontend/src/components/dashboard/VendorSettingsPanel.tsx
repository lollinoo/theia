/**
 * Defines vendor settings panel behavior for the operations dashboard.
 * Keeps table, backup, and device-management responsibilities isolated by module.
 */
import { useEffect, useId, useRef, useState } from 'react';
import { fetchVendorConfig, updateVendorConfig } from '../../api/client';
import type { VendorConfig } from '../../types/api';

interface VendorSettingsPanelProps {
  vendorName?: string;
}

function parseTemperatureScale(raw: string): { value: number | null; error: string } {
  const trimmed = raw.trim();
  if (trimmed === '') {
    return { value: null, error: 'Temperature scale is required' };
  }
  const parsed = Number(trimmed);
  if (!Number.isFinite(parsed) || parsed < 0) {
    return { value: null, error: 'Temperature scale must be a non-negative number' };
  }
  return { value: parsed, error: '' };
}

/** Renders the VendorSettingsPanel component within the operations dashboard. */
export function VendorSettingsPanel({ vendorName = 'mikrotik' }: VendorSettingsPanelProps) {
  const [vendor, setVendor] = useState<VendorConfig | null>(null);
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [saved, setSaved] = useState(false);
  const [error, setError] = useState('');
  const [scaleError, setScaleError] = useState('');

  // Prometheus queries
  const [promCpu, setPromCpu] = useState('');
  const [promMemory, setPromMemory] = useState('');
  const [promTemp, setPromTemp] = useState('');
  const [promUptime, setPromUptime] = useState('');

  // SNMP OIDs
  const [snmpTempOid, setSnmpTempOid] = useState('');
  const [snmpTempScaleDraft, setSnmpTempScaleDraft] = useState('0.1');
  const [snmpCpuOid, setSnmpCpuOid] = useState('');
  const [snmpMemUsedOid, setSnmpMemUsedOid] = useState('');
  const [snmpMemTotalOid, setSnmpMemTotalOid] = useState('');

  const mountedRef = useRef(false);
  const activeVendorRef = useRef(vendorName);
  const saveRequestSeqRef = useRef(0);
  const savedTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const fieldIdPrefix = useId();

  const clearSavedTimer = () => {
    if (savedTimerRef.current !== null) {
      clearTimeout(savedTimerRef.current);
      savedTimerRef.current = null;
    }
  };

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      clearSavedTimer();
    };
  }, []);

  useEffect(() => {
    let cancelled = false;
    activeVendorRef.current = vendorName;
    saveRequestSeqRef.current += 1;
    clearSavedTimer();

    setLoading(true);
    setVendor(null);
    setSaving(false);
    setSaved(false);
    setError('');
    setScaleError('');

    fetchVendorConfig(vendorName)
      .then((v) => {
        if (cancelled || !mountedRef.current || activeVendorRef.current !== vendorName) {
          return;
        }
        setVendor(v);
        const c = v.config;
        // Prometheus
        setPromCpu(c.metrics.prometheus.cpu || '');
        setPromMemory(c.metrics.prometheus.memory || '');
        setPromTemp(c.metrics.prometheus.temperature || '');
        setPromUptime(c.metrics.prometheus.uptime || '');
        // SNMP
        setSnmpTempOid(c.snmp.temperature_oid || '');
        setSnmpTempScaleDraft(String(c.snmp.temperature_scale ?? 0));
        setSnmpCpuOid(c.snmp.cpu_oid || '');
        setSnmpMemUsedOid(c.snmp.memory_used_oid || '');
        setSnmpMemTotalOid(c.snmp.memory_total_oid || '');
      })
      .catch((err) => {
        if (cancelled || !mountedRef.current || activeVendorRef.current !== vendorName) {
          return;
        }
        setError(err instanceof Error ? err.message : 'Failed to load vendor config');
      })
      .finally(() => {
        if (!cancelled && mountedRef.current && activeVendorRef.current === vendorName) {
          setLoading(false);
        }
      });

    return () => {
      cancelled = true;
    };
  }, [vendorName]);

  const handleSave = async () => {
    if (!vendor || saving) return;
    const parsedScale = parseTemperatureScale(snmpTempScaleDraft);
    if (parsedScale.value === null) {
      setScaleError(parsedScale.error);
      return;
    }

    const requestedVendor = vendorName;
    const requestSeq = ++saveRequestSeqRef.current;
    clearSavedTimer();
    setSaving(true);
    setError('');
    setScaleError('');
    setSaved(false);
    try {
      const updated: VendorConfig['config'] = {
        ...vendor.config,
        metrics: {
          prometheus: {
            cpu: promCpu,
            memory: promMemory,
            temperature: promTemp,
            uptime: promUptime,
          },
        },
        snmp: {
          temperature_oid: snmpTempOid,
          temperature_scale: parsedScale.value,
          cpu_oid: snmpCpuOid,
          memory_used_oid: snmpMemUsedOid,
          memory_total_oid: snmpMemTotalOid,
        },
        backup: vendor.config.backup,
      };
      const result = await updateVendorConfig(requestedVendor, updated);
      if (
        !mountedRef.current ||
        activeVendorRef.current !== requestedVendor ||
        saveRequestSeqRef.current !== requestSeq
      ) {
        return;
      }
      setVendor(result);
      setSnmpTempScaleDraft(String(result.config.snmp.temperature_scale ?? parsedScale.value));
      setSaved(true);
      savedTimerRef.current = setTimeout(() => {
        if (mountedRef.current) {
          setSaved(false);
        }
        savedTimerRef.current = null;
      }, 3000);
    } catch (err) {
      if (
        !mountedRef.current ||
        activeVendorRef.current !== requestedVendor ||
        saveRequestSeqRef.current !== requestSeq
      ) {
        return;
      }
      setError(err instanceof Error ? err.message : 'Failed to save');
    } finally {
      if (
        mountedRef.current &&
        activeVendorRef.current === requestedVendor &&
        saveRequestSeqRef.current === requestSeq
      ) {
        setSaving(false);
      }
    }
  };

  const inputClass =
    'w-full rounded-md border border-outline-subtle bg-elevated px-2 py-1.5 text-xs text-on-bg font-mono placeholder-on-bg-muted focus:border-primary focus:ring-1 focus:ring-primary/30 focus:outline-none transition-colors';
  const textareaClass = inputClass + ' min-h-[60px] resize-y';
  const labelClass = 'text-[10px] text-on-bg-secondary font-medium';

  if (loading) {
    return <div className="text-xs text-on-bg-secondary p-4">Loading vendor settings...</div>;
  }

  if (!vendor) {
    if (error) {
      return (
        <div className="p-4">
          <div
            role="alert"
            className="rounded-md border border-status-down/20 bg-status-down/5 p-3 text-xs text-status-down"
          >
            {error}
          </div>
        </div>
      );
    }
    return <div className="text-xs text-on-bg-secondary p-4">Vendor not found</div>;
  }

  return (
    <div className="space-y-5 p-4 transition-colors duration-200">
      <div className="text-sm font-medium text-on-bg">{vendor.display_name} Settings</div>

      {/* Prometheus Queries */}
      <div className="space-y-3">
        <div className="text-xs font-medium text-on-bg-secondary uppercase tracking-[0.12em]">
          Prometheus Queries
        </div>
        <p className="text-[10px] text-on-bg-secondary/70">
          Use <code className="bg-elevated px-1 rounded">%[1]s</code> for label name and{' '}
          <code className="bg-elevated px-1 rounded">%[2]s</code> for label value.
        </p>
        <div className="space-y-2">
          <div>
            <label htmlFor={`${fieldIdPrefix}-prom-cpu`} className={labelClass}>
              CPU
            </label>
            <textarea
              id={`${fieldIdPrefix}-prom-cpu`}
              value={promCpu}
              onChange={(e) => setPromCpu(e.target.value)}
              className={textareaClass}
            />
          </div>
          <div>
            <label htmlFor={`${fieldIdPrefix}-prom-memory`} className={labelClass}>
              Memory
            </label>
            <textarea
              id={`${fieldIdPrefix}-prom-memory`}
              value={promMemory}
              onChange={(e) => setPromMemory(e.target.value)}
              className={textareaClass}
            />
          </div>
          <div>
            <label htmlFor={`${fieldIdPrefix}-prom-temp`} className={labelClass}>
              Temperature
            </label>
            <textarea
              id={`${fieldIdPrefix}-prom-temp`}
              value={promTemp}
              onChange={(e) => setPromTemp(e.target.value)}
              className={textareaClass}
            />
          </div>
          <div>
            <label htmlFor={`${fieldIdPrefix}-prom-uptime`} className={labelClass}>
              Uptime
            </label>
            <textarea
              id={`${fieldIdPrefix}-prom-uptime`}
              value={promUptime}
              onChange={(e) => setPromUptime(e.target.value)}
              className={textareaClass}
            />
          </div>
        </div>
      </div>

      {/* SNMP OIDs */}
      <div className="space-y-3">
        <div className="text-xs font-medium text-on-bg-secondary uppercase tracking-[0.12em]">
          SNMP OIDs
        </div>
        <div className="space-y-2">
          <div>
            <label htmlFor={`${fieldIdPrefix}-snmp-temp-oid`} className={labelClass}>
              Temperature OID
            </label>
            <input
              id={`${fieldIdPrefix}-snmp-temp-oid`}
              type="text"
              value={snmpTempOid}
              onChange={(e) => setSnmpTempOid(e.target.value)}
              className={inputClass}
            />
          </div>
          <div>
            <label htmlFor={`${fieldIdPrefix}-snmp-temp-scale`} className={labelClass}>
              Temperature Scale
            </label>
            <input
              id={`${fieldIdPrefix}-snmp-temp-scale`}
              type="text"
              inputMode="decimal"
              value={snmpTempScaleDraft}
              onChange={(e) => {
                const nextValue = e.target.value;
                setSnmpTempScaleDraft(nextValue);
                if (scaleError && parseTemperatureScale(nextValue).value !== null) {
                  setScaleError('');
                }
              }}
              onBlur={() => {
                setScaleError(parseTemperatureScale(snmpTempScaleDraft).error);
              }}
              aria-invalid={scaleError !== ''}
              className={inputClass}
            />
            {scaleError && (
              <p role="alert" className="mt-1 text-[10px] text-status-down">
                {scaleError}
              </p>
            )}
          </div>
          <div>
            <label htmlFor={`${fieldIdPrefix}-snmp-cpu-oid`} className={labelClass}>
              CPU OID
            </label>
            <input
              id={`${fieldIdPrefix}-snmp-cpu-oid`}
              type="text"
              value={snmpCpuOid}
              onChange={(e) => setSnmpCpuOid(e.target.value)}
              className={inputClass}
            />
          </div>
          <div>
            <label htmlFor={`${fieldIdPrefix}-snmp-mem-used-oid`} className={labelClass}>
              Memory Used OID
            </label>
            <input
              id={`${fieldIdPrefix}-snmp-mem-used-oid`}
              type="text"
              value={snmpMemUsedOid}
              onChange={(e) => setSnmpMemUsedOid(e.target.value)}
              className={inputClass}
            />
          </div>
          <div>
            <label htmlFor={`${fieldIdPrefix}-snmp-mem-total-oid`} className={labelClass}>
              Memory Total OID
            </label>
            <input
              id={`${fieldIdPrefix}-snmp-mem-total-oid`}
              type="text"
              value={snmpMemTotalOid}
              onChange={(e) => setSnmpMemTotalOid(e.target.value)}
              className={inputClass}
            />
          </div>
        </div>
      </div>

      {/* Detection (read-only) */}
      <div className="space-y-2">
        <div className="text-xs font-medium text-on-bg-secondary uppercase tracking-[0.12em]">
          Detection (read-only)
        </div>
        <div className="rounded-lg bg-surface-high p-3 text-[10px] text-on-bg-secondary space-y-1">
          <div>
            <span className="font-medium">SysObjectID Prefixes:</span>{' '}
            {vendor.config.detection.sys_object_id_prefixes?.join(', ') || 'none'}
          </div>
          <div>
            <span className="font-medium">SysDescr Patterns:</span>{' '}
            {vendor.config.detection.sys_descr_patterns?.join(', ') || 'none'}
          </div>
        </div>
      </div>

      {/* Actions */}
      {error && (
        <div
          role="alert"
          className="rounded-md border border-status-down/20 bg-status-down/5 p-3 text-xs text-status-down"
        >
          {error}
        </div>
      )}

      <div className="flex gap-2">
        <button
          type="button"
          onClick={() => {
            void handleSave();
          }}
          disabled={saving}
          className="flex-1 rounded-md bg-primary px-3 py-2 text-xs font-medium text-on-primary hover:bg-primary-hover disabled:opacity-50 transition-colors"
        >
          {saving ? 'Saving...' : saved ? 'Saved!' : 'Save Changes'}
        </button>
      </div>
    </div>
  );
}
