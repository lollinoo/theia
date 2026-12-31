/**
 * Create modal for Monitoring Alert Silences (Milestone 6).
 * Supports Rule, Device, and Area scope pickers, dynamic label matchers,
 * quick duration presets or custom start/end window, and required reason comment.
 */
import { type FormEvent, useEffect, useId, useMemo, useState } from 'react';
import {
  type AlertLabelMatcher,
  type AlertMatcherOperator,
  type AlertRule,
  type CreateAlertSilenceInput,
  createMonitoringAlertSilence,
} from '../../../api/monitoringAlerts';
import type { Area, Device } from '../../../types/api';
import { MaterialIcon } from '../../MaterialIcon';
import { ModalDialog } from '../../ModalDialog';
import { Button, FormField, IconButton, InlineNotice, Input, Select, Textarea } from '../../ui';
import { formatAlertTimestamp } from './alertsFormatting';

export interface AlertSilencePrefill {
  ruleId?: string;
  deviceId?: string;
  areaId?: string;
}

export interface AlertSilenceFormModalProps {
  open: boolean;
  rules: AlertRule[];
  devices: Device[];
  areas: Area[];
  prefill?: AlertSilencePrefill | null;
  onClose: () => void;
  onCreated: () => Promise<void> | void;
}

type DurationPreset = '1h' | '4h' | '24h' | '7d' | 'custom';

interface MatcherRow {
  id: string;
  name: string;
  operator: AlertMatcherOperator;
  value: string;
}

const PRESET_DURATIONS_MS: Record<Exclude<DurationPreset, 'custom'>, number> = {
  '1h': 60 * 60 * 1000,
  '4h': 4 * 60 * 60 * 1000,
  '24h': 24 * 60 * 60 * 1000,
  '7d': 7 * 24 * 60 * 60 * 1000,
};

const PRESET_OPTIONS: Array<{ value: DurationPreset; label: string }> = [
  { value: '1h', label: '1h' },
  { value: '4h', label: '4h' },
  { value: '24h', label: '24h' },
  { value: '7d', label: '7d' },
  { value: 'custom', label: 'Custom' },
];

const MATCHER_OPERATORS: Array<{ value: AlertMatcherOperator; label: string }> = [
  { value: '=', label: '=' },
  { value: '!=', label: '!=' },
  { value: '=~', label: '=~ (regex)' },
  { value: '!~', label: '!~ (not regex)' },
];

function toDatetimeLocalValue(date: Date): string {
  const year = date.getFullYear();
  const month = String(date.getMonth() + 1).padStart(2, '0');
  const day = String(date.getDate()).padStart(2, '0');
  const hours = String(date.getHours()).padStart(2, '0');
  const minutes = String(date.getMinutes()).padStart(2, '0');
  return `${year}-${month}-${day}T${hours}:${minutes}`;
}

