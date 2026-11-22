-- Notifications (Spec TP4 §7): the center entries of each user and their
-- quiet hours. last_at is the latest occurrence of a deduplicated entry
-- (the list is sorted by it, newest first); count how many occurrences the
-- entry summarizes. A critical entry is repeated until acknowledged:
-- repeats counts the repetitions sent, next_repeat_at (NULL: none due)
-- survives a restart.
CREATE TABLE notifications (
  id                  TEXT PRIMARY KEY,
  user_id             TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  level               TEXT NOT NULL CHECK (level IN ('info','warning','critical')),
  title               TEXT NOT NULL,
  body                TEXT NOT NULL DEFAULT '',
  key                 TEXT NOT NULL DEFAULT '',
  capability_ids_json TEXT NOT NULL DEFAULT '[]',
  created_at          TEXT NOT NULL,
  last_at             TEXT NOT NULL,
  read_at             TEXT,
  acked_at            TEXT,
  count               INTEGER NOT NULL DEFAULT 1,
  repeats             INTEGER NOT NULL DEFAULT 0,
  next_repeat_at      TEXT
);
CREATE INDEX notifications_user_last ON notifications(user_id, last_at DESC, id DESC);
CREATE INDEX notifications_user_key ON notifications(user_id, key, last_at);
CREATE INDEX notifications_repeat ON notifications(next_repeat_at) WHERE next_repeat_at IS NOT NULL;

-- Quiet hours as local "HH:MM"; both empty: none. The range may span
-- midnight (22:00 to 07:00).
CREATE TABLE notify_prefs (
  user_id    TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
  quiet_from TEXT NOT NULL DEFAULT '',
  quiet_to   TEXT NOT NULL DEFAULT ''
);
