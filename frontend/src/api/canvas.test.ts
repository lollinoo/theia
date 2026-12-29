/**
 * Exercises canvas API client helpers and bootstrap cache invalidation.
 */
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { setDocumentCookie } from '../test/documentCookie';
import { mockResponse } from '../test/mockResponse';
import { createArea } from './areas';
import {
  addDeviceToCanvasMap,
  CanvasTopologyFetchError,
  createCanvasMapArea,
  deleteCanvasMap,
  deleteCanvasMapArea,
  deleteCanvasMapLinkRoute,
  duplicateCanvasMap,
  fetchCanvasBootstrap,
  fetchCanvasMapBootstrap,
  fetchCanvasTopology,
  getCanvasBootstrapRequestKey,
  invalidateCanvasBootstrapCache,
  removeDeviceFromCanvasMap,
  resetCanvasBootstrapRequestCache,
  saveCanvasMapLinkRoute,
  setCanvasMapPrimary,
  updateCanvasMap,
  updateCanvasMapArea,
  updateCanvasMapDeviceAreas,
  updateCanvasMapDeviceVisualColor,
} from './canvas';
import { deleteDevice } from './device';
import { ApiHttpError, ServerError } from './errors';

function sampleTopologyPayload() {
  return {
    devices: [],
    links: [],
    areas: [],
    link_routes: {},
  };
}

function sampleMapPayload(id: string) {
  return {
    data: {
      id,
      name: 'Map 1',
      description: 'Test map',
      is_default: false,
      is_primary: false,
      device_count: 1,
      devices: [{ id: 'dev-1', name: 'router-1' }],
      created_at: '',
      updated_at: '',
    },
  };
}

beforeEach(() => {
  vi.restoreAllMocks();
  setDocumentCookie('theia_csrf=canvas-csrf');
  resetCanvasBootstrapRequestCache();
});

afterEach(() => {
  resetCanvasBootstrapRequestCache();
});

