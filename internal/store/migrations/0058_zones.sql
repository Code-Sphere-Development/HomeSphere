-- Bereiche (Zonen): Parkplatz, Wohnung, Arbeit ... Geräte gehören weiter
-- zu Räumen; ein Raum kann zusätzlich einem Bereich zugeordnet werden
-- (neben der Etage). Ein Bereich hat optional einen Ort (Breite/Länge und
-- Radius in Metern) für spätere Anwesenheits- und Kartenfunktionen; er
-- wird noch nicht ausgewertet.
CREATE TABLE zones (
    id         TEXT PRIMARY KEY,
    name       TEXT NOT NULL,
    icon       TEXT NOT NULL DEFAULT '',
    address    TEXT NOT NULL DEFAULT '',
    latitude   REAL NULL,
    longitude  REAL NULL,
    radius_m   INTEGER NULL CHECK (radius_m IS NULL OR radius_m BETWEEN 10 AND 50000),
    created_at TEXT NOT NULL
);

ALTER TABLE areas ADD COLUMN zone_id TEXT NULL REFERENCES zones(id) ON DELETE SET NULL;

CREATE INDEX areas_zone ON areas(zone_id);
