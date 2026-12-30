/**
 * Renders the canvas loading error state with Pine Spec Sheet hairline framing and actionable retry.
 */
import { Button, StatusBadge } from '../ui';

interface CanvasErrorStateProps {
  error: string;
  onRetry: () => void;
}

/** Renders the CanvasErrorState component within the topology canvas. */
export function CanvasErrorState({ error, onRetry }: CanvasErrorStateProps) {
  return (
    <div className="topology-backdrop flex h-full items-center justify-center bg-bg px-6">
      <div className="w-full max-w-md rounded-xl border border-outline bg-surface p-6 text-center">
        <div className="flex justify-center">
          <StatusBadge status="down" label="Topology Error" />
        </div>
        <h2 className="mt-3 text-lg font-semibold tracking-tight text-on-bg">
          Canvas data could not load
        </h2>
        <p className="mt-2 text-sm text-on-bg-secondary">{error}</p>
        <div className="mt-5 flex justify-center">
          <Button variant="primary" size="sm" onClick={onRetry}>
            Retry
          </Button>
        </div>
      </div>
    </div>
  );
}
