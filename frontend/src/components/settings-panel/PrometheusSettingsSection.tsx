/**
 * Defines prometheus settings section behavior for settings screens.
 * Keeps validation, saved-state display, and defaults close to the controls that use them.
 */
import { memo } from 'react';
import { InlineNotice } from '../ui';
import { SavedIndicator } from './SavedIndicator';
import { controlClass, fieldLabelClass } from './settingsPanelStyles';

interface PrometheusSettingsSectionProps {
  prometheusUrl: string;
  savedPrometheus: boolean;
  prometheusError?: string;
  disabled?: boolean;
  onPrometheusChange: (value: string) => void;
  onPrometheusBlur: () => void;
}

/** Renders the PrometheusSettingsSection component within the settings workflow. */
export const PrometheusSettingsSection = memo(function PrometheusSettingsSection({
  prometheusUrl,
  savedPrometheus,
  prometheusError,
  disabled = false,
  onPrometheusChange,
  onPrometheusBlur,
}: PrometheusSettingsSectionProps) {
  return (
    <div className="grid gap-4">
      <label className="grid gap-1 text-sm">
        <span className="flex items-center justify-between gap-3">
          <span className={fieldLabelClass}>Prometheus URL</span>
          <SavedIndicator visible={savedPrometheus} />
        </span>
        <input
          type="url"
          value={prometheusUrl}
          placeholder="http://localhost:9090"
          disabled={disabled}
          onChange={(e) => onPrometheusChange(e.target.value)}
          onBlur={onPrometheusBlur}
          className={controlClass(Boolean(prometheusError))}
        />
        {prometheusError && <span className="text-xs text-status-down">{prometheusError}</span>}
      </label>
      <InlineNotice tone="info">
        Legacy Prometheus URL remains supported for passive alerts and compatibility. Manage bundled
        VictoriaMetrics and external Prometheus, VictoriaMetrics, Loki, or VictoriaLogs backends
        under Monitoring → Datasources.
      </InlineNotice>
    </div>
  );
});
