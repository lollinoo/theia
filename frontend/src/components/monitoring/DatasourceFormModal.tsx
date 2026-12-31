/**
 * Create & Edit modal for external Monitoring Datasources (Milestone 3).
 * Uses canonical reconciled ARCHITECTURE-M3 fields (auth_type: 'header', basic_username,
 * custom_header_names, extra.org_id, secrets, clear_secret, datasource_id).
 */
import { type FormEvent, useEffect, useId, useState } from 'react';
import {
  type ConnectionTestResult,
  type CreateDatasourceInput,
  createMonitoringDatasource,
  type DatasourceAuthSecretsInput,
  type DatasourceAuthType,
  type DatasourceKind,
  type DatasourceType,
  type MonitoringDatasource,
  type TestDatasourceDraftInput,
  testMonitoringDatasourceDraft,
  type UpdateDatasourceInput,
  updateMonitoringDatasource,
} from '../../api/monitoringDatasources';
import { MaterialIcon } from '../MaterialIcon';
import { ModalDialog } from '../ModalDialog';
import { Badge, Button, FormField, IconButton, InlineNotice, Input, Select } from '../ui';

interface HeaderRow {
  id: string;
  key: string;
  value: string;
}

export interface DatasourceFormModalProps {
  open: boolean;
  editing: MonitoringDatasource | null;
  initialPrefill?: Partial<CreateDatasourceInput> | null;
  onClose: () => void;
  onSaved: () => Promise<void> | void;
}

const METRICS_TYPES: Array<{ value: DatasourceType; label: string }> = [
  { value: 'victoriametrics', label: 'VictoriaMetrics' },
  { value: 'prometheus', label: 'Prometheus' },
];

const LOGS_TYPES: Array<{ value: DatasourceType; label: string }> = [
  { value: 'victorialogs', label: 'VictoriaLogs' },
  { value: 'loki', label: 'Loki' },
];

function validateEndpointUrl(raw: string): string | null {
  const trimmed = raw.trim();
  if (!trimmed) {
    return 'Endpoint URL is required.';
  }
  try {
    const parsed = new URL(trimmed);
    if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') {
      return 'URL must start with http:// or https://.';
    }
    if (!parsed.hostname) {
      return 'URL must include a valid hostname.';
    }
    if (parsed.username || parsed.password) {
      return 'Do not embed credentials in the URL; use Auth Type instead.';
    }
    if (parsed.search || parsed.hash) {
      return 'URL must not include query parameters or fragments.';
    }
  } catch {
    return 'Enter a valid http:// or https:// URL.';
  }
  return null;
}

