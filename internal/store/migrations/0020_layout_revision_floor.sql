-- Deleting a layout must not let its revision start over (a stale editor
-- holding revision 1 could then overwrite a re-created layout): the last
-- revision of a deleted layout is kept here and the next layout of that
-- dashboard and form factor continues above it.
CREATE TABLE dashboard_layout_floor (
    dashboard_id TEXT NOT NULL REFERENCES dashboards(id) ON DELETE CASCADE,
    form_factor  TEXT NOT NULL CHECK (form_factor IN ('phone','tablet','desktop')),
    revision     INTEGER NOT NULL,
    PRIMARY KEY (dashboard_id, form_factor)
);
