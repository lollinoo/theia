DROP TABLE IF EXISTS monitoring_saved_log_queries;

DELETE FROM permissions
WHERE key IN (
    'monitoring:read',
    'logs:read',
    'dashboards:write',
    'alerts:manage',
    'datasources:manage',
    'monitoring:system:read'
);
