package launcher

import "testing"

func TestUIDMapAssign(t *testing.T) {
	m := uidMap{}
	a, changed, err := m.assign("alpha", none)
	if err != nil {
		t.Fatal(err)
	}
	if a != UIDBase || !changed {
		t.Fatalf("alpha = %d, %v", a, changed)
	}
	b, _, _ := m.assign("beta", none)
	if b != UIDBase+1 {
		t.Fatalf("beta = %d", b)
	}
	if again, changed, _ := m.assign("alpha", none); again != a || changed {
		t.Fatalf("alpha again = %d, %v", again, changed)
	}
	delete(m, "alpha")
	if c, _, _ := m.assign("gamma", none); c != UIDBase {
		t.Fatalf("gamma = %d, want the free %d", c, UIDBase)
	}
}

func none(int) bool { return false }

func TestUIDMapAssignSkipsTaken(t *testing.T) {
	m := uidMap{"alpha": UIDBase}
	taken := func(uid int) bool { return uid == UIDBase+1 || uid == UIDBase+2 }
	if u, _, _ := m.assign("beta", taken); u != UIDBase+3 {
		t.Fatalf("beta = %d, want %d", u, UIDBase+3)
	}
	if id, ok := m.owner(UIDBase + 3); !ok || id != "beta" {
		t.Fatalf("owner = %q %v", id, ok)
	}
}

func TestParseUIDsRoundTrip(t *testing.T) {
	m := uidMap{"alpha": UIDBase, "beta": UIDBase + 7}
	raw, err := m.marshal()
	if err != nil {
		t.Fatal(err)
	}
	got, err := parseUIDs(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got["alpha"] != UIDBase || got["beta"] != UIDBase+7 {
		t.Fatalf("got %v", got)
	}
}

func TestParseUIDsRejectsTampering(t *testing.T) {
	for _, raw := range []string{
		`{"alpha":0}`,                  // root
		`{"alpha":10000}`,              // the core
		`{"alpha":19999}`,              // below the range
		`{"alpha":20000,"beta":20000}`, // shared
		`{"../x":20000}`,               // invalid id
		`{"alpha":20000,"x":1}`,        // invalid id and uid
		`[20000]`,
		`{"alpha":"20000"}`,
	} {
		if _, err := parseUIDs([]byte(raw)); err == nil {
			t.Errorf("parseUIDs(%s) accepted", raw)
		}
	}
	if m, err := parseUIDs([]byte(`{}`)); err != nil || len(m) != 0 {
		t.Fatalf("empty: %v %v", m, err)
	}
}

func TestUIDMapRetire(t *testing.T) {
	m := uidMap{"alpha": UIDBase, "beta": UIDBase + 1}
	if uid, ok := m.retire("alpha"); !ok || uid != UIDBase {
		t.Fatalf("retire = %d %v", uid, ok)
	}
	if _, ok := m.retire("alpha"); ok {
		t.Fatal("retired twice")
	}
	if u, _, _ := m.assign("alpha", none); u != UIDBase+2 {
		t.Fatalf("alpha again = %d, want %d (its old uid is retired)", u, UIDBase+2)
	}
	raw, err := m.marshal()
	if err != nil {
		t.Fatal(err)
	}
	got, err := parseUIDs(raw)
	if err != nil || got[retiredKey(UIDBase)] != UIDBase || len(got) != 3 {
		t.Fatalf("round trip: %v %v", got, err)
	}
	for _, raw := range []string{`{"retired:20001":20000}`, `{"retired:x":20000}`, `{"retired:5":5}`} {
		if _, err := parseUIDs([]byte(raw)); err == nil {
			t.Errorf("parseUIDs(%s) accepted", raw)
		}
	}
}
