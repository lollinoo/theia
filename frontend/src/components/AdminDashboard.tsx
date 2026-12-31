/**
 * Renders admin dashboard UI behavior for the Theia frontend.
 * Keeps this component's state and interaction boundary explicit for maintainers.
 */
import {
  type FormEvent,
  type KeyboardEvent,
  memo,
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
} from 'react';
import {
  type AdminAuditLog,
  type AdminDashboardResponse,
  type AdminRole,
  type AuthUser,
  assignAdminUserRole,
  createAdminPasswordReset,
  createAdminUser,
  fetchAdminAuditLogs,
  fetchAdminDashboard,
  fetchAdminPermissions,
  fetchAdminRoles,
  fetchAdminUsers,
  fetchSettings,
  removeAdminUserRole,
  setAdminUserStatus,
  updateAdminRolePermissions,
  updateAdminUser,
} from '../api/client';
import { useAuth } from '../contexts/AuthContext';
import type { CanvasMap } from '../types/api';
import { ConfirmDialog } from './ConfirmDialog';
import type { ImportedNodePlacementRequest } from './canvas/importedNodePlacementRequest';
import { DeviceImportPanel } from './DeviceImportPanel';
import { MaterialIcon } from './MaterialIcon';
import { BUILTIN_DASHBOARD_UIDS, type MonitoringDrilldownInput } from './monitoring/drilldown';
import { SettingsPanel } from './SettingsPanel';
import { Button, InlineNotice, PageHeader, Sheet } from './ui';

type AdminTab = 'overview' | 'users' | 'roles' | 'audit' | 'settings' | 'node-import';
type AdminSection = 'dashboard' | 'users' | 'roles' | 'permissions' | 'audit' | 'settings';

type PendingConfirmAction =
  | { kind: 'change-status'; user: AuthUser; status: string }
  | { kind: 'assign-role'; user: AuthUser; roleId: string; roleName: string }
  | { kind: 'remove-role'; user: AuthUser; roleId: string; roleName: string }
  | { kind: 'reset-password'; user: AuthUser };

const overviewTab = { id: 'overview', label: 'Overview' } as const;
const usersTab = { id: 'users', label: 'Users' } as const;
const rolesTab = { id: 'roles', label: 'Roles' } as const;
const auditTab = { id: 'audit', label: 'Audit Logs' } as const;
const settingsTab = { id: 'settings', label: 'Settings' } as const;
const nodeImportTab = { id: 'node-import', label: 'Node Import' } as const;

const emptyDashboard: AdminDashboardResponse = {
  stats: {
    total_users: 0,
    active_users: 0,
    disabled_users: 0,
    locked_users: 0,
    recent_logins: 0,
    recent_failed_login_attempts: 0,
  },
  recent_audit_logs: [],
};

const INITIAL_SECTION_LOADING: Record<AdminSection, boolean> = {
  dashboard: false,
  users: false,
  roles: false,
  permissions: false,
  audit: false,
  settings: false,
};

function errorMessage(error: unknown, fallback: string): string {
  return error instanceof Error ? error.message : fallback;
}

function isAbortError(error: unknown): boolean {
  return error instanceof DOMException && error.name === 'AbortError';
}

function StatTile({ label, value }: { label: string; value: number }) {
  return (
    <div className="px-4 py-3.5">
      <div className="text-xs font-medium text-on-bg-secondary">{label}</div>
      <div className="mt-1.5 font-mono text-2xl font-semibold theia-tabular text-on-bg">
        {value}
      </div>
    </div>
  );
}

function rolesLabel(user: AuthUser): string {
  return user.roles.length > 0 ? user.roles.join(', ') : 'No roles';
}

function userDisplayName(user: AuthUser): string {
  return user.display_name || user.username || user.email || 'Unknown user';
}

function createAuditDateFormatter(value?: string): {
  timezone: string;
  formatter: Intl.DateTimeFormat;
} {
  const candidate = value?.trim() || 'UTC';
  try {
    return {
      timezone: candidate,
      formatter: new Intl.DateTimeFormat('en-US', {
        timeZone: candidate,
        year: 'numeric',
        month: '2-digit',
        day: '2-digit',
        hour: '2-digit',
        minute: '2-digit',
        second: '2-digit',
        hourCycle: 'h23',
      }),
    };
  } catch {
    return {
      timezone: 'UTC',
      formatter: new Intl.DateTimeFormat('en-US', {
        timeZone: 'UTC',
        year: 'numeric',
        month: '2-digit',
        day: '2-digit',
        hour: '2-digit',
        minute: '2-digit',
        second: '2-digit',
        hourCycle: 'h23',
      }),
    };
  }
}

function normalizeTimezone(value?: string): string {
  return createAuditDateFormatter(value).timezone;
}

function timezoneFromSettings(value: unknown): string {
  if (typeof value !== 'object' || value === null) {
    return 'UTC';
  }
  const timezone = (value as Record<string, unknown>).timezone;
  return normalizeTimezone(typeof timezone === 'string' ? timezone : undefined);
}

function formatAuditTime(
  value: string,
  formatter: Intl.DateTimeFormat,
  timezoneLabel: string,
): string {
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) {
    return value;
  }
  const parts = formatter.formatToParts(date);
  const part = (type: Intl.DateTimeFormatPartTypes) =>
    parts.find((candidate) => candidate.type === type)?.value ?? '00';
  return `${part('year')}-${part('month')}-${part('day')} ${part('hour')}:${part(
    'minute',
  )}:${part('second')} ${timezoneLabel}`;
}

function humanizeResource(value?: string): string {
  if (!value) return 'None';
  return value
    .split('_')
    .filter(Boolean)
    .map((part) => part[0]?.toUpperCase() + part.slice(1))
    .join(' ');
}

function isUserResource(resource?: string): boolean {
  return resource === 'auth' || resource === 'auth_user' || resource === 'user';
}

function auditUserLabel(userId: string | undefined, usersById: Map<string, AuthUser>): string {
  if (!userId) return 'System';
  const user = usersById.get(userId);
  return user ? userDisplayName(user) : 'Unknown user';
}

function auditResourceLabel(log: AdminAuditLog, usersById: Map<string, AuthUser>): string {
  const userResourceId =
    log.target_user_id || (isUserResource(log.resource) ? log.resource_id : '');
  if (userResourceId) {
    return `User: ${auditUserLabel(userResourceId, usersById)}`;
  }
  if (!log.resource && !log.resource_id) {
    return 'None';
  }
  const resourceName = humanizeResource(log.resource);
  if (!log.resource_id || log.resource_id === log.resource) {
    return resourceName;
  }
  return `${resourceName}: ${log.resource_id}`;
}

function updateStatsForStatusTransition(
  stats: AdminDashboardResponse['stats'],
  fromStatus: string,
  toStatus: string,
): AdminDashboardResponse['stats'] {
  if (fromStatus === toStatus) return stats;
  const next = { ...stats };
  if (fromStatus === 'active') next.active_users = Math.max(0, next.active_users - 1);
  else if (fromStatus === 'disabled') next.disabled_users = Math.max(0, next.disabled_users - 1);
  else if (fromStatus === 'locked') next.locked_users = Math.max(0, next.locked_users - 1);

  if (toStatus === 'active') next.active_users += 1;
  else if (toStatus === 'disabled') next.disabled_users += 1;
  else if (toStatus === 'locked') next.locked_users += 1;
  return next;
}

