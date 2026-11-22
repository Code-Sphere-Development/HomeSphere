-- Health queries count recent traces of all rules (automation_failing,
-- automation_refused): an index on started_at keeps them off a full scan.
CREATE INDEX automation_traces_started ON automation_traces(started_at);

-- Web Push: last_error_at is the last failed push that did not report the
-- subscription gone. A subscription failing for more than 30 days since its
-- last accepted push is pruned; one that is merely idle (no errors) is kept.
ALTER TABLE push_subscriptions ADD COLUMN last_error_at TEXT;
