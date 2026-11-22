package webpush

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"smarthome/internal/notify"
	"smarthome/internal/secrets"
	"smarthome/internal/store"
)

func b64(t *testing.T, s string) []byte {
	t.Helper()
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// TestEncryptRFC8291Vector is the example of RFC 8291 section 5 / appendix A.
func TestEncryptRFC8291Vector(t *testing.T) {
	plaintext := []byte("When I grow up, I want to be a watermelon")
	as, err := ecdh.P256().NewPrivateKey(b64(t, "yfWPiYE-n46HLnH0KqZOF1fJJU3MYrct3AELtAQ-oRw"))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := base64.RawURLEncoding.EncodeToString(as.PublicKey().Bytes()),
		"BP4z9KsN6nGRTbVYI_c7VJSPQTBtkgcy27mlmlMoZIIgDll6e3vCYLocInmYWAmS6TlzAC8wEqKK6PBru3jl7A8"; got != want {
		t.Fatalf("as_public %s", got)
	}
	uaPublic := b64(t, "BCVxsr7N_eNgVRqvHtD0zTZsEc6-VV-JvLexhqUzORcxaOzi6-AYWXvTBHm4bjyPjs7Vd8pZGH6SRpkNtoIAiw4")
	auth := b64(t, "BTBZMqHH6r4Tts7J_aSIgg")
	salt := b64(t, "DGv6ra1nlYgDCS1FRnbzlw")
	want := "DGv6ra1nlYgDCS1FRnbzlwAAEABBBP4z9KsN6nGRTbVYI_c7VJSPQTBtkgcy27ml" +
		"mlMoZIIgDll6e3vCYLocInmYWAmS6TlzAC8wEqKK6PBru3jl7A_yl95bQpu6cVPT" +
		"pK4Mqgkf1CXztLVBSt2Ks3oZwbuwXPXLWyouBWLVWGNWQexSgSxsj_Qulcy4a-fN"
	got, err := encrypt(plaintext, uaPublic, auth, as, salt)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, b64(t, want)) {
		t.Fatalf("body\n got %s\nwant %s", base64.RawURLEncoding.EncodeToString(got), want)
	}
	if len(got) != headerLen+len(plaintext)+1+16 {
		t.Fatalf("length %d", len(got))
	}
}

func TestEncryptLimitsAndKeys(t *testing.T) {
	ua, _ := ecdh.P256().GenerateKey(rand.Reader)
	auth := make([]byte, 16)
	if _, err := Encrypt(make([]byte, MaxPayload), ua.PublicKey().Bytes(), auth); err != nil {
		t.Fatalf("max payload: %v", err)
	}
	body, _ := Encrypt(make([]byte, MaxPayload), ua.PublicKey().Bytes(), auth)
	if len(body) != RecordSize {
		t.Fatalf("full record is %d bytes", len(body))
	}
	if _, err := Encrypt(make([]byte, MaxPayload+1), ua.PublicKey().Bytes(), auth); !errors.Is(err, ErrPayloadTooLarge) {
		t.Fatalf("too large: %v", err)
	}
	if _, err := Encrypt([]byte("x"), ua.PublicKey().Bytes(), auth[:8]); err == nil {
		t.Fatal("short auth accepted")
	}
	bad := ua.PublicKey().Bytes()
	bad[40] ^= 0xff // off the curve
	if _, err := Encrypt([]byte("x"), bad, auth); err == nil {
		t.Fatal("point off the curve accepted")
	}
}

