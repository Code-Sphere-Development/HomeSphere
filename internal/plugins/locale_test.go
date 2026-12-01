package plugins

import (
	"context"
	"testing"

	"smarthome/internal/devices"
)

func (e *env) capName(t *testing.T, pluginID, extCapID string) string {
	t.Helper()
	capID, _, ok := e.capState(pluginID, extCapID)
	if !ok {
		return ""
	}
	c, err := e.reg.GetCapability(context.Background(), capID)
	if err != nil {
		t.Fatal(err)
	}
	return c.Name
}

// supervisor is the running supervisor of a plugin; a restart replaces it.
func (e *env) supervisor(id string) *supervisor {
	e.host.mu.Lock()
	defer e.host.mu.Unlock()
	return e.host.plugins[id].sup
}

func (e *env) deviceName(t *testing.T, pluginID, extDevID string) string {
	t.Helper()
	var id string
	if err := e.db.QueryRow(`SELECT device_id FROM plugin_devices WHERE plugin_id = ? AND external_device_id = ?`,
		pluginID, extDevID).Scan(&id); err != nil {
		return ""
	}
	d, err := e.reg.GetDevice(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return d.Name
}

// A change of the system language restarts the running plugins; they report
// their names in the new language, which replaces the plugin's names but not
// the administrator's own.
func TestSystemLocaleChangeRestartsPluginsAndRenames(t *testing.T) {
	e := newEnv(t, fakeSpec{id: "fake", builtin: true, env: []string{"FAKE_LOCALE=1"}})
	e.start(t)
	ctx := context.Background()
	e.waitReady(t, "fake")
	waitFor(t, "german names", func() bool {
		return e.capName(t, "fake", "cap1") == "Strom" && e.deviceName(t, "fake", "dev1") == "Falscher Schalter"
	})

	// Unchanged language: nothing restarts.
	sup := e.supervisor("fake")
	e.host.ApplyLocale(ctx)
	if e.supervisor("fake") != sup {
		t.Fatal("plugin restarted although the language did not change")
	}

	if err := e.settings.Set(ctx, SettingLocale, "en"); err != nil {
		t.Fatal(err)
	}
	e.host.ApplyLocale(ctx)
	e.waitReady(t, "fake")
	waitFor(t, "english names", func() bool {
		return e.capName(t, "fake", "cap1") == "Power" && e.deviceName(t, "fake", "dev1") == "Fake Switch"
	})
	e.waitReported(t, "fake", "cap1", devices.AvailAvailable, `{"on":false}`)

	// Renamed by the administrator: the own name stays after the next change.
	id, _, _ := e.capState("fake", "cap1")
	own := "Meine Steckdose"
	if err := e.reg.UpdateCapability(ctx, id, devices.CapabilityPatch{Name: &own}); err != nil {
		t.Fatal(err)
	}
	if err := e.settings.Set(ctx, SettingLocale, "de"); err != nil {
		t.Fatal(err)
	}
	e.host.ApplyLocale(ctx)
	e.waitReady(t, "fake")
	waitFor(t, "german device name", func() bool { return e.deviceName(t, "fake", "dev1") == "Falscher Schalter" })
	if got := e.capName(t, "fake", "cap1"); got != own {
		t.Fatalf("own capability name = %q", got)
	}
}

// A setting that cannot be read does not restart plugins (no fallback guess).
func TestSystemLocaleReadErrorKeepsPluginsRunning(t *testing.T) {
	e := newEnv(t, fakeSpec{id: "fake", builtin: true, env: []string{"FAKE_LOCALE=1"}})
	e.start(t)
	ctx := context.Background()
	e.waitReady(t, "fake")
	if err := e.settings.Set(ctx, SettingLocale, "en"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.Exec(`UPDATE settings SET value = '5' WHERE key = ?`, SettingLocale); err != nil {
		t.Fatal(err)
	}
	e.settings.Reload()
	sup := e.supervisor("fake")
	e.host.ApplyLocale(ctx)
	if e.supervisor("fake") != sup {
		t.Fatal("plugin restarted although the language could not be read")
	}
	// The same language again, now readable: the pending change applies.
	if err := e.settings.Set(ctx, SettingLocale, "en"); err != nil {
		t.Fatal(err)
	}
	e.host.ApplyLocale(ctx)
	waitFor(t, "english name", func() bool { return e.capName(t, "fake", "cap1") == "Power" })
}

// A stopped host is not restarted by a language change.
func TestSystemLocaleChangeAfterStopDoesNothing(t *testing.T) {
	e := newEnv(t, fakeSpec{id: "fake", builtin: true})
	e.start(t)
	ctx := context.Background()
	e.waitReady(t, "fake")
	e.host.Stop()
	if err := e.settings.Set(ctx, SettingLocale, "en"); err != nil {
		t.Fatal(err)
	}
	e.host.ApplyLocale(ctx)
	if e.supervisor("fake") != nil {
		t.Fatal("plugin supervised after the host was stopped")
	}
}

// A disabled plugin is not started by a language change.
func TestSystemLocaleChangeLeavesDisabledPluginsStopped(t *testing.T) {
	e := newEnv(t, fakeSpec{id: "fake", builtin: true})
	e.start(t)
	ctx := context.Background()
	e.waitReady(t, "fake")
	if err := e.host.Disable(ctx, "fake"); err != nil {
		t.Fatal(err)
	}
	if err := e.settings.Set(ctx, SettingLocale, "en"); err != nil {
		t.Fatal(err)
	}
	e.host.ApplyLocale(ctx)
	if s := e.status(t, "fake"); s.Enabled || s.Status != StatusDisabled {
		t.Fatalf("status %+v", s)
	}
}
