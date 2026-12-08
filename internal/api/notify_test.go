package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"smarthome/internal/devices"
	"smarthome/internal/notify"
	"smarthome/internal/policy"
)

const notifyPath = "/api/v1/me/notifications"

func (e *env) notifyUser(userID, title, level string) {
	e.t.Helper()
	if _, err := e.notify.Send(context.Background(), notify.Notification{Level: level, Title: title,
		Recipients: notify.Recipients{UserIDs: []string{userID}}}, "test"); err != nil {
		e.t.Fatal(err)
	}
}

func TestNotificationsSessionOnlyAndOwnOnly(t *testing.T) {
	e := newEnv(t)
	bAnna, anna := e.signedIn("anna", false)
	bBob, bob := e.signedIn("bob", false)
	anon := e.browser()
	e.notifyUser(anna, "fuer anna", notify.LevelInfo)
	e.notifyUser(bob, "fuer bob", notify.LevelCritical)

	if r := anon.do("GET", notifyPath, nil); r.status != http.StatusUnauthorized {
		t.Fatalf("anonymous: %d", r.status)
	}
	r := bAnna.do("GET", notifyPath, nil)
	list, _ := r.body["notifications"].([]any)
	if r.status != http.StatusOK || len(list) != 1 || list[0].(map[string]any)["title"] != "fuer anna" || r.body["unread"] != float64(1) {
		t.Fatalf("anna's list: %d %s", r.status, r.raw)
	}
	bobID := ""
	if l, _ := bBob.do("GET", notifyPath, nil).body["notifications"].([]any); len(l) == 1 {
		bobID, _ = l[0].(map[string]any)["id"].(string)
	}
	// Reading, acknowledging somebody else's entry: not found, untouched.
	for _, act := range []string{"read", "ack"} {
		if r := bAnna.do("POST", notifyPath+"/"+bobID+"/"+act, nil); r.status != http.StatusNotFound {
			t.Fatalf("%s of bob's entry: %d", act, r.status)
		}
	}
	if l, _ := bBob.do("GET", notifyPath, nil).body["notifications"].([]any); l[0].(map[string]any)["read_at"] != nil ||
		l[0].(map[string]any)["acked_at"] != nil {
		t.Fatalf("bob's entry was touched: %v", l)
	}
	// Own entry: read, ack, read-all.
	if r := bBob.do("POST", notifyPath+"/"+bobID+"/ack", nil); r.status != http.StatusNoContent {
		t.Fatalf("ack: %d", r.status)
	}
	r = bBob.do("GET", notifyPath, nil)
	if l, _ := r.body["notifications"].([]any); l[0].(map[string]any)["acked_at"] == nil || r.body["unread"] != float64(0) {
		t.Fatalf("after ack: %s", r.raw)
	}
	if r := bBob.do("POST", notifyPath+"/ghost/read", nil); r.status != http.StatusNotFound {
		t.Fatalf("unknown id: %d", r.status)
	}
	if r := bAnna.do("POST", notifyPath+"/read-all", nil); r.status != http.StatusNoContent {
		t.Fatalf("read-all: %d", r.status)
	}
	if r := bAnna.do("GET", notifyPath, nil); r.body["unread"] != float64(0) {
		t.Fatalf("after read-all: %s", r.raw)
	}
	// An API token is no session: no personal endpoints.
	token, _, err := e.ids.CreateToken(context.Background(), e.user("tokenuser", pw, false).ID, "Skript", json.RawMessage(`{}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	api := e.browser()
	api.origin = ""
	if r := api.do("GET", notifyPath, nil, "Authorization", "Bearer "+token); r.status != http.StatusForbidden {
		t.Fatalf("token reads the center: %d", r.status)
	}
}

func TestNotificationsPagination(t *testing.T) {
	e := newEnv(t)
	b, uid := e.signedIn("anna", false)
	for _, title := range []string{"a", "b", "c"} {
		e.notifyUser(uid, title, notify.LevelInfo)
		time.Sleep(2 * time.Millisecond)
	}
	r := b.do("GET", notifyPath+"?limit=2", nil)
	l, _ := r.body["notifications"].([]any)
	if len(l) != 2 || l[0].(map[string]any)["title"] != "c" || r.body["next_cursor"] == "" {
		t.Fatalf("page 1: %s", r.raw)
	}
	r = b.do("GET", notifyPath+"?limit=2&cursor="+r.body["next_cursor"].(string), nil)
	l, _ = r.body["notifications"].([]any)
	if len(l) != 1 || l[0].(map[string]any)["title"] != "a" || r.body["next_cursor"] != "" {
		t.Fatalf("page 2: %s", r.raw)
	}
	for _, q := range []string{"?limit=0", "?limit=999", "?limit=x", "?cursor=junk"} {
		if r := b.do("GET", notifyPath+q, nil); r.status != http.StatusBadRequest {
			t.Errorf("%s: %d", q, r.status)
		}
	}
}

func TestNotifyPrefs(t *testing.T) {
	e := newEnv(t)
	b, _ := e.signedIn("anna", false)
	if r := b.do("GET", "/api/v1/me/notify-prefs", nil); r.status != http.StatusOK || r.body["quiet_from"] != "" {
		t.Fatalf("default: %d %s", r.status, r.raw)
	}
	r := b.do("PUT", "/api/v1/me/notify-prefs", map[string]any{"quiet_from": " 22:00", "quiet_to": "07:00 "})
	if r.status != http.StatusOK || r.body["quiet_from"] != "22:00" || r.body["quiet_to"] != "07:00" {
		t.Fatalf("put answers the stored prefs: %d %s", r.status, r.raw)
	}
	if r := b.do("GET", "/api/v1/me/notify-prefs", nil); r.body["quiet_from"] != "22:00" || r.body["quiet_to"] != "07:00" {
		t.Fatalf("get: %s", r.raw)
	}
	for _, body := range []map[string]any{{"quiet_from": "22:00", "quiet_to": ""}, {"quiet_from": "9", "quiet_to": "10:00"}, {"nope": 1},
		{"quiet_from": "22:00", "quiet_to": "22:00"}} {
		if r := b.do("PUT", "/api/v1/me/notify-prefs", body); r.status != http.StatusBadRequest {
			t.Errorf("%v: %d", body, r.status)
		}
	}
	// Prefs are per user.
	b2, _ := e.signedIn("bob", false)
	if r := b2.do("GET", "/api/v1/me/notify-prefs", nil); r.body["quiet_from"] != "" {
		t.Fatalf("bob sees anna's prefs: %s", r.raw)
	}
}

// TestWSNotificationOnlyToRecipient: the notification message reaches the
// recipient's connections only, even though the other user is connected.
func TestWSNotificationOnlyToRecipient(t *testing.T) {
	e := newEnv(t)
	bAnna, anna := e.signedIn("anna", false)
	bBob, _ := e.signedIn("bob", false)
	wsAnna, wsBob := bAnna.ws(), bBob.ws()
	wsAnna.subscribe(1) // the round trip: the connection listens
	wsBob.subscribe(1)

	e.notifyUser(anna, "Hallo Anna", notify.LevelWarning)
	m := wsAnna.expect("notification")
	n, _ := m["notification"].(map[string]any)
	if n["title"] != "Hallo Anna" || n["level"] != "warning" || m["unread"] != float64(1) {
		t.Fatalf("message %v", m)
	}
	if msgs := wsBob.collect(300 * time.Millisecond); len(msgs) != 0 {
		t.Fatalf("bob received %v", msgs)
	}
}

// TestWSNotificationRightsFiltered: a notification about a device is
// delivered (and pushed) only to the recipient with view right.
func TestWSNotificationRightsFiltered(t *testing.T) {
	e := newEnv(t)
	bAnna, anna := e.signedIn("anna", false)
	bBob, bob := e.signedIn("bob", false)
	d, c := e.simDevice("lampe", capOf("lampe.l", "l", devices.CapLight))
	e.grant(policy.Grant{UserID: anna, Target: policy.TargetDevice, TargetID: d, Level: policy.LevelView})
	wsAnna, wsBob := bAnna.ws(), bBob.ws()
	wsAnna.subscribe(1)
	wsBob.subscribe(1)

	res, err := e.notify.Send(context.Background(), notify.Notification{Level: notify.LevelInfo, Title: "Lampe an",
		CapabilityIDs: []string{c["lampe.l"]}, Recipients: notify.Recipients{UserIDs: []string{anna, bob}}}, "test")
	if err != nil || len(res.Delivered) != 1 || len(res.Omitted) != 1 {
		t.Fatalf("send: %+v %v", res, err)
	}
	wsAnna.expect("notification")
	if msgs := wsBob.collect(300 * time.Millisecond); len(msgs) != 0 {
		t.Fatalf("bob received %v", msgs)
	}
	if l, _ := bBob.do("GET", notifyPath, nil).body["notifications"].([]any); len(l) != 0 {
		t.Fatalf("bob's center: %v", l)
	}
}

// TestWSNotificationReadChangeReachesOtherTab: reading in one session
// tells the user's other connections (no entry: reload).
func TestWSNotificationReadChangeReachesOtherTab(t *testing.T) {
	e := newEnv(t)
	b, uid := e.signedIn("anna", false)
	e.notifyUser(uid, "x", notify.LevelInfo)
	id := b.do("GET", notifyPath, nil).body["notifications"].([]any)[0].(map[string]any)["id"].(string)
	w := b.ws()
	w.subscribe(1)
	if r := b.do("POST", notifyPath+"/"+id+"/read", nil); r.status != http.StatusNoContent {
		t.Fatal(r.status)
	}
	m := w.expect("notification")
	if _, has := m["notification"]; has || m["unread"] != float64(0) {
		t.Fatalf("message %v", m)
	}
}

func TestNotificationsDelete(t *testing.T) {
	e := newEnv(t)
	bAnna, anna := e.signedIn("anna", false)
	bBob, bob := e.signedIn("bob", false)
	anon := e.browser()
	e.notifyUser(anna, "info", notify.LevelInfo)
	e.notifyUser(anna, "kritisch", notify.LevelCritical)
	e.notifyUser(bob, "fuer bob", notify.LevelInfo)

	ids := map[string]string{}
	for _, b := range []*browser{bAnna, bBob} {
		l, _ := b.do("GET", notifyPath, nil).body["notifications"].([]any)
		for _, it := range l {
			m := it.(map[string]any)
			ids[m["title"].(string)] = m["id"].(string)
		}
	}

	if r := anon.do("DELETE", notifyPath+"/"+ids["info"], nil); r.status != http.StatusUnauthorized {
		t.Fatalf("anonymous: %d", r.status)
	}
	if r := anon.do("POST", notifyPath+"/delete-read", nil); r.status != http.StatusUnauthorized {
		t.Fatalf("anonymous delete-read: %d", r.status)
	}
	// Somebody else's and unknown entries: 404, untouched.
	if r := bAnna.do("DELETE", notifyPath+"/"+ids["fuer bob"], nil); r.status != http.StatusNotFound {
		t.Fatalf("bob's entry: %d", r.status)
	}
	if r := bAnna.do("DELETE", notifyPath+"/ghost", nil); r.status != http.StatusNotFound {
		t.Fatalf("unknown id: %d", r.status)
	}
	if l, _ := bBob.do("GET", notifyPath, nil).body["notifications"].([]any); len(l) != 1 {
		t.Fatalf("bob's entry was deleted: %v", l)
	}
	// An unacknowledged critical entry: 409 until acknowledged.
	if r := bAnna.do("DELETE", notifyPath+"/"+ids["kritisch"], nil); r.status != http.StatusConflict || !strings.Contains(string(r.raw), `"conflict"`) {
		t.Fatalf("unacknowledged critical: %d %s", r.status, r.raw)
	}
	// delete-read keeps unread and pending critical entries.
	if r := bAnna.do("POST", notifyPath+"/delete-read", nil); r.status != http.StatusOK || r.body["deleted"] != float64(0) {
		t.Fatalf("delete-read without read entries: %d %s", r.status, r.raw)
	}
	bAnna.do("POST", notifyPath+"/"+ids["info"]+"/read", nil)
	bAnna.do("POST", notifyPath+"/"+ids["kritisch"]+"/read", nil)
	if r := bAnna.do("POST", notifyPath+"/delete-read", nil); r.status != http.StatusOK || r.body["deleted"] != float64(1) {
		t.Fatalf("delete-read: %d %s", r.status, r.raw)
	}
	r := bAnna.do("GET", notifyPath, nil)
	if l, _ := r.body["notifications"].([]any); len(l) != 1 || l[0].(map[string]any)["title"] != "kritisch" {
		t.Fatalf("remaining: %s", r.raw)
	}
	if bBob.do("GET", notifyPath, nil).body["unread"] != float64(1) {
		t.Fatal("delete-read touched bob")
	}
	if r := bAnna.do("POST", notifyPath+"/"+ids["kritisch"]+"/ack", nil); r.status != http.StatusNoContent {
		t.Fatalf("ack: %d", r.status)
	}
	if r := bAnna.do("DELETE", notifyPath+"/"+ids["kritisch"], nil); r.status != http.StatusNoContent {
		t.Fatalf("delete acknowledged: %d", r.status)
	}
	if r := bAnna.do("DELETE", notifyPath+"/"+ids["kritisch"], nil); r.status != http.StatusNotFound {
		t.Fatalf("delete twice: %d", r.status)
	}
	if l, _ := bAnna.do("GET", notifyPath, nil).body["notifications"].([]any); len(l) != 0 {
		t.Fatalf("entries left: %v", l)
	}
}