func TestVAPIDJWT(t *testing.T) {
	k, err := GenerateKeys()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1_700_000_000, 0)
	jwt, err := k.JWT("https://push.example.net:8443/push/abc", "mailto:admin@example.org", now, 48*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	claims, err := VerifyJWT(jwt, &k.priv.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	if claims["aud"] != "https://push.example.net:8443" || claims["sub"] != "mailto:admin@example.org" {
		t.Fatalf("claims %v", claims)
	}
	if exp := int64(claims["exp"].(float64)); exp != now.Add(MaxJWTLifetime).Unix() {
		t.Fatalf("exp %d: lifetime must be capped to 12 h", exp)
	}
	other, _ := GenerateKeys()
	if _, err := VerifyJWT(jwt, &other.priv.PublicKey); err == nil {
		t.Fatal("verified with a foreign key")
	}
	hdr, _ := base64.RawURLEncoding.DecodeString(strings.Split(jwt, ".")[0])
	if string(hdr) != `{"alg":"ES256","typ":"JWT"}` {
		t.Fatalf("header %s", hdr)
	}
	authz, err := k.Authorization("https://push.example.net/x", DefaultSubject, now)
	if err != nil || !strings.HasPrefix(authz, "vapid t=") || !strings.HasSuffix(authz, ", k="+k.PublicKey()) {
		t.Fatalf("authorization %q %v", authz, err)
	}
	// Persisting: the scalar restores the same pair.
	raw, _ := k.Marshal()
	k2, err := ParseKeys(raw)
	if err != nil || k2.PublicKey() != k.PublicKey() {
		t.Fatalf("round trip: %v", err)
	}
}

func TestEndpointSSRFGuard(t *testing.T) {
	blocked := []string{
		"127.0.0.1", "127.9.9.9", "::1", "10.0.0.1", "172.16.5.4", "192.168.1.1", "169.254.169.254", "0.0.0.0", "::",
		"224.0.0.1", "ff02::1", "100.64.0.1", "100.127.255.254", "fe80::1", "fc00::1", "fd12:3456::1",
		"::ffff:127.0.0.1", "::ffff:10.1.2.3", "::ffff:100.64.0.1", "::ffff:169.254.169.254", "64:ff9b::7f00:1", "2002:7f00:1::1",
		"255.255.255.255", "198.18.0.1",
	}
	for _, s := range blocked {
		if !Blocked(netip.MustParseAddr(s)) {
			t.Errorf("%s not blocked", s)
		}
	}
	for _, s := range []string{"8.8.8.8", "100.63.255.255", "100.128.0.1", "2606:4700:4700::1111", "::ffff:8.8.8.8"} {
		if Blocked(netip.MustParseAddr(s)) {
			t.Errorf("%s blocked", s)
		}
	}
	resolver := map[string][]netip.Addr{
		"push.example.net":  {netip.MustParseAddr("93.184.216.34")},
		"evil.example.net":  {netip.MustParseAddr("93.184.216.34"), netip.MustParseAddr("10.0.0.5")},
		"local.example.net": {netip.MustParseAddr("127.0.0.1")},
	}
	g := &Guard{Lookup: func(_ context.Context, h string) ([]netip.Addr, error) {
		if a, ok := resolver[h]; ok {
			return a, nil
		}
		return nil, errors.New("nxdomain")
	}}
	ok := []string{"https://push.example.net/p/1", "https://8.8.8.8/x", "https://[2606:4700:4700::1111]:8443/x"}
	for _, u := range ok {
		if err := g.Check(context.Background(), u); err != nil {
			t.Errorf("%s: %v", u, err)
		}
	}
	bad := []string{
		"http://push.example.net/p", "ftp://push.example.net/", "https:///x", "push.example.net/x", "https://user:pw@push.example.net/x",
		"https://evil.example.net/x", "https://local.example.net/x", "https://unknown.example.net/x", "https://127.0.0.1/x",
		"https://[::1]/x", "https://[::ffff:127.0.0.1]/x", "https://169.254.169.254/latest", "https://100.64.1.1/x", "https://0.0.0.0/x",
	}
	for _, u := range bad {
		if err := g.Check(context.Background(), u); !errors.Is(err, ErrBlockedEndpoint) {
			t.Errorf("%s: %v", u, err)
		}
	}
}

// pushServer is an httptest TLS server on 127.0.0.1 acting as push service.
type pushServer struct {
	*httptest.Server
	mu      sync.Mutex
	status  int
	headers http.Header
	body    []byte
	hits    int
	delay   time.Duration
}

func newPushServer(t *testing.T, status int) *pushServer {
	t.Helper()
	ps := &pushServer{status: status}
	ps.Server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var buf bytes.Buffer
		_, _ = buf.ReadFrom(r.Body)
		ps.mu.Lock()
		ps.hits++
		ps.headers, ps.body = r.Header.Clone(), buf.Bytes()
		st, delay := ps.status, ps.delay
		ps.mu.Unlock()
		time.Sleep(delay)
		w.WriteHeader(st)
	}))
	t.Cleanup(ps.Close)
	return ps
}

