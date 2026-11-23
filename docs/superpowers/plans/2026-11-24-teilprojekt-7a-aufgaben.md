# Teilprojekt 7a: Aufgaben und Putzplan – Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Task lists with one-off and natively recurring tasks (incl. person rotation = Putzplan), per-list rights (view/complete/edit), reminders, automation trigger/action, standard dashboard "Aufgaben" with two widgets, admin pages, export.

**Architecture:** New package `internal/tasks` (model, recurrence engine `Next`, store, access decision, completion logic, week view, reminder planner). API handlers in `internal/api/task_handlers.go`. Automations get a `TriggerSource` and a `TaskActions` interface. Web: data store + widgets `task_list` / `chore_week` + Verwaltung › Aufgaben.

**Tech Stack:** Go 1.27 (no new deps), SQLite, SvelteKit 2 / Svelte 5 runes, Vitest, Playwright.

**Spec:** `docs/superpowers/specs/2026-11-24-teilprojekt-7a-aufgaben-design.md`

## Global Constraints

- Migration number 0037 (`0037_tasks.sql`) with exactly the tables of spec §4 plus `task_reminders(task_id TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE, due_date TEXT NOT NULL, kind TEXT NOT NULL CHECK (kind IN ('due','overdue')), sent_at TEXT NOT NULL, PRIMARY KEY (task_id, due_date, kind))` and list columns `notify_due INTEGER NOT NULL DEFAULT 1`, `notify_overdue_time TEXT NOT NULL DEFAULT '18:00'`.
- Recurrence JSON exactly as spec §5; `interval` 1–365; `fixed` skip cap 50; monthday overflow → last day of month.
- Levels `view` < `complete` < `edit`; admin = edit; disabled user = none; user entry beats role entries; highest role wins; default none. No access → 404.
- Dates are local dates in the platform time zone (`automations.SettingsGeo`); due_date `YYYY-MM-DD`, due_time `HH:MM`.
- Undo window 10 min; done one-off tasks visible `tasks.done_visible_days` (default 7); history kept `tasks.history_days` (default 365); default reminder time `tasks.default_reminder_time` (default "08:00").
- Sorting: lists by name (natural, case-insensitive); tasks: overdue first, then due date/time, undated last, then title; history newest first; admin pickers by name.
- Audit names `task_list.create|update|delete|access`, `task.create|update|delete|complete|undo` (IDs only).
- WebSocket control message `tasks_changed` with `list_ids`, only to sessions with at least view on one of them.
- Navigation rules: operation only on dashboards; Verwaltung drill-down (tree in `web/src/lib/admin-nav.ts` + `web/src/lib/admin/sections.ts`), new area "Aufgaben" after Automationen, tone yellow; no new sidebar entries.
- Texts de + en; states never only by colour; no new dependencies; commit per task (German subject, trailer `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`), no push.

## Review Focus

1. **Rights leak:** a user with no entry on a list requests the list, a task id of it, the week view including that list, history, or receives `tasks_changed`/reminders — must get nothing (404 / filtered). → Task 3 `TestTaskAPIHidesForeignLists`, Task 4 `TestReminderRecipientsFiltered`.
2. **Recurrence edge cases:** monthly on the 31st, yearly on Feb 29, weekly with several weekdays, completing a fixed task two weeks late, `after_done`, DST change week. → Task 1 `TestNext*`.
3. **Double reminders after restart / clock change.** → Task 4 `TestRemindersOncePerDue`.
4. **Concurrent ticking** (two users tick the same recurring task at once) must advance only once. → Task 2 `TestCompleteConcurrentAdvancesOnce` (complete takes the expected `due_date` and fails with 409 `already_done` if it moved).
5. **Rotation with a removed person** (person deleted or taken out of rotation) continues sensibly. → Task 2 `TestRotationRemovedPerson`.

---

### Task 1: Model, recurrence engine, store, access

**Files:** Create `internal/store/migrations/0037_tasks.sql`, `internal/tasks/{model.go,recur.go,store.go,access.go}` (+ tests).

