package market

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	neturl "net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"smarthome/internal/audit"
	"smarthome/internal/dashboards"
	"smarthome/internal/pluginpkg"
	"smarthome/internal/plugins"
	"smarthome/internal/store"
	semver "smarthome/internal/version"
	"smarthome/internal/widgets"
)

// Errors returned by the Installer.
var (
	ErrBusy         = errors.New("market: Es läuft schon eine Installation")
	ErrIDTaken      = errors.New("market: ID ist von der Plattform belegt")
	ErrNotInstalled = errors.New("market: Paket ist nicht installiert")
	ErrWrongSource  = errors.New("market: Paket ist aus einer anderen Quelle installiert")
	ErrIncompatible = errors.New("market: Version passt nicht zu dieser Plattform")
	ErrNoPrevious   = errors.New("market: keine vorige Version vorhanden")
	// ErrInstalled: the package is installed already (Update instead).
	ErrInstalled = errors.New("market: Paket ist schon installiert")
	// ErrUpToDate: Update without version found nothing newer.
	ErrUpToDate = errors.New("market: Paket ist aktuell")
	// ErrClosed: the installer was closed (shutdown).
	ErrClosed = errors.New("market: Installation wird beendet")
	// ErrArtifact: the artifact is unusable (size, hash, archive or
	// manifest); the error's text says why.
	ErrArtifact = errors.New("market: Artefakt unbrauchbar")
	// ErrUnreachable: the artifact could not be downloaded (network or
	// HTTP error of the source's server).
	ErrUnreachable = errors.New("market: Quelle nicht erreichbar")
	// ErrTopicConflict: the plugin's mqtt_topics overlap those of another
	// plugin; the error's text names the topics and the plugin.
	ErrTopicConflict = errors.New("market: MQTT-Themen überschneiden sich mit einem anderen Plugin")
	// ErrApp: the app supervisor refused or failed a job; the error's text
	// is the supervisor's reason, meant for administrators.
	ErrApp = errors.New("market: App-Supervisor meldet einen Fehler")
)

// internalErrorText is what a job or a market_installed row shows for an
// unclassified error (database, file system, launcher): its details can
// name internal paths and go to the log only.
const internalErrorText = "market: interner Fehler (Details im Protokoll)"

// publicError is the text of a failure for the job and the
// market_installed row: the reason of a classified error, the fixed
// internalErrorText otherwise.
func publicError(err error) string {
	for _, kind := range []error{ErrArtifact, ErrUnreachable, ErrTopicConflict, ErrApp, ErrIncompatible,
		ErrNoPrevious, ErrNotFound, ErrInvalid, ErrTypeNotSupported, ErrClosed} {
		if errors.Is(err, kind) {
			return err.Error()
		}
	}
	for _, kind := range []error{context.DeadlineExceeded, context.Canceled} {
		if errors.Is(err, kind) {
			return kind.Error() // without the wrapping text
		}
	}
	return internalErrorText
}

// kindError classifies err as kind (ErrArtifact, ErrUnreachable) and keeps
// its text.
type kindError struct{ kind, err error }

func (e kindError) Error() string   { return e.err.Error() }
func (e kindError) Unwrap() []error { return []error{e.kind, e.err} }

func artifactErr(err error) error    { return kindError{ErrArtifact, err} }
func unreachableErr(err error) error { return kindError{ErrUnreachable, err} }

// States of a market_installed row.
const (
	StateInstalling = "installing"
	StateInstalled  = "installed"
	StateFailed     = "failed"
	StateRemoving   = "removing"
)

// Errors of a failed market_installed row (Error) for the UI.
const (
	// ErrorVersionGone: the source no longer offers the installed version
	// (Restore).
	ErrorVersionGone = "version_gone"
	// ErrorSourceDisabled: the package's source is disabled (Restore).
	ErrorSourceDisabled = "source_disabled"
	// ErrorArtifactChanged: the source offers other bytes for the installed
	// version than were installed (Restore refuses them).
	ErrorArtifactChanged = "artifact_changed"
	// ErrorRemoveIncomplete: a removal failed after the files were gone;
	// Restore leaves the package alone, Remove can be retried.
	ErrorRemoveIncomplete = "remove_incomplete"
	// ErrorInterrupted: an install or removal was interrupted (crash, power
	// loss); found by Restore at the next start. Install or Remove can be
	// retried.
	ErrorInterrupted = "interrupted"
	// ErrorIDTaken: the ID of an installed market plugin now belongs to a
	// bundled or hand-placed plugin, which wins (Restore).
	ErrorIDTaken = "id_taken"
)

