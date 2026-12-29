/**
 * Renders device destructive actions section controls within the device configuration workflow.
 * Keeps this section focused on one editable device responsibility.
 */
import { useEffect, useLayoutEffect, useRef, useState } from 'react';
import { deleteDevice } from '../../api/client';
import { ServerError, ValidationError } from '../../api/errors';

interface DeviceDestructiveActionsSectionProps {
  deviceId: string;
  readOnly?: boolean;
  mapContext?: {
    mapId: string;
    mapName: string;
  };
  onDeviceDeleted: () => void;
  onRemoveFromMap?: (deviceId: string) => void | Promise<void>;
}

function formatActionError(err: unknown, fallback: string): string {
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

/** Renders the DeviceDestructiveActionsSection component within the device configuration workflow. */
export function DeviceDestructiveActionsSection({
  deviceId,
  readOnly = false,
  mapContext,
  onDeviceDeleted,
  onRemoveFromMap,
}: DeviceDestructiveActionsSectionProps) {
  const [confirmDeleteDeviceId, setConfirmDeleteDeviceId] = useState<string | null>(null);
  const [deleteLoading, setDeleteLoading] = useState(false);
  const [removeFromMapLoading, setRemoveFromMapLoading] = useState(false);
  const [actionError, setActionError] = useState<string | null>(null);

  const mountedRef = useRef(true);
  const activeDeviceIdRef = useRef(deviceId);
  const actionGenerationRef = useRef(0);
  const deleteInFlightRef = useRef(false);
  const removeInFlightRef = useRef(false);

  const confirmDelete = confirmDeleteDeviceId === deviceId;

  useLayoutEffect(() => {
    if (activeDeviceIdRef.current !== deviceId) {
      activeDeviceIdRef.current = deviceId;
      actionGenerationRef.current += 1;
      deleteInFlightRef.current = false;
      removeInFlightRef.current = false;
    }
  }, [deviceId]);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      actionGenerationRef.current += 1;
      deleteInFlightRef.current = false;
      removeInFlightRef.current = false;
    };
  }, []);

  useEffect(() => {
    setConfirmDeleteDeviceId(null);
    setDeleteLoading(false);
    setRemoveFromMapLoading(false);
    setActionError(null);
  }, [deviceId]);

  function isCurrentAction(requestDeviceId: string, generation: number): boolean {
    return (
      mountedRef.current &&
      activeDeviceIdRef.current === requestDeviceId &&
      actionGenerationRef.current === generation
    );
  }

  async function handleDelete() {
    if (
      readOnly ||
      confirmDeleteDeviceId !== deviceId ||
      deleteInFlightRef.current ||
      removeInFlightRef.current
    ) {
      return;
    }
    const requestDeviceId = deviceId;
    const generation = actionGenerationRef.current + 1;
    actionGenerationRef.current = generation;
    deleteInFlightRef.current = true;
    setDeleteLoading(true);
    setActionError(null);
    try {
      await deleteDevice(requestDeviceId);
      if (!isCurrentAction(requestDeviceId, generation)) return;
      onDeviceDeleted();
    } catch (err) {
      if (!isCurrentAction(requestDeviceId, generation)) return;
      setActionError(formatActionError(err, 'Failed to delete device.'));
      setDeleteLoading(false);
      setConfirmDeleteDeviceId(null);
    } finally {
      if (isCurrentAction(requestDeviceId, generation)) {
        deleteInFlightRef.current = false;
      }
    }
  }

  async function handleRemoveFromMap() {
    if (
      readOnly ||
      !mapContext ||
      !onRemoveFromMap ||
      removeInFlightRef.current ||
      deleteInFlightRef.current
    ) {
      return;
    }
    const requestDeviceId = deviceId;
    const generation = actionGenerationRef.current + 1;
    actionGenerationRef.current = generation;
    removeInFlightRef.current = true;
    setRemoveFromMapLoading(true);
    setActionError(null);
    try {
      await onRemoveFromMap(requestDeviceId);
    } catch (err) {
      if (!isCurrentAction(requestDeviceId, generation)) return;
      setActionError(formatActionError(err, 'Failed to remove device from map.'));
      setConfirmDeleteDeviceId(null);
    } finally {
      if (isCurrentAction(requestDeviceId, generation)) {
        removeInFlightRef.current = false;
        setRemoveFromMapLoading(false);
      }
    }
  }

  return (
    <>
      {actionError && (
        <p
          role="alert"
          className="mt-6 rounded-lg border border-status-down/30 bg-status-down/10 px-3 py-2 text-xs text-status-down"
        >
          {actionError}
        </p>
      )}

      {mapContext && onRemoveFromMap && (
        <div className="mt-6 space-y-2 rounded-lg border border-outline-subtle bg-surface-container px-3 py-3">
          <p className="text-xs text-on-bg-secondary">
            Removes this device only from {mapContext.mapName}. Inventory and other maps are kept.
          </p>
          <button
            type="button"
            disabled={readOnly || deleteLoading || removeFromMapLoading}
            onClick={() => {
              void handleRemoveFromMap();
            }}
            className="w-full rounded-lg bg-surface-high px-4 py-2 text-sm font-medium text-on-bg transition-colors hover:bg-elevated disabled:cursor-not-allowed disabled:opacity-50"
          >
            {removeFromMapLoading ? 'Removing...' : 'Remove from this map'}
          </button>
        </div>
      )}

      {/* Delete Device Everywhere */}
      <div className="mt-6 space-y-3">
        {!confirmDelete ? (
          <button
            type="button"
            disabled={readOnly || deleteLoading || removeFromMapLoading}
            onClick={() => {
              setActionError(null);
              setConfirmDeleteDeviceId(deviceId);
            }}
            className="w-full rounded-lg border border-status-down/30 bg-status-down/10 px-4 py-2 text-sm font-medium text-status-down transition-colors hover:bg-status-down/20 disabled:cursor-not-allowed disabled:opacity-50"
          >
            Delete device everywhere
          </button>
        ) : (
          <div className="space-y-2 rounded-lg border border-status-down/30 bg-status-down/10 p-3">
            <p className="text-sm text-status-down">
              Are you sure? This deletes the device everywhere and cannot be undone.
            </p>
            <div className="flex gap-2">
              <button
                type="button"
                disabled={readOnly}
                onClick={() => {
                  setActionError(null);
                  setConfirmDeleteDeviceId(null);
                }}
                className="flex-1 rounded-lg bg-surface-high px-3 py-1.5 text-xs text-on-bg hover:bg-elevated disabled:cursor-not-allowed disabled:opacity-50"
              >
                Cancel
              </button>
              <button
                type="button"
                disabled={readOnly || deleteLoading}
                onClick={() => {
                  void handleDelete();
                }}
                className="flex-1 rounded-lg bg-status-down px-3 py-1.5 text-xs font-medium text-white hover:opacity-90 disabled:cursor-not-allowed disabled:opacity-50"
              >
                {deleteLoading ? 'Deleting...' : 'Confirm Delete'}
              </button>
            </div>
          </div>
        )}
      </div>
    </>
  );
}
