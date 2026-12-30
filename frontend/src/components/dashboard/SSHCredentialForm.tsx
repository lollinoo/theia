/**
 * Defines sshcredential form behavior for the operations dashboard.
 * Keeps table, backup, and device-management responsibilities isolated by module.
 */
import { type FormEvent, useCallback, useEffect, useId, useRef, useState } from 'react';
import {
  assignCredentialProfile,
  createCredentialProfile,
  fetchCredentialProfiles,
  resetSSHHostKey,
  testSSHConnection,
  unassignCredentialProfile,
} from '../../api/client';
import type { CredentialProfile } from '../../types/api';
import { validatePort, validateRequired } from '../../utils/validation';
import { ConfirmDialog } from '../ConfirmDialog';

interface SSHCredentialFormProps {
  deviceId: string;
  currentProfileId?: string;
  onProfileChanged?: (profileId: string | undefined) => void;
}

const inputClass =
  'w-full rounded-md border border-outline-subtle bg-elevated px-3 py-2 text-sm text-on-bg placeholder-on-bg-muted outline-none focus:border-primary focus:ring-1 focus:ring-primary/30 transition-colors';
const selectClass =
  'w-full rounded-md border border-outline-subtle bg-elevated px-3 py-2 text-sm text-on-bg outline-none focus:border-primary focus:ring-1 focus:ring-primary/30 transition-colors';

