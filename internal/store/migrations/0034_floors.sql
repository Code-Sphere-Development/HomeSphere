-- Etagen: Räume gehören optional zu einer Etage. level ordnet die Etagen
-- (Keller -1, EG 0, OG 1 …), dann der Name; eine manuelle Reihenfolge gibt
-- es weder für Etagen noch (ab jetzt) für Räume (areas.position bleibt,
-- wird aber nicht mehr zum Sortieren benutzt).
CREATE TABLE floors (
    id         TEXT PRIMARY KEY,
    name       TEXT NOT NULL,
    level      INTEGER NOT NULL DEFAULT 0,
    icon       TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL
);

ALTER TABLE areas ADD COLUMN floor_id TEXT NULL REFERENCES floors(id) ON DELETE SET NULL;

-- floor_manual = 1, sobald ein Administrator die Etage des Raums gesetzt
-- oder entfernt (oder die Etage gelöscht) hat: danach übernimmt ein
-- Etagen-Vorschlag einer Integration (Home Assistant) nichts mehr.
ALTER TABLE areas ADD COLUMN floor_manual INTEGER NOT NULL DEFAULT 0;

CREATE INDEX areas_floor ON areas(floor_id);
