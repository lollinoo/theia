/**
 * Reusable accessible confirmation dialog built on ModalDialog.
 * Replaces blocking native window.confirm prompts for destructive and sensitive actions.
 */
import { useId } from 'react';
import { ModalDialog } from './ModalDialog';

export interface ConfirmDialogProps {
  open: boolean;
  title: string;
  message: string;
  confirmLabel?: string;
  cancelLabel?: string;
  tone?: 'danger' | 'primary';
  busy?: boolean;
  onConfirm: () => void;
  onCancel: () => void;
}

/** Renders an accessible confirmation modal with Escape handling, focus trap, and busy lock. */
export function ConfirmDialog({
  open,
  title,
  message,
  confirmLabel = 'Confirm',
  cancelLabel = 'Cancel',
  tone = 'danger',
  busy = false,
  onConfirm,
  onCancel,
}: ConfirmDialogProps) {
  const titleId = useId();
  const confirmButtonClass =
    tone === 'danger'
      ? 'rounded-lg bg-status-down px-3.5 py-2 text-xs font-medium text-white transition-colors hover:opacity-90 disabled:cursor-not-allowed disabled:opacity-50'
      : 'rounded-lg bg-primary px-3.5 py-2 text-xs font-medium text-on-primary transition-colors hover:bg-primary/90 disabled:cursor-not-allowed disabled:opacity-50';

  return (
    <ModalDialog open={open} onClose={onCancel} titleId={titleId} closeDisabled={busy}>
      <h3 id={titleId} className="text-base font-semibold text-on-bg">
        {title}
      </h3>
      <p className="mt-2 text-sm text-on-bg-secondary">{message}</p>
      <div className="mt-5 flex justify-end gap-2">
        <button
          type="button"
          onClick={onCancel}
          disabled={busy}
          data-autofocus=""
          className="rounded-lg border border-outline bg-surface-container px-3.5 py-2 text-xs font-medium text-on-bg transition-colors hover:bg-surface-container-high disabled:cursor-not-allowed disabled:opacity-50"
        >
          {cancelLabel}
        </button>
        <button type="button" onClick={onConfirm} disabled={busy} className={confirmButtonClass}>
          {confirmLabel}
        </button>
      </div>
    </ModalDialog>
  );
}
