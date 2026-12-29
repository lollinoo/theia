/**
 * Provides frontend API helpers for canvas endpoints.
 * Keeps request construction and backend response handling out of UI components.
 */
import {
  type Area,
  type CanvasMap,
  type CanvasMapFilter,
  type CanvasTopologyResponse,
  type LinkRoute,
  parseAreaResponse,
  parseAreasResponse,
  parseCanvasMapResponse,
  parseCanvasMapsResponse,
  parseCanvasTopologyLinkRoutes,
  parseCanvasTopologyResponse,
} from '../types/api';
import { ApiHttpError } from './errors';
import {
  type ErrorPayload,
  requestJSON,
  requestJSONWithBody,
  throwMappedResponseError,
} from './transport';

/** Represents canvas topology fetch error state crossing the frontend API boundary. */
export class CanvasTopologyFetchError extends ApiHttpError {
  constructor(status: number, message: string, path = '') {
    super(status, path, message);
    this.name = 'CanvasTopologyFetchError';
  }
}

/** Describes the canvas topology fetch result contract used by the frontend API boundary. */
export type CanvasTopologyFetchResult =
  | {
      status: 'ok';
      topology: CanvasTopologyResponse;
      etag?: string;
    }
  | {
      status: 'not-modified';
      etag?: string;
    };

const canvasBootstrapReuseWindowMs = 2000;
const maxRecentCanvasBootstraps = 4;

type CanvasBootstrapCacheKey = string;

const defaultCanvasBootstrapCacheKey = '__default__';

interface CachedCanvasBootstrap {
  value: { topology: CanvasTopologyResponse };
  expiresAt: number;
  timerId: ReturnType<typeof setTimeout>;
}

interface InFlightCanvasBootstrap {
  promise: Promise<{ topology: CanvasTopologyResponse }>;
  controller: AbortController | null;
  subscribers: number;
  settled: boolean;
  abortScheduled: boolean;
  abortReason: unknown;
}

const canvasBootstrapRequests = new Map<CanvasBootstrapCacheKey, InFlightCanvasBootstrap>();
const recentCanvasBootstraps = new Map<CanvasBootstrapCacheKey, CachedCanvasBootstrap>();
const keyInvalidationVersions = new Map<CanvasBootstrapCacheKey, number>();
let nextInvalidationSeq = 0;
let globalInvalidationVersion = 0;
let inFlightBootstrapCount = 0;

function createBootstrapAbortError(signal: AbortSignal): unknown {
  return signal.reason !== undefined
    ? signal.reason
    : new DOMException('The operation was aborted.', 'AbortError');
}

function subscribeToInFlightBootstrap(
  cacheKey: CanvasBootstrapCacheKey,
  entry: InFlightCanvasBootstrap,
  signal?: AbortSignal,
): Promise<{ topology: CanvasTopologyResponse }> {
  entry.subscribers += 1;
  entry.abortReason = undefined;

  if (!signal) {
    return entry.promise;
  }

  return new Promise<{ topology: CanvasTopologyResponse }>((resolve, reject) => {
    let active = true;

    const cleanup = () => {
      if (!active) {
        return;
      }
      active = false;
      signal.removeEventListener('abort', handleAbort);
    };

    const handleAbort = () => {
      if (!active) {
        return;
      }
      cleanup();
      entry.subscribers = Math.max(0, entry.subscribers - 1);
      const abortReason = createBootstrapAbortError(signal);
      if (entry.controller !== null && entry.subscribers === 0 && !entry.settled) {
        entry.abortReason = abortReason;
        if (!entry.abortScheduled) {
          entry.abortScheduled = true;
          // Defer aborting the shared fetch by one microtask so synchronous
          // unmount/remount cycles (e.g. React StrictMode) can re-attach to the
          // single in-flight HTTP request without issuing a duplicate GET.
          queueMicrotask(() => {
            entry.abortScheduled = false;
            if (entry.subscribers === 0 && !entry.settled) {
              if (canvasBootstrapRequests.get(cacheKey) === entry) {
                canvasBootstrapRequests.delete(cacheKey);
              }
              entry.controller?.abort(entry.abortReason);
            }
          });
        }
      }
      reject(abortReason);
    };

    signal.addEventListener('abort', handleAbort, { once: true });

    entry.promise.then(
      (result) => {
        if (!active) {
          return;
        }
        cleanup();
        resolve(result);
      },
      (error) => {
        if (!active) {
          return;
        }
        cleanup();
        reject(error);
      },
    );
  });
}

