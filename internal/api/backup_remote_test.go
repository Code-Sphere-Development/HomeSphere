package api

import (
	"bytes"
	"net/http"
	"testing"
)

func TestBackupRemoteAPI(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedIn("admin", true)
	user, _ := e.signedIn("anna", false)

	if r := user.do("GET", "/api/v1/admin/backup-remote", nil); r.status != http.StatusForbidden {
		t.Fatalf("user: %d", r.status)
	}
	if r := admin.do("GET", "/api/v1/admin/backup-remote", nil); r.status != http.StatusOK || !bytes.Contains(r.raw, []byte(`"remote":null`)) {
		t.Fatalf("unset: %d %s", r.status, r.raw)
	}
	if r := admin.do("POST", "/api/v1/admin/backup-remote/test", nil); r.status != http.StatusNotFound {
		t.Fatalf("test unset: %d", r.status)
	}
	if r := admin.do("PUT", "/api/v1/admin/backup-remote", map[string]any{"url": "https://u:p@cloud.example/dav"}); r.status != http.StatusBadRequest {
		t.Fatalf("credentials in URL: %d %s", r.status, r.raw)
	}
	r := admin.do("PUT", "/api/v1/admin/backup-remote", map[string]any{"url": "http://127.0.0.1:1/dav", "username": "anna", "password": "geheim", "enabled": true})
	if r.status != http.StatusOK || !bytes.Contains(r.raw, []byte(`"has_password":true`)) || bytes.Contains(r.raw, []byte("geheim")) {
		t.Fatalf("set: %d %s", r.status, r.raw)
	}
	// Nothing listens there: the test reports the failure in its answer.
	if r := admin.do("POST", "/api/v1/admin/backup-remote/test", nil); r.status != http.StatusOK || r.body["ok"] != false {
		t.Fatalf("test: %d %s", r.status, r.raw)
	}
	var details string
	if err := e.db.QueryRow(`SELECT details FROM audit_log WHERE action = 'backup.remote_set'`).Scan(&details); err != nil || bytes.Contains([]byte(details), []byte("geheim")) {
		t.Fatalf("audit: %q %v", details, err)
	}
	if r := admin.do("DELETE", "/api/v1/admin/backup-remote", nil); r.status != http.StatusNoContent {
		t.Fatalf("delete: %d", r.status)
	}
}

func TestBackupRemoteOneDriveAPI(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedIn("admin", true)
	user, _ := e.signedIn("anna", false)

	if r := user.do("POST", "/api/v1/admin/backup-remote/onedrive/login", nil); r.status != http.StatusForbidden {
		t.Fatalf("user: %d", r.status)
	}
	// Without a target there is nothing to sign in to (no contact to Microsoft).
	if r := admin.do("POST", "/api/v1/admin/backup-remote/onedrive/login", nil); r.status != http.StatusNotFound {
		t.Fatalf("login unset: %d %s", r.status, r.raw)
	}
	if r := admin.do("PUT", "/api/v1/admin/backup-remote", map[string]any{"kind": "onedrive", "client_id": "nope"}); r.status != http.StatusBadRequest {
		t.Fatalf("bad client id: %d %s", r.status, r.raw)
	}
	r := admin.do("PUT", "/api/v1/admin/backup-remote", map[string]any{"kind": "onedrive", "client_id": "0a1b2c3d-1111-2222-3333-444455556666", "enabled": true})
	if r.status != http.StatusOK || !bytes.Contains(r.raw, []byte(`"kind":"onedrive"`)) || !bytes.Contains(r.raw, []byte(`"connected":false`)) {
		t.Fatalf("set: %d %s", r.status, r.raw)
	}
	if r := admin.do("GET", "/api/v1/admin/backup-remote/onedrive/login", nil); r.status != http.StatusOK || r.body["status"] != "none" {
		t.Fatalf("status: %d %s", r.status, r.raw)
	}
	if r := admin.do("POST", "/api/v1/admin/backup-remote/test", nil); r.status != http.StatusOK || r.body["ok"] != false {
		t.Fatalf("test unsigned: %d %s", r.status, r.raw)
	}
}
