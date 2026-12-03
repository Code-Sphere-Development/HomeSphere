// Package providertest is an in-memory provider.Client for tests of the
// task and calendar services: plugins with lists, items, calendars and
// occurrences, which a test changes "in the source" directly. Like the
// real host it encodes every payload as JSON.
package providertest

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"sync"
	"time"

	"smarthome/internal/provider"
)

// Plugin is one fake plugin. Fields are guarded by Fake.mu: change them
// through Fake.Do.
type Plugin struct {
	Name  string
	Kinds []string
	// Down: not connected (requests fail with ErrUnavailable).
	Down bool
	// Fail makes every request of an operation fail with that plugin error
	// code ("" none), by operation name.
	Fail map[string]string
	// Null makes an operation answer JSON null.
	Null map[string]bool
	// Report makes items carry Completions (a non-nil slice from History,
	// by item id); complete and uncomplete keep History. Without it the
	// plugin reports no completions (nil).
	Report  bool
	History map[string][]provider.TaskCompletion

	Lists     []provider.TaskList
	Items     map[string][]provider.TaskItem // by list id
	Calendars []provider.CalendarInfo
	Occs      map[string][]provider.Occurrence // by calendar id

	next int
}

// Fake implements provider.Client.
type Fake struct {
	mu      sync.Mutex
	plugins map[string]*Plugin
	// Now is the clock of completions (default time.Now).
	Now func() time.Time
	// calls records "plugin kind/op payload" of every request.
	calls []string
}

// New returns a Fake without plugins.
func New() *Fake { return &Fake{plugins: map[string]*Plugin{}, Now: time.Now} }

// Add registers a plugin that provides kinds.
func (f *Fake) Add(id, name string, kinds ...string) *Plugin {
	f.mu.Lock()
	defer f.mu.Unlock()
	p := &Plugin{Name: name, Kinds: kinds, Items: map[string][]provider.TaskItem{}, Occs: map[string][]provider.Occurrence{},
		Fail: map[string]string{}, Null: map[string]bool{}, History: map[string][]provider.TaskCompletion{}}
	f.plugins[id] = p
	return p
}

// Do runs fn with the plugin locked, for changes "in the source".
func (f *Fake) Do(id string, fn func(p *Plugin)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn(f.plugins[id])
}

// Remove drops a plugin (as if it was uninstalled).
func (f *Fake) Remove(id string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.plugins, id)
}

// Calls returns the requests made so far ("<plugin> <kind>/<op>").
func (f *Fake) Calls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls)
}

// Count returns how many requests of "<kind>/<op>" were made.
func (f *Fake) Count(kindOp string) int {
	n := 0
	for _, c := range f.Calls() {
		if len(c) > len(kindOp) && c[len(c)-len(kindOp):] == kindOp {
			n++
		}
	}
	return n
}

// Providers implements provider.Client (names are not translated).
func (f *Fake) Providers(_ context.Context, kind string) []provider.Info {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []provider.Info
	for id, p := range f.plugins {
		if slices.Contains(p.Kinds, kind) {
			out = append(out, provider.Info{ID: id, Name: p.Name, Available: !p.Down})
		}
	}
	slices.SortFunc(out, func(a, b provider.Info) int {
		if a.Name != b.Name {
			if a.Name < b.Name {
				return -1
			}
			return 1
		}
		if a.ID < b.ID {
			return -1
		}
		return 1
	})
	return out
}

// Available implements provider.Client.
func (f *Fake) Available(id string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	p := f.plugins[id]
	return p != nil && !p.Down
}

