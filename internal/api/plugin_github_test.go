package api

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"smarthome/internal/ghrelease"
	"smarthome/internal/market"
	"smarthome/internal/plugingh"
	"smarthome/internal/plugins"
)

// fakePluginGitHub is the GitHub plugin source; err, if set, is returned
// by Install, Update and Remove.
type fakePluginGitHub struct {
	recs     map[string]plugingh.Record
	err      error
	checkErr error // returned by Check instead of a record
	upToDt   bool
	// started/release, if set, make Install signal and wait; ctxErr is the
	// state of Install's context afterwards.
	started chan struct{}
	release chan struct{}
	ctxErr  error
}

func (f *fakePluginGitHub) Install(ctx context.Context, repo string) (plugingh.Record, string, error) {
	r, err := ghrelease.ParseRepo(repo)
	if err != nil {
		return plugingh.Record{}, "", err
	}
	if f.started != nil {
		f.started <- struct{}{}
		<-f.release
		f.ctxErr = ctx.Err()
	}
	if f.err != nil {
		return plugingh.Record{}, "", f.err
	}
	prev := f.recs["tuya"].Version
	rec := plugingh.Record{PluginID: "tuya", Repo: r, Tag: "v1.0.0", Version: "1.0.0", SHA256: "ab", LatestTag: "v1.0.0", LatestVersion: "1.0.0"}
	f.recs["tuya"] = rec
	return rec, prev, nil
}

func (f *fakePluginGitHub) Check(_ context.Context, id string) (plugingh.Record, error) {
	if f.checkErr != nil {
		return plugingh.Record{}, f.checkErr
	}
	rec, ok := f.recs[id]
	if !ok {
		return plugingh.Record{}, plugingh.ErrNotFound
	}
	rec.LatestTag, rec.LatestVersion = "v1.1.0", "1.1.0"
	f.recs[id] = rec
	return rec, nil
}

func (f *fakePluginGitHub) Update(_ context.Context, id string) (plugingh.Record, string, error) {
	rec, ok := f.recs[id]
	switch {
	case !ok:
		return plugingh.Record{}, "", plugingh.ErrNotFound
	case f.err != nil:
		return plugingh.Record{}, "", f.err
	case f.upToDt:
		return rec, "", plugingh.ErrUpToDate
	}
	prev := rec.Version
	rec.Tag, rec.Version = "v1.1.0", "1.1.0"
	f.recs[id] = rec
	return rec, prev, nil
}

func (f *fakePluginGitHub) Remove(_ context.Context, id string) (plugingh.Record, error) {
	rec, ok := f.recs[id]
	if !ok {
		return plugingh.Record{}, plugingh.ErrNotFound
	}
	delete(f.recs, id)
	return rec, nil
}

func (f *fakePluginGitHub) List(context.Context) ([]plugingh.Record, error) {
	var out []plugingh.Record
	for _, r := range f.recs {
		out = append(out, r)
	}
	return out, nil
}

