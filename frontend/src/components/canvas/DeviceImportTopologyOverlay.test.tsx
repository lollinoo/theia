import { fireEvent, render, screen } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';

import type { DeviceImportTopologyRunSnapshot } from '../../api/deviceImport';
import { DeviceImportTopologyOverlay } from './DeviceImportTopologyOverlay';

const snapshot: DeviceImportTopologyRunSnapshot = {
  run: {
    id: 'run-1',
    map_id: 'map-1',
    file_digest: 'sha256:file',
    layout_scope: 'preserve',
    state: 'discovering',
    auto_layout_allowed: true,
    backgrounded: false,
    reconcile_attempts: 0,
    created_at: '2026-07-31T12:00:00Z',
    updated_at: '2026-07-31T12:00:00Z',
  },
  items: [
    {
      device_id: 'device-a',
      state: 'succeeded',
      attempt: 1,
      neighbor_count: 2,
      links_created: 1,
      unresolved_neighbors: 0,
      updated_at: '2026-07-31T12:00:00Z',
    },
    {
      device_id: 'device-b',
      state: 'warning',
      attempt: 1,
      result_code: 'unresolved_neighbors',
      message: 'Some neighbors could not be linked automatically.',
      neighbor_count: 1,
      links_created: 0,
      unresolved_neighbors: 1,
      updated_at: '2026-07-31T12:00:00Z',
    },
    {
      device_id: 'device-c',
      state: 'running',
      attempt: 1,
      neighbor_count: 0,
      links_created: 0,
      unresolved_neighbors: 0,
      updated_at: '2026-07-31T12:00:00Z',
    },
  ],
};

const progress = {
  total: 3,
  completed: 2,
  running: 1,
  warnings: 1,
  failed: 0,
  neighbors: 3,
  linksCreated: 1,
  unresolved: 1,
};

