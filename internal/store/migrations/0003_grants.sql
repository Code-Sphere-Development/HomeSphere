CREATE TABLE grants (
    id          TEXT PRIMARY KEY,
    user_id     TEXT NULL REFERENCES users(id) ON DELETE CASCADE,
    role_id     TEXT NULL REFERENCES roles(id) ON DELETE CASCADE,
    target_kind TEXT NOT NULL CHECK (target_kind IN ('all','area','device','capability')),
    target_id   TEXT NOT NULL DEFAULT '',
    level       INTEGER NOT NULL CHECK (level IN (0,1,2)),
    valid_from  TEXT NULL,
    valid_until TEXT NULL,
    created_at  TEXT NOT NULL,
    CHECK ((user_id IS NULL) <> (role_id IS NULL)),
    CHECK ((target_kind = 'all') = (target_id = ''))
);
CREATE INDEX idx_grants_target ON grants(target_kind, target_id);
CREATE INDEX idx_grants_user ON grants(user_id);
CREATE INDEX idx_grants_role ON grants(role_id);
