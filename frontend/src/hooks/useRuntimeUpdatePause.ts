/**
 * Coordinates runtime update pause state and side effects for consuming components.
 * Owns cleanup-sensitive lifecycle work so callers receive stable state and actions.
 */
import { useEffect, useRef, useState } from 'react';

const runtimeUpdatePauseIdleDelayMs = 1500;

/**
 * Keeps runtime WebSocket updates paused during canvas interactions and briefly after they end.
 * Pause engages synchronously during render when interaction starts (avoiding a double render
 * and 1-render leak window) and clears after the post-interaction cooldown elapses.
 */
export function useRuntimeUpdatePause(canvasInteractionActive: boolean): boolean {
  const [cooldownActive, setCooldownActive] = useState(false);
  const wasInteractionActiveRef = useRef(canvasInteractionActive);

  // Preserve continuity on the exact render interaction ends before the cooldown effect commits.
  const enteringCooldown = wasInteractionActiveRef.current && !canvasInteractionActive;

  useEffect(() => {
    if (canvasInteractionActive) {
      wasInteractionActiveRef.current = true;
      return;
    }

    if (!wasInteractionActiveRef.current && !cooldownActive) {
      return;
    }

    wasInteractionActiveRef.current = false;
    setCooldownActive(true);

    const timer = window.setTimeout(() => {
      setCooldownActive(false);
    }, runtimeUpdatePauseIdleDelayMs);

    return () => {
      window.clearTimeout(timer);
    };
  }, [canvasInteractionActive]);

  return canvasInteractionActive || cooldownActive || enteringCooldown;
}
