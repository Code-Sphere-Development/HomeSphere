-- Plugins known to the core. A row is created when a manifest is first
-- discovered (enabled for builtin plugins). config_json holds the plugin
-- configuration without secret fields; secret_fields maps the JSON pointer
-- of each "format": "password" field to its value sealed with secrets.Box
-- ("v1:…"). status, last_error and restarts_24h mirror the supervisor.
CREATE TABLE plugins (
    id            TEXT PRIMARY KEY,
    enabled       INTEGER NOT NULL DEFAULT 0,
    config_json   TEXT NOT NULL DEFAULT '{}',
    secret_fields TEXT NOT NULL DEFAULT '{}',
    uid           INTEGER,
    status        TEXT NOT NULL DEFAULT 'stopped',
    last_error    TEXT NOT NULL DEFAULT '',
    restarts_24h  INTEGER NOT NULL DEFAULT 0,
    updated_at    TEXT NOT NULL
);
