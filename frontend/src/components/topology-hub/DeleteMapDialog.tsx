/**
 * Defines delete map dialog behavior for the topology hub.
 * Keeps saved-map and area workflows separate from the live canvas surface.
 */
import type { CanvasMap } from '../../types/api';
import { MaterialIcon } from '../MaterialIcon';
import { ModalDialog } from '../ModalDialog';

/** Defines the props contract for DeleteMapDialog within the topology hub. */
export interface DeleteMapDialogProps {
  open: boolean;
  map: CanvasMap | null;
  submitting?: boolean;
  deleting?: boolean;
  error?: string | null;
  onDelete: (map: CanvasMap) => void;
  onClose: () => void;
}

/** Renders the DeleteMapDialog component within the topology hub. */
export function DeleteMapDialog({
  open,
  map,
  submitting = false,
  deleting = false,
  error = null,
  onDelete,
  onClose,
}: DeleteMapDialogProps) {
  const isSubmitting = submitting || deleting;

  return (
    <ModalDialog
      open={open && map !== null}
      onClose={onClose}
      titleId="delete-map-title"
      closeDisabled={isSubmitting}
      overlayClassName="fixed inset-0 z-40 flex items-center justify-center bg-black/40 px-4"
    >
      {map && (
        <>
          <div className="flex items-start justify-between gap-3">
            <div>
              <h2 id="delete-map-title" className="text-base font-semibold text-on-bg">
                Delete map
              </h2>
              <p className="mt-1 text-sm text-on-bg-secondary">{map.name}</p>
            </div>
            <button
              type="button"
              aria-label="Close delete map dialog"
              onClick={onClose}
              disabled={isSubmitting}
              className="rounded-full p-1.5 text-on-bg-secondary transition-colors hover:bg-surface-container hover:text-on-bg focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus-ring focus-visible:ring-offset-2 focus-visible:ring-offset-bg disabled:pointer-events-none disabled:opacity-50"
            >
              <MaterialIcon name="close" size={18} />
            </button>
          </div>

          {error && (
            <div
              role="alert"
              className="mt-4 rounded-lg border border-status-down/40 bg-status-down/10 px-3 py-2 text-xs text-critical"
            >
              {error}
            </div>
          )}

          <p className="mt-5 text-sm text-on-bg-secondary">
            This removes the saved map, its local memberships, positions, and map-local areas.
            Global devices remain available in inventory and in other maps.
          </p>

          <div className="mt-5 flex justify-end gap-2">
            <button
              type="button"
              onClick={onClose}
              disabled={isSubmitting}
              data-autofocus=""
              className="rounded-lg border border-outline px-3 py-2 text-sm font-medium text-on-bg-secondary transition-colors hover:bg-surface-container hover:text-on-bg focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus-ring focus-visible:ring-offset-2 focus-visible:ring-offset-bg disabled:pointer-events-none disabled:opacity-50"
            >
              Cancel
            </button>
            <button
              type="button"
              onClick={() => {
                if (!isSubmitting) {
                  onDelete(map);
                }
              }}
              disabled={isSubmitting}
              className="rounded-lg bg-status-down px-3 py-2 text-sm font-semibold text-white transition-colors hover:bg-status-down/90 disabled:cursor-not-allowed disabled:opacity-50 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus-ring focus-visible:ring-offset-2 focus-visible:ring-offset-bg"
            >
              {isSubmitting ? 'Deleting...' : 'Delete map'}
            </button>
          </div>
        </>
      )}
    </ModalDialog>
  );
}
