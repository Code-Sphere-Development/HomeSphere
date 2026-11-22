-- Helpers: the core's own device source "helpers". Modes are virtual devices
-- (kind switch = on/off, select = one of options_json); the value survives
-- restarts (value_json: true/false or the selected option as a JSON string).
CREATE TABLE helper_modes (
  id           TEXT PRIMARY KEY,
  name         TEXT NOT NULL UNIQUE COLLATE NOCASE,
  kind         TEXT NOT NULL CHECK (kind IN ('switch','select')),
  options_json TEXT NOT NULL DEFAULT '[]',
  value_json   TEXT NOT NULL,
  created_at   TEXT NOT NULL
);
