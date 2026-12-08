-- Zusätzliche E-Mail-Adressen eines Benutzers (neben der primären users.email).
-- Rein additiv: users.email bleibt unverändert. Adressen sind ohne Groß-/
-- Kleinschreibung über alle Benutzer eindeutig; die Eindeutigkeit gegenüber den
-- primären Adressen anderer Benutzer prüft der Dienst in einer Transaktion
-- (ein Index kann keine zwei Tabellen umspannen).
CREATE TABLE user_emails (
    user_id    TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    email      TEXT NOT NULL,
    created_at TEXT NOT NULL,
    PRIMARY KEY (user_id, email)
);
CREATE UNIQUE INDEX idx_user_emails_email ON user_emails(lower(email));
