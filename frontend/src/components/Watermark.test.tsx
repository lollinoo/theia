/**
 * Exercises watermark component behavior so refactors preserve the documented contract.
 */
import { render, screen } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import type { Area } from '../types/api';
import { Watermark } from './Watermark';

function mockArea(overrides: Partial<Area> = {}): Area {
  return {
    id: 'area-1',
    name: 'Backbone',
    description: 'Core backbone area',
    color: '#00E676',
    device_count: 10,
    created_at: '2026-01-01T00:00:00Z',
    updated_at: '2026-01-01T00:00:00Z',
    ...overrides,
  };
}

describe('Watermark', () => {
  it('renders GLOBAL TOPOLOGY when selectedAreaId is null on canvas view', () => {
    render(<Watermark activeView="canvas" selectedAreaId={null} areas={[mockArea()]} />);
    expect(screen.getByText('GLOBAL TOPOLOGY')).toBeDefined();
  });

  it('renders the current map name as italic secondary context', () => {
    render(
      <Watermark
        activeView="canvas"
        selectedAreaId={null}
        areas={[mockArea()]}
        mapName="Backbone map"
      />,
    );

    const mapLabel = screen.getByText('Backbone map');
    expect(mapLabel).toBeDefined();
    expect(mapLabel.className).toContain('italic');
  });

  it('renders area name uppercase when selectedAreaId matches an area', () => {
    const areas = [mockArea(), mockArea({ id: 'area-2', name: 'Distribution' })];
    render(<Watermark activeView="canvas" selectedAreaId="area-2" areas={areas} />);
    expect(screen.getByText('DISTRIBUTION')).toBeDefined();
  });

  it('renders nothing on hub view', () => {
    const { container } = render(
      <Watermark activeView="hub" selectedAreaId={null} areas={[mockArea()]} />,
    );
    expect(container.firstChild).toBeNull();
  });

  it('renders nothing on dashboard view', () => {
    const { container } = render(
      <Watermark activeView="dashboard" selectedAreaId={null} areas={[mockArea()]} />,
    );
    expect(container.firstChild).toBeNull();
  });

  it('renders nothing while canvas interaction chrome is hidden', () => {
    const { container } = render(
      <Watermark activeView="canvas" selectedAreaId={null} areas={[mockArea()]} hidden />,
    );
    expect(container.firstChild).toBeNull();
  });

  it('has pointer-events-none and aria-hidden attributes', () => {
    const { container } = render(
      <Watermark activeView="canvas" selectedAreaId={null} areas={[]} />,
    );
    const wrapper = container.firstChild as HTMLElement;
    expect(wrapper.className).toContain('pointer-events-none');
    expect(wrapper.getAttribute('aria-hidden')).toBe('true');
  });

  it('uses canvas-relative positioning classes near minimap by default', () => {
    const { container } = render(
      <Watermark activeView="canvas" selectedAreaId={null} areas={[]} />,
    );
    const wrapper = container.firstChild as HTMLElement;
    expect(wrapper.className).toContain('absolute');
    expect(wrapper.className).not.toContain('fixed');
    expect(wrapper.className).toContain('bottom-[calc(11.5rem+env(safe-area-inset-bottom))]');
    expect(wrapper.className).toContain('sm:bottom-[184px]');
    expect(wrapper.className).not.toContain('bottom-[calc(8rem+env(safe-area-inset-bottom))]');
    expect(wrapper.className).not.toContain('bottom-[calc(15.5rem+env(safe-area-inset-bottom))]');
    expect(wrapper.className).not.toContain('sm:bottom-[136px]');
    expect(wrapper.className).toContain('right-4');
  });

  it('moves to the lower-right corner in compact canvas chrome mode', () => {
    const { container } = render(
      <Watermark activeView="canvas" selectedAreaId={null} areas={[]} compact />,
    );
    const wrapper = container.firstChild as HTMLElement;
    expect(wrapper.className).toContain('absolute');
    expect(wrapper.className).not.toContain('fixed');
    expect(wrapper.className).toContain('bottom-[calc(1rem+env(safe-area-inset-bottom))]');
    expect(wrapper.className).not.toContain('bottom-[calc(8rem+env(safe-area-inset-bottom))]');
    expect(wrapper.className).not.toContain('bottom-[calc(11.5rem+env(safe-area-inset-bottom))]');
    expect(wrapper.className).not.toContain('bottom-[calc(15.5rem+env(safe-area-inset-bottom))]');
    expect(wrapper.className).not.toContain('sm:bottom-[136px]');
    expect(wrapper.className).not.toContain('sm:bottom-[184px]');
    expect(wrapper.className).toContain('right-4');
  });

  it('is wrapped in React.memo to skip redundant parent re-renders', () => {
    expect((Watermark as unknown as { $$typeof?: symbol }).$$typeof).toBe(Symbol.for('react.memo'));
  });
});