/** Optional controls for canvas topology bootstrap requests. */
export type FetchCanvasBootstrapOptions = {
  force?: boolean;
  signal?: AbortSignal;
};

function evictCachedCanvasBootstrap(cacheKey: CanvasBootstrapCacheKey): void {
  const existing = recentCanvasBootstraps.get(cacheKey);
  if (existing) {
    clearTimeout(existing.timerId);
    recentCanvasBootstraps.delete(cacheKey);
  }
}

function pruneExpiredCanvasBootstraps(now = Date.now()): void {
  for (const [key, entry] of recentCanvasBootstraps) {
    if (now >= entry.expiresAt) {
      clearTimeout(entry.timerId);
      recentCanvasBootstraps.delete(key);
    }
  }
}

function setCachedCanvasBootstrap(
  cacheKey: CanvasBootstrapCacheKey,
  value: { topology: CanvasTopologyResponse },
): void {
  const now = Date.now();
  pruneExpiredCanvasBootstraps(now);
  evictCachedCanvasBootstrap(cacheKey);

  while (recentCanvasBootstraps.size >= maxRecentCanvasBootstraps) {
    const oldestKey = recentCanvasBootstraps.keys().next().value;
    if (oldestKey === undefined) {
      break;
    }
    evictCachedCanvasBootstrap(oldestKey);
  }

  const entry: CachedCanvasBootstrap = {
    value,
    expiresAt: now + canvasBootstrapReuseWindowMs,
    timerId: setTimeout(() => {
      if (recentCanvasBootstraps.get(cacheKey) === entry) {
        recentCanvasBootstraps.delete(cacheKey);
      }
    }, canvasBootstrapReuseWindowMs),
  };
  recentCanvasBootstraps.set(cacheKey, entry);
}

/**
 * Invalidates cached and in-flight canvas bootstrap snapshots.
 * When `mapId` is provided, both `map:${mapId}` and the default bootstrap key are invalidated
 * (since `mapId` may be the primary map). When omitted, all bootstrap entries are cleared.
 */
export function invalidateCanvasBootstrapCache(mapId?: string): void {
  const seq = ++nextInvalidationSeq;
  if (mapId !== undefined) {
    const mapKey = getCanvasBootstrapRequestKey(mapId);
    const defaultKey = getCanvasBootstrapRequestKey();
    evictCachedCanvasBootstrap(mapKey);
    evictCachedCanvasBootstrap(defaultKey);
    canvasBootstrapRequests.delete(mapKey);
    canvasBootstrapRequests.delete(defaultKey);
    if (inFlightBootstrapCount > 0) {
      keyInvalidationVersions.set(mapKey, seq);
      keyInvalidationVersions.set(defaultKey, seq);
    }
    return;
  }

  globalInvalidationVersion = seq;
  for (const entry of recentCanvasBootstraps.values()) {
    clearTimeout(entry.timerId);
  }
  recentCanvasBootstraps.clear();
  canvasBootstrapRequests.clear();
  keyInvalidationVersions.clear();
}

// resetCanvasBootstrapRequestCache clears in-flight and short-lived bootstrap reuse state for tests.
export function resetCanvasBootstrapRequestCache(): void {
  invalidateCanvasBootstrapCache();
}