func (ps *pushServer) setDelay(d time.Duration) { ps.mu.Lock(); ps.delay = d; ps.mu.Unlock() }

func (ps *pushServer) setStatus(s int) { ps.mu.Lock(); ps.status = s; ps.mu.Unlock() }

// testGuard lets the loopback test servers through (tests only).
func testGuard(ps *pushServer) (*Guard, *http.Client) {
	pool := x509.NewCertPool()
	pool.AddCert(ps.Certificate())
	g := &Guard{Allow: func(a netip.Addr) bool { return a.IsLoopback() }}
	return g, g.Client(&tls.Config{RootCAs: pool}, 5*time.Second)
}

func newBrowserKeys(t *testing.T) (p256dh, auth string) {
	t.Helper()
	ua, _ := ecdh.P256().GenerateKey(rand.Reader)
	a := make([]byte, 16)
	_, _ = rand.Read(a)
	return base64.RawURLEncoding.EncodeToString(ua.PublicKey().Bytes()), base64.RawURLEncoding.EncodeToString(a)
}

func TestSendHeadersAndErrors(t *testing.T) {
	ps := newPushServer(t, http.StatusCreated)
	g, c := testGuard(ps)
	keys, _ := GenerateKeys()
	s := &Sender{Keys: keys, Client: c, Guard: g, Subject: func() string { return "mailto:a@example.org" }}
	p, a := newBrowserKeys(t)
	sub := Subscription{Endpoint: ps.URL + "/push/1", P256dh: p, Auth: a}
	if err := s.Send(context.Background(), sub, []byte(`{"x":1}`), UrgencyHigh, 90*time.Second); err != nil {
		t.Fatal(err)
	}
	h := ps.headers
	if h.Get("TTL") != "90" || h.Get("Urgency") != "high" || h.Get("Content-Encoding") != "aes128gcm" {
		t.Fatalf("headers %v", h)
	}
	authz := h.Get("Authorization")
	jwt := strings.TrimSuffix(strings.TrimPrefix(authz, "vapid t="), ", k="+keys.PublicKey())
	claims, err := VerifyJWT(jwt, &keys.priv.PublicKey)
	if err != nil || claims["aud"] != ps.URL || claims["sub"] != "mailto:a@example.org" {
		t.Fatalf("authorization %q: %v %v", authz, claims, err)
	}
	if len(ps.body) != headerLen+len(`{"x":1}`)+1+16 {
		t.Fatalf("body length %d", len(ps.body))
	}
	ps.setStatus(http.StatusBadGateway)
	var se *StatusError
	if err := s.Send(context.Background(), sub, []byte("x"), UrgencyLow, time.Minute); !errors.As(err, &se) || se.Status != 502 {
		t.Fatalf("502: %v", err)
	}
	// Redirects are not followed (they could lead inside).
	hits := 0
	redir := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		http.Redirect(w, r, "/elsewhere", http.StatusFound)
	}))
	defer redir.Close()
	rps := &pushServer{Server: redir}
	g2, c2 := testGuard(rps)
	s2 := &Sender{Keys: keys, Client: c2, Guard: g2}
	if err := s2.Send(context.Background(), Subscription{Endpoint: redir.URL, P256dh: p, Auth: a}, []byte("x"), UrgencyLow, time.Minute); !errors.As(err, &se) || se.Status != 302 || hits != 1 {
		t.Fatalf("redirect: %v hits %d", err, hits)
	}
	// 404 and 410 mean gone.
	for _, st := range []int{404, 410} {
		ps.setStatus(st)
		if err := s.Send(context.Background(), sub, []byte("x"), UrgencyLow, time.Minute); !errors.Is(err, ErrGone) {
			t.Fatalf("%d: %v", st, err)
		}
	}
}

