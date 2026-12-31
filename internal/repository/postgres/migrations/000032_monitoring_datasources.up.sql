CREATE TABLE IF NOT EXISTS monitoring_datasources (
    id TEXT PRIMARY KEY,
    uid TEXT NOT NULL UNIQUE,
    name TEXT NOT NULL UNIQUE,
    kind TEXT NOT NULL CHECK (kind IN ('metrics', 'logs')),
    type TEXT NOT NULL CHECK (
        (kind = 'metrics' AND type IN ('victoriametrics', 'prometheus')) OR
        (kind = 'logs' AND type IN ('victorialogs', 'loki'))
    ),
    url TEXT NOT NULL DEFAULT '' CHECK (is_system OR length(btrim(url)) > 0),
    is_system BOOLEAN NOT NULL DEFAULT FALSE,
    is_default BOOLEAN NOT NULL DEFAULT FALSE,
    auth_type TEXT NOT NULL DEFAULT 'none' CHECK (auth_type IN ('none', 'basic', 'bearer', 'header')),
    basic_username TEXT NOT NULL DEFAULT '',
    custom_header_names_json JSONB NOT NULL DEFAULT '[]'::jsonb,
    encrypted_secret TEXT NOT NULL DEFAULT '',
    tls_skip_verify BOOLEAN NOT NULL DEFAULT FALSE,
    timeout_seconds INTEGER NOT NULL DEFAULT 15 CHECK (timeout_seconds >= 1 AND timeout_seconds <= 60),
    extra_json JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_by TEXT NULL REFERENCES users(id) ON DELETE SET NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- Enforce at most one default datasource per kind ('metrics' | 'logs') at the DB layer.
CREATE UNIQUE INDEX IF NOT EXISTS uq_monitoring_datasources_default_per_kind
    ON monitoring_datasources (kind)
    WHERE is_default = TRUE;

-- Supports deterministic List ordering: kind ASC, is_default DESC, is_system DESC, name ASC.
CREATE INDEX IF NOT EXISTS idx_monitoring_datasources_kind_default_name
    ON monitoring_datasources (kind, is_default DESC, is_system DESC, name ASC);
