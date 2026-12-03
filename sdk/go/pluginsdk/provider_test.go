package pluginsdk

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/fakecore"
	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginpb"
)

// providerHandler adds both optional provider interfaces to testHandler.
type providerHandler struct {
	*testHandler
}

func (providerHandler) TaskLists(context.Context) ([]TaskList, error) {
	return []TaskList{{ID: "l1", Name: "Haushalt", HasDueDates: true}}, nil
}

func (providerHandler) TaskItems(_ context.Context, listID string) ([]TaskItem, error) {
	if listID == "none" {
		return nil, nil
	}
	if listID == "bad" {
		return nil, Errorf("not_found", "no such list")
	}
	return []TaskItem{{ID: "t1", Title: "Müll", DueDate: "2026-12-02", Recurring: true}}, nil
}

func (providerHandler) CreateTask(_ context.Context, r CreateTaskRequest) (TaskItem, error) {
	return TaskItem{ID: "t2", Title: r.Title, Notes: r.Notes}, nil
}

func (providerHandler) UpdateTask(_ context.Context, r UpdateTaskRequest) (TaskItem, error) {
	t := TaskItem{ID: r.ID, Title: "x"}
	if r.Title != nil {
		t.Title = *r.Title
	}
	if r.DueDate != nil {
		t.DueDate = "cleared:" + *r.DueDate
	}
	return t, nil
}

func (providerHandler) DeleteTask(context.Context, string, string) error { return nil }

func (providerHandler) CompleteTask(_ context.Context, r CompleteTaskRequest) (TaskItem, error) {
	return TaskItem{ID: r.ID, Title: r.Planned, Done: true}, nil
}

func (providerHandler) UncompleteTask(_ context.Context, r CompleteTaskRequest) (TaskItem, error) {
	return TaskItem{ID: r.ID}, nil
}

func (providerHandler) Calendars(context.Context) ([]CalendarInfo, error) {
	return []CalendarInfo{{ID: "c1", Name: "Termine"}}, nil
}

func (providerHandler) Occurrences(_ context.Context, id string, start, end time.Time) ([]Occurrence, error) {
	return []Occurrence{{Key: id + "/1", UID: "u1", Title: start.UTC().Format(time.DateOnly) + ".." + end.UTC().Format(time.DateOnly),
		Start: "2026-12-03", End: "2026-12-04", AllDay: true}}, nil
}

func TestSDKProvider(t *testing.T) {
	core, sock := fakecore.ListenTemp(t)
	base := &testHandler{started: make(chan *Client, 1), changed: make(chan json.RawMessage, 1)}
	go func() { _ = run(context.Background(), "sim", sock, providerHandler{base}) }()
	core.Next(t) // hello
	core.Out <- &pluginpb.CoreMessage{Msg: &pluginpb.CoreMessage_Welcome{Welcome: &pluginpb.Welcome{ConfigJson: `{}`}}}
	c := <-base.started
	core.Next(t) // ready

	ask := func(kind, op, payload string) *pluginpb.ProviderResult {
		core.Out <- &pluginpb.CoreMessage{Msg: &pluginpb.CoreMessage_ProviderRequest{ProviderRequest: &pluginpb.ProviderRequest{
			RequestId: "r", Kind: kind, Op: op, PayloadJson: payload}}}
		return core.Next(t).GetProviderResult()
	}
	check := func(r *pluginpb.ProviderResult, ok bool, payload, code string) {
		t.Helper()
		if r.GetRequestId() != "r" || r.GetOk() != ok || r.GetPayloadJson() != payload || r.GetErrorCode() != code {
			t.Fatalf("result %v, want ok=%v payload=%s code=%q", r, ok, payload, code)
		}
	}
	check(ask("tasks", "lists", ""), true, `[{"id":"l1","name":"Haushalt","has_due_dates":true}]`, "")
	check(ask("tasks", "items", `{"list_id":"l1"}`), true,
		`[{"id":"t1","title":"Müll","notes":"","due_date":"2026-12-02","recurring":true,"done":false,"completions":null}]`, "")
	check(ask("tasks", "items", `{"list_id":"none"}`), true, `[]`, "") // nil encodes as []
	check(ask("tasks", "create", `{"list_id":"l1","title":"Neu","notes":"n"}`), true,
		`{"id":"t2","title":"Neu","notes":"n","recurring":false,"done":false,"completions":null}`, "")
	check(ask("tasks", "update", `{"list_id":"l1","id":"t1","due_date":""}`), true,
		`{"id":"t1","title":"x","notes":"","due_date":"cleared:","recurring":false,"done":false,"completions":null}`, "")
	check(ask("tasks", "delete", `{"list_id":"l1","id":"t1"}`), true, `null`, "")
	check(ask("tasks", "complete", `{"list_id":"l1","id":"t1","planned":"2026-12-02"}`), true,
		`{"id":"t1","title":"2026-12-02","notes":"","recurring":false,"done":true,"completions":null}`, "")
	check(ask("tasks", "uncomplete", `{"list_id":"l1","id":"t1"}`), true,
		`{"id":"t1","title":"","notes":"","recurring":false,"done":false,"completions":null}`, "")
	check(ask("calendar", "calendars", ""), true, `[{"id":"c1","name":"Termine","writable":false}]`, "")
	check(ask("calendar", "occurrences", `{"calendar_id":"c1","start":"2026-11-01T00:00:00Z","end":"2027-01-01T00:00:00Z"}`), true,
		`[{"key":"c1/1","uid":"u1","title":"2026-11-01..2027-01-01","start":"2026-12-03","end":"2026-12-04","all_day":true,"recurring":false}]`, "")

	// Errors keep their code; unknown ops, kinds and bad payloads are told apart.
	check(ask("tasks", "items", `{"list_id":"bad"}`), false, "", "not_found")
	core.Next(t) // warning
	check(ask("tasks", "nope", ""), false, "", "unsupported")
	core.Next(t)
	check(ask("weather", "lists", ""), false, "", "unsupported")
	core.Next(t)
	check(ask("tasks", "items", `{`), false, "", "invalid_payload")
	core.Next(t)
	check(ask("calendar", "create_event", `{}`), false, "", "unsupported") // reserved
	core.Next(t)

	if err := c.ProviderChanged(ProvideTasks, "l1", "l2"); err != nil {
		t.Fatal(err)
	}
	got := core.Next(t).GetProviderChanged()
	if got.GetKind() != "tasks" || len(got.GetIds()) != 2 || got.GetIds()[0] != "l1" {
		t.Fatalf("provider changed %v", got)
	}
}

