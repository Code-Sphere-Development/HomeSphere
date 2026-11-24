package main

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginsdk"
)

func (h *handler) Action(ctx context.Context, action string, payload json.RawMessage) (json.RawMessage, error) {
	var (
		res any
		err error
	)
	switch action {
	case "discover":
		res, err = h.actionDiscover(ctx)
	case "pair":
		res, err = h.actionPair(payload)
	case "status":
		res = h.status()
	case "unpair":
		res, err = h.actionUnpair()
	default:
		return nil, pluginsdk.Errorf("unknown_action", "unknown action %q", action)
	}
	if err != nil {
		return nil, err
	}
	return json.Marshal(res)
}

// actionDiscover lists the bridges found by mDNS, sorted by host.
func (h *handler) actionDiscover(ctx context.Context) (any, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*browseTimeout)
	defer cancel()
	list, err := h.browseFn()(ctx)
	if err != nil && len(list) == 0 {
		return nil, pluginsdk.Errorf("discovery_failed", "searching for bridges failed: %v", err)
	}
	list = sortDiscovered(list)
	if list == nil {
		list = []discovered{}
	}
	return list, nil
}

// status is {paired, bridge_id, host, connected, pairing}.
func (h *handler) status() map[string]any {
	h.mu.Lock()
	c := h.creds
	h.mu.Unlock()
	st := map[string]any{"paired": c != nil, "bridge_id": "", "host": "", "connected": false, "connection_error": "", "pairing": h.pair.status()}
	if c != nil {
		h.mu.Lock()
		st["bridge_id"], st["host"] = c.BridgeID, h.hostFor(*c)
		h.mu.Unlock()
		st["connected"] = h.b.isConnected()
		if !h.b.isConnected() {
			h.mu.Lock()
			st["connection_error"] = h.connErr
			h.mu.Unlock()
		}
	}
	return st
}

// actionPair starts the pairing in the background and returns at once: the
// user has to press the link button within 30 s, which is longer than the
// core waits for an action. "status" reports how it goes.
func (h *handler) actionPair(payload json.RawMessage) (any, error) {
	var in struct {
		Host string `json:"host"`
	}
	if len(payload) > 0 {
		if err := json.Unmarshal(payload, &in); err != nil {
			return nil, pluginsdk.Errorf("invalid_args", "payload must be an object")
		}
	}
	host := strings.TrimSpace(in.Host)
	if host == "" {
		h.mu.Lock()
		host = h.cfg.BridgeHost
		h.mu.Unlock()
	}
	if !validHost(host) {
		return nil, pluginsdk.Errorf("invalid_args", "host must be a host name or IP address (optionally with a port)")
	}
	h.mu.Lock()
	ctx := h.ctx
	h.mu.Unlock()
	if ctx == nil {
		return nil, pluginsdk.ErrUnavailable
	}
	j := &h.pair
	j.mu.Lock()
	if j.state == pairPairing {
		j.mu.Unlock()
		return h.pair.status(), nil
	}
	timeout := h.pairTimeout
	if timeout <= 0 {
		timeout = defaultPairTimeout
	}
	j.state, j.err, j.deadline = pairPairing, "", time.Now().Add(timeout)
	j.gen++
	gen := j.gen
	pctx, cancel := context.WithTimeout(ctx, timeout)
	j.cancel = cancel
	j.mu.Unlock()
	go h.runPairing(pctx, cancel, host, gen)
	return h.pair.status(), nil
}

func (h *handler) runPairing(ctx context.Context, cancel context.CancelFunc, host string, gen int) {
	defer cancel()
	j := &h.pair
	id, pin, err := probeBridge(ctx, host)
	if err != nil {
		h.out.Logf("error", "pairing with %s failed: %v", host, err)
		j.finish(gen, pairFailed, pairErrorCode(err, nil))
		return
	}
	cl := newHueClient(credentials{BridgeID: id, Host: host, KeyPin: pin})
	period := h.pairPeriod
	if period <= 0 {
		period = defaultPairInterval
	}
	var lastNet error
	for {
		key, err := requestKey(ctx, cl)
		switch {
		case err == nil:
			c := credentials{BridgeID: id, Host: host, AppKey: key, KeyPin: pin}
			// Under the job lock, so unpair either ran before (gen changed:
			// nothing is saved) or runs after and removes it.
			j.mu.Lock()
			if j.gen != gen {
				j.mu.Unlock()
				return
			}
			if err := saveCredentials(h.dataDir, c); err != nil {
				j.state, j.err = pairFailed, "save_failed"
				j.mu.Unlock()
				h.out.Logf("error", "saving %s failed: %v", dataFile, err)
				return
			}
			h.useCredentials(c)
			j.state, j.err = pairPaired, ""
			j.mu.Unlock()
			return
		case errors.Is(err, errLinkButton):
			lastNet = nil
		case errors.Is(err, errPin), errors.Is(err, errNotHue):
			h.out.Logf("error", "pairing with %s failed: %v", host, err)
			j.finish(gen, pairFailed, pairErrorCode(err, nil))
			return
		default:
			// A request cut off by the end of the pairing window says
			// nothing about the bridge: the answer before it counts.
			if ctx.Err() == nil {
				lastNet = err
			}
		}
		select {
		case <-ctx.Done():
			if lastNet != nil {
				h.out.Logf("error", "pairing with %s failed: %v", host, lastNet)
			}
			j.finish(gen, pairFailed, pairErrorCode(errLinkButton, lastNet))
			return
		case <-time.After(period):
		}
	}
}

// actionUnpair forgets the bridge: the key is deleted and all devices are
// removed from the core. (The key stays registered on the bridge; it can be
// removed in the Hue app.)
func (h *handler) actionUnpair() (any, error) {
	j := &h.pair
	j.mu.Lock()
	j.gen++ // a pairing that is still running must not save anything any more
	if j.cancel != nil {
		j.cancel()
	}
	j.state, j.err = pairIdle, ""
	err := removeCredentials(h.dataDir)
	j.mu.Unlock()
	if err != nil {
		return nil, pluginsdk.Errorf("plugin_error", "removing %s failed: %v", dataFile, err)
	}
	h.stopRunner()
	h.mu.Lock()
	h.creds, h.client, h.connErr = nil, nil, ""
	h.mu.Unlock()
	h.b.clear()
	return map[string]any{"paired": false}, nil
}
