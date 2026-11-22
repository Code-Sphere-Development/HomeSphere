package api

import (
	"log/slog"
	"math"
	"net/http"
	"net/netip"
	"strconv"
	"sync"
	"time"
)

// Rate limiting of the sign-in endpoints (login, MFA, setup, invitations):
// a token bucket per client (IPv4 address, or IPv6 /64 prefix, see
// rateKey) holding login_rate_per_minute attempts and refilling at that
// rate. Buckets live in memory only; a restart forgets them, the
// per-account lockout (identity) does not.
//
// A client that was rejected counts as throttled for a minute after its
// last rejection: every attempt in that time is rejected too, without
// checking anything, even if its bucket has refilled. Rejections are
// audited at most once per client and minute. (Locking someone out through
// the account lock is answered by trusted clients, see
// identity.ErrAccountLocked.)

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
// none is left, or key is throttled, it returns false, how long the client
// stays throttled, and whether this rejection should be audited (the
// first in throttleMemory).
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
	throttled := !b.lastRejected.IsZero() && now.Sub(b.lastRejected) < throttleMemory
	if !throttled && b.tokens >= 1 {
		b.tokens--
		return true, 0, false
	}
	b.lastRejected = now
	if now.Sub(b.lastAudited) >= throttleMemory {
		b.lastAudited, audit = now, true
	}
	return false, throttleMemory, audit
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

// rateLimit rejects a client's attempts beyond login_rate_per_minute with
// 429 rate_limited and Retry-After.
func (s *server) rateLimit(next http.Handler) http.Handler { return s.rateLimitIn("")(next) }

// rateLimitIn is rateLimit with a bucket of its own (key suffix bucket), so
// an endpoint that is not a sign-in attempt neither consumes nor is
// starved by the sign-in budget of the client's address.
func (s *server) rateLimitIn(bucket string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler { return s.limit(bucket, next) }
}

func (s *server) limit(bucket string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		key := rateKey(ClientIP(ctx))
		if bucket != "" {
			key += "|" + bucket
		}
		s.limitBy(w, r, key, next, func() {
			s.record(ctx, securityEntry(anonymousActor(""), "auth.rate_limited", "client", "", "",
				map[string]any{"ip": ClientIP(ctx), "route": routePattern(r)}, CodeRateLimited))
		})
	})
}

// rateLimitUser limits a signed-in user's requests in a bucket of their
// own (key bucket:userID): users behind one address do not starve each
// other, and neither touches the sign-in budget of the address. For
// session-only routes; rejections are audited as notify.rate_limited.
func (s *server) rateLimitUser(bucket string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx := r.Context()
			a := authFrom(ctx)
			if a == nil || a.user.ID == "" {
				// Not reachable behind requireSession; refuse rather than
				// share a bucket.
				writeError(w, http.StatusUnauthorized, CodeUnauthenticated, "authentication required")
				return
			}
			s.limitBy(w, r, bucket+":"+a.user.ID, next, func() {
				s.record(ctx, securityEntry(a.auditActor(), "notify.rate_limited", "user", a.user.ID, a.user.DisplayName,
					map[string]any{"ip": ClientIP(ctx), "route": routePattern(r)}, CodeRateLimited))
			})
		})
	}
}

// limitBy serves next unless the bucket key is used up: then it answers 429
// rate_limited with Retry-After and calls audit (once per run of
// rejections).
func (s *server) limitBy(w http.ResponseWriter, r *http.Request, key string, next http.Handler, audit func()) {
	ok, wait, doAudit := s.limiter.allow(key, s.loginRatePerMinute(r))
	if !ok {
		if doAudit {
			audit()
		}
		w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(wait.Seconds()))))
		writeError(w, http.StatusTooManyRequests, CodeRateLimited, "too many attempts, try again later")
		return
	}
	next.ServeHTTP(w, r)
}
