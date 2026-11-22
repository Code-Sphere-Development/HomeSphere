package apps

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"sync"
	"time"

	"smarthome/internal/dashboards"
	"smarthome/internal/policy"
)

// SessionChecker resolves a platform session token to its subject. false
// means the session is invalid or expired, or the user is disabled.
type SessionChecker interface {
	Subject(ctx context.Context, sessionToken string) (policy.Subject, bool)
}

// AccessChecker decides whether a subject may open a dashboard or app.
// *dashboards.Service satisfies it.
type AccessChecker interface {
	CanOpen(ctx context.Context, kind, id string, sub policy.Subject) bool
}

type ticket struct {
	appID        string
	sessionToken string
	userID       string
	expires      time.Time
}

type appSession struct {
	appID        string
	sessionToken string
	userID       string
	lastSeen     time.Time
	lastCheck    time.Time
}

// Auth issues single-use tickets and the app sessions they are redeemed
// for. App sessions are rechecked against the platform session and the
// user's right to open the app at most every RecheckTTL.
type Auth struct {
	TicketTTL  time.Duration
	IdleTTL    time.Duration
	RecheckTTL time.Duration

	sessions SessionChecker
	access   AccessChecker
	clock    func() time.Time

	mu      sync.Mutex
	tickets map[string]ticket     // keyed by SHA-256 of the ticket
	appSess map[string]appSession // keyed by SHA-256 of the app session token
}

// NewAuth builds an Auth with the default lifetimes.
func NewAuth(sessions SessionChecker, access AccessChecker, clock func() time.Time) *Auth {
	return &Auth{
		TicketTTL:  60 * time.Second,
		IdleTTL:    12 * time.Hour,
		RecheckTTL: 10 * time.Second,
		sessions:   sessions,
		access:     access,
		clock:      clock,
		tickets:    map[string]ticket{},
		appSess:    map[string]appSession{},
	}
}

func randomToken() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic("apps: crypto/rand failed: " + err.Error())
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

func hashToken(t string) string {
	sum := sha256.Sum256([]byte(t))
	return hex.EncodeToString(sum[:])
}

// sweep drops expired tickets and idle sessions. Caller holds mu.
func (a *Auth) sweep(now time.Time) {
	for k, t := range a.tickets {
		if !now.Before(t.expires) {
			delete(a.tickets, k)
		}
	}
	for k, s := range a.appSess {
		if now.Sub(s.lastSeen) >= a.IdleTTL {
			delete(a.appSess, k)
		}
	}
}

// IssueTicket creates a single-use ticket for opening appID on behalf of
// the given platform session.
func (a *Auth) IssueTicket(appID, sessionToken, userID string) string {
	tk := randomToken()
	now := a.clock()
	a.mu.Lock()
	defer a.mu.Unlock()
	a.sweep(now)
	a.tickets[hashToken(tk)] = ticket{
		appID:        appID,
		sessionToken: sessionToken,
		userID:       userID,
		expires:      now.Add(a.TicketTTL),
	}
	return tk
}

// Redeem exchanges a ticket for an app session. A ticket works once, only
// for the app it was issued for and only until it expires.
//
// presentedSession is the platform session cookie the redeeming browser
// sent, if any. When it is non-empty it must be the session the ticket was
// issued for. A ticket leaked from a URL can then only be redeemed in a
// browser without a platform session or in the issuing user's own browser.
// An empty value is accepted because in hostname mode the platform cookie
// never reaches the app host. Either way the first Check revalidates the
// session and the right.
func (a *Auth) Redeem(appID, tk, presentedSession string) (string, bool) {
	now := a.clock()
	key := hashToken(tk)
	a.mu.Lock()
	defer a.mu.Unlock()
	t, found := a.tickets[key]
	if !found {
		return "", false
	}
	delete(a.tickets, key) // single use, even when the checks below fail
	if t.appID != appID || !now.Before(t.expires) {
		return "", false
	}
	if presentedSession != "" && subtle.ConstantTimeCompare([]byte(presentedSession), []byte(t.sessionToken)) != 1 {
		return "", false
	}
	sess := randomToken()
	a.appSess[hashToken(sess)] = appSession{
		appID:        appID,
		sessionToken: t.sessionToken,
		userID:       t.userID,
		lastSeen:     now, // lastCheck stays zero: the first Check verifies
	}
	return sess, true
}

// Check reports whether the app session is valid for appID. A positive
// result is cached for RecheckTTL; a failed recheck deletes the session.
func (a *Auth) Check(ctx context.Context, appID, token string) bool {
	now := a.clock()
	key := hashToken(token)
	a.mu.Lock()
	a.sweep(now)
	s, found := a.appSess[key]
	if !found || s.appID != appID {
		a.mu.Unlock()
		return false
	}
	if now.Sub(s.lastCheck) < a.RecheckTTL {
		s.lastSeen = now
		a.appSess[key] = s
		a.mu.Unlock()
		return true
	}
	a.mu.Unlock()

	// Recheck without holding the lock: the checkers may hit the database.
	sub, ok := a.sessions.Subject(ctx, s.sessionToken)
	if ok {
		ok = a.access.CanOpen(ctx, dashboards.KindApp, appID, sub)
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	if !ok {
		delete(a.appSess, key)
		return false
	}
	if cur, still := a.appSess[key]; still {
		cur.lastSeen = now
		cur.lastCheck = now
		a.appSess[key] = cur
		return true
	}
	return false // revoked while rechecking
}

// Revoke ends an app session.
func (a *Auth) Revoke(token string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.appSess, hashToken(token))
}
