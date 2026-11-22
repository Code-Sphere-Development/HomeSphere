package automations

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/dop251/goja"
	"github.com/dop251/goja/parser"
)

// Script limits (design §6). The time limit counts the script's own
// execution, not the time the engine spends in the commands it asks for.
const (
	ScriptTimeLimit = 2 * time.Second
	// MaxScriptActions caps the commands, set_mode calls and notifications
	// of one run, MaxScriptLogBytes the total size of its log() output.
	MaxScriptActions   = 100
	MaxScriptLogBytes  = 64 << 10
	maxScriptCallDepth = 256
)

// Script errors. A *ScriptError carries the line; the sentinels below are
// matched with errors.Is.
var (
	ErrScriptTimeout = errors.New("script exceeded its time limit")
	ErrScriptLimit   = errors.New("script exceeded its action limit")
)

// ScriptError is a syntax error, a thrown exception or an interruption,
// with the line (1-based, 0 if unknown) of the script source.
type ScriptError struct {
	Line    int
	Message string
	cause   error
}

func (e *ScriptError) Error() string {
	if e.Line > 0 {
		return fmt.Sprintf("script line %d: %s", e.Line, e.Message)
	}
	return "script: " + e.Message
}

func (e *ScriptError) Unwrap() error { return e.cause }

// ScriptAPI is what a script can reach, as the ctx object. Everything else
// (files, network, processes, timers) does not exist in the runtime. An
// error returned by a method is thrown into the script as an Error.
type ScriptAPI interface {
	// State is the state of a capability: {available, availability,
	// value, reported}. An unavailable or unknown capability is not an
	// error; one that is missing or not visible to the owner is.
	State(capID string) (map[string]any, error)
	// Command sends a command; the result is {ok, result, reason, ...}.
	Command(capID, name string, args map[string]any) (map[string]any, error)
	// Mode is the value of a mode (nil while unavailable).
	Mode(modeID string) (any, error)
	SetMode(modeID string, value any) (bool, error)
	// Present is true/false, nil while unknown; person "" asks for anyone.
	Present(person string) (any, error)
	Notify(n map[string]any) (bool, error)
	Log(msg string)
	Now() time.Time
	Trigger() map[string]any
}

// scriptPrefix and scriptSuffix wrap a source in a strict function taking
// ctx, so a script can use return. The prefix shares the first line with the
// source, so line numbers are the source's own.
const (
	scriptPrefix = `(function(ctx){"use strict";`
	scriptSuffix = "\n})"
)

// compileScript parses src; the error is a *ScriptError with the line.
func compileScript(src string) (*goja.Program, error) {
	prog, err := goja.Compile("script", scriptPrefix+src+scriptSuffix, true)
	if err != nil {
		return nil, syntaxError(err)
	}
	return prog, nil
}

func syntaxError(err error) *ScriptError {
	var list parser.ErrorList
	if errors.As(err, &list) && len(list) > 0 {
		e := list[0]
		line := 0
		if e.File != nil {
			line = e.File.Position(e.Offset).Line
		}
		return &ScriptError{Line: line, Message: e.Message, cause: err}
	}
	var cse *goja.CompilerSyntaxError
	if errors.As(err, &cse) && cse.File != nil {
		return &ScriptError{Line: cse.File.Position(cse.Offset).Line, Message: cse.Message, cause: err}
	}
	return &ScriptError{Message: err.Error(), cause: err}
}

// budget is the execution-time limit of a run: a timer that interrupts the
// VM, paused while a host call is in progress.
type budget struct {
	vm    *goja.Runtime
	limit time.Duration

	timedOut atomic.Bool // the timer interrupted the run
	limitHit atomic.Bool
	ctxErr   atomic.Value // the context error that interrupted the run (error)

	mu    sync.Mutex
	used  time.Duration
	since time.Time
	timer *time.Timer
}

type timeoutInterrupt struct{}
type limitInterrupt struct{}
type ctxInterrupt struct{ err error }

func (b *budget) resume() {
	b.mu.Lock()
	defer b.mu.Unlock()
	remaining := b.limit - b.used
	b.since = time.Now()
	if remaining <= 0 {
		b.timeout()
		return
	}
	b.timer = time.AfterFunc(remaining, b.timeout)
}

func (b *budget) timeout() {
	b.timedOut.Store(true)
	b.vm.Interrupt(timeoutInterrupt{})
}

func (b *budget) pause() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.timer != nil && b.timer.Stop() {
		b.used += time.Since(b.since)
	}
}

