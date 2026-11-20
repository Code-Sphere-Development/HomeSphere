package launcher

import (
	"slices"
	"testing"
)

// TestPassedEnv: only SMARTHOME_TEST_HOOKS=1 is handed on to the launcher
// and the plugins; any other value (or none) hands on nothing.
func TestPassedEnv(t *testing.T) {
	for _, tc := range []struct {
		value string
		set   bool
		want  []string
	}{
		{set: false, want: nil},
		{value: "1", set: true, want: []string{"SMARTHOME_TEST_HOOKS=1"}},
		{value: "0", set: true, want: nil},
		{value: "yes", set: true, want: nil},
	} {
		if tc.set {
			t.Setenv(EnvTestHooks, tc.value)
		} else {
			t.Setenv(EnvTestHooks, "")
		}
		if got := PassedEnv(); !slices.Equal(got, tc.want) {
			t.Errorf("%q: PassedEnv() = %v, want %v", tc.value, got, tc.want)
		}
	}
}
