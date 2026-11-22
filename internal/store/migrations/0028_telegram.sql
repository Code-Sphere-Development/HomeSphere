-- Telegram channel (Spec TP4 §7). The bot token is the single secret of the
-- channel and sealed (internal/secrets); update_offset is the next
-- getUpdates offset, so updates are not processed twice across restarts.
CREATE TABLE telegram_config (
  id            INTEGER PRIMARY KEY CHECK (id = 1),
  token_sealed  TEXT NOT NULL,
  update_offset INTEGER NOT NULL DEFAULT 0
);

-- A user's private chat with the bot. One chat per user, and a chat belongs
-- to one user only: linking again replaces the user's previous chat.
CREATE TABLE telegram_links (
  user_id   TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
  chat_id   INTEGER NOT NULL UNIQUE,
  linked_at TEXT NOT NULL
);

-- Pending link codes: only the SHA-256 of the code is stored, a user has at
-- most one (a new code replaces it), and it is deleted when used.
CREATE TABLE telegram_link_codes (
  code_hash  TEXT PRIMARY KEY,
  user_id    TEXT NOT NULL UNIQUE REFERENCES users(id) ON DELETE CASCADE,
  expires_at TEXT NOT NULL
);
