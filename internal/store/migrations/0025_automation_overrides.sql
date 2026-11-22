-- Automations: a rule paused by the engine (flapping) stays paused until an
-- administrator resumes it; paused_reason is empty for a rule that is not
-- paused, paused_capability_id names the capability it fought over.
ALTER TABLE automations ADD COLUMN paused_reason TEXT NOT NULL DEFAULT '';
ALTER TABLE automations ADD COLUMN paused_capability_id TEXT NOT NULL DEFAULT '';

-- Manual override: the last command a person sent to a capability (for a
-- group: the group and every member it reached). Each rule decides by its
-- own override setting whether that command still locks its commands.
-- modes_json holds the values of the modes named by "until mode change"
-- settings at the time of the command (mode capability ID -> value);
-- released_json the mode capabilities whose change was already observed
-- (that lock is used up and does not return with the old value).
CREATE TABLE automation_manual_commands (
  capability_id TEXT PRIMARY KEY REFERENCES capabilities(id) ON DELETE CASCADE,
  at            TEXT NOT NULL,
  user_id       TEXT NOT NULL DEFAULT '',
  modes_json    TEXT NOT NULL DEFAULT '{}',
  released_json TEXT NOT NULL DEFAULT '[]'
);
