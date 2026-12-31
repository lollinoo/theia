/**
 * Monitoring Alerts -> Notification Channels sub-tab (Milestone 6).
 * Strictly gated by canManageDatasources (issues zero network requests when false).
 * Lists Webhook, Telegram, Email (SMTP), and Slack channels with sanitized targets,
 * encrypted-credential badges, inline Test Delivery, Edit modal, and ConfirmDialog delete.
 */
import { useCallback, useEffect, useRef, useState } from 'react';
import {
  deleteNotificationChannel,
  listNotificationChannels,
  type NotificationChannel,
  type NotificationChannelTestResult,
  type NotificationChannelType,
  testNotificationChannel,
} from '../../../api/monitoringAlerts';
import { ConfirmDialog } from '../../ConfirmDialog';
import { MaterialIcon } from '../../MaterialIcon';
import {
  Badge,
  Button,
  EmptyState,
  IconButton,
  InlineNotice,
  Sheet,
  SheetHeader,
  Skeleton,
  StatusBadge,
} from '../../ui';
import { sanitizeChannelTargetSummary } from './alertsFormatting';
import { NotificationChannelFormModal } from './NotificationChannelFormModal';

export interface NotificationChannelsTabProps {
  canManageDatasources: boolean;
  onChannelsChanged?: () => void;
}

const CHANNEL_TYPE_LABELS: Record<NotificationChannelType, string> = {
  webhook: 'Webhook',
  telegram: 'Telegram',
  email: 'Email (SMTP)',
  slack: 'Slack',
};

const CHANNEL_TYPE_ICONS: Record<NotificationChannelType, string> = {
  webhook: 'link',
  telegram: 'notifications',
  email: 'cloud',
  slack: 'hub',
};

