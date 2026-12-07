-- App-Push (Apple Push, Kanal "app"): Die Instanz sendet Mitteilungen direkt
-- an Apples Push-Dienst (APNs). apns_config hält den APNs-Authentifizierungs-
-- schlüssel (.p8) nur versiegelt (secrets.Box) samt Key-ID, Team-ID und
-- Bundle-ID (topic); eine Zeile (id = 1). mobile_devices bekommt das Push-Token
-- des Geräts und die APNs-Umgebung ('sandbox' oder 'production'). Rein
-- additiv: bestehende Geräte behalten alle Daten, die neuen Spalten sind NULL.
CREATE TABLE apns_config (
  id         INTEGER PRIMARY KEY CHECK (id = 1),
  key_sealed TEXT NOT NULL,
  key_id     TEXT NOT NULL,
  team_id    TEXT NOT NULL,
  topic      TEXT NOT NULL
);
ALTER TABLE mobile_devices ADD COLUMN push_token TEXT;
ALTER TABLE mobile_devices ADD COLUMN push_env TEXT;
ALTER TABLE mobile_devices ADD COLUMN push_updated_at TEXT;
-- Ein Token gehört genau einem Gerät: Suche beim Speichern bereinigt Duplikate.
CREATE INDEX idx_mobile_devices_push_token ON mobile_devices(push_token);
