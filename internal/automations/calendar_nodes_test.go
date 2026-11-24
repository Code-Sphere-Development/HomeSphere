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

// fakeCalendars is a CalendarChecker: the users with view per calendar.
type fakeCalendars map[string]map[string]bool // calendar -> user -> view

func (f fakeCalendars) CalendarAllows(_ context.Context, userID, calendarID string) (bool, bool, error) {
	users, ok := f[calendarID]
	if !ok {
		return false, false, nil
	}
	return true, users[userID], nil
}

// calendarRefs is the fake RefChecker with calendars: u1 can view "fam",
// not "chef".
type calendarRefs struct {
	*fakeRefs
	fakeCalendars
}

func TestValidateCalendarRefs(t *testing.T) {
	refs := calendarRefs{newRefs(), fakeCalendars{"fam": {"u1": true}, "chef": {}}}
	ok := []struct{ trigger, condition string }{
		{`{"type":"calendar_event","edge":"start"}`, ""},
		{`{"type":"calendar_event","edge":"end","offset_min":-1440,"calendar_ids":["fam"],"match":"Urlaub"}`, ""},
		{`{"type":"calendar_event","edge":"start","offset_min":1440}`, ""},
		{okTrigger, `{"type":"calendar_active"}`},
		{okTrigger, `{"type":"calendar_active","calendar_ids":["fam"],"match":"Urlaub"}`},
		{okTrigger, `{"type":"not","items":[{"type":"calendar_active","calendar_ids":["fam"]}]}`},
	}
	for _, c := range ok {
		if err := Validate(rule(eventDef(c.trigger, c.condition, okAction)), refs); err != nil {
			t.Errorf("%s / %s: %v", c.trigger, c.condition, err)
		}
	}
	bad := []struct{ trigger, condition, code, path string }{
		{`{"type":"calendar_event"}`, "", CodeInvalidValue, "triggers[0].edge"},
		{`{"type":"calendar_event","edge":"middle"}`, "", CodeInvalidValue, "triggers[0].edge"},
		{`{"type":"calendar_event","edge":"start","offset_min":1441}`, "", CodeInvalidValue, "triggers[0].offset_min"},
		{`{"type":"calendar_event","edge":"start","offset_min":-1441}`, "", CodeInvalidValue, "triggers[0].offset_min"},
		{`{"type":"calendar_event","edge":"start","calendar_ids":["fam","ghost"]}`, "", CodeUnknownRef, "triggers[0].calendar_ids[1]"},
		{`{"type":"calendar_event","edge":"start","calendar_ids":["chef"]}`, "", CodeOwnerNoRight, "triggers[0].calendar_ids[0]"},
		{`{"type":"calendar_event","edge":"start","calendar_ids":[""]}`, "", CodeInvalidValue, "triggers[0].calendar_ids[0]"},
		{`{"type":"calendar_event","edge":"start","match":"` + strings.Repeat("x", 201) + `"}`, "", CodeInvalidValue, "triggers[0].match"},
		{okTrigger, `{"type":"calendar_active","calendar_ids":["ghost"]}`, CodeUnknownRef, "conditions[0].calendar_ids[0]"},
		{okTrigger, `{"type":"calendar_active","calendar_ids":["chef"]}`, CodeOwnerNoRight, "conditions[0].calendar_ids[0]"},
	}
	for _, c := range bad {
		err := Validate(rule(eventDef(c.trigger, c.condition, okAction)), refs)
		var e *Error
		if !errors.As(err, &e) || e.Code != c.code || e.Path != c.path {
			t.Errorf("%s / %s: error %v, want %s at %s", c.trigger, c.condition, err, c.code, c.path)
		}
	}
	// A wait cannot await a calendar trigger.
	wantCode(t, Validate(rule(eventDef(okTrigger, "",
		`{"type":"wait","until":{"type":"calendar_event","edge":"start"},"timeout_seconds":60}`)), refs), CodeInvalidValue)
	// Without a CalendarChecker every calendar is unknown (fail closed).
	wantCode(t, Validate(rule(eventDef(`{"type":"calendar_event","edge":"start","calendar_ids":["fam"]}`, "", okAction)), newRefs()),
		CodeUnknownRef)
	// Another owner without view has no right.
	a := rule(eventDef(`{"type":"calendar_event","edge":"start","calendar_ids":["fam"]}`, "", okAction))
	a.OwnerUserID = "u2"
	wantCode(t, Validate(a, refs), CodeOwnerNoRight)
}

