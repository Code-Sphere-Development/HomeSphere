-- Cloud-Sicherung auch nach OneDrive (Microsoft Graph): Art 'onedrive',
-- client_id der selbst registrierten Entra-App (öffentlicher Client),
-- tenant 'consumers' oder 'common', refresh_token_sealed das versiegelte
-- Refresh-Token der Geräte-Anmeldung. url bleibt dort leer.
CREATE TABLE backup_remote_new (
    id                   INTEGER PRIMARY KEY CHECK (id = 1),
    kind                 TEXT NOT NULL CHECK (kind IN ('webdav', 's3', 'onedrive')),
    url                  TEXT NOT NULL,
    region               TEXT NOT NULL DEFAULT '',
    username             TEXT NOT NULL DEFAULT '',
    password_sealed      TEXT NOT NULL DEFAULT '',
    client_id            TEXT NOT NULL DEFAULT '',
    tenant               TEXT NOT NULL DEFAULT '',
    refresh_token_sealed TEXT NOT NULL DEFAULT '',
    enabled              INTEGER NOT NULL DEFAULT 1,
    last_ok_at           TEXT,
    last_file            TEXT NOT NULL DEFAULT '',
    last_error           TEXT NOT NULL DEFAULT ''
);
INSERT INTO backup_remote_new (id, kind, url, region, username, password_sealed, enabled, last_ok_at, last_file, last_error)
    SELECT id, kind, url, region, username, password_sealed, enabled, last_ok_at, last_file, last_error FROM backup_remote;
DROP TABLE backup_remote;
ALTER TABLE backup_remote_new RENAME TO backup_remote;
