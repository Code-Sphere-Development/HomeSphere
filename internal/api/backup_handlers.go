package api

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"smarthome/internal/backup"
	"smarthome/internal/store"
	"smarthome/internal/tasks"
)

// BackupService is what the API uses of the backup package
// (*backup.Service).
type BackupService interface {
	List() ([]backup.Info, error)
	Create(ctx context.Context) (backup.Info, error)
	Delete(name string) error
	Open(name string) (*os.File, backup.Info, error)
	StageBackup(name string) error
	StageUpload(r io.Reader) error
	Export(ctx context.Context) (backup.Bundle, error)
	Import(ctx context.Context, b backup.Bundle, opts backup.ImportOptions) ([]backup.Change, error)
	RecoveryKey() (string, error)
	Remote(ctx context.Context) (backup.RemoteView, error)
	SetRemote(ctx context.Context, in backup.RemoteInput) (backup.RemoteView, error)
	DeleteRemote(ctx context.Context) error
	TestRemote(ctx context.Context) error
	StartOneDriveLogin(ctx context.Context) (backup.DeviceLogin, error)
	OneDriveLoginStatus() backup.DeviceLoginStatus
}

// maxImportBytes bounds an uploaded configuration ZIP.
const maxImportBytes = 64 << 20

// recoveryKeyWarning accompanies the revealed recovery key.
const recoveryKeyWarning = "This key opens all secrets stored by this installation (plugin passwords, " +
	"two-factor secrets). Backups do not contain it: keep it safe and separate from the backups. Restoring a " +
	"backup on another installation needs it as core/secret.key."

// backupRoutes registers the backup, export/import and recovery key
// endpoints below /admin (requireAdmin is applied by the caller).
func (s *server) backupRoutes(r chi.Router) {
	r.Get("/backups", s.adminListBackups)
	r.Post("/backups", s.adminCreateBackup)
	r.Post("/backups/upload", s.adminUploadBackup)
	r.Get("/backups/{name}/download", s.adminDownloadBackup)
	r.Post("/backups/{name}/restore", s.adminRestoreBackup)
	r.Delete("/backups/{name}", s.adminDeleteBackup)
	r.Get("/export", s.adminExport)
	r.Post("/import", s.adminImport)
	// Re-entering the password is a sign-in: sessions only, rate-limited.
	r.With(requireSession, s.rateLimit).Post("/recovery-key", s.adminRecoveryKey)
	r.Get("/backup-remote", s.adminGetBackupRemote)
	r.Put("/backup-remote", s.adminPutBackupRemote)
	r.Delete("/backup-remote", s.adminDeleteBackupRemote)
	r.Post("/backup-remote/test", s.adminTestBackupRemote)
	r.Post("/backup-remote/onedrive/login", s.adminStartOneDriveLogin)
	r.Get("/backup-remote/onedrive/login", s.adminOneDriveLoginStatus)
}

// adminGetBackupRemote answers the remote target (cloud backup) without its
// password; {"remote": null} if none is set.
func (s *server) adminGetBackupRemote(w http.ResponseWriter, r *http.Request) {
	v, err := s.deps.Backup.Remote(r.Context())
	if errors.Is(err, backup.ErrRemoteNotConfigured) {
		writeJSON(w, http.StatusOK, map[string]any{"remote": nil})
		return
	}
	if err != nil {
		internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"remote": v})
}

// adminPutBackupRemote sets the remote target; "password" absent keeps the
// stored one, "" removes it. Audited without the password.
func (s *server) adminPutBackupRemote(w http.ResponseWriter, r *http.Request) {
	var in backup.RemoteInput
	if !decodeJSON(w, r, &in) {
		return
	}
	v, err := s.deps.Backup.SetRemote(r.Context(), in)
	if errors.Is(err, backup.ErrRemoteInvalid) {
		invalidInput(w, err.Error())
		return
	}
	if err != nil {
		internalError(w, r, err)
		return
	}
	s.recordAdmin(r, "backup.remote_set", "backup_remote", "1", v.URL, // checked: no credentials or query in it
		map[string]any{"enabled": v.Enabled, "password_changed": in.Password != nil})
	writeJSON(w, http.StatusOK, map[string]any{"remote": v})
}

func (s *server) adminDeleteBackupRemote(w http.ResponseWriter, r *http.Request) {
	if err := s.deps.Backup.DeleteRemote(r.Context()); err != nil {
		internalError(w, r, err)
		return
	}
	s.recordAdmin(r, "backup.remote_delete", "backup_remote", "1", "", nil)
	w.WriteHeader(http.StatusNoContent)
}

