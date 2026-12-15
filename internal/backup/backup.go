// Package backup makes and restores backups of the database and exports
// and imports the configuration as YAML.
//
// Backups are complete copies of the database (VACUUM INTO, consistent
// while the core writes), gzip-compressed, in <data>/core/backups, named
// smarthome-YYYYMMDD-HHMMSS.db.gz (UTC). Older installations also have
// uncompressed smarthome-YYYYMMDD-HHMMSS.db files; both kinds are listed,
// downloaded, restored, deleted and counted by backup_keep. To use a
// backup by hand, unpack it first: gunzip smarthome-YYYYMMDD-HHMMSS.db.gz.
// They contain everything, also
// password hashes and sealed secrets, but not the key that opens the
// secrets (core/secret.key). The administrator keeps that key as the
// "recovery key" (POST /api/v1/admin/recovery-key). Restoring a backup on
// another installation needs it: decode it into core/secret.key (mode
// 0600, owned by the core user) before starting the core, for example
//
//	echo '<key>' | base64 -d > /data/core/secret.key && chmod 600 /data/core/secret.key
//
// Without the matching key the sealed secrets (plugin passwords, TOTP
// secrets) cannot be read; the core still starts and reports the health
// problem secrets_unreadable. Re-enter those secrets then.
//
// A restore is staged (core/restore-pending.db, checked first) and applied
// at the next start before the migrations run: the current database is
// kept as backups/pre-restore-YYYYMMDD-HHMMSS.db.gz. The running core ends
// with exit code 75 (ExitRestart) after staging, and the container's
// restart policy starts it again.
//
// Scheduled backups run daily at backup_schedule (local time, "HH:MM",
// empty disables them); backup_keep backups are kept; if
// backup_target_dir is set (it must be a directory the core can write
// to), every backup, scheduled or manual, is also copied there (the same
// number is kept there). Failures are health warnings.
//
// The export (export.go) is the configuration without secrets and without
// history or audit log; the import (import.go) upserts it by ID.
package backup

import (
	"compress/gzip"
	"context"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"smarthome/internal/health"
	"smarthome/internal/paths"
	"smarthome/internal/secrets"
	"smarthome/internal/settings"
	"smarthome/internal/store"
)

// ExitRestart is the exit code of the core after a restore was staged:
// "start me again" (EX_TEMPFAIL).
const ExitRestart = 75

// Settings keys of the backup package.
const (
	// SettingSchedule is the local time of the daily backup ("HH:MM");
	// empty disables scheduled backups.
	SettingSchedule = "backup_schedule"
	// SettingKeep is how many backups are kept (at least 1).
	SettingKeep = "backup_keep"
	// SettingTargetDir is an absolute, writable directory (a mounted
	// share) every backup is copied to; empty: none.
	SettingTargetDir = "backup_target_dir"
)

// Defaults of the settings.
const (
	DefaultSchedule = "03:30"
	DefaultKeep     = 7
)

// Kinds of backup files (Info.Kind).
const (
	KindBackup     = "backup"
	KindPreRestore = "pre_restore"
)

// Errors of the backup service.
var (
	ErrNotFound      = errors.New("backup: not found")
	ErrInvalidName   = errors.New("backup: invalid name")
	ErrExists        = errors.New("backup: a backup of this second exists")
	ErrInvalidBackup = errors.New("backup: not a valid backup")
	ErrTooLarge      = errors.New("backup: file too large")
)

// MaxUploadBytes bounds an uploaded backup.
const MaxUploadBytes = 1 << 30

const nameLayout = "20060102-150405"

// nameRE matches the files in the backups directory the service manages;
// every name from outside is checked against it (no paths).
// The suffix .db.gz is what is written now; .db (uncompressed) is read.
var nameRE = regexp.MustCompile(`^(smarthome|pre-restore)-([0-9]{8}-[0-9]{6})\.db(\.gz)?$`)

// RegisterSettings declares the settings of the backup package.
func RegisterSettings(s *settings.Service) {
	s.Register(SettingSchedule, DefaultSchedule, func(v any) error {
		if sched, _ := v.(string); sched != "" {
			if _, _, ok := parseSchedule(sched); !ok {
				return errors.New(`must be a time "HH:MM" or empty`)
			}
		}
		return nil
	})
	s.Register(SettingKeep, DefaultKeep, settings.MinInt(1))
	s.Register(SettingTargetDir, "", func(v any) error {
		dir, _ := v.(string)
		if dir == "" {
			return nil
		}
		if !filepath.IsAbs(dir) {
			return errors.New("must be an absolute path or empty")
		}
		return checkWritableDir(dir)
	})
}