// getCanvasBootstrapRequestKey returns the cache key for default or map-scoped bootstrap requests.
export function getCanvasBootstrapRequestKey(mapId?: string): CanvasBootstrapCacheKey {
  return mapId ? `map:${mapId}` : `default:${defaultCanvasBootstrapCacheKey}`;
}

// fetchCanvasBootstrap loads the default canvas topology bootstrap with request reuse.
export async function fetchCanvasBootstrap(
  options: FetchCanvasBootstrapOptions = {},
): Promise<{ topology: CanvasTopologyResponse }> {
  return fetchCanvasBootstrapWithCache(getCanvasBootstrapRequestKey(), '/api/v1/canvas', options);
}

// fetchCanvasBootstrapWithCache deduplicates concurrent bootstrap loads and short reuse windows.
function fetchCanvasBootstrapWithCache(
  cacheKey: CanvasBootstrapCacheKey,
  path: string,
  options: FetchCanvasBootstrapOptions = {},
): Promise<{ topology: CanvasTopologyResponse }> {
  pruneExpiredCanvasBootstraps();

  if (options.signal?.aborted) {
    return Promise.reject(createBootstrapAbortError(options.signal));
  }

  const recentBootstrap = recentCanvasBootstraps.get(cacheKey);
  if (options.force !== true && recentBootstrap && Date.now() < recentBootstrap.expiresAt) {
    return Promise.resolve(recentBootstrap.value);
  }

  if (options.force !== true) {
    const pendingEntry = canvasBootstrapRequests.get(cacheKey);
    if (pendingEntry && !pendingEntry.controller?.signal.aborted) {
      return subscribeToInFlightBootstrap(cacheKey, pendingEntry, options.signal);
    }
  }

  if (options.force === true) {
    evictCachedCanvasBootstrap(cacheKey);
    canvasBootstrapRequests.delete(cacheKey);
    const forceSeq = ++nextInvalidationSeq;
    if (inFlightBootstrapCount > 0) {
      keyInvalidationVersions.set(cacheKey, forceSeq);
    }
  }

  const requestSeq = nextInvalidationSeq;
  inFlightBootstrapCount += 1;
  const controller = options.signal ? new AbortController() : null;
  let entry!: InFlightCanvasBootstrap;

  const request = fetchCanvasBootstrapUncached(path, controller?.signal)
    .then((result) => {
      const latestInvalidation = Math.max(
        globalInvalidationVersion,
        keyInvalidationVersions.get(cacheKey) ?? 0,
      );
      if (requestSeq >= latestInvalidation) {
        setCachedCanvasBootstrap(cacheKey, result);
      }
      return result;
    })
    .finally(() => {
      entry.settled = true;
      inFlightBootstrapCount = Math.max(0, inFlightBootstrapCount - 1);
      if (inFlightBootstrapCount === 0) {
        keyInvalidationVersions.clear();
      }
      if (canvasBootstrapRequests.get(cacheKey) === entry) {
        canvasBootstrapRequests.delete(cacheKey);
      }
    });

  // Prevent unhandled rejection warnings when all signal-bound subscribers
  // abort before the shared underlying fetch settles.
  request.catch(() => undefined);
  entry = {
    promise: request,
    controller,
    subscribers: 0,
    settled: false,
    abortScheduled: false,
    abortReason: undefined,
  };
  canvasBootstrapRequests.set(cacheKey, entry);

  return subscribeToInFlightBootstrap(cacheKey, entry, options.signal);
}

function throwCanvasTopologyError(path: string, response: Response, payload: unknown): never {
  throwMappedResponseError(path, response, payload, {
    mapStatusError: ({ status, errorMessage }) => {
      if (status === 404 || status === 405 || status === 501) {
        return new CanvasTopologyFetchError(
          status,
          `${path} failed: ${status} ${errorMessage}`,
          path,
        );
      }
      return undefined;
    },
  });
}

