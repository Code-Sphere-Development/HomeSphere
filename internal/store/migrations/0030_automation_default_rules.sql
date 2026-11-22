-- A default rule's flag remembers the rule and its revision as created or
-- last extended by the core: while the revision is unchanged the rule is
-- unmodified and may be extended with new devices.
ALTER TABLE automation_flags ADD COLUMN rule_id TEXT NOT NULL DEFAULT '';
ALTER TABLE automation_flags ADD COLUMN revision INTEGER NOT NULL DEFAULT 0;
