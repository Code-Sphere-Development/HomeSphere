package main

import (
	"regexp"
	"strconv"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginsdk"
)

// serviceCall is an HA call_service request (without id and type).
type serviceCall struct {
	Domain      string         `json:"domain"`
	Service     string         `json:"service"`
	ServiceData map[string]any `json:"service_data,omitempty"`
	Target      map[string]any `json:"target"`
}

// message returns the call as a WebSocket command.
func (c serviceCall) message() map[string]any {
	m := map[string]any{"type": "call_service", "domain": c.Domain, "service": c.Service, "target": c.Target}
	if len(c.ServiceData) > 0 {
		m["service_data"] = c.ServiceData
	}
	return m
}

// serviceFunc builds the service and its data from a command's arguments.
type serviceFunc func(args map[string]any) (string, map[string]any, error)

// fixed is a service without data.
func fixed(service string) serviceFunc {
	return func(map[string]any) (string, map[string]any, error) { return service, nil, nil }
}

// numArg passes the number argument arg as field, divided by div.
func numArg(service, arg, field string, div float64) serviceFunc {
	return func(args map[string]any) (string, map[string]any, error) {
		v, ok := number(args[arg])
		if !ok {
			return "", nil, pluginsdk.Errorf("invalid_args", "argument %q must be a number", arg)
		}
		return service, map[string]any{field: v / div}, nil
	}
}

// strArg passes the string argument arg as field.
func strArg(service, arg, field string) serviceFunc {
	return func(args map[string]any) (string, map[string]any, error) {
		v, ok := args[arg].(string)
		if !ok || v == "" {
			return "", nil, pluginsdk.Errorf("invalid_args", "argument %q must be a non-empty string", arg)
		}
		return service, map[string]any{field: v}, nil
	}
}

var hexColor = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

func setColor(args map[string]any) (string, map[string]any, error) {
	v, _ := args["rgb"].(string)
	if !hexColor.MatchString(v) {
		return "", nil, pluginsdk.Errorf("invalid_args", `argument "rgb" must be "#rrggbb"`)
	}
	var rgb [3]int
	for i := range rgb {
		n, _ := strconv.ParseUint(v[1+2*i:3+2*i], 16, 8)
		rgb[i] = int(n)
	}
	return "turn_on", map[string]any{"rgb_color": rgb[:]}, nil
}

var onOffToggle = map[string]serviceFunc{"turn_on": fixed("turn_on"), "turn_off": fixed("turn_off"), "toggle": fixed("toggle")}

// serviceTable maps per HA domain each command of the domain's capability
// type (devices.Commands) to a service of that domain. A test checks that
// every command of every mapped type is covered.
var serviceTable = map[string]map[string]serviceFunc{
	"light": {
		"turn_on": fixed("turn_on"), "turn_off": fixed("turn_off"), "toggle": fixed("toggle"),
		"set_brightness": numArg("turn_on", "value", "brightness_pct", 1),
		"set_color_temp": numArg("turn_on", "kelvin", "color_temp_kelvin", 1),
		"set_color":      setColor,
	},
	"switch":        onOffToggle,
	"input_boolean": onOffToggle,
	"lock":          {"lock": fixed("lock"), "unlock": fixed("unlock")},
	"cover": {
		"open": fixed("open_cover"), "close": fixed("close_cover"), "stop": fixed("stop_cover"),
		"set_position": numArg("set_cover_position", "value", "position", 1),
	},
	"climate": {
		"set_mode":               strArg("set_hvac_mode", "mode", "hvac_mode"),
		"set_target_temperature": numArg("set_temperature", "value", "temperature", 1),
	},
	"fan": {
		"turn_on": fixed("turn_on"), "turn_off": fixed("turn_off"),
		"set_percentage": numArg("set_percentage", "value", "percentage", 1),
	},
	"vacuum": {
		"start": fixed("start"), "stop": fixed("stop"), "pause": fixed("pause"), "return_home": fixed("return_to_base"),
	},
	"alarm_control_panel": {
		"arm_home": fixed("alarm_arm_home"), "arm_away": fixed("alarm_arm_away"),
		"arm_night": fixed("alarm_arm_night"), "disarm": fixed("alarm_disarm"),
	},
	"number":       {"set_value": numArg("set_value", "value", "value", 1)},
	"input_number": {"set_value": numArg("set_value", "value", "value", 1)},
	"select":       {"select_option": strArg("select_option", "option", "option")},
	"input_select": {"select_option": strArg("select_option", "option", "option")},
	"media_player": {
		"turn_on": fixed("turn_on"), "turn_off": fixed("turn_off"), "play": fixed("media_play"),
		"pause": fixed("media_pause"), "next": fixed("media_next_track"), "previous": fixed("media_previous_track"),
		"set_volume": numArg("volume_set", "value", "volume_level", 100),
	},
	"button": {"press": fixed("press")},
	"scene":  {"press": fixed("turn_on")},
	"script": {"press": fixed("turn_on")},
}

// buildServiceCall maps a command for the entity to an HA service call.
// Commands the entity's domain has no service for fail with "unsupported",
// bad arguments with "invalid_args".
func buildServiceCall(entityID, command string, args map[string]any) (serviceCall, error) {
	domain := domainOf(entityID)
	f, ok := serviceTable[domain][command]
	if !ok {
		return serviceCall{}, pluginsdk.Errorf("unsupported", "command %s is not supported for %s", command, entityID)
	}
	service, data, err := f(args)
	if err != nil {
		return serviceCall{}, err
	}
	return serviceCall{Domain: domain, Service: service, ServiceData: data,
		Target: map[string]any{"entity_id": entityID}}, nil
}
