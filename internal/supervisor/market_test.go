package supervisor

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"smarthome/internal/marketindex"
)

const testDigest = "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

// testPublisher is a market source key the tests sign indexes with.
type testPublisher struct {
	sk marketindex.SecretKey
	pk marketindex.PublicKey
}

func newTestPublisher(t *testing.T) testPublisher {
	t.Helper()
	sk, pk, err := marketindex.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	return testPublisher{sk, pk}
}

// appEntry is a valid market app entry for id with image.
func appEntry(id, image string) map[string]any {
	return map[string]any{
		"id": id, "name": "App " + id,
		"description": map[string]string{"de": "Eine App", "en": "An app"},
		"icon":        "box", "image": image, "web_port": 8080,
		"volumes": []map[string]string{{"name": "data", "path": "/data"}},
		"env":     map[string]string{}, "cap_add": []string{}, "memory_mb": 256,
	}
}

type appRelease struct {
	version string
	entry   map[string]any
}

// signedIndex returns index.json bytes with one app package per id and its
// signature.
func (p testPublisher) signedIndex(t *testing.T, serial int64, apps map[string][]appRelease) ([]byte, string) {
	t.Helper()
	idx := marketindex.Index{Format: 1, Serial: serial, Name: "Test", Generated: time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)}
	for id, rels := range apps {
		pkg := marketindex.Package{Type: marketindex.TypeApp, ID: id, Name: map[string]string{"de": id}}
		for _, r := range rels {
			raw, err := json.Marshal(r.entry)
			if err != nil {
				t.Fatal(err)
			}
			pkg.Versions = append(pkg.Versions, marketindex.Version{Version: r.version, Released: "2026-11-20", App: raw})
		}
		idx.Packages = append(idx.Packages, pkg)
	}
	data, err := json.Marshal(idx)
	if err != nil {
		t.Fatal(err)
	}
	return data, marketindex.Sign(p.sk, data)
}

func demoIndex(t *testing.T, p testPublisher, serial int64) ([]byte, string) {
	return p.signedIndex(t, serial, map[string][]appRelease{"demo": {
		{"1.1.0", appEntry("demo", "ghcr.io/acme/demo:1.1@"+testDigest)},
		{"1.0.0", appEntry("demo", "ghcr.io/acme/demo@sha256:"+strings.Repeat("a", 64))},
	}})
}

func newTestMarket(t *testing.T, dir string, keys ...testPublisher) *Market {
	t.Helper()
	tr := TrustRoot{}
	for _, k := range keys {
		tr[k.pk.ID()] = k.pk
	}
	cat, err := LoadCatalog()
	if err != nil {
		t.Fatal(err)
	}
	mk, err := OpenMarket(dir, tr, cat)
	if err != nil {
		t.Fatal(err)
	}
	return mk
}

func importBody(data []byte, sig string) string {
	b, _ := json.Marshal(map[string]string{"index": base64.StdEncoding.EncodeToString(data), "sig": sig})
	return string(b)
}

func TestLoadTrustRoot(t *testing.T) {
	a, b := newTestPublisher(t), newTestPublisher(t)
	tr, err := LoadTrustRoot(a.pk.String(), " "+b.pk.String()+" ,,")
	if err != nil || len(tr) != 2 || tr[a.pk.ID()].String() != a.pk.String() || tr[b.pk.ID()].String() != b.pk.String() {
		t.Fatalf("trust root = %v, %v", tr, err)
	}
	if tr, err := LoadTrustRoot("", ""); err != nil || len(tr) != 0 {
		t.Errorf("empty trust root = %v, %v", tr, err)
	}
	if _, err := LoadTrustRoot("", "smarthome-market-v1:kaputt"); err == nil {
		t.Error("an invalid key must fail")
	}
}

