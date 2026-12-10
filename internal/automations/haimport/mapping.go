package haimport

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// Gap codes. The user interface shows a text per code (de/en) and the
// Detail of the gap.
const (
	CodeInvalidConfig     = "invalid_config"      // not a JSON object / blueprint
	CodeTooLarge          = "too_large"           // configuration above MaxConfigBytes
	CodeTooDeep           = "too_deep"            // nesting above the limits
	CodeTooMany           = "too_many"            // more nodes than the platform allows
	CodeUnsupportedTrig   = "unsupported_trigger" // trigger type without equivalent
	CodeUnsupportedCond   = "unsupported_condition"
	CodeUnsupportedAction = "unsupported_action"
	CodeUnsupportedOption = "unsupported_option" // an option of a supported node
	CodeUnsupportedSvc    = "unsupported_service"
	CodeTemplate          = "template"       // templates are never evaluated
	CodeUnknownEntity     = "unknown_entity" // no platform capability for the HA entity
	CodeSecurity          = "security_relevant"
	CodePIN               = "pin_protected"
	CodeBadValue          = "invalid_value"
	CodeIgnoredData       = "ignored_data" // service data without equivalent
	CodeTargetScope       = "target_scope" // area/device/label targets
	CodeNoTrigger         = "no_trigger"
	CodeNoActions         = "no_actions"
	CodeValidation        = "validation" // the platform's validation refused the result
	CodeDisabledNode      = "disabled_node"
	CodeHAStart           = "ha_start"
	CodeNotifyTarget      = "notify_target"
	CodeEventName         = "event_name" // event name taken from an HA device trigger
	CodeApproximation     = "approximation"
	CodeCutAfterGap       = "cut_after_gap"        // node cut because an earlier one it depends on was lost
	CodeIncompleteCond    = "incomplete_condition" // a guard could not be translated completely
	CodeTooManyEntities   = "too_many_entities"
	CodeTooManyGaps       = "too_many_gaps"
	CodeSelfReference     = "self_reference"     // the automation switches itself (a rule never does)
	CodeUnknownTriggerID  = "unknown_trigger_id" // condition: trigger names an id no translated trigger has
)

// Severities of a gap. The invariant of the import: it may only omit
// behaviour, never loosen it. "omit": something was left out (the rule is
// "partial"). "loosened": the result would run in more cases or earlier than
// the HA automation; such a translation is refused (untranslatable). "note":
// something the administrator should know.
const (
	SeverityOmit     = "omit"     // a node or part was left out; behaviour is lost, never added
	SeverityLoosened = "loosened" // the rule would be looser than in HA: not importable
	SeverityNote     = "note"
)

// Translation limits (the HA configuration is untrusted input).
const (
	MaxConfigBytes = 256 << 10
	MaxConfigDepth = 40 // JSON nesting
	maxVisits      = 2000
	maxSeconds     = 7 * 24 * 3600
	maxTextRunes   = 1000
	maxEntities    = 50  // entities per field
	maxGaps        = 200 // gaps per automation
	maxTitleRunes  = 100
)

// serviceCmd is one platform command a HA service call turns into.
type serviceCmd struct {
	name string
	args map[string]any
}

// serviceHandler turns the data of a HA service call into commands. It
// marks the data keys it used in used; a value it cannot take (a template,
// a wrong type, out of range) is reported with an error and the call is
// left out.
type serviceHandler func(data map[string]any, used map[string]bool) ([]serviceCmd, error)

func fixedCmd(name string) serviceHandler {
	return func(map[string]any, map[string]bool) ([]serviceCmd, error) {
		return []serviceCmd{{name: name}}, nil
	}
}

// numData returns the number in data[key] (numbers and numeric strings).
func numData(data map[string]any, key string, used map[string]bool) (float64, bool, error) {
	v, ok := data[key]
	if !ok {
		return 0, false, nil
	}
	used[key] = true
	if s, isStr := v.(string); isStr && isTemplate(s) {
		return 0, true, errTemplate{key}
	}
	f, ok := toFloat(v)
	if !ok || math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, true, fmt.Errorf("%s: not a number", key)
	}
	return f, true, nil
}

