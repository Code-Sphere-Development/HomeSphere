package helpers

import (
	"context"
	"fmt"
	"strings"

	"smarthome/internal/devices"
)

// Dispatch applies a command to the helper capability extCapID (the
// plugin-side half of devices.Dispatcher for plugin "helpers"): turn_on,
// turn_off and toggle for switch modes, select_option for select modes,
// set_value for numbers, select_option (active, paused, idle) for timers. The
// new value is persisted and reported back, so Execute's desired state is
// confirmed at once.
func (s *Service) Dispatch(ctx context.Context, extCapID string, cmd devices.Command) error {
	if id, ok := strings.CutPrefix(extCapID, extTimerPrefix); ok {
		return s.dispatchTimer(ctx, id, cmd) // takes the lock itself
	}
	if id, ok := strings.CutPrefix(extCapID, extNumberPrefix); ok {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.dispatchNumber(ctx, id, cmd)
	}
	id, ok := strings.CutPrefix(extCapID, extModePrefix)
	if !ok {
		return fmt.Errorf("%w: unknown helper capability %q", devices.ErrNotFound, extCapID)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	m, err := s.mode(ctx, id)
	if err != nil {
		return err
	}
	switch {
	case m.Kind == KindSwitch && cmd.Name == "turn_on":
		m.On = true
	case m.Kind == KindSwitch && cmd.Name == "turn_off":
		m.On = false
	case m.Kind == KindSwitch && cmd.Name == "toggle":
		m.On = !m.On
	case m.Kind == KindSelect && cmd.Name == "select_option":
		o, _ := cmd.Args["option"].(string)
		i := indexOption(m.Options, o)
		if i < 0 {
			return invalid("option %q is not offered by mode %q", o, m.Name)
		}
		m.Option = m.Options[i]
	default:
		return invalid("mode %q (%s) does not accept %q", m.Name, m.Kind, cmd.Name)
	}
	if err := s.store(ctx, m); err != nil {
		return err
	}
	return s.reg.ApplyStateFromPlugin(ctx, devices.HelpersPluginID, extCapID, devices.AvailAvailable, "", m.stateJSON(), s.now())
}

// router sends commands for plugin "helpers" to the helpers service and all
// others to the plugin host.
type router struct {
	helpers *Service
	plugins devices.Dispatcher
}

// NewDispatcher wraps the plugin dispatcher: capabilities of the core's
// helper source go to svc, everything else to plugins.
func NewDispatcher(svc *Service, plugins devices.Dispatcher) devices.Dispatcher {
	return router{helpers: svc, plugins: plugins}
}

func (r router) Dispatch(ctx context.Context, pluginID, extCapID string, cmd devices.Command) error {
	if pluginID == devices.HelpersPluginID {
		return r.helpers.Dispatch(ctx, extCapID, cmd)
	}
	return r.plugins.Dispatch(ctx, pluginID, extCapID, cmd)
}
