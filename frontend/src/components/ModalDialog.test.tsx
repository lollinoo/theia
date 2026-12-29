/**
 * Exercises ModalDialog accessibility semantics, Escape dismissal, focus trapping, and focus restore.
 */
import { fireEvent, render, screen } from '@testing-library/react';
import { useState } from 'react';
import { describe, expect, it, vi } from 'vitest';
import { ModalDialog } from './ModalDialog';

function DialogHarness({ closeDisabled = false }: { closeDisabled?: boolean }) {
  const [open, setOpen] = useState(false);
  const [value, setValue] = useState('');

  return (
    <div>
      <button type="button" onClick={() => setOpen(true)}>
        Open modal
      </button>
      <ModalDialog
        open={open}
        onClose={() => setOpen(false)}
        titleId="harness-title"
        closeDisabled={closeDisabled}
      >
        <h2 id="harness-title">Confirm action</h2>
        <input
          aria-label="Reason"
          value={value}
          onChange={(event) => setValue(event.target.value)}
        />
        <button type="button" onClick={() => setOpen(false)}>
          Cancel
        </button>
        <button type="button">Confirm</button>
      </ModalDialog>
    </div>
  );
}

describe('ModalDialog', () => {
  it('renders nothing when closed and applies dialog ARIA attributes when open', () => {
    const onClose = vi.fn();
    const { rerender } = render(
      <ModalDialog open={false} onClose={onClose} titleId="dialog-title">
        <h2 id="dialog-title">Sample modal</h2>
      </ModalDialog>,
    );

    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();

    rerender(
      <ModalDialog open onClose={onClose} titleId="dialog-title">
        <h2 id="dialog-title">Sample modal</h2>
        <button type="button">Close</button>
      </ModalDialog>,
    );

    const dialog = screen.getByRole('dialog', { name: 'Sample modal' });
    expect(dialog).toHaveAttribute('aria-modal', 'true');
    expect(dialog).toHaveAttribute('aria-labelledby', 'dialog-title');
  });

  it('moves initial focus into the dialog, traps Tab and Shift+Tab, and restores focus on close', () => {
    render(<DialogHarness />);

    const trigger = screen.getByRole('button', { name: 'Open modal' });
    trigger.focus();
    fireEvent.click(trigger);

    const input = screen.getByLabelText('Reason');
    const confirmButton = screen.getByRole('button', { name: 'Confirm' });
    expect(input).toHaveFocus();

    // Shift+Tab on first focusable element wraps to last focusable element.
    fireEvent.keyDown(document, { key: 'Tab', shiftKey: true });
    expect(confirmButton).toHaveFocus();

    // Tab on last focusable element wraps back to first focusable element.
    fireEvent.keyDown(document, { key: 'Tab' });
    expect(input).toHaveFocus();

    // Escape closes the dialog and returns focus to the triggering button.
    fireEvent.keyDown(document, { key: 'Escape' });
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    expect(trigger).toHaveFocus();
  });

  it('does not dismiss on Escape when closeDisabled is true', () => {
    render(<DialogHarness closeDisabled />);

    fireEvent.click(screen.getByRole('button', { name: 'Open modal' }));
    expect(screen.getByRole('dialog', { name: 'Confirm action' })).toBeInTheDocument();

    fireEvent.keyDown(document, { key: 'Escape' });
    expect(screen.getByRole('dialog', { name: 'Confirm action' })).toBeInTheDocument();
  });

  it('does not hijack focus when parent re-renders with a fresh onClose callback', () => {
    render(<DialogHarness />);

    fireEvent.click(screen.getByRole('button', { name: 'Open modal' }));
    const confirmButton = screen.getByRole('button', { name: 'Confirm' });
    confirmButton.focus();
    expect(confirmButton).toHaveFocus();

    // Triggering state change updates parent and passes a new inline onClose prop.
    fireEvent.change(screen.getByLabelText('Reason'), { target: { value: 'Planned maintenance' } });
    expect(confirmButton).toHaveFocus();
  });

  it('focuses the dialog panel itself when it contains no focusable descendants', () => {
    render(
      <ModalDialog open onClose={vi.fn()} titleId="empty-title">
        <h2 id="empty-title">Read-only notice</h2>
        <p>Working...</p>
      </ModalDialog>,
    );

    const dialog = screen.getByRole('dialog', { name: 'Read-only notice' });
    expect(dialog).toHaveFocus();

    fireEvent.keyDown(document, { key: 'Tab' });
    expect(dialog).toHaveFocus();
  });
});
