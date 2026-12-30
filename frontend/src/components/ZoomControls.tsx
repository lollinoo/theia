/**
 * Renders zoom controls UI behavior for the topology canvas.
 * Uses crisp hairline opaque controls matching the Pine Spec Sheet HUD grammar.
 */
import { memo } from 'react';
import { MaterialIcon } from './MaterialIcon';

interface ZoomControlsProps {
  onZoomIn: () => void;
  onZoomOut: () => void;
  onFitView: () => void;
}

const buttonClassName =
  'flex h-9 w-9 items-center justify-center rounded-md border border-transparent text-on-bg-secondary transition-colors duration-150 hover:bg-surface-container-high hover:text-on-bg focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus-ring';

function ZoomControlsInner({ onZoomIn, onZoomOut, onFitView }: ZoomControlsProps) {
  return (
    <div className="pointer-events-none absolute left-4 theia-canvas-bottom-safe bottom-[calc(1rem+env(safe-area-inset-bottom))] z-20 sm:bottom-4">
      <div className="pointer-events-auto flex flex-col gap-0.5 rounded-lg border border-outline bg-surface p-1 shadow-floating transition-colors duration-150">
        <button
          type="button"
          aria-label="Zoom in"
          title="Zoom in"
          onClick={onZoomIn}
          className={buttonClassName}
        >
          <MaterialIcon name="zoom_in" size={18} />
        </button>
        <button
          type="button"
          aria-label="Zoom out"
          title="Zoom out"
          onClick={onZoomOut}
          className={buttonClassName}
        >
          <MaterialIcon name="zoom_out" size={18} />
        </button>
        <button
          type="button"
          aria-label="Fit view"
          title="Fit view"
          onClick={onFitView}
          className={buttonClassName}
        >
          <MaterialIcon name="fit_screen" size={18} />
        </button>
      </div>
    </div>
  );
}

const ZoomControls = memo(ZoomControlsInner);

export default ZoomControls;