/** Renders the accessible Create/Edit modal for Monitoring Datasources. */
export function DatasourceFormModal({
  open,
  editing,
  initialPrefill,
  onClose,
  onSaved,
}: DatasourceFormModalProps) {
  const titleId = useId();
  const isEdit = editing !== null;

  const [name, setName] = useState('');
  const [kind, setKind] = useState<DatasourceKind>('metrics');
  const [type, setType] = useState<DatasourceType>('victoriametrics');
  const [url, setUrl] = useState('');
  const [authType, setAuthType] = useState<DatasourceAuthType>('none');
  const [basicUsername, setBasicUsername] = useState('');
  const [basicPassword, setBasicPassword] = useState('');
  const [bearerToken, setBearerToken] = useState('');
  const [showSecret, setShowSecret] = useState(false);
  const [headerRows, setHeaderRows] = useState<HeaderRow[]>([{ id: 'h-1', key: '', value: '' }]);
  const [clearSecret, setClearSecret] = useState(false);
  const [timeoutSeconds, setTimeoutSeconds] = useState('15');
  const [orgId, setOrgId] = useState('');
  const [tlsSkipVerify, setTlsSkipVerify] = useState(false);
  const [isDefault, setIsDefault] = useState(false);

  const [urlError, setUrlError] = useState<string | null>(null);
  const [formError, setFormError] = useState<string | null>(null);
  const [saving, setSaving] = useState(false);
  const [testing, setTesting] = useState(false);
  const [testResult, setTestResult] = useState<ConnectionTestResult | null>(null);

  useEffect(() => {
    if (!open) return;

    if (editing) {
      setName(editing.name);
      setKind(editing.kind);
      setType(editing.type);
      setUrl(editing.url);
      setAuthType(editing.auth_type);
      setBasicUsername(editing.basic_username ?? '');
      setBasicPassword('');
      setBearerToken('');
      setHeaderRows([{ id: 'h-1', key: '', value: '' }]);
      setClearSecret(false);
      setTimeoutSeconds(String(editing.timeout_seconds || 15));
      setOrgId(editing.extra?.org_id ?? '');
      setTlsSkipVerify(editing.tls_skip_verify);
      setIsDefault(editing.is_default);
    } else {
      const nextKind = initialPrefill?.kind ?? 'metrics';
      const nextType =
        initialPrefill?.type ?? (nextKind === 'metrics' ? 'victoriametrics' : 'victorialogs');
      setName(initialPrefill?.name ?? '');
      setKind(nextKind);
      setType(nextType);
      setUrl(initialPrefill?.url ?? '');
      setAuthType(initialPrefill?.auth_type ?? 'none');
      setBasicUsername(initialPrefill?.basic_username ?? '');
      setBasicPassword('');
      setBearerToken('');
      setHeaderRows([{ id: 'h-1', key: '', value: '' }]);
      setClearSecret(false);
      setTimeoutSeconds(String(initialPrefill?.timeout_seconds ?? 15));
      setOrgId(initialPrefill?.extra?.org_id ?? '');
      setTlsSkipVerify(Boolean(initialPrefill?.tls_skip_verify));
      setIsDefault(Boolean(initialPrefill?.is_default));
    }
    setShowSecret(false);
    setUrlError(null);
    setFormError(null);
    setTestResult(null);
  }, [editing, initialPrefill, open]);

  const handleKindChange = (nextKind: DatasourceKind) => {
    setKind(nextKind);
    if (nextKind === 'metrics' && type !== 'victoriametrics' && type !== 'prometheus') {
      setType('victoriametrics');
    } else if (nextKind === 'logs' && type !== 'victorialogs' && type !== 'loki') {
      setType('victorialogs');
    }
  };

  const buildSecretsPayload = (): {
    secrets?: DatasourceAuthSecretsInput;
    error?: string;
  } => {
    if (authType === 'none' || clearSecret) {
      return {};
    }
    const authTypeChanged = isEdit && editing?.auth_type !== authType;
    const canReuseSaved = isEdit && Boolean(editing?.has_secret) && !authTypeChanged;

    if (authType === 'basic') {
      if (!basicUsername.trim()) {
        return { error: 'Username is required for Basic Auth.' };
      }
      if (!basicPassword) {
        if (canReuseSaved) return {};
        return { error: 'Password is required for Basic Auth.' };
      }
      return { secrets: { basic_password: basicPassword } };
    }

    if (authType === 'bearer') {
      if (!bearerToken.trim()) {
        if (canReuseSaved) return {};
        return { error: 'Bearer token is required.' };
      }
      return { secrets: { bearer_token: bearerToken.trim() } };
    }

    if (authType === 'header') {
      const filledRows = headerRows.filter((row) => row.key.trim() || row.value.trim());
      if (filledRows.length === 0) {
        if (canReuseSaved) return {};
        return { error: 'Add at least one custom header name and value.' };
      }
      const headers: Record<string, string> = {};
      for (const row of filledRows) {
        const k = row.key.trim();
        const v = row.value;
        if (!k || !v) {
          return { error: 'Every custom header row must include both a name and a value.' };
        }
        headers[k] = v;
      }
      return { secrets: { custom_headers: headers } };
    }

    return {};
  };

  const validateAndParseTimeout = (): number | null => {
    const parsed = Number.parseInt(timeoutSeconds, 10);
    if (!Number.isFinite(parsed) || parsed < 1 || parsed > 60) {
      setFormError('Timeout must be a whole number between 1 and 60 seconds.');
      return null;
    }
    return parsed;
  };

  const handleTestConnection = async () => {
    setFormError(null);
    setUrlError(null);
    setTestResult(null);

    const urlValidation = validateEndpointUrl(url);
    if (urlValidation) {
      setUrlError(urlValidation);
      return;
    }
    const parsedTimeout = validateAndParseTimeout();
    if (parsedTimeout === null) return;

    const secretCheck = buildSecretsPayload();
    if (secretCheck.error) {
      setFormError(secretCheck.error);
      return;
    }

    const payload: TestDatasourceDraftInput = {
      ...(isEdit && editing ? { datasource_id: editing.id } : {}),
      ...(name.trim() ? { name: name.trim() } : {}),
      kind,
      type,
      url: url.trim(),
      auth_type: authType,
      ...(authType === 'basic' ? { basic_username: basicUsername.trim() } : {}),
      tls_skip_verify: tlsSkipVerify,
      timeout_seconds: parsedTimeout,
      ...(type === 'loki' && orgId.trim() ? { extra: { org_id: orgId.trim() } } : {}),
      ...(secretCheck.secrets ? { secrets: secretCheck.secrets } : {}),
      ...(isEdit && clearSecret ? { clear_secret: true } : {}),
    };

    setTesting(true);
    try {
      const result = await testMonitoringDatasourceDraft(payload);
      setTestResult(result);
    } catch (err: unknown) {
      const msg = err instanceof Error ? err.message : 'Connection test failed';
      if (/url|host|blocked|ssrf/i.test(msg)) {
        setUrlError(msg);
      } else {
        setFormError(msg);
      }
    } finally {
      setTesting(false);
    }
  };

  const handleSubmit = async (event: FormEvent) => {
    event.preventDefault();
    setFormError(null);
    setUrlError(null);

    const trimmedName = name.trim();
    if (!trimmedName || trimmedName.length > 128) {
      setFormError('Datasource name is required (1-128 characters).');
      return;
    }
    const urlValidation = validateEndpointUrl(url);
    if (urlValidation) {
      setUrlError(urlValidation);
      return;
    }
    const parsedTimeout = validateAndParseTimeout();
    if (parsedTimeout === null) return;

    const secretCheck = buildSecretsPayload();
    if (secretCheck.error) {
      setFormError(secretCheck.error);
      return;
    }

    setSaving(true);
    try {
      if (isEdit && editing) {
        const updatePayload: UpdateDatasourceInput = {
          name: trimmedName,
          url: url.trim(),
          is_default: isDefault,
          auth_type: authType,
          basic_username: authType === 'basic' ? basicUsername.trim() : '',
          tls_skip_verify: tlsSkipVerify,
          timeout_seconds: parsedTimeout,
          extra: type === 'loki' && orgId.trim() ? { org_id: orgId.trim() } : {},
          ...(secretCheck.secrets ? { secrets: secretCheck.secrets } : {}),
          ...(clearSecret ? { clear_secret: true } : {}),
        };
        await updateMonitoringDatasource(editing.id, updatePayload);
      } else {
        const createPayload: CreateDatasourceInput = {
          name: trimmedName,
          kind,
          type,
          url: url.trim(),
          is_default: isDefault,
          auth_type: authType,
          ...(authType === 'basic' ? { basic_username: basicUsername.trim() } : {}),
          tls_skip_verify: tlsSkipVerify,
          timeout_seconds: parsedTimeout,
          ...(type === 'loki' && orgId.trim() ? { extra: { org_id: orgId.trim() } } : {}),
          ...(secretCheck.secrets ? { secrets: secretCheck.secrets } : {}),
        };
        await createMonitoringDatasource(createPayload);
      }
      await onSaved();
      onClose();
    } catch (err: unknown) {
      const msg = err instanceof Error ? err.message : 'Failed to save datasource';
      if (/url|host|blocked|ssrf/i.test(msg)) {
        setUrlError(msg);
      } else {
        setFormError(msg);
      }
    } finally {
      setSaving(false);
    }
  };

  const typeOptions = kind === 'metrics' ? METRICS_TYPES : LOGS_TYPES;
  const busy = saving || testing;

  return (
    <ModalDialog
      open={open}
      onClose={() => {
        if (!busy) onClose();
      }}
      titleId={titleId}
      closeDisabled={busy}
      panelClassName="w-full max-w-xl max-h-[90vh] overflow-y-auto rounded-xl border border-outline-strong bg-surface p-5 shadow-panel outline-none"
    >
      <form onSubmit={(event) => void handleSubmit(event)} className="space-y-4">
        <div className="flex items-center justify-between gap-2 border-b border-outline pb-3">
          <div>
            <h2 id={titleId} className="text-sm font-semibold text-on-bg">
              {isEdit ? 'Edit Monitoring Datasource' : 'Add Monitoring Datasource'}
            </h2>
            <p className="mt-0.5 text-xs text-on-bg-secondary">
              Credentials are encrypted at rest with the server keyring and never returned in API
              responses.
            </p>
          </div>
          <IconButton
            variant="ghost"
            size="sm"
            aria-label="Close datasource dialog"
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

        <FormField label="Name" htmlFor="ds-name" required>
          <Input
            id="ds-name"
            value={name}
            onChange={(event) => setName(event.target.value)}
            placeholder="e.g. Regional Prometheus"
            maxLength={128}
            required
            data-autofocus=""
          />
        </FormField>

        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
          <FormField label="Kind" htmlFor="ds-kind" required>
            <Select
              id="ds-kind"
              value={kind}
              onChange={(event) => handleKindChange(event.target.value as DatasourceKind)}
              disabled={isEdit}
            >
              <option value="metrics">Metrics</option>
              <option value="logs">Logs</option>
            </Select>
          </FormField>

          <FormField label="Type" htmlFor="ds-type" required>
            <Select
              id="ds-type"
              value={type}
              onChange={(event) => setType(event.target.value as DatasourceType)}
              disabled={isEdit}
            >
              {typeOptions.map((opt) => (
                <option key={opt.value} value={opt.value}>
                  {opt.label}
                </option>
              ))}
            </Select>
          </FormField>
        </div>

        <FormField
          label="Endpoint URL"
          htmlFor="ds-url"
          required
          error={urlError}
          hint="HTTP or HTTPS base URL without query string or embedded credentials."
        >
          <Input
            id="ds-url"
            mono
            hasError={urlError !== null}
            value={url}
            onChange={(event) => {
              setUrl(event.target.value);
              setUrlError(null);
            }}
            placeholder={
              kind === 'metrics'
                ? 'https://prometheus.internal:9090'
                : type === 'loki'
                  ? 'https://loki.internal:3100'
                  : 'https://victorialogs.internal:9428'
            }
            required
          />
        </FormField>

        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
          <FormField label="Auth Type" htmlFor="ds-auth-type">
            <Select
              id="ds-auth-type"
              value={authType}
              onChange={(event) => {
                setAuthType(event.target.value as DatasourceAuthType);
                setClearSecret(false);
              }}
            >
              <option value="none">None</option>
              <option value="basic">Basic Auth</option>
              <option value="bearer">Bearer Token</option>
              <option value="header">Custom Headers</option>
            </Select>
          </FormField>

          <FormField label="Timeout (seconds)" htmlFor="ds-timeout" hint="1 to 60 seconds">
            <Input
              id="ds-timeout"
              type="number"
              mono
              min={1}
              max={60}
              value={timeoutSeconds}
              onChange={(event) => setTimeoutSeconds(event.target.value)}
            />
          </FormField>
        </div>

        {/* Auth-specific credential inputs */}
        {authType === 'basic' && (
          <div className="grid grid-cols-1 gap-3 rounded-lg border border-outline bg-surface-container/50 p-3 sm:grid-cols-2">
            <FormField label="Username" htmlFor="ds-basic-username" required>
              <Input
                id="ds-basic-username"
                value={basicUsername}
                onChange={(event) => setBasicUsername(event.target.value)}
                disabled={clearSecret}
                autoComplete="off"
              />
            </FormField>

            <FormField
              label="Password"
              htmlFor="ds-basic-password"
              required={!isEdit || !editing?.has_secret || editing.auth_type !== 'basic'}
              hint={
                isEdit && editing?.has_secret && editing.auth_type === 'basic'
                  ? 'Leave blank to keep existing saved secret.'
                  : undefined
              }
            >
              <div className="flex items-center gap-1.5">
                <Input
                  id="ds-basic-password"
                  type={showSecret ? 'text' : 'password'}
                  value={basicPassword}
                  onChange={(event) => setBasicPassword(event.target.value)}
                  disabled={clearSecret}
                  autoComplete="new-password"
                />
                <IconButton
                  variant="secondary"
                  size="md"
                  aria-label={showSecret ? 'Hide secret' : 'Show secret'}
                  onClick={() => setShowSecret((prev) => !prev)}
                  disabled={clearSecret}
                >
                  <MaterialIcon name={showSecret ? 'visibility_off' : 'visibility'} size={16} />
                </IconButton>
              </div>
            </FormField>
          </div>
        )}

        {authType === 'bearer' && (
          <div className="rounded-lg border border-outline bg-surface-container/50 p-3">
            <FormField
              label="Bearer Token"
              htmlFor="ds-bearer-token"
              required={!isEdit || !editing?.has_secret || editing.auth_type !== 'bearer'}
              hint={
                isEdit && editing?.has_secret && editing.auth_type === 'bearer'
                  ? 'Leave blank to keep existing saved secret.'
                  : undefined
              }
            >
              <div className="flex items-center gap-1.5">
                <Input
                  id="ds-bearer-token"
                  mono
                  type={showSecret ? 'text' : 'password'}
                  value={bearerToken}
                  onChange={(event) => setBearerToken(event.target.value)}
                  disabled={clearSecret}
                  autoComplete="new-password"
                />
                <IconButton
                  variant="secondary"
                  size="md"
                  aria-label={showSecret ? 'Hide token' : 'Show token'}
                  onClick={() => setShowSecret((prev) => !prev)}
                  disabled={clearSecret}
                >
                  <MaterialIcon name={showSecret ? 'visibility_off' : 'visibility'} size={16} />
                </IconButton>
              </div>
            </FormField>
          </div>
        )}

        {authType === 'header' && (
          <div className="space-y-2.5 rounded-lg border border-outline bg-surface-container/50 p-3">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <span className="text-xs font-medium text-on-bg-secondary">Custom HTTP Headers</span>
              <div className="flex items-center gap-1.5">
                <IconButton
                  variant="secondary"
                  size="sm"
                  aria-label={showSecret ? 'Hide header values' : 'Show header values'}
                  onClick={() => setShowSecret((prev) => !prev)}
                  disabled={clearSecret}
                >
                  <MaterialIcon name={showSecret ? 'visibility_off' : 'visibility'} size={15} />
                </IconButton>
                <Button
                  variant="secondary"
                  size="xs"
                  leftIcon={<MaterialIcon name="add" size={14} />}
                  disabled={clearSecret || headerRows.length >= 16}
                  onClick={() =>
                    setHeaderRows((prev) => [
                      ...prev,
                      { id: `h-${Date.now()}-${prev.length}`, key: '', value: '' },
                    ])
                  }
                >
                  Add header
                </Button>
              </div>
            </div>

            {isEdit && editing && editing.custom_header_names.length > 0 && (
              <div className="flex flex-wrap items-center gap-1.5 text-xs text-on-bg-muted">
                <span>Saved headers:</span>
                {editing.custom_header_names.map((headerName) => (
                  <Badge key={headerName} tone="neutral" mono>
                    {headerName}
                  </Badge>
                ))}
                <span className="w-full text-[11px]">
                  Leave rows blank to keep existing saved headers, or enter new values to replace
                  them.
                </span>
              </div>
            )}

            <div className="space-y-2">
              {headerRows.map((row, idx) => (
                <div key={row.id} className="flex items-center gap-2">
                  <Input
                    aria-label={`Header name ${idx + 1}`}
                    mono
                    value={row.key}
                    onChange={(event) =>
                      setHeaderRows((prev) =>
                        prev.map((item) =>
                          item.id === row.id ? { ...item, key: event.target.value } : item,
                        ),
                      )
                    }
                    placeholder="X-API-Key"
                    disabled={clearSecret}
                    className="h-8 text-xs"
                  />
                  <Input
                    aria-label={`Header value ${idx + 1}`}
                    mono
                    type={showSecret ? 'text' : 'password'}
                    value={row.value}
                    onChange={(event) =>
                      setHeaderRows((prev) =>
                        prev.map((item) =>
                          item.id === row.id ? { ...item, value: event.target.value } : item,
                        ),
                      )
                    }
                    placeholder="Secret value"
                    disabled={clearSecret}
                    className="h-8 text-xs"
                  />
                  <IconButton
                    variant="ghost"
                    size="sm"
                    aria-label={`Remove header row ${idx + 1}`}
                    disabled={clearSecret || headerRows.length === 1}
                    onClick={() =>
                      setHeaderRows((prev) => prev.filter((item) => item.id !== row.id))
                    }
                  >
                    <MaterialIcon name="remove" size={16} />
                  </IconButton>
                </div>
              ))}
            </div>
          </div>
        )}

        {isEdit && editing?.has_secret && authType !== 'none' && (
          <label
            htmlFor="ds-clear-secret"
            className="flex cursor-pointer items-center gap-2 text-xs text-on-bg-secondary"
          >
            <input
              id="ds-clear-secret"
              type="checkbox"
              checked={clearSecret}
              onChange={(event) => {
                const checked = event.target.checked;
                setClearSecret(checked);
                if (checked) {
                  setBasicPassword('');
                  setBearerToken('');
                  setHeaderRows([{ id: 'h-1', key: '', value: '' }]);
                }
              }}
              className="h-4 w-4 rounded border-outline accent-primary"
            />
            <span>Clear saved secret</span>
          </label>
        )}

        {/* Loki Org ID (only visible when type === 'loki') */}
        {type === 'loki' && (
          <FormField
            label="Loki Org ID (X-Scope-OrgID)"
            htmlFor="ds-org-id"
            hint="Optional multi-tenant header sent on Loki API requests."
          >
            <Input
              id="ds-org-id"
              mono
              value={orgId}
              onChange={(event) => setOrgId(event.target.value)}
              placeholder="e.g. tenant-prod"
            />
          </FormField>
        )}

        {/* TLS Skip Verify + Set as Default */}
        <div className="space-y-2 border-t border-outline pt-3">
          <label
            htmlFor="ds-tls-skip"
            className="flex cursor-pointer items-center gap-2 text-xs font-medium text-on-bg"
          >
            <input
              id="ds-tls-skip"
              type="checkbox"
              checked={tlsSkipVerify}
              onChange={(event) => setTlsSkipVerify(event.target.checked)}
              className="h-4 w-4 rounded border-outline accent-primary"
            />
            <span>Skip TLS certificate verification</span>
          </label>
          {tlsSkipVerify && (
            <p className="pl-6 text-xs text-warning">
              Disables TLS certificate verification. Use only for trusted internal self-signed
              endpoints.
            </p>
          )}

          <label
            htmlFor="ds-is-default"
            className={`flex items-center gap-2 text-xs font-medium ${
              isEdit && editing?.is_default
                ? 'cursor-not-allowed text-on-bg-muted'
                : 'cursor-pointer text-on-bg'
            }`}
          >
            <input
              id="ds-is-default"
              type="checkbox"
              checked={isDefault}
              disabled={Boolean(isEdit && editing?.is_default)}
              onChange={(event) => setIsDefault(event.target.checked)}
              className="h-4 w-4 rounded border-outline accent-primary disabled:cursor-not-allowed disabled:opacity-60"
            />
            <span>Set as default {kind} datasource</span>
          </label>
          {isEdit && editing?.is_default && (
            <p className="pl-6 text-[11px] text-on-bg-muted">
              Mark another {kind} datasource as default to switch.
            </p>
          )}
        </div>

        {/* Inline Test Connection Result */}
        {testResult && (
          <InlineNotice
            tone={testResult.ok ? 'ok' : 'error'}
            title={testResult.ok ? 'Connection healthy' : 'Connection failed'}
          >
            <div className="flex flex-wrap items-center gap-2">
              <span className="font-mono theia-tabular">{testResult.latency_ms} ms</span>
              {testResult.version && (
                <Badge tone="neutral" mono>
                  v{testResult.version}
                </Badge>
              )}
              {testResult.message && <span>{testResult.message}</span>}
            </div>
          </InlineNotice>
        )}

        {/* Modal Footer */}
        <div className="flex flex-wrap items-center justify-between gap-2 border-t border-outline pt-3">
          <Button
            variant="secondary"
            size="sm"
            loading={testing}
            disabled={saving}
            leftIcon={<MaterialIcon name="sync" size={15} />}
            onClick={() => void handleTestConnection()}
          >
            Test Connection
          </Button>

          <div className="flex items-center gap-2">
            <Button variant="ghost" size="sm" onClick={onClose} disabled={busy}>
              Cancel
            </Button>
            <Button type="submit" variant="primary" size="sm" loading={saving} disabled={testing}>
              {isEdit ? 'Save Datasource' : 'Add Datasource'}
            </Button>
          </div>
        </div>
      </form>
    </ModalDialog>
  );
}
