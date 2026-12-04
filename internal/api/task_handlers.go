package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"smarthome/internal/dashboards"
	"smarthome/internal/events"
	"smarthome/internal/policy"
	"smarthome/internal/tasks"
)

// Error codes of the task endpoints.
const (
	// CodeAlreadyDone: the task is no longer due on the expected date (it
	// was completed or changed meanwhile), or a one-off task is done.
	CodeAlreadyDone = "already_done"
	// CodeUndoExpired: there is no completion within the undo window, or
	// the task was edited after it.
	CodeUndoExpired = "undo_expired"
	// CodeSourceUnavailable: the list belongs to a plugin that is not
	// reachable; the list is read-only meanwhile.
	CodeSourceUnavailable = "source_unavailable"
	// (A plugin list whose plugin failed a change answers CodeSourceError,
	// nothing was changed.)
)

// maxWeekLists bounds the list ids of GET /tasks/week.
const maxWeekLists = 100

// taskRoutes registers /tasks (signed-in sessions; every answer filtered
// by the user's level on the list, spec §7).
func (s *server) taskRoutes(r chi.Router) {
	r.Route("/tasks", func(r chi.Router) {
		r.Get("/lists", s.listTaskLists)
		r.Get("/lists/{id}", s.getTaskList)
		r.Get("/all", s.allTasks)
		r.Post("/lists/{id}/tasks", s.createTask)
		r.Get("/week", s.taskWeek)
		r.Get("/users", s.taskUsers)
		r.Patch("/{taskId}", s.patchTask)
		r.Delete("/{taskId}", s.deleteTask)
		r.Post("/{taskId}/complete", s.completeTask)
		r.Post("/{taskId}/undo", s.undoTask)
		r.Post("/{taskId}/reopen", s.reopenTask)
		r.Get("/{taskId}/history", s.taskHistory)
	})
}

// taskAdminRoutes registers /admin/tasks (requireAdmin is applied by the
// caller).
func (s *server) taskAdminRoutes(r chi.Router) {
	r.Route("/tasks", func(r chi.Router) {
		r.Get("/lists", s.adminListTaskLists)
		r.Post("/lists", s.adminCreateTaskList)
		r.Patch("/lists/{id}", s.adminPatchTaskList)
		r.Delete("/lists/{id}", s.adminDeleteTaskList)
		r.Post("/lists/{id}/sync", s.adminSyncTaskList)
		r.Get("/plugins", s.adminTaskPlugins)
		r.Post("/plugins/{pluginId}/adopt", s.adminAdoptTaskLists)
		r.Get("/lists/{id}/access", s.adminGetTaskListAccess)
		r.Put("/lists/{id}/access", s.adminPutTaskListAccess)
	})
}

// taskError maps an error of the tasks store: no view is 404 (the list
// does not exist for the caller), view without the needed level 403.
func (s *server) taskError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, tasks.ErrNotFound):
		notFound(w, r)
	case errors.Is(err, tasks.ErrForbidden):
		writeError(w, http.StatusForbidden, CodeForbidden, "your level on this list does not allow this")
	case errors.Is(err, tasks.ErrAlreadyDone):
		writeError(w, http.StatusConflict, CodeAlreadyDone, "the task is no longer due on this date")
	case errors.Is(err, tasks.ErrUndoExpired):
		writeError(w, http.StatusConflict, CodeUndoExpired, "the completion can no longer be undone")
	case errors.Is(err, tasks.ErrSourceUnavailable):
		writeError(w, http.StatusServiceUnavailable, CodeSourceUnavailable, "the source of this list is not reachable")
	case errors.Is(err, tasks.ErrSource):
		writeError(w, http.StatusBadGateway, CodeSourceError, "the source of this list did not accept the change")
	case errors.Is(err, tasks.ErrConflict):
		writeError(w, http.StatusConflict, CodeConflict, "the task was changed meanwhile")
	case errors.Is(err, tasks.ErrInvalid):
		// The store names the field after "tasks: invalid: ".
		msg := "invalid"
		if f := strings.TrimPrefix(err.Error(), tasks.ErrInvalid.Error()+": "); f != err.Error() {
			msg += ": " + f
		}
		invalidInput(w, msg)
	default:
		internalError(w, r, err)
	}
}

// announceTasks publishes tasks_changed (WebSocket) for the lists; before
// carries the former access entries of deleted lists and replaced access
// lists.
func (s *server) announceTasks(listIDs []string, before map[string][]tasks.AccessEntry) {
	if s.deps.Bus != nil {
		s.deps.Bus.Publish(events.Event{Kind: events.KindTasksChanged,
			Payload: tasks.ChangedEvent{ListIDs: listIDs, Before: before}})
	}
}

// taskAccessSnapshot returns the access lists of all task lists (nil
// without the tasks store), for announceAllTasks after a change that may
// touch any list.
func (s *server) taskAccessSnapshot(ctx context.Context) (map[string][]tasks.AccessEntry, error) {
	if s.deps.Tasks == nil {
		return nil, nil
	}
	return s.deps.Tasks.AllAccess(ctx)
}

