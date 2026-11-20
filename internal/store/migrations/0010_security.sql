-- Security package: two-factor authentication (TOTP), account lockout,
-- restricted API tokens and invitations.

-- totp_secret is the confirmed TOTP secret, sealed with the secret box
-- ('' = not enrolled); totp_pending a sealed secret awaiting confirmation.
-- totp_last_step is the time step of the last accepted code (a code is
-- never accepted twice). locked_until is set while the account is locked.
ALTER TABLE users ADD COLUMN totp_secret TEXT NOT NULL DEFAULT '';
ALTER TABLE users ADD COLUMN totp_pending TEXT NOT NULL DEFAULT '';
ALTER TABLE users ADD COLUMN totp_last_step INTEGER NOT NULL DEFAULT 0;
ALTER TABLE users ADD COLUMN locked_until TEXT NULL;

-- Single-use recovery codes (Argon2id hashes).
CREATE TABLE totp_recovery_codes (
    id         TEXT PRIMARY KEY,
    user_id    TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    code_hash  TEXT NOT NULL,
    created_at TEXT NOT NULL,
    used_at    TEXT NULL
);
CREATE INDEX idx_totp_recovery_codes_user ON totp_recovery_codes(user_id);

-- Failed password, TOTP and PIN attempts per account within the lockout
-- window; cleared on lock and on successful login.
CREATE TABLE auth_failures (
    id      INTEGER PRIMARY KEY,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    kind    TEXT NOT NULL CHECK (kind IN ('password','totp','pin')),
    at      TEXT NOT NULL
);
CREATE INDEX idx_auth_failures_user ON auth_failures(user_id, at);

-- API tokens; only the SHA-256 of the token is stored.
CREATE TABLE api_tokens (
    id           TEXT PRIMARY KEY,
    user_id      TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name         TEXT NOT NULL,
    token_hash   TEXT NOT NULL UNIQUE,
    scope_json   TEXT NOT NULL,
    expires_at   TEXT NULL,
    created_at   TEXT NOT NULL,
    last_used_at TEXT NULL
);
CREATE INDEX idx_api_tokens_user ON api_tokens(user_id);
CREATE INDEX idx_api_tokens_created ON api_tokens(created_at);

-- Invitations; only the SHA-256 of the token is stored. Role IDs are kept
-- as JSON: roles deleted in the meantime are skipped on acceptance.
CREATE TABLE invites (
    id            TEXT PRIMARY KEY,
    token_hash    TEXT NOT NULL UNIQUE,
    role_ids_json TEXT NOT NULL,
    expires_at    TEXT NOT NULL,
    created_by    TEXT NULL REFERENCES users(id) ON DELETE SET NULL,
    created_at    TEXT NOT NULL,
    used_at       TEXT NULL,
    used_by       TEXT NULL REFERENCES users(id) ON DELETE SET NULL
);
CREATE INDEX idx_invites_created ON invites(created_at);
