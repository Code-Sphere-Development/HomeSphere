package backup

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// legacyBackup writes an uncompressed backup (as older versions made) with
// the given name into the backups directory.
func legacyBackup(t *testing.T, f *fixture, name, markerValue string) {
	t.Helper()
	seedMarker(t, f.db, markerValue)
	tmp := filepath.Join(t.TempDir(), "legacy.db")
	if _, err := f.db.Exec(`VACUUM INTO ?`, tmp); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(tmp)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.layout.Backups(), name), raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

func gzipBytes(t *testing.T, raw []byte) []byte {
	t.Helper()
	var b bytes.Buffer
	zw := gzip.NewWriter(&b)
	if _, err := zw.Write(raw); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestCreateWritesGzipDatabase(t *testing.T) {
	f := newFixture(t)
	seedMarker(t, f.db, `"gz"`)
	info, err := f.svc.Create(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(info.Name, ".db.gz") {
		t.Fatalf("name %q", info.Name)
	}
	raw, err := os.ReadFile(filepath.Join(f.layout.Backups(), info.Name))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(raw, gzipMagic) {
		t.Fatal("not gzip")
	}
	if !bytes.HasPrefix(gunzipBytes(t, raw), sqliteHeader) {
		t.Fatal("unpacked content is not a database")
	}
	if got := marker(t, filepath.Join(f.layout.Backups(), info.Name)); got != `"gz"` {
		t.Fatalf("marker %s", got)
	}
	left, _ := filepath.Glob(filepath.Join(f.layout.Backups(), "*.tmp"))
	if len(left) != 0 {
		t.Fatalf("temporary files left: %v", left)
	}
}

func TestCreateCleansUpOnFailure(t *testing.T) {
	f := newFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := f.svc.Create(ctx); err == nil {
		t.Fatal("Create with a canceled context succeeded")
	}
	left, _ := filepath.Glob(filepath.Join(f.layout.Backups(), "*"))
	if len(left) != 0 {
		t.Fatalf("files left after a failure: %v", left)
	}
}

func TestListAndPruneMixBothFormats(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	for _, n := range []string{"smarthome-20261110-033000.db", "smarthome-20261111-033000.db", "smarthome-20261112-033000.db"} {
		legacyBackup(t, f, n, `"old"`)
	}
	if err := f.settings.Set(ctx, SettingKeep, 3); err != nil {
		t.Fatal(err)
	}
	info, err := f.svc.Create(ctx) // 2026-11-20, .db.gz
	if err != nil {
		t.Fatal(err)
	}
	list, err := f.svc.List()
	if err != nil {
		t.Fatal(err)
	}
	want := []string{info.Name, "smarthome-20261112-033000.db", "smarthome-20261111-033000.db"}
	if fmt.Sprint(names(list)) != fmt.Sprint(want) {
		t.Fatalf("got %v, want %v", names(list), want)
	}
	if last, ok := f.svc.LastBackup(ctx); !ok || !last.Equal(info.CreatedAt) {
		t.Fatalf("LastBackup %v %v", last, ok)
	}
	// Both formats can be opened and deleted.
	for _, n := range []string{info.Name, "smarthome-20261111-033000.db"} {
		file, got, err := f.svc.Open(n)
		if err != nil || got.Name != n {
			t.Fatalf("Open(%q) = %v", n, err)
		}
		file.Close()
		if err := f.svc.Delete(n); err != nil {
			t.Fatalf("Delete(%q) = %v", n, err)
		}
	}
	// A name with another suffix or a path stays invalid.
	for _, n := range []string{"smarthome-20261111-033000.db.gz.gz", "smarthome-20261111-033000.gz", "../smarthome-20261111-033000.db.gz",
		"smarthome-20261111-033000.db.gz/../../x", "smarthome-20261111-033000.db.tmp"} {
		if err := f.svc.Delete(n); !errors.Is(err, ErrInvalidName) {
			t.Errorf("Delete(%q) = %v", n, err)
		}
		if err := f.svc.StageBackup(n); !errors.Is(err, ErrInvalidName) {
			t.Errorf("StageBackup(%q) = %v", n, err)
		}
		if _, _, err := f.svc.Open(n); !errors.Is(err, ErrInvalidName) {
			t.Errorf("Open(%q) = %v", n, err)
		}
	}
}

func TestRestoreFromListBothFormats(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	legacyBackup(t, f, "smarthome-20261101-033000.db", `"legacy"`)
	seedMarker(t, f.db, `"packed"`)
	info, err := f.svc.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"smarthome-20261101-033000.db": `"legacy"`, info.Name: `"packed"`} {
		if err := f.svc.StageBackup(name); err != nil {
			t.Fatalf("StageBackup(%q) = %v", name, err)
		}
		if got := marker(t, f.layout.RestorePending()); got != want {
			t.Fatalf("%s: marker %s, want %s", name, got, want)
		}
		os.Remove(f.layout.RestorePending())
	}
}

func TestRestoreFromUploadBothFormats(t *testing.T) {
	f := newFixture(t)
	legacyBackup(t, f, "smarthome-20261101-033000.db", `"legacy"`)
	plain, err := os.ReadFile(filepath.Join(f.layout.Backups(), "smarthome-20261101-033000.db"))
	if err != nil {
		t.Fatal(err)
	}
	for name, raw := range map[string][]byte{"plain": plain, "gzip": gzipBytes(t, plain)} {
		if err := f.svc.StageUpload(bytes.NewReader(raw)); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got := marker(t, f.layout.RestorePending()); got != `"legacy"` {
			t.Fatalf("%s: marker %s", name, got)
		}
		os.Remove(f.layout.RestorePending())
	}
}

func TestGzipBombIsRejected(t *testing.T) {
	f := newFixture(t)
	f.svc.maxUpload = 1 << 20
	// A database header followed by zeros: tiny packed, far above the limit
	// unpacked.
	bomb := gzipBytes(t, append(bytes.Clone(sqliteHeader), make([]byte, 64<<20)...))
	if len(bomb) >= 1<<20 {
		t.Fatalf("test bomb is %d bytes packed", len(bomb))
	}
	if err := f.svc.StageUpload(bytes.NewReader(bomb)); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("StageUpload = %v, want ErrTooLarge", err)
	}
	if _, err := os.Stat(f.layout.RestorePending()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("bomb staged: %v", err)
	}
	left, _ := filepath.Glob(filepath.Join(f.layout.Core(), "restore-upload-*"))
	if len(left) != 0 {
		t.Fatalf("temporary files left: %v", left)
	}
}