// fetchCanvasBootstrapUncached performs one bootstrap HTTP request and maps topology errors.
async function fetchCanvasBootstrapUncached(
  path: string,
  signal?: AbortSignal,
): Promise<{ topology: CanvasTopologyResponse }> {
  const requestInit: RequestInit = {
    headers: {
      Accept: 'application/json',
    },
  };
  if (signal !== undefined) {
    requestInit.signal = signal;
  }

  const response = await fetch(path, requestInit);
  const payload = (await response.json().catch(() => null)) as ErrorPayload | unknown;

  if (!response.ok) {
    throwCanvasTopologyError(path, response, payload);
  }

  return {
    topology: parseCanvasTopologyResponse(payload),
  };
}

// fetchCanvasTopology loads the default topology and preserves 304 ETag semantics.
export async function fetchCanvasTopology(
  ifNoneMatch?: string,
  signal?: AbortSignal,
): Promise<CanvasTopologyFetchResult> {
  return fetchCanvasTopologyFromPath('/api/v1/topology/canvas', ifNoneMatch, signal);
}

// fetchCanvasTopologyFromPath performs topology fetches for default and saved-map endpoints.
async function fetchCanvasTopologyFromPath(
  path: string,
  ifNoneMatch?: string,
  signal?: AbortSignal,
): Promise<CanvasTopologyFetchResult> {
  const headers: Record<string, string> = {
    Accept: 'application/json',
  };
  if (ifNoneMatch) {
    headers['If-None-Match'] = ifNoneMatch;
  }

  const requestInit: RequestInit = { headers };
  if (signal !== undefined) {
    requestInit.signal = signal;
  }

  const response = await fetch(path, requestInit);
  const etag = response.headers.get('ETag') ?? undefined;

  if (response.status === 304) {
    return {
      status: 'not-modified',
      etag,
    };
  }

  const payload = (await response.json().catch(() => null)) as ErrorPayload | unknown;

  if (!response.ok) {
    throwCanvasTopologyError(path, response, payload);
  }

  return {
    status: 'ok',
    topology: parseCanvasTopologyResponse(payload),
    etag,
  };
}

// fetchCanvasMaps lists saved canvas maps through the compatibility client barrel.
export async function fetchCanvasMaps(signal?: AbortSignal): Promise<CanvasMap[]> {
  return parseCanvasMapsResponse(await requestJSON('/api/v1/canvas/maps', { signal }));
}

// createCanvasMap creates a saved map from direct filters, source areas, or source maps.
export async function createCanvasMap(
  payload: {
    name: string;
    description?: string;
    source_area_id?: string | null;
    source_map_id?: string | null;
    filter?: CanvasMapFilter;
  },
  signal?: AbortSignal,
): Promise<CanvasMap> {
  const result = parseCanvasMapResponse(
    await requestJSONWithBody('/api/v1/canvas/maps', 'POST', payload, { signal }),
  );
  invalidateCanvasBootstrapCache(result.id);
  return result;
}

// updateCanvasMap patches saved-map metadata while preserving nullable source and filter fields.
export async function updateCanvasMap(
  id: string,
  payload: Partial<{
    name: string;
    description: string;
    source_area_id: string | null;
    filter: CanvasMapFilter;
  }>,
  signal?: AbortSignal,
): Promise<CanvasMap> {
  const result = parseCanvasMapResponse(
    await requestJSONWithBody(`/api/v1/canvas/maps/${encodeURIComponent(id)}`, 'PATCH', payload, {
      signal,
    }),
  );
  invalidateCanvasBootstrapCache(id);
  return result;
}

// deleteCanvasMap deletes a saved map and lets the backend enforce default-map conflicts.
export async function deleteCanvasMap(id: string, signal?: AbortSignal): Promise<void> {
  await requestJSONWithBody(`/api/v1/canvas/maps/${encodeURIComponent(id)}`, 'DELETE', undefined, {
    signal,
  });
  invalidateCanvasBootstrapCache();
}

