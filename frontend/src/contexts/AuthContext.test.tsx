/**
 * Exercises auth context shared context behavior so refactors preserve the documented contract.
 */
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { invalidateCanvasBootstrapCache } from '../api/canvas';
import { type AuthUser, fetchCurrentUser, loginUser, logoutUser } from '../api/client';
import {
  getCanvasRuntimeBootstrap,
  publishCanvasRuntimeBootstrap,
  resetCanvasRuntimeBootstrap,
} from '../hooks/canvasRuntimeBootstrap';
import { registerBeforeLogoutHandler, registerSessionResetHandler } from '../utils/sessionReset';
import { AuthProvider, useAuth } from './AuthContext';

vi.mock('../api/client', () => ({
  fetchCurrentUser: vi.fn(),
  loginUser: vi.fn(),
  logoutUser: vi.fn(),
  changePassword: vi.fn(),
}));

vi.mock('../api/canvas', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../api/canvas')>();
  return {
    ...actual,
    invalidateCanvasBootstrapCache: vi.fn(actual.invalidateCanvasBootstrapCache),
  };
});

function authUser(overrides: Partial<AuthUser> = {}): AuthUser {
  return {
    id: 'user-1',
    username: 'alice',
    email: 'alice@example.test',
    display_name: 'Alice',
    status: 'active',
    must_change_password: false,
    roles: ['operator'],
    permissions: [],
    ...overrides,
  };
}

function AuthProbe() {
  const auth = useAuth();

  return (
    <div>
      <div data-testid="auth-status">{auth.status}</div>
      <div data-testid="auth-user">{auth.user?.username ?? 'none'}</div>
      <div data-testid="auth-error">{auth.error ?? 'none'}</div>
      <button
        type="button"
        onClick={() => {
          void auth.login({ identifier: 'bob', password: 'secret' }).catch(() => {});
        }}
      >
        Log in as Bob
      </button>
      <button
        type="button"
        onClick={() => {
          void auth.logout().catch(() => {});
        }}
      >
        Log out
      </button>
    </div>
  );
}

function renderProbe() {
  return render(
    <AuthProvider>
      <AuthProbe />
    </AuthProvider>,
  );
}

function deferred<T>() {
  let resolve!: (value: T | PromiseLike<T>) => void;
  const promise = new Promise<T>((promiseResolve) => {
    resolve = promiseResolve;
  });
  return { promise, resolve };
}

