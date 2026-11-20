-- Groups: a group is a device with is_group = 1 and exactly one capability
-- (created only by the registry, never by plugins). Members are capabilities,
-- possibly of other groups; the registry rejects cycles.
CREATE TABLE group_members (
    group_capability_id  TEXT NOT NULL REFERENCES capabilities(id) ON DELETE CASCADE,
    member_capability_id TEXT NOT NULL REFERENCES capabilities(id) ON DELETE CASCADE,
    position             INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (group_capability_id, member_capability_id),
    CHECK (group_capability_id <> member_capability_id)
);
CREATE INDEX idx_group_members_member ON group_members(member_capability_id);

-- Set when a command was not confirmed in time: the desired state stays for
-- display until the next report, which then clears it whatever it says.
ALTER TABLE capability_state ADD COLUMN desired_unconfirmed INTEGER NOT NULL DEFAULT 0;

-- The type of a group capability is derived from its members (light if all
-- members are shown as lights, else switch) and may switch between exactly
-- these two values. Every other capability type stays immutable.
DROP TRIGGER capabilities_type_immutable;
CREATE TRIGGER capabilities_type_immutable
BEFORE UPDATE OF type ON capabilities
WHEN NEW.type <> OLD.type AND NOT (
    OLD.type IN ('light','switch') AND NEW.type IN ('light','switch')
    AND EXISTS (SELECT 1 FROM devices WHERE id = NEW.device_id AND is_group = 1)
)
BEGIN
    SELECT RAISE(ABORT, 'capability type is immutable');
END;

-- Audit log. ts is a fixed-width UTC timestamp so text order is time order.
CREATE TABLE audit_log (
    id                TEXT PRIMARY KEY,
    ts                TEXT NOT NULL,
    actor_kind        TEXT NOT NULL,
    actor_id          TEXT NOT NULL DEFAULT '',
    actor_name        TEXT NOT NULL DEFAULT '',
    action            TEXT NOT NULL,
    target_kind       TEXT NOT NULL DEFAULT '',
    target_id         TEXT NOT NULL DEFAULT '',
    target_name       TEXT NOT NULL DEFAULT '',
    details           TEXT NOT NULL DEFAULT '{}',
    result            TEXT NOT NULL DEFAULT '',
    security_relevant INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX idx_audit_ts ON audit_log(ts DESC);
CREATE INDEX idx_audit_target ON audit_log(target_id, ts DESC);
CREATE INDEX idx_audit_actor ON audit_log(actor_id, ts DESC);
