/**
 * Alert Rules sub-tab for Monitoring -> Alerts (Milestone 6).
 * Lists built-in presets and custom alert rules with search/kind/origin/status filters,
 * inline enable/disable toggling, rule editor modal, quick Silence jump, and custom-rule
 * delete confirmation.
 */
import { useMemo, useState } from 'react';
import {
  type AlertRule,
  type AlertRuleKind,
  deleteMonitoringAlertRule,
  type NotificationChannel,
  updateMonitoringAlertRule,
} from '../../../api/monitoringAlerts';
import type { MonitoringDatasource } from '../../../api/monitoringDatasources';
import type { Device } from '../../../types/api';
import { ConfirmDialog } from '../../ConfirmDialog';
import { MaterialIcon } from '../../MaterialIcon';
import {
  Badge,
  Button,
  EmptyState,
  IconButton,
  InlineNotice,
  Input,
  Select,
  Sheet,
  SheetHeader,
  Skeleton,
  StatusBadge,
} from '../../ui';
import { AlertRuleFormModal } from './AlertRuleFormModal';
import { formatRuleCondition, formatSecondsCompact, severityToStatus } from './alertsFormatting';

export interface AlertRulesTabProps {
  rules: AlertRule[];
  loading: boolean;
  error: string | null;
  datasources: MonitoringDatasource[];
  channels: NotificationChannel[];
  channelsRedacted?: boolean;
  channelsUnavailable?: boolean;
  devices: Device[];
  canManageAlerts: boolean;
  onRefresh: () => Promise<void> | void;
  onSilenceRule: (rule: AlertRule) => void;
}

type KindFilter = 'all' | AlertRuleKind;
type OriginFilter = 'all' | 'builtin' | 'custom';
type StatusFilter = 'all' | 'enabled' | 'disabled';

function capitalizeLabel(value: string): string {
  const trimmed = value.trim();
  if (!trimmed) return 'Unknown';
  return trimmed.charAt(0).toUpperCase() + trimmed.slice(1).toLowerCase();
}

