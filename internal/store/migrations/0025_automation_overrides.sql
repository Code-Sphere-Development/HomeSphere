-- Automations: a rule paused by the engine (flapping) stays paused until an
-- administrator resumes it; paused_reason is empty for a rule that is not
-- paused.
ALTER TABLE automations ADD COLUMN paused_reason TEXT NOT NULL DEFAULT '';

-- Manual override: a command by a person locks a rule's commands on that
-- capability. until is the end of a time-bound lock (minutes, until_time);
-- a lock until a mode change has until NULL and names the mode's
-- capability with its value at lock time (released once it differs).
CREATE TABLE automation_overrides (
  automation_id TEXT NOT NULL REFERENCES automations(id) ON DELETE CASCADE,
  capability_id TEXT NOT NULL REFERENCES capabilities(id) ON DELETE CASCADE,
  until         TEXT,
  until_cap     TEXT NOT NULL DEFAULT '',
  until_value   TEXT NOT NULL DEFAULT 'null',
  created_at    TEXT NOT NULL,
  PRIMARY KEY (automation_id, capability_id)
);
