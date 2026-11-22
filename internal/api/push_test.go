package api

import (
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
