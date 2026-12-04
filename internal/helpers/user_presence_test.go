package helpers

import (
	"context"
	"errors"
	"testing"

	"smarthome/internal/devices"
	"smarthome/internal/identity"
)

func (f *fixture) userID(t *testing.T, username, display string) string {
	t.Helper()
	u, err := f.ident.CreateUser(context.Background(), identity.NewUser{Username: username, DisplayName: display, Kind: identity.KindPerson})
	if err != nil {
		t.Fatal(err)
	}
	return u.ID
}

// phone registers a mobile_app device of the user (as internal/mobile does)
// and returns its device ID and presence capability.
func (f *fixture) phone(t *testing.T, userID, appID string) (deviceID, capID string) {
	t.Helper()
	deviceID = "phone-" + appID
	if err := f.reg.UpsertFromPlugin(context.Background(), devices.MobileAppPluginID, devices.PluginDevice{
		ExternalID: deviceID, Name: "iPhone",
		Capabilities: []devices.PluginCapability{{ExternalID: deviceID + ":presence", Key: "presence", Name: "Anwesenheit",
			Type: devices.CapBinarySensor, DisplayHint: "presence"}},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec(`INSERT INTO mobile_devices (id, user_id, app_id, name, token_hash, created_at) VALUES (?,?,?,?,?,'2026-01-01T00:00:00Z')`,
		deviceID, userID, appID, "iPhone", "hash-"+appID); err != nil {
		t.Fatal(err)
	}
	if err := f.db.QueryRow(`SELECT capability_id FROM capability_sources WHERE plugin_id = ? AND external_capability_id = ?`,
		devices.MobileAppPluginID, deviceID+":presence").Scan(&capID); err != nil {
		t.Fatal(err)
	}
	return deviceID, capID
}

// A user's presence is created on first use, named after the user and keeps
// its external capability ID (person:<id>) over changes and renames.
func TestUserPresenceNamedAfterUserAndStable(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	uid := f.userID(t, "anna", "Anna Beispiel")
	bin := f.source(t, "bin", devices.CapBinarySensor)

	p, err := f.svc.UserPresence(ctx, uid)
	if err != nil || p.ID != "" || p.DebounceSeconds != DefaultDebounceSeconds || len(p.Sources) != 0 {
		t.Fatalf("no presence yet: %+v %v", p, err)
	}
	// Nothing to follow: nothing is created.
	if p, err = f.svc.SetUserPresence(ctx, systemActor, uid, UserPresencePatch{Sources: &[]string{}}); err != nil || p.ID != "" {
		t.Fatalf("empty set: %+v %v", p, err)
	}
	p, err = f.svc.SetUserPresence(ctx, systemActor, uid, UserPresencePatch{Sources: &[]string{bin}, DebounceSeconds: intp(60)})
	if err != nil || p.ID == "" || p.Name != "Anna Beispiel" || p.UserID != uid || p.DebounceSeconds != 60 {
		t.Fatalf("create: %+v %v", p, err)
	}
	ext := personExt(p.ID)
	if c := f.capExt(t, ext); c == "" {
		t.Fatal("no capability")
	}
	again, err := f.svc.SetUserPresence(ctx, systemActor, uid, UserPresencePatch{DebounceSeconds: intp(120)})
	if err != nil || again.ID != p.ID || again.DebounceSeconds != 120 || len(again.Sources) != 1 {
		t.Fatalf("update: %+v %v", again, err)
	}
	// Renaming the user renames the presence with the next resync.
	if _, err := f.db.Exec(`UPDATE users SET display_name = 'Anna Neu' WHERE id = ?`, uid); err != nil {
		t.Fatal(err)
	}
	f.svc.mu.Lock()
	f.svc.resync(ctx)
	f.svc.mu.Unlock()
	if got, _ := f.svc.UserPresence(ctx, uid); got.Name != "Anna Neu" || got.ID != p.ID {
		t.Fatalf("after rename: %+v", got)
	}
	var capName string
	if err := f.db.QueryRow(`SELECT name FROM capabilities WHERE id = ?`, f.capExt(t, ext)).Scan(&capName); err != nil || capName != "Anna Neu" {
		t.Fatalf("capability name %q %v", capName, err)
	}
	// A second presence for the same user is refused.
	if _, err := f.svc.CreatePerson(ctx, systemActor, PersonInput{UserID: uid}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("second presence: %v", err)
	}
	// A legacy person can be linked to a user without a presence; it keeps its ID.
	legacy := f.person(t, "Gast", nil, bin)
	other := f.userID(t, "bob", "Bob")
	name := "ignored"
	got, err := f.svc.UpdatePerson(ctx, systemActor, legacy.ID, PersonPatch{UserID: &other, Name: &name})
	if err != nil || got.ID != legacy.ID || got.Name != "Bob" || len(got.Sources) != 1 {
		t.Fatalf("assign legacy person: %+v %v", got, err)
	}
}

// A phone registered by the user counts for the user's presence on its own;
// it cannot be removed by hand and is gone with the phone.
func TestUserPresencePhoneIsAutomaticSource(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	uid := f.userID(t, "anna", "Anna")
	bin := f.source(t, "bin", devices.CapBinarySensor)
	_, phoneCap := f.phone(t, uid, "app-1")
	if err := f.svc.EnsureUserPresence(ctx, uid); err != nil {
		t.Fatal(err)
	}
	p, err := f.svc.UserPresence(ctx, uid)
	if err != nil || p.ID == "" || len(p.AutoSources) != 1 || p.AutoSources[0] != phoneCap {
		t.Fatalf("phone is a source: %+v %v", p, err)
	}
	// Setting sources by hand keeps the phone and does not store it twice.
	got, err := f.svc.SetUserPresence(ctx, systemActor, uid, UserPresencePatch{Sources: &[]string{bin, phoneCap}})
	if err != nil || len(got.Sources) != 2 || len(got.AutoSources) != 1 {
		t.Fatalf("manual + auto: %+v %v", got, err)
	}
	var n int
	if err := f.db.QueryRow(`SELECT COUNT(*) FROM helper_person_sources WHERE person_id = ?`, p.ID).Scan(&n); err != nil || n != 1 {
		t.Fatalf("stored sources %d %v", n, err)
	}
	got, err = f.svc.SetUserPresence(ctx, systemActor, uid, UserPresencePatch{Sources: &[]string{}})
	if err != nil || len(got.Sources) != 1 || got.Sources[0] != phoneCap {
		t.Fatalf("phone cannot be removed by hand: %+v %v", got, err)
	}
	// The phone drives the presence.
	f.set(t, "bin", devices.AvailAvailable, `{"on":false}`)
	if err := f.reg.ApplyStateFromPlugin(ctx, devices.MobileAppPluginID, "phone-app-1:presence", devices.AvailAvailable, "", []byte(`{"on":true}`), f.clock.Now()); err != nil {
		t.Fatal(err)
	}
	f.waitPerson(t, p, `{"on":true}`)
	// Removing the phone removes the source.
	if _, err := f.db.Exec(`DELETE FROM mobile_devices WHERE id = 'phone-app-1'`); err != nil {
		t.Fatal(err)
	}
	if err := f.reg.RemoveFromPlugin(ctx, devices.MobileAppPluginID, "phone-app-1"); err != nil {
		t.Fatal(err)
	}
	after, _ := f.svc.UserPresence(ctx, uid)
	if len(after.AutoSources) != 0 || len(after.Sources) != 0 {
		t.Fatalf("after removing the phone: %+v", after)
	}
}

// Users that registered a phone before presence belonged to users get their
// presence at the next start; unassigned persons are kept as they are.
func TestStartBackfillsPresenceOfUsersWithPhones(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	uid := f.userID(t, "anna", "Anna")
	f.phone(t, uid, "app-1")
	legacy := f.person(t, "Gast", nil)
	f.svc.Close()
	svc := f.newService()
	if err := svc.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer svc.Close()
	p, err := svc.UserPresence(ctx, uid)
	if err != nil || p.ID == "" || len(p.AutoSources) != 1 {
		t.Fatalf("backfilled: %+v %v", p, err)
	}
	if g, err := svc.Person(ctx, legacy.ID); err != nil || g.UserID != "" || g.Name != "Gast" {
		t.Fatalf("legacy person kept: %+v %v", g, err)
	}
}
