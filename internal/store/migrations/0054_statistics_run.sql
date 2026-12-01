-- Zeitpunkt des letzten vollständigen Laufs (Verdichten und Prune) der
-- Statistik (store.TimeLayout): nach einem Neustart weiß der Dienst, ob er
-- überfällig ist und nicht verzögert starten soll.
CREATE TABLE statistics_run (
    id          INTEGER PRIMARY KEY CHECK (id = 1),
    last_run_at TEXT NOT NULL
);
