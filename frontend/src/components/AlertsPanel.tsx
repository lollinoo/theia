/**
 * Renders live and resolved operational alerts inside the Hairline Spec-Sheet Inspector.
 * Uses color-blind-safe geometric severity stamps and clean hairline separation.
 */
import { useMemo, useState } from 'react';
import { MaterialIcon } from './MaterialIcon';
import type { AlertsPanelModel } from './panelModels';
import { Badge, Button, EmptyState, InlineNotice, StatusBadge } from './ui';

const ALERTS_PAGE_SIZE = 100;

export interface AlertsPanelProps {
  model: AlertsPanelModel;
  onOpenAlertsWorkspace?: () => void;
  onSilenceDevice?: (deviceId: string) => void;
  canManageAlerts?: boolean;
}

function severityBadge(severity: string) {
  if (severity === 'critical') {
    return <StatusBadge status="down" label="Critical" />;
  }
  if (severity === 'warning') {
    return <StatusBadge status="warning" label="Warning" />;
  }
  return <Badge tone="neutral">{severity}</Badge>;
}

function stateBadge(state: string) {
  if (state === 'firing') {
    return (
      <span
        className="h-2 w-2 flex-none rounded-full bg-status-down animate-pulse motion-reduce:animate-none"
        style={{ boxShadow: 'var(--nt-glow-status-down)' }}
      />
    );
  }
  return (
    <span
      className="h-2 w-2 flex-none rounded-full bg-status-up"
      style={{ boxShadow: 'var(--nt-glow-status-ok)' }}
    />
  );
}

const alertTitleAcronyms = new Set([
  'API',
  'BGP',
  'CPU',
  'DNS',
  'HTTP',
  'HTTPS',
  'ICMP',
  'IP',
  'LAN',
  'OID',
  'SNMP',
  'SSH',
  'SSL',
  'TCP',
  'TLS',
  'UDP',
  'VPN',
  'WAN',
]);

function readableAlertTitle(alertName: string) {
  const words = alertName
    .trim()
    .split(/[^A-Za-z0-9]+/)
    .flatMap((part) => part.match(/[A-Z]+(?=[A-Z][a-z]|\d|$)|\d+[a-z]+|[A-Z]?[a-z]+|\d+/g) ?? []);

  if (words.length === 0) {
    return alertName;
  }

  return words
    .map((word, index) => {
      const upperWord = word.toUpperCase();
      if (alertTitleAcronyms.has(upperWord)) {
        return upperWord;
      }
      if (index === 0) {
        return word.charAt(0).toUpperCase() + word.slice(1).toLowerCase();
      }
      return word.toLowerCase();
    })
    .join(' ');
}

/** Builds a stable row key keyed by state group, device, and alert name (with collision suffix only on duplicates). */
export function alertRowKey(
  alert: AlertsPanelModel['firingAlerts'][number],
  stateGroup: string,
  duplicateIndex = 0,
): string {
  const baseKey = `${stateGroup}:${alert.deviceId}:${alert.alertName}`;
  return duplicateIndex > 0 ? `${baseKey}:${duplicateIndex}` : baseKey;
}

function assignStableAlertKeys(
  alerts: AlertsPanelModel['firingAlerts'],
  stateGroup: string,
): Array<{ alert: AlertsPanelModel['firingAlerts'][number]; key: string }> {
  const seenCounts = new Map<string, number>();
  return alerts.map((alert) => {
    const baseKey = alertRowKey(alert, stateGroup, 0);
    const duplicateIndex = seenCounts.get(baseKey) ?? 0;
    seenCounts.set(baseKey, duplicateIndex + 1);
    return {
      alert,
      key: duplicateIndex === 0 ? baseKey : alertRowKey(alert, stateGroup, duplicateIndex),
    };
  });
}

