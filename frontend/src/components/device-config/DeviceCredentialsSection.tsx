/**
 * Renders device credentials section controls within the device configuration workflow.
 * Keeps this section focused on one editable device responsibility.
 */
import { useEffect, useLayoutEffect, useRef, useState } from 'react';
import {
  assignCredentialProfile,
  clearWinBoxProfile,
  fetchCredentialProfiles,
  fetchDeviceCredentialProfiles,
  setWinBoxProfile,
  unassignCredentialProfile,
} from '../../api/client';
import { ServerError, ValidationError } from '../../api/errors';
import type { CredentialProfile, Device, DeviceCredentialProfile } from '../../types/api';
import { MaterialIcon } from '../MaterialIcon';

interface DeviceCredentialsSectionProps {
  device: Device;
  readOnly?: boolean;
  isVirtual?: boolean;
  onWinBoxAvailabilityChange?: (hasWinboxProfile: boolean) => void;
}

function formatCredentialError(err: unknown, fallback: string): string {
  if (err instanceof ServerError) {
    return err.correlationId
      ? `Something went wrong (ref: ${err.correlationId})`
      : 'Something went wrong';
  }
  if (err instanceof ValidationError) {
    return err.message;
  }
  return err instanceof Error ? err.message : fallback;
}

/** Renders the DeviceCredentialsSection component within the device configuration workflow. */
export function DeviceCredentialsSection({
  device,
  readOnly = false,
  isVirtual,
  onWinBoxAvailabilityChange,
}: DeviceCredentialsSectionProps) {
  const [credentialProfiles, setCredentialProfiles] = useState<CredentialProfile[]>([]);
  const [assignments, setAssignments] = useState<DeviceCredentialProfile[]>([]);
  const [assignmentsLoading, setAssignmentsLoading] = useState(false);
  const [mutationPending, setMutationPending] = useState(false);
  const [credentialError, setCredentialError] = useState<string | null>(null);
  const [showAddSelect, setShowAddSelect] = useState(false);
  const [removingId, setRemovingId] = useState<string | null>(null);

  const mountedRef = useRef(true);
  const activeDeviceIdRef = useRef(device.id);
  const winBoxAvailabilityCallbackRef = useRef(onWinBoxAvailabilityChange);
  const assignmentsGenerationRef = useRef(0);

  useLayoutEffect(() => {
    activeDeviceIdRef.current = device.id;
    winBoxAvailabilityCallbackRef.current = onWinBoxAvailabilityChange;
  }, [device.id, onWinBoxAvailabilityChange]);

  function isCurrentGeneration(deviceId: string, generation: number): boolean {
    return (
      mountedRef.current &&
      activeDeviceIdRef.current === deviceId &&
      assignmentsGenerationRef.current === generation
    );
  }

  async function loadAssignments(deviceId: string, generation: number) {
    setAssignmentsLoading(true);
    try {
      const nextAssignments = await fetchDeviceCredentialProfiles(deviceId);
      if (!isCurrentGeneration(deviceId, generation)) return;
      setAssignments(nextAssignments);
      winBoxAvailabilityCallbackRef.current?.(
        nextAssignments.some((assignment) => assignment.is_winbox),
      );
    } catch (err) {
      if (!isCurrentGeneration(deviceId, generation)) return;
      setCredentialError(formatCredentialError(err, 'Failed to load credential assignments.'));
    } finally {
      if (isCurrentGeneration(deviceId, generation)) {
        setAssignmentsLoading(false);
      }
    }
  }

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      assignmentsGenerationRef.current += 1;
    };
  }, []);

  useEffect(() => {
    if (isVirtual) return;
    let cancelled = false;
    const controller = new AbortController();
    fetchCredentialProfiles(controller.signal)
      .then((nextProfiles) => {
        if (!cancelled && mountedRef.current) setCredentialProfiles(nextProfiles);
      })
      .catch(() => {
        /* non-fatal */
      });
    return () => {
      cancelled = true;
      controller.abort();
    };
  }, [isVirtual]);

  useEffect(() => {
    const generation = assignmentsGenerationRef.current + 1;
    assignmentsGenerationRef.current = generation;
    setShowAddSelect(false);
    setRemovingId(null);
    setCredentialError(null);
    setMutationPending(false);

    if (isVirtual) {
      setAssignments([]);
      setAssignmentsLoading(false);
      winBoxAvailabilityCallbackRef.current?.(false);
      return;
    }

    setAssignments([]);
    void loadAssignments(device.id, generation);
  }, [device.id, isVirtual]);

  if (isVirtual) {
    return null;
  }

  async function handleAssign(profileId: string) {
    if (readOnly) return;
    const deviceId = device.id;
    const generation = assignmentsGenerationRef.current + 1;
    assignmentsGenerationRef.current = generation;
    setMutationPending(true);
    setCredentialError(null);
    try {
      await assignCredentialProfile(deviceId, profileId);
      if (!isCurrentGeneration(deviceId, generation)) return;
      setShowAddSelect(false);
      await loadAssignments(deviceId, generation);
    } catch (err) {
      if (!isCurrentGeneration(deviceId, generation)) return;
      setCredentialError(formatCredentialError(err, 'Failed to assign credential profile.'));
    } finally {
      if (isCurrentGeneration(deviceId, generation)) {
        setMutationPending(false);
      }
    }
  }

  async function handleUnassign(profileId: string) {
    if (readOnly) return;
    const deviceId = device.id;
    const generation = assignmentsGenerationRef.current + 1;
    assignmentsGenerationRef.current = generation;
    setMutationPending(true);
    setCredentialError(null);
    try {
      await unassignCredentialProfile(deviceId, profileId);
      if (!isCurrentGeneration(deviceId, generation)) return;
      setRemovingId(null);
      await loadAssignments(deviceId, generation);
    } catch (err) {
      if (!isCurrentGeneration(deviceId, generation)) return;
      setCredentialError(formatCredentialError(err, 'Failed to unassign credential profile.'));
    } finally {
      if (isCurrentGeneration(deviceId, generation)) {
        setMutationPending(false);
      }
    }
  }

  async function handleToggleWinBox(profileId: string, currentlyDesignated: boolean) {
    if (readOnly) return;
    const deviceId = device.id;
    const generation = assignmentsGenerationRef.current + 1;
    assignmentsGenerationRef.current = generation;
    setMutationPending(true);
    setCredentialError(null);
    try {
      if (currentlyDesignated) {
        await clearWinBoxProfile(deviceId);
      } else {
        await setWinBoxProfile(deviceId, profileId);
      }
      if (!isCurrentGeneration(deviceId, generation)) return;
      await loadAssignments(deviceId, generation);
    } catch (err) {
      if (!isCurrentGeneration(deviceId, generation)) return;
      setCredentialError(formatCredentialError(err, 'Failed to update WinBox credential profile.'));
    } finally {
      if (isCurrentGeneration(deviceId, generation)) {
        setMutationPending(false);
      }
    }
  }

  const controlsDisabled = readOnly || mutationPending;

  return (
    <div className="space-y-2">
      <div className="flex items-center justify-between">
        <p className="text-xs font-medium uppercase tracking-widest text-on-bg-secondary">
          Credentials
        </p>
        <button
          type="button"
          disabled={controlsDisabled}
          onClick={() => setShowAddSelect((v) => !v)}
          className="px-2 py-1 text-xs rounded bg-surface-high text-on-bg-secondary hover:text-on-bg disabled:cursor-not-allowed disabled:opacity-50"
        >
          + Add
        </button>
      </div>

      {credentialError && (
        <p
          role="alert"
          className="rounded-lg border border-status-down/30 bg-status-down/10 px-3 py-2 text-xs text-status-down"
        >
          {credentialError}
        </p>
      )}

      {showAddSelect && (
        <div className="flex items-center gap-2">
          <select
            defaultValue=""
            disabled={controlsDisabled}
            onChange={(e) => {
              if (e.target.value) {
                void handleAssign(e.target.value);
              }
            }}
            className="flex-1 rounded-lg border border-outline-subtle bg-elevated px-3 py-2 text-sm text-on-bg focus:border-primary focus:ring-1 focus:ring-primary/30 focus:outline-none disabled:cursor-not-allowed disabled:opacity-60"
          >
            <option value="" disabled>
              Select a profile...
            </option>
            {credentialProfiles
              .filter((p) => !assignments.some((a) => a.profile_id === p.id))
              .map((p) => (
                <option key={p.id} value={p.id}>
                  {p.name}
                </option>
              ))}
          </select>
          <button
            type="button"
            disabled={readOnly}
            onClick={() => setShowAddSelect(false)}
            className="px-2 py-1 text-xs rounded bg-surface-high text-on-bg-secondary hover:text-on-bg disabled:cursor-not-allowed disabled:opacity-50"
          >
            Dismiss
          </button>
        </div>
      )}

      {assignmentsLoading && <p className="text-xs text-on-bg-secondary">Loading credentials...</p>}

      {!assignmentsLoading && assignments.length === 0 && (
        <p className="text-xs text-on-bg-secondary">
          No credentials assigned. Add a profile to enable WinBox launch.
        </p>
      )}

      {!assignmentsLoading &&
        assignments.map((assignment) => (
          <div key={assignment.profile_id} className="rounded-lg bg-surface-high p-3">
            <div className="flex items-center justify-between">
              <div className="flex items-center gap-2 min-w-0">
                <span className="text-sm font-medium text-on-bg truncate">{assignment.name}</span>
                <span className="text-xs font-medium px-2 py-0.5 bg-surface rounded-full text-on-bg-secondary shrink-0">
                  {assignment.role}
                </span>
              </div>
              <div className="flex items-center gap-1 shrink-0 ml-2">
                <button
                  type="button"
                  disabled={controlsDisabled}
                  title={
                    assignment.is_winbox
                      ? 'Clear WinBox designation'
                      : 'Designate as WinBox profile'
                  }
                  onClick={() => {
                    void handleToggleWinBox(assignment.profile_id, assignment.is_winbox);
                  }}
                  className={`p-1 rounded-md transition-colors disabled:cursor-not-allowed disabled:opacity-50${assignment.is_winbox ? ' text-primary' : ' text-on-bg-secondary hover:text-on-bg'}`}
                >
                  <MaterialIcon name="key" size={18} />
                </button>
                <button
                  type="button"
                  disabled={controlsDisabled}
                  title="Remove assignment"
                  onClick={() => setRemovingId(assignment.profile_id)}
                  className="p-1 rounded-md text-on-bg-secondary hover:text-status-down transition-colors disabled:cursor-not-allowed disabled:opacity-50"
                >
                  <MaterialIcon name="remove" size={18} />
                </button>
              </div>
            </div>

            {removingId === assignment.profile_id && (
              <div className="mt-2 border border-status-down/30 bg-status-down/10 rounded-lg px-3 py-2 flex items-center justify-between">
                <p className="text-xs text-status-down">Unassign this profile?</p>
                <div className="flex gap-2">
                  <button
                    type="button"
                    disabled={controlsDisabled}
                    onClick={() => setRemovingId(null)}
                    className="px-2 py-1 text-xs rounded bg-surface-high text-on-bg hover:bg-elevated disabled:cursor-not-allowed disabled:opacity-50"
                  >
                    Keep Profile
                  </button>
                  <button
                    type="button"
                    disabled={controlsDisabled}
                    onClick={() => {
                      void handleUnassign(assignment.profile_id);
                    }}
                    className="px-2 py-1 text-xs rounded bg-status-down text-white hover:opacity-90 disabled:cursor-not-allowed disabled:opacity-50"
                  >
                    Unassign
                  </button>
                </div>
              </div>
            )}
          </div>
        ))}
    </div>
  );
}
