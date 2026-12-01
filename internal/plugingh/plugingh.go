// Package plugingh installs plugins from GitHub repositories: the
// tar.gz asset of the repository's latest release for this platform, put in
// place like a marketplace plugin (market.Installer.InstallArchive: same
// archive limits, manifest checks, stop and rescan, job slot). It remembers
// the installed release (tag, version, sha256) and looks for newer
// releases; an update is only shown, an administrator installs it.
//
// Trust is that of a manual installation: releases are not signed. A first
// install is disabled; an update keeps the enabled flag and configuration.
// Downloads go through the marketplace's content client (no private
// addresses), https only, size-limited.
package plugingh

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"runtime"
	"strings"
	"time"

	"smarthome/internal/ghrelease"
	"smarthome/internal/market"
	"smarthome/internal/pluginpkg"
	"smarthome/internal/plugins"
	"smarthome/internal/store"
)

const (
	// FirstDelay and Interval pace the background update check.
	FirstDelay = 2 * time.Minute
	Interval   = 6 * time.Hour
)

var (
	// ErrInvalidRepo and ErrNoRelease are those of ghrelease: no GitHub
	// repository, no usable release (none, or no package for this platform).
	ErrInvalidRepo = ghrelease.ErrInvalidRepo
	ErrNoRelease   = ghrelease.ErrNoRelease
	// ErrNotFound: the plugin was not installed from GitHub.
	ErrNotFound = errors.New("not installed from GitHub")
	// ErrUpToDate: the installed release is the latest.
	ErrUpToDate = errors.New("up to date")
	// ErrIDTaken: the plugin's ID belongs to another source (the same as
	// market.ErrIDTaken).
	ErrIDTaken = market.ErrIDTaken
	// ErrSource: GitHub could not be reached or answered with an error.
	ErrSource = errors.New("GitHub not reachable")
)

// Installer is what the service uses of the market installer.
type Installer interface {
	InstallArchive(ctx context.Context, job market.ArchiveJob) (plugins.Manifest, error)
	RemovePlugin(ctx context.Context, id string, forget func(ctx context.Context) error) error
	PluginPresent(id string) bool
}

// Record is a plugin installed from GitHub.
type Record struct {
	PluginID      string     `json:"plugin_id"`
	Repo          string     `json:"repo"`
	Tag           string     `json:"tag"`
	Version       string     `json:"version"`
	SHA256        string     `json:"sha256"`
	InstalledAt   time.Time  `json:"installed_at"`
	LatestTag     string     `json:"latest_tag"`
	LatestVersion string     `json:"latest_version"`
	CheckedAt     *time.Time `json:"checked_at"`
	LastError     string     `json:"last_error"`
}

// UpdateAvailable says whether the last check found a newer release.
func (r Record) UpdateAvailable() bool {
	return ghrelease.UpdateAvailable(r.Tag, r.Version, r.LatestTag, r.LatestVersion)
}

// Service installs and updates plugins from GitHub. One install, update or
// removal runs at a time through the installer's job slot (market.ErrBusy).
type Service struct {
	db     *store.DB
	inst   Installer
	client func() (*http.Client, error)
	// apiBase and allowHTTP let tests serve API and assets from httptest.
	apiBase   string
	allowHTTP bool
	// goos and goarch select the asset (this platform; tests override).
	goos, goarch string
	now          func() time.Time
	log          *slog.Logger
}

// New returns the service; client yields the HTTP client for API and
// downloads (the marketplace's content client).
func New(db *store.DB, inst Installer, client func() (*http.Client, error), log *slog.Logger) *Service {
	return &Service{db: db, inst: inst, client: client, apiBase: ghrelease.APIBase,
		goos: runtime.GOOS, goarch: runtime.GOARCH, now: time.Now, log: log}
}

func (s *Service) gh() *ghrelease.Client {
	return &ghrelease.Client{HTTP: s.client, APIBase: s.apiBase, AllowHTTP: s.allowHTTP}
}