// Audit actions (Global Constraints).
const (
	ActionInstall   = "market.install"
	ActionUpdate    = "market.update"
	ActionRollback  = "market.rollback"
	ActionRemove    = "market.remove"
	ActionReinstall = "market.reinstall"
)

// crashWindow and crashLimit: a plugin failing that often within the
// window after an update is reported, with rollback offered (spec §6.3).
const (
	crashWindow = 2 * time.Minute
	crashLimit  = 3
)

// PluginHost is what the installer needs of the plugin host
// (*plugins.Host). Installer operations run only between Stopped and
// Rescan.
type PluginHost interface {
	Rescan(ctx context.Context, id string) error
	Stopped(ctx context.Context, id string) error
	Origin(id string) (plugins.Origin, bool)
	HasBundled(id string) bool
	RecentCrashes(id string, window time.Duration) int
	// TopicConflict reports an overlap of a market plugin's mqtt_topics
	// with another plugin's (the market plugin would not run).
	TopicConflict(m plugins.Manifest) error
}

// TemplateStore keeps installed dashboard templates (Task 8). Taken
// reports a built-in template's ID.
type TemplateStore interface {
	Put(id string, data []byte) error
	Remove(id string) error
	Has(id string) bool
	Taken(id string) bool
}

// AppInstaller installs market apps through the supervisor (Task 9).
// Taken reports an app ID of the embedded catalog.
type AppInstaller interface {
	Install(ctx context.Context, id, sourceID, version string) error
	Update(ctx context.Context, id, version string) error
	Remove(ctx context.Context, id string) error
	Installed(ctx context.Context, id string) (bool, error)
	Taken(id string) bool
}

// InstallerDeps are the collaborators of an Installer. Plugins, PluginOps,
// Widgets, Templates and Apps may be nil: their type is then refused.
type InstallerDeps struct {
	DB        *store.DB
	Sources   *Sources
	Plugins   PluginHost
	PluginOps plugins.PluginInstaller
	Widgets   *widgets.Store
	// BuiltinWidget reports a built-in widget type; market widget IDs must
	// not be one.
	BuiltinWidget func(typ string) bool
	Templates     TemplateStore
	Apps          AppInstaller
	// StagingDir is <data>/core/market/staging (plugins are extracted to
	// <StagingDir>/<id>), DownloadDir holds artifacts while they are installed.
	StagingDir, DownloadDir string
	Audit                   *audit.Log // nil: no audit entries
	Notify                  func()     // after every market change; may be nil
}

// Installer installs, updates, rolls back and removes market packages,
// one job at a time (spec §6, §7.1, §13).
type Installer struct {
	d   InstallerDeps
	now func() time.Time

	// life ends with Close: jobs, dry runs and Restore derive their
	// contexts from it, so shutdown cancels a running download.
	life context.Context
	stop context.CancelFunc
	// closeWait bounds how long Close waits for the cancelled holder of
	// the slot; restoreTimeout bounds one reinstall of Restore.
	closeWait, restoreTimeout time.Duration

	mu     sync.Mutex
	busy   bool
	closed bool
	jobs   map[string]*Job
	wg     sync.WaitGroup // counts the held slot (acquire)
	// staged is the plugin tree a dry run (Prepare) left in staging; the
	// next job takes it (prepare.go).
	staged *stagedPlugin
	// held is the staged tree taken by the current slot holder between
	// acquire and the start of its job; only the holder touches it.
	held *stagedPlugin

	afterAcquire func() // test hook: runs between acquire and prepare
}

// NewInstaller creates an installer.
func NewInstaller(deps InstallerDeps) *Installer {
	life, stop := context.WithCancel(context.Background())
	return &Installer{d: deps, now: time.Now, jobs: map[string]*Job{}, life: life, stop: stop,
		closeWait: defaultCloseWait, restoreTimeout: defaultRestoreTimeout}
}

// Defaults of Installer.closeWait and restoreTimeout.
const (
	defaultCloseWait      = 15 * time.Second
	defaultRestoreTimeout = 5 * time.Minute
)

// bound returns ctx, additionally cancelled when the installer closes.
func (i *Installer) bound(ctx context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(ctx)
	stopAfter := context.AfterFunc(i.life, cancel)
	return ctx, func() { stopAfter(); cancel() }
}

// target is a resolved version of a package of a source.
type target struct {
	src Source
	typ string
	pkg Package
	ver Version
	// staged: a dry run left this version's verified plugin tree in
	// staging; it is installed without downloading again.
	staged bool
}

func (i *Installer) supports(typ string) bool {
	switch typ {
	case TypePlugin:
		return i.d.Plugins != nil && i.d.PluginOps != nil
	case TypeWidget:
		return i.d.Widgets != nil
	case TypeApp:
		return i.d.Apps != nil
	}
	return false // TypeTemplate: dashboards never come from outside
}

