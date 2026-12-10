package automations

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"smarthome/internal/audit"
	"smarthome/internal/mqtt"
)

// MQTTPublisher publishes a message into the core's MQTT broker
// (*mqtt.Broker).
type MQTTPublisher interface {
	Publish(topic string, payload []byte, retain bool, qos byte) error
}

// TopicGuard says whether a rule may publish to a topic: it returns an error
// naming why not for the topics that steer the core or a plugin (the topic
// prefixes plugins declare as mqtt_topics, e.g. zigbee2mqtt/…, and the core's
// own). Plugins can come after a rule was saved, so it is asked again at run
// time.
type TopicGuard interface {
	CheckPublishTopic(ctx context.Context, topic string) error
}

// coreTopicPrefixes are reserved for the core itself.
var coreTopicPrefixes = []string{"smarthome", "homesphere"}

// ReservedTopicError builds the error for a topic below prefix.
func ReservedTopicError(prefix string) error {
	return fmt.Errorf("the topic is below %q, which steers the core or a plugin; rules do not publish there", prefix)
}

// CheckReservedTopic reports whether topic lies on or below one of the
// prefixes (the core's and the given plugin ones).
func CheckReservedTopic(topic string, pluginPrefixes []string) error {
	for _, p := range append(slices.Clone(coreTopicPrefixes), pluginPrefixes...) {
		if topic == p || strings.HasPrefix(topic, p+"/") {
			return ReservedTopicError(p)
		}
	}
	return nil
}

// Payload formats of the mqtt_publish action.
const (
	PayloadText = "text"
	PayloadJSON = "json"
)

// jsonEscape escapes s for the inside of a JSON string.
func jsonEscape(s string) string {
	b, err := json.Marshal(s)
	if err != nil || len(b) < 2 {
		return ""
	}
	return string(b[1 : len(b)-1])
}

// mqttPublish publishes the payload (placeholders filled in; in the json
// format their values are escaped for a JSON string, so a device name cannot
// break the document) to the topic as the core. Only for rules of
// administrators; it ends the run if the message cannot be published.
func (r *runner) mqttPublish(ctx context.Context, n *Node, path string) bool {
	e := r.e
	s := Step{Path: path, Type: n.Type}
	finish := func(result, reason string, err error) bool {
		s.Result, s.Reason = result, reason
		if err != nil {
			s.Error = err.Error()
		}
		r.add(s)
		return result == StepOK || result == StepWouldRun
	}
	admin, err := r.ownerAdmin(ctx)
	switch {
	case err != nil:
		return finish(StepError, ReasonError, err)
	case !admin:
		return finish(StepRefused, ReasonOwnerNotAdmin, nil)
	case e.deps.MQTT == nil:
		return finish(StepError, ReasonUnsupported, nil)
	case !r.a.AllowSecurity:
		// A message can steer devices behind a plugin's PIN and security
		// protection: like a security relevant command, it needs the permission.
		return finish(StepRefused, ReasonSecurity, nil)
	}
	if e.deps.TopicGuard != nil {
		if err := e.deps.TopicGuard.CheckPublishTopic(ctx, n.Topic); err != nil {
			return finish(StepRefused, ReasonReservedTopic, err)
		}
	}
	msg := Notification{Body: n.Payload}
	var esc func(string) string
	if n.Format == PayloadJSON {
		esc = jsonEscape
	}
	r.expandPlaceholdersWith(ctx, &msg, esc)
	payload := msg.Body
	s.Value = map[string]any{"topic": n.Topic, "retain": n.Retain, "qos": n.QoS, "payload": clean(payload)}
	if err := mqtt.ValidPublishTopic(n.Topic); err != nil || len(payload) > mqtt.MaxPublishPayload || n.QoS < 0 || n.QoS > mqtt.MaxPublishQoS {
		return finish(StepError, ReasonInvalid, err)
	}
	if n.Format == PayloadJSON && !json.Valid([]byte(payload)) {
		return finish(StepError, ReasonInvalid, errors.New("the payload is no valid JSON"))
	}
	if r.dry {
		return finish(StepWouldRun, "", nil)
	}
	switch err := e.deps.MQTT.Publish(n.Topic, []byte(payload), n.Retain, byte(n.QoS)); {
	case errors.Is(err, mqtt.ErrNotRunning):
		return finish(StepUnavailable, ReasonUnavailable, nil)
	case err != nil:
		return finish(StepError, ReasonError, err)
	}
	e.auditMQTT(context.WithoutCancel(ctx), r.a, n, len(payload))
	return finish(StepOK, "", nil)
}

// auditMQTT records that a rule published a message (topic and size, not the
// payload); not security relevant.
func (e *Engine) auditMQTT(ctx context.Context, by Automation, n *Node, size int) {
	if e.deps.Audit == nil {
		return
	}
	entry := audit.AdminEntry(audit.Actor{Kind: "user", ID: by.OwnerUserID, Name: "Automation " + by.Name},
		"mqtt.publish", "mqtt_topic", n.Topic, n.Topic, map[string]any{"by_automation": by.ID, "retain": n.Retain, "qos": n.QoS, "bytes": size})
	entry.SecurityRelevant = false
	if err := e.deps.Audit.Record(ctx, entry); err != nil {
		slog.Error("automations: audit mqtt publish", "topic", n.Topic, "err", err)
	}
}
