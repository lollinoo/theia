/**
 * Defines canvas overlays behavior for the topology canvas.
 * Documents how canonical topology data is projected into the interactive view layer.
 */
import { memo } from 'react';

import { ReconnectBanner } from '../ReconnectBanner';
import type { TopologyRecoveryNotice } from './useCanvasData';

interface CanvasOverlaysProps {
  editMode: boolean;
  reconnecting: boolean;
  linkRouteError: string | null;
  dismissLinkRouteError: () => void;
  topologyRecoveryNotice: TopologyRecoveryNotice | null;
  dismissTopologyRecoveryNotice: () => void;
  retryTopologyRefresh: () => void;
  selectedNodeCount: number;
  prometheusDiagnosticsVisible: boolean;
  onBulkEditClick?: () => void;
}

/** Renders the CanvasOverlays component within the topology canvas. */
export const CanvasOverlays = memo(function CanvasOverlays({
  editMode,
  reconnecting,
  linkRouteError,
  dismissLinkRouteError,
  topologyRecoveryNotice,
  dismissTopologyRecoveryNotice,
  retryTopologyRefresh,
  selectedNodeCount,
  prometheusDiagnosticsVisible,
  onBulkEditClick,
}: CanvasOverlaysProps) {
  return (
    <>
      {/* Responsive stacking container for all status pills */}
      <div
        data-testid="canvas-overlay-stack"
        className="pointer-events-none absolute top-4 bottom-auto left-1/2 z-50 flex -translate-x-1/2 flex-col items-center gap-2 sm:top-auto sm:bottom-6"
      >
        {selectedNodeCount > 1 && editMode && (
          <button
            type="button"
            onClick={onBulkEditClick}
            className="pointer-events-auto flex items-center gap-2 rounded-lg border border-primary/45 bg-surface px-3.5 py-2 shadow-floating transition-colors hover:bg-surface-container-high"
          >
            <span className="flex h-5 min-w-[20px] items-center justify-center rounded bg-primary/15 px-1.5 font-mono text-[11px] font-bold theia-tabular text-primary">
              {selectedNodeCount}
            </span>
            <span className="text-xs font-medium text-on-bg">nodes selected</span>
            {editMode && <span className="text-xs font-semibold text-primary">Edit</span>}
          </button>
        )}
        {selectedNodeCount > 1 && !editMode && (
          <div className="flex items-center gap-2 rounded-lg border border-outline bg-surface px-3.5 py-2 shadow-floating">
            <span className="flex h-5 min-w-[20px] items-center justify-center rounded bg-surface-container px-1.5 font-mono text-[11px] font-bold theia-tabular text-on-bg-secondary">
              {selectedNodeCount}
            </span>
            <span className="text-xs font-medium text-on-bg-secondary">nodes selected</span>
          </div>
        )}
        {prometheusDiagnosticsVisible && (
          <div className="pointer-events-none flex items-center gap-2 rounded-lg border border-warning/45 bg-surface px-3.5 py-2 shadow-floating">
            <span className="h-2 w-2 flex-none rounded-full bg-warning" />
            <p className="text-xs font-medium text-warning">Prometheus degraded</p>
            <span className="text-xs text-on-bg-secondary">Diagnostics only</span>
          </div>
        )}
        {linkRouteError && (
          <div
            role="alert"
            className="pointer-events-auto flex items-center gap-2 rounded-lg border border-status-down/45 bg-surface px-3.5 py-2 shadow-floating"
          >
            <span className="h-2 w-2 flex-none rounded-full bg-status-down" />
            <p className="text-xs font-medium text-status-down">{linkRouteError}</p>
            <button
              type="button"
              onClick={dismissLinkRouteError}
              className="text-on-bg-secondary hover:text-on-bg"
              aria-label="Dismiss link route error"
            >
              <svg className="h-3.5 w-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                <path
                  strokeLinecap="round"
                  strokeLinejoin="round"
                  strokeWidth={2}
                  d="M6 18L18 6M6 6l12 12"
                />
              </svg>
            </button>
          </div>
        )}
        {topologyRecoveryNotice && (
          <div
            className={`pointer-events-auto flex items-center gap-2 rounded-lg bg-surface px-3.5 py-2 shadow-floating ${
              topologyRecoveryNotice.tone === 'warning'
                ? 'border border-warning/45'
                : 'border border-status-up/45'
            }`}
          >
            <span
              className={`h-2 w-2 flex-none rounded-full ${
                topologyRecoveryNotice.tone === 'warning'
                  ? 'bg-warning animate-pulse motion-reduce:animate-none'
                  : 'bg-status-up'
              }`}
            />
            <p
              className={`text-xs font-medium ${
                topologyRecoveryNotice.tone === 'warning' ? 'text-warning' : 'text-status-up'
              }`}
            >
              {topologyRecoveryNotice.message}
            </p>
            {topologyRecoveryNotice.tone === 'warning' && topologyRecoveryNotice.actionLabel && (
              <button
                type="button"
                onClick={retryTopologyRefresh}
                className="text-xs font-semibold text-warning hover:text-warning/80"
              >
                {topologyRecoveryNotice.actionLabel}
              </button>
            )}
            <button
              type="button"
              onClick={dismissTopologyRecoveryNotice}
              className="text-on-bg-secondary hover:text-on-bg"
              title="Dismiss"
            >
              <svg className="h-3.5 w-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                <path
                  strokeLinecap="round"
                  strokeLinejoin="round"
                  strokeWidth={2}
                  d="M6 18L18 6M6 6l12 12"
                />
              </svg>
            </button>
          </div>
        )}
        {editMode && (
          <div className="pointer-events-auto flex items-center gap-2 rounded-lg border border-primary/45 bg-surface px-3.5 py-2 shadow-floating">
            <svg
              fill="none"
              viewBox="0 0 24 24"
              stroke="currentColor"
              className="h-3.5 w-3.5 text-primary"
            >
              <path
                strokeLinecap="round"
                strokeLinejoin="round"
                strokeWidth={2}
                d="M15.232 5.232l3.536 3.536m-2.036-5.036a2.5 2.5 0 113.536 3.536L6.5 21.036H3v-3.572L16.732 3.732z"
              />
            </svg>
            <p className="text-xs font-semibold text-primary">Edit Mode</p>
            <span className="text-xs text-on-bg-secondary">Press E to exit</span>
          </div>
        )}
      </div>
      <ReconnectBanner visible={reconnecting} />
    </>
  );
});
