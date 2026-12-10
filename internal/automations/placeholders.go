package automations

import (
	"context"
	"encoding/json"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"smarthome/internal/devices"
)

// Placeholders in the title and body of a notify action. They are a closed
// set, written {name}; nothing else in a message is ever interpreted, and an
// unknown {text} stays as it is:
//
//	{device}      name of the device that triggered the run
//	{capability}  name of the capability that triggered it
//	{area}        the device's room
//	{value}       the reported value of the capability with its unit, in the
//	              instance's language ("21,5 °C", "offen")
//	{time}        HH:MM when the trigger occurred, in the instance's time zone
//	{date}        the date of that moment (de: 24.12.2026, en: 2026-12-24)
//	{trigger_id}  the id of the trigger (empty without one)
//	{state:<id>}  the main value of any other capability (by its ID)
//
// A value is substituted once and never read as a placeholder itself, so a
// device name or a reported text cannot inject another placeholder. A
// placeholder that shows something about a capability makes the message refer
// to it: the notification service delivers only to recipients who may see
// every capability it refers to. {state:<id>} reads as the rule's owner and
// shows "?" for a capability the owner may not see (without naming it as a
// reference); an unavailable or unreadable value is "?" as well.
var placeholderRe = regexp.MustCompile(`\{(device|capability|area|value|time|date|trigger_id|state:[A-Za-z0-9_-]{1,64})\}`)

// statePlaceholderRe finds the capability IDs of {state:<id>} placeholders.
var statePlaceholderRe = regexp.MustCompile(`\{state:([A-Za-z0-9_-]{1,64})\}`)

// maxPlaceholderRunes bounds what one placeholder inserts.
const maxPlaceholderRunes = 200

// devicePlaceholder in a message's title or body stands for the name of the
// device that triggered the run.
const devicePlaceholder = "{device}"

// locale is the language of the instance ("de" or "en"), used for the values
// that placeholders insert.
func (e *Engine) locale(ctx context.Context) string {
	if e.deps.Locale != nil {
		if l := e.deps.Locale(ctx); l == "en" {
			return l
		}
	}
	return "de"
}

// triggerDeviceName is the name of the device of the capability that
// triggered the run; "" without a triggering capability. Only a capability
// can restrict who gets the message (see expandPlaceholders), so a trigger
// naming just a device gives no name.
func (r *runner) triggerDeviceName(ctx context.Context) string {
	d, ok := r.triggerDevice(ctx)
	if !ok {
		return ""
	}
	return d.Name
}

// triggerDevice is the device of the capability that triggered the run.
func (r *runner) triggerDevice(ctx context.Context) (devices.DeviceDetail, bool) {
	if r.trig.CapabilityID == "" {
		return devices.DeviceDetail{}, false
	}
	c, err := r.e.deps.Devices.GetCapability(ctx, r.trig.CapabilityID)
	if err != nil || c.DeviceID == "" {
		return devices.DeviceDetail{}, false
	}
	d, err := r.e.deps.Devices.GetDevice(ctx, c.DeviceID)
	if err != nil {
		return devices.DeviceDetail{}, false
	}
	return d, true
}

// expandPlaceholders fills the placeholders in title and body; one it cannot
// fill becomes "?" (the message stays readable).
func (r *runner) expandPlaceholders(ctx context.Context, msg *Notification) {
	r.expandPlaceholdersWith(ctx, msg, nil)
}

// expandPlaceholdersWith is expandPlaceholders with escape (if not nil)
// applied to every inserted value, for a text that has a syntax of its own
// (a JSON payload).
func (r *runner) expandPlaceholdersWith(ctx context.Context, msg *Notification, escape func(string) string) {
	if !placeholderRe.MatchString(msg.Title) && !placeholderRe.MatchString(msg.Body) {
		return
	}
	x := &expander{r: r, ctx: ctx, msg: msg, done: map[string]string{}, escape: escape}
	msg.Title = placeholderRe.ReplaceAllStringFunc(msg.Title, x.expand)
	msg.Body = placeholderRe.ReplaceAllStringFunc(msg.Body, x.expand)
}

