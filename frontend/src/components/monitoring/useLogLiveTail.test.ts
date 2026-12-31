/**
 * Unit tests for useLogLiveTail SSE fetch + ReadableStream hook:
 * event parsing, 10Hz batching, 2,000-entry deduplicated cap, pause/resume/clear,
 * AbortController teardown, exponential reconnect backoff, and HTTP 403/503 surfacing.
 */
import { act, renderHook } from '@testing-library/react';
import { StrictMode } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { LogEntryDTO } from '../../api/monitoringLogs';
import { MAX_LIVE_TAIL_ENTRIES, useLogLiveTail } from './useLogLiveTail';

const encoder = new TextEncoder();

interface MockSSEStream {
  response: Response;
  push: (chunk: string) => void;
  close: () => void;
  error: (err: unknown) => void;
}

function createMockSSEStream(): MockSSEStream {
  let streamController: ReadableStreamDefaultController<Uint8Array> | null = null;
  const body = new ReadableStream<Uint8Array>({
    start(controller) {
      streamController = controller;
    },
  });
  return {
    response: new Response(body, {
      status: 200,
      headers: { 'Content-Type': 'text/event-stream' },
    }),
    push(chunk: string) {
      streamController?.enqueue(encoder.encode(chunk));
    },
    close() {
      streamController?.close();
    },
    error(err: unknown) {
      streamController?.error(err);
    },
  };
}

function makeEntry(index: number, overrides: Partial<LogEntryDTO> = {}): LogEntryDTO {
  return {
    timestamp: `2026-12-31T01:00:${String(index % 60).padStart(2, '0')}.${String(index).padStart(3, '0')}Z`,
    message: `log message ${index}`,
    source_type: 'syslog',
    severity: 'info',
    facility: 'daemon',
    topic: 'system',
    topics: ['system'],
    device_id: 'dev-1',
    hostname: 'core-rtr-1',
    vendor: 'mikrotik',
    stream_id: 'stream-1',
    ...overrides,
  };
}

function sseFrame(event: string, data: unknown): string {
  const encoded = typeof data === 'string' ? data : JSON.stringify(data);
  return `event: ${event}\ndata: ${encoded}\n\n`;
}

async function flushMicrotasks(): Promise<void> {
  await Promise.resolve();
  await Promise.resolve();
  await Promise.resolve();
}

