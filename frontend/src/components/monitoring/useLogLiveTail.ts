/**
 * Consumes GET /api/v1/monitoring/logs/tail via fetch + ReadableStream SSE parsing.
 * Provides AbortController cleanup, exponential backoff reconnect, pause/resume,
 * 10Hz batch flushing, and a 2,000-entry deduplicated ring buffer.
 */
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { ApiHttpError, ValidationError } from '../../api/errors';
import {
  buildLogTailUrl,
  isVictoriaLogsNotConfiguredPayload,
  type LogEntryDTO,
  type LogQueryFilter,
  serializeLogFilter,
  VictoriaLogsNotConfiguredError,
} from '../../api/monitoringLogs';
import { throwMappedResponseError } from '../../api/transport';

export type LiveTailStatus = 'idle' | 'connecting' | 'live' | 'paused' | 'reconnecting' | 'error';

export const MAX_LIVE_TAIL_ENTRIES = 2000;
const FLUSH_INTERVAL_MS = 100;
const INITIAL_BACKOFF_MS = 1000;
const MAX_BACKOFF_MS = 15000;

export interface UseLogLiveTailOptions {
  enabled: boolean;
  filter: LogQueryFilter;
  refreshInterval?: string;
}

export interface UseLogLiveTailResult {
  entries: LogEntryDTO[];
  status: LiveTailStatus;
  error: string | null;
  isNotConfigured: boolean;
  paused: boolean;
  pause: () => void;
  resume: () => void;
  clear: () => void;
  maxEntries: number;
}

function logEntryDedupKey(entry: LogEntryDTO): string {
  return `${entry.timestamp}|${entry.stream_id ?? ''}|${entry.device_id ?? entry.source_ip ?? ''}|${entry.message}`;
}

interface ParsedSSEEvent {
  event: string;
  data: string;
}

function parseSSEFrames(buffer: string): { events: ParsedSSEEvent[]; remainder: string } {
  const normalized = buffer.replace(/\r\n/g, '\n');
  const blocks = normalized.split('\n\n');
  const remainder = blocks.pop() ?? '';
  const events: ParsedSSEEvent[] = [];

  for (const block of blocks) {
    if (!block.trim()) {
      continue;
    }
    let eventName = 'message';
    const dataLines: string[] = [];
    for (const line of block.split('\n')) {
      if (line.startsWith(':')) {
        continue;
      }
      if (line.startsWith('event:')) {
        eventName = line.slice('event:'.length).trim() || 'message';
      } else if (line.startsWith('data:')) {
        dataLines.push(line.slice('data:'.length).trimStart());
      }
    }
    if (dataLines.length > 0 || eventName !== 'message') {
      events.push({ event: eventName, data: dataLines.join('\n') });
    }
  }

  return { events, remainder };
}

function isNonRetryableError(err: unknown): boolean {
  if (err instanceof VictoriaLogsNotConfiguredError || err instanceof ValidationError) {
    return true;
  }
  if (err instanceof ApiHttpError) {
    return (
      err.status === 400 ||
      err.status === 401 ||
      err.status === 403 ||
      err.status === 404 ||
      err.status === 429
    );
  }
  return false;
}

