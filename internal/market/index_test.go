package market

import (
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"
)

var hex64 = strings.Repeat("a", 64)

func goodIndex() Index {
	art := func(p string) Artifact { return Artifact{Platform: p, URL: "https://x/a", SHA256: hex64, Size: 10} }
	ver := func(v string) Version {
		return Version{Version: v, Released: "2026-11-20", MinPlatform: "0.6.0", Artifacts: []Artifact{art("any")}}
	}
	return Index{
		Format: 1, Serial: 3, Name: "Test",
		Generated: mustTime("2026-11-23T10:00:00Z"),
		Packages: []Package{
			{Type: "plugin", ID: "shelly", Name: map[string]string{"de": "Shelly"},
				Icon:     &Media{URL: "https://x/i.png", SHA256: hex64, Size: 5},
				Rating:   &Rating{Average: 4.5, Count: 3},
				Requires: []Ref{{Type: "widget", ID: "shelly-card"}},
				Versions: []Version{ver("1.2.0"), ver("1.1.0")}},
			{Type: "app", ID: "demo", Name: map[string]string{"de": "Demo"},
				Versions: []Version{{Version: "1.0.0", Released: "2026-11-20", App: json.RawMessage(`{"image":"x"}`)}}},
		},
	}
}

func marshal(t *testing.T, idx Index) []byte {
	t.Helper()
	b, err := json.Marshal(idx)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestParseIndexAccepts(t *testing.T) {
	idx, err := ParseIndex(marshal(t, goodIndex()))
	if err != nil {
		t.Fatal(err)
	}
	if idx.Serial != 3 || len(idx.Packages) != 2 {
		t.Fatalf("parsed = %+v", idx)
	}
}

func TestParseIndexRejects(t *testing.T) {
	manyVersions := func(p *Package) {
		v := p.Versions[0]
		p.Versions = nil
		for i := 21; i >= 1; i-- {
			v.Version = "1." + itoa(i) + ".0"
			p.Versions = append(p.Versions, v)
		}
	}
	cases := map[string]func(*Index){
		"format 2":         func(i *Index) { i.Format = 2 },
		"no generated":     func(i *Index) { i.Generated = zeroTime() },
		"duplicate":        func(i *Index) { i.Packages = append(i.Packages, i.Packages[0]) },
		"bad plugin id":    func(i *Index) { i.Packages[0].ID = "Shelly" },
		"bad template id":  func(i *Index) { i.Packages[0].Type, i.Packages[0].ID = "template", "a_b" },
		"widget id 34":     func(i *Index) { i.Packages[0].Type, i.Packages[0].ID = "widget", "a"+strings.Repeat("b", 33) },
		"unknown type":     func(i *Index) { i.Packages[0].Type = "theme" },
		"21 versions":      func(i *Index) { manyVersions(&i.Packages[0]) },
		"unsorted":         func(i *Index) { v := i.Packages[0].Versions; v[0], v[1] = v[1], v[0] },
		"duplicate ver":    func(i *Index) { v := i.Packages[0].Versions; v[1].Version = v[0].Version },
		"bad version":      func(i *Index) { i.Packages[0].Versions[0].Version = "1.2" },
		"bad released":     func(i *Index) { i.Packages[0].Versions[0].Released = "20.11.2026" },
		"bad min_platform": func(i *Index) { i.Packages[0].Versions[0].MinPlatform = "x" },
		"app w/ artifacts": func(i *Index) { i.Packages[1].Versions[0].Artifacts = i.Packages[0].Versions[0].Artifacts },
		"app without app":  func(i *Index) { i.Packages[1].Versions[0].App = nil },
		"plugin w/o art":   func(i *Index) { i.Packages[0].Versions[0].Artifacts = nil },
		"plugin with app":  func(i *Index) { i.Packages[0].Versions[0].App = json.RawMessage(`{}`) },
		"rating 5.5":       func(i *Index) { i.Packages[0].Rating.Average = 5.5 },
		"rating -1":        func(i *Index) { i.Packages[0].Rating.Average = -1 },
		"7 screenshots": func(i *Index) {
			for n := 0; n < 7; n++ {
				i.Packages[0].Screenshots = append(i.Packages[0].Screenshots, *i.Packages[0].Icon)
			}
		},
		"uppercase sha":    func(i *Index) { i.Packages[0].Versions[0].Artifacts[0].SHA256 = strings.ToUpper(hex64) },
		"short sha":        func(i *Index) { i.Packages[0].Icon.SHA256 = "abc" },
		"size 0":           func(i *Index) { i.Packages[0].Versions[0].Artifacts[0].Size = 0 },
		"plugin too big":   func(i *Index) { i.Packages[0].Versions[0].Artifacts[0].Size = 100<<20 + 1 },
		"widget too big":   func(i *Index) { i.Packages[0].Type, i.Packages[0].Versions[0].Artifacts[0].Size = "widget", 2<<20+1 },
		"template too big": func(i *Index) { i.Packages[0].Type, i.Packages[0].Versions[0].Artifacts[0].Size = "template", 1<<20+1 },
		"media too big":    func(i *Index) { i.Packages[0].Icon.Size = 1<<20 + 1 },
		"bad platform":     func(i *Index) { i.Packages[0].Versions[0].Artifacts[0].Platform = "windows/amd64" },
		"dup platform": func(i *Index) {
			a := i.Packages[0].Versions[0].Artifacts
			i.Packages[0].Versions[0].Artifacts = append(a, a[0])
		},
		"bad requires": func(i *Index) { i.Packages[0].Requires = []Ref{{Type: "widget", ID: "X"}} },
		"dup requires": func(i *Index) { i.Packages[0].Requires = append(i.Packages[0].Requires, i.Packages[0].Requires[0]) },
		"dup screenshot sha": func(i *Index) {
			i.Packages[0].Screenshots = []Media{*i.Packages[0].Icon, *i.Packages[0].Icon}
			i.Packages[0].Screenshots[1].URL = "https://x/other.png"
		},
		"no name":               func(i *Index) { i.Packages[0].Name = nil },
		"relative artifact url": func(i *Index) { i.Packages[0].Versions[0].Artifacts[0].URL = "/a.tgz" },
		"file artifact url":     func(i *Index) { i.Packages[0].Versions[0].Artifacts[0].URL = "file:///etc/passwd" },
		"relative media url":    func(i *Index) { i.Packages[0].Icon.URL = "icon.png" },
		"ftp media url":         func(i *Index) { i.Packages[0].Icon.URL = "ftp://x/i.png" },
		"userinfo media url":    func(i *Index) { i.Packages[0].Icon.URL = "https://u:p@x/i.png" },
		"1001 packages": func(i *Index) {
			for n := 0; n < 1001; n++ {
				p := i.Packages[0]
				p.ID = "p" + strconv.Itoa(n) + "x"
				i.Packages = append(i.Packages, p)
			}
		},
		"relative rating url": func(i *Index) { i.Packages[0].Rating.URL = "//x/r" },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			idx := goodIndex()
			mutate(&idx)
			if _, err := ParseIndex(marshal(t, idx)); err == nil {
				t.Fatal("accepted")
			}
		})
	}
	if _, err := ParseIndex([]byte(`{`)); err == nil {
		t.Error("broken JSON accepted")
	}
	if _, err := ParseIndex(make([]byte, MaxIndexSize+1)); err == nil {
		t.Error("oversized index accepted")
	}
}

