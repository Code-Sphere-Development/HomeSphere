-- Dashboard-Zonen: Tabs eines Dashboards. Keine Zeile bedeutet: ein Tab
-- "main" ohne Titel. position gibt die Reihenfolge.
CREATE TABLE dashboard_tabs (
    dashboard_id TEXT    NOT NULL REFERENCES dashboards(id) ON DELETE CASCADE,
    id           TEXT    NOT NULL,
    title        TEXT    NOT NULL,
    icon         TEXT    NOT NULL DEFAULT '',
    position     INTEGER NOT NULL,
    PRIMARY KEY (dashboard_id, id)
);
