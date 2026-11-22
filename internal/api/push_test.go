package api

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"net/http"
	"testing"
)

const pushPath = "/api/v1/me/push-subscriptions"

func pushBody(endpoint string) map[string]any {
	ua, _ := ecdh.P256().GenerateKey(rand.Reader)
	auth := make([]byte, 16)
	_, _ = rand.Read(auth)
	enc := base64.RawURLEncoding.EncodeToString
	return map[string]any{"endpoint": endpoint, "keys": map[string]any{"p256dh": enc(ua.PublicKey().Bytes()), "auth": enc(auth)}}
}

func TestPushSubscriptionsSessionOnlyAndOwnOnly(t *testing.T) {
	e := newEnv(t)
	bAnna, _ := e.signedIn("anna", false)
	bBob, _ := e.signedIn("bob", false)
	anon := e.browser()

	if r := anon.do("GET", pushPath, nil); r.status != http.StatusUnauthorized {
		t.Fatalf("anonymous list: %d", r.status)
	}
	if r := anon.do("GET", "/api/v1/push/vapid-public-key", nil); r.status != http.StatusUnauthorized {
		t.Fatalf("anonymous key: %d", r.status)
	}
	r := bAnna.do("GET", "/api/v1/push/vapid-public-key", nil)
	if r.status != http.StatusOK || r.body["public_key"] != e.push.PublicKey() || r.body["public_key"] == "" {
		t.Fatalf("vapid key: %d %s", r.status, r.raw)
	}

	r = bAnna.do("POST", pushPath, pushBody(e.pushSrv.URL+"/push/anna"))
	if r.status != http.StatusCreated {
		t.Fatalf("create: %d %s", r.status, r.raw)
	}
	id, _ := r.body["id"].(string)
	if id == "" || r.body["client_id"] == "" || r.body["failures"] != float64(0) {
		t.Fatalf("view: %s", r.raw)
	}
	if _, leaked := r.body["keys"]; leaked || len(r.body) != 6 {
		t.Fatalf("view has unexpected fields: %s", r.raw)
	}
	bBob.do("POST", pushPath, pushBody(e.pushSrv.URL+"/push/bob"))

	r = bAnna.do("GET", pushPath, nil)
	list, _ := r.body["subscriptions"].([]any)
	if r.status != http.StatusOK || len(list) != 1 || list[0].(map[string]any)["id"] != id {
		t.Fatalf("anna's list: %d %s", r.status, r.raw)
	}
	// Somebody else's subscription is as unknown as a missing one.
	for _, c := range []struct{ method, path string }{
		{"DELETE", pushPath + "/" + id}, {"POST", pushPath + "/" + id + "/test"},
		{"DELETE", pushPath + "/unknown"}, {"POST", pushPath + "/unknown/test"},
	} {
		if r := bBob.do(c.method, c.path, nil); r.status != http.StatusNotFound {
			t.Fatalf("bob %s %s: %d", c.method, c.path, r.status)
		}
	}
	if l, _ := bAnna.do("GET", pushPath, nil).body["subscriptions"].([]any); len(l) != 1 {
		t.Fatal("anna's subscription was touched")
	}
	if r := bAnna.do("POST", pushPath+"/"+id+"/test", nil); r.status != http.StatusNoContent {
		t.Fatalf("test push: %d %s", r.status, r.raw)
	}
	e.pushStatus.Store(http.StatusInternalServerError)
	if r := bAnna.do("POST", pushPath+"/"+id+"/test", nil); r.status != http.StatusBadGateway || r.errCode() != CodePushFailed {
		t.Fatalf("refused test push: %d %s", r.status, r.raw)
	}
	e.pushStatus.Store(http.StatusGone)
	if r := bAnna.do("POST", pushPath+"/"+id+"/test", nil); r.status != http.StatusNotFound {
		t.Fatalf("gone test push: %d", r.status)
	}
	if l, _ := bAnna.do("GET", pushPath, nil).body["subscriptions"].([]any); len(l) != 0 {
		t.Fatal("gone subscription kept")
	}
	r = bAnna.do("POST", pushPath, pushBody(e.pushSrv.URL+"/push/anna2"))
	id = r.body["id"].(string)
	if r := bAnna.do("DELETE", pushPath+"/"+id, nil); r.status != http.StatusNoContent {
		t.Fatalf("delete: %d", r.status)
	}
}

func TestPushSubscribeRejectsUnsafeEndpoints(t *testing.T) {
	e := newEnv(t)
	b, _ := e.signedIn("anna", false)
	for name, body := range map[string]map[string]any{
		"http":      pushBody("http://push.example.net/x"),
		"no keys":   {"endpoint": e.pushSrv.URL + "/x"},
		"bad auth":  {"endpoint": e.pushSrv.URL + "/x", "keys": map[string]any{"p256dh": pushBody("")["keys"].(map[string]any)["p256dh"], "auth": "AAAA"}},
		"no scheme": pushBody("push.example.net/x"),
	} {
		if r := b.do("POST", pushPath, body); r.status != http.StatusBadRequest {
			t.Errorf("%s: %d %s", name, r.status, r.raw)
		}
	}
}

