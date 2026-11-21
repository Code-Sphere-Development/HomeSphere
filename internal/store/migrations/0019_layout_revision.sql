-- Optimistic concurrency for the dashboard editor: every save of a layout
-- raises its revision; a save that names an older revision is refused.
-- Layouts stored before this migration start at revision 0.
ALTER TABLE dashboard_layouts ADD COLUMN revision INTEGER NOT NULL DEFAULT 0;