func (i *Installer) checkType(typ string) error {
	if typ == TypeTemplate {
		// Integrations and the marketplace bring widgets, not dashboards.
		// The template code below stays dormant for a later export.
		return fmt.Errorf("%w: Pakettyp %q", ErrTypeNotSupported, typ)
	}
	if !i.supports(typ) {
		return fmt.Errorf("%w: Pakettyp %q wird nicht unterstützt", ErrInvalid, typ)
	}
	return nil
}

// enabledSource returns a source that may deliver packages.
func (i *Installer) enabledSource(ctx context.Context, id string) (Source, error) {
	src, err := i.d.Sources.Get(ctx, id)
	if err != nil {
		return Source{}, err
	}
	if !src.Enabled {
		return Source{}, fmt.Errorf("%w: Quelle ist deaktiviert", ErrInvalid)
	}
	return src, nil
}

// findPackage returns package typ/id of the source's stored index.
func (i *Installer) findPackage(ctx context.Context, src Source, typ, id string) (Package, error) {
	idx, _, _, err := i.d.Sources.Index(ctx, src.ID)
	if err != nil {
		return Package{}, err
	}
	for _, p := range idx.Packages {
		if p.Type == typ && p.ID == id {
			return p, nil
		}
	}
	return Package{}, ErrNotFound
}

// resolve picks the version to install: version, or for "" the newest
// compatible one (pre-releases if the source shows them).
func (i *Installer) resolve(ctx context.Context, src Source, typ, id, version string) (target, error) {
	p, err := i.findPackage(ctx, src, typ, id)
	if err != nil {
		return target{}, err
	}
	if version == "" {
		v, ok := latestCompatible(p, src.Prerelease)
		if !ok {
			return target{}, ErrIncompatible
		}
		return target{src: src, typ: typ, pkg: p, ver: v}, nil
	}
	for _, v := range p.Versions {
		if v.Version != version {
			continue
		}
		if ok, _ := compatible(typ, v); !ok {
			return target{}, ErrIncompatible
		}
		return target{src: src, typ: typ, pkg: p, ver: v}, nil
	}
	return target{}, ErrNotFound
}

// taken reports an ID the platform or a hand-uploaded widget holds
// (spec §4.5); asked only for packages without a market_installed row.
func (i *Installer) taken(typ, id string) bool {
	switch typ {
	case TypePlugin:
		return i.shadowed(id) // a bundled or hand-placed plugin would shadow it
	case TypeWidget:
		if i.d.BuiltinWidget != nil && i.d.BuiltinWidget(id) {
			return true
		}
		_, uploaded := i.d.Widgets.Lookup(widgets.TypePrefix + id)
		return uploaded
	case TypeTemplate:
		return i.d.Templates.Taken(id)
	case TypeApp:
		return i.d.Apps.Taken(id)
	}
	return true
}

// present reports whether the files (or the container) of an installed
// package exist.
func (i *Installer) present(ctx context.Context, typ, id string) (bool, error) {
	switch typ {
	case TypePlugin:
		o, ok := i.d.Plugins.Origin(id)
		return ok && o == plugins.OriginMarket, nil
	case TypeWidget:
		_, ok := i.d.Widgets.Lookup(widgets.TypePrefix + id)
		return ok, nil
	case TypeTemplate:
		return i.d.Templates.Has(id), nil
	case TypeApp:
		return i.d.Apps.Installed(ctx, id)
	}
	return false, nil
}

// runJob takes the job slot, runs prepare synchronously (validation; its
// error is returned and nothing runs) and then the job it returns. A tree
// staged by a dry run is dropped unless prepare claimed it.
func (i *Installer) runJob(typ, id, firstStep string, prepare func() (jobFunc, error)) (string, error) {
	if err := i.acquire(); err != nil {
		return "", err
	}
	if i.afterAcquire != nil {
		i.afterAcquire()
	}
	i.held = i.takeStaged()
	fn, err := prepare()
	i.held.discard(i.d.StagingDir)
	i.held = nil
	if err != nil {
		i.release()
		return "", err
	}
	return i.start(typ, id, firstStep, fn), nil
}

// Install installs version of package typ/id from a source ("" = newest
// compatible) as a job and returns its ID. A first install of a plugin
// leaves it disabled.
func (i *Installer) Install(ctx context.Context, actor audit.Actor, sourceID, typ, id, version string) (string, error) {
	return i.runJob(typ, id, StepDownload, func() (jobFunc, error) {
		t, prior, err := i.installTarget(ctx, sourceID, typ, id, version)
		if err != nil {
			return nil, err
		}
		t.staged = i.claimStaged(t)
		return func(ctx context.Context, step func(string)) error {
			return i.deploy(ctx, step, actor, ActionInstall, t, prior)
		}, nil
	})
}

