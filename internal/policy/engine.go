package policy

import (
	"context"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"smarthome/internal/events"
)

func sortSlice[T any](s []T, less func(a, b T) bool) {
	sort.Slice(s, func(i, j int) bool { return less(s[i], s[j]) })
}

// Engine answers access questions. Grants are cached in memory and reloaded
// after any change: changes made through the Store are noticed immediately
// via its generation counter; changes made elsewhere (for example cascades
// from deleting a user) arrive as KindPolicyChanged and are consumed by Run.
type Engine struct {
	store *Store
	users UserLookup
	clock func() time.Time
	bus   *events.Bus
	// sub receives KindPolicyChanged from the moment the engine is
	// created (nil without a bus), so nothing published before Run's
	// goroutine is scheduled is lost; Run consumes and cancels it.
	sub *events.Subscription

	busGen atomic.Uint64

	mu        sync.Mutex
	cached    []Grant
	loaded    bool
	loadedGen [2]uint64
}

// NewEngine creates an engine. clock may be nil (time.Now).
func NewEngine(store *Store, users UserLookup, clock func() time.Time) *Engine {
	if clock == nil {
		clock = time.Now
	}
	e := &Engine{store: store, users: users, clock: clock, bus: store.bus}
	if e.bus != nil {
		// A dropped event is harmless: any consumed one invalidates the
		// cache, and a full buffer means events are still pending.
		e.sub = e.bus.SubscribeWithStats(16, events.KindPolicyChanged)
	}
	return e
}

// Run invalidates the cache on every KindPolicyChanged published since the
// engine was created, until ctx is done; then it cancels the subscription.
// It must be running for changes made outside the Store (such as user or
// role deletion cascades) to be noticed. It blocks; call it in its own
// goroutine, at most once.
func (e *Engine) Run(ctx context.Context) {
	if e.sub == nil {
		<-ctx.Done()
		return
	}
	sub := e.sub
	defer sub.Cancel()
	for {
		select {
		case <-ctx.Done():
			return
		case _, ok := <-sub.C:
			if !ok {
				return
			}
			e.busGen.Add(1)
		}
	}
}

func (e *Engine) grants(ctx context.Context) ([]Grant, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	// Read generations before querying: a change racing with the load leaves
	// the generations ahead of loadedGen, forcing another reload.
	gen := [2]uint64{e.store.gen.Load(), e.busGen.Load()}
	if e.loaded && gen == e.loadedGen {
		return e.cached, nil
	}
	gs, err := e.store.loadAll(ctx)
	if err != nil {
		return nil, err
	}
	e.cached, e.loaded, e.loadedGen = gs, true, gen
	return gs, nil
}

// Level returns the effective level of the actor on c. A disabled user and
// unknown actors always get LevelNone; ActorSystem always gets LevelControl;
// tokens resolve as their user and are then clamped by their scope.
func (e *Engine) Level(ctx context.Context, a Actor, c CapRef) (Level, error) {
	eval, err := e.Evaluator(ctx, a)
	if err != nil {
		return LevelNone, err
	}
	return eval(c), nil
}

// IsAdmin reports whether the actor is an enabled administrator (the user
// behind a token or an automation included) or the system. It resolves the
// user afresh, so a changed role takes effect at once.
func (e *Engine) IsAdmin(ctx context.Context, a Actor) (bool, error) {
	switch a.Kind {
	case ActorSystem:
		return true, nil
	case ActorUser, ActorToken:
		sub, err := e.users.GetSubject(ctx, a.UserID)
		if err != nil {
			return false, err
		}
		return sub.IsAdmin && !sub.Disabled, nil
	}
	return false, nil
}

// Evaluator resolves the actor's subject once and returns a function that
// answers Level queries from the grants loaded now and a fixed point in time.
// Use it when many capabilities are checked in one pass (listings); the rules
// are exactly those of Level. The function is safe for concurrent use.
func (e *Engine) Evaluator(ctx context.Context, a Actor) (func(CapRef) Level, error) {
	if a.Kind == ActorSystem {
		return func(CapRef) Level { return LevelControl }, nil
	}
	if a.Kind != ActorUser && a.Kind != ActorToken {
		return func(CapRef) Level { return LevelNone }, nil
	}
	sub, err := e.users.GetSubject(ctx, a.UserID)
	if err != nil {
		return nil, err
	}
	if sub.Disabled {
		return func(CapRef) Level { return LevelNone }, nil
	}
	if a.Kind == ActorToken && a.Scope == nil {
		return func(CapRef) Level { return LevelNone }, nil // malformed token; deny
	}
	gs, err := e.grants(ctx)
	if err != nil {
		return nil, err
	}
	now := e.clock()
	scope := a.Scope
	return func(c CapRef) Level {
		l := Resolve(sub, c, gs, now)
		if scope != nil && a.Kind == ActorToken {
			l = scope.Clamp(l, c)
		}
		return l
	}, nil
}

// NextBoundary returns the earliest future instant at which a grant relevant
// to the user (directly or via a role) starts or ends. ok is false if there
// is none or the user cannot be resolved.
func (e *Engine) NextBoundary(ctx context.Context, userID string) (time.Time, bool) {
	sub, err := e.users.GetSubject(ctx, userID)
	if err != nil {
		return time.Time{}, false
	}
	gs, err := e.grants(ctx)
	if err != nil {
		return time.Time{}, false
	}
	now := e.clock()
	var next time.Time
	found := false
	consider := func(t *time.Time) {
		if t != nil && t.After(now) && (!found || t.Before(next)) {
			next, found = *t, true
		}
	}
	for _, g := range gs {
		if g.forSubject(sub) {
			consider(g.ValidFrom)
			consider(g.ValidUntil)
		}
	}
	return next, found
}

// Now is the engine's clock: the instant against which grant validity is
// evaluated (callers scheduling NextBoundary timers use it).
func (e *Engine) Now() time.Time { return e.clock() }