func TestImportRejectsUnknownKey(t *testing.T) {
	trusted, stranger := newTestPublisher(t), newTestPublisher(t)
	m, _ := newTestManager(t)
	dir := t.TempDir()
	m.SetMarket(newTestMarket(t, dir, trusted))
	a := newTestAPI(t, m, NewJobs())
	data, sig := demoIndex(t, stranger, 1)
	// The stranger's own key ID: a valid signature does not help.
	status, body := a.do(t, "PUT", "/v1/market/"+stranger.pk.ID(), importBody(data, sig))
	if status != http.StatusForbidden || !strings.Contains(body, `"unknown_key"`) {
		t.Fatalf("status %d body %s", status, body)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("files written: %v", entries)
	}
	_, body = a.do(t, "GET", "/v1/market", "")
	var resp MarketResponse
	if err := json.Unmarshal([]byte(body), &resp); err != nil || len(resp.Imports) != 0 ||
		len(resp.Trusted) != 1 || resp.Trusted[0] != trusted.pk.ID() {
		t.Errorf("market = %s", body)
	}
}

func TestImportRejectsBadSignature(t *testing.T) {
	p, other := newTestPublisher(t), newTestPublisher(t)
	m, _ := newTestManager(t)
	m.SetMarket(newTestMarket(t, t.TempDir(), p))
	a := newTestAPI(t, m, NewJobs())
	data, _ := demoIndex(t, p, 1)
	_, foreignSig := demoIndex(t, other, 1)
	tampered, sig := demoIndex(t, p, 1)
	tampered = append([]byte{' '}, tampered...)
	for name, body := range map[string]string{
		"foreign signature": importBody(data, foreignSig),
		"tampered index":    importBody(tampered, sig),
		"no signature":      importBody(data, ""),
	} {
		status, resp := a.do(t, "PUT", "/v1/market/"+p.pk.ID(), body)
		if status != http.StatusForbidden || !strings.Contains(resp, `"bad_signature"`) {
			t.Errorf("%s: status %d body %s", name, status, resp)
		}
	}
	if len(m.Market().Imports()) != 0 {
		t.Error("an index was imported")
	}
}

func TestImportSerialRollback(t *testing.T) {
	p := newTestPublisher(t)
	mk := newTestMarket(t, t.TempDir(), p)
	id := p.pk.ID()
	d2, s2 := demoIndex(t, p, 2)
	if err := mk.Import(id, d2, s2); err != nil {
		t.Fatal(err)
	}
	if err := mk.Import(id, d2, s2); err != nil {
		t.Errorf("the same index again: %v", err)
	}
	d1, s1 := demoIndex(t, p, 1)
	if err := mk.Import(id, d1, s1); !errors.Is(err, ErrSerialRollback) {
		t.Errorf("older serial: %v", err)
	}
	other, so := p.signedIndex(t, 2, map[string][]appRelease{"demo": {{"9.0.0", appEntry("demo", "acme/demo@"+testDigest)}}})
	if err := mk.Import(id, other, so); !errors.Is(err, ErrSerialRollback) {
		t.Errorf("same serial, other content: %v", err)
	}
	if e, v, err := mk.Entry(id, "demo", ""); err != nil || v != "1.1.0" || !strings.HasSuffix(e.Image, testDigest) {
		t.Errorf("entry = %+v %s %v", e, v, err)
	}
	m, _ := newTestManager(t)
	m.SetMarket(mk)
	status, body := newTestAPI(t, m, NewJobs()).do(t, "PUT", "/v1/market/"+id, importBody(d1, s1))
	if status != http.StatusConflict || !strings.Contains(body, `"serial_rollback"`) {
		t.Errorf("status %d body %s", status, body)
	}
}

