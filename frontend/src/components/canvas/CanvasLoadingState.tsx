/**
 * Renders either the initial topology loader or the import-placement preparation overlay
 * using Pine Spec Sheet hairline surfaces (zero decorative blur or eyebrow labels).
 */
interface CanvasLoadingStateProps {
  importedNodeCount?: number;
  overlay?: boolean;
}

/** Renders either the initial topology loader or the import-placement preparation state. */
export function CanvasLoadingState({
  importedNodeCount,
  overlay = false,
}: CanvasLoadingStateProps = {}) {
  const arrangingImportedNodes = importedNodeCount !== undefined;
  const nodeLabel = importedNodeCount === 1 ? 'node' : 'nodes';

  return (
    <div
      data-testid={arrangingImportedNodes ? 'imported-node-placement-overlay' : undefined}
      role="status"
      aria-atomic="true"
      aria-busy="true"
      aria-live="polite"
      className={`topology-backdrop flex items-center justify-center bg-bg ${
        overlay ? 'topology-import-placement-overlay absolute inset-0 z-[70] px-6' : 'h-full'
      }`}
    >
      {arrangingImportedNodes ? (
        <div className="w-full max-w-sm rounded-xl border border-outline bg-surface px-6 py-6 text-center">
          <div
            className="mx-auto mb-4 h-9 w-9 animate-spin rounded-full border-2 border-outline border-t-primary motion-reduce:animate-none"
            aria-hidden="true"
          />
          <h2 className="text-base font-semibold tracking-tight text-on-bg">
            Arranging {importedNodeCount} imported {nodeLabel}…
          </h2>
          <p className="mt-2 text-xs leading-relaxed text-on-bg-secondary">
            Finding available space and saving the layout.
          </p>
        </div>
      ) : (
        <div className="rounded-xl border border-outline bg-surface px-6 py-5 text-center">
          <div
            className="mx-auto mb-3 h-8 w-8 animate-spin rounded-full border-2 border-outline border-t-primary motion-reduce:animate-none"
            aria-hidden="true"
          />
          <p className="text-xs font-medium text-on-bg-secondary">Loading topology...</p>
        </div>
      )}
    </div>
  );
}
