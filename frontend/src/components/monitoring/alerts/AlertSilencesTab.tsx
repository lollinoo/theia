/**
 * Monitoring Alerts -> Silences sub-tab (Milestone 6).
 * Displays Active / Expired / All alert silences in a hairline table with scope badges,
 * live remaining countdowns, ConfirmDialog immediate expiration, and StrictMode-safe
 * prefill modal auto-opening from Active Incidents, Rules, or Canvas AlertsPanel.
 */
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  type AlertRule,
  type AlertSilence,
  expireMonitoringAlertSilence,
  listMonitoringAlertSilences,
} from '../../../api/monitoringAlerts';
import type { Area, Device } from '../../../types/api';
import { ConfirmDialog } from '../../ConfirmDialog';
import { MaterialIcon } from '../../MaterialIcon';
import {
  Badge,
  Button,
  EmptyState,
  InlineNotice,
  Sheet,
  SheetHeader,
  Skeleton,
  StatusBadge,
} from '../../ui';
import { AlertSilenceFormModal, type AlertSilencePrefill } from './AlertSilenceFormModal';
import { formatAlertRemaining, formatAlertTimestamp } from './alertsFormatting';

export type SilenceStatusFilter = 'active' | 'expired' | 'all';

export interface AlertSilencesTabPrefill {
  silenceDeviceId?: string;
  silenceRuleId?: string;
  silenceAreaId?: string;
  prefillKey?: number | string;
}

export interface AlertSilencesTabProps {
  rules: AlertRule[];
  devices: Device[];
  areas: Area[];
  canManageAlerts: boolean;
  prefill?: AlertSilencesTabPrefill | null;
  onPrefillConsumed?: () => void;
  onSilencesChanged?: () => void;
}

const STATUS_FILTERS: Array<{ id: SilenceStatusFilter; label: string }> = [
  { id: 'active', label: 'Active' },
  { id: 'expired', label: 'Expired' },
  { id: 'all', label: 'All' },
];

