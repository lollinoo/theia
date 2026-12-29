/**
 * Renders reconnect banner UI behavior for the Theia frontend.
 * Keeps this component's state and interaction boundary explicit for maintainers.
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
      className={`pointer-events-none fixed top-32 left-1/2 z-50 -translate-x-1/2 rounded-lg bg-warning/15 px-4 py-2 text-sm text-warning transition-[color,background-color,border-color,opacity] duration-300 sm:top-[86px] ${
        visible ? 'backdrop-blur-sm opacity-100' : 'opacity-0'
      }`}
      style={visible ? { boxShadow: 'var(--nt-glow-status-warning)' } : undefined}
    >
      {visible ? (
        <div className="flex items-center gap-2">
          <span
            aria-hidden="true"
            className="inline-flex h-3.5 w-3.5 animate-spin motion-reduce:animate-none rounded-full border border-warning/30 border-t-warning"
          />
          <span>Reconnecting...</span>
        </div>
      ) : null}
    </div>
  );
});
