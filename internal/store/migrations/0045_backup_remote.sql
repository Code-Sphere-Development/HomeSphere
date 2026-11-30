-- Entferntes Sicherungsziel (Cloud-Sicherung): WebDAV (Nextcloud, ownCloud,
-- NAS). Jede Sicherung wird verschlüsselt (Schlüssel aus dem der
-- Installation) dorthin hochgeladen; das Passwort ist versiegelt.
CREATE TABLE backup_remote (
    id              INTEGER PRIMARY KEY CHECK (id = 1),
    kind            TEXT NOT NULL CHECK (kind IN ('webdav')),
    url             TEXT NOT NULL,
    username        TEXT NOT NULL DEFAULT '',
    password_sealed TEXT NOT NULL DEFAULT '',
    enabled         INTEGER NOT NULL DEFAULT 1,
    last_ok_at      TEXT,
    last_file       TEXT NOT NULL DEFAULT '',
    last_error      TEXT NOT NULL DEFAULT ''
);
