/**
 * Renders zoom controls UI behavior for the Theia frontend.
 * Keeps this component's state and interaction boundary explicit for maintainers.
 */
import { memo } from 'react';
import { MaterialIcon } from './MaterialIcon';

interface ZoomControlsProps {
  onZoomIn: () => void;
  onZoomOut: () => void;
  onFitView: () => void;
}

const buttonClassName =
  'flex h-11 w-11 items-center justify-center rounded-2xl border border-transparent text-on-bg-secondary transition-[background-color,color,border-color,transform] duration-150 hover:-translate-y-0.5 hover:bg-surface-container hover:text-on-bg focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus-ring focus-visible:ring-offset-2 focus-visible:ring-offset-bg';

function ZoomControlsInner({ onZoomIn, onZoomOut, onFitView }: ZoomControlsProps) {
  return (
    <div className="pointer-events-none absolute left-4 bottom-[calc(1rem+env(safe-area-inset-bottom))] z-20 sm:bottom-4">
      <div className="topology-glass topology-floating-shadow pointer-events-auto flex flex-col gap-1 rounded-[20px] p-1.5 transition-colors duration-200">
        <button
          type="button"
          aria-label="Zoom in"
          title="Zoom in"
          onClick={onZoomIn}
          className={buttonClassName}
        >
          <MaterialIcon name="zoom_in" />
        </button>
        <button
          type="button"
          aria-label="Zoom out"
          title="Zoom out"
          onClick={onZoomOut}
          className={buttonClassName}
        >
          <MaterialIcon name="zoom_out" />
        </button>
        <button
          type="button"
          aria-label="Fit view"
          title="Fit view"
          onClick={onFitView}
          className={buttonClassName}
        >
          <MaterialIcon name="fit_screen" />
        </button>
      </div>
    </div>
  );
}

const ZoomControls = memo(ZoomControlsInner);

export default ZoomControls;
