package automations

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"smarthome/internal/store"
)

type fakeRefs struct {
	caps    map[string]CapInfo
	devices map[string]bool
	modes   map[string]bool
	persons map[string]bool
	// nonAdmins are owners that are no administrators (all others are).
	nonAdmins map[string]bool
}

func (f *fakeRefs) OwnerIsAdmin(_ context.Context, id string) (bool, error) {
	return !f.nonAdmins[id], nil
}

func newRefs() *fakeRefs {
	return &fakeRefs{
		caps:    map[string]CapInfo{"lamp": {}, "button": {}, "lock": {SecurityRelevant: true}, "safe": {SecurityRelevant: true, RequirePIN: true}},
		devices: map[string]bool{"dev1": true, "dev2": true},
		modes:   map[string]bool{"night": true},
		persons: map[string]bool{"anna": true},
	}
}

func (f *fakeRefs) Capability(_ context.Context, id string) (CapInfo, bool, error) {
	c, ok := f.caps[id]
	return c, ok, nil
}
func (f *fakeRefs) DeviceExists(_ context.Context, id string) (bool, error) {
	return f.devices[id], nil
}
func (f *fakeRefs) ModeExists(_ context.Context, id string) (bool, error) { return f.modes[id], nil }
func (f *fakeRefs) PersonExists(_ context.Context, id string) (bool, error) {
	return f.persons[id], nil
}

func rule(def string) Automation {
	return Automation{Name: "Test", Kind: KindEvent, OwnerUserID: "u1", RunMode: RunQueued, QueueLimit: 10,
		Override: DefaultOverride(), Origin: OriginManual, Definition: json.RawMessage(def)}
}

func eventDef(trigger, condition, action string) string {
	return fmt.Sprintf(`{"version":1,"triggers":[%s],"conditions":[%s],"actions":[%s]}`, trigger, condition, action)
}

const (
	okTrigger = `{"type":"event","capability_id":"button","events":["pressed"]}`
	okAction  = `{"type":"command","capability_id":"lamp","name":"turn_on"}`
)

func wantCode(t *testing.T, err error, code string) {
	t.Helper()
	var e *Error
	if !errors.As(err, &e) || e.Code != code {
		t.Fatalf("error = %v, want code %s", err, code)
	}
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("%v does not match ErrInvalid", err)
	}
}

func TestValidateAcceptsAllTypes(t *testing.T) {
	triggers := []string{
		`{"type":"state","capability_id":"lamp","from":"off","to":"on","for_seconds":5}`,
		`{"type":"state","capability_id":"lamp","key":"brightness","op":"gt","value":50}`,
		okTrigger,
		`{"type":"time","at":"07:30","weekdays":["mon","fri"]}`,
		`{"type":"sun","event":"sunset","offset_minutes":-30}`,
		`{"type":"interval","minutes":15}`,
		`{"type":"mode","mode_id":"night","to":true}`,
		`{"type":"presence","person_id":"anyone","to":"absent"}`,
		`{"type":"health","kind":"plugin_down","plugin_id":"hue","device_id":"dev1","capability_id":"lamp"}`,
		`{"type":"availability","capability_id":"lamp","to":"unavailable"}`,
	}
	conds := []string{
		`{"type":"state","capability_id":"lamp","to":"on","on_undetermined":true}`,
		`{"type":"mode","mode_id":"night"}`,
		`{"type":"presence","person_id":"anna","to":"present"}`,
		`{"type":"time_window","from":"22:00","to":"06:00"}`,
		`{"type":"weekday","weekdays":["sat","sun"]}`,
		`{"type":"sun","event":"sunrise","when":"after"}`,
		`{"type":"script","source":"return true"}`,
		`{"type":"and","items":[{"type":"or","items":[{"type":"not","items":[{"type":"mode","mode_id":"night"}]}]}]}`,
	}
	actions := []string{
		okAction,
		`{"type":"set_mode","mode_id":"night","value":true}`,
		`{"type":"notify","level":"info","text":"x"}`,
		`{"type":"delay","seconds":10}`,
		`{"type":"wait","until":{"type":"event","capability_id":"button","events":["pressed"]},"timeout_seconds":60}`,
		`{"type":"wait","until":{"type":"mode","mode_id":"night"}}`,
		`{"type":"if","condition":{"type":"mode","mode_id":"night"},"then":[` + okAction + `],"else":[{"type":"stop"}]}`,
		`{"type":"choose","options":[{"condition":{"type":"mode","mode_id":"night"},"actions":[` + okAction + `]}],"default":[{"type":"stop"}]}`,
		`{"type":"script","source":"log('x')"}`,
		`{"type":"stop"}`,
	}
	a := rule(eventDef(strings.Join(triggers, ","), strings.Join(conds, ","), strings.Join(actions, ",")))
	if err := Validate(a, newRefs()); err != nil {
		t.Fatal(err)
	}
}

