/**
 * @vitest-environment jsdom
 * Exercises use positions hook lifecycle behavior so refactors preserve the documented contract.
 */
import { act, renderHook } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import {
  exportCanvasDiagnostics,
  resetCanvasDiagnostics,
} from '../components/canvas/canvasDiagnostics';
import { flushAllPendingPositions, usePositions } from './usePositions';

describe('usePositions diagnostics', () => {
  beforeEach(() => {
    vi.useFakeTimers();
    vi.setSystemTime(new Date('2026-04-30T12:00:00Z'));
    resetCanvasDiagnostics();
    vi.stubGlobal('fetch', vi.fn());
  });

  afterEach(() => {
    vi.useRealTimers();
    vi.restoreAllMocks();
  });

  it('records queued and successful debounced saves', async () => {
    vi.mocked(fetch).mockResolvedValue({
      ok: true,
      json: vi.fn().mockResolvedValue({}),
    } as unknown as Response);
    const { result } = renderHook(() => usePositions(null));

    await act(async () => {
      await result.current.savePositions([{ device_id: 'dev-1', x: 10, y: 20, pinned: true }]);
    });

    expect(exportCanvasDiagnostics().diagnostics.positions).toMatchObject({
      pendingSaveCount: 1,
      lastSaveStatus: 'pending',
    });

    await act(async () => {
      await vi.advanceTimersByTimeAsync(1000);
    });

    expect(exportCanvasDiagnostics().diagnostics.positions).toMatchObject({
      pendingSaveCount: 0,
      lastSaveStatus: 'success',
    });
    expect(exportCanvasDiagnostics().events.map((event) => event.event)).toEqual(
      expect.arrayContaining(['positions.save.queued', 'positions.save.succeeded']),
    );
  });

  it('sends the CSRF cookie value when saving positions', async () => {
    Object.defineProperty(document, 'cookie', {
      configurable: true,
      value: 'theme=dark; theia_csrf=position-csrf-token',
    });
    vi.mocked(fetch).mockResolvedValue({
      ok: true,
      json: vi.fn().mockResolvedValue({}),
    } as unknown as Response);
    const { result } = renderHook(() => usePositions(null));

    await act(async () => {
      await result.current.savePositions([{ device_id: 'dev-1', x: 10, y: 20, pinned: true }]);
      await vi.advanceTimersByTimeAsync(1000);
    });

    expect(fetch).toHaveBeenCalledWith(
      '/api/v1/positions',
      expect.objectContaining({
        method: 'PUT',
        headers: expect.objectContaining({ 'X-CSRF-Token': 'position-csrf-token' }),
      }),
    );
  });

  it('records failed position saves without throwing from the debounced flush', async () => {
    vi.mocked(fetch).mockResolvedValue({
      ok: false,
      status: 500,
      statusText: 'server error',
      json: vi.fn().mockResolvedValue({ error: 'database unavailable' }),
    } as unknown as Response);
    const consoleError = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const { result } = renderHook(() => usePositions(null));

    await act(async () => {
      await result.current.savePositions([{ device_id: 'dev-1', x: 10, y: 20, pinned: true }]);
      await vi.advanceTimersByTimeAsync(1000);
    });

    expect(consoleError).toHaveBeenCalled();
    expect(exportCanvasDiagnostics().diagnostics.positions).toMatchObject({
      pendingSaveCount: 0,
      lastSaveStatus: 'error',
      lastSaveError: expect.stringContaining('database unavailable'),
    });
    expect(exportCanvasDiagnostics().events.map((event) => event.event)).toContain(
      'positions.save.failed',
    );
  });

  it('immediately persists the final payload and cancels an older debounced save', async () => {
    const immediateSave = createDeferred<Response>();
    vi.mocked(fetch).mockReturnValue(immediateSave.promise);
    const { result } = renderHook(() => usePositions('map-1'));

    await act(async () => {
      await result.current.savePositions([
        { device_id: 'old-device', x: 10, y: 20, pinned: false },
      ]);
    });

    let savePromise!: Promise<void>;
    await act(async () => {
      savePromise = result.current.savePositionsImmediately([
        { device_id: 'imported-device', x: 300, y: 400, pinned: false },
      ]);
      await Promise.resolve();
    });

    expect(fetch).toHaveBeenCalledTimes(1);
    expect(fetch).toHaveBeenCalledWith(
      '/api/v1/canvas/maps/map-1/positions',
      expect.objectContaining({
        method: 'PUT',
        body: JSON.stringify({
          positions: [{ device_id: 'imported-device', x: 300, y: 400, pinned: false }],
        }),
      }),
    );

    await act(async () => {
      immediateSave.resolve(jsonResponse({ data: [] }));
      await savePromise;
      await vi.runOnlyPendingTimersAsync();
    });

    expect(fetch).toHaveBeenCalledTimes(1);
    expect(result.current.positions).toEqual(
      new Map([['imported-device', { x: 300, y: 400, pinned: false }]]),
    );
  });

  it('discards a queued save while an authoritative position operation owns the endpoint', async () => {
    vi.mocked(fetch).mockResolvedValue({
      ok: true,
      json: vi.fn().mockResolvedValue({}),
    } as unknown as Response);
    const authoritativeOperation = createDeferred<void>();
    const { result } = renderHook(() => usePositions('map-1'));

    await act(async () => {
      await result.current.savePositions([
        { device_id: 'stale-device', x: 10, y: 20, pinned: false },
      ]);
    });

    let fencePromise!: Promise<void>;
    await act(async () => {
      fencePromise = result.current.withPositionSaveFence(() => authoritativeOperation.promise);
      await Promise.resolve();
    });

    await act(async () => {
      await vi.advanceTimersByTimeAsync(1000);
    });
    expect(fetch).not.toHaveBeenCalled();

    await act(async () => {
      authoritativeOperation.resolve();
      await fencePromise;
      await vi.runOnlyPendingTimersAsync();
    });
    expect(fetch).not.toHaveBeenCalled();

    await act(async () => {
      await result.current.savePositions([
        { device_id: 'fresh-device', x: 300, y: 400, pinned: false },
      ]);
      await vi.advanceTimersByTimeAsync(1000);
    });
    expect(fetch).toHaveBeenCalledTimes(1);
  });

  it('waits for an in-flight save before starting an authoritative position operation', async () => {
    const inFlightSave = createDeferred<Response>();
    vi.mocked(fetch).mockReturnValue(inFlightSave.promise);
    const { result } = renderHook(() => usePositions('map-1'));

    await act(async () => {
      await result.current.savePositions([
        { device_id: 'older-device', x: 10, y: 20, pinned: false },
      ]);
      await vi.advanceTimersByTimeAsync(1000);
    });
    expect(fetch).toHaveBeenCalledTimes(1);

    const operation = vi.fn().mockResolvedValue(undefined);
    let fencePromise!: Promise<void>;
    await act(async () => {
      fencePromise = result.current.withPositionSaveFence(operation);
      await Promise.resolve();
    });
    expect(operation).not.toHaveBeenCalled();

    await act(async () => {
      inFlightSave.resolve({
        ok: true,
        json: vi.fn().mockResolvedValue({}),
      } as unknown as Response);
      await fencePromise;
    });
    expect(operation).toHaveBeenCalledOnce();
  });

  it('suppresses position writes started inside an authoritative position operation', async () => {
    vi.mocked(fetch).mockResolvedValue({
      ok: true,
      json: vi.fn().mockResolvedValue({}),
    } as unknown as Response);
    const { result } = renderHook(() => usePositions('map-1'));

    let immediateSaveRemainedCurrent = true;
    await act(async () => {
      await result.current.withPositionSaveFence(async () => {
        await result.current.savePositions([
          { device_id: 'stale-debounced', x: 10, y: 20, pinned: false },
        ]);
        immediateSaveRemainedCurrent = await result.current.savePositionsImmediately([
          { device_id: 'stale-immediate', x: 30, y: 40, pinned: false },
        ]);
      });
      await vi.runOnlyPendingTimersAsync();
    });

    expect(immediateSaveRemainedCurrent).toBe(false);
    expect(fetch).not.toHaveBeenCalled();
  });

  it('allows position saves for a new map while the previous map remains fenced', async () => {
    vi.mocked(fetch).mockResolvedValue(jsonResponse({ data: [] }));
    const authoritativeOperation = createDeferred<void>();
    const { result, rerender } = renderHook(({ mapId }: { mapId: string }) => usePositions(mapId), {
      initialProps: { mapId: 'map-1' },
    });

    let fencePromise!: Promise<void>;
    await act(async () => {
      fencePromise = result.current.withPositionSaveFence(() => authoritativeOperation.promise);
      await Promise.resolve();
    });

    await act(async () => {
      rerender({ mapId: 'map-2' });
    });
    await act(async () => {
      await result.current.savePositions([
        { device_id: 'map-2-device', x: 300, y: 400, pinned: false },
      ]);
      await vi.advanceTimersByTimeAsync(1000);
    });

    expect(fetch).toHaveBeenCalledWith(
      '/api/v1/canvas/maps/map-2/positions',
      expect.objectContaining({ method: 'PUT' }),
    );

    await act(async () => {
      authoritativeOperation.resolve();
      await fencePromise;
    });
  });

  it('keeps an endpoint fenced until its outermost authoritative operation finishes', async () => {
    vi.mocked(fetch).mockResolvedValue(jsonResponse({ data: [] }));
    const { result } = renderHook(() => usePositions('map-1'));

    await act(async () => {
      await result.current.withPositionSaveFence(async () => {
        await result.current.withPositionSaveFence(async () => undefined);
        await result.current.savePositions([
          { device_id: 'still-fenced', x: 300, y: 400, pinned: false },
        ]);
      });
      await vi.runOnlyPendingTimersAsync();
    });

    expect(fetch).not.toHaveBeenCalled();

    await act(async () => {
      await result.current.savePositions([
        { device_id: 'after-fence', x: 500, y: 600, pinned: false },
      ]);
      await vi.advanceTimersByTimeAsync(1000);
    });
    expect(fetch).toHaveBeenCalledTimes(1);
  });

  it('reports an immediate save as stale when a newer manual save supersedes it', async () => {
    const immediateSave = createDeferred<Response>();
    vi.mocked(fetch)
      .mockReturnValueOnce(immediateSave.promise)
      .mockResolvedValueOnce(jsonResponse({ data: [] }));
    const { result } = renderHook(() => usePositions('map-1'));

    let immediateSavePromise!: Promise<boolean>;
    await act(async () => {
      immediateSavePromise = result.current.savePositionsImmediately([
        { device_id: 'imported-device', x: 300, y: 400, pinned: false },
      ]);
      await Promise.resolve();
    });
    await act(async () => {
      await result.current.savePositions([
        { device_id: 'manual-device', x: 75, y: 125, pinned: true },
      ]);
    });

    let saveRemainsCurrent: boolean | undefined;
    await act(async () => {
      immediateSave.resolve(jsonResponse({ data: [] }));
      saveRemainsCurrent = await immediateSavePromise;
    });

    expect(saveRemainsCurrent).toBe(false);
    expect(result.current.positions).toEqual(
      new Map([['manual-device', { x: 75, y: 125, pinned: true }]]),
    );

    await act(async () => {
      await vi.advanceTimersByTimeAsync(1000);
    });
    expect(fetch).toHaveBeenCalledTimes(2);
  });

  it('serializes an immediate save after an older in-flight debounced save', async () => {
    const olderSave = createDeferred<Response>();
    const immediateSave = createDeferred<Response>();
    vi.mocked(fetch)
      .mockReturnValueOnce(olderSave.promise)
      .mockReturnValueOnce(immediateSave.promise);
    const { result } = renderHook(() => usePositions('map-1'));

    await act(async () => {
      await result.current.savePositions([
        { device_id: 'manual-device', x: 75, y: 125, pinned: true },
      ]);
      await vi.advanceTimersByTimeAsync(1000);
    });
    expect(fetch).toHaveBeenCalledTimes(1);

    let immediateSavePromise!: Promise<boolean>;
    await act(async () => {
      immediateSavePromise = result.current.savePositionsImmediately([
        { device_id: 'imported-device', x: 300, y: 400, pinned: false },
      ]);
      await Promise.resolve();
    });
    expect(fetch).toHaveBeenCalledTimes(1);

    await act(async () => {
      olderSave.resolve(jsonResponse({ data: [] }));
      await olderSave.promise;
      await flushMicrotasks();
    });
    expect(fetch).toHaveBeenCalledTimes(2);

    let saveRemainsCurrent: boolean | undefined;
    await act(async () => {
      immediateSave.resolve(jsonResponse({ data: [] }));
      saveRemainsCurrent = await immediateSavePromise;
    });

    expect(saveRemainsCurrent).toBe(true);
    expect(result.current.positions).toEqual(
      new Map([['imported-device', { x: 300, y: 400, pinned: false }]]),
    );
  });

  it('rejects an immediate save failure and keeps error diagnostics retryable', async () => {
    vi.mocked(fetch).mockResolvedValue(
      errorResponse(503, 'service unavailable', { error: 'position store unavailable' }),
    );
    vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const { result } = renderHook(() => usePositions('map-1'));

    let caught: unknown;
    await act(async () => {
      try {
        await result.current.savePositionsImmediately([
          { device_id: 'imported-device', x: 300, y: 400, pinned: false },
        ]);
      } catch (error) {
        caught = error;
      }
    });

    expect(caught).toBeInstanceOf(Error);
    expect((caught as Error).message).toContain('position store unavailable');
    expect(result.current.positions).toEqual(new Map());
    expect(exportCanvasDiagnostics().diagnostics.positions).toMatchObject({
      pendingSaveCount: 0,
      lastSaveStatus: 'error',
      lastSaveError: expect.stringContaining('position store unavailable'),
    });
  });

  it('restores a queued debounced save when an immediate save fails', async () => {
    vi.mocked(fetch)
      .mockResolvedValueOnce(
        errorResponse(503, 'service unavailable', { error: 'position store unavailable' }),
      )
      .mockResolvedValueOnce(jsonResponse({ data: [] }));
    vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const { result } = renderHook(() => usePositions('map-1'));
    const queuedPositions = [{ device_id: 'manual-device', x: 75, y: 125, pinned: true }];

    await act(async () => {
      await result.current.savePositions(queuedPositions);
    });
    await act(async () => {
      await expect(
        result.current.savePositionsImmediately([
          { device_id: 'imported-device', x: 300, y: 400, pinned: false },
        ]),
      ).rejects.toThrow('position store unavailable');
    });

    expect(fetch).toHaveBeenCalledTimes(1);
    await act(async () => {
      await vi.advanceTimersByTimeAsync(1000);
    });

    expect(fetch).toHaveBeenCalledTimes(2);
    expect(fetch).toHaveBeenLastCalledWith(
      '/api/v1/canvas/maps/map-1/positions',
      expect.objectContaining({
        method: 'PUT',
        body: JSON.stringify({ positions: queuedPositions }),
      }),
    );
    expect(result.current.positions).toEqual(
      new Map([['manual-device', { x: 75, y: 125, pinned: true }]]),
    );
  });

  it('does not resurrect a superseded displaced save for a previous endpoint after a map switch', async () => {
    const immediateSave = createDeferred<Response>();
    vi.mocked(fetch).mockReturnValueOnce(immediateSave.promise);
    vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const { result, rerender } = renderHook(({ mapId }) => usePositions(mapId), {
      initialProps: { mapId: 'map-a' as string | null },
    });
    const queuedPositions = [{ device_id: 'manual-device', x: 75, y: 125, pinned: true }];

    await act(async () => {
      await result.current.savePositions(queuedPositions);
    });
    let immediateSavePromise!: Promise<boolean>;
    await act(async () => {
      immediateSavePromise = result.current.savePositionsImmediately([
        { device_id: 'imported-device', x: 300, y: 400, pinned: false },
      ]);
      await Promise.resolve();
    });
    rerender({ mapId: 'map-b' });

    await act(async () => {
      immediateSave.resolve(
        errorResponse(503, 'service unavailable', { error: 'position store unavailable' }),
      );
      await expect(immediateSavePromise).rejects.toThrow('position store unavailable');
      await flushMicrotasks();
    });

    expect(fetch).toHaveBeenCalledTimes(1);
  });

  it('uses the default positions endpoint when mapId is null', async () => {
    vi.mocked(fetch).mockResolvedValue(jsonResponse({ data: [] }));
    const { result } = renderHook(() => usePositions(null));

    await act(async () => {
      await result.current.fetchPositions();
    });

    expect(fetch).toHaveBeenCalledWith('/api/v1/positions', expect.any(Object));
  });

  it('uses the map positions endpoint when mapId is set', async () => {
    vi.mocked(fetch).mockResolvedValue(jsonResponse({ data: [] }));
    const { result } = renderHook(() => usePositions('map-1'));

    await act(async () => {
      await result.current.fetchPositions();
    });

    expect(fetch).toHaveBeenCalledWith('/api/v1/canvas/maps/map-1/positions', expect.any(Object));
  });

  it('encodes map IDs in positions endpoints', async () => {
    vi.mocked(fetch).mockResolvedValue(jsonResponse({ data: [] }));
    const { result } = renderHook(() => usePositions('floor 1/a'));

    await act(async () => {
      await result.current.fetchPositions();
    });

    expect(fetch).toHaveBeenCalledWith(
      '/api/v1/canvas/maps/floor%201%2Fa/positions',
      expect.any(Object),
    );
  });

  it('ignores stale fetch results after mapId changes', async () => {
    const mapAFetch = createDeferred<Response>();
    const mapBFetch = createDeferred<Response>();
    vi.mocked(fetch).mockReturnValueOnce(mapAFetch.promise).mockReturnValueOnce(mapBFetch.promise);
    const { result, rerender } = renderHook(({ mapId }) => usePositions(mapId), {
      initialProps: { mapId: 'map-a' as string | null },
    });

    let staleFetchResult: Map<string, unknown> | undefined;
    await act(async () => {
      const fetchPromise = result.current.fetchPositions();
      void fetchPromise.then((positions) => {
        staleFetchResult = positions;
      });
    });

    rerender({ mapId: 'map-b' });

    await act(async () => {
      mapAFetch.resolve(
        jsonResponse({
          data: [{ device_id: 'device-a', x: 1, y: 2, pinned: true }],
        }),
      );
      await mapAFetch.promise;
      await flushMicrotasks();
    });

    expect(staleFetchResult).toEqual(new Map());
    expect(Array.from(result.current.positions.keys())).toEqual([]);

    let freshFetchResult: Map<string, unknown> | undefined;
    await act(async () => {
      const fetchPromise = result.current.fetchPositions();
      mapBFetch.resolve(
        jsonResponse({
          data: [{ device_id: 'device-b', x: 3, y: 4, pinned: false }],
        }),
      );
      freshFetchResult = await fetchPromise;
    });

    expect(Array.from(freshFetchResult?.keys() ?? [])).toEqual(['device-b']);
    expect(Array.from(result.current.positions.keys())).toEqual(['device-b']);
  });

  it('flushes pending saves to the previous endpoint when mapId changes without duplicating timers', async () => {
    vi.mocked(fetch).mockResolvedValue(jsonResponse({ data: [] }));
    const { result, rerender } = renderHook(({ mapId }) => usePositions(mapId), {
      initialProps: { mapId: 'map-a' as string | null },
    });

    await act(async () => {
      await result.current.savePositions([{ device_id: 'device-1', x: 1, y: 2, pinned: true }]);
    });

    expect(fetch).not.toHaveBeenCalled();

    rerender({ mapId: 'map-b' });

    expect(fetch).toHaveBeenCalledTimes(1);
    expect(fetch).toHaveBeenCalledWith(
      '/api/v1/canvas/maps/map-a/positions',
      expect.objectContaining({ method: 'PUT' }),
    );

    await act(async () => {
      await vi.runOnlyPendingTimersAsync();
    });

    expect(fetch).toHaveBeenCalledTimes(1);
  });

  it('keeps newer pending save diagnostics when an older map-change flush succeeds', async () => {
    const oldFlush = createDeferred<Response>();
    vi.mocked(fetch).mockImplementation((input, init) => {
      if (init?.method === 'PUT' && input === '/api/v1/canvas/maps/map-a/positions') {
        return oldFlush.promise;
      }
      return Promise.resolve(jsonResponse({ data: [] }));
    });
    const { result, rerender } = renderHook(({ mapId }) => usePositions(mapId), {
      initialProps: { mapId: 'map-a' as string | null },
    });

    await act(async () => {
      await result.current.savePositions([{ device_id: 'device-a', x: 1, y: 2, pinned: true }]);
    });
    rerender({ mapId: 'map-b' });
    await act(async () => {
      await result.current.savePositions([{ device_id: 'device-b', x: 3, y: 4, pinned: false }]);
    });

    await act(async () => {
      oldFlush.resolve(jsonResponse({ data: [] }));
      await oldFlush.promise;
      await flushMicrotasks();
    });

    expect(exportCanvasDiagnostics().diagnostics.positions).toMatchObject({
      pendingSaveCount: 1,
      lastSaveStatus: 'pending',
      lastSaveError: undefined,
    });
  });

  it('keeps newer pending save diagnostics when an older map-change flush fails', async () => {
    const oldFlush = createDeferred<Response>();
    vi.mocked(fetch).mockImplementation((input, init) => {
      if (init?.method === 'PUT' && input === '/api/v1/canvas/maps/map-a/positions') {
        return oldFlush.promise;
      }
      return Promise.resolve(jsonResponse({ data: [] }));
    });
    const consoleError = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const { result, rerender } = renderHook(({ mapId }) => usePositions(mapId), {
      initialProps: { mapId: 'map-a' as string | null },
    });

    await act(async () => {
      await result.current.savePositions([{ device_id: 'device-a', x: 1, y: 2, pinned: true }]);
    });
    rerender({ mapId: 'map-b' });
    await act(async () => {
      await result.current.savePositions([{ device_id: 'device-b', x: 3, y: 4, pinned: false }]);
    });

    await act(async () => {
      oldFlush.resolve(errorResponse(500, 'server error', { error: 'old save failed' }));
      await oldFlush.promise;
      await flushMicrotasks();
    });

    expect(consoleError).toHaveBeenCalled();
    expect(exportCanvasDiagnostics().diagnostics.positions).toMatchObject({
      pendingSaveCount: 1,
      lastSaveStatus: 'pending',
      lastSaveError: undefined,
    });
  });

  it('flushes pending debounced save on unmount and updates diagnostics cleanly', async () => {
    vi.mocked(fetch).mockResolvedValue(jsonResponse({ data: [] }));
    const { result, unmount } = renderHook(() => usePositions(null));

    await act(async () => {
      await result.current.savePositions([
        { device_id: 'dev-unmount', x: 12, y: 34, pinned: false },
      ]);
    });

    expect(fetch).not.toHaveBeenCalled();
    expect(exportCanvasDiagnostics().diagnostics.positions).toMatchObject({
      pendingSaveCount: 1,
      lastSaveStatus: 'pending',
    });

    await act(async () => {
      unmount();
      await flushMicrotasks();
    });

    expect(fetch).toHaveBeenCalledTimes(1);
    expect(fetch).toHaveBeenCalledWith(
      '/api/v1/positions',
      expect.objectContaining({
        method: 'PUT',
        body: JSON.stringify({
          positions: [{ device_id: 'dev-unmount', x: 12, y: 34, pinned: false }],
        }),
      }),
    );

    expect(exportCanvasDiagnostics().diagnostics.positions).toMatchObject({
      pendingSaveCount: 0,
      lastSaveStatus: 'success',
    });
    expect(exportCanvasDiagnostics().events.map((e) => e.event)).toContain(
      'positions.save.succeeded',
    );

    await act(async () => {
      await vi.runOnlyPendingTimersAsync();
    });
    expect(fetch).toHaveBeenCalledTimes(1);
  });

  it('updates diagnostics with error when an unmount flush fails', async () => {
    vi.mocked(fetch).mockResolvedValue(errorResponse(500, 'server error', { error: 'disk full' }));
    const consoleError = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const { result, unmount } = renderHook(() => usePositions(null));

    await act(async () => {
      await result.current.savePositions([{ device_id: 'dev-err', x: 50, y: 60, pinned: true }]);
    });

    await act(async () => {
      unmount();
      await flushMicrotasks();
    });

    expect(consoleError).toHaveBeenCalled();
    expect(exportCanvasDiagnostics().diagnostics.positions).toMatchObject({
      pendingSaveCount: 0,
      lastSaveStatus: 'error',
      lastSaveError: expect.stringContaining('disk full'),
    });
  });

  it('aborts the previous in-flight fetch when fetchPositions is called again', async () => {
    const signals: AbortSignal[] = [];
    const firstDeferred = createDeferred<Response>();
    const secondDeferred = createDeferred<Response>();

    vi.mocked(fetch).mockImplementation((_input, init) => {
      if (init?.signal) {
        signals.push(init.signal as AbortSignal);
      }
      if (signals.length === 1) {
        return firstDeferred.promise;
      }
      return secondDeferred.promise;
    });

    const { result } = renderHook(() => usePositions('map-1'));

    let firstPromise!: Promise<Map<string, unknown>>;
    let secondPromise!: Promise<Map<string, unknown>>;

    await act(async () => {
      firstPromise = result.current.fetchPositions();
    });

    expect(signals).toHaveLength(1);
    expect(signals[0].aborted).toBe(false);

    await act(async () => {
      secondPromise = result.current.fetchPositions();
    });

    expect(signals).toHaveLength(2);
    expect(signals[0].aborted).toBe(true);
    expect(signals[1].aborted).toBe(false);

    await act(async () => {
      secondDeferred.resolve(
        jsonResponse({
          data: [{ device_id: 'dev-new', x: 100, y: 200, pinned: false }],
        }),
      );
      await secondPromise;
    });

    expect(result.current.positions).toEqual(
      new Map([['dev-new', { x: 100, y: 200, pinned: false }]]),
    );

    let firstResult: unknown;
    await act(async () => {
      firstDeferred.resolve(
        jsonResponse({
          data: [{ device_id: 'dev-old', x: 1, y: 2, pinned: true }],
        }),
      );
      firstResult = await firstPromise;
    });

    expect(firstResult).toEqual(new Map());
    expect(result.current.positions).toEqual(
      new Map([['dev-new', { x: 100, y: 200, pinned: false }]]),
    );
  });

  it('aborts in-flight fetch when mapId changes or on unmount', async () => {
    const signals: AbortSignal[] = [];
    const deferred = createDeferred<Response>();

    vi.mocked(fetch).mockImplementation((_input, init) => {
      if (init?.signal) {
        signals.push(init.signal as AbortSignal);
      }
      return deferred.promise;
    });

    const { result, rerender, unmount } = renderHook(({ mapId }) => usePositions(mapId), {
      initialProps: { mapId: 'map-1' as string | null },
    });

    await act(async () => {
      void result.current.fetchPositions();
    });

    expect(signals).toHaveLength(1);
    expect(signals[0].aborted).toBe(false);

    rerender({ mapId: 'map-2' });

    expect(signals[0].aborted).toBe(true);

    await act(async () => {
      void result.current.fetchPositions();
    });
    expect(signals).toHaveLength(2);
    expect(signals[1].aborted).toBe(false);

    unmount();
    expect(signals[1].aborted).toBe(true);
  });

  it('ignores AbortError when a fetch is superseded or aborted', async () => {
    vi.mocked(fetch).mockImplementation((_input, init) => {
      return new Promise<Response>((_, reject) => {
        init?.signal?.addEventListener('abort', () => {
          const abortError = new DOMException('The user aborted a request.', 'AbortError');
          reject(abortError);
        });
      });
    });

    const { result } = renderHook(() => usePositions('map-1'));

    let firstPromise!: Promise<Map<string, unknown>>;
    await act(async () => {
      firstPromise = result.current.fetchPositions();
    });

    await act(async () => {
      void result.current.fetchPositions();
    });

    let firstResult: unknown;
    await act(async () => {
      firstResult = await firstPromise;
    });

    expect(firstResult).toEqual(new Map());
  });

  it('avoids redundant state updates when saving identical positions', async () => {
    vi.mocked(fetch).mockResolvedValue(jsonResponse({ data: [] }));
    const { result } = renderHook(() => usePositions(null));
    const initialPayload = [{ device_id: 'dev-1', x: 10, y: 20, pinned: true }];

    await act(async () => {
      await result.current.savePositions(initialPayload);
    });

    const positionsRefAfterFirstSave = result.current.positions;

    await act(async () => {
      await result.current.savePositions([{ device_id: 'dev-1', x: 10, y: 20, pinned: true }]);
    });

    expect(result.current.positions).toBe(positionsRefAfterFirstSave);
  });

  it('skips host re-renders on savePositions and fetchPositions when trackState is false', async () => {
    vi.mocked(fetch).mockResolvedValue(
      jsonResponse({
        data: [{ device_id: 'dev-1', x: 10, y: 20, pinned: true }],
      }),
    );
    let renderCount = 0;
    const { result } = renderHook(() => {
      renderCount += 1;
      return usePositions('map-1', { trackState: false });
    });

    expect(renderCount).toBe(1);

    await act(async () => {
      await result.current.fetchPositions();
      await result.current.savePositions([{ device_id: 'dev-1', x: 100, y: 200, pinned: true }]);
      await result.current.savePositionsImmediately([
        { device_id: 'dev-2', x: 300, y: 400, pinned: false },
      ]);
    });

    expect(renderCount).toBe(1);
  });

  it('isolates save tokens per endpoint across Map A -> Map B (save) -> Map A transitions and cross-map failures', async () => {
    const mapAImmediate = createDeferred<Response>();
    const mapAFailure = createDeferred<Response>();
    vi.mocked(fetch).mockImplementation((input, init) => {
      if (init?.method === 'PUT' && input === '/api/v1/canvas/maps/map-a/positions') {
        return mapAImmediate.promise;
      }
      return Promise.resolve(jsonResponse({ data: [] }));
    });
    const consoleError = vi.spyOn(console, 'error').mockImplementation(() => undefined);

    const { result, rerender } = renderHook(({ mapId }) => usePositions(mapId), {
      initialProps: { mapId: 'map-a' as string | null },
    });

    // Start immediate save on Map A.
    let mapASavePromise!: Promise<boolean>;
    await act(async () => {
      mapASavePromise = result.current.savePositionsImmediately([
        { device_id: 'dev-a', x: 10, y: 20, pinned: true },
      ]);
      await Promise.resolve();
    });

    // Switch to Map B and save on Map B, then switch back to Map A before Map A's save completes.
    rerender({ mapId: 'map-b' });
    await act(async () => {
      await result.current.savePositions([{ device_id: 'dev-b', x: 30, y: 40, pinned: false }]);
      await vi.advanceTimersByTimeAsync(1000);
    });
    rerender({ mapId: 'map-a' });

    let remainsCurrent = false;
    await act(async () => {
      mapAImmediate.resolve(jsonResponse({ data: [] }));
      remainsCurrent = await mapASavePromise;
    });
    expect(remainsCurrent).toBe(true);

    // Now test failure on Map A after switching to Map B and saving on Map B:
    // Map A's failure event must still be recorded (not suppressed by Map B's token).
    vi.mocked(fetch).mockImplementation((input, init) => {
      if (init?.method === 'PUT' && input === '/api/v1/canvas/maps/map-a/positions') {
        return mapAFailure.promise;
      }
      return Promise.resolve(jsonResponse({ data: [] }));
    });

    await act(async () => {
      await result.current.savePositions([{ device_id: 'dev-a2', x: 50, y: 60, pinned: true }]);
    });
    rerender({ mapId: 'map-b' });
    await act(async () => {
      await result.current.savePositions([{ device_id: 'dev-b2', x: 70, y: 80, pinned: false }]);
    });

    await act(async () => {
      mapAFailure.resolve(errorResponse(500, 'server error', { error: 'map-a write failed' }));
      await mapAFailure.promise;
      await flushMicrotasks();
    });

    expect(consoleError).toHaveBeenCalled();
    expect(exportCanvasDiagnostics().events).toEqual(
      expect.arrayContaining([
        expect.objectContaining({
          event: 'positions.save.failed',
          metadata: expect.objectContaining({
            endpoint: '/api/v1/canvas/maps/map-a/positions',
          }),
        }),
      ]),
    );
  });

  it('flushes pending saves on pagehide and visibilitychange(hidden) using keepalive when body < 60 KiB', async () => {
    vi.mocked(fetch).mockResolvedValue(jsonResponse({ data: [] }));
    const { result } = renderHook(() => usePositions('map-1'));

    await act(async () => {
      await result.current.savePositions([{ device_id: 'dev-1', x: 10, y: 20, pinned: true }]);
    });
    expect(fetch).not.toHaveBeenCalled();

    await act(async () => {
      window.dispatchEvent(new Event('pagehide'));
      await flushMicrotasks();
    });

    expect(fetch).toHaveBeenCalledTimes(1);
    expect(fetch).toHaveBeenCalledWith(
      '/api/v1/canvas/maps/map-1/positions',
      expect.objectContaining({
        method: 'PUT',
        keepalive: true,
      }),
    );

    // Queue another save and hide document via visibilitychange.
    let visibilityState = 'hidden';
    Object.defineProperty(document, 'visibilityState', {
      configurable: true,
      get: () => visibilityState,
    });

    await act(async () => {
      await result.current.savePositions([{ device_id: 'dev-2', x: 30, y: 40, pinned: true }]);
    });

    await act(async () => {
      document.dispatchEvent(new Event('visibilitychange'));
      await flushMicrotasks();
    });

    expect(fetch).toHaveBeenCalledTimes(2);
    expect(fetch).toHaveBeenLastCalledWith(
      '/api/v1/canvas/maps/map-1/positions',
      expect.objectContaining({
        method: 'PUT',
        keepalive: true,
      }),
    );

    // Oversized payloads (>= 60 KiB) omit keepalive so browsers do not reject them.
    const largePositions = Array.from({ length: 1500 }, (_, i) => ({
      device_id: `device-with-a-very-long-identifier-${String(i).padStart(5, '0')}`,
      x: i,
      y: i * 2,
      pinned: true,
    }));
    await act(async () => {
      await result.current.savePositions(largePositions);
    });
    await act(async () => {
      window.dispatchEvent(new Event('pagehide'));
      await flushMicrotasks();
    });

    expect(fetch).toHaveBeenCalledTimes(3);
    const thirdCallInit = vi.mocked(fetch).mock.calls[2]?.[1];
    expect(thirdCallInit?.keepalive).toBeUndefined();

    visibilityState = 'visible';
  });

  it('exposes flushPendingPositions and flushAllPendingPositions for pre-logout persistence', async () => {
    vi.mocked(fetch).mockResolvedValue(jsonResponse({ data: [] }));
    const { result } = renderHook(() => usePositions('map-logout'));

    await act(async () => {
      await result.current.savePositions([{ device_id: 'dev-1', x: 1, y: 2, pinned: true }]);
    });
    expect(fetch).not.toHaveBeenCalled();

    await act(async () => {
      await flushAllPendingPositions();
    });
    expect(fetch).toHaveBeenCalledTimes(1);

    await act(async () => {
      await result.current.savePositions([{ device_id: 'dev-2', x: 3, y: 4, pinned: false }]);
    });
    await act(async () => {
      await result.current.flushPendingPositions();
    });
    expect(fetch).toHaveBeenCalledTimes(2);
  });
});

function jsonResponse(payload: unknown): Response {
  return {
    ok: true,
    json: vi.fn().mockResolvedValue(payload),
  } as unknown as Response;
}

function errorResponse(status: number, statusText: string, payload: unknown): Response {
  return {
    ok: false,
    status,
    statusText,
    json: vi.fn().mockResolvedValue(payload),
  } as unknown as Response;
}

function createDeferred<T>() {
  let resolve!: (value: T) => void;
  let reject!: (reason?: unknown) => void;
  const promise = new Promise<T>((resolvePromise, rejectPromise) => {
    resolve = resolvePromise;
    reject = rejectPromise;
  });

  return { promise, resolve, reject };
}

async function flushMicrotasks() {
  await Promise.resolve();
  await Promise.resolve();
}