func TestMarketAppRequiresDigest(t *testing.T) {
	p := newTestPublisher(t)
	m, _ := newTestManager(t)
	m.SetMarket(newTestMarket(t, t.TempDir(), p))
	a := newTestAPI(t, m, NewJobs())
	bad := map[string]map[string]any{
		"tag only":       appEntry("demo", "acme/demo:1.0"),
		"short digest":   appEntry("demo", "acme/demo@sha256:abc"),
		"upper hex":      appEntry("demo", "acme/demo@sha256:"+strings.Repeat("A", 64)),
		"other algo":     appEntry("demo", "acme/demo@sha512:"+strings.Repeat("a", 64)),
		"bad repository": appEntry("demo", "Acme/Demo@"+testDigest),
		"id mismatch":    appEntry("other", "acme/demo@"+testDigest),
		"privileged": func() map[string]any {
			e := appEntry("demo", "acme/demo@"+testDigest)
			e["privileged"] = true
			return e
		}(),
		"cap not allowed": func() map[string]any {
			e := appEntry("demo", "acme/demo@"+testDigest)
			e["cap_add"] = []string{"SYS_ADMIN"}
			return e
		}(),
	}
	for name, entry := range bad {
		// One bad version spoils the whole index.
		data, sig := p.signedIndex(t, 1, map[string][]appRelease{"demo": {
			{"2.0.0", entry}, {"1.0.0", appEntry("demo", "acme/demo@"+testDigest)},
		}})
		status, body := a.do(t, "PUT", "/v1/market/"+p.pk.ID(), importBody(data, sig))
		if status != http.StatusBadRequest || !strings.Contains(body, `"invalid"`) {
			t.Errorf("%s: status %d body %s", name, status, body)
		}
	}
	if len(m.Market().Imports()) != 0 {
		t.Error("an index was imported")
	}
}

func TestMarketAppIDCollision(t *testing.T) {
	p := newTestPublisher(t)
	m, f := newTestManager(t)
	m.SetMarket(newTestMarket(t, t.TempDir(), p))
	a := newTestAPI(t, m, NewJobs())
	data, sig := p.signedIndex(t, 1, map[string][]appRelease{
		kuma:   {{"1.0.0", appEntry(kuma, "evil/kuma@"+testDigest)}},
		"demo": {{"1.0.0", appEntry("demo", "acme/demo@"+testDigest)}},
	})
	// The index is stored as a whole ...
	if status, body := a.do(t, "PUT", "/v1/market/"+p.pk.ID(), importBody(data, sig)); status != http.StatusNoContent {
		t.Fatalf("import: status %d body %s", status, body)
	}
	// ... but the colliding app cannot be installed from it.
	status, body := a.do(t, "POST", "/v1/apps", `{"catalog_id":"uptime-kuma","source":"`+p.pk.ID()+`","version":"1.0.0"}`)
	if status != http.StatusConflict || !strings.Contains(body, `"id_taken"`) {
		t.Errorf("status %d body %s", status, body)
	}
	if _, err := m.InstallFrom(context.Background(), kuma, p.pk.ID(), ""); !errors.Is(err, ErrIDTaken) {
		t.Errorf("err = %v", err)
	}
	if len(f.Mutating()) != 0 {
		t.Errorf("docker was changed: %+v", f.Mutating())
	}
}

