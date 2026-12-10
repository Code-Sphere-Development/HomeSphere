package automations

import (
	"context"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"smarthome/internal/devices"
	"smarthome/internal/policy"
)

// addThermometer adds a device in the room "Küche" with a temperature
// sensor (unit °C) and a text sensor, both reporting; it returns their IDs.
func addThermometer(t *testing.T, f *engineFixture) (temp, text string) {
	t.Helper()
	ctx := context.Background()
	err := f.reg.UpsertFromPlugin(ctx, "sim", devices.PluginDevice{ExternalID: "th", Name: "Thermometer", SuggestedArea: "Küche",
		Capabilities: []devices.PluginCapability{
			{ExternalID: "temp", Key: "temp", Name: "Temperatur", Type: devices.CapSensor, Attributes: map[string]any{"unit": "°C"}},
			{ExternalID: "text", Key: "text", Name: "Text", Type: devices.CapSensor},
		}})
	if err != nil {
		t.Fatal(err)
	}
	for _, ext := range []string{"temp", "text"} {
		id, err := f.reg.CapabilityBySource(ctx, "sim", ext)
		if err != nil {
			t.Fatal(err)
		}
		f.caps[ext] = id
	}
	f.report(t, "temp", `{"value":18}`)
	f.report(t, "text", `{"value":"{device} {area} {state:x}"}`)
	return f.caps["temp"], f.caps["text"]
}

func engineIn(f *engineFixture, locale string) *Engine {
	return NewEngine(EngineDeps{Store: f.svc, Devices: f.reg, Bus: f.bus, Helpers: f.help, Users: policy.NewIdentityLookup(f.ident),
		Clock: f.clock, Location: time.UTC, Locale: func(context.Context) string { return locale }})
}

// A rule's message names the trigger's device, capability, room, value with
// unit, time and date, the trigger id and other capabilities' values; the
// message refers to every capability it shows.
func TestNotifyPlaceholders(t *testing.T) {
	f := newEngineFixture(t)
	temp, _ := addThermometer(t, f)
	f.rule(t, RunQueued, false,
		`{"type":"state","capability_id":"`+temp+`","op":"gt","value":20,"id":"warm"}`, ``,
		`{"type":"notify","title":"{device}: {value}","body":"{capability} in {area} um {time} am {date} ({trigger_id}); Lampe {state:$lamp}, Fenster {state:$sensor}","recipients":{"admins":true}}`)
	f.report(t, "temp", `{"value":21.5}`)
	waitFor(t, "notification", func() bool { return f.notes.count() == 1 })
	got := f.notes.sent[0]
	if got.Title != "Thermometer: 21,5 °C" {
		t.Errorf("title %q", got.Title)
	}
	// The time is that of the state event (the registry's own clock): its shape is checked here, the values below.
	if !regexp.MustCompile(`^Temperatur in Küche um \d\d:\d\d am \d\d\.\d\d\.\d{4} \(warm\); Lampe aus, Fenster an$`).MatchString(got.Body) {
		t.Errorf("body %q", got.Body)
	}
	for _, id := range []string{temp, f.caps["lamp"], f.caps["sensor"]} {
		if !slices.Contains(got.CapabilityIDs, id) {
			t.Errorf("the message does not refer to %s: %v", id, got.CapabilityIDs)
		}
	}
}

func TestPlaceholdersEnglishAndDisplayWords(t *testing.T) {
	f := newEngineFixture(t)
	temp, _ := addThermometer(t, f)
	r := &runner{e: engineIn(f, "en"), actor: f.owner,
		trig: TriggerInfo{Type: "state", CapabilityID: temp, To: 21.456, At: time.Date(2026, 12, 24, 9, 5, 0, 0, time.UTC)}}
	msg := Notification{Title: "{value}", Body: "{date} {time}; {state:" + f.caps["lamp"] + "}; {trigger_id}|"}
	r.expandPlaceholders(context.Background(), &msg)
	if msg.Title != "21.46 °C" || msg.Body != "2026-12-24 09:05; off; |" {
		t.Fatalf("%+v", msg)
	}
	// The time zone of the instance applies.
	loc, _ := time.LoadLocation("Europe/Berlin")
	eng := NewEngine(EngineDeps{Store: f.svc, Devices: f.reg, Bus: f.bus, Helpers: f.help, Users: policy.NewIdentityLookup(f.ident),
		Clock: f.clock, Location: loc})
	r = &runner{e: eng, trig: TriggerInfo{At: time.Date(2026, 12, 24, 23, 30, 0, 0, time.UTC)}}
	msg = Notification{Body: "{time} {date}"}
	r.expandPlaceholders(context.Background(), &msg)
	if msg.Body != "00:30 25.12.2026" {
		t.Fatalf("%q", msg.Body)
	}
}

