package market

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"smarthome/internal/plugins"
)

// Plugins from GitHub releases (internal/plugingh) are installed like market
// plugins: into <data>/market/plugins through PluginOps, stopped and
// rescanned, in the job slot of this installer. What differs is where the
// archive comes from and who owns the ID: a plugin ID belongs either to the
// marketplace (market_installed) or to GitHub (plugin_github).

// githubStagingProbe is where an archive is unpacked before its plugin ID is
// known; the tree is then moved to <StagingDir>/<id>.
const githubStagingProbe = ".github-probe"

// ArchiveJob is the install of a plugin archive that does not come from a
// market source.
type ArchiveJob struct {
	// Fetch writes the tar.gz archive to w. It runs inside the job slot.
	Fetch func(ctx context.Context, w io.Writer) error
	// WantID, if set, is the ID the plugin must have (updates).
	WantID string
	// Claim, if set, runs once the manifest is known and the ID passed the
	// general ownership checks; an error stops the install.
	Claim func(ctx context.Context, m plugins.Manifest) error
	// Commit, if set, runs after the files are in place (the record of the
	// install); its error is returned and the files are put back as they
	// were (uninstalled after a first install, the previous version after an
	// update), so no plugin stays installed without its record.
	Commit func(ctx context.Context, m plugins.Manifest) error
}

// githubOwned reports whether plugin id was installed from GitHub; a
// database error counts as owned (the ID is then refused).
func (i *Installer) githubOwned(ctx context.Context, id string) bool {
	var one int
	err := i.d.DB.QueryRowContext(ctx, `SELECT 1 FROM plugin_github WHERE plugin_id = ?`, id).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false
	}
	if err != nil {
		slog.Error("market: check plugin_github", "id", id, "err", err)
	}
	return true
}

// checkNotGitHub refuses market work on a plugin ID owned by plugin_github,
// whatever market_installed says (a stale row included): the market must
// never write into files GitHub owns.
func (i *Installer) checkNotGitHub(ctx context.Context, typ, id string) error {
	if typ == TypePlugin && i.githubOwned(ctx, id) {
		return fmt.Errorf("%w: %s ist von GitHub installiert", ErrIDTaken, id)
	}
	return nil
}

// PluginPresent reports whether the files of plugin id are installed in the
// market directory.
func (i *Installer) PluginPresent(id string) bool {
	if i.d.Plugins == nil {
		return false
	}
	o, ok := i.d.Plugins.Origin(id)
	return ok && o == plugins.OriginMarket
}

// InstallArchive installs the plugin of an archive Fetch delivers, in the
// job slot and synchronously (ErrBusy if a job runs). Checks as for market
// plugins (archive limits, manifest, not builtin, no topic conflict); the
// manifest's version needs no index counterpart. A bundled or hand-placed
// plugin of the ID, and one installed from the marketplace, refuse with
// ErrIDTaken. A first install of the plugin is stored disabled; an update
// keeps the enabled flag and configuration.
func (i *Installer) InstallArchive(ctx context.Context, job ArchiveJob) (plugins.Manifest, error) {
	if !i.supports(TypePlugin) {
		return plugins.Manifest{}, fmt.Errorf("%w: Pakettyp %q wird nicht unterstützt", ErrInvalid, TypePlugin)
	}
	if err := i.acquire(); err != nil {
		return plugins.Manifest{}, err
	}
	defer i.release()
	i.takeStaged().discard(i.d.StagingDir)
	ctx, cancel := context.WithTimeout(ctx, jobTimeout)
	defer cancel()
	ctx, unbind := i.bound(ctx)
	defer unbind()

	path, err := i.fetchArchive(ctx, job.Fetch)
	if err != nil {
		return plugins.Manifest{}, err
	}
	defer os.Remove(path)

	probe := filepath.Join(i.d.StagingDir, githubStagingProbe)
	defer os.RemoveAll(probe)
	if err := i.extractPlugin(path, probe); err != nil {
		return plugins.Manifest{}, err
	}
	m, err := loadStagedManifest(probe)
	if err != nil {
		return plugins.Manifest{}, err
	}
	id := m.ID
	if job.WantID != "" && id != job.WantID {
		return plugins.Manifest{}, artifactErr(fmt.Errorf("market: Paket enthält %s, erwartet %s", id, job.WantID))
	}
	if i.shadowed(id) {
		return plugins.Manifest{}, fmt.Errorf("%w: %s ist ein eingebautes oder von Hand eingebundenes Plugin; erst aus dem Verzeichnis nehmen", ErrIDTaken, id)
	}
	if _, err := i.d.Sources.GetInstalled(ctx, TypePlugin, id); err == nil {
		return plugins.Manifest{}, fmt.Errorf("%w: %s ist aus dem Marktplatz installiert", ErrIDTaken, id)
	} else if !errors.Is(err, ErrNotFound) {
		return plugins.Manifest{}, err
	}
	if job.Claim != nil {
		if err := job.Claim(ctx, m); err != nil {
			return plugins.Manifest{}, err
		}
	}
	if err := i.d.Plugins.TopicConflict(m); err != nil {
		return plugins.Manifest{}, kindError{ErrTopicConflict, fmt.Errorf("market: %w", err)}
	}

	// The tree moves to <staging>/<id>, where PluginOps expects it.
	staging := filepath.Join(i.d.StagingDir, id)
	defer os.RemoveAll(staging)
	if err := os.RemoveAll(staging); err != nil {
		return plugins.Manifest{}, err
	}
	if err := os.Rename(probe, staging); err != nil {
		return plugins.Manifest{}, err
	}
	fresh := !i.PluginPresent(id)
	if err := i.activate(ctx, id, fresh); err != nil {
		return plugins.Manifest{}, err
	}
	if job.Commit != nil {
		if err := job.Commit(context.WithoutCancel(ctx), m); err != nil {
			i.undo(ctx, id, fresh)
			return plugins.Manifest{}, err
		}
	}
	i.notify()
	return m, nil
}

