package pluginsdk

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/fakecore"
	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginpb"
)

type leakyHandler struct{ providerHandler }

func (leakyHandler) TaskItems(context.Context, string) ([]TaskItem, error) {
	return nil, Errorf("upstream_failed", "GET https://tasks.example/api?token=SECRET123 returned: secret body")
}

// The log line of a failed provider request carries the error code only,
// and a kind or op from the message cannot forge lines.
func TestSDKProviderLogHasNoErrorText(t *testing.T) {
	core, sock := fakecore.ListenTemp(t)
	base := &testHandler{started: make(chan *Client, 1), changed: make(chan json.RawMessage, 1)}
	go func() { _ = run(context.Background(), "sim", sock, leakyHandler{providerHandler{base}}) }()
	core.Next(t)
	core.Out <- &pluginpb.CoreMessage{Msg: &pluginpb.CoreMessage_Welcome{Welcome: &pluginpb.Welcome{ConfigJson: `{}`}}}
	<-base.started
	core.Next(t)
	ask := func(id, kind string) {
		core.Out <- &pluginpb.CoreMessage{Msg: &pluginpb.CoreMessage_ProviderRequest{ProviderRequest: &pluginpb.ProviderRequest{
			RequestId: id, Kind: kind, Op: "items", PayloadJson: `{"list_id":"l1"}`}}}
	}
	ask("r1", "tasks\nFORGED line")
	ask("r2", "tasks")
	var logs []string
	results := map[string]string{}
	for len(logs) < 2 || len(results) < 2 {
		m := core.Next(t)
		if l := m.GetLog(); l != nil {
			logs = append(logs, l.GetMessage())
		}
		if r := m.GetProviderResult(); r != nil {
			results[r.GetRequestId()] = r.GetErrorCode()
		}
	}
	if results["r1"] != "unsupported" || results["r2"] != "upstream_failed" {
		t.Fatalf("results %v", results)
	}
	var withCode bool
	for _, l := range logs {
		if strings.Contains(l, "SECRET") || strings.Contains(l, "https://") || strings.Contains(l, "\n") || strings.Contains(l, "secret body") {
			t.Fatalf("log line leaks error text or forged lines: %q", l)
		}
		withCode = withCode || strings.Contains(l, "upstream_failed")
	}
	if !withCode {
		t.Fatalf("no log line with the code: %q", logs)
	}
}
