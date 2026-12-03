package api

import (
	"net/http"
	"testing"

	"smarthome/internal/plugingh"
	"smarthome/internal/plugins"
	"smarthome/internal/widgetgh"
)

func TestMarketUnofficialSources(t *testing.T) {
	pgh := &fakePluginGitHub{recs: map[string]plugingh.Record{
		"tuya":  {PluginID: "tuya", Repo: "acme/tuya", Version: "1.0.0", Tag: "v1.0.0"},
		"gone":  {PluginID: "gone", Repo: "acme/tuya", Version: "0.1.0", Tag: "v0.1.0"},
		"other": {PluginID: "other", Repo: "Zed/other", Version: "2.0.0", Tag: "v2.0.0"},
	}}
	wgh := &fakeWidgetGitHub{t: t, recs: map[string]widgetgh.Record{}}
	m := newMarketEnv(t)
	e := newEnv(t, func(d *Deps) {
		d.PluginGitHub, d.WidgetGitHub, d.Market, d.MarketInstaller = pgh, wgh, m.sources, m.inst
	})
	wgh.store, wgh.zip = e.widgets, widgetZip(t, testWidgetManifest, nil)
	admin, _ := e.signedIn("admin", true)
	user, _ := e.signedIn("anna", false)
	e.plugins.addPlugin(plugins.PluginStatus{ID: "tuya", Name: plugins.LocalizedText{"en": "Tuya"}, Version: "1.0.0", Origin: plugins.OriginMarket})
	e.plugins.addPlugin(plugins.PluginStatus{ID: "other", Name: plugins.LocalizedText{"en": "Alpha"}, Version: "2.0.0", Origin: plugins.OriginMarket})
	e.plugins.addPlugin(plugins.PluginStatus{ID: "hand", Name: plugins.LocalizedText{"en": "Hand"}, Version: "3.0.0", Origin: plugins.OriginManual})
	e.plugins.addPlugin(plugins.PluginStatus{ID: "core", Name: plugins.LocalizedText{"en": "Core"}, Version: "1.0.0", Origin: plugins.OriginBundled})

	const path = "/api/v1/admin/market/sources/unofficial"
	if r := user.do("GET", path, nil); r.status != http.StatusForbidden {
		t.Fatalf("user: %d", r.status)
	}
	if r := e.browser().do("GET", path, nil); r.status != http.StatusUnauthorized {
		t.Fatalf("anonymous: %d", r.status)
	}

	// A widget from GitHub (same repository as two plugins).
	if r := admin.do("POST", "/api/v1/admin/widgets/github", map[string]any{"repo": "acme/tuya"}); r.status != http.StatusOK {
		t.Fatalf("install: %d %s", r.status, r.raw)
	}
	r := admin.do("GET", path, nil)
	if r.status != http.StatusOK {
		t.Fatalf("list: %d %s", r.status, r.raw)
	}
	repos := listOf(r, "github")
	if len(repos) != 2 {
		t.Fatalf("repos: %s", r.raw)
	}
	first := repos[0]
	if first["repo"] != "acme/tuya" || first["owner"] != "acme" || first["url"] != "https://github.com/acme/tuya" {
		t.Fatalf("first repo: %v", first)
	}
	pk := first["packages"].([]any)
	if len(pk) != 3 {
		t.Fatalf("packages: %v", pk)
	}
	// By name: "gone" (no plugin, so its ID), Tuya, then the widget Wetter.
	if pk[0].(map[string]any)["id"] != "gone" || pk[0].(map[string]any)["missing"] != true || pk[1].(map[string]any)["id"] != "tuya" || pk[2].(map[string]any)["id"] != "weather" {
		t.Fatalf("package order: %v", pk)
	}
	if repos[1]["repo"] != "Zed/other" {
		t.Fatalf("second repo: %v", repos[1])
	}
	if man := listOf(r, "manual"); len(man) != 1 || man[0]["id"] != "hand" {
		t.Fatalf("manual: %v", man)
	}

	// An uploaded widget joins the manual group.
	delete(wgh.recs, "weather")
	if r := admin.upload("package", wgh.zip); r.status != http.StatusOK {
		t.Fatalf("upload: %d", r.status)
	}
	if man := listOf(admin.do("GET", path, nil), "manual"); len(man) != 2 {
		t.Fatalf("manual after upload: %v", man)
	}
}
