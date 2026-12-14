package backup

import (
	"bufio"
	"bytes"
	"compress/flate"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"smarthome/internal/paths"
	"smarthome/internal/secrets"
	"smarthome/internal/store"
)

// sqliteHeader starts every SQLite database file.
var sqliteHeader = []byte("SQLite format 3\x00")

// Validate checks that the file at path is a backup the core can restore:
// an SQLite database that passes PRAGMA integrity_check and
// foreign_key_check and whose schema is not newer than this version's
// (older schemas are migrated after the restore). The file is opened
// read-only and not changed. Errors wrap ErrInvalidBackup.
func Validate(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("backup: %w", err)
	}
	head := make([]byte, len(sqliteHeader))
	_, err = io.ReadFull(f, head)
	f.Close()
	if err != nil || !bytes.Equal(head, sqliteHeader) {
		return fmt.Errorf("%w: not an SQLite database", ErrInvalidBackup)
	}
	db, err := store.OpenReadOnly(path)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidBackup, err)
	}
	defer db.Close()
	ctx := context.Background()
	var result []string
	rows, err := db.QueryContext(ctx, `PRAGMA integrity_check`)
	if err != nil {
		return fmt.Errorf("%w: integrity check: %v", ErrInvalidBackup, err)
	}
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			rows.Close()
			return fmt.Errorf("%w: integrity check: %v", ErrInvalidBackup, err)
		}
		result = append(result, line)
	}
	err = errors.Join(rows.Err(), rows.Close())
	if err != nil {
		return fmt.Errorf("%w: integrity check: %v", ErrInvalidBackup, err)
	}
	if len(result) != 1 || result[0] != "ok" {
		first := "no result"
		if len(result) > 0 {
			first = result[0]
		}
		return fmt.Errorf("%w: integrity check failed: %s", ErrInvalidBackup, first)
	}
	rows, err = db.QueryContext(ctx, `PRAGMA foreign_key_check`)
	if err != nil {
		return fmt.Errorf("%w: foreign key check: %v", ErrInvalidBackup, err)
	}
	broken := rows.Next()
	err = errors.Join(rows.Err(), rows.Close())
	if err != nil {
		return fmt.Errorf("%w: foreign key check: %v", ErrInvalidBackup, err)
	}
	if broken {
		return fmt.Errorf("%w: foreign key check failed", ErrInvalidBackup)
	}
	switch err := store.CheckSchema(ctx, db); {
	case err == nil, errors.Is(err, store.ErrSchemaOutdated):
		return nil
	case errors.Is(err, store.ErrSchemaNewer):
		return fmt.Errorf("%w: written by a newer version of the software (%w)", ErrInvalidBackup, err)
	default:
		return fmt.Errorf("%w: %v", ErrInvalidBackup, err)
	}
}

// StageBackup stages the backup name for restore at the next start. The
// caller then ends the core with ExitRestart.
func (s *Service) StageBackup(name string) error {
	path, err := s.path(name)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_RDONLY|oNoFollow, 0)
	if errors.Is(err, os.ErrNotExist) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("backup: %w", err)
	}
	defer f.Close()
	// The file is our own (gzip-compressed or, from older versions, plain);
	// like a plain one it is not size-limited.
	r, err := unpack(f)
	if err != nil {
		return err
	}
	return stage(s.cfg.Layout, r, -1)
}

// StageUpload stages an uploaded backup (at most MaxUploadBytes) for
// restore at the next start. The caller then ends the core with
// ExitRestart.
// An encrypted backup (from the remote target) is decrypted with the
// installation's secret key first. A gzip-compressed backup (recognised by
// its magic bytes, not by a name) is unpacked; MaxUploadBytes then also
// bounds the unpacked database (protection against a gzip bomb).
func (s *Service) StageUpload(r io.Reader) error {
	br := bufio.NewReader(r)
	if head, _ := br.Peek(len(EncryptedMagic)); string(head) != EncryptedMagic || s.cfg.SecretKey == nil {
		ur, err := unpack(br)
		if err != nil {
			return err
		}
		return stage(s.cfg.Layout, ur, s.maxUpload)
	}
	key, err := s.cfg.SecretKey()
	if err != nil {
		return fmt.Errorf("backup: secret key: %w", err)
	}
	pr, pw := io.Pipe()
	go func() { pw.CloseWithError(Decrypt(pw, br, key)) }()
	defer pr.Close()
	ur, err := unpack(pr)
	if err == nil {
		err = stage(s.cfg.Layout, ur, s.maxUpload)
	}
	if err != nil {
		if errors.Is(err, ErrDecrypt) {
			return fmt.Errorf("%w: %w", ErrInvalidBackup, err)
		}
		return err
	}
	return nil
}

// gzipMagic starts every gzip stream.
var gzipMagic = []byte{0x1f, 0x8b}

// unpack returns r itself, or its gunzipped content if r starts with the
// gzip magic. Damaged gzip data (also found while reading on) is reported
// as ErrInvalidBackup.
func unpack(r io.Reader) (io.Reader, error) {
	br := bufio.NewReader(r)
	if head, _ := br.Peek(len(gzipMagic)); !bytes.Equal(head, gzipMagic) {
		return br, nil
	}
	zr, err := gzip.NewReader(br)
	if err != nil {
		return nil, fmt.Errorf("%w: gzip: %v", ErrInvalidBackup, err)
	}
	return gzipReader{zr}, nil
}

// gzipReader maps the errors of damaged gzip data to ErrInvalidBackup.
type gzipReader struct{ *gzip.Reader }

