/**
 * Provides frontend API helpers for admin endpoints.
 * Keeps request construction and backend response handling out of UI components.
 */
import {
  parseAdminAuditLogsEnvelope,
  parseAdminDashboard,
  parseAdminPasswordResetResponse,
  parseAdminPermissionsEnvelope,
  parseAdminRole,
  parseAdminRolesEnvelope,
  parseAdminUserEnvelope,
  parseAdminUsersEnvelope,
} from './adminParsers';
import type { AuthUser } from './auth';
import { recordField } from './parsers';
import { requestJSON, requestJSONWithBody } from './transport';

/** Describes the admin dashboard stats contract used by the frontend API boundary. */
export interface AdminDashboardStats {
  total_users: number;
  active_users: number;
  disabled_users: number;
  locked_users: number;
  recent_logins: number;
  recent_failed_login_attempts: number;
}

/** Describes the admin audit log contract used by the frontend API boundary. */
export interface AdminAuditLog {
  id: string;
  actor_user_id?: string;
  action: string;
  target_user_id?: string;
  resource?: string;
  resource_id?: string;
  metadata?: Record<string, unknown>;
  ip_address?: string;
  user_agent?: string;
  created_at: string;
}

/** Describes the admin dashboard response contract used by the frontend API boundary. */
export interface AdminDashboardResponse {
  stats: AdminDashboardStats;
  recent_audit_logs: AdminAuditLog[];
}

/** Describes the admin role contract used by the frontend API boundary. */
export interface AdminRole {
  id: string;
  name: string;
  description: string;
  is_system_role: boolean;
  permissions: string[];
}

/** Describes the create admin user payload contract used by the frontend API boundary. */
export interface CreateAdminUserPayload {
  username: string;
  password: string;
  email?: string;
  display_name?: string;
  must_change_password?: boolean;
  role_ids?: string[];
}

/** Describes the update admin user payload contract used by the frontend API boundary. */
export interface UpdateAdminUserPayload {
  username?: string;
  email?: string;
  display_name?: string;
  must_change_password?: boolean;
}

/** Describes the admin password reset response contract used by the frontend API boundary. */
export interface AdminPasswordResetResponse {
  reset_token: string;
}

// fetchAdminDashboard loads admin summary counters and recent audit logs.
export async function fetchAdminDashboard(signal?: AbortSignal): Promise<AdminDashboardResponse> {
  return parseAdminDashboard(await requestJSON('/api/v1/admin/dashboard', { signal }));
}

// fetchAdminUsers loads safe admin user rows without exposing secret-bearing fields.
export async function fetchAdminUsers(signal?: AbortSignal): Promise<AuthUser[]> {
  return parseAdminUsersEnvelope(await requestJSON('/api/v1/admin/users', { signal }));
}

// fetchAdminRoles loads available roles and their permission keys.
export async function fetchAdminRoles(signal?: AbortSignal): Promise<AdminRole[]> {
  return parseAdminRolesEnvelope(await requestJSON('/api/v1/admin/roles', { signal }));
}

// fetchAdminPermissions loads global admin permission keys.
export async function fetchAdminPermissions(signal?: AbortSignal): Promise<string[]> {
  return parseAdminPermissionsEnvelope(await requestJSON('/api/v1/admin/permissions', { signal }));
}

// fetchAdminAuditLogs loads recent admin audit logs.
export async function fetchAdminAuditLogs(signal?: AbortSignal): Promise<AdminAuditLog[]> {
  return parseAdminAuditLogsEnvelope(await requestJSON('/api/v1/admin/audit-logs', { signal }));
}

// createAdminUser creates an admin-managed user and parses the safe response user.
export async function createAdminUser(
  payload: CreateAdminUserPayload,
  signal?: AbortSignal,
): Promise<AuthUser> {
  return parseAdminUserEnvelope(
    await requestJSONWithBody('/api/v1/admin/users', 'POST', payload, { signal }),
  );
}

// updateAdminUser patches admin-managed user profile fields.
export async function updateAdminUser(
  id: string,
  payload: UpdateAdminUserPayload,
  signal?: AbortSignal,
): Promise<AuthUser> {
  return parseAdminUserEnvelope(
    await requestJSONWithBody(`/api/v1/admin/users/${encodeURIComponent(id)}`, 'PATCH', payload, {
      signal,
    }),
  );
}

// setAdminUserStatus updates account status and parses the safe response user.
export async function setAdminUserStatus(
  id: string,
  status: string,
  signal?: AbortSignal,
): Promise<AuthUser> {
  return parseAdminUserEnvelope(
    await requestJSONWithBody(
      `/api/v1/admin/users/${encodeURIComponent(id)}/status`,
      'PATCH',
      { status },
      { signal },
    ),
  );
}

// assignAdminUserRole assigns one role to a user and parses the safe response user.
export async function assignAdminUserRole(
  userId: string,
  roleId: string,
  signal?: AbortSignal,
): Promise<AuthUser> {
  return parseAdminUserEnvelope(
    await requestJSONWithBody(
      `/api/v1/admin/users/${encodeURIComponent(userId)}/roles`,
      'POST',
      { role_id: roleId },
      { signal },
    ),
  );
}

// removeAdminUserRole removes one role assignment from a user.
export async function removeAdminUserRole(
  userId: string,
  roleId: string,
  signal?: AbortSignal,
): Promise<void> {
  await requestJSONWithBody(
    `/api/v1/admin/users/${encodeURIComponent(userId)}/roles/${encodeURIComponent(roleId)}`,
    'DELETE',
    undefined,
    { signal },
  );
}

// updateAdminRolePermissions replaces all permission keys for one role.
export async function updateAdminRolePermissions(
  roleId: string,
  permissions: string[],
  signal?: AbortSignal,
): Promise<AdminRole> {
  const payload = await requestJSONWithBody(
    `/api/v1/admin/roles/${encodeURIComponent(roleId)}/permissions`,
    'PATCH',
    { permissions },
    { signal },
  );
  const record = recordField(payload) ?? {};
  return parseAdminRole(record.role);
}

// createAdminPasswordReset creates a reset token while preserving the legacy token fallback.
export async function createAdminPasswordReset(
  userId: string,
  signal?: AbortSignal,
): Promise<AdminPasswordResetResponse> {
  return parseAdminPasswordResetResponse(
    await requestJSONWithBody(
      `/api/v1/admin/users/${encodeURIComponent(userId)}/password-reset`,
      'POST',
      undefined,
      { signal },
    ),
  );
}
