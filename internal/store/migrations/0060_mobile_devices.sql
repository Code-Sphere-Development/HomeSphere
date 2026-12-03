-- HomeSphere App (Quelle "mobile_app"): jedes registrierte iPhone ist ein
-- Gerät des Besitzers. Die Zeile hält, was der Kern zum Melden braucht: das
-- Gerätetoken (nur der SHA-256, das Token selbst steht nirgends), die
-- aktuelle Zone (für die Hysterese beim Verlassen) und den Zeitpunkt der
-- jüngsten verwendeten Standortmeldung (ältere Meldungen ändern nichts).
-- Dieselbe app_id desselben Benutzers ist dasselbe Gerät (Token wird
-- erneuert). Mit dem Benutzer verschwindet auch das Token; die Geräte
-- selbst räumt der Kern danach aus dem Geräteregister (mobile.Reconcile).
-- zone_id: '' = noch kein Standort, 'home', 'away' oder die ID eines Bereichs.
CREATE TABLE mobile_devices (
  id          TEXT PRIMARY KEY,
  user_id     TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  app_id      TEXT NOT NULL,
  name        TEXT NOT NULL,
  model       TEXT NOT NULL DEFAULT '',
  os_version  TEXT NOT NULL DEFAULT '',
  app_version TEXT NOT NULL DEFAULT '',
  token_hash  TEXT NOT NULL UNIQUE,
  zone_id     TEXT NOT NULL DEFAULT '',
  location_at TEXT,
  reported_at TEXT,
  created_at  TEXT NOT NULL,
  UNIQUE (user_id, app_id)
);
