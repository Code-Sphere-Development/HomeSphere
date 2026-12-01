// Package widgetgh installs widget packages from GitHub repositories: the
// zip asset of the repository's latest release, checked like an upload
// (widgets.Store.Install). It remembers the installed release (tag,
// version, sha256) and looks for newer releases; an update is only shown,
// an administrator installs it.
//
// Trust is that of a manual upload: releases are not signed, the package
// checks and the sandbox of package widgets apply. Downloads go through
// the marketplace's content client (no private addresses), size-limited.
package widgetgh

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"smarthome/internal/dashboards"
	"smarthome/internal/ghrelease"
	"smarthome/internal/store"
	"smarthome/internal/widgets"
)

// APIBase is GitHub's REST API.
const APIBase = "https://api.github.com"

const (
	fetchTimeout = 30 * time.Second
	// FirstDelay and Interval pace the background update check.
	FirstDelay = 2 * time.Minute
	Interval   = 6 * time.Hour
)

var (
	// ErrInvalidRepo: the input is no GitHub repository.
	ErrInvalidRepo = ghrelease.ErrInvalidRepo
	// ErrNoRelease: no usable release (none, or no single zip asset).
	ErrNoRelease = ghrelease.ErrNoRelease
	// ErrNotFound: the package was not installed from GitHub.
	ErrNotFound = errors.New("not installed from GitHub")
	// ErrUpToDate: the installed release is the latest.
	ErrUpToDate = errors.New("up to date")
	// ErrIDTaken: a package with the release's ID is installed and not from
	// this repository (replace it only on request).
	ErrIDTaken = errors.New("package ID already installed")
)

// maxStoredError caps last_error (GitHub's answers are not ours to store whole).
const maxStoredError = 500

// Installer is what the service uses of the widget store.
type Installer interface {
	Install(ctx context.Context, r io.ReaderAt, size int64, actor string) (widgets.Package, error)
	Lookup(widgetType string) (dashboards.WidgetSpec, bool)
}

