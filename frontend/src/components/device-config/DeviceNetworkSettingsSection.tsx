/**
 * Renders device network settings section controls within the device configuration workflow.
 * Keeps this section focused on one editable device responsibility.
 */
import type { ReactNode } from 'react';
import { useEffect, useState } from 'react';
import { checkPrometheusHealth, fetchSNMPProfiles } from '../../api/client';
import type { Device, MetricsSource, SNMPProfile } from '../../types/api';
import { createAsyncStaleGuard } from '../../utils/asyncStaleGuard';
import { MAX_STRING_LENGTH, validateMaxLength } from '../../utils/validation';
import { AdditionalAddressesEditor } from '../forms/AdditionalAddressesEditor';
import { type DeviceFormModel, formatPrometheusOptionLabel } from '../forms/deviceFormModels';
import { validateProbePorts } from '../forms/deviceFormSubmitters';
import { SnmpCredentialsFields } from '../forms/SnmpCredentialsFields';
import { VendorSelect } from '../forms/VendorSelect';

interface DeviceNetworkSettingsSectionProps {
  device: Device;
  form: DeviceFormModel;
  readOnly?: boolean;
  isVirtual?: boolean;
  fieldErrors: Record<string, string>;
  children?: ReactNode;
  onFormChange: (update: Partial<DeviceFormModel>) => void;
  onPrometheusChange: (update: Partial<DeviceFormModel['prometheus']>) => void;
  onSnmpChange: (update: Partial<DeviceFormModel['snmp']>) => void;
  onFieldError: (field: string, err: string | null) => void;
  onSNMPProfileSelected: (profileId: string) => void;
}