func TestValidateStateRule(t *testing.T) {
	a := rule(`{"version":1,"condition":{"type":"mode","mode_id":"night"},"target":{"capability_id":"lamp","name":"turn_off"},"else_target":null,"delay_seconds":60}`)
	a.Kind = KindState
	if err := Validate(a, newRefs()); err != nil {
		t.Fatal(err)
	}
	a.Definition = json.RawMessage(`{"version":1,"condition":{"type":"mode","mode_id":"night"},"target":{"capability_id":"ghost","name":"x"}}`)
	wantCode(t, Validate(a, newRefs()), CodeUnknownRef)
	a.Definition = json.RawMessage(`{"version":1,"condition":{"type":"mode","mode_id":"night"}}`)
	wantCode(t, Validate(a, newRefs()), CodeMissingField)
	a.Definition = json.RawMessage(`{"version":1,"condition":{"type":"mode","mode_id":"night"},"target":{"capability_id":"lamp","name":"x"},"delay_seconds":-1}`)
	wantCode(t, Validate(a, newRefs()), CodeInvalidValue)
}

func TestValidateCodes(t *testing.T) {
	cases := []struct {
		name, code string
		def        string
	}{
		{"unknown trigger type", CodeUnknownType, eventDef(`{"type":"telepathy"}`, ``, okAction)},
		{"unknown condition type", CodeUnknownType, eventDef(okTrigger, `{"type":"state_of_mind"}`, okAction)},
		{"unknown action type", CodeUnknownType, eventDef(okTrigger, ``, `{"type":"explode"}`)},
		{"condition type as trigger", CodeUnknownType, eventDef(`{"type":"weekday","weekdays":["mon"]}`, ``, okAction)},
		{"no triggers", CodeMissingField, `{"version":1,"triggers":[],"actions":[` + okAction + `]}`},
		{"no actions", CodeMissingField, eventDef(okTrigger, ``, ``)},
		{"event without events", CodeMissingField, eventDef(`{"type":"event","capability_id":"button"}`, ``, okAction)},
		{"state without capability", CodeMissingField, eventDef(`{"type":"state"}`, ``, okAction)},
		{"command without name", CodeMissingField, eventDef(okTrigger, ``, `{"type":"command","capability_id":"lamp"}`)},
		{"unknown capability", CodeUnknownRef, eventDef(`{"type":"event","capability_id":"ghost","events":["x"]}`, ``, okAction)},
		{"unknown mode", CodeUnknownRef, eventDef(okTrigger, `{"type":"mode","mode_id":"ghost"}`, okAction)},
		{"unknown person", CodeUnknownRef, eventDef(`{"type":"presence","person_id":"ghost","to":"present"}`, ``, okAction)},
		{"unknown device", CodeUnknownRef, eventDef(`{"type":"health","kind":"k","device_id":"ghost"}`, ``, okAction)},
		{"unknown set_mode mode", CodeUnknownRef, eventDef(okTrigger, ``, `{"type":"set_mode","mode_id":"ghost","value":true}`)},
		{"bad time", CodeInvalidValue, eventDef(`{"type":"time","at":"25:00"}`, ``, okAction)},
		{"bad weekday", CodeInvalidValue, eventDef(`{"type":"time","at":"07:00","weekdays":["monday"]}`, ``, okAction)},
		{"bad op", CodeInvalidValue, eventDef(`{"type":"state","capability_id":"lamp","key":"b","op":"approx","value":1}`, ``, okAction)},
		{"bad sun event", CodeInvalidValue, eventDef(`{"type":"sun","event":"noon"}`, ``, okAction)},
		{"bad interval", CodeInvalidValue, eventDef(`{"type":"interval","minutes":0}`, ``, okAction)},
		{"bad presence to", CodeInvalidValue, eventDef(`{"type":"presence","person_id":"anna","to":"home"}`, ``, okAction)},
		{"zero delay", CodeInvalidValue, eventDef(okTrigger, ``, `{"type":"delay","seconds":0}`)},
		{"not with two items", CodeInvalidValue, eventDef(okTrigger, `{"type":"not","items":[{"type":"mode","mode_id":"night"},{"type":"mode","mode_id":"night"}]}`, okAction)},
		{"wrong version", CodeInvalidValue, `{"version":2,"triggers":[` + okTrigger + `],"actions":[` + okAction + `]}`},
		{"args not an object", CodeInvalidValue, eventDef(okTrigger, ``, `{"type":"command","capability_id":"lamp","name":"x","args":[1]}`)},
		{"security without allow", CodeSecurityNotAllow, eventDef(okTrigger, ``, `{"type":"command","capability_id":"lock","name":"unlock"}`)},
		{"pin protected", CodePinProtected, eventDef(okTrigger, ``, `{"type":"command","capability_id":"safe","name":"open"}`)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			wantCode(t, Validate(rule(c.def), newRefs()), c.code)
		})
	}
}

