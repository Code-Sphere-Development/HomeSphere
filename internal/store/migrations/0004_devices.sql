CREATE TABLE areas (
    id         TEXT PRIMARY KEY,
    name       TEXT NOT NULL,
    position   INTEGER NOT NULL DEFAULT 0,
    created_at TEXT NOT NULL
);

CREATE TABLE devices (
    id               TEXT PRIMARY KEY,
    name             TEXT NOT NULL,
    area_id          TEXT NULL REFERENCES areas(id) ON DELETE SET NULL,
    manufacturer     TEXT NOT NULL DEFAULT '',
    model            TEXT NOT NULL DEFAULT '',
    category         TEXT NOT NULL DEFAULT '',
    is_group         INTEGER NOT NULL DEFAULT 0,
    area_from_import INTEGER NOT NULL DEFAULT 0,
    created_at       TEXT NOT NULL
);
CREATE INDEX idx_devices_area ON devices(area_id);

CREATE TABLE capabilities (
    id                  TEXT PRIMARY KEY,
    device_id           TEXT NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
    key                 TEXT NOT NULL,
    name                TEXT NOT NULL,
    type                TEXT NOT NULL,
    display_override    TEXT NOT NULL DEFAULT '',
    security_relevant   INTEGER NOT NULL DEFAULT 0,
    confirms_state      INTEGER NOT NULL DEFAULT 0,
    require_pin         INTEGER NOT NULL DEFAULT 0,
    expected_offline    INTEGER NOT NULL DEFAULT 0,
    offline_windows     TEXT NOT NULL DEFAULT '[]',
    stale_after_seconds INTEGER NULL,
    attributes          TEXT NOT NULL DEFAULT '{}',
    position            INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX idx_capabilities_device ON capabilities(device_id);

CREATE TABLE capability_state (
    capability_id TEXT PRIMARY KEY REFERENCES capabilities(id) ON DELETE CASCADE,
    availability  TEXT NOT NULL DEFAULT 'unknown' CHECK (availability IN ('available','unavailable','unknown')),
    reported      TEXT NULL,
    reported_at   TEXT NULL,
    desired       TEXT NULL,
    desired_at    TEXT NULL,
    last_seen_at  TEXT NULL
);

CREATE TABLE capability_sources (
    capability_id          TEXT NOT NULL REFERENCES capabilities(id) ON DELETE CASCADE,
    plugin_id              TEXT NOT NULL,
    external_device_id     TEXT NOT NULL,
    external_capability_id TEXT NOT NULL,
    PRIMARY KEY (plugin_id, external_capability_id)
);
CREATE INDEX idx_capability_sources_cap ON capability_sources(capability_id);