// activate is the end of putPlugin: a plugin whose files were not there
// (first install, or files lost after a restore) is stored disabled, with its
// stored configuration kept, as the marketplace restore does; an update in
// place keeps the enabled flag. PluginOps then installs the staged tree
// while the plugin is stopped.
func (i *Installer) activate(ctx context.Context, id string, fresh bool) error {
	if fresh {
		if err := plugins.StoreDisabled(ctx, i.d.DB, id, i.now()); err != nil {
			return err
		}
	}
	return i.withPluginStopped(ctx, id, func(ctx context.Context) error { return i.d.PluginOps.Install(ctx, id) })
}

// undoTimeout bounds the undo of an install after a failed record.
const undoTimeout = 2 * time.Minute

// undo puts the files back after the record of an install failed: a first
// install is uninstalled, an update goes back to the previous version. It
// runs on a context the request cannot cancel. If it fails, the plugin is
// stored disabled, so the tree without a record cannot start before an
// administrator looks at it. The failure is logged; the caller returns the
// original error.
func (i *Installer) undo(parent context.Context, id string, fresh bool) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), undoTimeout)
	defer cancel()
	err := i.withPluginStopped(ctx, id, func(ctx context.Context) error {
		if fresh {
			return i.d.PluginOps.Uninstall(ctx, id)
		}
		return i.d.PluginOps.Rollback(ctx, id)
	})
	if err == nil {
		slog.Warn("market: install undone, its record could not be saved", "plugin", id, "fresh", fresh)
		return
	}
	slog.Error("market: undo install after a failed record failed, plugin stored disabled", "plugin", id, "fresh", fresh, "err", err)
	// Fresh contexts, one per step: the undo may have used up its own
	// timeout, and a slow stop must not starve the others.
	step := func(d time.Duration) (context.Context, context.CancelFunc) {
		return context.WithTimeout(context.WithoutCancel(parent), d)
	}
	dctx, dcancel := step(10 * time.Second)
	derr := plugins.StoreDisabled(dctx, i.d.DB, id, i.now())
	dcancel()
	if derr != nil {
		slog.Error("market: store plugin disabled", "plugin", id, "err", derr)
	}
	// withPluginStopped has rescanned already and may have restarted the
	// plugin while it was still enabled: stop it again.
	sctx, scancel := step(undoTimeout)
	serr := i.d.Plugins.Stopped(sctx, id)
	scancel()
	if serr != nil {
		slog.Error("market: stop plugin after a failed undo", "plugin", id, "err", serr)
		return
	}
	// Rescan only once it is recorded disabled; otherwise it stays stopped.
	if derr != nil {
		return
	}
	rctx, rcancel := step(10 * time.Second)
	defer rcancel()
	if rerr := i.d.Plugins.Rescan(rctx, id); rerr != nil {
		slog.Error("market: rescan plugin after a failed undo", "plugin", id, "err", rerr)
	}
}

// fetchArchive runs fetch into a file in DownloadDir and returns its path.
func (i *Installer) fetchArchive(ctx context.Context, fetch func(context.Context, io.Writer) error) (string, error) {
	if err := os.MkdirAll(i.d.DownloadDir, 0o700); err != nil {
		return "", err
	}
	f, err := os.CreateTemp(i.d.DownloadDir, "artifact-*")
	if err != nil {
		return "", err
	}
	err = fetch(ctx, f)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}

// RemovePlugin uninstalls the files of a plugin that is not managed through
// market_installed (GitHub), in the job slot and synchronously. Data and
// configuration stay; the configuration is stored disabled, so a later
// install starts disabled. forget, if set, runs afterwards (the record).
func (i *Installer) RemovePlugin(ctx context.Context, id string, forget func(ctx context.Context) error) error {
	if !i.supports(TypePlugin) {
		return fmt.Errorf("%w: Pakettyp %q wird nicht unterstützt", ErrInvalid, TypePlugin)
	}
	if err := i.acquire(); err != nil {
		return err
	}
	defer i.release()
	i.takeStaged().discard(i.d.StagingDir)
	ctx, cancel := context.WithTimeout(ctx, jobTimeout)
	defer cancel()
	ctx, unbind := i.bound(ctx)
	defer unbind()
	if i.shadowed(id) {
		return fmt.Errorf("%w: %s", ErrIDTaken, id)
	}
	err := i.withPluginStopped(ctx, id, func(ctx context.Context) error { return i.d.PluginOps.Uninstall(ctx, id) })
	if err != nil {
		return err
	}
	// The files are gone: the state must follow even if ctx ended meanwhile.
	ctx = context.WithoutCancel(ctx)
	if err := plugins.StoreDisabled(ctx, i.d.DB, id, i.now()); err != nil {
		return err
	}
	if forget != nil {
		if err := forget(ctx); err != nil {
			return err
		}
	}
	i.notify()
	return nil
}
