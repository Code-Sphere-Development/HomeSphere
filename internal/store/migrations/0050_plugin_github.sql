-- Plugins aus GitHub-Releases: das installierte Release (Tag, Version,
-- sha256) und das zuletzt gefundene neueste Release für die Update-Anzeige.
-- Eine Plugin-ID gehört entweder dem Marktplatz (market_installed) oder
-- GitHub (plugin_github).
CREATE TABLE plugin_github (
    plugin_id      TEXT PRIMARY KEY,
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
