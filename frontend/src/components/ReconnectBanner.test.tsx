/**
 * Exercises ReconnectBanner component behavior so hidden state avoids perpetual animations and announces reconnect status accessibly.
 */
import { render, screen } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { ReconnectBanner } from './ReconnectBanner';

describe('ReconnectBanner', () => {
  it('stays mounted as an empty live region without spin animation or backdrop blur when hidden', () => {
    const { container } = render(<ReconnectBanner visible={false} />);

    const banner = screen.getByTestId('reconnect-banner');
    expect(banner).toHaveAttribute('role', 'status');
    expect(banner).toHaveAttribute('aria-live', 'polite');
    expect(banner).toHaveAttribute('aria-hidden', 'true');
    expect(banner.className).toContain('opacity-0');
    expect(banner.className).not.toContain('backdrop-blur');
    expect(container.querySelector('.animate-spin')).toBeNull();
    expect(screen.queryByText('Reconnecting...')).not.toBeInTheDocument();
  });

  it('renders spinner with reduced-motion support, hairline warning border, and non-conflicting transition utilities when visible', () => {
    const { container } = render(<ReconnectBanner visible={true} />);

    const banner = screen.getByTestId('reconnect-banner');
    expect(banner).toHaveAttribute('role', 'status');
    expect(banner).toHaveAttribute('aria-live', 'polite');
    expect(banner).toHaveAttribute('aria-hidden', 'false');
    expect(banner.className).toContain('opacity-100');
    expect(banner.className).toContain('border-warning/50');
    expect(banner.className).toContain(
      'transition-[color,background-color,border-color,opacity] duration-200',
    );
    expect(banner.className).not.toContain('transition-colors');
    expect(banner.className).not.toContain('transition-opacity');

    const spinner = container.querySelector('.animate-spin');
    expect(spinner).not.toBeNull();
    expect(spinner?.className).toContain('motion-reduce:animate-none');
    expect(screen.getByText('Reconnecting...')).toBeInTheDocument();
  });
});