describe('useLogLiveTail', () => {
  const fetchMock = vi.fn<typeof fetch>();

  beforeEach(() => {
    vi.useFakeTimers();
    fetchMock.mockReset();
    vi.stubGlobal('fetch', fetchMock);
  });

  afterEach(() => {
    vi.useRealTimers();
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
  });

  it('stays idle and does not fetch when disabled', () => {
    const { result } = renderHook(() => useLogLiveTail({ enabled: false, filter: {} }));

    expect(result.current.status).toBe('idle');
    expect(result.current.entries).toEqual([]);
    expect(result.current.maxEntries).toBe(MAX_LIVE_TAIL_ENTRIES);
    expect(fetchMock).not.toHaveBeenCalled();
  });

  it('parses connected, log, heartbeat, CRLF, split chunks, comments, and ignores malformed log JSON', async () => {
    const stream = createMockSSEStream();
    fetchMock.mockResolvedValueOnce(stream.response);

    const { result } = renderHook(() =>
      useLogLiveTail({
        enabled: true,
        filter: { source_type: 'all', topics: ['bgp'], exclude_regex: '  ' },
        refreshInterval: '2s',
      }),
    );

    await act(async () => {
      await flushMicrotasks();
    });

    const [url, init] = fetchMock.mock.calls[0];
    expect(String(url)).toContain('/api/v1/monitoring/logs/tail?');
    expect(String(url)).toContain('source_type=all');
    expect(String(url)).toContain('topics=bgp');
    expect(String(url)).not.toContain('exclude_regex');
    expect(String(url)).toContain('start_offset=30s');
    expect(String(url)).toContain('refresh_interval=2s');
    expect(init?.headers).toEqual({ Accept: 'text/event-stream' });

    const entry1 = makeEntry(1);
    const framePart = sseFrame('log', entry1);
    const splitAt = Math.floor(framePart.length / 2);

    await act(async () => {
      stream.push(': keepalive comment\r\n\r\nevent: connected\r\ndata: {"ok":true}\r\n\r\n');
      await flushMicrotasks();
    });
    expect(result.current.status).toBe('live');

    await act(async () => {
      stream.push(framePart.slice(0, splitAt));
      await flushMicrotasks();
      stream.push(framePart.slice(splitAt));
      stream.push(sseFrame('log', '{not-valid-json'));
      stream.push(sseFrame('heartbeat', '{}'));
      await flushMicrotasks();
      vi.advanceTimersByTime(100);
    });

    expect(result.current.status).toBe('live');
    expect(result.current.error).toBeNull();
    expect(result.current.entries).toEqual([entry1]);
  });

  it('batches log entries at 10Hz newest-first and deduplicates repeated entries', async () => {
    const stream = createMockSSEStream();
    fetchMock.mockResolvedValueOnce(stream.response);

    const { result } = renderHook(() => useLogLiveTail({ enabled: true, filter: {} }));

    const e1 = makeEntry(1);
    const e2 = makeEntry(2);

    await act(async () => {
      await flushMicrotasks();
      stream.push(sseFrame('log', e1) + sseFrame('log', e1) + sseFrame('log', e2));
      await flushMicrotasks();
    });

    // Not flushed before the 100ms 10Hz interval fires.
    expect(result.current.entries).toEqual([]);

    await act(async () => {
      vi.advanceTimersByTime(100);
    });

    expect(result.current.entries).toEqual([e2, e1]);
  });

  it('caps buffered entries at 2,000 and allows re-inserting evicted entries', async () => {
    const stream = createMockSSEStream();
    fetchMock.mockResolvedValueOnce(stream.response);

    const { result } = renderHook(() => useLogLiveTail({ enabled: true, filter: {} }));

    await act(async () => {
      await flushMicrotasks();
      const total = MAX_LIVE_TAIL_ENTRIES + 10;
      let chunk = '';
      for (let i = 0; i < total; i += 1) {
        chunk += sseFrame('log', makeEntry(i));
      }
      stream.push(chunk);
      await flushMicrotasks();
      vi.advanceTimersByTime(100);
    });

    expect(result.current.entries).toHaveLength(MAX_LIVE_TAIL_ENTRIES);
    // Newest entry (2009) is first; oldest retained entry is 10.
    expect(result.current.entries[0]?.message).toBe('log message 2009');
    expect(result.current.entries[MAX_LIVE_TAIL_ENTRIES - 1]?.message).toBe('log message 10');

    // Entry 0 was evicted from the dedup set, so re-sending it succeeds.
    await act(async () => {
      stream.push(sseFrame('log', makeEntry(0)));
      await flushMicrotasks();
      vi.advanceTimersByTime(100);
    });
    expect(result.current.entries).toHaveLength(MAX_LIVE_TAIL_ENTRIES);
    expect(result.current.entries[0]?.message).toBe('log message 0');
  });

  it('supports pause(), resume(), clear(), and aborts active stream cleanly', async () => {
    const stream1 = createMockSSEStream();
    const stream2 = createMockSSEStream();
    fetchMock.mockResolvedValueOnce(stream1.response).mockResolvedValueOnce(stream2.response);

    const { result } = renderHook(() => useLogLiveTail({ enabled: true, filter: {} }));

    await act(async () => {
      await flushMicrotasks();
      stream1.push(sseFrame('log', makeEntry(1)));
      await flushMicrotasks();
      vi.advanceTimersByTime(100);
    });
    const firstSignal = fetchMock.mock.calls[0][1]?.signal as AbortSignal;
    expect(firstSignal.aborted).toBe(false);
    expect(result.current.entries).toHaveLength(1);

    await act(async () => {
      result.current.pause();
    });
    expect(result.current.paused).toBe(true);
    expect(result.current.status).toBe('paused');
    expect(firstSignal.aborted).toBe(true);

    await act(async () => {
      result.current.clear();
    });
    expect(result.current.entries).toEqual([]);

    await act(async () => {
      result.current.resume();
      await flushMicrotasks();
    });
    expect(result.current.paused).toBe(false);
    expect(fetchMock).toHaveBeenCalledTimes(2);
    expect(String(fetchMock.mock.calls[1][0])).toContain('start_offset=5s');
  });

  it('aborts the active AbortController on disable and unmount, and resets buffer on filter change', async () => {
    const stream1 = createMockSSEStream();
    const stream2 = createMockSSEStream();
    const stream3 = createMockSSEStream();
    fetchMock
      .mockResolvedValueOnce(stream1.response)
      .mockResolvedValueOnce(stream2.response)
      .mockResolvedValueOnce(stream3.response);

    const { result, rerender, unmount } = renderHook(
      ({ enabled, filter }: { enabled: boolean; filter: { topics?: string[] } }) =>
        useLogLiveTail({ enabled, filter }),
      { initialProps: { enabled: true, filter: { topics: ['bgp'] } } },
    );

    await act(async () => {
      await flushMicrotasks();
      stream1.push(sseFrame('log', makeEntry(1)));
      await flushMicrotasks();
      vi.advanceTimersByTime(100);
    });
    const signal1 = fetchMock.mock.calls[0][1]?.signal as AbortSignal;
    expect(result.current.entries).toHaveLength(1);

    // Filter change aborts previous stream and clears entries.
    rerender({ enabled: true, filter: { topics: ['firewall'] } });
    await act(async () => {
      await flushMicrotasks();
    });
    expect(signal1.aborted).toBe(true);
    expect(result.current.entries).toEqual([]);
    expect(String(fetchMock.mock.calls[1][0])).toContain('topics=firewall');
    expect(String(fetchMock.mock.calls[1][0])).toContain('start_offset=30s');

    const signal2 = fetchMock.mock.calls[1][1]?.signal as AbortSignal;
    rerender({ enabled: false, filter: { topics: ['firewall'] } });
    expect(signal2.aborted).toBe(true);
    expect(result.current.status).toBe('idle');

    // Re-enable and verify unmount teardown aborts controller.
    rerender({ enabled: true, filter: { topics: ['firewall'] } });
    await act(async () => {
      await flushMicrotasks();
    });
    const signal3 = fetchMock.mock.calls[2][1]?.signal as AbortSignal;
    expect(signal3.aborted).toBe(false);
    unmount();
    expect(signal3.aborted).toBe(true);
  });

  it('reconnects with exponential backoff capped at 15s and resets backoff on live event', async () => {
    const streamConnected = createMockSSEStream();
    const streamAfterReset = createMockSSEStream();
    fetchMock
      .mockRejectedValueOnce(new Error('network drop 1'))
      .mockRejectedValueOnce(new Error('network drop 2'))
      .mockRejectedValueOnce(new Error('network drop 3'))
      .mockRejectedValueOnce(new Error('network drop 4'))
      .mockRejectedValueOnce(new Error('network drop 5'))
      .mockResolvedValueOnce(streamConnected.response)
      .mockResolvedValueOnce(streamAfterReset.response);

    const { result } = renderHook(() => useLogLiveTail({ enabled: true, filter: {} }));

    await act(async () => {
      await flushMicrotasks();
    });
    expect(result.current.status).toBe('reconnecting');
    expect(result.current.error).toBe('network drop 1');
    expect(fetchMock).toHaveBeenCalledTimes(1);

    // Delays: 1s, 2s, 4s, 8s, 15s (capped from 16s)
    for (const [attempt, delayMs] of [
      [2, 1000],
      [3, 2000],
      [4, 4000],
      [5, 8000],
      [6, 15000],
    ] as const) {
      await act(async () => {
        vi.advanceTimersByTime(delayMs - 1);
      });
      expect(fetchMock).toHaveBeenCalledTimes(attempt - 1);
      await act(async () => {
        vi.advanceTimersByTime(1);
        await flushMicrotasks();
      });
      expect(fetchMock).toHaveBeenCalledTimes(attempt);
    }

    // Connected resets backoff to 1s.
    await act(async () => {
      streamConnected.push(sseFrame('connected', {}));
      await flushMicrotasks();
      streamConnected.close();
      await flushMicrotasks();
    });
    expect(result.current.status).toBe('reconnecting');

    await act(async () => {
      vi.advanceTimersByTime(1000);
      await flushMicrotasks();
    });
    expect(fetchMock).toHaveBeenCalledTimes(7);
    expect(String(fetchMock.mock.calls[6][0])).toContain('start_offset=5s');
  });

  it('surfaces SSE error events including victorialogs_not_configured without retrying', async () => {
    const stream1 = createMockSSEStream();
    const stream2 = createMockSSEStream();
    fetchMock.mockResolvedValueOnce(stream1.response).mockResolvedValueOnce(stream2.response);

    const { result, rerender } = renderHook(
      ({ enabled, filter }: { enabled: boolean; filter: { topics?: string[] } }) =>
        useLogLiveTail({ enabled, filter }),
      { initialProps: { enabled: true, filter: { topics: ['a'] } } },
    );

    await act(async () => {
      await flushMicrotasks();
      stream1.push(
        sseFrame('error', { code: 'victorialogs_not_configured', message: 'VL missing' }),
      );
      await flushMicrotasks();
    });
    expect(result.current.status).toBe('error');
    expect(result.current.isNotConfigured).toBe(true);
    expect(result.current.error).toBe('VL missing');

    await act(async () => {
      vi.advanceTimersByTime(20000);
    });
    expect(fetchMock).toHaveBeenCalledTimes(1);

    // Toggle disabled -> enabled to clear prior isNotConfigured state before generic SSE error.
    rerender({ enabled: false, filter: { topics: ['b'] } });
    rerender({ enabled: true, filter: { topics: ['b'] } });
    await act(async () => {
      await flushMicrotasks();
      stream2.push(sseFrame('error', 'stream limit reached'));
      await flushMicrotasks();
    });
    expect(result.current.status).toBe('error');
    expect(result.current.isNotConfigured).toBe(false);
    expect(result.current.error).toBe('stream limit reached');
  });

  it('surfaces HTTP 403 and 503 victorialogs_not_configured without retrying, while retrying generic 503', async () => {
    const streamRetry = createMockSSEStream();
    fetchMock
      .mockResolvedValueOnce(
        new Response(JSON.stringify({ error: 'logs:read required' }), {
          status: 403,
          headers: { 'Content-Type': 'application/json' },
        }),
      )
      .mockResolvedValueOnce(
        new Response(
          JSON.stringify({ code: 'victorialogs_not_configured', error: 'VL not configured' }),
          {
            status: 503,
            headers: { 'Content-Type': 'application/json' },
          },
        ),
      )
      .mockResolvedValueOnce(
        new Response(JSON.stringify({ error: 'temporary outage' }), {
          status: 503,
          headers: { 'Content-Type': 'application/json' },
        }),
      )
      .mockResolvedValueOnce(streamRetry.response);

    const { result, rerender } = renderHook(
      ({ filter }: { filter: { topics?: string[] } }) => useLogLiveTail({ enabled: true, filter }),
      { initialProps: { filter: { topics: ['case1'] } } },
    );

    // 403: non-retryable
    await act(async () => {
      await flushMicrotasks();
    });
    expect(result.current.status).toBe('error');
    expect(result.current.isNotConfigured).toBe(false);
    expect(result.current.error).toContain('403');
    await act(async () => {
      vi.advanceTimersByTime(20000);
    });
    expect(fetchMock).toHaveBeenCalledTimes(1);

    // 503 victorialogs_not_configured: non-retryable + isNotConfigured
    rerender({ filter: { topics: ['case2'] } });
    await act(async () => {
      await flushMicrotasks();
    });
    expect(result.current.status).toBe('error');
    expect(result.current.isNotConfigured).toBe(true);
    expect(result.current.error).toBe('VL not configured');
    await act(async () => {
      vi.advanceTimersByTime(20000);
    });
    expect(fetchMock).toHaveBeenCalledTimes(2);

    // Generic 503: retryable
    rerender({ filter: { topics: ['case3'] } });
    await act(async () => {
      await flushMicrotasks();
    });
    expect(result.current.status).toBe('reconnecting');
    await act(async () => {
      vi.advanceTimersByTime(1000);
      await flushMicrotasks();
    });
    expect(fetchMock).toHaveBeenCalledTimes(4);
  });

  it('preserves newest-first batch order under React.StrictMode double-invocation', async () => {
    fetchMock.mockImplementation(async () => createMockSSEStream().response);
    const stream = createMockSSEStream();
    fetchMock
      .mockResolvedValueOnce(createMockSSEStream().response)
      .mockResolvedValueOnce(stream.response);

    const { result } = renderHook(() => useLogLiveTail({ enabled: true, filter: {} }), {
      wrapper: StrictMode,
    });

    const e1 = makeEntry(1);
    const e2 = makeEntry(2);
    const e3 = makeEntry(3);

    await act(async () => {
      await flushMicrotasks();
      stream.push(sseFrame('log', e1) + sseFrame('log', e2) + sseFrame('log', e3));
      await flushMicrotasks();
      vi.advanceTimersByTime(100);
    });

    expect(result.current.entries).toEqual([e3, e2, e1]);
  });

  it('resets stale isNotConfigured/error on filter change and clears buffer when disabled', async () => {
    const stream2 = createMockSSEStream();
    fetchMock
      .mockResolvedValueOnce(
        new Response(
          JSON.stringify({ code: 'victorialogs_not_configured', error: 'VL not configured' }),
          {
            status: 503,
            headers: { 'Content-Type': 'application/json' },
          },
        ),
      )
      .mockResolvedValueOnce(stream2.response);

    const { result, rerender } = renderHook(
      ({ enabled, filter }: { enabled: boolean; filter: { topics?: string[] } }) =>
        useLogLiveTail({ enabled, filter }),
      { initialProps: { enabled: true, filter: { topics: ['a'] } } },
    );

    await act(async () => {
      await flushMicrotasks();
    });
    expect(result.current.isNotConfigured).toBe(true);
    expect(result.current.error).toBe('VL not configured');

    // Filter change clears stale isNotConfigured and error without disable/enable cycle.
    rerender({ enabled: true, filter: { topics: ['b'] } });
    await act(async () => {
      await flushMicrotasks();
      stream2.push(sseFrame('log', makeEntry(10)));
      await flushMicrotasks();
      vi.advanceTimersByTime(100);
    });
    expect(result.current.isNotConfigured).toBe(false);
    expect(result.current.error).toBeNull();
    expect(result.current.status).toBe('live');
    expect(result.current.entries).toHaveLength(1);

    // Stopping Live Tail clears buffered entries and dedup keys.
    rerender({ enabled: false, filter: { topics: ['b'] } });
    expect(result.current.entries).toEqual([]);
    expect(result.current.status).toBe('idle');
  });

  it('aborts stream and reconnects with backoff on SSE tail_stream_error', async () => {
    const stream1 = createMockSSEStream();
    const stream2 = createMockSSEStream();
    fetchMock.mockResolvedValueOnce(stream1.response).mockResolvedValueOnce(stream2.response);

    const { result } = renderHook(() => useLogLiveTail({ enabled: true, filter: {} }));

    await act(async () => {
      await flushMicrotasks();
    });
    const signal1 = fetchMock.mock.calls[0][1]?.signal as AbortSignal;
    expect(signal1.aborted).toBe(false);

    await act(async () => {
      stream1.push(sseFrame('error', { code: 'tail_stream_error', message: 'upstream restarted' }));
      await flushMicrotasks();
    });
    expect(signal1.aborted).toBe(true);
    expect(result.current.status).toBe('reconnecting');
    expect(result.current.error).toBe('upstream restarted');

    await act(async () => {
      vi.advanceTimersByTime(1000);
      await flushMicrotasks();
      stream2.push(sseFrame('heartbeat', '{}'));
      await flushMicrotasks();
    });
    expect(fetchMock).toHaveBeenCalledTimes(2);
    expect(result.current.status).toBe('live');
    expect(result.current.error).toBeNull();
  });
});
