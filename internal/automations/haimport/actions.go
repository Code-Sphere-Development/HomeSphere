package haimport

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"

	"smarthome/internal/automations"
	"smarthome/internal/mqtt"
)

// ---- actions ---------------------------------------------------------------

// actions translates a sequence. Once a node is lost that others depend on
// (a guard, a delay, a wait, anything holding a stop), the rest of the
// sequence is cut as well: nothing may run earlier or unguarded than in HA.
// The cut also reaches the enclosing sequences.
func (t *translator) actions(list []any, key string, depth int) []automations.Node {
	var out []automations.Node
	for i, raw := range list {
		path := fmt.Sprintf("%s[%d]", key, i)
		if t.cut {
			for j := i; j < len(list); j++ {
				t.gap(fmt.Sprintf("%s[%d]", key, j), CodeCutAfterGap, "")
			}
			break
		}
		t.skipped = false
		res := t.action(raw, path, depth)
		out = append(out, res...)
		if len(res) == 0 && !t.skipped && (isGuardStep(raw) || holdsFlow(raw, true)) {
			t.cut = true
		}
	}
	return out
}

// isGuardStep: an action item that is a condition (it ends the run if false).
func isGuardStep(raw any) bool {
	m := asMap(raw)
	_, isStr := m["condition"].(string)
	return isStr
}

// holdsFlow reports whether a HA node contains something that shapes the
// flow: a stop, a delay, a wait, or a condition step in a nested action list.
// Leaving such a node out must cut the sequence. Searching is bounded by the
// size limit of the configuration.
func holdsFlow(v any, actions bool) bool {
	switch x := v.(type) {
	case []any:
		for _, e := range x {
			if holdsFlow(e, actions) {
				return true
			}
		}
	case map[string]any:
		for _, k := range []string{"stop", "delay", "wait_template", "wait_for_trigger"} {
			if _, ok := x[k]; ok {
				return true
			}
		}
		if _, isStr := x["condition"].(string); isStr && actions {
			return true
		}
		for k, e := range x {
			nested := k == "sequence" || k == "then" || k == "else" || k == "default" || k == "repeat" || k == "parallel" || k == "choose" || k == "if"
			if holdsFlow(e, nested || (actions && k != "conditions")) {
				return true
			}
		}
	}
	return false
}

// has reports which of the keys is present in m.
func has(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if _, ok := m[k]; ok {
			return k
		}
	}
	return ""
}

func (t *translator) action(raw any, path string, depth int) []automations.Node {
	if !t.visit(path) {
		return nil
	}
	if depth > automations.MaxDepth {
		t.gap(path, CodeTooDeep, "")
		return nil
	}
	m := asMap(raw)
	if m == nil {
		t.gap(path, CodeUnsupportedAction, "not an object")
		t.cut = true
		return nil
	}
	on, bad := enabled(m)
	if bad {
		t.badEnabled(m, path)
		t.cut = true
		return nil
	}
	if !on {
		t.note(path, CodeDisabledNode, "action is disabled in HA")
		t.skipped = true
		return nil
	}
	kind := has(m, "action", "service", "delay", "wait_for_trigger", "wait_template", "choose", "if", "condition",
		"stop", "sequence", "scene", "repeat", "parallel", "event", "variables")
	keys := map[string]map[string]bool{"action": actionKeys["service"], "service": actionKeys["service"], "scene": actionKeys["scene"],
		"delay": actionKeys["delay"], "wait_for_trigger": actionKeys["wait"], "choose": actionKeys["choose"], "if": actionKeys["if"],
		"stop": actionKeys["stop"], "sequence": actionKeys["seq"]}[kind]
	if keys != nil && t.unknownKeys(m, keys, path) {
		t.cut = true
		return nil
	}
	switch has(m, "action", "service", "delay", "wait_for_trigger", "wait_template", "choose", "if", "condition",
		"stop", "sequence", "scene", "repeat", "parallel", "event", "variables") {
	case "action", "service":
		svc := str(m, "action")
		if svc == "" {
			svc = str(m, "service")
		}
		return t.serviceCall(m, svc, path, depth)
	case "scene":
		return t.serviceCall(map[string]any{"target": map[string]any{"entity_id": m["scene"]}}, "scene.turn_on", path, depth)
	case "delay":
		s, ok := t.seconds(m["delay"], path+".delay", "delay")
		if ok && s == 0 {
			t.skipped = true
		}
		if !ok || s == 0 {
			return nil
		}
		return t.one(path, automations.Node{Type: "delay", Seconds: s})
	case "wait_for_trigger":
		return t.waitForTrigger(m, path, depth)
	case "wait_template":
		t.gap(path, CodeTemplate, "wait_template")
		return nil
	case "choose":
		return t.choose(m, path, depth)
	case "if":
		return t.ifAction(m, path, depth)
	case "condition":
		return t.conditionStep(m, path, depth)
	case "stop":
		return t.one(path, automations.Node{Type: "stop"})
	case "sequence":
		return t.actions(asList(m["sequence"]), path+".sequence", depth)
	case "":
		t.gap(path, CodeUnsupportedAction, "unknown action")
		t.cut = true
	default:
		t.gap(path, CodeUnsupportedAction, has(m, "repeat", "parallel", "event", "variables"))
	}
	return nil
}