/** Saves one map-local link route and returns the validated persisted route. */
export async function saveCanvasMapLinkRoute(
  mapId: string,
  linkId: string,
  route: LinkRoute,
  signal?: AbortSignal,
): Promise<LinkRoute> {
  const payload = await requestJSONWithBody(
    `/api/v1/canvas/maps/${encodeURIComponent(mapId)}/link-routes/${encodeURIComponent(linkId)}`,
    'PUT',
    route,
    { signal },
  );
  invalidateCanvasBootstrapCache(mapId);
  const routePayload =
    typeof payload === 'object' && payload !== null && !Array.isArray(payload) && 'data' in payload
      ? payload.data
      : undefined;
  const savedRoute = parseCanvasTopologyLinkRoutes({ route: routePayload }).route;
  if (savedRoute === undefined) {
    throw new Error('invalid canvas link route response');
  }
  return savedRoute;
}

/** Deletes one map-local link route and restores automatic routing. */
export async function deleteCanvasMapLinkRoute(
  mapId: string,
  linkId: string,
  signal?: AbortSignal,
): Promise<void> {
  await requestJSONWithBody(
    `/api/v1/canvas/maps/${encodeURIComponent(mapId)}/link-routes/${encodeURIComponent(linkId)}`,
    'DELETE',
    undefined,
    { signal },
  );
  invalidateCanvasBootstrapCache(mapId);
}

// setCanvasMapPrimary promotes one saved map to primary and returns the updated map DTO.
export async function setCanvasMapPrimary(id: string, signal?: AbortSignal): Promise<CanvasMap> {
  const result = parseCanvasMapResponse(
    await requestJSONWithBody(
      `/api/v1/canvas/maps/${encodeURIComponent(id)}/primary`,
      'POST',
      undefined,
      { signal },
    ),
  );
  invalidateCanvasBootstrapCache(id);
  return result;
}

// removeDeviceFromCanvasMap removes one materialized device membership from a saved map.
export async function removeDeviceFromCanvasMap(
  mapId: string,
  deviceId: string,
  signal?: AbortSignal,
): Promise<void> {
  await requestJSONWithBody(
    `/api/v1/canvas/maps/${encodeURIComponent(mapId)}/devices/${encodeURIComponent(deviceId)}`,
    'DELETE',
    undefined,
    { signal },
  );
  invalidateCanvasBootstrapCache(mapId);
}

// addDeviceToCanvasMap adds a device and optionally asks the backend to include missing links.
export async function addDeviceToCanvasMap(
  mapId: string,
  deviceId: string,
  payload: { include_connected_links?: boolean } = {},
  signal?: AbortSignal,
): Promise<CanvasMap> {
  const result = parseCanvasMapResponse(
    await requestJSONWithBody(
      `/api/v1/canvas/maps/${encodeURIComponent(mapId)}/devices/${encodeURIComponent(deviceId)}`,
      'POST',
      payload,
      { signal },
    ),
  );
  invalidateCanvasBootstrapCache(mapId);
  return result;
}

// updateCanvasMapDeviceAreas replaces saved-map area assignments for selected devices.
export async function updateCanvasMapDeviceAreas(
  mapId: string,
  payload: { device_ids: string[]; area_ids: string[] },
  signal?: AbortSignal,
): Promise<CanvasMap> {
  const result = parseCanvasMapResponse(
    await requestJSONWithBody(
      `/api/v1/canvas/maps/${encodeURIComponent(mapId)}/device-areas`,
      'PUT',
      payload,
      { signal },
    ),
  );
  invalidateCanvasBootstrapCache(mapId);
  return result;
}

