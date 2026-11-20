package app

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"smarthome/internal/audit"
	"smarthome/internal/backup"
	"smarthome/internal/health"
	"smarthome/internal/paths"
	"smarthome/internal/plugins"
	"smarthome/internal/secrets"
)

// TestRestoreRestartsAndAppliesAtStart: a staged restore ends Run with
// ErrRestart; the next New applies it before migrating and audits it.
func TestRestoreRestartsAndAppliesAtStart(t *testing.T) {
	layout := paths.New(shortTempDir(t))
	ctx := context.Background()
	a, err := New(Config{Layout: layout, Launcher: plugins.ExecLauncher{}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.devices.CreateArea(ctx, "Vorher"); err != nil {
		t.Fatal(err)
	}
	info, err := a.backup.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.devices.CreateArea(ctx, "Nachher"); err != nil {
		t.Fatal(err)
	}
	if err := a.backup.StageBackup(info.Name); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	a.cfg.Listener = ln
	done := make(chan error, 1)
	go func() { done <- a.Run(context.Background()) }()
	a.requestRestart()
	select {
	case err := <-done:
		if !errors.Is(err, ErrRestart) {
			t.Fatalf("Run = %v, want ErrRestart", err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("app did not stop")
	}

	b, err := New(Config{Layout: layout, Launcher: plugins.ExecLauncher{}})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	areas, err := b.devices.ListAreas(ctx)
	if err != nil || len(areas) != 1 || areas[0].Name != "Vorher" {
		t.Fatalf("areas after restore: %+v %v", areas, err)
	}
	list, _, err := b.audit.List(ctx, audit.Filter{})
	if err != nil || len(list) == 0 || list[0].Action != "backup.restore_applied" {
		t.Fatalf("restore not audited: %+v %v", list, err)
	}
	pre, _ := filepath.Glob(filepath.Join(layout.Backups(), "pre-restore-*.db"))
	if len(pre) != 1 {
		t.Fatalf("pre-restore copies %v", pre)
	}
}

// TestUnreadableSecretsReported: a database whose secrets were sealed
// with another key starts and shows secrets_unreadable.
func TestUnreadableSecretsReported(t *testing.T) {
	layout := paths.New(shortTempDir(t))
	a, err := New(Config{Layout: layout, Launcher: plugins.ExecLauncher{}})
	if err != nil {
		t.Fatal(err)
	}
	other, err := secrets.LoadOrCreate(filepath.Join(t.TempDir(), "other.key"))
	if err != nil {
		t.Fatal(err)
	}
	sealed, _ := other.Seal([]byte(`"pw"`))
	if _, err := a.db.Exec(`INSERT INTO plugins (id, secret_fields, updated_at) VALUES ('hass', ?, '')`,
		`{"/token":"`+sealed+`"}`); err != nil {
		t.Fatal(err)
	}
	a.Close()
	b, err := New(Config{Layout: layout, Launcher: plugins.ExecLauncher{}})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if err := b.health.Check(context.Background()); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, p := range b.health.Snapshot().Problems {
		if p.Kind == health.KindSecretsUnreadable && p.Severity == health.SeverityProblem {
			found = true
		}
	}
	if !found {
		t.Fatalf("problems %+v", b.health.Snapshot().Problems)
	}
}

// TestOfflineExportImport: "smarthome export" and "smarthome import"
// against a stopped server's database.
func TestOfflineExportImport(t *testing.T) {
	layout := paths.New(shortTempDir(t))
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "export")
	if err := Export(ctx, layout, nil, dir); err == nil {
		t.Fatal("export without database succeeded")
	}
	a, err := New(Config{Layout: layout, Launcher: plugins.ExecLauncher{}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.devices.CreateArea(ctx, "Küche"); err != nil {
		t.Fatal(err)
	}
	a.Close()
	if err := Export(ctx, layout, nil, dir); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "areas.yaml"))
	if err != nil || !strings.Contains(string(raw), "Küche") {
		t.Fatalf("areas.yaml %s %v", raw, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "areas.yaml"), []byte(strings.ReplaceAll(string(raw), "Küche", "Wohnküche")), 0o600); err != nil {
		t.Fatal(err)
	}
	changes, err := Import(ctx, layout, nil, dir, true)
	if err != nil {
		t.Fatal(err)
	}
	if n := backup.Summarize(changes); n[backup.ActionUpdate] != 1 {
		t.Fatalf("dry run %v", changes)
	}
	if _, err := Import(ctx, layout, nil, dir, false); err != nil {
		t.Fatal(err)
	}
	b, err := New(Config{Layout: layout, Launcher: plugins.ExecLauncher{}})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	areas, _ := b.devices.ListAreas(ctx)
	if len(areas) != 1 || areas[0].Name != "Wohnküche" {
		t.Fatalf("areas %+v", areas)
	}
	list, _, _ := b.audit.List(ctx, audit.Filter{})
	actions := map[string]int{}
	for _, e := range list {
		actions[e.Action]++
	}
	if actions["config.export"] != 1 || actions["config.import"] != 1 {
		t.Fatalf("audit %v", actions)
	}
}

// TestStageRestoreOffline: "smarthome restore" checks and stages a file.
func TestStageRestoreOffline(t *testing.T) {
	layout := paths.New(shortTempDir(t))
	a, err := New(Config{Layout: layout, Launcher: plugins.ExecLauncher{}})
	if err != nil {
		t.Fatal(err)
	}
	info, err := a.backup.Create(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	a.Close()
	bad := filepath.Join(t.TempDir(), "bad.db")
	if err := os.WriteFile(bad, []byte("nope"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := StageRestore(layout, bad); !errors.Is(err, backup.ErrInvalidBackup) {
		t.Fatalf("bad file: %v", err)
	}
	if err := StageRestore(layout, filepath.Join(layout.Backups(), info.Name)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(layout.RestorePending()); err != nil {
		t.Fatal(err)
	}
}
