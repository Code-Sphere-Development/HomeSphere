package market

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"smarthome/internal/audit"
	"smarthome/internal/plugins"
)

// stagedTTL is how long a tree staged by a dry run waits for its install.
const stagedTTL = 10 * time.Minute

// ManifestSummary is what an administrator confirms before a plugin is
// installed (spec §12): the index cannot describe pages and actions, the
// manifest in the artifact does. Other package types get an empty summary
// with the resolved version.
type ManifestSummary struct {
	Version    string          `json:"version"`
	Pages      []SummaryPage   `json:"pages"`
	Widgets    []SummaryWidget `json:"widgets"`
	Actions    []SummaryAction `json:"actions"`
	MQTTTopics []string        `json:"mqtt_topics"`
	Runtime    string          `json:"runtime"`
	Needs      []string        `json:"needs"`
}

// SummaryPage is a page a plugin contributes.
type SummaryPage struct {
	ID    string            `json:"id"`
	Title map[string]string `json:"title"`
}

// SummaryAction is a plugin action with the level a caller needs.
type SummaryAction struct {
	ID  string `json:"id"`
	Min string `json:"min"`
}

// SummaryWidget is a widget type a plugin contributes (p-<plugin>-<type>).
type SummaryWidget struct {
	Type  string            `json:"type"`
	Title map[string]string `json:"title"`
}

func summarize(version string, m *plugins.Manifest) ManifestSummary {
	s := ManifestSummary{Version: version, Pages: []SummaryPage{}, Widgets: []SummaryWidget{},
		Actions: []SummaryAction{}, MQTTTopics: []string{}, Needs: []string{}}
	if m == nil {
		return s
	}
	for _, p := range m.UI.Pages {
		s.Pages = append(s.Pages, SummaryPage{ID: p.ID, Title: p.Title})
	}
	for _, w := range m.UI.Widgets {
		s.Widgets = append(s.Widgets, SummaryWidget{Type: plugins.WidgetType(m.ID, w.Type), Title: w.Title})
	}
	for _, a := range m.UI.Actions {
		s.Actions = append(s.Actions, SummaryAction{ID: a.ID, Min: a.Min})
	}
	s.MQTTTopics = append(s.MQTTTopics, m.MQTTTopics...)
	s.Needs = append(s.Needs, m.Needs...)
	s.Runtime = m.Runtime
	return s
}

// stagedPlugin is a plugin version a dry run downloaded, verified and
// extracted into <StagingDir>/<id>.
type stagedPlugin struct {
	sourceID, id, version, sha256 string
	at                            time.Time
	timer                         *time.Timer
}

// discard removes the staged tree; nil is a no-op.
func (s *stagedPlugin) discard(stagingDir string) {
	if s == nil {
		return
	}
	if err := os.RemoveAll(filepath.Join(stagingDir, s.id)); err != nil {
		slog.Error("market: remove staged plugin", "plugin", s.id, "err", err)
	}
}

// Prepare is the dry run of an install (spec §12): it validates like
// Install and, for a plugin, downloads the artifact, checks its SHA-256,
// extracts it into staging and returns the manifest summary without
// activating anything. It holds the job slot while it runs (ErrBusy if a
// job runs). The staged tree is kept for stagedTTL: an Install of the same
// source, package and version whose artifact hash still matches uses it
// instead of downloading again; any other job drops it. actor is not
// recorded: nothing changes.
func (i *Installer) Prepare(ctx context.Context, _ audit.Actor, sourceID, typ, id, version string) (ManifestSummary, error) {
	if err := i.acquire(); err != nil {
		return ManifestSummary{}, err
	}
	defer i.release()
	i.takeStaged().discard(i.d.StagingDir)
	ctx, cancel := context.WithTimeout(ctx, jobTimeout)
	defer cancel()
	ctx, unbind := i.bound(ctx) // shutdown cancels the download
	defer unbind()
	t, _, err := i.installTarget(ctx, sourceID, typ, id, version)
	if err != nil {
		return ManifestSummary{}, err
	}
	if typ != TypePlugin {
		return summarize(t.ver.Version, nil), nil
	}
	art, ok := t.ver.ArtifactFor(platform)
	if !ok {
		return ManifestSummary{}, ErrIncompatible
	}
	path, sum, err := i.download(ctx, t.src, art)
	if err != nil {
		return ManifestSummary{}, err
	}
	defer os.Remove(path)
	if sum != art.SHA256 {
		return ManifestSummary{}, artifactErr(fmt.Errorf("market: Prüfsumme des Artefakts stimmt nicht (%s statt %s)", sum, art.SHA256))
	}
	staging := filepath.Join(i.d.StagingDir, id)
	m, err := func() (plugins.Manifest, error) {
		if err := i.extractPlugin(path, staging); err != nil {
			return plugins.Manifest{}, err
		}
		return checkStagedManifest(staging, id, t.ver.Version)
	}()
	if err != nil {
		if rerr := os.RemoveAll(staging); rerr != nil {
			slog.Error("market: empty staging", "plugin", id, "err", rerr)
		}
		return ManifestSummary{}, err
	}
	st := &stagedPlugin{sourceID: sourceID, id: id, version: t.ver.Version, sha256: sum, at: i.now()}
	i.mu.Lock()
	i.staged = st
	st.timer = time.AfterFunc(stagedTTL, func() { i.expireStaged(st) })
	i.mu.Unlock()
	return summarize(t.ver.Version, &m), nil
}

// takeStaged hands the staged tree to the caller, who holds the job slot
// (or has closed the installer), and forgets it.
func (i *Installer) takeStaged() *stagedPlugin {
	i.mu.Lock()
	defer i.mu.Unlock()
	st := i.staged
	i.staged = nil
	if st != nil && st.timer != nil {
		st.timer.Stop()
	}
	return st
}

// claimStaged reports whether the tree taken by runJob is version t of
// the same source, staged less than stagedTTL ago from an artifact with
// the hash the index lists now. It then belongs to the job (putPlugin
// removes it); otherwise runJob drops it.
func (i *Installer) claimStaged(t target) bool {
	st := i.held
	if st == nil || t.typ != TypePlugin || st.sourceID != t.src.ID || st.id != t.pkg.ID || st.version != t.ver.Version {
		return false
	}
	art, ok := t.ver.ArtifactFor(platform)
	if !ok || art.SHA256 != st.sha256 || i.now().Sub(st.at) > stagedTTL {
		return false
	}
	i.held = nil
	return true
}

// expireStaged removes st after stagedTTL unless a job took it. It takes
// the slot to remove the files; a busy slot's holder drops st itself, a
// closed installer removes it in Close.
func (i *Installer) expireStaged(st *stagedPlugin) {
	i.mu.Lock()
	if i.staged != st || i.busy || i.closed {
		i.mu.Unlock()
		return
	}
	i.staged = nil
	i.busy = true
	i.wg.Add(1)
	i.mu.Unlock()
	st.discard(i.d.StagingDir)
	i.release()
}
