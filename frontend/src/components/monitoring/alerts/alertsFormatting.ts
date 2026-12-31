/**
 * Pure formatting and mapping helpers for the Monitoring Alerts workspace.
 * Uses structural interfaces so callers can pass canonical DTOs from monitoringAlerts.ts
 * without creating circular or tight coupling across parallel waves.
 */

export type AlertNotificationChannelType = 'webhook' | 'telegram' | 'email' | 'slack';

export interface AlertConditionLike {
  operator: string;
  threshold?: number | null;
  resolve_threshold?: number | null;
  log_window_seconds?: number;
}

export interface ChannelOriginConfigLike {
  webhook_url?: string;
  telegram_api_base_url?: string;
  smtp_host?: string;
  smtp_port?: number;
  smtp_tls_mode?: string;
}

export interface ChannelTargetSummaryConfigLike {
  webhook_url?: string;
  telegram_chat_id?: string;
  smtp_host?: string;
  smtp_port?: number;
  smtp_to?: string[];
  slack_channel?: string;
}

const DEFAULT_TELEGRAM_API_BASE_URL = 'https://api.telegram.org';
const DEFAULT_SMTP_PORT = 587;

const OPERATOR_SYMBOLS: Record<string, string> = {
  '>': '>',
  '>=': '>=',
  '<': '<',
  '<=': '<=',
  '==': '==',
  '!=': '!=',
  present: 'present',
  gt: '>',
  gte: '>=',
  lt: '<',
  lte: '<=',
  eq: '==',
  neq: '!=',
};

function formatTwoUnitDuration(totalSeconds: number): string {
  const safeSeconds = Math.max(0, Math.floor(totalSeconds));
  if (safeSeconds < 60) {
    return `${safeSeconds}s`;
  }
  if (safeSeconds < 3600) {
    const minutes = Math.floor(safeSeconds / 60);
    const seconds = safeSeconds % 60;
    return seconds > 0 ? `${minutes}m ${seconds}s` : `${minutes}m`;
  }
  if (safeSeconds < 86400) {
    const hours = Math.floor(safeSeconds / 3600);
    const minutes = Math.floor((safeSeconds % 3600) / 60);
    return minutes > 0 ? `${hours}h ${minutes}m` : `${hours}h`;
  }
  const days = Math.floor(safeSeconds / 86400);
  const hours = Math.floor((safeSeconds % 86400) / 3600);
  return hours > 0 ? `${days}d ${hours}h` : `${days}d`;
}

/** Formats an elapsed duration from an ISO timestamp to now (e.g. `42s`, `5m 12s`, `2h 15m`, `3d 4h`, or `—`). */
export function formatAlertDuration(sinceIso?: string | null, nowMs?: number): string {
  if (!sinceIso) {
    return '—';
  }
  const sinceMs = Date.parse(sinceIso);
  if (Number.isNaN(sinceMs)) {
    return '—';
  }
  const referenceMs = typeof nowMs === 'number' && Number.isFinite(nowMs) ? nowMs : Date.now();
  const diffSeconds = Math.max(0, Math.floor((referenceMs - sinceMs) / 1000));
  return formatTwoUnitDuration(diffSeconds);
}

/** Formats remaining time until an ISO expiration timestamp (e.g. `2h 15m`, `Expired`, or `—`). */
export function formatAlertRemaining(endsAtIso?: string | null, nowMs?: number): string {
  if (!endsAtIso) {
    return '—';
  }
  const endsMs = Date.parse(endsAtIso);
  if (Number.isNaN(endsMs)) {
    return '—';
  }
  const referenceMs = typeof nowMs === 'number' && Number.isFinite(nowMs) ? nowMs : Date.now();
  const diffMs = endsMs - referenceMs;
  if (diffMs <= 0) {
    return 'Expired';
  }
  return formatTwoUnitDuration(Math.ceil(diffMs / 1000));
}

/** Formats an ISO timestamp into a concise fixed-width tabular timestamp (`YYYY-MM-DD HH:mm:ss`). */
export function formatAlertTimestamp(iso?: string | null): string {
  if (!iso) {
    return '—';
  }
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) {
    return '—';
  }
  const year = date.getFullYear();
  const month = String(date.getMonth() + 1).padStart(2, '0');
  const day = String(date.getDate()).padStart(2, '0');
  const hours = String(date.getHours()).padStart(2, '0');
  const minutes = String(date.getMinutes()).padStart(2, '0');
  const seconds = String(date.getSeconds()).padStart(2, '0');
  return `${year}-${month}-${day} ${hours}:${minutes}:${seconds}`;
}

/** Formats a duration in seconds compactly (e.g. `0s`, `30s`, `5m`, `4h`, `1d`). */
export function formatSecondsCompact(seconds: number): string {
  if (!Number.isFinite(seconds) || seconds <= 0) {
    return '0s';
  }
  const total = Math.floor(seconds);
  if (total === 0) {
    return '0s';
  }
  if (total % 86400 === 0) {
    return `${total / 86400}d`;
  }
  if (total % 3600 === 0) {
    return `${total / 3600}h`;
  }
  if (total % 60 === 0) {
    return `${total / 60}m`;
  }
  return formatTwoUnitDuration(total);
}

/** Maps an alert severity string to a StatusBadge/StatusGlyph operational status. */
export function severityToStatus(severity: string): 'critical' | 'warning' | 'unknown' {
  const normalized = severity.trim().toLowerCase();
  if (normalized === 'critical') {
    return 'critical';
  }
  if (normalized === 'warning') {
    return 'warning';
  }
  return 'unknown';
}