func TestPushEndpointOfAnotherUserIsConflict(t *testing.T) {
	e := newEnv(t)
	bAnna, annaID := e.signedIn("anna", false)
	bBob, _ := e.signedIn("bob", false)
	ep := e.pushSrv.URL + "/push/shared"
	first := pushBody(ep)
	r := bAnna.do("POST", pushPath, first)
	id := r.body["id"].(string)
	if r.status != http.StatusCreated {
		t.Fatalf("anna: %d", r.status)
	}
	if r := bBob.do("POST", pushPath, pushBody(ep)); r.status != http.StatusConflict || r.errCode() != CodeConflict {
		t.Fatalf("bob takes over: %d %s", r.status, r.raw)
	}
	if l, _ := bBob.do("GET", pushPath, nil).body["subscriptions"].([]any); len(l) != 0 {
		t.Fatalf("bob got it: %v", l)
	}
	subs, err := e.push.List(context.Background(), annaID)
	if err != nil || len(subs) != 1 || subs[0].ID != id || subs[0].P256dh != first["keys"].(map[string]any)["p256dh"] ||
		subs[0].Auth != first["keys"].(map[string]any)["auth"] {
		t.Fatalf("anna's row changed: %+v %v", subs, err)
	}
	// Anna herself may register the endpoint again: updated in place.
	if r := bAnna.do("POST", pushPath, pushBody(ep)); r.status != http.StatusCreated || r.body["id"] != id {
		t.Fatalf("own re-subscribe: %d %s", r.status, r.raw)
	}
}

func TestPushRefusalsAreIndistinguishable(t *testing.T) {
	e := newEnv(t)
	b, _ := e.signedIn("anna", false)
	var first []byte
	for _, ep := range []string{"http://push.example.net/x", "https://10.0.0.1/x", "https://169.254.169.254/x",
		"https://[::ffff:10.0.0.1]/x", "https://192.168.1.1/x", "https://no-such-host.invalid/x", "https://100.64.0.1/x"} {
		r := b.do("POST", pushPath, pushBody(ep))
		if r.status != http.StatusBadRequest {
			t.Fatalf("%s: %d", ep, r.status)
		}
		if first == nil {
			first = r.raw
		} else if string(first) != string(r.raw) {
			t.Fatalf("%s answers differently:\n%s\n%s", ep, first, r.raw)
		}
	}
}

func TestPushRoutesAreRateLimited(t *testing.T) {
	e := newEnv(t)
	b, _ := e.signedIn("anna", false)
	limited := false
	for i := 0; i < 40 && !limited; i++ {
		limited = b.do("POST", pushPath, pushBody("http://x.example/")).status == http.StatusTooManyRequests
	}
	if !limited {
		t.Fatal("POST push-subscriptions is not rate limited")
	}
}

func TestLogoutRemovesOnlyThatClientsPushSubscriptions(t *testing.T) {
	e := newEnv(t)
	bPhone, annaID := e.signedIn("anna", false)
	bTablet := e.browser()
	if r := bTablet.login("anna", pw); r.status != http.StatusOK {
		t.Fatalf("second login: %d", r.status)
	}
	bBob, bobID := e.signedIn("bob", false)
	for _, c := range []struct {
		b  *browser
		ep string
	}{{bPhone, "/phone"}, {bTablet, "/tablet"}, {bBob, "/bob"}} {
		if r := c.b.do("POST", pushPath, pushBody(e.pushSrv.URL+c.ep)); r.status != http.StatusCreated {
			t.Fatalf("%s: %d %s", c.ep, r.status, r.raw)
		}
	}
	if subs, _ := e.push.List(context.Background(), annaID); len(subs) != 2 || subs[0].ClientID == subs[1].ClientID {
		t.Fatalf("expected two clients: %+v", subs)
	}
	if r := bPhone.do("POST", "/api/v1/auth/logout", nil); r.status != http.StatusNoContent {
		t.Fatalf("logout: %d", r.status)
	}
	subs, _ := e.push.List(context.Background(), annaID)
	if len(subs) != 1 || subs[0].Endpoint != e.pushSrv.URL+"/tablet" {
		t.Fatalf("after logout: %+v", subs)
	}
	if subs, _ := e.push.List(context.Background(), bobID); len(subs) != 1 {
		t.Fatalf("bob's: %+v", subs)
	}
	// Revoking a client drops its subscriptions as well.
	cl := bTablet.do("GET", "/api/v1/me/clients", nil).body["clients"].([]any)
	tabletClient := ""
	for _, c := range cl {
		if m := c.(map[string]any); m["current"] == true {
			tabletClient = m["id"].(string)
		}
	}
	if r := bTablet.do("DELETE", "/api/v1/me/clients/"+tabletClient, nil); r.status != http.StatusNoContent {
		t.Fatalf("revoke: %d", r.status)
	}
	if subs, _ := e.push.List(context.Background(), annaID); len(subs) != 0 {
		t.Fatalf("after revoke: %+v", subs)
	}
}