// builtins are the JS functions the sandbox itself calls, captured before
// the script can replace them. Everything that converts script data runs
// through them while the time limit is armed.
type builtins struct {
	json      goja.Value
	stringify goja.Callable
	str       goja.Callable
	date      goja.Value
	encode    goja.Callable
	// out is the text of the conversion in progress (nil when none runs);
	// nested records a ctx call or conversion attempted during it.
	out    *strings.Builder
	nested bool
}

// errNestedConversion: script code run by a conversion (a Proxy trap) must
// not call ctx or start another conversion.
var errNestedConversion = errors.New("nested call during value conversion")

// rejectNested throws in the VM when a conversion is in progress, and makes
// that conversion fail even if the script catches the error.
func (b *builtins) rejectNested(vm *goja.Runtime) {
	if b.out != nil {
		b.nested = true
		panic(vm.NewTypeError(errNestedConversion.Error()))
	}
}

// Limits of a script value handed to the engine (arguments, return value).
const (
	maxValueDepth  = 32
	maxValueNodes  = 10000
	maxValueString = 64 << 10
	// maxValueJSON bounds the produced JSON text, escapes included.
	maxValueJSON = 1 << 20
)

// encodeSrc is a JS function, built before any user code with captured
// built-ins, that writes the JSON text of a value through emit(piece). No
// native JSON.stringify ever runs on an object or array of the script (it
// is quadratic in the nesting depth and honours toJSON and prototype
// tricks); only single strings, numbers and booleans are encoded natively.
// Work structures have no prototype. Only own enumerable data properties
// are read (an accessor is an error and is not invoked); depth, node count,
// string length and the total text size are bounded.
const encodeSrc = `(function(keys, gopd, isArray, create, TypeError, stringify, emit, MAXD, MAXN, MAXS, MAXT){
  return function(root){
    var total = 0, nodes = 0;
    function put(s){
      total = total + s.length;
      if (total > MAXT) throw new TypeError("value too large");
      emit(s);
    }
    function leaf(v){
      var t = typeof v;
      if (v === null || t === "boolean") return stringify(v);
      if (t === "number") return stringify(v);
      if (t === "string") {
        if (v.length > MAXS) throw new TypeError("value too large");
        return stringify(v);
      }
      return undefined;
    }
    function own(o, k){ return gopd(o, k) !== undefined; }
    if (root === null || typeof root !== "object") {
      var l0 = leaf(root);
      if (l0 !== undefined) put(l0);
      return;
    }
    var SRC = create(null), ARR = create(null), KS = create(null), N = create(null), I = create(null), W = create(null);
    var sp = 0;
    function push(o){
      var arr = isArray(o), n, ks;
      if (arr) {
        var ld = gopd(o, "length");
        if (ld === undefined || !own(ld, "value") || typeof ld.value !== "number") throw new TypeError("not plain data");
        n = ld.value;
      } else { ks = keys(o); n = ks.length; }
      if (n > MAXN) throw new TypeError("value too large");
      if (sp >= MAXD) throw new TypeError("value too deep");
      SRC[sp] = o; ARR[sp] = arr; KS[sp] = ks; N[sp] = n; I[sp] = 0; W[sp] = 0;
      sp = sp + 1;
      put(arr ? "[" : "{");
    }
    push(root);
    while (sp > 0) {
      var f = sp - 1, i = I[f];
      if (i >= N[f]) { put(ARR[f] ? "]" : "}"); sp = f; continue; }
      I[f] = i + 1;
      var src = SRC[f], arr = ARR[f];
      var key = arr ? i : KS[f][i];
      if (!arr && key.length > MAXS) throw new TypeError("value too large");
      nodes = nodes + 1;
      if (nodes > MAXN) throw new TypeError("value too large");
      var desc = gopd(src, key), v;
      if (desc === undefined) v = null;
      else if (!own(desc, "value")) throw new TypeError("accessor properties are not allowed");
      else v = desc.value;
      var isObj = v !== null && typeof v === "object";
      var text;
      if (!isObj) {
        text = leaf(v);
        if (text === undefined) { if (arr) text = "null"; else continue; }
      }
      if (W[f] > 0) put(",");
      W[f] = W[f] + 1;
      if (!arr) put(stringify(key) + ":");
      if (isObj) push(v); else put(text);
    }
  };
})`