/** Maps an alert incident state (and optional silence flag) to an operational status. */
export function incidentStateToStatus(
  state: string,
  silenced?: boolean,
): 'down' | 'probing' | 'ok' | 'unknown' {
  if (silenced) {
    return 'unknown';
  }
  const normalized = state.trim().toLowerCase();
  if (normalized === 'firing') {
    return 'down';
  }
  if (normalized === 'pending') {
    return 'probing';
  }
  if (normalized === 'resolved' || normalized === 'ok') {
    return 'ok';
  }
  return 'unknown';
}

/** Formats a rule's threshold/presence condition and window/for duration (e.g. `> 85 for 1m`). */
export function formatRuleCondition(
  condition: AlertConditionLike,
  forSeconds: number,
  kind?: string,
): string {
  const rawOp = (condition.operator ?? '').trim();
  const op = OPERATOR_SYMBOLS[rawOp] ?? rawOp;

  const parts: string[] = [];
  if (op === 'present') {
    parts.push('present');
  } else if (typeof condition.threshold === 'number' && Number.isFinite(condition.threshold)) {
    parts.push(`${op} ${condition.threshold}`);
  } else if (op) {
    parts.push(op);
  }

  if (
    kind === 'log' &&
    typeof condition.log_window_seconds === 'number' &&
    Number.isFinite(condition.log_window_seconds) &&
    condition.log_window_seconds > 0
  ) {
    parts.push(`in ${formatSecondsCompact(condition.log_window_seconds)}`);
  }

  if (typeof forSeconds === 'number' && Number.isFinite(forSeconds) && forSeconds > 0) {
    parts.push(`for ${formatSecondsCompact(forSeconds)}`);
  }

  if (
    op !== 'present' &&
    typeof condition.resolve_threshold === 'number' &&
    Number.isFinite(condition.resolve_threshold)
  ) {
    parts.push(`(resolve ${condition.resolve_threshold})`);
  }

  return parts.join(' ') || '—';
}

function normalizeHttpOrigin(rawUrl: string): string {
  const trimmed = rawUrl.trim();
  if (!trimmed) {
    return '';
  }
  try {
    const parsed = new URL(trimmed);
    if (parsed.protocol === 'http:' || parsed.protocol === 'https:') {
      return parsed.origin.toLowerCase();
    }
  } catch {
    // Fall back to normalized raw string when URL is incomplete while typing.
  }
  return trimmed.toLowerCase();
}

/**
 * Computes a stable origin key for a notification channel so the edit modal can detect
 * target origin changes that invalidate saved encrypted credentials.
 */
export function extractChannelOriginKey(
  type: AlertNotificationChannelType,
  config: ChannelOriginConfigLike,
): string {
  switch (type) {
    case 'webhook':
      return normalizeHttpOrigin(config.webhook_url ?? '');
    case 'telegram':
      return normalizeHttpOrigin(
        config.telegram_api_base_url?.trim() || DEFAULT_TELEGRAM_API_BASE_URL,
      );
    case 'email': {
      const host = (config.smtp_host ?? '').trim().toLowerCase();
      if (!host) {
        return '';
      }
      const port =
        typeof config.smtp_port === 'number' &&
        Number.isFinite(config.smtp_port) &&
        config.smtp_port > 0
          ? Math.floor(config.smtp_port)
          : DEFAULT_SMTP_PORT;
      return `${host}:${port}`;
    }
    case 'slack':
      return 'slack';
  }
}

function redactWebhookUrl(rawUrl: string): string {
  const trimmed = rawUrl.trim();
  if (!trimmed) {
    return '—';
  }
  try {
    const parsed = new URL(trimmed);
    if (parsed.protocol === 'http:' || parsed.protocol === 'https:') {
      return `${parsed.protocol}//${parsed.host}${parsed.pathname}`;
    }
  } catch {
    // Fall through to defensive string redaction below.
  }
  const withoutQueryOrHash = trimmed.split(/[?#]/, 1)[0] ?? '';
  return withoutQueryOrHash.replace(/^([a-zA-Z][a-zA-Z0-9+.-]*:\/\/)[^/@]+@/, '$1') || '—';
}

/**
 * Produces a display-safe target summary for a notification channel.
 * Always strips userinfo, query strings, and fragments from webhook URLs before rendering.
 */
export function sanitizeChannelTargetSummary(
  type: AlertNotificationChannelType,
  config: ChannelTargetSummaryConfigLike,
): string {
  switch (type) {
    case 'webhook':
      return redactWebhookUrl(config.webhook_url ?? '');
    case 'telegram': {
      const chatId = (config.telegram_chat_id ?? '').trim();
      return chatId ? `Chat ${chatId}` : '—';
    }
    case 'email': {
      const host = (config.smtp_host ?? '').trim();
      const port =
        typeof config.smtp_port === 'number' &&
        Number.isFinite(config.smtp_port) &&
        config.smtp_port > 0
          ? Math.floor(config.smtp_port)
          : DEFAULT_SMTP_PORT;
      const recipients = (config.smtp_to ?? []).map((entry) => entry.trim()).filter(Boolean);
      const recipientLabel =
        recipients.length === 0
          ? ''
          : recipients.length === 1
            ? recipients[0]
            : `${recipients[0]} +${recipients.length - 1}`;
      if (recipientLabel && host) {
        return `${recipientLabel} via ${host}:${port}`;
      }
      if (recipientLabel) {
        return recipientLabel;
      }
      return host ? `${host}:${port}` : '—';
    }
    case 'slack': {
      const channel = (config.slack_channel ?? '').trim();
      return channel || 'Default webhook channel';
    }
  }
}
