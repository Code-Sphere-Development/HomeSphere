package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginsdk"
)

// defaultRequestTimeout bounds a bridge/request/* whose answer is quick; it
// stays below the core's 10 s wait for an action.
const defaultRequestTimeout = 8 * time.Second

// z2mResponse is a bridge/response/* message of Zigbee2MQTT 2.x.
type z2mResponse struct {
	Data        json.RawMessage `json:"data"`
	Status      string          `json:"status"`
	Error       string          `json:"error"`
	Transaction string          `json:"transaction"`
}

// requester matches Zigbee2MQTT's responses to the requests waiting for
// them by transaction ID. The zero value is ready to use.
type requester struct {
	mu      sync.Mutex
	waiting map[string]chan z2mResponse
}

func (r *requester) register(tx string) chan z2mResponse {
	ch := make(chan z2mResponse, 1)
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.waiting == nil {
		r.waiting = map[string]chan z2mResponse{}
	}
	r.waiting[tx] = ch
	return ch
}

func (r *requester) forget(tx string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.waiting, tx)
}

// deliver hands a response to its waiting request (never blocks); a
// response nobody waits for (late, or foreign) is dropped.
func (r *requester) deliver(payload []byte) {
	var resp z2mResponse
	if json.Unmarshal(payload, &resp) != nil || resp.Transaction == "" {
		return
	}
	r.mu.Lock()
	ch := r.waiting[resp.Transaction]
	r.mu.Unlock()
	if ch == nil {
		return
	}
	select {
	case ch <- resp:
	default:
	}
}

func newTransaction() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return "smarthome-" + hex.EncodeToString(b)
}

// onMessage routes the MQTT messages below the base topic: responses to
// waiting requests, everything else to the bridge.
func (h *handler) onMessage(topic string, payload []byte, retained bool) {
	if !retained && strings.HasPrefix(topic, h.b.baseTopic()+"/bridge/response/") {
		h.reqs.deliver(payload)
	}
	h.b.handleMessage(topic, payload, retained)
}

// request sends <base>/bridge/request/<topic> with a transaction ID and
// waits for the response. status "error" becomes z2m_error with Zigbee2MQTT's
// message, a missing answer within timeout the code timeout, a broker that
// cannot be reached ErrUnavailable. It returns the response's data.
func (h *handler) request(ctx context.Context, topic string, payload any, timeout time.Duration) (json.RawMessage, error) {
	body := map[string]any{}
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			return nil, pluginsdk.Errorf("plugin_error", "encoding the request: %v", err)
		}
		if err := json.Unmarshal(raw, &body); err != nil {
			return nil, pluginsdk.Errorf("plugin_error", "a request payload must be an object: %v", err)
		}
	}
	if timeout <= 0 {
		timeout = defaultRequestTimeout
	}
	tx := newTransaction()
	body["transaction"] = tx
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, pluginsdk.Errorf("plugin_error", "encoding the request: %v", err)
	}
	ch := h.reqs.register(tx)
	defer h.reqs.forget(tx)
	if err := h.Publish(h.b.baseTopic()+"/bridge/request/"+topic, raw); err != nil {
		var pe *pluginsdk.Error
		if errors.As(err, &pe) {
			return nil, err
		}
		return nil, pluginsdk.Errorf("mqtt_error", "%v", err)
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case resp := <-ch:
		if resp.Status == "error" {
			msg := resp.Error
			if msg == "" {
				msg = "Zigbee2MQTT reported an error"
			}
			return nil, pluginsdk.Errorf("z2m_error", "%s", msg)
		}
		return resp.Data, nil
	case <-timer.C:
		return nil, pluginsdk.Errorf("timeout", "Zigbee2MQTT did not answer %s within %s", topic, timeout)
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
