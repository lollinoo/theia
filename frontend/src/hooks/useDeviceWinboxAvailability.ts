/**
 * Coordinates device winbox availability state and side effects for consuming components.
 * Owns cleanup-sensitive lifecycle work so callers receive stable state and actions.
 */
import { useCallback, useEffect, useRef, useState } from 'react';
import { fetchDeviceCredentialProfiles } from '../api/client';

const DEFAULT_AVAILABILITY_ERROR = 'Unable to check WinBox profile availability.';

/** Coordinates device winbox availability behavior for the React hook lifecycle. */
export function useDeviceWinboxAvailability(): {
  deviceWinboxState: Record<string, boolean>;
  deviceWinboxErrors: Record<string, string>;
  refreshDeviceWinboxAvailability: (deviceId: string) => void;
  setDeviceWinboxAvailability: (deviceId: string, hasWinboxProfile: boolean) => void;
} {
  const [deviceWinboxState, setDeviceWinboxState] = useState<Record<string, boolean>>({});
  const [deviceWinboxErrors, setDeviceWinboxErrors] = useState<Record<string, string>>({});
  const latestRequestRef = useRef<Record<string, number>>({});
  const controllersRef = useRef<Map<string, AbortController>>(new Map());
  const mountedRef = useRef(true);

  useEffect(() => {
    mountedRef.current = true;
    const controllers = controllersRef.current;
    return () => {
      mountedRef.current = false;
      for (const controller of controllers.values()) {
        controller.abort();
      }
      controllers.clear();
    };
  }, []);

  const refreshDeviceWinboxAvailability = useCallback((deviceId: string) => {
    controllersRef.current.get(deviceId)?.abort();
    const controller = new AbortController();
    controllersRef.current.set(deviceId, controller);

    const requestId = (latestRequestRef.current[deviceId] ?? 0) + 1;
    latestRequestRef.current[deviceId] = requestId;

    void (async () => {
      try {
        const profiles = await fetchDeviceCredentialProfiles(deviceId, controller.signal);
        if (
          !mountedRef.current ||
          controller.signal.aborted ||
          latestRequestRef.current[deviceId] !== requestId
        ) {
          return;
        }
        setDeviceWinboxState((prev) => ({
          ...prev,
          [deviceId]: profiles.some((profile) => profile.is_winbox),
        }));
        setDeviceWinboxErrors((prev) => {
          if (!(deviceId in prev)) return prev;
          const next = { ...prev };
          delete next[deviceId];
          return next;
        });
      } catch (error) {
        if (
          !mountedRef.current ||
          controller.signal.aborted ||
          latestRequestRef.current[deviceId] !== requestId
        ) {
          return;
        }
        // Leave availability unset on transient errors instead of coercing to false
        // ("No WinBox profile designated"), while recording the failure for callers.
        setDeviceWinboxState((prev) => {
          if (!(deviceId in prev)) return prev;
          const next = { ...prev };
          delete next[deviceId];
          return next;
        });
        const message =
          error instanceof Error && error.message.trim()
            ? error.message
            : DEFAULT_AVAILABILITY_ERROR;
        setDeviceWinboxErrors((prev) => ({ ...prev, [deviceId]: message }));
      } finally {
        if (controllersRef.current.get(deviceId) === controller) {
          controllersRef.current.delete(deviceId);
        }
      }
    })();
  }, []);

  const setDeviceWinboxAvailability = useCallback((deviceId: string, hasWinboxProfile: boolean) => {
    controllersRef.current.get(deviceId)?.abort();
    controllersRef.current.delete(deviceId);
    latestRequestRef.current[deviceId] = (latestRequestRef.current[deviceId] ?? 0) + 1;
    setDeviceWinboxState((prev) => ({ ...prev, [deviceId]: hasWinboxProfile }));
    setDeviceWinboxErrors((prev) => {
      if (!(deviceId in prev)) return prev;
      const next = { ...prev };
      delete next[deviceId];
      return next;
    });
  }, []);

  return {
    deviceWinboxState,
    deviceWinboxErrors,
    refreshDeviceWinboxAvailability,
    setDeviceWinboxAvailability,
  };
}
