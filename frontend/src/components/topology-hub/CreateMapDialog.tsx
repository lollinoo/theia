/**
 * Defines create map dialog behavior for the topology hub.
 * Keeps saved-map and area workflows separate from the live canvas surface.
 */
import { useEffect, useRef, useState } from 'react';
import type { Area } from '../../types/api';
import { MaterialIcon } from '../MaterialIcon';
import { ModalDialog } from '../ModalDialog';

/** Describes the create map dialog submit contract used by the topology hub. */
export interface CreateMapDialogSubmit {
  name: string;
  sourceArea: Area | null;
}

/** Defines the props contract for CreateMapDialog within the topology hub. */
export interface CreateMapDialogProps {
  open: boolean;
  sourceArea: Area | null;
  submitting?: boolean;
  error?: string | null;
  onCreate: (payload: CreateMapDialogSubmit) => void;
  onClose: () => void;
}

/** Renders the CreateMapDialog component within the topology hub. */
export function CreateMapDialog({
  open,
  sourceArea,
  submitting = false,
  error = null,
  onCreate,
  onClose,
}: CreateMapDialogProps) {
  const [name, setName] = useState(() => (open && sourceArea ? `${sourceArea.name} Map` : ''));
  const trimmedName = name.trim();
  const sourceAreaId = sourceArea?.id ?? null;
  const sourceAreaNameRef = useRef(sourceArea?.name ?? '');
  sourceAreaNameRef.current = sourceArea?.name ?? '';

  useEffect(() => {
    if (open) {
      setName(sourceAreaId ? `${sourceAreaNameRef.current} Map` : '');
    }
  }, [open, sourceAreaId]);

  return (
    <ModalDialog
      open={open}
      onClose={onClose}
      titleId="create-map-title"
      closeDisabled={submitting}
      overlayClassName="fixed inset-0 z-40 flex items-center justify-center bg-black/40 px-4"
    >
      <form
        onSubmit={(event) => {
          event.preventDefault();
          if (trimmedName.length === 0 || submitting) {
            return;
          }
          onCreate({ name: trimmedName, sourceArea });
        }}
      >
        <div className="flex items-start justify-between gap-3">
          <div>
            <h2 id="create-map-title" className="text-base font-semibold text-on-bg">
              Create map
            </h2>
            {sourceArea && <p className="mt-1 text-sm text-on-bg-secondary">{sourceArea.name}</p>}
          </div>
          <button
            type="button"
            aria-label="Close create map dialog"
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

        <label className="mt-5 block text-sm font-medium text-on-bg" htmlFor="create-map-name">
          Map name
        </label>
        <input
          id="create-map-name"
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
            {submitting ? 'Creating...' : 'Create map'}
          </button>
        </div>
      </form>
    </ModalDialog>
  );
}