**Interfaces (produces):**
- `type Level string` (`LevelNone, LevelView, LevelComplete, LevelEdit`), `func (l Level) AtLeast(o Level) bool`.
- `type Rule struct{ Freq string; Interval int; Weekdays []string; Monthday, Month int; Mode string }`, `ParseRule(s string) (*Rule, error)` ("" → nil), `(r Rule) JSON() string`, `Validate() error`.
- `Next(r Rule, due, doneOn civil.Date /* use a small own Date type: struct{Y int; M time.Month; D int} with helpers */, today Date) (next Date, skipped []Date)`; `Occurrences(r Rule, first, from, to Date) []Date` (for the week view; fixed mode from `first`; after_done → only the current due).
- `type List struct{ ID, Name, Icon, AreaID, PersonID string; NotifyDue bool; NotifyOverdueTime string; CreatedAt, UpdatedAt time.Time }`, `type Task struct{ ID, ListID, Title, Notes, DueDate, DueTime, AssigneeID string; Rule *Rule; Rotation []string; DoneAt *time.Time; DoneBy, CreatedBy string; CreatedAt, UpdatedAt time.Time }`, `type AccessEntry struct{ UserID, RoleID string; Level Level }`.
- `type Store struct`; `NewStore(db *store.DB, clock func() time.Time) *Store`; List CRUD (`ListLists`, `GetList`, `CreateList`, `UpdateList`, `DeleteList`), `Access(listID)`, `SetAccess(listID, []AccessEntry)`, Task CRUD (`ListTasks(listID, includeDone bool, today Date)`, `GetTask`, `CreateTask`, `UpdateTask`, `DeleteTask`). Validation: title 1–200 chars, notes ≤ 4000, rule requires due_date, rotation person ids exist (helper_persons) and are unique, assignee exists.
- `type Subject interface{ UserID() string; IsAdmin() bool; Disabled() bool; RoleIDs() []string }` or reuse `policy.Subject` (check its shape); `func (s *Store) LevelFor(ctx, sub, listID) (Level, error)`, `VisibleLists(ctx, sub) ([]ListWithLevel, error)`.
- [ ] Tests: `TestNextWeeklyWeekdays`, `TestNextMonthEnd`, `TestNextFeb29`, `TestNextFixedLateSkips` (cap 50), `TestNextAfterDone`, `TestNextInterval`, `TestOccurrencesWeek`, `TestRuleValidate`, `TestListCRUDCascade`, `TestTaskValidation`, `TestLevelDecision` (user beats role, highest role, admin, disabled, none), `TestTaskSortOrder`.
- [ ] `go test ./internal/tasks/... ./internal/store/...` green; commit `feat(tasks): Datenmodell, Wiederholungen und Rechte`.

### Task 2: Completion, rotation, history, week view

**Files:** Create `internal/tasks/{complete.go,week.go}` (+ tests); modify store.

**Interfaces (produces):**
- `Complete(ctx, sub, taskID, expectedDue string) (Task, error)` — needs `complete`; one-off: sets done_at/done_by; recurring: writes completion (+ skipped rows), advances due + assignee (rotation), all in one transaction guarded by `due_date = expectedDue` (else `ErrAlreadyDone`).
- `Undo(ctx, sub, taskID) (Task, error)` — only within 10 min of the last completion, by the same user or an `edit` holder; restores due/assignee/done state, deletes the completion and its skipped rows.
- `Reopen(ctx, sub, taskID)` — one-off only.
- `History(ctx, sub, taskID, limit int) ([]Completion, error)`.
- `Week(ctx, sub, listIDs []string, start Date) (WeekView, error)` — `WeekView{Days []Date; Rows []WeekRow}`, `WeekRow{TaskID, Title, ListID; Cells []WeekCell}`, `WeekCell{Date; PersonID; Done bool; DoneBy string}` (person per occurrence derived from rotation position; past cells from completions).
- `PruneHistory(ctx)` (older than history_days).
- Errors `ErrAlreadyDone`, `ErrUndoExpired`, `ErrNotFound`, `ErrForbidden` (mapped to 404 when no view).
- [ ] Tests: `TestCompleteOneOff`, `TestCompleteRecurringAdvancesAndRotates`, `TestCompleteConcurrentAdvancesOnce`, `TestRotationRemovedPerson`, `TestUndoRestores`, `TestUndoExpired`, `TestUndoOtherUserNeedsEdit`, `TestReopen`, `TestWeekViewRotationAndDone`, `TestPruneHistory`.
- [ ] Commit `feat(tasks): Abhaken, Wechsel, Verlauf und Wochenansicht`.

### Task 3: HTTP API, audit, WebSocket, wiring

**Files:** Create `internal/api/task_handlers.go` (+ test); modify `internal/api/{server.go,ws.go}`, `internal/events/bus.go` (`KindTasksChanged` with list ids), `internal/app/app.go` (construct store, settings registration `tasks.*`), `internal/tasks/settings.go`.

**Interfaces:** routes exactly as spec §7; JSON snake_case: list `{id,name,icon,area_id,person_id,notify_due,notify_overdue_time,level,open_count,overdue_count}`, task `{id,list_id,title,notes,due_date,due_time,assignee_id,recurrence,rotation,done_at,done_by,overdue,recurring,last_done_at,last_done_by}`. Errors: 404 no view, 403 view but insufficient level, 409 `already_done` / `undo_expired`, 400 validation. `tasks_changed` filtered per session by `LevelFor`.
- [ ] Tests: `TestTaskAPIHidesForeignLists`, `TestTaskAPILevels` (view can't complete, complete can't edit), `TestCompleteRequiresExpectedDue`, `TestAdminListsAndAccess`, `TestTasksChangedFiltered`, `TestTaskAudit`.
- [ ] Commit `feat(api): Aufgaben-API`.

### Task 4: Reminders

**Files:** Create `internal/tasks/remind.go` (+ test); wire in app.go.