// installTarget validates an install (also of a dry run) and resolves its
// version. prior is the row of a failed install or restore from the same
// source, nil for a first install.
func (i *Installer) installTarget(ctx context.Context, sourceID, typ, id, version string) (target, *Installed, error) {
	if err := i.checkType(typ); err != nil {
		return target{}, nil, err
	}
	if err := i.checkNotGitHub(ctx, typ, id); err != nil {
		return target{}, nil, err
	}
	prior, err := i.d.Sources.GetInstalled(ctx, typ, id)
	switch {
	case errors.Is(err, ErrNotFound):
	case err != nil:
		return target{}, nil, err
	case prior.SourceID != sourceID:
		return target{}, nil, ErrWrongSource
	case prior.State == StateInstalled:
		return target{}, nil, ErrInstalled
	}
	var priorPtr *Installed
	if err == nil {
		priorPtr = &prior // a failed install or restore of this source: try again
	}
	src, err := i.enabledSource(ctx, sourceID)
	if err != nil {
		return target{}, nil, err
	}
	t, err := i.resolve(ctx, src, typ, id, version)
	if err != nil {
		return target{}, nil, err
	}
	if priorPtr == nil && i.taken(typ, id) {
		return target{}, nil, ErrIDTaken
	}
	return t, priorPtr, nil
}

// Update installs version ("" = newest compatible) of an installed
// package, only from the source it was installed from.
func (i *Installer) Update(ctx context.Context, actor audit.Actor, typ, id, version string) (string, error) {
	return i.runJob(typ, id, StepDownload, func() (jobFunc, error) {
		if err := i.checkType(typ); err != nil {
			return nil, err
		}
		if err := i.checkNotGitHub(ctx, typ, id); err != nil {
			return nil, err
		}
		prior, err := i.installed(ctx, typ, id)
		if err != nil {
			return nil, err
		}
		src, err := i.enabledSource(ctx, prior.SourceID)
		if err != nil {
			return nil, err
		}
		t, err := i.resolve(ctx, src, typ, id, version)
		if err != nil {
			return nil, err
		}
		// Without a version Update never goes back: the newest compatible
		// version may be older than the installed one (dropped by the
		// source, a pre-release, no longer compatible). An explicit older
		// version is the admin's choice.
		if version == "" && prior.State == StateInstalled {
			if c, err := semver.Compare(prior.Version, t.ver.Version); err != nil || c >= 0 {
				return nil, ErrUpToDate
			}
		}
		return func(ctx context.Context, step func(string)) error {
			return i.deploy(ctx, step, actor, ActionUpdate, t, &prior)
		}, nil
	})
}

// installed returns the market_installed row (ErrNotInstalled if none).
func (i *Installer) installed(ctx context.Context, typ, id string) (Installed, error) {
	in, err := i.d.Sources.GetInstalled(ctx, typ, id)
	if errors.Is(err, ErrNotFound) {
		return Installed{}, ErrNotInstalled
	}
	return in, err
}

// deploy puts version t in place and records it. prior is the existing
// row (nil for a first install, which is removed again on failure).
func (i *Installer) deploy(ctx context.Context, step func(string), actor audit.Actor, action string, t target, prior *Installed) error {
	id := t.pkg.ID
	had := false
	if prior != nil {
		var err error
		if had, err = i.present(ctx, t.typ, id); err != nil {
			return err
		}
	} else if err := i.saveInstalled(ctx, Installed{Type: t.typ, PackageID: id, SourceID: t.src.ID,
		Version: t.ver.Version, State: StateInstalling}); err != nil {
		return err
	}
	sum, err := i.put(ctx, step, t, prior == nil)
	if err != nil {
		if prior == nil {
			i.logDB(i.deleteInstalled(context.WithoutCancel(ctx), t.typ, id))
		} else {
			i.logDB(i.setInstalledState(context.WithoutCancel(ctx), t.typ, id, prior.State, publicError(err)))
		}
		return err
	}
	in := Installed{Type: t.typ, PackageID: id, SourceID: t.src.ID, Version: t.ver.Version, SHA256: sum, State: StateInstalled}
	if had && t.typ != TypeTemplate { // a template keeps no previous file to roll back to
		in.PreviousVersion, in.PreviousSHA256 = prior.Version, prior.SHA256
	}
	if err := i.saveInstalled(context.WithoutCancel(ctx), in); err != nil {
		return err
	}
	i.audit(ctx, actor, action, t.typ, id, map[string]any{"source": t.src.ID, "version": t.ver.Version})
	return nil
}

