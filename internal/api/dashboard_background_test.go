package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

var testPNG = append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte{7}, 64)...)

// raw sends data as the raw body (like the web UI uploading a file).
func (b *browser) raw(method, path string, data []byte) result {
	b.e.t.Helper()
	req, err := http.NewRequest(method, b.e.srv.URL+path, bytes.NewReader(data))
	if err != nil {
		b.e.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	if method != http.MethodGet {
		req.Header.Set("Origin", b.origin)
	}
	resp, err := b.client.Do(req)
	if err != nil {
		b.e.t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return result{status: resp.StatusCode, header: resp.Header, raw: body, resp: resp}
}

func bgURL(id string) string   { return "/api/v1/dashboards/" + id + "/background-image" }
func bgAdmin(id string) string { return "/api/v1/admin/dashboards/" + id + "/background-image" }

func TestBackgroundImageUploadAndServe(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedIn("admin", true)
	id, slug := newDash(t, admin, "Haus", nil)

	if r := admin.raw("PUT", bgAdmin(id), testPNG); r.status != 200 {
		t.Fatalf("put: %d %s", r.status, r.raw)
	}
	r := admin.raw("GET", bgURL(id), nil)
	if r.status != 200 || !bytes.Equal(r.raw, testPNG) || r.header.Get("Content-Type") != "image/png" ||
		r.header.Get("X-Content-Type-Options") != "nosniff" || r.header.Get("Cache-Control") != "private, max-age=300" ||
		r.header.Get("ETag") == "" {
		t.Fatalf("get: %d %v", r.status, r.header)
	}
	etag := r.header.Get("ETag")
	if r := admin.do("GET", bgURL(id), nil, "If-None-Match", etag); r.status != 304 {
		t.Fatalf("etag: %d", r.status)
	}

	// The dashboard carries the setting and the versioned URL.
	g := admin.do("GET", dashPath+"/"+slug, nil)
	bg := g.body["dashboard"].(map[string]any)["background"].(map[string]any)
	url1, _ := bg["url"].(string)
	if bg["kind"] != "image" || bg["dim"].(float64) != 40 || url1 == "" {
		t.Fatalf("view: %v", bg)
	}

	// A replacement changes ETag and ?v=.
	other := append(append([]byte{}, testPNG...), 1, 2, 3)
	if r := admin.raw("PUT", bgAdmin(id), other); r.status != 200 {
		t.Fatalf("replace: %d", r.status)
	}
	if r := admin.raw("GET", bgURL(id), nil); r.header.Get("ETag") == etag || !bytes.Equal(r.raw, other) {
		t.Fatalf("etag unchanged")
	}
	g = admin.do("GET", dashPath+"/"+slug, nil)
	if u := g.body["dashboard"].(map[string]any)["background"].(map[string]any)["url"]; u == url1 || u == nil {
		t.Fatalf("v unchanged: %v", u)
	}
	found := false
	for _, en := range e.auditEntries() {
		found = found || en.Action == "dashboard.background.put"
	}
	if !found {
		t.Fatal("no audit entry")
	}
}

func TestBackgroundImageRefusals(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedIn("admin", true)
	anna, _ := e.signedIn("anna", false)
	id, _ := newDash(t, admin, "Haus", nil)

	big := append(append([]byte{}, testPNG...), make([]byte, 6<<20)...)
	if r := admin.raw("PUT", bgAdmin(id), big); r.status != 413 {
		t.Fatalf("6 MB: %d", r.status)
	}
	mid := append(append([]byte{}, testPNG...), make([]byte, 5<<20)...) // just over 5 MiB, inside the margin
	if r := admin.raw("PUT", bgAdmin(id), mid); r.status != 413 {
		t.Fatalf("5 MiB+: %d", r.status)
	}
	svg := []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`)
	if r := admin.raw("PUT", bgAdmin(id)+"?name=a.png", svg); r.status != 415 {
		t.Fatalf("svg: %d", r.status)
	}
	if r := anna.raw("PUT", bgAdmin(id), testPNG); r.status != 403 {
		t.Fatalf("non admin put: %d", r.status)
	}
	if r := anna.raw("DELETE", bgAdmin(id), nil); r.status != 403 {
		t.Fatalf("non admin delete: %d", r.status)
	}
	if r := admin.raw("PUT", bgAdmin("nope"), testPNG); r.status != 404 {
		t.Fatalf("missing dashboard: %d", r.status)
	}
}

func TestBackgroundImageVisibility(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedIn("admin", true)
	anna, annaID := e.signedIn("anna", false)
	id, _ := newDash(t, admin, "Haus", nil)
	if r := admin.raw("PUT", bgAdmin(id), testPNG); r.status != 200 {
		t.Fatal(r.status)
	}
	if r := anna.raw("GET", bgURL(id), nil); r.status != 404 {
		t.Fatalf("no access: %d", r.status)
	}
	allow(t, admin, id, annaID)
	if r := anna.raw("GET", bgURL(id), nil); r.status != 200 {
		t.Fatalf("with access: %d", r.status)
	}
	// An API token has the rights of its user: no access, 404; access, 200.
	tok, _, err := e.ids.CreateToken(context.Background(), annaID, "bg", json.RawMessage(`{}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	if r := admin.do("GET", bgURL(id), nil, "Authorization", "Bearer "+tok); r.status != 200 {
		t.Fatalf("token (admin cookie wins or token ok): %d", r.status)
	}
	other := e.browser()
	if r := other.do("GET", bgURL(id), nil, "Authorization", "Bearer "+tok); r.status != 200 {
		t.Fatalf("token with access: %d", r.status)
	}
	id3, _ := newDash(t, admin, "Privat", nil)
	admin.raw("PUT", bgAdmin(id3), testPNG)
	if r := other.do("GET", bgURL(id3), nil, "Authorization", "Bearer "+tok); r.status != 404 {
		t.Fatalf("token without access: %d", r.status)
	}
	// Unknown dashboard and a dashboard without image look the same: 404.
	id2, _ := newDash(t, admin, "Leer", nil)
	if r := admin.raw("GET", bgURL(id2), nil); r.status != 404 {
		t.Fatalf("no image: %d", r.status)
	}
}

func TestBackgroundPatch(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedIn("admin", true)
	id, _ := newDash(t, admin, "Haus", nil)
	patch := func(bg map[string]any) result {
		return admin.do("PATCH", "/api/v1/admin/dashboards/"+id, map[string]any{"background": bg})
	}
	if r := patch(map[string]any{"kind": "image", "dim": 40}); r.status != 400 {
		t.Fatalf("image without file: %d %s", r.status, r.raw)
	}
	if r := patch(map[string]any{"kind": "preset", "preset": "neon"}); r.status != 400 {
		t.Fatalf("unknown preset: %d", r.status)
	}
	r := patch(map[string]any{"kind": "preset", "preset": "dusk"})
	if r.status != 200 || r.body["background"].(map[string]any)["preset"] != "dusk" {
		t.Fatalf("preset: %d %s", r.status, r.raw)
	}
	admin.raw("PUT", bgAdmin(id), testPNG)
	if r := patch(map[string]any{"kind": "image", "dim": 85}); r.status != 400 {
		t.Fatalf("dim 85: %d", r.status)
	}
	r = patch(map[string]any{"kind": "image", "dim": 70})
	if r.status != 200 || r.body["background"].(map[string]any)["dim"].(float64) != 70 {
		t.Fatalf("dim 70: %d %s", r.status, r.raw)
	}
	r = patch(map[string]any{"kind": "image"})
	if r.status != 200 || r.body["background"].(map[string]any)["dim"].(float64) != 40 {
		t.Fatalf("default dim: %d %s", r.status, r.raw)
	}
}

func TestBackgroundImageDeleteAndDashboardDelete(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedIn("admin", true)
	id, slug := newDash(t, admin, "Haus", nil)
	admin.raw("PUT", bgAdmin(id), testPNG)
	if r := admin.raw("DELETE", bgAdmin(id), nil); r.status != 204 {
		t.Fatalf("delete: %d", r.status)
	}
	g := admin.do("GET", dashPath+"/"+slug, nil)
	if k := g.body["dashboard"].(map[string]any)["background"].(map[string]any)["kind"]; k != "none" {
		t.Fatalf("kind after delete: %v", k)
	}
	if r := admin.raw("GET", bgURL(id), nil); r.status != 404 {
		t.Fatalf("gone: %d", r.status)
	}

	admin.raw("PUT", bgAdmin(id), testPNG)
	file := filepath.Join(e.layout.DashboardBackgrounds(), id)
	if _, err := os.Stat(file); err != nil {
		t.Fatal(err)
	}
	if r := admin.do("DELETE", "/api/v1/admin/dashboards/"+id, nil); r.status != 204 {
		t.Fatalf("delete dashboard: %d", r.status)
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatalf("file stays: %v", err)
	}
}

// An image kept behind a preset is announced (has_image plus url), so the
// settings dialog can switch back to it without a new upload.
func TestBackgroundHasImage(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedIn("admin", true)
	id, slug := newDash(t, admin, "Haus", nil)
	view := func() map[string]any {
		g := admin.do("GET", dashPath+"/"+slug, nil)
		return g.body["dashboard"].(map[string]any)["background"].(map[string]any)
	}
	if bg := view(); bg["has_image"] == true || bg["url"] != nil {
		t.Fatalf("without image: %v", bg)
	}
	r := admin.raw("PUT", bgAdmin(id), testPNG)
	var put struct {
		Background map[string]any `json:"background"`
	}
	if r.status != 200 || json.Unmarshal(r.raw, &put) != nil || put.Background["has_image"] != true {
		t.Fatalf("put: %d %s", r.status, r.raw)
	}
	if bg := view(); bg["kind"] != "image" || bg["has_image"] != true || bg["url"] == nil {
		t.Fatalf("image: %v", bg)
	}
	r = admin.do("PATCH", "/api/v1/admin/dashboards/"+id, map[string]any{"background": map[string]any{"kind": "preset", "preset": "ocean"}})
	if r.status != 200 || r.body["background"].(map[string]any)["has_image"] != true {
		t.Fatalf("patch: %d %s", r.status, r.raw)
	}
	if bg := view(); bg["kind"] != "preset" || bg["has_image"] != true || bg["url"] == nil {
		t.Fatalf("preset over image: %v", bg)
	}
	// Back to the kept image without an upload.
	r = admin.do("PATCH", "/api/v1/admin/dashboards/"+id, map[string]any{"background": map[string]any{"kind": "image", "dim": 20}})
	if r.status != 200 {
		t.Fatalf("back to image: %d %s", r.status, r.raw)
	}
	if r := admin.raw("DELETE", bgAdmin(id), nil); r.status != 204 {
		t.Fatalf("delete: %d", r.status)
	}
	if bg := view(); bg["has_image"] == true || bg["url"] != nil {
		t.Fatalf("after delete: %v", bg)
	}
}