// targetEntities collects the entity IDs a service call targets (target,
// entity_id, data.entity_id); area, device and label targets are reported.
func (t *translator) targetEntities(m map[string]any, data map[string]any, path string) []string {
	var ids []string
	add := func(v any, p string) {
		if v == nil {
			return
		}
		list, ok := t.entityIDs(v, p, false)
		if !ok {
			t.gap(p, CodeBadValue, fmt.Sprint(v))
			return
		}
		ids = append(ids, list...)
	}
	target := asMap(m["target"])
	add(target["entity_id"], path+".target.entity_id")
	add(m["entity_id"], path+".entity_id")
	add(data["entity_id"], path+".data.entity_id")
	for _, k := range []string{"area_id", "device_id", "label_id", "floor_id"} {
		if target[k] != nil || m[k] != nil || data[k] != nil {
			t.gap(path+".target."+k, CodeTargetScope, k)
		}
	}
	seen := map[string]bool{}
	var uniq []string
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			uniq = append(uniq, id)
		}
	}
	return uniq
}

func (t *translator) serviceCall(m map[string]any, svc, path string, depth int) []automations.Node {
	domain, service, ok := strings.Cut(svc, ".")
	if !ok || domain == "" || service == "" || isTemplate(svc) {
		t.gap(path, CodeUnsupportedSvc, svc)
		return nil
	}
	data := asMap(m["data"])
	if data == nil {
		data = asMap(m["service_data"])
	}
	// Data the translation cannot read (legacy data_template, a templated or
	// otherwise non-object data) would change what the command does: the
	// command is left out.
	for _, k := range []string{"data_template", "data", "service_data"} {
		if v, present := m[k]; present && (k == "data_template" || asMap(v) == nil) {
			t.gap(path+"."+k, CodeIgnoredData, k)
			return nil
		}
	}
	if domain == "notify" || (domain == "persistent_notification" && service == "create") {
		return t.notify(svc, data, path)
	}
	if domain == "automation" {
		return t.automationCall(m, service, data, path)
	}
	if domain == "mqtt" && service == "publish" {
		return t.mqttPublish(data, path)
	}
	var ids []string
	if domain == "script" && service != "turn_on" && service != "turn_off" && service != "toggle" && service != "reload" {
		// script.<name> waits for the script to finish; a started script
		// (turn_on) does not, so later actions would run earlier: left out,
		// and the rest of the sequence is cut.
		t.gap(path, CodeUnsupportedSvc, svc+": waits for the script to finish")
		t.cut = true
		return nil
	} else {
		ids = t.targetEntities(m, data, path)
	}
	if len(ids) == 0 {
		t.gap(path, CodeUnsupportedSvc, svc+": no entity target")
		return nil
	}
	var out []automations.Node
	for _, id := range ids {
		d, s := domain, service
		entDomain, _, _ := strings.Cut(id, ".")
		if d == "homeassistant" {
			d = entDomain
		}
		handler, known := services[d][s]
		if !known || entDomain != d {
			t.gap(path, CodeUnsupportedSvc, svc+" on "+id)
			continue
		}
		cmds, used, err := t.runHandler(handler, data)
		if err != nil {
			if _, isTmpl := err.(errTemplate); isTmpl {
				t.gap(path, CodeTemplate, err.Error())
			} else {
				t.gap(path, CodeBadValue, err.Error())
			}
			continue
		}
		c, ok := t.resolve(id, path)
		if !ok {
			continue
		}
		if securityDomains[entDomain] || c.SecurityRelevant {
			t.gap(path, CodeSecurity, id)
			continue
		}
		if c.RequirePIN {
			t.gap(path, CodePIN, id)
			continue
		}
		// Data the translation does not carry changes what the command does:
		// the command is left out rather than turned into a different one.
		var ignored []string
		for k := range data {
			if k != "entity_id" && !used[k] {
				ignored = append(ignored, k)
			}
		}
		sort.Strings(ignored)
		meaning := false
		for _, k := range ignored {
			if harmlessData[k] {
				t.note(path+".data."+k, CodeIgnoredData, k)
			} else {
				t.gap(path+".data."+k, CodeIgnoredData, k)
				meaning = true
			}
		}
		if meaning {
			continue
		}
		for _, cmd := range cmds {
			n := automations.Node{Type: "command", CapabilityID: c.ID, Name: cmd.name}
			if cmd.name == "brightness_step" {
				// Relative brightness is an action of its own.
				v, _ := cmd.args["value"].(float64)
				n = automations.Node{Type: "brightness_step", CapabilityID: c.ID, Step: int(v)}
			} else if len(cmd.args) > 0 {
				n.Args, _ = json.Marshal(cmd.args)
			}
			out = append(out, t.one(path, n)...)
		}
	}
	return out
}

