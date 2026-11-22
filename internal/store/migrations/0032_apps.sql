-- Apps: web apps the platform embeds, either external (entered by an admin)
-- or installed (managed by the supervisor). Each app is reached on its own
-- origin, either a port from the configured range or a hostname; exactly one
-- of the two is set. Access lists live in access_entries (resource_kind
-- 'app', no foreign key, see 0013); the apps store removes them on delete.
CREATE TABLE apps (
  id              TEXT PRIMARY KEY,
  slug            TEXT NOT NULL UNIQUE,
  name            TEXT NOT NULL,
  icon            TEXT NOT NULL DEFAULT 'app',
  kind            TEXT NOT NULL DEFAULT 'external' CHECK (kind IN ('external','installed')),
  upstream_url    TEXT NOT NULL,
  tls_skip_verify INTEGER NOT NULL DEFAULT 0,
  open_mode       TEXT NOT NULL DEFAULT 'frame' CHECK (open_mode IN ('frame','tab')),
  port            INTEGER NULL UNIQUE,
  hostname        TEXT NULL UNIQUE,
  catalog_id      TEXT NULL UNIQUE,
  position        INTEGER NOT NULL DEFAULT 0,
  created_at      TEXT NOT NULL,
  updated_at      TEXT NOT NULL,
  CHECK ((port IS NULL) <> (hostname IS NULL))
);
CREATE INDEX apps_order ON apps(position, name COLLATE NOCASE, id);