// TestDialerBlocksActualAddress: even if the name check passed (DNS
// rebinding), the dialer refuses a blocked address.
func TestDialerBlocksActualAddress(t *testing.T) {
	ps := newPushServer(t, 201)
	pool := x509.NewCertPool()
	pool.AddCert(ps.Certificate())
	g := &Guard{} // loopback not allowed
	c := g.Client(&tls.Config{RootCAs: pool}, 5*time.Second)
	keys, _ := GenerateKeys()
	// The check at send time passes through a Guard that is blind (rebinding
	// answered a public address while the name check ran).
	blind := &Guard{Lookup: func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("93.184.216.34")}, nil
	}}
	s := &Sender{Keys: keys, Client: c, Guard: blind}
	p, a := newBrowserKeys(t)
	err := s.Send(context.Background(), Subscription{Endpoint: strings.Replace(ps.URL, "127.0.0.1", "localhost", 1), P256dh: p, Auth: a}, []byte("x"), UrgencyLow, time.Minute)
	if err == nil || ps.hits != 0 || !strings.Contains(err.Error(), "not allowed") {
		t.Fatalf("dial to loopback: %v (hits %d)", err, ps.hits)
	}
	// The check at send time itself refuses a blocked literal.
	s.Guard = g
	if err := s.Send(context.Background(), Subscription{Endpoint: ps.URL, P256dh: p, Auth: a}, []byte("x"), UrgencyLow, time.Minute); !errors.Is(err, ErrBlockedEndpoint) {
		t.Fatalf("send-time check: %v", err)
	}
}

type svcEnv struct {
	*Service
	db  *store.DB
	ps  *pushServer
	box *secrets.Box
}

func newSvc(t *testing.T) *svcEnv {
	t.Helper()
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "db.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := store.Migrate(db); err != nil {
		t.Fatal(err)
	}
	box, err := secrets.LoadOrCreate(filepath.Join(dir, "secret.key"))
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range []string{"anna", "bob"} {
		if _, err := db.Exec(`INSERT INTO users(id, username, display_name, kind, created_at) VALUES (?,?,?,'person','2026-01-01T00:00:00Z')`, u, u, u); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`INSERT INTO clients(id, user_id, name, created_at, last_seen_at) VALUES (?,?,?,'2026-01-01T00:00:00Z','2026-01-01T00:00:00Z')`,
			"c-"+u, u, u); err != nil {
			t.Fatal(err)
		}
	}
	ps := newPushServer(t, 201)
	g, c := testGuard(ps)
	svc, err := NewService(context.Background(), Config{DB: db, Box: box, Guard: g, Client: c})
	if err != nil {
		t.Fatal(err)
	}
	return &svcEnv{Service: svc, db: db, ps: ps, box: box}
}