// put downloads, verifies and activates version t and returns the
// artifact's SHA-256 (apps have none). fresh: no version of the package
// was installed before.
func (i *Installer) put(ctx context.Context, step func(string), t target, fresh bool) (string, error) {
	id := t.pkg.ID
	if t.typ == TypeApp {
		step(StepActivate)
		ok, err := i.d.Apps.Installed(ctx, id)
		if err != nil {
			return "", err
		}
		if ok {
			return "", i.d.Apps.Update(ctx, id, t.ver.Version)
		}
		return "", i.d.Apps.Install(ctx, id, t.src.ID, t.ver.Version)
	}
	art, ok := t.ver.ArtifactFor(platform)
	if !ok {
		return "", ErrIncompatible
	}
	if t.staged { // downloaded, verified and extracted by the dry run
		return art.SHA256, i.putPlugin(ctx, step, "", id, t.ver.Version, fresh)
	}
	step(StepDownload)
	path, sum, err := i.download(ctx, t.src, art)
	if err != nil {
		return "", err
	}
	defer os.Remove(path)
	step(StepVerify)
	if sum != art.SHA256 {
		return "", artifactErr(fmt.Errorf("market: Prüfsumme des Artefakts stimmt nicht (%s statt %s)", sum, art.SHA256))
	}
	switch t.typ {
	case TypePlugin:
		return sum, i.putPlugin(ctx, step, path, id, t.ver.Version, fresh)
	case TypeWidget:
		step(StepActivate)
		data, err := os.ReadFile(path)
		if err != nil {
			return "", err
		}
		_, err = i.d.Widgets.InstallBytes(data, id, t.ver.Version)
		if errors.Is(err, widgets.ErrInvalidPackage) || errors.Is(err, widgets.ErrTooLarge) {
			err = artifactErr(err)
		}
		return sum, err
	case TypeTemplate:
		step(StepActivate)
		data, err := os.ReadFile(path)
		if err != nil {
			return "", err
		}
		tpl, err := dashboards.ParseTemplate(data, declaredWidget(t.pkg), dashboards.IsCapabilityType)
		if err != nil {
			return "", artifactErr(fmt.Errorf("market: Vorlage: %w", err))
		}
		if tpl.ID != id {
			return "", artifactErr(fmt.Errorf("market: Vorlage ist %q, erwartet %q", tpl.ID, id))
		}
		return sum, i.d.Templates.Put(id, data)
	}
	return "", fmt.Errorf("%w: Pakettyp %q", ErrInvalid, t.typ)
}

// declaredWidget reports the widget types a template of package p may use
// (spec §7.2): built-in ones and those of the widget packages (x-<id>) and
// plugins (p-<plugin>-<type>) p declares in requires.
func declaredWidget(p Package) func(string) bool {
	return func(typ string) bool {
		if _, ok := dashboards.BuiltinCatalog().Lookup(typ); ok {
			return true
		}
		for _, r := range p.Requires {
			switch {
			case r.Type == TypeWidget && typ == widgets.TypePrefix+r.ID:
				return true
			case r.Type == TypePlugin && strings.HasPrefix(typ, plugins.WidgetType(r.ID, "")):
				return true
			}
		}
		return false
	}
}

