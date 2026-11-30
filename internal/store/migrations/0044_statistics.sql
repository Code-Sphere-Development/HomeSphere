-- Langzeit-Statistik (wie in Home Assistant): je Funktion und Stunde (UTC)
-- Minimum, Maximum und zeitgewichteter Mittelwert eines Zahlenwerts sowie
-- Einschaltdauer und Zahl der Einschaltvorgänge eines An/Aus-Werts. Aus dem
-- Rohverlauf (state_history) verdichtet; bleibt länger als dieser.
CREATE TABLE statistics_hourly (
    capability_id   TEXT NOT NULL REFERENCES capabilities(id) ON DELETE CASCADE,
    hour            TEXT NOT NULL,           -- Stundenbeginn, store.TimeLayout (UTC)
    min             REAL,
    max             REAL,
    mean            REAL,
    covered_seconds REAL NOT NULL DEFAULT 0, -- Sekunden mit Zahlenwert (verfügbar)
    on_seconds      REAL,
    on_count        INTEGER,
    PRIMARY KEY (capability_id, hour)
);

-- Bis wohin (Stundenbeginn, exklusiv) verdichtet ist.
CREATE TABLE statistics_meta (
    id             INTEGER PRIMARY KEY CHECK (id = 1),
    compiled_until TEXT NOT NULL
);
