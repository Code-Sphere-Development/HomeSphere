package automations

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"smarthome/internal/devices"
	"smarthome/internal/helpers"
	"smarthome/internal/policy"
)

// plainAPI is a ScriptAPI without an engine: it records what a script does.
type plainAPI struct {
	logs     []string
	commands int
}

func (p *plainAPI) State(string) (map[string]any, error) { return map[string]any{"value": "on"}, nil }
func (p *plainAPI) Command(string, string, map[string]any) (map[string]any, error) {
	p.commands++
	return map[string]any{"ok": true}, nil
}
func (p *plainAPI) Mode(string) (any, error)            { return true, nil }
func (p *plainAPI) SetMode(string, any) (bool, error)   { p.commands++; return true, nil }
func (p *plainAPI) Present(string) (any, error)         { return true, nil }
func (p *plainAPI) Notify(map[string]any) (bool, error) { p.commands++; return true, nil }
func (p *plainAPI) Log(s string)                        { p.logs = append(p.logs, s) }
func (p *plainAPI) Now() time.Time                      { return time.Date(2026, 11, 21, 12, 0, 0, 0, time.UTC) }
func (p *plainAPI) Trigger() map[string]any             { return map[string]any{"type": "event"} }

func runPlain(t *testing.T, src string) (any, *plainAPI, error) {
	t.Helper()
	api := &plainAPI{}
	v, err := RunScript(context.Background(), src, api, ScriptTimeLimit)
	if err != nil {
		return nil, api, err
	}
	return v, api, nil
}

func TestScriptTimeout(t *testing.T) {
	start := time.Now()
	_, _, err := runPlain(t, `while(true){}`)
	if !errors.Is(err, ErrScriptTimeout) {
		t.Fatalf("err %v", err)
	}
	if d := time.Since(start); d > 2500*time.Millisecond || d < time.Second {
		t.Fatalf("stopped after %v", d)
	}
	var se *ScriptError
	if !errors.As(err, &se) || se.Line != 1 {
		t.Fatalf("no line in %v", err)
	}
}

func TestScriptTimeoutExcludesHostCalls(t *testing.T) {
	// A slow engine call does not use up the script's own time.
	api := &slowAPI{plainAPI: &plainAPI{}, d: 700 * time.Millisecond}
	v, err := RunScript(context.Background(), `for (let i=0;i<4;i++) ctx.state("x"); return "done"`, api, ScriptTimeLimit)
	if err != nil || v != "done" {
		t.Fatalf("%v %v", v, err)
	}
}

type slowAPI struct {
	*plainAPI
	d time.Duration
}

func (s *slowAPI) State(string) (map[string]any, error) {
	time.Sleep(s.d)
	return map[string]any{}, nil
}

func TestScriptCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(50*time.Millisecond, cancel)
	_, err := RunScript(ctx, `while(true){}`, &plainAPI{}, ScriptTimeLimit)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err %v", err)
	}
}

func TestScriptNoHostAccess(t *testing.T) {
	v, _, err := runPlain(t, `
		var names = ["require","process","console","fs","net","fetch","XMLHttpRequest","setTimeout","setInterval","os","Buffer","module","exports"];
		var found = names.filter(function(n){ return typeof globalThis[n] !== "undefined"; });
		// eval and Function reach nothing more than the global object.
		var viaFn = (new Function("return typeof require + typeof process"))();
		var viaEval = eval("typeof require");
		return found.join(",") + "|" + viaFn + "|" + viaEval;`)
	if err != nil {
		t.Fatal(err)
	}
	if v != "|undefinedundefined|undefined" {
		t.Fatalf("host objects visible: %v", v)
	}
	for _, src := range []string{`require("fs")`, `process.exit()`, `console.log(1)`} {
		if _, _, err := runPlain(t, src); err == nil || !strings.Contains(err.Error(), "not defined") {
			t.Errorf("%s: %v", src, err)
		}
	}
}