func TestValidateSecurityAllowed(t *testing.T) {
	a := rule(eventDef(okTrigger, ``, `{"type":"command","capability_id":"lock","name":"unlock"}`))
	a.AllowSecurity = true
	if err := Validate(a, newRefs()); err != nil {
		t.Fatalf("allow_security rule: %v", err)
	}
	// PIN-protected capabilities are refused even with allow_security.
	a.Definition = json.RawMessage(eventDef(okTrigger, ``, `{"type":"command","capability_id":"safe","name":"open"}`))
	wantCode(t, Validate(a, newRefs()), CodePinProtected)
}

func TestValidateFieldsAndOverride(t *testing.T) {
	good := rule(eventDef(okTrigger, ``, okAction))
	mut := func(f func(*Automation)) error { a := good; f(&a); return Validate(a, newRefs()) }
	wantCode(t, mut(func(a *Automation) { a.Name = "  " }), CodeMissingField)
	wantCode(t, mut(func(a *Automation) { a.OwnerUserID = "" }), CodeMissingField)
	wantCode(t, mut(func(a *Automation) { a.Kind = "other" }), CodeInvalidValue)
	wantCode(t, mut(func(a *Automation) { a.RunMode = "never" }), CodeInvalidValue)
	wantCode(t, mut(func(a *Automation) { a.QueueLimit = 0 }), CodeInvalidValue)
	wantCode(t, mut(func(a *Automation) { a.Definition = nil }), CodeMissingField)
	wantCode(t, mut(func(a *Automation) { a.Definition = json.RawMessage(`[]`) }), CodeInvalidValue)
	wantCode(t, mut(func(a *Automation) { a.Override = Override{Kind: "minutes", Value: 0} }), CodeInvalidValue)
	wantCode(t, mut(func(a *Automation) { a.Override = Override{Kind: "until_time", Value: "9pm"} }), CodeInvalidValue)
	wantCode(t, mut(func(a *Automation) { a.Override = Override{Kind: "until_mode", Value: "ghost"} }), CodeUnknownRef)
	wantCode(t, mut(func(a *Automation) { a.Override = Override{Kind: "forever"} }), CodeInvalidValue)
	for _, o := range []Override{{Kind: "never"}, {Kind: "until_mode", Value: "night"}, {Kind: "until_time", Value: "22:00"}, {Kind: "minutes", Value: 30}} {
		if err := mut(func(a *Automation) { a.Override = o }); err != nil {
			t.Errorf("override %v: %v", o, err)
		}
	}
}

