package automations

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"

	"smarthome/internal/devices"
	"smarthome/internal/policy"
)

// AreaCapabilities is what the engine uses of the device registry to find
// the lights of a room (*devices.Registry has it).
type AreaCapabilities interface {
	CapabilitiesInArea(ctx context.Context, areaID string, t devices.CapType) ([]string, error)
}

// lightTargets returns the light capabilities an action reaches: the lights
// of the room (AreaID) or the lights behind CapabilityID (the light itself,
// or the member lights of a group, one by one). fanout is true for a room or
// a group, where lights the owner may not see are left out unnoticed and
// those the owner may only see are skipped instead of refused.
func (r *runner) lightTargets(ctx context.Context, n *Node) (caps []string, fanout bool, err error) {
	var ids []string
	if n.AreaID != "" {
		lister, ok := r.e.deps.Devices.(AreaCapabilities)
		if !ok {
			return nil, true, errUnsupportedTarget
		}
		if ids, err = lister.CapabilitiesInArea(ctx, n.AreaID, devices.CapLight); err != nil {
			return nil, true, err
		}
		return ids, true, nil
	}
	leaves, err := r.e.deps.Devices.LeafCapabilities(ctx, n.CapabilityID)
	if err != nil {
		return nil, false, err
	}
	fanout = len(leaves) != 1 || leaves[0] != n.CapabilityID
	for _, id := range leaves {
		c, err := r.e.deps.Devices.GetCapability(ctx, id)
		if err != nil {
			if errors.Is(err, devices.ErrNotFound) {
				continue // gone meanwhile
			}
			return nil, fanout, err
		}
		if c.Type == devices.CapLight {
			ids = append(ids, id)
		}
	}
	return ids, fanout, nil
}

var errUnsupportedTarget = errors.New("automations: the device registry cannot list a room's lights")

// targetFailure records why the targets of an action could not be found.
func (r *runner) targetFailure(path, typ string, err error) bool {
	s := Step{Path: path, Type: typ, Result: StepError, Reason: ReasonError, Error: err.Error()}
	switch {
	case errors.Is(err, devices.ErrNotFound):
		s.Reason, s.Error = ReasonMissing, ""
	case errors.Is(err, errUnsupportedTarget):
		s.Reason, s.Error = ReasonUnsupported, ""
	}
	r.add(s)
	return false
}

// eachLight runs do on every light of a room or group the owner may control
// (path.targets[i]); lights the owner may not see are left out, those the
// owner may only see are skipped with a step. A named single light is run as
// it is (path itself), so the usual refusals show. It returns false if do
// failed on one, and records a skipped step if there was nothing to do.
func (r *runner) eachLight(ctx context.Context, n *Node, path string, do func(path, capID string, fanout bool) bool) bool {
	caps, fanout, err := r.lightTargets(ctx, n)
	if err != nil {
		return r.targetFailure(path, n.Type, err)
	}
	if !fanout {
		if len(caps) == 0 {
			r.add(Step{Path: path, Type: n.Type, CapabilityID: n.CapabilityID, Result: StepError, Reason: ReasonInvalid,
				Error: "not a light"})
			return false
		}
		return do(path, caps[0], false)
	}
	ok, handled := true, 0
	for i, id := range caps {
		p := fmt.Sprintf("%s.targets[%d]", path, i)
		lv, err := r.e.deps.Devices.CapabilityLevel(ctx, r.actor, id)
		switch {
		case err != nil || lv < policy.LevelView:
			continue // not the owner's to know
		case lv < policy.LevelControl:
			r.add(Step{Path: p, Type: n.Type, CapabilityID: id, Result: StepSkipped, Reason: ReasonNoRight})
			continue
		}
		handled++
		// A light that cannot be reached is skipped (with a note in the
		// trace); the others go on.
		if _, res, ok := r.readState(ctx, id); !ok && (res.reason == ReasonUnavailable || res.reason == ReasonUnknown) {
			r.add(Step{Path: p, Type: n.Type, CapabilityID: id, Result: StepSkipped, Reason: res.reason})
			continue
		}
		if !do(p, id, true) {
			ok = false
		}
	}
	if handled == 0 {
		r.add(Step{Path: path, Type: n.Type, Result: StepSkipped, Reason: ReasonNoTarget})
	}
	return ok
}