// checkWritableDir checks that dir is a directory the core can write to
// (by creating and removing a file in it).
func checkWritableDir(dir string) error {
	fi, err := os.Stat(dir)
	if err != nil {
		return fmt.Errorf("%s does not exist or cannot be read", dir)
	}
	if !fi.IsDir() {
		return fmt.Errorf("%s is not a directory", dir)
	}
	f, err := os.CreateTemp(dir, ".smarthome-write-test-*")
	if err != nil {
		return fmt.Errorf("%s is not writable for the core", dir)
	}
	f.Close()
	os.Remove(f.Name())
	return nil
}

// Info is a backup file.
type Info struct {
	Name      string    `json:"name"`
	Kind      string    `json:"kind"`
	Size      int64     `json:"size"`
	CreatedAt time.Time `json:"created_at"`
}

// Config configures a Service.
type Config struct {
	// DB is the core's database (required).
	DB *store.DB
	// Layout is the data directory (required).
	Layout paths.Layout
	// Settings holds schedule, retention and target; nil means the
	// defaults (and no target).
	Settings *settings.Service
	// Plugins validates and seals imported plugin configurations and names
	// their secret fields for the export (*plugins.Host, or a
	// plugins.ConfigCodec offline); without it plugins.yaml cannot be
	// imported.
	Plugins PluginConfigs
	// OnImported is called after an import (not a dry run) committed,
	// with its changes: the caller reloads what caches the imported data
	// (policy engine, settings, plugins).
	OnImported func(ctx context.Context, changes []Change)
	// BeforeImport, when set, is called before an import (not a dry run)
	// begins; the func it returns (nil: none) is called after the import
	// committed, right after OnImported, with the same changes. It lets
	// the caller compare with the state before the import (who could see
	// what).
	BeforeImport func(ctx context.Context) func(ctx context.Context, changes []Change)
	// Now is the clock (default time.Now), Location the time zone of the
	// schedule (default time.Local).
	Now      func() time.Time
	Location *time.Location
	// Box seals the remote target's password; SecretKey returns the
	// installation's secret key (encrypts remote copies, decrypts uploaded
	// encrypted backups). Without them there is no remote target.
	Box       *secrets.Box
	SecretKey func() ([]byte, error)
}

// PluginConfigs is what the export and import use of the plugins package.
type PluginConfigs interface {
	// SecretPointers returns the JSON pointers of plugin id's secret
	// fields; false if it is not installed.
	SecretPointers(id string) ([]string, bool)
	// PrepareImportTx validates an imported configuration and returns
	// config_json and secret_fields to store (secrets sealed, null keeps
	// the stored secret); plugins.ErrNotFound if the plugin is not
	// installed, plugins.ErrInvalidConfig if it does not match.
	PrepareImportTx(ctx context.Context, tx *sql.Tx, id string, cfg map[string]any) (configJSON, secretFields string, err error)
}

// Service makes, lists, deletes and stages backups and runs the schedule.
type Service struct {
	cfg       Config
	maxUpload int64
	// wait sleeps d or until ctx is done (false then); replaced in tests.
	wait func(ctx context.Context, d time.Duration) bool
	// afterScheduled, if set, runs after each scheduled backup (tests).
	afterScheduled func()

	createMu sync.Mutex // one backup (and retention run) at a time

	mu                 sync.Mutex
	failedAt, targetAt time.Time
	failedErr          string
	targetErr          string
	remoteAt           time.Time
	remoteErr          string
	// remoteHTTP replaces the remote target's client (tests).
	remoteHTTP *http.Client
	// remoteWG tracks background uploads (tests wait on it).
	remoteWG          sync.WaitGroup
	od                oneDriveState
	secretsUnreadable int
}

// New creates the service.
func New(cfg Config) *Service {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Location == nil {
		cfg.Location = time.Local
	}
	return &Service{cfg: cfg, maxUpload: MaxUploadBytes, wait: sleep}
}

// UsePlugins sets Config.Plugins (call before the service is used).
func (s *Service) UsePlugins(p PluginConfigs) { s.cfg.Plugins = p }

func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return true
	case <-ctx.Done():
		return false
	}
}

// path returns the file of a backup name, ErrInvalidName for anything but
// a name the service manages.
func (s *Service) path(name string) (string, error) {
	if !nameRE.MatchString(name) {
		return "", ErrInvalidName
	}
	return filepath.Join(s.cfg.Layout.Backups(), name), nil
}