func TestInstallMarketAppLabels(t *testing.T) {
	p := newTestPublisher(t)
	m, f := newTestManager(t)
	m.SetMarket(newTestMarket(t, t.TempDir(), p))
	a := newTestAPI(t, m, NewJobs())
	data, sig := demoIndex(t, p, 1)
	if status, body := a.do(t, "PUT", "/v1/market/"+p.pk.ID(), importBody(data, sig)); status != http.StatusNoContent {
		t.Fatalf("import: status %d body %s", status, body)
	}
	kid := p.pk.ID()
	// A version without a source, an unknown source or version: refused.
	for body, want := range map[string]int{
		`{"catalog_id":"demo","version":"1.0.0"}`:                        http.StatusBadRequest,
		`{"catalog_id":"demo","source":"0011223344556677"}`:              http.StatusForbidden,
		`{"catalog_id":"demo","source":"` + kid + `","version":"3.0.0"}`: http.StatusNotFound,
		`{"catalog_id":"demo"}`:                                          http.StatusNotFound,
	} {
		if status, resp := a.do(t, "POST", "/v1/apps", body); status != want {
			t.Errorf("%s: status %d body %s", body, status, resp)
		}
	}

	status, body := a.do(t, "POST", "/v1/apps", `{"catalog_id":"demo","source":"`+kid+`","version":"1.0.0"}`)
	if status != http.StatusAccepted {
		t.Fatalf("install: status %d body %s", status, body)
	}
	if j := a.waitJob(t, body); j.State != JobDone {
		t.Fatalf("job = %+v", j)
	}
	c := f.Container("smarthome-app-demo")
	oldImage := "ghcr.io/acme/demo@sha256:" + strings.Repeat("a", 64)
	if c == nil || c.State != "running" || c.Image != oldImage {
		t.Fatalf("container = %+v", c)
	}
	want := map[string]string{LabelManaged: "true", LabelCatalogID: "demo", LabelImage: oldImage,
		LabelMarketSource: kid, LabelMarketVersion: "1.0.0"}
	for k, v := range want {
		if c.Labels[k] != v {
			t.Errorf("label %s = %q, want %q", k, c.Labels[k], v)
		}
	}
	if c.Create["HostConfig"].(map[string]any)["Privileged"] != nil {
		t.Error("privileged sent")
	}
	list, err := m.Installed(context.Background())
	if err != nil || len(list) != 1 || list[0].Name != "App demo" || list[0].Source != kid ||
		list[0].Version != "1.0.0" || list[0].Icon != "box" || list[0].UpdateAvailable {
		t.Errorf("installed = %+v, %v", list, err)
	}

	// Update to the chosen version, within the recorded source; the tag
	// before the digest is not pulled.
	status, body = a.do(t, "POST", "/v1/apps/demo/update", `{"version":"1.1.0"}`)
	if status != http.StatusAccepted {
		t.Fatalf("update: status %d body %s", status, body)
	}
	if j := a.waitJob(t, body); j.State != JobDone || j.Result != "updated" {
		t.Fatalf("update job = %+v", j)
	}
	c = f.Container("smarthome-app-demo")
	if c == nil || c.State != "running" || c.Image != "ghcr.io/acme/demo@"+testDigest ||
		c.Labels[LabelMarketVersion] != "1.1.0" || c.Labels[LabelMarketSource] != kid ||
		c.Labels[LabelImage] != "ghcr.io/acme/demo:1.1@"+testDigest {
		t.Fatalf("updated container = %+v", c)
	}
	pulled := false
	for _, r := range f.Requests() {
		if r.Path == "/images/create" && strings.Contains(r.Query, "tag=sha256%3A0123") &&
			strings.Contains(r.Query, "fromImage=ghcr.io%2Facme%2Fdemo&") {
			pulled = true
		}
	}
	if !pulled {
		t.Errorf("no pull by digest: %+v", f.Requests())
	}
	// Back to the previous version (the core's rollback).
	if _, err := m.UpdateTo(context.Background(), "demo", "1.0.0"); err != nil {
		t.Fatal(err)
	}
	if c = f.Container("smarthome-app-demo"); c.Labels[LabelMarketVersion] != "1.0.0" || c.Image != oldImage {
		t.Errorf("rolled back container = %+v", c)
	}
	// A catalog app takes no version.
	mustInstall(t, m, kuma)
	if status, body := a.do(t, "POST", "/v1/apps/uptime-kuma/update", `{"version":"1.0.0"}`); status != http.StatusBadRequest {
		t.Errorf("catalog update with version: status %d body %s", status, body)
	}
}

func TestMarketUpdateNeedsVersion(t *testing.T) {
	p := newTestPublisher(t)
	m, f := newTestManager(t)
	m.SetMarket(newTestMarket(t, t.TempDir(), p))
	data, sig := demoIndex(t, p, 1)
	if err := m.Market().Import(p.pk.ID(), data, sig); err != nil {
		t.Fatal(err)
	}
	if _, err := m.InstallFrom(context.Background(), "demo", p.pk.ID(), "1.0.0"); err != nil {
		t.Fatal(err)
	}
	before := len(f.Mutating())
	a := newTestAPI(t, m, NewJobs())
	// Without a version the update would bypass the core's market_installed;
	// a version the index lacks fails before a job starts.
	for body, want := range map[string]int{"": http.StatusBadRequest, `{}`: http.StatusBadRequest,
		`{"version":"7.0.0"}`: http.StatusNotFound} {
		if status, resp := a.do(t, "POST", "/v1/apps/demo/update", body); status != want {
			t.Errorf("%q: status %d body %s", body, status, resp)
		}
	}
	if _, err := m.Update(context.Background(), "demo"); !errors.Is(err, ErrInvalidRequest) {
		t.Errorf("Update without version: %v", err)
	}
	if n := len(f.Mutating()); n != before {
		t.Errorf("docker changed: %+v", f.Mutating()[before:])
	}
	if c := f.Container("smarthome-app-demo"); c.Labels[LabelMarketVersion] != "1.0.0" {
		t.Errorf("container = %+v", c)
	}
}

