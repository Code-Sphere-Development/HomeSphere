package api

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"testing"

	"smarthome/internal/widgetgh"
	"smarthome/internal/widgets"
)

// fakeWidgetGitHub installs a fixed package "from GitHub" into the real store.
type fakeWidgetGitHub struct {
	t       *testing.T
	store   *widgets.Store
	recs    map[string]widgetgh.Record
	zip     []byte
	checked string
}

func (f *fakeWidgetGitHub) Install(ctx context.Context, repo, actor string, _ bool) (widgets.Package, widgetgh.Record, error) {
	r, err := widgetgh.ParseRepo(repo)
	if err != nil {
		return widgets.Package{}, widgetgh.Record{}, err
	}
	p, err := f.store.Install(ctx, bytes.NewReader(f.zip), int64(len(f.zip)), actor)
	if err != nil {
		return widgets.Package{}, widgetgh.Record{}, err
	}
	rec := widgetgh.Record{PackageID: p.ID, Repo: r, Tag: "v" + p.Version, Version: p.Version, SHA256: "ab", LatestTag: "v" + p.Version, LatestVersion: p.Version}
	f.recs[p.ID] = rec
	return p, rec, nil
}

func (f *fakeWidgetGitHub) Check(_ context.Context, id string) (widgetgh.Record, error) {
	rec, ok := f.recs[id]
	if !ok {
		return widgetgh.Record{}, widgetgh.ErrNotFound
	}
	f.checked = id
	rec.LatestTag, rec.LatestVersion = "v9.0.0", "9.0.0"
	f.recs[id] = rec
	return rec, nil
}

func (f *fakeWidgetGitHub) Update(_ context.Context, id, _ string) (widgets.Package, widgetgh.Record, error) {
	if _, ok := f.recs[id]; !ok {
		return widgets.Package{}, widgetgh.Record{}, widgetgh.ErrNotFound
	}
	return widgets.Package{}, widgetgh.Record{}, widgetgh.ErrUpToDate
}

func (f *fakeWidgetGitHub) List(context.Context) ([]widgetgh.Record, error) {
	var out []widgetgh.Record
	for _, r := range f.recs {
		out = append(out, r)
	}
	return out, nil
}

func (f *fakeWidgetGitHub) Forget(_ context.Context, id string) error {
	delete(f.recs, id)
	return nil
}

func TestWidgetFromGitHub(t *testing.T) {
	gh := &fakeWidgetGitHub{t: t, recs: map[string]widgetgh.Record{}}
	e := newEnv(t, func(d *Deps) { d.WidgetGitHub = gh })
	gh.store, gh.zip = e.widgets, widgetZip(t, testWidgetManifest, nil)
	admin, _ := e.signedIn("admin", true)
	user, _ := e.signedIn("anna", false)

	if r := user.do("POST", "/api/v1/admin/widgets/github", map[string]any{"repo": "acme/weather"}); r.status != http.StatusForbidden {
		t.Fatalf("user install: %d", r.status)
	}
	if r := admin.do("POST", "/api/v1/admin/widgets/github", map[string]any{"repo": "https://gitlab.com/a/b"}); r.status != http.StatusBadRequest {
		t.Fatalf("bad repo: %d %s", r.status, r.raw)
	}
	r := admin.do("POST", "/api/v1/admin/widgets/github", map[string]any{"repo": "https://github.com/acme/weather"})
	if r.status != http.StatusOK || r.body["origin"] != "github" {
		t.Fatalf("install: %d %s", r.status, r.raw)
	}
	var n int
	if err := e.db.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action = 'widget.install' AND details LIKE '%acme/weather%'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("audit: %d %v", n, err)
	}

	// The list says where it came from; a check shows the newer release.
	list := admin.do("GET", "/api/v1/admin/widgets", nil)
	if s := fmt.Sprint(list.body["widgets"]); list.status != http.StatusOK || !bytes.Contains(list.raw, []byte(`"origin":"github"`)) || !bytes.Contains(list.raw, []byte(`"repo":"acme/weather"`)) {
		t.Fatalf("list: %s", s)
	}
	if r := admin.do("POST", "/api/v1/admin/widgets/weather/github/check", nil); r.status != http.StatusOK || r.body["update_available"] != true {
		t.Fatalf("check: %d %s", r.status, r.raw)
	}
	if r := admin.do("POST", "/api/v1/admin/widgets/nope/github/check", nil); r.status != http.StatusNotFound {
		t.Fatalf("check unknown: %d", r.status)
	}
	if r := admin.do("POST", "/api/v1/admin/widgets/weather/github/update", nil); r.status != http.StatusConflict || !bytes.Contains(r.raw, []byte(`"code":"up_to_date"`)) {
		t.Fatalf("update: %d %s", r.status, r.raw)
	}

	// An upload of the same package ends the GitHub link; so does removing.
	if r := admin.upload("package", gh.zip); r.status != http.StatusOK {
		t.Fatalf("upload: %d", r.status)
	}
	if _, ok := gh.recs["weather"]; ok {
		t.Fatal("upload kept the GitHub record")
	}
	admin.do("POST", "/api/v1/admin/widgets/github", map[string]any{"repo": "acme/weather"})
	if r := admin.do("DELETE", "/api/v1/admin/widgets/weather", nil); r.status != http.StatusNoContent {
		t.Fatalf("delete: %d", r.status)
	}
	if len(gh.recs) != 0 {
		t.Fatal("remove kept the GitHub record")
	}
}
