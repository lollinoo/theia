/**
 * Exercises context menu component behavior so refactors preserve the documented contract.
 */
import { fireEvent, render, screen } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import type { ContextMenuItem } from './ContextMenu';
import { ContextMenu } from './ContextMenu';

const defaultPosition = { x: 100, y: 100 };
const defaultOnClose = vi.fn();

describe('ContextMenu', () => {
  it('renders icon span with material-symbols-rounded class when item has icon prop', () => {
    const items: ContextMenuItem[] = [
      { label: 'Open Terminal', onClick: vi.fn(), icon: 'terminal' },
    ];
    const { container } = render(
      <ContextMenu items={items} position={defaultPosition} onClose={defaultOnClose} />,
    );
    const iconSpan = container.querySelector('.material-symbols-rounded');
    expect(iconSpan).not.toBeNull();
    expect(iconSpan?.textContent).toBe('terminal');
  });

  it('renders separator div with bg-outline class when item has separator: true', () => {
    const items: ContextMenuItem[] = [
      { label: 'Copy', onClick: vi.fn() },
      { label: 'Delete', onClick: vi.fn(), separator: true },
    ];
    const { container } = render(
      <ContextMenu items={items} position={defaultPosition} onClose={defaultOnClose} />,
    );
    const separators = container.querySelectorAll('.bg-outline');
    expect(separators.length).toBeGreaterThanOrEqual(1);
  });

  it('renders danger items with text-critical class on both icon and label', () => {
    const items: ContextMenuItem[] = [
      { label: 'Delete Device', onClick: vi.fn(), variant: 'danger', icon: 'delete' },
    ];
    const { container } = render(
      <ContextMenu items={items} position={defaultPosition} onClose={defaultOnClose} />,
    );
    const iconSpan = container.querySelector('.material-symbols-rounded');
    expect(iconSpan?.className).toContain('text-critical');
    const label = screen.getByText('Delete Device');
    expect(label.className).toContain('text-critical');
  });

  it('has bg-glass-bg and border-glass-border classes on the menu container', () => {
    const items: ContextMenuItem[] = [{ label: 'Edit', onClick: vi.fn() }];
    const { container } = render(
      <ContextMenu items={items} position={defaultPosition} onClose={defaultOnClose} />,
    );
    const menuDiv = container.firstChild as HTMLElement;
    expect(menuDiv.className).toContain('bg-glass-bg');
    expect(menuDiv.className).toContain('border-glass-border');
  });

  it('renders disabled items with cursor-not-allowed and opacity-40 classes', () => {
    const items: ContextMenuItem[] = [
      { label: 'Disabled Action', onClick: vi.fn(), disabled: true },
    ];
    const { container } = render(
      <ContextMenu items={items} position={defaultPosition} onClose={defaultOnClose} />,
    );
    const button = container.querySelector('button');
    expect(button?.className).toContain('cursor-not-allowed');
    expect(button?.className).toContain('opacity-40');
  });

  it('measures synchronously via useLayoutEffect without re-measuring when fresh equal position objects are passed', () => {
    const rectSpy = vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockReturnValue({
      x: 0,
      y: 0,
      width: 200,
      height: 120,
      top: 0,
      left: 0,
      right: 200,
      bottom: 120,
      toJSON: () => ({}),
    });

    try {
      const items: ContextMenuItem[] = [{ label: 'Edit', onClick: vi.fn() }];
      const { container, rerender } = render(
        <ContextMenu items={items} position={{ x: 100, y: 100 }} onClose={vi.fn()} />,
      );

      const menuDiv = container.firstChild as HTMLElement;
      expect(menuDiv.className).toContain('opacity-100');
      expect(rectSpy).toHaveBeenCalledTimes(1);

      // Re-rendering with a new { x, y } object holding the same coordinates must NOT reflow.
      rerender(<ContextMenu items={items} position={{ x: 100, y: 100 }} onClose={vi.fn()} />);
      expect(rectSpy).toHaveBeenCalledTimes(1);

      // Changing x/y triggers a fresh measurement.
      rerender(<ContextMenu items={items} position={{ x: 140, y: 100 }} onClose={vi.fn()} />);
      expect(rectSpy).toHaveBeenCalledTimes(2);
    } finally {
      rectSpy.mockRestore();
    }
  });

  it('keeps window listeners stable across onClose re-renders while invoking the latest callback', () => {
    const addSpy = vi.spyOn(window, 'addEventListener');
    const removeSpy = vi.spyOn(window, 'removeEventListener');
    const onClose1 = vi.fn();
    const onClose2 = vi.fn();
    const items: ContextMenuItem[] = [{ label: 'Edit', onClick: vi.fn() }];

    try {
      const { rerender } = render(
        <ContextMenu items={items} position={defaultPosition} onClose={onClose1} />,
      );

      const keydownAddsBefore = addSpy.mock.calls.filter(([type]) => type === 'keydown').length;
      const mousedownAddsBefore = addSpy.mock.calls.filter(([type]) => type === 'mousedown').length;

      rerender(<ContextMenu items={items} position={defaultPosition} onClose={onClose2} />);

      expect(addSpy.mock.calls.filter(([type]) => type === 'keydown')).toHaveLength(
        keydownAddsBefore,
      );
      expect(addSpy.mock.calls.filter(([type]) => type === 'mousedown')).toHaveLength(
        mousedownAddsBefore,
      );
      expect(removeSpy.mock.calls.filter(([type]) => type === 'keydown')).toHaveLength(0);
      expect(removeSpy.mock.calls.filter(([type]) => type === 'mousedown')).toHaveLength(0);

      fireEvent.keyDown(window, { key: 'Escape' });
      expect(onClose1).not.toHaveBeenCalled();
      expect(onClose2).toHaveBeenCalledTimes(1);
    } finally {
      addSpy.mockRestore();
      removeSpy.mockRestore();
    }
  });
});
