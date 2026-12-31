/**
 * Create & Edit modal for Monitoring Notification Channels (Milestone 6).
 * Mirrors DatasourceFormModal secret-preservation UX: write-only secrets, visibility toggles,
 * saved-credential lock indicator, origin-change warning via extractChannelOriginKey,
 * clear_secret support for optional-secret channels, and inline Test Delivery.
 */
import { type FormEvent, useEffect, useId, useMemo, useState } from 'react';
import {
  type CreateNotificationChannelInput,
  createNotificationChannel,
  type NotificationChannel,
  type NotificationChannelConfig,
  type NotificationChannelSecretsInput,
  type NotificationChannelTestResult,
  type NotificationChannelType,
  type SMTPTLSMode,
  type TestNotificationChannelDraftInput,
  testNotificationChannelDraft,
  type UpdateNotificationChannelInput,
  updateNotificationChannel,
} from '../../../api/monitoringAlerts';
import { MaterialIcon } from '../../MaterialIcon';
import { ModalDialog } from '../../ModalDialog';
import {
  Badge,
  Button,
  FormField,
  IconButton,
  InlineNotice,
  Input,
  Select,
  Textarea,
} from '../../ui';
import { extractChannelOriginKey } from './alertsFormatting';

export interface NotificationChannelFormModalProps {
  open: boolean;
  editing: NotificationChannel | null;
  onClose: () => void;
  onSaved: () => Promise<void> | void;
}

interface HeaderRow {
  id: string;
  key: string;
  value: string;
}

const CHANNEL_TYPE_OPTIONS: Array<{ value: NotificationChannelType; label: string }> = [
  { value: 'webhook', label: 'Webhook' },
  { value: 'telegram', label: 'Telegram' },
  { value: 'email', label: 'Email (SMTP)' },
  { value: 'slack', label: 'Slack' },
];

const FORBIDDEN_WEBHOOK_HEADERS = new Set([
  'authorization',
  'host',
  'content-type',
  'x-theia-signature-256',
]);

function validateWebhookEndpoint(
  raw: string,
  requireHttpsOnly: boolean,
  label: string,
): string | null {
  const trimmed = raw.trim();
  if (!trimmed) {
    return `${label} is required.`;
  }
  if (/[\r\n\0]/.test(trimmed)) {
    return `${label} contains invalid control characters.`;
  }
  try {
    const parsed = new URL(trimmed);
    if (requireHttpsOnly) {
      if (parsed.protocol !== 'https:') {
        return `${label} must start with https://.`;
      }
    } else if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') {
      return `${label} must start with http:// or https://.`;
    }
    if (!parsed.hostname) {
      return `${label} must include a valid hostname.`;
    }
    if (parsed.username || parsed.password) {
      return `Do not embed credentials in ${label}.`;
    }
    if (parsed.hash) {
      return `${label} must not include a URL fragment (#).`;
    }
  } catch {
    return `Enter a valid ${requireHttpsOnly ? 'https://' : 'http:// or https://'} URL.`;
  }
  return null;
}

function validateOptionalBaseUrl(raw: string): string | null {
  const trimmed = raw.trim();
  if (!trimmed) return null;
  if (/[\r\n\0]/.test(trimmed)) {
    return 'Telegram API base URL contains invalid control characters.';
  }
  try {
    const parsed = new URL(trimmed);
    if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') {
      return 'Telegram API base URL must start with http:// or https://.';
    }
    if (!parsed.hostname) {
      return 'Telegram API base URL must include a valid hostname.';
    }
    if (parsed.username || parsed.password) {
      return 'Do not embed credentials in the Telegram API base URL.';
    }
    if (parsed.search || parsed.hash) {
      return 'Telegram API base URL must not include query parameters or fragments.';
    }
  } catch {
    return 'Enter a valid http:// or https:// URL.';
  }
  return null;
}

function parseRecipientList(raw: string): string[] {
  return raw
    .split(/[\n,]+/)
    .map((entry) => entry.trim())
    .filter(Boolean);
}

