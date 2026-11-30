-- Signal als Mitteilungskanal über einen selbst betriebenen
-- signal-cli-rest-api-Dienst: Adresse und Absendernummer (Admin), je Benutzer
-- eine bestätigte Nummer. Bestätigt wird mit einem Code, der per Signal an
-- die Nummer geht (nur sein Hash wird gespeichert).
CREATE TABLE signal_config (
    id      INTEGER PRIMARY KEY CHECK (id = 1),
    api_url TEXT NOT NULL,
    sender  TEXT NOT NULL
);

CREATE TABLE signal_links (
    user_id   TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    number    TEXT NOT NULL,
    linked_at TEXT NOT NULL
);

CREATE TABLE signal_pending (
    user_id    TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    number     TEXT NOT NULL,
    code_hash  TEXT NOT NULL,
    expires_at TEXT NOT NULL,
    attempts   INTEGER NOT NULL DEFAULT 0
);
