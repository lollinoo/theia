/**
 * Owns debounced setting persistence, per-key request sequencing, and transient save status.
 */
import { useCallback, useEffect, useRef, useState } from 'react';

const DEFAULT_DEBOUNCE_MS = 500;
const DEFAULT_SAVED_DURATION_MS = 2000;
const SAVE_ERROR_MESSAGE = 'Failed to save setting. Please try again.';

/** Current persistence state exposed for one setting key. */
export interface SettingSaveState {
  status: 'idle' | 'saving' | 'saved' | 'error';
  error: string | null;
}

/** Per-save timing and success behavior for immediate or debounced controls. */
export interface SaveSettingOptions {
  delayMs?: number;
  onSuccess?: () => void;
}

interface SettingRequest {
  version: number;
  debounceTimer: number | null;
  savedTimer: number | null;
  inFlight: boolean;
  pending: (() => void) | null;
  pendingValue: string | null;
}

interface UseSettingAutosaveResult {
  states: Readonly<Record<string, SettingSaveState>>;
  save: (key: string, value: string, options?: SaveSettingOptions) => void;
  cancel: (key: string) => void;
}

function fireAndForgetPersist(
  persistFn: (key: string, value: string) => Promise<unknown>,
  key: string,
  value: string,
): void {
  try {
    void Promise.resolve(persistFn(key, value)).catch(() => undefined);
  } catch {
    // Unmount flushes are best-effort and must never throw out of React cleanup.
  }
}

/**
 * Persists settings with one independent debounce and request sequence per key.
 * Pending debounced or queued edits are flushed fire-and-forget on unmount without mutating UI state.
 */
export function useSettingAutosave(
  persist: (key: string, value: string) => Promise<unknown>,
): UseSettingAutosaveResult {
  const [states, setStates] = useState<Record<string, SettingSaveState>>({});
  const requestsRef = useRef(new Map<string, SettingRequest>());
  const mountedRef = useRef(false);
  const persistRef = useRef(persist);
  persistRef.current = persist;

  useEffect(() => {
    mountedRef.current = true;
    const requests = requestsRef.current;
    return () => {
      mountedRef.current = false;
      for (const [key, request] of requests.entries()) {
        if (request.debounceTimer !== null) {
          window.clearTimeout(request.debounceTimer);
          request.debounceTimer = null;
        }
        if (request.savedTimer !== null) {
          window.clearTimeout(request.savedTimer);
          request.savedTimer = null;
        }

        const pendingValue = request.pendingValue;
        request.pendingValue = null;
        request.pending = null;

        if (pendingValue !== null) {
          const flushLatest = () => fireAndForgetPersist(persistRef.current, key, pendingValue);
          if (request.inFlight) {
            request.pending = flushLatest;
          } else {
            flushLatest();
          }
        }
      }
      requests.clear();
    };
  }, []);

  const getRequest = useCallback((key: string): SettingRequest => {
    const current = requestsRef.current.get(key);
    if (current) return current;
    const request: SettingRequest = {
      version: 0,
      debounceTimer: null,
      savedTimer: null,
      inFlight: false,
      pending: null,
      pendingValue: null,
    };
    requestsRef.current.set(key, request);
    return request;
  }, []);

  const cancel = useCallback(
    (key: string) => {
      const request = getRequest(key);
      request.version += 1;
      if (request.debounceTimer !== null) window.clearTimeout(request.debounceTimer);
      if (request.savedTimer !== null) window.clearTimeout(request.savedTimer);
      request.debounceTimer = null;
      request.savedTimer = null;
      request.pending = null;
      request.pendingValue = null;
      if (mountedRef.current) {
        setStates((current) => ({
          ...current,
          [key]: { status: 'idle', error: null },
        }));
      }
    },
    [getRequest],
  );

  const save = useCallback(
    (key: string, value: string, options: SaveSettingOptions = {}) => {
      const request = getRequest(key);
      request.version += 1;
      const version = request.version;
      if (request.debounceTimer !== null) window.clearTimeout(request.debounceTimer);
      if (request.savedTimer !== null) window.clearTimeout(request.savedTimer);
      request.debounceTimer = null;
      request.savedTimer = null;
      request.pending = null;
      request.pendingValue = value;

      if (mountedRef.current) {
        setStates((current) => ({
          ...current,
          [key]: { status: 'saving', error: null },
        }));
      }

      const persistLatest = () => {
        request.debounceTimer = null;
        if (request.inFlight) {
          request.pending = persistLatest;
          return;
        }
        request.pending = null;
        request.pendingValue = null;
        request.inFlight = true;

        const settle = (succeeded: boolean, error?: unknown) => {
          request.inFlight = false;
          if (mountedRef.current && request.version === version) {
            if (succeeded) {
              setStates((current) => ({
                ...current,
                [key]: { status: 'saved', error: null },
              }));
              options.onSuccess?.();
              request.savedTimer = window.setTimeout(() => {
                if (!mountedRef.current || request.version !== version) return;
                request.savedTimer = null;
                setStates((current) => ({
                  ...current,
                  [key]: { status: 'idle', error: null },
                }));
              }, DEFAULT_SAVED_DURATION_MS);
            } else {
              const message =
                error instanceof Error && error.message.trim() ? error.message : SAVE_ERROR_MESSAGE;
              setStates((current) => ({
                ...current,
                [key]: { status: 'error', error: message },
              }));
            }
          }

          const pending = request.pending;
          request.pending = null;
          pending?.();
        };

        void Promise.resolve()
          .then(() => persistRef.current(key, value))
          .then(
            () => settle(true),
            (err: unknown) => settle(false, err),
          );
      };

      const delayMs = options.delayMs ?? DEFAULT_DEBOUNCE_MS;
      if (delayMs === 0) {
        persistLatest();
      } else {
        request.debounceTimer = window.setTimeout(persistLatest, delayMs);
      }
    },
    [getRequest],
  );

  return { states, save, cancel };
}
