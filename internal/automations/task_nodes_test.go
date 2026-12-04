package automations

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"smarthome/internal/policy"
)

// fakeTasks is a TaskChecker: levels per list and user, the list of each
// task.
type fakeTasks struct {
	levels map[string]map[string]string // list -> user -> level
	tasks  map[string]string            // task -> list
}

var taskRank = map[string]int{"view": 1, "complete": 2, "edit": 3}

func (f *fakeTasks) TaskListAllows(_ context.Context, userID, listID, level string) (bool, bool, error) {
	users, ok := f.levels[listID]
	if !ok {
		return false, false, nil
	}
	return true, taskRank[users[userID]] >= taskRank[level], nil
}

func (f *fakeTasks) TaskListOf(_ context.Context, taskID string) (string, bool, error) {
	l, ok := f.tasks[taskID]
	return l, ok, nil
}

// taskRefs is the fake RefChecker with task lists: u1 has view on "bad"
// and edit on "kueche", nothing on "keller"; task "t1" lies on "bad", "t2"
// on "kueche", "t3" on "keller".
type taskRefs struct {
	*fakeRefs
	*fakeTasks
}

func newTaskRefs() taskRefs {
	return taskRefs{newRefs(), &fakeTasks{
		levels: map[string]map[string]string{"bad": {"u1": "view"}, "kueche": {"u1": "edit"}, "keller": {}},
		tasks:  map[string]string{"t1": "bad", "t2": "kueche", "t3": "keller"},
	}}
}

// userTaskRefs adds a UserChecker: "benutzer" is a user, "anna" still a
// (legacy) person.
type userTaskRefs struct{ taskRefs }

func (userTaskRefs) UserExists(_ context.Context, id string) (bool, error) {
	return id == "benutzer", nil
}

// The person_id of a task node names a user; an id of a helper person (an
// automation saved earlier) stays valid, unknown ids do not.
func TestTaskNodesAcceptUsers(t *testing.T) {
	refs := userTaskRefs{newTaskRefs()}
	for _, id := range []string{"benutzer", "anna"} {
		def := eventDef(`{"type":"task_completed","person_id":"`+id+`"}`, "",
			`{"type":"task_create","list_id":"kueche","title":"x","person_id":"`+id+`"}`)
		if err := Validate(rule(def), refs); err != nil {
			t.Errorf("%s: %v", id, err)
		}
	}
	err := Validate(rule(eventDef(`{"type":"task_completed","person_id":"ghost"}`, "", okAction)), refs)
	var e *Error
	if !errors.As(err, &e) || e.Code != CodeUnknownRef || e.Path != "triggers[0].person_id" {
		t.Errorf("unknown id: %v", err)
	}
}

