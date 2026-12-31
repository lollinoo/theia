/**
 * Accessible modal for editing Monitoring Dashboard metadata and default spec settings.
 * Enforces read-only UID on already-saved dashboards, validates reserved UIDs on new drafts,
 * and gates required_permission behind canReadSystemMetrics.
 */
import { type FormEvent, useEffect, useId, useState } from 'react';
import { MaterialIcon } from '../../../MaterialIcon';
import { ModalDialog } from '../../../ModalDialog';
import { Button, FormField, IconButton, Input, Select, Textarea } from '../../../ui';

const TIME_RANGE_PRESETS: ReadonlyArray<{ value: string; label: string }> = [
  { value: 'now-15m', label: 'Last 15 minutes (now-15m)' },
  { value: 'now-1h', label: 'Last 1 hour (now-1h)' },
  { value: 'now-6h', label: 'Last 6 hours (now-6h)' },
  { value: 'now-24h', label: 'Last 24 hours (now-24h)' },
  { value: 'now-7d', label: 'Last 7 days (now-7d)' },
  { value: 'now-30d', label: 'Last 30 days (now-30d)' },
  { value: 'now-90d', label: 'Last 90 days (now-90d)' },
];

const REFRESH_OPTIONS: ReadonlyArray<{ value: string; label: string }> = [
  { value: '', label: 'Off' },
  { value: '10s', label: '10s' },
  { value: '30s', label: '30s' },
  { value: '1m', label: '1m' },
  { value: '5m', label: '5m' },
];

const PERMISSION_OPTIONS: ReadonlyArray<{ value: string; label: string }> = [
  { value: '', label: 'Default (monitoring:read)' },
  { value: 'monitoring:read', label: 'monitoring:read' },
  { value: 'logs:read', label: 'logs:read' },
  { value: 'monitoring:system:read', label: 'monitoring:system:read' },
];

const UID_PATTERN = /^[a-zA-Z0-9][a-zA-Z0-9_-]{0,63}$/;

function validateCustomUid(rawUid: string): string | null {
  const uid = rawUid.trim();
  if (!uid) {
    return null;
  }
  const lower = uid.toLowerCase();
  if (lower === 'import' || lower === 'presets' || lower.startsWith('builtin-')) {
    return 'UID cannot be "import", "presets", or start with "builtin-".';
  }
  if (!UID_PATTERN.test(uid)) {
    return 'UID must start with a letter or digit and use only letters, digits, hyphens, or underscores (max 64 chars).';
  }
  return null;
}

export interface DashboardSettingsDraft {
  title: string;
  description: string;
  folder: string;
  tags: string[];
  uid: string;
  required_permission?: string;
  time_range_from: string;
  refresh: string;
  timezone: 'browser' | 'utc';
}

export interface DashboardSettingsModalProps {
  open: boolean;
  isNewDraft?: boolean;
  canReadSystemMetrics?: boolean;
  value: DashboardSettingsDraft;
  onClose: () => void;
  onApply: (next: DashboardSettingsDraft) => void;
}

function parseTagsCsv(raw: string): string[] {
  const seen = new Set<string>();
  const tags: string[] = [];
  for (const part of raw.split(',')) {
    const trimmed = part.trim();
    if (trimmed && !seen.has(trimmed)) {
      seen.add(trimmed);
      tags.push(trimmed);
    }
  }
  return tags;
}