/** Renders the accessible modal dialog to create a new alert silence window. */
export function AlertSilenceFormModal({
  open,
  rules,
  devices,
  areas,
  prefill,
  onClose,
  onCreated,
}: AlertSilenceFormModalProps) {
  const titleId = useId();

  const [ruleId, setRuleId] = useState('');
  const [deviceId, setDeviceId] = useState('');
  const [areaId, setAreaId] = useState('');
  const [matchers, setMatchers] = useState<MatcherRow[]>([]);
  const [durationPreset, setDurationPreset] = useState<DurationPreset>('1h');
  const [customStart, setCustomStart] = useState('');
  const [customEnd, setCustomEnd] = useState('');
  const [comment, setComment] = useState('');
  const [formError, setFormError] = useState<string | null>(null);
  const [saving, setSaving] = useState(false);

  const sortedRules = useMemo(
    () => [...rules].sort((a, b) => a.name.localeCompare(b.name)),
    [rules],
  );
  const sortedDevices = useMemo(
    () => [...devices].sort((a, b) => (a.hostname || a.ip).localeCompare(b.hostname || b.ip)),
    [devices],
  );
  const sortedAreas = useMemo(
    () => [...areas].sort((a, b) => a.name.localeCompare(b.name)),
    [areas],
  );

  useEffect(() => {
    if (!open) return;
    const now = new Date();
    const oneHourLater = new Date(now.getTime() + PRESET_DURATIONS_MS['1h']);
    setRuleId(prefill?.ruleId ?? '');
    setDeviceId(prefill?.deviceId ?? '');
    setAreaId(prefill?.areaId ?? '');
    setMatchers([]);
    setDurationPreset('1h');
    setCustomStart(toDatetimeLocalValue(now));
    setCustomEnd(toDatetimeLocalValue(oneHourLater));
    setComment('');
    setFormError(null);
  }, [open, prefill?.areaId, prefill?.deviceId, prefill?.ruleId]);

  const presetEndsAtPreview = useMemo(() => {
    if (!open || durationPreset === 'custom') return null;
    return formatAlertTimestamp(
      new Date(Date.now() + PRESET_DURATIONS_MS[durationPreset]).toISOString(),
    );
  }, [durationPreset, open]);

  const handleAddMatcher = () => {
    setMatchers((prev) => [
      ...prev,
      { id: `m-${Date.now()}-${prev.length}`, name: '', operator: '=', value: '' },
    ]);
  };

  const handleSubmit = async (event: FormEvent) => {
    event.preventDefault();
    setFormError(null);

    const trimmedComment = comment.trim();
    if (!trimmedComment) {
      setFormError('Reason / comment is required.');
      return;
    }

    const parsedMatchers: AlertLabelMatcher[] = [];
    for (const row of matchers) {
      const name = row.name.trim();
      const value = row.value.trim();
      if (!name && !value) continue;
      if (!name || !value) {
        setFormError('Every label matcher row must include both a label name and a value.');
        return;
      }
      parsedMatchers.push({
        name,
        operator: row.operator,
        value,
      });
    }

    const hasScope = Boolean(ruleId || deviceId || areaId || parsedMatchers.length > 0);
    if (!hasScope) {
      setFormError('Select at least one scope (rule, device, or area) or add a label matcher.');
      return;
    }

    let startsAtIso: string | undefined;
    let endsAtIso: string;

    if (durationPreset === 'custom') {
      const startMs = Date.parse(customStart);
      const endMs = Date.parse(customEnd);
      if (Number.isNaN(startMs) || Number.isNaN(endMs)) {
        setFormError('Enter valid start and end timestamps.');
        return;
      }
      if (endMs <= startMs) {
        setFormError('End time must be after start time.');
        return;
      }
      startsAtIso = new Date(startMs).toISOString();
      endsAtIso = new Date(endMs).toISOString();
    } else {
      const nowMs = Date.now();
      startsAtIso = new Date(nowMs).toISOString();
      endsAtIso = new Date(nowMs + PRESET_DURATIONS_MS[durationPreset]).toISOString();
    }

    const payload: CreateAlertSilenceInput = {
      comment: trimmedComment,
      ...(ruleId ? { rule_id: ruleId } : {}),
      ...(deviceId ? { device_id: deviceId } : {}),
      ...(areaId ? { area_id: areaId } : {}),
      ...(parsedMatchers.length > 0 ? { matchers: parsedMatchers } : {}),
      ...(startsAtIso ? { starts_at: startsAtIso } : {}),
      ends_at: endsAtIso,
    };

    setSaving(true);
    try {
      await createMonitoringAlertSilence(payload);
      await onCreated();
      onClose();
    } catch (err: unknown) {
      setFormError(err instanceof Error ? err.message : 'Failed to create alert silence.');
    } finally {
      setSaving(false);
    }
  };

  return (
    <ModalDialog
      open={open}
      onClose={() => {
        if (!saving) onClose();
      }}
      titleId={titleId}
      closeDisabled={saving}
      panelClassName="w-full max-w-xl max-h-[90vh] overflow-y-auto rounded-xl border border-outline-strong bg-surface p-5 shadow-panel outline-none"
    >
      <form onSubmit={(event) => void handleSubmit(event)} className="space-y-4">
        <div className="flex items-center justify-between gap-2 border-b border-outline pb-3">
          <div>
            <h2 id={titleId} className="text-sm font-semibold text-on-bg">
              Create Alert Silence
            </h2>
            <p className="mt-0.5 text-xs text-on-bg-secondary">
              Suppress notifications for matching alerts during maintenance or known outages.
            </p>
          </div>
          <IconButton
            variant="ghost"
            size="sm"
            aria-label="Close silence dialog"
            onClick={onClose}
            disabled={saving}
          >
            <MaterialIcon name="close" size={18} />
          </IconButton>
        </div>

        {formError && (
          <InlineNotice tone="error" title="Validation error">
            {formError}
          </InlineNotice>
        )}

        {/* Scope Pickers */}
        <div className="space-y-3 rounded-lg border border-outline bg-surface-container/50 p-3">
          <div className="flex items-center justify-between gap-2">
            <span className="text-xs font-semibold text-on-bg">Target Scope</span>
            <span className="text-[11px] text-on-bg-muted">
              At least one scope or matcher required
            </span>
          </div>

          <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
            <FormField label="Alert Rule" htmlFor="silence-rule">
              <Select
                id="silence-rule"
                value={ruleId}
                onChange={(event) => setRuleId(event.target.value)}
              >
                <option value="">Any rule</option>
                {sortedRules.map((rule) => (
                  <option key={rule.id} value={rule.id}>
                    {rule.name}
                  </option>
                ))}
              </Select>
            </FormField>

            <FormField label="Device" htmlFor="silence-device">
              <Select
                id="silence-device"
                value={deviceId}
                onChange={(event) => setDeviceId(event.target.value)}
              >
                <option value="">Any device</option>
                {sortedDevices.map((device) => (
                  <option key={device.id} value={device.id}>
                    {device.hostname ? `${device.hostname} (${device.ip})` : device.ip}
                  </option>
                ))}
              </Select>
            </FormField>

            <FormField label="Area" htmlFor="silence-area">
              <Select
                id="silence-area"
                value={areaId}
                onChange={(event) => setAreaId(event.target.value)}
              >
                <option value="">Any area</option>
                {sortedAreas.map((area) => (
                  <option key={area.id} value={area.id}>
                    {area.name}
                  </option>
                ))}
              </Select>
            </FormField>
          </div>
        </div>

        {/* Dynamic Label Matchers */}
        <div className="space-y-2.5 rounded-lg border border-outline bg-surface-container/50 p-3">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div>
              <span className="text-xs font-semibold text-on-bg">Label Matchers</span>
              <p className="text-[11px] text-on-bg-muted">
                Optional extra label filters combined with AND logic.
              </p>
            </div>
            <Button
              variant="secondary"
              size="xs"
              leftIcon={<MaterialIcon name="add" size={14} />}
              disabled={matchers.length >= 16}
              onClick={handleAddMatcher}
            >
              Add Matcher
            </Button>
          </div>

          {matchers.length > 0 && (
            <div className="space-y-2">
              {matchers.map((row, idx) => (
                <div key={row.id} className="grid grid-cols-[1fr_auto_1fr_auto] items-center gap-2">
                  <Input
                    aria-label={`Matcher label name ${idx + 1}`}
                    mono
                    value={row.name}
                    onChange={(event) =>
                      setMatchers((prev) =>
                        prev.map((item) =>
                          item.id === row.id ? { ...item, name: event.target.value } : item,
                        ),
                      )
                    }
                    placeholder="label (e.g. if_name)"
                    className="h-8 text-xs"
                  />
                  <Select
                    aria-label={`Matcher operator ${idx + 1}`}
                    mono
                    value={row.operator}
                    onChange={(event) =>
                      setMatchers((prev) =>
                        prev.map((item) =>
                          item.id === row.id
                            ? { ...item, operator: event.target.value as AlertMatcherOperator }
                            : item,
                        ),
                      )
                    }
                    className="h-8 w-28 text-xs"
                  >
                    {MATCHER_OPERATORS.map((op) => (
                      <option key={op.value} value={op.value}>
                        {op.label}
                      </option>
                    ))}
                  </Select>
                  <Input
                    aria-label={`Matcher value ${idx + 1}`}
                    mono
                    value={row.value}
                    onChange={(event) =>
                      setMatchers((prev) =>
                        prev.map((item) =>
                          item.id === row.id ? { ...item, value: event.target.value } : item,
                        ),
                      )
                    }
                    placeholder="value (e.g. ether1)"
                    className="h-8 text-xs"
                  />
                  <IconButton
                    variant="ghost"
                    size="sm"
                    aria-label={`Remove matcher ${idx + 1}`}
                    onClick={() => setMatchers((prev) => prev.filter((item) => item.id !== row.id))}
                  >
                    <MaterialIcon name="close" size={15} />
                  </IconButton>
                </div>
              ))}
            </div>
          )}
        </div>

        {/* Duration Presets & Custom Window */}
        <div className="space-y-3">
          <div className="flex flex-col gap-1.5">
            <span className="text-xs font-medium text-on-bg-secondary">Duration</span>
            <div
              className="flex flex-wrap items-center gap-1.5"
              role="group"
              aria-label="Duration presets"
            >
              {PRESET_OPTIONS.map((option) => (
                <Button
                  key={option.value}
                  variant={durationPreset === option.value ? 'primary' : 'secondary'}
                  size="xs"
                  onClick={() => setDurationPreset(option.value)}
                >
                  {option.label}
                </Button>
              ))}
            </div>
            {presetEndsAtPreview && (
              <p className="text-xs text-on-bg-muted">
                Active immediately until{' '}
                <span className="font-mono theia-tabular text-on-bg-secondary">
                  {presetEndsAtPreview}
                </span>
              </p>
            )}
          </div>

          {durationPreset === 'custom' && (
            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <FormField label="Starts At" htmlFor="silence-starts-at" required>
                <Input
                  id="silence-starts-at"
                  type="datetime-local"
                  mono
                  value={customStart}
                  onChange={(event) => setCustomStart(event.target.value)}
                  required
                />
              </FormField>

              <FormField label="Ends At" htmlFor="silence-ends-at" required>
                <Input
                  id="silence-ends-at"
                  type="datetime-local"
                  mono
                  value={customEnd}
                  onChange={(event) => setCustomEnd(event.target.value)}
                  required
                />
              </FormField>
            </div>
          )}
        </div>

        {/* Required Reason Comment */}
        <FormField
          label="Reason / Comment"
          htmlFor="silence-comment"
          required
          hint="Recorded in the audit log and shown alongside silenced alerts."
        >
          <Textarea
            id="silence-comment"
            rows={3}
            maxLength={500}
            value={comment}
            onChange={(event) => setComment(event.target.value)}
            placeholder="e.g. Scheduled RouterOS upgrade on core-edge-01"
            required
            data-autofocus=""
          />
        </FormField>

        {/* Footer */}
        <div className="flex items-center justify-end gap-2 border-t border-outline pt-3">
          <Button variant="ghost" size="sm" onClick={onClose} disabled={saving}>
            Cancel
          </Button>
          <Button
            type="submit"
            variant="primary"
            size="sm"
            loading={saving}
            leftIcon={<MaterialIcon name="block" size={15} />}
          >
            Create Silence
          </Button>
        </div>
      </form>
    </ModalDialog>
  );
}
