package tasks

import (
	"context"
	"strings"
	"testing"
	"time"

	"smarthome/internal/provider"
	"smarthome/internal/provider/providertest"
)

// assignFixture: plugin list l1 with the one item i1; users Anna (user name
// an e-mail address), Ben, two users named "Twin" and a disabled "Gone".
type assignFixture struct{ *pluginFixture }

func newAssignFixture(t *testing.T) *assignFixture {
	f := &assignFixture{newPluginFixture(t)}
	for _, u := range [][3]string{{"u-anna", "Anna@Example.org", "Anna Müller"}, {"u-ben", "ben", "Ben"},
		{"u-twin1", "twin1", "Twin"}, {"u-twin2", "twin2", " twin "}, {"u-gone", "gone", "Gone"}} {
		f.exec(`INSERT INTO users(id, username, display_name, kind, created_at) VALUES (?,?,?,'person','x')`, u[0], u[1], u[2])
	}
	f.exec(`UPDATE users SET disabled = 1 WHERE id = 'u-gone'`)
	f.exec(`INSERT INTO users(id, username, display_name, kind, created_at, email) VALUES ('u-clara','clara','Clara K','person','x','Clara.K@Corp.example')`)
	return f
}

// report sets the assignee of i1 in the source (nil: none) and syncs.
func (f *assignFixture) report(l List, a *provider.TaskAssignee) Task {
	f.t.Helper()
	f.fake.Do("ts", func(p *providertest.Plugin) {
		items := p.Items["l1"]
		items[0].Assignee = a
		p.Items["l1"] = items
	})
	f.clock.Set(f.clock.Now().Add(time.Minute))
	if err := f.st.SyncList(context.Background(), l.ID); err != nil {
		f.t.Fatal(err)
	}
	return f.tasks(l)[0]
}

func TestAutoAssignMatching(t *testing.T) {
	for _, c := range []struct {
		name      string
		a         *provider.TaskAssignee
		assignee  string
		needs     bool
		shownName string
		shownMail string
	}{
		{"e-mail ignores case", &provider.TaskAssignee{Email: " ANNA@example.ORG "}, "u-anna", false, "", "ANNA@example.ORG"},
		{"e-mail matches the e-mail field", &provider.TaskAssignee{Email: "clara.k@corp.EXAMPLE"}, "u-clara", false, "", "clara.k@corp.EXAMPLE"},
		{"e-mail field wins over a wrong name", &provider.TaskAssignee{Email: "clara.k@corp.example", Name: "Ben"}, "u-clara", false, "Ben", "clara.k@corp.example"},
		{"e-mail wins over a wrong name", &provider.TaskAssignee{Email: "anna@example.org", Name: "Ben"}, "u-anna", false, "Ben", "anna@example.org"},
		{"name matches the display name", &provider.TaskAssignee{Name: "  anna MÜLLER"}, "u-anna", false, "anna MÜLLER", ""},
		{"name matches the user name", &provider.TaskAssignee{Name: "BEN"}, "u-ben", false, "BEN", ""},
		{"unknown e-mail falls back to the name", &provider.TaskAssignee{Email: "x@y.z", Name: "Ben"}, "u-ben", false, "Ben", "x@y.z"},
		{"several users share the name", &provider.TaskAssignee{Name: "Twin"}, "", true, "Twin", ""},
		{"nobody matches", &provider.TaskAssignee{Name: "Dora", Email: "dora@example.org"}, "", true, "Dora", "dora@example.org"},
		{"disabled users are not matched", &provider.TaskAssignee{Name: "Gone"}, "", true, "Gone", ""},
		{"no assignee", nil, "", false, "", ""},
		{"empty assignee", &provider.TaskAssignee{Name: " "}, "", false, "", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newAssignFixture(t)
			l := f.adopt("l1")
			got := f.report(l, c.a)
			if got.AssigneeID != c.assignee || got.NeedsAssignment != c.needs || got.AssignName != c.shownName || got.AssignEmail != c.shownMail {
				t.Fatalf("task %+v", got)
			}
		})
	}
}

func TestAutoAssignOnFirstMirror(t *testing.T) {
	f := newAssignFixture(t)
	f.fake.Do("ts", func(p *providertest.Plugin) {
		p.Items["l1"][0].Assignee = &provider.TaskAssignee{Email: "anna@example.org"}
	})
	l := f.adopt("l1")
	if got := f.tasks(l)[0]; got.AssigneeID != "u-anna" || got.NeedsAssignment {
		t.Fatalf("assigned on adoption: %+v", got)
	}
}