func strData(data map[string]any, key string, used map[string]bool) (string, bool, error) {
	v, ok := data[key]
	if !ok {
		return "", false, nil
	}
	used[key] = true
	s, isStr := v.(string)
	if !isStr || s == "" {
		return "", true, fmt.Errorf("%s: not a text", key)
	}
	if isTemplate(s) {
		return "", true, errTemplate{key}
	}
	return s, true, nil
}

// errTemplate marks a value that is a template.
type errTemplate struct{ key string }

func (e errTemplate) Error() string { return e.key + ": template" }

func toFloat(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		return f, err == nil
	}
	return 0, false
}

// numberCmd is a command with one number argument from data[key].
func numberCmd(cmd, key, arg string, mul, lo, hi float64) serviceHandler {
	return func(data map[string]any, used map[string]bool) ([]serviceCmd, error) {
		f, ok, err := numData(data, key, used)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, fmt.Errorf("%s: missing", key)
		}
		f *= mul
		if f < lo || f > hi {
			return nil, fmt.Errorf("%s: out of range", key)
		}
		return []serviceCmd{{name: cmd, args: map[string]any{arg: round(f)}}}, nil
	}
}

func round(f float64) float64 { return math.Round(f*100) / 100 }

// textCmd is a command with one text argument from data[key].
func textCmd(cmd, key, arg string) serviceHandler {
	return func(data map[string]any, used map[string]bool) ([]serviceCmd, error) {
		s, ok, err := strData(data, key, used)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, fmt.Errorf("%s: missing", key)
		}
		return []serviceCmd{{name: cmd, args: map[string]any{arg: s}}}, nil
	}
}

// lightOn turns data like brightness_pct into set_* commands; without any
// it is turn_on.
func lightOn(data map[string]any, used map[string]bool) ([]serviceCmd, error) {
	var out []serviceCmd
	if k, ok, err := numData(data, "color_temp_kelvin", used); err != nil {
		return nil, err
	} else if ok {
		if k < 1500 || k > 9000 {
			return nil, fmt.Errorf("color_temp_kelvin: out of range")
		}
		out = append(out, serviceCmd{name: "set_color_temp", args: map[string]any{"kelvin": round(k)}})
	}
	if rgb, ok := data["rgb_color"]; ok {
		used["rgb_color"] = true
		hex, valid := rgbHex(rgb)
		if !valid {
			return nil, fmt.Errorf("rgb_color: not [r, g, b]")
		}
		out = append(out, serviceCmd{name: "set_color", args: map[string]any{"rgb": hex}})
	}
	step, okStep, err := brightnessStep(data, used)
	if err != nil {
		return nil, err
	}
	pct, okPct, err := numData(data, "brightness_pct", used)
	if err != nil {
		return nil, err
	}
	if !okPct {
		b, okB, err := numData(data, "brightness", used)
		if err != nil {
			return nil, err
		}
		if okB {
			pct, okPct = b*100/255, true
		}
	}
	if okPct {
		if pct < 0 || pct > 100 {
			return nil, fmt.Errorf("brightness: out of range")
		}
		out = append(out, serviceCmd{name: "set_brightness", args: map[string]any{"value": math.Round(pct)}})
	}
	if okStep {
		if okPct {
			return nil, fmt.Errorf("brightness_step with brightness: not both")
		}
		out = append(out, serviceCmd{name: "brightness_step", args: map[string]any{"value": step}})
	}
	if len(out) == 0 {
		out = []serviceCmd{{name: "turn_on"}}
	}
	return out, nil
}

// brightnessStep reads brightness_step_pct (percent points) or brightness_step
// (0 to 255 steps, scaled to percent) as whole percent points, -100 to 100.
func brightnessStep(data map[string]any, used map[string]bool) (step float64, ok bool, err error) {
	pct, okPct, err := numData(data, "brightness_step_pct", used)
	if err != nil {
		return 0, false, err
	}
	raw, okRaw, err := numData(data, "brightness_step", used)
	if err != nil {
		return 0, false, err
	}
	switch {
	case okPct && okRaw:
		return 0, false, fmt.Errorf("brightness_step_pct and brightness_step: not both")
	case okRaw:
		pct, okPct = raw*100/255, true
	case !okPct:
		return 0, false, nil
	}
	step = math.Round(pct)
	if step == 0 || step < -100 || step > 100 {
		return 0, false, fmt.Errorf("brightness_step: out of range or no change")
	}
	return step, true, nil
}

