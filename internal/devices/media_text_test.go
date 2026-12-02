package devices

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func offeredNames(t CapType, attrs string) []string {
	var out []string
	for _, c := range CommandsFor(t, json.RawMessage(attrs)) {
		out = append(out, c.Name)
	}
	return out
}

func TestMediaPlayerOptionalCommands(t *testing.T) {
	base := offeredNames(CapMediaPlayer, `{}`)
	if len(base) != 7 {
		t.Fatalf("without supported_commands: %v", base)
	}
	got := offeredNames(CapMediaPlayer, `{"supported_commands":["mute","send_key","bogus"]}`)
	if len(got) != 9 || got[7] != "mute" || got[8] != "send_key" {
		t.Errorf("with supported_commands: %v", got)
	}
	if n := len(offeredNames(CapMediaPlayer, `{"supported_commands":"mute"}`)); n != 7 {
		t.Errorf("a non-list supported_commands enabled something: %d", n)
	}
}

func mediaSpecs(attrs string) []CommandSpec {
	return CommandsFor(CapMediaPlayer, json.RawMessage(attrs))
}

func TestValidateMediaCommands(t *testing.T) {
	all := `{"supported_commands":["mute","select_source","shuffle","repeat","play_media","send_key"],"keys":["up","down","select"]}`
	specs := mediaSpecs(all)
	ok := []Command{
		{Name: "mute", Args: map[string]any{"muted": true}},
		{Name: "select_source", Args: map[string]any{"source": "HDMI 1"}},
		{Name: "shuffle", Args: map[string]any{"shuffle": false}},
		{Name: "repeat", Args: map[string]any{"mode": "one"}},
		{Name: "play_media", Args: map[string]any{"id": "spotify:playlist:1"}},
		{Name: "play_media", Args: map[string]any{"id": "x", "kind": "playlist"}},
		{Name: "send_key", Args: map[string]any{"key": "up"}},
	}
	for _, c := range ok {
		if _, err := validateCommand(specs, c); err != nil {
			t.Errorf("%s %v: %v", c.Name, c.Args, err)
		}
	}
	bad := []Command{
		{Name: "mute", Args: map[string]any{"muted": "yes"}},
		{Name: "mute", Args: map[string]any{"muted": 1}},
		{Name: "mute"},
		{Name: "select_source", Args: map[string]any{"source": ""}},
		{Name: "shuffle", Args: map[string]any{"shuffle": nil}},
		{Name: "repeat", Args: map[string]any{"mode": "forever"}},
		{Name: "play_media", Args: map[string]any{"kind": "playlist"}},
		{Name: "play_media", Args: map[string]any{"id": "x", "extra": "y"}},
		{Name: "play_media", Args: map[string]any{"id": "x", "kind": 3}},
		{Name: "send_key", Args: map[string]any{"key": "power"}}, // not in keys
	}
	for _, c := range bad {
		if _, err := validateCommand(specs, c); !errors.Is(err, ErrInvalidCommand) {
			t.Errorf("%s %v accepted (%v)", c.Name, c.Args, err)
		}
	}
	// Not declared: not accepted at all.
	if _, err := validateCommand(mediaSpecs(`{}`), Command{Name: "mute", Args: map[string]any{"muted": true}}); !errors.Is(err, ErrInvalidCommand) {
		t.Errorf("undeclared mute accepted: %v", err)
	}
	// Without a keys list any key name is taken.
	noKeys := mediaSpecs(`{"supported_commands":["send_key"]}`)
	if _, err := validateCommand(noKeys, Command{Name: "send_key", Args: map[string]any{"key": "power"}}); err != nil {
		t.Errorf("send_key without keys: %v", err)
	}
	// The optional argument is kept out of the normalized command when absent.
	n, _ := validateCommand(specs, Command{Name: "play_media", Args: map[string]any{"id": "x"}})
	if _, has := n.Args["kind"]; has {
		t.Errorf("kind set: %v", n.Args)
	}
}

func TestMediaDesiredKeys(t *testing.T) {
	cases := []struct {
		cmd  Command
		want map[string]any
	}{
		{Command{Name: "mute", Args: map[string]any{"muted": true}}, map[string]any{"muted": true}},
		{Command{Name: "select_source", Args: map[string]any{"source": "TV"}}, map[string]any{"source": "TV"}},
		{Command{Name: "shuffle", Args: map[string]any{"shuffle": true}}, map[string]any{"shuffle": true}},
		{Command{Name: "repeat", Args: map[string]any{"mode": "all"}}, map[string]any{"repeat": "all"}},
	}
	for _, c := range cases {
		got := ExpectedReported(c.cmd, nil)
		for k, v := range c.want {
			if got[k] != v {
				t.Errorf("%s: %v, want %v", c.cmd.Name, got, c.want)
			}
		}
	}
	if ExpectedReported(Command{Name: "send_key", Args: map[string]any{"key": "up"}}, nil) != nil ||
		ExpectedReported(Command{Name: "play_media", Args: map[string]any{"id": "x"}}, nil) != nil {
		t.Error("send_key / play_media have no predictable state")
	}
}

