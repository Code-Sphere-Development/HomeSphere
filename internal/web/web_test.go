package web

import (
	"crypto/sha256"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

const inlineScript = "\n  window.__boot = 1;\n"

func builtFS() fstest.MapFS {
	return fstest.MapFS{
		"placeholder.html": {Data: []byte("placeholder")},
		"app/index.html": {Data: []byte(`<!doctype html><html><body><script>` + inlineScript +
			`</script><script src="/x.js"></script>app-index</body></html>`)},
		"app/_app/immutable/entry/start.abc.js": {Data: []byte("console.log(1)")},
		"app/icons/icon-192.png":                {Data: []byte("png")},
		"app/manifest.webmanifest":              {Data: []byte(`{"name":"x"}`)},
	}
}

func get(t *testing.T, h http.Handler, method, path string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, path, nil))
	return rec
}

func body(rec *httptest.ResponseRecorder) string {
	b, _ := io.ReadAll(rec.Result().Body)
	return string(b)
}

func TestPlaceholderWithoutBuild(t *testing.T) {
	h := newHandler(fstest.MapFS{"placeholder.html": {Data: []byte("placeholder")}})
	for _, p := range []string{"/", "/some/route"} {
		rec := get(t, h, http.MethodGet, p)
		if rec.Code != http.StatusOK || body(rec) != "placeholder" {
			t.Fatalf("%s: %d %q", p, rec.Code, body(rec))
		}
		if rec.Header().Get("Cache-Control") != "no-cache" {
			t.Errorf("%s: Cache-Control %q", p, rec.Header().Get("Cache-Control"))
		}
	}
}

func TestIndexAndSPAFallback(t *testing.T) {
	h := newHandler(builtFS())
	for _, p := range []string{"/", "/index.html", "/some/route", "/invite/abc", "/login"} {
		rec := get(t, h, http.MethodGet, p)
		if rec.Code != http.StatusOK || !strings.Contains(body(rec), "app-index") {
			t.Fatalf("%s: %d %q", p, rec.Code, body(rec))
		}
		if got := rec.Header().Get("Cache-Control"); got != "no-cache" {
			t.Errorf("%s: Cache-Control %q, want no-cache", p, got)
		}
		if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
			t.Errorf("%s: Content-Type %q", p, ct)
		}
	}
}

func TestAssets(t *testing.T) {
	h := newHandler(builtFS())
	rec := get(t, h, http.MethodGet, "/_app/immutable/entry/start.abc.js")
	if rec.Code != http.StatusOK || body(rec) != "console.log(1)" {
		t.Fatalf("immutable asset: %d", rec.Code)
	}
	if got := rec.Header().Get("Cache-Control"); got != "public, max-age=31536000, immutable" {
		t.Errorf("immutable Cache-Control %q", got)
	}
	if got := rec.Header().Get("Content-Type"); !strings.Contains(got, "javascript") {
		t.Errorf("js Content-Type %q", got)
	}
	rec = get(t, h, http.MethodGet, "/icons/icon-192.png")
	if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") == "public, max-age=31536000, immutable" {
		t.Errorf("icon: %d %q", rec.Code, rec.Header().Get("Cache-Control"))
	}
	rec = get(t, h, http.MethodGet, "/manifest.webmanifest")
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "application/manifest+json" {
		t.Errorf("manifest: %d %q", rec.Code, rec.Header().Get("Content-Type"))
	}
}

func TestMissingAssetsAre404NotIndex(t *testing.T) {
	h := newHandler(builtFS())
	for _, p := range []string{"/_app/immutable/gone.js", "/missing.png", "/_app/nope"} {
		if rec := get(t, h, http.MethodGet, p); rec.Code != http.StatusNotFound {
			t.Errorf("%s: %d, want 404", p, rec.Code)
		}
	}
}

func TestMethodsAndPathTricks(t *testing.T) {
	h := newHandler(builtFS())
	if rec := get(t, h, http.MethodPost, "/"); rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST: %d", rec.Code)
	}
	if rec := get(t, h, http.MethodHead, "/"); rec.Code != http.StatusOK || body(rec) != "" {
		t.Errorf("HEAD: %d", rec.Code)
	}
	for _, p := range []string{"/../placeholder.html", "/%2e%2e/placeholder.html", "/placeholder.html"} {
		rec := get(t, h, http.MethodGet, p)
		if strings.Contains(body(rec), "placeholder") && rec.Code == http.StatusOK && !strings.Contains(body(rec), "app-index") {
			t.Errorf("%s leaked the placeholder", p)
		}
	}
}

func TestIndexCSPAllowsOnlyItsInlineScript(t *testing.T) {
	h := newHandler(builtFS())
	inner := httptest.NewRecorder()
	inner.Header().Set("Content-Security-Policy", "default-src 'self'")
	h.ServeHTTP(inner, httptest.NewRequest(http.MethodGet, "/", nil))
	sum := sha256.Sum256([]byte(inlineScript))
	want := "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
	csp := inner.Header().Get("Content-Security-Policy")
	if !strings.Contains(csp, "default-src 'self'") || !strings.Contains(csp, "script-src 'self' "+want) {
		t.Errorf("CSP %q lacks %s", csp, want)
	}
	scriptSrc := ""
	for _, d := range strings.Split(csp, ";") {
		if d = strings.TrimSpace(d); strings.HasPrefix(d, "script-src ") {
			scriptSrc = d
		}
	}
	if scriptSrc == "" || strings.Contains(scriptSrc, "'unsafe-inline'") || strings.Contains(scriptSrc, "'unsafe-eval'") {
		t.Errorf("script-src %q (CSP %q) must allow inline scripts by hash only", scriptSrc, csp)
	}
	// Assets keep the CSP they came with.
	rec := httptest.NewRecorder()
	rec.Header().Set("Content-Security-Policy", "default-src 'self'")
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/icons/icon-192.png", nil))
	if got := rec.Header().Get("Content-Security-Policy"); got != "default-src 'self'" {
		t.Errorf("asset CSP %q", got)
	}
}

func TestEmbeddedHandlerServesSomething(t *testing.T) {
	rec := get(t, Handler(), http.MethodGet, "/anything")
	if rec.Code != http.StatusOK || body(rec) == "" {
		t.Fatalf("embedded: %d", rec.Code)
	}
}

func TestSandboxRuntime(t *testing.T) {
	if _, ok := readSandboxRuntime(builtFS()); ok {
		t.Fatal("runtime found in a build without it")
	}
	if _, ok := readSandboxRuntime(fstest.MapFS{"placeholder.html": {Data: []byte("p")}}); ok {
		t.Fatal("runtime found without a build")
	}
	fsys := builtFS()
	fsys["app/_sandbox/runtime.js"] = &fstest.MapFile{Data: []byte("runtime")}
	if data, ok := readSandboxRuntime(fsys); !ok || string(data) != "runtime" {
		t.Fatalf("runtime %q %v", data, ok)
	}
	if !strings.Contains(SandboxFrame, `src="runtime.js"`) || strings.Contains(SandboxFrame, "</script><script>") {
		t.Fatalf("frame %q", SandboxFrame)
	}
}
