/**
 * Defines pure canvas map state helpers shared by the application shell and topology hub.
 * Kept outside topology-hub UI components so App.tsx does not statically pull hub chunks.
 */
import type { Area, CanvasMap, CanvasMapFilter } from '../types/api';

/** Builds a user-facing canvas map error message with a safe fallback. */
export function canvasMapErrorMessage(error: unknown, fallback: string): string {
  return error instanceof Error ? error.message : fallback;
}

/** Builds an area-scoped canvas map filter that preserves cross-area context. */
export function mapFilterForArea(area: Area): CanvasMapFilter {
  return {
    area_id: area.id,
    include_cross_area_links: true,
    include_ghost_devices: true,
  };
}

/** Inserts or replaces a canvas map in place while preserving list order. */
export function upsertCanvasMap(maps: CanvasMap[], map: CanvasMap): CanvasMap[] {
  const existingIndex = maps.findIndex((candidate) => candidate.id === map.id);
  if (existingIndex === -1) {
    return [...maps, map];
  }

  return maps.map((candidate, index) => (index === existingIndex ? map : candidate));
}

/** Selects the primary/default canvas map, falling back to the first available map. */
export function fallbackCanvasMap(maps: CanvasMap[]): CanvasMap | null {
  return maps.find((map) => map.is_default) ?? maps[0] ?? null;
}

/** Marks one canvas map as the exclusive primary map in the local list. */
export function setPrimaryCanvasMap(maps: CanvasMap[], primaryMap: CanvasMap): CanvasMap[] {
  let found = false;
  const nextMaps = maps.map((map) => {
    if (map.id === primaryMap.id) {
      found = true;
      return { ...primaryMap, is_default: true };
    }
    return map.is_default ? { ...map, is_default: false } : map;
  });

  if (!found) {
    return [...nextMaps, { ...primaryMap, is_default: true }];
  }
  return nextMaps;
}
