-- Cloud-Sicherung auch nach S3 (AWS, MinIO, Backblaze, Hetzner …): Art 's3',
-- Region für die Signatur. url ist das Bucket mit optionalem Präfix
-- (Pfad-Stil: https://endpunkt/bucket/präfix/), username der Access Key,
-- das versiegelte Passwort der Secret Key.
CREATE TABLE backup_remote_new (
    id              INTEGER PRIMARY KEY CHECK (id = 1),
    kind            TEXT NOT NULL CHECK (kind IN ('webdav', 's3')),
    url             TEXT NOT NULL,
    region          TEXT NOT NULL DEFAULT '',
    username        TEXT NOT NULL DEFAULT '',
    password_sealed TEXT NOT NULL DEFAULT '',
    enabled         INTEGER NOT NULL DEFAULT 1,
    last_ok_at      TEXT,
    last_file       TEXT NOT NULL DEFAULT '',
    last_error      TEXT NOT NULL DEFAULT ''
);
INSERT INTO backup_remote_new (id, kind, url, username, password_sealed, enabled, last_ok_at, last_file, last_error)
    SELECT id, kind, url, username, password_sealed, enabled, last_ok_at, last_file, last_error FROM backup_remote;
DROP TABLE backup_remote;
ALTER TABLE backup_remote_new RENAME TO backup_remote;
