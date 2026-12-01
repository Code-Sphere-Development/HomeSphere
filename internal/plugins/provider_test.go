package plugins

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"smarthome/internal/events"
	"smarthome/internal/provider"
)

func TestManifestProvides(t *testing.T) {
	for _, tc := range []struct {
		provides string
		ok       bool
	}{
		{"", true},
		{"provides: [tasks]\n", true},
		{"provides: [calendar, tasks]\n", true},
		{"provides: [weather]\n", false},
		{"provides: [tasks, tasks]\n", false},
		{"provides: [\"\"]\n", false},
	} {
		root := t.TempDir()
		writeFakePlugin(t, root, fakeSpec{id: "pp", extra: tc.provides})
		m, err := LoadManifest(filepath.Join(root, "p", "pp"))
		if tc.ok != (err == nil) {
			t.Errorf("provides %q: err %v, want ok=%v", tc.provides, err, tc.ok)
		}
		if err == nil && tc.provides == "provides: [calendar, tasks]\n" && (!m.ProvidesKind("tasks") || !m.ProvidesKind("calendar") || m.ProvidesKind("x")) {
			t.Errorf("ProvidesKind wrong for %v", m.Provides)
		}
	}
}

func TestProviderRequests(t *testing.T) {
	e := newEnv(t,
		fakeSpec{id: "tasksrc", builtin: true, env: []string{"FAKE_PROVIDER=1"}, extra: "provides: [tasks, calendar]\n"},
		fakeSpec{id: "plain", builtin: true}, // declares nothing
		fakeSpec{id: "offcal", builtin: false, env: []string{"FAKE_PROVIDER=1"}, extra: "provides: [calendar]\n"}) // not enabled
	ch, cancel := e.bus.Subscribe(8, events.KindProviderChanged)
	defer cancel()
	e.start(t)
	e.waitReady(t, "tasksrc")
	e.waitReady(t, "plain")
	ctx := context.Background()

	var lists []provider.TaskList
	if err := e.host.Request(ctx, "tasksrc", provider.KindTasks, provider.OpTaskLists, nil, &lists); err != nil ||
		len(lists) != 1 || lists[0].ID != "l1" || !lists[0].HasDueDates {
		t.Fatalf("lists: %v, %v", lists, err)
	}
	var items []provider.TaskItem
	if err := e.host.Request(ctx, "tasksrc", provider.KindTasks, provider.OpTaskItems, provider.ItemsRequest{ListID: "l1"}, &items); err != nil ||
		len(items) != 1 || items[0].Title != "Müll" || items[0].DueDate != "2026-12-05" {
		t.Fatalf("items: %v, %v", items, err)
	}
	var cals []provider.CalendarInfo
	if err := e.host.Request(ctx, "tasksrc", provider.KindCalendar, provider.OpCalendars, nil, &cals); err != nil ||
		len(cals) != 1 || cals[0].Color != "#336699" {
		t.Fatalf("calendars: %v, %v", cals, err)
	}

	// A refusal keeps its code; an operation the plugin lacks is unsupported.
	var pe *provider.Error
	err := e.host.Request(ctx, "tasksrc", provider.KindTasks, provider.OpTaskItems, provider.ItemsRequest{ListID: "zz"}, &items)
	if !errors.As(err, &pe) || pe.Code != "not_found" || errors.Is(err, provider.ErrUnsupported) {
		t.Fatalf("refusal: %v", err)
	}
	if err := e.host.Request(ctx, "tasksrc", provider.KindTasks, "frobnicate", nil, nil); !errors.Is(err, provider.ErrUnsupported) {
		t.Fatalf("unknown op: %v", err)
	}
	// A plugin that does not declare the kind is never asked.
	if err := e.host.Request(ctx, "plain", provider.KindTasks, provider.OpTaskLists, nil, &lists); !errors.Is(err, provider.ErrUnsupported) {
		t.Fatalf("undeclared kind: %v", err)
	}
	if err := e.host.Request(ctx, "nope", provider.KindTasks, provider.OpTaskLists, nil, &lists); !errors.Is(err, provider.ErrUnavailable) {
		t.Fatalf("unknown plugin: %v", err)
	}
	// Not running: unavailable.
	if err := e.host.Request(ctx, "offcal", provider.KindCalendar, provider.OpCalendars, nil, &cals); !errors.Is(err, provider.ErrUnavailable) {
		t.Fatalf("disabled plugin: %v", err)
	}

	got := e.host.Providers(ctx, provider.KindTasks)
	if len(got) != 1 || got[0].ID != "tasksrc" || !got[0].Available {
		t.Fatalf("providers of tasks: %+v", got)
	}
	if got := e.host.Providers(ctx, provider.KindCalendar); len(got) != 1 || got[0].ID != "tasksrc" {
		t.Fatalf("providers of calendar (the disabled plugin is left out): %+v", got)
	}

	// The plugin reports a change after creating an item.
	var created provider.TaskItem
	if err := e.host.Request(ctx, "tasksrc", provider.KindTasks, provider.OpTaskCreate,
		provider.CreateTaskRequest{ListID: "l1", Title: "Neu"}, &created); err != nil || created.Title != "Neu" {
		t.Fatalf("create: %v, %v", created, err)
	}
	select {
	case ev := <-ch:
		pc, ok := ev.Payload.(provider.ChangedEvent)
		if !ok || pc.PluginID != "tasksrc" || pc.Kind != provider.KindTasks || len(pc.IDs) != 1 || pc.IDs[0] != "l1" {
			t.Fatalf("provider changed: %+v", ev.Payload)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no provider_changed event")
	}
}
