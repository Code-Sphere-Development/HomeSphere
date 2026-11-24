package dashboards

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func tabIDs(l LayoutV2) string {
	var ids []string
	for _, t := range l.Tabs {
		ids = append(ids, t.ID)
	}
	return strings.Join(ids, ",")
}

func twoTabLayout() LayoutV2 {
	sec := func(id string) []SectionV2 {
		return []SectionV2{{ID: id, Widgets: []WidgetV2{{ID: "w-" + id, Type: "tile", W: 2, H: 1, CapabilityID: "c-" + id}}}}
	}
	return LayoutV2{Version: LayoutVersion, Tabs: []TabV3{
		{ID: "main", Sections: sec("s-main")}, {ID: "og", Sections: sec("s-og")}}}
}

func TestTabsDefaultAndOrder(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	d := f.dash("X")
	got, err := f.svc.Tabs(ctx, d.ID)
	if err != nil || len(got) != 1 || got[0].ID != MainTab || got[0].Title != "" {
		t.Fatalf("implicit: %+v %v", got, err)
	}
	want := []Tab{{ID: "og", Title: "Obergeschoss", Icon: "mdi:stairs"}, {ID: "main", Title: "Übersicht"}}
	if err := f.svc.SetTabs(ctx, d.ID, want); err != nil {
		t.Fatal(err)
	}
	if got, _ = f.svc.Tabs(ctx, d.ID); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("got %+v", got)
	}
	if err := f.svc.SetTabs(ctx, d.ID, nil); err != nil {
		t.Fatal(err)
	}
	if got, _ = f.svc.Tabs(ctx, d.ID); len(got) != 1 || got[0].ID != MainTab {
		t.Fatalf("empty list: %+v", got)
	}
	if _, err := f.svc.Tabs(ctx, "nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown dashboard: %v", err)
	}
}

