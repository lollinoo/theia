/**
 * Defines user settings page behavior for settings screens.
 * Keeps validation, saved-state display, and defaults close to the controls that use them.
 */
import { type FormEvent, useCallback, useEffect, useId, useMemo, useRef, useState } from 'react';
import {
  type BridgeConnectorDownload,
  type BridgeCredentialMetadata,
  changePassword,
  fetchBridgeConnectorConfig,
  fetchUserSettings,
  generateBridgeSecret,
  revokeBridgeSecret,
  rotateBridgeSecret,
  type UserSettingsResponse,
  updateUserSettings,
} from '../../api/client';
import { useAuth } from '../../contexts/AuthContext';
import { copyTextToClipboard } from '../../utils/clipboard';
import { formatTimestamp } from '../../utils/freshness';
import { ConfirmDialog } from '../ConfirmDialog';
import { MaterialIcon } from '../MaterialIcon';
import { Badge, InlineNotice, PageHeader, StatusBadge } from '../ui';

function formatDate(value?: string): string {
  return formatTimestamp(value, 'Never');
}

function credentialStatus(credential?: BridgeCredentialMetadata): string {
  if (!credential) return 'Not configured';
  if (credential.revoked_at || credential.status === 'revoked') return 'Revoked';
  if (credential.expires_at && new Date(credential.expires_at).getTime() <= Date.now()) {
    return 'Expired';
  }
  return 'Active';
}

const defaultConnectorDownloads: BridgeConnectorDownload[] = [
  {
    label: 'Linux x64',
    os: 'linux',
    arch: 'amd64',
    url: '/api/v1/settings/bridge/connector/download/linux/amd64',
    available: false,
  },
  {
    label: 'Windows x64',
    os: 'windows',
    arch: 'amd64',
    url: '/api/v1/settings/bridge/connector/download/windows/amd64',
    available: false,
  },
  {
    label: 'macOS Intel',
    os: 'darwin',
    arch: 'amd64',
    url: '/api/v1/settings/bridge/connector/download/darwin/amd64',
    available: false,
  },
  {
    label: 'macOS Apple Silicon',
    os: 'darwin',
    arch: 'arm64',
    url: '/api/v1/settings/bridge/connector/download/darwin/arm64',
    available: false,
  },
];

const timezoneOptions = [
  { value: 'UTC', label: 'UTC' },
  { value: 'Europe/Rome', label: 'Europe/Rome' },
  { value: 'Europe/London', label: 'Europe/London' },
  { value: 'Europe/Berlin', label: 'Europe/Berlin' },
  { value: 'Europe/Paris', label: 'Europe/Paris' },
  { value: 'America/New_York', label: 'America/New_York' },
  { value: 'America/Chicago', label: 'America/Chicago' },
  { value: 'America/Denver', label: 'America/Denver' },
  { value: 'America/Los_Angeles', label: 'America/Los_Angeles' },
  { value: 'America/Sao_Paulo', label: 'America/Sao_Paulo' },
  { value: 'Asia/Tokyo', label: 'Asia/Tokyo' },
  { value: 'Asia/Singapore', label: 'Asia/Singapore' },
  { value: 'Australia/Sydney', label: 'Australia/Sydney' },
];

const localeOptions = [
  { value: 'en-US', label: 'English (US)' },
  { value: 'en-GB', label: 'English (UK)' },
  { value: 'it-IT', label: 'Italian (Italy)' },
  { value: 'de-DE', label: 'German (Germany)' },
  { value: 'fr-FR', label: 'French (France)' },
  { value: 'es-ES', label: 'Spanish (Spain)' },
  { value: 'pt-BR', label: 'Portuguese (Brazil)' },
];

function withCurrentOption(
  options: Array<{ value: string; label: string }>,
  current: string,
): Array<{ value: string; label: string }> {
  if (!current || options.some((option) => option.value === current)) {
    return options;
  }
  return [{ value: current, label: current }, ...options];
}