// pickAsset chooses the package of a release: the only asset ending in
// -<goos>-<goarch>.tar.gz, else the only one ending in -any.tar.gz.
func pickAsset(r ghrelease.Release, goos, goarch string) (ghrelease.Asset, error) {
	find := func(suffix string) []ghrelease.Asset {
		var out []ghrelease.Asset
		for _, a := range r.Assets {
			if strings.HasSuffix(strings.ToLower(a.Name), suffix) {
				out = append(out, a)
			}
		}
		return out
	}
	platform := "-" + goos + "-" + goarch + ".tar.gz"
	for _, suffix := range []string{platform, "-any.tar.gz"} {
		switch got := find(suffix); len(got) {
		case 0:
		case 1:
			if got[0].Size > pluginpkg.PluginLimits.MaxPacked {
				return ghrelease.Asset{}, fmt.Errorf("%w: %s is larger than %d MiB", ghrelease.ErrTooLarge, got[0].Name, pluginpkg.PluginLimits.MaxPacked>>20)
			}
			return got[0], nil
		default:
			return ghrelease.Asset{}, fmt.Errorf("%w: release %s has several assets ending in %s", ErrNoRelease, r.Tag, suffix)
		}
	}
	return ghrelease.Asset{}, fmt.Errorf("%w: release %s has no package for %s/%s (expected …%s or …-any.tar.gz)",
		ErrNoRelease, r.Tag, goos, goarch, platform)
}

// source wraps a GitHub failure (network, HTTP status) as ErrSource; the
// errors that name a problem of the release stay as they are.
func source(err error) error {
	if err == nil || errors.Is(err, ErrNoRelease) || errors.Is(err, ghrelease.ErrTooLarge) ||
		errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	return fmt.Errorf("%w: %w", ErrSource, err)
}

// Install installs the latest release of a repository (any form
// ghrelease.ParseRepo takes) and records it. It returns the record and the
// version it replaced ("" for a first install).
func (s *Service) Install(ctx context.Context, raw string) (Record, string, error) {
	repo, err := ghrelease.ParseRepo(raw)
	if err != nil {
		return Record{}, "", err
	}
	return s.install(ctx, repo, "")
}

// install downloads and installs; wantID, if set, must be the plugin's ID
// (updates). A plugin of the ID installed from another repository refuses.
func (s *Service) install(ctx context.Context, repo, wantID string) (Record, string, error) {
	g := s.gh()
	r, err := g.Latest(ctx, repo)
	if err != nil {
		return Record{}, "", source(err)
	}
	asset, err := pickAsset(r, s.goos, s.goarch)
	if err != nil {
		return Record{}, "", err
	}
	var sum, previous string
	rec := Record{Repo: repo, Tag: r.Tag, LatestTag: r.Tag, LatestVersion: ghrelease.TagVersion(r.Tag)}
	_, err = s.inst.InstallArchive(ctx, market.ArchiveJob{
		WantID: wantID,
		// An update (or the refetch of missing files) keeps enabled flag and configuration.
		KeepState: wantID != "",
		Fetch: func(ctx context.Context, w io.Writer) error {
			var derr error
			_, sum, derr = g.Download(ctx, asset.URL, asset.Size, pluginpkg.PluginLimits.MaxPacked, w)
			return source(derr)
		},
		Claim: func(ctx context.Context, m plugins.Manifest) error {
			old, err := s.Get(ctx, m.ID)
			switch {
			case errors.Is(err, ErrNotFound):
			case err != nil:
				return err
			case old.Repo != repo:
				return fmt.Errorf("%w: %s ist von %s installiert", ErrIDTaken, m.ID, old.Repo)
			default:
				previous = old.Version
			}
			return nil
		},
		Commit: func(ctx context.Context, m plugins.Manifest) error {
			now := s.now().UTC().Truncate(time.Second)
			rec.PluginID, rec.Version, rec.SHA256, rec.InstalledAt, rec.CheckedAt = m.ID, m.Version, sum, now, &now
			_, err := s.db.ExecContext(ctx, `INSERT INTO plugin_github
				(plugin_id, repo, tag, version, sha256, installed_at, latest_tag, latest_version, checked_at, last_error)
				VALUES (?,?,?,?,?,?,?,?,?, '')
				ON CONFLICT(plugin_id) DO UPDATE SET repo = excluded.repo, tag = excluded.tag, version = excluded.version,
					sha256 = excluded.sha256, installed_at = excluded.installed_at, latest_tag = excluded.latest_tag,
					latest_version = excluded.latest_version, checked_at = excluded.checked_at, last_error = ''`,
				rec.PluginID, rec.Repo, rec.Tag, rec.Version, rec.SHA256, ts(now), rec.LatestTag, rec.LatestVersion, ts(now))
			return err
		},
	})
	if err != nil {
		return Record{}, "", err
	}
	return rec, previous, nil
}