func TestTaskRefsValidation(t *testing.T) {
	refs := newTaskRefs()
	ok := []struct{ trigger, action string }{
		{`{"type":"task_due"}`, okAction},
		{`{"type":"task_due","list_id":"bad"}`, okAction},
		{`{"type":"task_due","task_id":"t1"}`, okAction},
		{`{"type":"task_completed","list_id":"bad","task_id":"t1","person_id":"anna"}`, okAction},
		{okTrigger, `{"type":"task_create","list_id":"kueche","title":"Müll rausbringen"}`},
		{okTrigger, `{"type":"task_create","list_id":"kueche","title":"Müll","notes":"blaue Tonne","due_in_days":0,"person_id":"anna"}`},
		{okTrigger, `{"type":"task_create","list_id":"kueche","title":"Müll","due_in_days":365}`},
	}
	for _, c := range ok {
		if err := Validate(rule(eventDef(c.trigger, "", c.action)), refs); err != nil {
			t.Errorf("%s / %s: %v", c.trigger, c.action, err)
		}
	}
	bad := []struct{ trigger, action, code, path string }{
		// Triggers: the owner needs view on the list (of the task).
		{`{"type":"task_due","list_id":"ghost"}`, okAction, CodeUnknownRef, "triggers[0].list_id"},
		{`{"type":"task_due","list_id":"keller"}`, okAction, CodeOwnerNoRight, "triggers[0].list_id"},
		{`{"type":"task_completed","task_id":"ghost"}`, okAction, CodeUnknownRef, "triggers[0].task_id"},
		{`{"type":"task_completed","list_id":"kueche","task_id":"t1"}`, okAction, CodeInvalidValue, "triggers[0].task_id"},
		{`{"type":"task_completed","person_id":"ghost"}`, okAction, CodeUnknownRef, "triggers[0].person_id"},
		// The action: edit on the list, a title, limits.
		{okTrigger, `{"type":"task_create","list_id":"bad","title":"x"}`, CodeOwnerNoRight, "actions[0].list_id"},
		{okTrigger, `{"type":"task_create","list_id":"keller","title":"x"}`, CodeOwnerNoRight, "actions[0].list_id"},
		{okTrigger, `{"type":"task_create","list_id":"ghost","title":"x"}`, CodeUnknownRef, "actions[0].list_id"},
		{okTrigger, `{"type":"task_create","title":"x"}`, CodeMissingField, "actions[0].list_id"},
		{okTrigger, `{"type":"task_create","list_id":"kueche","title":"  "}`, CodeMissingField, "actions[0].title"},
		{okTrigger, `{"type":"task_create","list_id":"kueche","title":"` + strings.Repeat("x", 201) + `"}`, CodeInvalidValue, "actions[0].title"},
		{okTrigger, `{"type":"task_create","list_id":"kueche","title":"x","notes":"` + strings.Repeat("x", 4001) + `"}`, CodeInvalidValue, "actions[0].notes"},
		{okTrigger, `{"type":"task_create","list_id":"kueche","title":"x","due_in_days":366}`, CodeInvalidValue, "actions[0].due_in_days"},
		{okTrigger, `{"type":"task_create","list_id":"kueche","title":"x","due_in_days":-1}`, CodeInvalidValue, "actions[0].due_in_days"},
		{okTrigger, `{"type":"task_create","list_id":"kueche","title":"x","person_id":"ghost"}`, CodeUnknownRef, "actions[0].person_id"},
		// A wait follows device events only.
		{okTrigger, `{"type":"wait","until":{"type":"task_due"},"timeout_seconds":60}`, CodeInvalidValue, "actions[0].until"},
	}
	for _, c := range bad {
		err := Validate(rule(eventDef(c.trigger, "", c.action)), refs)
		var e *Error
		if !errors.As(err, &e) || e.Code != c.code || e.Path != c.path {
			t.Errorf("%s / %s: error %v, want %s at %s", c.trigger, c.action, err, c.code, c.path)
		}
	}
	// Without a TaskChecker every task list is unknown (fail closed).
	wantCode(t, Validate(rule(eventDef(`{"type":"task_due","list_id":"bad"}`, "", okAction)), newRefs()), CodeUnknownRef)
	wantCode(t, Validate(rule(eventDef(okTrigger, "", `{"type":"task_create","list_id":"kueche","title":"x"}`)), newRefs()), CodeUnknownRef)
	// Another owner without entries has no right.
	a := rule(eventDef(`{"type":"task_due","list_id":"bad"}`, "", okAction))
	a.OwnerUserID = "u2"
	wantCode(t, Validate(a, refs), CodeOwnerNoRight)
	// A task on a list the owner cannot view is unknown; the error does not
	// name its list (with or without a list filter).
	for _, trig := range []string{`{"type":"task_completed","task_id":"t3"}`, `{"type":"task_completed","list_id":"kueche","task_id":"t3"}`} {
		err := Validate(rule(eventDef(trig, "", okAction)), refs)
		var e *Error
		if !errors.As(err, &e) || e.Code != CodeUnknownRef || e.Path != "triggers[0].task_id" || strings.Contains(err.Error(), "keller") {
			t.Errorf("%s: %v", trig, err)
		}
	}
}

// fakeTaskActions records the task_create calls; err is the answer.
type fakeTaskActions struct {
	mu    sync.Mutex
	err   error
	calls []taskCall
}

type taskCall struct {
	owner policy.Actor
	t     NewTask
	dry   bool
}

func (f *fakeTaskActions) CreateTask(_ context.Context, owner policy.Actor, t NewTask, dry bool) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, taskCall{owner, t, dry})
	if f.err != nil {
		return "", f.err
	}
	return "new-task", nil
}

func (f *fakeTaskActions) take() []taskCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := f.calls
	f.calls = nil
	return out
}

// fakeTaskSource arms task triggers and fires them on demand.
type fakeTaskSource struct {
	mu    sync.Mutex
	fires map[string]func(TriggerInfo) // rule ID -> fire
}

func (s *fakeTaskSource) Arm(a Automation, _ int, n Node, fire func(TriggerInfo)) (func(), bool) {
	if !strings.HasPrefix(n.Type, "task_") {
		return nil, false
	}
	s.mu.Lock()
	s.fires[a.ID] = fire
	s.mu.Unlock()
	return func() {}, true
}

func (s *fakeTaskSource) fire(t *testing.T, id string, info TriggerInfo) {
	t.Helper()
	s.mu.Lock()
	f := s.fires[id]
	s.mu.Unlock()
	if f == nil {
		t.Fatalf("rule %s is not armed", id)
	}
	f(info)
}