// areaCommand sends a light command to every light of a room the owner may
// control; each goes through the usual command path (security and PIN
// re-check, manual override, flapping, audit).
func (r *runner) areaCommand(ctx context.Context, n *Node, path string) bool {
	args, err := decodeArgs(n.Args)
	if err != nil {
		r.add(Step{Path: path, Type: n.Type, Result: StepError, Reason: ReasonInvalid, Error: err.Error()})
		return false
	}
	return r.eachLight(ctx, n, path, func(p, capID string, _ bool) bool {
		return r.command(ctx, p, n.Type, capID, devices.Command{Name: n.Name, Args: args})
	})
}

// brightnessStep raises or lowers the brightness of lights by n.Step
// percentage points, each light from its own current brightness (an off
// light counts as 0, an on light without a reported brightness as 100). Below
// 0 the light is turned off; a light that would not change is left alone.
func (r *runner) brightnessStep(ctx context.Context, n *Node, path string) bool {
	return r.eachLight(ctx, n, path, func(p, capID string, fanout bool) bool {
		return r.stepOne(ctx, p, n, capID, fanout)
	})
}

func (r *runner) stepOne(ctx context.Context, path string, n *Node, capID string, fanout bool) bool {
	st, res, ok := r.readState(ctx, capID)
	if !ok {
		s := Step{Path: path, Type: n.Type, CapabilityID: capID, Result: StepError, Reason: res.reason}
		switch res.reason {
		case ReasonUnavailable, ReasonUnknown:
			s.Result = StepUnavailable
		case ReasonNoRight, ReasonDeviceDisabled:
			s.Result = StepRefused
		}
		r.add(s)
		return false
	}
	if !r.dimmable(ctx, capID) {
		r.add(Step{Path: path, Type: n.Type, CapabilityID: capID, Result: StepSkipped, Reason: ReasonNotDimmable})
		return true
	}
	if _, reported := reportedMap(st); !reported {
		// Nothing reported: no basis to step from.
		r.add(Step{Path: path, Type: n.Type, CapabilityID: capID, Result: StepUnavailable, Reason: ReasonUnavailable})
		return false
	}
	cur := currentBrightness(st)
	next := math.Min(100, math.Max(0, cur+float64(n.Step)))
	if next == cur {
		r.add(Step{Path: path, Type: n.Type, CapabilityID: capID, Result: StepSkipped, Reason: ReasonAlreadyRight, Value: cur})
		return true
	}
	cmd := devices.Command{Name: "turn_off"}
	if next > 0 {
		cmd = devices.Command{Name: "set_brightness", Args: map[string]any{"value": next}}
	}
	return r.command(ctx, path, n.Type, capID, cmd)
}

// dimmable reports whether the capability's specification says the light can
// be dimmed: its commands include set_brightness (every light's type does)
// and its attribute dimmable is not false (a plugin states that a light only
// switches). The state does not decide: an off light reports no brightness.
func (r *runner) dimmable(ctx context.Context, capID string) bool {
	c, err := r.e.deps.Devices.GetCapability(ctx, capID)
	if err != nil {
		return false
	}
	var attrs map[string]any
	_ = json.Unmarshal(c.Attributes, &attrs)
	if d, ok := attrs["dimmable"].(bool); ok && !d {
		return false
	}
	for _, cmd := range devices.CommandsFor(c.Type, c.Attributes) {
		if cmd.Name == "set_brightness" {
			return true
		}
	}
	return false
}

// currentBrightness is the brightness (0 to 100) a light reports: 0 while
// off, the reported brightness while on, 100 for an on light that reports
// none (or null).
func currentBrightness(st devices.CapState) float64 {
	m, ok := reportedMap(st)
	if !ok {
		return 0
	}
	if on, isBool := m["on"].(bool); isBool && !on {
		return 0
	}
	if b, ok := number(m["brightness"]); ok {
		return math.Min(100, math.Max(0, math.Round(b)))
	}
	return 100
}
