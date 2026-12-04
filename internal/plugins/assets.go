package plugins

import (
	"fmt"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// assetTypes lists the file types ServeAsset delivers, by extension. Anything
// else is a 404, and X-Content-Type-Options: nosniff keeps browsers from
// guessing another type.
var assetTypes = map[string]string{
	".js":    "text/javascript",
	".css":   "text/css",
	".json":  "application/json",
	".svg":   "image/svg+xml",
	".png":   "image/png",
	".webp":  "image/webp",
	".woff2": "font/woff2",
}

// uiDir is the directory of a plugin whose files are served as UI assets.
const uiDir = "ui"

// ServeAsset serves a UI file of a plugin. assetPath is relative to the
// plugin directory ("ui/control.js") and must lie in the plugin's ui/
// directory, be the script of a page or widget in the manifest, or one of
// its translation files (<translations>/<lang>.json, read by its pages).
// Everything else is a 404: unknown plugins, paths with ".." segments,
// unknown file types, directories and symlinks that lead out of the
// directory the file is served from (ui/, resp. the plugin directory for a
// manifest script). The
// directory is opened with os.Root, which resolves symlinks inside the
// directory only.
func (h *Host) ServeAsset(w http.ResponseWriter, r *http.Request, pluginID, assetPath string) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	p := h.plugin(pluginID)
	if p == nil {
		http.NotFound(w, r)
		return
	}
	ctype, ok := assetTypes[strings.ToLower(path.Ext(assetPath))]
	if !ok || !validAssetPath(assetPath) {
		http.NotFound(w, r)
		return
	}
	f, err := openAsset(p.man, assetPath)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() {
		http.NotFound(w, r)
		return
	}
	// The logo limit is checked at load time; the file may have changed since.
	if isLogo(p.man, assetPath) && fi.Size() > MaxLogoBytes {
		http.NotFound(w, r)
		return
	}
	hd := w.Header()
	hd.Set("Content-Type", ctype)
	hd.Set("Cache-Control", "no-cache")
	if isLogo(p.man, assetPath) {
		// Revalidated by ETag (size + mtime); http.ServeContent answers 304.
		hd.Set("ETag", fmt.Sprintf(`"%x-%x"`, fi.Size(), fi.ModTime().UnixNano()))
	}
	hd.Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, "", fi.ModTime(), f)
}

// validAssetPath accepts only clean, relative, slash-separated paths without
// ".." or empty segments, NUL bytes and backslashes.
func validAssetPath(p string) bool {
	if p == "" || strings.ContainsAny(p, "\x00\\") || !filepath.IsLocal(p) {
		return false
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return false
		}
	}
	return true
}

// openAsset opens assetPath if the manifest allows it.
func openAsset(m Manifest, assetPath string) (*os.File, error) {
	base, name := m.Dir, assetPath
	if rest, ok := strings.CutPrefix(assetPath, uiDir+"/"); ok {
		base, name = filepath.Join(m.Dir, uiDir), rest
		// ui/ itself must not be a symlink out of the plugin.
		if fi, err := os.Lstat(base); err != nil || !fi.IsDir() {
			return nil, os.ErrNotExist
		}
	} else if !isLogo(m, assetPath) && !isPageScript(m, assetPath) && !IsWidgetScript(m, assetPath) && !IsTranslationFile(m, assetPath) {
		return nil, os.ErrNotExist
	}
	root, err := os.OpenRoot(base)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return root.Open(filepath.FromSlash(name))
}

// isLogo reports whether p is the manifest's logo file.
func isLogo(m Manifest, p string) bool {
	return m.Logo != "" && path.Clean(filepath.ToSlash(m.Logo)) == p
}

func isPageScript(m Manifest, p string) bool {
	for _, pg := range m.UI.Pages {
		if path.Clean(filepath.ToSlash(pg.Script)) == p {
			return true
		}
	}
	return false
}

// IsTranslationFile reports whether p (relative to the plugin directory)
// is the manifest's translation file of a language the core offers.
func IsTranslationFile(m Manifest, p string) bool {
	if m.Translations == "" {
		return false
	}
	dir := path.Clean(filepath.ToSlash(m.Translations))
	for _, lang := range TranslationLanguages {
		if p == dir+"/"+lang+".json" {
			return true
		}
	}
	return false
}

// IsWidgetScript reports whether p (relative to the plugin directory) is
// the script of a widget in the manifest.
func IsWidgetScript(m Manifest, p string) bool {
	for _, w := range m.UI.Widgets {
		if path.Clean(filepath.ToSlash(w.Script)) == p {
			return true
		}
	}
	return false
}
