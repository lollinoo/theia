/**
 * Defines rename map dialog behavior for the topology hub.
 * Keeps saved-map and area workflows separate from the live canvas surface.
 */
import { useEffect, useRef, useState } from 'react';
import type { CanvasMap } from '../../types/api';
import { MaterialIcon } from '../MaterialIcon';
import { ModalDialog } from '../ModalDialog';

/** Describes the rename map dialog submit contract used by the topology hub. */
export interface RenameMapDialogSubmit {
  name: string;
  map: CanvasMap;
}

/** Defines the props contract for RenameMapDialog within the topology hub. */
export interface RenameMapDialogProps {
  open: boolean;
  map: CanvasMap | null;
  submitting?: boolean;
  renaming?: boolean;
  error?: string | null;
  onRename: (payload: RenameMapDialogSubmit) => void;
  onClose: () => void;
}

/** Renders the RenameMapDialog component within the topology hub. */
export function RenameMapDialog({
  open,
  map,
  submitting = false,
  renaming = false,
  error = null,
  onRename,
  onClose,
}: RenameMapDialogProps) {
  const isSubmitting = submitting || renaming;
  const [name, setName] = useState(() => (open && map ? map.name : ''));
  const trimmedName = name.trim();
  const mapId = map?.id ?? null;
  const mapNameRef = useRef(map?.name ?? '');
  mapNameRef.current = map?.name ?? '';

  useEffect(() => {
    if (open && mapId) {
      setName(mapNameRef.current);
    }
  }, [open, mapId]);

  return (
    <ModalDialog
      open={open && map !== null}
      onClose={onClose}
      titleId="rename-map-title"
      closeDisabled={isSubmitting}
      overlayClassName="fixed inset-0 z-40 flex items-center justify-center bg-black/40 px-4"
    >
      {map && (
        <form
          onSubmit={(event) => {
            event.preventDefault();
            if (trimmedName.length === 0 || isSubmitting) {
              return;
            }
            onRename({ name: trimmedName, map });
          }}
        >
          <div className="flex items-start justify-between gap-3">
            <div>
              <h2 id="rename-map-title" className="text-base font-semibold text-on-bg">
                Rename map
              </h2>
              <p className="mt-1 text-sm text-on-bg-secondary">{map.name}</p>
            </div>
            <button
              type="button"
              aria-label="Close rename map dialog"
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

          <label className="mt-5 block text-sm font-medium text-on-bg" htmlFor="rename-map-name">
            Map name
          </label>
          <input
            id="rename-map-name"
            value={name}
            onChange={(event) => setName(event.target.value)}
            disabled={isSubmitting}
            data-autofocus=""
            className="mt-2 h-10 w-full rounded-lg border border-outline-subtle bg-surface-container px-3 text-sm text-on-bg outline-none transition-colors focus:ring-2 focus:ring-focus-ring disabled:cursor-not-allowed disabled:opacity-60"
          />

          <div className="mt-5 flex justify-end gap-2">
            <button
              type="button"
              onClick={onClose}
              disabled={isSubmitting}
              className="rounded-lg border border-outline px-3 py-2 text-sm font-medium text-on-bg-secondary transition-colors hover:bg-surface-container hover:text-on-bg focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus-ring focus-visible:ring-offset-2 focus-visible:ring-offset-bg disabled:pointer-events-none disabled:opacity-50"
            >
              Cancel
            </button>
            <button
              type="submit"
              disabled={trimmedName.length === 0 || isSubmitting}
              className="rounded-lg bg-primary px-3 py-2 text-sm font-semibold text-on-primary transition-colors hover:bg-primary/90 disabled:cursor-not-allowed disabled:opacity-50 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus-ring focus-visible:ring-offset-2 focus-visible:ring-offset-bg"
            >
              {isSubmitting ? 'Renaming...' : 'Rename map'}
            </button>
          </div>
        </form>
      )}
    </ModalDialog>
  );
}
