-- Aufgabenlisten aus Plugins (provides: tasks): Die Liste gehört weiter dem
-- Kern (Zugriffsregeln, Erinnerungen, Zuweisung), die Aufgaben sind eine
-- Spiegelkopie der Quelle. source_kind 'plugin' + plugin_id + external_id
-- (Listen-ID im Plugin) benennen die Quelle; sync_error ist die Fehlerklasse
-- des letzten Abgleichs ('' = in Ordnung), has_due_dates 0 für Checklisten. tasks.external_id ist die ID der
-- Aufgabe im Plugin (leer bei lokalen Aufgaben), external_recurring merkt,
-- dass die Quelle die Aufgabe wiederholt (der Kern hat dann keine Regel).
ALTER TABLE task_lists ADD COLUMN source_kind TEXT NOT NULL DEFAULT 'local' CHECK (source_kind IN ('local','plugin'));
ALTER TABLE task_lists ADD COLUMN plugin_id   TEXT NOT NULL DEFAULT '';
ALTER TABLE task_lists ADD COLUMN external_id TEXT NOT NULL DEFAULT '';
ALTER TABLE task_lists ADD COLUMN sync_error  TEXT NOT NULL DEFAULT '';
ALTER TABLE task_lists ADD COLUMN has_due_dates INTEGER NOT NULL DEFAULT 1; -- Plugin-Checklisten: 0
CREATE UNIQUE INDEX task_lists_external ON task_lists(plugin_id, external_id) WHERE source_kind = 'plugin';

ALTER TABLE tasks ADD COLUMN external_id        TEXT NOT NULL DEFAULT '';
ALTER TABLE tasks ADD COLUMN external_recurring INTEGER NOT NULL DEFAULT 0;
CREATE UNIQUE INDEX tasks_external ON tasks(list_id, external_id) WHERE external_id <> '';