func infoOf(name string, fi os.FileInfo) (Info, bool) {
	m := nameRE.FindStringSubmatch(name)
	if m == nil || !fi.Mode().IsRegular() {
		return Info{}, false
	}
	t, err := time.ParseInLocation(nameLayout, m[2], time.UTC)
	if err != nil {
		return Info{}, false
	}
	kind := KindBackup
	if m[1] == "pre-restore" {
		kind = KindPreRestore
	}
	return Info{Name: name, Kind: kind, Size: fi.Size(), CreatedAt: t}, true
}

// list returns the backup files of dir, newest first (by the time in the
// name, then by name).
func list(dir string) ([]Info, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out []Info
	for _, e := range entries {
		fi, err := e.Info()
		if err != nil {
			continue // removed meanwhile
		}
		if info, ok := infoOf(e.Name(), fi); ok {
			out = append(out, info)
		}
	}
	slices.SortFunc(out, func(a, b Info) int {
		if c := b.CreatedAt.Compare(a.CreatedAt); c != 0 {
			return c
		}
		return strings.Compare(b.Name, a.Name)
	})
	return out, nil
}

// List returns the backups, newest first.
func (s *Service) List() ([]Info, error) {
	out, err := list(s.cfg.Layout.Backups())
	if errors.Is(err, os.ErrNotExist) {
		return []Info{}, nil
	}
	if out == nil {
		out = []Info{}
	}
	return out, err
}

// Create makes a backup now and applies the retention (backup_keep).
func (s *Service) Create(ctx context.Context) (Info, error) {
	s.createMu.Lock()
	defer s.createMu.Unlock()
	now := s.cfg.Now().UTC().Truncate(time.Second)
	name := "smarthome-" + now.Format(nameLayout) + ".db.gz"
	if err := os.MkdirAll(s.cfg.Layout.Backups(), 0o700); err != nil {
		return Info{}, fmt.Errorf("backup: %w", err)
	}
	path := filepath.Join(s.cfg.Layout.Backups(), name)
	if _, err := os.Lstat(path); err == nil {
		return Info{}, ErrExists
	}
	if err := writeBackup(ctx, s.cfg.DB, path); err != nil {
		return Info{}, err
	}
	fi, err := os.Stat(path)
	if err != nil {
		return Info{}, err
	}
	keep := s.keep(ctx)
	if err := prune(s.cfg.Layout.Backups(), keep); err != nil {
		slog.Error("backup: retention failed", "err", err)
	}
	s.copyToTarget(ctx, path, keep)
	// The upload runs on its own (it can take minutes); it reads the file
	// while retention could remove it only after keep newer backups.
	s.remoteWG.Go(func() {
		uctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), remoteTimeout)
		defer cancel()
		s.uploadRemote(uctx, path, keep)
	})
	return Info{Name: name, Kind: KindBackup, Size: fi.Size(), CreatedAt: now}, nil
}

// copyToTarget copies a new backup to backup_target_dir, if set; a
// failure is a health warning until the next successful copy.
func (s *Service) copyToTarget(ctx context.Context, path string, keep int) {
	if s.cfg.Settings == nil {
		return
	}
	target, err := s.cfg.Settings.GetString(ctx, SettingTargetDir)
	if err != nil {
		slog.Error("backup: read target directory", "err", err)
		return
	}
	var terr error
	if target != "" {
		terr = copyToDir(path, target, keep)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if terr == nil {
		s.targetAt, s.targetErr = time.Time{}, ""
		return
	}
	slog.Error("backup: copy to target directory failed", "dir", target, "err", terr)
	if s.targetAt.IsZero() {
		s.targetAt = s.cfg.Now()
	}
	s.targetErr = fmt.Sprintf("%s: %v", target, terr)
}

// writeBackup writes a consistent, gzip-compressed copy of db to path
// (mode 0600): VACUUM INTO a temporary file, compress that into a second
// temporary file, sync, rename. path only ever holds a complete backup;
// both temporary files are removed in every case.
func writeBackup(ctx context.Context, db *store.DB, path string) (err error) {
	plain, packed := path+".vacuum.tmp", path+".tmp"
	defer func() {
		os.Remove(plain)
		if err != nil {
			os.Remove(packed)
		}
	}()
	for _, tmp := range []string{plain, packed} {
		if err := os.Remove(tmp); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("backup: %w", err)
		}
	}
	// db.DB, not db: VACUUM INTO only reads, so it must not hold the write
	// lock of store.DB for the minutes a big database takes.
	if _, err := db.DB.ExecContext(ctx, `VACUUM INTO ?`, plain); err != nil {
		return fmt.Errorf("backup: vacuum into %s: %w", plain, err)
	}
	if err := gzipFile(plain, packed); err != nil {
		return fmt.Errorf("backup: compress: %w", err)
	}
	if err := os.Rename(packed, path); err != nil {
		return fmt.Errorf("backup: %w", err)
	}
	return nil
}