func (g gzipReader) Read(p []byte) (int, error) {
	n, err := g.Reader.Read(p)
	var corrupt flate.CorruptInputError
	if errors.Is(err, gzip.ErrChecksum) || errors.Is(err, gzip.ErrHeader) ||
		errors.Is(err, io.ErrUnexpectedEOF) || errors.As(err, &corrupt) {
		err = fmt.Errorf("%w: gzip: %v", ErrInvalidBackup, err)
	}
	return n, err
}

// stage writes r to a temporary file in core/ (at most limit bytes unless
// limit < 0), validates it and moves it to core/restore-pending.db.
func stage(l paths.Layout, r io.Reader, limit int64) error {
	tmp, err := os.CreateTemp(l.Core(), "restore-upload-*.tmp")
	if err != nil {
		return fmt.Errorf("backup: %w", err)
	}
	done := false
	defer func() {
		if !done {
			tmp.Close()
			os.Remove(tmp.Name())
		}
	}()
	src := r
	if limit >= 0 {
		src = io.LimitReader(r, limit+1)
	}
	n, err := io.Copy(tmp, src)
	if err != nil {
		return fmt.Errorf("backup: write staged file: %w", err)
	}
	if limit >= 0 && n > limit {
		return ErrTooLarge
	}
	if err := tmp.Sync(); err != nil {
		return fmt.Errorf("backup: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("backup: %w", err)
	}
	if err := Validate(tmp.Name()); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), l.RestorePending()); err != nil {
		return fmt.Errorf("backup: %w", err)
	}
	done = true
	return nil
}

// ApplyPendingRestore replaces the database with a staged restore
// (core/restore-pending.db), if there is one. Call it at start before the
// store is opened; the migrations then bring the restored database up to
// date. The staged file is checked again; if it is not valid it is set
// aside as restore-pending.db.rejected and the current database stays
// (logged; not an error, the core starts as before). The current database
// is kept as backups/pre-restore-<now>.db.gz first; if that fails, nothing
// is replaced and the error is returned.
func ApplyPendingRestore(l paths.Layout, now time.Time) (bool, error) {
	pending := l.RestorePending()
	if _, err := os.Lstat(pending); errors.Is(err, os.ErrNotExist) {
		return false, nil
	} else if err != nil {
		return false, fmt.Errorf("backup: staged restore: %w", err)
	}
	if err := Validate(pending); err != nil {
		slog.Error("backup: staged restore rejected, keeping the current database", "err", err,
			"set_aside_as", pending+".rejected")
		if err := os.Rename(pending, pending+".rejected"); err != nil {
			return false, fmt.Errorf("backup: set rejected restore aside: %w", err)
		}
		return false, nil
	}
	if _, err := os.Stat(l.DB()); err == nil {
		if err := keepCurrent(l, now); err != nil {
			return false, fmt.Errorf("backup: keep the current database before restoring: %w", err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return false, fmt.Errorf("backup: %w", err)
	}
	// The current database was closed cleanly (its WAL is checkpointed
	// into the copy above): its WAL files must not be applied to the
	// restored file.
	for _, p := range []string{l.DB() + "-wal", l.DB() + "-shm"} {
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			return false, fmt.Errorf("backup: %w", err)
		}
	}
	if err := syncFile(pending); err != nil {
		return false, err
	}
	if err := os.Rename(pending, l.DB()); err != nil {
		return false, fmt.Errorf("backup: %w", err)
	}
	slog.Info("backup: restore applied", "database", l.DB())
	return true, nil
}

// keepCurrent copies the current database, compressed, to
// backups/pre-restore-<now>.db.gz.
func keepCurrent(l paths.Layout, now time.Time) error {
	if err := os.MkdirAll(l.Backups(), 0o700); err != nil {
		return err
	}
	db, err := store.Open(l.DB())
	if err != nil {
		return err
	}
	name := "pre-restore-" + now.UTC().Format(nameLayout) + ".db.gz"
	err = writeBackup(context.Background(), db, filepath.Join(l.Backups(), name))
	return errors.Join(err, db.Close())
}

// CheckSecrets counts the sealed secrets in db that box cannot open:
// plugin secret fields and TOTP secrets. A count above zero means the
// database was restored from another installation without its recovery
// key (see the package documentation).
func CheckSecrets(ctx context.Context, db *store.DB, box *secrets.Box) (int, error) {
	var sealed []string
	rows, err := db.QueryContext(ctx, `SELECT secret_fields FROM plugins ORDER BY id`)
	if err != nil {
		return 0, err
	}
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			rows.Close()
			return 0, err
		}
		var fields map[string]string
		if err := json.Unmarshal([]byte(raw), &fields); err != nil {
			sealed = append(sealed, raw) // unreadable as well
			continue
		}
		for _, v := range fields {
			sealed = append(sealed, v)
		}
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return 0, err
	}
	rows, err = db.QueryContext(ctx, `SELECT totp_secret, totp_pending FROM users ORDER BY id`)
	if err != nil {
		return 0, err
	}
	for rows.Next() {
		var a, b string
		if err := rows.Scan(&a, &b); err != nil {
			rows.Close()
			return 0, err
		}
		for _, v := range []string{a, b} {
			if v != "" {
				sealed = append(sealed, v)
			}
		}
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return 0, err
	}
	n := 0
	for _, v := range sealed {
		if _, err := box.Open(v); err != nil {
			n++
		}
	}
	return n, nil
}