// Update installs the latest release of a plugin installed from GitHub
// (ErrUpToDate if that is the installed one and its files are in place; the
// files of a plugin missing after a restore are fetched again). It returns
// the record and the replaced version.
func (s *Service) Update(ctx context.Context, id string) (Record, string, error) {
	rec, err := s.Get(ctx, id)
	if err != nil {
		return Record{}, "", err
	}
	if rec, err = s.check(ctx, rec); err != nil {
		return Record{}, "", source(err)
	}
	if !rec.UpdateAvailable() && s.inst.PluginPresent(id) {
		return rec, "", ErrUpToDate
	}
	return s.install(ctx, rec.Repo, id)
}

// Remove uninstalls a plugin installed from GitHub; data and configuration
// stay. It returns the removed record.
func (s *Service) Remove(ctx context.Context, id string) (Record, error) {
	rec, err := s.Get(ctx, id)
	if err != nil {
		return Record{}, err
	}
	err = s.inst.RemovePlugin(ctx, id, func(ctx context.Context) error { return s.forget(ctx, id) })
	return rec, err
}

// Check looks for a newer release of a plugin installed from GitHub and
// records the result (also a failure, as last_error).
func (s *Service) Check(ctx context.Context, id string) (Record, error) {
	rec, err := s.Get(ctx, id)
	if err != nil {
		return Record{}, err
	}
	return s.check(ctx, rec)
}

func (s *Service) check(ctx context.Context, rec Record) (Record, error) {
	now := s.now().UTC().Truncate(time.Second)
	rec.CheckedAt = &now
	r, err := s.gh().Latest(ctx, rec.Repo)
	if err != nil {
		rec.LastError = ghrelease.Truncate(err.Error(), ghrelease.MaxStoredError)
		_, _ = s.db.ExecContext(ctx, `UPDATE plugin_github SET checked_at = ?, last_error = ? WHERE plugin_id = ?`,
			ts(now), rec.LastError, rec.PluginID)
		return rec, err
	}
	rec.LatestTag, rec.LatestVersion, rec.LastError = r.Tag, ghrelease.TagVersion(r.Tag), ""
	if _, err := s.db.ExecContext(ctx, `UPDATE plugin_github SET latest_tag = ?, latest_version = ?, checked_at = ?, last_error = ''
		WHERE plugin_id = ?`, rec.LatestTag, rec.LatestVersion, ts(now), rec.PluginID); err != nil {
		return rec, err
	}
	return rec, nil
}

// CheckAll checks every plugin installed from GitHub; failures are kept per plugin.
func (s *Service) CheckAll(ctx context.Context) {
	list, err := s.List(ctx)
	if err != nil {
		s.log.Warn("plugingh: list", "err", err)
		return
	}
	for _, rec := range list {
		if ctx.Err() != nil {
			return
		}
		if _, err := s.check(ctx, rec); err != nil {
			s.log.Info("plugingh: update check failed", "plugin", rec.PluginID, "repo", rec.Repo, "err", err)
		}
	}
}

// Run checks for updates after FirstDelay and then every Interval until ctx ends.
func (s *Service) Run(ctx context.Context) {
	t := time.NewTimer(FirstDelay)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.CheckAll(ctx)
			t.Reset(Interval)
		}
	}
}

const recordCols = `plugin_id, repo, tag, version, sha256, installed_at, latest_tag, latest_version, checked_at, last_error`

func scanRecord(sc interface{ Scan(...any) error }) (Record, error) {
	var r Record
	var installed string
	var checked sql.NullString
	if err := sc.Scan(&r.PluginID, &r.Repo, &r.Tag, &r.Version, &r.SHA256, &installed, &r.LatestTag, &r.LatestVersion,
		&checked, &r.LastError); err != nil {
		return Record{}, err
	}
	r.InstalledAt, _ = time.Parse(time.RFC3339, installed)
	if checked.Valid {
		if t, err := time.Parse(time.RFC3339, checked.String); err == nil {
			r.CheckedAt = &t
		}
	}
	return r, nil
}

// Get returns the record of a plugin (ErrNotFound if not from GitHub).
func (s *Service) Get(ctx context.Context, id string) (Record, error) {
	r, err := scanRecord(s.db.QueryRowContext(ctx, `SELECT `+recordCols+` FROM plugin_github WHERE plugin_id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Record{}, ErrNotFound
	}
	return r, err
}

// List returns all records, by plugin ID.
func (s *Service) List(ctx context.Context) ([]Record, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+recordCols+` FROM plugin_github ORDER BY plugin_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Record
	for rows.Next() {
		r, err := scanRecord(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Service) forget(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM plugin_github WHERE plugin_id = ?`, id)
	return err
}

func ts(t time.Time) string { return t.UTC().Format(time.RFC3339) }