// Record is a package installed from GitHub.
type Record struct {
	PackageID     string     `json:"package_id"`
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

// Service installs and updates widget packages from GitHub.
type Service struct {
	db      *store.DB
	widgets Installer
	client  func() (*http.Client, error)
	apiBase string
	// allowHTTP lets tests serve API and assets over plain http.
	allowHTTP bool
	now       func() time.Time
	log       *slog.Logger
	mu        sync.Mutex // one install/update at a time
}

// New returns the service; client yields the HTTP client for API and
// downloads (the marketplace's content client).
func New(db *store.DB, w Installer, client func() (*http.Client, error), log *slog.Logger) *Service {
	return &Service{db: db, widgets: w, client: client, apiBase: APIBase, now: time.Now, log: log}
}

// ParseRepo accepts "owner/name" or a github.com URL of the repository
// (with or without .git, trailing path or slash) and returns "owner/name".
func ParseRepo(raw string) (string, error) { return ghrelease.ParseRepo(raw) }

// release is the part of GitHub's release object used here.
type release = ghrelease.Release

// asset picks the package of a release: its only .zip asset, or among
// several the only one whose name contains "widget".
func releaseAsset(r release) (name, rawURL string, size int64, err error) {
	type a = struct {
		name, url string
		size      int64
	}
	var zips, named []a
	for _, x := range r.Assets {
		if strings.HasSuffix(strings.ToLower(x.Name), ".zip") {
			zips = append(zips, a{x.Name, x.URL, x.Size})
			if strings.Contains(strings.ToLower(x.Name), "widget") {
				named = append(named, a{x.Name, x.URL, x.Size})
			}
		}
	}
	pick := zips
	if len(zips) > 1 {
		pick = named
	}
	if len(pick) != 1 {
		return "", "", 0, fmt.Errorf("%w: release %s needs exactly one .zip asset (or one named …widget….zip)", ErrNoRelease, r.Tag)
	}
	if pick[0].size > widgets.MaxPackageBytes {
		return "", "", 0, fmt.Errorf("%w: %s is larger than 2 MB", widgets.ErrTooLarge, pick[0].name)
	}
	return pick[0].name, pick[0].url, pick[0].size, nil
}

func tagVersion(tag string) string { return ghrelease.TagVersion(tag) }

// gh is the shared GitHub client with this service's settings.
func (s *Service) gh() *ghrelease.Client {
	return &ghrelease.Client{HTTP: s.client, APIBase: s.apiBase, AllowHTTP: s.allowHTTP,
		DownloadTimeout: fetchTimeout, TooLarge: widgets.ErrTooLarge}
}

// fetch downloads the package of the latest release of repo.
func (s *Service) fetch(ctx context.Context, repo string) (release, []byte, string, error) {
	g := s.gh()
	r, err := g.Latest(ctx, repo)
	if err != nil {
		return release{}, nil, "", err
	}
	_, assetURL, size, err := releaseAsset(r)
	if err != nil {
		return release{}, nil, "", err
	}
	var buf bytes.Buffer
	_, sum, err := g.Download(ctx, assetURL, size, widgets.MaxPackageBytes, &buf)
	if err != nil {
		return release{}, nil, "", err
	}
	return r, buf.Bytes(), sum, nil
}

// httpsOnly makes the client refuse redirects to anything but https, so a
// redirect cannot downgrade the download of code.
func (s *Service) httpsOnly(c *http.Client) { s.gh().HTTPSOnly(c) }

// Install installs the latest release of a repository (any form ParseRepo
// takes) and records it. A package of the same ID that is installed and not
// from this repository is replaced only with replace (else ErrIDTaken).
func (s *Service) Install(ctx context.Context, raw, actor string, replace bool) (widgets.Package, Record, error) {
	repo, err := ParseRepo(raw)
	if err != nil {
		return widgets.Package{}, Record{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.installLocked(ctx, repo, "", actor, replace)
}

// installLocked downloads and installs; wantID, if set, must be the
// package's ID (updates), else an installed package of that ID must come
// from repo unless replace.
func (s *Service) installLocked(ctx context.Context, repo, wantID, actor string, replace bool) (widgets.Package, Record, error) {
	r, data, sum, err := s.fetch(ctx, repo)
	if err != nil {
		return widgets.Package{}, Record{}, err
	}
	id, _, err := widgets.CheckPackage(data)
	if err != nil {
		return widgets.Package{}, Record{}, err
	}
	switch {
	case wantID != "" && id != wantID:
		return widgets.Package{}, Record{}, fmt.Errorf("%w: the release contains %s, not %s", widgets.ErrInvalidPackage, id, wantID)
	case wantID == "" && !replace:
		if _, installed := s.widgets.Lookup(widgets.TypePrefix + id); installed {
			if rec, err := s.Get(ctx, id); err != nil || rec.Repo != repo {
				return widgets.Package{}, Record{}, fmt.Errorf("%w: %s", ErrIDTaken, id)
			}
		}
	}
	p, err := s.widgets.Install(ctx, bytes.NewReader(data), int64(len(data)), actor)
	if err != nil {
		return widgets.Package{}, Record{}, err
	}
	now := s.now().UTC().Truncate(time.Second)
	rec := Record{PackageID: p.ID, Repo: repo, Tag: r.Tag, Version: p.Version, SHA256: sum, InstalledAt: now,
		LatestTag: r.Tag, LatestVersion: tagVersion(r.Tag), CheckedAt: &now}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO widget_github
		(package_id, repo, tag, version, sha256, installed_at, latest_tag, latest_version, checked_at, last_error)
		VALUES (?,?,?,?,?,?,?,?,?, '')
		ON CONFLICT(package_id) DO UPDATE SET repo = excluded.repo, tag = excluded.tag, version = excluded.version,
			sha256 = excluded.sha256, installed_at = excluded.installed_at, latest_tag = excluded.latest_tag,
			latest_version = excluded.latest_version, checked_at = excluded.checked_at, last_error = ''`,
		rec.PackageID, rec.Repo, rec.Tag, rec.Version, rec.SHA256, ts(now), rec.LatestTag, rec.LatestVersion, ts(now)); err != nil {
		return widgets.Package{}, Record{}, err
	}
	return p, rec, nil
}

// Update installs the latest release of a package installed from GitHub
// (ErrUpToDate if that is the installed one).
func (s *Service) Update(ctx context.Context, id, actor string) (widgets.Package, Record, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, err := s.Get(ctx, id)
	if err != nil {
		return widgets.Package{}, Record{}, err
	}
	if rec, err = s.check(ctx, rec); err != nil {
		return widgets.Package{}, Record{}, err
	}
	if !rec.UpdateAvailable() {
		return widgets.Package{}, rec, ErrUpToDate
	}
	return s.installLocked(ctx, rec.Repo, id, actor, false)
}

// Check looks for a newer release of a package installed from GitHub and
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
		rec.LastError = truncate(err.Error(), maxStoredError)
		_, _ = s.db.ExecContext(ctx, `UPDATE widget_github SET checked_at = ?, last_error = ? WHERE package_id = ?`,
			ts(now), rec.LastError, rec.PackageID)
		return rec, err
	}
	rec.LatestTag, rec.LatestVersion, rec.LastError = r.Tag, tagVersion(r.Tag), ""
	if _, err := s.db.ExecContext(ctx, `UPDATE widget_github SET latest_tag = ?, latest_version = ?, checked_at = ?, last_error = ''
		WHERE package_id = ?`, rec.LatestTag, rec.LatestVersion, ts(now), rec.PackageID); err != nil {
		return rec, err
	}
	return rec, nil
}

// CheckAll checks every package installed from GitHub; failures are kept per package.
func (s *Service) CheckAll(ctx context.Context) {
	list, err := s.List(ctx)
	if err != nil {
		s.log.Warn("widgetgh: list", "err", err)
		return
	}
	for _, rec := range list {
		if ctx.Err() != nil {
			return
		}
		if _, err := s.check(ctx, rec); err != nil {
			s.log.Info("widgetgh: update check failed", "package", rec.PackageID, "repo", rec.Repo, "err", err)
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

const recordCols = `package_id, repo, tag, version, sha256, installed_at, latest_tag, latest_version, checked_at, last_error`

func scanRecord(sc interface{ Scan(...any) error }) (Record, error) {
	var r Record
	var installed string
	var checked sql.NullString
	if err := sc.Scan(&r.PackageID, &r.Repo, &r.Tag, &r.Version, &r.SHA256, &installed, &r.LatestTag, &r.LatestVersion,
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

// Get returns the record of a package (ErrNotFound if not from GitHub).
func (s *Service) Get(ctx context.Context, id string) (Record, error) {
	r, err := scanRecord(s.db.QueryRowContext(ctx, `SELECT `+recordCols+` FROM widget_github WHERE package_id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Record{}, ErrNotFound
	}
	return r, err
}

// List returns all records, by package ID.
func (s *Service) List(ctx context.Context) ([]Record, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+recordCols+` FROM widget_github ORDER BY package_id`)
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

// Forget drops the record of a package (removed, or replaced by an upload).
func (s *Service) Forget(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM widget_github WHERE package_id = ?`, id)
	return err
}

func ts(t time.Time) string { return t.UTC().Format(time.RFC3339) }

var truncate = ghrelease.Truncate
