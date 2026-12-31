INSERT INTO permissions (id, key, description, resource, action) VALUES
    ('monitoring:read',        'monitoring:read',        'Read monitoring dashboards and metrics',                                    'monitoring',        'read'),
    ('logs:read',              'logs:read',              'Read device logs and log explorer',                                         'logs',              'read'),
    ('dashboards:write',       'dashboards:write',       'Create and edit monitoring dashboards',                                     'dashboards',        'write'),
    ('alerts:manage',          'alerts:manage',          'Manage alert rules, silences, and alert incidents',                         'alerts',            'manage'),
    ('datasources:manage',     'datasources:manage',     'Manage monitoring datasources, notification channels, and syslog settings', 'datasources',       'manage'),
    ('monitoring:system:read', 'monitoring:system:read', 'Read Theia system metrics and backend application logs',                    'monitoring:system', 'read')
ON CONFLICT (key) DO NOTHING;

INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id
FROM (VALUES
    ('super_admin', 'monitoring:read'),
    ('super_admin', 'logs:read'),
    ('super_admin', 'dashboards:write'),
    ('super_admin', 'alerts:manage'),
    ('super_admin', 'datasources:manage'),
    ('super_admin', 'monitoring:system:read'),
    ('admin',       'monitoring:read'),
    ('admin',       'logs:read'),
    ('admin',       'dashboards:write'),
    ('admin',       'alerts:manage'),
    ('admin',       'datasources:manage'),
    ('admin',       'monitoring:system:read'),
    ('manager',     'monitoring:read'),
    ('manager',     'logs:read'),
    ('manager',     'dashboards:write'),
    ('manager',     'alerts:manage'),
    ('user',        'monitoring:read'),
    ('user',        'logs:read'),
    ('viewer',      'monitoring:read'),
    ('viewer',      'logs:read')
) AS grants(role_name, perm_key)
JOIN roles r ON r.name = grants.role_name
JOIN permissions p ON p.key = grants.perm_key
ON CONFLICT (role_id, permission_id) DO NOTHING;

CREATE TABLE IF NOT EXISTS monitoring_saved_log_queries (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    filters_json JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_by TEXT NULL REFERENCES users(id) ON DELETE SET NULL,
    is_shared BOOLEAN NOT NULL DEFAULT TRUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_monitoring_saved_log_queries_created_by
    ON monitoring_saved_log_queries(created_by);

CREATE INDEX IF NOT EXISTS idx_monitoring_saved_log_queries_shared_updated
    ON monitoring_saved_log_queries(is_shared, updated_at DESC);