func TestParseIndexIgnoresUnknownFields(t *testing.T) {
	var m map[string]any
	if err := json.Unmarshal(marshal(t, goodIndex()), &m); err != nil {
		t.Fatal(err)
	}
	m["future"] = true
	pkgs := m["packages"].([]any)
	pkgs[0].(map[string]any)["extra"] = map[string]any{"a": 1}
	b, _ := json.Marshal(m)
	if _, err := ParseIndex(b); err != nil {
		t.Fatalf("unknown fields rejected: %v", err)
	}
}

func TestVerifyIndex(t *testing.T) {
	sk, pk, _ := GenerateKey()
	data := marshal(t, goodIndex())
	if _, err := VerifyIndex(pk, data, Sign(sk, data)+"\n"); err != nil {
		t.Fatal(err)
	}
	// Signed garbage fails parsing; unsigned good data fails the signature.
	junk := []byte(`{"format":2}`)
	if _, err := VerifyIndex(pk, junk, Sign(sk, junk)); err == nil || errors.Is(err, ErrBadSignature) {
		t.Errorf("signed format-2 index: err = %v", err)
	}
	if _, err := VerifyIndex(pk, data, Sign(sk, junk)); !errors.Is(err, ErrBadSignature) {
		t.Errorf("wrong signature: err = %v", err)
	}
}

func TestLatestSkipsPrerelease(t *testing.T) {
	p := Package{Versions: []Version{{Version: "2.0.0-rc.1"}, {Version: "1.5.0"}, {Version: "1.4.0"}}}
	if v, ok := p.Latest(false); !ok || v.Version != "1.5.0" {
		t.Errorf("Latest(false) = %v, %v", v.Version, ok)
	}
	if v, ok := p.Latest(true); !ok || v.Version != "2.0.0-rc.1" {
		t.Errorf("Latest(true) = %v, %v", v.Version, ok)
	}
	if _, ok := (Package{Versions: []Version{{Version: "1.0.0-beta"}}}).Latest(false); ok {
		t.Error("only pre-releases: want no stable version")
	}
	if _, ok := (Package{}).Latest(true); ok {
		t.Error("no versions: want false")
	}
}

func TestArtifactForFallsBackToAny(t *testing.T) {
	v := Version{Artifacts: []Artifact{{Platform: "any", URL: "a"}, {Platform: "linux/arm64", URL: "b"}}}
	if a, ok := v.ArtifactFor("linux/arm64"); !ok || a.URL != "b" {
		t.Errorf("exact = %v, %v", a, ok)
	}
	if a, ok := v.ArtifactFor("linux/amd64"); !ok || a.URL != "a" {
		t.Errorf("fallback = %v, %v", a, ok)
	}
	if _, ok := (Version{Artifacts: []Artifact{{Platform: "linux/arm64"}}}).ArtifactFor("linux/amd64"); ok {
		t.Error("no match must report false")
	}
}

func itoa(i int) string { return strconv.Itoa(i) }

func mustTime(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return t
}

func zeroTime() time.Time { return time.Time{} }
