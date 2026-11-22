package supervisor

import (
	"strings"
	"testing"
)

func TestCatalogValid(t *testing.T) {
	entries, err := LoadCatalog()
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("entries = %d", len(entries))
	}
	// Sorted by name: Node-RED before Uptime Kuma.
	if entries[0].ID != "node-red" || entries[1].ID != "uptime-kuma" {
		t.Fatalf("order = %s, %s", entries[0].ID, entries[1].ID)
	}
	k := entries[1]
	if k.Image != "louislam/uptime-kuma:1" || k.WebPort != 3001 || k.MemoryMB != 512 ||
		len(k.Volumes) != 1 || k.Volumes[0] != (CatalogVolume{"data", "/app/data"}) || len(k.CapAdd) != 5 {
		t.Errorf("uptime-kuma = %+v", k)
	}
	n := entries[0]
	if n.Image != "nodered/node-red:4.0" || n.WebPort != 1880 || len(n.CapAdd) != 0 || n.Volumes[0].Path != "/data" {
		t.Errorf("node-red = %+v", n)
	}
}

const entryJSON = `{"id":"a","name":"A","description":{"de":"d","en":"e"},"icon":"i","image":"x/y:1",
"web_port":80,"volumes":[{"name":"data","path":"/data"}],"env":{},"cap_add":[]%s,"memory_mb":128}`

func TestCatalogRejectsUnknownField(t *testing.T) {
	for _, extra := range []string{`,"privileged":true`, `,"network_mode":"host"`, `,"devices":["/dev/x"]`, `,"binds":["/:/h"]`} {
		_, err := parseCatalog([]byte("[" + strings.Replace(entryJSON, "%s", extra, 1) + "]"))
		if err == nil {
			t.Errorf("accepted %s", extra)
		}
	}
	if _, err := parseCatalog([]byte("[" + strings.Replace(entryJSON, "%s", "", 1) + "]")); err != nil {
		t.Fatalf("baseline entry rejected: %v", err)
	}
}

func TestCatalogRejectsCapNotAllowed(t *testing.T) {
	e := validEntry()
	e.CapAdd = []string{"SYS_ADMIN"}
	if err := ValidateEntry(e); err == nil {
		t.Fatal("SYS_ADMIN accepted")
	}
	e.CapAdd = []string{"NET_BIND_SERVICE", "CHOWN"}
	if err := ValidateEntry(e); err != nil {
		t.Fatalf("allowed caps rejected: %v", err)
	}
}

func validEntry() CatalogEntry {
	return CatalogEntry{
		ID: "a", Name: "A", Description: CatalogText{De: "d", En: "e"}, Image: "x/y:1", WebPort: 80,
		Volumes: []CatalogVolume{{"data", "/data"}}, MemoryMB: 128,
	}
}

func TestValidateEntryRules(t *testing.T) {
	cases := map[string]func(*CatalogEntry){
		"id upper":         func(e *CatalogEntry) { e.ID = "A" },
		"id leading dash":  func(e *CatalogEntry) { e.ID = "-a" },
		"id too long":      func(e *CatalogEntry) { e.ID = strings.Repeat("a", 42) },
		"image no tag":     func(e *CatalogEntry) { e.Image = "x/y" },
		"image latest":     func(e *CatalogEntry) { e.Image = "x/y:latest" },
		"image digest":     func(e *CatalogEntry) { e.Image = "x/y:1@sha256:abc" },
		"registry no tag":  func(e *CatalogEntry) { e.Image = "localhost:5000/y" },
		"image upper repo": func(e *CatalogEntry) { e.Image = "X/y:1" },
		"port 0":           func(e *CatalogEntry) { e.WebPort = 0 },
		"port 65536":       func(e *CatalogEntry) { e.WebPort = 65536 },
		"vol name":         func(e *CatalogEntry) { e.Volumes[0].Name = "../x" },
		"vol path rel":     func(e *CatalogEntry) { e.Volumes[0].Path = "data" },
		"vol path root":    func(e *CatalogEntry) { e.Volumes[0].Path = "/" },
		"vol path unclean": func(e *CatalogEntry) { e.Volumes[0].Path = "/a/../b" },
		"vol path slash":   func(e *CatalogEntry) { e.Volumes[0].Path = "/data/" },
		"env key":          func(e *CatalogEntry) { e.Env = map[string]string{"lower": "x"} },
		"mem low":          func(e *CatalogEntry) { e.MemoryMB = 63 },
		"mem high":         func(e *CatalogEntry) { e.MemoryMB = 4097 },
		"name empty":       func(e *CatalogEntry) { e.Name = " " },
		"desc empty":       func(e *CatalogEntry) { e.Description.En = "" },
	}
	for name, mut := range cases {
		e := validEntry()
		mut(&e)
		if err := ValidateEntry(e); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	for _, img := range []string{"x/y:1", "localhost:5000/y:2.0", "nginx:1.27-alpine"} {
		e := validEntry()
		e.Image = img
		if err := ValidateEntry(e); err != nil {
			t.Errorf("%s rejected: %v", img, err)
		}
	}
}

func TestCatalogRejectsDuplicateIDs(t *testing.T) {
	one := strings.Replace(entryJSON, "%s", "", 1)
	if _, err := parseCatalog([]byte("[" + one + "," + one + "]")); err == nil {
		t.Fatal("duplicate id accepted")
	}
}