// adminTestBackupRemote checks the stored target; the outcome is the
// answer ({"ok": true} or {"ok": false, "error": …}), not an HTTP error.
func (s *server) adminTestBackupRemote(w http.ResponseWriter, r *http.Request) {
	err := s.deps.Backup.TestRemote(r.Context())
	switch {
	case errors.Is(err, backup.ErrRemoteNotConfigured):
		notFound(w, r)
	case err != nil:
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
	default:
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	}
}

// adminStartOneDriveLogin starts the device code flow for the stored
// OneDrive target; the answer is the code and address to approve it at.
func (s *server) adminStartOneDriveLogin(w http.ResponseWriter, r *http.Request) {
	d, err := s.deps.Backup.StartOneDriveLogin(r.Context())
	switch {
	case errors.Is(err, backup.ErrRemoteNotConfigured):
		notFound(w, r)
		return
	case errors.Is(err, backup.ErrRemoteInvalid):
		invalidInput(w, err.Error())
		return
	case err != nil:
		writeError(w, http.StatusBadGateway, CodeInvalidUpstream, err.Error())
		return
	}
	s.recordAdmin(r, "backup.onedrive_login", "backup_remote", "1", "", nil)
	writeJSON(w, http.StatusOK, map[string]any{"login": d})
}

// adminOneDriveLoginStatus answers {"status": "none"|"pending"|"done"|"error"}.
func (s *server) adminOneDriveLoginStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.deps.Backup.OneDriveLoginStatus())
}

// backupError answers the errors of the backup service.
func backupError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, backup.ErrInvalidName):
		invalidInput(w, "invalid backup name")
	case errors.Is(err, backup.ErrNotFound):
		notFound(w, r)
	case errors.Is(err, backup.ErrExists):
		writeError(w, http.StatusConflict, CodeConflict, "a backup was made this second, try again")
	case errors.Is(err, backup.ErrTooLarge):
		writeError(w, http.StatusRequestEntityTooLarge, CodeTooLarge, "the file is too large")
	case errors.Is(err, store.ErrSchemaNewer):
		writeError(w, http.StatusBadRequest, CodeInvalidBackup, "the backup was made by a newer version")
	case errors.Is(err, backup.ErrInvalidBackup):
		writeError(w, http.StatusBadRequest, CodeInvalidBackup, "the file is not a valid backup")
	case errors.Is(err, backup.ErrInvalidImport):
		invalidInput(w, strings.TrimPrefix(err.Error(), backup.ErrInvalidImport.Error()+": "))
	default:
		internalError(w, r, err)
	}
}

func (s *server) adminListBackups(w http.ResponseWriter, r *http.Request) {
	list, err := s.deps.Backup.List()
	if err != nil {
		internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"backups": list})
}

func (s *server) adminCreateBackup(w http.ResponseWriter, r *http.Request) {
	info, err := s.deps.Backup.Create(r.Context())
	if err != nil {
		backupError(w, r, err)
		return
	}
	s.recordAdmin(r, "backup.create", "backup", info.Name, info.Name, map[string]any{"size": info.Size})
	writeJSON(w, http.StatusCreated, info)
}

func (s *server) adminDeleteBackup(w http.ResponseWriter, r *http.Request) {
	name := chi.URLParam(r, "name")
	if err := s.deps.Backup.Delete(name); err != nil {
		backupError(w, r, err)
		return
	}
	s.recordAdmin(r, "backup.delete", "backup", name, name, nil)
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) adminDownloadBackup(w http.ResponseWriter, r *http.Request) {
	name := chi.URLParam(r, "name")
	f, info, err := s.deps.Backup.Open(name)
	if err != nil {
		backupError(w, r, err)
		return
	}
	defer f.Close()
	s.recordAdmin(r, "backup.download", "backup", info.Name, info.Name, map[string]any{"size": info.Size})
	h := w.Header()
	ctype := "application/vnd.sqlite3"
	if strings.HasSuffix(info.Name, ".gz") {
		ctype = "application/gzip"
	}
	h.Set("Content-Type", ctype)
	h.Set("Content-Disposition", `attachment; filename="`+info.Name+`"`)
	h.Set("Cache-Control", "no-store")
	http.ServeContent(w, r, info.Name, info.CreatedAt, f)
}