func TestValidateLimits(t *testing.T) {
	// Nesting: ten levels pass, eleven fail.
	nest := func(depth int) string {
		s := `{"type":"stop"}`
		for i := 1; i < depth; i++ {
			s = `{"type":"if","condition":{"type":"mode","mode_id":"night"},"then":[` + s + `]}`
		}
		return s
	}
	// The condition of an if is one level below the if, the nested action too.
	if err := Validate(rule(eventDef(okTrigger, ``, nest(10))), newRefs()); err != nil {
		t.Fatalf("depth 10: %v", err)
	}
	wantCode(t, Validate(rule(eventDef(okTrigger, ``, nest(11))), newRefs()), CodeTooDeep)

	many := make([]string, 0, 101)
	for i := 0; i < 100; i++ {
		many = append(many, `{"type":"stop"}`)
	}
	// 1 trigger + 100 actions = 101 nodes.
	wantCode(t, Validate(rule(eventDef(okTrigger, ``, strings.Join(many, ","))), newRefs()), CodeTooMany)
	if err := Validate(rule(eventDef(okTrigger, ``, strings.Join(many[:99], ","))), newRefs()); err != nil {
		t.Fatalf("100 nodes: %v", err)
	}
}

// Fixture.

type fixture struct {
	t    *testing.T
	svc  *Service
	refs *fakeRefs
	db   *store.DB
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "a.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := store.Migrate(db); err != nil {
		t.Fatal(err)
	}
	refs := newRefs()
	return &fixture{t: t, svc: New(db, refs), refs: refs, db: db}
}

func (f *fixture) create(name, def string) Automation {
	f.t.Helper()
	a, err := f.svc.Create(context.Background(), NewRule{Name: name, Kind: KindEvent, OwnerUserID: "u1", Definition: json.RawMessage(def)})
	if err != nil {
		f.t.Fatal(err)
	}
	return a
}

func TestCreateDefaultsAndGet(t *testing.T) {
	f := newFixture(t)
	a := f.create("Flur", eventDef(okTrigger, ``, okAction))
	if a.RunMode != RunQueued || a.QueueLimit != 10 || a.Enabled || a.Revision != 1 || a.Origin != OriginManual ||
		a.Override.Kind != OverrideMinutes {
		t.Fatalf("defaults: %+v", a)
	}
	if v, _ := a.Override.Value.(float64); v != 60 {
		t.Fatalf("override value: %#v", a.Override.Value)
	}
	got, err := f.svc.Get(context.Background(), a.ID)
	if err != nil || got.Name != "Flur" || got.OwnerUserID != "u1" || got.CreatedAt.IsZero() {
		t.Fatalf("get: %+v %v", got, err)
	}
	if _, err := f.svc.Get(context.Background(), "nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing: %v", err)
	}
	_, err = f.svc.Create(context.Background(), NewRule{Name: "X", Kind: KindEvent, OwnerUserID: "u1",
		Definition: json.RawMessage(eventDef(`{"type":"nope"}`, ``, okAction))})
	wantCode(t, err, CodeUnknownType)
}

func TestListSortedByName(t *testing.T) {
	f := newFixture(t)
	def := eventDef(okTrigger, ``, okAction)
	f.create("zebra", def)
	f.create("Alpha", def)
	f.create("beta", def)
	f.create("beta", def) // names need not be unique; ID breaks the tie
	list, err := f.svc.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, a := range list {
		names = append(names, a.Name)
	}
	if strings.Join(names, ",") != "Alpha,beta,beta,zebra" {
		t.Fatalf("order: %v", names)
	}
	if list[1].ID >= list[2].ID {
		t.Fatalf("tie-break by ID: %s %s", list[1].ID, list[2].ID)
	}
}

func TestUpdateRevisionConflict(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	a := f.create("Flur", eventDef(okTrigger, ``, okAction))
	name := "Neu"
	b, err := f.svc.Update(ctx, a.ID, 1, Patch{Name: &name})
	if err != nil || b.Revision != 2 || b.Name != "Neu" {
		t.Fatalf("update: %+v %v", b, err)
	}
	if _, err := f.svc.Update(ctx, a.ID, 1, Patch{Name: &name}); !errors.Is(err, ErrRevisionConflict) {
		t.Fatalf("stale: %v", err)
	}
	if _, err := f.svc.Update(ctx, "nope", 1, Patch{Name: &name}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing: %v", err)
	}
	// An invalid change is refused and leaves the rule as it was.
	bad := json.RawMessage(eventDef(`{"type":"x"}`, ``, okAction))
	if _, err := f.svc.Update(ctx, a.ID, 2, Patch{Definition: bad}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid update: %v", err)
	}
	if got, _ := f.svc.Get(ctx, a.ID); got.Revision != 2 {
		t.Fatalf("revision after refusal: %d", got.Revision)
	}
	// Enabling does not move the revision.
	c, err := f.svc.SetEnabled(ctx, a.ID, true)
	if err != nil || !c.Enabled || c.Revision != 2 {
		t.Fatalf("enable: %+v %v", c, err)
	}
	if _, err := f.svc.SetEnabled(ctx, "nope", true); !errors.Is(err, ErrNotFound) {
		t.Fatalf("enable missing: %v", err)
	}
}

