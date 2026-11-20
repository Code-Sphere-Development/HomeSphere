-- "Ein Schloss ist ein Schloss": lock, alarm and camera capabilities are
-- always security relevant, and a capability's type never changes (a plugin
-- reporting another type gets a new capability instead).
UPDATE capabilities SET security_relevant = 1
    WHERE type IN ('lock','alarm','camera') AND security_relevant = 0;

CREATE TRIGGER capabilities_security_insert
BEFORE INSERT ON capabilities
WHEN NEW.type IN ('lock','alarm','camera') AND NEW.security_relevant = 0
BEGIN
    SELECT RAISE(ABORT, 'capability of this type must be security relevant');
END;

CREATE TRIGGER capabilities_security_update
BEFORE UPDATE OF security_relevant, type ON capabilities
WHEN NEW.type IN ('lock','alarm','camera') AND NEW.security_relevant = 0
BEGIN
    SELECT RAISE(ABORT, 'capability of this type must be security relevant');
END;

CREATE TRIGGER capabilities_type_immutable
BEFORE UPDATE OF type ON capabilities
WHEN NEW.type <> OLD.type
BEGIN
    SELECT RAISE(ABORT, 'capability type is immutable');
END;