// TestTaskCreateActionNeedsEdit runs task_create through the engine: a
// task trigger of a TriggerSource starts the rule, the action creates the
// task as the owner, a missing edit right refuses the run and ends it.
func TestTaskCreateActionNeedsEdit(t *testing.T) {
	f := newEngineFixture(t)
	ctx := context.Background()
	lists := &fakeTasks{levels: map[string]map[string]string{"kueche": {f.owner.UserID: "edit"}}}
	svc := New(f.db, NewRegistryRefs(f.reg, f.help, f.ident, lists, nil))
	src := &fakeTaskSource{fires: map[string]func(TriggerInfo){}}
	acts := &fakeTaskActions{}
	eng := NewEngine(EngineDeps{Store: svc, Devices: f.reg, Bus: f.bus, Helpers: f.help, Users: policy.NewIdentityLookup(f.ident),
		Notifier: f.notes, Clock: f.clock, Location: time.UTC, TriggerSources: []TriggerSource{src}, Tasks: acts})
	if err := eng.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(eng.Close)

	def := eventDef(`{"type":"task_completed","list_id":"kueche"}`, "",
		`{"type":"task_create","list_id":"kueche","title":"  Spülmaschine ausräumen ","notes":"n","due_in_days":2},`+
			`{"type":"notify","title":"angelegt","recipients":{"admins":true}}`)
	a, err := svc.Create(ctx, NewRule{Name: "Regel", Kind: KindEvent, Enabled: true, OwnerUserID: f.owner.UserID,
		RunMode: RunQueued, Definition: json.RawMessage(def)})
	if err != nil {
		t.Fatal(err)
	}
	if err := eng.Reload(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	detail := map[string]any{"list_id": "kueche", "task_id": "t9", "title": "Abwasch", "due_date": "2026-11-21",
		"person_id": "", "done_by": f.owner.UserID}
	src.fire(t, a.ID, TriggerInfo{Type: "task_completed", Detail: detail})
	tr := f.waitTraces(t, a.ID, 1)[0]
	if tr.Result != ResultOK {
		t.Fatalf("result %s (%s), want ok", tr.Result, tr.Error)
	}
	var trig TriggerInfo
	if err := json.Unmarshal(tr.Trigger, &trig); err != nil || trig.Detail["task_id"] != "t9" || trig.Detail["done_by"] != f.owner.UserID {
		t.Fatalf("trigger %s (%v), want the task detail", tr.Trigger, err)
	}
	calls := acts.take()
	if len(calls) != 1 || calls[0].dry || calls[0].owner.UserID != f.owner.UserID || calls[0].t.ListID != "kueche" ||
		calls[0].t.Title != "Spülmaschine ausräumen" || calls[0].t.Notes != "n" || calls[0].t.DueInDays == nil || *calls[0].t.DueInDays != 2 {
		t.Fatalf("calls %+v", calls)
	}
	if f.notes.count() != 1 {
		t.Fatalf("%d notifications, want 1", f.notes.count())
	}

	// The owner lost edit since the rule was saved: the run is refused and
	// ends before the notification.
	acts.mu.Lock()
	acts.err = ErrTaskNoRight
	acts.mu.Unlock()
	src.fire(t, a.ID, TriggerInfo{Type: "task_completed", Detail: detail})
	tr = f.waitTraces(t, a.ID, 2)[1]
	if s := stepAt(t, tr, "actions[0]"); tr.Result != ResultRefused || s.Result != StepRefused || s.Reason != ReasonNoRight ||
		!strings.Contains(tr.Error, "edit") {
		t.Fatalf("trace %s / %s (%s), step %+v", tr.Result, tr.Error, tr.Steps, s)
	}
	if f.notes.count() != 1 {
		t.Fatalf("%d notifications, want still 1", f.notes.count())
	}
	acts.take()

	// A deleted list fails the run.
	acts.mu.Lock()
	acts.err = ErrTaskListMissing
	acts.mu.Unlock()
	src.fire(t, a.ID, TriggerInfo{Type: "task_completed", Detail: detail})
	tr = f.waitTraces(t, a.ID, 3)[2]
	if s := stepAt(t, tr, "actions[0]"); tr.Result != ResultError || s.Reason != ReasonMissing {
		t.Fatalf("trace %s / %s, step %+v", tr.Result, tr.Error, s)
	}
	acts.take()

	// A dry run only asks whether the owner may.
	acts.mu.Lock()
	acts.err = nil
	acts.mu.Unlock()
	dry, err := eng.DryRun(ctx, a.ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	if s := stepAt(t, dry, "actions[0]"); s.Result != StepWouldRun {
		t.Fatalf("dry step %+v", s)
	}
	if calls := acts.take(); len(calls) != 1 || !calls[0].dry {
		t.Fatalf("dry calls %+v", calls)
	}

	// Without TaskActions the action is unsupported.
	plain := NewEngine(EngineDeps{Store: svc, Devices: f.reg, Bus: f.bus, Helpers: f.help, Users: policy.NewIdentityLookup(f.ident),
		Clock: f.clock, Location: time.UTC})
	dry, err = plain.DryRun(ctx, a.ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	if s := stepAt(t, dry, "actions[0]"); s.Result != StepError || s.Reason != ReasonUnsupported {
		t.Fatalf("step without TaskActions %+v", s)
	}
}