/** Renders the Alert Silences management table and creation workflow. */
export function AlertSilencesTab({
  rules,
  devices,
  areas,
  canManageAlerts,
  prefill = null,
  onPrefillConsumed,
  onSilencesChanged,
}: AlertSilencesTabProps) {
  const [statusFilter, setStatusFilter] = useState<SilenceStatusFilter>('active');
  const [silences, setSilences] = useState<AlertSilence[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [actionError, setActionError] = useState<string | null>(null);

  const [modalOpen, setModalOpen] = useState(false);
  const [modalPrefill, setModalPrefill] = useState<AlertSilencePrefill | null>(null);

  const [expiring, setExpiring] = useState<AlertSilence | null>(null);
  const [expireBusy, setExpireBusy] = useState(false);

  const [nowMs, setNowMs] = useState(() => Date.now());
  const abortRef = useRef<AbortController | null>(null);
  const lastConsumedPrefillKeyRef = useRef<string | number | null>(null);

  const ruleNameById = useMemo(() => {
    const map = new Map<string, string>();
    for (const rule of rules) map.set(rule.id, rule.name);
    return map;
  }, [rules]);

  const deviceLabelById = useMemo(() => {
    const map = new Map<string, string>();
    for (const device of devices) map.set(device.id, device.hostname || device.ip);
    return map;
  }, [devices]);

  const areaNameById = useMemo(() => {
    const map = new Map<string, string>();
    for (const area of areas) map.set(area.id, area.name);
    return map;
  }, [areas]);

  const loadSilences = useCallback(async () => {
    abortRef.current?.abort();
    const controller = new AbortController();
    abortRef.current = controller;

    setLoading(true);
    setError(null);
    try {
      const items = await listMonitoringAlertSilences(statusFilter, { signal: controller.signal });
      if (controller.signal.aborted) return;
      setSilences(items);
      setNowMs(Date.now());
    } catch (err: unknown) {
      if (controller.signal.aborted) return;
      setError(err instanceof Error ? err.message : 'Failed to load alert silences.');
    } finally {
      if (!controller.signal.aborted) {
        setLoading(false);
      }
    }
  }, [statusFilter]);

  useEffect(() => {
    void loadSilences();
    return () => {
      abortRef.current?.abort();
    };
  }, [loadSilences]);

  // Periodically refresh countdown labels while active or scheduled silences are visible.
  useEffect(() => {
    const now = Date.now();
    if (
      !silences.some((item) => item.active || (!item.expired_at && Date.parse(item.ends_at) > now))
    ) {
      return;
    }
    const timer = window.setInterval(() => {
      setNowMs(Date.now());
    }, 30_000);
    return () => {
      window.clearInterval(timer);
    };
  }, [silences]);

  // StrictMode-safe auto-open when a new silence prefill arrives.
  const hasPrefillScope = Boolean(
    prefill?.silenceDeviceId || prefill?.silenceRuleId || prefill?.silenceAreaId,
  );
  const effectivePrefillKey: string | number | null =
    prefill && hasPrefillScope
      ? (prefill.prefillKey ??
        `${prefill.silenceRuleId ?? ''}|${prefill.silenceDeviceId ?? ''}|${prefill.silenceAreaId ?? ''}`)
      : null;

  useEffect(() => {
    if (effectivePrefillKey === null) {
      lastConsumedPrefillKeyRef.current = null;
      return;
    }
    if (!canManageAlerts) return;
    if (lastConsumedPrefillKeyRef.current === effectivePrefillKey) return;

    lastConsumedPrefillKeyRef.current = effectivePrefillKey;
    setModalPrefill({
      ruleId: prefill?.silenceRuleId,
      deviceId: prefill?.silenceDeviceId,
      areaId: prefill?.silenceAreaId,
    });
    setModalOpen(true);
    onPrefillConsumed?.();
  }, [
    canManageAlerts,
    effectivePrefillKey,
    onPrefillConsumed,
    prefill?.silenceAreaId,
    prefill?.silenceDeviceId,
    prefill?.silenceRuleId,
  ]);

  const handleOpenCreate = () => {
    setModalPrefill(null);
    setModalOpen(true);
  };

  const handleSilenceCreated = async () => {
    await loadSilences();
    onSilencesChanged?.();
  };

  const handleConfirmExpire = async () => {
    if (!expiring) return;
    setActionError(null);
    setExpireBusy(true);
    try {
      await expireMonitoringAlertSilence(expiring.id);
      setExpiring(null);
      await loadSilences();
      onSilencesChanged?.();
    } catch (err: unknown) {
      setActionError(err instanceof Error ? err.message : 'Failed to expire silence.');
    } finally {
      setExpireBusy(false);
    }
  };

  return (
    <div className="space-y-4">
      {/* Toolbar */}
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div
          className="flex flex-wrap items-center gap-1.5"
          role="group"
          aria-label="Silence status filter"
        >
          {STATUS_FILTERS.map((filter) => (
            <Button
              key={filter.id}
              variant={statusFilter === filter.id ? 'primary' : 'secondary'}
              size="xs"
              onClick={() => setStatusFilter(filter.id)}
            >
              {filter.label}
            </Button>
          ))}
        </div>

        <div className="flex flex-wrap items-center gap-2">
          {canManageAlerts && (
            <Button
              variant="primary"
              size="sm"
              leftIcon={<MaterialIcon name="add" size={16} />}
              onClick={handleOpenCreate}
            >
              New Silence
            </Button>
          )}
          <Button
            variant="secondary"
            size="sm"
            loading={loading}
            leftIcon={<MaterialIcon name="refresh" size={16} />}
            onClick={() => void loadSilences()}
          >
            Refresh
          </Button>
        </div>
      </div>

      {!canManageAlerts && (
        <InlineNotice tone="info" title="Read-only access">
          You can view alert silences, but creating or expiring silences requires the{' '}
          <span className="font-mono text-on-bg">alerts:manage</span> permission.
        </InlineNotice>
      )}

      {error && (
        <InlineNotice tone="error" title="Could not load alert silences">
          {error}
        </InlineNotice>
      )}

      {actionError && (
        <InlineNotice tone="error" title="Silence action failed">
          {actionError}
        </InlineNotice>
      )}

      <Sheet>
        <SheetHeader
          title="Alert Silences"
          description="Active silences suppress alert notifications while preserving incident evaluation and history."
          actions={<Badge mono>{silences.length}</Badge>}
        />

        {loading && silences.length === 0 ? (
          <div className="space-y-2 p-4">
            <Skeleton className="h-12 w-full" />
            <Skeleton className="h-12 w-full" />
            <Skeleton className="h-12 w-full" />
          </div>
        ) : silences.length === 0 ? (
          <div className="p-4">
            <EmptyState
              icon="block"
              title={
                statusFilter === 'active'
                  ? 'No active silences'
                  : statusFilter === 'expired'
                    ? 'No expired silences'
                    : 'No alert silences found'
              }
              description={
                canManageAlerts
                  ? 'Create a silence window to suppress notifications for a rule, device, area, or label matcher.'
                  : 'No alert silences match the selected filter.'
              }
              action={
                canManageAlerts ? (
                  <Button
                    variant="primary"
                    size="sm"
                    leftIcon={<MaterialIcon name="add" size={16} />}
                    onClick={handleOpenCreate}
                  >
                    New Silence
                  </Button>
                ) : undefined
              }
            />
          </div>
        ) : (
          <div className="overflow-x-auto">
            <table className="w-full border-collapse text-left text-xs">
              <thead>
                <tr className="border-b border-outline bg-surface-container text-[11px] font-semibold text-on-bg-secondary">
                  <th className="px-4 py-2.5">Status</th>
                  <th className="px-4 py-2.5">Scope</th>
                  <th className="px-4 py-2.5">Comment</th>
                  <th className="px-4 py-2.5">Creator</th>
                  <th className="px-4 py-2.5">Window &amp; Remaining</th>
                  {canManageAlerts && <th className="px-4 py-2.5 text-right">Actions</th>}
                </tr>
              </thead>
              <tbody className="divide-y divide-outline">
                {silences.map((silence) => {
                  const ruleLabel =
                    silence.rule_name ||
                    (silence.rule_id ? ruleNameById.get(silence.rule_id) || silence.rule_id : null);
                  const deviceLabel =
                    silence.device_hostname ||
                    (silence.device_id
                      ? deviceLabelById.get(silence.device_id) || silence.device_id
                      : null);
                  const areaLabel =
                    silence.area_name ||
                    (silence.area_id ? areaNameById.get(silence.area_id) || silence.area_id : null);

                  const isScheduled =
                    !silence.active && !silence.expired_at && Date.parse(silence.ends_at) > nowMs;

                  return (
                    <tr key={silence.id} className="align-top hover:bg-surface-container/50">
                      <td className="whitespace-nowrap px-4 py-3">
                        {silence.active ? (
                          <StatusBadge status="ok" label="Active" />
                        ) : isScheduled ? (
                          <StatusBadge status="probing" label="Scheduled" />
                        ) : (
                          <Badge tone="neutral">Expired</Badge>
                        )}
                      </td>

                      <td className="px-4 py-3">
                        <div className="flex max-w-md flex-wrap items-center gap-1.5">
                          {ruleLabel && <Badge tone="primary">Rule: {ruleLabel}</Badge>}
                          {deviceLabel && <Badge tone="neutral">Device: {deviceLabel}</Badge>}
                          {areaLabel && <Badge tone="neutral">Area: {areaLabel}</Badge>}
                          {silence.matchers.map((matcher) => (
                            <Badge
                              key={`${silence.id}-${matcher.name}-${matcher.operator}-${matcher.value}`}
                              tone="neutral"
                              mono
                            >
                              {matcher.name}
                              {matcher.operator}
                              {matcher.value}
                            </Badge>
                          ))}
                        </div>
                      </td>

                      <td className="max-w-xs px-4 py-3 text-on-bg">
                        <p className="break-words leading-relaxed">{silence.comment}</p>
                      </td>

                      <td className="whitespace-nowrap px-4 py-3 text-on-bg-secondary">
                        {silence.created_by_username || silence.created_by || 'System'}
                      </td>

                      <td className="whitespace-nowrap px-4 py-3">
                        <div className="space-y-0.5 font-mono theia-tabular">
                          <div className="text-on-bg">
                            {formatAlertTimestamp(silence.starts_at)} →{' '}
                            {formatAlertTimestamp(silence.ends_at)}
                          </div>
                          <div className="text-[11px] text-on-bg-secondary">
                            {silence.active
                              ? `Remaining: ${formatAlertRemaining(silence.ends_at, nowMs)}`
                              : isScheduled
                                ? `Starts in ${formatAlertRemaining(silence.starts_at, nowMs)}`
                                : silence.expired_at
                                  ? `Expired at ${formatAlertTimestamp(silence.expired_at)}`
                                  : 'Expired'}
                          </div>
                        </div>
                      </td>

                      {canManageAlerts && (
                        <td className="whitespace-nowrap px-4 py-3 text-right">
                          {silence.active || isScheduled ? (
                            <Button
                              variant="secondary"
                              size="xs"
                              leftIcon={<MaterialIcon name="block" size={14} />}
                              onClick={() => setExpiring(silence)}
                            >
                              Expire Now
                            </Button>
                          ) : (
                            <span className="text-[11px] text-on-bg-muted">—</span>
                          )}
                        </td>
                      )}
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        )}
      </Sheet>

      <AlertSilenceFormModal
        open={modalOpen}
        rules={rules}
        devices={devices}
        areas={areas}
        prefill={modalPrefill}
        onClose={() => {
          setModalOpen(false);
          setModalPrefill(null);
        }}
        onCreated={handleSilenceCreated}
      />

      <ConfirmDialog
        open={expiring !== null}
        title="Expire Alert Silence"
        message={
          expiring
            ? `Expire this silence immediately? Alerts matching "${expiring.comment}" will resume sending notifications.`
            : ''
        }
        confirmLabel="Expire Now"
        tone="danger"
        busy={expireBusy}
        onCancel={() => {
          if (!expireBusy) setExpiring(null);
        }}
        onConfirm={() => void handleConfirmExpire()}
      />
    </div>
  );
}
