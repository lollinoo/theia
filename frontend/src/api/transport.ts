/**
 * Provides frontend API helpers for transport endpoints.
 * Keeps request construction and backend response handling out of UI components.
 */
import { ApiHttpError, ServerError, ValidationError } from './errors';

/** Describes the error payload contract used by the frontend API boundary. */
export type ErrorPayload = {
  error?: string;
};

/** Optional request controls forwarded to fetch by shared API transport helpers. */
export interface TransportRequestOptions {
  signal?: AbortSignal;
  timeoutMs?: number;
}

/** Optional controls supported by GET JSON transport requests. */
export type RequestJSONOptions = Pick<RequestInit, 'cache' | 'signal'> & {
  timeoutMs?: number;
};

/** Custom status mapping hooks for throwMappedResponseError. */
export interface MapResponseErrorOptions {
  /** Optional custom handler returning an Error to throw instead of the default mapping. */
  mapStatusError?: (context: {
    path: string;
    status: number;
    errorMessage: string;
    payload: unknown;
  }) => Error | undefined;
  /** Optional prefix used in the fallback ApiHttpError message (defaults to path). */
  messageLabel?: string;
  /** Optional hook invoked on the error instance before throwing (for example payload retention). */
  onError?: <T extends Error>(error: T, payload: unknown) => T;
}

const multipartJSONErrorPayloads = new WeakMap<Error, unknown>();

function retainMultipartJSONErrorPayload<T extends Error>(error: T, payload: unknown): T {
  multipartJSONErrorPayloads.set(error, payload);
  return error;
}

/** Returns the decoded response body retained for a multipart request error. */
export function multipartJSONErrorPayload(error: unknown): unknown | undefined {
  return error instanceof Error ? multipartJSONErrorPayloads.get(error) : undefined;
}

interface RequestSignalScope {
  signal: AbortSignal | undefined;
  cleanup: () => void;
}

/**
 * Combines an optional caller AbortSignal with an optional timeout duration without
 * relying on AbortSignal.any or AbortSignal.timeout availability.
 */
export function createRequestSignal(
  signal?: AbortSignal | null,
  timeoutMs?: number,
): RequestSignalScope {
  const normalizedSignal = signal ?? undefined;
  const hasTimeout = typeof timeoutMs === 'number' && Number.isFinite(timeoutMs) && timeoutMs > 0;
  if (!hasTimeout) {
    return {
      signal: normalizedSignal,
      cleanup: () => {},
    };
  }

  const controller = new AbortController();
  let timerId: ReturnType<typeof setTimeout> | null = null;

  const cleanup = () => {
    if (timerId !== null) {
      clearTimeout(timerId);
      timerId = null;
    }
    if (normalizedSignal) {
      normalizedSignal.removeEventListener('abort', abortFromCaller);
    }
  };

  const abortFromCaller = () => {
    cleanup();
    controller.abort(normalizedSignal?.reason);
  };

  if (normalizedSignal) {
    if (normalizedSignal.aborted) {
      controller.abort(normalizedSignal.reason);
      return {
        signal: controller.signal,
        cleanup: () => {},
      };
    }
    normalizedSignal.addEventListener('abort', abortFromCaller, { once: true });
  }

  timerId = setTimeout(() => {
    timerId = null;
    if (normalizedSignal) {
      normalizedSignal.removeEventListener('abort', abortFromCaller);
    }
    controller.abort(new DOMException('The operation timed out.', 'TimeoutError'));
  }, timeoutMs);

  return {
    signal: controller.signal,
    cleanup,
  };
}

// csrfTokenFromCookie extracts the CSRF cookie without throwing during SSR or malformed encoding.
function csrfTokenFromCookie(): string | null {
  if (typeof document === 'undefined') {
    return null;
  }
  const csrfCookie = document.cookie
    .split(';')
    .map((part) => part.trim())
    .find((part) => part.startsWith('theia_csrf='));
  if (!csrfCookie) {
    return null;
  }
  try {
    return decodeURIComponent(csrfCookie.slice('theia_csrf='.length));
  } catch {
    return null;
  }
}

// headersWithCsrf appends the browser CSRF token to mutating JSON requests when available.
export function headersWithCsrf(headers: Record<string, string>): Record<string, string> {
  const csrfToken = csrfTokenFromCookie();
  if (!csrfToken) {
    return headers;
  }
  return { ...headers, 'X-CSRF-Token': csrfToken };
}