// mqttPublish: mqtt.publish with a topic and a plain payload becomes the
// mqtt_publish action (for administrators). A payload or topic template
// and options with a meaning of their own (evaluate_payload) are left out.
func (t *translator) mqttPublish(data map[string]any, path string) []automations.Node {
	used := map[string]bool{}
	topic, has, err := strData(data, "topic", used)
	switch {
	case err != nil:
		t.gap(path+".data.topic", templateOrBad(err), err.Error())
		return nil
	case !has:
		t.gap(path+".data.topic", CodeBadValue, "topic is missing")
		return nil
	}
	if err := mqtt.ValidPublishTopic(topic); err != nil {
		t.gap(path+".data.topic", CodeBadValue, err.Error())
		return nil
	}
	n := automations.Node{Type: "mqtt_publish", Topic: topic}
	if v, ok := data["payload"]; ok {
		used["payload"] = true
		switch x := v.(type) {
		case string:
			if isTemplate(x) {
				t.gap(path+".data.payload", CodeTemplate, "payload")
				return nil
			}
			n.Payload = x
		case float64:
			n.Payload = strconv.FormatFloat(x, 'f', -1, 64)
		case bool:
			n.Payload = strconv.FormatBool(x)
		default:
			t.gap(path+".data.payload", CodeBadValue, "payload must be a text, a number or true/false")
			return nil
		}
	}
	if v, ok := data["retain"]; ok {
		used["retain"] = true
		b, isBool := v.(bool)
		if !isBool {
			t.gap(path+".data.retain", CodeBadValue, "retain")
			return nil
		}
		n.Retain = b
	}
	if f, ok, err := numData(data, "qos", used); err != nil || ok && (f < 0 || f > mqtt.MaxPublishQoS || f != math.Trunc(f)) {
		t.gap(path+".data.qos", CodeBadValue, "qos must be 0, 1 or 2")
		return nil
	} else if ok {
		n.QoS = int(f)
	}
	for k := range data {
		if !used[k] {
			t.gap(path+".data."+k, CodeIgnoredData, k)
			return nil
		}
	}
	return t.one(path, n)
}

