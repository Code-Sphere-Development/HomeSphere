-- Presence: persons with their sources (presence capabilities of other
-- devices). debounce_seconds is how long all sources must be off before the
-- person counts as away; present is the last computed state (reported again,
-- as uncertain, after a restart until the sources report).
CREATE TABLE helper_persons (
  id               TEXT PRIMARY KEY,
  name             TEXT NOT NULL UNIQUE COLLATE NOCASE,
  user_id          TEXT NULL REFERENCES users(id) ON DELETE SET NULL,
  debounce_seconds INTEGER NOT NULL DEFAULT 180 CHECK (debounce_seconds BETWEEN 0 AND 86400),
  present          INTEGER NOT NULL DEFAULT 0,
  created_at       TEXT NOT NULL
);
CREATE TABLE helper_person_sources (
  person_id     TEXT NOT NULL REFERENCES helper_persons(id) ON DELETE CASCADE,
  capability_id TEXT NOT NULL REFERENCES capabilities(id) ON DELETE CASCADE,
  PRIMARY KEY (person_id, capability_id)
);
CREATE INDEX idx_helper_person_sources_cap ON helper_person_sources(capability_id);