// expander fills the placeholders of one message; it evaluates each once.
type expander struct {
	r    *runner
	ctx  context.Context
	msg  *Notification
	done map[string]string
	// escape, if set, is applied to every value (see expandPlaceholdersWith).
	escape func(string) string
}

// refer makes the message refer to a capability (see placeholderRe).
func (x *expander) refer(capID string) {
	if !slices.Contains(x.msg.CapabilityIDs, capID) {
		x.msg.CapabilityIDs = append(slices.Clone(x.msg.CapabilityIDs), capID)
	}
}

func (x *expander) expand(token string) string {
	if s, ok := x.done[token]; ok {
		return s
	}
	s := x.value(token[1 : len(token)-1])
	if s == "" && token != "{trigger_id}" {
		s = "?"
	}
	s = clean(s)
	if x.escape != nil {
		s = x.escape(s)
	}
	x.done[token] = s
	return s
}

// clean makes a value fit into a message: no control characters (a device
// can report any text), at most maxPlaceholderRunes.
func clean(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
	if utf8.RuneCountInString(s) > maxPlaceholderRunes {
		s = string([]rune(s)[:maxPlaceholderRunes])
	}
	return s
}

func (x *expander) value(name string) string {
	r, e := x.r, x.r.e
	trigCap := r.trig.CapabilityID
	switch {
	case name == "device":
		d, ok := r.triggerDevice(x.ctx)
		if !ok || d.Name == "" {
			return ""
		}
		x.refer(trigCap)
		return d.Name
	case name == "capability":
		c, err := e.deps.Devices.GetCapability(x.ctx, trigCap)
		if trigCap == "" || err != nil {
			return ""
		}
		x.refer(trigCap)
		if c.Name != "" {
			return c.Name
		}
		return c.Key
	case name == "area":
		d, ok := r.triggerDevice(x.ctx)
		if !ok || d.AreaID == "" {
			return ""
		}
		lister, ok := e.deps.Devices.(interface {
			ListAreas(context.Context) ([]devices.Area, error)
		})
		if !ok {
			return ""
		}
		areas, err := lister.ListAreas(x.ctx)
		if err != nil {
			return ""
		}
		for _, a := range areas {
			if a.ID == d.AreaID {
				x.refer(trigCap)
				return a.Name
			}
		}
		return ""
	case name == "value":
		return x.triggerValue()
	case name == "time", name == "date":
		at := r.trig.At
		if at.IsZero() {
			at = e.deps.Clock.Now()
		}
		at = at.In(e.geo().Loc)
		if name == "time" {
			return at.Format("15:04")
		}
		if e.locale(x.ctx) == "en" {
			return at.Format("2006-01-02")
		}
		return at.Format("02.01.2006")
	case name == "trigger_id":
		return r.trig.ID
	case strings.HasPrefix(name, "state:"):
		capID := strings.TrimPrefix(name, "state:")
		// As the rule's owner: what the owner may not see stays hidden.
		st, _, ok := r.readState(x.ctx, capID)
		if !ok {
			return ""
		}
		v, ok := capValue(st, "")
		if !ok {
			return ""
		}
		s := e.formatValue(x.ctx, capID, v)
		if s != "" {
			x.refer(capID)
		}
		return s
	}
	return ""
}

// triggerValue is {value}: for a state trigger the value reached, else the
// current value of the triggering capability (a battery sensor's level for
// a battery_low problem), for an event its name.
func (x *expander) triggerValue() string {
	r, e := x.r, x.r.e
	capID := r.trig.CapabilityID
	if capID == "" {
		return ""
	}
	var v any
	switch {
	case r.trig.Type == "state" && r.trig.To != nil:
		v = r.trig.To
	case (r.trig.Type == "event" || r.trig.Type == "timer_finished") && r.trig.Event != "":
		x.refer(capID)
		return r.trig.Event
	default:
		// The run needed the owner's view right on the trigger (see
		// execute), so the state may be read here.
		st, err := e.deps.Devices.State(x.ctx, capID)
		if err != nil {
			return ""
		}
		cv, ok := capValue(st, "")
		if !ok {
			return ""
		}
		v = cv
	}
	s := e.formatValue(x.ctx, capID, v)
	if s != "" {
		x.refer(capID)
	}
	return s
}

