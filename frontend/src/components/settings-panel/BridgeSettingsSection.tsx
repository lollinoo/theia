/**
 * Defines bridge settings section behavior for settings screens.
 * Keeps validation, saved-state display, and defaults close to the controls that use them.
 */
import { memo, useMemo } from 'react';
import { SavedIndicator } from './SavedIndicator';
import { TIMEZONES } from './settingsConstants';
import { controlClass, fieldLabelClass } from './settingsPanelStyles';

interface BridgeSettingsSectionProps {
  timezone: string;
  bridgePort: string;
  savedTimezone: boolean;
  savedBridgePort: boolean;
  bridgePortError?: string;
  disabled?: boolean;
  onTimezoneChange: (value: string) => void;
  onBridgePortChange: (value: string) => void;
  onBridgePortBlur: () => void;
}

function withCurrentOption(
  options: readonly { label: string; value: string }[],
  current: string,
): readonly { label: string; value: string }[] {
  if (!current || options.some((option) => option.value === current)) {
    return options;
  }
  return [{ label: current, value: current }, ...options];
}

/** Renders the BridgeSettingsSection component within the settings workflow. */
export const BridgeSettingsSection = memo(function BridgeSettingsSection({
  timezone,
  bridgePort,
  savedTimezone,
  savedBridgePort,
  bridgePortError,
  disabled = false,
  onTimezoneChange,
  onBridgePortChange,
  onBridgePortBlur,
}: BridgeSettingsSectionProps) {
  const timezoneOptions = useMemo(() => withCurrentOption(TIMEZONES, timezone), [timezone]);

  return (
    <div className="grid gap-4">
      <label className="grid gap-1 text-sm">
        <span className="flex items-center justify-between gap-3">
          <span className={fieldLabelClass}>Display timezone</span>
          <SavedIndicator visible={savedTimezone} />
        </span>
        <select
          aria-label="Display timezone"
          value={timezone}
          disabled={disabled}
          onChange={(e) => onTimezoneChange(e.target.value)}
          className={controlClass()}
        >
          {timezoneOptions.map((tz) => (
            <option key={tz.value} value={tz.value}>
              {tz.label}
            </option>
          ))}
        </select>
        <span className="text-xs text-on-bg-secondary">
          Admin audit log times, backup filenames, and zip timestamps use this timezone.
        </span>
      </label>

      <label className="grid gap-1 text-sm">
        <span className="flex items-center justify-between gap-3">
          <span className={fieldLabelClass}>WinBox Bridge Port</span>
          <SavedIndicator visible={savedBridgePort} />
        </span>
        <input
          type="number"
          min={1}
          max={65535}
          value={bridgePort}
          placeholder="1337"
          disabled={disabled}
          onChange={(e) => onBridgePortChange(e.target.value)}
          onBlur={onBridgePortBlur}
          className={controlClass(Boolean(bridgePortError), 'font-mono')}
        />
        {bridgePortError && <span className="text-xs text-status-down">{bridgePortError}</span>}
        <span className="text-xs text-on-bg-secondary">
          Default is <span className="font-mono">1337</span>. Must match{' '}
          <span className="font-mono">ListenPort</span> in the bridge config.
        </span>
      </label>
    </div>
  );
});
