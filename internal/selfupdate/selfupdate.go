// Package selfupdate is the core's side of updating HomeSphere from the web
// interface. The core runs in a container without access to the host and
// gets none; it exchanges only files with a systemd service on the host
// (deploy/homesphere):
//
//	<request dir>/request, check-request  written by the core (0600) with
//	                        fresh content each time (<data>/core/update/, the
//	                        core's own tree); the host only looks at the
//	                        files' metadata, never reads or changes them. The
//	                        core tidies them up itself (Tidy, run periodically by Run).
//	<request dir>/channel-beta  the update channel: the file exists (a
//	                        regular file) for beta and is absent for stable.
//	                        The host only checks that with find -P -type f;
//	                        it never reads it. The core neither follows nor
//	                        trusts a link there (SetChannel, Channel).
//	<status dir>/status.json  written by the host (root) into a directory the
//	                        container mounts read-only
//	                        (/run/homesphere-update, DefaultStatusDir); read
//	                        here with a size limit and validated field by
//	                        field. Missing: no agent.
package selfupdate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Limits and validation of status.json.
const (
	maxStatusBytes = 64 << 10
	maxCommits     = 30
	maxSubjectLen  = 120
	maxMessageLen  = 500
	maxCurrent     = 20
	// agentFresh: the agent counts as installed while the last check is
	// younger than this (the host checks every 6 hours; a removed agent
	// stops counting within about half a day).
	agentFresh = 13 * time.Hour
	// runningStale: a "running" state older than this is a crashed host
	// service (a running update takes minutes), not an update in progress.
	runningStale = 3 * time.Hour
)

// States of status.json.
const (
	StateIdle       = "idle"
	StateChecking   = "checking"
	StateRunning    = "running"
	StateDone       = "done"
	StateFailed     = "failed"
	StateRolledBack = "rolled_back"
)

var (
	states = map[string]bool{StateIdle: true, StateChecking: true, StateRunning: true, StateDone: true,
		StateFailed: true, StateRolledBack: true}
	// "build" is the step that fetches the image from the registry (shown as
	// "Image laden"; the id predates the images), "wait" waits for the GitHub
	// workflow that publishes it.
	steps = map[string]bool{"": true, "pull": true, "build": true, "wait": true, "plugins": true,
		"snapshot": true, "switch": true, "health": true}
	nameRe = regexp.MustCompile(`^[A-Za-z0-9._-]{1,100}$`)
	tagRe  = regexp.MustCompile(`^v\d{1,6}\.\d{1,6}\.\d{1,6}$`)
	// A version as the host writes it: 0.7.0, 0.7.0-beta+abc123.
	versionRe = regexp.MustCompile(`^[0-9A-Za-z.+-]{1,100}$`)
	shaRe     = regexp.MustCompile(`^[0-9a-f]{7,64}$`)
	dateRe    = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)
)

// Update channels.
const (
	ChannelStable = "stable"
	ChannelBeta   = "beta"

	channelMarker = "channel-beta"
	// ReleaseURLPrefix is where the release notes of a tag live.
	ReleaseURLPrefix = "https://github.com/Code-Sphere-Development/HomeSphere/releases/tag/"
)

// ValidChannel reports whether c is an update channel.
func ValidChannel(c string) bool { return c == ChannelStable || c == ChannelBeta }

// ErrInvalid: status.json is too large or not valid JSON of the expected
// shape.
var ErrInvalid = errors.New("selfupdate: status.json invalid")

// Commit is one commit the host would update to.
type Commit struct {
	Repo    string `json:"repo"`
	SHA     string `json:"sha"`
	Date    string `json:"date"`
	Subject string `json:"subject"`
}

// Release is the latest release (git tag vX.Y.Z) the host knows.
type Release struct {
	Tag  string `json:"tag"`
	Date string `json:"date"`
}

// Status is the validated content of status.json. The zero value (no
// file) has the state "".
type Status struct {
	State      string            `json:"state"`
	Step       string            `json:"step"`
	StartedAt  *time.Time        `json:"started_at"`
	FinishedAt *time.Time        `json:"finished_at"`
	CheckedAt  *time.Time        `json:"checked_at"`
	Message    string            `json:"message"`
	Current    map[string]string `json:"current"`
	Available  bool              `json:"available"`
	// Commits are the new commits, newest first (stable: up to the newest
	// release, beta: main; plugins always their main).
	Commits []Commit `json:"commits"`
	// Channel is the channel the host used for its last check ("" before
	// the first one); ChannelPinned: the host fixes it (environment or
	// update.conf), the marker has no effect.
	Channel       string `json:"channel"`
	ChannelPinned bool   `json:"channel_pinned"`
	// CurrentVersion is the version of the running core as the host built it.
	CurrentVersion string `json:"current_version"`
	// Target is the tag (stable) or commit (beta) an update would install; "" if none.
	Target string `json:"target"`
	// LatestRelease is the newest release tag, whether or not it is newer than
	// the running version; ReleaseURL its release notes.
	LatestRelease *Release `json:"latest_release"`
	ReleaseURL    string   `json:"release_url"`
	// NeedsAttention is a note of the host that an operator has to look at (a
	// release tag moved on GitHub, a release not installed); BlockedRelease is
	// the release tag that is newer but not on the running line (never installed).
	NeedsAttention string `json:"needs_attention"`
	BlockedRelease string `json:"blocked_release"`
}

