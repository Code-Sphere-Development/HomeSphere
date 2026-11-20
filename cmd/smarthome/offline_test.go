package main

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"smarthome/internal/app"
	"smarthome/internal/identity"
	"smarthome/internal/paths"
	"smarthome/internal/plugins"
	"smarthome/internal/store"
)

// initialised returns a data directory as serve leaves it after the first
// start and the setup: migrated database with the default dashboards and
// one administrator named admin.
func initialised(t *testing.T, admin string) paths.Layout {
	t.Helper()
	l := paths.New(t.TempDir())
	a, err := app.New(app.Config{Layout: l, Launcher: plugins.ExecLauncher{}})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(l.DB())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := identity.NewService(db, nil).CreateUser(context.Background(),
		identity.NewUser{Username: admin, Password: "korrekt-pferd-batterie", IsAdmin: true}); err != nil {
		t.Fatal(err)
	}
	return l
}

// TestImportIntoServeInitialisedDataDir: "smarthome export" of one
// installation, "smarthome import" into another freshly set up one.
func TestImportIntoServeInitialisedDataDir(t *testing.T) {
	src := initialised(t, "anna")
	db, err := store.Open(src.DB())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO areas (id, name, position, created_at) VALUES ('01AREAKUECHE', 'Küche', 0, '')`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	out := filepath.Join(t.TempDir(), "cfg")
	pluginDir := t.TempDir()
	if err := export([]string{"--data-dir", src.Root, "--plugin-dir", pluginDir, out}); err != nil {
		t.Fatal(err)
	}
	dst := initialised(t, "setup")
	if err := importConfig([]string{out, "--dry-run", "--data-dir", dst.Root, "--plugin-dir", pluginDir}); err != nil {
		t.Fatalf("dry run: %v", err)
	}
	if err := importConfig([]string{out, "--data-dir", dst.Root, "--plugin-dir", pluginDir}); err != nil {
		t.Fatalf("import: %v", err)
	}
	db, err = store.Open(dst.DB())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var areas, users, defaults int
	if err := db.QueryRow(`SELECT COUNT(*) FROM areas WHERE id = '01AREAKUECHE'`).Scan(&areas); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&users); err != nil {
		t.Fatal(err)
	}
	// The source's defaults replaced the target's (one per template).
	if err := db.QueryRow(`SELECT COUNT(*) FROM dashboards WHERE template IS NOT NULL`).Scan(&defaults); err != nil {
		t.Fatal(err)
	}
	if areas != 1 || users != 2 || defaults != 5 {
		t.Fatalf("areas %d users %d template dashboards %d", areas, users, defaults)
	}
}

// TestImportRefusedWhileServing: a running server holds core/serve.lock;
// "smarthome import" refuses to apply changes then (a dry run is fine),
// and works again once the server has stopped.
func TestImportRefusedWhileServing(t *testing.T) {
	src := initialised(t, "anna")
	out := filepath.Join(t.TempDir(), "cfg")
	pluginDir := t.TempDir()
	if err := export([]string{"--data-dir", src.Root, "--plugin-dir", pluginDir, out}); err != nil {
		t.Fatal(err)
	}
	dst := initialised(t, "setup")
	release, err := acquireServeLock(dst)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := acquireServeLock(dst); !errors.Is(err, errServerRunning) {
		t.Fatalf("second lock: %v, want errServerRunning", err)
	}
	if err := importConfig([]string{out, "--data-dir", dst.Root, "--plugin-dir", pluginDir}); !errors.Is(err, errServerRunning) {
		t.Fatalf("import while serving: %v, want errServerRunning", err)
	}
	if err := importConfig([]string{out, "--dry-run", "--data-dir", dst.Root, "--plugin-dir", pluginDir}); err != nil {
		t.Fatalf("dry run while serving: %v", err)
	}
	release()
	if err := importConfig([]string{out, "--data-dir", dst.Root, "--plugin-dir", pluginDir}); err != nil {
		t.Fatalf("import after stop: %v", err)
	}
}
