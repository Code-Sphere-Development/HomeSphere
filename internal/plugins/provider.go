package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sort"
	"strings"
	"unicode"

	"smarthome/internal/devices"
	"smarthome/internal/events"
	"smarthome/internal/provider"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginpb"
)

// maxProviderIDs bounds the ids of one ProviderChanged the core publishes.
const maxProviderIDs = 1000

var _ provider.Client = (*Host)(nil)

// Request implements provider.Client: it sends a provider request to the
// plugin and waits for its result (at most plugin_command_timeout). A
// plugin that does not declare provides: [kind] is provider.ErrUnsupported
// without being asked; a plugin that is not connected or does not answer in
// time provider.ErrUnavailable (also wrapping ErrTimeout), a refusal a
// *provider.Error.
func (h *Host) Request(ctx context.Context, pluginID, kind, op string, in, out any) error {
	p := h.plugin(pluginID)
	if p == nil {
		return fmt.Errorf("%w: plugin %s is not installed", provider.ErrUnavailable, pluginID)
	}
	if !p.man.ProvidesKind(kind) {
		return fmt.Errorf("%w: plugin %s does not provide %s", provider.ErrUnsupported, pluginID, kind)
	}
	var payload string
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return fmt.Errorf("plugins: encode provider payload: %w", err)
		}
		payload = string(b)
	}
	res, err := h.request(ctx, pluginID, func(id string) *pluginpb.CoreMessage {
		return &pluginpb.CoreMessage{Msg: &pluginpb.CoreMessage_ProviderRequest{ProviderRequest: &pluginpb.ProviderRequest{
			RequestId: id, Kind: kind, Op: op, PayloadJson: payload}}}
	})
	switch {
	case errors.Is(err, ErrTimeout):
		return fmt.Errorf("%w: %w", provider.ErrUnavailable, err)
	case errors.Is(err, devices.ErrUnavailable):
		return fmt.Errorf("%w: %w", provider.ErrUnavailable, err)
	case err != nil:
		return err // the caller's context ended
	}
	r := res.GetProviderResult()
	if r == nil {
		return fmt.Errorf("%w: plugin %s answered a provider request with %T", provider.ErrInvalidReply, pluginID, res.GetMsg())
	}
	if !r.GetOk() {
		code := r.GetErrorCode()
		if code == "" {
			code = "plugin_error"
		}
		return &provider.Error{PluginID: pluginID, Code: code}
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal([]byte(r.GetPayloadJson()), out); err != nil {
		return fmt.Errorf("%w: plugin %s: %s/%s: %v", provider.ErrInvalidReply, pluginID, kind, op, err)
	}
	return nil
}

// Providers implements provider.Client.
func (h *Host) Providers(ctx context.Context, kind string) []provider.Info {
	lang := language(ctx)
	h.mu.Lock()
	var out []provider.Info
	for _, p := range h.plugins {
		if !p.enabled || !p.man.ProvidesKind(kind) {
			continue
		}
		out = append(out, provider.Info{ID: p.man.ID, Name: p.man.Name.In(lang),
			Available: p.sess != nil && p.sess.ready.Load()})
	}
	h.mu.Unlock()
	sort.Slice(out, func(i, j int) bool {
		a, b := strings.ToLower(out[i].Name), strings.ToLower(out[j].Name)
		if a != b {
			return a < b
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// Available implements provider.Client.
func (h *Host) Available(pluginID string) bool { return h.readySession(pluginID) != nil }

// providerChanged forwards a plugin's ProviderChanged to the bus; a plugin
// reports only kinds it declares.
func (h *Host) providerChanged(p *plugin, m *pluginpb.ProviderChanged) {
	kind := m.GetKind()
	if !p.man.ProvidesKind(kind) {
		slog.Warn("plugins: provider change of a kind the plugin does not declare", "plugin", p.man.ID, "kind", logToken(kind))
		return
	}
	if h.bus == nil {
		return
	}
	idList := slices.Clone(m.GetIds())
	if len(idList) > maxProviderIDs {
		idList = nil // too many to list: everything
	}
	h.bus.Publish(events.Event{Kind: events.KindProviderChanged, At: h.now(),
		Payload: provider.ChangedEvent{PluginID: p.man.ID, Kind: kind, IDs: idList}})
}


// logToken makes a value a plugin sent loggable: control characters are
// dropped and it is cut to 32 runes.
func logToken(s string) string {
	out := make([]rune, 0, 32)
	for _, r := range s {
		if unicode.IsControl(r) {
			continue
		}
		if len(out) == 32 {
			return string(out) + "…"
		}
		out = append(out, r)
	}
	return string(out)
}