// DefaultStatusDir is where the host's status directory is mounted into the
// container (read-only).
const DefaultStatusDir = "/run/homesphere-update"

// requestTTL: a request file nobody picked up is removed after this long.
// At least the time the host's update service waits for the lock
// (deploy/homesphere: 20 minutes), so a request is not tidied away while the
// service still waits to handle it.
const requestTTL = 25 * time.Minute

// tidyEvery is how often Run tidies the request files.
const tidyEvery = time.Minute

// Service reads the status and writes the requests.
type Service struct {
	statusDir, requestDir string
	now                   func() time.Time
}

// New returns a service reading status.json from statusDir and writing the
// requests to requestDir (paths.Layout.UpdateDir); a nil now means time.Now.
func New(statusDir, requestDir string, now func() time.Time) *Service {
	if now == nil {
		now = time.Now
	}
	return &Service{statusDir: statusDir, requestDir: requestDir, now: now}
}

// Ensure creates the request directory (0700) in the core's own tree.
func (s *Service) Ensure() error {
	if err := os.MkdirAll(s.requestDir, 0o700); err != nil {
		return fmt.Errorf("selfupdate: %w", err)
	}
	return nil
}

// Tidy removes the core's own request files the host has taken (the update
// is running) or that nobody picked up for requestTTL.
func (s *Service) Tidy(st Status) {
	for _, name := range []string{"request", "check-request"} {
		path := filepath.Join(s.requestDir, name)
		fi, err := os.Lstat(path)
		if err != nil || !fi.Mode().IsRegular() {
			continue
		}
		if st.Running() || s.now().Sub(fi.ModTime()) > requestTTL {
			_ = os.Remove(path)
		}
	}
}

// rawStatus is status.json as the host writes it (unknown fields are
// ignored).
type rawStatus struct {
	State      string            `json:"state"`
	Step       string            `json:"step"`
	StartedAt  string            `json:"started_at"`
	FinishedAt string            `json:"finished_at"`
	CheckedAt  string            `json:"checked_at"`
	Message    string            `json:"message"`
	Current    map[string]string `json:"current"`
	Available  bool              `json:"available"`
	Commits    []Commit          `json:"commits"`

	Channel        string   `json:"channel"`
	ChannelPinned  bool     `json:"channel_pinned"`
	CurrentVersion string   `json:"current_version"`
	Target         string   `json:"target"`
	LatestRelease  *Release `json:"latest_release"`
	ReleaseURL     string   `json:"release_url"`
	NeedsAttention string   `json:"needs_attention"`
	BlockedRelease string   `json:"blocked_release"`
}

// Status reads status.json. A missing file is no error: the zero Status.
// A file that is no regular file, too large or not valid is ErrInvalid.
func (s *Service) Status() (Status, error) {
	path := filepath.Join(s.statusDir, "status.json")
	fi, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return Status{}, nil
	}
	if err != nil {
		return Status{}, fmt.Errorf("selfupdate: %w", err)
	}
	if !fi.Mode().IsRegular() {
		return Status{}, fmt.Errorf("%w: not a regular file", ErrInvalid)
	}
	f, err := os.Open(path)
	if err != nil {
		return Status{}, fmt.Errorf("selfupdate: %w", err)
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxStatusBytes+1))
	if err != nil {
		return Status{}, fmt.Errorf("selfupdate: %w", err)
	}
	if len(data) > maxStatusBytes {
		return Status{}, fmt.Errorf("%w: larger than %d bytes", ErrInvalid, maxStatusBytes)
	}
	var raw rawStatus
	if err := json.Unmarshal(data, &raw); err != nil {
		return Status{}, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	return s.validate(raw)
}

