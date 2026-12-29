/**
 * Provides bridge requests utility behavior shared by frontend workflows.
 * Keeps non-UI policy and formatting rules reusable across components.
 */
export const BRIDGE_REQUEST_TIMEOUT_MS = 5_000;

/** Defines bridge health timeout message constants and helper contracts for the shared frontend utility layer. */
export const BRIDGE_HEALTH_TIMEOUT_MESSAGE =
  'WinBox bridge health check timed out. Check that the local bridge is running.';
/** Defines bridge health unreachable message constants and helper contracts for the shared frontend utility layer. */
export const BRIDGE_HEALTH_UNREACHABLE_MESSAGE =
  'WinBox bridge is unreachable. Check that the local bridge is running.';
/** Defines bridge launch timeout message constants and helper contracts for the shared frontend utility layer. */
export const BRIDGE_LAUNCH_TIMEOUT_MESSAGE =
  'WinBox launch request timed out. Check that the local bridge is running.';
/** Defines bridge launch unreachable message constants and helper contracts for the shared frontend utility layer. */
export const BRIDGE_LAUNCH_UNREACHABLE_MESSAGE =
  'WinBox bridge is unreachable. Check that the local bridge is running.';

/** Dedicated error thrown exclusively when the internal bridge request timeout expires. */
export class BridgeTimeoutError extends Error {
  constructor(message = 'WinBox bridge request timed out') {
    super(message);
    this.name = 'BridgeTimeoutError';
  }
}

function toAbortError(reason: unknown): unknown {
  if (
    reason instanceof Error ||
    (typeof DOMException !== 'undefined' && reason instanceof DOMException)
  ) {
    return reason;
  }
  const message = typeof reason === 'string' && reason ? reason : 'The operation was aborted.';
  if (typeof DOMException !== 'undefined') {
    return new DOMException(message, 'AbortError');
  }
  const error = new Error(message);
  error.name = 'AbortError';
  return error;
}

/**
 * Fetches a local WinBox bridge endpoint with an internal timeout while composing any
 * caller-provided AbortSignal without overwriting it or leaking unhandled rejections.
 */
export async function fetchBridgeWithTimeout(
  url: string,
  init?: RequestInit,
  timeoutMs: number = BRIDGE_REQUEST_TIMEOUT_MS,
): Promise<Response> {
  const controller = new AbortController();
  const callerSignal = init?.signal ?? undefined;
  let timedOut = false;

  return await new Promise<Response>((resolve, reject) => {
    let settled = false;
    let timeoutId: number | undefined;

    const cleanup = () => {
      if (timeoutId !== undefined) {
        window.clearTimeout(timeoutId);
        timeoutId = undefined;
      }
      callerSignal?.removeEventListener('abort', onCallerAbort);
    };

    const settleResolve = (response: Response) => {
      if (settled) return;
      settled = true;
      cleanup();
      resolve(response);
    };

    const settleReject = (error: unknown) => {
      if (settled) return;
      settled = true;
      cleanup();
      reject(error);
    };

    const onCallerAbort = () => {
      controller.abort(callerSignal?.reason);
      settleReject(toAbortError(callerSignal?.reason));
    };

    if (callerSignal) {
      if (callerSignal.aborted) {
        controller.abort(callerSignal.reason);
        settleReject(toAbortError(callerSignal.reason));
        return;
      }
      callerSignal.addEventListener('abort', onCallerAbort, { once: true });
    }

    timeoutId = window.setTimeout(() => {
      timedOut = true;
      controller.abort();
      settleReject(new BridgeTimeoutError());
    }, timeoutMs);

    let fetchPromise: Promise<Response>;
    try {
      fetchPromise = fetch(url, { ...init, signal: controller.signal });
    } catch (error) {
      settleReject(error);
      return;
    }

    fetchPromise.then(
      (response) => settleResolve(response),
      (error: unknown) => {
        if (timedOut) {
          settleReject(new BridgeTimeoutError());
        } else {
          settleReject(error);
        }
      },
    );
  });
}

/** Returns true only when an error originated from fetchBridgeWithTimeout's timeout timer. */
export function isBridgeTimeoutError(error: unknown): boolean {
  return error instanceof BridgeTimeoutError;
}

/** Returns bridge health error message for the shared frontend utility layer. */
export function getBridgeHealthErrorMessage(error: unknown): string {
  if (isBridgeTimeoutError(error)) {
    return BRIDGE_HEALTH_TIMEOUT_MESSAGE;
  }
  return BRIDGE_HEALTH_UNREACHABLE_MESSAGE;
}

/** Returns bridge launch error message for the shared frontend utility layer. */
export function getBridgeLaunchErrorMessage(error: unknown): string {
  if (isBridgeTimeoutError(error)) {
    return BRIDGE_LAUNCH_TIMEOUT_MESSAGE;
  }
  return BRIDGE_LAUNCH_UNREACHABLE_MESSAGE;
}
