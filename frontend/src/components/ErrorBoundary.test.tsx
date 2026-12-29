/**
 * Exercises ErrorBoundary recovery behavior for render and dynamic-import failures.
 */
import { fireEvent, render, screen } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { ErrorBoundary } from './ErrorBoundary';

function ExplodingChild({
  shouldThrow,
  message = 'Render boom',
}: {
  shouldThrow: boolean;
  message?: string;
}) {
  if (shouldThrow) {
    throw new Error(message);
  }
  return <div data-testid="healthy-child">Healthy content</div>;
}

describe('ErrorBoundary', () => {
  let consoleErrorSpy: ReturnType<typeof vi.spyOn>;

  beforeEach(() => {
    consoleErrorSpy = vi.spyOn(console, 'error').mockImplementation(() => {});
  });

  afterEach(() => {
    consoleErrorSpy.mockRestore();
  });

  it('renders children normally when no error is thrown', () => {
    render(
      <ErrorBoundary label="Devices">
        <ExplodingChild shouldThrow={false} />
      </ErrorBoundary>,
    );

    expect(screen.getByTestId('healthy-child')).toHaveTextContent('Healthy content');
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
  });

  it('catches subtree errors, displays accessible fallback, and recovers on Retry', () => {
    const onReset = vi.fn();
    let shouldThrow = true;

    function ToggleableChild() {
      return <ExplodingChild shouldThrow={shouldThrow} message="Unexpected widget crash" />;
    }

    render(
      <ErrorBoundary label="Topology Hub" onReset={onReset}>
        <ToggleableChild />
      </ErrorBoundary>,
    );

    const alert = screen.getByRole('alert');
    expect(alert).toHaveTextContent('Unable to display Topology Hub');
    expect(alert).toHaveTextContent('Unexpected widget crash');
    expect(screen.getByRole('button', { name: 'Reload page' })).toBeInTheDocument();

    shouldThrow = false;
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }));

    expect(onReset).toHaveBeenCalledTimes(1);
    expect(screen.getByTestId('healthy-child')).toHaveTextContent('Healthy content');
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
  });

  it('shows deployment-friendly copy for dynamic chunk import failures', () => {
    render(
      <ErrorBoundary label="Settings">
        <ExplodingChild
          shouldThrow
          message="Failed to fetch dynamically imported module: https://theia.local/assets/UserSettings.js"
        />
      </ErrorBoundary>,
    );

    expect(screen.getByRole('alert')).toHaveTextContent(
      'A newer version of Theia may have been deployed or the network connection was interrupted.',
    );
  });

  it('automatically resets error state when resetKey changes', () => {
    const { rerender } = render(
      <ErrorBoundary label="topology canvas" resetKey="map-1">
        <ExplodingChild shouldThrow />
      </ErrorBoundary>,
    );

    expect(screen.getByRole('alert')).toBeInTheDocument();

    rerender(
      <ErrorBoundary label="topology canvas" resetKey="map-2">
        <ExplodingChild shouldThrow={false} />
      </ErrorBoundary>,
    );

    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
    expect(screen.getByTestId('healthy-child')).toHaveTextContent('Healthy content');
  });
});
