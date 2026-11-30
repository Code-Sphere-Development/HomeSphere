-- Widget-Pakete aus GitHub-Repos: das installierte Release (Tag, Version,
-- sha256) und das zuletzt gefundene neueste Release für die Update-Anzeige.
CREATE TABLE widget_github (
    package_id     TEXT PRIMARY KEY,
    repo           TEXT NOT NULL,              -- owner/name
    tag            TEXT NOT NULL,
    version        TEXT NOT NULL,
    sha256         TEXT NOT NULL,
    installed_at   TEXT NOT NULL,
    latest_tag     TEXT NOT NULL DEFAULT '',
    latest_version TEXT NOT NULL DEFAULT '',
    checked_at     TEXT,
    last_error     TEXT NOT NULL DEFAULT ''
);
