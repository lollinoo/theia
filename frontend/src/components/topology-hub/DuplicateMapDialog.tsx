/**
 * Defines duplicate map dialog behavior for the topology hub.
 * Keeps saved-map and area workflows separate from the live canvas surface.
 */
import { useEffect, useRef, useState } from 'react';
import type { CanvasMap } from '../../types/api';
import { MaterialIcon } from '../MaterialIcon';
import { ModalDialog } from '../ModalDialog';

/** Describes the duplicate map dialog submit contract used by the topology hub. */
export interface DuplicateMapDialogSubmit {
  name: string;
  sourceMap: CanvasMap;
}

/** Defines the props contract for DuplicateMapDialog within the topology hub. */
export interface DuplicateMapDialogProps {
  open: boolean;
  sourceMap: CanvasMap | null;
  submitting?: boolean;
  error?: string | null;
  onDuplicate: (payload: DuplicateMapDialogSubmit) => void;
  onClose: () => void;
}

/** Renders the DuplicateMapDialog component within the topology hub. */
export function DuplicateMapDialog({
  open,
  sourceMap,
  submitting = false,
  error = null,
  onDuplicate,
  onClose,
}: DuplicateMapDialogProps) {
  const [name, setName] = useState(() => (open && sourceMap ? `${sourceMap.name} Copy` : ''));
  const trimmedName = name.trim();
  const sourceMapId = sourceMap?.id ?? null;
  const sourceMapNameRef = useRef(sourceMap?.name ?? '');
  sourceMapNameRef.current = sourceMap?.name ?? '';

  useEffect(() => {
    if (open && sourceMapId) {
      setName(`${sourceMapNameRef.current} Copy`);
    }
  }, [open, sourceMapId]);

  return (
    <ModalDialog
      open={open && sourceMap !== null}
      onClose={onClose}
      titleId="duplicate-map-title"
      closeDisabled={submitting}
      overlayClassName="fixed inset-0 z-40 flex items-center justify-center bg-black/40 px-4"
    >
      {sourceMap && (
        <form
          onSubmit={(event) => {
            event.preventDefault();
            if (trimmedName.length === 0 || submitting) {
              return;
            }
            onDuplicate({ name: trimmedName, sourceMap });
          }}
        >
          <div className="flex items-start justify-between gap-3">
            <div>
              <h2 id="duplicate-map-title" className="text-base font-semibold text-on-bg">
                Duplicate map
              </h2>
              <p className="mt-1 text-sm text-on-bg-secondary">{sourceMap.name}</p>
            </div>
            <button
              type="button"
              aria-label="Close duplicate map dialog"
              onClick={onClose}
              disabled={submitting}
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

          <label className="mt-5 block text-sm font-medium text-on-bg" htmlFor="duplicate-map-name">
            Map name
          </label>
          <input
            id="duplicate-map-name"
            value={name}
            onChange={(event) => setName(event.target.value)}
            disabled={submitting}
            data-autofocus=""
            className="mt-2 h-10 w-full rounded-lg border border-outline-subtle bg-surface-container px-3 text-sm text-on-bg outline-none transition-colors focus:ring-2 focus:ring-focus-ring disabled:cursor-not-allowed disabled:opacity-60"
          />

          <div className="mt-5 flex justify-end gap-2">
            <button
              type="button"
              onClick={onClose}
              disabled={submitting}
              className="rounded-lg border border-outline px-3 py-2 text-sm font-medium text-on-bg-secondary transition-colors hover:bg-surface-container hover:text-on-bg focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus-ring focus-visible:ring-offset-2 focus-visible:ring-offset-bg disabled:pointer-events-none disabled:opacity-50"
            >
              Cancel
            </button>
            <button
              type="submit"
              disabled={trimmedName.length === 0 || submitting}
              className="rounded-lg bg-primary px-3 py-2 text-sm font-semibold text-on-primary transition-colors hover:bg-primary/90 disabled:cursor-not-allowed disabled:opacity-50 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus-ring focus-visible:ring-offset-2 focus-visible:ring-offset-bg"
            >
              {submitting ? 'Duplicating...' : 'Duplicate map'}
            </button>
          </div>
        </form>
      )}
    </ModalDialog>
  );
}
