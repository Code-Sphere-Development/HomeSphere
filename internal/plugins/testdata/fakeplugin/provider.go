package main

import (
	"context"
	"strconv"
	"sync"
	"time"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginsdk"
)

// providerHandler is the handler of a plugin that provides tasks and a
// calendar (FAKE_PROVIDER=1): list "l1" with one item and a calendar "c1"
// with one event. Creating an item reports ProviderChanged for "l1";
// completing an item named "fail" is refused.
type providerHandler struct {
	*handler
	mu    sync.Mutex
	items []pluginsdk.TaskItem
	next  int
}

func newProviderHandler() *providerHandler {
	return &providerHandler{handler: &handler{}, items: []pluginsdk.TaskItem{{ID: "i1", Title: "Müll", DueDate: "2026-12-05"}}, next: 2}
}

func (h *providerHandler) TaskLists(context.Context) ([]pluginsdk.TaskList, error) {
	return []pluginsdk.TaskList{{ID: "l1", Name: "Haushalt", HasDueDates: true}}, nil
}

func (h *providerHandler) TaskItems(_ context.Context, listID string) ([]pluginsdk.TaskItem, error) {
	if listID != "l1" {
		return nil, pluginsdk.Errorf("not_found", "no list %q", listID)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]pluginsdk.TaskItem(nil), h.items...), nil
}

func (h *providerHandler) CreateTask(_ context.Context, r pluginsdk.CreateTaskRequest) (pluginsdk.TaskItem, error) {
	h.mu.Lock()
	it := pluginsdk.TaskItem{ID: "i" + strconv.Itoa(h.next), Title: r.Title, Notes: r.Notes, DueDate: r.DueDate, DueTime: r.DueTime}
	h.next++
	h.items = append(h.items, it)
	h.mu.Unlock()
	go func() { _ = h.c.ProviderChanged(pluginsdk.ProvideTasks, "l1") }()
	return it, nil
}

func (h *providerHandler) find(id string) *pluginsdk.TaskItem {
	for i := range h.items {
		if h.items[i].ID == id {
			return &h.items[i]
		}
	}
	return nil
}

func (h *providerHandler) UpdateTask(_ context.Context, r pluginsdk.UpdateTaskRequest) (pluginsdk.TaskItem, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	it := h.find(r.ID)
	if it == nil {
		return pluginsdk.TaskItem{}, pluginsdk.Errorf("not_found", "no item")
	}
	if r.Title != nil {
		it.Title = *r.Title
	}
	return *it, nil
}

func (h *providerHandler) DeleteTask(_ context.Context, _, id string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	for i := range h.items {
		if h.items[i].ID == id {
			h.items = append(h.items[:i], h.items[i+1:]...)
			return nil
		}
	}
	return pluginsdk.Errorf("not_found", "no item")
}

func (h *providerHandler) CompleteTask(_ context.Context, r pluginsdk.CompleteTaskRequest) (pluginsdk.TaskItem, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	it := h.find(r.ID)
	if it == nil || it.Title == "fail" {
		return pluginsdk.TaskItem{}, pluginsdk.Errorf("refused", "cannot complete")
	}
	now := time.Now()
	it.Done, it.DoneAt = true, &now
	return *it, nil
}

func (h *providerHandler) UncompleteTask(_ context.Context, r pluginsdk.CompleteTaskRequest) (pluginsdk.TaskItem, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	it := h.find(r.ID)
	if it == nil {
		return pluginsdk.TaskItem{}, pluginsdk.Errorf("not_found", "no item")
	}
	it.Done, it.DoneAt = false, nil
	return *it, nil
}

func (h *providerHandler) Calendars(context.Context) ([]pluginsdk.CalendarInfo, error) {
	return []pluginsdk.CalendarInfo{{ID: "c1", Name: "Termine", Color: "#336699"}}, nil
}

func (h *providerHandler) Occurrences(_ context.Context, id string, start, _ time.Time) ([]pluginsdk.Occurrence, error) {
	return []pluginsdk.Occurrence{{Key: id + "/e1", UID: "e1", Title: "Arzt", Start: start.UTC().Format(time.DateOnly), End: "", AllDay: true}}, nil
}
