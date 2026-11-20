package audit

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"smarthome/internal/policy"
	"smarthome/internal/settings"
	"smarthome/internal/store"
)

func newLog(t *testing.T) (*Log, *store.DB) {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "a.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := store.Migrate(db); err != nil {
		t.Fatal(err)
	}
	l := New(db)
	l.now = func() time.Time { return t0.Add(time.Hour) } // entries without TS
	return l, db
}

var t0 = time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)

func record(t *testing.T, l *Log, e Entry) {
	t.Helper()
	if err := l.Record(context.Background(), e); err != nil {
		t.Fatal(err)
	}
}

func targets(es []Entry) []string {
	var out []string
	for _, e := range es {
		out = append(out, e.TargetID)
	}
	return out
}

func eq(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestAuditListSortedNewestFirst(t *testing.T) {
	l, _ := newLog(t)
	ctx := context.Background()
	bob := Actor{Kind: "user", ID: "u2", Name: "Bob"}
	// recorded out of order; two share a timestamp (tie broken by id, stable)
	record(t, l, Entry{TS: t0.Add(2 * time.Minute), ActorKind: "user", ActorID: "u1", Action: "command", TargetID: "c2", Result: "ok"})
	record(t, l, Entry{TS: t0, ActorKind: "user", ActorID: "u2", Action: "command", TargetID: "c0", Result: "ok", SecurityRelevant: true})
	record(t, l, Entry{TS: t0.Add(time.Minute), ActorKind: "user", ActorID: "u1", Action: "command", TargetID: "c1", Result: "ok", SecurityRelevant: true})
	record(t, l, CommandEntry(bob, "c3", "Tür", "unlock", map[string]any{"x": 1}, "ok", true))

	all, next, err := l.List(ctx, Filter{})
	if err != nil {
		t.Fatal(err)
	}
	if next != "" {
		t.Fatalf("unexpected cursor %q", next)
	}
	if got := targets(all); !eq(got, []string{"c3", "c2", "c1", "c0"}) {
		t.Fatalf("order %v", got)
	}

	// pagination
	page, next, err := l.List(ctx, Filter{Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if got := targets(page); !eq(got, []string{"c3", "c2"}) || next == "" {
		t.Fatalf("page1 %v next %q", got, next)
	}
	page, next, err = l.List(ctx, Filter{Limit: 2, Cursor: next})
	if err != nil {
		t.Fatal(err)
	}
	if got := targets(page); !eq(got, []string{"c1", "c0"}) || next != "" {
		t.Fatalf("page2 %v next %q", got, next)
	}
	if _, _, err := l.List(ctx, Filter{Cursor: "garbage"}); err == nil {
		t.Fatal("bad cursor accepted")
	}

	// filters
	byActor, _, _ := l.List(ctx, Filter{ActorID: "u1"})
	if got := targets(byActor); !eq(got, []string{"c2", "c1"}) {
		t.Fatalf("actor filter %v", got)
	}
	byTarget, _, _ := l.List(ctx, Filter{TargetID: "c0"})
	if got := targets(byTarget); !eq(got, []string{"c0"}) {
		t.Fatalf("target filter %v", got)
	}
	sec, _, _ := l.List(ctx, Filter{SecurityOnly: true})
	if got := targets(sec); !eq(got, []string{"c3", "c1", "c0"}) {
		t.Fatalf("security filter %v", got)
	}
	window, _, _ := l.List(ctx, Filter{From: t0.Add(time.Minute), To: t0.Add(2 * time.Minute)})
	if got := targets(window); !eq(got, []string{"c1"}) {
		t.Fatalf("time window (from inclusive, to exclusive) %v", got)
	}

	// round trip of a constructed entry
	e := all[0]
	if e.ID == "" || e.ActorName != "Bob" || e.ActorKind != "user" || e.Action != ActionCommand ||
		e.TargetKind != "capability" || e.TargetName != "Tür" || !e.SecurityRelevant || e.Result != "ok" {
		t.Fatalf("entry %+v", e)
	}
	var d map[string]any
	if err := json.Unmarshal(e.Details.(json.RawMessage), &d); err != nil || d["command"] != "unlock" {
		t.Fatalf("details %s (%v)", e.Details, err)
	}
}

func TestAuditPruneRetention(t *testing.T) {
	l, db := newLog(t)
	ctx := context.Background()
	now := t0
	day := 24 * time.Hour
	for _, e := range []Entry{
		{TS: now.Add(-400 * day), TargetID: "sec-old", SecurityRelevant: true},
		{TS: now.Add(-300 * day), TargetID: "sec-keep", SecurityRelevant: true},
		{TS: now.Add(-100 * day), TargetID: "plain-old"},
		{TS: now.Add(-80 * day), TargetID: "plain-keep"},
	} {
		e.ActorKind, e.Action, e.Result = "system", "command", "ok"
		record(t, l, e)
	}
	n, err := l.Prune(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	all, _, _ := l.List(ctx, Filter{})
	if got := targets(all); n != 2 || !eq(got, []string{"plain-keep", "sec-keep"}) {
		t.Fatalf("pruned %d, left %v", n, got)
	}

	// retention comes from settings, changeable at runtime
	s := settings.New(db)
	RegisterSettings(s)
	l.UseSettings(s)
	if err := s.Set(ctx, SettingRetentionDays, 30); err != nil {
		t.Fatal(err)
	}
	if err := s.Set(ctx, SettingRetentionSecurityDays, 200); err != nil {
		t.Fatal(err)
	}
	if n, err = l.Prune(ctx, now); err != nil || n != 2 {
		t.Fatalf("pruned %d (%v)", n, err)
	}
	if all, _, _ = l.List(ctx, Filter{}); len(all) != 0 {
		t.Fatalf("left %v", targets(all))
	}
}

func TestAuditEntryConstructors(t *testing.T) {
	tok := ActorOf(policy.Actor{Kind: policy.ActorToken, UserID: "u1", TokenID: "t1"}, "Anna (Token)")
	if tok.Kind != "token" || tok.ID != "u1" || tok.TokenID != "t1" || tok.Name != "Anna (Token)" {
		t.Fatalf("token actor %+v", tok)
	}
	if a := ActorOf(policy.Actor{Kind: policy.ActorSystem}, ""); a.Kind != "system" || a.ID != "" {
		t.Fatalf("system actor %+v", a)
	}
	e := AdminEntry(tok, "user.update", "user", "u9", "Bob", map[string]any{"is_admin": true})
	if e.Action != "user.update" || e.TargetKind != "user" || e.TargetID != "u9" || e.TargetName != "Bob" ||
		e.ActorID != "u1" || e.ActorKind != "token" || e.Result != "ok" || !e.SecurityRelevant {
		t.Fatalf("admin entry %+v", e)
	}
	l, _ := newLog(t)
	record(t, l, e)
	record(t, l, CommandEntry(tok, "c1", "Licht", "turn_on", nil, "forbidden", false))
	all, _, err := l.List(context.Background(), Filter{})
	if err != nil {
		t.Fatal(err)
	}
	for _, got := range all {
		var d map[string]any
		if err := json.Unmarshal(got.Details.(json.RawMessage), &d); err != nil {
			t.Fatal(err)
		}
		if d["token_id"] != "t1" {
			t.Fatalf("%s: token id missing in %v", got.Action, d)
		}
	}
}

func TestAuditRecordValidation(t *testing.T) {
	l, _ := newLog(t)
	if err := l.Record(context.Background(), Entry{ActorKind: "user"}); err == nil {
		t.Fatal("entry without action accepted")
	}
	if err := l.Record(context.Background(), Entry{Action: "x", ActorKind: "user", Details: func() {}}); err == nil {
		t.Fatal("unencodable details accepted")
	}
}

func TestAuditCounts(t *testing.T) {
	l, _ := newLog(t)
	ctx := context.Background()
	a := Actor{Kind: "anonymous"}
	for i, ts := range []time.Time{t0.Add(-2 * time.Hour), t0.Add(-30 * time.Minute), t0.Add(-time.Minute)} {
		e := AdminEntry(a, "auth.login_failed", "user", "", "x", nil)
		e.TS = ts
		record(t, l, e)
		if i == 2 {
			e.ID, e.Action = "", "auth.mfa_failed"
			record(t, l, e)
		}
	}
	n, err := l.CountActions(ctx, []string{"auth.login_failed", "auth.mfa_failed"}, t0.Add(-time.Hour))
	if err != nil || n != 3 {
		t.Fatalf("%d %v", n, err)
	}
	u := Actor{Kind: "user", ID: "u1"}
	for i, res := range []string{"ok", "ok", "dispatch_failed"} {
		e := CommandEntry(u, "c1", "Lampe", "turn_on", nil, res, false)
		e.TS = t0.Add(-time.Duration(i) * time.Hour)
		record(t, l, e)
	}
	old := CommandEntry(u, "c1", "Lampe", "turn_on", nil, "ok", false)
	old.TS = t0.Add(-8 * 24 * time.Hour)
	record(t, l, old)
	got, err := l.CountCommandsOK(ctx, []string{"c1", "c2"}, t0.Add(-7*24*time.Hour))
	if err != nil || got["c1"] != 2 || got["c2"] != 0 {
		t.Fatalf("%v %v", got, err)
	}
}