func TestScriptErrorLine(t *testing.T) {
	_, _, err := runPlain(t, "var a = 1;\n\nthrow new Error('boom');")
	var se *ScriptError
	if !errors.As(err, &se) || se.Line != 3 || !strings.Contains(se.Message, "boom") {
		t.Fatalf("%v", err)
	}
	if !strings.Contains(err.Error(), "line 3") {
		t.Fatal(err)
	}
	// An error thrown by the host reports the script line that called it.
	_, _, err = runPlain(t, "var a = 1;\nctx.nothing();")
	if !errors.As(err, &se) || se.Line != 2 {
		t.Fatalf("%v", err)
	}
	// Syntax errors carry the line too.
	_, _, err = runPlain(t, "var a = 1;\nvar b = ;")
	if !errors.As(err, &se) || se.Line != 2 {
		t.Fatalf("syntax: %v", err)
	}
}

func TestScriptLimits(t *testing.T) {
	_, api, err := runPlain(t, `for (var i=0;i<1000;i++) ctx.command("c","turn_on");`)
	if !errors.Is(err, ErrScriptLimit) || api.commands != MaxScriptActions {
		t.Fatalf("commands %d, err %v", api.commands, err)
	}
	_, api, err = runPlain(t, `var s = "x".repeat(1000); for (var i=0;i<1000;i++) ctx.log(s);`)
	if err != nil {
		t.Fatal(err)
	}
	total := 0
	for _, l := range api.logs {
		total += len(l)
	}
	if total > MaxScriptLogBytes+64 || !strings.HasSuffix(api.logs[len(api.logs)-1], "[log truncated]") {
		t.Fatalf("log total %d in %d lines", total, len(api.logs))
	}
}

func TestScriptRuntimeIsFresh(t *testing.T) {
	if _, _, err := runPlain(t, `globalThis.leak = 41; Array.prototype.x = 1;`); err != nil {
		t.Fatal(err)
	}
	v, _, err := runPlain(t, `return typeof globalThis.leak + typeof [].x`)
	if err != nil || v != "undefinedundefined" {
		t.Fatalf("%v %v", v, err)
	}
}

func TestScriptAPIValues(t *testing.T) {
	v, api, err := runPlain(t, `
		ctx.log("a", 1, {x:1});
		return [ctx.state("c").value, ctx.mode("m"), ctx.present(), ctx.now().getFullYear(), ctx.trigger.type];`)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := json.Marshal(v); string(got) != `["on",true,true,2026,"event"]` {
		t.Fatalf("%s", got)
	}
	if len(api.logs) != 1 || api.logs[0] != "a 1 [object Object]" {
		t.Fatalf("logs %q", api.logs)
	}
}

