/**
 * Provides frontend API helpers for areas endpoints.
 * Keeps request construction and backend response handling out of UI components.
 */
import { type Area, parseAreaResponse, parseAreasResponse } from '../types/api';
import { invalidateCanvasBootstrapCache } from './canvas';
import { requestJSON, requestJSONWithBody } from './transport';

// fetchAreas loads the global area catalog used outside saved canvas maps.
export async function fetchAreas(signal?: AbortSignal): Promise<Area[]> {
  return parseAreasResponse(await requestJSON('/api/v1/areas', { signal }));
}

// createArea creates a global area and preserves the parser's default field behavior.
export async function createArea(
  payload: {
    name: string;
    description: string;
    color: string;
  },
  signal?: AbortSignal,
): Promise<Area> {
  const result = parseAreaResponse(
    await requestJSONWithBody('/api/v1/areas', 'POST', payload, { signal }),
  );
  invalidateCanvasBootstrapCache();
  return result;
}

// updateArea replaces editable metadata for one global area.
export async function updateArea(
  id: string,
  payload: { name: string; description: string; color: string },
  signal?: AbortSignal,
): Promise<Area> {
  const result = parseAreaResponse(
    await requestJSONWithBody(`/api/v1/areas/${encodeURIComponent(id)}`, 'PUT', payload, {
      signal,
    }),
  );
  invalidateCanvasBootstrapCache();
  return result;
}

// deleteArea removes one global area through the mutating JSON transport.
export async function deleteArea(id: string, signal?: AbortSignal): Promise<void> {
  await requestJSONWithBody(`/api/v1/areas/${encodeURIComponent(id)}`, 'DELETE', undefined, {
    signal,
  });
  invalidateCanvasBootstrapCache();
}
