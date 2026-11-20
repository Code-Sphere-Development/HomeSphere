-- Health (Task 17).
-- availability_since: when the capability's availability last changed
-- (set by the registry on every change); NULL until a first report.
ALTER TABLE capability_state ADD COLUMN availability_since TEXT NULL;

-- Commands a device did not confirm in time (devices.HealthCommandUnconfirmed),
-- for the "unresponsive" check and its failure rate over the last 7 days.
-- Older rows are pruned by the health service.
CREATE TABLE health_unconfirmed (
    capability_id TEXT NOT NULL REFERENCES capabilities(id) ON DELETE CASCADE,
    ts            TEXT NOT NULL
);
CREATE INDEX idx_health_unconfirmed_cap_ts ON health_unconfirmed(capability_id, ts);
CREATE INDEX idx_health_unconfirmed_ts ON health_unconfirmed(ts);

-- One row per day (local date, YYYY-MM-DD) with the share of available
-- capabilities and the number of open problems at the last sample of that
-- day; kept for 30 days.
CREATE TABLE health_daily (
    day             TEXT PRIMARY KEY,
    available_ratio REAL NOT NULL,
    problems        INTEGER NOT NULL
);
