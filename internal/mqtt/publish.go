package mqtt

import (
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

// Limits of a publish by the core itself (an automation).
const (
	// MaxPublishPayload bounds the payload of such a message (bytes).
	MaxPublishPayload = 64 << 10
	// MaxPublishQoS is the highest quality of service.
	MaxPublishQoS = 2
)

// ErrNotRunning: the broker is not running (disabled or failed to start).
var ErrNotRunning = errors.New("mqtt: the broker is not running")

// ValidPublishTopic reports why topic is no topic a message can be
// published to: it must be a concrete topic (no wildcards), not one of the
// broker's own ($…), non-empty, valid UTF-8 and at most 512 bytes.
func ValidPublishTopic(topic string) error {
	switch {
	case topic == "" || len(topic) > maxPatternLen:
		return errors.New("a topic is 1 to 512 bytes long")
	case !utf8.ValidString(topic) || strings.ContainsRune(topic, 0):
		return errors.New("a topic is valid text without NUL characters")
	case strings.HasPrefix(topic, "$"):
		return errors.New("topics starting with $ belong to the broker")
	case strings.ContainsAny(topic, "#+"):
		return errors.New("a topic to publish to has no wildcards (# or +)")
	}
	return nil
}

// Publish publishes a message into the broker as the core itself (not as
// one of the accounts, so no account's ACL applies: the caller decides who
// may do it). The topic must pass ValidPublishTopic. A retained message
// replaces the topic's retained one (an empty payload clears it) and is
// stored like those of clients. ErrNotRunning if the broker is not running.
func (b *Broker) Publish(topic string, payload []byte, retain bool, qos byte) error {
	if err := ValidPublishTopic(topic); err != nil {
		return err
	}
	if len(payload) > MaxPublishPayload {
		return fmt.Errorf("mqtt: payload is longer than %d bytes", MaxPublishPayload)
	}
	if qos > MaxPublishQoS {
		return errors.New("mqtt: qos must be 0, 1 or 2")
	}
	srv := b.server()
	if srv == nil {
		return ErrNotRunning
	}
	return srv.Publish(topic, payload, retain, qos)
}
