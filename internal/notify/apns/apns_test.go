package apns

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"smarthome/internal/notify"
	"smarthome/internal/secrets"
	"smarthome/internal/store"
)

const (
	testKeyID  = "ABC1234567"
	testTeamID = "TEAM123456"
	tokA       = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	tokB       = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	tokC       = "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"
)

func newKey(t *testing.T) (*ecdsa.PrivateKey, string) {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(k)
	if err != nil {
		t.Fatal(err)
	}
	return k, string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
}

// request is what the fake APNs saw.
type request struct {
	path   string
	header http.Header
	body   []byte
	major  int
}

// fakeAPNs is an HTTP/2 TLS server that answers like APNs.
type fakeAPNs struct {
	srv *httptest.Server

	mu      sync.Mutex
	reqs    []request
	respond func(r request, n int) (int, string) // n: 1-based request count
}

func newFake(t *testing.T) *fakeAPNs {
	t.Helper()
	f := &fakeAPNs{}
	f.srv = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		req := request{path: r.URL.Path, header: r.Header.Clone(), body: b, major: r.ProtoMajor}
		f.mu.Lock()
		f.reqs = append(f.reqs, req)
		n := len(f.reqs)
		resp := f.respond
		f.mu.Unlock()
		status, reason := 200, ""
		if resp != nil {
			status, reason = resp(req, n)
		}
		if status != 200 {
			w.WriteHeader(status)
			_, _ = w.Write([]byte(`{"reason":"` + reason + `"}`))
			return
		}
		w.WriteHeader(200)
	}))
	f.srv.EnableHTTP2 = true
	f.srv.StartTLS()
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeAPNs) requests() []request {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]request(nil), f.reqs...)
}

type env struct {
	*Service
	db       *store.DB
	prod     *fakeAPNs
	sandbox  *fakeAPNs
	key      *ecdsa.PrivateKey
	keyPEM   string
	now      time.Time
	clockMu  sync.Mutex
	clockNow time.Time
}

func (e *env) clock() time.Time {
	e.clockMu.Lock()
	defer e.clockMu.Unlock()
	return e.clockNow
}

func newEnv(t *testing.T) *env {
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
	}
	e := &env{db: db, prod: newFake(t), sandbox: newFake(t), clockNow: time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)}
	e.key, e.keyPEM = newKey(t)
	// The sandbox server's client trusts both fakes (one self-signed
	// certificate each): use a client that trusts any of them.
	client := e.prod.srv.Client()
	pool := client.Transport.(*http.Transport).TLSClientConfig.RootCAs
	pool.AddCert(e.sandbox.srv.Certificate())
	e.Service = New(Config{DB: db, Box: box, ProductionURL: e.prod.srv.URL, SandboxURL: e.sandbox.srv.URL, Client: client, Now: e.clock})
	return e
}

func (e *env) configure(t *testing.T) {
	t.Helper()
	if err := e.Configure(context.Background(), Input{KeyPEM: e.keyPEM, KeyID: testKeyID, TeamID: testTeamID}); err != nil {
		t.Fatal(err)
	}
}

func (e *env) addDevice(t *testing.T, id, user, token, envName string) {
	t.Helper()
	var tok, en any
	if token != "" {
		tok, en = token, envName
	}
	if _, err := e.db.Exec(`INSERT INTO mobile_devices(id, user_id, app_id, name, token_hash, created_at, push_token, push_env)
		VALUES (?,?,?,?,?,'2026-01-01T00:00:00Z',?,?)`, id, user, "app-"+id, id, "hash-"+id, tok, en); err != nil {
		t.Fatal(err)
	}
}

func (e *env) pushToken(t *testing.T, id string) string {
	t.Helper()
	var tok *string
	if err := e.db.QueryRow(`SELECT push_token FROM mobile_devices WHERE id = ?`, id).Scan(&tok); err != nil {
		t.Fatal(err)
	}
	if tok == nil {
		return ""
	}
	return *tok
}

