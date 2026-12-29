/**
 * Coordinates keyboard shortcuts state and side effects for consuming components.
 * Owns cleanup-sensitive lifecycle work so callers receive stable state and actions.
 */
import { useEffect, useLayoutEffect, useRef } from 'react';

const EDITABLE_TARGET_SELECTOR =
  'input, textarea, select, [contenteditable="true"], [contenteditable=""], [role="textbox"], [role="combobox"]';

/** Describes the shortcut handler contract used by the React hook lifecycle. */
export interface ShortcutHandler {
  key: string;
  ctrl?: boolean;
  handler: () => void;
  description: string;
}

function isEditableTarget(target: EventTarget | null): boolean {
  if (!(target instanceof Element)) {
    return false;
  }
  if (target.closest(EDITABLE_TARGET_SELECTOR) !== null) {
    return true;
  }
  return target instanceof HTMLElement && target.isContentEditable;
}

/** Coordinates keyboard shortcuts behavior for the React hook lifecycle. */
export function useKeyboardShortcuts(shortcuts: Record<string, ShortcutHandler>) {
  const shortcutsRef = useRef(shortcuts);
  useLayoutEffect(() => {
    shortcutsRef.current = shortcuts;
  }, [shortcuts]);

  useEffect(() => {
    const isMac =
      typeof navigator !== 'undefined' &&
      typeof navigator.platform === 'string' &&
      navigator.platform.toUpperCase().includes('MAC');

    const handleKeyDown = (e: KeyboardEvent) => {
      if (e.defaultPrevented || e.isComposing) {
        return;
      }

      if (isEditableTarget(e.target)) {
        return;
      }

      // Never hijack Alt chords, AltGr combinations, or OS/browser shortcuts using the non-primary modifier.
      if (e.altKey || (isMac ? e.ctrlKey : e.metaKey)) {
        return;
      }

      if (typeof e.key !== 'string') {
        return;
      }

      const primaryModifier = isMac ? e.metaKey : e.ctrlKey;
      const key = e.key.toLowerCase();

      // For +/- and ? we look at e.key which normalizes Shift and numpad keys across layouts.
      for (const def of Object.values(shortcutsRef.current)) {
        if (def.key.toLowerCase() === key && Boolean(def.ctrl) === primaryModifier) {
          e.preventDefault();
          def.handler();
          return;
        }
      }
    };

    window.addEventListener('keydown', handleKeyDown);
    return () => window.removeEventListener('keydown', handleKeyDown);
  }, []);
}
