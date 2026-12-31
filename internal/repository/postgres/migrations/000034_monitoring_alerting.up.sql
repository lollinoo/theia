CREATE TABLE IF NOT EXISTS monitoring_notification_channels (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL UNIQUE CHECK (length(btrim(name)) > 0),
    type TEXT NOT NULL CHECK (type IN ('webhook', 'telegram', 'email', 'slack')),
    enabled BOOLEAN NOT NULL DEFAULT TRUE,
    config_json JSONB NOT NULL DEFAULT '{}'::jsonb CHECK (jsonb_typeof(config_json) = 'object'),
    encrypted_secret TEXT NOT NULL DEFAULT '',
    created_by TEXT NULL REFERENCES users(id) ON DELETE SET NULL,
    updated_by TEXT NULL REFERENCES users(id) ON DELETE SET NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_monitoring_notification_channels_list
    ON monitoring_notification_channels (type ASC, name ASC, id ASC);

CREATE TABLE IF NOT EXISTS monitoring_alert_rules (
    id TEXT PRIMARY KEY,
    uid TEXT NOT NULL UNIQUE,
    name TEXT NOT NULL CHECK (length(btrim(name)) > 0),
    description TEXT NOT NULL DEFAULT '',
    rule_group TEXT NOT NULL DEFAULT 'custom' CHECK (length(btrim(rule_group)) > 0),
    kind TEXT NOT NULL CHECK (kind IN ('metric', 'log')),
    datasource_id TEXT NULL REFERENCES monitoring_datasources(id) ON DELETE SET NULL,
    query_expr TEXT NOT NULL DEFAULT '',
    condition_json JSONB NOT NULL DEFAULT '{}'::jsonb CHECK (jsonb_typeof(condition_json) = 'object'),
    eval_interval_seconds INTEGER NOT NULL DEFAULT 60 CHECK (eval_interval_seconds >= 15 AND eval_interval_seconds <= 3600),
    for_seconds INTEGER NOT NULL DEFAULT 60 CHECK (for_seconds >= 0 AND for_seconds <= 86400),
    resolve_for_seconds INTEGER NOT NULL DEFAULT 0 CHECK (resolve_for_seconds >= 0 AND resolve_for_seconds <= 86400),
    repeat_interval_seconds INTEGER NOT NULL DEFAULT 14400 CHECK (repeat_interval_seconds >= 0 AND repeat_interval_seconds <= 604800),
    severity TEXT NOT NULL DEFAULT 'warning' CHECK (severity IN ('critical', 'warning', 'info')),
    labels_json JSONB NOT NULL DEFAULT '{}'::jsonb CHECK (jsonb_typeof(labels_json) = 'object'),
    annotations_json JSONB NOT NULL DEFAULT '{}'::jsonb CHECK (jsonb_typeof(annotations_json) = 'object'),
    channel_ids_json JSONB NOT NULL DEFAULT '[]'::jsonb CHECK (jsonb_typeof(channel_ids_json) = 'array'),
    notify_on_resolve BOOLEAN NOT NULL DEFAULT TRUE,
    enabled BOOLEAN NOT NULL DEFAULT TRUE,
    is_builtin BOOLEAN NOT NULL DEFAULT FALSE,
    builtin_version INTEGER NOT NULL DEFAULT 0 CHECK (
        (is_builtin = FALSE AND builtin_version = 0) OR
        (is_builtin = TRUE AND builtin_version >= 1)
    ),
    required_permission TEXT NOT NULL DEFAULT '',
    last_eval_at TIMESTAMPTZ NULL,
    last_eval_error TEXT NOT NULL DEFAULT '',
    created_by TEXT NULL REFERENCES users(id) ON DELETE SET NULL,
    updated_by TEXT NULL REFERENCES users(id) ON DELETE SET NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT chk_monitoring_alert_rules_builtin_uid CHECK (
        (is_builtin = TRUE AND uid LIKE 'builtin-%') OR
        (is_builtin = FALSE AND uid NOT LIKE 'builtin-%')
    )
);

CREATE INDEX IF NOT EXISTS idx_monitoring_alert_rules_list
    ON monitoring_alert_rules (is_builtin DESC, rule_group ASC, name ASC, id ASC);

CREATE INDEX IF NOT EXISTS idx_monitoring_alert_rules_enabled
    ON monitoring_alert_rules (enabled, eval_interval_seconds)
    WHERE enabled = TRUE;

CREATE TABLE IF NOT EXISTS monitoring_alert_silences (
    id TEXT PRIMARY KEY,
    comment TEXT NOT NULL CHECK (length(btrim(comment)) > 0),
    rule_id TEXT NULL REFERENCES monitoring_alert_rules(id) ON DELETE CASCADE,
    device_id TEXT NULL REFERENCES devices(id) ON DELETE CASCADE,
    area_id TEXT NULL REFERENCES areas(id) ON DELETE CASCADE,
    matchers_json JSONB NOT NULL DEFAULT '[]'::jsonb CHECK (jsonb_typeof(matchers_json) = 'array'),
    starts_at TIMESTAMPTZ NOT NULL,
    ends_at TIMESTAMPTZ NOT NULL,
    expired_at TIMESTAMPTZ NULL,
    created_by TEXT NULL REFERENCES users(id) ON DELETE SET NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT chk_monitoring_alert_silences_time_bounds CHECK (ends_at > starts_at),
    CONSTRAINT chk_monitoring_alert_silences_scope CHECK (
        rule_id IS NOT NULL OR
        device_id IS NOT NULL OR
        area_id IS NOT NULL OR
        jsonb_array_length(matchers_json) > 0
    )
);

CREATE INDEX IF NOT EXISTS idx_monitoring_alert_silences_window
    ON monitoring_alert_silences (starts_at, ends_at);

CREATE INDEX IF NOT EXISTS idx_monitoring_alert_silences_active
    ON monitoring_alert_silences (ends_at DESC)
    WHERE expired_at IS NULL;

CREATE INDEX IF NOT EXISTS idx_monitoring_alert_silences_rule_id
    ON monitoring_alert_silences (rule_id)
    WHERE rule_id IS NOT NULL;

CREATE INDEX IF NOT EXISTS idx_monitoring_alert_silences_device_id
    ON monitoring_alert_silences (device_id)
    WHERE device_id IS NOT NULL;

CREATE INDEX IF NOT EXISTS idx_monitoring_alert_silences_area_id
    ON monitoring_alert_silences (area_id)
    WHERE area_id IS NOT NULL;

CREATE TABLE IF NOT EXISTS monitoring_alert_instances (
    id TEXT PRIMARY KEY,
    rule_id TEXT NOT NULL REFERENCES monitoring_alert_rules(id) ON DELETE CASCADE,
    fingerprint TEXT NOT NULL CHECK (length(btrim(fingerprint)) > 0),
    state TEXT NOT NULL CHECK (state IN ('pending', 'firing', 'resolved')),
    severity TEXT NOT NULL CHECK (severity IN ('critical', 'warning', 'info')),
    device_id TEXT NULL REFERENCES devices(id) ON DELETE SET NULL,
    summary TEXT NOT NULL DEFAULT '',
    labels_json JSONB NOT NULL DEFAULT '{}'::jsonb CHECK (jsonb_typeof(labels_json) = 'object'),
    annotations_json JSONB NOT NULL DEFAULT '{}'::jsonb CHECK (jsonb_typeof(annotations_json) = 'object'),
    value DOUBLE PRECISION NULL,
    pending_since TIMESTAMPTZ NULL,
    firing_since TIMESTAMPTZ NULL,
    resolved_at TIMESTAMPTZ NULL,
    last_eval_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    silenced BOOLEAN NOT NULL DEFAULT FALSE,
    last_notified_at TIMESTAMPTZ NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (rule_id, fingerprint)
);

CREATE INDEX IF NOT EXISTS idx_monitoring_alert_instances_state_updated
    ON monitoring_alert_instances (state, updated_at DESC);

CREATE INDEX IF NOT EXISTS idx_monitoring_alert_instances_device_state
    ON monitoring_alert_instances (device_id, state)
    WHERE device_id IS NOT NULL;

CREATE INDEX IF NOT EXISTS idx_monitoring_alert_instances_resolved_prune
    ON monitoring_alert_instances (resolved_at)
    WHERE state = 'resolved' AND resolved_at IS NOT NULL;

CREATE TABLE IF NOT EXISTS monitoring_alert_history (
    id TEXT PRIMARY KEY,
    rule_id TEXT NULL REFERENCES monitoring_alert_rules(id) ON DELETE SET NULL,
    rule_uid TEXT NOT NULL DEFAULT '',
    rule_name TEXT NOT NULL DEFAULT '',
    required_permission TEXT NOT NULL DEFAULT '',
    fingerprint TEXT NOT NULL CHECK (length(btrim(fingerprint)) > 0),
    event_type TEXT NOT NULL CHECK (
        event_type IN ('firing', 'resolved', 'silenced', 'notification_sent', 'notification_failed')
    ),
    previous_state TEXT NOT NULL DEFAULT '' CHECK (
        previous_state IN ('', 'ok', 'pending', 'firing', 'resolved')
    ),
    state TEXT NOT NULL DEFAULT '' CHECK (
        state IN ('', 'ok', 'pending', 'firing', 'resolved')
    ),
    severity TEXT NOT NULL DEFAULT 'warning' CHECK (severity IN ('critical', 'warning', 'info')),
    device_id TEXT NULL REFERENCES devices(id) ON DELETE SET NULL,
    summary TEXT NOT NULL DEFAULT '',
    value DOUBLE PRECISION NULL,
    labels_json JSONB NOT NULL DEFAULT '{}'::jsonb CHECK (jsonb_typeof(labels_json) = 'object'),
    details_json JSONB NOT NULL DEFAULT '{}'::jsonb CHECK (jsonb_typeof(details_json) = 'object'),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_monitoring_alert_history_created_at
    ON monitoring_alert_history (created_at DESC, id DESC);

CREATE INDEX IF NOT EXISTS idx_monitoring_alert_history_rule_created
    ON monitoring_alert_history (rule_id, created_at DESC)
    WHERE rule_id IS NOT NULL;

CREATE INDEX IF NOT EXISTS idx_monitoring_alert_history_device_created
    ON monitoring_alert_history (device_id, created_at DESC)
    WHERE device_id IS NOT NULL;

CREATE INDEX IF NOT EXISTS idx_monitoring_alert_history_event_created
    ON monitoring_alert_history (event_type, created_at DESC);