func (e *svcEnv) sub(t *testing.T, user, path string) Subscription {
	t.Helper()
	p, a := newBrowserKeys(t)
	s, err := e.Subscribe(context.Background(), user, "c-"+user, e.ps.URL+path, p, a)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestVAPIDKeyPersistedSealed(t *testing.T) {
	e := newSvc(t)
	var pub, sealed string
	if err := e.db.QueryRow(`SELECT public_key, private_sealed FROM push_vapid WHERE id = 1`).Scan(&pub, &sealed); err != nil {
		t.Fatal(err)
	}
	raw, _ := e.keys.Marshal()
	if pub != e.PublicKey() || !strings.HasPrefix(sealed, "v1:") || strings.Contains(sealed, base64.StdEncoding.EncodeToString(raw)) {
		t.Fatalf("stored %q / %q", pub, sealed)
	}
	// A restart loads the same pair.
	again, err := NewService(context.Background(), Config{DB: e.db, Box: e.box})
	if err != nil || again.PublicKey() != e.PublicKey() {
		t.Fatalf("reload: %v", err)
	}
	// An unreadable key (other installation) is replaced; subscriptions go.
	e.sub(t, "anna", "/a")
	if _, err := e.db.Exec(`UPDATE push_vapid SET private_sealed = 'v1:AAAA'`); err != nil {
		t.Fatal(err)
	}
	fresh, err := NewService(context.Background(), Config{DB: e.db, Box: e.box})
	if err != nil || fresh.PublicKey() == e.PublicKey() {
		t.Fatalf("replace: %v", err)
	}
	if l, _ := fresh.List(context.Background(), "anna"); len(l) != 0 {
		t.Fatalf("subscriptions of the old key survived: %v", l)
	}
}

func TestSubscriptionsOwnOnlyAndValidation(t *testing.T) {
	e := newSvc(t)
	ctx := context.Background()
	a := e.sub(t, "anna", "/a")
	e.sub(t, "bob", "/b")
	if l, _ := e.List(ctx, "anna"); len(l) != 1 || l[0].ID != a.ID || l[0].ClientID != "c-anna" {
		t.Fatalf("anna's list %v", l)
	}
	if err := e.Delete(ctx, "bob", a.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("bob deletes anna's: %v", err)
	}
	if err := e.SendTest(ctx, "bob", a.ID, "t", "b"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("bob tests anna's: %v", err)
	}
	if err := e.Delete(ctx, "anna", "nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown: %v", err)
	}
	if err := e.Delete(ctx, "anna", a.ID); err != nil {
		t.Fatal(err)
	}
	// The same user re-subscribing updates in place; another user's endpoint
	// is a conflict and stays untouched (no takeover).
	p, au := newBrowserKeys(t)
	first, _ := e.Subscribe(ctx, "anna", "c-anna", e.ps.URL+"/same", p, au)
	p2, au2 := newBrowserKeys(t)
	again, err := e.Subscribe(ctx, "anna", "c-anna", e.ps.URL+"/same", p2, au2)
	if err != nil || again.ID != first.ID || again.P256dh != p2 {
		t.Fatalf("update in place: %v %v", again, err)
	}
	if _, err := e.db.Exec(`UPDATE push_subscriptions SET failures = 3 WHERE id = ?`, first.ID); err != nil {
		t.Fatal(err)
	}
	p3, au3 := newBrowserKeys(t)
	if _, err := e.Subscribe(ctx, "bob", "c-bob", e.ps.URL+"/same", p3, au3); !errors.Is(err, ErrConflict) {
		t.Fatalf("takeover: %v", err)
	}
	l, _ := e.List(ctx, "anna")
	var kept Subscription
	for _, x := range l {
		if x.ID == first.ID {
			kept = x
		}
	}
	if kept.UserID != "anna" || kept.P256dh != p2 || kept.Auth != au2 || kept.Failures != 3 || kept.ClientID != "c-anna" {
		t.Fatalf("anna's row changed by bob's attempt: %+v", kept)
	}
	if lb, _ := e.List(ctx, "bob"); len(lb) != 1 {
		t.Fatalf("bob got the endpoint: %v", lb)
	}
	// Validation.
	if _, err := e.Subscribe(ctx, "anna", "c-anna", "http://example.org/x", p, au); !errors.Is(err, ErrInvalid) {
		t.Fatalf("http: %v", err)
	}
	if _, err := e.Subscribe(ctx, "anna", "c-anna", e.ps.URL+"/k", "AAAA", au); !errors.Is(err, ErrInvalid) {
		t.Fatalf("bad key: %v", err)
	}
	if _, err := e.Subscribe(ctx, "anna", "c-anna", e.ps.URL+"/k", p, "AAAA"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("bad auth: %v", err)
	}
	strict := &Guard{}
	e.cfg.Guard = strict
	if _, err := e.Subscribe(ctx, "anna", "c-anna", e.ps.URL+"/k", p, au); !errors.Is(err, ErrInvalid) || !errors.Is(err, ErrBlockedEndpoint) {
		t.Fatalf("loopback in production: %v", err)
	}
	e.cfg.Guard = &Guard{Allow: func(a netip.Addr) bool { return a.IsLoopback() }}
	for i := 0; i < MaxPerUser-1; i++ {
		if _, err := e.Subscribe(ctx, "anna", "c-anna", e.ps.URL+"/many/"+string(rune('a'+i)), p, au); err != nil {
			t.Fatalf("%d: %v", i, err)
		}
	}
	if _, err := e.Subscribe(ctx, "anna", "c-anna", e.ps.URL+"/one-too-many", p, au); !errors.Is(err, ErrLimit) {
		t.Fatalf("limit: %v", err)
	}
}

