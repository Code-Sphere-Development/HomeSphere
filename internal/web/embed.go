// Package web serves the frontend (the SvelteKit single-page app built in
// web/) from the binary. Its files are public: they hold no data, only the
// code of the login and the app; everything else is behind the API.
package web

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/base64"
	"io/fs"
	"net/http"
	"path"
	"regexp"
	"strings"
	"sync"
	"time"
)

// dist holds placeholder.html (committed) and, after `make web`, the
// frontend build in dist/app (git-ignored).
//
//go:embed all:dist
var dist embed.FS

const (
	appDir          = "app"
	placeholderFile = "placeholder.html"
	indexFile       = "index.html"
	immutablePrefix = "_app/immutable/"
	cspHeader       = "Content-Security-Policy"
	// sandboxRuntimeFile is the runtime script of the sandbox frame in the
	// build (a second Vite build writes it to build/_sandbox/).
	sandboxRuntimeFile = "_sandbox/runtime.js"
)

// SandboxFrame is the document of the sandbox frame for foreign UI code:
// it loads the runtime script next to it and nothing else (no inline
// script).
const SandboxFrame = `<!doctype html><meta charset=utf-8><script type=module src="runtime.js"></script>`

// distRoot is the embedded dist/ directory.
func distRoot() fs.FS {
	root, err := fs.Sub(dist, "dist")
	if err != nil {
		panic(err) // the embed pattern guarantees dist/
	}
	return root
}

// sandboxRuntime is read once: the embedded files never change.
var sandboxRuntime = sync.OnceValues(func() ([]byte, bool) { return readSandboxRuntime(distRoot()) })

// SandboxRuntime returns the runtime script of the sandbox frame from the
// embedded build; false when the frontend was built without it (or not at
// all).
func SandboxRuntime() ([]byte, bool) { return sandboxRuntime() }

// readSandboxRuntime reads the runtime script of the build in root.
func readSandboxRuntime(root fs.FS) ([]byte, bool) {
	name := path.Join(appDir, sandboxRuntimeFile)
	if st, err := fs.Stat(root, name); err != nil || !st.Mode().IsRegular() {
		return nil, false
	}
	data, err := fs.ReadFile(root, name)
	return data, err == nil
}

// Handler serves the embedded frontend: static files (hashed assets with
// a long cache), index.html for every other path without a file extension
// (SPA routes), and a placeholder page when the frontend was not built.
func Handler() http.Handler { return newHandler(distRoot()) }

type handler struct {
	files fs.FS
	// index is the SPA entry page (or the placeholder).
	index []byte
	// scriptSrc is the script-src directive the index page needs: its own
	// inline bootstrap script, allowed by hash, nothing else.
	scriptSrc string
}

// inlineScriptRe finds inline scripts (those without a src attribute).
var inlineScriptRe = regexp.MustCompile(`(?s)<script(\s[^>]*)?>(.*?)</script>`)

func newHandler(root fs.FS) *handler {
	h := &handler{}
	if _, err := fs.Stat(root, path.Join(appDir, indexFile)); err == nil {
		h.files, _ = fs.Sub(root, appDir)
		h.index, _ = fs.ReadFile(h.files, indexFile)
	} else {
		h.files = emptyFS{}
		h.index, _ = fs.ReadFile(root, placeholderFile)
	}
	h.scriptSrc = scriptSrcFor(h.index)
	return h
}

// scriptSrcFor allows the page's own scripts ('self') and its inline ones
// by SHA-256 hash (SvelteKit's static fallback has a bootstrap script).
func scriptSrcFor(page []byte) string {
	src := "script-src 'self'"
	for _, m := range inlineScriptRe.FindAllSubmatch(page, -1) {
		if strings.Contains(string(m[1]), "src=") {
			continue
		}
		sum := sha256.Sum256(m[2])
		src += " 'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
	}
	return src
}

func (h *handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
	if name == "" || name == indexFile {
		h.serveIndex(w, r)
		return
	}
	if data, ok := h.read(name); ok {
		h.serveFile(w, r, name, data)
		return
	}
	// A missing file is a 404; only extension-less paths are SPA routes.
	if strings.HasPrefix(name, "_app/") || strings.Contains(path.Base(name), ".") {
		http.NotFound(w, r)
		return
	}
	h.serveIndex(w, r)
}

// read returns the content of the regular file name of the build.
func (h *handler) read(name string) ([]byte, bool) {
	if !fs.ValidPath(name) {
		return nil, false
	}
	if st, err := fs.Stat(h.files, name); err != nil || !st.Mode().IsRegular() {
		return nil, false
	}
	data, err := fs.ReadFile(h.files, name)
	return data, err == nil
}

func (h *handler) serveIndex(w http.ResponseWriter, r *http.Request) {
	hd := w.Header()
	hd.Set("Cache-Control", "no-cache")
	hd.Set("Content-Type", "text/html; charset=utf-8")
	if csp := hd.Get(cspHeader); csp != "" {
		hd.Set(cspHeader, csp+"; "+h.scriptSrc)
	}
	http.ServeContent(w, r, indexFile, time.Time{}, bytes.NewReader(h.index))
}

func (h *handler) serveFile(w http.ResponseWriter, r *http.Request, name string, data []byte) {
	hd := w.Header()
	if strings.HasPrefix(name, immutablePrefix) {
		hd.Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		hd.Set("Cache-Control", "no-cache")
	}
	if strings.HasSuffix(name, ".webmanifest") {
		hd.Set("Content-Type", "application/manifest+json")
	}
	http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(data))
}

// emptyFS is a file system without files (placeholder mode).
type emptyFS struct{}

func (emptyFS) Open(string) (fs.File, error) { return nil, fs.ErrNotExist }
