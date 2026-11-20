-- Endgeräte (clients) and their login sessions. A client is the browser or
-- app someone uses; its ID lives in the sh_client cookie. A session row
-- holds only the SHA-256 hash of the sh_session cookie token. Revoking a
-- client deletes its sessions; deleting a user deletes both.
CREATE TABLE clients (
    id                   TEXT PRIMARY KEY,
    user_id              TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name                 TEXT NOT NULL,
    user_agent           TEXT NOT NULL DEFAULT '',
    form_factor_override TEXT NULL CHECK (form_factor_override IN ('phone','tablet','desktop')),
    created_at           TEXT NOT NULL,
    last_seen_at         TEXT NOT NULL,
    revoked              INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX idx_clients_user ON clients(user_id, last_seen_at);

CREATE TABLE sessions (
    id_hash      TEXT PRIMARY KEY,
    user_id      TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    client_id    TEXT NOT NULL REFERENCES clients(id) ON DELETE CASCADE,
    created_at   TEXT NOT NULL,
    last_seen_at TEXT NOT NULL,
    expires_at   TEXT NOT NULL,
    mfa_passed   INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX idx_sessions_user ON sessions(user_id);
CREATE INDEX idx_sessions_client ON sessions(client_id);
CREATE INDEX idx_sessions_expires ON sessions(expires_at);