func (s *Service) validate(raw rawStatus) (Status, error) {
	if !states[raw.State] {
		return Status{}, fmt.Errorf("%w: state %q", ErrInvalid, raw.State)
	}
	if !steps[raw.Step] {
		return Status{}, fmt.Errorf("%w: step %q", ErrInvalid, raw.Step)
	}
	st := Status{State: raw.State, Step: raw.Step, Available: raw.Available,
		StartedAt: parseTime(raw.StartedAt), FinishedAt: parseTime(raw.FinishedAt), CheckedAt: parseTime(raw.CheckedAt),
		Message: clean(raw.Message, maxMessageLen), Current: map[string]string{}, Commits: []Commit{}}
	if raw.Channel == "" || ValidChannel(raw.Channel) {
		st.Channel = raw.Channel
	}
	st.ChannelPinned = raw.ChannelPinned && st.Channel != ""
	if versionRe.MatchString(raw.CurrentVersion) {
		st.CurrentVersion = raw.CurrentVersion
	}
	st.NeedsAttention = clean(raw.NeedsAttention, maxMessageLen)
	if tagRe.MatchString(raw.BlockedRelease) {
		st.BlockedRelease = raw.BlockedRelease
	}
	if tagRe.MatchString(raw.Target) || shaRe.MatchString(raw.Target) {
		st.Target = raw.Target
	}
	if r := raw.LatestRelease; r != nil && tagRe.MatchString(r.Tag) {
		if !dateRe.MatchString(r.Date) {
			r = &Release{Tag: r.Tag}
		}
		st.LatestRelease = r
		// The link is rebuilt from the tag; whatever else the file says is dropped.
		if raw.ReleaseURL == ReleaseURLPrefix+r.Tag {
			st.ReleaseURL = raw.ReleaseURL
		}
	}
	for name, sha := range raw.Current {
		if len(st.Current) >= maxCurrent {
			break
		}
		if nameRe.MatchString(name) && shaRe.MatchString(sha) {
			st.Current[name] = sha
		}
	}
	for _, c := range raw.Commits {
		if len(st.Commits) >= maxCommits {
			break
		}
		if !nameRe.MatchString(c.Repo) || !shaRe.MatchString(c.SHA) {
			continue
		}
		if !dateRe.MatchString(c.Date) {
			c.Date = ""
		}
		c.Subject = clean(c.Subject, maxSubjectLen)
		st.Commits = append(st.Commits, c)
	}
	// A crashed host service must not block updates for good; "running"
	// without a usable start time cannot be told from one.
	if st.State == StateRunning && (st.StartedAt == nil || s.now().Sub(*st.StartedAt) > runningStale) {
		st.State, st.Step, st.Message = StateFailed, "", ""
	}
	return st, nil
}

// parseTime reads an RFC 3339 time; anything else is nil.
func parseTime(v string) *time.Time {
	if v == "" {
		return nil
	}
	t, err := time.Parse(time.RFC3339, v)
	if err != nil {
		return nil
	}
	return &t
}

// clean drops control characters and invalid UTF-8 and cuts s to max runes.
func clean(s string, max int) string {
	s = strings.ToValidUTF8(s, "")
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
	if utf8.RuneCountInString(s) > max {
		s = string([]rune(s)[:max])
	}
	return s
}

// Agent reports whether the host service is installed: status.json exists
// and its last check is younger than seven days (and not in the future).
func (s *Service) Agent(st Status) bool {
	if st.CheckedAt == nil {
		return false
	}
	age := s.now().Sub(*st.CheckedAt)
	return age < agentFresh && age > -time.Hour
}

// Running reports whether an update is in progress.
func (st Status) Running() bool { return st.State == StateRunning }

// Channel reports the channel the core asks for: beta if channel-beta is a
// regular file (a link or directory does not count, like for the host),
// else stable.
func (s *Service) Channel() string {
	fi, err := os.Lstat(filepath.Join(s.requestDir, channelMarker))
	if err == nil && fi.Mode().IsRegular() {
		return ChannelBeta
	}
	return ChannelStable
}

// SetChannel writes (beta) or removes (stable) the marker. Nothing is
// followed: the marker is replaced by renaming a new file over it (a link
// there is replaced, its target untouched) and removed with os.Remove (which
// removes a link itself).
func (s *Service) SetChannel(channel, by string) error {
	if !ValidChannel(channel) {
		return fmt.Errorf("selfupdate: unknown channel %q", channel)
	}
	path := filepath.Join(s.requestDir, channelMarker)
	if channel == ChannelStable {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("selfupdate: %w", err)
		}
		return nil
	}
	if fi, err := os.Lstat(path); err == nil && !fi.Mode().IsRegular() {
		// A link or directory in the way: remove it (a non-empty directory fails).
		if err := os.Remove(path); err != nil {
			return fmt.Errorf("selfupdate: %w", err)
		}
	}
	return s.write(channelMarker, by)
}

// request is the informational content of the request files.
type request struct {
	RequestedAt time.Time `json:"requested_at"`
	RequestedBy string    `json:"requested_by"`
}

// RequestUpdate asks the host to update HomeSphere (file request).
func (s *Service) RequestUpdate(by string) error { return s.write("request", by) }

// RequestCheck asks the host to look for new commits (file check-request).
func (s *Service) RequestCheck(by string) error { return s.write("check-request", by) }

// write creates the file atomically (temporary file, rename, 0600): the
// host's path unit must not see a half-written file.
func (s *Service) write(name, by string) error {
	if err := s.Ensure(); err != nil {
		return err
	}
	data, err := json.Marshal(request{RequestedAt: s.now().UTC(), RequestedBy: clean(by, 100)})
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(s.requestDir, "."+name+"-*.tmp")
	if err != nil {
		return fmt.Errorf("selfupdate: %w", err)
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return fmt.Errorf("selfupdate: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return fmt.Errorf("selfupdate: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("selfupdate: %w", err)
	}
	if err := os.Rename(tmp.Name(), filepath.Join(s.requestDir, name)); err != nil {
		return fmt.Errorf("selfupdate: %w", err)
	}
	return nil
}

// Run tidies the request files every minute until ctx ends.
func (s *Service) Run(ctx context.Context) {
	t := time.NewTicker(tidyEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if st, err := s.Status(); err == nil {
				s.Tidy(st)
			}
		}
	}
}