describe('canvas API client', () => {
  it('generates expected cache keys', () => {
    expect(getCanvasBootstrapRequestKey()).toBe('default:__default__');
    expect(getCanvasBootstrapRequestKey('map-123')).toBe('map:map-123');
  });

  it('reuses cached bootstrap response within the reuse window', async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(mockResponse(sampleTopologyPayload()))
      .mockResolvedValueOnce(mockResponse(sampleTopologyPayload()));
    vi.stubGlobal('fetch', fetchMock);

    const first = await fetchCanvasMapBootstrap('map-1');
    const second = await fetchCanvasMapBootstrap('map-1');

    expect(fetchMock).toHaveBeenCalledTimes(1);
    expect(second).toEqual(first);
  });

  it('invalidates cached bootstrap when addDeviceToCanvasMap or removeDeviceFromCanvasMap is called', async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(mockResponse(sampleTopologyPayload()))
      .mockResolvedValueOnce(mockResponse(sampleMapPayload('map-1')))
      .mockResolvedValueOnce(mockResponse(sampleTopologyPayload()))
      .mockResolvedValueOnce(mockResponse(null, { status: 204 }))
      .mockResolvedValueOnce(mockResponse(sampleTopologyPayload()));
    vi.stubGlobal('fetch', fetchMock);

    // Initial load
    await fetchCanvasMapBootstrap('map-1');
    expect(fetchMock).toHaveBeenCalledTimes(1);

    // Mutation 1: addDeviceToCanvasMap
    await addDeviceToCanvasMap('map-1', 'dev-2');
    expect(fetchMock).toHaveBeenCalledTimes(2);

    // Bootstrap load should fetch fresh data
    await fetchCanvasMapBootstrap('map-1');
    expect(fetchMock).toHaveBeenCalledTimes(3);

    // Mutation 2: removeDeviceFromCanvasMap
    await removeDeviceFromCanvasMap('map-1', 'dev-2');
    expect(fetchMock).toHaveBeenCalledTimes(4);

    // Bootstrap load should fetch fresh data again
    await fetchCanvasMapBootstrap('map-1');
    expect(fetchMock).toHaveBeenCalledTimes(5);
  });

  it('invalidates cached bootstrap on device areas and visual color updates', async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(mockResponse(sampleTopologyPayload()))
      .mockResolvedValueOnce(mockResponse(sampleMapPayload('map-1')))
      .mockResolvedValueOnce(mockResponse(sampleTopologyPayload()))
      .mockResolvedValueOnce(mockResponse(sampleMapPayload('map-1')))
      .mockResolvedValueOnce(mockResponse(sampleTopologyPayload()));
    vi.stubGlobal('fetch', fetchMock);

    await fetchCanvasMapBootstrap('map-1');
    expect(fetchMock).toHaveBeenCalledTimes(1);

    await updateCanvasMapDeviceAreas('map-1', { device_ids: ['dev-1'], area_ids: ['area-1'] });
    expect(fetchMock).toHaveBeenCalledTimes(2);

    await fetchCanvasMapBootstrap('map-1');
    expect(fetchMock).toHaveBeenCalledTimes(3);

    await updateCanvasMapDeviceVisualColor('map-1', 'dev-1', { visual_color: '#ff0000' });
    expect(fetchMock).toHaveBeenCalledTimes(4);

    await fetchCanvasMapBootstrap('map-1');
    expect(fetchMock).toHaveBeenCalledTimes(5);
  });

  it('invalidates cached bootstrap on link route updates and deletions', async () => {
    const routePayload = {
      data: {
        version: 1,
        waypoints: [{ x: 10, y: 20 }],
      },
    };
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(mockResponse(sampleTopologyPayload()))
      .mockResolvedValueOnce(mockResponse(routePayload))
      .mockResolvedValueOnce(mockResponse(sampleTopologyPayload()))
      .mockResolvedValueOnce(mockResponse(null, { status: 204 }))
      .mockResolvedValueOnce(mockResponse(sampleTopologyPayload()));
    vi.stubGlobal('fetch', fetchMock);

    await fetchCanvasMapBootstrap('map-1');
    expect(fetchMock).toHaveBeenCalledTimes(1);

    await saveCanvasMapLinkRoute('map-1', 'link-1', { version: 1, waypoints: [{ x: 10, y: 20 }] });
    expect(fetchMock).toHaveBeenCalledTimes(2);

    await fetchCanvasMapBootstrap('map-1');
    expect(fetchMock).toHaveBeenCalledTimes(3);

    await deleteCanvasMapLinkRoute('map-1', 'link-1');
    expect(fetchMock).toHaveBeenCalledTimes(4);

    await fetchCanvasMapBootstrap('map-1');
    expect(fetchMock).toHaveBeenCalledTimes(5);
  });

  it('invalidates cached bootstrap on area creation, update, and deletion', async () => {
    const areaPayload = {
      data: {
        id: 'area-1',
        name: 'Zone A',
        description: 'Zone A area',
        color: '#00ff00',
        created_at: '',
        updated_at: '',
      },
    };
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(mockResponse(sampleTopologyPayload()))
      .mockResolvedValueOnce(mockResponse(areaPayload))
      .mockResolvedValueOnce(mockResponse(sampleTopologyPayload()))
      .mockResolvedValueOnce(mockResponse(areaPayload))
      .mockResolvedValueOnce(mockResponse(sampleTopologyPayload()))
      .mockResolvedValueOnce(mockResponse(null, { status: 204 }))
      .mockResolvedValueOnce(mockResponse(sampleTopologyPayload()));
    vi.stubGlobal('fetch', fetchMock);

    await fetchCanvasMapBootstrap('map-1');
    expect(fetchMock).toHaveBeenCalledTimes(1);

    await createCanvasMapArea('map-1', {
      name: 'Zone A',
      description: 'Zone A area',
      color: '#00ff00',
    });
    expect(fetchMock).toHaveBeenCalledTimes(2);

    await fetchCanvasMapBootstrap('map-1');
    expect(fetchMock).toHaveBeenCalledTimes(3);

    await updateCanvasMapArea('map-1', 'area-1', {
      name: 'Zone A Renamed',
      description: 'Zone A area',
      color: '#00ff00',
    });
    expect(fetchMock).toHaveBeenCalledTimes(4);

    await fetchCanvasMapBootstrap('map-1');
    expect(fetchMock).toHaveBeenCalledTimes(5);

    await deleteCanvasMapArea('map-1', 'area-1');
    expect(fetchMock).toHaveBeenCalledTimes(6);

    await fetchCanvasMapBootstrap('map-1');
    expect(fetchMock).toHaveBeenCalledTimes(7);
  });

  it('clears all bootstrap caches when deleteCanvasMap is called', async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(mockResponse(sampleTopologyPayload()))
      .mockResolvedValueOnce(mockResponse(sampleTopologyPayload()))
      .mockResolvedValueOnce(mockResponse(null, { status: 204 }))
      .mockResolvedValueOnce(mockResponse(sampleTopologyPayload()))
      .mockResolvedValueOnce(mockResponse(sampleTopologyPayload()));
    vi.stubGlobal('fetch', fetchMock);

    // Warm cache for map-1 and default bootstrap
    await fetchCanvasMapBootstrap('map-1');
    await fetchCanvasBootstrap();
    expect(fetchMock).toHaveBeenCalledTimes(2);

    // Deleting any map clears all bootstrap caches
    await deleteCanvasMap('map-1');
    expect(fetchMock).toHaveBeenCalledTimes(3);

    // Both should fetch fresh
    await fetchCanvasMapBootstrap('map-1');
    expect(fetchMock).toHaveBeenCalledTimes(4);

    await fetchCanvasBootstrap();
    expect(fetchMock).toHaveBeenCalledTimes(5);
  });

  it('invalidates source map bootstrap cache on duplicateCanvasMap and updateCanvasMap', async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(mockResponse(sampleTopologyPayload()))
      .mockResolvedValueOnce(mockResponse(sampleMapPayload('map-2')))
      .mockResolvedValueOnce(mockResponse(sampleTopologyPayload()))
      .mockResolvedValueOnce(mockResponse(sampleMapPayload('map-1')))
      .mockResolvedValueOnce(mockResponse(sampleTopologyPayload()));
    vi.stubGlobal('fetch', fetchMock);

    await fetchCanvasMapBootstrap('map-1');
    expect(fetchMock).toHaveBeenCalledTimes(1);

    await duplicateCanvasMap('map-1', { name: 'Map 1 Copy' });
    expect(fetchMock).toHaveBeenCalledTimes(2);

    await fetchCanvasMapBootstrap('map-1');
    expect(fetchMock).toHaveBeenCalledTimes(3);

    await updateCanvasMap('map-1', { name: 'Map 1 Renamed' });
    expect(fetchMock).toHaveBeenCalledTimes(4);

    await fetchCanvasMapBootstrap('map-1');
    expect(fetchMock).toHaveBeenCalledTimes(5);
  });

  it('invalidates both default and map-scoped caches on setCanvasMapPrimary and map mutations', async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(mockResponse(sampleTopologyPayload()))
      .mockResolvedValueOnce(mockResponse(sampleTopologyPayload()))
      .mockResolvedValueOnce(mockResponse(sampleMapPayload('map-1')))
      .mockResolvedValueOnce(mockResponse(sampleTopologyPayload()))
      .mockResolvedValueOnce(mockResponse(sampleTopologyPayload()))
      .mockResolvedValueOnce(mockResponse(sampleMapPayload('map-1')))
      .mockResolvedValueOnce(mockResponse(sampleTopologyPayload()));
    vi.stubGlobal('fetch', fetchMock);

    await fetchCanvasBootstrap();
    await fetchCanvasMapBootstrap('map-1');
    expect(fetchMock).toHaveBeenCalledTimes(2);

    await setCanvasMapPrimary('map-1');
    await fetchCanvasBootstrap();
    await fetchCanvasMapBootstrap('map-1');
    expect(fetchMock).toHaveBeenCalledTimes(5);

    await updateCanvasMap('map-1', { name: 'Updated Primary' });
    await fetchCanvasBootstrap();
    expect(fetchMock).toHaveBeenCalledTimes(7);
  });

  it('invalidates bootstrap cache from cross-module device and area mutations', async () => {
    const areaPayload = {
      data: {
        id: 'area-1',
        name: 'Core',
        description: '',
        color: '#3366ff',
        created_at: '',
        updated_at: '',
      },
    };
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(mockResponse(sampleTopologyPayload()))
      .mockResolvedValueOnce(mockResponse(null, { status: 204 }))
      .mockResolvedValueOnce(mockResponse(sampleTopologyPayload()))
      .mockResolvedValueOnce(mockResponse(areaPayload))
      .mockResolvedValueOnce(mockResponse(sampleTopologyPayload()));
    vi.stubGlobal('fetch', fetchMock);

    await fetchCanvasBootstrap();
    await deleteDevice('dev-1');
    await fetchCanvasBootstrap();
    expect(fetchMock).toHaveBeenCalledTimes(3);

    await createArea({ name: 'Core', description: '', color: '#3366ff' });
    await fetchCanvasBootstrap();
    expect(fetchMock).toHaveBeenCalledTimes(5);
  });

  it('prevents an older unforced bootstrap response from overwriting a newer force: true response', async () => {
    let resolveStale!: (res: Response) => void;
    let resolveFresh!: (res: Response) => void;
    const stalePromise = new Promise<Response>((resolve) => {
      resolveStale = resolve;
    });
    const freshPromise = new Promise<Response>((resolve) => {
      resolveFresh = resolve;
    });

    const fetchMock = vi
      .fn()
      .mockImplementationOnce(() => stalePromise)
      .mockImplementationOnce(() => freshPromise);
    vi.stubGlobal('fetch', fetchMock);

    const staleRequest = fetchCanvasMapBootstrap('map-1');
    const freshRequest = fetchCanvasMapBootstrap('map-1', { force: true });

    resolveFresh(
      mockResponse({
        ...sampleTopologyPayload(),
        topology_version: 'v2-fresh',
      }),
    );
    const freshResult = await freshRequest;
    expect(freshResult.topology.topology_version).toBe('v2-fresh');

    resolveStale(
      mockResponse({
        ...sampleTopologyPayload(),
        topology_version: 'v1-stale',
      }),
    );
    await staleRequest;

    const cachedResult = await fetchCanvasMapBootstrap('map-1');
    expect(fetchMock).toHaveBeenCalledTimes(2);
    expect(cachedResult.topology.topology_version).toBe('v2-fresh');
  });

  it('evicts expired cache entries and caps recent bootstrap entries to prevent unbounded growth', async () => {
    vi.useFakeTimers();
    try {
      const fetchMock = vi
        .fn()
        .mockImplementation((url: string) =>
          Promise.resolve(mockResponse({ ...sampleTopologyPayload(), topology_version: url })),
        );
      vi.stubGlobal('fetch', fetchMock);

      await fetchCanvasMapBootstrap('map-1');
      await fetchCanvasMapBootstrap('map-2');
      await fetchCanvasMapBootstrap('map-3');
      await fetchCanvasMapBootstrap('map-4');
      await fetchCanvasMapBootstrap('map-5');
      expect(fetchMock).toHaveBeenCalledTimes(5);

      // map-1 was evicted when map-5 exceeded the 4-entry cap.
      await fetchCanvasMapBootstrap('map-1');
      expect(fetchMock).toHaveBeenCalledTimes(6);

      // map-5 is still cached before expiry.
      await fetchCanvasMapBootstrap('map-5');
      expect(fetchMock).toHaveBeenCalledTimes(6);

      // After the 2s reuse window expires, entries are pruned.
      vi.advanceTimersByTime(2000);
      await fetchCanvasMapBootstrap('map-5');
      expect(fetchMock).toHaveBeenCalledTimes(7);

      // Direct invalidation clears map and default keys.
      invalidateCanvasBootstrapCache('map-5');
      await fetchCanvasMapBootstrap('map-5');
      expect(fetchMock).toHaveBeenCalledTimes(8);
    } finally {
      vi.useRealTimers();
    }
  });

  it('masks 5xx topology errors behind ServerError and preserves ApiHttpError for unsupported statuses', async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(
        mockResponse(
          { error: 'secret db error ref: topo-500' },
          { ok: false, status: 500, statusText: 'Internal Server Error' },
        ),
      )
      .mockResolvedValueOnce(
        mockResponse(
          { error: 'not implemented' },
          { ok: false, status: 501, statusText: 'Not Implemented' },
        ),
      )
      .mockResolvedValueOnce(
        mockResponse(
          { error: 'gateway failure' },
          { ok: false, status: 503, statusText: 'Service Unavailable' },
        ),
      );
    vi.stubGlobal('fetch', fetchMock);

    await expect(fetchCanvasBootstrap()).rejects.toEqual(
      new ServerError('Something went wrong (ref: topo-500)', 'topo-500'),
    );

    let unsupportedError: unknown;
    try {
      await fetchCanvasTopology();
    } catch (error) {
      unsupportedError = error;
    }
    expect(unsupportedError).toBeInstanceOf(CanvasTopologyFetchError);
    expect(unsupportedError).toBeInstanceOf(ApiHttpError);
    expect((unsupportedError as ApiHttpError).status).toBe(501);

    await expect(fetchCanvasTopology()).rejects.toBeInstanceOf(ServerError);
  });

  it('forwards AbortSignal on bootstrap and topology fetches and aborts unsubscribed bootstrap', async () => {
    let capturedBootstrapSignal: AbortSignal | undefined;
    const fetchMock = vi
      .fn()
      .mockImplementationOnce((_url: string, init?: RequestInit) => {
        capturedBootstrapSignal = init?.signal ?? undefined;
        return new Promise<Response>((_resolve, reject) => {
          init?.signal?.addEventListener(
            'abort',
            () => {
              reject(new DOMException('The operation was aborted.', 'AbortError'));
            },
            { once: true },
          );
        });
      })
      .mockResolvedValueOnce(mockResponse(sampleTopologyPayload()));
    vi.stubGlobal('fetch', fetchMock);

    const bootstrapController = new AbortController();
    const bootstrapPromise = fetchCanvasBootstrap({ signal: bootstrapController.signal });
    bootstrapController.abort();

    await expect(bootstrapPromise).rejects.toThrow(/aborted/i);
    await Promise.resolve();
    expect(capturedBootstrapSignal).toBeInstanceOf(AbortSignal);
    expect(capturedBootstrapSignal?.aborted).toBe(true);

    const topologyController = new AbortController();
    await fetchCanvasTopology('"etag-1"', topologyController.signal);
    expect(fetchMock).toHaveBeenNthCalledWith(
      2,
      '/api/v1/topology/canvas',
      expect.objectContaining({ signal: topologyController.signal }),
    );
  });

  it('deduplicates signal-bound bootstrap requests across synchronous StrictMode abort/remount and shared subscribers', async () => {
    let resolveFetch!: (res: Response) => void;
    let capturedSignal: AbortSignal | undefined;
    const fetchMock = vi.fn().mockImplementation((_url: string, init?: RequestInit) => {
      capturedSignal = init?.signal ?? undefined;
      return new Promise<Response>((resolve) => {
        resolveFetch = resolve;
      });
    });
    vi.stubGlobal('fetch', fetchMock);

    const firstController = new AbortController();
    const secondController = new AbortController();
    const thirdController = new AbortController();

    const firstRequest = fetchCanvasMapBootstrap('map-1', { signal: firstController.signal });
    // Simulate synchronous StrictMode unmount abort followed immediately by remount subscribe.
    firstController.abort();
    const secondRequest = fetchCanvasMapBootstrap('map-1', { signal: secondController.signal });
    const thirdRequest = fetchCanvasMapBootstrap('map-1', { signal: thirdController.signal });

    // Even if one of the remaining concurrent callers aborts, the shared request stays alive.
    thirdController.abort();

    await expect(firstRequest).rejects.toThrow(/aborted/i);
    await expect(thirdRequest).rejects.toThrow(/aborted/i);
    await Promise.resolve();

    expect(fetchMock).toHaveBeenCalledTimes(1);
    expect(capturedSignal?.aborted).toBe(false);

    resolveFetch(
      mockResponse({
        ...sampleTopologyPayload(),
        topology_version: 'v-shared',
      }),
    );

    const secondResult = await secondRequest;
    expect(secondResult.topology.topology_version).toBe('v-shared');
  });

  it('keeps shared bootstrap alive when a no-signal subscriber remains and starts a fresh request after full abort', async () => {
    let resolveFirst!: (res: Response) => void;
    let firstSignal: AbortSignal | undefined;
    const fetchMock = vi
      .fn()
      .mockImplementationOnce((_url: string, init?: RequestInit) => {
        firstSignal = init?.signal ?? undefined;
        return new Promise<Response>((resolve) => {
          resolveFirst = resolve;
        });
      })
      .mockImplementationOnce((_url: string, init?: RequestInit) => {
        return new Promise<Response>((_resolve, reject) => {
          init?.signal?.addEventListener(
            'abort',
            () => reject(new DOMException('The operation was aborted.', 'AbortError')),
            { once: true },
          );
        });
      })
      .mockResolvedValueOnce(
        mockResponse({
          ...sampleTopologyPayload(),
          topology_version: 'v-retry',
        }),
      );
    vi.stubGlobal('fetch', fetchMock);

    const signalController = new AbortController();
    const signalRequest = fetchCanvasMapBootstrap('map-mixed', {
      signal: signalController.signal,
    });
    const noSignalRequest = fetchCanvasMapBootstrap('map-mixed');
    signalController.abort('caller-cancelled');

    await expect(signalRequest).rejects.toBe('caller-cancelled');
    await Promise.resolve();
    expect(firstSignal?.aborted).toBe(false);

    resolveFirst(
      mockResponse({
        ...sampleTopologyPayload(),
        topology_version: 'v-mixed',
      }),
    );
    await expect(noSignalRequest).resolves.toMatchObject({
      topology: { topology_version: 'v-mixed' },
    });

    const soloController = new AbortController();
    const abortedRequest = fetchCanvasMapBootstrap('map-retry', {
      signal: soloController.signal,
    });
    soloController.abort();
    await expect(abortedRequest).rejects.toThrow(/aborted/i);
    await Promise.resolve();

    const retryResult = await fetchCanvasMapBootstrap('map-retry');
    expect(fetchMock).toHaveBeenCalledTimes(3);
    expect(retryResult.topology.topology_version).toBe('v-retry');
  });
});