// announceAllTasks publishes tasks_changed for every list that exists now
// or existed in before (a taskAccessSnapshot taken before the change), so
// sessions that could see a list before are told as well. Errors are only
// logged: the change itself has happened.
func (s *server) announceAllTasks(ctx context.Context, before map[string][]tasks.AccessEntry) {
	if s.deps.Tasks == nil {
		return
	}
	lists, err := s.deps.Tasks.ListLists(ctx)
	if err != nil {
		slog.Error("api: tasks_changed: listing task lists failed", "err", err)
		return
	}
	ids := make([]string, 0, len(lists))
	for _, l := range lists {
		ids = append(ids, l.ID)
	}
	for id := range before {
		if !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	if len(ids) > 0 {
		s.announceTasks(ids, before)
	}
}

func taskSubject(r *http.Request) policy.Subject { return authFrom(r.Context()).actor.Subject }

// listLevel returns the caller's level on a list: a missing list or one
// without view is ErrNotFound, a level below need ErrForbidden.
func (s *server) listLevel(ctx context.Context, sub policy.Subject, listID string, need tasks.Level) (tasks.Level, error) {
	lvl, err := s.deps.Tasks.LevelFor(ctx, sub, listID)
	if err != nil {
		return tasks.LevelNone, err
	}
	if !lvl.AtLeast(tasks.LevelView) {
		return tasks.LevelNone, tasks.ErrNotFound
	}
	if !lvl.AtLeast(need) {
		return lvl, tasks.ErrForbidden
	}
	return lvl, nil
}

// taskWithLevel returns a task the caller has at least need on (errors
// as listLevel).
func (s *server) taskWithLevel(ctx context.Context, sub policy.Subject, taskID string, need tasks.Level) (tasks.Task, error) {
	t, err := s.deps.Tasks.GetTask(ctx, taskID)
	if err != nil {
		return tasks.Task{}, err
	}
	if _, err := s.listLevel(ctx, sub, t.ListID, need); err != nil {
		return tasks.Task{}, err
	}
	return t, nil
}

// Views.

type taskListView struct {
	ID                string `json:"id"`
	Name              string `json:"name"`
	Icon              string `json:"icon"`
	AreaID            string `json:"area_id"`
	PersonID          string `json:"person_id"`
	NotifyDue         bool   `json:"notify_due"`
	NotifyOverdueTime string `json:"notify_overdue_time"`
	Level             string `json:"level"`
	OpenCount         int    `json:"open_count"`
	OverdueCount      int    `json:"overdue_count"`
	// Source is "local" or "plugin"; of a plugin list PluginID, HasDueDates
	// (false: checklist), SourceUnavailable (the plugin cannot be reached,
	// the list is read-only) and SourceError (class of the last failed
	// reconciliation, "" = fine) tell the state.
	Source            string `json:"source"`
	PluginID          string `json:"plugin_id"`
	HasDueDates       bool   `json:"has_due_dates"`
	SourceUnavailable bool   `json:"source_unavailable"`
	SourceError       string `json:"source_error"`
}

func (s *server) newTaskListView(l tasks.List, lvl tasks.Level, c tasks.ListCount) taskListView {
	v := taskListView{ID: l.ID, Name: l.Name, Icon: l.Icon, AreaID: l.AreaID, PersonID: l.PersonID,
		NotifyDue: l.NotifyDue, NotifyOverdueTime: l.NotifyOverdueTime, Level: string(lvl),
		OpenCount: c.Open, OverdueCount: c.Overdue, Source: l.SourceKind, HasDueDates: true}
	if l.IsPlugin() {
		v.PluginID, v.HasDueDates, v.SourceError = l.PluginID, l.HasDueDates, l.SyncError
		v.SourceUnavailable = !s.deps.Tasks.SourceAvailable(l)
	}
	return v
}

type taskView struct {
	ID         string `json:"id"`
	ListID     string `json:"list_id"`
	Title      string `json:"title"`
	Notes      string `json:"notes"`
	DueDate    string `json:"due_date"`
	DueTime    string `json:"due_time"`
	AssigneeID string `json:"assignee_id"`
	// AssigneeName is the person's name ("" without one), so a widget
	// needs no person list to show it.
	AssigneeName string `json:"assignee_name"`
	// NeedsAssignment: no unique user could be matched to the assignee the
	// source (or the earlier person) named (AssignName, AssignEmail); an
	// administrator has to assign the task.
	NeedsAssignment bool        `json:"needs_assignment"`
	AssignName      string      `json:"assign_name"`
	AssignEmail     string      `json:"assign_email"`
	Recurrence      *tasks.Rule `json:"recurrence"`
	Rotation        []string    `json:"rotation"`
	DoneAt          *time.Time  `json:"done_at"`
	DoneBy          string      `json:"done_by"`
	// Overdue: open and due before today; Recurring: has a rule, or the
	// plugin source repeats it (External: the repetition is edited there).
	Overdue   bool `json:"overdue"`
	Recurring bool `json:"recurring"`
	External  bool `json:"external"`
	// LastDoneAt and LastDoneBy are of the newest completion (history).
	LastDoneAt *time.Time `json:"last_done_at"`
	LastDoneBy string     `json:"last_done_by"`
	// UpdatedAt is the version an edit sends back as expected_updated_at.
	UpdatedAt time.Time `json:"updated_at"`
}

// newTaskView builds the view of a task. The name and e-mail the source sent
// (AssignName, AssignEmail) are personal data of third parties: only a caller
// who can edit the list (canEdit) gets them; others see NeedsAssignment only.
func newTaskView(t tasks.Task, today tasks.Date, last tasks.Completion, hasLast bool, names map[string]string, canEdit bool) taskView {
	v := taskView{ID: t.ID, ListID: t.ListID, Title: t.Title, Notes: t.Notes, DueDate: t.DueDate, DueTime: t.DueTime,
		AssigneeID: t.AssigneeID, AssigneeName: names[t.AssigneeID],
		NeedsAssignment: t.NeedsAssignment, Recurrence: t.Rule, Rotation: t.Rotation, DoneAt: t.DoneAt, DoneBy: t.DoneBy,
		Overdue:   t.DoneAt == nil && t.DueDate != "" && t.DueDate < today.String(),
		Recurring: t.Rule != nil || t.ExternalRecurring, External: t.ExternalID != "", UpdatedAt: t.UpdatedAt}
	if canEdit {
		v.AssignName, v.AssignEmail = t.AssignName, t.AssignEmail
	}
	if v.Rotation == nil {
		v.Rotation = []string{}
	}
	if hasLast {
		at := last.DoneAt
		v.LastDoneAt, v.LastDoneBy = &at, last.DoneBy
	}
	return v
}

// viewTask is the view of one task with its newest completion.
func (s *server) viewTask(ctx context.Context, sub policy.Subject, t tasks.Task) (taskView, error) {
	c, ok, err := s.deps.Tasks.LastCompletion(ctx, t.ID)
	if err != nil {
		return taskView{}, err
	}
	names, err := s.personNames(ctx)
	if err != nil {
		return taskView{}, err
	}
	lvl, err := s.deps.Tasks.LevelFor(ctx, sub, t.ListID)
	if err != nil && !errors.Is(err, tasks.ErrNotFound) {
		return taskView{}, err
	}
	return newTaskView(t, s.deps.Tasks.Today(), c, ok, names, lvl.AtLeast(tasks.LevelEdit)), nil
}

// writeTask answers a task (status) with its view.
func (s *server) writeTask(w http.ResponseWriter, r *http.Request, status int, t tasks.Task) {
	v, err := s.viewTask(r.Context(), taskSubject(r), t)
	if err != nil {
		internalError(w, r, err)
		return
	}
	writeJSON(w, status, v)
}

// Users.

func (s *server) listTaskLists(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	lists, err := s.deps.Tasks.VisibleLists(ctx, taskSubject(r))
	if err != nil {
		internalError(w, r, err)
		return
	}
	counts, err := s.deps.Tasks.ListCounts(ctx, s.deps.Tasks.Today())
	if err != nil {
		internalError(w, r, err)
		return
	}
	out := make([]taskListView, 0, len(lists))
	for _, l := range lists { // by name
		out = append(out, s.newTaskListView(l.List, l.Level, counts[l.ID]))
	}
	writeJSON(w, http.StatusOK, map[string]any{"lists": out})
}

// getTaskList answers a list with its open tasks (with ?include=done also
// the recently completed one-off tasks) in the standard order.
func (s *server) getTaskList(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := chi.URLParam(r, "id")
	lvl, err := s.listLevel(ctx, taskSubject(r), id, tasks.LevelView)
	if err != nil {
		s.taskError(w, r, err)
		return
	}
	l, err := s.deps.Tasks.GetList(ctx, id)
	if err != nil {
		s.taskError(w, r, err)
		return
	}
	today := s.deps.Tasks.Today()
	list, err := s.deps.Tasks.ListTasks(ctx, id, r.URL.Query().Get("include") == "done", today)
	if err != nil {
		internalError(w, r, err)
		return
	}
	last, err := s.deps.Tasks.LastCompletions(ctx, id)
	if err != nil {
		internalError(w, r, err)
		return
	}
	names, err := s.personNames(ctx)
	if err != nil {
		internalError(w, r, err)
		return
	}
	var count tasks.ListCount
	out := make([]taskView, 0, len(list))
	for _, t := range list {
		c, ok := last[t.ID]
		v := newTaskView(t, today, c, ok, names, lvl.AtLeast(tasks.LevelEdit))
		if t.DoneAt == nil {
			count.Open++
			if v.Overdue {
				count.Overdue++
			}
		}
		out = append(out, v)
	}
	writeJSON(w, http.StatusOK, map[string]any{"list": s.newTaskListView(l, lvl, count), "tasks": out,
		"today": today.String(), "next_day_at": s.deps.Tasks.NextDay(),
		"next_day_in_ms": s.deps.Tasks.UntilNextDay().Milliseconds()})
}

// allTasks answers the combined view: the open tasks (with ?include=done
// also the recently completed one-off ones) of every list the caller may
// see in the standard order, with those lists. ?lists=a,b narrows it to the
// named lists; names the caller may not see are ignored like unknown ones,
// so the answer reveals nothing about foreign lists.
func (s *server) allTasks(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	q := r.URL.Query()
	var want map[string]bool
	if raw := strings.TrimSpace(q.Get("lists")); raw != "" {
		ids := strings.Split(raw, ",")
		if len(ids) > maxWeekLists {
			invalidInput(w, "invalid: lists")
			return
		}
		want = map[string]bool{}
		for _, id := range ids {
			if id = strings.TrimSpace(id); id != "" {
				want[id] = true
			}
		}
	}
	visible, err := s.deps.Tasks.VisibleLists(ctx, taskSubject(r))
	if err != nil {
		internalError(w, r, err)
		return
	}
	names, err := s.personNames(ctx)
	if err != nil {
		internalError(w, r, err)
		return
	}
	counts, err := s.deps.Tasks.ListCounts(ctx, s.deps.Tasks.Today())
	if err != nil {
		internalError(w, r, err)
		return
	}
	today := s.deps.Tasks.Today()
	includeDone := q.Get("include") == "done"
	lists := make([]taskListView, 0, len(visible))
	var all []tasks.Task
	lastDone := map[string]tasks.Completion{}
	canEdit := map[string]bool{} // list ID -> the caller edits it
	for _, l := range visible {  // by name
		if want != nil && !want[l.ID] {
			continue
		}
		lists = append(lists, s.newTaskListView(l.List, l.Level, counts[l.ID]))
		canEdit[l.ID] = l.Level.AtLeast(tasks.LevelEdit)
		ts, err := s.deps.Tasks.ListTasks(ctx, l.ID, includeDone, today)
		if err != nil {
			internalError(w, r, err)
			return
		}
		all = append(all, ts...)
		last, err := s.deps.Tasks.LastCompletions(ctx, l.ID)
		if err != nil {
			internalError(w, r, err)
			return
		}
		for id, c := range last {
			lastDone[id] = c
		}
	}
	tasks.SortTasks(all)
	out := make([]taskView, 0, len(all))
	for _, t := range all {
		c, ok := lastDone[t.ID]
		out = append(out, newTaskView(t, today, c, ok, names, canEdit[t.ListID]))
	}
	writeJSON(w, http.StatusOK, map[string]any{"lists": lists, "tasks": out,
		"today": today.String(), "next_day_at": s.deps.Tasks.NextDay(),
		"next_day_in_ms": s.deps.Tasks.UntilNextDay().Milliseconds()})
}

// parseRecurrence reads the recurrence of a request: absent or null is
// no rule.
func parseRecurrence(raw json.RawMessage) (*tasks.Rule, error) {
	if len(raw) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return nil, nil
	}
	return tasks.ParseRule(string(raw))
}

