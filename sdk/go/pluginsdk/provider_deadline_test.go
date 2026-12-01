package pluginsdk

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/fakecore"
	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginpb"
)

// probeHandler reports what a provider method sees of its context.
type probeHandler struct{ providerHandler }

func (probeHandler) TaskItems(ctx context.Context, listID string) ([]TaskItem, error) {
	switch listID {
	case "deadline":
		d, ok := ctx.Deadline()
		if !ok || time.Until(d) > time.Second {
			return nil, Errorf("no_deadline", "deadline %v %v", d, ok)
		}
		<-ctx.Done() // the core stopped waiting: so do we
		return nil, Errorf("timed_out", "")
	case "id":
		return []TaskItem{{ID: RequestID(ctx), Title: "t", Completions: []TaskCompletion{}}}, nil
	case "completions":
		at := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
		return []TaskItem{{ID: "a", Title: "a", Completions: []TaskCompletion{{Planned: "2026-12-01", DoneAt: at}}}}, nil
	}
	return nil, nil
}

func TestSDKProviderDeadlineRequestIDAndCompletions(t *testing.T) {
	core, sock := fakecore.ListenTemp(t)
	base := &testHandler{started: make(chan *Client, 1), changed: make(chan json.RawMessage, 1)}
	go func() { _ = run(context.Background(), "sim", sock, probeHandler{providerHandler{base}}) }()
	core.Next(t)
	core.Out <- &pluginpb.CoreMessage{Msg: &pluginpb.CoreMessage_Welcome{Welcome: &pluginpb.Welcome{ConfigJson: `{}`}}}
	<-base.started
	core.Next(t)
	ask := func(id, list string, timeoutMs uint32) *pluginpb.ProviderResult {
		core.Out <- &pluginpb.CoreMessage{Msg: &pluginpb.CoreMessage_ProviderRequest{ProviderRequest: &pluginpb.ProviderRequest{
			RequestId: id, Kind: "tasks", Op: "items", PayloadJson: `{"list_id":"` + list + `"}`, TimeoutMs: timeoutMs}}}
		for {
			m := core.Next(t)
			if r := m.GetProviderResult(); r != nil {
				return r
			}
		}
	}
	if r := ask("r1", "deadline", 100); r.GetErrorCode() != "timed_out" {
		t.Fatalf("the handler did not get the core's deadline: %v", r)
	}
	if r := ask("req-42", "id", 0); r.GetPayloadJson() != `[{"id":"req-42","title":"t","notes":"","recurring":false,"done":false,"completions":[]}]` {
		t.Fatalf("request id / empty completions: %v", r)
	}
	if r := ask("r3", "completions", 0); r.GetPayloadJson() != `[{"id":"a","title":"a","notes":"","recurring":false,"done":false,"completions":[{"planned":"2026-12-01","done_at":"2026-12-01T10:00:00Z"}]}]` {
		t.Fatalf("completions: %v", r)
	}
}