func delivered(level string) notify.Delivered {
	return notify.Delivered{ID: "n1", Level: level, Title: "Wasserleck", Body: "Keller", Key: "leak:cellar", At: time.Now(), Count: 1}
}

// verifyJWT checks the provider token of a request against the test key.
func verifyJWT(t *testing.T, e *env, r request) map[string]any {
	t.Helper()
	auth := r.header.Get("Authorization")
	if !strings.HasPrefix(auth, "bearer ") {
		t.Fatalf("authorization %q", auth)
	}
	parts := strings.Split(strings.TrimPrefix(auth, "bearer "), ".")
	if len(parts) != 3 {
		t.Fatalf("jwt parts: %d", len(parts))
	}
	dec := func(s string) []byte {
		b, err := base64.RawURLEncoding.DecodeString(s)
		if err != nil {
			t.Fatalf("base64url %q: %v", s, err)
		}
		return b
	}
	var hdr map[string]string
	if err := json.Unmarshal(dec(parts[0]), &hdr); err != nil || hdr["alg"] != "ES256" || hdr["kid"] != testKeyID {
		t.Fatalf("header %v %v", hdr, err)
	}
	sig := dec(parts[2])
	if len(sig) != 64 {
		t.Fatalf("signature is %d bytes, want raw r||s of 64", len(sig))
	}
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if !ecdsa.Verify(&e.key.PublicKey, sum[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
		t.Fatal("signature does not verify")
	}
	var claims map[string]any
	if err := json.Unmarshal(dec(parts[1]), &claims); err != nil || claims["iss"] != testTeamID {
		t.Fatalf("claims %v %v", claims, err)
	}
	return claims
}

func TestDeliverPayloadHeadersAndRouting(t *testing.T) {
	e := newEnv(t)
	e.configure(t)
	e.addDevice(t, "d1", "anna", tokA, "production")
	e.addDevice(t, "d2", "anna", tokB, "sandbox")
	e.addDevice(t, "d3", "anna", "", "")            // no push token
	e.addDevice(t, "d4", "bob", tokC, "production") // another user
	if err := e.Deliver(context.Background(), "anna", delivered(notify.LevelCritical)); err != nil {
		t.Fatal(err)
	}
	prod, sand := e.prod.requests(), e.sandbox.requests()
	if len(prod) != 1 || len(sand) != 1 {
		t.Fatalf("production %d, sandbox %d requests", len(prod), len(sand))
	}
	if prod[0].path != "/3/device/"+tokA || sand[0].path != "/3/device/"+tokB {
		t.Fatalf("paths %s %s", prod[0].path, sand[0].path)
	}
	r := prod[0]
	if r.major != 2 {
		t.Fatalf("HTTP/%d, want 2", r.major)
	}
	verifyJWT(t, e, r)
	h := r.header
	if h.Get("apns-topic") != DefaultTopic || h.Get("apns-push-type") != "alert" || h.Get("apns-priority") != "10" ||
		h.Get("apns-collapse-id") != "leak:cellar" {
		t.Fatalf("headers %v", h)
	}
	if want := strconv.FormatInt(e.clock().Add(time.Hour).Unix(), 10); h.Get("apns-expiration") != want {
		t.Fatalf("expiration %q want %s", h.Get("apns-expiration"), want)
	}
	var p map[string]any
	if err := json.Unmarshal(r.body, &p); err != nil {
		t.Fatal(err)
	}
	a := p["aps"].(map[string]any)
	al := a["alert"].(map[string]any)
	if al["title"] != "Wasserleck" || al["body"] != "Keller" || a["sound"] != "default" || a["thread-id"] != "leak:cellar" ||
		a["interruption-level"] != "time-sensitive" {
		t.Fatalf("aps %v", a)
	}
	if p["id"] != "n1" || p["device_id"] != "d1" || p["url"] != NotificationsURL || p["level"] != "critical" {
		t.Fatalf("custom keys %v", p)
	}
	var p2 map[string]any
	_ = json.Unmarshal(sand[0].body, &p2)
	if p2["device_id"] != "d2" {
		t.Fatalf("sandbox device_id %v", p2["device_id"])
	}
}

func TestDeliverLevelsMapToPriorityExpirationAndInterruption(t *testing.T) {
	cases := []struct {
		level, interruption, priority string
		ttl                           time.Duration
	}{
		{notify.LevelCritical, "time-sensitive", "10", time.Hour},
		{notify.LevelWarning, "active", "10", 30 * time.Minute},
		{notify.LevelInfo, "active", "5", 10 * time.Minute},
	}
	for _, c := range cases {
		e := newEnv(t)
		e.configure(t)
		e.addDevice(t, "d1", "anna", tokA, "production")
		if err := e.Deliver(context.Background(), "anna", delivered(c.level)); err != nil {
			t.Fatal(err)
		}
		r := e.prod.requests()[0]
		var p struct {
			APS struct {
				InterruptionLevel string `json:"interruption-level"`
			} `json:"aps"`
		}
		_ = json.Unmarshal(r.body, &p)
		if p.APS.InterruptionLevel != c.interruption || r.header.Get("apns-priority") != c.priority ||
			r.header.Get("apns-expiration") != strconv.FormatInt(e.clock().Add(c.ttl).Unix(), 10) {
			t.Fatalf("%s: %s %s %s", c.level, p.APS.InterruptionLevel, r.header.Get("apns-priority"), r.header.Get("apns-expiration"))
		}
	}
}

func TestDeliverTruncatesAndBoundsCollapseID(t *testing.T) {
	e := newEnv(t)
	e.configure(t)
	e.addDevice(t, "d1", "anna", tokA, "production")
	n := delivered(notify.LevelInfo)
	n.Title = strings.Repeat("T", 500)
	n.Body = strings.Repeat("ä", 5000)
	n.Key = strings.Repeat("k", 300)
	if err := e.Deliver(context.Background(), "anna", n); err != nil {
		t.Fatal(err)
	}
	r := e.prod.requests()[0]
	if len(r.body) > 4096 {
		t.Fatalf("payload is %d bytes (APNs allows 4096)", len(r.body))
	}
	if c := r.header.Get("apns-collapse-id"); c == "" || len(c) > 64 {
		t.Fatalf("collapse id %q", c)
	}
	var p struct {
		APS struct{ Alert struct{ Title, Body string } } `json:"aps"`
	}
	_ = json.Unmarshal(r.body, &p)
	if len([]rune(p.APS.Alert.Title)) != 120 || len([]rune(p.APS.Alert.Body)) != 400 {
		t.Fatalf("title %d body %d runes", len([]rune(p.APS.Alert.Title)), len([]rune(p.APS.Alert.Body)))
	}
}

func TestDeliverWithoutConfigurationOrDevicesIsQuiet(t *testing.T) {
	e := newEnv(t)
	e.addDevice(t, "d1", "anna", tokA, "production")
	if err := e.Deliver(context.Background(), "anna", delivered(notify.LevelInfo)); err != nil {
		t.Fatal(err)
	}
	e.configure(t)
	if err := e.Deliver(context.Background(), "bob", delivered(notify.LevelInfo)); err != nil {
		t.Fatal(err)
	}
	if n := len(e.prod.requests()); n != 0 {
		t.Fatalf("%d requests", n)
	}
}

func TestProviderTokenIsCachedAndRenewedOnExpiry(t *testing.T) {
	e := newEnv(t)
	e.configure(t)
	e.addDevice(t, "d1", "anna", tokA, "production")
	ctx := context.Background()
	for i := 0; i < 2; i++ {
		if err := e.Deliver(ctx, "anna", delivered(notify.LevelInfo)); err != nil {
			t.Fatal(err)
		}
	}
	rs := e.prod.requests()
	if rs[0].header.Get("Authorization") != rs[1].header.Get("Authorization") {
		t.Fatal("provider token not cached")
	}
	// After 50 minutes it is renewed.
	e.clockMu.Lock()
	e.clockNow = e.clockNow.Add(51 * time.Minute)
	e.clockMu.Unlock()
	if err := e.Deliver(ctx, "anna", delivered(notify.LevelInfo)); err != nil {
		t.Fatal(err)
	}
	rs = e.prod.requests()
	if rs[2].header.Get("Authorization") == rs[0].header.Get("Authorization") {
		t.Fatal("provider token not renewed after its age")
	}
	// 403 ExpiredProviderToken: renewed at once and retried.
	e.prod.mu.Lock()
	e.prod.reqs = nil
	e.prod.respond = func(r request, n int) (int, string) {
		if n == 1 {
			return 403, "ExpiredProviderToken"
		}
		return 200, ""
	}
	e.prod.mu.Unlock()
	if err := e.Deliver(ctx, "anna", delivered(notify.LevelInfo)); err != nil {
		t.Fatal(err)
	}
	rs = e.prod.requests()
	if len(rs) != 2 || rs[0].header.Get("Authorization") == rs[1].header.Get("Authorization") {
		t.Fatalf("expired token not renewed and retried (%d requests)", len(rs))
	}
	verifyJWT(t, e, rs[1])
	if e.Status().Invalid {
		t.Fatal("renewable expiry marked the key invalid")
	}
}

func TestDeadDeviceTokensAreDeleted(t *testing.T) {
	for _, c := range []struct {
		status int
		reason string
	}{{410, "Unregistered"}, {410, "ExpiredToken"}, {400, "BadDeviceToken"}} {
		e := newEnv(t)
		e.configure(t)
		e.addDevice(t, "d1", "anna", tokA, "production")
		e.addDevice(t, "d2", "anna", tokB, "production")
		e.prod.respond = func(r request, n int) (int, string) {
			if strings.HasSuffix(r.path, tokA) {
				return c.status, c.reason
			}
			return 200, ""
		}
		if err := e.Deliver(context.Background(), "anna", delivered(notify.LevelInfo)); err != nil {
			t.Fatalf("%s: %v", c.reason, err)
		}
		if e.pushToken(t, "d1") != "" || e.pushToken(t, "d2") != tokB {
			t.Fatalf("%s: tokens d1=%q d2=%q", c.reason, e.pushToken(t, "d1"), e.pushToken(t, "d2"))
		}
		var env *string
		_ = e.db.QueryRow(`SELECT push_env FROM mobile_devices WHERE id = 'd1'`).Scan(&env)
		if env != nil {
			t.Fatalf("%s: push_env kept", c.reason)
		}
		if e.Status().Invalid {
			t.Fatalf("%s: a dead token must not mark the key invalid", c.reason)
		}
	}
}

func TestRefusedCredentialsRaiseProblemAndKeepTokens(t *testing.T) {
	e := newEnv(t)
	e.configure(t)
	e.addDevice(t, "d1", "anna", tokA, "production")
	e.prod.respond = func(request, int) (int, string) { return 403, "InvalidProviderToken" }
	if err := e.Deliver(context.Background(), "anna", delivered(notify.LevelInfo)); err == nil {
		t.Fatal("refusal not reported")
	}
	if e.pushToken(t, "d1") != tokA {
		t.Fatal("token deleted for a credentials problem")
	}
	ps := e.Problems(context.Background())
	if len(ps) != 1 || ps[0].Kind != KindInvalid || !e.Status().Invalid {
		t.Fatalf("problems %+v", ps)
	}
	// A successful push clears it.
	e.prod.mu.Lock()
	e.prod.respond = nil
	e.prod.mu.Unlock()
	if err := e.Deliver(context.Background(), "anna", delivered(notify.LevelInfo)); err != nil {
		t.Fatal(err)
	}
	if len(e.Problems(context.Background())) != 0 {
		t.Fatal("problem not cleared")
	}
	// A new configuration clears it as well.
	e.prod.mu.Lock()
	e.prod.respond = func(request, int) (int, string) { return 400, "BadTopic" }
	e.prod.mu.Unlock()
	_ = e.Deliver(context.Background(), "anna", delivered(notify.LevelInfo))
	if !e.Status().Invalid {
		t.Fatal("BadTopic not flagged")
	}
	e.configure(t)
	if e.Status().Invalid {
		t.Fatal("reconfiguration did not clear the flag")
	}
}

func TestTransientErrorsAreReportedAndKeepTokens(t *testing.T) {
	e := newEnv(t)
	e.configure(t)
	e.addDevice(t, "d1", "anna", tokA, "production")
	e.prod.respond = func(request, int) (int, string) { return 503, "ServiceUnavailable" }
	if err := e.Deliver(context.Background(), "anna", delivered(notify.LevelInfo)); err == nil {
		t.Fatal("503 not reported")
	}
	if e.pushToken(t, "d1") != tokA || e.Status().Invalid {
		t.Fatal("transient error changed state")
	}
}

func TestConfigureValidationAndSecrecy(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	ok := Input{KeyPEM: e.keyPEM, KeyID: testKeyID, TeamID: testTeamID}
	bad := []Input{
		{KeyPEM: "not a key", KeyID: testKeyID, TeamID: testTeamID},
		{KeyPEM: e.keyPEM, KeyID: "short", TeamID: testTeamID},
		{KeyPEM: e.keyPEM, KeyID: testKeyID, TeamID: "lowercase1"},
		{KeyPEM: e.keyPEM, KeyID: testKeyID, TeamID: testTeamID, Topic: "bad topic!"},
		{KeyID: testKeyID, TeamID: testTeamID}, // no key stored yet, none given
	}
	for i, in := range bad {
		if err := e.Configure(ctx, in); err == nil {
			t.Fatalf("case %d accepted", i)
		}
	}
	// An RSA or P-384 key is not an APNs key.
	k384, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, _ := x509.MarshalPKCS8PrivateKey(k384)
	p384 := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
	if err := e.Configure(ctx, Input{KeyPEM: p384, KeyID: testKeyID, TeamID: testTeamID}); err != ErrInvalidKey {
		t.Fatalf("P-384: %v", err)
	}
	if e.Status().Configured {
		t.Fatal("configured by invalid input")
	}
	if err := e.Configure(ctx, ok); err != nil {
		t.Fatal(err)
	}
	st := e.Status()
	if !st.Configured || st.KeyID != testKeyID || st.TeamID != testTeamID || st.Topic != DefaultTopic {
		t.Fatalf("status %+v", st)
	}
	// The key is sealed in the database.
	var sealed string
	if err := e.db.QueryRow(`SELECT key_sealed FROM apns_config`).Scan(&sealed); err != nil {
		t.Fatal(err)
	}
	if sealed == "" || strings.Contains(sealed, "PRIVATE KEY") || strings.Contains(sealed, strings.Split(e.keyPEM, "\n")[1]) {
		t.Fatal("key stored in plain")
	}
	// Changing only the IDs keeps the key; a restart reads it back.
	if err := e.Configure(ctx, Input{KeyID: "ZZZ9999999", TeamID: testTeamID, Topic: "com.example.app"}); err != nil {
		t.Fatal(err)
	}
	if err := e.Start(); err != nil {
		t.Fatal(err)
	}
	if st := e.Status(); st.KeyID != "ZZZ9999999" || st.Topic != "com.example.app" {
		t.Fatalf("after restart %+v", st)
	}
	if err := e.Clear(ctx); err != nil {
		t.Fatal(err)
	}
	if e.Status().Configured {
		t.Fatal("still configured")
	}
}

// A wrong bundle ID is a configuration error: tokens stay, the key is flagged.
func TestDeviceTokenNotForTopicIsConfigError(t *testing.T) {
	e := newEnv(t)
	e.configure(t)
	e.addDevice(t, "d1", "anna", tokA, "production")
	e.prod.respond = func(request, int) (int, string) { return 400, "DeviceTokenNotForTopic" }
	if err := e.Deliver(context.Background(), "anna", delivered(notify.LevelInfo)); err == nil {
		t.Fatal("refusal not reported")
	}
	if e.pushToken(t, "d1") != tokA || !e.Status().Invalid {
		t.Fatalf("token %q invalid %v", e.pushToken(t, "d1"), e.Status().Invalid)
	}
}

// Concurrent sends that all meet the expiry share one renewal.
func TestConcurrentExpiryRenewsOnce(t *testing.T) {
	e := newEnv(t)
	e.configure(t)
	ctx := context.Background()
	for i := 0; i < 8; i++ {
		e.addDevice(t, "d"+strconv.Itoa(i), "anna", strings.Repeat(strconv.Itoa(i), 64), "production")
	}
	if err := e.Deliver(ctx, "anna", delivered(notify.LevelInfo)); err != nil {
		t.Fatal(err)
	}
	old := e.prod.requests()[0].header.Get("Authorization")
	e.prod.mu.Lock()
	e.prod.reqs = nil
	e.prod.respond = func(r request, n int) (int, string) {
		if r.header.Get("Authorization") == old {
			return 403, "ExpiredProviderToken"
		}
		return 200, ""
	}
	e.prod.mu.Unlock()
	if err := e.Deliver(ctx, "anna", delivered(notify.LevelInfo)); err != nil {
		t.Fatal(err)
	}
	fresh := map[string]bool{}
	for _, r := range e.prod.requests() {
		if a := r.header.Get("Authorization"); a != old {
			fresh[a] = true
		}
	}
	if len(fresh) != 1 {
		t.Fatalf("%d provider tokens signed, want 1", len(fresh))
	}
}

// blockingSender holds a push until released, then refuses the credentials.
type blockingSender struct {
	started, release chan struct{}
}

func (b blockingSender) Send(context.Context, Credentials, Message) error {
	close(b.started)
	<-b.release
	return &Rejection{Status: 403, Reason: "InvalidProviderToken"}
}

// A push started before a configuration change must not flag the new one.
func TestStaleResultDoesNotFlagNewConfiguration(t *testing.T) {
	e := newEnv(t)
	e.configure(t)
	e.addDevice(t, "d1", "anna", tokA, "production")
	b := blockingSender{started: make(chan struct{}), release: make(chan struct{})}
	e.Service.sender = b
	done := make(chan error)
	go func() { done <- e.Deliver(context.Background(), "anna", delivered(notify.LevelInfo)) }()
	<-b.started
	e.configure(t) // new generation
	close(b.release)
	if err := <-done; err == nil {
		t.Fatal("refusal not reported")
	}
	if e.Status().Invalid {
		t.Fatal("stale refusal flagged the new configuration")
	}
}

func TestCollapseIDAndPayloadEncoding(t *testing.T) {
	if c := collapseID("a\r\nb"); c == "a\r\nb" || !printableASCII(c) {
		t.Fatalf("control characters kept: %q", c)
	}
	if c := collapseID("Küche"); !printableASCII(c) {
		t.Fatalf("non-ASCII kept: %q", c)
	}
	if collapseID("leak:cellar") != "leak:cellar" {
		t.Fatal("plain key changed")
	}
	// A key with a line break must not fail the delivery.
	e := newEnv(t)
	e.configure(t)
	e.addDevice(t, "d1", "anna", tokA, "production")
	n := delivered(notify.LevelInfo)
	n.Key = "bad\r\nkey"
	n.Title = "A & B <b>"
	if err := e.Deliver(context.Background(), "anna", n); err != nil {
		t.Fatal(err)
	}
	r := e.prod.requests()[0]
	if !printableASCII(r.header.Get("apns-collapse-id")) || !strings.Contains(string(r.body), "A & B <b>") {
		t.Fatalf("collapse %q body %s", r.header.Get("apns-collapse-id"), r.body)
	}
	// Multi-byte text and a huge ID still fit into 4096 bytes.
	n = delivered(notify.LevelInfo)
	n.ID = strings.Repeat("i", 2500)
	n.Body = strings.Repeat("😀", 400)
	b, err := encodePayload(n, "d1")
	if err != nil || len(b) > 4096 || !json.Valid(b) {
		t.Fatalf("payload %d bytes, err %v", len(b), err)
	}
}
