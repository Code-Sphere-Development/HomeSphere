package tasks

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"smarthome/internal/settings"
)

func TestSettings(t *testing.T) {
	f := newFixture(t)
	st := settings.New(f.db)
	RegisterSettings(st)
	f.st.UseSettings(st)
	ctx := context.Background()
	if v, _ := st.GetString(ctx, SettingDefaultReminderTime); v != "08:00" {
		t.Fatalf("default reminder time %q", v)
	}
	if f.st.doneVisibleDays(ctx) != 7 || f.st.historyDays(ctx) != 365 {
		t.Fatalf("defaults %d %d", f.st.doneVisibleDays(ctx), f.st.historyDays(ctx))
	}
	for key, bad := range map[string][]string{
		SettingDefaultReminderTime: {`"8:00"`, `"24:00"`, `"08:00:00"`, `""`, `8`},
		SettingDoneVisibleDays:     {`-1`, `"7"`},
		SettingHistoryDays:         {`0`},
	} {
		for _, v := range bad {
			if err := st.Check(key, json.RawMessage(v)); !errors.Is(err, settings.ErrInvalidValue) {
				t.Errorf("%s %s: %v", key, v, err)
			}
		}
	}
	if err := st.SetJSON(ctx, SettingDoneVisibleDays, json.RawMessage(`0`)); err != nil {
		t.Fatal(err)
	}
	if err := st.SetJSON(ctx, SettingHistoryDays, json.RawMessage(`30`)); err != nil {
		t.Fatal(err)
	}
	if err := st.SetJSON(ctx, SettingDefaultReminderTime, json.RawMessage(`"07:30"`)); err != nil {
		t.Fatal(err)
	}
	if f.st.doneVisibleDays(ctx) != 0 || f.st.historyDays(ctx) != 30 {
		t.Fatalf("set values %d %d", f.st.doneVisibleDays(ctx), f.st.historyDays(ctx))
	}
}