func TestSendDeletesGoneSubscription(t *testing.T) {
	e := newSvc(t)
	ctx := context.Background()
	a := e.sub(t, "anna", "/a")
	e.ps.setStatus(http.StatusGone)
	err := e.Deliver(ctx, "anna", notify.Delivered{ID: "n1", Level: notify.LevelWarning, Title: "T", Body: "B"})
	if err != nil {
		t.Fatalf("a gone subscription is no delivery error: %v", err)
	}
	if l, _ := e.List(ctx, "anna"); len(l) != 0 {
		t.Fatalf("gone subscription kept: %v (%s)", l, a.ID)
	}
	// 404 as well, via the test push.
	b := e.sub(t, "anna", "/b")
	e.ps.setStatus(http.StatusNotFound)
	if err := e.SendTest(ctx, "anna", b.ID, "t", "b"); !errors.Is(err, ErrGone) {
		t.Fatalf("test push: %v", err)
	}
	if l, _ := e.List(ctx, "anna"); len(l) != 0 {
		t.Fatalf("404 subscription kept: %v", l)
	}
}

func TestDeliverMapsLevelCountsFailures(t *testing.T) {
	e := newSvc(t)
	ctx := context.Background()
	e.sub(t, "anna", "/a")
	e.sub(t, "bob", "/b")
	for level, want := range map[string][2]string{
		notify.LevelCritical: {"high", "3600"}, notify.LevelWarning: {"normal", "1800"}, notify.LevelInfo: {"low", "600"},
	} {
		if err := e.Deliver(ctx, "anna", notify.Delivered{ID: "n", Level: level, Title: "T"}); err != nil {
			t.Fatal(err)
		}
		if h := e.ps.headers; h.Get("Urgency") != want[0] || h.Get("TTL") != want[1] {
			t.Fatalf("%s: urgency %s ttl %s", level, h.Get("Urgency"), h.Get("TTL"))
		}
	}
	// Only the user's own subscriptions are pushed to.
	e.ps.mu.Lock()
	before := e.ps.hits
	e.ps.mu.Unlock()
	if err := e.Deliver(ctx, "nobody", notify.Delivered{ID: "n", Level: notify.LevelInfo, Title: "T"}); err != nil || e.ps.hits != before {
		t.Fatalf("no subscriptions: %v", err)
	}
	l, _ := e.List(ctx, "anna")
	if l[0].LastOKAt == nil || l[0].Failures != 0 {
		t.Fatalf("success not recorded: %+v", l[0])
	}
	// Transient answers (5xx, 429, 408) and a rejected VAPID identity (403)
	// are errors but say nothing about the subscription: not counted.
	for _, st := range []int{500, 503, 429, 408, 403} {
		e.ps.setStatus(st)
		if err := e.Deliver(ctx, "anna", notify.Delivered{ID: "n", Level: notify.LevelInfo, Title: "T"}); err == nil {
			t.Fatalf("%d not reported", st)
		}
		if l, _ = e.List(ctx, "anna"); len(l) != 1 || l[0].Failures != 0 {
			t.Fatalf("%d counted: %+v", st, l)
		}
	}
	// So are transport errors: a deadline, an unresolvable host, a refused connection.
	for name, mutate := range map[string]func(){
		"deadline": func() { e.ps.setStatus(201); e.ps.setDelay(300 * time.Millisecond) },
		"dns": func() {
			e.ps.setDelay(0)
			e.cfg.Guard.Lookup = func(context.Context, string) ([]netip.Addr, error) { return nil, errors.New("nxdomain") }
			if _, err := e.db.Exec(`UPDATE push_subscriptions SET endpoint = 'https://nowhere.example/x' WHERE user_id = 'anna'`); err != nil {
				t.Fatal(err)
			}
		},
	} {
		mutate()
		dctx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
		if name == "dns" {
			dctx = ctx
		}
		err := e.Deliver(dctx, "anna", notify.Delivered{ID: "n", Level: notify.LevelInfo, Title: "T"})
		cancel()
		if err == nil {
			t.Fatalf("%s not reported", name)
		}
		if l, _ = e.List(ctx, "anna"); len(l) != 1 || l[0].Failures != 0 {
			t.Fatalf("%s counted: %+v", name, l)
		}
	}
	e.ps.setDelay(0)
	e.cfg.Guard.Lookup = nil
	e.db.Exec(`UPDATE push_subscriptions SET endpoint = ? WHERE user_id = 'anna'`, e.ps.URL+"/a")
	// A definitive refusal (400) is counted; success resets the count.
	e.ps.setStatus(http.StatusBadRequest)
	if err := e.Deliver(ctx, "anna", notify.Delivered{ID: "n", Level: notify.LevelInfo, Title: "T"}); err == nil {
		t.Fatal("failure not reported")
	}
	if l, _ = e.List(ctx, "anna"); len(l) != 1 || l[0].Failures != 1 {
		t.Fatalf("failure not counted: %+v", l)
	}
	e.ps.setStatus(http.StatusCreated)
	_ = e.Deliver(ctx, "anna", notify.Delivered{ID: "n", Level: notify.LevelInfo, Title: "T"})
	if l, _ = e.List(ctx, "anna"); l[0].Failures != 0 {
		t.Fatalf("success must reset the count: %+v", l)
	}
	// Persistently refused subscriptions are pruned.
	if _, err := e.db.Exec(`UPDATE push_subscriptions SET failures = ?`, MaxFailures-1); err != nil {
		t.Fatal(err)
	}
	e.ps.setStatus(http.StatusBadRequest)
	_ = e.Deliver(ctx, "anna", notify.Delivered{ID: "n", Level: notify.LevelInfo, Title: "T"})
	if l, _ = e.List(ctx, "anna"); len(l) != 0 {
		t.Fatalf("not pruned: %+v", l)
	}
}