// updateCanvasMapDeviceVisualColor applies map-local visual color metadata to a device.
export async function updateCanvasMapDeviceVisualColor(
  mapId: string,
  deviceId: string,
  payload: { visual_color: string | null },
  signal?: AbortSignal,
): Promise<CanvasMap> {
  const result = parseCanvasMapResponse(
    await requestJSONWithBody(
      `/api/v1/canvas/maps/${encodeURIComponent(mapId)}/devices/${encodeURIComponent(deviceId)}`,
      'PATCH',
      payload,
      { signal },
    ),
  );
  invalidateCanvasBootstrapCache(mapId);
  return result;
}

// fetchCanvasMapAreas loads saved-map areas with imported device counts.
export async function fetchCanvasMapAreas(mapId: string, signal?: AbortSignal): Promise<Area[]> {
  return parseAreasResponse(
    await requestJSON(`/api/v1/canvas/maps/${encodeURIComponent(mapId)}/areas`, { signal }),
  );
}

// createCanvasMapArea creates a map-local area snapshot.
export async function createCanvasMapArea(
  mapId: string,
  payload: { name: string; description: string; color: string },
  signal?: AbortSignal,
): Promise<Area> {
  const result = parseAreaResponse(
    await requestJSONWithBody(
      `/api/v1/canvas/maps/${encodeURIComponent(mapId)}/areas`,
      'POST',
      payload,
      {
        signal,
      },
    ),
  );
  invalidateCanvasBootstrapCache(mapId);
  return result;
}

// updateCanvasMapArea replaces one map-local area snapshot.
export async function updateCanvasMapArea(
  mapId: string,
  areaId: string,
  payload: { name: string; description: string; color: string },
  signal?: AbortSignal,
): Promise<Area> {
  const result = parseAreaResponse(
    await requestJSONWithBody(
      `/api/v1/canvas/maps/${encodeURIComponent(mapId)}/areas/${encodeURIComponent(areaId)}`,
      'PUT',
      payload,
      { signal },
    ),
  );
  invalidateCanvasBootstrapCache(mapId);
  return result;
}

// deleteCanvasMapArea removes one map-local area from a saved map.
export async function deleteCanvasMapArea(
  mapId: string,
  areaId: string,
  signal?: AbortSignal,
): Promise<void> {
  await requestJSONWithBody(
    `/api/v1/canvas/maps/${encodeURIComponent(mapId)}/areas/${encodeURIComponent(areaId)}`,
    'DELETE',
    undefined,
    { signal },
  );
  invalidateCanvasBootstrapCache(mapId);
}

// duplicateCanvasMap creates a copy that preserves backend-managed memberships and positions.
export async function duplicateCanvasMap(
  id: string,
  payload: { name: string },
  signal?: AbortSignal,
): Promise<CanvasMap> {
  const result = parseCanvasMapResponse(
    await requestJSONWithBody(
      `/api/v1/canvas/maps/${encodeURIComponent(id)}/duplicate`,
      'POST',
      payload,
      { signal },
    ),
  );
  invalidateCanvasBootstrapCache(id);
  return result;
}

// fetchCanvasMapBootstrap loads a saved-map topology bootstrap with map-specific cache identity.
export async function fetchCanvasMapBootstrap(
  mapId: string,
  options: FetchCanvasBootstrapOptions = {},
): Promise<{ topology: CanvasTopologyResponse }> {
  return fetchCanvasBootstrapWithCache(
    getCanvasBootstrapRequestKey(mapId),
    `/api/v1/canvas/maps/${encodeURIComponent(mapId)}/bootstrap`,
    options,
  );
}

// fetchCanvasMapTopology loads a saved-map topology and preserves 304 ETag semantics.
export async function fetchCanvasMapTopology(
  mapId: string,
  ifNoneMatch?: string,
  signal?: AbortSignal,
): Promise<CanvasTopologyFetchResult> {
  return fetchCanvasTopologyFromPath(
    `/api/v1/canvas/maps/${encodeURIComponent(mapId)}/topology`,
    ifNoneMatch,
    signal,
  );
}