func rgbHex(v any) (string, bool) {
	list, ok := v.([]any)
	if !ok || len(list) != 3 {
		return "", false
	}
	var sb strings.Builder
	sb.WriteByte('#')
	for _, e := range list {
		f, ok := e.(float64)
		if !ok || f < 0 || f > 255 {
			return "", false
		}
		fmt.Fprintf(&sb, "%02x", int(math.Round(f)))
	}
	return sb.String(), true
}

// climateTemperature is set_temperature: only the target temperature is
// taken; an hvac_mode in the same call becomes a second command.
func climateTemperature(data map[string]any, used map[string]bool) ([]serviceCmd, error) {
	var out []serviceCmd
	if m, ok, err := strData(data, "hvac_mode", used); err != nil {
		return nil, err
	} else if ok {
		out = append(out, serviceCmd{name: "set_mode", args: map[string]any{"mode": m}})
	}
	t, ok, err := numData(data, "temperature", used)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, fmt.Errorf("temperature: missing (target_temp_high/low are not supported)")
	}
	return append(out, serviceCmd{name: "set_target_temperature", args: map[string]any{"value": round(t)}}), nil
}

// onOffToggle are the services of switch-like domains.
var onOffToggle = map[string]serviceHandler{
	"turn_on": fixedCmd("turn_on"), "turn_off": fixedCmd("turn_off"), "toggle": fixedCmd("toggle"),
}

// services maps per HA domain each HA service the migration understands to
// the platform command(s) (the inverse of the HA bridge's service table).
var services = map[string]map[string]serviceHandler{
	"light":         {"turn_on": lightOn, "turn_off": fixedCmd("turn_off"), "toggle": fixedCmd("toggle")},
	"switch":        onOffToggle,
	"input_boolean": onOffToggle,
	"lock":          {"lock": fixedCmd("lock"), "unlock": fixedCmd("unlock")},
	"cover": {
		"open_cover": fixedCmd("open"), "close_cover": fixedCmd("close"), "stop_cover": fixedCmd("stop"),
		"set_cover_position": numberCmd("set_position", "position", "value", 1, 0, 100),
	},
	"climate": {
		"set_hvac_mode":   textCmd("set_mode", "hvac_mode", "mode"),
		"set_temperature": climateTemperature,
	},
	"fan": {
		"turn_on": fixedCmd("turn_on"), "turn_off": fixedCmd("turn_off"),
		"set_percentage": numberCmd("set_percentage", "percentage", "value", 1, 0, 100),
	},
	"vacuum": {
		"start": fixedCmd("start"), "stop": fixedCmd("stop"), "pause": fixedCmd("pause"),
		"return_to_base": fixedCmd("return_home"),
	},
	"alarm_control_panel": {
		"alarm_arm_home": fixedCmd("arm_home"), "alarm_arm_away": fixedCmd("arm_away"),
		"alarm_arm_night": fixedCmd("arm_night"), "alarm_disarm": fixedCmd("disarm"),
	},
	"number":       {"set_value": numberCmd("set_value", "value", "value", 1, -1e12, 1e12)},
	"input_number": {"set_value": numberCmd("set_value", "value", "value", 1, -1e12, 1e12)},
	"select":       {"select_option": textCmd("select_option", "option", "option")},
	"input_select": {"select_option": textCmd("select_option", "option", "option")},
	"media_player": {
		"turn_on": fixedCmd("turn_on"), "turn_off": fixedCmd("turn_off"), "media_play": fixedCmd("play"),
		"media_pause": fixedCmd("pause"), "media_next_track": fixedCmd("next"), "media_previous_track": fixedCmd("previous"),
		"volume_set": numberCmd("set_volume", "volume_level", "value", 100, 0, 100),
	},
	"button": {"press": fixedCmd("press")},
	"scene":  {"turn_on": fixedCmd("press")},
	"script": {"turn_on": fixedCmd("press")},
}