// gzipFile compresses src into the new file dst (mode 0600) and syncs it.
func gzipFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL|oNoFollow, 0o600)
	if err != nil {
		return err
	}
	zw := gzip.NewWriter(out)
	if _, err := io.Copy(zw, in); err != nil {
		out.Close()
		return err
	}
	if err := zw.Close(); err != nil {
		out.Close()
		return err
	}
	if err := out.Sync(); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// syncFile sets a written file to 0600 and flushes it to disk.
func syncFile(path string) error {
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return fmt.Errorf("backup: %w", err)
	}
	defer f.Close()
	if err := f.Chmod(0o600); err != nil {
		return fmt.Errorf("backup: %w", err)
	}
	if err := f.Sync(); err != nil {
		return fmt.Errorf("backup: %w", err)
	}
	return nil
}

func (s *Service) keep(ctx context.Context) int {
	if s.cfg.Settings == nil {
		return DefaultKeep
	}
	n, err := s.cfg.Settings.GetInt(ctx, SettingKeep)
	if err != nil || n < 1 {
		return DefaultKeep
	}
	return n
}

// prune removes the oldest backups of dir beyond keep; pre-restore copies
// are not touched.
func prune(dir string, keep int) error {
	all, err := list(dir)
	if err != nil {
		return err
	}
	var errs []error
	n := 0
	for _, b := range all {
		if b.Kind != KindBackup {
			continue
		}
		if n++; n > keep {
			if err := os.Remove(filepath.Join(dir, b.Name)); err != nil && !errors.Is(err, os.ErrNotExist) {
				errs = append(errs, err)
			}
		}
	}
	return errors.Join(errs...)
}

// Delete removes a backup.
func (s *Service) Delete(name string) error {
	path, err := s.path(name)
	if err != nil {
		return err
	}
	if err := os.Remove(path); errors.Is(err, os.ErrNotExist) {
		return ErrNotFound
	} else if err != nil {
		return fmt.Errorf("backup: %w", err)
	}
	return nil
}

// Open opens a backup for download; the caller closes the file.
func (s *Service) Open(name string) (*os.File, Info, error) {
	path, err := s.path(name)
	if err != nil {
		return nil, Info{}, err
	}
	f, err := os.OpenFile(path, os.O_RDONLY|oNoFollow, 0)
	if errors.Is(err, os.ErrNotExist) {
		return nil, Info{}, ErrNotFound
	}
	if err != nil {
		return nil, Info{}, fmt.Errorf("backup: %w", err)
	}
	fi, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, Info{}, fmt.Errorf("backup: %w", err)
	}
	info, ok := infoOf(name, fi)
	if !ok {
		f.Close()
		return nil, Info{}, ErrNotFound
	}
	return f, info, nil
}

// LastBackup implements health.BackupInfo: the time of the newest backup
// (not counting pre-restore copies).
func (s *Service) LastBackup(context.Context) (time.Time, bool) {
	all, err := list(s.cfg.Layout.Backups())
	if err != nil {
		return time.Time{}, false
	}
	for _, b := range all {
		if b.Kind == KindBackup {
			return b.CreatedAt, true
		}
	}
	return time.Time{}, false
}

// RecoveryKey returns the secret key (core/secret.key) base64-encoded:
// the key an administrator keeps to read the secrets of a backup restored
// on another installation. Never log it.
func (s *Service) RecoveryKey() (string, error) {
	key, err := secrets.ReadKeyFile(s.cfg.Layout.SecretKey())
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(key), nil
}

// parseSchedule parses "HH:MM".
func parseSchedule(sched string) (hour, minute int, ok bool) {
	t, err := time.Parse("15:04", sched)
	if err != nil || len(sched) != 5 {
		return 0, 0, false
	}
	return t.Hour(), t.Minute(), true
}

