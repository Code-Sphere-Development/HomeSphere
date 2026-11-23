-- Marktplatz: Quellen (signierter Paketindex) und installierte Pakete.
CREATE TABLE market_sources (
  id            TEXT PRIMARY KEY,          -- ULID; "official" für die offizielle Quelle
  name          TEXT NOT NULL,             -- vom Admin, sonst name aus dem Index
  url           TEXT NOT NULL UNIQUE,      -- Basis-Adresse, index.json liegt darunter
  public_key    TEXT NOT NULL,             -- smarthome-market-v1:…
  enabled       INTEGER NOT NULL DEFAULT 1,
  prerelease    INTEGER NOT NULL DEFAULT 0,
  serial        INTEGER NOT NULL DEFAULT 0,
  index_json    BLOB,                      -- letzter gültiger Index (exakte Bytes)
  index_sig     TEXT,
  fetched_at    TEXT,                      -- letzter erfolgreicher Abruf
  checked_at    TEXT,                      -- letzter Versuch
  last_error    TEXT NOT NULL DEFAULT '',
  created_at    TEXT NOT NULL
);

CREATE TABLE market_installed (
  type              TEXT NOT NULL,         -- plugin | widget | template | app
  package_id        TEXT NOT NULL,
  source_id         TEXT NOT NULL REFERENCES market_sources(id),
  version           TEXT NOT NULL,
  previous_version  TEXT NOT NULL DEFAULT '',
  sha256            TEXT NOT NULL,         -- des installierten Artefakts
  state             TEXT NOT NULL,         -- installing | installed | failed | removing
  error             TEXT NOT NULL DEFAULT '',
  installed_at      TEXT NOT NULL,
  updated_at        TEXT NOT NULL,
  PRIMARY KEY (type, package_id)
);
