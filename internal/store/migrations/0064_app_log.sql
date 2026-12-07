-- Fehlerprotokoll: Warnungen und Fehler des Kerns, der Plugins und der
-- Weboberfläche (nicht zu verwechseln mit dem Protokoll "audit", das festhält,
-- wer was getan hat). Gleiche Meldungen innerhalb von zehn Minuten werden zu
-- einer Zeile zusammengefasst (count, last_ts); Alter und Anzahl der Zeilen
-- werden im Betrieb begrenzt. Rein additiv, bestehende Daten bleiben unberührt.
CREATE TABLE app_log (
    id        INTEGER PRIMARY KEY AUTOINCREMENT,
    first_ts  TEXT    NOT NULL,
    last_ts   TEXT    NOT NULL,
    level     TEXT    NOT NULL,
    source    TEXT    NOT NULL,
    plugin_id TEXT    NOT NULL DEFAULT '',
    message   TEXT    NOT NULL,
    attrs     TEXT    NOT NULL DEFAULT '{}',
    count     INTEGER NOT NULL DEFAULT 1
);
CREATE INDEX idx_app_log_last_ts ON app_log(last_ts);