// encodeValue is the JSON text of a script value, bounded (see encodeSrc).
// Each conversion writes to its own builder; it is not re-entrant: a ctx
// call or conversion from script code it runs (Proxy traps) is rejected and
// the conversion fails.
func (b *builtins) encodeValue(v goja.Value) (string, error) {
	if b.out != nil {
		b.nested = true
		return "", errNestedConversion
	}
	out := &strings.Builder{}
	b.out, b.nested = out, false
	defer func() { b.out = nil }()
	if _, err := b.encode(goja.Undefined(), v); err != nil {
		return "", err
	}
	if b.nested {
		return "", errNestedConversion
	}
	return out.String(), nil
}

func compileEncoder(vm *goja.Runtime, b *builtins) (goja.Callable, error) {
	v, err := vm.RunString(encodeSrc)
	if err != nil {
		return nil, err
	}
	mk, ok := goja.AssertFunction(v)
	if !ok {
		return nil, errors.New("encoder did not compile")
	}
	o := vm.Get("Object").ToObject(vm)
	arr := vm.Get("Array").ToObject(vm)
	emit := vm.ToValue(func(c goja.FunctionCall) goja.Value {
		out := b.out
		if out == nil {
			panic(vm.NewTypeError("no value conversion in progress"))
		}
		s := c.Argument(0).String()
		if out.Len()+len(s) > 2*maxValueJSON {
			panic(vm.NewTypeError("value too large"))
		}
		out.WriteString(s)
		return goja.Undefined()
	})
	fn, err := mk(goja.Undefined(), o.Get("keys"), o.Get("getOwnPropertyDescriptor"), arr.Get("isArray"),
		o.Get("create"), vm.Get("TypeError"), vm.Get("JSON").ToObject(vm).Get("stringify"), emit,
		vm.ToValue(maxValueDepth), vm.ToValue(maxValueNodes), vm.ToValue(maxValueString), vm.ToValue(maxValueJSON))
	if err != nil {
		return nil, err
	}
	f, ok := goja.AssertFunction(fn)
	if !ok {
		return nil, errors.New("encoder is not a function")
	}
	return f, nil
}

func captureBuiltins(vm *goja.Runtime) (*builtins, error) {
	j := vm.Get("JSON")
	sf, ok1 := goja.AssertFunction(j.ToObject(vm).Get("stringify"))
	st, ok2 := goja.AssertFunction(vm.Get("String"))
	if !ok1 || !ok2 {
		return nil, errors.New("runtime lacks JSON or String")
	}
	b := &builtins{json: j, stringify: sf, str: st, date: vm.Get("Date")}
	enc, err := compileEncoder(vm, b)
	if err != nil {
		return nil, err
	}
	b.encode = enc
	return b, nil
}

const maxErrText = 1024

// plain converts a script value to JSON-like Go data (nil, bool, number,
// string, map, slice). Objects are encoded to bounded JSON text by the
// in-VM encoder (no accessor, toJSON or native stringify of script objects).
func (b *builtins) plain(v goja.Value) (any, error) {
	if v == nil || goja.IsUndefined(v) || goja.IsNull(v) {
		return nil, nil
	}
	if _, isObj := v.(*goja.Object); !isObj {
		switch x := v.Export().(type) {
		case string:
			if len(x) > maxValueString {
				return nil, errors.New("value too large")
			}
			return x, nil
		case bool, int64, float64:
			return x, nil
		}
		return nil, errors.New("value is not plain data")
	}
	text, err := b.encodeValue(v)
	if err != nil {
		return nil, err
	}
	if text == "" {
		return nil, nil
	}
	var out any
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		return nil, errors.New("value is not plain data")
	}
	return out, nil
}

// text is the message of a thrown value (guarded; a fixed text if the
// value cannot be converted).
func (b *builtins) text(v goja.Value) string {
	const fallback = "exception (message not available)"
	if v == nil {
		return fallback
	}
	if _, isObj := v.(*goja.Object); isObj {
		res, err := b.str(goja.Undefined(), v)
		if err != nil {
			return fallback
		}
		v = res
	}
	s := v.String()
	if len(s) > maxErrText {
		s = strings.ToValidUTF8(s[:maxErrText], "")
	}
	return s
}