interface AdminDashboardProps {
  visible?: boolean;
  onOpenMap?: (map: CanvasMap, placementRequest?: ImportedNodePlacementRequest) => void;
  onOpenMonitoring?: (target: MonitoringDrilldownInput) => void;
}

/** Renders the AdminDashboard component within the UI component boundary. */
export function AdminDashboard({
  visible = true,
  onOpenMap,
  onOpenMonitoring,
}: AdminDashboardProps = {}) {
  const { hasPermission } = useAuth();
  const [activeTab, setActiveTab] = useState<AdminTab>('overview');
  const [dashboard, setDashboard] = useState<AdminDashboardResponse>(emptyDashboard);
  const [users, setUsers] = useState<AuthUser[]>([]);
  const [roles, setRoles] = useState<AdminRole[]>([]);
  const [permissions, setPermissions] = useState<string[]>([]);
  const [rolePermissionDrafts, setRolePermissionDrafts] = useState<Record<string, string[]>>({});
  const [savingRoleId, setSavingRoleId] = useState<string | null>(null);
  const [roleSaveMessage, setRoleSaveMessage] = useState<string | null>(null);
  const [auditLogs, setAuditLogs] = useState<AdminAuditLog[]>([]);
  const [timezone, setTimezone] = useState('UTC');
  const [sectionLoading, setSectionLoading] =
    useState<Record<AdminSection, boolean>>(INITIAL_SECTION_LOADING);
  const [loadedSections, setLoadedSections] = useState<ReadonlySet<AdminSection>>(() => new Set());
  const [sectionErrors, setSectionErrors] = useState<Partial<Record<AdminSection, string>>>({});
  const [isRefreshing, setIsRefreshing] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [search, setSearch] = useState('');
  const [statusFilter, setStatusFilter] = useState('all');
  const [newUser, setNewUser] = useState({
    username: '',
    email: '',
    display_name: '',
    password: '',
    must_change_password: true,
  });
  const [selectedRoleByUser, setSelectedRoleByUser] = useState<Record<string, string>>({});
  const [savingUserIds, setSavingUserIds] = useState<ReadonlySet<string>>(() => new Set());
  const [creatingUser, setCreatingUser] = useState(false);
  const [resetToken, setResetToken] = useState<{
    username: string;
    token: string;
  } | null>(null);
  const [pendingConfirm, setPendingConfirm] = useState<PendingConfirmAction | null>(null);
  const [confirmBusy, setConfirmBusy] = useState(false);

  const mountedRef = useRef(false);
  const loadedSectionsRef = useRef<Set<AdminSection>>(new Set());
  const savingUserCountsRef = useRef<Map<string, number>>(new Map());
  const abortControllersRef = useRef<Partial<Record<AdminSection, AbortController>>>({});
  const requestSeqRef = useRef<Record<AdminSection, number>>({
    dashboard: 0,
    users: 0,
    roles: 0,
    permissions: 0,
    audit: 0,
    settings: 0,
  });
  const tabRefs = useRef<Partial<Record<AdminTab, HTMLButtonElement | null>>>({});

  const canReadUsers = hasPermission('users:read');
  const canCreateUsers = hasPermission('users:create');
  const canUpdateUsers = hasPermission('users:update');
  const canDisableUsers = hasPermission('users:disable');
  const canReadRoles = hasPermission('roles:read');
  const canAssignRoles = hasPermission('roles:assign');
  const canUpdateRoles = hasPermission('roles:update');
  const canReadAuditLogs = hasPermission('audit_logs:read');
  const canReadSettings = hasPermission('settings:read');
  const canManageSettings = canReadSettings && hasPermission('settings:update');
  const canReadCredentials = hasPermission('credentials:read');
  const canImportNodes =
    hasPermission('admin:dashboard:read') &&
    hasPermission('devices:read') &&
    hasPermission('devices:create') &&
    hasPermission('topology:read') &&
    hasPermission('topology:update');
  const canOpenTheiaMetrics =
    Boolean(onOpenMonitoring) &&
    hasPermission('monitoring:read') &&
    hasPermission('monitoring:system:read');

  const visibleTabs = useMemo(() => {
    const nextTabs: Array<{ id: AdminTab; label: string }> = [overviewTab];
    if (canReadUsers) {
      nextTabs.push(usersTab);
    }
    if (canReadRoles) {
      nextTabs.push(rolesTab);
    }
    if (canReadAuditLogs) {
      nextTabs.push(auditTab);
    }
    if (canManageSettings) {
      nextTabs.push(settingsTab);
    }
    if (canImportNodes) {
      nextTabs.push(nodeImportTab);
    }
    return nextTabs;
  }, [canImportNodes, canManageSettings, canReadAuditLogs, canReadRoles, canReadUsers]);

  const abortAllSectionRequests = useCallback(() => {
    const controllers = abortControllersRef.current;
    for (const key of Object.keys(controllers) as AdminSection[]) {
      controllers[key]?.abort();
      delete controllers[key];
    }
  }, []);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      abortAllSectionRequests();
    };
  }, [abortAllSectionRequests]);

  const beginSavingUser = useCallback((userId: string) => {
    const counts = savingUserCountsRef.current;
    counts.set(userId, (counts.get(userId) ?? 0) + 1);
    setSavingUserIds(new Set(counts.keys()));
  }, []);

  const endSavingUser = useCallback((userId: string) => {
    const counts = savingUserCountsRef.current;
    const nextCount = (counts.get(userId) ?? 1) - 1;
    if (nextCount <= 0) {
      counts.delete(userId);
    } else {
      counts.set(userId, nextCount);
    }
    if (mountedRef.current) {
      setSavingUserIds(new Set(counts.keys()));
    }
  }, []);

  const sectionsForTab = useCallback(
    (tab: AdminTab): AdminSection[] => {
      switch (tab) {
        case 'overview': {
          const list: AdminSection[] = ['dashboard'];
          if (canReadUsers) list.push('users');
          if (canReadSettings) list.push('settings');
          return list;
        }
        case 'users': {
          const list: AdminSection[] = [];
          if (canReadUsers) list.push('users');
          if (canAssignRoles && canReadRoles) list.push('roles');
          return list;
        }
        case 'roles':
          return canReadRoles ? ['roles', 'permissions'] : [];
        case 'audit': {
          const list: AdminSection[] = [];
          if (canReadAuditLogs) list.push('audit');
          if (canReadUsers) list.push('users');
          if (canReadSettings) list.push('settings');
          return list;
        }
        case 'settings':
        case 'node-import':
          return [];
      }
    },
    [canAssignRoles, canReadAuditLogs, canReadRoles, canReadSettings, canReadUsers],
  );

  const loadSections = useCallback(
    async (sections: AdminSection[], options?: { force?: boolean; isRefresh?: boolean }) => {
      const force = options?.force ?? false;
      const refresh = options?.isRefresh ?? false;
      const uniqueSections = [...new Set(sections)].filter(
        (section) => force || !loadedSectionsRef.current.has(section),
      );

      if (refresh) {
        setResetToken(null);
        setRoleSaveMessage(null);
        setError(null);
      }

      if (uniqueSections.length === 0) {
        return;
      }

      if (refresh) {
        setIsRefreshing(true);
      }

      const sectionContexts = uniqueSections.map((section) => {
        abortControllersRef.current[section]?.abort();
        const controller = new AbortController();
        abortControllersRef.current[section] = controller;
        const seq = ++requestSeqRef.current[section];
        return { section, controller, seq };
      });

      setSectionLoading((current) => {
        const next = { ...current };
        for (const { section } of sectionContexts) {
          if (!loadedSectionsRef.current.has(section)) {
            next[section] = true;
          }
        }
        return next;
      });

      await Promise.allSettled(
        sectionContexts.map(async ({ section, controller, seq }) => {
          try {
            if (section === 'dashboard') {
              const nextDashboard = await fetchAdminDashboard(controller.signal);
              if (
                !mountedRef.current ||
                requestSeqRef.current.dashboard !== seq ||
                controller.signal.aborted
              ) {
                return;
              }
              setDashboard(nextDashboard);
            } else if (section === 'users') {
              const nextUsers = await fetchAdminUsers(controller.signal);
              if (
                !mountedRef.current ||
                requestSeqRef.current.users !== seq ||
                controller.signal.aborted
              ) {
                return;
              }
              setUsers(nextUsers);
            } else if (section === 'roles') {
              const nextRoles = await fetchAdminRoles(controller.signal);
              if (
                !mountedRef.current ||
                requestSeqRef.current.roles !== seq ||
                controller.signal.aborted
              ) {
                return;
              }
              setRoles(nextRoles);
              setRolePermissionDrafts((current) => {
                if (force) {
                  return Object.fromEntries(
                    nextRoles.map((role) => [role.id, [...role.permissions]]),
                  );
                }
                const next = { ...current };
                for (const role of nextRoles) {
                  if (next[role.id] === undefined) {
                    next[role.id] = [...role.permissions];
                  }
                }
                return next;
              });
            } else if (section === 'permissions') {
              const nextPermissions = await fetchAdminPermissions(controller.signal);
              if (
                !mountedRef.current ||
                requestSeqRef.current.permissions !== seq ||
                controller.signal.aborted
              ) {
                return;
              }
              setPermissions(nextPermissions);
            } else if (section === 'audit') {
              const nextAuditLogs = await fetchAdminAuditLogs(controller.signal);
              if (
                !mountedRef.current ||
                requestSeqRef.current.audit !== seq ||
                controller.signal.aborted
              ) {
                return;
              }
              setAuditLogs(nextAuditLogs);
            } else if (section === 'settings') {
              const nextSettings = await fetchSettings(controller.signal).catch(() => ({}));
              if (
                !mountedRef.current ||
                requestSeqRef.current.settings !== seq ||
                controller.signal.aborted
              ) {
                return;
              }
              setTimezone(timezoneFromSettings(nextSettings));
            }

            loadedSectionsRef.current.add(section);
            setLoadedSections(new Set(loadedSectionsRef.current));
            setSectionErrors((current) => {
              if (current[section] === undefined) return current;
              const next = { ...current };
              delete next[section];
              return next;
            });
          } catch (loadError) {
            if (
              !mountedRef.current ||
              requestSeqRef.current[section] !== seq ||
              controller.signal.aborted ||
              isAbortError(loadError)
            ) {
              return;
            }
            if (section !== 'settings') {
              setSectionErrors((current) => ({
                ...current,
                [section]: errorMessage(loadError, 'Failed to load admin data'),
              }));
            }
          } finally {
            if (abortControllersRef.current[section] === controller) {
              delete abortControllersRef.current[section];
            }
            if (mountedRef.current && requestSeqRef.current[section] === seq) {
              setSectionLoading((current) =>
                current[section] ? { ...current, [section]: false } : current,
              );
            }
          }
        }),
      );

      if (refresh && mountedRef.current) {
        setIsRefreshing(false);
      }
    },
    [],
  );

  useEffect(() => {
    if (!visible) {
      abortAllSectionRequests();
      loadedSectionsRef.current.clear();
      setLoadedSections(new Set());
      setSectionLoading(INITIAL_SECTION_LOADING);
      setResetToken(null);
      return;
    }
    void loadSections(sectionsForTab(activeTab), { force: false });
  }, [abortAllSectionRequests, activeTab, loadSections, sectionsForTab, visible]);

  useEffect(() => {
    if (activeTab !== 'users') {
      setResetToken(null);
    }
  }, [activeTab]);

  useEffect(() => {
    if (!visibleTabs.some((tab) => tab.id === activeTab)) {
      setActiveTab('overview');
    }
  }, [activeTab, visibleTabs]);

  const filteredUsers = useMemo(() => {
    const query = search.trim().toLowerCase();
    return users.filter((user) => {
      const matchesStatus = statusFilter === 'all' || user.status === statusFilter;
      const haystack = `${user.username} ${user.email} ${user.display_name}`.toLowerCase();
      return matchesStatus && (query === '' || haystack.includes(query));
    });
  }, [search, statusFilter, users]);

  const usersById = useMemo(() => {
    return new Map(users.map((user) => [user.id, user]));
  }, [users]);

  const handleSettingsChange = useCallback((changed?: { timezone?: string }) => {
    if (changed?.timezone) {
      setTimezone(normalizeTimezone(changed.timezone));
    }
  }, []);

  async function handleCreateUser(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (!canCreateUsers || creatingUser) {
      return;
    }
    setCreatingUser(true);
    setError(null);
    try {
      const createdUser = await createAdminUser({
        username: newUser.username.trim(),
        email: newUser.email.trim(),
        display_name: newUser.display_name.trim(),
        password: newUser.password,
        must_change_password: newUser.must_change_password,
      });
      if (!mountedRef.current) return;
      setUsers((current) =>
        current.some((candidate) => candidate.id === createdUser.id)
          ? current
          : [...current, createdUser],
      );
      setDashboard((current) => ({
        ...current,
        stats: {
          ...current.stats,
          total_users: current.stats.total_users + 1,
          active_users:
            createdUser.status === 'active'
              ? current.stats.active_users + 1
              : current.stats.active_users,
          disabled_users:
            createdUser.status === 'disabled'
              ? current.stats.disabled_users + 1
              : current.stats.disabled_users,
          locked_users:
            createdUser.status === 'locked'
              ? current.stats.locked_users + 1
              : current.stats.locked_users,
        },
      }));
      setNewUser({
        username: '',
        email: '',
        display_name: '',
        password: '',
        must_change_password: true,
      });
    } catch (createError) {
      if (mountedRef.current) {
        setError(errorMessage(createError, 'Failed to create user'));
      }
    } finally {
      if (mountedRef.current) {
        setCreatingUser(false);
      }
    }
  }

  async function patchUser(
    user: AuthUser,
    payload: { display_name?: string; email?: string },
  ): Promise<boolean> {
    if (!canUpdateUsers) {
      return false;
    }
    beginSavingUser(user.id);
    setError(null);
    try {
      const updatedUser = await updateAdminUser(user.id, payload);
      if (mountedRef.current) {
        setUsers((current) =>
          current.map((candidate) => (candidate.id === updatedUser.id ? updatedUser : candidate)),
        );
      }
      return true;
    } catch (updateError) {
      if (mountedRef.current) {
        setError(errorMessage(updateError, 'Failed to update user'));
      }
      return false;
    } finally {
      endSavingUser(user.id);
    }
  }

  function requestChangeStatus(user: AuthUser, status: string) {
    if (!canUpdateUsers || ((status === 'disabled' || status === 'locked') && !canDisableUsers)) {
      return;
    }
    if (status === user.status) {
      return;
    }
    setPendingConfirm({ kind: 'change-status', user, status });
  }

  function requestAssignRole(user: AuthUser) {
    if (!canAssignRoles) {
      return;
    }
    const roleId = selectedRoleByUser[user.id];
    if (!roleId) {
      return;
    }
    const role = roles.find((candidate) => candidate.id === roleId);
    setPendingConfirm({
      kind: 'assign-role',
      user,
      roleId,
      roleName: role?.name ?? 'role',
    });
  }

  function requestRemoveRole(user: AuthUser, roleName: string) {
    if (!canAssignRoles) {
      return;
    }
    const role = roles.find(
      (candidate) => candidate.name === roleName || candidate.id === roleName,
    );
    if (!role) {
      return;
    }
    setPendingConfirm({
      kind: 'remove-role',
      user,
      roleId: role.id,
      roleName: role.name,
    });
  }

  function requestResetPassword(user: AuthUser) {
    if (!canUpdateUsers) {
      return;
    }
    setPendingConfirm({ kind: 'reset-password', user });
  }

  async function executePendingConfirm() {
    if (!pendingConfirm || confirmBusy) return;
    const action = pendingConfirm;
    setConfirmBusy(true);
    beginSavingUser(action.user.id);
    setError(null);
    try {
      if (action.kind === 'change-status') {
        const updatedUser = await setAdminUserStatus(action.user.id, action.status);
        if (mountedRef.current) {
          setUsers((current) =>
            current.map((candidate) => (candidate.id === updatedUser.id ? updatedUser : candidate)),
          );
          setDashboard((current) => ({
            ...current,
            stats: updateStatsForStatusTransition(
              current.stats,
              action.user.status,
              updatedUser.status,
            ),
          }));
        }
      } else if (action.kind === 'assign-role') {
        const updatedUser = await assignAdminUserRole(action.user.id, action.roleId);
        if (mountedRef.current) {
          setUsers((current) =>
            current.map((candidate) => (candidate.id === updatedUser.id ? updatedUser : candidate)),
          );
        }
      } else if (action.kind === 'remove-role') {
        await removeAdminUserRole(action.user.id, action.roleId);
        if (mountedRef.current) {
          setUsers((current) =>
            current.map((candidate) =>
              candidate.id === action.user.id
                ? {
                    ...candidate,
                    roles: candidate.roles.filter(
                      (name) => name !== action.roleName && name !== action.roleId,
                    ),
                  }
                : candidate,
            ),
          );
        }
      } else if (action.kind === 'reset-password') {
        const response = await createAdminPasswordReset(action.user.id);
        if (mountedRef.current) {
          setResetToken({ username: action.user.username, token: response.reset_token });
        }
      }
    } catch (actionError) {
      if (mountedRef.current) {
        const fallback =
          action.kind === 'change-status'
            ? 'Failed to update status'
            : action.kind === 'assign-role'
              ? 'Failed to assign role'
              : action.kind === 'remove-role'
                ? 'Failed to remove role'
                : 'Failed to create reset token';
        setError(errorMessage(actionError, fallback));
      }
    } finally {
      endSavingUser(action.user.id);
      if (mountedRef.current) {
        setConfirmBusy(false);
        setPendingConfirm(null);
      }
    }
  }

  function toggleRolePermission(roleId: string, permission: string) {
    setRoleSaveMessage(null);
    setRolePermissionDrafts((current) => {
      const currentPermissions = current[roleId] ?? [];
      const hasPermissionKey = currentPermissions.includes(permission);
      const nextPermissions = hasPermissionKey
        ? currentPermissions.filter((candidate) => candidate !== permission)
        : [...currentPermissions, permission];
      return { ...current, [roleId]: nextPermissions };
    });
  }

  async function saveRolePermissions(role: AdminRole) {
    if (!canUpdateRoles || role.id === 'super_admin' || savingRoleId !== null) {
      return;
    }
    const nextPermissions = rolePermissionDrafts[role.id] ?? [];
    setSavingRoleId(role.id);
    setError(null);
    setRoleSaveMessage(null);
    try {
      const updatedRole = await updateAdminRolePermissions(role.id, nextPermissions);
      if (!mountedRef.current) return;
      setRoles((current) =>
        current.map((candidate) => (candidate.id === updatedRole.id ? updatedRole : candidate)),
      );
      setRolePermissionDrafts((current) => ({
        ...current,
        [updatedRole.id]: [...updatedRole.permissions],
      }));
      setRoleSaveMessage('Role permissions saved.');
    } catch (roleError) {
      if (mountedRef.current) {
        setError(errorMessage(roleError, 'Failed to update role permissions'));
      }
    } finally {
      if (mountedRef.current) {
        setSavingRoleId(null);
      }
    }
  }

  const handleTabKeyDown = (event: KeyboardEvent<HTMLButtonElement>, index: number) => {
    if (visibleTabs.length === 0) return;
    let nextIndex: number | null = null;
    if (event.key === 'ArrowRight') {
      nextIndex = (index + 1) % visibleTabs.length;
    } else if (event.key === 'ArrowLeft') {
      nextIndex = (index - 1 + visibleTabs.length) % visibleTabs.length;
    } else if (event.key === 'Home') {
      nextIndex = 0;
    } else if (event.key === 'End') {
      nextIndex = visibleTabs.length - 1;
    }
    if (nextIndex !== null) {
      event.preventDefault();
      const nextTab = visibleTabs[nextIndex];
      setActiveTab(nextTab.id);
      tabRefs.current[nextTab.id]?.focus();
    }
  };

  const activeTabSections = sectionsForTab(activeTab);
  const activeTabErrors = [
    ...new Set(
      activeTabSections
        .map((section) => sectionErrors[section])
        .filter((msg): msg is string => Boolean(msg)),
    ),
  ];

  const isActiveTabInitialLoading =
    (activeTab === 'overview' && sectionLoading.dashboard && !loadedSections.has('dashboard')) ||
    (activeTab === 'users' && sectionLoading.users && !loadedSections.has('users')) ||
    (activeTab === 'roles' &&
      (sectionLoading.roles || sectionLoading.permissions) &&
      (!loadedSections.has('roles') || !loadedSections.has('permissions'))) ||
    (activeTab === 'audit' && sectionLoading.audit && !loadedSections.has('audit'));

  const confirmDialogConfig = pendingConfirm
    ? pendingConfirm.kind === 'change-status'
      ? {
          title: 'Confirm status change',
          message: `Change ${pendingConfirm.user.username} status to ${pendingConfirm.status}?`,
          confirmLabel: 'Change status',
          tone: (pendingConfirm.status === 'active' ? 'primary' : 'danger') as 'primary' | 'danger',
        }
      : pendingConfirm.kind === 'assign-role'
        ? {
            title: 'Assign role',
            message: `Assign ${pendingConfirm.roleName} to ${pendingConfirm.user.username}?`,
            confirmLabel: 'Assign role',
            tone: 'primary' as const,
          }
        : pendingConfirm.kind === 'remove-role'
          ? {
              title: 'Remove role',
              message: `Remove ${pendingConfirm.roleName} from ${pendingConfirm.user.username}?`,
              confirmLabel: 'Remove role',
              tone: 'danger' as const,
            }
          : {
              title: 'Reset password',
              message: `Create a one-time password reset token for ${pendingConfirm.user.username}?`,
              confirmLabel: 'Create reset token',
              tone: 'danger' as const,
            }
    : null;

  return (
    <div className="min-h-full px-4 py-6 sm:px-6 lg:px-8">
      <div className="mx-auto flex max-w-7xl flex-col gap-5">
        <PageHeader
          title="Admin"
          description="Users, roles, and access events."
          actions={
            <Button
              variant="secondary"
              size="sm"
              disabled={isRefreshing}
              loading={isRefreshing}
              leftIcon={<MaterialIcon name="refresh" size={16} />}
              onClick={() =>
                void loadSections(sectionsForTab(activeTab), { force: true, isRefresh: true })
              }
            >
              {isRefreshing ? 'Refreshing...' : 'Refresh'}
            </Button>
          }
        />

        <div
          className="flex items-center gap-1 overflow-x-auto border-b border-outline"
          role="tablist"
          aria-label="Admin sections"
        >
          {visibleTabs.map((tab, index) => (
            <button
              key={tab.id}
              ref={(el) => {
                tabRefs.current[tab.id] = el;
              }}
              id={`admin-tab-${tab.id}`}
              type="button"
              role="tab"
              aria-selected={activeTab === tab.id}
              aria-controls={`admin-tabpanel-${tab.id}`}
              tabIndex={activeTab === tab.id ? 0 : -1}
              onClick={() => setActiveTab(tab.id)}
              onKeyDown={(event) => handleTabKeyDown(event, index)}
              className={`relative -mb-px border-b-2 px-3.5 py-2.5 text-sm whitespace-nowrap transition-colors duration-150 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-focus-ring focus-visible:ring-inset ${
                activeTab === tab.id
                  ? 'border-primary font-semibold text-on-bg'
                  : 'border-transparent font-medium text-on-bg-secondary hover:border-outline-strong hover:text-on-bg'
              }`}
            >
              {tab.label}
            </button>
          ))}
        </div>

        {error && <InlineNotice tone="warning">{error}</InlineNotice>}

        {activeTabErrors.map((sectionError) => (
          <InlineNotice key={sectionError} tone="warning">
            {sectionError}
          </InlineNotice>
        ))}

        {resetToken && (
          <Sheet padded>
            <div className="flex items-center justify-between gap-3">
              <div className="text-sm font-semibold text-on-bg">
                One-time reset token for {resetToken.username}
              </div>
              <Button
                variant="secondary"
                size="xs"
                onClick={() => setResetToken(null)}
                aria-label="Dismiss reset token"
                leftIcon={<MaterialIcon name="close" size={14} />}
              >
                Dismiss
              </Button>
            </div>
            <div className="mt-2.5 rounded-md border border-outline bg-surface-container px-3 py-2 font-mono text-sm theia-tabular text-on-bg">
              {resetToken.token}
            </div>
            <p className="mt-2 text-xs text-on-bg-secondary">
              Use this token from the sign-in reset form to set a new password. It is not a login
              password.
            </p>
          </Sheet>
        )}

        <div
          id={`admin-tabpanel-${activeTab}`}
          role="tabpanel"
          aria-labelledby={`admin-tab-${activeTab}`}
        >
          {activeTab === 'node-import' && canImportNodes ? (
            <DeviceImportPanel canReadCredentials={canReadCredentials} onOpenMap={onOpenMap} />
          ) : isActiveTabInitialLoading ? (
            <div className="rounded-xl border border-outline bg-surface p-6 text-sm text-on-bg-secondary">
              Loading admin data
            </div>
          ) : (
            <>
              {activeTab === 'overview' && (
                <section className="flex flex-col gap-5">
                  <Sheet>
                    <div className="grid grid-cols-2 divide-x divide-y divide-outline sm:grid-cols-3 lg:grid-cols-6 lg:divide-y-0">
                      <StatTile label="Total users" value={dashboard.stats.total_users} />
                      <StatTile label="Active" value={dashboard.stats.active_users} />
                      <StatTile label="Disabled" value={dashboard.stats.disabled_users} />
                      <StatTile label="Locked" value={dashboard.stats.locked_users} />
                      <StatTile label="Recent logins" value={dashboard.stats.recent_logins} />
                      <StatTile
                        label="Failed attempts"
                        value={dashboard.stats.recent_failed_login_attempts}
                      />
                    </div>
                  </Sheet>
                  {canOpenTheiaMetrics && onOpenMonitoring && (
                    <Sheet padded>
                      <div className="flex flex-wrap items-center justify-between gap-3">
                        <div className="flex min-w-0 items-center gap-3">
                          <div className="flex h-9 w-9 shrink-0 items-center justify-center rounded-md border border-outline bg-surface-container text-primary">
                            <MaterialIcon name="speed" size={18} />
                          </div>
                          <div className="min-w-0">
                            <h3 className="text-sm font-semibold text-on-bg">Theia Metrics</h3>
                            <p className="text-xs text-on-bg-secondary">
                              Inspect backend runtime, SNMP polling throughput, database pools, and
                              remote write health.
                            </p>
                          </div>
                        </div>
                        <Button
                          variant="secondary"
                          size="sm"
                          leftIcon={<MaterialIcon name="open_in_new" size={15} />}
                          onClick={() =>
                            onOpenMonitoring({
                              tab: 'dashboards',
                              dashboardUid: BUILTIN_DASHBOARD_UIDS.THEIA_METRICS,
                            })
                          }
                        >
                          Open Theia Metrics
                        </Button>
                      </div>
                    </Sheet>
                  )}
                  <AuditTable
                    logs={dashboard.recent_audit_logs}
                    usersById={usersById}
                    timezone={timezone}
                    compact
                  />
                </section>
              )}

              {activeTab === 'users' && (
                <section className="flex flex-col gap-4">
                  {canCreateUsers && (
                    <form
                      className="grid gap-3 rounded-lg border border-outline-subtle bg-surface p-4 md:grid-cols-6"
                      onSubmit={(event) => {
                        void handleCreateUser(event);
                      }}
                    >
                      <input
                        aria-label="New username"
                        className="rounded-md border border-outline-subtle bg-bg px-3 py-2 text-sm outline-none focus:border-primary"
                        placeholder="Username"
                        value={newUser.username}
                        onChange={(event) =>
                          setNewUser((current) => ({
                            ...current,
                            username: event.target.value,
                          }))
                        }
                      />
                      <input
                        aria-label="New email"
                        className="rounded-md border border-outline-subtle bg-bg px-3 py-2 text-sm outline-none focus:border-primary"
                        placeholder="Email"
                        value={newUser.email}
                        onChange={(event) =>
                          setNewUser((current) => ({
                            ...current,
                            email: event.target.value,
                          }))
                        }
                      />
                      <input
                        aria-label="New display name"
                        className="rounded-md border border-outline-subtle bg-bg px-3 py-2 text-sm outline-none focus:border-primary"
                        placeholder="Display name"
                        value={newUser.display_name}
                        onChange={(event) =>
                          setNewUser((current) => ({
                            ...current,
                            display_name: event.target.value,
                          }))
                        }
                      />
                      <input
                        aria-label="Initial password"
                        className="rounded-md border border-outline-subtle bg-bg px-3 py-2 text-sm outline-none focus:border-primary"
                        placeholder="Initial password"
                        type="password"
                        value={newUser.password}
                        onChange={(event) =>
                          setNewUser((current) => ({
                            ...current,
                            password: event.target.value,
                          }))
                        }
                      />
                      <label className="flex items-center gap-2 text-sm text-on-bg-secondary">
                        <input
                          type="checkbox"
                          checked={newUser.must_change_password}
                          onChange={(event) =>
                            setNewUser((current) => ({
                              ...current,
                              must_change_password: event.target.checked,
                            }))
                          }
                        />
                        Require change
                      </label>
                      <button
                        type="submit"
                        disabled={creatingUser || !newUser.username.trim() || !newUser.password}
                        className="rounded-md bg-primary px-3 py-2 text-sm font-semibold text-on-primary disabled:cursor-not-allowed disabled:opacity-60"
                      >
                        Create user
                      </button>
                    </form>
                  )}

                  <div className="flex flex-wrap gap-2">
                    <input
                      aria-label="Search users"
                      className="min-w-64 rounded-md border border-outline-subtle bg-surface px-3 py-2 text-sm outline-none focus:border-primary"
                      placeholder="Search users"
                      value={search}
                      onChange={(event) => setSearch(event.target.value)}
                    />
                    <select
                      aria-label="Filter users by status"
                      className="rounded-md border border-outline-subtle bg-surface py-2 pl-3 pr-8 text-sm outline-none focus:border-primary"
                      value={statusFilter}
                      onChange={(event) => setStatusFilter(event.target.value)}
                    >
                      <option value="all">All statuses</option>
                      <option value="active">Active</option>
                      <option value="disabled">Disabled</option>
                      <option value="locked">Locked</option>
                    </select>
                  </div>

                  <UserTable
                    users={filteredUsers}
                    roles={roles}
                    savingUserIds={savingUserIds}
                    selectedRoleByUser={selectedRoleByUser}
                    onSelectedRoleChange={(userId, roleId) =>
                      setSelectedRoleByUser((current) => ({
                        ...current,
                        [userId]: roleId,
                      }))
                    }
                    onPatchUser={patchUser}
                    onChangeStatus={requestChangeStatus}
                    onAssignRole={requestAssignRole}
                    onRemoveRole={requestRemoveRole}
                    onResetPassword={requestResetPassword}
                    canUpdateUsers={canUpdateUsers}
                    canDisableUsers={canDisableUsers}
                    canAssignRoles={canAssignRoles}
                  />
                </section>
              )}

              {activeTab === 'roles' && (
                <RolesTable
                  roles={roles}
                  permissions={permissions}
                  canUpdateRoles={canUpdateRoles}
                  drafts={rolePermissionDrafts}
                  savingRoleId={savingRoleId}
                  saveMessage={roleSaveMessage}
                  onTogglePermission={toggleRolePermission}
                  onSaveRole={saveRolePermissions}
                />
              )}
              {activeTab === 'audit' && (
                <AuditTable logs={auditLogs} usersById={usersById} timezone={timezone} />
              )}
              {activeTab === 'settings' && canManageSettings && (
                <section className="rounded-lg border border-outline-subtle bg-surface">
                  <SettingsPanel onSettingsChange={handleSettingsChange} />
                </section>
              )}
            </>
          )}
        </div>
      </div>

      <ConfirmDialog
        open={confirmDialogConfig !== null}
        title={confirmDialogConfig?.title ?? ''}
        message={confirmDialogConfig?.message ?? ''}
        confirmLabel={confirmDialogConfig?.confirmLabel}
        tone={confirmDialogConfig?.tone ?? 'danger'}
        busy={confirmBusy}
        onConfirm={() => {
          void executePendingConfirm();
        }}
        onCancel={() => {
          if (!confirmBusy) {
            setPendingConfirm(null);
          }
        }}
      />
    </div>
  );
}