// securityDomains are always security relevant (devices.DefaultSecurityRelevant):
// imported rules never command them; the administrator adds such a command
// by hand and allows it for the rule.
var securityDomains = map[string]bool{"lock": true, "alarm_control_panel": true, "camera": true}

// harmlessData are service data keys that may be dropped without changing
// what the command does (reported as a note).
var harmlessData = map[string]bool{"transition": true}

// weekdayNames are HA's weekday keys, equal to the platform's.
var weekdayNames = map[string]bool{"mon": true, "tue": true, "wed": true, "thu": true, "fri": true, "sat": true, "sun": true}

// isTemplate reports whether s contains Jinja template syntax. Templates are
// never evaluated, only recognized.
func isTemplate(s string) bool {
	return strings.Contains(s, "{{") || strings.Contains(s, "{%") || strings.Contains(s, "{#")
}

// Key whitelists: the keys of each node type the translator handles (plus
// harmless metadata). An unknown key is an option the translation would
// silently ignore, which could loosen the rule: in a condition it makes the
// condition incomplete, in a trigger it omits the trigger, in an action it
// omits the action and cuts the rest of the sequence.
var metaKeys = []string{"alias", "id", "enabled", "description"}

func keySet(groups ...[]string) map[string]bool {
	out := map[string]bool{}
	for _, g := range groups {
		for _, k := range g {
			out[k] = true
		}
	}
	return out
}

var meta = metaKeys

var triggerKeys = map[string]map[string]bool{
	"state":         keySet(meta, []string{"trigger", "platform", "entity_id", "to", "from", "for", "attribute", "not_to", "not_from", "match_all_attributes"}),
	"numeric_state": keySet(meta, []string{"trigger", "platform", "entity_id", "above", "below", "for", "attribute", "value_template"}),
	"time":          keySet(meta, []string{"trigger", "platform", "at"}),
	"time_pattern":  keySet(meta, []string{"trigger", "platform", "hours", "minutes", "seconds"}),
	"sun":           keySet(meta, []string{"trigger", "platform", "event", "offset"}),
	"homeassistant": keySet(meta, []string{"trigger", "platform", "event"}),
	"device":        keySet(meta, []string{"trigger", "platform", "domain", "device_id", "type", "subtype", "entity_id", "for", "metadata", "discovery_id"}),
}

var conditionKeys = map[string]map[string]bool{
	"state":         keySet(meta, []string{"condition", "entity_id", "state", "attribute", "for", "match"}),
	"numeric_state": keySet(meta, []string{"condition", "entity_id", "above", "below", "attribute", "value_template"}),
	"time":          keySet(meta, []string{"condition", "after", "before", "weekday"}),
	"sun":           keySet(meta, []string{"condition", "after", "before", "after_offset", "before_offset"}),
	"device":        keySet(meta, []string{"condition", "domain", "device_id", "type", "entity_id", "metadata", "discovery_id"}),
	"trigger":       keySet(meta, []string{"condition", "id"}),
	"and":           keySet(meta, []string{"condition", "conditions"}),
	"or":            keySet(meta, []string{"condition", "conditions"}),
	"not":           keySet(meta, []string{"condition", "conditions"}),
}

// actionKeys by the key that names the action; continue_on_error may stay
// ignored (the engine is stricter: a failed command ends the run).
var actionKeys = map[string]map[string]bool{
	"service": keySet(meta, []string{"action", "service", "target", "entity_id", "data", "service_data", "data_template", "metadata", "continue_on_error"}),
	"scene":   keySet(meta, []string{"scene", "continue_on_error"}),
	"delay":   keySet(meta, []string{"delay", "continue_on_error"}),
	"wait":    keySet(meta, []string{"wait_for_trigger", "timeout", "continue_on_timeout", "continue_on_error"}),
	"choose":  keySet(meta, []string{"choose", "default", "continue_on_error"}),
	"if":      keySet(meta, []string{"if", "then", "else", "continue_on_error"}),
	"stop":    keySet(meta, []string{"stop", "error"}),
	"seq":     keySet(meta, []string{"sequence", "continue_on_error"}),
}

// optionKeys are the keys of one choose option.
var optionKeys = keySet(meta, []string{"conditions", "sequence"})
