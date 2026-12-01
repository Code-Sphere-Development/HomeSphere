-- Erledigungen aus der Quelle eines Plugins (provides: tasks): planned ist
-- der erledigte Termin, source_done_at der Zeitpunkt, den die Quelle
-- meldet. (task_id, planned, source_done_at) ist eindeutig, so löst jede
-- Erledigung task_completed genau einmal aus, auch nach einem Neustart.
-- Eigene Erledigungen tragen planned und bekommen source_done_at, sobald die
-- Quelle sie meldet. tasks.missing_since: seit wann die Quelle eine
-- gespiegelte Aufgabe nicht mehr liefert (Löschbremse, erst beim zweiten
-- Abgleich in Folge wird gelöscht).
ALTER TABLE task_completions ADD COLUMN planned TEXT;
ALTER TABLE task_completions ADD COLUMN source_done_at TEXT;
CREATE UNIQUE INDEX task_completions_source ON task_completions(task_id, planned, source_done_at) WHERE source_done_at IS NOT NULL;
ALTER TABLE tasks ADD COLUMN missing_since TEXT;