/** Renders the UserSettingsPage component within the settings workflow. */
export function UserSettingsPage() {
  const { refresh } = useAuth();
  const [settings, setSettings] = useState<UserSettingsResponse | null>(null);
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState<string | null>(null);
  const [saving, setSaving] = useState(false);
  const [loadingConfig, setLoadingConfig] = useState(false);
  const [message, setMessage] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [oneTimeSecret, setOneTimeSecret] = useState<string | null>(null);
  const [configSnippet, setConfigSnippet] = useState('');
  const [connectorDownloads, setConnectorDownloads] = useState<BridgeConnectorDownload[]>([]);
  const [profileForm, setProfileForm] = useState({
    display_name: '',
    username: '',
    email: '',
    timezone: 'UTC',
    locale: 'en-US',
  });
  const [passwordForm, setPasswordForm] = useState({ current_password: '', new_password: '' });
  const [bridgeMenuOpen, setBridgeMenuOpen] = useState(false);
  const [pendingSecretAction, setPendingSecretAction] = useState<'rotate' | 'revoke' | null>(null);
  const [useGlobalBridgePort, setUseGlobalBridgePort] = useState(true);
  const [bridgePortDraft, setBridgePortDraft] = useState('1337');
  const [secretCopyStatus, setSecretCopyStatus] = useState<'idle' | 'copied'>('idle');

  const currentPasswordId = useId();
  const newPasswordId = useId();
  const bridgeMenuRef = useRef<HTMLDivElement | null>(null);
  const secretCopyFeedbackTimeoutRef = useRef<number | null>(null);
  const mountedRef = useRef(false);
  const loadSeqRef = useRef(0);
  const savingRef = useRef(false);

  const applySettings = useCallback((next: UserSettingsResponse) => {
    const override = next.preferences.bridge_port_override;
    setSettings(next);
    setProfileForm({
      display_name: next.user.display_name ?? '',
      username: next.user.username ?? '',
      email: next.user.email ?? '',
      timezone: next.preferences.timezone || 'UTC',
      locale: next.preferences.locale || 'en-US',
    });
    setUseGlobalBridgePort(override == null);
    setBridgePortDraft(String(override ?? next.preferences.bridge_port ?? 1337));
  }, []);

  const clearSecretCopyFeedbackTimeout = useCallback(() => {
    if (secretCopyFeedbackTimeoutRef.current !== null) {
      window.clearTimeout(secretCopyFeedbackTimeoutRef.current);
      secretCopyFeedbackTimeoutRef.current = null;
    }
  }, []);

  const loadInitialSettings = useCallback(() => {
    const seq = ++loadSeqRef.current;
    setLoading(true);
    setLoadError(null);
    setError(null);

    fetchUserSettings()
      .then((next) => {
        if (!mountedRef.current || seq !== loadSeqRef.current) return;
        applySettings(next);
      })
      .catch((err: unknown) => {
        if (!mountedRef.current || seq !== loadSeqRef.current) return;
        setLoadError(err instanceof Error ? err.message : 'Failed to load settings');
      })
      .finally(() => {
        if (!mountedRef.current || seq !== loadSeqRef.current) return;
        setLoading(false);
      });

    fetchBridgeConnectorConfig()
      .then((result) => {
        if (!mountedRef.current || seq !== loadSeqRef.current) return;
        setConnectorDownloads(result.downloads);
      })
      .catch(() => {
        if (!mountedRef.current || seq !== loadSeqRef.current) return;
        setConnectorDownloads([]);
      });
  }, [applySettings]);

  useEffect(() => {
    mountedRef.current = true;
    loadInitialSettings();
    return () => {
      mountedRef.current = false;
      loadSeqRef.current += 1;
      clearSecretCopyFeedbackTimeout();
    };
  }, [clearSecretCopyFeedbackTimeout, loadInitialSettings]);

  useEffect(() => {
    if (!bridgeMenuOpen) return;

    const handlePointerDown = (event: MouseEvent) => {
      if (event.target instanceof Node && !bridgeMenuRef.current?.contains(event.target)) {
        setBridgeMenuOpen(false);
      }
    };
    const handleKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape') {
        setBridgeMenuOpen(false);
      }
    };

    document.addEventListener('mousedown', handlePointerDown);
    document.addEventListener('keydown', handleKeyDown);
    return () => {
      document.removeEventListener('mousedown', handlePointerDown);
      document.removeEventListener('keydown', handleKeyDown);
    };
  }, [bridgeMenuOpen]);

  const profile = useMemo(() => {
    return {
      display_name: settings?.user.display_name ?? '',
      username: settings?.user.username ?? '',
      email: settings?.user.email ?? '',
      timezone: settings?.preferences.timezone ?? 'UTC',
      locale: settings?.preferences.locale ?? 'en-US',
      bridge_port: settings?.preferences.bridge_port ?? 1337,
      global_bridge_port: settings?.preferences.global_bridge_port ?? 1337,
    };
  }, [settings]);

  const timezoneSelectOptions = useMemo(
    () => withCurrentOption(timezoneOptions, profileForm.timezone),
    [profileForm.timezone],
  );
  const localeSelectOptions = useMemo(
    () => withCurrentOption(localeOptions, profileForm.locale),
    [profileForm.locale],
  );

  async function reload() {
    const next = await fetchUserSettings();
    if (mountedRef.current) {
      applySettings(next);
    }
    return next;
  }

  async function saveProfile(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (saving || savingRef.current) return;
    savingRef.current = true;
    setSaving(true);
    setError(null);
    setMessage(null);
    try {
      const next = await updateUserSettings({
        display_name: profileForm.display_name,
        username: profileForm.username,
        email: profileForm.email,
        timezone: profileForm.timezone,
        locale: profileForm.locale,
      });
      if (!mountedRef.current) return;
      applySettings(next);
      await refresh();
      if (!mountedRef.current) return;
      setMessage('Settings saved');
    } catch (err) {
      if (mountedRef.current) {
        setError(err instanceof Error ? err.message : 'Failed to save settings');
      }
    } finally {
      savingRef.current = false;
      if (mountedRef.current) {
        setSaving(false);
      }
    }
  }

  async function saveBridgePort(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (saving || savingRef.current) return;
    setError(null);
    setMessage(null);
    const parsedBridgePort = Number.parseInt(bridgePortDraft, 10);
    const invalidBridgePort =
      !/^\d+$/.test(bridgePortDraft.trim()) ||
      Number.isNaN(parsedBridgePort) ||
      parsedBridgePort < 1 ||
      parsedBridgePort > 65535;
    if (!useGlobalBridgePort && invalidBridgePort) {
      setError('Bridge port must be between 1 and 65535');
      return;
    }

    savingRef.current = true;
    setSaving(true);
    try {
      const next = await updateUserSettings({
        bridge_port_override: useGlobalBridgePort ? null : parsedBridgePort,
      });
      if (!mountedRef.current) return;
      applySettings(next);
      setConfigSnippet('');
      setMessage('Bridge port saved');
    } catch (err) {
      if (mountedRef.current) {
        setError(err instanceof Error ? err.message : 'Failed to save Bridge port');
      }
    } finally {
      savingRef.current = false;
      if (mountedRef.current) {
        setSaving(false);
      }
    }
  }

  async function submitPassword(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (saving || savingRef.current) return;
    setError(null);
    setMessage(null);
    if (passwordForm.current_password.trim() === '' || passwordForm.new_password.trim() === '') {
      setError('Current password and new password are required');
      return;
    }

    savingRef.current = true;
    setSaving(true);
    try {
      await changePassword(passwordForm);
      if (!mountedRef.current) return;
      setPasswordForm({ current_password: '', new_password: '' });
      await reload();
      if (!mountedRef.current) return;
      setMessage('Password changed');
    } catch (err) {
      if (mountedRef.current) {
        setError(err instanceof Error ? err.message : 'Failed to change password');
      }
    } finally {
      savingRef.current = false;
      if (mountedRef.current) {
        setSaving(false);
      }
    }
  }

  async function handleSecret(action: 'generate' | 'rotate' | 'revoke') {
    if (saving || savingRef.current) return;
    savingRef.current = true;
    setSaving(true);
    setError(null);
    setMessage(null);
    setSecretCopyStatus('idle');
    clearSecretCopyFeedbackTimeout();
    setBridgeMenuOpen(false);
    try {
      if (action === 'generate') {
        const result = await generateBridgeSecret();
        if (!mountedRef.current) return;
        setOneTimeSecret(result.secret);
      } else if (action === 'rotate') {
        const result = await rotateBridgeSecret();
        if (!mountedRef.current) return;
        setOneTimeSecret(result.secret);
      } else {
        await revokeBridgeSecret();
        if (!mountedRef.current) return;
        setOneTimeSecret(null);
      }
      setConfigSnippet('');
      await reload();
      if (!mountedRef.current) return;
      setMessage(
        action === 'revoke'
          ? 'Bridge Secret revoked'
          : 'Copy the Bridge Secret now. You will not be able to see it again.',
      );
    } catch (err) {
      if (mountedRef.current) {
        setError(err instanceof Error ? err.message : 'Bridge Secret operation failed');
      }
    } finally {
      savingRef.current = false;
      if (mountedRef.current) {
        setSaving(false);
        setPendingSecretAction(null);
      }
    }
  }

  async function loadConfigSnippet() {
    if (loadingConfig) return;
    setLoadingConfig(true);
    setError(null);
    try {
      const result = await fetchBridgeConnectorConfig();
      if (!mountedRef.current) return;
      setConnectorDownloads(result.downloads);
      setConfigSnippet(JSON.stringify(result.config, null, 2));
    } catch (err) {
      if (mountedRef.current) {
        setError(err instanceof Error ? err.message : 'Failed to load connector config');
      }
    } finally {
      if (mountedRef.current) {
        setLoadingConfig(false);
      }
    }
  }

  async function copyBridgeSecret(secret: string) {
    setError(null);
    setMessage(null);
    try {
      await copyTextToClipboard(secret);
      if (!mountedRef.current) return;
      clearSecretCopyFeedbackTimeout();
      setSecretCopyStatus('copied');
      secretCopyFeedbackTimeoutRef.current = window.setTimeout(() => {
        if (!mountedRef.current) return;
        setSecretCopyStatus('idle');
        secretCopyFeedbackTimeoutRef.current = null;
      }, 1500);
      setMessage('Bridge Secret copied');
    } catch {
      if (mountedRef.current) {
        setSecretCopyStatus('idle');
        setError('Failed to copy Bridge Secret');
      }
    }
  }

  function dismissOneTimeSecret() {
    clearSecretCopyFeedbackTimeout();
    setSecretCopyStatus('idle');
    setOneTimeSecret(null);
  }

  function openLocalConnectorSetup() {
    const url = `http://localhost:${settings?.preferences.bridge_port ?? 1337}/setup`;
    window.open(url, '_blank', 'noopener,noreferrer');
  }

  if (loading) {
    return (
      <main className="min-h-full px-4 py-6 text-on-bg sm:px-6 lg:px-8">
        <div className="mx-auto max-w-6xl text-sm text-on-bg-secondary">Loading settings</div>
      </main>
    );
  }

  if (settings === null) {
    return (
      <main className="min-h-full px-4 py-6 text-on-bg sm:px-6 lg:px-8">
        <div className="mx-auto max-w-2xl">
          <InlineNotice
            tone="error"
            action={
              <button
                type="button"
                onClick={loadInitialSettings}
                className="theia-button-secondary"
              >
                Retry
              </button>
            }
          >
            {loadError ?? 'Failed to load settings'}
          </InlineNotice>
        </div>
      </main>
    );
  }

  const credential = settings.bridge.credential;
  const configured = settings.bridge.configured === true;
  const bridgeStatus = credentialStatus(credential);
  const activeCredential = bridgeStatus === 'Active';
  const bridgeGlyphStatus =
    bridgeStatus === 'Active'
      ? 'active'
      : bridgeStatus === 'Revoked'
        ? 'revoked'
        : bridgeStatus === 'Expired'
          ? 'expired'
          : 'unknown';
  const downloadTargets =
    connectorDownloads.length > 0 ? connectorDownloads : defaultConnectorDownloads;
  const bridgeMenuBaseClass =
    'flex w-full items-center gap-2 rounded-md px-2.5 py-2 text-left text-xs font-medium transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus-ring';
  const bridgeMenuItemClass = `${bridgeMenuBaseClass} text-on-bg hover:bg-surface-container`;
  const bridgeMenuDangerItemClass = `${bridgeMenuBaseClass} text-critical hover:bg-status-down/10`;
  const bridgeMenuDisabledItemClass = `${bridgeMenuBaseClass} cursor-not-allowed text-on-bg-muted opacity-60`;

  return (
    <div className="min-h-full overflow-y-auto px-4 py-6 text-on-bg sm:px-6 lg:px-8">
      <div className="mx-auto flex max-w-6xl flex-col gap-6">
        <PageHeader
          title="User Settings"
          description="Manage your account, password, and personal Bridge Connector."
          actions={
            <Badge mono>
              {profile.timezone} / {profile.locale}
            </Badge>
          }
        />

        {(message || error) && (
          <InlineNotice tone={error ? 'error' : 'ok'}>{error ?? message}</InlineNotice>
        )}

        <div className="grid gap-6 lg:grid-cols-[minmax(0,1.08fr)_minmax(22rem,0.92fr)]">
          <div className="grid content-start gap-6">
            <section
              aria-labelledby="account-profile-heading"
              className="rounded-xl border border-outline bg-surface p-5"
            >
              <div className="flex items-center gap-3 border-b border-outline pb-4">
                <span
                  aria-hidden="true"
                  className="flex h-9 w-9 items-center justify-center rounded-md border border-primary-border bg-primary-soft text-primary"
                >
                  <MaterialIcon name="person" size={18} />
                </span>
                <div>
                  <h2 id="account-profile-heading" className="text-base font-semibold">
                    Account Profile
                  </h2>
                  <p className="text-xs text-on-bg-secondary">Identity and display preferences</p>
                </div>
              </div>
              <form className="mt-5 grid gap-4 sm:grid-cols-2" onSubmit={saveProfile}>
                <label className="grid gap-1 text-sm">
                  <span className="text-on-bg-secondary">Display name</span>
                  <input
                    name="display_name"
                    value={profileForm.display_name}
                    disabled={saving}
                    onChange={(event) =>
                      setProfileForm((current) => ({
                        ...current,
                        display_name: event.target.value,
                      }))
                    }
                    className="theia-input"
                  />
                </label>
                <label className="grid gap-1 text-sm">
                  <span className="text-on-bg-secondary">Username</span>
                  <input
                    name="username"
                    value={profileForm.username}
                    disabled={saving}
                    onChange={(event) =>
                      setProfileForm((current) => ({
                        ...current,
                        username: event.target.value,
                      }))
                    }
                    className="theia-input"
                  />
                </label>
                <label className="grid gap-1 text-sm">
                  <span className="text-on-bg-secondary">Email</span>
                  <input
                    name="email"
                    type="email"
                    value={profileForm.email}
                    disabled={saving}
                    onChange={(event) =>
                      setProfileForm((current) => ({
                        ...current,
                        email: event.target.value,
                      }))
                    }
                    className="theia-input"
                  />
                </label>
                <label className="grid gap-1 text-sm">
                  <span className="text-on-bg-secondary">Timezone</span>
                  <select
                    name="timezone"
                    value={profileForm.timezone}
                    disabled={saving}
                    onChange={(event) =>
                      setProfileForm((current) => ({
                        ...current,
                        timezone: event.target.value,
                      }))
                    }
                    className="theia-input"
                  >
                    {timezoneSelectOptions.map((option) => (
                      <option key={option.value} value={option.value}>
                        {option.label}
                      </option>
                    ))}
                  </select>
                </label>
                <label className="grid gap-1 text-sm">
                  <span className="text-on-bg-secondary">Locale</span>
                  <select
                    name="locale"
                    value={profileForm.locale}
                    disabled={saving}
                    onChange={(event) =>
                      setProfileForm((current) => ({
                        ...current,
                        locale: event.target.value,
                      }))
                    }
                    className="theia-input"
                  >
                    {localeSelectOptions.map((option) => (
                      <option key={option.value} value={option.value}>
                        {option.label}
                      </option>
                    ))}
                  </select>
                </label>
                <div className="flex sm:col-span-2">
                  <button type="submit" disabled={saving} className="theia-button-primary">
                    Save Profile
                  </button>
                </div>
              </form>
            </section>

            <section
              aria-labelledby="security-heading"
              className="rounded-xl border border-outline bg-surface p-5"
            >
              <div className="flex items-center gap-3 border-b border-outline pb-4">
                <span
                  aria-hidden="true"
                  className="flex h-9 w-9 items-center justify-center rounded-md border border-outline bg-surface-container text-on-bg-secondary"
                >
                  <MaterialIcon name="lock" size={18} />
                </span>
                <div>
                  <h2 id="security-heading" className="text-base font-semibold">
                    Security
                  </h2>
                  <p className="text-xs text-on-bg-secondary">Password and account activity</p>
                </div>
              </div>
              <div className="mt-5 grid gap-4 sm:grid-cols-2">
                <div className="grid gap-3 text-xs text-on-bg-secondary sm:border-r sm:border-outline sm:pr-4">
                  <div>
                    <span className="block text-[11px] text-on-bg-muted">Last login</span>
                    <span className="mt-0.5 block font-mono theia-tabular text-on-bg">
                      {formatDate(settings.user.last_login_at)}
                    </span>
                  </div>
                  <div>
                    <span className="block text-[11px] text-on-bg-muted">Password changed</span>
                    <span className="mt-0.5 block font-mono theia-tabular text-on-bg">
                      {formatDate(settings.user.password_changed_at)}
                    </span>
                  </div>
                </div>
                <form className="grid gap-3" noValidate onSubmit={submitPassword}>
                  <div className="grid gap-1 text-sm">
                    <label htmlFor={currentPasswordId} className="text-on-bg-secondary">
                      Current password
                    </label>
                    <input
                      id={currentPasswordId}
                      className="theia-input"
                      type="password"
                      autoComplete="current-password"
                      placeholder="Current password"
                      disabled={saving}
                      value={passwordForm.current_password}
                      onChange={(event) =>
                        setPasswordForm((current) => ({
                          ...current,
                          current_password: event.target.value,
                        }))
                      }
                    />
                  </div>
                  <div className="grid gap-1 text-sm">
                    <label htmlFor={newPasswordId} className="text-on-bg-secondary">
                      New password
                    </label>
                    <input
                      id={newPasswordId}
                      className="theia-input"
                      type="password"
                      autoComplete="new-password"
                      placeholder="New password"
                      disabled={saving}
                      value={passwordForm.new_password}
                      onChange={(event) =>
                        setPasswordForm((current) => ({
                          ...current,
                          new_password: event.target.value,
                        }))
                      }
                    />
                  </div>
                  <button type="submit" disabled={saving} className="theia-button-secondary">
                    Change Password
                  </button>
                </form>
              </div>
            </section>
          </div>

          <section
            aria-labelledby="bridge-connector-heading"
            className="rounded-xl border border-outline bg-surface p-5"
          >
            <div className="flex flex-wrap items-start justify-between gap-3 border-b border-outline pb-4">
              <div className="flex min-w-0 items-center gap-3">
                <span
                  aria-hidden="true"
                  className="flex h-9 w-9 flex-none items-center justify-center rounded-md border border-primary-border bg-primary-soft text-primary"
                >
                  <MaterialIcon name="hub" size={18} />
                </span>
                <div className="min-w-0">
                  <h2 id="bridge-connector-heading" className="text-base font-semibold">
                    Bridge Connector
                  </h2>
                  <p className="text-xs text-on-bg-secondary">
                    Your local connector and Bridge Secret
                  </p>
                </div>
              </div>
              <StatusBadge status={bridgeGlyphStatus} label={bridgeStatus} />
            </div>

            <form className="mt-4 pt-1" onSubmit={saveBridgePort}>
              <div className="mb-3 flex flex-wrap items-center justify-between gap-2 rounded-md border border-outline bg-surface-container px-3 py-2 text-xs">
                <label className="inline-flex items-center gap-2 font-medium text-on-bg">
                  <input
                    type="checkbox"
                    checked={useGlobalBridgePort}
                    disabled={saving}
                    className="h-4 w-4 accent-primary"
                    onChange={(event) => {
                      const checked = event.target.checked;
                      setUseGlobalBridgePort(checked);
                      if (checked) {
                        setBridgePortDraft(String(profile.global_bridge_port));
                      }
                    }}
                  />
                  <span>Use global bridge port</span>
                </label>
                <span className="font-mono text-xs theia-tabular text-on-bg-muted">
                  global {profile.global_bridge_port}
                </span>
              </div>
              <label className="grid gap-1 text-xs">
                <span className="font-medium text-on-bg-secondary">Bridge port</span>
                <input
                  type="number"
                  min={1}
                  max={65535}
                  value={bridgePortDraft}
                  disabled={useGlobalBridgePort || saving}
                  onChange={(event) => setBridgePortDraft(event.target.value)}
                  className="theia-input font-mono theia-tabular"
                />
              </label>
              <div className="mt-3 flex">
                <button type="submit" disabled={saving} className="theia-button-secondary">
                  Save Bridge Port
                </button>
              </div>
            </form>

            <div className="mt-5 grid gap-3 border-t border-outline pt-4 text-xs sm:grid-cols-2">
              <div>
                <span className="block text-[11px] text-on-bg-muted">Prefix</span>
                <span className="mt-0.5 block break-all font-mono theia-tabular text-on-bg">
                  {credential?.secret_prefix ?? 'Not generated'}
                </span>
              </div>
              <div>
                <span className="block text-[11px] text-on-bg-muted">Created</span>
                <span className="mt-0.5 block font-mono theia-tabular text-on-bg">
                  {formatDate(credential?.created_at)}
                </span>
              </div>
              <div>
                <span className="block text-[11px] text-on-bg-muted">Last rotated</span>
                <span className="mt-0.5 block font-mono theia-tabular text-on-bg">
                  {formatDate(credential?.rotated_at)}
                </span>
              </div>
              <div>
                <span className="block text-[11px] text-on-bg-muted">Last used</span>
                <span className="mt-0.5 block font-mono theia-tabular text-on-bg">
                  {formatDate(credential?.last_used_at)}
                </span>
              </div>
            </div>

            {oneTimeSecret && (
              <div className="mt-4 rounded-lg border border-status-warning-border bg-status-warning-bg p-3">
                <div className="flex items-start justify-between gap-2">
                  <div className="text-sm font-semibold">
                    Copy this now. You will not be able to see it again.
                  </div>
                  <button
                    type="button"
                    aria-label="Dismiss Bridge Secret"
                    onClick={dismissOneTimeSecret}
                    className="rounded px-2 py-0.5 text-xs font-medium text-on-bg-secondary transition-colors hover:bg-surface-container hover:text-on-bg focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus-ring"
                  >
                    Dismiss
                  </button>
                </div>
                <div className="mt-2 flex gap-2">
                  <code className="min-w-0 flex-1 overflow-x-auto rounded bg-surface-container-high px-3 py-2 text-sm">
                    {oneTimeSecret}
                  </code>
                  <button
                    type="button"
                    className={`theia-button-secondary transition-[background-color,border-color,color,transform,opacity] duration-150 motion-reduce:transition-none ${
                      secretCopyStatus === 'copied'
                        ? 'scale-105 border-status-ok-border bg-status-ok-bg text-status-up'
                        : 'scale-100'
                    }`}
                    aria-label={
                      secretCopyStatus === 'copied' ? 'Bridge Secret copied' : 'Copy Bridge Secret'
                    }
                    onClick={() => void copyBridgeSecret(oneTimeSecret)}
                  >
                    <MaterialIcon
                      name={secretCopyStatus === 'copied' ? 'check' : 'content_copy'}
                      className={`text-[18px] transition-[opacity,transform] duration-150 motion-reduce:transition-none ${
                        secretCopyStatus === 'copied' ? 'scale-110 opacity-100' : 'opacity-90'
                      }`}
                    />
                  </button>
                </div>
              </div>
            )}

            <div className="mt-5 flex flex-wrap gap-2">
              {!configured && (
                <button
                  type="button"
                  disabled={saving}
                  className="theia-button-primary"
                  onClick={() => void handleSecret('generate')}
                >
                  Generate Bridge Secret
                </button>
              )}
              {configured && (
                <div ref={bridgeMenuRef} className="relative">
                  <button
                    type="button"
                    aria-haspopup="menu"
                    aria-expanded={bridgeMenuOpen}
                    aria-label="Bridge connector actions"
                    disabled={saving}
                    className="theia-button-secondary"
                    onClick={() => setBridgeMenuOpen((current) => !current)}
                  >
                    <MaterialIcon name="more_vert" className="text-[18px]" />
                    Actions
                    <MaterialIcon
                      name={bridgeMenuOpen ? 'expand_less' : 'expand_more'}
                      className="text-[18px]"
                    />
                  </button>
                  {bridgeMenuOpen && (
                    <div className="absolute right-0 z-20 mt-2 w-[min(18rem,calc(100vw-2rem))] rounded-lg border border-outline-subtle bg-surface-container-high p-1 shadow-panel">
                      <div role="menu" aria-label="Bridge connector actions">
                        <button
                          type="button"
                          role="menuitem"
                          className={bridgeMenuItemClass}
                          onClick={() => {
                            setBridgeMenuOpen(false);
                            setPendingSecretAction('rotate');
                          }}
                        >
                          <MaterialIcon name="sync" className="text-[18px]" />
                          <span className="min-w-0 flex-1 truncate">Rotate Secret</span>
                        </button>
                        <button
                          type="button"
                          role="menuitem"
                          className={bridgeMenuDangerItemClass}
                          onClick={() => {
                            setBridgeMenuOpen(false);
                            setPendingSecretAction('revoke');
                          }}
                        >
                          <MaterialIcon name="delete" className="text-[18px]" />
                          <span className="min-w-0 flex-1 truncate">Revoke Secret</span>
                        </button>
                        <div className="my-1 border-t border-outline-subtle" />
                        {downloadTargets.map((target) => {
                          const enabled = activeCredential && target.available;
                          const label = `Download ${target.label}`;
                          if (enabled) {
                            return (
                              <a
                                key={`${target.os}/${target.arch}`}
                                role="menuitem"
                                className={bridgeMenuItemClass}
                                href={target.url}
                              >
                                <MaterialIcon name="download" className="text-[18px]" />
                                <span className="min-w-0 flex-1 truncate">{label}</span>
                              </a>
                            );
                          }
                          return (
                            <button
                              key={`${target.os}/${target.arch}`}
                              type="button"
                              role="menuitem"
                              disabled
                              aria-disabled="true"
                              className={bridgeMenuDisabledItemClass}
                            >
                              <MaterialIcon name="download" className="text-[18px]" />
                              <span className="min-w-0 flex-1 truncate">{label}</span>
                            </button>
                          );
                        })}
                      </div>
                    </div>
                  )}
                </div>
              )}
              <button
                type="button"
                disabled={loadingConfig}
                className="theia-button-secondary"
                onClick={() => void loadConfigSnippet()}
              >
                {loadingConfig ? 'Loading Config...' : 'Show Config'}
              </button>
              <button
                type="button"
                className="theia-button-secondary"
                onClick={openLocalConnectorSetup}
              >
                <MaterialIcon name="settings" className="text-[18px]" />
                Configure Local Connector
              </button>
            </div>

            {configSnippet && (
              <pre className="mt-4 overflow-x-auto rounded-lg bg-surface-container-high p-3 text-xs">
                {configSnippet}
              </pre>
            )}
          </section>
        </div>
      </div>

      <ConfirmDialog
        open={pendingSecretAction !== null}
        title={pendingSecretAction === 'rotate' ? 'Rotate Bridge Secret' : 'Revoke Bridge Secret'}
        message={
          pendingSecretAction === 'rotate'
            ? 'Rotating this secret immediately invalidates your active WinBox Bridge Connector credential. Local WinBox connectivity will stop until you update the connector with the new secret.'
            : 'Revoking this secret immediately invalidates your active WinBox Bridge Connector credential and disconnects local WinBox access until a new secret is generated.'
        }
        confirmLabel={
          pendingSecretAction === 'rotate'
            ? saving
              ? 'Rotating...'
              : 'Rotate Secret'
            : saving
              ? 'Revoking...'
              : 'Revoke Secret'
        }
        tone="danger"
        busy={saving}
        onConfirm={() => {
          if (pendingSecretAction) {
            void handleSecret(pendingSecretAction);
          }
        }}
        onCancel={() => {
          if (!saving) {
            setPendingSecretAction(null);
          }
        }}
      />
    </div>
  );
}