// nextRun is the first time of the daily schedule strictly after after
// (local time loc); false if the schedule is empty or invalid.
func nextRun(sched string, after time.Time, loc *time.Location) (time.Time, bool) {
	h, m, ok := parseSchedule(sched)
	if !ok {
		return time.Time{}, false
	}
	a := after.In(loc)
	next := time.Date(a.Year(), a.Month(), a.Day(), h, m, 0, 0, loc)
	for !next.After(a) {
		next = time.Date(next.Year(), next.Month(), next.Day()+1, h, m, 0, 0, loc)
	}
	return next, true
}

// scheduleCheck is the longest the loop sleeps, so a changed schedule is
// noticed without a restart.
const scheduleCheck = time.Minute

// Run makes the scheduled backups until ctx is done. It blocks; the app
// stops it before closing the store.
func (s *Service) Run(ctx context.Context) {
	last := s.cfg.Now()
	for {
		sched := DefaultSchedule
		if s.cfg.Settings != nil {
			v, err := s.cfg.Settings.GetString(ctx, SettingSchedule)
			if err != nil {
				slog.Error("backup: read schedule", "err", err)
			} else {
				sched = v
			}
		}
		next, ok := nextRun(sched, last, s.cfg.Location)
		d := scheduleCheck
		if ok {
			if until := next.Sub(s.cfg.Now()); until < d {
				d = max(until, 0)
			}
		}
		if !s.wait(ctx, d) {
			return
		}
		now := s.cfg.Now()
		if ok && !now.Before(next) {
			s.runScheduled(ctx)
		}
		last = now
	}
}

// runScheduled makes a scheduled backup (Create also copies it to the
// target directory); a failure is a health warning until the next
// success.
func (s *Service) runScheduled(ctx context.Context) {
	defer func() {
		if s.afterScheduled != nil {
			s.afterScheduled()
		}
	}()
	info, err := s.Create(ctx)
	s.mu.Lock()
	if err != nil {
		if s.failedAt.IsZero() {
			s.failedAt = s.cfg.Now()
		}
		s.failedErr = err.Error()
	} else {
		s.failedAt, s.failedErr = time.Time{}, ""
	}
	s.mu.Unlock()
	if err != nil {
		slog.Error("backup: scheduled backup failed", "err", err)
		return
	}
	slog.Info("backup: scheduled backup made", "name", info.Name, "bytes", info.Size)
}

// copyToDir copies the backup at src into dir (through a temporary file)
// and applies the retention there.
func copyToDir(src, dir string, keep int) error {
	fi, err := os.Stat(dir)
	if err != nil {
		return err
	}
	if !fi.IsDir() {
		return fmt.Errorf("%s is not a directory", dir)
	}
	dst := filepath.Join(dir, filepath.Base(src))
	if err := copyFile(src, dst+".tmp"); err != nil {
		os.Remove(dst + ".tmp")
		return err
	}
	if err := os.Rename(dst+".tmp", dst); err != nil {
		os.Remove(dst + ".tmp")
		return err
	}
	return prune(dir, keep)
}

// copyFile copies src to a new file dst (mode 0600) and syncs it.
func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC|oNoFollow, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Sync(); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// SetSecretsUnreadable records how many sealed secrets the secret key
// could not open at start (CheckSecrets).
func (s *Service) SetSecretsUnreadable(n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.secretsUnreadable = n
}

// Problems implements health.ProblemSource: a failed scheduled backup, a
// failed copy to the target directory, secrets the key cannot open.
func (s *Service) Problems(context.Context) []health.Problem {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []health.Problem
	if s.secretsUnreadable > 0 {
		out = append(out, health.Problem{Kind: health.KindSecretsUnreadable, Severity: health.SeverityProblem,
			Detail: map[string]any{"count": s.secretsUnreadable}})
	}
	if s.failedErr != "" {
		out = append(out, health.Problem{Kind: health.KindBackupFailed, Severity: health.SeverityWarning,
			Since: s.failedAt, Detail: map[string]any{"error": s.failedErr}})
	}
	if s.targetErr != "" {
		out = append(out, health.Problem{Kind: health.KindBackupTargetFailed, Severity: health.SeverityWarning,
			Since: s.targetAt, Detail: map[string]any{"error": s.targetErr}})
	}
	if s.remoteErr != "" {
		out = append(out, health.Problem{Kind: health.KindBackupRemoteFailed, Severity: health.SeverityWarning,
			Since: s.remoteAt, Detail: map[string]any{"error": s.remoteErr}})
	}
	return out
}
