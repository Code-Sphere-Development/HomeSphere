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
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"smarthome/internal/dashboards"
	"smarthome/internal/store"
	"smarthome/internal/version"
	"smarthome/internal/widgets"
)

// APIBase is GitHub's REST API.
const APIBase = "https://api.github.com"

const (
	maxReleaseJSON = 1 << 20
	fetchTimeout   = 30 * time.Second
	// FirstDelay and Interval pace the background update check.
	FirstDelay = 2 * time.Minute
	Interval   = 6 * time.Hour
)

var (
	// ErrInvalidRepo: the input is no GitHub repository.
	ErrInvalidRepo = errors.New("invalid repository")
	// ErrNoRelease: no usable release (none, or no single zip asset).
	ErrNoRelease = errors.New("no usable release")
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
	if r.LatestTag == "" || r.LatestTag == r.Tag {
		return false
	}
	if r.LatestVersion != "" {
		if c, err := version.Compare(r.LatestVersion, r.Version); err == nil {
			return c > 0
		}
	}
	return true // a new tag without a comparable version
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

var repoPart = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9._-]{0,99})$`)

// ParseRepo accepts "owner/name" or a github.com URL of the repository
// (with or without .git, trailing path or slash) and returns "owner/name".
func ParseRepo(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if strings.Contains(s, "://") {
		u, err := url.Parse(s)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil ||
			(strings.ToLower(u.Hostname()) != "github.com" && strings.ToLower(u.Hostname()) != "www.github.com") {
			return "", fmt.Errorf("%w: only github.com repositories", ErrInvalidRepo)
		}
		s = u.Path
	} else if strings.HasPrefix(strings.ToLower(s), "github.com/") {
		s = s[len("github.com/"):]
	}
	parts := strings.Split(strings.Trim(s, "/"), "/")
	if len(parts) < 2 {
		return "", fmt.Errorf("%w: expected owner/name", ErrInvalidRepo)
	}
	owner, name := parts[0], strings.TrimSuffix(parts[1], ".git")
	if !repoPart.MatchString(owner) || !repoPart.MatchString(name) || name == "." || name == ".." {
		return "", fmt.Errorf("%w: expected owner/name", ErrInvalidRepo)
	}
	return owner + "/" + name, nil
}

// release is the part of GitHub's release object used here.
type release struct {
	Tag    string `json:"tag_name"`
	Assets []struct {
		Name string `json:"name"`
		URL  string `json:"browser_download_url"`
		Size int64  `json:"size"`
	} `json:"assets"`
}

// asset picks the package of a release: its only .zip asset, or among
// several the only one whose name contains "widget".
func (r release) asset() (name, rawURL string, size int64, err error) {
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

// tagVersion is the semantic version of a tag ("v1.2.0" → "1.2.0"), or "".
func tagVersion(tag string) string {
	v := strings.TrimPrefix(strings.TrimPrefix(tag, "v"), "V")
	if _, err := version.Compare(v, v); err != nil {
		return ""
	}
	return v
}

func (s *Service) get(ctx context.Context, c *http.Client, rawURL string, limit int64, accept string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", accept)
	req.Header.Set("User-Agent", "HomeSphere")
	resp, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, fmt.Errorf("%w: no release found", ErrNoRelease)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GitHub answered HTTP %d", resp.StatusCode)
	}
	if resp.ContentLength > limit {
		return nil, fmt.Errorf("%w: larger than %d bytes", widgets.ErrTooLarge, limit)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%w: larger than %d bytes", widgets.ErrTooLarge, limit)
	}
	return data, nil
}

// latest fetches the latest (non-prerelease) release of repo.
func (s *Service) latest(ctx context.Context, c *http.Client, repo string) (release, error) {
	data, err := s.get(ctx, c, s.apiBase+"/repos/"+repo+"/releases/latest", maxReleaseJSON, "application/vnd.github+json")
	if err != nil {
		return release{}, err
	}
	var r release
	if err := json.Unmarshal(data, &r); err != nil || r.Tag == "" {
		return release{}, fmt.Errorf("%w: unreadable release", ErrNoRelease)
	}
	return r, nil
}

// fetch downloads the package of the latest release of repo.
func (s *Service) fetch(ctx context.Context, repo string) (release, []byte, string, error) {
	c, err := s.client()
	if err != nil {
		return release{}, nil, "", err
	}
	defer c.CloseIdleConnections()
	s.httpsOnly(c)
	r, err := s.latest(ctx, c, repo)
	if err != nil {
		return release{}, nil, "", err
	}
	_, assetURL, size, err := r.asset()
	if err != nil {
		return release{}, nil, "", err
	}
	if u, err := url.Parse(assetURL); err != nil || !s.schemeOK(u.Scheme) {
		return release{}, nil, "", fmt.Errorf("%w: asset URL is not https", ErrNoRelease)
	}
	data, err := s.get(ctx, c, assetURL, widgets.MaxPackageBytes, "application/octet-stream")
	if err != nil {
		return release{}, nil, "", err
	}
	if size > 0 && int64(len(data)) != size {
		return release{}, nil, "", fmt.Errorf("%w: download has %d bytes, release says %d", ErrNoRelease, len(data), size)
	}
	sum := sha256.Sum256(data)
	return r, data, hex.EncodeToString(sum[:]), nil
}

// schemeOK allows https only (plain http in tests).
func (s *Service) schemeOK(scheme string) bool {
	return scheme == "https" || (s.allowHTTP && scheme == "http")
}

// httpsOnly makes the client refuse redirects to anything but https, so a
// redirect cannot downgrade the download of code.
func (s *Service) httpsOnly(c *http.Client) {
	next := c.CheckRedirect
	c.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if !s.schemeOK(req.URL.Scheme) {
			return errors.New("redirect to a non-https address")
		}
		if next != nil {
			return next(req, via)
		}
		return nil
	}
}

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
	c, err := s.client()
	var r release
	if err == nil {
		s.httpsOnly(c)
		r, err = s.latest(ctx, c, rec.Repo)
		c.CloseIdleConnections()
	}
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

// truncate cuts s to at most n bytes on a rune boundary.
func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + "…"
}