// valueWords are the words of a binary or on/off value per display type, in
// the instance's languages (the wording of the user interface).
var valueWords = map[string]map[string][2]string{
	"de": {
		"water": {"nass", "trocken"}, "smoke": {"Rauch", "kein Rauch"}, "co": {"CO", "kein CO"},
		"door": {"offen", "geschlossen"}, "window": {"offen", "geschlossen"}, "motion": {"Bewegung", "keine Bewegung"},
		"connectivity": {"verbunden", "getrennt"}, "presence": {"anwesend", "abwesend"},
	},
	"en": {
		"water": {"wet", "dry"}, "smoke": {"smoke", "no smoke"}, "co": {"CO", "no CO"},
		"door": {"open", "closed"}, "window": {"open", "closed"}, "motion": {"motion", "no motion"},
		"connectivity": {"connected", "disconnected"}, "presence": {"home", "away"},
	},
}

// stateWords are the plain words of states per language.
var stateWords = map[string]map[string]string{
	"de": {"on": "an", "off": "aus", "locked": "verriegelt", "unlocked": "entriegelt", "playing": "spielt", "paused": "pausiert",
		"present": "anwesend", "absent": "abwesend", "open": "offen", "closed": "geschlossen"},
	"en": {"on": "on", "off": "off", "locked": "locked", "unlocked": "unlocked", "playing": "playing", "paused": "paused",
		"present": "present", "absent": "absent", "open": "open", "closed": "closed"},
}

// formatValue writes a capability's value as people read it: numbers with
// the locale's decimal separator and the unit, on/off in the words of the
// device kind (open/closed for a door), labelled values by their label.
// "" if it cannot be told.
func (e *Engine) formatValue(ctx context.Context, capID string, v any) string {
	c, err := e.deps.Devices.GetCapability(ctx, capID)
	if err != nil {
		return ""
	}
	loc := e.locale(ctx)
	var attrs struct {
		Unit        string            `json:"unit"`
		ValueLabels map[string]string `json:"value_labels"`
	}
	if len(c.Attributes) > 0 {
		_ = json.Unmarshal(c.Attributes, &attrs)
	}
	category := ""
	if d, err := e.deps.Devices.GetDevice(ctx, c.DeviceID); err == nil {
		category = d.Category
	}
	display := string(devices.EffectiveDisplayType(c, category))
	word := ""
	switch x := v.(type) {
	case bool:
		word = onWord(x, "on", "off")
	case string:
		word = x
	}
	if word != "" {
		if l := attrs.ValueLabels[word]; l != "" {
			return l
		}
		if pair, ok := valueWords[loc][display]; ok && (word == "on" || word == "off") {
			if word == "on" {
				return pair[0]
			}
			return pair[1]
		}
		if w, ok := stateWords[loc][word]; ok {
			return w
		}
		return word
	}
	f, ok := number(v)
	if !ok {
		return ""
	}
	return withUnit(formatNumber(f, loc), attrs.Unit)
}

// formatNumber writes f with at most two decimals and the locale's decimal
// separator.
func formatNumber(f float64, loc string) string {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return ""
	}
	r := math.Round(f*100) / 100
	if r == 0 {
		r = 0 // not "-0"
	}
	s := strconv.FormatFloat(r, 'f', -1, 64)
	if loc == "de" {
		s = strings.Replace(s, ".", ",", 1)
	}
	return s
}

func withUnit(s, unit string) string {
	if s == "" || unit == "" {
		return s
	}
	return s + " " + unit
}
