-- Kalender (CalDAV-Konten und ICS-Abos): Quellen, übernommene Kalender mit
-- Rechteliste, die Rohkopie der Kalenderobjekte, die daraus berechneten
-- Vorkommen im Fenster und das Auslöse-Protokoll der Automationen.
CREATE TABLE calendar_sources (
  id            TEXT PRIMARY KEY,            -- ULID
  kind          TEXT NOT NULL CHECK (kind IN ('caldav','ics')),
  name          TEXT NOT NULL,
  url           TEXT NOT NULL,
  username      TEXT NOT NULL DEFAULT '',
  secret        TEXT NOT NULL DEFAULT '',    -- secrets.Box.Seal(Passwort), leer = keins
  interval_min  INTEGER NOT NULL DEFAULT 15,
  last_sync_at  TEXT,
  last_error    TEXT NOT NULL DEFAULT '',    -- Fehlerklasse
  created_at    TEXT NOT NULL,
  updated_at    TEXT NOT NULL
);

CREATE TABLE calendars (
  id          TEXT PRIMARY KEY,              -- ULID
  source_id   TEXT NOT NULL REFERENCES calendar_sources(id) ON DELETE CASCADE,
  remote_url  TEXT NOT NULL,                 -- Kalender-URL auf dem Server (bei ICS = Quell-URL)
  name        TEXT NOT NULL,
  color       TEXT NOT NULL DEFAULT '',      -- #rrggbb oder leer = Farbe aus der Palette
  writable    INTEGER NOT NULL DEFAULT 0,    -- Server erlaubt Schreiben (nur CalDAV)
  ctag        TEXT NOT NULL DEFAULT '',
  created_at  TEXT NOT NULL,
  updated_at  TEXT NOT NULL,
  UNIQUE (source_id, remote_url)
);

CREATE TABLE calendar_access (
  calendar_id TEXT NOT NULL REFERENCES calendars(id) ON DELETE CASCADE,
  user_id     TEXT REFERENCES users(id) ON DELETE CASCADE,
  role_id     TEXT REFERENCES roles(id) ON DELETE CASCADE,
  level       TEXT NOT NULL CHECK (level IN ('view','edit')),
  CHECK ((user_id IS NULL) <> (role_id IS NULL)),
  UNIQUE (calendar_id, user_id, role_id)
);
-- UNIQUE hält bei NULL nicht: ein Eintrag je Benutzer bzw. Rolle und Kalender.
CREATE UNIQUE INDEX calendar_access_user ON calendar_access(calendar_id, user_id) WHERE user_id IS NOT NULL;
CREATE UNIQUE INDEX calendar_access_role ON calendar_access(calendar_id, role_id) WHERE role_id IS NOT NULL;

CREATE TABLE calendar_objects (               -- ein Kalenderobjekt = eine .ics-Ressource
  calendar_id TEXT NOT NULL REFERENCES calendars(id) ON DELETE CASCADE,
  href        TEXT NOT NULL,                  -- Ressource auf dem Server (ICS: UID)
  uid         TEXT NOT NULL,
  etag        TEXT NOT NULL DEFAULT '',
  ics         TEXT NOT NULL,                  -- Rohdaten
  problem     TEXT NOT NULL DEFAULT '',       -- z. B. 'rrule_unsupported', 'tz_unknown'
  PRIMARY KEY (calendar_id, href)
);

CREATE TABLE calendar_occurrences (
  calendar_id TEXT NOT NULL REFERENCES calendars(id) ON DELETE CASCADE,
  href        TEXT NOT NULL,
  uid         TEXT NOT NULL,
  occ_key     TEXT NOT NULL,                  -- UID bzw. UID/ursprünglicher Beginn
  start_utc   TEXT NOT NULL,                  -- RFC 3339
  end_utc     TEXT NOT NULL,
  all_day     INTEGER NOT NULL DEFAULT 0,     -- dann sind start/end lokale Mitternacht als UTC
  title       TEXT NOT NULL,
  location    TEXT NOT NULL DEFAULT '',
  description TEXT NOT NULL DEFAULT '',
  private     INTEGER NOT NULL DEFAULT 0,     -- CLASS:PRIVATE oder CONFIDENTIAL
  recurring   INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (calendar_id, occ_key)
);
CREATE INDEX calendar_occurrences_start ON calendar_occurrences(start_utc);
CREATE INDEX calendar_occurrences_end ON calendar_occurrences(end_utc);

CREATE TABLE calendar_trigger_log (           -- gegen Doppel-Auslösung
  automation_id TEXT NOT NULL,
  node_idx      INTEGER NOT NULL,
  occ_key       TEXT NOT NULL,
  edge          TEXT NOT NULL CHECK (edge IN ('start','end')),
  fire_at       TEXT NOT NULL,                -- geplanter Zeitpunkt (UTC, Versatz eingerechnet)
  fired_at      TEXT NOT NULL,
  PRIMARY KEY (automation_id, node_idx, occ_key, edge, fire_at)
);