// flipDamaging returns good with one byte near the middle inverted so that
// the stream no longer unpacks. Not every byte of a deflate stream matters
// (e.g. code lengths of symbols a block never uses): a flip there leaves the
// data intact and the checksum right, and such an upload is rightly
// accepted. So the first position from the middle on whose flip really
// breaks the stream is taken.
func flipDamaging(t *testing.T, good []byte) []byte {
	t.Helper()
	for i := len(good) / 2; i < len(good)-8; i++ {
		bad := bytes.Clone(good)
		bad[i] ^= 0xFF
		zr, err := gzip.NewReader(bytes.NewReader(bad))
		if err != nil {
			return bad
		}
		if _, err := io.Copy(io.Discard, zr); err != nil {
			return bad
		}
	}
	t.Fatal("no byte whose flip damages the stream")
	return nil
}

func TestBrokenGzipIsRejected(t *testing.T) {
	f := newFixture(t)
	legacyBackup(t, f, "smarthome-20261101-033000.db", `"x"`)
	plain, _ := os.ReadFile(filepath.Join(f.layout.Backups(), "smarthome-20261101-033000.db"))
	good := gzipBytes(t, plain)
	flipped := flipDamaging(t, good)
	badCRC := bytes.Clone(good)
	badCRC[len(badCRC)-6] ^= 0xFF // CRC32 in the trailer
	cases := map[string][]byte{
		"truncated":     good[:len(good)/2],
		"flipped":       flipped,
		"bad checksum":  badCRC,
		"only magic":    {0x1f, 0x8b},
		"bad header":    append([]byte{0x1f, 0x8b, 0x09}, make([]byte, 20)...),
		"gzip of text":  gzipBytes(t, []byte("not a database")),
		"empty payload": gzipBytes(t, nil),
	}
	for name, raw := range cases {
		t.Run(name, func(t *testing.T) {
			if err := f.svc.StageUpload(bytes.NewReader(raw)); !errors.Is(err, ErrInvalidBackup) {
				t.Fatalf("StageUpload = %v, want ErrInvalidBackup", err)
			}
			if _, err := os.Stat(f.layout.RestorePending()); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("rejected file staged: %v", err)
			}
		})
	}
	// A broken .db.gz in the list is rejected as well.
	if err := os.WriteFile(filepath.Join(f.layout.Backups(), "smarthome-20261102-033000.db.gz"), good[:len(good)/2], 0o600); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.StageBackup("smarthome-20261102-033000.db.gz"); !errors.Is(err, ErrInvalidBackup) {
		t.Fatalf("StageBackup = %v, want ErrInvalidBackup", err)
	}
}