// Request implements provider.Client.
func (f *Fake) Request(_ context.Context, id, kind, op string, in, out any) error {
	var payload []byte
	if in != nil {
		var err error
		if payload, err = json.Marshal(in); err != nil {
			return err
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, id+" "+kind+"/"+op)
	p := f.plugins[id]
	switch {
	case p == nil || p.Down:
		return fmt.Errorf("%w: plugin %s", provider.ErrUnavailable, id)
	case !slices.Contains(p.Kinds, kind):
		return fmt.Errorf("%w: plugin %s does not provide %s", provider.ErrUnsupported, id, kind)
	case p.Fail[op] != "":
		return &provider.Error{PluginID: id, Code: p.Fail[op]}
	}
	res, err := f.handle(p, kind, op, payload)
	if err != nil {
		return err
	}
	switch v := res.(type) {
	case provider.TaskItem:
		res = p.decorate(v)
	case []provider.TaskItem:
		cp := make([]provider.TaskItem, len(v))
		for i, it := range v {
			cp[i] = p.decorate(it)
		}
		res = cp
	}
	if p.Null[op] {
		res = nil
	}
	if out == nil {
		return nil
	}
	b, err := json.Marshal(res)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, out)
}

// decorate adds the completions of a reporting plugin to an item.
func (p *Plugin) decorate(it provider.TaskItem) provider.TaskItem {
	if p.Report {
		it.Completions = append([]provider.TaskCompletion{}, p.History[it.ID]...)
	}
	return it
}

func decode[T any](payload []byte) (T, error) {
	var v T
	if len(payload) == 0 {
		return v, nil
	}
	err := json.Unmarshal(payload, &v)
	return v, err
}

func (f *Fake) find(p *Plugin, listID, itemID string) (*provider.TaskItem, error) {
	items, ok := p.Items[listID]
	if !ok {
		return nil, &provider.Error{Code: "not_found"}
	}
	for i := range items {
		if items[i].ID == itemID {
			return &items[i], nil
		}
	}
	return nil, &provider.Error{Code: "not_found"}
}

