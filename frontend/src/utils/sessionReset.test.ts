/**
 * Exercises the session-reset handler registry so module caches reliably clear on auth transitions.
 */
import { describe, expect, it, vi } from 'vitest';
import { registerSessionResetHandler, runSessionResetHandlers } from './sessionReset';

describe('sessionReset', () => {
  it('runs all registered handlers and supports unregistration', () => {
    const first = vi.fn();
    const second = vi.fn();

    const unregisterFirst = registerSessionResetHandler(first);
    const unregisterSecond = registerSessionResetHandler(second);

    runSessionResetHandlers();
    expect(first).toHaveBeenCalledTimes(1);
    expect(second).toHaveBeenCalledTimes(1);

    unregisterFirst();
    runSessionResetHandlers();
    expect(first).toHaveBeenCalledTimes(1);
    expect(second).toHaveBeenCalledTimes(2);

    unregisterSecond();
    runSessionResetHandlers();
    expect(second).toHaveBeenCalledTimes(2);
  });

  it('deduplicates identical handler registrations', () => {
    const handler = vi.fn();
    const unregisterA = registerSessionResetHandler(handler);
    const unregisterB = registerSessionResetHandler(handler);

    runSessionResetHandlers();
    expect(handler).toHaveBeenCalledTimes(1);

    unregisterA();
    unregisterB();
  });

  it('isolates exceptions thrown by one handler so remaining handlers still run', () => {
    const throwingHandler = vi.fn(() => {
      throw new Error('cache reset failed');
    });
    const healthyHandler = vi.fn();

    const unregisterThrowing = registerSessionResetHandler(throwingHandler);
    const unregisterHealthy = registerSessionResetHandler(healthyHandler);

    expect(() => runSessionResetHandlers()).not.toThrow();
    expect(throwingHandler).toHaveBeenCalledTimes(1);
    expect(healthyHandler).toHaveBeenCalledTimes(1);

    unregisterThrowing();
    unregisterHealthy();
  });

  it('safely completes when a handler unregisters itself during reset', () => {
    const second = vi.fn();
    let unregisterFirst: (() => void) | null = null;
    const first = vi.fn(() => {
      unregisterFirst?.();
    });

    unregisterFirst = registerSessionResetHandler(first);
    const unregisterSecond = registerSessionResetHandler(second);

    runSessionResetHandlers();
    expect(first).toHaveBeenCalledTimes(1);
    expect(second).toHaveBeenCalledTimes(1);

    runSessionResetHandlers();
    expect(first).toHaveBeenCalledTimes(1);
    expect(second).toHaveBeenCalledTimes(2);

    unregisterSecond();
  });
});