func (s *server) createTask(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Title      string          `json:"title"`
		Notes      string          `json:"notes"`
		DueDate    string          `json:"due_date"`
		DueTime    string          `json:"due_time"`
		AssigneeID string          `json:"assignee_id"`
		Recurrence json.RawMessage `json:"recurrence"`
		Rotation   []string        `json:"rotation"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	ctx := r.Context()
	sub := taskSubject(r)
	listID := chi.URLParam(r, "id")
	if _, err := s.listLevel(ctx, sub, listID, tasks.LevelEdit); err != nil {
		s.taskError(w, r, err)
		return
	}
	rule, err := parseRecurrence(req.Recurrence)
	if err != nil {
		s.taskError(w, r, err)
		return
	}
	t, err := s.deps.Tasks.CreateTask(ctx, tasks.Task{ListID: listID, Title: req.Title, Notes: req.Notes,
		DueDate: req.DueDate, DueTime: req.DueTime, AssigneeID: req.AssigneeID, Rule: rule, Rotation: req.Rotation,
		CreatedBy: sub.UserID})
	if err != nil {
		s.taskError(w, r, err)
		return
	}
	s.recordUser(r, "task.create", "task", t.ID, map[string]any{"list_id": t.ListID})
	s.announceTasks([]string{t.ListID}, nil)
	s.writeTask(w, r, http.StatusCreated, t)
}

// patchTask changes the given fields of a task (recurrence null removes
// the rule). With expected_updated_at (the updated_at of the task the
// edit is based on) it is 409 conflict when the task changed meanwhile,
// so an edit cannot roll back a concurrent completion.
func (s *server) patchTask(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ExpectedUpdatedAt *time.Time      `json:"expected_updated_at"`
		Title             *string         `json:"title"`
		Notes             *string         `json:"notes"`
		DueDate           *string         `json:"due_date"`
		DueTime           *string         `json:"due_time"`
		AssigneeID        *string         `json:"assignee_id"`
		Recurrence        json.RawMessage `json:"recurrence"`
		Rotation          *[]string       `json:"rotation"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	ctx := r.Context()
	t, err := s.taskWithLevel(ctx, taskSubject(r), chi.URLParam(r, "taskId"), tasks.LevelEdit)
	if err != nil {
		s.taskError(w, r, err)
		return
	}
	setIf(&t.Title, req.Title)
	setIf(&t.Notes, req.Notes)
	setIf(&t.DueDate, req.DueDate)
	setIf(&t.DueTime, req.DueTime)
	setIf(&t.AssigneeID, req.AssigneeID)
	if req.Recurrence != nil {
		if t.Rule, err = parseRecurrence(req.Recurrence); err != nil {
			s.taskError(w, r, err)
			return
		}
	}
	if req.Rotation != nil {
		t.Rotation = *req.Rotation
	}
	var expected time.Time
	setIf(&expected, req.ExpectedUpdatedAt)
	if t, err = s.deps.Tasks.UpdateTaskIfUnchanged(ctx, t, expected); err != nil {
		s.taskError(w, r, err)
		return
	}
	s.recordUser(r, "task.update", "task", t.ID, map[string]any{"list_id": t.ListID})
	s.announceTasks([]string{t.ListID}, nil)
	s.writeTask(w, r, http.StatusOK, t)
}