/** Renders the Built-in & Custom Alert Rules table and CRUD modals. */
export function AlertRulesTab({
  rules,
  loading,
  error,
  datasources,
  channels,
  channelsRedacted = false,
  channelsUnavailable = false,
  devices,
  canManageAlerts,
  onRefresh,
  onSilenceRule,
}: AlertRulesTabProps) {
  const [search, setSearch] = useState('');
  const [kindFilter, setKindFilter] = useState<KindFilter>('all');
  const [originFilter, setOriginFilter] = useState<OriginFilter>('all');
  const [statusFilter, setStatusFilter] = useState<StatusFilter>('all');

  const [formOpen, setFormOpen] = useState(false);
  const [editingRule, setEditingRule] = useState<AlertRule | null>(null);
  const [deletingRule, setDeletingRule] = useState<AlertRule | null>(null);
  const [deleteBusy, setDeleteBusy] = useState(false);
  const [togglingId, setTogglingId] = useState<string | null>(null);
  const [actionError, setActionError] = useState<string | null>(null);

  const channelNameById = useMemo(() => {
    const map = new Map<string, string>();
    for (const channel of channels) {
      map.set(channel.id, channel.name);
    }
    return map;
  }, [channels]);

  const normalizedSearch = search.trim().toLowerCase();

  const filteredRules = useMemo(() => {
    return rules.filter((rule) => {
      if (kindFilter !== 'all' && rule.kind !== kindFilter) return false;
      if (originFilter === 'builtin' && !rule.is_builtin) return false;
      if (originFilter === 'custom' && rule.is_builtin) return false;
      if (statusFilter === 'enabled' && !rule.enabled) return false;
      if (statusFilter === 'disabled' && rule.enabled) return false;
      if (!normalizedSearch) return true;

      const haystack = [
        rule.name,
        rule.uid,
        rule.rule_group,
        rule.description,
        rule.query_expr,
        rule.annotations.summary ?? '',
      ]
        .join(' ')
        .toLowerCase();
      return haystack.includes(normalizedSearch);
    });
  }, [kindFilter, normalizedSearch, originFilter, rules, statusFilter]);

  const handleToggleEnabled = async (rule: AlertRule) => {
    if (!canManageAlerts || togglingId) return;
    setActionError(null);
    setTogglingId(rule.id);
    try {
      await updateMonitoringAlertRule(rule.id, { enabled: !rule.enabled });
      await onRefresh();
    } catch (err: unknown) {
      setActionError(err instanceof Error ? err.message : 'Failed to update rule state');
    } finally {
      setTogglingId(null);
    }
  };

  const handleConfirmDelete = async () => {
    if (!deletingRule) return;
    setActionError(null);
    setDeleteBusy(true);
    try {
      await deleteMonitoringAlertRule(deletingRule.id);
      setDeletingRule(null);
      await onRefresh();
    } catch (err: unknown) {
      setActionError(err instanceof Error ? err.message : 'Failed to delete alert rule');
    } finally {
      setDeleteBusy(false);
    }
  };

  const openCreateModal = () => {
    setEditingRule(null);
    setFormOpen(true);
  };

  const openEditModal = (rule: AlertRule) => {
    setEditingRule(rule);
    setFormOpen(true);
  };

  return (
    <div className="space-y-4">
      {!canManageAlerts && (
        <InlineNotice tone="info" title="Read-only view">
          You can inspect active alert rule thresholds and schedules. Creating, editing, toggling,
          silencing, or deleting rules requires the <span className="font-mono">alerts:manage</span>{' '}
          permission.
        </InlineNotice>
      )}

      <Sheet padded className="space-y-3">
        <div className="flex flex-wrap items-center gap-2">
          <div className="relative min-w-[200px] flex-1">
            <MaterialIcon
              name="search"
              size={16}
              className="pointer-events-none absolute top-1/2 left-2.5 -translate-y-1/2 text-on-bg-muted"
            />
            <Input
              aria-label="Search alert rules"
              value={search}
              onChange={(event) => setSearch(event.target.value)}
              placeholder="Search rule name, group, or query..."
              className="pl-8"
            />
          </div>

          <Select
            aria-label="Filter rules by kind"
            value={kindFilter}
            onChange={(event) => setKindFilter(event.target.value as KindFilter)}
            className="w-32"
          >
            <option value="all">All kinds</option>
            <option value="metric">Metric</option>
            <option value="log">Log</option>
          </Select>

          <Select
            aria-label="Filter rules by origin"
            value={originFilter}
            onChange={(event) => setOriginFilter(event.target.value as OriginFilter)}
            className="w-36"
          >
            <option value="all">All origins</option>
            <option value="builtin">Built-in</option>
            <option value="custom">Custom</option>
          </Select>

          <Select
            aria-label="Filter rules by status"
            value={statusFilter}
            onChange={(event) => setStatusFilter(event.target.value as StatusFilter)}
            className="w-36"
          >
            <option value="all">All statuses</option>
            <option value="enabled">Enabled</option>
            <option value="disabled">Disabled</option>
          </Select>

          <Button
            variant="secondary"
            size="sm"
            loading={loading}
            leftIcon={<MaterialIcon name="refresh" size={15} />}
            onClick={() => void onRefresh()}
          >
            Refresh
          </Button>

          {canManageAlerts && (
            <Button
              variant="primary"
              size="sm"
              leftIcon={<MaterialIcon name="add" size={15} />}
              onClick={openCreateModal}
            >
              New Rule
            </Button>
          )}
        </div>

        {(error || actionError) && (
          <InlineNotice tone="error" title="Alert rules error">
            {actionError || error}
          </InlineNotice>
        )}
      </Sheet>

      <Sheet>
        <SheetHeader
          title="Alert Rules"
          description="Built-in preset rules and custom PromQL/LogsQL alert definitions."
          actions={
            <Badge tone="neutral" mono>
              {filteredRules.length} of {rules.length}
            </Badge>
          }
        />

        {loading && rules.length === 0 ? (
          <div className="space-y-2 p-4">
            <Skeleton className="h-10 w-full" />
            <Skeleton className="h-10 w-full" />
            <Skeleton className="h-10 w-full" />
          </div>
        ) : filteredRules.length === 0 ? (
          <div className="p-4">
            <EmptyState
              icon="tune"
              title={rules.length === 0 ? 'No alert rules configured' : 'No matching alert rules'}
              description={
                rules.length === 0
                  ? 'Create a custom metric or log alert rule to start monitoring conditions.'
                  : 'Clear or adjust the filters to inspect other alert rules.'
              }
              action={
                canManageAlerts && rules.length === 0 ? (
                  <Button
                    variant="primary"
                    size="sm"
                    leftIcon={<MaterialIcon name="add" size={15} />}
                    onClick={openCreateModal}
                  >
                    New Rule
                  </Button>
                ) : undefined
              }
            />
          </div>
        ) : (
          <div className="overflow-x-auto">
            <table className="w-full border-collapse text-left text-xs">
              <thead>
                <tr className="border-b border-outline bg-surface-container text-[11px] font-medium text-on-bg-secondary">
                  <th className="px-4 py-2.5">Enabled</th>
                  <th className="px-4 py-2.5">Rule</th>
                  <th className="px-4 py-2.5">Kind &amp; Condition</th>
                  <th className="px-4 py-2.5">Severity</th>
                  <th className="px-4 py-2.5">Schedule</th>
                  <th className="px-4 py-2.5">Channels</th>
                  <th className="px-4 py-2.5 text-right">Actions</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-outline">
                {filteredRules.map((rule) => {
                  const isToggling = togglingId === rule.id;
                  const resolvedChannelNames = rule.channel_ids.map(
                    (id) => channelNameById.get(id) ?? id,
                  );

                  return (
                    <tr key={rule.id} className="hover:bg-surface-container/60">
                      <td className="px-4 py-3 align-top whitespace-nowrap">
                        <div className="flex items-center gap-2">
                          <input
                            type="checkbox"
                            role="switch"
                            aria-checked={rule.enabled}
                            aria-label={`${rule.enabled ? 'Disable' : 'Enable'} rule ${rule.name}`}
                            checked={rule.enabled}
                            disabled={!canManageAlerts || isToggling}
                            onChange={() => void handleToggleEnabled(rule)}
                            className="h-4 w-4 cursor-pointer rounded border-outline accent-primary disabled:cursor-not-allowed disabled:opacity-55"
                          />
                          <StatusBadge
                            status={rule.enabled ? 'ok' : 'unknown'}
                            label={rule.enabled ? 'Enabled' : 'Disabled'}
                          />
                        </div>
                      </td>

                      <td className="max-w-sm px-4 py-3 align-top">
                        <div className="flex flex-wrap items-center gap-1.5">
                          <span className="font-semibold text-on-bg">{rule.name}</span>
                          <Badge tone={rule.is_builtin ? 'primary' : 'neutral'}>
                            {rule.is_builtin ? 'Built-in' : 'Custom'}
                          </Badge>
                          {rule.rule_group && (
                            <Badge tone="neutral" mono>
                              {rule.rule_group}
                            </Badge>
                          )}
                        </div>
                        {rule.description && (
                          <p className="mt-0.5 text-xs text-on-bg-secondary">{rule.description}</p>
                        )}
                        {rule.last_eval_error && (
                          <p className="mt-1 text-[11px] font-medium text-status-down">
                            Eval error: {rule.last_eval_error}
                          </p>
                        )}
                      </td>

                      <td className="px-4 py-3 align-top whitespace-nowrap">
                        <div className="flex items-center gap-1.5">
                          <Badge tone="neutral" mono>
                            {rule.kind}
                          </Badge>
                          <span className="font-mono text-on-bg theia-tabular">
                            {formatRuleCondition(rule.condition, rule.for_seconds, rule.kind)}
                          </span>
                        </div>
                      </td>

                      <td className="px-4 py-3 align-top whitespace-nowrap">
                        <StatusBadge
                          status={severityToStatus(rule.severity)}
                          label={capitalizeLabel(rule.severity)}
                        />
                      </td>

                      <td className="px-4 py-3 align-top font-mono text-on-bg-secondary theia-tabular whitespace-nowrap">
                        <div>eval {formatSecondsCompact(rule.eval_interval_seconds)}</div>
                        <div className="text-[11px] text-on-bg-muted">
                          repeat {formatSecondsCompact(rule.repeat_interval_seconds)}
                        </div>
                      </td>

                      <td className="max-w-[180px] px-4 py-3 align-top">
                        {resolvedChannelNames.length === 0 ? (
                          <span className="text-on-bg-muted">None</span>
                        ) : (
                          <div className="flex flex-wrap gap-1">
                            {resolvedChannelNames.slice(0, 2).map((label) => (
                              <Badge key={label} tone="neutral">
                                {label}
                              </Badge>
                            ))}
                            {resolvedChannelNames.length > 2 && (
                              <Badge tone="neutral" mono>
                                +{resolvedChannelNames.length - 2}
                              </Badge>
                            )}
                          </div>
                        )}
                      </td>

                      <td className="px-4 py-3 align-top whitespace-nowrap">
                        <div className="flex items-center justify-end gap-1">
                          {canManageAlerts && (
                            <>
                              <IconButton
                                variant="ghost"
                                size="sm"
                                aria-label={`Edit rule ${rule.name}`}
                                title="Edit rule"
                                onClick={() => openEditModal(rule)}
                              >
                                <MaterialIcon name="edit" size={16} />
                              </IconButton>
                              <IconButton
                                variant="ghost"
                                size="sm"
                                aria-label={`Silence rule ${rule.name}`}
                                title="Silence rule"
                                onClick={() => onSilenceRule(rule)}
                              >
                                <MaterialIcon name="block" size={16} />
                              </IconButton>
                              <IconButton
                                variant="ghost"
                                size="sm"
                                aria-label={`Delete rule ${rule.name}`}
                                title={
                                  rule.is_builtin
                                    ? 'Built-in rules cannot be deleted'
                                    : 'Delete custom rule'
                                }
                                disabled={rule.is_builtin}
                                onClick={() => setDeletingRule(rule)}
                              >
                                <MaterialIcon name="delete" size={16} />
                              </IconButton>
                            </>
                          )}
                        </div>
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        )}
      </Sheet>

      <AlertRuleFormModal
        open={formOpen}
        editing={editingRule}
        datasources={datasources}
        channels={channels}
        channelsRedacted={channelsRedacted}
        channelsUnavailable={channelsUnavailable}
        devices={devices}
        onClose={() => {
          setFormOpen(false);
          setEditingRule(null);
        }}
        onSaved={onRefresh}
      />

      <ConfirmDialog
        open={deletingRule !== null}
        title="Delete alert rule?"
        message={
          deletingRule
            ? `Delete custom rule "${deletingRule.name}"? Active instances for this rule will be removed.`
            : ''
        }
        confirmLabel="Delete Rule"
        tone="danger"
        busy={deleteBusy}
        onCancel={() => setDeletingRule(null)}
        onConfirm={() => void handleConfirmDelete()}
      />
    </div>
  );
}
