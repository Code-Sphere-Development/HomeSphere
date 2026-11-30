package api

import (
	"bytes"
	"net/http"
	"testing"
)

func TestNotifyGroupsAdminAPI(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedIn("admin", true)
	user, _ := e.signedIn("anna", false)

	if r := user.do("GET", "/api/v1/admin/notify/groups", nil); r.status != http.StatusForbidden {
		t.Fatalf("user list: %d", r.status)
	}
	if r := admin.do("GET", "/api/v1/admin/notify/groups", nil); r.status != http.StatusOK || !bytes.Contains(r.raw, []byte(`"groups":[]`)) {
		t.Fatalf("empty list: %d %s", r.status, r.raw)
	}
	if r := admin.do("GET", "/api/v1/admin/notify/channels", nil); r.status != http.StatusOK || !bytes.Contains(r.raw, []byte(`"channels":[`)) {
		t.Fatalf("channels: %d %s", r.status, r.raw)
	}
	r := admin.do("POST", "/api/v1/admin/notify/groups", map[string]any{"name": "Familie", "members": []map[string]string{{"kind": "device", "id": "spk1"}}})
	if r.status != http.StatusCreated {
		t.Fatalf("create: %d %s", r.status, r.raw)
	}
	id, _ := r.body["id"].(string)
	if r := admin.do("POST", "/api/v1/admin/notify/groups", map[string]any{"name": "familie"}); r.status != http.StatusBadRequest {
		t.Fatalf("duplicate: %d", r.status)
	}
	if r := admin.do("POST", "/api/v1/admin/notify/groups", map[string]any{"name": "X", "members": []map[string]string{{"kind": "role", "id": "r"}}}); r.status != http.StatusBadRequest {
		t.Fatalf("bad member: %d", r.status)
	}
	if r := admin.do("PUT", "/api/v1/admin/notify/groups/"+id, map[string]any{"name": "Familie 2", "members": []any{}}); r.status != http.StatusOK || r.body["name"] != "Familie 2" {
		t.Fatalf("update: %d %s", r.status, r.raw)
	}
	if r := admin.do("PUT", "/api/v1/admin/notify/groups/nope", map[string]any{"name": "Y"}); r.status != http.StatusNotFound {
		t.Fatalf("update unknown: %d", r.status)
	}
	if r := admin.do("DELETE", "/api/v1/admin/notify/groups/"+id, nil); r.status != http.StatusNoContent {
		t.Fatalf("delete: %d", r.status)
	}
	var n int
	if err := e.db.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action LIKE 'notify.group_%'`).Scan(&n); err != nil || n != 3 {
		t.Fatalf("audit: %d %v", n, err)
	}
}
