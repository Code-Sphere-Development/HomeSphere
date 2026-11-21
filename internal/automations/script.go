package automations

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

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

	mu    sync.Mutex
	used  time.Duration
	since time.Time
	timer *time.Timer
}

type timeoutInterrupt struct{}
type ctxInterrupt struct{ err error }

func (b *budget) resume() {
	b.mu.Lock()
	defer b.mu.Unlock()
	remaining := b.limit - b.used
	b.since = time.Now()
	if remaining <= 0 {
		b.vm.Interrupt(timeoutInterrupt{})
		return
	}
	b.timer = time.AfterFunc(remaining, func() { b.vm.Interrupt(timeoutInterrupt{}) })
}

func (b *budget) pause() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.timer != nil && b.timer.Stop() {
		b.used += time.Since(b.since)
	}
}

// RunScript runs src once in a fresh runtime with api as ctx and returns
// the script's return value (usable after the call only to read it). The
// run is interrupted after limit of script execution time and when ctx
// ends; it can issue at most MaxScriptActions commands/notifications and
// log MaxScriptLogBytes. The runtime has no require, console, process, file
// or network access; eval and Function only compile code for the same
// sandboxed runtime.
func RunScript(ctx context.Context, src string, api ScriptAPI, limit time.Duration) (val goja.Value, err error) {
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

	obj := vm.NewObject()
	if err := bindScriptAPI(ctx, vm, b, obj, api); err != nil {
		return nil, err
	}

	stop, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		select {
		case <-ctx.Done():
			vm.Interrupt(ctxInterrupt{ctx.Err()})
		case <-stop:
		}
	}()
	b.resume()
	val, err = execScript(vm, prog, obj)
	b.pause()
	close(stop)
	<-stopped
	if err != nil {
		return nil, scriptFailure(err)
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
func scriptFailure(err error) error {
	var ie *goja.InterruptedError
	if errors.As(err, &ie) {
		line := firstLine(ie.Stack())
		switch v := ie.Value().(type) {
		case timeoutInterrupt:
			return &ScriptError{Line: line, Message: ErrScriptTimeout.Error(), cause: ErrScriptTimeout}
		case ctxInterrupt:
			return v.err
		}
	}
	var ex *goja.Exception
	if errors.As(err, &ex) {
		se := &ScriptError{Line: firstLine(ex.Stack()), Message: ex.Value().String(), cause: ex.Unwrap()}
		return se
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

// bindScriptAPI defines the ctx members. Calls that reach the engine pause
// the time budget; the action limit and log cap are enforced here, for any
// ScriptAPI.
func bindScriptAPI(ctx context.Context, vm *goja.Runtime, b *budget, obj *goja.Object, api ScriptAPI) error {
	actions, logged := 0, 0
	truncated := false
	throw := func(err error) { panic(vm.NewGoError(err)) }
	host := func(counts bool, fn func(call goja.FunctionCall) goja.Value) func(goja.FunctionCall) goja.Value {
		return func(call goja.FunctionCall) goja.Value {
			if counts {
				if actions++; actions > MaxScriptActions {
					throw(ErrScriptLimit)
				}
			}
			b.pause()
			defer b.resume()
			return fn(call)
		}
	}
	str := func(call goja.FunctionCall, i int) string {
		if i >= len(call.Arguments) || goja.IsUndefined(call.Argument(i)) || goja.IsNull(call.Argument(i)) {
			return ""
		}
		return call.Argument(i).String()
	}
	export := func(call goja.FunctionCall, i int) any {
		if i >= len(call.Arguments) {
			return nil
		}
		return call.Argument(i).Export()
	}
	// toMap normalises a script object to JSON-like data (as the engine
	// would read it from a stored definition).
	toMap := func(v any) map[string]any {
		if v == nil {
			return nil
		}
		raw, err := json.Marshal(v)
		if err != nil {
			throw(fmt.Errorf("argument is not plain data: %w", err))
		}
		var m map[string]any
		if err := json.Unmarshal(raw, &m); err != nil {
			throw(errors.New("argument must be an object"))
		}
		return m
	}
	ret := func(v any, err error) goja.Value {
		if err != nil {
			throw(err)
		}
		return vm.ToValue(v)
	}
	set := func(name string, f func(goja.FunctionCall) goja.Value) error {
		return obj.Set(name, f)
	}
	for _, e := range []error{
		set("state", host(false, func(c goja.FunctionCall) goja.Value { return ret(api.State(str(c, 0))) })),
		set("command", host(true, func(c goja.FunctionCall) goja.Value {
			return ret(api.Command(str(c, 0), str(c, 1), toMap(export(c, 2))))
		})),
		set("mode", host(false, func(c goja.FunctionCall) goja.Value { return ret(api.Mode(str(c, 0))) })),
		set("setMode", host(true, func(c goja.FunctionCall) goja.Value {
			return ret(api.SetMode(str(c, 0), export(c, 1)))
		})),
		set("present", host(false, func(c goja.FunctionCall) goja.Value { return ret(api.Present(str(c, 0))) })),
		set("notify", host(true, func(c goja.FunctionCall) goja.Value {
			return ret(api.Notify(toMap(export(c, 0))))
		})),
		set("log", func(c goja.FunctionCall) goja.Value {
			parts := make([]string, len(c.Arguments))
			for i := range c.Arguments {
				parts[i] = str(c, i)
			}
			line := strings.Join(parts, " ")
			if truncated {
				return goja.Undefined()
			}
			if logged+len(line) > MaxScriptLogBytes {
				truncated = true
				line = line[:max(0, MaxScriptLogBytes-logged)] + " [log truncated]"
			}
			logged += len(line)
			api.Log(line)
			return goja.Undefined()
		}),
		set("now", func(goja.FunctionCall) goja.Value {
			d, err := vm.New(vm.Get("Date"), vm.ToValue(api.Now().UnixMilli()))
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