// A battery problem has no value of its own: {value} is the trigger
// capability's current value, an event's value is its name.
func TestValuePlaceholderOfHealthAndEventTriggers(t *testing.T) {
	f := newEngineFixture(t)
	temp, _ := addThermometer(t, f)
	r := &runner{e: f.eng, actor: f.owner, trig: TriggerInfo{Type: "health", Kind: "battery_low", CapabilityID: temp}}
	msg := Notification{Body: "{value}"}
	r.expandPlaceholders(context.Background(), &msg)
	if msg.Body != "18 °C" {
		t.Fatalf("health: %q", msg.Body)
	}
	r = &runner{e: f.eng, actor: f.owner, trig: TriggerInfo{Type: "event", Event: "double_press", CapabilityID: f.caps["button"]}}
	msg = Notification{Body: "{value}"}
	r.expandPlaceholders(context.Background(), &msg)
	if msg.Body != "double_press" {
		t.Fatalf("event: %q", msg.Body)
	}
	// Without a triggering capability there is nothing to show.
	r = &runner{e: f.eng, actor: f.owner}
	msg = Notification{Body: "{value} {capability} {area} {device}"}
	r.expandPlaceholders(context.Background(), &msg)
	if msg.Body != "? ? ? ?" || len(msg.CapabilityIDs) != 0 {
		t.Fatalf("no trigger: %+v", msg)
	}
}

// What a value or a device name contains is never read as a placeholder
// again, and unknown {words} are left alone.
func TestPlaceholdersDoNotInject(t *testing.T) {
	f := newEngineFixture(t)
	_, text := addThermometer(t, f)
	r := &runner{e: f.eng, actor: f.owner, trig: TriggerInfo{CapabilityID: f.caps["lamp"]}}
	msg := Notification{Title: "{state:" + text + "}", Body: "{foo} {STATE:x} {state:} { device } {{device}}"}
	r.expandPlaceholders(context.Background(), &msg)
	if msg.Title != "{device} {area} {state:x}" {
		t.Fatalf("a reported text was expanded: %q", msg.Title)
	}
	if msg.Body != "{foo} {STATE:x} {state:} { device } {Flur}" {
		t.Fatalf("body %q", msg.Body)
	}
	// Control characters of a reported text and its length are bounded.
	f.report(t, "text", `{"value":"a\nb\u0007c`+strings.Repeat("x", 500)+`"}`)
	msg = Notification{Body: "{state:" + text + "}"}
	r.expandPlaceholders(context.Background(), &msg)
	if strings.ContainsAny(msg.Body, "\n\a") || len([]rune(msg.Body)) != maxPlaceholderRunes || !strings.HasPrefix(msg.Body, "a b c") {
		t.Fatalf("%q", msg.Body)
	}
}

// {state:<id>} reads as the rule's owner: a capability the owner may not
// see is "?", not read and not referred to.
func TestStatePlaceholderRespectsOwnersView(t *testing.T) {
	f := newEngineFixture(t)
	bob := f.user(t, "bob")
	f.grant(t, bob, policy.TargetCapability, f.caps["lamp"], policy.LevelView)
	r := &runner{e: f.eng, actor: bob}
	msg := Notification{Body: "{state:" + f.caps["lamp"] + "} / {state:" + f.caps["fan"] + "}"}
	r.expandPlaceholders(context.Background(), &msg)
	if msg.Body != "aus / ?" {
		t.Fatalf("%q", msg.Body)
	}
	if !slices.Equal(msg.CapabilityIDs, []string{f.caps["lamp"]}) {
		t.Fatalf("refers to %v", msg.CapabilityIDs)
	}
	// An unavailable capability shows "?" too.
	f.reportAvail(t, "lamp", devices.AvailUnavailable, "")
	msg = Notification{Body: "{state:" + f.caps["lamp"] + "}"}
	r.expandPlaceholders(context.Background(), &msg)
	if msg.Body != "?" || len(msg.CapabilityIDs) != 0 {
		t.Fatalf("%+v", msg)
	}
}

func TestValidateStatePlaceholders(t *testing.T) {
	n := func(title, body string) string {
		return `{"type":"notify","title":"` + title + `","body":"` + body + `","recipients":{"admins":true}}`
	}
	if err := Validate(rule(eventDef(okTrigger, ``, n("{device}", "{value} {state:lamp} {state:button} {foo}"))), newRefs()); err != nil {
		t.Fatal(err)
	}
	wantCode(t, Validate(rule(eventDef(okTrigger, ``, n("x", "{state:ghost}"))), newRefs()), CodeUnknownRef)
	wantCode(t, Validate(rule(eventDef(okTrigger, ``, n("{state:ghost}", "x"))), newRefs()), CodeUnknownRef)
}

func TestFormatValue(t *testing.T) {
	f := newEngineFixture(t)
	ctx := context.Background()
	for _, c := range []struct {
		loc  string
		cap  string
		v    any
		want string
	}{
		{"de", "lamp", true, "an"}, {"en", "lamp", "off", "off"}, {"de", "lock", "locked", "verriegelt"},
		{"de", "sensor", "on", "an"}, {"de", "sensor", 3.0, "3"}, {"de", "sensor", map[string]any{"a": 1}, ""},
	} {
		if got := engineIn(f, c.loc).formatValue(ctx, f.caps[c.cap], c.v); got != c.want {
			t.Errorf("%s %s %v = %q, want %q", c.loc, c.cap, c.v, got, c.want)
		}
	}
	for _, c := range []struct {
		f    float64
		loc  string
		want string
	}{{1234.5, "de", "1234,5"}, {1234.5, "en", "1234.5"}, {-0.004, "de", "0"}, {2, "de", "2"}, {21.456, "en", "21.46"}} {
		if got := formatNumber(c.f, c.loc); got != c.want {
			t.Errorf("formatNumber(%v, %s) = %q, want %q", c.f, c.loc, got, c.want)
		}
	}
}