// scriptCond is the JSON of a script node.
func scriptNode(t *testing.T, src string) string {
	t.Helper()
	b, err := json.Marshal(map[string]any{"type": "script", "source": src})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestScriptCommandAsOwner(t *testing.T) {
	f := newEngineFixture(t)
	ctx := context.Background()
	a := f.rule(t, RunQueued, false, pressTrigger, ``, scriptNode(t,
		`var r = ctx.command("$lamp", "turn_on"); ctx.log("ok=" + r.ok + " " + r.result); return r.ok;`))
	f.press(t, "press")
	tr := f.waitTraces(t, a.ID, 1)[0]
	if tr.Result != ResultOK {
		t.Fatalf("%s %s %s", tr.Result, tr.Error, tr.Steps)
	}
	wantCalls(t, f.sim.taken(), "lamp:turn_on")
	cmd := stepAt(t, tr, "actions[0].commands[0]")
	if cmd.Result != StepOK || cmd.Command != "turn_on" || cmd.CapabilityID != f.caps["lamp"] {
		t.Fatalf("%+v", cmd)
	}
	sc := stepAt(t, tr, "actions[0]")
	if v, _ := sc.Value.(map[string]any); sc.Result != StepOK || v["return"] != true {
		t.Fatalf("script step %+v", sc)
	}

	// An owner without the right to control: refused, nothing sent, the
	// script sees it.
	anna := f.user(t, "anna")
	f.grant(t, anna, policy.TargetAll, "", policy.LevelView)
	b := f.rule(t, RunQueued, false, pressTrigger, ``, scriptNode(t,
		`var r = ctx.command("$fan", "turn_on"); ctx.log(r.result + "/" + r.reason);`))
	id := anna.UserID
	b, err := f.svc.Update(ctx, b.ID, b.Revision, Patch{OwnerUserID: &id})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.eng.Reload(ctx, b.ID); err != nil {
		t.Fatal(err)
	}
	f.press(t, "press")
	trs := f.waitTraces(t, b.ID, 1)
	if trs[0].Result != ResultRefused {
		t.Fatalf("%s %s", trs[0].Result, trs[0].Steps)
	}
	if s := stepAt(t, trs[0], "actions[0].commands[0]"); s.Result != StepRefused || s.Reason != ReasonNoRight {
		t.Fatalf("%+v", s)
	}
	if s := stepAt(t, trs[0], "actions[0]"); s.Result != StepOK || !strings.Contains(toJSON(t, s.Value), "refused/no_right") {
		t.Fatalf("script step %+v", s)
	}
	f.waitTraces(t, a.ID, 2)
	wantCalls(t, f.sim.taken(), "lamp:turn_on") // from the first rule only
}

func toJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestScriptCommandSecurityAndPIN(t *testing.T) {
	f := newEngineFixture(t)
	ctx := context.Background()
	src := scriptNode(t, `var r = ctx.command("$lock", "lock"); if (!r.ok) throw new Error(r.reason);`)
	plain := f.rule(t, RunQueued, false, pressTrigger, ``, src)
	allowed := f.rule(t, RunQueued, true, pressTrigger, ``, src)
	yes := true
	if err := f.reg.UpdateCapability(ctx, f.caps["lock"], devices.CapabilityPatch{SecurityRelevant: &yes}); err != nil {
		t.Fatal(err)
	}
	f.press(t, "press")
	tp := f.waitTraces(t, plain.ID, 1)[0]
	ta := f.waitTraces(t, allowed.ID, 1)[0]
	var tas []Trace
	if s := stepAt(t, tp, "actions[0].commands[0]"); s.Reason != ReasonSecurity || s.Result != StepRefused {
		t.Fatalf("plain %+v", s)
	}
	if ta.Result != ResultOK {
		t.Fatalf("allowed %s %s", ta.Result, ta.Steps)
	}
	wantCalls(t, f.sim.taken(), "lock:lock")
	if err := f.reg.UpdateCapability(ctx, f.caps["lock"], devices.CapabilityPatch{RequirePIN: &yes}); err != nil {
		t.Fatal(err)
	}
	f.press(t, "press")
	tas = f.waitTraces(t, allowed.ID, 2)
	if s := stepAt(t, tas[1], "actions[0].commands[0]"); s.Reason != ReasonPIN || s.Result != StepRefused {
		t.Fatalf("pin %+v", s)
	}
	wantCalls(t, f.sim.taken())
}

func TestScriptCommandManualOverride(t *testing.T) {
	f := newEngineFixture(t)
	a := f.rule(t, RunQueued, false, pressTrigger, ``, scriptNode(t, `ctx.log(ctx.command("$lamp", "turn_on").result)`))
	anna := f.user(t, "anna")
	f.grant(t, anna, policy.TargetAll, "", policy.LevelControl)
	if _, err := f.reg.Execute(context.Background(), anna, f.caps["lamp"], devices.Command{Name: "turn_on"}, devices.ExecOptions{}); err != nil {
		t.Fatal(err)
	}
	f.settle(t)
	f.sim.taken()
	f.press(t, "press")
	tr := f.waitTraces(t, a.ID, 1)[0]
	if s := stepAt(t, tr, "actions[0].commands[0]"); s.Result != StepSkipped || s.Reason != ReasonManualOverride {
		t.Fatalf("%+v", s)
	}
	wantCalls(t, f.sim.taken())
}

func TestScriptDryRunSendsNothing(t *testing.T) {
	f := newEngineFixture(t)
	ctx := context.Background()
	m, err := f.help.CreateMode(ctx, "Nacht", helpers.KindSwitch, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	a := f.rule(t, RunQueued, false, pressTrigger, ``, scriptNode(t,
		`ctx.command("$fan","turn_on"); ctx.setMode("`+m.ID+`", true); ctx.notify({title:"x", level:"warning"});`))
	tr, err := f.eng.DryRun(ctx, a.ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	if tr.Result != ResultOK {
		t.Fatalf("%s %s", tr.Result, tr.Steps)
	}
	for _, p := range []string{"actions[0].commands[0]", "actions[0].set_mode[1]", "actions[0].notify[2]"} {
		if s := stepAt(t, tr, p); s.Result != StepWouldRun {
			t.Errorf("%s: %+v", p, s)
		}
	}
	wantCalls(t, f.sim.taken())
	if f.notes.count() != 0 {
		t.Fatal("notification in dry run")
	}
	if v, _ := f.help.ModeValue(ctx, m.ID); v != false {
		t.Fatal("mode changed in dry run")
	}
}

func TestScriptSetModeNotifyAndReads(t *testing.T) {
	f := newEngineFixture(t)
	ctx := context.Background()
	m, err := f.help.CreateMode(ctx, "Nacht", helpers.KindSwitch, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	a := f.rule(t, RunQueued, false, pressTrigger, ``, scriptNode(t, `
		var before = ctx.mode("`+m.ID+`");
		var ok = ctx.setMode("`+m.ID+`", true);
		var s = ctx.state("$sensor");
		ctx.notify({title:"hi", level:"warning", key:"k", capability_ids:["$sensor"]});
		ctx.log(JSON.stringify([before, ok, s.available, s.value, ctx.mode("`+m.ID+`"), ctx.trigger.event]));`))
	f.press(t, "press")
	tr := f.waitTraces(t, a.ID, 1)[0]
	if tr.Result != ResultOK {
		t.Fatalf("%s %s", tr.Result, tr.Steps)
	}
	if v, _ := f.help.ModeValue(ctx, m.ID); v != true {
		t.Fatalf("mode %v", v)
	}
	if f.notes.count() != 1 || f.notes.sent[0].Title != "hi" || f.notes.sent[0].Level != "warning" || f.notes.sent[0].Key != "k" {
		t.Fatalf("notifications %+v", f.notes.sent)
	}
	if !strings.Contains(toJSON(t, stepAt(t, tr, "actions[0]").Value), `[false,true,true,\"on\",true,\"press\"]`) {
		t.Fatalf("log %s", tr.Steps)
	}
	if s := stepAt(t, tr, "actions[0].set_mode[0]"); s.Result != StepOK || s.Type != "set_mode" {
		t.Fatalf("%+v", s)
	}
}

func TestScriptConditionBoolean(t *testing.T) {
	cases := []struct {
		name, src, result, reason string
		runs                      bool
	}{
		{"true", `return ctx.state("$sensor").value === "on"`, CondTrue, "", true},
		{"false", `return false`, CondFalse, "", false},
		{"number", `return 1`, CondUndetermined, ReasonInvalid, false},
		{"string", `return "yes"`, CondUndetermined, ReasonInvalid, false},
		{"nothing", `var x = true;`, CondUndetermined, ReasonInvalid, false},
		{"throws", "\n\nthrow new Error('kaputt')", CondUndetermined, ReasonError, false},
		{"missing cap", `return ctx.state("nope").available`, CondUndetermined, ReasonError, false},
		{"timeout", `while(true){}`, CondUndetermined, ReasonTimeout, false},
		{"command", `ctx.command("$lamp","turn_on"); return true`, CondUndetermined, ReasonError, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newEngineFixture(t)
			a := f.rule(t, RunQueued, false, pressTrigger, scriptNode(t, c.src), fanOn)
			f.press(t, "press")
			tr := f.waitTraces(t, a.ID, 1)[0]
			s := stepAt(t, tr, "conditions[0]")
			if s.Result != c.result || s.Reason != c.reason {
				t.Fatalf("condition %+v", s)
			}
			if c.runs {
				wantCalls(t, f.sim.taken(), "fan:turn_on")
			} else {
				wantCalls(t, f.sim.taken())
			}
			if !c.runs && tr.Result == ResultOK {
				t.Fatalf("run result %s", tr.Result)
			}
			if c.name == "throws" && !strings.Contains(toJSON(t, s.Value), "line 3") {
				t.Fatalf("no line: %+v", s)
			}
		})
	}
}

func TestScriptConditionUnavailableIsVisible(t *testing.T) {
	f := newEngineFixture(t)
	f.reportAvail(t, "sensor", devices.AvailUnavailable, "")
	a := f.rule(t, RunQueued, false, pressTrigger, scriptNode(t, `var s = ctx.state("$sensor"); if (!s.available) throw new Error("sensor " + s.availability); return true`), fanOn)
	f.press(t, "press")
	tr := f.waitTraces(t, a.ID, 1)[0]
	if s := stepAt(t, tr, "conditions[0]"); s.Result != CondUndetermined || !strings.Contains(toJSON(t, s.Value), "sensor unavailable") {
		t.Fatalf("%+v", s)
	}
}

func TestScriptErrorFailsRun(t *testing.T) {
	f := newEngineFixture(t)
	a := f.rule(t, RunQueued, false, pressTrigger, ``, scriptNode(t, "var a;\nthrow new Error('x')")+`,`+fanOn)
	f.press(t, "press")
	tr := f.waitTraces(t, a.ID, 1)[0]
	if s := stepAt(t, tr, "actions[0]"); tr.Result != ResultError || s.Result != StepError || !strings.Contains(s.Error, "line 2") {
		t.Fatalf("%s %+v", tr.Result, s)
	}
	wantCalls(t, f.sim.taken())
}

func TestScriptFlappingPausesRules(t *testing.T) {
	ctx := context.Background()
	f := newEngineFixture(t)
	on := f.rule(t, RunQueued, false, `{"type":"event","capability_id":"$button","events":["a"]}`, ``, scriptNode(t, `ctx.command("$lamp","turn_on")`))
	off := f.rule(t, RunQueued, false, `{"type":"event","capability_id":"$button","events":["b"]}`, ``, scriptNode(t, `ctx.command("$lamp","turn_off")`))
	// The two rules run concurrently: wait for each run before the next
	// press so their commands reach the detector strictly alternating
	// (8 commands, 7 changes).
	for i := 0; i < 8; i++ {
		if i%2 == 0 {
			f.press(t, "a")
			f.waitTraces(t, on.ID, i/2+1)
		} else {
			f.press(t, "b")
			f.waitTraces(t, off.ID, i/2+1)
		}
	}
	waitFor(t, "rules paused", func() bool {
		a, _ := f.svc.Get(ctx, on.ID)
		b, _ := f.svc.Get(ctx, off.ID)
		return a.PausedReason == PausedFlapping && b.PausedReason == PausedFlapping
	})
}

func TestScriptSourceValidation(t *testing.T) {
	ok := eventDef(okTrigger, scriptNode(t, `return true`), scriptNode(t, `ctx.log("x")`))
	if err := Validate(rule(ok), newRefs()); err != nil {
		t.Fatal(err)
	}
	bad := eventDef(okTrigger, scriptNode(t, "var a = 1;\nvar b = ;"), scriptNode(t, `ctx.log("x")`))
	err := Validate(rule(bad), newRefs())
	wantCode(t, err, CodeInvalidValue)
	var ve *Error
	if !errors.As(err, &ve) || ve.Path != "conditions[0].source" || !strings.Contains(ve.Message, "line 2") {
		t.Fatalf("%v", err)
	}
	bad = eventDef(okTrigger, ``, scriptNode(t, "ctx.log('x'"))
	err = Validate(rule(bad), newRefs())
	wantCode(t, err, CodeInvalidValue)
	if !errors.As(err, &ve) || ve.Path != "actions[0].source" {
		t.Fatalf("%v", err)
	}
}

// Conversions of script values (arguments, thrown value, return value) run
// script code; they must stay under the time limit and cancellation.
const deepSrc = `var o={}; for (var i=0;i<100000;i++) o={a:o};\n`

var loopVectors = map[string]string{
	"toString arg":         `ctx.state({toString(){ while(true){} }})`,
	"getter arg":           `ctx.command("c", "x", {get a(){ while(true){} }})`,
	"getter notify":        `ctx.notify({get title(){ while(true){} }})`,
	"toJSON arg":           `ctx.notify({toJSON(){ while(true){} }}); throw new Error("x")`,
	"thrown toString":      `throw {toString(){ while(true){} }}`,
	"thrown getter":        `throw {get message(){ while(true){} }, toString(){ return this.message }}`,
	"returned getter":      `return {get x(){ while(true){} }}`,
	"deep return":          deepSrc + `return o`,
	"deep array":           `var o=[]; for (var i=0;i<100000;i++) o=[o]; return o`,
	"deep notify":          deepSrc + `ctx.notify(o)`,
	"deep command":         deepSrc + `ctx.command("c","x",o)`,
	"wide return":          `var o={}; for (var i=0;i<100000;i++) o["k"+i]=i; return o`,
	"array toJSON hijack":  deepSrc + `Array.prototype.toJSON=function(){return o}; return {x:[1]}`,
	"array setter hijack":  deepSrc + `Object.defineProperty(Array.prototype,"1",{set(v){ Object.defineProperty(this,"1",{value:o,enumerable:true,writable:true,configurable:true}) }, configurable:true}); return [0,1]`,
	"array getter hijack":  deepSrc + `Object.defineProperty(Array.prototype,"0",{get(){return o}, set(v){}, configurable:true}); ctx.notify({title:"t", x:[1]})`,
	"object toJSON hijack": deepSrc + `Object.prototype.toJSON=function(){return o}; return {x:{}}`,
	"proto value accessor": deepSrc + `Object.defineProperty(Object.prototype,"value",{get(){ return o }, configurable:true}); return {get a(){ return 1 }}`,
	"9999 big strings":     `var s="x".repeat(65536); var a=[]; for (var i=0;i<9999;i++) a.push(s); return a`,
	"escape heavy":         `var s="\u0001".repeat(65536); var a=[]; for (var i=0;i<9999;i++) a.push(s); return a`,
	"escape heavy arg":     `var s="\u0001".repeat(65536); var a={}; for (var i=0;i<9999;i++) a["k"+i]=s; ctx.command("c","x",a)`,
	"huge string":          `return {s: "x".repeat(100000)}`,
	"setMode valueOf":      `ctx.setMode("m", {valueOf(){ while(true){} }})`,
	"log toString":         `ctx.log({toString(){ while(true){} }})`,
}

func TestScriptConversionsAreGuarded(t *testing.T) {
	for name, src := range loopVectors {
		t.Run(name+"/timeout", func(t *testing.T) {
			start := time.Now()
			_, err := RunScript(context.Background(), src, &plainAPI{}, ScriptTimeLimit)
			if err == nil {
				t.Fatal("no error")
			}
			if d := time.Since(start); d > 2500*time.Millisecond {
				t.Fatalf("ran %v", d)
			}
		})
		t.Run(name+"/cancel", func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			time.AfterFunc(100*time.Millisecond, cancel)
			start := time.Now()
			_, err := RunScript(ctx, src, &plainAPI{}, time.Minute)
			if err == nil {
				t.Fatal("no error")
			}
			if d := time.Since(start); d > 1500*time.Millisecond {
				t.Fatalf("ran %v after cancel", d)
			}
		})
	}
}

func TestScriptRejectsObjectIDs(t *testing.T) {
	api := &plainAPI{}
	_, err := RunScript(context.Background(), `ctx.state({})`, api, ScriptTimeLimit)
	if err == nil || !strings.Contains(err.Error(), "must be a string") {
		t.Fatalf("%v", err)
	}
	v, err := RunScript(context.Background(), `return {a: [1, "x", {b: true}]}`, api, ScriptTimeLimit)
	if err != nil || toJSON(t, v) != `{"a":[1,"x",{"b":true}]}` {
		t.Fatalf("%v %v", v, err)
	}
}

func TestScriptThrownObjectMessage(t *testing.T) {
	_, err := RunScript(context.Background(), "\nthrow {toString(){ return 'custom' }}", &plainAPI{}, ScriptTimeLimit)
	var se *ScriptError
	if !errors.As(err, &se) || se.Line != 2 || se.Message != "custom" {
		t.Fatalf("%v", err)
	}
}

func TestScriptConditionConversionsGuarded(t *testing.T) {
	for _, src := range []string{`return {get x(){ while(true){} }}`, `throw {toString(){ while(true){} }}`} {
		f := newEngineFixture(t)
		a := f.rule(t, RunQueued, false, pressTrigger, scriptNode(t, src), fanOn)
		start := time.Now()
		f.press(t, "press")
		tr := f.waitTraces(t, a.ID, 1)[0]
		if s := stepAt(t, tr, "conditions[0]"); s.Result != CondUndetermined {
			t.Fatalf("%+v", s)
		}
		if d := time.Since(start); d > 3*time.Second {
			t.Fatalf("took %v", d)
		}
		wantCalls(t, f.sim.taken())
	}
}

func TestScriptLogTruncationKeepsRunes(t *testing.T) {
	_, api, err := runPlain(t, `var s = "ä".repeat(1000); for (var i=0;i<100;i++) ctx.log(s);`)
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range api.logs {
		if !utf8.ValidString(l) {
			t.Fatalf("invalid UTF-8 in %q", l[len(l)-30:])
		}
	}
}

func TestScriptValidNestedValuesPass(t *testing.T) {
	v, err := RunScript(context.Background(),
		`var o={n:1}; for (var i=0;i<20;i++) o={a:o, l:[1,"x",null,{b:true}], f:function(){}, u:undefined}; return o`,
		&plainAPI{}, ScriptTimeLimit)
	if err != nil {
		t.Fatal(err)
	}
	m, _ := v.(map[string]any)
	if m == nil || m["l"] == nil || m["f"] != nil || m["u"] != nil {
		t.Fatalf("%v", v)
	}
	api := &plainAPI{}
	if _, err := RunScript(context.Background(), `ctx.command("c","x",{a:{b:[1,2,{c:3}]}}); ctx.notify({title:"t"})`, api, ScriptTimeLimit); err != nil || api.commands != 2 {
		t.Fatalf("%v %d", err, api.commands)
	}
	// Accessors are errors, not invoked.
	_, err = RunScript(context.Background(), `return {get a(){ throw new Error("ran") }}`, &plainAPI{}, ScriptTimeLimit)
	if err == nil || strings.Contains(err.Error(), "ran") {
		t.Fatalf("%v", err)
	}
}

func TestScriptLimitIsNotCatchable(t *testing.T) {
	api := &plainAPI{}
	_, err := RunScript(context.Background(), `for (var i=0;i<1000;i++) { try { ctx.command("c","x") } catch (e) {} }`, api, ScriptTimeLimit)
	if !errors.Is(err, ErrScriptLimit) || api.commands != MaxScriptActions {
		t.Fatalf("%v %d", err, api.commands)
	}
	// A later unrelated throw is not labelled as the limit.
	_, err = RunScript(context.Background(), `throw new Error("plain")`, api, ScriptTimeLimit)
	if errors.Is(err, ErrScriptLimit) {
		t.Fatal("mislabelled")
	}
}

func TestScriptInterruptedConversionReportsTimeout(t *testing.T) {
	_, err := RunScript(context.Background(), `throw {toString(){ while(true){} }}`, &plainAPI{}, ScriptTimeLimit)
	if !errors.Is(err, ErrScriptTimeout) {
		t.Fatalf("%v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(100*time.Millisecond, cancel)
	_, err = RunScript(ctx, `throw {toString(){ while(true){} }}`, &plainAPI{}, time.Minute)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("%v", err)
	}
}

func TestScriptRoundTripValues(t *testing.T) {
	v, err := RunScript(context.Background(),
		`return {a:[1,"x\u0001\"y",null,{b:true,c:undefined,f(){}},[],{}], n:-0, i:1e21, nan:NaN, "k\n":"ü😀", e:{}}`,
		&plainAPI{}, ScriptTimeLimit)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"a":[1,"x\u0001\"y",null,{"b":true},[],{}],"e":{},"i":1e+21,"k\n":"ü😀","n":0,"nan":null}`
	if got := toJSON(t, v); got != want {
		t.Fatalf("%s\nwant %s", got, want)
	}
	// Holes become null; hijacked prototypes change nothing.
	v, err = RunScript(context.Background(),
		`Array.prototype.toJSON=function(){return 1}; Object.prototype.value=5; return [1,,[2]]`, &plainAPI{}, ScriptTimeLimit)
	if err != nil || toJSON(t, v) != `[1,null,[2]]` {
		t.Fatalf("%v %v", v, err)
	}
}

// notifyRecorder records the notifications a script delivers.
type notifyRecorder struct {
	plainAPI
	got []map[string]any
}

func (n *notifyRecorder) Notify(m map[string]any) (bool, error) {
	n.got = append(n.got, m)
	return true, nil
}

func TestScriptConversionIsNotReentrant(t *testing.T) {
	const trap = `var trap = new Proxy({}, {ownKeys(){
	  try { ctx.notify({evil:"X", arr:["y".repeat(70000)]}) } catch(e) { caught = String(e) }
	  return [] }}); var caught = "";`
	for name, src := range map[string]string{
		"argument":     trap + `ctx.notify({a:[trap]}); return "ok"`,
		"return value": trap + `return {a:[trap]}`,
	} {
		t.Run(name, func(t *testing.T) {
			api := &notifyRecorder{}
			v, err := RunScript(context.Background(), src, api, ScriptTimeLimit)
			if err == nil || !strings.Contains(err.Error(), "nested call during value conversion") {
				t.Fatalf("want nested-call failure, got v=%v err=%v", v, err)
			}
			if len(api.got) != 0 {
				t.Fatalf("delivered %v", api.got)
			}
		})
	}
	// The inner call throws and the outer conversion fails even when the
	// script swallows both errors; nothing is delivered.
	api := &notifyRecorder{}
	v, err := RunScript(context.Background(), trap+
		`var outer = ""; try { ctx.notify({a:[trap]}) } catch(e) { outer = String(e) } return [caught, outer]`,
		api, ScriptTimeLimit)
	if err != nil || len(api.got) != 0 {
		t.Fatalf("%v %v %v", v, err, api.got)
	}
	got := v.([]any)
	for i, want := range []string{"TypeError: nested call during value conversion",
		"argument 1 must be an object of plain data (nested call during value conversion)"} {
		if !strings.Contains(got[i].(string), want) {
			t.Fatalf("%d: %q lacks %q", i, got[i], want)
		}
	}
	// Other ctx calls from inside a conversion are rejected as well.
	_, err = RunScript(context.Background(),
		`var p = new Proxy({}, {ownKeys(){ ctx.log("x"); return [] }}); return {p:p}`, &plainAPI{}, ScriptTimeLimit)
	if err == nil || !strings.Contains(err.Error(), "nested call during value conversion") {
		t.Fatalf("%v", err)
	}
}
