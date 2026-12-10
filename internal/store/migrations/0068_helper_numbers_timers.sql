-- Helpers: numbers (like Home Assistant's input_number: min, max, step, unit,
-- a value that survives restarts) and timers (a duration that runs down, can
-- be paused and cancelled, and survives restarts). Additive: modes, persons
-- and everything else stay as they are.
CREATE TABLE helper_numbers (
  id         TEXT PRIMARY KEY,
  name       TEXT NOT NULL UNIQUE COLLATE NOCASE,
  min_value  REAL NOT NULL,
  max_value  REAL NOT NULL,
  step       REAL NOT NULL,
  unit       TEXT NOT NULL DEFAULT '',
  value      REAL NOT NULL,
  created_at TEXT NOT NULL
);

-- state: idle, active (runs until ends_at) or paused (remaining_ms left).
CREATE TABLE helper_timers (
  id               TEXT PRIMARY KEY,
  name             TEXT NOT NULL UNIQUE COLLATE NOCASE,
  duration_seconds INTEGER NOT NULL,
  state            TEXT NOT NULL DEFAULT 'idle' CHECK (state IN ('idle','active','paused')),
  remaining_ms     INTEGER NOT NULL DEFAULT 0,
  ends_at          TEXT NOT NULL DEFAULT '',
  created_at       TEXT NOT NULL
);
