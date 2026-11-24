package policy

import "testing"

type testEntry struct {
	user, role string
	level      int
}

func TestDecideLevel(t *testing.T) {
	id := func(l int) int { return l }
	grant := func(e testEntry) (string, string, int) { return e.user, e.role, e.level }
	entries := []testEntry{{user: "u1", level: 1}, {role: "r1", level: 2}, {role: "r2", level: 1}}
	cases := []struct {
		sub  Subject
		want int
	}{
		{Subject{IsAdmin: true}, 9},
		{Subject{IsAdmin: true, Disabled: true}, 0},
		{Subject{UserID: "u1", RoleIDs: []string{"r1"}}, 1},
		{Subject{UserID: "u2", RoleIDs: []string{"r2", "r1"}}, 2},
		{Subject{UserID: "u3"}, 0},
	}
	for i, c := range cases {
		if got := DecideLevel(c.sub, entries, 0, 9, id, grant); got != c.want {
			t.Errorf("case %d: %d, want %d", i, got, c.want)
		}
	}
}
