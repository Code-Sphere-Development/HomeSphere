-- Automations: rules (event rules and state rules) with their definition as
-- JSON (version 1), and the trace of each run. owner_user_id has no foreign
-- key on purpose: a rule whose owner is gone must stay visible (and be
-- reported by the engine) instead of vanishing with the user.
CREATE TABLE automations (
  id              TEXT PRIMARY KEY,
  name            TEXT NOT NULL,
  description     TEXT NOT NULL DEFAULT '',
  kind            TEXT NOT NULL CHECK (kind IN ('event','state')),
  enabled         INTEGER NOT NULL DEFAULT 0,
  owner_user_id   TEXT NOT NULL,
  run_mode        TEXT NOT NULL DEFAULT 'queued' CHECK (run_mode IN ('single','restart','queued','parallel')),
  queue_limit     INTEGER NOT NULL DEFAULT 10,
  allow_security  INTEGER NOT NULL DEFAULT 0,
  override_json   TEXT NOT NULL DEFAULT '{"kind":"minutes","value":60}',
  definition_json TEXT NOT NULL,
  origin          TEXT NOT NULL DEFAULT 'manual' CHECK (origin IN ('manual','ha_import')),
  origin_ref      TEXT NOT NULL DEFAULT '',
  created_at      TEXT NOT NULL,
  updated_at      TEXT NOT NULL,
  revision        INTEGER NOT NULL DEFAULT 1
);
CREATE INDEX automations_name ON automations(name COLLATE NOCASE, id);

CREATE TABLE automation_traces (
  id            TEXT PRIMARY KEY,
  automation_id TEXT NOT NULL REFERENCES automations(id) ON DELETE CASCADE,
  started_at    TEXT NOT NULL,
  finished_at   TEXT,
  trigger_json  TEXT NOT NULL DEFAULT 'null',
  steps_json    TEXT NOT NULL DEFAULT '[]',
  result        TEXT NOT NULL DEFAULT '',
  error         TEXT NOT NULL DEFAULT ''
);
CREATE INDEX automation_traces_by_rule ON automation_traces(automation_id, started_at DESC, id DESC);