func TestDeleteRemovesTraces(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	a := f.create("Flur", eventDef(okTrigger, ``, okAction))
	if _, err := f.svc.RecordTrace(ctx, Trace{AutomationID: a.ID, StartedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.Delete(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := f.db.QueryRow(`SELECT COUNT(*) FROM automation_traces`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("traces left: %d %v", n, err)
	}
	if err := f.svc.Delete(ctx, a.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete again: %v", err)
	}
	if _, err := f.svc.RecordTrace(ctx, Trace{AutomationID: a.ID, StartedAt: time.Now()}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("trace for missing rule: %v", err)
	}
}

func TestTracesNewestFirstPaged(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	a := f.create("Flur", eventDef(okTrigger, ``, okAction))
	base := time.Date(2026, 11, 21, 10, 0, 0, 0, time.UTC)
	for i := 0; i < 5; i++ {
		fin := base.Add(time.Duration(i)*time.Minute + time.Second)
		if _, err := f.svc.RecordTrace(ctx, Trace{ID: fmt.Sprintf("t%d", i), AutomationID: a.ID,
			StartedAt: base.Add(time.Duration(i) * time.Minute), FinishedAt: &fin, Result: "ok"}); err != nil {
			t.Fatal(err)
		}
	}
	var got []string
	cursor := ""
	for page := 0; page < 5; page++ {
		list, next, err := f.svc.Traces(ctx, a.ID, 2, cursor)
		if err != nil {
			t.Fatal(err)
		}
		for _, tr := range list {
			got = append(got, tr.ID)
		}
		if next == "" {
			break
		}
		cursor = next
	}
	if strings.Join(got, ",") != "t4,t3,t2,t1,t0" {
		t.Fatalf("order: %v", got)
	}
	if _, _, err := f.svc.Traces(ctx, a.ID, 2, "garbage"); !errors.Is(err, ErrInvalidCursor) {
		t.Fatalf("cursor: %v", err)
	}
	if _, _, err := f.svc.Traces(ctx, "nope", 2, ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing rule: %v", err)
	}
	list, next, err := f.svc.Traces(ctx, a.ID, 0, "")
	if err != nil || len(list) != 5 || next != "" || list[0].FinishedAt == nil || string(list[0].Trigger) != "null" {
		t.Fatalf("defaults: %d %q %v", len(list), next, err)
	}
}

func TestMergeRewritesAutomationRefs(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	hit := f.create("Treffer", eventDef(`{"type":"health","kind":"offline","device_id":"dev1"}`, ``, okAction))
	miss := f.create("Daneben", eventDef(`{"type":"health","kind":"offline","device_id":"dev2"}`, ``, okAction))
	// Unknown fields and numbers survive the rewrite.
	rich := f.create("Reich", eventDef(`{"type":"health","kind":"offline","device_id":"dev1","future":{"n":12345678901234567890}}`, ``, okAction))
	if err := f.svc.HandleDeviceMerged(ctx, "dev1", "dev2"); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		id, dev string
		rev     int
	}{{hit.ID, "dev2", 2}, {miss.ID, "dev2", 1}, {rich.ID, "dev2", 2}} {
		a, _ := f.svc.Get(ctx, c.id)
		if !strings.Contains(string(a.Definition), `"device_id":"`+c.dev+`"`) || strings.Contains(string(a.Definition), "dev1") || a.Revision != c.rev {
			t.Errorf("%s: rev %d def %s", c.id, a.Revision, a.Definition)
		}
	}
	if a, _ := f.svc.Get(ctx, rich.ID); !strings.Contains(string(a.Definition), `12345678901234567890`) {
		t.Errorf("number mangled: %s", a.Definition)
	}
	// An unreadable definition is reported, the others still rewritten.
	if _, err := f.db.Exec(`UPDATE automations SET definition_json = 'not json dev2' WHERE id = ?`, miss.ID); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.HandleDeviceMerged(ctx, "dev2", "dev3"); err == nil || !strings.Contains(err.Error(), miss.ID) {
		t.Fatalf("unreadable not reported: %v", err)
	}
	if a, _ := f.svc.Get(ctx, hit.ID); !strings.Contains(string(a.Definition), `"device_id":"dev3"`) {
		t.Errorf("readable rule not rewritten: %s", a.Definition)
	}
}

func TestValidateContinueFlagsAndConditionWait(t *testing.T) {
	refs := newRefs()
	ok := []string{
		`{"type":"command","capability_id":"lamp","name":"turn_on","continue_on_error":true}`,
		`{"type":"set_mode","mode_id":"night","value":true,"continue_on_error":true}`,
		`{"type":"wait","until":{"type":"event","capability_id":"button","events":["pressed"]},"timeout_seconds":5,"continue_on_timeout":false}`,
		`{"type":"wait","until":{"type":"time_window","from":"22:00","to":"06:00"},"timeout_seconds":60}`,
		`{"type":"wait","until":{"type":"and","items":[{"type":"weekday","weekdays":["mon"]},{"type":"mode","mode_id":"night"}]}}`,
	}
	for _, act := range ok {
		if err := Validate(rule(eventDef(okTrigger, ``, act)), refs); err != nil {
			t.Errorf("%s: %v", act, err)
		}
	}
	bad := []string{
		`{"type":"delay","seconds":5,"continue_on_error":true}`,
		`{"type":"command","capability_id":"lamp","name":"turn_on","continue_on_timeout":true}`,
		`{"type":"wait","until":{"type":"time_window","from":"22:00","to":"06:00"}}`,
		`{"type":"wait","until":{"type":"not","items":[{"type":"weekday","weekdays":["mon"]}]}}`,
	}
	for _, act := range bad {
		wantCode(t, Validate(rule(eventDef(okTrigger, ``, act)), refs), CodeInvalidValue)
	}
}

// Health triggers on platform problems (and plugin filters) read
// administrator information: only for rules owned by an administrator;
// a checker that cannot tell fails closed.
func TestHealthTriggerPlatformKindsNeedAdminOwner(t *testing.T) {
	platform := []string{
		`{"type":"health","kind":"plugin_down"}`,
		`{"type":"health","kind":"mass_outage","plugin_id":"hue"}`,
		`{"type":"health","kind":"automation_failing"}`,
		`{"type":"health","kind":"battery_low","plugin_id":"hue"}`,
	}
	device := []string{
		`{"type":"health","kind":"battery_low"}`,
		`{"type":"health","kind":"stale","device_id":"dev1","capability_id":"lamp"}`,
		`{"type":"health","kind":"unavailable"}`,
		`{"type":"health","kind":"command_unconfirmed"}`,
	}
	refs := newRefs()
	refs.nonAdmins = map[string]bool{"u1": true}
	for _, tr := range platform {
		wantCode(t, Validate(rule(eventDef(tr, ``, okAction)), refs), CodeOwnerNotAdmin)
		// An until of a wait is checked like a trigger.
		wantCode(t, Validate(rule(eventDef(okTrigger, ``, `{"type":"wait","until":`+tr+`,"timeout_seconds":5}`)), refs), CodeOwnerNotAdmin)
		if err := Validate(rule(eventDef(tr, ``, okAction)), newRefs()); err != nil {
			t.Fatalf("admin owner, %s: %v", tr, err)
		}
	}
	for _, tr := range device {
		if err := Validate(rule(eventDef(tr, ``, okAction)), refs); err != nil {
			t.Fatalf("non-admin owner, %s: %v", tr, err)
		}
	}
	// A RefChecker that does not know owners fails closed.
	wantCode(t, Validate(rule(eventDef(platform[0], ``, okAction)), noOwnerRefs{newRefs()}), CodeOwnerNotAdmin)
}

// noOwnerRefs hides OwnerIsAdmin of the wrapped checker.
type noOwnerRefs struct{ RefChecker }