func setIf[T any](dst *T, v *T) {
	if v != nil {
		*dst = *v
	}
}

func (s *server) deleteTask(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	t, err := s.taskWithLevel(ctx, taskSubject(r), chi.URLParam(r, "taskId"), tasks.LevelEdit)
	if err != nil {
		s.taskError(w, r, err)
		return
	}
	if err := s.deps.Tasks.DeleteTask(ctx, t.ID); err != nil {
		s.taskError(w, r, err)
		return
	}
	s.recordUser(r, "task.delete", "task", t.ID, map[string]any{"list_id": t.ListID})
	s.announceTasks([]string{t.ListID}, nil)
	w.WriteHeader(http.StatusNoContent)
}

// completeTask completes the task due on expected_due (required; "" for
// an undated one-off task): a task that moved on meanwhile is 409
// already_done, so concurrent ticks advance it once.
func (s *server) completeTask(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ExpectedDue *string `json:"expected_due"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.ExpectedDue == nil {
		invalidInput(w, "invalid: expected_due")
		return
	}
	t, err := s.deps.Tasks.Complete(r.Context(), taskSubject(r), chi.URLParam(r, "taskId"), *req.ExpectedDue)
	if err != nil {
		s.taskError(w, r, err)
		return
	}
	s.recordUser(r, "task.complete", "task", t.ID, map[string]any{"list_id": t.ListID})
	s.announceTasks([]string{t.ListID}, nil)
	s.writeTask(w, r, http.StatusOK, t)
}

func (s *server) undoTask(w http.ResponseWriter, r *http.Request) {
	t, err := s.deps.Tasks.Undo(r.Context(), taskSubject(r), chi.URLParam(r, "taskId"))
	if err != nil {
		s.taskError(w, r, err)
		return
	}
	s.recordUser(r, "task.undo", "task", t.ID, map[string]any{"list_id": t.ListID})
	s.announceTasks([]string{t.ListID}, nil)
	s.writeTask(w, r, http.StatusOK, t)
}

func (s *server) reopenTask(w http.ResponseWriter, r *http.Request) {
	t, err := s.deps.Tasks.Reopen(r.Context(), taskSubject(r), chi.URLParam(r, "taskId"))
	if err != nil {
		s.taskError(w, r, err)
		return
	}
	s.announceTasks([]string{t.ListID}, nil)
	s.writeTask(w, r, http.StatusOK, t)
}

type completionView struct {
	ID       string    `json:"id"`
	TaskID   string    `json:"task_id"`
	DueDate  string    `json:"due_date"`
	DoneAt   time.Time `json:"done_at"`
	DoneBy   string    `json:"done_by"`
	PersonID string    `json:"person_id"`
	Skipped  bool      `json:"skipped"`
}

// taskHistory answers the history of a task, newest first (?limit=,
// default 50, at most 500).
func (s *server) taskHistory(w http.ResponseWriter, r *http.Request) {
	limit := 0
	if v := r.URL.Query().Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			invalidInput(w, "invalid: limit")
			return
		}
		limit = n
	}
	list, err := s.deps.Tasks.History(r.Context(), taskSubject(r), chi.URLParam(r, "taskId"), limit)
	if err != nil {
		s.taskError(w, r, err)
		return
	}
	out := make([]completionView, 0, len(list))
	for _, c := range list {
		out = append(out, completionView{ID: c.ID, TaskID: c.TaskID, DueDate: c.DueDate, DoneAt: c.DoneAt,
			DoneBy: c.DoneBy, PersonID: c.PersonID, Skipped: c.Skipped})
	}
	writeJSON(w, http.StatusOK, map[string]any{"history": out})
}

type weekCellView struct {
	Date       string `json:"date"`
	PersonID   string `json:"person_id"`
	PersonName string `json:"person_name"`
	Done       bool   `json:"done"`
	DoneBy     string `json:"done_by"`
}

type weekRowView struct {
	TaskID       string         `json:"task_id"`
	Title        string         `json:"title"`
	ListID       string         `json:"list_id"`
	Overdue      bool           `json:"overdue"`
	OverdueSince string         `json:"overdue_since"`
	Cells        []weekCellView `json:"cells"`
}

// taskWeek answers the cleaning plan of seven days from start (default:
// this week's Monday) over the lists (comma separated; none: all visible
// ones). Lists the caller cannot view are left out.
func (s *server) taskWeek(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var listIDs []string
	for _, id := range strings.Split(q.Get("lists"), ",") {
		if id = strings.TrimSpace(id); id != "" {
			listIDs = append(listIDs, id)
		}
	}
	if len(listIDs) > maxWeekLists {
		invalidInput(w, "invalid: lists")
		return
	}
	var start tasks.Date
	if v := q.Get("start"); v != "" {
		d, err := tasks.ParseDate(v)
		if err != nil {
			invalidInput(w, "invalid: start")
			return
		}
		start = d
	} else {
		today := s.deps.Tasks.Today()
		start = today.AddDays(-((int(today.Weekday()) + 6) % 7))
	}
	view, err := s.deps.Tasks.Week(r.Context(), taskSubject(r), listIDs, start)
	if err != nil {
		s.taskError(w, r, err)
		return
	}
	names, err := s.personNames(r.Context())
	if err != nil {
		internalError(w, r, err)
		return
	}
	days := make([]string, 0, len(view.Days))
	for _, d := range view.Days {
		days = append(days, d.String())
	}
	rows := make([]weekRowView, 0, len(view.Rows))
	for _, row := range view.Rows {
		cells := make([]weekCellView, 0, len(row.Cells))
		for _, c := range row.Cells {
			cells = append(cells, weekCellView{Date: c.Date.String(), PersonID: c.PersonID, PersonName: names[c.PersonID],
				Done: c.Done, DoneBy: c.DoneBy})
		}
		rows = append(rows, weekRowView{TaskID: row.TaskID, Title: row.Title, ListID: row.ListID, Overdue: row.Overdue,
			OverdueSince: row.OverdueSince.String(), Cells: cells})
	}
	writeJSON(w, http.StatusOK, map[string]any{"days": days, "rows": rows,
		"today": s.deps.Tasks.Today().String(), "next_day_at": s.deps.Tasks.NextDay(),
		"next_day_in_ms": s.deps.Tasks.UntilNextDay().Milliseconds()})
}

// personNames maps user ids to display names (views carry the names of the
// users they name, so widgets need no user list to show them).
func (s *server) personNames(ctx context.Context) (map[string]string, error) {
	return s.deps.Tasks.UserNames(ctx)
}

// taskUsers answers users (id and display name, by name) for choosing
// assignees and rotations, least privilege: a caller with edit on at least
// one list gets all enabled people (anyone may be assigned), others only
// those the tasks of their lists name (assignee, rotation).
func (s *server) taskUsers(w http.ResponseWriter, r *http.Request) {
	type userView struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	out := []userView{}
	ctx := r.Context()
	lists, err := s.deps.Tasks.VisibleLists(ctx, taskSubject(r))
	if err != nil {
		internalError(w, r, err)
		return
	}
	if len(lists) == 0 {
		writeJSON(w, http.StatusOK, map[string]any{"users": out})
		return
	}
	editor := false
	for _, l := range lists {
		editor = editor || l.Level.AtLeast(tasks.LevelEdit)
	}
	if editor {
		users, err := s.deps.Tasks.AssignableUsers(ctx) // by name
		if err != nil {
			internalError(w, r, err)
			return
		}
		for _, u := range users {
			out = append(out, userView{ID: u.ID, Name: u.Name})
		}
		writeJSON(w, http.StatusOK, map[string]any{"users": out})
		return
	}
	named := map[string]bool{}
	today := s.deps.Tasks.Today()
	for _, l := range lists {
		ts, err := s.deps.Tasks.ListTasks(ctx, l.ID, true, today)
		if err != nil {
			internalError(w, r, err)
			return
		}
		for _, t := range ts {
			named[t.AssigneeID] = true
			for _, p := range t.Rotation {
				named[p] = true
			}
		}
	}
	names, err := s.deps.Tasks.UserNames(ctx)
	if err != nil {
		internalError(w, r, err)
		return
	}
	for id, name := range names {
		if named[id] {
			out = append(out, userView{ID: id, Name: name})
		}
	}
	slices.SortFunc(out, func(a, b userView) int {
		if c := strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	writeJSON(w, http.StatusOK, map[string]any{"users": out})
}

// dashboardTaskLists returns the task lists the caller sees, for a
// standard dashboard made of them (Aufgaben), else nil. Task lists are for
// signed-in sessions only (like /tasks): an API token gets none.
func (s *server) dashboardTaskLists(ctx context.Context, d dashboards.Dashboard) ([]dashboards.TaskList, error) {
	a := authFrom(ctx)
	if d.Template != dashboards.TemplateTodo || s.deps.Tasks == nil || a == nil || a.session == nil {
		return nil, nil
	}
	lists, err := s.deps.Tasks.VisibleLists(ctx, a.actor.Subject)
	if err != nil {
		return nil, err
	}
	recurring, err := s.deps.Tasks.RecurringLists(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]dashboards.TaskList, 0, len(lists))
	for _, l := range lists { // by name
		out = append(out, dashboards.TaskList{ID: l.ID, Recurring: recurring[l.ID]})
	}
	return out, nil
}

// Admins.

type taskAccessView struct {
	UserID string `json:"user_id,omitempty"`
	RoleID string `json:"role_id,omitempty"`
	Level  string `json:"level"`
}

func viewTaskAccess(entries []tasks.AccessEntry) []taskAccessView {
	out := make([]taskAccessView, 0, len(entries))
	for _, e := range entries {
		out = append(out, taskAccessView{UserID: e.UserID, RoleID: e.RoleID, Level: string(e.Level)})
	}
	return out
}

// adminListTaskLists lists all lists by name with their counts and access
// lists.
func (s *server) adminListTaskLists(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	lists, err := s.deps.Tasks.ListLists(ctx)
	if err != nil {
		internalError(w, r, err)
		return
	}
	counts, err := s.deps.Tasks.ListCounts(ctx, s.deps.Tasks.Today())
	if err != nil {
		internalError(w, r, err)
		return
	}
	type item struct {
		taskListView
		Access []taskAccessView `json:"access"`
	}
	out := make([]item, 0, len(lists))
	for _, l := range lists { // by name
		access, err := s.deps.Tasks.Access(ctx, l.ID)
		if err != nil {
			s.taskError(w, r, err)
			return
		}
		out = append(out, item{s.newTaskListView(l, tasks.LevelEdit, counts[l.ID]), viewTaskAccess(access)})
	}
	writeJSON(w, http.StatusOK, map[string]any{"lists": out})
}

// adminCreateTaskList creates a list; notify_due defaults to true,
// notify_overdue_time to 18:00 ("" = no overdue digest).
func (s *server) adminCreateTaskList(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name              string  `json:"name"`
		Icon              string  `json:"icon"`
		AreaID            string  `json:"area_id"`
		PersonID          string  `json:"person_id"`
		NotifyDue         *bool   `json:"notify_due"`
		NotifyOverdueTime *string `json:"notify_overdue_time"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	// Omitted: the defaults; an empty overdue time turns the digest off.
	notifyDue, overdueTime := true, tasks.DefaultNotifyOverdueTime
	setIf(&notifyDue, req.NotifyDue)
	setIf(&overdueTime, req.NotifyOverdueTime)
	l, err := s.deps.Tasks.CreateList(r.Context(), tasks.List{Name: req.Name, Icon: req.Icon, AreaID: req.AreaID,
		PersonID: req.PersonID, NotifyDue: notifyDue, NotifyOverdueTime: overdueTime})
	if err != nil {
		s.taskError(w, r, err)
		return
	}
	s.recordAdmin(r, "task_list.create", "task_list", l.ID, "", nil)
	s.announceTasks([]string{l.ID}, nil)
	writeJSON(w, http.StatusCreated, s.newTaskListView(l, tasks.LevelEdit, tasks.ListCount{}))
}