/** Renders the DeviceNetworkSettingsSection component within the device configuration workflow. */
export function DeviceNetworkSettingsSection({
  device,
  form,
  readOnly = false,
  isVirtual,
  fieldErrors,
  children,
  onFormChange,
  onPrometheusChange,
  onSnmpChange,
  onFieldError,
  onSNMPProfileSelected,
}: DeviceNetworkSettingsSectionProps) {
  const [profiles, setProfiles] = useState<SNMPProfile[]>([]);
  const [prometheusAvailable, setPrometheusAvailable] = useState<boolean | null>(null);
  const usesPrometheus =
    form.metricsMode === 'prometheus' || form.metricsMode === 'prometheus_snmp_fallback';
  const usesSNMP = form.metricsMode === 'snmp' || form.metricsMode === 'prometheus_snmp_fallback';

  useEffect(() => {
    if (isVirtual) {
      setProfiles([]);
      setPrometheusAvailable(null);
      return;
    }

    const staleGuard = createAsyncStaleGuard();
    const controller = new AbortController();
    fetchSNMPProfiles(controller.signal)
      .then((nextProfiles) => {
        staleGuard.run(() => setProfiles(nextProfiles));
      })
      .catch(() => {
        /* non-fatal */
      });
    checkPrometheusHealth(controller.signal)
      .then((result) => {
        staleGuard.run(() => setPrometheusAvailable(result.enabled !== false && result.available));
      })
      .catch(() => {
        staleGuard.run(() => setPrometheusAvailable(false));
      });

    return () => {
      staleGuard.cancel();
      controller.abort();
    };
  }, [isVirtual]);

  if (isVirtual) {
    return <>{children}</>;
  }

  function handlePrometheusLabelValueBlur() {
    onFieldError(
      'prometheusLabelValue',
      validateMaxLength(form.prometheus.labelValue, MAX_STRING_LENGTH, 'Label value'),
    );
  }

  const prometheusDisabled = prometheusAvailable !== true;

  return (
    <>
      <VendorSelect
        value={form.vendor}
        disabled={readOnly}
        onChange={(vendor) => onFormChange({ vendor })}
      />

      <div className="space-y-1">
        <label htmlFor="device-config-probe-ports" className="text-xs text-on-bg-secondary">
          Probe ports
        </label>
        <input
          id="device-config-probe-ports"
          aria-label="Probe ports"
          type="text"
          value={form.probePorts}
          disabled={readOnly}
          onChange={(e) => {
            onFormChange({ probePorts: e.target.value });
            onFieldError('probePorts', null);
          }}
          onBlur={() => onFieldError('probePorts', validateProbePorts(form.probePorts))}
          placeholder="22,8291"
          className={`w-full rounded-lg border bg-elevated px-3 py-2 text-sm text-on-bg placeholder-on-bg-muted focus:border-primary focus:ring-1 focus:ring-primary/30 focus:outline-none disabled:cursor-not-allowed disabled:opacity-60${fieldErrors['probePorts'] ? ' border-status-down' : ' border-outline-subtle'}`}
        />
        {fieldErrors['probePorts'] && (
          <p className="mt-1 text-xs text-status-down">{fieldErrors['probePorts']}</p>
        )}
      </div>

      <AdditionalAddressesEditor
        addresses={form.additionalAddresses}
        fieldErrors={fieldErrors}
        disabled={readOnly}
        idPrefix="device-config-additional-address"
        rowTestIdPrefix="device-config-additional-address-row"
        onAddressesChange={(additionalAddresses) => onFormChange({ additionalAddresses })}
        onFieldError={onFieldError}
      />

      {children}

      {prometheusAvailable === false && (
        <p className="rounded-lg border border-warning/30 bg-warning/10 px-3 py-2 text-xs text-warning">
          Prometheus is not configured or unreachable. Only SNMP Direct is available.
        </p>
      )}

      <div className="space-y-1">
        <label className="text-xs font-medium uppercase tracking-widest text-on-bg-secondary">
          Metrics Source
        </label>
        <select
          value={form.metricsMode}
          disabled={readOnly}
          onChange={(e) => {
            const val = e.target.value as 'prometheus' | 'snmp' | 'prometheus_snmp_fallback';
            if (
              (val === 'prometheus' || val === 'prometheus_snmp_fallback') &&
              prometheusAvailable !== true
            ) {
              return;
            }
            onFormChange({ metricsMode: val as MetricsSource });
          }}
          className="w-full rounded-lg border border-outline-subtle bg-elevated px-3 py-2 text-sm text-on-bg focus:border-primary focus:ring-1 focus:ring-primary/30 focus:outline-none disabled:cursor-not-allowed disabled:opacity-60"
        >
          <option value="snmp">SNMP Direct</option>
          <option value="prometheus" disabled={prometheusDisabled}>
            {formatPrometheusOptionLabel('Prometheus', prometheusAvailable)}
          </option>
          <option value="prometheus_snmp_fallback" disabled={prometheusDisabled}>
            {formatPrometheusOptionLabel('Prometheus + SNMP Fallback', prometheusAvailable)}
          </option>
        </select>
        {form.metricsMode === 'prometheus' && (
          <p className="text-xs text-on-bg-secondary">
            Metrics from Prometheus only. No fallback if Prometheus is unreachable.
          </p>
        )}
        {form.metricsMode === 'prometheus_snmp_fallback' && (
          <p className="text-xs text-on-bg-secondary">
            Falls back to SNMP if Prometheus is unavailable or has no data for this device.
          </p>
        )}
      </div>

      {usesPrometheus && (
        <div className="space-y-2 bg-surface-high rounded-lg p-3">
          <p className="text-xs font-medium uppercase tracking-widest text-on-bg-secondary">
            Prometheus Target
          </p>
          <div className="space-y-1">
            <label className="text-xs text-on-bg-secondary">Label</label>
            <select
              value={form.prometheus.labelName}
              disabled={readOnly}
              onChange={(e) => onPrometheusChange({ labelName: e.target.value })}
              className="w-full rounded-lg border border-outline-subtle bg-elevated px-3 py-2 text-sm text-on-bg focus:border-primary focus:ring-1 focus:ring-primary/30 focus:outline-none disabled:cursor-not-allowed disabled:opacity-60"
            >
              <option value="instance">instance (IP address)</option>
              <option value="identity">identity</option>
              <option value="vendor">vendor</option>
            </select>
          </div>
          <div className="space-y-1">
            <label className="text-xs text-on-bg-secondary">
              Value
              {form.prometheus.labelName === 'instance' ? ' (defaults to IP if blank)' : ''}
            </label>
            <input
              type="text"
              value={form.prometheus.labelValue}
              disabled={readOnly}
              onChange={(e) => {
                onPrometheusChange({ labelValue: e.target.value });
                onFieldError('prometheusLabelValue', null);
              }}
              onBlur={handlePrometheusLabelValueBlur}
              placeholder={
                form.prometheus.labelName === 'instance' ? form.ip || device.ip : 'e.g. my-router'
              }
              className={`w-full rounded-lg border bg-elevated px-3 py-2 text-sm text-on-bg placeholder-on-bg-muted focus:border-primary focus:ring-1 focus:ring-primary/30 focus:outline-none disabled:cursor-not-allowed disabled:opacity-60${fieldErrors['prometheusLabelValue'] ? ' border-status-down' : ' border-outline-subtle'}`}
            />
            {fieldErrors['prometheusLabelValue'] && (
              <p className="mt-1 text-xs text-status-down">{fieldErrors['prometheusLabelValue']}</p>
            )}
          </div>
        </div>
      )}

      {usesSNMP && (
        <SnmpCredentialsFields
          variant="edit"
          snmp={form.snmp}
          profiles={profiles}
          fieldErrors={fieldErrors}
          disabled={readOnly}
          onSnmpChange={onSnmpChange}
          onFieldError={onFieldError}
          onProfileSelected={onSNMPProfileSelected}
        />
      )}
    </>
  );
}