// fakeCalendarConds answers calendar_active with ok/err and records calls.
type fakeCalendarConds struct {
	mu    sync.Mutex
	ok    bool
	err   error
	calls []calendarCall
}

type calendarCall struct {
	owner  string
	calIDs []string
	match  string
}

func (f *fakeCalendarConds) CalendarActive(_ context.Context, owner policy.Actor, calIDs []string, match string, _ time.Time) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, calendarCall{owner.UserID, calIDs, match})
	return f.ok, f.err
}

// TestCalendarActiveConditionEngine decides calendar_active through the
// engine: the answer of CalendarConditions, its errors as undetermined
// with a reason, and unsupported without the dependency.
func TestCalendarActiveConditionEngine(t *testing.T) {
	f := newEngineFixture(t)
	ctx := context.Background()
	def := eventDef(`{"type":"calendar_event","edge":"start"}`, `{"type":"calendar_active","match":"Urlaub"}`,
		`{"type":"notify","title":"x","recipients":{"admins":true}}`)
	a, err := f.svc.Create(ctx, NewRule{Name: "Regel", Kind: KindEvent, Enabled: true, OwnerUserID: f.owner.UserID,
		RunMode: RunQueued, Definition: json.RawMessage(def)})
	if err != nil {
		t.Fatal(err)
	}
	conds := &fakeCalendarConds{}
	eng := NewEngine(EngineDeps{Store: f.svc, Devices: f.reg, Bus: f.bus, Helpers: f.help, Users: policy.NewIdentityLookup(f.ident),
		Notifier: f.notes, Clock: f.clock, Location: time.UTC, Calendar: conds})
	for _, c := range []struct {
		ok     bool
		err    error
		result string
		reason string
	}{
		{true, nil, CondTrue, ""},
		{false, nil, CondFalse, ""},
		{false, ErrCalendarNoRight, CondUndetermined, ReasonNoRight},
		{false, ErrCalendarMissing, CondUndetermined, ReasonMissing},
		{false, errors.New("boom"), CondUndetermined, ReasonError},
	} {
		conds.mu.Lock()
		conds.ok, conds.err = c.ok, c.err
		conds.mu.Unlock()
		dry, err := eng.DryRun(ctx, a.ID, nil)
		if err != nil {
			t.Fatal(err)
		}
		if s := stepAt(t, dry, "conditions[0]"); s.Result != c.result || s.Reason != c.reason {
			t.Errorf("%v %v: step %+v, want %s/%s", c.ok, c.err, s, c.result, c.reason)
		}
	}
	conds.mu.Lock()
	call := conds.calls[0]
	conds.mu.Unlock()
	if call.owner != f.owner.UserID || call.match != "Urlaub" || len(call.calIDs) != 0 {
		t.Fatalf("call %+v", call)
	}
	plain := NewEngine(EngineDeps{Store: f.svc, Devices: f.reg, Bus: f.bus, Helpers: f.help, Users: policy.NewIdentityLookup(f.ident),
		Clock: f.clock, Location: time.UTC})
	dry, err := plain.DryRun(ctx, a.ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	if s := stepAt(t, dry, "conditions[0]"); s.Result != CondUndetermined || s.Reason != ReasonUnsupported {
		t.Fatalf("step without CalendarConditions %+v", s)
	}
}
