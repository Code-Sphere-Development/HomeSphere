package mqtt

import (
	"net"
	"sync"
	"time"
)

// Sign-in throttling of the broker. Verifying an external password costs
// an Argon2id run (64 MiB), so unauthenticated clients must not be able to
// start many at once or to try passwords without limit:
//   - at most maxVerifications run at the same time; further attempts are
//     rejected at once (the client retries),
//   - a remote IP and a username are rejected without any verification once
//     they failed maxFailuresPerIP / maxFailuresPerUser times within
//     failureWindow.
const (
	maxVerifications   = 3
	maxFailuresPerIP   = 10
	maxFailuresPerUser = 20
	failureWindow      = time.Minute
	failureMaxEntries  = 10000
	// maxClients caps simultaneous connections.
	maxClients = 256
)

type failureEntry struct {
	count int
	start time.Time
}

// failureLimiter counts failures per key within a fixed window.
type failureLimiter struct {
	mu      sync.Mutex
	limit   int
	entries map[string]*failureEntry
}

func newFailureLimiter(limit int) *failureLimiter {
	return &failureLimiter{limit: limit, entries: map[string]*failureEntry{}}
}

// blocked reports whether key has used up its failures in the window.
func (l *failureLimiter) blocked(key string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	e := l.entries[key]
	if e == nil {
		return false
	}
	if now.Sub(e.start) >= failureWindow {
		delete(l.entries, key)
		return false
	}
	return e.count >= l.limit
}

// fail records a failure of key.
func (l *failureLimiter) fail(key string, now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	e := l.entries[key]
	if e == nil || now.Sub(e.start) >= failureWindow {
		if e == nil && len(l.entries) >= failureMaxEntries {
			for k, v := range l.entries { // sweep expired, then (if still full) one arbitrary entry
				if now.Sub(v.start) >= failureWindow {
					delete(l.entries, k)
				}
			}
			for k := range l.entries {
				if len(l.entries) < failureMaxEntries {
					break
				}
				delete(l.entries, k)
			}
		}
		e = &failureEntry{start: now}
		l.entries[key] = e
	}
	e.count++
}

// remoteIP is the IP of a "host:port" remote address.
func remoteIP(remote string) string {
	if h, _, err := net.SplitHostPort(remote); err == nil {
		return h
	}
	return remote
}
