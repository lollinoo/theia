/**
 * Defines canvas chrome controls behavior for the topology canvas.
 * Anchors cleanly beside the right-hand canvas toolbar now that global navigation is docked above.
 */
import { memo } from 'react';
import { MaterialIcon } from '../MaterialIcon';

const canvasChromeButtonClassName =
  'flex h-9 w-9 items-center justify-center rounded-lg border border-outline bg-surface text-on-bg-secondary shadow-floating transition-colors duration-150 hover:border-outline-strong hover:bg-surface-container-high hover:text-on-bg focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus-ring';

interface CanvasChromeControlsProps {
  chromeHidden: boolean;
  onToggleChrome: () => void;
  onSearch: () => void;
  onFitView: () => void;
}

/** Renders the CanvasChromeControls component within the topology canvas. */
export const CanvasChromeControls = memo(function CanvasChromeControls({
  chromeHidden,
  onToggleChrome,
  onSearch,
  onFitView,
}: CanvasChromeControlsProps) {
  const positionClassName = chromeHidden ? 'right-4 top-4' : 'right-16 top-4';

  return (
    <div
      data-testid="canvas-chrome-controls"
      className={`absolute ${positionClassName} z-[70] flex items-center gap-1.5`}
    >
      {chromeHidden && (
        <>
          <button
            type="button"
            aria-label="Search devices"
            title="Search devices"
            onClick={onSearch}
            className={canvasChromeButtonClassName}
          >
            <MaterialIcon name="search" size={18} />
          </button>
          <button
            type="button"
            aria-label="Fit view"
            title="Fit view"
            onClick={onFitView}
            className={canvasChromeButtonClassName}
          >
            <MaterialIcon name="fit_screen" size={18} />
          </button>
        </>
      )}
      <button
        type="button"
        aria-label={chromeHidden ? 'Show canvas controls' : 'Hide canvas controls'}
        title={chromeHidden ? 'Show canvas controls' : 'Hide canvas controls'}
        aria-pressed={chromeHidden}
        onClick={onToggleChrome}
        className={canvasChromeButtonClassName}
      >
        <MaterialIcon name={chromeHidden ? 'close_fullscreen' : 'open_in_full'} size={18} />
      </button>
    </div>
  );
});