/** Renders the AlertsPanel component within the UI component boundary. */
export function AlertsPanel({
  model,
  onOpenAlertsWorkspace,
  onSilenceDevice,
  canManageAlerts,
}: AlertsPanelProps) {
  const { activeAlertCount, firingAlerts, resolvedAlerts, prometheusDiagnostics } = model;
  const [visibleFiringCount, setVisibleFiringCount] = useState(ALERTS_PAGE_SIZE);
  const [visibleResolvedCount, setVisibleResolvedCount] = useState(ALERTS_PAGE_SIZE);

  const keyedFiringAlerts = useMemo(
    () => assignStableAlertKeys(firingAlerts, 'firing'),
    [firingAlerts],
  );
  const keyedResolvedAlerts = useMemo(
    () => assignStableAlertKeys(resolvedAlerts, 'resolved'),
    [resolvedAlerts],
  );

  const displayedFiringAlerts =
    keyedFiringAlerts.length > ALERTS_PAGE_SIZE
      ? keyedFiringAlerts.slice(0, visibleFiringCount)
      : keyedFiringAlerts;
  const remainingFiringCount = Math.max(keyedFiringAlerts.length - displayedFiringAlerts.length, 0);

  const displayedResolvedAlerts =
    keyedResolvedAlerts.length > ALERTS_PAGE_SIZE
      ? keyedResolvedAlerts.slice(0, visibleResolvedCount)
      : keyedResolvedAlerts;
  const remainingResolvedCount = Math.max(
    keyedResolvedAlerts.length - displayedResolvedAlerts.length,
    0,
  );

  const hasActiveAlerts = activeAlertCount > 0 || firingAlerts.length > 0;
  const hiddenActiveAlerts = Math.max(activeAlertCount - firingAlerts.length, 0);
  const activeAlertLabel = activeAlertCount === 1 ? 'active alert' : 'active alerts';
  const hiddenActiveAlertsMessage =
    firingAlerts.length === 0
      ? `Runtime reports ${activeAlertCount} ${activeAlertLabel}, but no individual rows can be shown ` +
        'right now.'
      : `Runtime reports ${activeAlertCount} ${activeAlertLabel}, but only ${firingAlerts.length} can ` +
        'be shown as individual rows right now.';

  return (
    <div className="space-y-4">
      {onOpenAlertsWorkspace && (
        <div className="flex items-center justify-end">
          <Button
            size="xs"
            variant="secondary"
            rightIcon={<MaterialIcon name="open_in_new" size={14} />}
            onClick={onOpenAlertsWorkspace}
          >
            Manage Alerts
          </Button>
        </div>
      )}

      {prometheusDiagnostics && (
        <InlineNotice tone="error" title={prometheusDiagnostics.title}>
          {prometheusDiagnostics.detail}
        </InlineNotice>
      )}

      {hasActiveAlerts ? (
        <div className="space-y-2.5">
          <h3 className="border-b border-outline pb-2 text-xs font-semibold text-on-bg">
            Active alerts ({activeAlertCount})
          </h3>
          {hiddenActiveAlerts > 0 && (
            <p className="text-xs text-on-bg-secondary">{hiddenActiveAlertsMessage}</p>
          )}
          <div className="space-y-2">
            {displayedFiringAlerts.map(({ alert, key }) => (
              <div
                key={key}
                className="space-y-1.5 rounded-lg bg-elevated p-3 ring-1 ring-outline transition-colors duration-150"
              >
                <div className="flex items-center justify-between gap-2">
                  <div className="flex min-w-0 items-center gap-2">
                    {stateBadge(alert.state)}
                    <span className="truncate text-sm font-medium text-on-bg">
                      {alert.deviceLabel}
                    </span>
                  </div>
                  {severityBadge(alert.severity)}
                </div>
                <p className="text-xs font-medium text-on-bg">
                  Problem: {readableAlertTitle(alert.alertName)}
                </p>
                <p className="text-xs leading-relaxed text-on-bg-secondary">
                  Details: {alert.summary}
                </p>
                {onSilenceDevice && canManageAlerts && alert.deviceId && (
                  <div className="flex items-center justify-end pt-1">
                    <Button
                      size="xs"
                      variant="ghost"
                      leftIcon={<MaterialIcon name="block" size={14} />}
                      aria-label={`Silence alerts for ${alert.deviceLabel}`}
                      onClick={() => onSilenceDevice(alert.deviceId)}
                    >
                      Silence
                    </Button>
                  </div>
                )}
              </div>
            ))}
          </div>
          {keyedFiringAlerts.length > ALERTS_PAGE_SIZE && (
            <div className="flex items-center justify-between gap-2 pt-1 text-xs text-on-bg-secondary">
              <span className="font-mono theia-tabular">
                Showing {displayedFiringAlerts.length} of {keyedFiringAlerts.length} active alerts
              </span>
              {remainingFiringCount > 0 ? (
                <Button
                  size="xs"
                  variant="secondary"
                  onClick={() => setVisibleFiringCount((count) => count + ALERTS_PAGE_SIZE)}
                >
                  Show more ({remainingFiringCount} remaining)
                </Button>
              ) : (
                <Button
                  size="xs"
                  variant="secondary"
                  onClick={() => setVisibleFiringCount(ALERTS_PAGE_SIZE)}
                >
                  Show fewer
                </Button>
              )}
            </div>
          )}
        </div>
      ) : (
        <EmptyState
          icon="check_circle"
          title="No active alerts"
          description="All systems operational across the active map."
        />
      )}

      {resolvedAlerts.length > 0 && (
        <div className="space-y-2.5 pt-2">
          <h3 className="border-b border-outline pb-2 text-xs font-semibold text-on-bg-secondary">
            Resolved alerts ({resolvedAlerts.length})
          </h3>
          <div className="space-y-2">
            {displayedResolvedAlerts.map(({ alert, key }) => (
              <div
                key={key}
                className="space-y-1.5 rounded-lg bg-surface-container/60 p-3 opacity-75 ring-1 ring-outline/80 transition-colors duration-150"
              >
                <div className="flex items-center justify-between gap-2">
                  <div className="flex min-w-0 items-center gap-2">
                    {stateBadge(alert.state)}
                    <span className="truncate text-sm font-medium text-on-bg">
                      {alert.deviceLabel}
                    </span>
                  </div>
                  {severityBadge(alert.severity)}
                </div>
                <p className="text-xs text-on-bg-secondary">
                  Problem: {readableAlertTitle(alert.alertName)}
                </p>
                <p className="text-xs text-on-bg-muted">Details: {alert.summary}</p>
              </div>
            ))}
          </div>
          {keyedResolvedAlerts.length > ALERTS_PAGE_SIZE && (
            <div className="flex items-center justify-between gap-2 pt-1 text-xs text-on-bg-secondary">
              <span className="font-mono theia-tabular">
                Showing {displayedResolvedAlerts.length} of {keyedResolvedAlerts.length} resolved
                alerts
              </span>
              {remainingResolvedCount > 0 ? (
                <Button
                  size="xs"
                  variant="secondary"
                  onClick={() => setVisibleResolvedCount((count) => count + ALERTS_PAGE_SIZE)}
                >
                  Show more resolved ({remainingResolvedCount} remaining)
                </Button>
              ) : (
                <Button
                  size="xs"
                  variant="secondary"
                  onClick={() => setVisibleResolvedCount(ALERTS_PAGE_SIZE)}
                >
                  Show fewer
                </Button>
              )}
            </div>
          )}
        </div>
      )}
    </div>
  );
}