func templateOrBad(err error) string {
	if _, ok := err.(errTemplate); ok {
		return CodeTemplate
	}
	return CodeBadValue
}

// automationCall: automation.turn_on, turn_off and toggle on imported
// automations become the switching action. HA's turn_off stops the actions
// the target is running unless stop_actions is false; switching a rule off
// always ends its runs, so false cannot be kept and the call is left out.
func (t *translator) automationCall(m map[string]any, service string, data map[string]any, path string) []automations.Node {
	var n automations.Node
	yes, no := true, false
	switch service {
	case "turn_on":
		n.Enabled = &yes
	case "turn_off":
		n.Enabled = &no
		if v, has := data["stop_actions"]; has {
			if b, isBool := v.(bool); !isBool || !b {
				t.gap(path+".data.stop_actions", CodeUnsupportedOption, "stop_actions: false")
				return nil
			}
		}
	case "toggle":
		n.Toggle = true
	default:
		t.gap(path, CodeUnsupportedSvc, "automation."+service)
		return nil
	}
	for k := range data {
		if k != "entity_id" && k != "stop_actions" {
			t.gap(path+".data."+k, CodeIgnoredData, k)
			return nil
		}
	}
	ids := t.targetEntities(m, data, path)
	if len(ids) == 0 {
		t.gap(path, CodeUnsupportedSvc, "automation."+service+": no entity target")
		return nil
	}
	for _, id := range ids {
		if !strings.HasPrefix(id, "automation.") {
			t.gap(path, CodeUnsupportedSvc, "automation."+service+" on "+id)
			continue
		}
		if rule, ok := t.resolveAutomation(id, path); ok {
			n.AutomationIDs = append(n.AutomationIDs, rule)
		}
	}
	if len(n.AutomationIDs) == 0 {
		return nil
	}
	n.Type = "automation"
	return t.one(path, n)
}

func (t *translator) runHandler(h serviceHandler, data map[string]any) ([]serviceCmd, map[string]bool, error) {
	used := map[string]bool{}
	cmds, err := h(data, used)
	return cmds, used, err
}

// notify: a HA notification service becomes a notification to the
// administrators; the HA target (a phone, a group) has no equivalent.
func (t *translator) notify(svc string, data map[string]any, path string) []automations.Node {
	t.note(path, CodeNotifyTarget, svc)
	title, body := t.text(data, "title", path), t.text(data, "message", path)
	if title == "" {
		title = t.alias
	}
	if title == "" {
		title = "Home Assistant"
	}
	if body == "" {
		body = title
	}
	return t.one(path, automations.Node{Type: "notify", Level: "info", Title: clip(title, maxTitleRunes), Body: clip(body, maxTextRunes),
		Recipients: &automations.NotifyRecipients{Admins: true}})
}

// text reads a plain text of the service data; a template is reported and
// yields "".
func (t *translator) text(data map[string]any, key, path string) string {
	v, ok := data[key]
	if !ok {
		return ""
	}
	s, isStr := v.(string)
	switch {
	case !isStr:
		t.gap(path+".data."+key, CodeBadValue, key)
	case isTemplate(s):
		t.gap(path+".data."+key, CodeTemplate, key)
	default:
		return strings.TrimSpace(s)
	}
	return ""
}

func (t *translator) waitForTrigger(m map[string]any, path string, depth int) []automations.Node {
	var timeout int
	if v, has := m["timeout"]; has {
		s, ok := t.seconds(v, path+".timeout", "timeout")
		if !ok {
			return nil
		}
		timeout = s
	}
	trigs := t.triggers(asList(m["wait_for_trigger"]), path+".wait_for_trigger", depth+1)
	switch {
	case len(trigs) == 0:
		return nil
	case len(trigs) > 1:
		t.gap(path, CodeUnsupportedOption, "wait for several triggers")
		return nil
	}
	n := automations.Node{Type: "wait", Until: &trigs[0], TimeoutSeconds: timeout}
	if cont, ok := m["continue_on_timeout"].(bool); ok && !cont {
		no := false
		n.ContinueOnTimeout = &no
	}
	return t.one(path, n)
}

