package api

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"smarthome/internal/backup"
)

// doRaw sends a raw body (not JSON) and returns the response with its
// raw body.
func (b *browser) doRaw(method, path, contentType string, body []byte) result {
	b.e.t.Helper()
	req, err := http.NewRequest(method, b.e.srv.URL+path, bytes.NewReader(body))
	if err != nil {
		b.e.t.Fatal(err)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	req.Header.Set("Origin", b.origin)
	resp, err := b.client.Do(req)
	if err != nil {
		b.e.t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	out := result{status: resp.StatusCode, header: resp.Header, raw: raw, resp: resp}
	_ = json.Unmarshal(raw, &out.body)
	return out
}

func TestBackupEndpoints(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.adminBrowser("admin")
	e.user("anna", pw, false)
	anna := e.browser()
	anna.login("anna", pw)

	if r := anna.do("GET", "/api/v1/admin/backups", nil); r.status != http.StatusForbidden {
		t.Fatalf("non-admin: %d", r.status)
	}
	if r := admin.do("GET", "/api/v1/admin/backups", nil); r.status != http.StatusOK || len(r.body["backups"].([]any)) != 0 {
		t.Fatalf("empty list: %d %s", r.status, r.raw)
	}
	r := admin.do("POST", "/api/v1/admin/backups", nil)
	if r.status != http.StatusCreated {
		t.Fatalf("create: %d %s", r.status, r.raw)
	}
	name, _ := r.body["name"].(string)
	if !strings.HasPrefix(name, "smarthome-") || r.body["kind"] != "backup" {
		t.Fatalf("created %s", r.raw)
	}
	r = admin.do("GET", "/api/v1/admin/backups", nil)
	if list := r.body["backups"].([]any); len(list) != 1 || list[0].(map[string]any)["name"] != name {
		t.Fatalf("list %s", r.raw)
	}

	r = admin.do("GET", "/api/v1/admin/backups/"+name+"/download", nil)
	if r.status != http.StatusOK || !bytes.HasPrefix(r.raw, []byte{0x1f, 0x8b}) {
		t.Fatalf("download: %d", r.status)
	}
	if ct := r.header.Get("Content-Type"); ct != "application/gzip" {
		t.Fatalf("Content-Type %q", ct)
	}
	if zr, err := gzip.NewReader(bytes.NewReader(r.raw)); err != nil {
		t.Fatal(err)
	} else if head, _ := io.ReadAll(io.LimitReader(zr, 15)); !bytes.HasPrefix(head, []byte("SQLite format 3")) {
		t.Fatalf("download is not a gzipped database: %q", head)
	}
	if cd := r.header.Get("Content-Disposition"); cd != `attachment; filename="`+name+`"` {
		t.Fatalf("Content-Disposition %q", cd)
	}
	if r := admin.do("GET", "/api/v1/admin/backups/..%2Fsmarthome.db/download", nil); r.status != http.StatusBadRequest &&
		r.status != http.StatusNotFound {
		t.Fatalf("traversal: %d", r.status)
	}
	if r := admin.do("GET", "/api/v1/admin/backups/smarthome.db/download", nil); r.status != http.StatusBadRequest {
		t.Fatalf("invalid name: %d", r.status)
	}

	if r := admin.do("DELETE", "/api/v1/admin/backups/"+name, nil); r.status != http.StatusNoContent {
		t.Fatalf("delete: %d %s", r.status, r.raw)
	}
	if r := admin.do("DELETE", "/api/v1/admin/backups/"+name, nil); r.status != http.StatusNotFound {
		t.Fatalf("delete again: %d", r.status)
	}
	for _, action := range []string{"backup.create", "backup.download", "backup.delete"} {
		if !e.hasAudit(action, "") {
			t.Errorf("%s not audited", action)
		}
	}
}

func TestRestoreStagesAndRestarts(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.adminBrowser("admin")
	r := admin.do("POST", "/api/v1/admin/backups", nil)
	name, _ := r.body["name"].(string)

	r = admin.do("POST", "/api/v1/admin/backups/"+name+"/restore", nil)
	if r.status != http.StatusAccepted || r.body["restarting"] != true {
		t.Fatalf("restore: %d %s", r.status, r.raw)
	}
	if _, err := os.Stat(e.layout.RestorePending()); err != nil {
		t.Fatalf("not staged: %v", err)
	}
	if e.restarts.Load() != 1 {
		t.Fatalf("restarts %d", e.restarts.Load())
	}
	os.Remove(e.layout.RestorePending())

	// Upload: a valid backup is staged, anything else rejected.
	raw, err := os.ReadFile(filepath.Join(e.layout.Backups(), name))
	if err != nil {
		t.Fatal(err)
	}
	r = admin.doRaw("POST", "/api/v1/admin/backups/upload", "application/octet-stream", []byte("no database"))
	if r.status != http.StatusBadRequest || r.errCode() != CodeInvalidBackup {
		t.Fatalf("invalid upload: %d %s", r.status, r.raw)
	}
	if e.restarts.Load() != 1 {
		t.Fatal("rejected upload restarted")
	}
	r = admin.doRaw("POST", "/api/v1/admin/backups/upload", "application/octet-stream", raw)
	if r.status != http.StatusAccepted {
		t.Fatalf("upload: %d %s", r.status, r.raw)
	}
	if e.restarts.Load() != 2 {
		t.Fatalf("restarts %d", e.restarts.Load())
	}
	n := 0
	for _, en := range e.auditEntries() {
		if en.Action == "backup.restore" {
			n++
		}
	}
	if n != 2 {
		t.Fatalf("restores audited %d times", n)
	}
}

func TestExportAndImportEndpoints(t *testing.T) {
	e := newEnv(t)
	admin, adminUser := e.adminBrowser("admin")
	ctx := context.Background()
	if _, err := e.devices.CreateArea(ctx, "Küche"); err != nil {
		t.Fatal(err)
	}
	r := admin.do("GET", "/api/v1/admin/export", nil)
	if r.status != http.StatusOK || r.header.Get("Content-Type") != "application/zip" ||
		!strings.HasPrefix(r.header.Get("Content-Disposition"), `attachment; filename="smarthome-export-`) {
		t.Fatalf("export: %d %v", r.status, r.header)
	}
	b, err := backup.ReadZip(r.raw)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b["areas.yaml"]), "Küche") || strings.Contains(string(b["users.yaml"]), "argon2") {
		t.Fatalf("export content: %s / %s", b["areas.yaml"], b["users.yaml"])
	}

	// Rename the area in the export and import it: dry run first.
	b["areas.yaml"] = bytes.ReplaceAll(b["areas.yaml"], []byte("Küche"), []byte("Wohnküche"))
	var zbuf bytes.Buffer
	if err := b.WriteZip(&zbuf); err != nil {
		t.Fatal(err)
	}
	r = admin.doRaw("POST", "/api/v1/admin/import?dry_run=true", "application/zip", zbuf.Bytes())
	if r.status != http.StatusOK || r.body["dry_run"] != true {
		t.Fatalf("dry run: %d %s", r.status, r.raw)
	}
	if !strings.Contains(string(r.raw), `"action":"update"`) {
		t.Fatalf("dry run changes: %s", r.raw)
	}
	if areas, _ := e.devices.ListAreas(ctx); areas[0].Name != "Küche" {
		t.Fatal("dry run applied")
	}
	if e.hasAudit("config.import", "") {
		t.Fatal("dry run audited")
	}
	r = admin.doRaw("POST", "/api/v1/admin/import", "application/zip", zbuf.Bytes())
	if r.status != http.StatusOK || r.body["dry_run"] != false {
		t.Fatalf("import: %d %s", r.status, r.raw)
	}
	if areas, _ := e.devices.ListAreas(ctx); areas[0].Name != "Wohnküche" {
		t.Fatal("import not applied")
	}
	for _, action := range []string{"config.export", "config.import"} {
		if !e.hasAudit(action, "") {
			t.Errorf("%s not audited", action)
		}
	}

	// The importing admin cannot take away their own admin flag.
	users := strings.Replace(string(b["users.yaml"]), "is_admin: true", "is_admin: false", 1)
	if !strings.Contains(users, adminUser.ID) {
		t.Fatalf("users.yaml %s", users)
	}
	var zbuf2 bytes.Buffer
	if err := (backup.Bundle{"users.yaml": []byte(users)}).WriteZip(&zbuf2); err != nil {
		t.Fatal(err)
	}
	r = admin.doRaw("POST", "/api/v1/admin/import", "application/zip", zbuf2.Bytes())
	if r.status != http.StatusBadRequest || r.errCode() != CodeInvalidInput {
		t.Fatalf("own demotion: %d %s", r.status, r.raw)
	}
	r = admin.doRaw("POST", "/api/v1/admin/import", "application/zip", []byte("not a zip"))
	if r.status != http.StatusBadRequest {
		t.Fatalf("garbage: %d %s", r.status, r.raw)
	}
	r = admin.doRaw("POST", "/api/v1/admin/import?dry_run=maybe", "application/zip", zbuf.Bytes())
	if r.status != http.StatusBadRequest {
		t.Fatalf("bad dry_run: %d", r.status)
	}
	// The ZIP is a real archive (not only something ReadZip accepts).
	if _, err := zip.NewReader(bytes.NewReader(zbuf.Bytes()), int64(zbuf.Len())); err != nil {
		t.Fatal(err)
	}
}

