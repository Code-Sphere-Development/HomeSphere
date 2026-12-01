-- Kalenderquellen aus Plugins (provides: calendar): kind 'plugin' mit
-- plugin_id; url und secret bleiben leer. Die CHECK-Einschränkung von kind
-- lässt sich nicht ändern, die Tabelle wird neu aufgebaut. Ihre Kinder
-- (calendars und was daran hängt) gehen beim DROP per Cascade verloren und
-- werden aus Temp-Kopien wieder eingefügt.
CREATE TEMP TABLE mig_sources     AS SELECT * FROM calendar_sources;
CREATE TEMP TABLE mig_calendars   AS SELECT * FROM calendars;
CREATE TEMP TABLE mig_access      AS SELECT * FROM calendar_access;
CREATE TEMP TABLE mig_objects     AS SELECT * FROM calendar_objects;
CREATE TEMP TABLE mig_occurrences AS SELECT * FROM calendar_occurrences;

DROP TABLE calendar_sources;
CREATE TABLE calendar_sources (
  id            TEXT PRIMARY KEY,            -- ULID
  kind          TEXT NOT NULL CHECK (kind IN ('caldav','ics','plugin')),
  name          TEXT NOT NULL,
  url           TEXT NOT NULL DEFAULT '',    -- leer bei 'plugin'
  username      TEXT NOT NULL DEFAULT '',
  secret        TEXT NOT NULL DEFAULT '',    -- secrets.Box.Seal(Passwort), leer = keins
  interval_min  INTEGER NOT NULL DEFAULT 15,
  last_sync_at  TEXT,
  last_error    TEXT NOT NULL DEFAULT '',    -- Fehlerklasse
  created_at    TEXT NOT NULL,
  updated_at    TEXT NOT NULL,
  plugin_id     TEXT NOT NULL DEFAULT ''     -- nur bei 'plugin'
);
INSERT INTO calendar_sources (id, kind, name, url, username, secret, interval_min, last_sync_at, last_error, created_at, updated_at)
  SELECT id, kind, name, url, username, secret, interval_min, last_sync_at, last_error, created_at, updated_at FROM mig_sources;
INSERT INTO calendars         SELECT * FROM mig_calendars;
INSERT INTO calendar_access   SELECT * FROM mig_access;
INSERT INTO calendar_objects  SELECT * FROM mig_objects;
INSERT INTO calendar_occurrences SELECT * FROM mig_occurrences;

DROP TABLE mig_sources;
DROP TABLE mig_calendars;
DROP TABLE mig_access;
DROP TABLE mig_objects;
DROP TABLE mig_occurrences;