// choose becomes a chain of if/else: the engine's choose goes on to the next
// option when a condition is undetermined, an if runs neither branch. Only
// the options before the first one that cannot be translated are kept; that
// one, all later ones and the default are left out (they would otherwise run
// where the lost option would have matched).
func (t *translator) choose(m map[string]any, path string, depth int) []automations.Node {
	type kept struct {
		cond *automations.Node
		acts []automations.Node
	}
	var opts []kept
	list := asList(m["choose"])
	failed := false
	for i, raw := range list {
		p := fmt.Sprintf("%s.choose[%d]", path, i)
		if failed || t.cut {
			t.gap(p, CodeCutAfterGap, "")
			continue
		}
		d := depth + len(opts) // this option's if node
		om := asMap(raw)
		if om == nil || d+1 > automations.MaxDepth || t.unknownKeys(om, optionKeys, p) {
			t.gap(p, CodeUnsupportedAction, "option cannot be translated")
			failed = true
			continue
		}
		cond, ok := t.guard(om["conditions"], p+".conditions", d+1)
		var acts []automations.Node
		if ok {
			acts = t.actions(asList(om["sequence"]), p+".sequence", d+1)
		}
		if !ok || len(acts) == 0 || !t.emit(p) {
			t.gap(p, CodeUnsupportedAction, "option cannot be translated")
			failed = true
			continue
		}
		opts = append(opts, kept{cond, acts})
	}
	if len(opts) == 0 {
		t.gap(path, CodeUnsupportedAction, "choose without a translatable first option")
		if failed {
			t.gap(path+".default", CodeCutAfterGap, "")
		}
		return nil
	}
	var tail []automations.Node
	switch {
	case failed || t.cut:
		if len(asList(m["default"])) > 0 {
			t.gap(path+".default", CodeCutAfterGap, "")
		}
	default:
		tail = t.actions(asList(m["default"]), path+".default", depth+len(opts))
	}
	for i := len(opts) - 1; i >= 0; i-- {
		n := automations.Node{Type: "if", Condition: opts[i].cond, Then: opts[i].acts, Else: tail}
		tail = []automations.Node{n}
	}
	return tail
}

func (t *translator) ifAction(m map[string]any, path string, depth int) []automations.Node {
	cond, ok := t.guard(m["if"], path+".if", depth+1)
	if !ok {
		t.gap(path, CodeUnsupportedAction, "if without a translatable condition")
		return nil
	}
	then := t.actions(asList(m["then"]), path+".then", depth+1)
	if len(then) == 0 {
		t.gap(path, CodeUnsupportedAction, "if without translatable actions")
		return nil
	}
	n := automations.Node{Type: "if", Condition: cond, Then: then, Else: t.actions(asList(m["else"]), path+".else", depth+1)}
	return t.one(path, n)
}

// conditionStep: a condition among the actions ends the run if it fails (and
// when it cannot be decided, as in HA where the run fails): "if not
// <condition> then stop", with the negation true while undetermined. A
// condition that cannot be translated completely is left out together with
// the rest of the sequence (see actions).
func (t *translator) conditionStep(m map[string]any, path string, depth int) []automations.Node {
	c, ok := t.condition(m, path, depth+2)
	if !ok {
		return nil
	}
	if c == nil { // switched off in HA
		t.skipped = true
		return nil
	}
	if !t.emit(path) || !t.emit(path) || !t.emit(path) {
		return nil
	}
	yes := true
	not := automations.Node{Type: "not", Items: []automations.Node{*c}, OnUndetermined: &yes}
	return []automations.Node{{Type: "if", Condition: &not, Then: []automations.Node{{Type: "stop"}}}}
}
