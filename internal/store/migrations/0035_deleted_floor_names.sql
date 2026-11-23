-- Namen gelöschter Etagen: Ein späterer Etagen-Vorschlag einer Integration
-- (Home Assistant) für einen anderen, noch unentschiedenen Raum legt eine
-- vom Administrator gelöschte Etage nicht wieder an. Legt der Administrator
-- eine Etage mit dem Namen wieder an (oder benennt eine so), fällt der
-- Eintrag weg.
CREATE TABLE deleted_floor_names (
    name       TEXT PRIMARY KEY COLLATE NOCASE,
    deleted_at TEXT NOT NULL
);