/** Renders the modal dialog for configuring dashboard metadata and default view settings. */
export function DashboardSettingsModal({
  open,
  isNewDraft = false,
  canReadSystemMetrics = false,
  value,
  onClose,
  onApply,
}: DashboardSettingsModalProps) {
  const idPrefix = useId();
  const titleId = `${idPrefix}-dialog-title`;

  const [title, setTitle] = useState('');
  const [description, setDescription] = useState('');
  const [folder, setFolder] = useState('');
  const [tagsText, setTagsText] = useState('');
  const [uid, setUid] = useState('');
  const [requiredPermission, setRequiredPermission] = useState('');
  const [timeRangeFrom, setTimeRangeFrom] = useState('now-1h');
  const [refresh, setRefresh] = useState('30s');
  const [timezone, setTimezone] = useState<'browser' | 'utc'>('browser');
  const [titleError, setTitleError] = useState<string | null>(null);
  const [uidError, setUidError] = useState<string | null>(null);

  useEffect(() => {
    if (!open) {
      return;
    }
    setTitle(value.title ?? '');
    setDescription(value.description ?? '');
    setFolder(value.folder ?? '');
    setTagsText((value.tags ?? []).join(', '));
    setUid(value.uid ?? '');
    setRequiredPermission(value.required_permission ?? '');
    setTimeRangeFrom(value.time_range_from || 'now-1h');
    setRefresh(value.refresh ?? '');
    setTimezone(value.timezone === 'utc' ? 'utc' : 'browser');
    setTitleError(null);
    setUidError(null);
  }, [open, value]);

  const handleSubmit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    const trimmedTitle = title.trim();
    if (!trimmedTitle) {
      setTitleError('Dashboard title is required.');
      return;
    }

    if (isNewDraft) {
      const nextUidError = validateCustomUid(uid);
      if (nextUidError) {
        setUidError(nextUidError);
        return;
      }
    }

    onApply({
      title: trimmedTitle,
      description: description.trim(),
      folder: folder.trim() || 'Custom',
      tags: parseTagsCsv(tagsText),
      uid: isNewDraft ? uid.trim() : value.uid,
      ...(canReadSystemMetrics ? { required_permission: requiredPermission || undefined } : {}),
      time_range_from: timeRangeFrom || 'now-1h',
      refresh,
      timezone,
    });
  };

  const hasCustomTimeRange =
    Boolean(timeRangeFrom) && !TIME_RANGE_PRESETS.some((p) => p.value === timeRangeFrom);

  return (
    <ModalDialog
      open={open}
      onClose={onClose}
      titleId={titleId}
      panelClassName="flex max-h-[90vh] w-full max-w-xl flex-col overflow-hidden rounded-xl border border-outline-strong bg-surface shadow-panel outline-none"
    >
      <div className="flex items-center justify-between gap-3 border-b border-outline bg-surface-container px-5 py-3.5">
        <div className="flex items-center gap-2">
          <MaterialIcon name="settings" size={18} className="text-on-bg-secondary" />
          <h2 id={titleId} className="text-sm font-semibold text-on-bg">
            Dashboard Settings
          </h2>
        </div>
        <IconButton size="sm" aria-label="Close" title="Close" onClick={onClose}>
          <MaterialIcon name="close" size={18} />
        </IconButton>
      </div>

      <form onSubmit={handleSubmit} className="flex min-h-0 flex-1 flex-col overflow-y-auto">
        <div className="flex flex-col gap-4 p-5">
          <FormField label="Title" htmlFor={`${idPrefix}-title`} required error={titleError}>
            <Input
              id={`${idPrefix}-title`}
              value={title}
              placeholder="Edge Router Operations"
              hasError={Boolean(titleError)}
              onChange={(e) => {
                setTitle(e.target.value);
                if (titleError) setTitleError(null);
              }}
            />
          </FormField>

          <FormField label="Description" htmlFor={`${idPrefix}-description`}>
            <Textarea
              id={`${idPrefix}-description`}
              rows={2}
              value={description}
              placeholder="Optional summary shown in the dashboard catalog"
              onChange={(e) => setDescription(e.target.value)}
            />
          </FormField>

          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <FormField label="Folder" htmlFor={`${idPrefix}-folder`}>
              <Input
                id={`${idPrefix}-folder`}
                value={folder}
                placeholder="Custom"
                onChange={(e) => setFolder(e.target.value)}
              />
            </FormField>

            <FormField
              label="UID"
              htmlFor={`${idPrefix}-uid`}
              error={uidError}
              hint={
                isNewDraft
                  ? 'Optional stable identifier. Auto-generated if left blank.'
                  : 'UID is immutable after a dashboard is saved.'
              }
            >
              <Input
                id={`${idPrefix}-uid`}
                mono
                value={uid}
                readOnly={!isNewDraft}
                disabled={!isNewDraft}
                hasError={Boolean(uidError)}
                placeholder="auto-generated"
                onChange={(e) => {
                  setUid(e.target.value);
                  if (uidError) setUidError(null);
                }}
              />
            </FormField>
          </div>

          <FormField
            label="Tags"
            htmlFor={`${idPrefix}-tags`}
            hint="Comma-separated tags for catalog filtering (e.g. mikrotik, core, noc)."
          >
            <Input
              id={`${idPrefix}-tags`}
              value={tagsText}
              placeholder="mikrotik, core, noc"
              onChange={(e) => setTagsText(e.target.value)}
            />
          </FormField>

          {canReadSystemMetrics && (
            <FormField
              label="Required Permission"
              htmlFor={`${idPrefix}-permission`}
              hint="Restrict viewing of this dashboard to users holding the selected permission."
            >
              <Select
                id={`${idPrefix}-permission`}
                mono
                value={requiredPermission}
                onChange={(e) => setRequiredPermission(e.target.value)}
              >
                {PERMISSION_OPTIONS.map((opt) => (
                  <option key={opt.value} value={opt.value}>
                    {opt.label}
                  </option>
                ))}
              </Select>
            </FormField>
          )}

          <div className="flex flex-col gap-3 rounded-lg border border-outline bg-surface-container p-3.5">
            <span className="text-[11px] font-semibold uppercase tracking-wider text-on-bg-secondary">
              Default Time & Refresh
            </span>

            <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
              <FormField label="Default Range" htmlFor={`${idPrefix}-time-from`}>
                <Select
                  id={`${idPrefix}-time-from`}
                  value={timeRangeFrom}
                  onChange={(e) => setTimeRangeFrom(e.target.value)}
                >
                  {TIME_RANGE_PRESETS.map((opt) => (
                    <option key={opt.value} value={opt.value}>
                      {opt.label}
                    </option>
                  ))}
                  {hasCustomTimeRange && <option value={timeRangeFrom}>{timeRangeFrom}</option>}
                </Select>
              </FormField>

              <FormField label="Auto Refresh" htmlFor={`${idPrefix}-refresh`}>
                <Select
                  id={`${idPrefix}-refresh`}
                  value={refresh}
                  onChange={(e) => setRefresh(e.target.value)}
                >
                  {REFRESH_OPTIONS.map((opt) => (
                    <option key={opt.value} value={opt.value}>
                      {opt.label}
                    </option>
                  ))}
                </Select>
              </FormField>

              <FormField label="Timezone" htmlFor={`${idPrefix}-timezone`}>
                <Select
                  id={`${idPrefix}-timezone`}
                  value={timezone}
                  onChange={(e) => setTimezone(e.target.value === 'utc' ? 'utc' : 'browser')}
                >
                  <option value="browser">Browser local</option>
                  <option value="utc">UTC</option>
                </Select>
              </FormField>
            </div>
          </div>
        </div>

        <div className="flex items-center justify-end gap-2 border-t border-outline bg-surface-container px-5 py-3.5">
          <Button variant="secondary" size="sm" onClick={onClose}>
            Cancel
          </Button>
          <Button
            type="submit"
            variant="primary"
            size="sm"
            leftIcon={<MaterialIcon name="check" size={14} />}
          >
            Apply Settings
          </Button>
        </div>
      </form>
    </ModalDialog>
  );
}
