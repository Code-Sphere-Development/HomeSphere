-- Aufgaben gehören zu Benutzern: tasks.assignee_id, die Reihenfolge der
-- Rotation (tasks.rotation), task_completions.person_id und
-- task_lists.person_id verweisen jetzt auf users statt auf helper_persons.
--
-- Zuordnung Person -> Benutzer: der verknüpfte Benutzer der Person
-- (helper_persons.user_id); ohne Verknüpfung der Benutzer, dessen Anzeigename
-- oder Benutzername (ohne Groß-/Kleinschreibung, getrimmt) genau diesem Namen
-- entspricht, wenn es genau einen gibt.
--
-- Was ohne Benutzer bleibt, geht nicht still verloren:
--  * Zugewiesene Aufgabe: assignee_id wird leer, der alte Name steht in
--    assign_name und needs_assignment = 1 ("Zuweisung nötig", die Aufgabe
--    zeigt den früheren Namen), bis jemand sie einem Benutzer zuweist.
--  * Rotation: Personen ohne Benutzer fallen aus der Rotation; ihre Namen
--    werden als Zeile "[Früherer Wechselplan: ...]" an die Notizen gehängt.
--  * Erledigungs-Verlauf (task_completions.person_id) und Listenzuordnung
--    (task_lists.person_id) ohne Benutzer werden leer (reine Anzeige).
--
-- Die Fremdschlüssel lassen sich in SQLite nur durch Neuaufbau ändern: die
-- fünf Tabellen werden gesichert, vom Kind zum Elternteil gelöscht (so löst
-- kein DROP eine Kaskade aus), neu angelegt und gefüllt. IDs bleiben.

CREATE TEMP TABLE m_pu AS
SELECT p.id AS person_id, p.name AS name,
       COALESCE(p.user_id,
         (SELECT CASE WHEN COUNT(*) = 1 THEN MIN(u.id) END FROM users u
           WHERE u.kind = 'person'
             AND (lower(trim(u.display_name)) = lower(trim(p.name)) OR lower(u.username) = lower(trim(p.name))))) AS user_id
  FROM helper_persons p;

CREATE TEMP TABLE m_task_lists       AS SELECT * FROM task_lists;
CREATE TEMP TABLE m_task_list_access AS SELECT * FROM task_list_access;
CREATE TEMP TABLE m_tasks            AS SELECT * FROM tasks;
CREATE TEMP TABLE m_task_completions AS SELECT * FROM task_completions;
CREATE TEMP TABLE m_task_reminders   AS SELECT * FROM task_reminders;

DROP TABLE task_reminders;
DROP TABLE task_completions;
DROP TABLE tasks;
DROP TABLE task_list_access;
DROP TABLE task_lists;

CREATE TABLE task_lists (
  id                  TEXT PRIMARY KEY,
  name                TEXT NOT NULL,
  icon                TEXT NOT NULL DEFAULT 'mdi:format-list-checks',
  area_id             TEXT REFERENCES areas(id) ON DELETE SET NULL,
  person_id           TEXT REFERENCES users(id) ON DELETE SET NULL,
  notify_due          INTEGER NOT NULL DEFAULT 1,
  notify_overdue_time TEXT NOT NULL DEFAULT '18:00',
  created_at          TEXT NOT NULL,
  updated_at          TEXT NOT NULL,
  source_kind         TEXT NOT NULL DEFAULT 'local' CHECK (source_kind IN ('local','plugin')),
  plugin_id           TEXT NOT NULL DEFAULT '',
  external_id         TEXT NOT NULL DEFAULT '',
  sync_error          TEXT NOT NULL DEFAULT '',
  has_due_dates       INTEGER NOT NULL DEFAULT 1
);
CREATE UNIQUE INDEX task_lists_external ON task_lists(plugin_id, external_id) WHERE source_kind = 'plugin';

CREATE TABLE task_list_access (
  list_id TEXT NOT NULL REFERENCES task_lists(id) ON DELETE CASCADE,
  user_id TEXT REFERENCES users(id) ON DELETE CASCADE,
  role_id TEXT REFERENCES roles(id) ON DELETE CASCADE,
  level   TEXT NOT NULL CHECK (level IN ('view','complete','edit')),
  CHECK ((user_id IS NULL) <> (role_id IS NULL))
);
CREATE UNIQUE INDEX task_list_access_user ON task_list_access(list_id, user_id) WHERE user_id IS NOT NULL;
CREATE UNIQUE INDEX task_list_access_role ON task_list_access(list_id, role_id) WHERE role_id IS NOT NULL;