describe('DeviceImportTopologyOverlay', () => {
  it('keeps an initial run-lookup failure visible and retryable', () => {
    const onRefresh = vi.fn();
    render(
      <DeviceImportTopologyOverlay
        snapshot={null}
        phase={null}
        progress={{
          total: 0,
          completed: 0,
          running: 0,
          warnings: 0,
          failed: 0,
          neighbors: 0,
          linksCreated: 0,
          unresolved: 0,
        }}
        applyingLayout={false}
        error="Could not check active topology imports"
        deviceNames={new Map()}
        onContinue={vi.fn()}
        onRetry={vi.fn()}
        onConfigureDevice={vi.fn()}
        onCreateManualLink={vi.fn()}
        onRefresh={onRefresh}
      />,
    );

    expect(screen.getByRole('alert')).toHaveTextContent('Could not check active topology imports');
    fireEvent.click(screen.getByRole('button', { name: 'Try again' }));
    expect(onRefresh).toHaveBeenCalledOnce();
  });

  it('shows explicit phases, progress, and non-blocking partial-map action', () => {
    const onContinue = vi.fn();
    render(
      <DeviceImportTopologyOverlay
        snapshot={snapshot}
        phase="discovery"
        progress={progress}
        applyingLayout={false}
        error={null}
        deviceNames={new Map([['device-b', 'Distribution switch']])}
        onContinue={onContinue}
        onRetry={vi.fn()}
        onConfigureDevice={vi.fn()}
        onCreateManualLink={vi.fn()}
        onRefresh={vi.fn()}
      />,
    );

    expect(screen.getByText('Discovering LLDP/CDP neighbors')).toBeInTheDocument();
    expect(screen.getByText('2 of 3 devices checked')).toBeInTheDocument();
    expect(screen.getByText('Discovery')).toHaveAttribute('aria-current', 'step');
    fireEvent.click(screen.getByRole('button', { name: 'Continue with partial map' }));
    expect(onContinue).toHaveBeenCalledOnce();
  });

  it('keeps warning diagnostics actionable after discovery', () => {
    const onRetry = vi.fn();
    const onConfigureDevice = vi.fn();
    const onCreateManualLink = vi.fn();
    render(
      <DeviceImportTopologyOverlay
        snapshot={{
          ...snapshot,
          run: { ...snapshot.run, state: 'ready_for_layout' },
        }}
        phase="layout"
        progress={{ ...progress, running: 0, completed: 3 }}
        applyingLayout={false}
        error={null}
        deviceNames={new Map([['device-b', 'Distribution switch']])}
        onContinue={vi.fn()}
        onRetry={onRetry}
        onConfigureDevice={onConfigureDevice}
        onCreateManualLink={onCreateManualLink}
        onRefresh={vi.fn()}
      />,
    );

    expect(screen.getByText('Distribution switch')).toBeInTheDocument();
    expect(
      screen.getByText('Some neighbors could not be linked automatically.'),
    ).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Retry affected devices' }));
    fireEvent.click(screen.getByRole('button', { name: 'Inspect device' }));
    fireEvent.click(screen.getByRole('button', { name: 'Take manual control and create link' }));
    expect(onRetry).toHaveBeenCalledWith(['device-b']);
    expect(onConfigureDevice).toHaveBeenCalledWith('device-b');
    expect(onCreateManualLink).toHaveBeenCalledOnce();
  });

  it('explains that unresolved results require a decision before layout starts', () => {
    const onContinue = vi.fn();
    render(
      <DeviceImportTopologyOverlay
        snapshot={{
          ...snapshot,
          run: { ...snapshot.run, state: 'ready_for_layout' },
        }}
        phase="layout"
        progress={{ ...progress, running: 0, completed: 3 }}
        applyingLayout={false}
        error={null}
        deviceNames={new Map([['device-b', 'Distribution switch']])}
        onContinue={onContinue}
        onRetry={vi.fn()}
        onConfigureDevice={vi.fn()}
        onCreateManualLink={vi.fn()}
        onRefresh={vi.fn()}
      />,
    );

    expect(screen.getByText('Review required before layout')).toBeInTheDocument();
    expect(
      screen.getByText(
        'Review the unresolved discovery result, retry it, or apply the deterministic layout with the partial topology.',
      ),
    ).toBeInTheDocument();
    expect(screen.getByText('Manual changes end automatic layout.')).toBeInTheDocument();
    expect(
      screen.getByRole('button', { name: 'Take manual control and create link' }),
    ).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Apply layout with partial results' }));
    expect(onContinue).toHaveBeenCalledOnce();
  });

  it('disables conflicting decisions while an affected-device retry is pending', () => {
    render(
      <DeviceImportTopologyOverlay
        snapshot={{
          ...snapshot,
          run: { ...snapshot.run, state: 'ready_for_layout' },
        }}
        phase="layout"
        progress={{ ...progress, running: 0, completed: 3 }}
        applyingLayout={false}
        retryPending
        error={null}
        deviceNames={new Map([['device-b', 'Distribution switch']])}
        onContinue={vi.fn()}
        onRetry={vi.fn()}
        onConfigureDevice={vi.fn()}
        onCreateManualLink={vi.fn()}
        onRefresh={vi.fn()}
      />,
    );

    expect(screen.getByRole('button', { name: 'Retrying affected devices…' })).toBeDisabled();
    expect(
      screen.getByRole('button', { name: 'Apply layout with partial results' }),
    ).toBeDisabled();
    expect(
      screen.getByRole('button', { name: 'Take manual control and create link' }),
    ).toBeDisabled();
  });

  it('shows a compact background status after continuing', () => {
    render(
      <DeviceImportTopologyOverlay
        snapshot={{ ...snapshot, run: { ...snapshot.run, backgrounded: true } }}
        phase="discovery"
        progress={progress}
        applyingLayout={false}
        error={null}
        deviceNames={new Map()}
        onContinue={vi.fn()}
        onRetry={vi.fn()}
        onConfigureDevice={vi.fn()}
        onCreateManualLink={vi.fn()}
        onRefresh={vi.fn()}
      />,
    );

    expect(screen.getByTestId('topology-bootstrap-background-status')).toHaveTextContent(
      'Topology discovery continues in the background',
    );
    const pulseDot = screen
      .getByTestId('topology-bootstrap-background-status')
      .querySelector('.animate-pulse');
    expect(pulseDot).not.toBeNull();
    expect(pulseDot?.className).toContain('motion-reduce:animate-none');
    expect(screen.queryByRole('button', { name: 'Continue with partial map' })).toBeNull();
  });

  it('keeps the full layout modal visible after partial results are accepted', () => {
    render(
      <DeviceImportTopologyOverlay
        snapshot={{
          ...snapshot,
          run: {
            ...snapshot.run,
            state: 'ready_for_layout',
            backgrounded: true,
          },
        }}
        phase="layout"
        progress={{ ...progress, running: 0, completed: 3 }}
        applyingLayout
        error={null}
        deviceNames={new Map([['device-b', 'Distribution switch']])}
        onContinue={vi.fn()}
        onRetry={vi.fn()}
        onConfigureDevice={vi.fn()}
        onCreateManualLink={vi.fn()}
        onRefresh={vi.fn()}
      />,
    );

    expect(screen.getByTestId('topology-bootstrap-overlay')).toBeInTheDocument();
    expect(screen.getByText('Organizing map layout')).toBeInTheDocument();
    expect(screen.queryByTestId('topology-bootstrap-background-status')).toBeNull();
  });

  it('keeps a durable reconciliation failure actionable for manual recovery', () => {
    const onContinue = vi.fn();
    render(
      <DeviceImportTopologyOverlay
        snapshot={{
          ...snapshot,
          run: {
            ...snapshot.run,
            state: 'failed',
            failure_code: 'persistence_failed',
            failure_message: 'Automatic link creation could not complete.',
            failure_reference: 'safe-reference',
            reconcile_attempts: 2,
          },
        }}
        phase="links"
        progress={{ ...progress, running: 0, completed: 3 }}
        applyingLayout={false}
        error={null}
        deviceNames={new Map()}
        onContinue={onContinue}
        onRetry={vi.fn()}
        onConfigureDevice={vi.fn()}
        onCreateManualLink={vi.fn()}
        onRefresh={vi.fn()}
      />,
    );

    expect(screen.getByText('Automatic link creation needs attention')).toBeInTheDocument();
    expect(screen.getByText('Reference: safe-reference')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Continue with manual map' }));
    expect(onContinue).toHaveBeenCalledOnce();
  });
});
