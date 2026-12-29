/**
 * Coordinates bridge health state and side effects for consuming components.
 * Owns cleanup-sensitive lifecycle work so callers receive stable state and actions.
 */
import { useCallback, useEffect, useRef, useState } from 'react';
import { fetchBridgeWithTimeout, getBridgeHealthErrorMessage } from '../utils/bridgeRequests';
import { sanitizeBridgePort } from '../utils/validation';

/** Coordinates bridge health behavior for the React hook lifecycle. */
export function useBridgeHealth(bridgePort: string): {
  bridgeRunning: boolean;
  bridgeChecked: boolean;
  bridgeError: string | null;
  checkBridgeHealth: (bridgePortOverride?: string) => void;
} {
  const [bridgeRunning, setBridgeRunning] = useState(false);
  const [bridgeChecked, setBridgeChecked] = useState(false);
  const [bridgeError, setBridgeError] = useState<string | null>(null);
  const unmountedRef = useRef(false);
  const latestCheckRef = useRef(0);
  const abortControllerRef = useRef<AbortController | null>(null);

  useEffect(() => {
    // Reset on mount/remount so React StrictMode double-effect replay never leaves this stuck true.
    unmountedRef.current = false;
    return () => {
      unmountedRef.current = true;
      abortControllerRef.current?.abort();
      abortControllerRef.current = null;
    };
  }, []);

  const checkBridgeHealth = useCallback(
    (bridgePortOverride?: string) => {
      abortControllerRef.current?.abort();
      const controller = new AbortController();
      abortControllerRef.current = controller;

      const checkId = latestCheckRef.current + 1;
      latestCheckRef.current = checkId;
      setBridgeChecked(false);
      setBridgeError(null);

      const safePort = sanitizeBridgePort(bridgePortOverride ?? bridgePort);
      const url = new URL('/health', `http://localhost:${safePort}`).toString();

      void (async () => {
        try {
          const resp = await fetchBridgeWithTimeout(url, { signal: controller.signal });
          if (
            !unmountedRef.current &&
            latestCheckRef.current === checkId &&
            !controller.signal.aborted
          ) {
            setBridgeRunning(resp.ok);
            setBridgeChecked(true);
            setBridgeError(resp.ok ? null : `WinBox bridge health check failed (${resp.status}).`);
          }
        } catch (error) {
          if (
            !unmountedRef.current &&
            latestCheckRef.current === checkId &&
            !controller.signal.aborted
          ) {
            setBridgeRunning(false);
            setBridgeChecked(true);
            setBridgeError(getBridgeHealthErrorMessage(error));
          }
        } finally {
          if (abortControllerRef.current === controller) {
            abortControllerRef.current = null;
          }
        }
      })();
    },
    [bridgePort],
  );

  return { bridgeRunning, bridgeChecked, bridgeError, checkBridgeHealth };
}
