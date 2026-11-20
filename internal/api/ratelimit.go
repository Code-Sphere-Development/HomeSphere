package api

import (
	"log/slog"
	"math"
	"net/http"
	"net/netip"
	"strconv"
	"sync"
	"time"

	"smarthome/internal/identity"
)

// Rate limiting of the sign-in endpoints (login, MFA, setup, invitations):
// a token bucket per client (IPv4 address, or IPv6 /64 prefix, see
// rateKey) holding login_rate_per_minute attempts and refilling at that
// rate. Buckets live in memory only; a restart forgets them, the
// per-account lockout (identity) does not.
//
// A client that was rejected within the last minute counts as throttled:
// its failed attempts that still get through do not count toward the
// account lockout (identity.IgnoreFailures), so a single address cannot
// keep someone's account locked. Rejections are audited at most once per
// client and minute.

// DefaultLoginRatePerMinute is the default of SettingLoginRatePerMinute.
const DefaultLoginRatePerMinute = 10

// rateLimiterMaxEntries bounds the number of client IPs tracked. Full
// buckets carry no information and are swept first; beyond that the
// least recently seen client is forgotten.
const rateLimiterMaxEntries = 10000

// throttleMemory is how long after its last rejection a client counts as
// throttled, and how often its rejections are audited at most.
const throttleMemory = time.Minute

type bucket struct {
	tokens                    float64
	last                      time.Time
	lastRejected, lastAudited time.Time
}

// rateKey is the rate-limit key of a client address: IPv4 addresses (also
// IPv4-mapped IPv6) as they are, IPv6 addresses by their /64 prefix (one
// subscriber line usually gets a whole /64). Unparsable values are used
// as given.
func rateKey(ip string) string {
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return ip
	}
	a = a.Unmap()
	if a.Is4() {
		return a.String()
	}
	return netip.PrefixFrom(a.WithZone(""), 64).Masked().String()
}

type rateLimiter struct {
	now        func() time.Time
	maxEntries int

	mu        sync.Mutex
	buckets   map[string]*bucket
	lastSweep time.Time
}

func newRateLimiter(now func() time.Time) *rateLimiter {
	if now == nil {
		now = time.Now
	}
	return &rateLimiter{now: now, maxEntries: rateLimiterMaxEntries, buckets: map[string]*bucket{}}
}

// allow takes one attempt from key's bucket of perMinute capacity. If
// none is left, it returns false, how long until the next one, and
// whether this rejection should be audited (the first in throttleMemory).
func (l *rateLimiter) allow(key string, perMinute int) (ok bool, wait time.Duration, audit bool) {
	if perMinute < 1 {
		perMinute = 1
	}
	capacity := float64(perMinute)
	perSecond := capacity / 60
	now := l.now()
	l.mu.Lock()
	defer l.mu.Unlock()
	if now.Sub(l.lastSweep) >= time.Minute {
		l.sweep(now, capacity, perSecond)
	}
	b, ok := l.buckets[key]
	if !ok {
		if len(l.buckets) >= l.maxEntries {
			l.sweep(now, capacity, perSecond)
			if len(l.buckets) >= l.maxEntries {
				l.evictOldest()
			}
		}
		b = &bucket{tokens: capacity, last: now}
		l.buckets[key] = b
	}
	if el := now.Sub(b.last).Seconds(); el > 0 {
		b.tokens = math.Min(capacity, b.tokens+el*perSecond)
	}
	b.last = now
	if b.tokens >= 1 {
		b.tokens--
		return true, 0, false
	}
	b.lastRejected = now
	if now.Sub(b.lastAudited) >= throttleMemory {
		b.lastAudited, audit = now, true
	}
	wait = time.Duration((1 - b.tokens) / perSecond * float64(time.Second))
	return false, wait, audit
}

// throttled reports whether key was rejected within throttleMemory.
func (l *rateLimiter) throttled(key string) bool {
	now := l.now()
	l.mu.Lock()
	defer l.mu.Unlock()
	b, ok := l.buckets[key]
	return ok && !b.lastRejected.IsZero() && now.Sub(b.lastRejected) < throttleMemory
}

// sweep drops buckets that have refilled completely.
func (l *rateLimiter) sweep(now time.Time, capacity, perSecond float64) {
	l.lastSweep = now
	for k, b := range l.buckets {
		if b.tokens+now.Sub(b.last).Seconds()*perSecond >= capacity && now.Sub(b.lastRejected) >= throttleMemory {
			delete(l.buckets, k)
		}
	}
}

func (l *rateLimiter) evictOldest() {
	var oldestKey string
	var oldest time.Time
	for k, b := range l.buckets {
		if oldestKey == "" || b.last.Before(oldest) {
			oldestKey, oldest = k, b.last
		}
	}
	delete(l.buckets, oldestKey)
}

func (l *rateLimiter) size() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.buckets)
}

func (s *server) loginRatePerMinute(r *http.Request) int {
	n, err := s.deps.Settings.GetInt(r.Context(), SettingLoginRatePerMinute)
	if err != nil || n < 1 {
		if err != nil {
			slog.Warn("api: login rate unreadable, using default", "err", err)
		}
		return DefaultLoginRatePerMinute
	}
	return n
}

// failureCounting says whether failed sign-in attempts of this request
// count toward the account lockout: not while its client is throttled.
func (s *server) failureCounting(r *http.Request) identity.FailureCounting {
	if s.limiter.throttled(rateKey(ClientIP(r.Context()))) {
		return identity.IgnoreFailures
	}
	return identity.CountFailures
}

// rateLimit rejects a client's attempts beyond login_rate_per_minute with
// 429 rate_limited and Retry-After.
func (s *server) rateLimit(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		ok, wait, audit := s.limiter.allow(rateKey(ClientIP(ctx)), s.loginRatePerMinute(r))
		if !ok {
			if audit {
				s.record(ctx, securityEntry(anonymousActor(""), "auth.rate_limited", "client", "", "",
					map[string]any{"ip": ClientIP(ctx), "route": routePattern(r)}, CodeRateLimited))
			}
			w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(wait.Seconds()))))
			writeError(w, http.StatusTooManyRequests, CodeRateLimited, "too many attempts, try again later")
			return
		}
		next.ServeHTTP(w, r)
	})
}