// download fetches an artifact into DownloadDir through the source's
// content client (no LAN targets for public sources). It returns the file
// and its SHA-256; the size must be the index's.
func (i *Installer) download(ctx context.Context, src Source, a Artifact) (path, sum string, err error) {
	client, err := i.d.Sources.ContentClient(src)
	if err != nil {
		return "", "", err
	}
	defer client.CloseIdleConnections()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.URL, nil)
	if err != nil {
		return "", "", err
	}
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return "", "", ctx.Err()
		}
		var ue *neturl.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return "", "", unreachableErr(fmt.Errorf("market: %s: %w", redactURL(a.URL), err))
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", "", unreachableErr(fmt.Errorf("market: %s: HTTP %d", redactURL(a.URL), resp.StatusCode))
	}
	if resp.ContentLength > a.Size {
		return "", "", artifactErr(fmt.Errorf("market: Artefakt größer als %d Byte", a.Size))
	}
	if err := os.MkdirAll(i.d.DownloadDir, 0o700); err != nil {
		return "", "", err
	}
	f, err := os.CreateTemp(i.d.DownloadDir, "artifact-*")
	if err != nil {
		return "", "", err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(resp.Body, a.Size+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil && n != a.Size {
		err = artifactErr(fmt.Errorf("market: Artefakt hat %d Byte statt %d", n, a.Size))
	}
	if err != nil {
		_ = os.Remove(f.Name())
		return "", "", err
	}
	return f.Name(), hex.EncodeToString(h.Sum(nil)), nil
}

// putPlugin extracts the artifact into the emptied staging directory
// (artifact "": a dry run extracted it already), checks the manifest and
// has PluginOps install it while the plugin is stopped. Rescan restarts it
// if it is enabled; a first install is recorded disabled before.
func (i *Installer) putPlugin(ctx context.Context, step func(string), artifact, id, version string, fresh bool) error {
	staging := filepath.Join(i.d.StagingDir, id)
	defer func() {
		if err := os.RemoveAll(staging); err != nil {
			slog.Error("market: empty staging", "plugin", id, "err", err)
		}
	}()
	if artifact != "" {
		step(StepExtract)
		if err := i.extractPlugin(artifact, staging); err != nil {
			return err
		}
	}
	if _, err := i.checkStaged(staging, id, version); err != nil {
		return err
	}

	step(StepActivate)
	if fresh {
		if err := plugins.StoreDisabled(ctx, i.d.DB, id, i.now()); err != nil {
			return err
		}
	}
	return i.withPluginStopped(ctx, id, func(ctx context.Context) error { return i.d.PluginOps.Install(ctx, id) })
}

// extractPlugin unpacks a plugin artifact into the emptied staging
// directory.
func (i *Installer) extractPlugin(artifact, staging string) error {
	if err := os.MkdirAll(i.d.StagingDir, 0o700); err != nil {
		return err
	}
	if err := os.RemoveAll(staging); err != nil {
		return err
	}
	if err := os.Mkdir(staging, 0o700); err != nil {
		return err
	}
	f, err := os.Open(artifact)
	if err != nil {
		return err
	}
	err = pluginpkg.ExtractTarGz(f, staging, pluginpkg.PluginLimits)
	f.Close()
	if err != nil {
		return artifactErr(fmt.Errorf("market: Paket entpacken: %w", err))
	}
	return nil
}

// loadStagedManifest loads the staged manifest and checks that the plugin
// is neither builtin nor using devices.
func loadStagedManifest(staging string) (plugins.Manifest, error) {
	m, err := plugins.LoadManifest(staging)
	if err != nil {
		return plugins.Manifest{}, artifactErr(fmt.Errorf("market: Manifest ungültig: %s", manifestReason(err, staging)))
	}
	if m.Builtin || len(m.Devices) > 0 {
		return plugins.Manifest{}, artifactErr(errors.New("market: Marktplatz-Plugins dürfen nicht builtin sein und keine Geräte nutzen"))
	}
	return m, nil
}

// checkStagedManifest loads the staged manifest and checks that it is the
// index's id and version and neither builtin nor using devices.
func checkStagedManifest(staging, id, version string) (plugins.Manifest, error) {
	m, err := loadStagedManifest(staging)
	if err != nil {
		return plugins.Manifest{}, err
	}
	if m.ID != id || m.Version != version {
		return plugins.Manifest{}, artifactErr(fmt.Errorf("market: Manifest ist %s %s, erwartet %s %s", m.ID, m.Version, id, version))
	}
	return m, nil
}

// manifestReason is the text of a manifest error without the staging
// directory: the reason reaches the administrator (422, job, row), the
// core's paths must not.
func manifestReason(err error, staging string) string {
	msg := err.Error()
	dirs := []string{staging}
	if abs, aerr := filepath.Abs(staging); aerr == nil {
		dirs = append([]string{abs}, dirs...)
	}
	for _, d := range dirs {
		msg = strings.ReplaceAll(msg, d+string(filepath.Separator), "")
		msg = strings.ReplaceAll(msg, d, "")
	}
	msg = strings.TrimPrefix(msg, plugins.ErrInvalidManifest.Error()+": ")
	return strings.TrimPrefix(msg, ": ")
}

// checkStaged is checkStagedManifest plus the topic check: a plugin whose
// mqtt_topics overlap another plugin's is refused (ErrTopicConflict), as
// the host would not start it.
func (i *Installer) checkStaged(staging, id, version string) (plugins.Manifest, error) {
	m, err := checkStagedManifest(staging, id, version)
	if err != nil {
		return plugins.Manifest{}, err
	}
	if err := i.d.Plugins.TopicConflict(m); err != nil {
		return plugins.Manifest{}, kindError{ErrTopicConflict, fmt.Errorf("market: %w", err)}
	}
	return m, nil
}

// withPluginStopped runs op while plugin id is stopped, then rescans it
// (which starts it again if it is enabled), also after a failed op so the
// version still in place runs. Once the plugin is stopped, op runs to its
// end even if ctx is cancelled (shutdown): the files and the recorded
// state must not drift apart; the launcher bounds each operation itself.
func (i *Installer) withPluginStopped(ctx context.Context, id string, op func(ctx context.Context) error) error {
	if err := i.d.Plugins.Stopped(ctx, id); err != nil {
		return fmt.Errorf("market: Plugin %s anhalten: %w", id, err)
	}
	opErr := op(context.WithoutCancel(ctx))
	if err := i.d.Plugins.Rescan(context.WithoutCancel(ctx), id); err != nil {
		// The files are in place; the next start picks them up.
		slog.Error("market: rescan plugin", "plugin", id, "err", err)
	}
	return opErr
}

// Rollback returns an installed package to its previous version as a job;
// version and previous version swap.
func (i *Installer) Rollback(ctx context.Context, actor audit.Actor, typ, id string) (string, error) {
	return i.runJob(typ, id, StepActivate, func() (jobFunc, error) {
		if err := i.checkType(typ); err != nil {
			return nil, err
		}
		if err := i.checkNotGitHub(ctx, typ, id); err != nil {
			return nil, err
		}
		prior, err := i.installed(ctx, typ, id)
		if err != nil {
			return nil, err
		}
		if prior.PreviousVersion == "" || typ == TypeTemplate { // templates keep no previous file
			return nil, ErrNoPrevious
		}
		return func(ctx context.Context, step func(string)) error {
			step(StepActivate)
			var err error
			switch typ {
			case TypePlugin:
				err = i.withPluginStopped(ctx, id, func(ctx context.Context) error { return i.d.PluginOps.Rollback(ctx, id) })
			case TypeWidget:
				if _, err = i.d.Widgets.Rollback(id); errors.Is(err, widgets.ErrNoPrevious) {
					err = ErrNoPrevious
				}
			case TypeApp:
				err = i.d.Apps.Update(ctx, id, prior.PreviousVersion)
			}
			if err != nil {
				i.logDB(i.setInstalledState(context.WithoutCancel(ctx), typ, id, prior.State, publicError(err)))
				return err
			}
			in := prior
			in.Version, in.PreviousVersion, in.State = prior.PreviousVersion, prior.Version, StateInstalled
			// The hash recorded when the previous version was installed pins
			// it for Restore, even if the source has dropped that version
			// since; rows from before it was recorded fall back to the index.
			in.SHA256, in.PreviousSHA256 = prior.PreviousSHA256, prior.SHA256
			if in.SHA256 == "" && typ != TypeApp {
				in.SHA256 = i.artifactSum(ctx, prior.SourceID, typ, id, in.Version)
			}
			if err := i.saveInstalled(context.WithoutCancel(ctx), in); err != nil {
				return err
			}
			i.audit(ctx, actor, ActionRollback, typ, id, map[string]any{"source": in.SourceID, "version": in.Version})
			return nil
		}, nil
	})
}

// artifactSum is the SHA-256 of this platform's artifact of a version
// in the source's index, "" if it is unknown.
func (i *Installer) artifactSum(ctx context.Context, sourceID, typ, id, version string) string {
	p, err := i.findPackage(ctx, Source{ID: sourceID}, typ, id)
	if err != nil {
		return ""
	}
	for _, v := range p.Versions {
		if v.Version == version {
			a, _ := v.ArtifactFor(platform)
			return a.SHA256
		}
	}
	return ""
}

// Remove uninstalls a package as a job. A plugin's data directory and
// configuration stay unless purge is set; a kept configuration is
// disabled, so a later install starts disabled.
func (i *Installer) Remove(ctx context.Context, actor audit.Actor, typ, id string, purge bool) (string, error) {
	return i.runJob(typ, id, StepActivate, func() (jobFunc, error) {
		if err := i.checkType(typ); err != nil {
			return nil, err
		}
		prior, err := i.installed(ctx, typ, id)
		if err != nil {
			return nil, err
		}
		if i.checkNotGitHub(ctx, typ, id) != nil {
			// A stale row of an ID GitHub owns: drop the row, never the files.
			return func(ctx context.Context, step func(string)) error {
				step(StepActivate)
				return i.deleteInstalled(context.WithoutCancel(ctx), typ, id)
			}, nil
		}
		return func(ctx context.Context, step func(string)) error {
			step(StepActivate)
			if err := i.setInstalledState(ctx, typ, id, StateRemoving, ""); err != nil {
				return err
			}
			if gone, err := i.removeFiles(ctx, actor, typ, id, purge); err != nil {
				state, msg := prior.State, publicError(err)
				if gone { // not to be reinstalled by Restore
					state, msg = StateFailed, ErrorRemoveIncomplete
				}
				i.logDB(i.setInstalledState(context.WithoutCancel(ctx), typ, id, state, msg))
				return err
			}
			if err := i.deleteInstalled(context.WithoutCancel(ctx), typ, id); err != nil {
				return err
			}
			i.audit(ctx, actor, ActionRemove, typ, id, map[string]any{"source": prior.SourceID, "purge": purge})
			return nil
		}, nil
	})
}

// removeFiles removes the package; gone reports whether its files were
// removed even though a later step failed.
func (i *Installer) removeFiles(ctx context.Context, actor audit.Actor, typ, id string, purge bool) (gone bool, err error) {
	switch typ {
	case TypePlugin:
		err := i.withPluginStopped(ctx, id, func(ctx context.Context) error {
			if err := i.d.PluginOps.Uninstall(ctx, id); err != nil {
				return err
			}
			gone = true
			if purge {
				return i.d.PluginOps.Purge(ctx, id)
			}
			return nil
		})
		if err != nil {
			return gone, err
		}
		if purge {
			return true, plugins.DeleteStored(ctx, i.d.DB, id)
		}
		return true, plugins.StoreDisabled(ctx, i.d.DB, id, i.now())
	case TypeWidget:
		if _, err := i.d.Widgets.Remove(ctx, id, actorName(actor)); err != nil && !errors.Is(err, widgets.ErrNotFound) {
			return false, err
		}
		return true, nil
	case TypeTemplate:
		return false, i.d.Templates.Remove(id)
	case TypeApp:
		return false, i.d.Apps.Remove(ctx, id)
	}
	return false, nil
}

func actorName(a audit.Actor) string {
	if a.Name != "" {
		return a.Name
	}
	return a.Kind
}

// Crashing reports whether plugin id failed to start crashLimit times
// within crashWindow (the UI then offers the previous version, spec §6.3).
func (i *Installer) Crashing(id string) bool {
	return i.d.Plugins != nil && i.d.Plugins.RecentCrashes(id, crashWindow) >= crashLimit
}

// IsMarketWidget reports whether widget package id was installed from the
// marketplace (for widgets.Store.IsMarket).
func (i *Installer) IsMarketWidget(id string) bool {
	_, err := i.d.Sources.GetInstalled(context.Background(), TypeWidget, id)
	return err == nil
}

func (i *Installer) saveInstalled(ctx context.Context, in Installed) error {
	now := store.FormatTime(i.now())
	_, err := i.d.DB.ExecContext(ctx, `INSERT INTO market_installed
		(type, package_id, source_id, version, previous_version, sha256, previous_sha256, state, error, installed_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (type, package_id) DO UPDATE SET source_id = excluded.source_id, version = excluded.version,
			previous_version = excluded.previous_version, sha256 = excluded.sha256,
			previous_sha256 = excluded.previous_sha256, state = excluded.state,
			error = excluded.error, updated_at = excluded.updated_at`,
		in.Type, in.PackageID, in.SourceID, in.Version, in.PreviousVersion, in.SHA256, in.PreviousSHA256, in.State,
		truncateUTF8(in.Error, maxStoredError), now, now)
	return err
}

func (i *Installer) setInstalledState(ctx context.Context, typ, id, state, msg string) error {
	_, err := i.d.DB.ExecContext(ctx, `UPDATE market_installed SET state = ?, error = ?, updated_at = ?
		WHERE type = ? AND package_id = ?`, state, truncateUTF8(msg, maxStoredError), store.FormatTime(i.now()), typ, id)
	return err
}

func (i *Installer) deleteInstalled(ctx context.Context, typ, id string) error {
	_, err := i.d.DB.ExecContext(ctx, `DELETE FROM market_installed WHERE type = ? AND package_id = ?`, typ, id)
	return err
}

func (i *Installer) logDB(err error) {
	if err != nil {
		slog.Error("market: record installed package", "err", err)
	}
}

func (i *Installer) audit(ctx context.Context, actor audit.Actor, action, typ, id string, details map[string]any) {
	if i.d.Audit == nil {
		return
	}
	details["type"] = typ
	e := audit.AdminEntry(actor, action, "market_package", id, "", details)
	if err := i.d.Audit.Record(context.WithoutCancel(ctx), e); err != nil {
		slog.Error("market: audit", "action", action, "err", err)
	}
}

func (i *Installer) notify() {
	if i.d.Notify != nil {
		i.d.Notify()
	}
}
