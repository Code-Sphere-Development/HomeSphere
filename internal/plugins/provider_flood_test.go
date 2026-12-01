package plugins

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"smarthome/internal/events"
	"smarthome/internal/provider"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginpb"
)

// A plugin that reports changes in a loop gets at most one event per kind
// and gap on the bus; the reports in between arrive merged.
func TestProviderChangedFloodIsDebounced(t *testing.T) {
	old := providerChangedGap
	providerChangedGap = 150 * time.Millisecond
	defer func() { providerChangedGap = old }()
	bus := events.New()
	ch, cancel := bus.Subscribe(256, events.KindProviderChanged)
	defer cancel()
	h := &Host{bus: bus, now: time.Now}
	p := &plugin{man: Manifest{ID: "x", Provides: []string{"tasks", "calendar"}}}

	for i := 0; i < 200; i++ {
		h.providerChanged(p, &pluginpb.ProviderChanged{Kind: "tasks", Ids: []string{fmt.Sprintf("l%d", i%7)}})
	}
	h.providerChanged(p, &pluginpb.ProviderChanged{Kind: "calendar", Ids: []string{"c1"}}) // another kind: not held back

	var got []provider.ChangedEvent
	deadline := time.After(2 * time.Second)
	for len(got) < 3 {
		select {
		case ev := <-ch:
			got = append(got, ev.Payload.(provider.ChangedEvent))
		case <-deadline:
			t.Fatalf("events so far: %+v", got)
		}
	}
	time.Sleep(400 * time.Millisecond)
	for len(ch) > 0 {
		got = append(got, (<-ch).Payload.(provider.ChangedEvent))
	}
	var tasks []provider.ChangedEvent
	for _, e := range got {
		if e.Kind == "tasks" {
			tasks = append(tasks, e)
		}
	}
	if len(got) != 3 || len(tasks) != 2 {
		t.Fatalf("200 reports became %d task events (%d in all): %+v", len(tasks), len(got), got)
	}
	if !slices.Equal(tasks[0].IDs, []string{"l0"}) || len(tasks[1].IDs) != 7 {
		t.Fatalf("first immediate, then the rest merged without duplicates: %+v", tasks)
	}
	// An id-less report means everything and swallows the ids merged with it.
	h.providerChanged(p, &pluginpb.ProviderChanged{Kind: "tasks", Ids: []string{"a"}})
	h.providerChanged(p, &pluginpb.ProviderChanged{Kind: "tasks"})
	h.providerChanged(p, &pluginpb.ProviderChanged{Kind: "tasks", Ids: []string{"b"}})
	select {
	case ev := <-ch:
		if e := ev.Payload.(provider.ChangedEvent); e.IDs != nil && e.Kind == "tasks" && len(e.IDs) != 0 {
			t.Fatalf("immediate event %+v", e)
		}
	case <-time.After(time.Second):
		t.Fatal("no event")
	}
	select {
	case ev := <-ch:
		if e := ev.Payload.(provider.ChangedEvent); len(e.IDs) != 0 {
			t.Fatalf("merged event should mean everything: %+v", e)
		}
	case <-time.After(time.Second):
		t.Fatal("no merged event")
	}
}
