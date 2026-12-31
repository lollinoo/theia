/**
 * Two-step modal for importing Native Theia or best-effort Grafana dashboard JSON.
 * Step 1 accepts file upload or pasted JSON with client-side validation and AbortController cleanup;
 * Step 2 previews format, summary counts, itemized warnings, metadata overrides, and UID conflict guards.
 */
import { type ChangeEvent, useEffect, useId, useRef, useState } from 'react';
import {
  type ImportDashboardResult,
  importMonitoringDashboard,
  previewMonitoringDashboardImport,
} from '../../../../api/monitoringDashboards';
import { MaterialIcon } from '../../../MaterialIcon';
import { ModalDialog } from '../../../ModalDialog';
import { Badge, Button, FormField, IconButton, InlineNotice, Input, Textarea } from '../../../ui';

export interface DashboardImportModalProps {
  open: boolean;
  onClose: () => void;
  onImported: (result: ImportDashboardResult) => void;
}

function isAbortError(error: unknown): boolean {
  return error instanceof DOMException
    ? error.name === 'AbortError'
    : error instanceof Error && error.name === 'AbortError';
}

function extractErrorMessage(error: unknown, fallback: string): string {
  if (error instanceof Error && error.message.trim()) {
    return error.message;
  }
  return fallback;
}

