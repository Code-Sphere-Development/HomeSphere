package main

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginsdk"
)

// The migration assistant's read side (Spec TP4 §8): the action
// list_automations returns the automations of Home Assistant with their
// configuration, for the core to translate. It only reads: get_states and
// the automation configuration commands, never a service call, reload or
// toggle. Nothing of the result is trusted by the core.

// actionListAutomations is the plugin action (plugin.yaml, min admin).
const actionListAutomations = "list_automations"

// HA WebSocket commands the action sends (all read-only). The first is
// the configuration of an automation by its id; the second, asked when HA
// does not know the first, by its entity.
const (
	cmdAutomationConfig       = "config/automation/config"
	cmdAutomationConfigEntity = "automation/config"
)

// Bounds of the result (the configuration is untrusted input of HA and a
// plugin message is at most 8 MiB).
const (
	maxAutomations           = 500
	maxAutomationConfigBytes = 256 << 10
	maxAutomationListBytes   = 6 << 20
	automationFetchTimeout   = 20 * time.Second
	automationListTimeout    = 2 * time.Minute
)

// Errors of a single automation (haAutomation.Error).
const (
	autoErrNoID        = "no_id"       // defined without an id (YAML): HA offers no configuration
	autoErrUnavailable = "unavailable" // HA has no configuration for it
	autoErrTooLarge    = "too_large"   // configuration above maxAutomationConfigBytes
	autoErrOverBudget  = "over_budget" // the result reached maxAutomationListBytes
)

// haAutomation is one automation of the result. Config is HA's own JSON,
// as returned by config/automation/config.
type haAutomation struct {
	ID       string          `json:"id"`
	EntityID string          `json:"entity_id"`
	Alias    string          `json:"alias"`
	Enabled  bool            `json:"enabled"`
	Config   json.RawMessage `json:"config,omitempty"`
	Error    string          `json:"error,omitempty"`
}

type listAutomationsRequest struct {
	// ID restricts the result to the automation with this id.
	ID string `json:"id"`
}

// listAutomations is the action: automations sorted by entity ID.
func (h *handler) listAutomations(ctx context.Context, payload json.RawMessage) (json.RawMessage, error) {
	var req listAutomationsRequest
	if len(payload) > 0 && string(payload) != "null" {
		if err := json.Unmarshal(payload, &req); err != nil {
			return nil, pluginsdk.Errorf("invalid_args", "payload must be an object like {\"id\":\"…\"}")
		}
	}
	list, err := h.bridge().listAutomations(ctx, req.ID)
	if err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{"automations": list})
}

func (b *bridge) listAutomations(ctx context.Context, only string) ([]haAutomation, error) {
	b.mu.Lock()
	conn := b.conn
	b.mu.Unlock()
	if conn == nil {
		return nil, pluginsdk.ErrUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, automationListTimeout)
	defer cancel()
	var states []State
	if err := conn.callInto(ctx, "get_states", &states); err != nil {
		return nil, unavailable(err)
	}
	sort.Slice(states, func(i, j int) bool { return states[i].EntityID < states[j].EntityID })
	out := []haAutomation{}
	total := 0
	for _, st := range states {
		if domainOf(st.EntityID) != "automation" {
			continue
		}
		id, _ := st.Attributes["id"].(string)
		if only != "" && id != only {
			continue
		}
		if len(out) >= maxAutomations {
			break
		}
		alias, _ := st.Attributes["friendly_name"].(string)
		a := haAutomation{ID: id, EntityID: st.EntityID, Alias: alias, Enabled: st.State == "on"}
		switch {
		case id == "":
			a.Error = autoErrNoID
		case total >= maxAutomationListBytes:
			a.Error = autoErrOverBudget
		default:
			cfg, err := conn.automationConfig(ctx, id, st.EntityID)
			var he *haError
			switch {
			case errors.As(err, &he):
				a.Error = autoErrUnavailable
			case err != nil:
				return nil, unavailable(err)
			case len(cfg) > maxAutomationConfigBytes:
				a.Error = autoErrTooLarge
			default:
				a.Config = cfg
				total += len(cfg)
			}
		}
		out = append(out, a)
	}
	return out, nil
}

// unavailable maps a connection failure or timeout to the SDK's error.
func unavailable(err error) error {
	if errors.Is(err, context.Canceled) {
		return err
	}
	return pluginsdk.ErrUnavailable
}

// automationConfig reads the configuration of one automation. HA answers
// {"config": {...}}; an HA that does not know the command by id is asked by
// entity.
func (c *haConn) automationConfig(ctx context.Context, id, entityID string) (json.RawMessage, error) {
	ctx, cancel := context.WithTimeout(ctx, automationFetchTimeout)
	defer cancel()
	res, err := c.call(ctx, map[string]any{"type": cmdAutomationConfig, "automation_id": id})
	var he *haError
	if errors.As(err, &he) && (he.Code == "unknown_command" || he.Code == "invalid_format") {
		res, err = c.call(ctx, map[string]any{"type": cmdAutomationConfigEntity, "entity_id": entityID})
	}
	if err != nil {
		return nil, err
	}
	var wrapped struct {
		Config json.RawMessage `json:"config"`
	}
	if json.Unmarshal(res, &wrapped) == nil && len(wrapped.Config) > 0 && strings.TrimSpace(string(wrapped.Config)) != "null" {
		return wrapped.Config, nil
	}
	return res, nil
}
