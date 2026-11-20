-- Access lists (who may open a dashboard or app), dashboards with their
-- layouts per form factor, and the per-user / per-client navigation and
-- start dashboard. Default is deny: without an entry only admins may open.
-- resource_id cannot be a foreign key (it points into different tables by
-- resource_kind); the dashboards service removes the entries of a deleted
-- dashboard.
CREATE TABLE access_entries (
    id            TEXT PRIMARY KEY,
    resource_kind TEXT NOT NULL CHECK (resource_kind IN ('dashboard','app')),
    resource_id   TEXT NOT NULL,
    user_id       TEXT NULL REFERENCES users(id) ON DELETE CASCADE,
    role_id       TEXT NULL REFERENCES roles(id) ON DELETE CASCADE,
    allowed       INTEGER NOT NULL CHECK (allowed IN (0,1)),
    CHECK ((user_id IS NULL) <> (role_id IS NULL))
);
CREATE UNIQUE INDEX idx_access_user ON access_entries(resource_kind, resource_id, user_id) WHERE user_id IS NOT NULL;
CREATE UNIQUE INDEX idx_access_role ON access_entries(resource_kind, resource_id, role_id) WHERE role_id IS NOT NULL;

CREATE TABLE dashboards (
    id              TEXT PRIMARY KEY,
    slug            TEXT NOT NULL UNIQUE,
    title           TEXT NOT NULL,
    icon            TEXT NOT NULL,
    nav_icon        TEXT NULL,
    show_in_sidebar INTEGER NOT NULL DEFAULT 1,
    position        INTEGER NOT NULL DEFAULT 0,
    template        TEXT NULL,
    created_at      TEXT NOT NULL
);
-- A template exists at most once (it is offered again once deleted).
CREATE UNIQUE INDEX idx_dashboards_template ON dashboards(template) WHERE template IS NOT NULL;

CREATE TABLE dashboard_layouts (
    dashboard_id TEXT NOT NULL REFERENCES dashboards(id) ON DELETE CASCADE,
    form_factor  TEXT NOT NULL CHECK (form_factor IN ('phone','tablet','desktop')),
    layout_json  TEXT NOT NULL,
    PRIMARY KEY (dashboard_id, form_factor)
);

-- client_id NULL: the user's own value; else the value of one client
-- (Endgerät). visible and position are inherited field by field when NULL.
CREATE TABLE nav_prefs (
    user_id      TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    client_id    TEXT NULL REFERENCES clients(id) ON DELETE CASCADE,
    dashboard_id TEXT NOT NULL REFERENCES dashboards(id) ON DELETE CASCADE,
    visible      INTEGER NULL CHECK (visible IN (0,1)),
    position     INTEGER NULL
);
CREATE UNIQUE INDEX idx_nav_prefs_user ON nav_prefs(user_id, dashboard_id) WHERE client_id IS NULL;
CREATE UNIQUE INDEX idx_nav_prefs_client ON nav_prefs(client_id, dashboard_id) WHERE client_id IS NOT NULL;

CREATE TABLE start_prefs (
    user_id      TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    client_id    TEXT NULL REFERENCES clients(id) ON DELETE CASCADE,
    dashboard_id TEXT NOT NULL REFERENCES dashboards(id) ON DELETE CASCADE
);
CREATE UNIQUE INDEX idx_start_prefs_user ON start_prefs(user_id) WHERE client_id IS NULL;
CREATE UNIQUE INDEX idx_start_prefs_client ON start_prefs(client_id) WHERE client_id IS NOT NULL;

-- Marks one-time setup steps (the default dashboards are created once, a
-- deleted default stays deleted).
CREATE TABLE dashboard_flags (name TEXT PRIMARY KEY);