/** Renders the RBAC-gated Notification Channels management workspace. */
export function NotificationChannelsTab({
  canManageDatasources,
  onChannelsChanged,
}: NotificationChannelsTabProps) {
  const [channels, setChannels] = useState<NotificationChannel[]>([]);
  const [loading, setLoading] = useState(canManageDatasources);
  const [error, setError] = useState<string | null>(null);
  const [actionError, setActionError] = useState<string | null>(null);

  const [modalOpen, setModalOpen] = useState(false);
  const [editing, setEditing] = useState<NotificationChannel | null>(null);
  const [deleting, setDeleting] = useState<NotificationChannel | null>(null);
  const [deleteBusy, setDeleteBusy] = useState(false);

  const [testingIds, setTestingIds] = useState<Set<string>>(() => new Set());
  const [testResults, setTestResults] = useState<Record<string, NotificationChannelTestResult>>({});

  const abortRef = useRef<AbortController | null>(null);

  const loadChannels = useCallback(async () => {
    if (!canManageDatasources) {
      setChannels([]);
      setLoading(false);
      return;
    }

    abortRef.current?.abort();
    const controller = new AbortController();
    abortRef.current = controller;

    setLoading(true);
    setError(null);
    try {
      const response = await listNotificationChannels({ signal: controller.signal });
      if (controller.signal.aborted) return;
      setChannels(response.items);
    } catch (err: unknown) {
      if (controller.signal.aborted) return;
      setError(err instanceof Error ? err.message : 'Failed to load notification channels.');
    } finally {
      if (!controller.signal.aborted) {
        setLoading(false);
      }
    }
  }, [canManageDatasources]);

  useEffect(() => {
    if (!canManageDatasources) return;
    void loadChannels();
    return () => {
      abortRef.current?.abort();
    };
  }, [canManageDatasources, loadChannels]);

  if (!canManageDatasources) {
    return (
      <InlineNotice tone="info" title="Permission required">
        Managing notification channels and delivery credentials requires the{' '}
        <span className="font-mono text-on-bg">datasources:manage</span> permission.
      </InlineNotice>
    );
  }

  const handleOpenCreate = () => {
    setEditing(null);
    setModalOpen(true);
  };

  const handleOpenEdit = (channel: NotificationChannel) => {
    setEditing(channel);
    setModalOpen(true);
  };

  const handleSaved = async () => {
    await loadChannels();
    onChannelsChanged?.();
  };

  const handleTestRow = async (channel: NotificationChannel) => {
    setActionError(null);
    setTestingIds((prev) => new Set(prev).add(channel.id));
    try {
      const result = await testNotificationChannel(channel.id);
      setTestResults((prev) => ({ ...prev, [channel.id]: result }));
    } catch (err: unknown) {
      setTestResults((prev) => ({
        ...prev,
        [channel.id]: {
          ok: false,
          status: 'error',
          latency_ms: 0,
          message: err instanceof Error ? err.message : 'Test delivery failed.',
        },
      }));
    } finally {
      setTestingIds((prev) => {
        const next = new Set(prev);
        next.delete(channel.id);
        return next;
      });
    }
  };

  const handleConfirmDelete = async () => {
    if (!deleting) return;
    setActionError(null);
    setDeleteBusy(true);
    try {
      await deleteNotificationChannel(deleting.id);
      setDeleting(null);
      await loadChannels();
      onChannelsChanged?.();
    } catch (err: unknown) {
      setActionError(err instanceof Error ? err.message : 'Failed to delete channel.');
    } finally {
      setDeleteBusy(false);
    }
  };

  return (
    <div className="space-y-4">
      {/* Header action bar */}
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h3 className="text-sm font-semibold text-on-bg">Notification Channels</h3>
          <p className="mt-0.5 text-xs text-on-bg-secondary">
            Configure Webhook, Telegram, Email (SMTP), and Slack delivery targets for alert rules.
          </p>
        </div>

        <div className="flex flex-wrap items-center gap-2">
          <Button
            variant="primary"
            size="sm"
            leftIcon={<MaterialIcon name="add" size={16} />}
            onClick={handleOpenCreate}
          >
            New Channel
          </Button>
          <Button
            variant="secondary"
            size="sm"
            loading={loading}
            leftIcon={<MaterialIcon name="refresh" size={16} />}
            onClick={() => void loadChannels()}
          >
            Refresh
          </Button>
        </div>
      </div>

      {error && (
        <InlineNotice tone="error" title="Could not load notification channels">
          {error}
        </InlineNotice>
      )}

      {actionError && (
        <InlineNotice tone="error" title="Channel action failed">
          {actionError}
        </InlineNotice>
      )}

      <Sheet>
        <SheetHeader
          title="Configured Channels"
          description="Secrets are stored encrypted and never displayed after saving."
          actions={<Badge mono>{channels.length}</Badge>}
        />

        {loading && channels.length === 0 ? (
          <div className="space-y-2 p-4">
            <Skeleton className="h-14 w-full" />
            <Skeleton className="h-14 w-full" />
          </div>
        ) : channels.length === 0 ? (
          <div className="p-4">
            <EmptyState
              icon="notifications"
              title="No notification channels configured"
              description="Add a Webhook, Telegram, Email (SMTP), or Slack channel to receive alert notifications."
              action={
                <Button
                  variant="primary"
                  size="sm"
                  leftIcon={<MaterialIcon name="add" size={16} />}
                  onClick={handleOpenCreate}
                >
                  New Channel
                </Button>
              }
            />
          </div>
        ) : (
          <div className="divide-y divide-outline">
            {channels.map((channel) => {
              const testing = testingIds.has(channel.id);
              const testRes = testResults[channel.id];
              const targetSummary = sanitizeChannelTargetSummary(
                channel.type,
                channel.config ?? {},
              );

              return (
                <div key={channel.id} className="space-y-2 px-4 py-3">
                  <div className="flex flex-wrap items-center justify-between gap-3">
                    <div className="min-w-0 flex-1 space-y-1">
                      <div className="flex flex-wrap items-center gap-2">
                        <span className="text-on-bg-secondary">
                          <MaterialIcon name={CHANNEL_TYPE_ICONS[channel.type]} size={16} />
                        </span>
                        <span className="text-sm font-semibold text-on-bg">{channel.name}</span>
                        <Badge tone="neutral">{CHANNEL_TYPE_LABELS[channel.type]}</Badge>
                        {channel.enabled ? (
                          <StatusBadge status="ok" label="Enabled" />
                        ) : (
                          <Badge tone="neutral">Disabled</Badge>
                        )}
                      </div>

                      <div className="flex flex-wrap items-center gap-2.5 text-xs text-on-bg-secondary">
                        <span className="max-w-md truncate font-mono">{targetSummary}</span>
                        {channel.has_secret && (
                          <Badge tone="neutral">
                            <MaterialIcon name="lock" size={12} />
                            <span>Credentials saved</span>
                          </Badge>
                        )}
                      </div>
                    </div>

                    <div className="flex flex-wrap items-center gap-1.5">
                      <Button
                        variant="secondary"
                        size="xs"
                        loading={testing}
                        leftIcon={<MaterialIcon name="sync" size={14} />}
                        onClick={() => void handleTestRow(channel)}
                      >
                        Test Delivery
                      </Button>

                      <IconButton
                        variant="ghost"
                        size="sm"
                        aria-label={`Edit channel ${channel.name}`}
                        title="Edit channel"
                        onClick={() => handleOpenEdit(channel)}
                      >
                        <MaterialIcon name="edit" size={16} />
                      </IconButton>

                      <IconButton
                        variant="ghost"
                        size="sm"
                        aria-label={`Delete channel ${channel.name}`}
                        title="Delete channel"
                        onClick={() => setDeleting(channel)}
                      >
                        <MaterialIcon name="delete" size={16} />
                      </IconButton>
                    </div>
                  </div>

                  {testRes && (
                    <div className="flex flex-wrap items-center gap-2 rounded-md border border-outline bg-surface-container px-2.5 py-1.5 text-xs">
                      <StatusBadge
                        status={testRes.ok ? 'ok' : 'down'}
                        label={testRes.ok ? 'Delivered' : 'Failed'}
                      />
                      <span className="font-mono theia-tabular text-on-bg-secondary">
                        {testRes.latency_ms} ms
                      </span>
                      {testRes.message && (
                        <span className="min-w-0 truncate text-on-bg-secondary">
                          {testRes.message}
                        </span>
                      )}
                    </div>
                  )}
                </div>
              );
            })}
          </div>
        )}
      </Sheet>

      <NotificationChannelFormModal
        open={modalOpen}
        editing={editing}
        onClose={() => {
          setModalOpen(false);
          setEditing(null);
        }}
        onSaved={handleSaved}
      />

      <ConfirmDialog
        open={deleting !== null}
        title="Delete Notification Channel"
        message={
          deleting
            ? `Delete "${deleting.name}" (${CHANNEL_TYPE_LABELS[deleting.type]})? Alert rules referencing this channel will no longer deliver notifications to it.`
            : ''
        }
        confirmLabel="Delete Channel"
        tone="danger"
        busy={deleteBusy}
        onCancel={() => {
          if (!deleteBusy) setDeleting(null);
        }}
        onConfirm={() => void handleConfirmDelete()}
      />
    </div>
  );
}
