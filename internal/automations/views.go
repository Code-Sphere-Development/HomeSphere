package automations

import (
	"context"
	"time"

	"smarthome/internal/policy"
)

// systemActor is who every rule acts as: the system, which may see and
// control every capability (a disabled device excepted: it takes no
// commands and is invisible to everybody) and counts as an administrator.
// Rules have no owner and run with these rights; what still limits them
// are the rule's own switch allow_security, the PIN rule of the command
// path, validation and the flapping and failure protections.
var systemActor = policy.Actor{Kind: policy.ActorSystem}

// viewCacheTTL bounds how long a cached view decision is used (a device
// being disabled or enabled changes it without a policy event).
const viewCacheTTL = time.Minute

// viewEntry is a cached "rules may view the capability" decision.
type viewEntry struct {
	ok bool
	at time.Time
}

// viewTimeout bounds a lookup of a view decision in the background.
const viewTimeout = 5 * time.Second

// deviceDisabled reports whether capID belongs to a disabled device (a
// failed lookup counts as no).
func (e *Engine) deviceDisabled(ctx context.Context, capID string) bool {
	off, err := e.deps.Devices.CapabilityDisabled(ctx, capID)
	return err == nil && off
}

// viewCached returns a cached decision whether rules may view capID (the
// event loop must not wait for the database); known is false on a miss or
// an expired entry.
func (e *Engine) viewCached(capID string) (ok, known bool) {
	e.viewMu.Lock()
	defer e.viewMu.Unlock()
	v, found := e.views[capID]
	if !found || e.deps.Clock.Now().Sub(v.at) >= viewCacheTTL {
		return false, false
	}
	return v.ok, true
}

// canView reads whether rules may view capID (as the system: every
// capability that exists and whose device is not disabled) and caches the
// decision. Not for the event loop.
func (e *Engine) canView(ctx context.Context, capID string) bool {
	e.viewMu.Lock()
	gen := e.viewGen
	e.viewMu.Unlock()
	lv, err := e.deps.Devices.CapabilityLevel(ctx, systemActor, capID)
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
		e.views[capID] = viewEntry{ok: ok, at: e.deps.Clock.Now()}
		e.viewMu.Unlock()
	}
	return ok
}

// clearViews forgets all cached view decisions.
func (e *Engine) clearViews() {
	e.viewMu.Lock()
	e.viewGen++
	e.views = nil
	e.viewMu.Unlock()
}