/** Streams live log entries over SSE with 10Hz batching and a 2,000-entry capped buffer. */
export function useLogLiveTail({
  enabled,
  filter,
  refreshInterval = '1s',
}: UseLogLiveTailOptions): UseLogLiveTailResult {
  const [entries, setEntries] = useState<LogEntryDTO[]>([]);
  const [status, setStatus] = useState<LiveTailStatus>('idle');
  const [error, setError] = useState<string | null>(null);
  const [isNotConfigured, setIsNotConfigured] = useState(false);
  const [paused, setPaused] = useState(false);
  const [connectNonce, setConnectNonce] = useState(0);

  const pendingQueueRef = useRef<LogEntryDTO[]>([]);
  const seenKeysRef = useRef<Set<string>>(new Set());
  const startOffsetRef = useRef<string>('30s');
  const serializedFilter = useMemo(() => JSON.stringify(serializeLogFilter(filter)), [filter]);
  const prevFilterRef = useRef(serializedFilter);

  const resetBuffer = useCallback(() => {
    pendingQueueRef.current = [];
    seenKeysRef.current.clear();
    setEntries([]);
  }, []);

  const clear = useCallback(() => {
    resetBuffer();
  }, [resetBuffer]);

  const pause = useCallback(() => {
    setPaused(true);
    setStatus('paused');
  }, []);

  const resume = useCallback(() => {
    startOffsetRef.current = '5s';
    setError(null);
    setIsNotConfigured(false);
    setPaused(false);
    setConnectNonce((n) => n + 1);
  }, []);

  // Reset buffer and prior error/config state when active filters change.
  useEffect(() => {
    if (prevFilterRef.current !== serializedFilter) {
      prevFilterRef.current = serializedFilter;
      startOffsetRef.current = '30s';
      setError(null);
      setIsNotConfigured(false);
      resetBuffer();
    }
  }, [resetBuffer, serializedFilter]);

  // 10Hz batch flush from ref queue into React state with 2,000-entry cap.
  useEffect(() => {
    if (!enabled) {
      return;
    }
    const timer = window.setInterval(() => {
      if (pendingQueueRef.current.length === 0) {
        return;
      }
      const batch = pendingQueueRef.current;
      pendingQueueRef.current = [];
      // Reverse outside the state updater so React StrictMode double-invocation cannot flip order.
      const newestFirst = [...batch].reverse();
      setEntries((prev) => {
        // Newest entries first for NOC tailing ergonomics.
        const merged = [...newestFirst, ...prev];
        if (merged.length <= MAX_LIVE_TAIL_ENTRIES) {
          return merged;
        }
        const trimmed = merged.slice(0, MAX_LIVE_TAIL_ENTRIES);
        const evicted = merged.slice(MAX_LIVE_TAIL_ENTRIES);
        for (const item of evicted) {
          seenKeysRef.current.delete(logEntryDedupKey(item));
        }
        return trimmed;
      });
    }, FLUSH_INTERVAL_MS);

    return () => {
      window.clearInterval(timer);
    };
  }, [enabled]);

  useEffect(() => {
    if (!enabled) {
      setPaused(false);
      setStatus('idle');
      setError(null);
      setIsNotConfigured(false);
      startOffsetRef.current = '30s';
      resetBuffer();
      return;
    }
    if (paused) {
      setStatus('paused');
      return;
    }

    let cancelled = false;
    let activeController: AbortController | null = null;
    let reconnectTimer: number | null = null;
    let backoffMs = INITIAL_BACKOFF_MS;
    const parsedFilter = JSON.parse(serializedFilter) as LogQueryFilter;

    setError(null);
    setIsNotConfigured(false);

    const scheduleReconnect = (reason: string) => {
      if (cancelled) {
        return;
      }
      setStatus('reconnecting');
      setError(reason);
      const delay = backoffMs;
      backoffMs = Math.min(backoffMs * 2, MAX_BACKOFF_MS);
      startOffsetRef.current = '5s';
      reconnectTimer = window.setTimeout(() => {
        reconnectTimer = null;
        void connect();
      }, delay);
    };

    const connect = async () => {
      if (cancelled) {
        return;
      }
      activeController?.abort();
      const controller = new AbortController();
      activeController = controller;

      setStatus((curr) => (curr === 'reconnecting' ? 'reconnecting' : 'connecting'));
      const url = buildLogTailUrl({
        ...parsedFilter,
        start_offset: startOffsetRef.current,
        refresh_interval: refreshInterval,
      });

      try {
        const response = await fetch(url, {
          method: 'GET',
          headers: { Accept: 'text/event-stream' },
          signal: controller.signal,
        });

        if (!response.ok) {
          const payload = (await response.json().catch(() => null)) as unknown;
          throwMappedResponseError(url, response, payload, {
            mapStatusError: ({ status: httpStatus, errorMessage, payload: raw }) => {
              if (httpStatus === 503 && isVictoriaLogsNotConfiguredPayload(raw)) {
                return new VictoriaLogsNotConfiguredError(url, errorMessage);
              }
              return undefined;
            },
          });
        }

        const reader = response.body?.getReader();
        if (!reader) {
          throw new Error('Streaming response body is unavailable');
        }

        const decoder = new TextDecoder();
        let buffer = '';
        let stopStream = false;

        while (!cancelled && !stopStream) {
          const { done, value } = await reader.read();
          if (done) {
            break;
          }
          buffer += decoder.decode(value, { stream: true });
          const parsed = parseSSEFrames(buffer);
          buffer = parsed.remainder;

          for (const frame of parsed.events) {
            if (frame.event === 'connected') {
              backoffMs = INITIAL_BACKOFF_MS;
              setError(null);
              setIsNotConfigured(false);
              setStatus('live');
            } else if (frame.event === 'heartbeat') {
              backoffMs = INITIAL_BACKOFF_MS;
              setError(null);
              setIsNotConfigured(false);
              setStatus('live');
            } else if (frame.event === 'log') {
              backoffMs = INITIAL_BACKOFF_MS;
              setError(null);
              setIsNotConfigured(false);
              setStatus('live');
              try {
                const entry = JSON.parse(frame.data) as LogEntryDTO;
                const key = logEntryDedupKey(entry);
                if (!seenKeysRef.current.has(key)) {
                  seenKeysRef.current.add(key);
                  pendingQueueRef.current.push(entry);
                }
              } catch {
                // Ignore malformed individual SSE log payloads without tearing down the stream.
              }
            } else if (frame.event === 'error') {
              let errMessage = 'Live tail stream error';
              let errCode = '';
              try {
                const payload = JSON.parse(frame.data) as { code?: string; message?: string };
                if (payload.message) errMessage = payload.message;
                if (payload.code) errCode = payload.code;
              } catch {
                if (frame.data) errMessage = frame.data;
              }
              stopStream = true;
              void reader.cancel().catch(() => {});
              controller.abort();
              if (errCode === 'victorialogs_not_configured') {
                setIsNotConfigured(true);
                setError(errMessage);
                setStatus('error');
                break;
              }
              if (errCode === 'tail_stream_error') {
                scheduleReconnect(errMessage);
                break;
              }
              setError(errMessage);
              setStatus('error');
              break;
            }
          }
        }

        if (!cancelled && !stopStream) {
          scheduleReconnect('Live tail stream closed. Reconnecting...');
        }
      } catch (err) {
        if (cancelled || controller.signal.aborted) {
          return;
        }
        if (err instanceof VictoriaLogsNotConfiguredError) {
          setIsNotConfigured(true);
          setError(err.message);
          setStatus('error');
          return;
        }
        if (isNonRetryableError(err)) {
          setError(err instanceof Error ? err.message : 'Live tail request rejected');
          setStatus('error');
          return;
        }
        scheduleReconnect(err instanceof Error ? err.message : 'Live tail connection lost');
      }
    };

    void connect();

    return () => {
      cancelled = true;
      activeController?.abort();
      if (reconnectTimer !== null) {
        window.clearTimeout(reconnectTimer);
      }
    };
  }, [connectNonce, enabled, paused, refreshInterval, resetBuffer, serializedFilter]);

  return {
    entries,
    status,
    error,
    isNotConfigured,
    paused,
    pause,
    resume,
    clear,
    maxEntries: MAX_LIVE_TAIL_ENTRIES,
  };
}
