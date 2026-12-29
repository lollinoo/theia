/**
 * Exercises create map dialog topology hub behavior so refactors preserve the documented contract.
 */
import { fireEvent, render, screen } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import type { Area } from '../../types/api';
import { CreateMapDialog } from './CreateMapDialog';

function mockArea(overrides: Partial<Area> = {}): Area {
  return {
    id: 'area-1',
    name: 'Backbone',
    description: '',
    color: '#2979FF',
    device_count: 4,
    created_at: '2026-01-01T00:00:00Z',
    updated_at: '2026-01-02T00:00:00Z',
    ...overrides,
  };
}

describe('CreateMapDialog', () => {
  it('renders the map name field when open', () => {
    render(
      <CreateMapDialog open={true} sourceArea={mockArea()} onCreate={vi.fn()} onClose={vi.fn()} />,
    );

    expect(screen.getByRole('dialog')).toBeInTheDocument();
    expect(screen.getByLabelText('Map name')).toBeInTheDocument();
    expect(screen.getByText('Backbone')).toBeInTheDocument();
  });

  it('does not render when closed', () => {
    render(
      <CreateMapDialog open={false} sourceArea={mockArea()} onCreate={vi.fn()} onClose={vi.fn()} />,
    );

    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
  });

  it('submits name and source area context', () => {
    const area = mockArea();
    const onCreate = vi.fn();

    render(<CreateMapDialog open={true} sourceArea={area} onCreate={onCreate} onClose={vi.fn()} />);

    fireEvent.change(screen.getByLabelText('Map name'), {
      target: { value: 'Backbone Saved Map' },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Create map' }));

    expect(onCreate).toHaveBeenCalledWith({
      name: 'Backbone Saved Map',
      sourceArea: area,
    });
  });

  it('cancel and close controls call onClose', () => {
    const onClose = vi.fn();

    render(
      <CreateMapDialog open={true} sourceArea={mockArea()} onCreate={vi.fn()} onClose={onClose} />,
    );

    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
    fireEvent.click(screen.getByRole('button', { name: 'Close create map dialog' }));

    expect(onClose).toHaveBeenCalledTimes(2);
  });

  it('closes on Escape when idle, locks controls while submitting, renders inline errors, and keeps input across sourceArea refreshes', () => {
    const onClose = vi.fn();
    const onCreate = vi.fn();
    const area = mockArea({ id: 'area-1', name: 'Backbone' });

    const { rerender } = render(
      <CreateMapDialog open={true} sourceArea={area} onCreate={onCreate} onClose={onClose} />,
    );

    const input = screen.getByLabelText('Map name');
    fireEvent.change(input, { target: { value: 'Custom Typed Name' } });

    // Background refresh yields a new Area object with the same id; typed input must stay intact.
    rerender(
      <CreateMapDialog
        open={true}
        sourceArea={mockArea({ id: 'area-1', name: 'Backbone', device_count: 9 })}
        onCreate={onCreate}
        onClose={onClose}
      />,
    );
    expect(screen.getByLabelText('Map name')).toHaveValue('Custom Typed Name');

    fireEvent.keyDown(document, { key: 'Escape' });
    expect(onClose).toHaveBeenCalledTimes(1);

    rerender(
      <CreateMapDialog
        open={true}
        sourceArea={area}
        submitting={true}
        error="Map name already exists"
        onCreate={onCreate}
        onClose={onClose}
      />,
    );

    expect(screen.getByRole('alert')).toHaveTextContent('Map name already exists');
    expect(screen.getByRole('button', { name: 'Creating...' })).toBeDisabled();
    expect(screen.getByRole('button', { name: 'Cancel' })).toBeDisabled();
    fireEvent.keyDown(document, { key: 'Escape' });
    expect(onClose).toHaveBeenCalledTimes(1);
    fireEvent.submit(screen.getByLabelText('Map name').closest('form')!);
    expect(onCreate).not.toHaveBeenCalled();
  });
});