// writerHandler adds CalendarWriter to providerHandler.
type writerHandler struct{ providerHandler }

func (writerHandler) CreateEvent(_ context.Context, r CreateEventRequest) (CreatedEvent, error) {
	return CreatedEvent{UID: r.CalendarID + ":" + r.Title + ":" + r.Start + ":" + r.End}, nil
}

func (writerHandler) UpdateEvent(_ context.Context, r UpdateEventRequest) error {
	if r.UID == "gone" {
		return Errorf(CodeEventConflict, "changed meanwhile")
	}
	if r.Title == nil || r.AllDay == nil || *r.AllDay || r.Location == nil || *r.Location != "" {
		return Errorf("seen", "title=%v all_day=%v location=%v", r.Title, r.AllDay, r.Location)
	}
	return nil
}

func (writerHandler) DeleteEvent(_ context.Context, r DeleteEventRequest) error {
	if r.UID == "ro" {
		return Errorf(CodeEventReadOnly, "read only")
	}
	return nil
}

func TestSDKCalendarWriter(t *testing.T) {
	core, sock := fakecore.ListenTemp(t)
	base := &testHandler{started: make(chan *Client, 1), changed: make(chan json.RawMessage, 1)}
	go func() { _ = run(context.Background(), "sim", sock, writerHandler{providerHandler{base}}) }()
	core.Next(t)
	core.Out <- &pluginpb.CoreMessage{Msg: &pluginpb.CoreMessage_Welcome{Welcome: &pluginpb.Welcome{ConfigJson: `{}`}}}
	<-base.started
	core.Next(t)
	ask := func(op, payload string) *pluginpb.ProviderResult {
		core.Out <- &pluginpb.CoreMessage{Msg: &pluginpb.CoreMessage_ProviderRequest{ProviderRequest: &pluginpb.ProviderRequest{
			RequestId: "r", Kind: "calendar", Op: op, PayloadJson: payload}}}
		return core.Next(t).GetProviderResult()
	}
	check := func(r *pluginpb.ProviderResult, ok bool, payload, code string) {
		t.Helper()
		if r.GetOk() != ok || r.GetPayloadJson() != payload || r.GetErrorCode() != code {
			t.Fatalf("result %v, want ok=%v payload=%s code=%q", r, ok, payload, code)
		}
	}
	check(ask("create_event", `{"calendar_id":"c1","title":"T","start":"2026-12-03","end":"2026-12-04","all_day":true}`),
		true, `{"uid":"c1:T:2026-12-03:2026-12-04"}`, "")
	check(ask("update_event", `{"calendar_id":"c1","uid":"u1","title":"N","location":"","all_day":false}`), true, `null`, "")
	check(ask("update_event", `{"calendar_id":"c1","uid":"gone"}`), false, "", "conflict")
	core.Next(t) // warning
	check(ask("delete_event", `{"calendar_id":"c1","uid":"u1"}`), true, `null`, "")
	check(ask("delete_event", `{"calendar_id":"c1","uid":"ro"}`), false, "", "read_only")
	core.Next(t)
	check(ask("create_event", `{`), false, "", "invalid_payload")
	core.Next(t)
}

func TestSDKProviderUnsupported(t *testing.T) {
	core, sock := fakecore.ListenTemp(t)
	h := &testHandler{started: make(chan *Client, 1), changed: make(chan json.RawMessage, 1)}
	go func() { _ = run(context.Background(), "sim", sock, h) }()
	core.Next(t)
	core.Out <- &pluginpb.CoreMessage{Msg: &pluginpb.CoreMessage_Welcome{Welcome: &pluginpb.Welcome{ConfigJson: `{}`}}}
	<-h.started
	core.Next(t)
	for _, kind := range []string{"tasks", "calendar"} {
		core.Out <- &pluginpb.CoreMessage{Msg: &pluginpb.CoreMessage_ProviderRequest{ProviderRequest: &pluginpb.ProviderRequest{
			RequestId: kind, Kind: kind, Op: "lists"}}}
		if r := core.Next(t).GetProviderResult(); r.GetRequestId() != kind || r.GetOk() || r.GetErrorCode() != "unsupported" {
			t.Fatalf("%s without provider: %v", kind, r)
		}
		core.Next(t) // warning
	}
}