/** Renders the accessible Create/Edit modal for Monitoring Notification Channels. */
export function NotificationChannelFormModal({
  open,
  editing,
  onClose,
  onSaved,
}: NotificationChannelFormModalProps) {
  const titleId = useId();
  const isEdit = editing !== null;

  const [name, setName] = useState('');
  const [type, setType] = useState<NotificationChannelType>('webhook');
  const [enabled, setEnabled] = useState(true);

  // Webhook fields
  const [webhookUrl, setWebhookUrl] = useState('');
  const [webhookMethod, setWebhookMethod] = useState<'POST' | 'PUT'>('POST');
  const [webhookHeaders, setWebhookHeaders] = useState<HeaderRow[]>([]);
  const [webhookAuthHeader, setWebhookAuthHeader] = useState('');
  const [webhookSecret, setWebhookSecret] = useState('');

  // Telegram fields
  const [telegramChatId, setTelegramChatId] = useState('');
  const [telegramThreadId, setTelegramThreadId] = useState('');
  const [telegramApiBaseUrl, setTelegramApiBaseUrl] = useState('');
  const [telegramBotToken, setTelegramBotToken] = useState('');

  // Email (SMTP) fields
  const [smtpHost, setSmtpHost] = useState('');
  const [smtpPort, setSmtpPort] = useState('587');
  const [smtpTlsMode, setSmtpTlsMode] = useState<SMTPTLSMode>('starttls');
  const [smtpUsername, setSmtpUsername] = useState('');
  const [smtpPassword, setSmtpPassword] = useState('');
  const [smtpFrom, setSmtpFrom] = useState('');
  const [smtpTo, setSmtpTo] = useState('');
  const [smtpSubjectPrefix, setSmtpSubjectPrefix] = useState('');

  // Slack fields
  const [slackChannel, setSlackChannel] = useState('');
  const [slackUsername, setSlackUsername] = useState('');
  const [slackWebhookUrl, setSlackWebhookUrl] = useState('');

  // Shared transport & secret state
  const [tlsSkipVerify, setTlsSkipVerify] = useState(false);
  const [showSecrets, setShowSecrets] = useState(false);
  const [clearSecret, setClearSecret] = useState(false);

  const [formError, setFormError] = useState<string | null>(null);
  const [saving, setSaving] = useState(false);
  const [testing, setTesting] = useState(false);
  const [testResult, setTestResult] = useState<NotificationChannelTestResult | null>(null);

  useEffect(() => {
    if (!open) return;

    if (editing) {
      const cfg = editing.config ?? {};
      setName(editing.name);
      setType(editing.type);
      setEnabled(editing.enabled);

      setWebhookUrl(cfg.webhook_url ?? '');
      setWebhookMethod(cfg.webhook_method === 'PUT' ? 'PUT' : 'POST');
      const existingHeaders = Object.entries(cfg.webhook_headers ?? {}).map(
        ([key, value], idx) => ({
          id: `wh-${idx}-${key}`,
          key,
          value,
        }),
      );
      setWebhookHeaders(existingHeaders);
      setWebhookAuthHeader('');
      setWebhookSecret('');

      setTelegramChatId(cfg.telegram_chat_id ?? '');
      setTelegramThreadId(
        typeof cfg.telegram_thread_id === 'number' ? String(cfg.telegram_thread_id) : '',
      );
      setTelegramApiBaseUrl(cfg.telegram_api_base_url ?? '');
      setTelegramBotToken('');

      setSmtpHost(cfg.smtp_host ?? '');
      setSmtpPort(String(cfg.smtp_port || 587));
      setSmtpTlsMode(cfg.smtp_tls_mode ?? 'starttls');
      setSmtpUsername(cfg.smtp_username ?? '');
      setSmtpPassword('');
      setSmtpFrom(cfg.smtp_from ?? '');
      setSmtpTo((cfg.smtp_to ?? []).join('\n'));
      setSmtpSubjectPrefix(cfg.smtp_subject_prefix ?? '');

      setSlackChannel(cfg.slack_channel ?? '');
      setSlackUsername(cfg.slack_username ?? '');
      setSlackWebhookUrl('');

      setTlsSkipVerify(Boolean(cfg.tls_skip_verify));
    } else {
      setName('');
      setType('webhook');
      setEnabled(true);

      setWebhookUrl('');
      setWebhookMethod('POST');
      setWebhookHeaders([]);
      setWebhookAuthHeader('');
      setWebhookSecret('');

      setTelegramChatId('');
      setTelegramThreadId('');
      setTelegramApiBaseUrl('');
      setTelegramBotToken('');

      setSmtpHost('');
      setSmtpPort('587');
      setSmtpTlsMode('starttls');
      setSmtpUsername('');
      setSmtpPassword('');
      setSmtpFrom('');
      setSmtpTo('');
      setSmtpSubjectPrefix('');

      setSlackChannel('');
      setSlackUsername('');
      setSlackWebhookUrl('');

      setTlsSkipVerify(false);
    }

    setShowSecrets(false);
    setClearSecret(false);
    setFormError(null);
    setTestResult(null);
  }, [editing, open]);

  const hasSavedSecret = Boolean(isEdit && editing?.has_secret);
  const canClearSecret = hasSavedSecret && type !== 'telegram' && type !== 'slack';

  const originChanged = useMemo(() => {
    if (!isEdit || !editing?.has_secret) return false;
    const originalOrigin = extractChannelOriginKey(editing.type, editing.config ?? {});
    const parsedPort = Number.parseInt(smtpPort, 10);
    const draftOrigin = extractChannelOriginKey(type, {
      webhook_url: webhookUrl,
      telegram_api_base_url: telegramApiBaseUrl,
      smtp_host: smtpHost,
      smtp_port: Number.isFinite(parsedPort) ? parsedPort : 587,
      smtp_tls_mode: smtpTlsMode,
    });
    return Boolean(originalOrigin && draftOrigin && originalOrigin !== draftOrigin);
  }, [editing, isEdit, smtpHost, smtpPort, smtpTlsMode, telegramApiBaseUrl, type, webhookUrl]);

  const emailTlsDowngradedToNone = useMemo(() => {
    if (!isEdit || !editing?.has_secret || type !== 'email') return false;
    const originalTls = editing.config?.smtp_tls_mode ?? 'starttls';
    return originalTls !== 'none' && smtpTlsMode === 'none';
  }, [editing, isEdit, smtpTlsMode, type]);

  const autoClearEmailSecret = type === 'email' && smtpTlsMode === 'none' && hasSavedSecret;
  const effectiveClearSecret = (canClearSecret && clearSecret) || autoClearEmailSecret;
  const showOriginChangedWarning =
    originChanged && (type !== 'webhook' || !webhookAuthHeader.trim() || !webhookSecret.trim());

  const secretPlaceholder =
    hasSavedSecret && !clearSecret && !originChanged
      ? 'Leave blank to keep saved credentials'
      : undefined;

  const buildPayload = (): {
    config?: NotificationChannelConfig;
    secrets?: NotificationChannelSecretsInput;
    error?: string;
  } => {
    if (type === 'webhook') {
      const urlErr = validateWebhookEndpoint(webhookUrl, false, 'Webhook URL');
      if (urlErr) return { error: urlErr };

      const headers: Record<string, string> = {};
      for (const row of webhookHeaders) {
        const key = row.key.trim();
        const value = row.value.trim();
        if (!key && !value) continue;
        if (!key || !value) {
          return { error: 'Every custom webhook header row must include both a name and a value.' };
        }
        if (FORBIDDEN_WEBHOOK_HEADERS.has(key.toLowerCase())) {
          return {
            error: `Header "${key}" is reserved and cannot be added to non-secret custom headers. Use the dedicated Authorization or HMAC Secret fields instead.`,
          };
        }
        headers[key] = value;
      }

      const config: NotificationChannelConfig = {
        webhook_url: webhookUrl.trim(),
        webhook_method: webhookMethod,
        ...(Object.keys(headers).length > 0 ? { webhook_headers: headers } : {}),
        tls_skip_verify: tlsSkipVerify,
      };

      const secrets: NotificationChannelSecretsInput = {};
      if (!clearSecret) {
        if (webhookAuthHeader.trim()) secrets.webhook_auth_header = webhookAuthHeader.trim();
        if (webhookSecret.trim()) secrets.webhook_secret = webhookSecret.trim();
      }
      return {
        config,
        ...(Object.keys(secrets).length > 0 ? { secrets } : {}),
      };
    }

    if (type === 'telegram') {
      const chatId = telegramChatId.trim();
      if (!chatId) {
        return { error: 'Telegram Chat ID is required.' };
      }
      let threadId: number | undefined;
      if (telegramThreadId.trim()) {
        const parsed = Number.parseInt(telegramThreadId.trim(), 10);
        if (!Number.isFinite(parsed) || parsed <= 0 || String(parsed) !== telegramThreadId.trim()) {
          return { error: 'Telegram Thread ID must be a positive integer.' };
        }
        threadId = parsed;
      }
      const baseErr = validateOptionalBaseUrl(telegramApiBaseUrl);
      if (baseErr) return { error: baseErr };

      const token = telegramBotToken.trim();
      const canReuseSaved = hasSavedSecret && !originChanged;
      if (!token && !canReuseSaved) {
        return {
          error: originChanged
            ? 'Re-enter the Telegram Bot Token after changing the API base URL.'
            : 'Telegram Bot Token is required.',
        };
      }

      const config: NotificationChannelConfig = {
        telegram_chat_id: chatId,
        ...(threadId !== undefined ? { telegram_thread_id: threadId } : {}),
        ...(telegramApiBaseUrl.trim() ? { telegram_api_base_url: telegramApiBaseUrl.trim() } : {}),
      };

      return {
        config,
        ...(token ? { secrets: { telegram_bot_token: token } } : {}),
      };
    }

    if (type === 'email') {
      const host = smtpHost.trim();
      if (!host) {
        return { error: 'SMTP Host is required.' };
      }
      const port = Number.parseInt(smtpPort.trim(), 10);
      if (!Number.isFinite(port) || port < 1 || port > 65535) {
        return { error: 'SMTP Port must be a whole number between 1 and 65535.' };
      }
      const from = smtpFrom.trim();
      if (!from.includes('@')) {
        return { error: 'A valid SMTP From address is required.' };
      }
      const recipients = parseRecipientList(smtpTo);
      if (recipients.length === 0 || recipients.length > 20) {
        return { error: 'Enter between 1 and 20 recipient email addresses.' };
      }

      const noTls = smtpTlsMode === 'none';
      const config: NotificationChannelConfig = {
        smtp_host: host,
        smtp_port: port,
        smtp_tls_mode: smtpTlsMode,
        ...(!noTls && smtpUsername.trim() ? { smtp_username: smtpUsername.trim() } : {}),
        smtp_from: from,
        smtp_to: recipients,
        ...(smtpSubjectPrefix.trim() ? { smtp_subject_prefix: smtpSubjectPrefix.trim() } : {}),
        tls_skip_verify: noTls ? false : tlsSkipVerify,
      };

      const secrets: NotificationChannelSecretsInput = {};
      if (!noTls && !clearSecret && smtpPassword) {
        secrets.smtp_password = smtpPassword;
      }

      return {
        config,
        ...(Object.keys(secrets).length > 0 ? { secrets } : {}),
      };
    }

    // Slack
    const slackUrl = slackWebhookUrl.trim();
    if (slackUrl) {
      const slackErr = validateWebhookEndpoint(slackUrl, true, 'Slack Incoming Webhook URL');
      if (slackErr) return { error: slackErr };
    } else if (!hasSavedSecret) {
      return { error: 'Slack Incoming Webhook URL is required.' };
    }

    const config: NotificationChannelConfig = {
      ...(slackChannel.trim() ? { slack_channel: slackChannel.trim() } : {}),
      ...(slackUsername.trim() ? { slack_username: slackUsername.trim() } : {}),
    };

    return {
      config,
      ...(slackUrl ? { secrets: { slack_webhook_url: slackUrl } } : {}),
    };
  };

  const handleTestDelivery = async () => {
    setFormError(null);
    setTestResult(null);

    const built = buildPayload();
    if (built.error || !built.config) {
      setFormError(built.error ?? 'Check channel configuration before testing.');
      return;
    }

    const payload: TestNotificationChannelDraftInput = {
      ...(isEdit && editing ? { channel_id: editing.id } : {}),
      ...(name.trim() ? { name: name.trim() } : {}),
      type,
      config: built.config,
      ...(built.secrets ? { secrets: built.secrets } : {}),
      ...(effectiveClearSecret ? { clear_secret: true } : {}),
    };

    setTesting(true);
    try {
      const result = await testNotificationChannelDraft(payload);
      setTestResult(result);
    } catch (err: unknown) {
      setFormError(err instanceof Error ? err.message : 'Test delivery failed.');
    } finally {
      setTesting(false);
    }
  };

  const handleSubmit = async (event: FormEvent) => {
    event.preventDefault();
    setFormError(null);

    const trimmedName = name.trim();
    if (!trimmedName || trimmedName.length > 128) {
      setFormError('Channel name is required (1-128 characters).');
      return;
    }

    const built = buildPayload();
    if (built.error || !built.config) {
      setFormError(built.error ?? 'Invalid channel configuration.');
      return;
    }

    setSaving(true);
    try {
      if (isEdit && editing) {
        const updatePayload: UpdateNotificationChannelInput = {
          name: trimmedName,
          enabled,
          config: built.config,
          ...(built.secrets ? { secrets: built.secrets } : {}),
          ...(effectiveClearSecret ? { clear_secret: true } : {}),
        };
        await updateNotificationChannel(editing.id, updatePayload);
      } else {
        const createPayload: CreateNotificationChannelInput = {
          name: trimmedName,
          type,
          enabled,
          config: built.config,
          ...(built.secrets ? { secrets: built.secrets } : {}),
        };
        await createNotificationChannel(createPayload);
      }
      await onSaved();
      onClose();
    } catch (err: unknown) {
      setFormError(err instanceof Error ? err.message : 'Failed to save notification channel.');
    } finally {
      setSaving(false);
    }
  };

  const busy = saving || testing;

  return (
    <ModalDialog
      open={open}
      onClose={() => {
        if (!busy) onClose();
      }}
      titleId={titleId}
      closeDisabled={busy}
      panelClassName="w-full max-w-2xl max-h-[90vh] overflow-y-auto rounded-xl border border-outline-strong bg-surface p-5 shadow-panel outline-none"
    >
      <form onSubmit={(event) => void handleSubmit(event)} className="space-y-4">
        {/* Header */}
        <div className="flex items-center justify-between gap-2 border-b border-outline pb-3">
          <div>
            <h2 id={titleId} className="text-sm font-semibold text-on-bg">
              {isEdit ? 'Edit Notification Channel' : 'Add Notification Channel'}
            </h2>
            <p className="mt-0.5 text-xs text-on-bg-secondary">
              Secrets are encrypted at rest with the server keyring and never returned in API
              responses.
            </p>
          </div>
          <IconButton
            variant="ghost"
            size="sm"
            aria-label="Close notification channel dialog"
            onClick={onClose}
            disabled={busy}
          >
            <MaterialIcon name="close" size={18} />
          </IconButton>
        </div>

        {formError && (
          <InlineNotice tone="error" title="Validation error">
            {formError}
          </InlineNotice>
        )}

        {hasSavedSecret && (
          <div className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-outline bg-surface-container px-3 py-2 text-xs">
            <span className="inline-flex items-center gap-1.5 font-medium text-on-bg">
              <MaterialIcon name="lock" size={14} />
              <span>Credentials saved</span>
            </span>
            <span className="text-on-bg-secondary">
              Leave secret fields blank to preserve saved credentials.
            </span>
          </div>
        )}

        {showOriginChangedWarning && (
          <InlineNotice tone="warning" title="Target host or origin changed">
            {type === 'webhook'
              ? 'Changing the webhook origin prevents reusing saved encrypted credentials. Re-enter any Authorization Header and HMAC Signing Secret you want to keep before testing or saving.'
              : 'Changing the target host or origin prevents reusing saved encrypted credentials. Re-enter your credentials below before testing or saving.'}
          </InlineNotice>
        )}

        {emailTlsDowngradedToNone && (
          <InlineNotice tone="warning" title="TLS mode downgraded to None">
            SMTP authentication is disabled when TLS is set to None. Saving clears the stored SMTP
            password and sends without authentication.
          </InlineNotice>
        )}

        {/* Basic identity */}
        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
          <FormField label="Channel Name" htmlFor="ch-name" required>
            <Input
              id="ch-name"
              value={name}
              onChange={(event) => setName(event.target.value)}
              placeholder="e.g. NOC Ops Webhook"
              maxLength={128}
              required
              data-autofocus=""
            />
          </FormField>

          <FormField label="Channel Type" htmlFor="ch-type" required>
            <Select
              id="ch-type"
              value={type}
              onChange={(event) => {
                setType(event.target.value as NotificationChannelType);
                setClearSecret(false);
                setTestResult(null);
              }}
              disabled={isEdit}
            >
              {CHANNEL_TYPE_OPTIONS.map((option) => (
                <option key={option.value} value={option.value}>
                  {option.label}
                </option>
              ))}
            </Select>
          </FormField>
        </div>

        <label
          htmlFor="ch-enabled"
          className="flex cursor-pointer items-center gap-2 text-xs font-medium text-on-bg"
        >
          <input
            id="ch-enabled"
            type="checkbox"
            checked={enabled}
            onChange={(event) => setEnabled(event.target.checked)}
            className="h-4 w-4 rounded border-outline accent-primary"
          />
          <span>Channel enabled</span>
        </label>

        {/* Webhook config */}
        {type === 'webhook' && (
          <div className="space-y-3 rounded-lg border border-outline bg-surface-container/50 p-3">
            <div className="grid grid-cols-1 gap-3 sm:grid-cols-[1fr_130px]">
              <FormField
                label="Webhook URL"
                htmlFor="ch-webhook-url"
                required
                hint="HTTP or HTTPS endpoint without embedded userinfo or fragments."
              >
                <Input
                  id="ch-webhook-url"
                  mono
                  value={webhookUrl}
                  onChange={(event) => setWebhookUrl(event.target.value)}
                  placeholder="https://hooks.internal.example/theia-alerts"
                  required
                />
              </FormField>

              <FormField label="HTTP Method" htmlFor="ch-webhook-method">
                <Select
                  id="ch-webhook-method"
                  mono
                  value={webhookMethod}
                  onChange={(event) => setWebhookMethod(event.target.value as 'POST' | 'PUT')}
                >
                  <option value="POST">POST</option>
                  <option value="PUT">PUT</option>
                </Select>
              </FormField>
            </div>

            {/* Non-secret custom headers */}
            <div className="space-y-2 border-t border-outline pt-3">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div>
                  <span className="text-xs font-medium text-on-bg-secondary">
                    Non-Secret Custom Headers
                  </span>
                  <p className="text-[11px] text-on-bg-muted">
                    Blocks reserved headers: Authorization, Host, Content-Type,
                    X-Theia-Signature-256.
                  </p>
                </div>
                <Button
                  variant="secondary"
                  size="xs"
                  leftIcon={<MaterialIcon name="add" size={14} />}
                  disabled={webhookHeaders.length >= 16}
                  onClick={() =>
                    setWebhookHeaders((prev) => [
                      ...prev,
                      { id: `wh-${Date.now()}-${prev.length}`, key: '', value: '' },
                    ])
                  }
                >
                  Add Header
                </Button>
              </div>

              {webhookHeaders.map((row, idx) => (
                <div key={row.id} className="flex items-center gap-2">
                  <Input
                    aria-label={`Webhook header name ${idx + 1}`}
                    mono
                    value={row.key}
                    onChange={(event) =>
                      setWebhookHeaders((prev) =>
                        prev.map((item) =>
                          item.id === row.id ? { ...item, key: event.target.value } : item,
                        ),
                      )
                    }
                    placeholder="X-Team"
                    className="h-8 text-xs"
                  />
                  <Input
                    aria-label={`Webhook header value ${idx + 1}`}
                    mono
                    value={row.value}
                    onChange={(event) =>
                      setWebhookHeaders((prev) =>
                        prev.map((item) =>
                          item.id === row.id ? { ...item, value: event.target.value } : item,
                        ),
                      )
                    }
                    placeholder="noc"
                    className="h-8 text-xs"
                  />
                  <IconButton
                    variant="ghost"
                    size="sm"
                    aria-label={`Remove webhook header ${idx + 1}`}
                    onClick={() =>
                      setWebhookHeaders((prev) => prev.filter((item) => item.id !== row.id))
                    }
                  >
                    <MaterialIcon name="close" size={15} />
                  </IconButton>
                </div>
              ))}
            </div>

            {/* Write-only webhook secrets */}
            <div className="grid grid-cols-1 gap-3 border-t border-outline pt-3 sm:grid-cols-2">
              <FormField
                label="Authorization Header (Secret)"
                htmlFor="ch-webhook-auth"
                hint="Optional write-only Authorization header value (e.g. Bearer ...)."
              >
                <div className="flex items-center gap-1.5">
                  <Input
                    id="ch-webhook-auth"
                    mono
                    type={showSecrets ? 'text' : 'password'}
                    value={webhookAuthHeader}
                    onChange={(event) => setWebhookAuthHeader(event.target.value)}
                    placeholder={secretPlaceholder ?? 'Bearer ...'}
                    disabled={clearSecret}
                    autoComplete="new-password"
                  />
                  <IconButton
                    variant="secondary"
                    size="md"
                    aria-label={showSecrets ? 'Hide secrets' : 'Show secrets'}
                    onClick={() => setShowSecrets((prev) => !prev)}
                    disabled={clearSecret}
                  >
                    <MaterialIcon name={showSecrets ? 'visibility_off' : 'visibility'} size={16} />
                  </IconButton>
                </div>
              </FormField>

              <FormField
                label="HMAC Signing Secret"
                htmlFor="ch-webhook-secret"
                hint="Optional shared secret for X-Theia-Signature-256 HMAC-SHA256."
              >
                <Input
                  id="ch-webhook-secret"
                  mono
                  type={showSecrets ? 'text' : 'password'}
                  value={webhookSecret}
                  onChange={(event) => setWebhookSecret(event.target.value)}
                  placeholder={secretPlaceholder ?? 'Signing secret'}
                  disabled={clearSecret}
                  autoComplete="new-password"
                />
              </FormField>
            </div>

            <div className="border-t border-outline pt-2.5">
              <label
                htmlFor="ch-webhook-tls-skip"
                className="flex cursor-pointer items-center gap-2 text-xs font-medium text-on-bg"
              >
                <input
                  id="ch-webhook-tls-skip"
                  type="checkbox"
                  checked={tlsSkipVerify}
                  onChange={(event) => setTlsSkipVerify(event.target.checked)}
                  className="h-4 w-4 rounded border-outline accent-primary"
                />
                <span>Skip TLS certificate verification</span>
              </label>
              {tlsSkipVerify && (
                <p className="mt-1 pl-6 text-xs text-warning">
                  Disables TLS certificate verification. Use only for trusted internal endpoints.
                </p>
              )}
            </div>
          </div>
        )}

        {/* Telegram config */}
        {type === 'telegram' && (
          <div className="space-y-3 rounded-lg border border-outline bg-surface-container/50 p-3">
            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <FormField label="Chat ID" htmlFor="ch-tg-chat-id" required>
                <Input
                  id="ch-tg-chat-id"
                  mono
                  value={telegramChatId}
                  onChange={(event) => setTelegramChatId(event.target.value)}
                  placeholder="-1001234567890"
                  required
                />
              </FormField>

              <FormField
                label="Thread ID (Optional)"
                htmlFor="ch-tg-thread-id"
                hint="Forum topic message_thread_id."
              >
                <Input
                  id="ch-tg-thread-id"
                  mono
                  value={telegramThreadId}
                  onChange={(event) => setTelegramThreadId(event.target.value)}
                  placeholder="e.g. 42"
                />
              </FormField>
            </div>

            <FormField
              label="API Base URL (Optional)"
              htmlFor="ch-tg-base-url"
              hint="Defaults to https://api.telegram.org when left blank."
            >
              <Input
                id="ch-tg-base-url"
                mono
                value={telegramApiBaseUrl}
                onChange={(event) => setTelegramApiBaseUrl(event.target.value)}
                placeholder="https://api.telegram.org"
              />
            </FormField>

            <FormField
              label="Bot Token (Secret)"
              htmlFor="ch-tg-bot-token"
              required={!hasSavedSecret || originChanged}
            >
              <div className="flex items-center gap-1.5">
                <Input
                  id="ch-tg-bot-token"
                  mono
                  type={showSecrets ? 'text' : 'password'}
                  value={telegramBotToken}
                  onChange={(event) => setTelegramBotToken(event.target.value)}
                  placeholder={secretPlaceholder ?? '123456789:AA...'}
                  autoComplete="new-password"
                />
                <IconButton
                  variant="secondary"
                  size="md"
                  aria-label={showSecrets ? 'Hide bot token' : 'Show bot token'}
                  onClick={() => setShowSecrets((prev) => !prev)}
                >
                  <MaterialIcon name={showSecrets ? 'visibility_off' : 'visibility'} size={16} />
                </IconButton>
              </div>
            </FormField>
          </div>
        )}

        {/* Email (SMTP) config */}
        {type === 'email' && (
          <div className="space-y-3 rounded-lg border border-outline bg-surface-container/50 p-3">
            <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
              <FormField label="SMTP Host" htmlFor="ch-smtp-host" required>
                <Input
                  id="ch-smtp-host"
                  mono
                  value={smtpHost}
                  onChange={(event) => setSmtpHost(event.target.value)}
                  placeholder="smtp.internal.example"
                  required
                />
              </FormField>

              <FormField label="SMTP Port" htmlFor="ch-smtp-port" required>
                <Input
                  id="ch-smtp-port"
                  type="number"
                  mono
                  min={1}
                  max={65535}
                  value={smtpPort}
                  onChange={(event) => setSmtpPort(event.target.value)}
                  required
                />
              </FormField>

              <FormField label="TLS Mode" htmlFor="ch-smtp-tls">
                <Select
                  id="ch-smtp-tls"
                  value={smtpTlsMode}
                  onChange={(event) => setSmtpTlsMode(event.target.value as SMTPTLSMode)}
                >
                  <option value="starttls">STARTTLS (587)</option>
                  <option value="tls">Implicit TLS (465)</option>
                  <option value="none">None (unencrypted)</option>
                </Select>
              </FormField>
            </div>

            {smtpTlsMode === 'none' && (
              <InlineNotice tone="warning" title="Unencrypted SMTP">
                SMTP authentication is disabled when TLS Mode is set to None to prevent sending
                credentials in plaintext.
              </InlineNotice>
            )}

            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <FormField label="SMTP Username" htmlFor="ch-smtp-user">
                <Input
                  id="ch-smtp-user"
                  value={smtpUsername}
                  onChange={(event) => setSmtpUsername(event.target.value)}
                  disabled={smtpTlsMode === 'none' || clearSecret}
                  autoComplete="off"
                />
              </FormField>

              <FormField label="SMTP Password (Secret)" htmlFor="ch-smtp-pass">
                <div className="flex items-center gap-1.5">
                  <Input
                    id="ch-smtp-pass"
                    type={showSecrets ? 'text' : 'password'}
                    value={smtpPassword}
                    onChange={(event) => setSmtpPassword(event.target.value)}
                    placeholder={secretPlaceholder}
                    disabled={smtpTlsMode === 'none' || clearSecret}
                    autoComplete="new-password"
                  />
                  <IconButton
                    variant="secondary"
                    size="md"
                    aria-label={showSecrets ? 'Hide SMTP password' : 'Show SMTP password'}
                    onClick={() => setShowSecrets((prev) => !prev)}
                    disabled={smtpTlsMode === 'none' || clearSecret}
                  >
                    <MaterialIcon name={showSecrets ? 'visibility_off' : 'visibility'} size={16} />
                  </IconButton>
                </div>
              </FormField>
            </div>

            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <FormField label="From Address" htmlFor="ch-smtp-from" required>
                <Input
                  id="ch-smtp-from"
                  mono
                  value={smtpFrom}
                  onChange={(event) => setSmtpFrom(event.target.value)}
                  placeholder="theia-alerts@example.com"
                  required
                />
              </FormField>

              <FormField label="Subject Prefix (Optional)" htmlFor="ch-smtp-prefix">
                <Input
                  id="ch-smtp-prefix"
                  value={smtpSubjectPrefix}
                  onChange={(event) => setSmtpSubjectPrefix(event.target.value)}
                  placeholder="[Theia]"
                />
              </FormField>
            </div>

            <FormField
              label="To Addresses"
              htmlFor="ch-smtp-to"
              required
              hint="Comma or newline-separated recipient emails (1 to 20)."
            >
              <Textarea
                id="ch-smtp-to"
                mono
                rows={2}
                value={smtpTo}
                onChange={(event) => setSmtpTo(event.target.value)}
                placeholder={'noc@example.com\noncall@example.com'}
                required
              />
            </FormField>

            {smtpTlsMode !== 'none' && (
              <div className="border-t border-outline pt-2.5">
                <label
                  htmlFor="ch-smtp-tls-skip"
                  className="flex cursor-pointer items-center gap-2 text-xs font-medium text-on-bg"
                >
                  <input
                    id="ch-smtp-tls-skip"
                    type="checkbox"
                    checked={tlsSkipVerify}
                    onChange={(event) => setTlsSkipVerify(event.target.checked)}
                    className="h-4 w-4 rounded border-outline accent-primary"
                  />
                  <span>Skip TLS certificate verification</span>
                </label>
                {tlsSkipVerify && (
                  <p className="mt-1 pl-6 text-xs text-warning">
                    Disables SMTP TLS certificate verification. Use only for internal relays.
                  </p>
                )}
              </div>
            )}
          </div>
        )}

        {/* Slack config */}
        {type === 'slack' && (
          <div className="space-y-3 rounded-lg border border-outline bg-surface-container/50 p-3">
            <FormField
              label="Incoming Webhook URL (Secret)"
              htmlFor="ch-slack-url"
              required={!hasSavedSecret}
              hint="HTTPS Slack incoming webhook URL stored encrypted at rest."
            >
              <div className="flex items-center gap-1.5">
                <Input
                  id="ch-slack-url"
                  mono
                  type={showSecrets ? 'text' : 'password'}
                  value={slackWebhookUrl}
                  onChange={(event) => setSlackWebhookUrl(event.target.value)}
                  placeholder={secretPlaceholder ?? 'https://hooks.slack.com/services/...'}
                  autoComplete="new-password"
                />
                <IconButton
                  variant="secondary"
                  size="md"
                  aria-label={showSecrets ? 'Hide Slack webhook URL' : 'Show Slack webhook URL'}
                  onClick={() => setShowSecrets((prev) => !prev)}
                >
                  <MaterialIcon name={showSecrets ? 'visibility_off' : 'visibility'} size={16} />
                </IconButton>
              </div>
            </FormField>

            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <FormField label="Channel Override (Optional)" htmlFor="ch-slack-channel">
                <Input
                  id="ch-slack-channel"
                  mono
                  value={slackChannel}
                  onChange={(event) => setSlackChannel(event.target.value)}
                  placeholder="#noc-alerts"
                />
              </FormField>

              <FormField label="Bot Username (Optional)" htmlFor="ch-slack-username">
                <Input
                  id="ch-slack-username"
                  value={slackUsername}
                  onChange={(event) => setSlackUsername(event.target.value)}
                  placeholder="Theia Alerts"
                />
              </FormField>
            </div>
          </div>
        )}

        {/* Clear saved secret (hidden for Telegram & Slack where secret is mandatory) */}
        {canClearSecret && (
          <label
            htmlFor="ch-clear-secret"
            className="flex cursor-pointer items-center gap-2 text-xs text-on-bg-secondary"
          >
            <input
              id="ch-clear-secret"
              type="checkbox"
              checked={clearSecret}
              onChange={(event) => {
                const checked = event.target.checked;
                setClearSecret(checked);
                if (checked) {
                  setWebhookAuthHeader('');
                  setWebhookSecret('');
                  setSmtpPassword('');
                }
              }}
              className="h-4 w-4 rounded border-outline accent-primary"
            />
            <span>Clear saved secret</span>
          </label>
        )}

        {/* Inline Test Delivery result */}
        {testResult && (
          <InlineNotice
            tone={testResult.ok ? 'ok' : 'error'}
            title={testResult.ok ? 'Test delivery succeeded' : 'Test delivery failed'}
          >
            <div className="flex flex-wrap items-center gap-2">
              <Badge tone="neutral" mono>
                {testResult.status}
              </Badge>
              <span className="font-mono theia-tabular text-on-bg">{testResult.latency_ms} ms</span>
              {testResult.message && <span>{testResult.message}</span>}
            </div>
          </InlineNotice>
        )}

        {/* Footer */}
        <div className="flex flex-wrap items-center justify-between gap-2 border-t border-outline pt-3">
          <Button
            variant="secondary"
            size="sm"
            loading={testing}
            disabled={saving}
            leftIcon={<MaterialIcon name="sync" size={15} />}
            onClick={() => void handleTestDelivery()}
          >
            Test Delivery
          </Button>

          <div className="flex items-center gap-2">
            <Button variant="ghost" size="sm" onClick={onClose} disabled={busy}>
              Cancel
            </Button>
            <Button type="submit" variant="primary" size="sm" loading={saving} disabled={testing}>
              {isEdit ? 'Save Channel' : 'Add Channel'}
            </Button>
          </div>
        </div>
      </form>
    </ModalDialog>
  );
}