// staged answers a staged restore with 202 and then asks the app to
// restart (it shuts down gracefully, after this response is sent).
func (s *server) staged(w http.ResponseWriter, r *http.Request, source string) {
	s.recordAdmin(r, "backup.restore", "backup", source, source, nil)
	restarting := s.deps.Restart != nil
	writeJSON(w, http.StatusAccepted, map[string]any{"restarting": restarting})
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
	if restarting {
		s.deps.Restart()
	}
}

func (s *server) adminRestoreBackup(w http.ResponseWriter, r *http.Request) {
	name := chi.URLParam(r, "name")
	if err := s.deps.Backup.StageBackup(name); err != nil {
		backupError(w, r, err)
		return
	}
	s.staged(w, r, name)
}

// adminUploadBackup takes a backup file as the raw request body
// (application/octet-stream, at most backup.MaxUploadBytes).
func (s *server) adminUploadBackup(w http.ResponseWriter, r *http.Request) {
	if err := s.deps.Backup.StageUpload(r.Body); err != nil {
		backupError(w, r, err)
		return
	}
	s.staged(w, r, "upload")
}

func (s *server) adminExport(w http.ResponseWriter, r *http.Request) {
	b, err := s.deps.Backup.Export(r.Context())
	if err != nil {
		internalError(w, r, err)
		return
	}
	var buf bytes.Buffer
	if err := b.WriteZip(&buf); err != nil {
		internalError(w, r, err)
		return
	}
	s.recordAdmin(r, "config.export", "config", "", "", nil)
	h := w.Header()
	h.Set("Content-Type", "application/zip")
	h.Set("Content-Disposition", `attachment; filename="smarthome-export-`+time.Now().UTC().Format("20060102-150405")+`.zip"`)
	h.Set("Content-Length", strconv.Itoa(buf.Len()))
	h.Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(buf.Bytes())
}

// adminImport takes an export ZIP as the raw request body; with
// ?dry_run=true it only returns the changes.
func (s *server) adminImport(w http.ResponseWriter, r *http.Request) {
	dryRun := false
	if v := r.URL.Query().Get("dry_run"); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			invalidInput(w, "dry_run must be true or false")
			return
		}
		dryRun = b
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxImportBytes))
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeError(w, http.StatusRequestEntityTooLarge, CodeTooLarge, "the file is too large")
			return
		}
		invalidInput(w, "could not read the request body")
		return
	}
	b, err := backup.ReadZip(raw)
	if err != nil {
		backupError(w, r, err)
		return
	}
	a := authFrom(r.Context())
	// Task lists and their access lists may change: who could see a list
	// before is told as well as who sees it now.
	var tasksBefore map[string][]tasks.AccessEntry
	if !dryRun {
		if tasksBefore, err = s.taskAccessSnapshot(r.Context()); err != nil {
			internalError(w, r, err)
			return
		}
	}
	changes, err := s.deps.Backup.Import(r.Context(), b, backup.ImportOptions{DryRun: dryRun, ActorUserID: a.user.ID})
	if err != nil {
		backupError(w, r, err)
		return
	}
	summary := backup.Summarize(changes)
	if !dryRun {
		s.recordAdmin(r, "config.import", "config", "", "", map[string]any{"changes": summary})
		s.announceAllTasks(r.Context(), tasksBefore)
		// Imported plugin lists have no tasks yet: the mirror is rebuilt.
		if s.deps.Tasks != nil {
			s.deps.Tasks.SyncPluginListsSoon(r.Context())
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"dry_run": dryRun, "changes": changes, "summary": summary})
}

// adminRecoveryKey reveals the secret key after the administrator entered
// their password again. Every attempt is audited (never the key).
func (s *server) adminRecoveryKey(w http.ResponseWriter, r *http.Request) {
	a := authFrom(r.Context())
	var req struct {
		Password string `json:"password"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if !s.verifyPassword(w, r, a, req.Password) {
		s.record(r.Context(), securityEntry(a.auditActor(), "security.recovery_key", "user", a.user.ID, a.user.DisplayName,
			nil, CodeInvalidCredentials))
		return
	}
	key, err := s.deps.Backup.RecoveryKey()
	if err != nil {
		internalError(w, r, err)
		return
	}
	s.recordAdmin(r, "security.recovery_key", "user", a.user.ID, a.user.DisplayName, nil)
	writeJSON(w, http.StatusOK, map[string]string{"key": key, "warning": recoveryKeyWarning})
}