func TestDeleteForClient(t *testing.T) {
	e := newSvc(t)
	ctx := context.Background()
	e.sub(t, "anna", "/a")
	e.sub(t, "bob", "/b")
	if n, err := e.DeleteForClient(ctx, "c-anna"); err != nil || n != 1 {
		t.Fatalf("%d %v", n, err)
	}
	if l, _ := e.List(ctx, "anna"); len(l) != 0 {
		t.Fatal("kept")
	}
	if l, _ := e.List(ctx, "bob"); len(l) != 1 {
		t.Fatal("bob's was removed")
	}
}

func TestPayloadFitsAndTruncates(t *testing.T) {
	long := strings.Repeat("ä", 5000)
	b, err := encodePayload(notify.Delivered{ID: "i", Level: "info", Title: long, Body: long, Key: long})
	if err != nil || len(b) > MaxPayload {
		t.Fatalf("payload %d bytes: %v", len(b), err)
	}
}

// N3: every failure other than "gone" notes last_error_at; a subscription
// failing for more than 30 days since its last accepted push is pruned on a
// delivery, an idle one (no errors) never.
func TestPruneLongFailingSubscriptions(t *testing.T) {
	e := newSvc(t)
	ctx := context.Background()
	e.ps.setStatus(http.StatusInternalServerError)
	s := e.sub(t, "anna", "/err")
	_ = e.Deliver(ctx, "anna", notify.Delivered{ID: "n", Level: notify.LevelInfo, Title: "T"})
	var lastErr sql.NullString
	if err := e.db.QueryRow(`SELECT last_error_at FROM push_subscriptions WHERE id = ?`, s.ID).Scan(&lastErr); err != nil || !lastErr.Valid {
		t.Fatalf("last_error_at not set: %v %v", lastErr, err)
	}

	now := time.Now()
	ago := func(d time.Duration) any { return store.FormatTime(now.Add(-d)) }
	day := 24 * time.Hour
	set := func(id string, created, ok, failed any) {
		t.Helper()
		if _, err := e.db.Exec(`UPDATE push_subscriptions SET created_at = ?, last_ok_at = ?, last_error_at = ? WHERE id = ?`,
			created, ok, failed, id); err != nil {
			t.Fatal(err)
		}
	}
	idle := e.sub(t, "anna", "/idle")
	set(idle.ID, ago(90*day), nil, nil)
	idleOK := e.sub(t, "anna", "/idle-ok")
	set(idleOK.ID, ago(90*day), ago(60*day), nil)
	failing := e.sub(t, "anna", "/failing")
	set(failing.ID, ago(90*day), ago(40*day), ago(day))
	failingNew := e.sub(t, "anna", "/failing-new")
	set(failingNew.ID, ago(40*day), nil, ago(day))
	recent := e.sub(t, "anna", "/recent")
	set(recent.ID, ago(90*day), ago(10*day), ago(day))
	recovered := e.sub(t, "anna", "/recovered")
	set(recovered.ID, ago(90*day), ago(31*day), ago(40*day))
	set(s.ID, ago(day), nil, ago(time.Hour))

	e.lastPrune = time.Time{}
	if err := e.Deliver(ctx, "nobody", notify.Delivered{ID: "n", Level: notify.LevelInfo, Title: "T"}); err != nil {
		t.Fatal(err)
	}
	l, _ := e.List(ctx, "anna")
	var left []string
	for _, sub := range l {
		left = append(left, sub.ID)
	}
	slices.Sort(left)
	want := []string{idle.ID, idleOK.ID, recent.ID, recovered.ID, s.ID}
	slices.Sort(want)
	if !slices.Equal(left, want) {
		t.Fatalf("left %v, want %v (failing %s, failing-new %s pruned)", left, want, failing.ID, failingNew.ID)
	}
}

// N2: a delivery never reaches a revoked client, even if its
// subscriptions are still stored.
func TestDeliverSkipsRevokedClients(t *testing.T) {
	e := newSvc(t)
	ctx := context.Background()
	e.sub(t, "anna", "/a")
	if _, err := e.db.Exec(`UPDATE clients SET revoked = 1 WHERE id = 'c-anna'`); err != nil {
		t.Fatal(err)
	}
	if err := e.Deliver(ctx, "anna", notify.Delivered{ID: "n", Level: notify.LevelInfo, Title: "T"}); err != nil {
		t.Fatal(err)
	}
	e.ps.mu.Lock()
	hits := e.ps.hits
	e.ps.mu.Unlock()
	if hits != 0 {
		t.Fatalf("pushed to a revoked client (%d)", hits)
	}
	if l, _ := e.List(ctx, "anna"); len(l) != 1 {
		t.Fatal("the settings list still shows the stored subscription")
	}
}