func textSpecs(attrs string) []CommandSpec { return CommandsFor(CapText, json.RawMessage(attrs)) }

func TestTextBounds(t *testing.T) {
	set := func(v string) Command { return Command{Name: "set_value", Args: map[string]any{"value": v}} }
	accepts := func(attrs, v string) bool {
		_, err := validateCommand(textSpecs(attrs), set(v))
		return err == nil
	}
	// Defaults: 0..255.
	if !accepts(`{}`, "") || !accepts(`{}`, strings.Repeat("a", 255)) || accepts(`{}`, strings.Repeat("a", 256)) {
		t.Error("default bounds 0/255 wrong")
	}
	// Characters, not bytes.
	if !accepts(`{"max_length":3}`, "äöü") || accepts(`{"max_length":3}`, "äöüx") {
		t.Error("length must count characters")
	}
	if accepts(`{"min_length":2}`, "a") || !accepts(`{"min_length":2}`, "ab") {
		t.Error("min_length")
	}
	// Hard maximum 1000.
	if !accepts(`{"max_length":5000}`, strings.Repeat("a", 1000)) || accepts(`{"max_length":5000}`, strings.Repeat("a", 1001)) {
		t.Error("hard maximum 1000")
	}
	// Nonsense bounds fall back to the defaults.
	if !accepts(`{"min_length":9,"max_length":2}`, "abc") || accepts(`{"max_length":-1}`, strings.Repeat("a", 256)) {
		t.Error("inconsistent bounds must use defaults")
	}
	// Control characters never pass; newline does.
	if accepts(`{}`, "a\x00b") || accepts(`{}`, "a\x1bb") || !accepts(`{}`, "a\nb") {
		t.Error("control characters")
	}
	if accepts(`{}`, "\xff\xfe") {
		t.Error("invalid UTF-8")
	}
	// Wrong type.
	if _, err := validateCommand(textSpecs(`{}`), Command{Name: "set_value", Args: map[string]any{"value": 5}}); !errors.Is(err, ErrInvalidCommand) {
		t.Error("number accepted as text")
	}
}

func TestTextPattern(t *testing.T) {
	set := func(v string) Command { return Command{Name: "set_value", Args: map[string]any{"value": v}} }
	specs := textSpecs(`{"pattern":"[a-z]+|\\d{3}"}`)
	for v, want := range map[string]bool{"abc": true, "123": true, "ab1": false, "": false, "abc!": false} {
		_, err := validateCommand(specs, set(v))
		if (err == nil) != want {
			t.Errorf("%q: err %v, want ok=%v", v, err, want)
		}
	}
	// Invalid or oversized patterns: the command is not offered at all.
	for _, attrs := range []string{
		`{"pattern":"("}`,
		`{"pattern":"` + strings.Repeat("a", TextMaxPatternLen+1) + `"}`,
		`{"pattern":"(a)(b)(c)(d)(e)(f)(g)(h)(i)(j)(k)"}`,
		`{"pattern":"(a*)*b{1001}"}`,
	} {
		if len(textSpecs(attrs)) != 0 {
			t.Errorf("offered with %s", attrs)
		}
	}
	if len(textSpecs(`{"pattern":"^[a-z]+$"}`)) != 1 {
		t.Error("valid pattern not offered")
	}
}

func TestAnnounceDisplayAndDesired(t *testing.T) {
	if !DisplayCompatible("announce", CapText) || !DisplayCompatible("text", CapText) || DisplayCompatible("announce", CapSelect) {
		t.Error("announce/text display compatibility")
	}
	if !DisplayCompatible("presence", CapBinarySensor) || DisplayCompatible("presence", CapSwitch) {
		t.Error("presence display compatibility")
	}
	if !KnownCapType(CapText) {
		t.Error("text unknown")
	}
	spoken := Capability{Type: CapText, Attributes: json.RawMessage(`{"mode":"announce"}`)}
	if !IsAnnounce(spoken) || !IsAnnounce(Capability{Type: CapText, DisplayOverride: "announce"}) ||
		!IsAnnounce(Capability{Type: CapText, Attributes: json.RawMessage(`{"display_hint":"announce"}`)}) ||
		IsAnnounce(Capability{Type: CapText}) || IsAnnounce(Capability{Type: CapSelect, Attributes: spoken.Attributes}) {
		t.Error("IsAnnounce")
	}
	cmd := Command{Name: "set_value", Args: map[string]any{"value": "hi"}}
	if desiredFor(execTarget{cap: spoken}, cmd) != nil {
		t.Error("announce sets a desired state")
	}
	if d := desiredFor(execTarget{cap: Capability{Type: CapText}}, cmd); d == nil || !strings.Contains(string(d), `"value":"hi"`) {
		t.Errorf("text desired: %s", d)
	}
}