type UserProfileDraft = {
  display_name?: string;
  email?: string;
  baseDisplayName: string;
  baseEmail: string;
};

function UserTable({
  users,
  roles,
  savingUserIds,
  selectedRoleByUser,
  onSelectedRoleChange,
  onPatchUser,
  onChangeStatus,
  onAssignRole,
  onRemoveRole,
  onResetPassword,
  canUpdateUsers,
  canDisableUsers,
  canAssignRoles,
}: {
  users: AuthUser[];
  roles: AdminRole[];
  savingUserIds: ReadonlySet<string>;
  selectedRoleByUser: Record<string, string>;
  onSelectedRoleChange: (userId: string, roleId: string) => void;
  onPatchUser: (
    user: AuthUser,
    payload: { display_name?: string; email?: string },
  ) => Promise<boolean>;
  onChangeStatus: (user: AuthUser, status: string) => void;
  onAssignRole: (user: AuthUser) => void;
  onRemoveRole: (user: AuthUser, roleName: string) => void;
  onResetPassword: (user: AuthUser) => void;
  canUpdateUsers: boolean;
  canDisableUsers: boolean;
  canAssignRoles: boolean;
}) {
  const [draftsByUserId, setDraftsByUserId] = useState<Record<string, UserProfileDraft>>({});

  useEffect(() => {
    setDraftsByUserId((current) => {
      const next: Record<string, UserProfileDraft> = {};
      let changed = false;
      for (const user of users) {
        const existing = current[user.id];
        if (!existing) {
          continue;
        }
        const nextDisplayName =
          existing.baseDisplayName === user.display_name ? existing.display_name : undefined;
        const nextEmail = existing.baseEmail === user.email ? existing.email : undefined;
        if (nextDisplayName === undefined && nextEmail === undefined) {
          changed = true;
          continue;
        }
        if (
          nextDisplayName !== existing.display_name ||
          nextEmail !== existing.email ||
          existing.baseDisplayName !== user.display_name ||
          existing.baseEmail !== user.email
        ) {
          changed = true;
          next[user.id] = {
            ...(nextDisplayName !== undefined ? { display_name: nextDisplayName } : {}),
            ...(nextEmail !== undefined ? { email: nextEmail } : {}),
            baseDisplayName: user.display_name,
            baseEmail: user.email,
          };
        } else {
          next[user.id] = existing;
        }
      }
      if (!changed && Object.keys(current).length === Object.keys(next).length) {
        return current;
      }
      return next;
    });
  }, [users]);

  const updateDraftField = (user: AuthUser, field: 'display_name' | 'email', value: string) => {
    setDraftsByUserId((current) => {
      const existing = current[user.id];
      const nextDisplayName =
        field === 'display_name'
          ? value
          : existing && existing.baseDisplayName === user.display_name
            ? existing.display_name
            : undefined;
      const nextEmail =
        field === 'email'
          ? value
          : existing && existing.baseEmail === user.email
            ? existing.email
            : undefined;
      return {
        ...current,
        [user.id]: {
          ...(nextDisplayName !== undefined ? { display_name: nextDisplayName } : {}),
          ...(nextEmail !== undefined ? { email: nextEmail } : {}),
          baseDisplayName: user.display_name,
          baseEmail: user.email,
        },
      };
    });
  };

  const handleProfileBlur = async (
    user: AuthUser,
    field: 'display_name' | 'email',
    value: string,
  ) => {
    if (value === user[field]) {
      return;
    }
    await onPatchUser(user, { [field]: value });
    // Clear the patched field's draft after completion so the input always reflects
    // the authoritative server value (including server-side normalization or rollback on failure).
    setDraftsByUserId((current) => {
      const existing = current[user.id];
      if (!existing) {
        return current;
      }
      const nextDraft: UserProfileDraft = { ...existing };
      if (field === 'display_name') {
        delete nextDraft.display_name;
      } else {
        delete nextDraft.email;
      }
      const next = { ...current };
      if (nextDraft.display_name === undefined && nextDraft.email === undefined) {
        delete next[user.id];
      } else {
        next[user.id] = nextDraft;
      }
      return next;
    });
  };

  if (users.length === 0) {
    return (
      <div className="rounded-lg border border-outline-subtle bg-surface p-6 text-sm text-on-bg-secondary">
        No users match the current filters.
      </div>
    );
  }

  return (
    <div className="overflow-x-auto rounded-lg border border-outline-subtle bg-surface">
      <table className="w-full min-w-full text-sm">
        <thead className="bg-surface-container text-left text-xs uppercase text-on-bg-secondary">
          <tr>
            <th className="px-3 py-2 font-semibold">User</th>
            <th className="px-3 py-2 font-semibold">Profile</th>
            <th className="px-3 py-2 font-semibold">Status</th>
            <th className="px-3 py-2 font-semibold">Roles</th>
            <th className="px-3 py-2 font-semibold">Actions</th>
          </tr>
        </thead>
        <tbody>
          {users.map((user) => {
            const disabled = savingUserIds.has(user.id);
            const draft = draftsByUserId[user.id];
            const displayNameValue =
              draft &&
              draft.baseDisplayName === user.display_name &&
              draft.display_name !== undefined
                ? draft.display_name
                : user.display_name;
            const emailValue =
              draft && draft.baseEmail === user.email && draft.email !== undefined
                ? draft.email
                : user.email;
            return (
              <tr key={user.id} className="border-t border-outline-subtle">
                <td className="px-3 py-3 align-top">
                  <div className="font-semibold text-on-bg">{user.username}</div>
                  <div className="text-xs text-on-bg-secondary">{user.id}</div>
                </td>
                <td className="px-3 py-3 align-top">
                  {canUpdateUsers ? (
                    <div className="flex min-w-64 flex-col gap-2">
                      <input
                        aria-label={`Display name for ${user.username}`}
                        value={displayNameValue}
                        disabled={disabled}
                        onChange={(event) =>
                          updateDraftField(user, 'display_name', event.target.value)
                        }
                        className="rounded-md border border-outline-subtle bg-bg px-2 py-1.5 outline-none focus:border-primary disabled:opacity-60"
                        onBlur={(event) => {
                          void handleProfileBlur(user, 'display_name', event.target.value);
                        }}
                      />
                      <input
                        aria-label={`Email for ${user.username}`}
                        value={emailValue}
                        disabled={disabled}
                        onChange={(event) => updateDraftField(user, 'email', event.target.value)}
                        className="rounded-md border border-outline-subtle bg-bg px-2 py-1.5 outline-none focus:border-primary disabled:opacity-60"
                        onBlur={(event) => {
                          void handleProfileBlur(user, 'email', event.target.value);
                        }}
                      />
                    </div>
                  ) : (
                    <div className="min-w-64 text-sm text-on-bg">
                      <div>{user.display_name}</div>
                      <div className="text-on-bg-secondary">{user.email}</div>
                    </div>
                  )}
                </td>
                <td className="px-3 py-3 align-top">
                  {canUpdateUsers ? (
                    <select
                      aria-label={`Status for ${user.username}`}
                      className="rounded-md border border-outline-subtle bg-bg px-2 py-1.5 outline-none focus:border-primary"
                      value={user.status}
                      disabled={disabled}
                      onChange={(event) => onChangeStatus(user, event.target.value)}
                    >
                      <option value="active">Active</option>
                      <option value="disabled" disabled={!canDisableUsers}>
                        Disabled
                      </option>
                      <option value="locked" disabled={!canDisableUsers}>
                        Locked
                      </option>
                    </select>
                  ) : (
                    <span className="text-on-bg">{user.status}</span>
                  )}
                  {user.must_change_password && (
                    <div className="mt-1 text-xs text-warning">Password change pending</div>
                  )}
                </td>
                <td className="px-3 py-3 align-top">
                  <div className="flex max-w-xs flex-wrap gap-1">
                    {user.roles.length === 0 ? (
                      <span className="text-on-bg-secondary">No roles</span>
                    ) : (
                      user.roles.map((roleName) => (
                        <span
                          key={roleName}
                          className="inline-flex items-center gap-1 rounded-md border border-outline-subtle bg-surface-container px-2 py-1 text-xs text-on-bg"
                        >
                          {roleName}
                          {canAssignRoles && (
                            <button
                              type="button"
                              disabled={disabled}
                              onClick={() => onRemoveRole(user, roleName)}
                              className="inline-flex items-center text-on-bg-secondary hover:text-on-bg disabled:opacity-60"
                              aria-label={`Remove ${roleName} from ${user.username}`}
                              title={`Remove ${roleName}`}
                            >
                              <MaterialIcon name="close" size={14} />
                            </button>
                          )}
                        </span>
                      ))
                    )}
                  </div>
                  {canAssignRoles && (
                    <div className="mt-2 flex gap-2">
                      <select
                        aria-label={`Role to assign to ${user.username}`}
                        className="min-w-[8.5rem] max-w-44 rounded-md border border-outline-subtle bg-bg py-1.5 pl-2.5 pr-8 outline-none focus:border-primary"
                        value={selectedRoleByUser[user.id] ?? ''}
                        disabled={disabled}
                        onChange={(event) => onSelectedRoleChange(user.id, event.target.value)}
                      >
                        <option value="">Assign role</option>
                        {roles.map((role) => (
                          <option key={role.id} value={role.id}>
                            {role.name}
                          </option>
                        ))}
                      </select>
                      <button
                        type="button"
                        disabled={disabled || !selectedRoleByUser[user.id]}
                        onClick={() => onAssignRole(user)}
                        className="rounded-md border border-outline-subtle bg-surface-container px-2 py-1.5 text-xs text-on-bg disabled:opacity-60"
                      >
                        Assign
                      </button>
                    </div>
                  )}
                  <div className="mt-1 text-xs text-on-bg-secondary">{rolesLabel(user)}</div>
                </td>
                <td className="px-3 py-3 align-top">
                  <div className="flex flex-wrap gap-2">
                    {canUpdateUsers && (user.status !== 'active' || canDisableUsers) && (
                      <button
                        type="button"
                        disabled={disabled}
                        onClick={() =>
                          onChangeStatus(user, user.status === 'active' ? 'disabled' : 'active')
                        }
                        className="inline-flex items-center gap-1 rounded-md border border-outline-subtle bg-surface-container px-2 py-1.5 text-xs text-on-bg disabled:opacity-60"
                        aria-label={`${user.status === 'active' ? 'Disable' : 'Enable'} user ${
                          user.username
                        }`}
                      >
                        <MaterialIcon
                          name={user.status === 'active' ? 'block' : 'check_circle'}
                          size={16}
                        />
                        {user.status === 'active' ? 'Disable' : 'Enable'}
                      </button>
                    )}
                    {canUpdateUsers && (
                      <button
                        type="button"
                        disabled={disabled}
                        onClick={() => onResetPassword(user)}
                        className="inline-flex items-center gap-1 rounded-md border border-outline-subtle bg-surface-container px-2 py-1.5 text-xs text-on-bg disabled:opacity-60"
                        aria-label={`Reset password for ${user.username}`}
                      >
                        <MaterialIcon name="key" size={16} />
                        Reset
                      </button>
                    )}
                  </div>
                </td>
              </tr>
            );
          })}
        </tbody>
      </table>
    </div>
  );
}

