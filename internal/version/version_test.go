package version

import "testing"

func TestVersionCompare(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"1.0.0-rc.1", "1.0.0", -1},
		{"0.6.0-dev", "0.6.0", 0},
		{"1.10.0", "1.9.0", 1},
		{"1.0.0", "1.0.0", 0},
		{"1.0.0-alpha", "1.0.0-alpha.1", -1},
		{"1.0.0-alpha.1", "1.0.0-alpha.beta", -1},
		{"1.0.0-beta.2", "1.0.0-beta.11", -1},
		{"1.0.0-rc.1", "1.0.0-beta.11", 1},
		{"2.0.0", "1.99.99", 1},
	}
	for _, c := range cases {
		got, err := Compare(c.a, c.b)
		if err != nil || got != c.want {
			t.Errorf("Compare(%q,%q) = %d, %v; want %d", c.a, c.b, got, err, c.want)
		}
		back, _ := Compare(c.b, c.a)
		if back != -c.want {
			t.Errorf("Compare(%q,%q) not antisymmetric: %d", c.b, c.a, back)
		}
	}
}

func TestVersionInvalid(t *testing.T) {
	for _, s := range []string{"", "1", "1.0", "1.0.0.0", "v1.0.0", "1.0.x", "1.0.0-", "1.0.0-a..b", "1.0.0-a_b", "01.0.0", "1.0.0+build"} {
		if Valid(s) {
			t.Errorf("Valid(%q) = true", s)
		}
		if _, err := Compare(s, "1.0.0"); err == nil {
			t.Errorf("Compare(%q) accepted", s)
		}
	}
	for _, s := range []string{"0.0.0", "1.2.3", "1.2.3-rc.1", "0.6.0-dev", "1.0.0-0"} {
		if !Valid(s) {
			t.Errorf("Valid(%q) = false", s)
		}
	}
}

func TestDefaultVersionValid(t *testing.T) {
	if Version != "0.6.0-dev" || !Valid(Version) {
		t.Fatalf("Version = %q", Version)
	}
}