// RunScript runs src once in a fresh runtime with api as ctx and returns
// the script's return value as plain data (nil, bool, number, string, map,
// slice). The run is interrupted after limit of script execution time and
// when ctx ends; it can issue at most MaxScriptActions commands and
// notifications and log MaxScriptLogBytes. The runtime has no require,
// console, process, file or network access; eval and Function only compile
// code for the same sandboxed runtime. All conversion of script values
// (arguments, return value, exception) happens while the time limit and
// cancellation are armed, and no script code runs after RunScript returns.
func RunScript(ctx context.Context, src string, api ScriptAPI, limit time.Duration) (val any, err error) {
	prog, err := compileScript(src)
	if err != nil {
		return nil, err
	}
	vm := goja.New()
	vm.SetMaxCallStackSize(maxScriptCallDepth)
	b := &budget{vm: vm, limit: limit}

	defer func() {
		if p := recover(); p != nil {
			val, err = nil, &ScriptError{Message: fmt.Sprintf("internal error: %v", p)}
		}
	}()

	g, err := captureBuiltins(vm)
	if err != nil {
		return nil, err
	}
	obj := vm.NewObject()
	if err := bindScriptAPI(vm, b, g, obj, api); err != nil {
		return nil, err
	}

	stop, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		select {
		case <-ctx.Done():
			b.ctxErr.Store(ctx.Err())
			vm.Interrupt(ctxInterrupt{ctx.Err()})
		case <-stop:
		}
	}()
	b.resume()
	var msg string
	res, err := execScript(vm, prog, obj)
	if err == nil {
		val, err = g.plain(res)
	}
	if ex, ok := err.(*goja.Exception); ok {
		msg = g.text(ex.Value())
	}
	b.pause()
	close(stop)
	<-stopped
	if err != nil {
		return nil, scriptFailure(err, msg, b)
	}
	return val, nil
}

func execScript(vm *goja.Runtime, prog *goja.Program, ctxObj *goja.Object) (goja.Value, error) {
	fv, err := vm.RunProgram(prog)
	if err != nil {
		return nil, err
	}
	fn, ok := goja.AssertFunction(fv)
	if !ok {
		return nil, errors.New("script did not compile to a function")
	}
	return fn(goja.Undefined(), ctxObj)
}

// scriptFailure maps a goja error to a *ScriptError (or the context error).
// It never calls into the script (no errors.As/Unwrap on goja errors: those
// can read script-controlled properties).
func scriptFailure(err error, msg string, b *budget) error {
	// An exception raised while the run was being interrupted (for example
	// during the conversion of a thrown value) is the interruption.
	if _, isInt := err.(*goja.InterruptedError); !isInt {
		if b.limitHit.Load() {
			return &ScriptError{Message: ErrScriptLimit.Error(), cause: ErrScriptLimit}
		}
		if ce, ok := b.ctxErr.Load().(error); ok {
			return ce
		}
		if b.timedOut.Load() {
			return &ScriptError{Message: ErrScriptTimeout.Error(), cause: ErrScriptTimeout}
		}
	}
	switch e := err.(type) {
	case *goja.InterruptedError:
		switch v := e.Value().(type) {
		case limitInterrupt:
			return &ScriptError{Line: firstLine(e.Stack()), Message: ErrScriptLimit.Error(), cause: ErrScriptLimit}
		case timeoutInterrupt:
			return &ScriptError{Line: firstLine(e.Stack()), Message: ErrScriptTimeout.Error(), cause: ErrScriptTimeout}
		case ctxInterrupt:
			return v.err
		}
	case *goja.Exception:
		return &ScriptError{Line: firstLine(e.Stack()), Message: msg}
	}
	return &ScriptError{Message: err.Error(), cause: err}
}

func firstLine(frames []goja.StackFrame) int {
	for i := range frames {
		if l := frames[i].Position().Line; l > 0 {
			return l
		}
	}
	return 0
}