func TestPluginFromGitHub(t *testing.T) {
	gh := &fakePluginGitHub{recs: map[string]plugingh.Record{}}
	e := newEnv(t, func(d *Deps) { d.PluginGitHub = gh })
	admin, _ := e.signedIn("admin", true)
	user, _ := e.signedIn("anna", false)
	const base = "/api/v1/admin/plugins"

	if r := user.do("POST", base+"/github", map[string]any{"repo": "acme/tuya"}); r.status != http.StatusForbidden {
		t.Fatalf("user install: %d", r.status)
	}
	if r := user.do("DELETE", base+"/tuya", nil); r.status != http.StatusForbidden {
		t.Fatalf("user remove: %d", r.status)
	}
	if r := admin.do("POST", base+"/github", map[string]any{"repo": "https://gitlab.com/a/b"}); r.status != http.StatusUnprocessableEntity {
		t.Fatalf("bad repo: %d %s", r.status, r.raw)
	}
	r := admin.do("POST", base+"/github", map[string]any{"repo": "https://github.com/acme/tuya"})
	if r.status != http.StatusOK || r.body["plugin_id"] != "tuya" {
		t.Fatalf("install: %d %s", r.status, r.raw)
	}
	var n int
	if err := e.db.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action = 'plugin.install' AND details LIKE '%acme/tuya%' AND details LIKE '%sha256%'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("audit: %d %v", n, err)
	}

	// The plugin shows up as installed; the list says where it came from.
	e.plugins.addPlugin(plugins.PluginStatus{ID: "tuya", Name: plugins.LocalizedText{"en": "Tuya"}, Version: "1.0.0", Origin: plugins.OriginMarket})
	list := admin.do("GET", base, nil)
	if list.status != http.StatusOK || !bytes.Contains(list.raw, []byte(`"origin":"github"`)) || !bytes.Contains(list.raw, []byte(`"repo":"acme/tuya"`)) {
		t.Fatalf("list: %d %s", list.status, list.raw)
	}
	if r := admin.do("POST", base+"/tuya/github/check", nil); r.status != http.StatusOK || r.body["update_available"] != true {
		t.Fatalf("check: %d %s", r.status, r.raw)
	}
	if r := admin.do("POST", base+"/nope/github/check", nil); r.status != http.StatusNotFound {
		t.Fatalf("check unknown: %d", r.status)
	}
	if r := admin.do("POST", base+"/tuya/github/update", nil); r.status != http.StatusOK {
		t.Fatalf("update: %d %s", r.status, r.raw)
	}
	if err := e.db.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action = 'plugin.update' AND details LIKE '%"previous":"1.0.0"%'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("update audit: %d %v", n, err)
	}
	gh.upToDt = true
	if r := admin.do("POST", base+"/tuya/github/update", nil); r.status != http.StatusConflict || !bytes.Contains(r.raw, []byte(`"code":"up_to_date"`)) {
		t.Fatalf("up to date: %d %s", r.status, r.raw)
	}

	// Remove: only plugins from GitHub.
	e.plugins.addPlugin(plugins.PluginStatus{ID: "shop", Origin: plugins.OriginMarket})
	e.plugins.addPlugin(plugins.PluginStatus{ID: "hand", Origin: plugins.OriginManual})
	if r := admin.do("DELETE", base+"/shop", nil); r.status != http.StatusConflict || !bytes.Contains(r.raw, []byte(`"code":"market_managed"`)) {
		t.Fatalf("remove market plugin: %d %s", r.status, r.raw)
	}
	if r := admin.do("DELETE", base+"/hand", nil); r.status != http.StatusConflict || !bytes.Contains(r.raw, []byte(`"code":"not_removable"`)) {
		t.Fatalf("remove manual plugin: %d %s", r.status, r.raw)
	}
	if r := admin.do("DELETE", base+"/ghost", nil); r.status != http.StatusNotFound {
		t.Fatalf("remove unknown: %d", r.status)
	}
	if r := admin.do("DELETE", base+"/tuya", nil); r.status != http.StatusNoContent || len(gh.recs) != 0 {
		t.Fatalf("remove: %d", r.status)
	}
	if err := e.db.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action = 'plugin.remove'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("remove audit: %d %v", n, err)
	}
}

// TestPluginGitHubFilesMissing: a record without a plugin (files gone after
// a restore) is listed as missing, so Update can fetch it again.
func TestPluginGitHubFilesMissing(t *testing.T) {
	gh := &fakePluginGitHub{recs: map[string]plugingh.Record{"tuya": {PluginID: "tuya", Repo: "acme/tuya", Tag: "v1", Version: "1.0.0"}}}
	e := newEnv(t, func(d *Deps) { d.PluginGitHub = gh })
	admin, _ := e.signedIn("admin", true)
	list := admin.do("GET", "/api/v1/admin/plugins", nil)
	if !bytes.Contains(list.raw, []byte(`"status":"missing"`)) || !bytes.Contains(list.raw, []byte(`"origin":"github"`)) {
		t.Fatalf("list: %s", list.raw)
	}
}