/** Renders the SSHCredentialForm component within the operations dashboard. */
export function SSHCredentialForm({
  deviceId,
  currentProfileId,
  onProfileChanged,
}: SSHCredentialFormProps) {
  const [profiles, setProfiles] = useState<CredentialProfile[]>([]);
  const [loadError, setLoadError] = useState<string | null>(null);
  const [selectedProfileId, setSelectedProfileId] = useState(currentProfileId || '');
  const [saving, setSaving] = useState(false);
  const [testing, setTesting] = useState(false);
  const [testResult, setTestResult] = useState<Awaited<
    ReturnType<typeof testSSHConnection>
  > | null>(null);
  const [hostKeyResetMessage, setHostKeyResetMessage] = useState<string | null>(null);
  const [hostKeyResetError, setHostKeyResetError] = useState<string | null>(null);
  const [resettingHostKey, setResettingHostKey] = useState(false);
  const [confirmResetHostKeyOpen, setConfirmResetHostKeyOpen] = useState(false);
  const [message, setMessage] = useState<string | null>(null);
  const [showCreate, setShowCreate] = useState(false);

  // Create form state
  const [newName, setNewName] = useState('');
  const [newDescription, setNewDescription] = useState('');
  const [newUsername, setNewUsername] = useState('admin');
  const [newPort, setNewPort] = useState('22');
  const [newAuthMethod, setNewAuthMethod] = useState<'password' | 'key'>('password');
  const [newSecret, setNewSecret] = useState('');
  const [createLoading, setCreateLoading] = useState(false);
  const [createError, setCreateError] = useState<string | null>(null);

  const mountedRef = useRef(false);
  const activeDeviceIdRef = useRef(deviceId);
  const loadRequestSeqRef = useRef(0);
  const saveRequestSeqRef = useRef(0);
  const testRequestSeqRef = useRef(0);
  const hostKeyRequestSeqRef = useRef(0);
  const createRequestSeqRef = useRef(0);
  const fieldIdPrefix = useId();

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
    };
  }, []);

  const load = useCallback(async () => {
    const seq = ++loadRequestSeqRef.current;
    try {
      const profs = await fetchCredentialProfiles();
      if (!mountedRef.current || loadRequestSeqRef.current !== seq) return;
      setProfiles(profs);
      setLoadError(null);
    } catch (err) {
      if (!mountedRef.current || loadRequestSeqRef.current !== seq) return;
      setLoadError(err instanceof Error ? err.message : 'Failed to load SSH credential profiles');
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  useEffect(() => {
    setSelectedProfileId(currentProfileId || '');
  }, [currentProfileId]);

  useEffect(() => {
    activeDeviceIdRef.current = deviceId;
    saveRequestSeqRef.current += 1;
    testRequestSeqRef.current += 1;
    hostKeyRequestSeqRef.current += 1;
    setSaving(false);
    setTesting(false);
    setResettingHostKey(false);
    setConfirmResetHostKeyOpen(false);
    setTestResult(null);
    setMessage(null);
    setHostKeyResetMessage(null);
    setHostKeyResetError(null);
  }, [deviceId]);

  const hasChanged = selectedProfileId !== (currentProfileId || '');
  const hasProfile = selectedProfileId !== '';

  const handleSave = async () => {
    if (!hasChanged || saving) return;
    const requestedDeviceId = deviceId;
    const seq = ++saveRequestSeqRef.current;
    setSaving(true);
    setMessage(null);
    let unassignedCurrent = false;
    try {
      // Use the dedicated credential profile assignment API (T-27-07 mitigation:
      // avoids exposing profile IDs via updateDevice request logs).
      if (selectedProfileId) {
        // Unassign previous profile first if one was set
        if (currentProfileId) {
          await unassignCredentialProfile(requestedDeviceId, currentProfileId);
          unassignedCurrent = true;
        }
        await assignCredentialProfile(requestedDeviceId, selectedProfileId);
      } else if (currentProfileId) {
        // Unassign — no new profile selected
        await unassignCredentialProfile(requestedDeviceId, currentProfileId);
        unassignedCurrent = true;
      }
      if (
        !mountedRef.current ||
        activeDeviceIdRef.current !== requestedDeviceId ||
        saveRequestSeqRef.current !== seq
      ) {
        return;
      }
      onProfileChanged?.(selectedProfileId || undefined);
      setMessage(hasProfile ? 'SSH profile assigned' : 'SSH profile unassigned');
    } catch (err) {
      if (
        !mountedRef.current ||
        activeDeviceIdRef.current !== requestedDeviceId ||
        saveRequestSeqRef.current !== seq
      ) {
        return;
      }
      if (unassignedCurrent) {
        onProfileChanged?.(undefined);
      }
      setMessage(err instanceof Error ? err.message : 'Save failed');
    } finally {
      if (
        mountedRef.current &&
        activeDeviceIdRef.current === requestedDeviceId &&
        saveRequestSeqRef.current === seq
      ) {
        setSaving(false);
      }
    }
  };

  const handleTest = async () => {
    if (testing) return;
    const requestedDeviceId = deviceId;
    const seq = ++testRequestSeqRef.current;
    setTesting(true);
    setTestResult(null);
    setHostKeyResetMessage(null);
    setHostKeyResetError(null);
    try {
      const result = await testSSHConnection(requestedDeviceId);
      if (
        !mountedRef.current ||
        activeDeviceIdRef.current !== requestedDeviceId ||
        testRequestSeqRef.current !== seq
      ) {
        return;
      }
      setTestResult(result);
    } catch (err) {
      if (
        !mountedRef.current ||
        activeDeviceIdRef.current !== requestedDeviceId ||
        testRequestSeqRef.current !== seq
      ) {
        return;
      }
      setTestResult({ success: false, error: err instanceof Error ? err.message : 'Test failed' });
    } finally {
      if (
        mountedRef.current &&
        activeDeviceIdRef.current === requestedDeviceId &&
        testRequestSeqRef.current === seq
      ) {
        setTesting(false);
      }
    }
  };

  const handleConfirmResetSSHHostKey = async () => {
    if (resettingHostKey) return;
    const requestedDeviceId = deviceId;
    const seq = ++hostKeyRequestSeqRef.current;
    setResettingHostKey(true);
    setHostKeyResetMessage(null);
    setHostKeyResetError(null);
    try {
      await resetSSHHostKey(requestedDeviceId);
      if (
        !mountedRef.current ||
        activeDeviceIdRef.current !== requestedDeviceId ||
        hostKeyRequestSeqRef.current !== seq
      ) {
        return;
      }
      setConfirmResetHostKeyOpen(false);
      setHostKeyResetMessage('SSH host key reset. Run Test again to trust the new key.');
    } catch (err) {
      if (
        !mountedRef.current ||
        activeDeviceIdRef.current !== requestedDeviceId ||
        hostKeyRequestSeqRef.current !== seq
      ) {
        return;
      }
      setConfirmResetHostKeyOpen(false);
      setHostKeyResetError(err instanceof Error ? err.message : 'Failed to reset SSH host key');
    } finally {
      if (
        mountedRef.current &&
        activeDeviceIdRef.current === requestedDeviceId &&
        hostKeyRequestSeqRef.current === seq
      ) {
        setResettingHostKey(false);
      }
    }
  };

  function resetCreateForm() {
    setNewName('');
    setNewDescription('');
    setNewUsername('admin');
    setNewPort('22');
    setNewAuthMethod('password');
    setNewSecret('');
    setCreateError(null);
  }

  const handleCreate = async (e: FormEvent) => {
    e.preventDefault();
    if (createLoading) return;

    const nameError = validateRequired(newName, 'Profile name');
    if (nameError) {
      setCreateError(nameError);
      return;
    }

    const portError = validatePort(newPort, 'Port');
    if (portError) {
      setCreateError(portError);
      return;
    }

    const secretLabel = newAuthMethod === 'password' ? 'Password' : 'Private key';
    const secretError = validateRequired(newSecret, secretLabel);
    if (secretError) {
      setCreateError(secretError);
      return;
    }

    const seq = ++createRequestSeqRef.current;
    setCreateLoading(true);
    setCreateError(null);
    try {
      const profile = await createCredentialProfile({
        name: newName.trim(),
        description: newDescription.trim(),
        username: newUsername.trim() || 'admin',
        port: Number.parseInt(newPort.trim(), 10),
        auth_method: newAuthMethod,
        secret: newSecret,
        role: 'Admin',
      });
      if (!mountedRef.current || createRequestSeqRef.current !== seq) {
        return;
      }
      setProfiles((prev) => (prev.some((p) => p.id === profile.id) ? prev : [...prev, profile]));
      setLoadError(null);
      setSelectedProfileId(profile.id);
      setShowCreate(false);
      resetCreateForm();
    } catch (err) {
      if (!mountedRef.current || createRequestSeqRef.current !== seq) {
        return;
      }
      setCreateError(err instanceof Error ? err.message : 'Failed to create profile.');
    } finally {
      if (mountedRef.current && createRequestSeqRef.current === seq) {
        setCreateLoading(false);
      }
    }
  };

  const selectedProfile = profiles.find((p) => p.id === selectedProfileId);
  const hasHostKeyMismatch =
    testResult?.success === false && testResult.error_code === 'ssh_host_key_mismatch';

  if (showCreate) {
    return (
      <div className="space-y-4 transition-colors duration-200">
        <div className="flex items-center gap-2">
          <button
            type="button"
            aria-label="Back to SSH profile selection"
            onClick={() => {
              setShowCreate(false);
              resetCreateForm();
            }}
            className="text-on-bg-secondary hover:text-on-bg"
          >
            <svg
              aria-hidden="true"
              className="w-4 h-4"
              fill="none"
              viewBox="0 0 24 24"
              stroke="currentColor"
            >
              <path
                strokeLinecap="round"
                strokeLinejoin="round"
                strokeWidth={2}
                d="M15 19l-7-7 7-7"
              />
            </svg>
          </button>
          <p className="text-xs font-medium text-on-bg-secondary uppercase tracking-[0.12em]">
            New SSH Profile
          </p>
        </div>

        <form
          noValidate
          onSubmit={(e) => {
            void handleCreate(e);
          }}
          className="space-y-3"
        >
          <div className="space-y-1">
            <label htmlFor={`${fieldIdPrefix}-name`} className="text-xs text-on-bg-secondary">
              Name <span className="text-status-down">*</span>
            </label>
            <input
              id={`${fieldIdPrefix}-name`}
              type="text"
              value={newName}
              onChange={(e) => setNewName(e.target.value)}
              placeholder="e.g. MikroTik Admin"
              className={inputClass}
            />
          </div>
          <div className="space-y-1">
            <label
              htmlFor={`${fieldIdPrefix}-description`}
              className="text-xs text-on-bg-secondary"
            >
              Description
            </label>
            <input
              id={`${fieldIdPrefix}-description`}
              type="text"
              value={newDescription}
              onChange={(e) => setNewDescription(e.target.value)}
              placeholder="Optional"
              className={inputClass}
            />
          </div>
          <div className="space-y-1">
            <label htmlFor={`${fieldIdPrefix}-username`} className="text-xs text-on-bg-secondary">
              Username
            </label>
            <input
              id={`${fieldIdPrefix}-username`}
              type="text"
              value={newUsername}
              onChange={(e) => setNewUsername(e.target.value)}
              placeholder="admin"
              className={inputClass}
            />
          </div>
          <div className="space-y-1">
            <label htmlFor={`${fieldIdPrefix}-port`} className="text-xs text-on-bg-secondary">
              Port
            </label>
            <input
              id={`${fieldIdPrefix}-port`}
              type="number"
              value={newPort}
              onChange={(e) => setNewPort(e.target.value)}
              placeholder="22"
              className={`${inputClass} font-mono`}
            />
          </div>
          <fieldset className="space-y-1">
            <legend className="text-xs text-on-bg-secondary">Auth Method</legend>
            <div className="flex gap-2">
              <button
                type="button"
                aria-pressed={newAuthMethod === 'password'}
                onClick={() => {
                  if (newAuthMethod !== 'password') {
                    setNewAuthMethod('password');
                    setNewSecret('');
                  }
                }}
                className={`flex-1 rounded-md border px-3 py-2 text-xs font-medium transition-colors ${newAuthMethod === 'password' ? 'border-primary bg-primary/15 text-primary' : 'border-outline-subtle text-on-bg-secondary hover:text-on-bg'}`}
              >
                Password
              </button>
              <button
                type="button"
                aria-pressed={newAuthMethod === 'key'}
                onClick={() => {
                  if (newAuthMethod !== 'key') {
                    setNewAuthMethod('key');
                    setNewSecret('');
                  }
                }}
                className={`flex-1 rounded-md border px-3 py-2 text-xs font-medium transition-colors ${newAuthMethod === 'key' ? 'border-primary bg-primary/15 text-primary' : 'border-outline-subtle text-on-bg-secondary hover:text-on-bg'}`}
              >
                Private Key
              </button>
            </div>
          </fieldset>
          <div className="space-y-1">
            <label htmlFor={`${fieldIdPrefix}-secret`} className="text-xs text-on-bg-secondary">
              {newAuthMethod === 'password' ? 'Password' : 'Private Key'}{' '}
              <span className="text-status-down">*</span>
            </label>
            {newAuthMethod === 'password' ? (
              <input
                id={`${fieldIdPrefix}-secret`}
                type="password"
                value={newSecret}
                onChange={(e) => setNewSecret(e.target.value)}
                placeholder="Enter password"
                autoComplete="new-password"
                className={inputClass}
              />
            ) : (
              <textarea
                id={`${fieldIdPrefix}-secret`}
                value={newSecret}
                onChange={(e) => setNewSecret(e.target.value)}
                placeholder="Paste private key"
                rows={4}
                className={`${inputClass} font-mono text-xs`}
              />
            )}
          </div>

          {createError && (
            <p
              role="alert"
              className="rounded-md border border-status-down/30 bg-status-down/10 px-3 py-2 text-xs text-status-down"
            >
              {createError}
            </p>
          )}

          <div className="flex gap-2">
            <button
              type="button"
              onClick={() => {
                setShowCreate(false);
                resetCreateForm();
              }}
              className="flex-1 rounded-md bg-surface-high px-3 py-2 text-xs text-on-bg hover:bg-elevated transition-colors"
            >
              Cancel
            </button>
            <button
              type="submit"
              disabled={createLoading}
              className="flex-1 rounded-md bg-primary px-3 py-2 text-xs font-medium text-on-primary hover:bg-primary-hover disabled:opacity-50 transition-colors"
            >
              {createLoading ? 'Creating...' : 'Create Profile'}
            </button>
          </div>
        </form>
      </div>
    );
  }

  return (
    <div className="space-y-4 transition-colors duration-200">
      {loadError && (
        <div
          role="alert"
          className="rounded-md border border-status-down/30 bg-status-down/10 px-3 py-2 text-xs text-status-down"
        >
          {loadError}
        </div>
      )}

      <div>
        <label
          htmlFor={`${fieldIdPrefix}-profile`}
          className="block text-xs text-on-bg-secondary mb-1"
        >
          SSH Profile
        </label>
        <select
          id={`${fieldIdPrefix}-profile`}
          value={selectedProfileId}
          onChange={(e) => setSelectedProfileId(e.target.value)}
          className={selectClass}
        >
          <option value="">-- No SSH Profile --</option>
          {profiles.map((p) => (
            <option key={p.id} value={p.id}>
              {p.name} ({p.username}:{p.port})
            </option>
          ))}
        </select>
      </div>

      <button
        type="button"
        onClick={() => setShowCreate(true)}
        className="inline-flex items-center gap-1.5 whitespace-nowrap text-xs font-medium text-primary hover:text-primary-hover transition-colors"
      >
        <svg
          aria-hidden="true"
          className="w-3.5 h-3.5"
          fill="none"
          viewBox="0 0 24 24"
          stroke="currentColor"
        >
          <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M12 4v16m8-8H4" />
        </svg>
        Create new profile
      </button>

      {selectedProfile && (
        <div className="rounded-md bg-surface-high px-3 py-2 text-xs text-on-bg-secondary">
          <span className="font-medium text-on-bg">{selectedProfile.username}</span>:
          {selectedProfile.port} ({selectedProfile.auth_method})
          {selectedProfile.description && (
            <span className="block mt-0.5 text-on-bg-secondary/60">
              {selectedProfile.description}
            </span>
          )}
        </div>
      )}

      {/* Actions */}
      <div className="flex gap-2">
        <button
          type="button"
          onClick={() => {
            void handleSave();
          }}
          disabled={saving || !hasChanged}
          className="flex-1 rounded-md bg-primary px-3 py-2 text-xs font-medium text-on-primary hover:bg-primary-hover disabled:opacity-50 disabled:cursor-not-allowed transition-colors"
        >
          {saving ? 'Saving...' : 'Save'}
        </button>
        {hasProfile && currentProfileId && (
          <button
            type="button"
            onClick={() => {
              void handleTest();
            }}
            disabled={testing}
            className="rounded-md bg-surface-high px-3 py-2 text-xs font-medium text-on-bg-secondary hover:text-on-bg hover:bg-elevated disabled:opacity-50 transition-colors"
          >
            {testing ? 'Testing...' : 'Test'}
          </button>
        )}
      </div>

      {/* Test result */}
      {testResult && (
        <div
          className={`rounded-md p-3 text-xs ${
            testResult.success
              ? 'bg-status-up/10 text-status-up border border-status-up/20'
              : 'bg-status-down/10 text-status-down border border-status-down/20'
          }`}
        >
          {testResult.success ? 'Connection successful' : `Connection failed: ${testResult.error}`}
        </div>
      )}

      {hasHostKeyMismatch && (
        <div className="rounded-md border border-warning/30 bg-warning/10 p-3">
          <div className="text-xs font-medium text-warning">SSH host key changed</div>
          <div className="mt-1 text-[10px] text-on-bg-secondary">
            Reset the saved key only after confirming this device was replaced.
          </div>
          <button
            type="button"
            onClick={() => setConfirmResetHostKeyOpen(true)}
            disabled={resettingHostKey}
            className="mt-2 rounded px-2 py-1 text-[10px] font-medium text-warning border border-warning/40 hover:bg-warning/10 disabled:opacity-50 transition-colors"
          >
            {resettingHostKey ? 'Resetting...' : 'Reset SSH host key'}
          </button>
          {hostKeyResetMessage && (
            <div className="mt-2 text-[10px] text-status-up">{hostKeyResetMessage}</div>
          )}
          {hostKeyResetError && (
            <div role="alert" className="mt-2 text-[10px] text-status-down">
              {hostKeyResetError}
            </div>
          )}
        </div>
      )}

      {/* Status message */}
      {message && <div className="text-xs text-on-bg-secondary">{message}</div>}

      <ConfirmDialog
        open={confirmResetHostKeyOpen}
        title="Reset SSH host key"
        message="Reset the saved SSH host key for this device? Continue only if the node was intentionally replaced."
        confirmLabel={resettingHostKey ? 'Resetting...' : 'Reset host key'}
        busy={resettingHostKey}
        onConfirm={() => {
          void handleConfirmResetSSHHostKey();
        }}
        onCancel={() => {
          if (!resettingHostKey) {
            setConfirmResetHostKeyOpen(false);
          }
        }}
      />
    </div>
  );
}
