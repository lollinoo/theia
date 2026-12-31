/**
 * Docked Syslog Receiver Settings drawer bound to GET/PUT /api/v1/monitoring/syslog/settings.
 * Accessible only to roles with datasources:manage permission.
 */
import { type FormEvent, useCallback, useEffect, useState } from 'react';
import {
  fetchSyslogSettings,
  type SyslogSettingsResponse,
  type SyslogUnknownIPPolicy,
  updateSyslogSettings,
} from '../../api/monitoringLogs';
import { SidePanel } from '../SidePanel';
import {
  Button,
  FormField,
  InlineNotice,
  Input,
  Select,
  Skeleton,
  SpecRow,
  StatusBadge,
  Textarea,
} from '../ui';

export interface SyslogSettingsDrawerProps {
  open: boolean;
  onClose: () => void;
}

function parseCidrs(raw: string): string[] {
  return raw
    .split(/[\n,]+/)
    .map((part) => part.trim())
    .filter((part) => part.length > 0);
}

/** Renders the live-reloadable Syslog receiver configuration drawer. */
export function SyslogSettingsDrawer({ open, onClose }: SyslogSettingsDrawerProps) {
  const [loading, setLoading] = useState(false);
  const [saving, setSaving] = useState(false);
  const [loadError, setLoadError] = useState<string | null>(null);
  const [saveError, setSaveError] = useState<string | null>(null);
  const [saveSuccess, setSaveSuccess] = useState(false);

  const [settings, setSettings] = useState<SyslogSettingsResponse | null>(null);
  const [unknownIpPolicy, setUnknownIpPolicy] = useState<SyslogUnknownIPPolicy>('drop');
  const [allowedCidrsText, setAllowedCidrsText] = useState('');
  const [rateLimitPerIp, setRateLimitPerIp] = useState('200');
  const [rateBurstPerIp, setRateBurstPerIp] = useState('500');
  const [appLogsEnabled, setAppLogsEnabled] = useState(false);

  const hydrateForm = useCallback((data: SyslogSettingsResponse) => {
    setSettings(data);
    setUnknownIpPolicy(data.unknown_ip_policy);
    setAllowedCidrsText((data.allowed_cidrs ?? []).join('\n'));
    setRateLimitPerIp(String(data.rate_limit_per_ip));
    setRateBurstPerIp(String(data.rate_burst_per_ip));
    setAppLogsEnabled(Boolean(data.app_logs_enabled));
  }, []);

  useEffect(() => {
    if (!open) {
      return;
    }
    const controller = new AbortController();
    setLoading(true);
    setLoadError(null);
    setSaveError(null);
    setSaveSuccess(false);

    void fetchSyslogSettings({ signal: controller.signal })
      .then((data) => {
        if (!controller.signal.aborted) {
          hydrateForm(data);
        }
      })
      .catch((err: unknown) => {
        if (!controller.signal.aborted) {
          setLoadError(err instanceof Error ? err.message : 'Failed to load Syslog settings');
        }
      })
      .finally(() => {
        if (!controller.signal.aborted) {
          setLoading(false);
        }
      });

    return () => {
      controller.abort();
    };
  }, [hydrateForm, open]);

  const handleSubmit = async (event: FormEvent) => {
    event.preventDefault();
    setSaveError(null);
    setSaveSuccess(false);

    const parsedRate = Number.parseInt(rateLimitPerIp, 10);
    const parsedBurst = Number.parseInt(rateBurstPerIp, 10);
    if (!Number.isFinite(parsedRate) || parsedRate < 0 || parsedRate > 100000) {
      setSaveError('Rate limit per IP must be an integer between 0 and 100,000.');
      return;
    }
    if (!Number.isFinite(parsedBurst) || parsedBurst < 0 || parsedBurst > 200000) {
      setSaveError('Burst per IP must be an integer between 0 and 200,000.');
      return;
    }
    if (parsedRate > 0 && parsedBurst < parsedRate) {
      setSaveError('Burst per IP must be greater than or equal to the per-IP rate limit.');
      return;
    }

    const cidrs = unknownIpPolicy === 'allowlist' ? parseCidrs(allowedCidrsText) : [];
    if (cidrs.length > 64) {
      setSaveError('Allowed CIDRs cannot exceed 64 entries.');
      return;
    }

    setSaving(true);
    try {
      const updated = await updateSyslogSettings({
        unknown_ip_policy: unknownIpPolicy,
        allowed_cidrs: cidrs,
        rate_limit_per_ip: parsedRate,
        rate_burst_per_ip: parsedBurst,
        app_logs_enabled: appLogsEnabled,
      });
      hydrateForm(updated);
      setSaveSuccess(true);
    } catch (err: unknown) {
      setSaveError(err instanceof Error ? err.message : 'Failed to save Syslog settings');
    } finally {
      setSaving(false);
    }
  };

  return (
    <SidePanel
      open={open}
      onClose={onClose}
      title="Syslog Receiver Settings"
      testId="syslog-settings-drawer"
    >
      {loading && (
        <div className="space-y-3">
          <Skeleton className="h-24 w-full" />
          <Skeleton className="h-12 w-full" />
          <Skeleton className="h-12 w-full" />
        </div>
      )}

      {!loading && loadError && (
        <InlineNotice tone="error" title="Unable to load settings">
          {loadError}
        </InlineNotice>
      )}

      {!loading && !loadError && settings && (
        <div className="space-y-5">
          <section className="rounded-lg border border-outline bg-surface-container px-3.5 py-2">
            <h3 className="pb-1 text-xs font-semibold text-on-bg">Runtime Status</h3>
            <SpecRow
              label="VictoriaLogs"
              value={
                <StatusBadge
                  status={settings.runtime.victorialogs_configured ? 'ok' : 'warning'}
                  label={settings.runtime.victorialogs_configured ? 'Configured' : 'Not configured'}
                />
              }
            />
            <SpecRow
              label="Syslog Receiver"
              value={
                <StatusBadge
                  status={settings.runtime.syslog_enabled ? 'ok' : 'unknown'}
                  label={settings.runtime.syslog_enabled ? 'Listening' : 'Disabled'}
                />
              }
            />
            <SpecRow label="UDP Bind" value={settings.runtime.udp_listen_addr || 'Disabled'} mono />
            <SpecRow label="TCP Bind" value={settings.runtime.tcp_listen_addr || 'Disabled'} mono />
          </section>

          <form onSubmit={(event) => void handleSubmit(event)} className="space-y-4">
            {saveError && (
              <InlineNotice tone="error" title="Save failed">
                {saveError}
              </InlineNotice>
            )}
            {saveSuccess && (
              <InlineNotice tone="ok" title="Settings saved">
                Syslog receiver policy updated and applied live.
              </InlineNotice>
            )}

            <FormField
              label="Unknown Source IP Policy"
              htmlFor="syslog-unknown-ip-policy"
              hint="Controls packets whose source IP does not match any known device in Theia."
            >
              <Select
                id="syslog-unknown-ip-policy"
                value={unknownIpPolicy}
                onChange={(event) =>
                  setUnknownIpPolicy(event.target.value as SyslogUnknownIPPolicy)
                }
              >
                <option value="drop">Drop unknown sources (Recommended)</option>
                <option value="allowlist">Allowlist CIDRs</option>
              </Select>
            </FormField>

            {unknownIpPolicy === 'allowlist' && (
              <FormField
                label="Allowed CIDRs"
                htmlFor="syslog-allowed-cidrs"
                hint="One CIDR per line or comma-separated (up to 64 entries, e.g. 10.0.0.0/8)."
              >
                <Textarea
                  id="syslog-allowed-cidrs"
                  mono
                  rows={4}
                  value={allowedCidrsText}
                  onChange={(event) => setAllowedCidrsText(event.target.value)}
                  placeholder="10.0.0.0/8&#10;192.168.88.0/24"
                />
              </FormField>
            )}

            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <FormField
                label="Rate Limit / IP (msg/s)"
                htmlFor="syslog-rate-limit"
                hint="0 disables per-IP rate limiting."
              >
                <Input
                  id="syslog-rate-limit"
                  type="number"
                  mono
                  min={0}
                  max={100000}
                  value={rateLimitPerIp}
                  onChange={(event) => setRateLimitPerIp(event.target.value)}
                />
              </FormField>

              <FormField
                label="Rate Burst / IP"
                htmlFor="syslog-rate-burst"
                hint="Must be >= rate limit when enabled."
              >
                <Input
                  id="syslog-rate-burst"
                  type="number"
                  mono
                  min={0}
                  max={200000}
                  value={rateBurstPerIp}
                  onChange={(event) => setRateBurstPerIp(event.target.value)}
                />
              </FormField>
            </div>

            <label
              htmlFor="syslog-app-logs-enabled"
              className="flex cursor-pointer items-start gap-2.5 rounded-lg border border-outline bg-surface-container p-3"
            >
              <input
                id="syslog-app-logs-enabled"
                type="checkbox"
                checked={appLogsEnabled}
                onChange={(event) => setAppLogsEnabled(event.target.checked)}
                className="mt-0.5 h-4 w-4 rounded border-outline accent-primary"
              />
              <span className="min-w-0 flex-1">
                <span className="block text-xs font-semibold text-on-bg">
                  Ingest Theia Backend Logs
                </span>
                <span className="mt-0.5 block text-xs text-on-bg-secondary">
                  Forwards structured Theia backend logs to VictoriaLogs (visible only to roles with{' '}
                  <code className="font-mono">monitoring:system:read</code>).
                </span>
              </span>
            </label>

            <div className="flex items-center justify-end gap-2 border-t border-outline pt-4">
              <Button variant="secondary" size="sm" onClick={onClose} disabled={saving}>
                Cancel
              </Button>
              <Button type="submit" variant="primary" size="sm" loading={saving}>
                Save settings
              </Button>
            </div>
          </form>
        </div>
      )}
    </SidePanel>
  );
}
