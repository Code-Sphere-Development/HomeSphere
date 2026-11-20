package plugins

import (
	"slices"
	"testing"
)

// TestBaseEnvPassesTestHooks: the unisolated launcher hands the test-hook
// switch on like the isolating one (launcher.PassedEnv), nothing else.
func TestBaseEnvPassesTestHooks(t *testing.T) {
	t.Setenv("SMARTHOME_TEST_HOOKS", "1")
	t.Setenv("SMARTHOME_SECRET_SOMETHING", "x")
	env := baseEnv()
	if !slices.Contains(env, "SMARTHOME_TEST_HOOKS=1") {
		t.Fatalf("baseEnv() = %v, want SMARTHOME_TEST_HOOKS=1", env)
	}
	for _, e := range env {
		if e == "SMARTHOME_SECRET_SOMETHING=x" {
			t.Fatalf("baseEnv() leaks %s", e)
		}
	}
	t.Setenv("SMARTHOME_TEST_HOOKS", "")
	if slices.Contains(baseEnv(), "SMARTHOME_TEST_HOOKS=1") {
		t.Fatal("test hooks passed although off")
	}
}