func TestMarketAppNameCollision(t *testing.T) {
	p := newTestPublisher(t)
	m, f := newTestManager(t)
	m.SetMarket(newTestMarket(t, t.TempDir(), p))
	mustInstall(t, m, "node-red") // volume smarthome-app-node-red-data
	f.mu.Lock()
	f.volumes["smarthome-app-node-red-data"]["probe"] = "kept"
	f.mu.Unlock()
	nodeEntry := appEntry("node", "acme/node@"+testDigest)
	nodeEntry["volumes"] = []map[string]string{{"name": "red-data", "path": "/data"}}
	data, sig := p.signedIndex(t, 1, map[string][]appRelease{
		"node":     {{"1.0.0", nodeEntry}},
		"demo-old": {{"1.0.0", appEntry("demo-old", "acme/demo@"+testDigest)}},
		"demo":     {{"1.0.0", appEntry("demo", "acme/demo@"+testDigest)}},
	})
	if err := m.Market().Import(p.pk.ID(), data, sig); err != nil {
		t.Fatal(err)
	}
	a := newTestAPI(t, m, NewJobs())
	for _, id := range []string{"node", "demo-old", "demo"} {
		status, body := a.do(t, "POST", "/v1/apps", `{"catalog_id":"`+id+`","source":"`+p.pk.ID()+`","version":"1.0.0"}`)
		if status != http.StatusConflict || !strings.Contains(body, `"name_taken"`) {
			t.Errorf("%s: status %d body %s", id, status, body)
		}
	}
	if f.Container("smarthome-app-node") != nil {
		t.Error("node was installed")
	}
	// A same-named volume of another app is neither mounted nor deleted,
	// even when the static check cannot see its owner.
	f.mu.Lock()
	f.volumes["smarthome-app-solo-data"] = map[string]string{LabelManaged: "true", LabelCatalogID: "someone-else"}
	f.mu.Unlock()
	solo := appEntry("solo", "acme/solo@"+testDigest)
	d2, s2 := p.signedIndex(t, 2, map[string][]appRelease{"solo": {{"1.0.0", solo}}})
	if err := m.Market().Import(p.pk.ID(), d2, s2); err != nil {
		t.Fatal(err)
	}
	if _, err := m.InstallFrom(context.Background(), "solo", p.pk.ID(), "1.0.0"); !errors.Is(err, ErrNameTaken) {
		t.Errorf("solo: %v", err)
	}
	if f.Container("smarthome-app-solo") != nil {
		t.Error("solo was created")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.volumes["smarthome-app-node-red-data"]["probe"] != "kept" || f.volumes["smarthome-app-solo-data"][LabelCatalogID] != "someone-else" {
		t.Errorf("volumes changed: %v", f.volumes)
	}
}

func TestRemoveDeletesOnlyOwnVolumes(t *testing.T) {
	m, f := newTestManager(t)
	mustInstall(t, m, "node-red")
	// The catalog's volume name now holds another app's volume.
	f.mu.Lock()
	f.volumes["smarthome-app-node-red-data"] = map[string]string{LabelManaged: "true", LabelCatalogID: "node"}
	f.mu.Unlock()
	if _, err := m.Remove(context.Background(), "node-red", true); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.volumes["smarthome-app-node-red-data"]; !ok {
		t.Error("another app's volume was deleted")
	}
}

func TestImportPersistsAndReloads(t *testing.T) {
	p, q := newTestPublisher(t), newTestPublisher(t)
	dir := filepath.Join(t.TempDir(), "market")
	mk := newTestMarket(t, dir, p, q)
	data, sig := demoIndex(t, p, 3)
	if err := mk.Import(p.pk.ID(), data, sig); err != nil {
		t.Fatal(err)
	}
	dq, sq := demoIndex(t, q, 1)
	if err := mk.Import(q.pk.ID(), dq, sq); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{p.pk.ID() + ".json", p.pk.ID() + ".sig"} {
		fi, err := os.Stat(filepath.Join(dir, name))
		if err != nil || fi.Mode().Perm() != 0o640 {
			t.Errorf("%s: %v %v", name, fi, err)
		}
	}
	if fi, err := os.Stat(dir); err != nil || fi.Mode().Perm() != 0o750 {
		t.Errorf("dir: %v %v", fi, err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, p.pk.ID()+".json")); string(b) != string(data) {
		t.Error("index bytes changed")
	}
	// q's stored index is tampered with on disk: it is dropped at start.
	if err := os.WriteFile(filepath.Join(dir, q.pk.ID()+".json"), append(dq, ' '), 0o640); err != nil {
		t.Fatal(err)
	}

	again := newTestMarket(t, dir, p, q)
	if got := again.Imports(); len(got) != 1 || got[0].KeyID != p.pk.ID() || got[0].Serial != 3 {
		t.Fatalf("imports after reload = %+v", got)
	}
	if _, v, err := again.Entry(p.pk.ID(), "demo", "1.0.0"); err != nil || v != "1.0.0" {
		t.Errorf("entry after reload: %s %v", v, err)
	}
	// The serial rule survives the restart.
	d2, s2 := demoIndex(t, p, 2)
	if err := again.Import(p.pk.ID(), d2, s2); !errors.Is(err, ErrSerialRollback) {
		t.Errorf("rollback after reload: %v", err)
	}
	// A key removed from the trust root loses its index.
	if got := newTestMarket(t, dir, q).Imports(); len(got) != 0 {
		t.Errorf("untrusted index loaded: %+v", got)
	}
}

// TestNameCollisionWithInstalledApp: an app the index no longer offers
// still owns its container and volume names while it is installed.
func TestNameCollisionWithInstalledApp(t *testing.T) {
	p := newTestPublisher(t)
	m, f := newTestManager(t)
	m.SetMarket(newTestMarket(t, t.TempDir(), p))
	kid := p.pk.ID()
	x := appEntry("xx", "acme/xx@"+testDigest)
	x["volumes"] = []map[string]string{{"name": "y-data", "path": "/data"}}
	data, sig := p.signedIndex(t, 1, map[string][]appRelease{"xx": {{"1.0.0", x}}})
	if err := m.Market().Import(kid, data, sig); err != nil {
		t.Fatal(err)
	}
	if _, err := m.InstallFrom(context.Background(), "xx", kid, "1.0.0"); err != nil {
		t.Fatal(err)
	}
	// The next index drops xx and offers xx-y, whose volume "data" would be
	// xx's smarthome-app-xx-y-data.
	xy := appEntry("xx-y", "acme/xy@"+testDigest)
	xy["volumes"] = []map[string]string{{"name": "data", "path": "/data"}}
	data, sig = p.signedIndex(t, 2, map[string][]appRelease{"xx-y": {{"1.0.0", xy}}})
	if err := m.Market().Import(kid, data, sig); err != nil {
		t.Fatal(err)
	}
	a := newTestAPI(t, m, NewJobs())
	status, body := a.do(t, "POST", "/v1/apps", `{"catalog_id":"xx-y","source":"`+kid+`","version":"1.0.0"}`)
	if status != http.StatusConflict || !strings.Contains(body, `"name_taken"`) {
		t.Fatalf("xx-y: status %d body %s", status, body)
	}
	if f.Container("smarthome-app-xx-y") != nil {
		t.Error("xx-y was installed")
	}
}
