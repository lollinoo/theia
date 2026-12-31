CREATE TABLE IF NOT EXISTS monitoring_dashboards (
    id TEXT PRIMARY KEY,
    uid TEXT NOT NULL UNIQUE,
    title TEXT NOT NULL CHECK (length(btrim(title)) > 0),
    description TEXT NOT NULL DEFAULT '',
    folder TEXT NOT NULL DEFAULT 'General' CHECK (length(btrim(folder)) > 0),
    tags_json JSONB NOT NULL DEFAULT '[]'::jsonb CHECK (jsonb_typeof(tags_json) = 'array'),
    is_builtin BOOLEAN NOT NULL DEFAULT FALSE,
    builtin_version INTEGER NOT NULL DEFAULT 0 CHECK (
        (is_builtin = FALSE AND builtin_version = 0) OR
        (is_builtin = TRUE AND builtin_version >= 1)
    ),
    required_permission TEXT NOT NULL DEFAULT '',
    schema_version INTEGER NOT NULL DEFAULT 1 CHECK (schema_version >= 1),
    spec_json JSONB NOT NULL DEFAULT '{}'::jsonb CHECK (jsonb_typeof(spec_json) = 'object'),
    created_by TEXT NULL REFERENCES users(id) ON DELETE SET NULL,
    updated_by TEXT NULL REFERENCES users(id) ON DELETE SET NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT chk_monitoring_dashboards_builtin_uid CHECK (
        (is_builtin = TRUE AND uid LIKE 'builtin-%') OR
        (is_builtin = FALSE AND uid NOT LIKE 'builtin-%')
    )
);

-- Deterministic listing: built-in presets first, then folder/title.
CREATE INDEX IF NOT EXISTS idx_monitoring_dashboards_list
    ON monitoring_dashboards (is_builtin DESC, folder ASC, title ASC, id ASC);

CREATE INDEX IF NOT EXISTS idx_monitoring_dashboards_folder
    ON monitoring_dashboards (folder);

-- Fast tag filtering for M4/M5 gallery.
CREATE INDEX IF NOT EXISTS idx_monitoring_dashboards_tags_gin
    ON monitoring_dashboards USING GIN (tags_json);