func TestPreRestoreCopyIsCompressed(t *testing.T) {
	f := newFixture(t)
	legacyBackup(t, f, "smarthome-20261101-033000.db", `"old"`)
	seedMarker(t, f.db, `"current"`)
	if err := f.svc.StageBackup("smarthome-20261101-033000.db"); err != nil {
		t.Fatal(err)
	}
	f.db.Close()
	if applied, err := ApplyPendingRestore(f.layout, time.Date(2026, 11, 21, 8, 0, 0, 0, time.UTC)); err != nil || !applied {
		t.Fatalf("ApplyPendingRestore = %v, %v", applied, err)
	}
	pre := filepath.Join(f.layout.Backups(), "pre-restore-20261121-080000.db.gz")
	raw, err := os.ReadFile(pre)
	if err != nil || !bytes.HasPrefix(raw, gzipMagic) {
		t.Fatalf("pre-restore copy: %v", err)
	}
	if got := marker(t, pre); got != `"current"` {
		t.Fatalf("pre-restore marker %s", got)
	}
	list, _ := f.svc.List()
	found := false
	for _, b := range list {
		found = found || (b.Kind == KindPreRestore && b.Name == filepath.Base(pre))
	}
	if !found {
		t.Fatalf("pre-restore copy not listed: %v", names(list))
	}
}

func TestRemoteKeepsAndPrunesBothFormats(t *testing.T) {
	f, d := remoteFixture(t)
	ctx := context.Background()
	pw := "geheim"
	if _, err := f.svc.SetRemote(ctx, RemoteInput{URL: d.srv.URL + "/backups/", Username: "anna", Password: &pw, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := f.settings.Set(ctx, SettingKeep, 2); err != nil {
		t.Fatal(err)
	}
	d.mu.Lock()
	d.files["smarthome-20261001-033000.db"+EncryptedSuffix] = []byte("old")
	d.files["smarthome-20261002-033000.db"+EncryptedSuffix] = []byte("old")
	d.mu.Unlock()
	info, err := f.svc.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	f.svc.remoteWG.Wait()
	want := []string{"notes.txt", "smarthome-20261002-033000.db" + EncryptedSuffix, info.Name + EncryptedSuffix}
	if got := d.names(); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("remote files %v, want %v", got, want)
	}
}

func TestCopyToTargetKeepsBothFormats(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	target := t.TempDir()
	for _, n := range []string{"smarthome-20261001-033000.db", "smarthome-20261002-033000.db"} {
		if err := os.WriteFile(filepath.Join(target, n), []byte("old"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.settings.Set(ctx, SettingTargetDir, target); err != nil {
		t.Fatal(err)
	}
	if err := f.settings.Set(ctx, SettingKeep, 2); err != nil {
		t.Fatal(err)
	}
	info, err := f.svc.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := list(target)
	if fmt.Sprint(names(got)) != fmt.Sprint([]string{info.Name, "smarthome-20261002-033000.db"}) {
		t.Fatalf("target holds %v", names(got))
	}
	a, _ := os.ReadFile(filepath.Join(target, info.Name))
	b, _ := os.ReadFile(filepath.Join(f.layout.Backups(), info.Name))
	if !bytes.Equal(a, b) {
		t.Fatal("the copy differs from the backup")
	}
}
