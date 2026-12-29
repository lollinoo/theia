/**
 * Exercises duplicate map dialog topology hub behavior so refactors preserve the documented contract.
 */
import { fireEvent, render, screen } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import type { CanvasMap } from '../../types/api';
import { DuplicateMapDialog } from './DuplicateMapDialog';

function mockMap(overrides: Partial<CanvasMap> = {}): CanvasMap {
  return {
    id: 'map-1',
    name: 'Backbone',
    description: '',
    source_area_id: 'area-1',
    filter: { area_id: 'area-1' },
    is_default: false,
    device_count: 6,
    link_count: 3,
    position_count: 6,
    created_at: '2026-01-01T00:00:00Z',
    updated_at: '2026-01-02T00:00:00Z',
    ...overrides,
  };
}

describe('DuplicateMapDialog', () => {
  it('renders source map name and map name field when open', () => {
    render(
      <DuplicateMapDialog
        open={true}
        sourceMap={mockMap()}
        onDuplicate={vi.fn()}
        onClose={vi.fn()}
      />,
    );

    expect(screen.getByRole('dialog')).toBeInTheDocument();
    expect(screen.getByLabelText('Map name')).toBeInTheDocument();
    expect(screen.getByText('Backbone')).toBeInTheDocument();
  });

  it('does not render when closed', () => {
    render(
      <DuplicateMapDialog
        open={false}
        sourceMap={mockMap()}
        onDuplicate={vi.fn()}
        onClose={vi.fn()}
      />,
    );

    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
  });

  it('submits name and source map context', () => {
    const sourceMap = mockMap();
    const onDuplicate = vi.fn();

    render(
      <DuplicateMapDialog
        open={true}
        sourceMap={sourceMap}
        onDuplicate={onDuplicate}
        onClose={vi.fn()}
      />,
    );

    fireEvent.change(screen.getByLabelText('Map name'), {
      target: { value: 'Backbone Copy' },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Duplicate map' }));

    expect(onDuplicate).toHaveBeenCalledWith({
      name: 'Backbone Copy',
      sourceMap,
    });
  });

  it('cancel and close controls call onClose', () => {
    const onClose = vi.fn();

    render(
      <DuplicateMapDialog
        open={true}
        sourceMap={mockMap()}
        onDuplicate={vi.fn()}
        onClose={onClose}
      />,
    );

    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
    fireEvent.click(screen.getByRole('button', { name: 'Close duplicate map dialog' }));

    expect(onClose).toHaveBeenCalledTimes(2);
  });

  it('closes on Escape when idle, locks controls while submitting, renders inline errors, and keeps input across sourceMap refreshes', () => {
    const onClose = vi.fn();
    const onDuplicate = vi.fn();
    const sourceMap = mockMap({ id: 'map-1', name: 'Backbone' });

    const { rerender } = render(
      <DuplicateMapDialog
        open={true}
        sourceMap={sourceMap}
        onDuplicate={onDuplicate}
        onClose={onClose}
      />,
    );

    fireEvent.change(screen.getByLabelText('Map name'), {
      target: { value: 'Custom Duplicate' },
    });

    // Background refresh provides a fresh object with the same id; typed input must not reset.
    rerender(
      <DuplicateMapDialog
        open={true}
        sourceMap={mockMap({ id: 'map-1', name: 'Backbone', device_count: 10 })}
        onDuplicate={onDuplicate}
        onClose={onClose}
      />,
    );
    expect(screen.getByLabelText('Map name')).toHaveValue('Custom Duplicate');

    fireEvent.keyDown(document, { key: 'Escape' });
    expect(onClose).toHaveBeenCalledTimes(1);

    rerender(
      <DuplicateMapDialog
        open={true}
        sourceMap={sourceMap}
        submitting={true}
        error="Duplicate failed"
        onDuplicate={onDuplicate}
        onClose={onClose}
      />,
    );

    expect(screen.getByRole('alert')).toHaveTextContent('Duplicate failed');
    expect(screen.getByRole('button', { name: 'Duplicating...' })).toBeDisabled();
    expect(screen.getByRole('button', { name: 'Cancel' })).toBeDisabled();
    fireEvent.keyDown(document, { key: 'Escape' });
    expect(onClose).toHaveBeenCalledTimes(1);
    fireEvent.submit(screen.getByLabelText('Map name').closest('form')!);
    expect(onDuplicate).not.toHaveBeenCalled();
  });
});
