/**
 * Renders the WebSocket reconnection notice anchored cleanly below the top context bar.
 */
import { memo } from 'react';

interface ReconnectBannerProps {
  visible: boolean;
}

/** Renders the ReconnectBanner component within the UI component boundary. */
export const ReconnectBanner = memo(function ReconnectBanner({ visible }: ReconnectBannerProps) {
  return (
    <div
      data-testid="reconnect-banner"
      role="status"
      aria-live="polite"
      aria-hidden={!visible}
      className={`pointer-events-none fixed left-1/2 top-16 z-50 -translate-x-1/2 rounded-lg border text-xs font-medium text-warning transition-[color,background-color,border-color,opacity] duration-200 ${
        visible
          ? 'visible border-warning/50 bg-surface px-3.5 py-2 shadow-floating opacity-100'
          : 'invisible border-transparent bg-transparent p-0 shadow-none opacity-0'
      }`}
    >
      {visible ? (
        <div className="flex items-center gap-2">
          <span
            aria-hidden="true"
            className="inline-flex h-3.5 w-3.5 animate-spin motion-reduce:animate-none rounded-full border-2 border-warning/30 border-t-warning"
          />
          <span>Reconnecting...</span>
        </div>
      ) : null}
    </div>
  );
});
