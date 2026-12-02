package api

import (
	"errors"
	"fmt"
	"testing"

	"smarthome/internal/devices"
	"smarthome/internal/plugins"
)

// A failed plugin action names its error in the audit log: the plugin's
// code (never its message), or the kind of failure on the core's side.
func TestActionErrorCode(t *testing.T) {
	cases := []struct {
		err  error
		want string
	}{
		{&plugins.PluginError{PluginID: "dreame", Code: "login_failed", Message: "secret detail"}, "plugin_login_failed"},
		{fmt.Errorf("wrapped: %w", &plugins.PluginError{Code: "verification_required"}), "plugin_verification_required"},
		{&plugins.PluginError{Code: "bad code with spaces"}, CodePluginError},
		{&plugins.PluginError{Code: "timeout"}, "plugin_timeout"}, // never the core's "timeout"
		{plugins.ErrTimeout, "timeout"},
		{devices.ErrUnavailable, "unavailable"},
		{plugins.ErrInvalidReply, "invalid_reply"},
		{errors.New("boom"), "internal"},
	}
	for _, c := range cases {
		if got := actionErrorCode(c.err); got != c.want {
			t.Errorf("%v: got %q want %q", c.err, got, c.want)
		}
	}
}
