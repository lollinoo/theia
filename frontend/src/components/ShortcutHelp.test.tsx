/**
 * Exercises ShortcutHelp component behavior so Escape listeners remain stable across parent re-renders.
 */
import { fireEvent, render, screen } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { ShortcutHelp } from './ShortcutHelp';

vi.mock('./MaterialIcon', () => ({
  MaterialIcon: ({ name }: { name: string }) => (
    <span data-testid={`material-icon-${name}`}>{name}</span>
  ),
}));

describe('ShortcutHelp', () => {
  it('renders nothing and attaches no keydown listener when closed', () => {
    const addSpy = vi.spyOn(window, 'addEventListener');
    const onClose = vi.fn();

    try {
      const { container } = render(<ShortcutHelp open={false} onClose={onClose} />);
      expect(container.firstChild).toBeNull();
      expect(addSpy.mock.calls.filter(([type]) => type === 'keydown')).toHaveLength(0);

      fireEvent.keyDown(window, { key: 'Escape' });
      expect(onClose).not.toHaveBeenCalled();
    } finally {
      addSpy.mockRestore();
    }
  });

  it('renders shortcuts dialog and keeps window keydown listener stable across onClose updates', () => {
    const addSpy = vi.spyOn(window, 'addEventListener');
    const removeSpy = vi.spyOn(window, 'removeEventListener');
    const onClose1 = vi.fn();
    const onClose2 = vi.fn();

    try {
      const { rerender } = render(<ShortcutHelp open={true} onClose={onClose1} />);

      expect(screen.getByRole('dialog', { name: 'Keyboard Shortcuts' })).toBeInTheDocument();
      expect(addSpy.mock.calls.filter(([type]) => type === 'keydown')).toHaveLength(1);

      rerender(<ShortcutHelp open={true} onClose={onClose2} />);
      expect(addSpy.mock.calls.filter(([type]) => type === 'keydown')).toHaveLength(1);
      expect(removeSpy.mock.calls.filter(([type]) => type === 'keydown')).toHaveLength(0);

      fireEvent.keyDown(window, { key: 'Escape' });
      expect(onClose1).not.toHaveBeenCalled();
      expect(onClose2).toHaveBeenCalledTimes(1);

      fireEvent.mouseDown(screen.getByRole('button', { name: 'Close keyboard shortcuts' }));
      expect(onClose2).toHaveBeenCalledTimes(2);
    } finally {
      addSpy.mockRestore();
      removeSpy.mockRestore();
    }
  });
});
