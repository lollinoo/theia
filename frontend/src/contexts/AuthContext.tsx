/**
 * Provides auth context state for the React application.
 * Centralizes shared lifecycle, request cancellation, and session-cache teardown behind a stable provider contract.
 */
import {
  createContext,
  type ReactNode,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useRef,
  useState,
} from 'react';
import { invalidateCanvasBootstrapCache } from '../api/canvas';
import {
  type AuthSession,
  type AuthUser,
  type ChangePasswordPayload,
  changePassword as changePasswordRequest,
  fetchCurrentUser,
  type LoginPayload,
  loginUser,
  logoutUser,
} from '../api/client';
import { BACKEND_SESSION_CHECK_REQUIRED_EVENT } from '../events/backend';
import { clearCanvasRuntimeBootstrap } from '../hooks/canvasRuntimeBootstrap';
import { runBeforeLogoutHandlers, runSessionResetHandlers } from '../utils/sessionReset';

type AuthStatus = 'checking' | 'authenticated' | 'unauthenticated';

interface AuthContextValue {
  status: AuthStatus;
  user: AuthUser | null;
  error: string | null;
  refresh: () => Promise<AuthSession>;
  login: (payload: LoginPayload) => Promise<AuthSession>;
  logout: () => Promise<void>;
  changePassword: (payload: ChangePasswordPayload) => Promise<AuthSession>;
  hasPermission: (permission: string) => boolean;
}

const AuthContext = createContext<AuthContextValue | null>(null);

function authErrorMessage(error: unknown, fallback: string): string {
  return error instanceof Error ? error.message : fallback;
}