func TestManualAssignmentSticks(t *testing.T) {
	f := newAssignFixture(t)
	ctx := context.Background()
	l := f.adopt("l1")
	got := f.report(l, &provider.TaskAssignee{Name: "Twin"})
	if !got.NeedsAssignment || got.AssigneeID != "" {
		t.Fatalf("ambiguous: %+v", got)
	}
	// An administrator assigns by hand: the flag goes, the sent name stays.
	got.AssigneeID = "u-twin2"
	if _, err := f.st.UpdateTask(ctx, got); err != nil {
		t.Fatal(err)
	}
	got = f.tasks(l)[0]
	if got.AssigneeID != "u-twin2" || got.NeedsAssignment || got.AssignName != "Twin" {
		t.Fatalf("after manual assignment: %+v", got)
	}
	// Later syncs with the same source assignee keep it.
	if got = f.report(l, &provider.TaskAssignee{Name: "Twin"}); got.AssigneeID != "u-twin2" || got.NeedsAssignment {
		t.Fatalf("sync overwrote the manual assignment: %+v", got)
	}
	// The source reports somebody else: that one is applied (here unknown:
	// unassigned and flagged again).
	if got = f.report(l, &provider.TaskAssignee{Name: "Dora"}); got.AssigneeID != "" || !got.NeedsAssignment || got.AssignName != "Dora" {
		t.Fatalf("changed source assignee: %+v", got)
	}
	if got = f.report(l, &provider.TaskAssignee{Name: "Ben"}); got.AssigneeID != "u-ben" || got.NeedsAssignment {
		t.Fatalf("source assignee Ben: %+v", got)
	}
	// The source drops its assignee: the assignment stays, nothing is flagged.
	if got = f.report(l, nil); got.AssigneeID != "u-ben" || got.NeedsAssignment || got.AssignName != "" {
		t.Fatalf("source assignee removed: %+v", got)
	}
}

func TestFlaggedTaskIsAssignedWhenAUserAppears(t *testing.T) {
	f := newAssignFixture(t)
	l := f.adopt("l1")
	if got := f.report(l, &provider.TaskAssignee{Name: "Dora"}); !got.NeedsAssignment {
		t.Fatalf("flagged: %+v", got)
	}
	f.exec(`INSERT INTO users(id, username, display_name, kind, created_at) VALUES ('u-dora','dora','Dora','person','x')`)
	if got := f.report(l, &provider.TaskAssignee{Name: "Dora"}); got.AssigneeID != "u-dora" || got.NeedsAssignment {
		t.Fatalf("after the user was created: %+v", got)
	}
}

func TestAssignableUsersAndLegacyRefs(t *testing.T) {
	f := newAssignFixture(t)
	ctx := context.Background()
	users, err := f.st.AssignableUsers(ctx)
	if err != nil || len(users) < 4 {
		t.Fatalf("assignable: %+v %v", users, err)
	}
	pos := map[string]int{}
	for i, u := range users {
		pos[u.ID] = i
		if u.ID == "u-gone" {
			t.Fatal("a disabled user is assignable")
		}
		if i > 0 && strings.ToLower(strings.TrimSpace(users[i-1].Name)) > strings.ToLower(strings.TrimSpace(u.Name)) {
			t.Fatalf("not sorted by name: %+v", users)
		}
	}
	if pos["u-anna"] >= pos["u-ben"] {
		t.Fatalf("Anna before Ben: %+v", users)
	}
	// An id of a helper person stands for its user.
	f.exec(`INSERT INTO helper_persons(id, name, user_id, created_at) VALUES ('hp1','Anna','u-anna','x'), ('hp2','Gast',NULL,'x')`)
	if got := f.st.ResolveUserRef(ctx, "hp1"); got != "u-anna" {
		t.Fatalf("person -> user: %q", got)
	}
	if got := f.st.ResolveUserRef(ctx, "u-ben"); got != "u-ben" {
		t.Fatalf("user stays: %q", got)
	}
	if got := f.st.ResolveUserRef(ctx, "hp2"); got != "hp2" {
		t.Fatalf("person without user stays (and is invalid where used): %q", got)
	}
	l := f.list("Putzplan")
	task, err := f.st.CreateTask(ctx, Task{ListID: l.ID, Title: "x", AssigneeID: "hp1"})
	if err != nil || task.AssigneeID != "u-anna" {
		t.Fatalf("task assigned by person id: %+v %v", task, err)
	}
	if _, err := f.st.CreateTask(ctx, Task{ListID: l.ID, Title: "y", AssigneeID: "hp2"}); err == nil {
		t.Fatal("a person without user was accepted as assignee")
	}
}

func TestMatchPrefersStoredEmailOverUsername(t *testing.T) {
	d := &userDir{users: []dirUser{
		{id: "anna", name: "Anna", username: "anna", email: "anna@example.org"},
		{id: "mallory", name: "Mallory", username: "anna@example.org"},
	}}
	if got := d.match("Anna@Example.org", ""); got != "anna" {
		t.Fatalf("stored e-mail must win over a username that looks like it: %q", got)
	}
	d.users[0].email = ""
	if got := d.match("anna@example.org", ""); got != "mallory" {
		t.Fatalf("username fallback for accounts without e-mail: %q", got)
	}
}