func TestSetTabsValidation(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	d := f.dash("X")
	many := make([]Tab, 13)
	for i := range many {
		many[i] = Tab{ID: fmt.Sprintf("t%d", i), Title: "T"}
	}
	for name, tabs := range map[string][]Tab{
		"bad id":    {{ID: "Ober Geschoss", Title: "OG"}},
		"empty id":  {{ID: "", Title: "OG"}},
		"duplicate": {{ID: "a", Title: "A"}, {ID: "a", Title: "B"}},
		"no title":  {{ID: "a", Title: "  "}},
		"long":      {{ID: "a", Title: strings.Repeat("x", 41)}},
		"control":   {{ID: "a", Title: "O\nG"}},
		"13 tabs":   many,
	} {
		err := f.svc.SetTabs(ctx, d.ID, tabs)
		var le *LayoutError
		if !errors.As(err, &le) || le.Code != CodeInvalidTabs || !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := f.svc.SetTabs(ctx, d.ID, many[:12]); err != nil {
		t.Fatalf("12 tabs: %v", err)
	}
	// The length counts the trimmed title, and the trimmed title is stored.
	padded := []Tab{{ID: "a", Title: "  " + strings.Repeat("x", 40) + "  "}}
	if err := f.svc.SetTabs(ctx, d.ID, padded); err != nil {
		t.Fatalf("40 characters plus spaces: %v", err)
	}
	if padded[0].Title[0] != ' ' {
		t.Fatal("SetTabs changed the caller's slice")
	}
	if got, err := f.svc.Tabs(ctx, d.ID); err != nil || len(got) != 1 || got[0].Title != strings.Repeat("x", 40) {
		t.Fatalf("stored %+v %v", got, err)
	}
	tpl, err := f.svc.Create(ctx, NewDashboard{Template: TemplateTodo})
	if err != nil {
		t.Fatal(err)
	}
	var le *LayoutError
	if err := f.svc.SetTabs(ctx, tpl.ID, nil); !errors.As(err, &le) || le.Code != CodeTemplateReadOnly {
		t.Fatalf("template: %v", err)
	}
	if err := f.svc.SetTabs(ctx, "nope", nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown: %v", err)
	}
}

func TestSetTabsPrunesAndBumpsRevisions(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	d := f.dash("X")
	tabs := []Tab{{ID: "main", Title: "Übersicht"}, {ID: "og", Title: "Obergeschoss"}}
	if err := f.svc.SetTabs(ctx, d.ID, tabs); err != nil {
		t.Fatal(err)
	}
	for _, ff := range []FormFactor{FFDesktop, FFPhone} {
		if _, err := f.svc.SetLayout(ctx, d.ID, ff, 0, twoTabLayout(), noRefs{}); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.svc.SetTabs(ctx, d.ID, tabs[:1]); err != nil {
		t.Fatal(err)
	}
	for _, ff := range []FormFactor{FFDesktop, FFPhone} {
		st, ok, err := f.svc.StoredLayout(ctx, d.ID, ff)
		if err != nil || !ok || st.Revision != 2 || tabIDs(st.Layout) != "main" {
			t.Fatalf("%s: %+v %v", ff, st, err)
		}
		var raw string
		if err := f.db.QueryRow(`SELECT layout_json FROM dashboard_layouts WHERE dashboard_id = ? AND form_factor = ?`, d.ID, string(ff)).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(raw, "s-og") || !strings.Contains(raw, "s-main") {
			t.Fatalf("stored %s: %s", ff, raw)
		}
		// The editor that started from revision 1 gets a conflict.
		if _, err := f.svc.SetLayout(ctx, d.ID, ff, 1, twoTabLayout(), noRefs{}); !errors.Is(err, ErrLayoutConflict) {
			t.Fatalf("stale: %v", err)
		}
	}
	// A save that changes no layout keeps the revisions.
	if err := f.svc.SetTabs(ctx, d.ID, tabs[:1]); err != nil {
		t.Fatal(err)
	}
	if st, _, _ := f.svc.StoredLayout(ctx, d.ID, FFDesktop); st.Revision != 2 {
		t.Fatalf("rev %d", st.Revision)
	}
	// Removing main (leaving og only) prunes main.
	if err := f.svc.SetTabs(ctx, d.ID, []Tab{{ID: "og", Title: "OG"}}); err != nil {
		t.Fatal(err)
	}
	if st, _, _ := f.svc.StoredLayout(ctx, d.ID, FFDesktop); st.Revision != 3 || tabIDs(st.Layout) != "og" || len(st.Layout.Tabs[0].Sections) != 0 {
		t.Fatalf("%+v", st)
	}
}

func TestLayoutNormalizedToTabs(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	d := f.dash("X")
	// Stored layout with an unknown tab and a tab list with a missing one.
	if _, err := f.svc.SetLayout(ctx, d.ID, FFDesktop, 0, twoTabLayout(), noRefs{}); err != nil {
		t.Fatal(err)
	}
	v, err := f.svc.LayoutFor(ctx, d, nil, nil, FFDesktop)
	if err != nil || tabIDs(v.Layout) != "main" {
		t.Fatalf("unknown tab not dropped: %s %v", tabIDs(v.Layout), err)
	}
	if err := f.svc.SetTabs(ctx, d.ID, []Tab{{ID: "kg", Title: "Keller"}, {ID: "main", Title: "M"}}); err != nil {
		t.Fatal(err)
	}
	st, _, _ := f.svc.StoredLayout(ctx, d.ID, FFDesktop)
	if tabIDs(st.Layout) != "kg,main" || st.Layout.Tabs[0].Sections == nil || st.Layout.Tabs[0].Subheader == nil || len(st.Layout.Tabs[1].Sections) != 1 {
		t.Fatalf("%+v", st.Layout)
	}
	// An empty stored v3 layout and a dashboard without layout both show main.
	if _, err := f.svc.SetLayout(ctx, d.ID, FFDesktop, st.Revision, LayoutV2{Version: LayoutVersion}, noRefs{}); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.SetTabs(ctx, d.ID, nil); err != nil {
		t.Fatal(err)
	}
	if v, _ = f.svc.LayoutFor(ctx, d, nil, nil, FFDesktop); tabIDs(v.Layout) != "main" {
		t.Fatalf("empty layout: %s", tabIDs(v.Layout))
	}
	e := f.dash("Y")
	if v, _ = f.svc.LayoutFor(ctx, e, nil, nil, FFDesktop); tabIDs(v.Layout) != "main" {
		t.Fatalf("no layout: %s", tabIDs(v.Layout))
	}
}

func TestSetLayoutDropsOrphanTabs(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	d := f.dash("X")
	if err := f.svc.SetTabs(ctx, d.ID, []Tab{{ID: "main", Title: "M"}, {ID: "og", Title: "OG"}}); err != nil {
		t.Fatal(err)
	}
	// Stored layout never contained og; then og is removed.
	only := LayoutV2{Version: LayoutVersion, Tabs: twoTabLayout().Tabs[:1]}
	rev, err := f.svc.SetLayout(ctx, d.ID, FFDesktop, 0, only, noRefs{})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.svc.SetTabs(ctx, d.ID, []Tab{{ID: "main", Title: "M"}}); err != nil {
		t.Fatal(err)
	}
	// A stale editor saves og content.
	if _, err := f.svc.SetLayout(ctx, d.ID, FFDesktop, rev, twoTabLayout(), noRefs{}); err != nil {
		t.Fatal(err)
	}
	var raw string
	if err := f.db.QueryRow(`SELECT layout_json FROM dashboard_layouts WHERE dashboard_id = ?`, d.ID).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(raw, "s-og") {
		t.Fatalf("orphan stored: %s", raw)
	}
	if err := f.svc.SetTabs(ctx, d.ID, []Tab{{ID: "main", Title: "M"}, {ID: "og", Title: "OG"}}); err != nil {
		t.Fatal(err)
	}
	st, _, _ := f.svc.StoredLayout(ctx, d.ID, FFDesktop)
	if tabIDs(st.Layout) != "main,og" || len(st.Layout.Tabs[1].Sections) != 0 {
		t.Fatalf("og not empty: %+v", st.Layout)
	}
}
