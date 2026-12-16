-- Contact groups: a group of windows and doors is a binary_sensor group. The
-- type of a group capability is derived from its members and may now switch
-- between light, switch (switchable groups) and binary_sensor (contact
-- groups). The condition for light <-> switch is unchanged, so existing
-- groups behave exactly as before; every other capability type stays
-- immutable.
DROP TRIGGER capabilities_type_immutable;
CREATE TRIGGER capabilities_type_immutable
BEFORE UPDATE OF type ON capabilities
WHEN NEW.type <> OLD.type AND NOT (
    OLD.type IN ('light','switch','binary_sensor') AND NEW.type IN ('light','switch','binary_sensor')
    AND EXISTS (SELECT 1 FROM devices WHERE id = NEW.device_id AND is_group = 1)
)
BEGIN
    SELECT RAISE(ABORT, 'capability type is immutable');
END;