// handle serves one operation with the semantics of a plain task source: a
// recurring item moves its due date by a week when completed.
func (f *Fake) handle(p *Plugin, kind, op string, payload []byte) (any, error) {
	switch kind + "/" + op {
	case "tasks/lists":
		return nonNil(p.Lists), nil
	case "tasks/items":
		r, err := decode[provider.ItemsRequest](payload)
		if err != nil {
			return nil, err
		}
		items, ok := p.Items[r.ListID]
		if !ok {
			return nil, &provider.Error{Code: "not_found"}
		}
		return nonNil(items), nil
	case "tasks/create":
		r, err := decode[provider.CreateTaskRequest](payload)
		if err != nil {
			return nil, err
		}
		if _, ok := p.Items[r.ListID]; !ok {
			return nil, &provider.Error{Code: "not_found"}
		}
		p.next++
		it := provider.TaskItem{ID: "new" + strconv.Itoa(p.next), Title: r.Title, Notes: r.Notes, DueDate: r.DueDate, DueTime: r.DueTime}
		p.Items[r.ListID] = append(p.Items[r.ListID], it)
		return it, nil
	case "tasks/update":
		r, err := decode[provider.UpdateTaskRequest](payload)
		if err != nil {
			return nil, err
		}
		it, err := f.find(p, r.ListID, r.ID)
		if err != nil {
			return nil, err
		}
		if r.Title != nil {
			it.Title = *r.Title
		}
		if r.Notes != nil {
			it.Notes = *r.Notes
		}
		if r.DueDate != nil {
			it.DueDate = *r.DueDate
		}
		if r.DueTime != nil {
			it.DueTime = *r.DueTime
		}
		return *it, nil
	case "tasks/delete":
		r, err := decode[provider.DeleteTaskRequest](payload)
		if err != nil {
			return nil, err
		}
		if _, err := f.find(p, r.ListID, r.ID); err != nil {
			return nil, err
		}
		p.Items[r.ListID] = slices.DeleteFunc(p.Items[r.ListID], func(it provider.TaskItem) bool { return it.ID == r.ID })
		return nil, nil
	case "tasks/complete", "tasks/uncomplete":
		r, err := decode[provider.CompleteTaskRequest](payload)
		if err != nil {
			return nil, err
		}
		it, err := f.find(p, r.ListID, r.ID)
		if err != nil {
			return nil, err
		}
		switch {
		case op == "uncomplete":
			p.History[it.ID] = slices.DeleteFunc(p.History[it.ID], func(c provider.TaskCompletion) bool { return c.Planned == r.Planned })
			it.Done, it.DoneAt = false, nil
			if it.Recurring && len(r.Planned) >= 10 { // back to the planned occurrence
				it.DueDate = r.Planned[:10]
			}
		case it.Recurring && it.DueDate != "":
			p.History[it.ID] = append(p.History[it.ID], provider.TaskCompletion{Planned: r.Planned, DoneAt: f.Now()})
			d, err := time.Parse(time.DateOnly, it.DueDate)
			if err != nil {
				return nil, err
			}
			it.DueDate = d.AddDate(0, 0, 7).Format(time.DateOnly)
		default:
			now := f.Now()
			p.History[it.ID] = append(p.History[it.ID], provider.TaskCompletion{Planned: r.Planned, DoneAt: now})
			it.Done, it.DoneAt = true, &now
		}
		return *it, nil
	case "calendar/calendars":
		return nonNil(p.Calendars), nil
	case "calendar/occurrences":
		r, err := decode[provider.OccurrencesRequest](payload)
		if err != nil {
			return nil, err
		}
		occs, ok := p.Occs[r.CalendarID]
		if !ok {
			return nil, &provider.Error{Code: "not_found"}
		}
		return nonNil(occs), nil
	case "calendar/create_event":
		r, err := decode[provider.CreateEventRequest](payload)
		if err != nil {
			return nil, err
		}
		if err := f.writable(p, r.CalendarID); err != nil {
			return nil, err
		}
		p.next++
		uid := "ev" + strconv.Itoa(p.next)
		p.Occs[r.CalendarID] = append(p.Occs[r.CalendarID], provider.Occurrence{Key: uid, UID: uid, Title: r.Title,
			Description: r.Description, Location: r.Location, Start: r.Start, End: r.End, AllDay: r.AllDay})
		return provider.CreatedEvent{UID: uid}, nil
	case "calendar/update_event":
		r, err := decode[provider.UpdateEventRequest](payload)
		if err != nil {
			return nil, err
		}
		if err := f.writable(p, r.CalendarID); err != nil {
			return nil, err
		}
		for i := range p.Occs[r.CalendarID] {
			o := &p.Occs[r.CalendarID][i]
			if o.UID != r.UID {
				continue
			}
			if o.Recurring {
				return nil, &provider.Error{Code: "recurring"}
			}
			if r.Title != nil {
				o.Title = *r.Title
			}
			if r.Description != nil {
				o.Description = *r.Description
			}
			if r.Location != nil {
				o.Location = *r.Location
			}
			if r.Start != nil && r.End != nil && r.AllDay != nil {
				o.Start, o.End, o.AllDay = *r.Start, *r.End, *r.AllDay
			}
			return nil, nil
		}
		return nil, &provider.Error{Code: "not_found"}
	case "calendar/delete_event":
		r, err := decode[provider.DeleteEventRequest](payload)
		if err != nil {
			return nil, err
		}
		if err := f.writable(p, r.CalendarID); err != nil {
			return nil, err
		}
		n := len(p.Occs[r.CalendarID])
		p.Occs[r.CalendarID] = slices.DeleteFunc(p.Occs[r.CalendarID], func(o provider.Occurrence) bool { return o.UID == r.UID })
		if len(p.Occs[r.CalendarID]) == n {
			return nil, &provider.Error{Code: "not_found"}
		}
		return nil, nil
	}
	return nil, &provider.Error{PluginID: "fake", Code: "unsupported"}
}

// writable checks that the plugin reports calendar id as writable.
func (f *Fake) writable(p *Plugin, id string) error {
	for _, c := range p.Calendars {
		if c.ID == id && c.Writable {
			return nil
		}
	}
	return &provider.Error{Code: "read_only"}
}

func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}