/** Renders the two-step Native Theia / Grafana JSON dashboard import modal. */
export function DashboardImportModal({ open, onClose, onImported }: DashboardImportModalProps) {
  const idPrefix = useId();
  const titleId = `${idPrefix}-dialog-title`;
  const fileInputRef = useRef<HTMLInputElement | null>(null);
  const abortControllerRef = useRef<AbortController | null>(null);

  const [rawJson, setRawJson] = useState('');
  const [selectedFileName, setSelectedFileName] = useState<string | null>(null);
  const [parsedPayload, setParsedPayload] = useState<Record<string, unknown> | null>(null);

  const [preview, setPreview] = useState<ImportDashboardResult | null>(null);
  const [overrideTitle, setOverrideTitle] = useState('');
  const [overrideFolder, setOverrideFolder] = useState('');
  const [overrideUid, setOverrideUid] = useState('');
  const [overwrite, setOverwrite] = useState(false);

  const [previewing, setPreviewing] = useState(false);
  const [importing, setImporting] = useState(false);
  const [errorMessage, setErrorMessage] = useState<string | null>(null);

  const abortActiveRequest = () => {
    abortControllerRef.current?.abort();
    abortControllerRef.current = null;
  };

  useEffect(() => {
    if (!open) {
      abortActiveRequest();
      return;
    }
    setRawJson('');
    setSelectedFileName(null);
    setParsedPayload(null);
    setPreview(null);
    setOverrideTitle('');
    setOverrideFolder('');
    setOverrideUid('');
    setOverwrite(false);
    setPreviewing(false);
    setImporting(false);
    setErrorMessage(null);

    return () => {
      abortActiveRequest();
    };
  }, [open]);

  const handleFileChange = async (event: ChangeEvent<HTMLInputElement>) => {
    const file = event.target.files?.[0];
    event.target.value = '';
    if (!file) {
      return;
    }
    setErrorMessage(null);
    try {
      const text = await file.text();
      setRawJson(text);
      setSelectedFileName(file.name);
    } catch (error) {
      setErrorMessage(extractErrorMessage(error, 'Failed to read the selected JSON file.'));
    }
  };

  const runPreview = async (
    payloadObj: Record<string, unknown>,
    overrides?: { title?: string; folder?: string; uid?: string },
  ) => {
    abortActiveRequest();
    const controller = new AbortController();
    abortControllerRef.current = controller;

    setPreviewing(true);
    setErrorMessage(null);

    try {
      const result = await previewMonitoringDashboardImport(
        {
          format: 'auto',
          payload: payloadObj,
          ...(overrides?.title ? { title: overrides.title } : {}),
          ...(overrides?.folder ? { folder: overrides.folder } : {}),
          ...(overrides?.uid ? { uid: overrides.uid } : {}),
        },
        { signal: controller.signal },
      );
      if (controller.signal.aborted) {
        return;
      }
      setParsedPayload(payloadObj);
      setPreview(result);
      setOverrideTitle(result.dashboard.title ?? '');
      setOverrideFolder(result.dashboard.folder ?? 'Custom');
      setOverrideUid(result.dashboard.uid ?? '');
      setOverwrite(false);
    } catch (error) {
      if (isAbortError(error)) {
        return;
      }
      setErrorMessage(extractErrorMessage(error, 'Failed to preview dashboard import.'));
    } finally {
      if (abortControllerRef.current === controller) {
        abortControllerRef.current = null;
      }
      setPreviewing(false);
    }
  };

  const handlePreviewClick = async () => {
    const trimmed = rawJson.trim();
    if (!trimmed) {
      setErrorMessage('Paste dashboard JSON or choose a JSON file to preview.');
      return;
    }

    let parsed: unknown;
    try {
      parsed = JSON.parse(trimmed);
    } catch (error) {
      setErrorMessage(`Invalid JSON: ${extractErrorMessage(error, 'Unable to parse JSON input.')}`);
      return;
    }

    if (typeof parsed !== 'object' || parsed === null || Array.isArray(parsed)) {
      setErrorMessage('Invalid JSON: dashboard payload must be a JSON object.');
      return;
    }

    await runPreview(parsed as Record<string, unknown>);
  };

  const handleRePreview = async () => {
    if (!parsedPayload) {
      return;
    }
    await runPreview(parsedPayload, {
      title: overrideTitle.trim() || undefined,
      folder: overrideFolder.trim() || undefined,
      uid: overrideUid.trim() || undefined,
    });
  };

  const handleImportClick = async () => {
    if (!parsedPayload || !preview) {
      return;
    }

    abortActiveRequest();
    const controller = new AbortController();
    abortControllerRef.current = controller;

    setImporting(true);
    setErrorMessage(null);

    try {
      const result = await importMonitoringDashboard(
        {
          format: 'auto',
          payload: parsedPayload,
          ...(overrideTitle.trim() ? { title: overrideTitle.trim() } : {}),
          ...(overrideFolder.trim() ? { folder: overrideFolder.trim() } : {}),
          ...(overrideUid.trim() ? { uid: overrideUid.trim() } : {}),
          overwrite,
        },
        { signal: controller.signal },
      );
      if (controller.signal.aborted) {
        return;
      }
      onImported(result);
    } catch (error) {
      if (isAbortError(error)) {
        return;
      }
      setErrorMessage(extractErrorMessage(error, 'Failed to import dashboard.'));
    } finally {
      if (abortControllerRef.current === controller) {
        abortControllerRef.current = null;
      }
      setImporting(false);
    }
  };

  const handleBackToInput = () => {
    abortActiveRequest();
    setPreview(null);
    setOverwrite(false);
    setErrorMessage(null);
  };

  const isBusy = previewing || importing;
  const effectiveUid = overrideUid.trim() || (preview?.dashboard.uid ?? '').trim();
  const uidUnchangedFromPreview =
    preview !== null && effectiveUid === (preview.dashboard.uid ?? '').trim();
  const isBuiltinConflictBlocked =
    Boolean(preview?.uid_conflict && preview?.existing_dashboard_is_builtin) &&
    uidUnchangedFromPreview;
  const isCustomConflictPending =
    Boolean(preview?.uid_conflict && !preview?.existing_dashboard_is_builtin) &&
    uidUnchangedFromPreview;
  const importDisabled =
    isBusy ||
    !overrideTitle.trim() ||
    isBuiltinConflictBlocked ||
    (isCustomConflictPending && !overwrite);

  const formatLabel =
    preview?.source_format === 'grafana'
      ? preview.grafana_schema_version
        ? `Grafana v${preview.grafana_schema_version}`
        : 'Grafana'
      : 'Native Theia';

  return (
    <ModalDialog
      open={open}
      onClose={onClose}
      closeDisabled={importing}
      titleId={titleId}
      panelClassName="flex max-h-[90vh] w-full max-w-2xl flex-col overflow-hidden rounded-xl border border-outline-strong bg-surface shadow-panel outline-none"
    >
      <div className="flex items-center justify-between gap-3 border-b border-outline bg-surface-container px-5 py-3.5">
        <div className="flex items-center gap-2">
          <MaterialIcon name="description" size={18} className="text-on-bg-secondary" />
          <h2 id={titleId} className="text-sm font-semibold text-on-bg">
            Import Dashboard JSON
          </h2>
          <Badge mono tone="neutral">
            {preview ? 'Step 2 / 2' : 'Step 1 / 2'}
          </Badge>
        </div>
        <IconButton
          size="sm"
          aria-label="Close"
          title="Close"
          disabled={importing}
          onClick={onClose}
        >
          <MaterialIcon name="close" size={18} />
        </IconButton>
      </div>

      <div className="flex min-h-0 flex-1 flex-col gap-4 overflow-y-auto p-5">
        {errorMessage && (
          <InlineNotice tone="error" title="Import Error">
            {errorMessage}
          </InlineNotice>
        )}

        {!preview ? (
          <>
            <div className="flex flex-wrap items-center justify-between gap-2">
              <p className="text-xs text-on-bg-secondary">
                Upload or paste a native Theia export envelope or a Grafana dashboard JSON file.
              </p>
              <div className="flex items-center gap-2">
                {selectedFileName && (
                  <span className="max-w-[200px] truncate font-mono theia-tabular text-xs text-on-bg-secondary">
                    {selectedFileName}
                  </span>
                )}
                <input
                  ref={fileInputRef}
                  type="file"
                  accept=".json,application/json"
                  className="hidden"
                  onChange={handleFileChange}
                />
                <Button
                  variant="secondary"
                  size="sm"
                  disabled={previewing}
                  leftIcon={<MaterialIcon name="description" size={14} />}
                  onClick={() => fileInputRef.current?.click()}
                >
                  Choose JSON File
                </Button>
              </div>
            </div>

            <FormField label="Dashboard JSON" htmlFor={`${idPrefix}-json`}>
              <Textarea
                id={`${idPrefix}-json`}
                mono
                rows={8}
                value={rawJson}
                disabled={previewing}
                placeholder='{"format": "theia.monitoring.dashboard", "version": 1, "dashboard": { ... }}'
                onChange={(e) => {
                  setRawJson(e.target.value);
                  if (errorMessage) setErrorMessage(null);
                }}
              />
            </FormField>
          </>
        ) : (
          <>
            <div className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-outline bg-surface-container px-3.5 py-2.5">
              <div className="flex items-center gap-2">
                <MaterialIcon name="info" size={16} className="text-on-bg-secondary" />
                <span className="text-xs font-medium text-on-bg">Detected Format</span>
                <Badge tone={preview.source_format === 'native' ? 'primary' : 'probing'}>
                  {formatLabel}
                </Badge>
              </div>
              <Button
                variant="subtle"
                size="xs"
                loading={previewing}
                disabled={importing}
                onClick={handleRePreview}
              >
                Re-preview
              </Button>
            </div>

            <div className="grid grid-cols-2 gap-2 sm:grid-cols-5">
              <div className="rounded-lg border border-outline bg-surface-container px-3 py-2">
                <div className="text-[11px] text-on-bg-secondary">Panels</div>
                <div className="mt-0.5 font-mono theia-tabular text-sm font-semibold text-on-bg">
                  {preview.summary.panels_imported}/{preview.summary.panels_total}
                </div>
              </div>
              <div className="rounded-lg border border-outline bg-surface-container px-3 py-2">
                <div className="text-[11px] text-on-bg-secondary">Skipped</div>
                <div className="mt-0.5 font-mono theia-tabular text-sm font-semibold text-on-bg">
                  {preview.summary.panels_skipped}
                </div>
              </div>
              <div className="rounded-lg border border-outline bg-surface-container px-3 py-2">
                <div className="text-[11px] text-on-bg-secondary">Rows</div>
                <div className="mt-0.5 font-mono theia-tabular text-sm font-semibold text-on-bg">
                  {preview.summary.rows_imported}
                </div>
              </div>
              <div className="rounded-lg border border-outline bg-surface-container px-3 py-2">
                <div className="text-[11px] text-on-bg-secondary">Variables</div>
                <div className="mt-0.5 font-mono theia-tabular text-sm font-semibold text-on-bg">
                  {preview.summary.variables_imported}
                </div>
              </div>
              <div className="rounded-lg border border-outline bg-surface-container px-3 py-2">
                <div className="text-[11px] text-on-bg-secondary">Targets</div>
                <div className="mt-0.5 font-mono theia-tabular text-sm font-semibold text-on-bg">
                  {preview.summary.targets_imported}
                </div>
              </div>
            </div>

            {preview.warnings.length > 0 && (
              <InlineNotice
                tone="warning"
                title={`Conversion Warnings (${preview.warnings.length})`}
              >
                <ul className="mt-1.5 flex max-h-44 flex-col gap-1.5 overflow-y-auto pr-1">
                  {preview.warnings.map((warning) => (
                    <li
                      key={`${warning.code}:${warning.panel_id ?? ''}:${warning.path}:${warning.message}`}
                      className="rounded border border-outline bg-surface px-2.5 py-1.5 text-xs"
                    >
                      <div className="flex flex-wrap items-center gap-1.5">
                        <Badge mono tone="warning">
                          {warning.code}
                        </Badge>
                        {warning.panel_title && (
                          <span className="font-medium text-on-bg">{warning.panel_title}</span>
                        )}
                        {warning.panel_id && (
                          <span className="font-mono theia-tabular text-[11px] text-on-bg-muted">
                            #{warning.panel_id}
                          </span>
                        )}
                        {warning.path && (
                          <span className="font-mono theia-tabular text-[11px] text-on-bg-secondary">
                            {warning.path}
                          </span>
                        )}
                      </div>
                      <p className="mt-1 text-xs text-on-bg-secondary">{warning.message}</p>
                    </li>
                  ))}
                </ul>
              </InlineNotice>
            )}

            <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
              <FormField label="Title" htmlFor={`${idPrefix}-override-title`} required>
                <Input
                  id={`${idPrefix}-override-title`}
                  value={overrideTitle}
                  disabled={isBusy}
                  onChange={(e) => setOverrideTitle(e.target.value)}
                />
              </FormField>

              <FormField label="Folder" htmlFor={`${idPrefix}-override-folder`}>
                <Input
                  id={`${idPrefix}-override-folder`}
                  value={overrideFolder}
                  disabled={isBusy}
                  placeholder="Custom"
                  onChange={(e) => setOverrideFolder(e.target.value)}
                />
              </FormField>

              <FormField
                label="UID"
                htmlFor={`${idPrefix}-override-uid`}
                hint="Leave blank to keep source UID"
              >
                <Input
                  id={`${idPrefix}-override-uid`}
                  mono
                  value={overrideUid}
                  disabled={isBusy}
                  placeholder="Leave blank to keep source UID"
                  onChange={(e) => {
                    setOverrideUid(e.target.value);
                    setOverwrite(false);
                  }}
                />
              </FormField>
            </div>

            {isBuiltinConflictBlocked && (
              <InlineNotice tone="error" title="Built-in Dashboard UID Conflict">
                A built-in dashboard already uses UID{' '}
                <span className="font-mono theia-tabular font-semibold text-on-bg">
                  {preview.dashboard.uid}
                </span>
                . Built-in dashboards cannot be overwritten—enter a different UID above to import
                this dashboard as a custom copy.
              </InlineNotice>
            )}

            {isCustomConflictPending && (
              <InlineNotice tone="warning" title="Existing Custom Dashboard UID Conflict">
                <p>
                  A custom dashboard already exists with UID{' '}
                  <span className="font-mono theia-tabular font-semibold text-on-bg">
                    {preview.dashboard.uid}
                  </span>
                  . Change the UID above or explicitly confirm overwriting it.
                </p>
                <label className="mt-2 flex cursor-pointer items-center gap-2 text-xs font-medium text-on-bg">
                  <input
                    type="checkbox"
                    checked={overwrite}
                    disabled={isBusy}
                    onChange={(e) => setOverwrite(e.target.checked)}
                    className="h-3.5 w-3.5 rounded border-outline accent-primary"
                  />
                  <span>Overwrite existing custom dashboard</span>
                </label>
              </InlineNotice>
            )}
          </>
        )}
      </div>

      <div className="flex items-center justify-between gap-2 border-t border-outline bg-surface-container px-5 py-3.5">
        <div>
          {preview && (
            <Button variant="ghost" size="sm" disabled={isBusy} onClick={handleBackToInput}>
              Back
            </Button>
          )}
        </div>
        <div className="flex items-center gap-2">
          <Button variant="secondary" size="sm" disabled={importing} onClick={onClose}>
            Cancel
          </Button>
          {!preview ? (
            <Button
              variant="primary"
              size="sm"
              loading={previewing}
              disabled={!rawJson.trim()}
              onClick={handlePreviewClick}
            >
              Preview Import
            </Button>
          ) : (
            <Button
              variant="primary"
              size="sm"
              loading={importing}
              disabled={importDisabled}
              leftIcon={<MaterialIcon name="check" size={14} />}
              onClick={handleImportClick}
            >
              Import Dashboard
            </Button>
          )}
        </div>
      </div>
    </ModalDialog>
  );
}

export default DashboardImportModal;