func TestVAPIDKeyReportsContact(t *testing.T) {
	e := newEnv(t)
	b, _ := e.signedIn("anna", false)
	if r := b.do("GET", "/api/v1/push/vapid-public-key", nil); r.body["contact_configured"] != false {
		t.Fatalf("%s", r.raw)
	}
	if err := e.settings.Set(context.Background(), "notify.push_contact", "mailto:admin@example.org"); err != nil {
		t.Fatal(err)
	}
	if r := b.do("GET", "/api/v1/push/vapid-public-key", nil); r.body["contact_configured"] != true {
		t.Fatalf("%s", r.raw)
	}
}

// exhaustPush posts to the push route until it answers 429.
func exhaustPush(t *testing.T, b *browser) {
	t.Helper()
	for i := 0; i < DefaultLoginRatePerMinute+5; i++ {
		if b.do("POST", pushPath, pushBody("http://x.example/")).status == http.StatusTooManyRequests {
			return
		}
	}
	t.Fatal("push route is not rate limited")
}

// N1: the push routes have a bucket per user: using it up leaves the
// sign-in budget of the address alone, another user behind the same
// address is not starved, and the rejection is audited as
// notify.rate_limited.
func TestPushRateBucketPerUser(t *testing.T) {
	e := newEnv(t)
	anna, _ := e.signedIn("anna", false)
	bob, _ := e.signedIn("bob", false)
	exhaustPush(t, anna)
	if r := anna.do("POST", pushPath+"/unknown/test", nil); r.status != http.StatusTooManyRequests {
		t.Fatalf("test route shares the push bucket: %d", r.status)
	}
	if r := e.browser().do("POST", "/api/v1/auth/login", map[string]string{"username": "anna", "password": pw}); r.status != http.StatusOK {
		t.Fatalf("login after the push bucket was used up: %d %s", r.status, r.raw)
	}
	if r := bob.do("POST", pushPath, pushBody(e.pushSrv.URL+"/push/bob")); r.status != http.StatusCreated {
		t.Fatalf("bob starved by anna: %d %s", r.status, r.raw)
	}
	found := false
	for _, a := range e.auditEntries() {
		if a.Action == "auth.rate_limited" {
			t.Fatalf("push rejection audited as sign-in: %+v", a)
		}
		found = found || a.Action == "notify.rate_limited"
	}
	if !found {
		t.Fatal("rejection not audited as notify.rate_limited")
	}
}

// N2: revoking a client whose push subscriptions cannot be deleted answers
// 500 (the revocation itself stands); a sign-out still succeeds.
func TestDropPushFailureReported(t *testing.T) {
	e := newEnv(t)
	laptop, _ := e.signedIn("anna", false)
	phone := e.browser()
	phone.login("anna", pw)
	cl := laptop.do("GET", "/api/v1/me/clients", nil).body["clients"].([]any)
	phoneID := ""
	for _, c := range cl {
		if m := c.(map[string]any); m["current"] != true {
			phoneID = m["id"].(string)
		}
	}
	if _, err := e.db.Exec(`ALTER TABLE push_subscriptions RENAME TO push_subscriptions_gone`); err != nil {
		t.Fatal(err)
	}
	if r := laptop.do("DELETE", "/api/v1/me/clients/"+phoneID, nil); r.status != http.StatusInternalServerError {
		t.Fatalf("revoke with undeletable subscriptions: %d %s", r.status, r.raw)
	}
	if r := phone.do("GET", "/api/v1/me", nil); r.status != http.StatusUnauthorized {
		t.Fatalf("client not revoked: %d", r.status)
	}
	if r := laptop.do("POST", "/api/v1/auth/logout", nil); r.status != http.StatusNoContent {
		t.Fatalf("logout: %d", r.status)
	}
}

// ErrLimit has its own code, so the client retries only on a conflict.
func TestPushLimitHasOwnCode(t *testing.T) {
	e := newEnv(t)
	anna, annaID := e.signedIn("anna", false)
	for i := 0; i < 25; i++ {
		if _, err := e.db.Exec(`INSERT INTO push_subscriptions(id, user_id, client_id, endpoint, p256dh, auth, created_at)
			SELECT 'x' || ?, ?, id, 'https://p.example/' || ?, 'k', 'a', '2026-01-01T00:00:00Z' FROM clients WHERE user_id = ? LIMIT 1`,
			i, annaID, i, annaID); err != nil {
			t.Fatal(err)
		}
	}
	r := anna.do("POST", pushPath, pushBody(e.pushSrv.URL+"/push/anna"))
	if code, _ := r.body["error"].(map[string]any)["code"].(string); r.status != http.StatusConflict || code != CodePushLimit {
		t.Fatalf("limit: %d %s", r.status, r.raw)
	}
}