func TestRecoveryKeyNeedsPassword(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.adminBrowser("admin")
	r := admin.do("POST", "/api/v1/admin/recovery-key", map[string]string{"password": "falsch"})
	if r.status != http.StatusForbidden || r.errCode() != CodeInvalidCredentials {
		t.Fatalf("wrong password: %d %s", r.status, r.raw)
	}
	if _, ok := r.body["key"]; ok {
		t.Fatal("key revealed")
	}
	if !e.hasAudit("security.recovery_key", CodeInvalidCredentials) {
		t.Error("failed attempt not audited")
	}
	r = admin.do("POST", "/api/v1/admin/recovery-key", map[string]string{"password": pw})
	if r.status != http.StatusOK {
		t.Fatalf("reveal: %d %s", r.status, r.raw)
	}
	key, _ := r.body["key"].(string)
	raw, _ := os.ReadFile(e.layout.SecretKey())
	if dec, err := base64.StdEncoding.DecodeString(key); err != nil || !bytes.Equal(dec, raw) {
		t.Fatal("key is not the secret key")
	}
	if w, _ := r.body["warning"].(string); !strings.Contains(w, "secret") {
		t.Fatalf("warning %q", w)
	}
	if !e.hasAudit("security.recovery_key", "ok") {
		t.Error("reveal not audited")
	}
	for _, en := range e.auditEntries() {
		if d, _ := json.Marshal(en.Details); strings.Contains(string(d), key) {
			t.Fatal("key in the audit log")
		}
	}
	// Rate limited like the sign-in.
	limited := false
	for i := 0; i < DefaultLoginRatePerMinute+1; i++ {
		if r := admin.do("POST", "/api/v1/admin/recovery-key", map[string]string{"password": "falsch"}); r.status == http.StatusTooManyRequests {
			limited = true
			break
		}
	}
	if !limited {
		t.Fatal("no rate limit")
	}
}

func TestBackupTargetDirMustBeWritable(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.adminBrowser("admin")
	r := admin.do("PATCH", "/api/v1/admin/settings", map[string]any{"backup_target_dir": filepath.Join(t.TempDir(), "not-mounted")})
	if r.status != http.StatusBadRequest || r.errCode() != CodeInvalidInput {
		t.Fatalf("missing dir: %d %s", r.status, r.raw)
	}
	target := t.TempDir()
	if r := admin.do("PATCH", "/api/v1/admin/settings", map[string]any{"backup_target_dir": target}); r.status != http.StatusOK {
		t.Fatalf("writable dir: %d %s", r.status, r.raw)
	}
	r = admin.do("POST", "/api/v1/admin/backups", nil)
	name, _ := r.body["name"].(string)
	if _, err := os.Stat(filepath.Join(target, name)); err != nil {
		t.Fatalf("manual backup not copied to the target: %v", err)
	}
}