// errorMessageFromPayload preserves backend error text while falling back to response status text.
export function errorMessageFromPayload(payload: ErrorPayload | unknown, fallback: string): string {
  return typeof payload === 'object' &&
    payload !== null &&
    'error' in payload &&
    typeof payload.error === 'string'
    ? payload.error
    : fallback;
}

// serverErrorFromMessage hides raw 5xx details and preserves correlation references.
export function serverErrorFromMessage(errorMessage: string): ServerError {
  const refMatch = /ref:\s*([a-zA-Z0-9-]+)/.exec(errorMessage);
  const correlationId = refMatch ? refMatch[1] : undefined;
  const userMessage = correlationId
    ? `Something went wrong (ref: ${correlationId})`
    : 'Something went wrong';
  return new ServerError(userMessage, correlationId);
}

/**
 * Maps a non-OK HTTP response into a typed ValidationError, ServerError, or ApiHttpError.
 * Preserves the `${label} failed: ${status} ${errorMessage}` format for unmapped statuses.
 */
export function throwMappedResponseError(
  path: string,
  response: Pick<Response, 'status' | 'statusText'>,
  payload: unknown,
  options: MapResponseErrorOptions = {},
): never {
  const errorMessage = errorMessageFromPayload(payload, response.statusText);
  const finalize = <T extends Error>(error: T): T =>
    options.onError ? options.onError(error, payload) : error;

  const customError = options.mapStatusError?.({
    path,
    status: response.status,
    errorMessage,
    payload,
  });
  if (customError) {
    throw finalize(customError);
  }

  if (response.status === 400 || response.status === 409) {
    throw finalize(new ValidationError(errorMessage));
  }

  if (response.status >= 500) {
    throw finalize(serverErrorFromMessage(errorMessage));
  }

  const label = options.messageLabel ?? path;
  throw finalize(
    new ApiHttpError(response.status, path, `${label} failed: ${response.status} ${errorMessage}`),
  );
}

// requestJSON performs a GET JSON request and maps non-OK responses to typed API errors.
export async function requestJSON(
  path: string,
  options: RequestJSONOptions = {},
): Promise<unknown> {
  const signalScope = createRequestSignal(options.signal, options.timeoutMs);
  const requestInit: RequestInit = {
    headers: {
      Accept: 'application/json',
    },
  };
  if (options.cache !== undefined) {
    requestInit.cache = options.cache;
  }
  if (signalScope.signal !== undefined) {
    requestInit.signal = signalScope.signal;
  }

  try {
    const response = await fetch(path, requestInit);
    const payload = (await response.json().catch(() => null)) as ErrorPayload | unknown;

    if (!response.ok) {
      throwMappedResponseError(path, response, payload);
    }

    return payload;
  } finally {
    signalScope.cleanup();
  }
}

// requestJSONWithBody sends JSON with CSRF headers and maps validation/server failures to typed errors.
export async function requestJSONWithBody(
  path: string,
  method: string,
  body?: unknown,
  options: TransportRequestOptions = {},
): Promise<unknown> {
  const signalScope = createRequestSignal(options.signal, options.timeoutMs);
  const requestInit: RequestInit = {
    method,
    headers: headersWithCsrf({
      Accept: 'application/json',
      'Content-Type': 'application/json',
    }),
    body: body !== undefined ? JSON.stringify(body) : undefined,
  };
  if (signalScope.signal !== undefined) {
    requestInit.signal = signalScope.signal;
  }

  try {
    const response = await fetch(path, requestInit);

    if (response.status === 204) {
      return null;
    }

    const payload = (await response.json().catch(() => null)) as ErrorPayload | unknown;

    if (!response.ok) {
      throwMappedResponseError(path, response, payload);
    }

    return payload;
  } finally {
    signalScope.cleanup();
  }
}

/** Sends a same-origin multipart POST without overriding the browser-generated boundary. */
export async function requestMultipartJSON(
  path: string,
  body: FormData,
  options: TransportRequestOptions = {},
): Promise<unknown> {
  const signalScope = createRequestSignal(options.signal, options.timeoutMs);
  const requestInit: RequestInit = {
    method: 'POST',
    headers: headersWithCsrf({ Accept: 'application/json' }),
    body,
  };
  if (signalScope.signal !== undefined) {
    requestInit.signal = signalScope.signal;
  }

  try {
    const response = await fetch(path, requestInit);
    const payload = (await response.json().catch(() => null)) as ErrorPayload | unknown;

    if (!response.ok) {
      throwMappedResponseError(path, response, payload, {
        onError: retainMultipartJSONErrorPayload,
      });
    }

    return payload;
  } finally {
    signalScope.cleanup();
  }
}