func TestPluginGitHubErrorCodes(t *testing.T) {
	gh := &fakePluginGitHub{recs: map[string]plugingh.Record{"tuya": {PluginID: "tuya", Repo: "acme/tuya"}}}
	e := newEnv(t, func(d *Deps) { d.PluginGitHub = gh })
	admin, _ := e.signedIn("admin", true)
	for want, errs := range map[int][]error{
		http.StatusUnprocessableEntity:   {ghrelease.ErrNoRelease, fmt.Errorf("%w: x", market.ErrArtifact)},
		http.StatusConflict:              {market.ErrIDTaken, market.ErrBusy, market.ErrTopicConflict},
		http.StatusBadGateway:            {plugingh.ErrSource},
		http.StatusRequestEntityTooLarge: {ghrelease.ErrTooLarge},
		http.StatusServiceUnavailable:    {market.ErrClosed},
		http.StatusInternalServerError:   {fmt.Errorf("database broke")},
	} {
		for _, err := range errs {
			gh.err = err
			if r := admin.do("POST", "/api/v1/admin/plugins/github", map[string]any{"repo": "acme/tuya"}); r.status != want {
				t.Errorf("%v: %d %s (want %d)", err, r.status, r.raw, want)
			}
		}
	}
	gh.err = market.ErrIDTaken
	if r := admin.do("POST", "/api/v1/admin/plugins/github", map[string]any{"repo": "acme/tuya"}); !bytes.Contains(r.raw, []byte(`"code":"id_taken"`)) {
		t.Errorf("id_taken: %s", r.raw)
	}
	gh.err = market.ErrBusy
	if r := admin.do("POST", "/api/v1/admin/plugins/tuya/github/update", nil); !bytes.Contains(r.raw, []byte(`"code":"busy"`)) {
		t.Errorf("busy: %s", r.raw)
	}
}

// TestPluginGitHubInstallOutlivesRequest: a closed tab or a proxy timeout in
// the middle of an install neither cancels the work nor loses its audit entry.
func TestPluginGitHubInstallOutlivesRequest(t *testing.T) {
	gh := &fakePluginGitHub{recs: map[string]plugingh.Record{}, started: make(chan struct{}), release: make(chan struct{})}
	e := newEnv(t, func(d *Deps) { d.PluginGitHub = gh })
	admin, _ := e.signedIn("admin", true)

	ctx, cancel := context.WithCancel(context.Background())
	req, err := http.NewRequestWithContext(ctx, "POST", e.srv.URL+"/api/v1/admin/plugins/github", strings.NewReader(`{"repo":"acme/tuya"}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if admin.origin != "" {
		req.Header.Set("Origin", admin.origin)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		if resp, err := admin.client.Do(req); err == nil {
			resp.Body.Close()
		}
	}()
	<-gh.started
	cancel() // the client goes away while the install runs
	<-done
	time.Sleep(300 * time.Millisecond) // the server notices the closed connection
	close(gh.release)

	var n int
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if err := e.db.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action = 'plugin.install' AND details LIKE '%acme/tuya%'`).Scan(&n); err == nil && n == 1 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if n != 1 {
		t.Fatalf("audit entries after a cancelled request: %d", n)
	}
	if gh.ctxErr != nil {
		t.Fatalf("the install saw a cancelled context: %v", gh.ctxErr)
	}
}

// TestPluginGitHubCheckDatabaseError: a failing lookup is a 500, not an
// empty record with 200.
func TestPluginGitHubCheckDatabaseError(t *testing.T) {
	gh := &fakePluginGitHub{recs: map[string]plugingh.Record{}, checkErr: fmt.Errorf("database is locked")}
	e := newEnv(t, func(d *Deps) { d.PluginGitHub = gh })
	admin, _ := e.signedIn("admin", true)
	if r := admin.do("POST", "/api/v1/admin/plugins/tuya/github/check", nil); r.status != http.StatusInternalServerError {
		t.Fatalf("check: %d %s", r.status, r.raw)
	}
}