function RolesTable({
  roles,
  permissions,
  canUpdateRoles,
  drafts,
  savingRoleId,
  saveMessage,
  onTogglePermission,
  onSaveRole,
}: {
  roles: AdminRole[];
  permissions: string[];
  canUpdateRoles: boolean;
  drafts: Record<string, string[]>;
  savingRoleId: string | null;
  saveMessage: string | null;
  onTogglePermission: (roleId: string, permission: string) => void;
  onSaveRole: (role: AdminRole) => void;
}) {
  const groupedPermissions = useMemo(() => groupPermissionKeys(permissions), [permissions]);

  return (
    <div className="flex flex-col gap-3">
      {saveMessage && (
        <div className="rounded-md border border-status-ok-border bg-status-ok-bg px-3 py-2 text-sm text-status-up">
          {saveMessage}
        </div>
      )}
      <div className="grid gap-4 lg:grid-cols-[minmax(0,1fr)_20rem]">
        <div className="overflow-x-auto rounded-lg border border-outline-subtle bg-surface">
          {roles.length === 0 ? (
            <div className="p-6 text-sm text-on-bg-secondary">No roles returned by the server.</div>
          ) : (
            <table className="w-full min-w-[48rem] text-sm">
              <thead className="bg-surface-container text-left text-xs uppercase text-on-bg-secondary">
                <tr>
                  <th className="px-3 py-2 font-semibold">Role</th>
                  <th className="px-3 py-2 font-semibold">Type</th>
                  <th className="px-3 py-2 font-semibold">Permissions</th>
                </tr>
              </thead>
              <tbody>
                {roles.map((role) => {
                  const draft = drafts[role.id] ?? role.permissions;
                  const draftSet = new Set(draft);
                  const isProtected = role.id === 'super_admin';
                  const isDirty = !samePermissionSet(draftSet, role.permissions);

                  return (
                    <tr key={role.id} className="border-t border-outline-subtle">
                      <td className="px-3 py-3 align-top">
                        <div className="font-semibold text-on-bg">{role.name}</div>
                        <div className="text-xs text-on-bg-secondary">{role.description}</div>
                      </td>
                      <td className="px-3 py-3 align-top text-on-bg-secondary">
                        {role.is_system_role ? 'System' : 'Custom'}
                      </td>
                      <td className="px-3 py-3 align-top">
                        {canUpdateRoles && !isProtected ? (
                          <div className="grid gap-3">
                            {groupedPermissions.map(([resource, keys]) => (
                              <fieldset
                                key={resource}
                                className="rounded-md border border-outline-subtle p-2"
                              >
                                <legend className="px-1 text-xs font-semibold text-on-bg-secondary">
                                  {resource}
                                </legend>
                                <div className="grid gap-1 sm:grid-cols-2">
                                  {keys.map((permission) => (
                                    <label
                                      key={permission}
                                      className="flex min-w-0 items-center gap-2 text-xs text-on-bg"
                                    >
                                      <input
                                        type="checkbox"
                                        aria-label={`${permission} for ${role.name}`}
                                        checked={draftSet.has(permission)}
                                        disabled={savingRoleId !== null}
                                        onChange={() => onTogglePermission(role.id, permission)}
                                      />
                                      <span className="break-all">{permission}</span>
                                    </label>
                                  ))}
                                </div>
                              </fieldset>
                            ))}
                            <button
                              type="button"
                              aria-label={`Save role permissions for ${role.name}`}
                              disabled={!isDirty || savingRoleId !== null}
                              onClick={() => onSaveRole(role)}
                              className="inline-flex w-fit items-center gap-2 rounded-md bg-primary px-3 py-1.5 text-xs font-semibold text-on-primary disabled:cursor-not-allowed disabled:opacity-50"
                            >
                              <MaterialIcon name="check_circle" className="text-sm" />
                              {savingRoleId === role.id ? 'Saving...' : 'Save'}
                            </button>
                          </div>
                        ) : (
                          <div className="flex flex-wrap gap-1">
                            {role.permissions.map((permission) => (
                              <span
                                key={permission}
                                className="rounded-md bg-surface-container px-2 py-1 text-xs text-on-bg"
                              >
                                {permission}
                              </span>
                            ))}
                            {isProtected && (
                              <span className="rounded-md bg-surface-container-high px-2 py-1 text-xs text-on-bg-secondary">
                                Protected recovery role
                              </span>
                            )}
                          </div>
                        )}
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          )}
        </div>
        <div className="rounded-lg border border-outline-subtle bg-surface p-4">
          <div className="mb-3 text-sm font-semibold text-on-bg">Permissions</div>
          <div className="flex flex-wrap gap-1">
            {permissions.length === 0 ? (
              <span className="text-sm text-on-bg-secondary">No permissions returned.</span>
            ) : (
              permissions.map((permission) => (
                <span
                  key={permission}
                  className="rounded-md bg-surface-container px-2 py-1 text-xs text-on-bg"
                >
                  {permission}
                </span>
              ))
            )}
          </div>
        </div>
      </div>
    </div>
  );
}

function groupPermissionKeys(permissions: string[]): Array<[string, string[]]> {
  const groups = new Map<string, string[]>();
  for (const permission of permissions) {
    const resource = permission.split(':').slice(0, -1).join(':') || permission;
    const values = groups.get(resource) ?? [];
    values.push(permission);
    groups.set(resource, values);
  }
  return [...groups.entries()].map(([resource, values]) => [resource, values.sort()]);
}

function samePermissionSet(leftSet: ReadonlySet<string>, right: readonly string[]): boolean {
  if (leftSet.size !== right.length) return false;
  return right.every((value) => leftSet.has(value));
}

const AuditTable = memo(function AuditTable({
  logs,
  usersById,
  timezone,
  compact = false,
}: {
  logs: AdminAuditLog[];
  usersById: Map<string, AuthUser>;
  timezone: string;
  compact?: boolean;
}) {
  const tableMinWidth = compact ? 'min-w-[42rem]' : 'min-w-[48rem]';
  const { formatter, timezone: normalizedTimezone } = useMemo(
    () => createAuditDateFormatter(timezone),
    [timezone],
  );

  return (
    <div className="overflow-x-auto rounded-xl border border-outline bg-surface">
      {logs.length === 0 ? (
        <div className="p-6 text-sm text-on-bg-secondary">No audit logs returned.</div>
      ) : (
        <table className={`w-full ${tableMinWidth} text-xs`}>
          <thead className="border-b border-outline bg-surface-container text-left text-[11px] font-semibold text-on-bg-secondary">
            <tr>
              <th className="px-3.5 py-2.5 font-semibold">Time</th>
              <th className="px-3.5 py-2.5 font-semibold">Actor</th>
              <th className="px-3.5 py-2.5 font-semibold">Action</th>
              {!compact && <th className="px-3.5 py-2.5 font-semibold">Resource</th>}
            </tr>
          </thead>
          <tbody className="divide-y divide-outline/70">
            {logs.map((log) => {
              const resourceLabel = auditResourceLabel(log, usersById);
              return (
                <tr key={log.id} className="transition-colors hover:bg-surface-container/60">
                  <td
                    className="px-3.5 py-2.5 font-mono text-xs theia-tabular text-on-bg-secondary whitespace-nowrap"
                    title={log.created_at}
                  >
                    {formatAuditTime(log.created_at, formatter, normalizedTimezone)}
                  </td>
                  <td className="px-3.5 py-2.5 text-on-bg" title={log.actor_user_id ?? 'system'}>
                    {auditUserLabel(log.actor_user_id, usersById)}
                  </td>
                  <td className="px-3.5 py-2.5 font-mono font-medium text-on-bg">{log.action}</td>
                  {!compact && (
                    <td
                      className="px-3.5 py-2.5 text-on-bg-secondary"
                      title={[log.resource, log.resource_id].filter(Boolean).join(':')}
                    >
                      {resourceLabel}
                    </td>
                  )}
                </tr>
              );
            })}
          </tbody>
        </table>
      )}
    </div>
  );
});
