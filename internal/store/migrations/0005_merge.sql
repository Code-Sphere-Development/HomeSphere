-- Identifiers a plugin reports for one of its devices (normalized values).
-- Kept per plugin device so a later report replaces them exactly.
CREATE TABLE device_identifiers (
    plugin_id          TEXT NOT NULL,
    external_device_id TEXT NOT NULL,
    kind               TEXT NOT NULL CHECK (kind IN ('mac','ieee','serial','matter','name','ip')),
    value              TEXT NOT NULL,
    PRIMARY KEY (plugin_id, external_device_id, kind, value)
);
CREATE INDEX idx_device_identifiers_value ON device_identifiers(kind, value);

-- Which device a plugin's external device belongs to.
CREATE TABLE plugin_devices (
    plugin_id          TEXT NOT NULL,
    external_device_id TEXT NOT NULL,
    device_id          TEXT NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
    PRIMARY KEY (plugin_id, external_device_id)
);
CREATE INDEX idx_plugin_devices_device ON plugin_devices(device_id);

-- Capabilities an administrator placed on a device by hand (assign, split,
-- merge). Always wins over automatic placement on re-import.
CREATE TABLE manual_assignments (
    plugin_id              TEXT NOT NULL,
    external_capability_id TEXT NOT NULL,
    device_id              TEXT NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
    PRIMARY KEY (plugin_id, external_capability_id)
);
CREATE INDEX idx_manual_assignments_device ON manual_assignments(device_id);

-- Merge suggestions from weak identifiers. device_a < device_b, so a pair
-- exists at most once; a rejected pair is never suggested again.
CREATE TABLE merge_suggestions (
    id         TEXT PRIMARY KEY,
    device_a   TEXT NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
    device_b   TEXT NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
    reason     TEXT NOT NULL,
    status     TEXT NOT NULL DEFAULT 'open' CHECK (status IN ('open','accepted','rejected')),
    created_at TEXT NOT NULL,
    UNIQUE (device_a, device_b),
    CHECK (device_a < device_b)
);
CREATE INDEX idx_merge_suggestions_b ON merge_suggestions(device_b);