// bindScriptAPI defines the ctx members. Arguments are converted before the
// time budget is paused for the call into the engine (conversion may run
// script code); the action limit and log cap are enforced here, for any
// ScriptAPI.
func bindScriptAPI(vm *goja.Runtime, b *budget, g *builtins, obj *goja.Object, api ScriptAPI) error {
	actions, logged := 0, 0
	truncated := false
	throw := func(err error) { panic(vm.NewGoError(err)) }
	typeErr := func(format string, a ...any) { panic(vm.NewTypeError(fmt.Sprintf(format, a...))) }
	paused := func(run func() (any, error)) (any, error) {
		b.pause()
		defer b.resume()
		return run()
	}
	host := func(counts bool, parse func(c goja.FunctionCall) func() (any, error)) func(goja.FunctionCall) goja.Value {
		return func(c goja.FunctionCall) goja.Value {
			g.rejectNested(vm)
			if counts {
				if actions++; actions > MaxScriptActions {
					// Not catchable by the script: interrupt, then unwind.
					b.limitHit.Store(true)
					vm.Interrupt(limitInterrupt{})
					throw(ErrScriptLimit)
				}
			}
			run := parse(c)
			v, err := paused(run)
			if err != nil {
				throw(err)
			}
			return vm.ToValue(v)
		}
	}
	// strArg: a primitive string (objects are rejected, so no toString
	// runs); optional allows undefined/null as "".
	strArg := func(c goja.FunctionCall, i int, optional bool) string {
		a := c.Argument(i)
		if goja.IsUndefined(a) || goja.IsNull(a) {
			if optional {
				return ""
			}
			typeErr("argument %d must be a string", i+1)
		}
		if _, isObj := a.(*goja.Object); !isObj {
			if s, ok := a.Export().(string); ok {
				return s
			}
		}
		typeErr("argument %d must be a string", i+1)
		return ""
	}
	// primArg: a primitive (bool, string, number) or nil.
	primArg := func(c goja.FunctionCall, i int) any {
		a := c.Argument(i)
		if goja.IsUndefined(a) || goja.IsNull(a) {
			return nil
		}
		if _, isObj := a.(*goja.Object); !isObj {
			switch x := a.Export().(type) {
			case bool, string, int64, float64:
				return x
			}
		}
		typeErr("argument %d must be a boolean, string or number", i+1)
		return nil
	}
	// dataArg: a plain object turned into data by JSON.stringify (armed).
	dataArg := func(c goja.FunctionCall, i int) map[string]any {
		a := c.Argument(i)
		if goja.IsUndefined(a) || goja.IsNull(a) {
			return nil
		}
		if _, isObj := a.(*goja.Object); !isObj {
			typeErr("argument %d must be an object", i+1)
		}
		v, err := g.plain(a)
		m, ok := v.(map[string]any)
		if err != nil || !ok {
			reason := "not plain data"
			if ex, isEx := err.(*goja.Exception); isEx {
				reason = g.text(ex.Value())
			} else if err == errNestedConversion {
				reason = err.Error()
			}
			typeErr("argument %d must be an object of plain data (%s)", i+1, reason)
		}
		return m
	}
	set := func(name string, f func(goja.FunctionCall) goja.Value) error {
		return obj.Set(name, f)
	}
	for _, e := range []error{
		set("state", host(false, func(c goja.FunctionCall) func() (any, error) {
			id := strArg(c, 0, false)
			return func() (any, error) { return api.State(id) }
		})),
		set("command", host(true, func(c goja.FunctionCall) func() (any, error) {
			id, name, args := strArg(c, 0, false), strArg(c, 1, false), dataArg(c, 2)
			return func() (any, error) { return api.Command(id, name, args) }
		})),
		set("mode", host(false, func(c goja.FunctionCall) func() (any, error) {
			id := strArg(c, 0, false)
			return func() (any, error) { return api.Mode(id) }
		})),
		set("setMode", host(true, func(c goja.FunctionCall) func() (any, error) {
			id, v := strArg(c, 0, false), primArg(c, 1)
			return func() (any, error) { return api.SetMode(id, v) }
		})),
		set("present", host(false, func(c goja.FunctionCall) func() (any, error) {
			p := strArg(c, 0, true)
			return func() (any, error) { return api.Present(p) }
		})),
		set("notify", host(true, func(c goja.FunctionCall) func() (any, error) {
			m := dataArg(c, 0)
			return func() (any, error) { return api.Notify(m) }
		})),
		set("log", func(c goja.FunctionCall) goja.Value {
			g.rejectNested(vm)
			parts := make([]string, len(c.Arguments))
			for i := range c.Arguments {
				a := c.Argument(i)
				if goja.IsUndefined(a) || goja.IsNull(a) {
					continue
				}
				parts[i] = a.String()
			}
			line := strings.Join(parts, " ")
			if truncated {
				return goja.Undefined()
			}
			if logged+len(line) > MaxScriptLogBytes {
				truncated = true
				cut := max(0, MaxScriptLogBytes-logged)
				for cut > 0 && !utf8.RuneStart(line[cut]) {
					cut--
				}
				line = line[:cut] + " [log truncated]"
			}
			logged += len(line)
			api.Log(line)
			return goja.Undefined()
		}),
		set("now", func(goja.FunctionCall) goja.Value {
			d, err := vm.New(g.date, vm.ToValue(api.Now().UnixMilli()))
			if err != nil {
				throw(err)
			}
			return d
		}),
	} {
		if e != nil {
			return e
		}
	}
	return obj.Set("trigger", vm.ToValue(api.Trigger()))
}
