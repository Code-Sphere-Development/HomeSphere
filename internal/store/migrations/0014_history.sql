-- State history of capabilities (Task 16). Only changes of availability or
-- reported value are stored (the history writer skips repeats), derived
-- group state never. ts is a fixed-width UTC timestamp (store.TimeLayout),
-- so text order is time order. Rows go with their capability; the
-- retention job removes old ones.
CREATE TABLE state_history (
    capability_id TEXT NOT NULL REFERENCES capabilities(id) ON DELETE CASCADE,
    ts            TEXT NOT NULL,
    availability  TEXT NOT NULL CHECK (availability IN ('available','unavailable','unknown')),
    reported      TEXT NULL
);
CREATE INDEX idx_state_history_cap_ts ON state_history(capability_id, ts);
