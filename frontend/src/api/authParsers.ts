/**
 * Normalizes backend auth payloads into frontend-safe shapes.
 * Keeps API boundary validation close to the transport helpers that consume it.
 */
import type { AuthSession, AuthUser } from './auth';
import { permissionKeysArray, recordField, stringArray, stringField } from './parsers';

// parseAuthUser normalizes auth user payloads while dropping any secret-bearing fields.
export function parseAuthUser(value: unknown): AuthUser {
  const record = recordField(value) ?? {};
  return {
    id: stringField(record, 'id'),
    username: stringField(record, 'username'),
    email: stringField(record, 'email'),
    display_name: stringField(record, 'display_name'),
    status: stringField(record, 'status') || 'unknown',
    must_change_password: record.must_change_password === true,
    roles: stringArray(record.roles),
    permissions: permissionKeysArray(record.permissions),
  };
}

// parseAuthSession preserves unauthenticated-session defaults and parses users only when present.
export function parseAuthSession(payload: unknown): AuthSession {
  const record = recordField(payload) ?? {};
  const authenticated = record.authenticated === true;
  const user = authenticated && record.user !== undefined ? parseAuthUser(record.user) : undefined;
  return user ? { authenticated, user } : { authenticated };
}