**Interfaces:** `NewReminder(store *Store, notifier Notifier /* interface{ Send(ctx, notify.Notification) error } */, clock automations.Clock, tz func() *time.Location, settings) *Reminder`; `Run(ctx)`; computes next wake (min of due reminders, overdue times, midnight), sends due notifications (level info, key `task:<id>:<due>`) and daily overdue digests per recipient, records `task_reminders`; recipients per spec §8 filtered by `LevelFor ≥ view`; re-arms at least hourly; reacts to `tasks_changed` (recompute).
- [ ] Tests (fake clock): `TestRemindersOncePerDue` (restart does not resend), `TestReminderRecipientsFiltered`, `TestOverdueDigest`, `TestReminderNoUserFallsBackToCompleteHolders`, `TestReminderListSettingsOff`.
- [ ] Commit `feat(tasks): Erinnerungen`.

### Task 5: Automations

**Files:** Modify `internal/automations/{validate.go,model.go,refs.go,engine.go?}`, create `internal/tasks/automation.go` (TriggerSource + TaskActions impl), wire `TriggerSources` and the action in app.go; web automation editor (find the trigger/action editor components) for `task_due`, `task_completed`, `task_create`.

**Interfaces:** Node fields (reuse flat Node: add `ListID`, `TaskID`, `PersonID`, `Title`, `Notes`, `DueInDays *int` if missing); validation + owner rights (view for triggers, edit for action) at save and at run; TriggerInfo.Detail carries `{list_id, task_id, title, due_date, person_id, done_by}`.
- [ ] Tests: `TestTaskTriggersFire`, `TestTaskCreateActionNeedsEdit`, `TestTaskRefsValidation`; web editor tests for the new types.
- [ ] Commit `feat(automations): Auslöser und Aktion für Aufgaben`.

### Task 6: Export/import

**Files:** Modify `internal/backup/{export.go,import.go}` (+ tests).
- `task_lists.yaml` (lists incl. notify settings and access entries), `tasks.yaml` (open + recurring tasks with rule and rotation; done one-offs omitted), sorted by id; import upserts by id after persons; missing person refs → empty.
- [ ] Tests: `TestExportImportTasksRoundTrip`, `TestImportTasksMissingPerson`.
- [ ] Commit `feat(backup): Aufgaben im Export`.

### Task 7: Widgets, data store, standard dashboard

**Files:** `internal/dashboards/{builtin-specs.json,templates.go,generate.go}` (+ web mirror `web/src/lib/widgets/builtin-specs.json`), `web/src/lib/tasks.ts` (API + store reloading on `tasks_changed`/reconnect/access change), `web/src/lib/widgets/builtin/{TaskList.svelte,ChoreWeek.svelte}` + registration, `web/src/lib/components/tasks/{TaskDialog.svelte,RuleEditor.svelte}`, `web/src/lib/ws.ts` (`onTasksChanged`).
- Widget specs: `task_list` (binding none, config `list_id` required, sizes min 2×2), `chore_week` (binding none, config `list_ids` array, min 4×2). Template `todo` → `Available: true`, title "Aufgaben", icon `mdi:checkbox-marked-outline`; Generate special case: a section with `chore_week` over lists having recurring tasks (if any), then one section per visible list with `task_list`. Not added to `defaultTemplates` for existing installs (spec §10) — but add to defaults for NEW installs.
- RuleEditor preview text ("Jede Woche Mo und Do", "Alle 3 Tage nach Erledigung") + next 3 dates computed client-side with a TS port of `Next`/`Occurrences` covered by shared fixture tests (Go and TS read the same JSON fixtures, like the layout parity tests).
- [ ] Tests: Go generate test for todo; TS fixture parity for recurrence; widget tests (tick + undo bar, no-access state, edit modal saves rule+rotation), chore grid (cells, week paging, mobile day list).
- [ ] Commit `feat(web): Aufgaben-Widgets und Standard-Dashboard`.

### Task 8: Verwaltung › Aufgaben

**Files:** `web/src/lib/admin/sections.ts`, `web/src/lib/admin-nav.ts` (new area after Automationen, tone yellow), `web/src/routes/admin/tasks/{+page.svelte,[id]/+page.svelte}` (+ tests), i18n.
- List table (name, room/person, task count, access summary; default sort name), detail page (form + access table with level select; reuse `GrantDialog`/access patterns where sensible), read-only task overview with link to the Aufgaben dashboard.
- [ ] Tests: sorting, access save body, back links via parentOf.
- [ ] Commit `feat(web): Verwaltung › Aufgaben`.

### Task 9: e2e and docs

**Files:** `e2e/tasks.spec.ts`, `docs/betrieb.md` (section "Aufgaben"), followups later by controller.
- e2e: admin creates list + role access (complete); user on the Aufgaben dashboard ticks a weekly rotating task → next person shown, due jumped; undo; user without access doesn't see the list (dashboard and API 404).
- [ ] `make docker && make e2e-ui` green; commit `test(e2e): Aufgaben; docs: Betrieb Aufgaben`.
