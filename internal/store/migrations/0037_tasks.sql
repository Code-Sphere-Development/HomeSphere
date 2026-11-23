-- Aufgaben (Putzplan): Listen mit eigener dreistufiger Zugriffsliste,
-- Aufgaben (einmalig oder wiederkehrend, eine Zeile pro Serie mit der
-- nächsten Fälligkeit), Verlauf der Erledigungen und die schon gesendeten
-- Erinnerungen. due_date ist ein lokales Datum der Plattform-Zeitzone.
CREATE TABLE task_lists (
  id                  TEXT PRIMARY KEY,
  name                TEXT NOT NULL,
  icon                TEXT NOT NULL DEFAULT 'mdi:format-list-checks',
  area_id             TEXT REFERENCES areas(id) ON DELETE SET NULL,
  person_id           TEXT REFERENCES helper_persons(id) ON DELETE SET NULL,
  notify_due          INTEGER NOT NULL DEFAULT 1,
  notify_overdue_time TEXT NOT NULL DEFAULT '18:00',
  created_at          TEXT NOT NULL,
  updated_at          TEXT NOT NULL
);

CREATE TABLE task_list_access (
  list_id TEXT NOT NULL REFERENCES task_lists(id) ON DELETE CASCADE,
  user_id TEXT REFERENCES users(id) ON DELETE CASCADE,
  role_id TEXT REFERENCES roles(id) ON DELETE CASCADE,
  level   TEXT NOT NULL CHECK (level IN ('view','complete','edit')),
  CHECK ((user_id IS NULL) <> (role_id IS NULL))
);
-- One entry per user or role and list (a UNIQUE over the three columns
-- would not hold: NULLs never collide).
CREATE UNIQUE INDEX task_list_access_user ON task_list_access(list_id, user_id) WHERE user_id IS NOT NULL;
CREATE UNIQUE INDEX task_list_access_role ON task_list_access(list_id, role_id) WHERE role_id IS NOT NULL;

CREATE TABLE tasks (
  id            TEXT PRIMARY KEY,
  list_id       TEXT NOT NULL REFERENCES task_lists(id) ON DELETE CASCADE,
  title         TEXT NOT NULL,
  notes         TEXT NOT NULL DEFAULT '',
  due_date      TEXT,
  due_time      TEXT,
  assignee_id   TEXT REFERENCES helper_persons(id) ON DELETE SET NULL,
  recurrence    TEXT NOT NULL DEFAULT '',
  rotation      TEXT NOT NULL DEFAULT '',
  done_at       TEXT,
  done_by       TEXT,
  created_by    TEXT,
  created_at    TEXT NOT NULL,
  updated_at    TEXT NOT NULL
);
CREATE INDEX tasks_list ON tasks(list_id);
CREATE INDEX tasks_due ON tasks(due_date);

CREATE TABLE task_completions (
  id         TEXT PRIMARY KEY,
  task_id    TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
  due_date   TEXT,
  done_at    TEXT NOT NULL,
  done_by    TEXT,
  person_id  TEXT,
  skipped    INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX task_completions_task ON task_completions(task_id, done_at);

-- Eine Erinnerung je Aufgabe, Fälligkeit und Art; der Primärschlüssel
-- verhindert doppelte Erinnerungen nach einem Neustart.
CREATE TABLE task_reminders (
  task_id  TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
  due_date TEXT NOT NULL,
  kind     TEXT NOT NULL CHECK (kind IN ('due','overdue')),
  sent_at  TEXT NOT NULL,
  PRIMARY KEY (task_id, due_date, kind)
);
