/**
 * Renders the subtle architectural sheet label anchored above the canvas minimap.
 * Only visible on the canvas view; stays quiet so live topology telemetry leads.
 */
import { memo } from 'react';
import type { ActiveView } from '../App';
import type { Area } from '../types/api';

interface WatermarkProps {
  activeView: ActiveView;
  selectedAreaId: string | null;
  areas: Area[];
  mapName?: string;
  compact?: boolean;
  hidden?: boolean;
}

/** Canvas-relative architectural sheet label with contextual text. Only visible on canvas view. */
export const Watermark = memo(function Watermark({
  activeView,
  selectedAreaId,
  areas,
  mapName,
  compact = false,
  hidden = false,
}: WatermarkProps) {
  if (hidden || activeView !== 'canvas') return null;

  const text = selectedAreaId
    ? (areas.find((a) => a.id === selectedAreaId)?.name ?? 'AREA').toUpperCase()
    : 'GLOBAL TOPOLOGY';

  return (
    <div
      className={`pointer-events-none absolute right-4 z-10 select-none ${
        compact
          ? 'theia-canvas-bottom-safe bottom-[calc(1rem+env(safe-area-inset-bottom))]'
          : 'theia-watermark-bottom-safe bottom-[calc(11.5rem+env(safe-area-inset-bottom))] sm:bottom-[184px]'
      }`}
      aria-hidden="true"
    >
      <div className="flex flex-col items-end gap-0.5">
        <span className="font-mono text-[11px] font-semibold uppercase tracking-[0.16em] text-on-bg-muted/70">
          {text}
        </span>
        {mapName && (
          <span className="font-mono text-[10px] italic tracking-[0.06em] text-on-bg-muted/55">
            {mapName}
          </span>
        )}
      </div>
    </div>
  );
});
