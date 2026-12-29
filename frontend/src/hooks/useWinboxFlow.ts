/**
 * Coordinates winbox flow state and side effects for consuming components.
 * Owns cleanup-sensitive lifecycle work so callers receive stable state and actions.
 */
import { useCallback, useEffect, useRef, useState } from 'react';

import { createBridgeLaunchRequest, fetchUserSettings } from '../api/client';
import { fetchBridgeWithTimeout, getBridgeLaunchErrorMessage } from '../utils/bridgeRequests';
import { sanitizeBridgePort } from '../utils/validation';
import { useBridgeHealth } from './useBridgeHealth';
import { useDeviceWinboxAvailability } from './useDeviceWinboxAvailability';

/** Coordinates winbox flow behavior for the React hook lifecycle. */
export function useWinboxFlow(): {
  bridgeChecked: boolean;
  bridgeRunning: boolean;
  deviceWinboxState: Record<string, boolean>;
  deviceWinboxErrors: Record<string, string>;
  winboxError: string | null;
  openDeviceMenu: (deviceId: string) => Promise<void>;
  launchWinbox: (deviceId: string) => Promise<void>;
  clearWinboxError: () => void;
  setDeviceWinboxAvailability: (deviceId: string, hasWinboxProfile: boolean) => void;
} {
  const [bridgePort, setBridgePort] = useState('1337');
  const [winboxError, setWinboxError] = useState<string | null>(null);
  const bridgePortRef = useRef('1337');
  const mountedRef = useRef(true);
  const launchingRef = useRef(false);
  const launchAbortControllerRef = useRef<AbortController | null>(null);
  const settingsLoadedRef = useRef(false);
  const settingsLoadPromiseRef = useRef<Promise<void> | null>(null);
  const { bridgeRunning, bridgeChecked, bridgeError, checkBridgeHealth } =
    useBridgeHealth(bridgePort);
  const {
    deviceWinboxState,
    deviceWinboxErrors,
    refreshDeviceWinboxAvailability,
    setDeviceWinboxAvailability,
  } = useDeviceWinboxAvailability();

  useEffect(() => {
    mountedRef.current = true;
    const settingsController = new AbortController();

    settingsLoadPromiseRef.current = fetchUserSettings(settingsController.signal)
      .then((settings) => {
        if (settingsController.signal.aborted || !mountedRef.current) return;
        const nextBridgePort = sanitizeBridgePort(settings?.preferences?.bridge_port);
        bridgePortRef.current = nextBridgePort;
        setBridgePort(nextBridgePort);
      })
      .catch(() => {})
      .finally(() => {
        if (!settingsController.signal.aborted) {
          settingsLoadedRef.current = true;
        }
      });

    return () => {
      settingsController.abort();
      mountedRef.current = false;
      launchAbortControllerRef.current?.abort();
      launchAbortControllerRef.current = null;
    };
  }, []);

  useEffect(() => {
    if (!winboxError) return;

    const timeoutId = window.setTimeout(() => {
      setWinboxError(null);
    }, 5000);

    return () => window.clearTimeout(timeoutId);
  }, [winboxError]);

  useEffect(() => {
    if (bridgeError) {
      setWinboxError(bridgeError);
    }
  }, [bridgeError]);

  const openDeviceMenu = useCallback(
    async (deviceId: string) => {
      refreshDeviceWinboxAvailability(deviceId);

      if (!settingsLoadedRef.current) {
        await settingsLoadPromiseRef.current;
      }

      if (!mountedRef.current) return;
      checkBridgeHealth(sanitizeBridgePort(bridgePortRef.current));
    },
    [checkBridgeHealth, refreshDeviceWinboxAvailability],
  );

  const launchWinbox = useCallback(async (deviceId: string) => {
    if (launchingRef.current) return;
    launchingRef.current = true;
    const controller = new AbortController();
    launchAbortControllerRef.current = controller;

    try {
      if (!settingsLoadedRef.current) {
        await settingsLoadPromiseRef.current;
      }

      if (!mountedRef.current || controller.signal.aborted) return;

      let launchToken: string;
      try {
        const launch = await createBridgeLaunchRequest(deviceId, controller.signal);
        launchToken = launch.launch_token;
      } catch (error) {
        if (mountedRef.current && !controller.signal.aborted) {
          setWinboxError(error instanceof Error ? error.message : 'Failed to launch WinBox');
        }
        return;
      }

      if (!mountedRef.current || controller.signal.aborted) return;

      const safePort = sanitizeBridgePort(bridgePortRef.current);
      const launchUrl = new URL('/launch', `http://localhost:${safePort}`).toString();

      try {
        const response = await fetchBridgeWithTimeout(launchUrl, {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ launch_token: launchToken }),
          signal: controller.signal,
        });

        if (!mountedRef.current || controller.signal.aborted) return;

        if (!response.ok) {
          const data = (await response.json().catch(() => ({}))) as { error?: string };
          if (mountedRef.current && !controller.signal.aborted) {
            setWinboxError(data.error ?? `Bridge error (${response.status})`);
          }
        }
      } catch (error) {
        if (mountedRef.current && !controller.signal.aborted) {
          setWinboxError(getBridgeLaunchErrorMessage(error));
        }
      }
    } finally {
      launchingRef.current = false;
      if (launchAbortControllerRef.current === controller) {
        launchAbortControllerRef.current = null;
      }
    }
  }, []);

  const clearWinboxError = useCallback(() => {
    setWinboxError(null);
  }, []);

  return {
    bridgeChecked,
    bridgeRunning,
    deviceWinboxState,
    deviceWinboxErrors,
    winboxError,
    openDeviceMenu,
    launchWinbox,
    clearWinboxError,
    setDeviceWinboxAvailability,
  };
}