describe('AuthContext', () => {
  beforeEach(() => {
    resetCanvasRuntimeBootstrap();
    vi.mocked(fetchCurrentUser).mockReset();
    vi.mocked(loginUser).mockReset();
    vi.mocked(logoutUser).mockReset();
    vi.mocked(invalidateCanvasBootstrapCache).mockClear();
  });

  afterEach(() => {
    resetCanvasRuntimeBootstrap();
  });

  it('keeps the authenticated session when server logout fails', async () => {
    vi.mocked(fetchCurrentUser).mockResolvedValue({
      authenticated: true,
      user: authUser(),
    });
    vi.mocked(logoutUser).mockRejectedValue(new Error('network unavailable'));

    renderProbe();

    expect(await screen.findByTestId('auth-status')).toHaveTextContent('authenticated');
    expect(screen.getByTestId('auth-user')).toHaveTextContent('alice');

    fireEvent.click(screen.getByRole('button', { name: 'Log out' }));

    await waitFor(() => {
      expect(logoutUser).toHaveBeenCalledTimes(1);
      expect(screen.getByTestId('auth-error')).toHaveTextContent(
        'Unable to log out. Check your connection and try again.',
      );
    });
    expect(screen.getByTestId('auth-status')).toHaveTextContent('authenticated');
    expect(screen.getByTestId('auth-user')).toHaveTextContent('alice');
  });

  it('flushes pending positions before logout and clears session caches on logout', async () => {
    const callOrder: string[] = [];
    const resetCallback = vi.fn();
    const unregisterReset = registerSessionResetHandler(resetCallback);
    const unregisterBeforeLogout = registerBeforeLogoutHandler(async () => {
      callOrder.push('flush-positions');
    });

    publishCanvasRuntimeBootstrap({
      snapshot: { devices: {}, links: {} },
      runtimeStreamId: 'stream-a',
      runtimeVersion: 12,
    });

    vi.mocked(fetchCurrentUser).mockResolvedValue({
      authenticated: true,
      user: authUser(),
    });
    vi.mocked(logoutUser).mockImplementation(async () => {
      callOrder.push('logout-user');
      return { authenticated: false };
    });

    renderProbe();
    expect(await screen.findByTestId('auth-status')).toHaveTextContent('authenticated');

    fireEvent.click(screen.getByRole('button', { name: 'Log out' }));

    await waitFor(() => {
      expect(logoutUser).toHaveBeenCalledTimes(1);
      expect(screen.getByTestId('auth-status')).toHaveTextContent('unauthenticated');
    });

    expect(callOrder).toEqual(['flush-positions', 'logout-user']);
    expect(getCanvasRuntimeBootstrap()).toBeNull();
    expect(invalidateCanvasBootstrapCache).toHaveBeenCalled();
    expect(resetCallback).toHaveBeenCalledTimes(1);
    expect(screen.getByTestId('auth-user')).toHaveTextContent('none');
    expect(screen.getByTestId('auth-error')).toHaveTextContent('none');

    unregisterBeforeLogout();
    unregisterReset();
  });

  it('continues logging out even if best-effort position flush rejects', async () => {
    const unregisterBeforeLogout = registerBeforeLogoutHandler(async () => {
      throw new Error('flush failed');
    });
    vi.mocked(fetchCurrentUser).mockResolvedValue({
      authenticated: true,
      user: authUser(),
    });
    vi.mocked(logoutUser).mockResolvedValue({ authenticated: false });

    renderProbe();
    expect(await screen.findByTestId('auth-status')).toHaveTextContent('authenticated');

    fireEvent.click(screen.getByRole('button', { name: 'Log out' }));

    await waitFor(() => {
      expect(logoutUser).toHaveBeenCalledTimes(1);
      expect(screen.getByTestId('auth-status')).toHaveTextContent('unauthenticated');
    });

    unregisterBeforeLogout();
  });

  it('clears session caches when authenticated user identity changes directly', async () => {
    const resetCallback = vi.fn();
    const unregister = registerSessionResetHandler(resetCallback);

    publishCanvasRuntimeBootstrap({
      snapshot: { devices: {}, links: {} },
      runtimeStreamId: 'stream-alice',
      runtimeVersion: 7,
    });

    vi.mocked(fetchCurrentUser)
      .mockResolvedValueOnce({
        authenticated: true,
        user: authUser({ id: 'user-a', username: 'alice' }),
      })
      .mockResolvedValueOnce({
        authenticated: true,
        user: authUser({ id: 'user-b', username: 'bob' }),
      });

    renderProbe();
    expect(await screen.findByTestId('auth-user')).toHaveTextContent('alice');
    expect(resetCallback).not.toHaveBeenCalled();

    act(() => {
      window.dispatchEvent(new Event('backend-session-check-required'));
    });

    await waitFor(() => {
      expect(screen.getByTestId('auth-user')).toHaveTextContent('bob');
    });
    expect(getCanvasRuntimeBootstrap()).toBeNull();
    expect(invalidateCanvasBootstrapCache).toHaveBeenCalled();
    expect(resetCallback).toHaveBeenCalledTimes(1);

    unregister();
  });

  it('rechecks and clears a restored session after a backend disconnect', async () => {
    vi.mocked(fetchCurrentUser)
      .mockResolvedValueOnce({ authenticated: true, user: authUser() })
      .mockResolvedValueOnce({ authenticated: false });

    renderProbe();

    expect(await screen.findByTestId('auth-status')).toHaveTextContent('authenticated');

    act(() => {
      window.dispatchEvent(new Event('backend-session-check-required'));
    });

    await waitFor(() => {
      expect(fetchCurrentUser).toHaveBeenCalledTimes(2);
      expect(screen.getByTestId('auth-status')).toHaveTextContent('unauthenticated');
    });
    expect(screen.getByTestId('auth-user')).toHaveTextContent('none');
  });

  it('keeps the current UI session while the backend is unavailable', async () => {
    vi.mocked(fetchCurrentUser)
      .mockResolvedValueOnce({ authenticated: true, user: authUser() })
      .mockRejectedValueOnce(new Error('backend restarting'));

    renderProbe();

    expect(await screen.findByTestId('auth-status')).toHaveTextContent('authenticated');

    act(() => {
      window.dispatchEvent(new Event('backend-session-check-required'));
    });

    await waitFor(() => expect(fetchCurrentUser).toHaveBeenCalledTimes(2));
    expect(screen.getByTestId('auth-status')).toHaveTextContent('authenticated');
    expect(screen.getByTestId('auth-user')).toHaveTextContent('alice');
  });

  it('ignores a stale authenticated probe after a newer probe confirms revocation', async () => {
    const staleProbe = deferred<Awaited<ReturnType<typeof fetchCurrentUser>>>();
    const capturedSignals: Array<AbortSignal | undefined> = [];

    vi.mocked(fetchCurrentUser)
      .mockImplementationOnce(async (signal) => {
        capturedSignals.push(signal);
        return { authenticated: true, user: authUser() };
      })
      .mockImplementationOnce((signal) => {
        capturedSignals.push(signal);
        return staleProbe.promise;
      })
      .mockImplementationOnce(async (signal) => {
        capturedSignals.push(signal);
        return { authenticated: false };
      });

    renderProbe();
    expect(await screen.findByTestId('auth-status')).toHaveTextContent('authenticated');

    act(() => {
      window.dispatchEvent(new Event('backend-session-check-required'));
      window.dispatchEvent(new Event('backend-session-check-required'));
    });

    await waitFor(() => {
      expect(fetchCurrentUser).toHaveBeenCalledTimes(3);
      expect(screen.getByTestId('auth-status')).toHaveTextContent('unauthenticated');
    });
    expect(capturedSignals[1]?.aborted).toBe(true);

    await act(async () => {
      staleProbe.resolve({ authenticated: true, user: authUser() });
      await staleProbe.promise;
    });

    expect(screen.getByTestId('auth-status')).toHaveTextContent('unauthenticated');
    expect(screen.getByTestId('auth-user')).toHaveTextContent('none');
  });

  it('prevents a stale disconnect probe from resurrecting a session after logout', async () => {
    const staleDisconnectProbe = deferred<Awaited<ReturnType<typeof fetchCurrentUser>>>();
    let disconnectSignal: AbortSignal | undefined;

    vi.mocked(fetchCurrentUser)
      .mockResolvedValueOnce({ authenticated: true, user: authUser() })
      .mockImplementationOnce((signal) => {
        disconnectSignal = signal;
        return staleDisconnectProbe.promise;
      });
    vi.mocked(logoutUser).mockResolvedValue({ authenticated: false });

    renderProbe();
    expect(await screen.findByTestId('auth-status')).toHaveTextContent('authenticated');

    act(() => {
      window.dispatchEvent(new Event('backend-session-check-required'));
    });

    fireEvent.click(screen.getByRole('button', { name: 'Log out' }));

    await waitFor(() => {
      expect(screen.getByTestId('auth-status')).toHaveTextContent('unauthenticated');
    });
    expect(disconnectSignal?.aborted).toBe(true);

    await act(async () => {
      staleDisconnectProbe.resolve({ authenticated: true, user: authUser() });
      await staleDisconnectProbe.promise;
    });

    expect(screen.getByTestId('auth-status')).toHaveTextContent('unauthenticated');
    expect(screen.getByTestId('auth-user')).toHaveTextContent('none');
  });

  it('prevents a stale initial unauthenticated probe from logging out a completed login', async () => {
    const initialProbe = deferred<Awaited<ReturnType<typeof fetchCurrentUser>>>();
    let initialSignal: AbortSignal | undefined;

    vi.mocked(fetchCurrentUser).mockImplementationOnce((signal) => {
      initialSignal = signal;
      return initialProbe.promise;
    });
    vi.mocked(loginUser).mockResolvedValue({
      authenticated: true,
      user: authUser({ id: 'user-bob', username: 'bob' }),
    });

    renderProbe();
    expect(screen.getByTestId('auth-status')).toHaveTextContent('checking');

    fireEvent.click(screen.getByRole('button', { name: 'Log in as Bob' }));

    await waitFor(() => {
      expect(screen.getByTestId('auth-status')).toHaveTextContent('authenticated');
      expect(screen.getByTestId('auth-user')).toHaveTextContent('bob');
    });
    expect(initialSignal?.aborted).toBe(true);

    await act(async () => {
      initialProbe.resolve({ authenticated: false });
      await initialProbe.promise;
    });

    expect(screen.getByTestId('auth-status')).toHaveTextContent('authenticated');
    expect(screen.getByTestId('auth-user')).toHaveTextContent('bob');
  });
});