func (s *server) adminPatchTaskList(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name              *string `json:"name"`
		Icon              *string `json:"icon"`
		AreaID            *string `json:"area_id"`
		PersonID          *string `json:"person_id"`
		NotifyDue         *bool   `json:"notify_due"`
		NotifyOverdueTime *string `json:"notify_overdue_time"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	ctx := r.Context()
	l, err := s.deps.Tasks.GetList(ctx, chi.URLParam(r, "id"))
	if err != nil {
		s.taskError(w, r, err)
		return
	}
	setIf(&l.Name, req.Name)
	setIf(&l.Icon, req.Icon)
	setIf(&l.AreaID, req.AreaID)
	setIf(&l.PersonID, req.PersonID)
	setIf(&l.NotifyDue, req.NotifyDue)
	setIf(&l.NotifyOverdueTime, req.NotifyOverdueTime)
	if l, err = s.deps.Tasks.UpdateList(ctx, l); err != nil {
		s.taskError(w, r, err)
		return
	}
	counts, err := s.deps.Tasks.ListCounts(ctx, s.deps.Tasks.Today())
	if err != nil {
		internalError(w, r, err)
		return
	}
	s.recordAdmin(r, "task_list.update", "task_list", l.ID, "", nil)
	s.announceTasks([]string{l.ID}, nil)
	writeJSON(w, http.StatusOK, s.newTaskListView(l, tasks.LevelEdit, counts[l.ID]))
}

func (s *server) adminDeleteTaskList(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := chi.URLParam(r, "id")
	// Who could see the list until now is told it is gone.
	before, err := s.deps.Tasks.Access(ctx, id)
	if err != nil {
		s.taskError(w, r, err)
		return
	}
	if err := s.deps.Tasks.DeleteList(ctx, id); err != nil {
		s.taskError(w, r, err)
		return
	}
	s.recordAdmin(r, "task_list.delete", "task_list", id, "", nil)
	s.announceTasks([]string{id}, map[string][]tasks.AccessEntry{id: before})
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) adminGetTaskListAccess(w http.ResponseWriter, r *http.Request) {
	access, err := s.deps.Tasks.Access(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		s.taskError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"access": viewTaskAccess(access)})
}

// adminPutTaskListAccess replaces the access list of a list (body: the
// entries).
func (s *server) adminPutTaskListAccess(w http.ResponseWriter, r *http.Request) {
	var req []taskAccessView
	if !decodeJSON(w, r, &req) {
		return
	}
	ctx := r.Context()
	id := chi.URLParam(r, "id")
	before, err := s.deps.Tasks.Access(ctx, id)
	if err != nil {
		s.taskError(w, r, err)
		return
	}
	entries := make([]tasks.AccessEntry, 0, len(req))
	for _, e := range req {
		entries = append(entries, tasks.AccessEntry{UserID: e.UserID, RoleID: e.RoleID, Level: tasks.Level(e.Level)})
	}
	if err := s.deps.Tasks.SetAccess(ctx, id, entries); err != nil {
		s.taskError(w, r, err)
		return
	}
	after, err := s.deps.Tasks.Access(ctx, id)
	if err != nil {
		s.taskError(w, r, err)
		return
	}
	s.recordAdmin(r, "task_list.access", "task_list", id, "", map[string]any{"access": viewTaskAccess(after)})
	// Those who lost the list are told as well as those who got it.
	s.announceTasks([]string{id}, map[string][]tasks.AccessEntry{id: before})
	writeJSON(w, http.StatusOK, map[string]any{"access": viewTaskAccess(after)})
}

// Plugin lists.

type taskPluginListView struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	HasDueDates bool   `json:"has_due_dates"`
	// ListID is the task list it was adopted as ("": not adopted).
	ListID string `json:"list_id"`
}

type taskPluginView struct {
	ID        string               `json:"id"`
	Name      string               `json:"name"`
	Available bool                 `json:"available"`
	Lists     []taskPluginListView `json:"lists"`
	// Error is "unavailable" or "failed" when the plugin's lists could not
	// be fetched.
	Error string `json:"error"`
}

// adminTaskPlugins lists the plugins that provide tasks (by name) with
// their lists, marking the adopted ones, for "Listen aus Plugin übernehmen".
func (s *server) adminTaskPlugins(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	out := []taskPluginView{}
	for _, p := range s.deps.Tasks.TaskPlugins(ctx) {
		v := taskPluginView{ID: p.ID, Name: p.Name, Available: p.Available, Lists: []taskPluginListView{}}
		if p.Available {
			lists, err := s.deps.Tasks.PluginLists(ctx, p.ID)
			switch {
			case errors.Is(err, tasks.ErrSourceUnavailable):
				v.Error = tasks.SyncUnavailable
			case errors.Is(err, tasks.ErrSource), errors.Is(err, tasks.ErrInvalid):
				v.Error = tasks.SyncFailed
			case err != nil:
				internalError(w, r, err)
				return
			}
			for _, l := range lists { // by name
				v.Lists = append(v.Lists, taskPluginListView{ID: l.ID, Name: l.Name, HasDueDates: l.HasDueDates, ListID: l.ListID})
			}
		}
		out = append(out, v)
	}
	writeJSON(w, http.StatusOK, map[string]any{"plugins": out})
}

// adminAdoptTaskLists adopts lists of a plugin (body: {"lists": [ids]});
// the new lists are visible to administrators only until access is granted.
func (s *server) adminAdoptTaskLists(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Lists []string `json:"lists"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if len(req.Lists) == 0 {
		invalidInput(w, "invalid: lists")
		return
	}
	pluginID := chi.URLParam(r, "pluginId")
	adopted, err := s.deps.Tasks.AdoptPluginLists(r.Context(), pluginID, req.Lists)
	if err != nil {
		s.taskError(w, r, err)
		return
	}
	out := make([]taskListView, 0, len(adopted))
	ids := make([]string, 0, len(adopted))
	for _, l := range adopted {
		s.recordAdmin(r, "task_list.adopt", "task_list", l.ID, "", map[string]any{"plugin_id": pluginID, "external_id": l.ExternalID})
		out = append(out, s.newTaskListView(l, tasks.LevelEdit, tasks.ListCount{}))
		ids = append(ids, l.ID)
	}
	s.announceTasks(ids, nil)
	writeJSON(w, http.StatusCreated, map[string]any{"lists": out})
}

// adminSyncTaskList reconciles a plugin list with its plugin now.
func (s *server) adminSyncTaskList(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	l, err := s.deps.Tasks.GetList(r.Context(), id)
	if err != nil {
		s.taskError(w, r, err)
		return
	}
	if !l.IsPlugin() {
		invalidInput(w, "invalid: list is not a plugin list")
		return
	}
	if err := s.deps.Tasks.SyncList(r.Context(), id); err != nil {
		s.taskError(w, r, err)
		return
	}
	l, _ = s.deps.Tasks.GetList(r.Context(), id)
	writeJSON(w, http.StatusOK, s.newTaskListView(l, tasks.LevelEdit, tasks.ListCount{}))
}