-- assign_name/assign_email: was die Quelle (Plugin) als Verantwortlichen
-- meldet, oder der frühere Personenname (Migration); needs_assignment: der
-- Kern konnte keinen eindeutigen Benutzer zuordnen; assign_source: Merkmal
-- des zuletzt gemeldeten Verantwortlichen (eine manuelle Zuweisung bleibt,
-- bis die Quelle einen anderen meldet).
CREATE TABLE tasks (
  id               TEXT PRIMARY KEY,
  list_id          TEXT NOT NULL REFERENCES task_lists(id) ON DELETE CASCADE,
  title            TEXT NOT NULL,
  notes            TEXT NOT NULL DEFAULT '',
  due_date         TEXT,
  due_time         TEXT,
  assignee_id      TEXT REFERENCES users(id) ON DELETE SET NULL,
  recurrence       TEXT NOT NULL DEFAULT '',
  rotation         TEXT NOT NULL DEFAULT '',
  done_at          TEXT,
  done_by          TEXT,
  created_by       TEXT,
  created_at       TEXT NOT NULL,
  updated_at       TEXT NOT NULL,
  external_id        TEXT NOT NULL DEFAULT '',
  external_recurring INTEGER NOT NULL DEFAULT 0,
  missing_since      TEXT,
  assign_name        TEXT NOT NULL DEFAULT '',
  assign_email       TEXT NOT NULL DEFAULT '',
  needs_assignment   INTEGER NOT NULL DEFAULT 0,
  assign_source      TEXT NOT NULL DEFAULT ''
);
CREATE INDEX tasks_list ON tasks(list_id);
CREATE INDEX tasks_due ON tasks(due_date);
CREATE UNIQUE INDEX tasks_external ON tasks(list_id, external_id) WHERE external_id <> '';

CREATE TABLE task_completions (
  id             TEXT PRIMARY KEY,
  task_id        TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
  due_date       TEXT,
  done_at        TEXT NOT NULL,
  done_by        TEXT,
  person_id      TEXT,
  skipped        INTEGER NOT NULL DEFAULT 0,
  planned        TEXT,
  source_done_at TEXT
);
CREATE INDEX task_completions_task ON task_completions(task_id, done_at);
CREATE UNIQUE INDEX task_completions_source ON task_completions(task_id, planned, source_done_at) WHERE source_done_at IS NOT NULL;

CREATE TABLE task_reminders (
  task_id  TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
  due_date TEXT NOT NULL,
  kind     TEXT NOT NULL CHECK (kind IN ('due','overdue')),
  sent_at  TEXT NOT NULL,
  PRIMARY KEY (task_id, due_date, kind)
);

INSERT INTO task_lists (id, name, icon, area_id, person_id, notify_due, notify_overdue_time, created_at, updated_at,
                        source_kind, plugin_id, external_id, sync_error, has_due_dates)
SELECT l.id, l.name, l.icon, l.area_id, m.user_id, l.notify_due, l.notify_overdue_time, l.created_at, l.updated_at,
       l.source_kind, l.plugin_id, l.external_id, l.sync_error, l.has_due_dates
  FROM m_task_lists l LEFT JOIN m_pu m ON m.person_id = l.person_id;

INSERT INTO task_list_access (list_id, user_id, role_id, level)
SELECT list_id, user_id, role_id, level FROM m_task_list_access;

INSERT INTO tasks (id, list_id, title, notes, due_date, due_time, assignee_id, recurrence, rotation, done_at, done_by,
                   created_by, created_at, updated_at, external_id, external_recurring, missing_since,
                   assign_name, needs_assignment)
SELECT t.id, t.list_id, t.title,
       t.notes || COALESCE((SELECT CASE WHEN COUNT(*) > 0
              THEN CASE WHEN t.notes = '' THEN '' ELSE char(10) END || '[Früherer Wechselplan: ' || group_concat(y.name, ', ') || ']' END
            FROM (SELECT pm.name AS name FROM json_each(CASE WHEN t.rotation = '' THEN '[]' ELSE t.rotation END) j
                    JOIN m_pu pm ON pm.person_id = j.value WHERE pm.user_id IS NULL ORDER BY j.key) y), ''),
       t.due_date, t.due_time, m.user_id, t.recurrence,
       COALESCE((SELECT NULLIF(json_group_array(x.user_id), '[]') FROM (
            SELECT pm.user_id AS user_id FROM json_each(CASE WHEN t.rotation = '' THEN '[]' ELSE t.rotation END) j
              JOIN m_pu pm ON pm.person_id = j.value WHERE pm.user_id IS NOT NULL
             GROUP BY pm.user_id ORDER BY MIN(j.key)) x), ''),
       t.done_at, t.done_by, t.created_by, t.created_at, t.updated_at, t.external_id, t.external_recurring, t.missing_since,
       CASE WHEN t.assignee_id IS NOT NULL AND m.user_id IS NULL THEN COALESCE(m.name, '') ELSE '' END,
       CASE WHEN t.assignee_id IS NOT NULL AND m.user_id IS NULL THEN 1 ELSE 0 END
  FROM m_tasks t LEFT JOIN m_pu m ON m.person_id = t.assignee_id;

INSERT INTO task_completions (id, task_id, due_date, done_at, done_by, person_id, skipped, planned, source_done_at)
SELECT c.id, c.task_id, c.due_date, c.done_at, c.done_by, m.user_id, c.skipped, c.planned, c.source_done_at
  FROM m_task_completions c LEFT JOIN m_pu m ON m.person_id = c.person_id;

INSERT INTO task_reminders (task_id, due_date, kind, sent_at)
SELECT task_id, due_date, kind, sent_at FROM m_task_reminders;

DROP TABLE m_task_reminders;
DROP TABLE m_task_completions;
DROP TABLE m_tasks;
DROP TABLE m_task_list_access;
DROP TABLE m_task_lists;
DROP TABLE m_pu;
