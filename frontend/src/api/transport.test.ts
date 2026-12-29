/**
 * Exercises transport API boundary behavior so refactors preserve the documented contract.
 */
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { ApiHttpError, ServerError, ValidationError } from './errors';
import {
  headersWithCsrf,
  multipartJSONErrorPayload,
  requestJSON,
  requestJSONWithBody,
  requestMultipartJSON,
  throwMappedResponseError,
} from './transport';

function mockResponse(
  body: unknown,
  init: { ok?: boolean; status?: number; statusText?: string } = {},
) {
  const { ok = true, status = 200, statusText = 'OK' } = init;
  return {
    ok,
    status,
    statusText,
    json: () => Promise.resolve(body),
    headers: new Headers(),
  } as unknown as Response;
}

beforeEach(() => {
  vi.restoreAllMocks();
  Object.defineProperty(document, 'cookie', {
    configurable: true,
    value: '',
  });
});

afterEach(() => {
  vi.unstubAllGlobals();
});

describe('API transport', () => {
  it('adds the CSRF cookie value to mutating headers', () => {
    Object.defineProperty(document, 'cookie', {
      configurable: true,
      value: 'theme=dark; theia_csrf=csrf-token-123',
    });

    expect(headersWithCsrf({ Accept: 'application/json' })).toEqual({
      Accept: 'application/json',
      'X-CSRF-Token': 'csrf-token-123',
    });
  });

  it('leaves headers unchanged when the CSRF cookie is missing or malformed', () => {
    expect(headersWithCsrf({ Accept: 'application/json' })).toEqual({
      Accept: 'application/json',
    });

    Object.defineProperty(document, 'cookie', {
      configurable: true,
      value: 'theia_csrf=%E0%A4%A',
    });

    expect(headersWithCsrf({ Accept: 'application/json' })).toEqual({
      Accept: 'application/json',
    });
  });

  it('sends Accept headers for JSON reads and maps backend errors', async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(mockResponse({ data: true }))
      .mockResolvedValueOnce(
        mockResponse({ error: 'not allowed' }, { ok: false, status: 403, statusText: 'Forbidden' }),
      );
    vi.stubGlobal('fetch', fetchMock);

    await expect(requestJSON('/api/v1/settings')).resolves.toEqual({ data: true });
    await expect(requestJSON('/api/v1/settings')).rejects.toThrow(
      '/api/v1/settings failed: 403 not allowed',
    );
    expect(fetchMock).toHaveBeenNthCalledWith(1, '/api/v1/settings', {
      headers: { Accept: 'application/json' },
    });
  });

  it('serializes JSON bodies, handles 204, and maps validation errors', async () => {
    Object.defineProperty(document, 'cookie', {
      configurable: true,
      value: 'theia_csrf=csrf-token-123',
    });
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(
        mockResponse(null, { ok: true, status: 204, statusText: 'No Content' }),
      )
      .mockResolvedValueOnce(
        mockResponse({ error: 'bad value' }, { ok: false, status: 400, statusText: 'Bad Request' }),
      );
    vi.stubGlobal('fetch', fetchMock);

    await expect(requestJSONWithBody('/api/v1/settings/key', 'PUT', { value: 'x' })).resolves.toBe(
      null,
    );
    await expect(requestJSONWithBody('/api/v1/settings/key', 'PUT', { value: '' })).rejects.toThrow(
      ValidationError,
    );
    expect(fetchMock).toHaveBeenNthCalledWith(
      1,
      '/api/v1/settings/key',
      expect.objectContaining({
        method: 'PUT',
        headers: expect.objectContaining({
          Accept: 'application/json',
          'Content-Type': 'application/json',
          'X-CSRF-Token': 'csrf-token-123',
        }),
        body: JSON.stringify({ value: 'x' }),
      }),
    );
  });

  it('redacts internal errors behind ServerError correlation messages', async () => {
    vi.stubGlobal(
      'fetch',
      vi
        .fn()
        .mockResolvedValue(
          mockResponse(
            { error: 'internal error, ref: abc12345' },
            { ok: false, status: 500, statusText: 'Internal Server Error' },
          ),
        ),
    );

    await expect(requestJSONWithBody('/api/v1/devices', 'POST', {})).rejects.toEqual(
      new ServerError('Something went wrong (ref: abc12345)', 'abc12345'),
    );
  });

  it('redacts internal errors from JSON reads behind ServerError correlation messages', async () => {
    vi.stubGlobal(
      'fetch',
      vi
        .fn()
        .mockResolvedValue(
          mockResponse(
            { error: 'internal error, ref: abc12345' },
            { ok: false, status: 500, statusText: 'Internal Server Error' },
          ),
        ),
    );

    await expect(requestJSON('/api/v1/devices')).rejects.toEqual(
      new ServerError('Something went wrong (ref: abc12345)', 'abc12345'),
    );
  });

  it('sends multipart bodies with Accept and CSRF headers but no manual Content-Type', async () => {
    Object.defineProperty(document, 'cookie', {
      configurable: true,
      value: 'theia_csrf=multipart-csrf',
    });
    const form = new FormData();
    form.append('file', new File(['targets'], 'targets.yml'));
    const fetchMock = vi.fn().mockResolvedValue(mockResponse({ file_digest: 'sha256:test' }));
    vi.stubGlobal('fetch', fetchMock);

    await expect(
      requestMultipartJSON('/api/v1/admin/device-imports/preview', form),
    ).resolves.toEqual({ file_digest: 'sha256:test' });

    expect(fetchMock).toHaveBeenCalledTimes(1);
    const [, init] = fetchMock.mock.calls[0] as [string, RequestInit];
    expect(init).toMatchObject({
      method: 'POST',
      body: form,
      headers: {
        Accept: 'application/json',
        'X-CSRF-Token': 'multipart-csrf',
      },
    });
    expect(init.headers).not.toHaveProperty('Content-Type');
  });

  it.each([400, 409])('maps multipart %i responses to ValidationError', async (status) => {
    vi.stubGlobal(
      'fetch',
      vi
        .fn()
        .mockResolvedValue(
          mockResponse(
            { error: 'invalid import' },
            { ok: false, status, statusText: 'Invalid Import' },
          ),
        ),
    );

    await expect(
      requestMultipartJSON('/api/v1/admin/device-imports/preview', new FormData()),
    ).rejects.toEqual(new ValidationError('invalid import'));
  });

  it('maps multipart 413 to ApiHttpError while retaining the decoded response payload', async () => {
    const errorBody = { error: 'device import limit exceeded', limit: 5000 };
    vi.stubGlobal(
      'fetch',
      vi
        .fn()
        .mockResolvedValue(
          mockResponse(errorBody, { ok: false, status: 413, statusText: 'Content Too Large' }),
        ),
    );

    let caught: unknown;
    try {
      await requestMultipartJSON('/api/v1/admin/device-imports/preview', new FormData());
    } catch (error) {
      caught = error;
    }

    expect(caught).toBeInstanceOf(ApiHttpError);
    expect(caught).toMatchObject({
      status: 413,
      path: '/api/v1/admin/device-imports/preview',
      message: '/api/v1/admin/device-imports/preview failed: 413 device import limit exceeded',
    });
    expect(multipartJSONErrorPayload(caught)).toEqual(errorBody);
  });

  it('redacts multipart 500 errors behind ServerError correlation messages', async () => {
    vi.stubGlobal(
      'fetch',
      vi
        .fn()
        .mockResolvedValue(
          mockResponse(
            { error: 'internal error, ref: import123' },
            { ok: false, status: 500, statusText: 'Internal Server Error' },
          ),
        ),
    );

    await expect(
      requestMultipartJSON('/api/v1/admin/device-imports/commit', new FormData()),
    ).rejects.toEqual(new ServerError('Something went wrong (ref: import123)', 'import123'));
  });

  it.each([500, 502, 503, 504])('masks HTTP %i responses as ServerError', async (status) => {
    vi.stubGlobal(
      'fetch',
      vi
        .fn()
        .mockResolvedValue(
          mockResponse(
            { error: 'upstream secret trace ref: gw-77' },
            { ok: false, status, statusText: 'Server Error' },
          ),
        ),
    );

    await expect(requestJSON('/api/v1/devices')).rejects.toEqual(
      new ServerError('Something went wrong (ref: gw-77)', 'gw-77'),
    );
  });

  it.each([400, 409])('maps GET %i responses to ValidationError', async (status) => {
    vi.stubGlobal(
      'fetch',
      vi
        .fn()
        .mockResolvedValue(
          mockResponse(
            { error: 'invalid query' },
            { ok: false, status, statusText: 'Bad Request' },
          ),
        ),
    );

    await expect(requestJSON('/api/v1/devices')).rejects.toEqual(
      new ValidationError('invalid query'),
    );
  });

  it('supports custom status overrides in throwMappedResponseError', () => {
    expect(() =>
      throwMappedResponseError(
        '/api/v1/custom',
        { status: 413, statusText: 'Too Large' },
        { error: 'too big' },
        {
          mapStatusError: ({ status }) =>
            status === 413 ? new ValidationError('custom limit message') : undefined,
        },
      ),
    ).toThrow(new ValidationError('custom limit message'));
  });

  it('forwards AbortSignal to requestJSONWithBody and requestMultipartJSON', async () => {
    const controller = new AbortController();
    const fetchMock = vi.fn().mockResolvedValue(mockResponse({ ok: true }));
    vi.stubGlobal('fetch', fetchMock);

    await requestJSONWithBody(
      '/api/v1/devices',
      'POST',
      { name: 'r1' },
      { signal: controller.signal },
    );
    await requestMultipartJSON('/api/v1/upload', new FormData(), { signal: controller.signal });

    expect(fetchMock).toHaveBeenNthCalledWith(
      1,
      '/api/v1/devices',
      expect.objectContaining({ signal: controller.signal }),
    );
    expect(fetchMock).toHaveBeenNthCalledWith(
      2,
      '/api/v1/upload',
      expect.objectContaining({ signal: controller.signal }),
    );
  });

  it('aborts requests when timeoutMs elapses and combines caller signal with timeoutMs', async () => {
    vi.useFakeTimers();
    try {
      let capturedSignal: AbortSignal | undefined;
      vi.stubGlobal(
        'fetch',
        vi.fn().mockImplementation((_url: string, init?: RequestInit) => {
          capturedSignal = init?.signal ?? undefined;
          return new Promise<Response>((_resolve, reject) => {
            capturedSignal?.addEventListener('abort', () => {
              reject(capturedSignal?.reason ?? new DOMException('Aborted', 'AbortError'));
            });
          });
        }),
      );

      const timedRequest = requestJSON('/api/v1/slow', { timeoutMs: 250 });
      expect(capturedSignal?.aborted).toBe(false);

      vi.advanceTimersByTime(250);
      await expect(timedRequest).rejects.toMatchObject({ name: 'TimeoutError' });
      expect(capturedSignal?.aborted).toBe(true);

      const caller = new AbortController();
      const combinedRequest = requestJSONWithBody(
        '/api/v1/slow',
        'POST',
        {},
        {
          signal: caller.signal,
          timeoutMs: 5000,
        },
      );
      caller.abort(new DOMException('Cancelled by caller', 'AbortError'));
      await expect(combinedRequest).rejects.toMatchObject({ name: 'AbortError' });
    } finally {
      vi.useRealTimers();
    }
  });
});
