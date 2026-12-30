/**
 * Reusable accessible confirmation dialog built on ModalDialog.
 * Replaces blocking native window.confirm prompts for destructive and sensitive actions.
 */
import { useId } from 'react';
import { ModalDialog } from './ModalDialog';
import { Button } from './ui/Button';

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

  return (
    <ModalDialog open={open} onClose={onCancel} titleId={titleId} closeDisabled={busy}>
      <h3 id={titleId} className="text-base font-semibold tracking-tight text-on-bg">
        {title}
      </h3>
      <p className="mt-2 text-sm leading-relaxed text-on-bg-secondary">{message}</p>
      <div className="mt-5 flex justify-end gap-2 border-t border-outline pt-4">
        <Button variant="secondary" size="sm" onClick={onCancel} disabled={busy} data-autofocus="">
          {cancelLabel}
        </Button>
        <Button
          variant={tone === 'danger' ? 'danger' : 'primary'}
          size="sm"
          onClick={onConfirm}
          disabled={busy}
          loading={busy}
        >
          {confirmLabel}
        </Button>
      </div>
    </ModalDialog>
  );
}
