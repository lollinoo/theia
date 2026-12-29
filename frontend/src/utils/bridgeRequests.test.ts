/**
 * Exercises bridge request timeout and AbortSignal composition behavior.
 */
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import {
  BRIDGE_HEALTH_TIMEOUT_MESSAGE,
  BRIDGE_HEALTH_UNREACHABLE_MESSAGE,
  BRIDGE_LAUNCH_TIMEOUT_MESSAGE,
  BRIDGE_LAUNCH_UNREACHABLE_MESSAGE,
  BridgeTimeoutError,
  fetchBridgeWithTimeout,
  getBridgeHealthErrorMessage,
  getBridgeLaunchErrorMessage,
  isBridgeTimeoutError,
} from './bridgeRequests';

describe('bridgeRequests', () => {
  beforeEach(() => {
    vi.useFakeTimers();
    vi.stubGlobal('fetch', vi.fn());
  });

  afterEach(() => {
    vi.useRealTimers();
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
  });

  it('resolves response and clears the timeout timer on success', async () => {
    const response = { ok: true } as Response;
    vi.mocked(fetch).mockResolvedValueOnce(response);

    const result = await fetchBridgeWithTimeout('http://localhost:1337/health', undefined, 5000);

    expect(result).toBe(response);
    expect(vi.getTimerCount()).toBe(0);
  });

  it('composes caller AbortSignal without overwriting it and does not classify external aborts as timeouts', async () => {
    const callerController = new AbortController();
    let passedSignal: AbortSignal | undefined;

    vi.mocked(fetch).mockImplementationOnce((_input, init) => {
      passedSignal = init?.signal ?? undefined;
      return new Promise<Response>((_resolve, reject) => {
        passedSignal?.addEventListener('abort', () => {
          reject(new DOMException('Aborted', 'AbortError'));
        });
      });
    });

    const promise = fetchBridgeWithTimeout(
      'http://localhost:1337/health',
      { signal: callerController.signal },
      5000,
    );

    expect(passedSignal).toBeDefined();
    expect(passedSignal?.aborted).toBe(false);

    callerController.abort();

    let caught: unknown;
    try {
      await promise;
    } catch (error) {
      caught = error;
    }

    expect(passedSignal?.aborted).toBe(true);
    expect(isBridgeTimeoutError(caught)).toBe(false);
    expect(getBridgeHealthErrorMessage(caught)).toBe(BRIDGE_HEALTH_UNREACHABLE_MESSAGE);
    expect(getBridgeLaunchErrorMessage(caught)).toBe(BRIDGE_LAUNCH_UNREACHABLE_MESSAGE);
    expect(vi.getTimerCount()).toBe(0);
  });

  it('rejects immediately without calling fetch when caller signal is already aborted', async () => {
    const callerController = new AbortController();
    callerController.abort();

    let caught: unknown;
    try {
      await fetchBridgeWithTimeout(
        'http://localhost:1337/health',
        { signal: callerController.signal },
        5000,
      );
    } catch (error) {
      caught = error;
    }

    expect(fetch).not.toHaveBeenCalled();
    expect(isBridgeTimeoutError(caught)).toBe(false);
    expect(vi.getTimerCount()).toBe(0);
  });

  it('throws BridgeTimeoutError and aborts internal signal when timeout expires without unhandled rejections', async () => {
    let passedSignal: AbortSignal | undefined;
    let rejectFetch!: (reason?: unknown) => void;

    vi.mocked(fetch).mockImplementationOnce((_input, init) => {
      passedSignal = init?.signal ?? undefined;
      return new Promise<Response>((_resolve, reject) => {
        rejectFetch = reject;
      });
    });

    const promise = fetchBridgeWithTimeout('http://localhost:1337/launch', { method: 'POST' }, 250);
    const assertion = expect(promise).rejects.toBeInstanceOf(BridgeTimeoutError);

    await vi.advanceTimersByTimeAsync(250);
    await assertion;

    expect(passedSignal?.aborted).toBe(true);

    // Late rejection from the aborted fetch must be safely swallowed.
    rejectFetch(new DOMException('Late abort', 'AbortError'));
    await Promise.resolve();

    const timeoutErr = new BridgeTimeoutError();
    expect(isBridgeTimeoutError(timeoutErr)).toBe(true);
    expect(getBridgeHealthErrorMessage(timeoutErr)).toBe(BRIDGE_HEALTH_TIMEOUT_MESSAGE);
    expect(getBridgeLaunchErrorMessage(timeoutErr)).toBe(BRIDGE_LAUNCH_TIMEOUT_MESSAGE);
  });

  it('does not misclassify a standalone AbortError from fetch as a bridge timeout', async () => {
    const abortError = new DOMException('Cancelled externally', 'AbortError');
    vi.mocked(fetch).mockRejectedValueOnce(abortError);

    let caught: unknown;
    try {
      await fetchBridgeWithTimeout('http://localhost:1337/health', undefined, 5000);
    } catch (error) {
      caught = error;
    }

    expect(caught).toBe(abortError);
    expect(isBridgeTimeoutError(caught)).toBe(false);
    expect(getBridgeHealthErrorMessage(caught)).toBe(BRIDGE_HEALTH_UNREACHABLE_MESSAGE);
  });
});
