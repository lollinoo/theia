/**
 * Provides a lightweight session-reset callback registry for module-scoped caches.
 * Allows feature modules to clear session-bound state on logout or user switches without
 * introducing circular imports into AuthContext.
 */

/** Callback invoked whenever the authenticated user session ends or changes identity. */
export type SessionResetHandler = () => void;

/** Async best-effort callback invoked before logging out (e.g. flushing debounced saves). */
export type BeforeLogoutHandler = () => void | Promise<void>;

const sessionResetHandlers = new Set<SessionResetHandler>();
const beforeLogoutHandlers = new Set<BeforeLogoutHandler>();

/**
 * Registers a callback to run on auth session reset.
 * Returns an unsubscribe function that removes the handler.
 */
export function registerSessionResetHandler(fn: SessionResetHandler): () => void {
  sessionResetHandlers.add(fn);
  return () => {
    sessionResetHandlers.delete(fn);
  };
}

/**
 * Invokes all registered session-reset handlers, isolating failures so every handler runs.
 */
export function runSessionResetHandlers(): void {
  for (const handler of [...sessionResetHandlers]) {
    try {
      handler();
    } catch {
      // Keep session teardown resilient if an individual cache reset handler throws.
    }
  }
}

/**
 * Registers a best-effort handler to flush pending client work before logout invalidates the session.
 * Decouples AuthContext from feature hooks so lazy feature chunks stay out of the login entry bundle.
 */
export function registerBeforeLogoutHandler(fn: BeforeLogoutHandler): () => void {
  beforeLogoutHandlers.add(fn);
  return () => {
    beforeLogoutHandlers.delete(fn);
  };
}

/**
 * Runs all registered pre-logout handlers in parallel, isolating rejections so logout is never blocked.
 */
export async function runBeforeLogoutHandlers(): Promise<void> {
  if (beforeLogoutHandlers.size === 0) {
    return;
  }
  await Promise.allSettled(
    [...beforeLogoutHandlers].map(async (handler) => {
      await handler();
    }),
  );
}
