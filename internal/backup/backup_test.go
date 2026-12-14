package backup

import (
	"bytes"
	"compress/gzip"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"smarthome/internal/health"
	"smarthome/internal/identity"
	"smarthome/internal/paths"
	"smarthome/internal/plugins"
	"smarthome/internal/secrets"
	"smarthome/internal/settings"
	"smarthome/internal/store"
)

func TestMain(m *testing.M) {
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
	os.Exit(m.Run())
}

// clock is a settable clock.
type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// fixture is a migrated database in a fresh data directory with a backup
// service on a fake clock.
type fixture struct {
	t        *testing.T
	layout   paths.Layout
	db       *store.DB
	settings *settings.Service
	clock    *clock
	svc      *Service
	box      *secrets.Box
}

// hassSchema is the configuration schema of the test "hass" plugin.
const hassSchema = `{"type":"object","properties":{"url":{"type":"string"},"token":{"type":"string","format":"password"},
"options":{"type":"object"}},"required":["url"],"additionalProperties":false}`

// pluginDir writes the manifests of the test plugins hass (with a secret
// field) and simulator (no schema) and returns their directory.
func pluginDir(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	for id, schema := range map[string]string{"hass": hassSchema, "simulator": ""} {
		dir := filepath.Join(root, id)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		m := fmt.Sprintf("id: %s\nname: {de: %s, en: %s}\nversion: 1.0.0\nprotocol: 1\nexecutable: bin\n", id, id, id)
		if schema != "" {
			m += "config_schema: schema.json\n"
			if err := os.WriteFile(filepath.Join(dir, "schema.json"), []byte(schema), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		for name, body := range map[string]string{"plugin.yaml": m, "bin": "#!/bin/sh\n"} {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o755); err != nil {
				t.Fatal(err)
			}
		}
	}
	return root
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	l := paths.New(t.TempDir())
	if err := os.MkdirAll(l.Backups(), 0o700); err != nil {
		t.Fatal(err)
	}
	db := openDB(t, l.DB())
	st := newSettings(db)
	c := &clock{t: time.Date(2026, 11, 20, 3, 30, 0, 0, time.UTC)}
	box, err := secrets.LoadOrCreate(l.SecretKey())
	if err != nil {
		t.Fatal(err)
	}
	codec := plugins.NewConfigCodec(plugins.Discover([]string{pluginDir(t)}), box)
	svc := New(Config{DB: db, Layout: l, Settings: st, Plugins: codec, Now: c.now, Location: time.UTC})
	return &fixture{t: t, layout: l, db: db, settings: st, clock: c, svc: svc, box: box}
}

func openDB(t *testing.T, path string) *store.DB {
	t.Helper()
	db, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := store.Migrate(db); err != nil {
		t.Fatal(err)
	}
	return db
}

func newSettings(db *store.DB) *settings.Service {
	st := settings.New(db)
	RegisterSettings(st)
	identity.RegisterSettings(st)
	return st
}

// gunzipBytes returns the unpacked content of gzip data.
func gunzipBytes(t *testing.T, raw []byte) []byte {
	t.Helper()
	zr, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	out, err := io.ReadAll(zr)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// plainCopy returns path, or for a .gz file the path of an unpacked copy.
func plainCopy(t *testing.T, path string) string {
	t.Helper()
	if !strings.HasSuffix(path, ".gz") {
		return path
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "plain.db")
	if err := os.WriteFile(out, gunzipBytes(t, raw), 0o600); err != nil {
		t.Fatal(err)
	}
	return out
}

func names(list []Info) []string {
	out := make([]string, len(list))
	for i, b := range list {
		out[i] = b.Name
	}
	return out
}

func TestBackupIsConsistentWhileWriting(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	if _, err := f.db.Exec(`CREATE TABLE load (n INTEGER PRIMARY KEY, v TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	stop := make(chan struct{})
	var written atomic.Int64
	var wg sync.WaitGroup
	wg.Go(func() {
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			err := f.db.Tx(ctx, func(tx *sql.Tx) error {
				for j := 0; j < 20; j++ {
					if _, err := tx.Exec(`INSERT INTO load (v) VALUES (?)`, strings.Repeat("x", 200)); err != nil {
						return err
					}
				}
				return nil
			})
			if err != nil {
				t.Error(err)
				return
			}
			written.Add(20)
		}
	})
	for written.Load() < 200 {
		time.Sleep(time.Millisecond)
	}
	info, err := f.svc.Create(ctx)
	close(stop)
	wg.Wait()
	if err != nil {
		t.Fatal(err)
	}
	if info.Name != "smarthome-20261120-033000.db.gz" {
		t.Fatalf("name %q", info.Name)
	}
	path := filepath.Join(f.layout.Backups(), info.Name)
	plain := plainCopy(t, path)
	if err := Validate(plain); err != nil {
		t.Fatalf("backup invalid: %v", err)
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %o", fi.Mode().Perm())
	}
	b := openDB(t, plain)
	var n int
	if err := b.QueryRow(`SELECT COUNT(*) FROM load`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	// Whole transactions only: the snapshot never sees half of one.
	if n == 0 || n%20 != 0 {
		t.Fatalf("backup has %d rows", n)
	}
	for _, tmp := range []string{path + ".tmp", path + ".vacuum.tmp"} {
		if _, err := os.Stat(tmp); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("temporary file left: %v", err)
		}
	}
}

func TestBackupRetentionKeepsSeven(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	var all []string
	for i := 0; i < 9; i++ {
		info, err := f.svc.Create(ctx)
		if err != nil {
			t.Fatal(err)
		}
		all = append(all, info.Name)
		f.clock.add(24 * time.Hour)
	}
	// A pre-restore copy is not subject to retention.
	pre := filepath.Join(f.layout.Backups(), "pre-restore-20261101-000000.db")
	if err := os.WriteFile(pre, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	list, err := f.svc.List()
	if err != nil {
		t.Fatal(err)
	}
	got := names(list)
	want := []string{all[8], all[7], all[6], all[5], all[4], all[3], all[2], "pre-restore-20261101-000000.db"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("got %v\nwant %v", got, want)
	}
	if list[0].Kind != KindBackup || list[7].Kind != KindPreRestore {
		t.Errorf("kinds %q %q", list[0].Kind, list[7].Kind)
	}
	last, ok := f.svc.LastBackup(ctx)
	if !ok || !last.Equal(time.Date(2026, 11, 28, 3, 30, 0, 0, time.UTC)) {
		t.Errorf("LastBackup %v %v", last, ok)
	}

	if err := f.settings.Set(ctx, SettingKeep, 2); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Create(ctx); err != nil {
		t.Fatal(err)
	}
	list, _ = f.svc.List()
	if len(list) != 3 { // two backups and the pre-restore copy
		t.Fatalf("after keep=2: %v", names(list))
	}
}

func TestBackupNamesAreValidated(t *testing.T) {
	f := newFixture(t)
	for _, name := range []string{"../smarthome.db", "smarthome.db", "smarthome-20261120-033000.db/../../x",
		"smarthome-2026112-033000.db", "/etc/passwd", "secret.key"} {
		if err := f.svc.Delete(name); !errors.Is(err, ErrInvalidName) {
			t.Errorf("Delete(%q) = %v", name, err)
		}
		if _, _, err := f.svc.Open(name); !errors.Is(err, ErrInvalidName) {
			t.Errorf("Open(%q) = %v", name, err)
		}
		if err := f.svc.StageBackup(name); !errors.Is(err, ErrInvalidName) {
			t.Errorf("StageBackup(%q) = %v", name, err)
		}
	}
	if err := f.svc.Delete("smarthome-20261120-033000.db"); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing backup: %v", err)
	}
	if _, err := f.svc.Create(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Create(context.Background()); !errors.Is(err, ErrExists) {
		t.Errorf("second backup in the same second: %v", err)
	}
	if err := f.svc.Delete("smarthome-20261120-033000.db.gz"); err != nil {
		t.Fatal(err)
	}
}

// seedMarker writes a marker row the test can find after a restore.
func seedMarker(t *testing.T, db *store.DB, value string) {
	t.Helper()
	if _, err := db.Exec(`INSERT INTO settings (key, value) VALUES ('marker', ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, value); err != nil {
		t.Fatal(err)
	}
}

func marker(t *testing.T, path string) string {
	t.Helper()
	path = plainCopy(t, path)
	db, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var v string
	if err := db.QueryRow(`SELECT value FROM settings WHERE key = 'marker'`).Scan(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestRestoreReplacesAndKeepsPreRestoreCopy(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	seedMarker(t, f.db, `"old"`)
	info, err := f.svc.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	seedMarker(t, f.db, `"current"`)
	if err := f.svc.StageBackup(info.Name); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(f.layout.RestorePending()); err != nil {
		t.Fatalf("not staged: %v", err)
	}
	f.db.Close() // the core has stopped (exit code 75)

	applied, err := ApplyPendingRestore(f.layout, time.Date(2026, 11, 21, 8, 0, 0, 0, time.UTC))
	if err != nil || !applied {
		t.Fatalf("ApplyPendingRestore = %v, %v", applied, err)
	}
	if got := marker(t, f.layout.DB()); got != `"old"` {
		t.Fatalf("restored marker %s", got)
	}
	pre := filepath.Join(f.layout.Backups(), "pre-restore-20261121-080000.db.gz")
	if got := marker(t, pre); got != `"current"` {
		t.Fatalf("pre-restore copy marker %s", got)
	}
	if _, err := os.Stat(f.layout.RestorePending()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("staged file left: %v", err)
	}
	// Nothing staged: nothing happens.
	if applied, err := ApplyPendingRestore(f.layout, time.Now()); err != nil || applied {
		t.Fatalf("second ApplyPendingRestore = %v, %v", applied, err)
	}
}

func TestRestoreFromUpload(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	seedMarker(t, f.db, `"uploaded"`)
	info, err := f.svc.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(f.layout.Backups(), info.Name))
	if err != nil {
		t.Fatal(err)
	}
	if err := f.svc.StageUpload(bytes.NewReader(raw)); err != nil {
		t.Fatal(err)
	}
	if got := marker(t, f.layout.RestorePending()); got != `"uploaded"` {
		t.Fatalf("staged marker %s", got)
	}
	left, _ := filepath.Glob(filepath.Join(f.layout.Core(), "restore-upload-*"))
	if len(left) != 0 {
		t.Fatalf("temporary upload files left: %v", left)
	}
}

func TestRestoreRejectsCorruptFile(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	info, err := f.svc.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	good, err := os.ReadFile(plainCopy(t, filepath.Join(f.layout.Backups(), info.Name)))
	if err != nil {
		t.Fatal(err)
	}

	corrupt := bytes.Clone(good)
	// Overwrite pages behind the header: the header is fine, the content is not.
	for i := 4096; i < len(corrupt) && i < 4096*6; i++ {
		corrupt[i] = 0xA5
	}

	newer := filepath.Join(t.TempDir(), "newer.db")
	if err := os.WriteFile(newer, good, 0o600); err != nil {
		t.Fatal(err)
	}
	ndb, err := store.Open(newer)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ndb.Exec(`INSERT INTO schema_migrations (version, applied_at) VALUES ('9999_future.sql', '')`); err != nil {
		t.Fatal(err)
	}
	ndb.Close()
	newerRaw, err := os.ReadFile(newer)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(newer + "-wal"); err == nil {
		t.Fatal("test database kept a WAL")
	}

	cases := map[string][]byte{
		"empty":      {},
		"not sqlite": []byte("PK\x03\x04 this is a zip, not a database"),
		"truncated":  good[:len(good)/2],
		"corrupt":    corrupt,
		"newer":      newerRaw,
	}
	for name, raw := range cases {
		t.Run(name, func(t *testing.T) {
			err := f.svc.StageUpload(bytes.NewReader(raw))
			if !errors.Is(err, ErrInvalidBackup) {
				t.Fatalf("StageUpload = %v", err)
			}
			if _, err := os.Stat(f.layout.RestorePending()); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("rejected file staged: %v", err)
			}
		})
	}

	// A file staged by hand that is broken is set aside at start, the
	// current database stays.
	seedMarker(t, f.db, `"kept"`)
	f.db.Close()
	if err := os.WriteFile(f.layout.RestorePending(), corrupt, 0o600); err != nil {
		t.Fatal(err)
	}
	applied, err := ApplyPendingRestore(f.layout, time.Now())
	if err != nil || applied {
		t.Fatalf("ApplyPendingRestore = %v, %v", applied, err)
	}
	if got := marker(t, f.layout.DB()); got != `"kept"` {
		t.Fatalf("database replaced: %s", got)
	}
	if _, err := os.Stat(f.layout.RestorePending() + ".rejected"); err != nil {
		t.Fatalf("rejected file not set aside: %v", err)
	}
}

func TestUploadSizeLimit(t *testing.T) {
	f := newFixture(t)
	f.svc.maxUpload = 1024
	err := f.svc.StageUpload(bytes.NewReader(make([]byte, 2048)))
	if !errors.Is(err, ErrTooLarge) {
		t.Fatalf("StageUpload = %v", err)
	}
}

func TestNextRun(t *testing.T) {
	loc := time.FixedZone("CET", 3600)
	at := func(d, h, m int) time.Time { return time.Date(2026, 11, d, h, m, 0, 0, loc) }
	for _, c := range []struct {
		sched string
		after time.Time
		want  time.Time
		ok    bool
	}{
		{"03:30", at(20, 1, 0), at(20, 3, 30), true},
		{"03:30", at(20, 3, 30), at(21, 3, 30), true},
		{"03:30", at(20, 12, 0), at(21, 3, 30), true},
		{"00:00", at(20, 23, 59), at(21, 0, 0), true},
		{"", at(20, 1, 0), time.Time{}, false},
		{"25:00", at(20, 1, 0), time.Time{}, false},
	} {
		got, ok := nextRun(c.sched, c.after, loc)
		if ok != c.ok || !got.Equal(c.want) {
			t.Errorf("nextRun(%q, %v) = %v %v, want %v %v", c.sched, c.after, got, ok, c.want, c.ok)
		}
	}
}

func TestScheduleSettingsValidated(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	for key, bad := range map[string]string{
		SettingSchedule:  `"3:30"`,
		SettingKeep:      `0`,
		SettingTargetDir: `"relative/dir"`,
	} {
		if err := f.settings.SetJSON(ctx, key, []byte(bad)); !errors.Is(err, settings.ErrInvalidValue) {
			t.Errorf("%s=%s: %v", key, bad, err)
		}
	}
	missing, _ := json.Marshal(filepath.Join(t.TempDir(), "not-mounted"))
	notDir := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(notDir, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	notDirJSON, _ := json.Marshal(notDir)
	for key, bad := range map[string]string{
		SettingTargetDir:       string(missing),
		SettingTargetDir + " ": string(notDirJSON),
	} {
		key = strings.TrimSpace(key)
		if err := f.settings.SetJSON(ctx, key, []byte(bad)); !errors.Is(err, settings.ErrInvalidValue) {
			t.Errorf("%s=%s: %v", key, bad, err)
		}
	}
	for key, good := range map[string]string{
		SettingSchedule:  `""`,
		SettingKeep:      `1`,
		SettingTargetDir: string(mustJSONString(t.TempDir())),
	} {
		if err := f.settings.SetJSON(ctx, key, []byte(good)); err != nil {
			t.Errorf("%s=%s: %v", key, good, err)
		}
	}
}

func mustJSONString(s string) []byte {
	b, _ := json.Marshal(s)
	return b
}

func problemKinds(ps []health.Problem) []string {
	var out []string
	for _, p := range ps {
		out = append(out, p.Kind+"/"+p.Severity)
	}
	return out
}

func TestScheduledBackupCopiesToTarget(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	target := t.TempDir()
	if err := f.settings.Set(ctx, SettingTargetDir, target); err != nil {
		t.Fatal(err)
	}
	if err := f.settings.Set(ctx, SettingKeep, 2); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		f.svc.runScheduled(ctx)
		f.clock.add(time.Hour)
	}
	copies, _ := filepath.Glob(filepath.Join(target, "smarthome-*.db.gz"))
	if len(copies) != 2 {
		t.Fatalf("target holds %v", copies)
	}
	if ps := f.svc.Problems(ctx); len(ps) != 0 {
		t.Fatalf("problems %v", problemKinds(ps))
	}

	// An unusable target is a warning; the backup itself exists.
	if err := f.settings.Set(ctx, SettingTargetDir, filepath.Join(target, "missing", "dir")); err != nil {
		t.Fatal(err)
	}
	f.svc.runScheduled(ctx)
	if got := problemKinds(f.svc.Problems(ctx)); fmt.Sprint(got) != "[backup_target_failed/warning]" {
		t.Fatalf("problems %v", got)
	}
	if last, ok := f.svc.LastBackup(ctx); !ok || !last.Equal(f.clock.now().Truncate(time.Second)) {
		t.Fatalf("LastBackup %v %v", last, ok)
	}
	// Fixed: the warning goes away with the next scheduled backup.
	if err := f.settings.Set(ctx, SettingTargetDir, target); err != nil {
		t.Fatal(err)
	}
	f.clock.add(time.Hour)
	f.svc.runScheduled(ctx)
	if ps := f.svc.Problems(ctx); len(ps) != 0 {
		t.Fatalf("problems %v", problemKinds(ps))
	}
}

func TestScheduledBackupFailureIsReported(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	if err := os.RemoveAll(f.layout.Backups()); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.layout.Backups(), []byte("not a directory"), 0o600); err != nil {
		t.Fatal(err)
	}
	f.svc.runScheduled(ctx)
	if got := problemKinds(f.svc.Problems(ctx)); fmt.Sprint(got) != "[backup_failed/warning]" {
		t.Fatalf("problems %v", got)
	}
}

func TestScheduleLoopRunsAndStops(t *testing.T) {
	f := newFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	if err := f.settings.Set(ctx, SettingSchedule, "03:31"); err != nil {
		t.Fatal(err)
	}
	ran := make(chan struct{}, 4)
	f.svc.afterScheduled = func() { ran <- struct{}{} }
	f.svc.wait = func(ctx context.Context, d time.Duration) bool {
		if d > time.Minute {
			t.Errorf("waits %v, longer than a minute (settings changes would be missed)", d)
		}
		f.clock.add(d)
		return ctx.Err() == nil
	}
	done := make(chan struct{})
	go func() { f.svc.Run(ctx); close(done) }()
	select {
	case <-ran:
	case <-time.After(5 * time.Second):
		t.Fatal("scheduled backup did not run")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not stop")
	}
	list, _ := f.svc.List()
	if len(list) == 0 || list[len(list)-1].Name != "smarthome-20261120-033100.db.gz" {
		t.Fatalf("backups %v", names(list))
	}
}

func TestRecoveryKeyIsTheSecretKey(t *testing.T) {
	f := newFixture(t)
	box, err := secrets.LoadOrCreate(f.layout.SecretKey())
	if err != nil {
		t.Fatal(err)
	}
	key, err := f.svc.RecoveryKey()
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(f.layout.SecretKey())
	if len(key) != 44 {
		t.Fatalf("key %q", key)
	}
	// The revealed key opens what the box sealed.
	sealed, _ := box.Seal([]byte("geheim"))
	restored := filepath.Join(t.TempDir(), "secret.key")
	dec, err := base64.StdEncoding.DecodeString(key)
	if err != nil || !bytes.Equal(dec, raw) {
		t.Fatalf("decoded key differs: %v", err)
	}
	if err := os.WriteFile(restored, dec, 0o600); err != nil {
		t.Fatal(err)
	}
	box2, err := secrets.LoadOrCreate(restored)
	if err != nil {
		t.Fatal(err)
	}
	if pt, err := box2.Open(sealed); err != nil || string(pt) != "geheim" {
		t.Fatalf("restored key does not open secrets: %v", err)
	}
}

func TestSecretsUnreadableDetected(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	box, err := secrets.LoadOrCreate(f.layout.SecretKey())
	if err != nil {
		t.Fatal(err)
	}
	other, err := secrets.LoadOrCreate(filepath.Join(t.TempDir(), "other.key"))
	if err != nil {
		t.Fatal(err)
	}
	sealed, _ := box.Seal([]byte(`"pw"`))
	if _, err := f.db.Exec(`INSERT INTO plugins (id, secret_fields, updated_at) VALUES ('hass', ?, '')`,
		`{"/token":"`+sealed+`"}`); err != nil {
		t.Fatal(err)
	}
	if n, err := CheckSecrets(ctx, f.db, box); err != nil || n != 0 {
		t.Fatalf("own key: %d %v", n, err)
	}
	n, err := CheckSecrets(ctx, f.db, other)
	if err != nil || n != 1 {
		t.Fatalf("other key: %d %v", n, err)
	}
	f.svc.SetSecretsUnreadable(n)
	if got := problemKinds(f.svc.Problems(ctx)); fmt.Sprint(got) != "[secrets_unreadable/problem]" {
		t.Fatalf("problems %v", got)
	}
}

func TestManualBackupCopiedToTarget(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	target := t.TempDir()
	if err := f.settings.SetJSON(ctx, SettingTargetDir, mustJSONString(target)); err != nil {
		t.Fatal(err)
	}
	info, err := f.svc.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(target, info.Name)); err != nil {
		t.Fatalf("manual backup not copied: %v", err)
	}
}

func TestConstraintErrorsByCode(t *testing.T) {
	f := newFixture(t)
	if _, err := f.db.Exec(`CREATE TEMP TRIGGER no_areas BEFORE INSERT ON areas BEGIN SELECT RAISE(ABORT, 'nope'); END`); err != nil {
		t.Fatal(err)
	}
	_, err := f.db.Exec(`INSERT INTO areas (id, name, created_at) VALUES ('a', 'A', '')`)
	if err == nil || !isConstraint(err) {
		t.Fatalf("trigger abort not a constraint error: %v", err)
	}
	_, err = f.db.Exec(`INSERT INTO roles (id, name, created_at) VALUES ('r1', 'X', ''), ('r2', 'X', '')`)
	if !isConstraint(err) {
		t.Fatalf("unique violation: %v", err)
	}
	if _, err := f.db.Exec(`SELECT * FROM no_such_table`); isConstraint(err) {
		t.Fatal("other error taken for a constraint")
	}
}
