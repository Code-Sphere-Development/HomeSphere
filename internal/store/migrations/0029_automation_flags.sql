-- Marks one-time setup steps of the automations (each default rule is
-- created once; a deleted default stays deleted).
CREATE TABLE automation_flags (name TEXT PRIMARY KEY);
