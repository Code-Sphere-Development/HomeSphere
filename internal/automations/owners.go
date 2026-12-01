package automations

import (
	"context"
	"errors"
	"sync"
	"time"

	"smarthome/internal/identity"
	"smarthome/internal/policy"
)

// ownerInfo is what the engine keeps of a rule owner's account.
type ownerInfo struct {
	missing  bool // the account does not exist (any more)
	disabled bool
	admin    bool
}

// readsPlatform reports whether the owner is an enabled administrator, the
// only owners whose rules may react to platform health problems.
func (o ownerInfo) readsPlatform() bool { return !o.missing && !o.disabled && o.admin }

// ownerCache caches owner accounts for decisions on the event loop, which
// must not wait for the database. It is invalidated per user on a
// "user:<id>" policy change and cleared on "role:" changes and lost bus
// events (see Engine.handle and Engine.loop).
type ownerCache struct {
	mu      sync.Mutex
	m       map[string]ownerInfo
	gen     uint64            // bumped when all entries are cleared: a fill started before is dropped
	userGen map[string]uint64 // per user, bumped when that entry is invalidated
	filling map[string]bool   // asynchronous refills in flight
}

// viewCacheTTL bounds how long a cached view decision is used (device moves
// between areas change rights without a policy event).
const viewCacheTTL = time.Minute

// viewEntry is a cached "owner may view capability" decision.
type viewEntry struct {
	ok bool
	at time.Time
}

// ownerTimeout bounds a lookup of an owner account.
const ownerTimeout = 5 * time.Second

// ownerLookup returns the owner account, from the cache or (on a miss) the
// user lookup, filling the cache. A missing account is a result
// (missing), other errors are returned and not cached. Not for the event
// loop.
func (e *Engine) ownerLookup(ctx context.Context, userID string) (ownerInfo, error) {
	c := &e.owners
	c.mu.Lock()
	if info, ok := c.m[userID]; ok {
		c.mu.Unlock()
		return info, nil
	}
	gen, ugen := c.gen, c.userGen[userID]
	c.mu.Unlock()
	sub, err := e.deps.Users.GetSubject(ctx, userID)
	var info ownerInfo
	switch {
	case errors.Is(err, identity.ErrNotFound):
		info.missing = true
	case err != nil:
		return ownerInfo{}, err
	default:
		info = ownerInfo{disabled: sub.Disabled, admin: sub.IsAdmin}
	}
	c.mu.Lock()
	if c.gen == gen && c.userGen[userID] == ugen {
		if c.m == nil {
			c.m = map[string]ownerInfo{}
		}
		c.m[userID] = info
	}
	c.mu.Unlock()
	return info, nil
}

// ownerPeek returns the cached owner account without waiting and without
// starting a refill.
func (e *Engine) ownerPeek(userID string) (ownerInfo, bool) {
	c := &e.owners
	c.mu.Lock()
	defer c.mu.Unlock()
	info, ok := c.m[userID]
	return info, ok
}

// ownerCached returns the cached owner account without waiting; on a miss
// it starts an asynchronous refill and reports ok false (callers fail
// closed).
func (e *Engine) ownerCached(userID string) (ownerInfo, bool) {
	c := &e.owners
	c.mu.Lock()
	defer c.mu.Unlock()
	if info, ok := c.m[userID]; ok {
		return info, true
	}
	e.refillOwnerLocked(userID)
	return ownerInfo{}, false
}

// refillOwnerLocked looks the owner up in the background (once at a time);
// c.mu is held.
func (e *Engine) refillOwnerLocked(userID string) {
	c := &e.owners
	if c.filling[userID] {
		return
	}
	if c.filling == nil {
		c.filling = map[string]bool{}
	}
	c.filling[userID] = true
	e.bg.Add(1)
	go func() {
		defer e.bg.Done()
		ctx, cancel := context.WithTimeout(context.Background(), ownerTimeout)
		defer cancel()
		_, _ = e.ownerLookup(ctx, userID)
		c.mu.Lock()
		delete(c.filling, userID)
		c.mu.Unlock()
	}()
}

// invalidateOwner forgets one owner account (and refills it in the
// background, so the next decision on the loop is not a miss).
func (e *Engine) invalidateOwner(userID string) {
	c := &e.owners
	c.mu.Lock()
	defer c.mu.Unlock()
	// Only this user's fills in flight are stale, not those of others.
	if c.userGen == nil {
		c.userGen = map[string]uint64{}
	}
	c.userGen[userID]++
	_, had := c.m[userID]
	delete(c.m, userID)
	if had {
		e.refillOwnerLocked(userID)
	}
}

// clearOwners forgets all owner accounts and view decisions.
func (e *Engine) clearOwners() {
	c := &e.owners
	c.mu.Lock()
	c.gen++
	c.m = nil
	c.mu.Unlock()
	e.clearViews()
}

// ownerReadsPlatform reports, without waiting, whether the owner of a rule
// is an enabled administrator. It fails closed: an owner not in the cache
// (being looked up) counts as no.
func (e *Engine) ownerReadsPlatform(a Automation) bool {
	info, ok := e.ownerCached(a.OwnerUserID)
	return ok && info.readsPlatform()
}

// viewCached returns a cached decision whether userID may view capID;
// known is false on a miss or an expired entry.
func (e *Engine) viewCached(userID, capID string) (ok, known bool) {
	e.viewMu.Lock()
	defer e.viewMu.Unlock()
	v, found := e.views[userID+"\x00"+capID]
	if !found || e.deps.Clock.Now().Sub(v.at) >= viewCacheTTL {
		return false, false
	}
	return v.ok, true
}

// deviceDisabled reports whether capID belongs to a disabled device (a
// failed lookup counts as no).
func (e *Engine) deviceDisabled(ctx context.Context, capID string) bool {
	off, err := e.deps.Devices.CapabilityDisabled(ctx, capID)
	return err == nil && off
}

// canView reads whether the owner may view capID (as policy.Actor) and
// caches the decision. Not for the event loop.
func (e *Engine) canView(ctx context.Context, userID, capID string) bool {
	actor := policy.Actor{Kind: policy.ActorUser, UserID: userID}
	if info, err := e.ownerLookup(ctx, userID); err != nil || info.missing || info.disabled {
		return false
	}
	e.viewMu.Lock()
	gen := e.viewGen
	e.viewMu.Unlock()
	lv, err := e.deps.Devices.CapabilityLevel(ctx, actor, capID)
	ok := err == nil && lv >= policy.LevelView
	if err == nil {
		e.viewMu.Lock()
		if e.viewGen != gen {
			e.viewMu.Unlock()
			return ok
		}
		if e.views == nil {
			e.views = map[string]viewEntry{}
		}
		e.views[userID+"\x00"+capID] = viewEntry{ok: ok, at: e.deps.Clock.Now()}
		e.viewMu.Unlock()
	}
	return ok
}

func (e *Engine) clearViews() {
	e.viewMu.Lock()
	e.viewGen++
	e.views = nil
	e.viewMu.Unlock()
}