/** Renders the AuthProvider component within the shared React context. */
export function AuthProvider({ children }: { children: ReactNode }) {
  const [status, setStatus] = useState<AuthStatus>('checking');
  const [user, setUser] = useState<AuthUser | null>(null);
  const [error, setError] = useState<string | null>(null);
  const sessionGenerationRef = useRef(0);
  const probeAbortControllerRef = useRef<AbortController | null>(null);
  const lastAuthenticatedUserIdRef = useRef<string | null>(null);
  const isMountedRef = useRef(true);
  const authMutationInFlightRef = useRef(0);

  const abortInFlightProbe = useCallback(() => {
    if (probeAbortControllerRef.current) {
      probeAbortControllerRef.current.abort();
      probeAbortControllerRef.current = null;
    }
  }, []);

  const startAuthTransition = useCallback((): number => {
    abortInFlightProbe();
    sessionGenerationRef.current += 1;
    return sessionGenerationRef.current;
  }, [abortInFlightProbe]);

  const startProbeTransition = useCallback((): {
    generation: number;
    controller: AbortController;
  } => {
    const generation = startAuthTransition();
    const controller = new AbortController();
    probeAbortControllerRef.current = controller;
    return { generation, controller };
  }, [startAuthTransition]);

  const clearSessionCaches = useCallback(() => {
    clearCanvasRuntimeBootstrap();
    invalidateCanvasBootstrapCache();
    runSessionResetHandlers();
  }, []);

  const applySession = useCallback(
    (session: AuthSession): AuthSession => {
      if (session.authenticated && session.user) {
        const previousUserId = lastAuthenticatedUserIdRef.current;
        if (previousUserId !== null && previousUserId !== session.user.id) {
          clearSessionCaches();
        }
        lastAuthenticatedUserIdRef.current = session.user.id;
        setUser(session.user);
        setStatus('authenticated');
        setError(null);
        return session;
      }

      clearSessionCaches();
      lastAuthenticatedUserIdRef.current = null;
      setUser(null);
      setStatus('unauthenticated');
      setError(null);
      return session;
    },
    [clearSessionCaches],
  );

  const refresh = useCallback(async () => {
    const { generation, controller } = startProbeTransition();
    setStatus((current) => (current === 'authenticated' ? current : 'checking'));
    try {
      const session = await fetchCurrentUser(controller.signal);
      if (probeAbortControllerRef.current === controller) {
        probeAbortControllerRef.current = null;
      }
      if (!isMountedRef.current || generation !== sessionGenerationRef.current) {
        return session;
      }
      return applySession(session);
    } catch (refreshError) {
      if (probeAbortControllerRef.current === controller) {
        probeAbortControllerRef.current = null;
      }
      if (
        isMountedRef.current &&
        generation === sessionGenerationRef.current &&
        !controller.signal.aborted
      ) {
        clearSessionCaches();
        lastAuthenticatedUserIdRef.current = null;
        setUser(null);
        setStatus('unauthenticated');
        setError(authErrorMessage(refreshError, 'Unable to check session'));
      }
      throw refreshError;
    }
  }, [applySession, clearSessionCaches, startProbeTransition]);

  useEffect(() => {
    isMountedRef.current = true;
    const { generation, controller } = startProbeTransition();

    fetchCurrentUser(controller.signal)
      .then((session) => {
        if (probeAbortControllerRef.current === controller) {
          probeAbortControllerRef.current = null;
        }
        if (isMountedRef.current && generation === sessionGenerationRef.current) {
          applySession(session);
        }
      })
      .catch((sessionError) => {
        if (probeAbortControllerRef.current === controller) {
          probeAbortControllerRef.current = null;
        }
        if (
          isMountedRef.current &&
          generation === sessionGenerationRef.current &&
          !controller.signal.aborted
        ) {
          clearSessionCaches();
          lastAuthenticatedUserIdRef.current = null;
          setUser(null);
          setStatus('unauthenticated');
          setError(authErrorMessage(sessionError, 'Unable to check session'));
        }
      });

    return () => {
      isMountedRef.current = false;
      sessionGenerationRef.current += 1;
      abortInFlightProbe();
    };
  }, [abortInFlightProbe, applySession, clearSessionCaches, startProbeTransition]);

  useEffect(() => {
    const checkSessionAfterDisconnect = () => {
      if (authMutationInFlightRef.current > 0) {
        return;
      }
      const { generation, controller } = startProbeTransition();
      void fetchCurrentUser(controller.signal)
        .then((session) => {
          if (probeAbortControllerRef.current === controller) {
            probeAbortControllerRef.current = null;
          }
          if (isMountedRef.current && generation === sessionGenerationRef.current) {
            applySession(session);
          }
        })
        .catch(() => {
          if (probeAbortControllerRef.current === controller) {
            probeAbortControllerRef.current = null;
          }
          // A restart or transient outage must not log out a still-valid session.
        });
    };

    window.addEventListener(BACKEND_SESSION_CHECK_REQUIRED_EVENT, checkSessionAfterDisconnect);
    return () => {
      window.removeEventListener(BACKEND_SESSION_CHECK_REQUIRED_EVENT, checkSessionAfterDisconnect);
    };
  }, [applySession, startProbeTransition]);

  const login = useCallback(
    async (payload: LoginPayload) => {
      const generation = startAuthTransition();
      authMutationInFlightRef.current += 1;
      try {
        const session = await loginUser(payload);
        if (!isMountedRef.current || generation !== sessionGenerationRef.current) {
          return session;
        }
        return applySession(session);
      } finally {
        authMutationInFlightRef.current = Math.max(0, authMutationInFlightRef.current - 1);
      }
    },
    [applySession, startAuthTransition],
  );

  const logout = useCallback(async () => {
    const generation = startAuthTransition();
    authMutationInFlightRef.current += 1;
    setError(null);
    try {
      try {
        await runBeforeLogoutHandlers();
      } catch {
        // Best-effort pre-logout flushes must never block logout.
      }
      const session = await logoutUser();
      if (!isMountedRef.current || generation !== sessionGenerationRef.current) {
        return;
      }
      applySession(session);
    } catch (logoutError) {
      if (isMountedRef.current && generation === sessionGenerationRef.current) {
        setError('Unable to log out. Check your connection and try again.');
      }
      throw logoutError;
    } finally {
      authMutationInFlightRef.current = Math.max(0, authMutationInFlightRef.current - 1);
    }
  }, [applySession, startAuthTransition]);

  const changePassword = useCallback(
    async (payload: ChangePasswordPayload) => {
      const generation = startAuthTransition();
      authMutationInFlightRef.current += 1;
      try {
        const session = await changePasswordRequest(payload);
        if (!isMountedRef.current || generation !== sessionGenerationRef.current) {
          return session;
        }
        return applySession(session);
      } finally {
        authMutationInFlightRef.current = Math.max(0, authMutationInFlightRef.current - 1);
      }
    },
    [applySession, startAuthTransition],
  );

  const hasPermission = useCallback(
    (permission: string) => user?.permissions.includes(permission) === true,
    [user],
  );

  const value = useMemo(
    () => ({
      status,
      user,
      error,
      refresh,
      login,
      logout,
      changePassword,
      hasPermission,
    }),
    [changePassword, error, hasPermission, login, logout, refresh, status, user],
  );

  return <AuthContext.Provider value={value}>{children}</AuthContext.Provider>;
}

/** Coordinates auth behavior for the shared React context. */
export function useAuth(): AuthContextValue {
  const context = useContext(AuthContext);
  if (!context) {
    return {
      status: 'unauthenticated',
      user: null,
      error: null,
      refresh: async () => ({ authenticated: false }),
      login: async () => ({ authenticated: false }),
      logout: async () => {},
      changePassword: async () => ({ authenticated: false }),
      hasPermission: () => false,
    };
  }
  return context;
}
