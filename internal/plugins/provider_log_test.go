package plugins

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginpb"
)

// A kind the plugin sends is logged without control characters and cut.
func TestProviderChangedLogIsSanitized(t *testing.T) {
	var buf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	defer slog.SetDefault(old)
	h := &Host{}
	p := &plugin{man: Manifest{ID: "x", Provides: []string{"tasks"}}}
	h.providerChanged(p, &pluginpb.ProviderChanged{Kind: "evil\nFORGED level=ERROR " + strings.Repeat("A", 500)})
	out := buf.String()
	if strings.Contains(out, "\nFORGED") || strings.Count(out, "\n") != 1 || len(out) > 400 {
		t.Fatalf("log line not sanitized: %q", out)
	}
}
