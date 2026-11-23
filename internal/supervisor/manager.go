package supervisor

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	// LabelCatalogID and LabelImage record which catalog entry and image a
	// container was created from.
	LabelCatalogID = "smarthome.catalog_id"
	LabelImage     = "smarthome.image"

	containerPrefix = "smarthome-app-"
	oldSuffix       = "-old"
	retiredSuffix   = "-retired"
	portRangeStart  = 18100
	portRangeEnd    = 18199
	cleanupTimeout  = 2 * time.Minute

	// ResultUpToDate is the job result of an update that found nothing new.
	ResultUpToDate = "up_to_date"
)

var (
	// ErrUnknownCatalog is returned for a catalog id that does not exist.
	ErrUnknownCatalog = errors.New("unknown catalog entry")
	// ErrAlreadyInstalled is returned when the entry already has a container.
	ErrAlreadyInstalled = errors.New("app is already installed")
	// ErrNotInstalled is returned when the entry has no container.
	ErrNotInstalled = errors.New("app is not installed")
	// ErrNoFreePort is returned when 18100-18199 is exhausted.
	ErrNoFreePort = errors.New("no free host port")
)

// Installed is one installed app as reported by GET /v1/apps.
type Installed struct {
	CatalogID       string `json:"catalog_id"`
	Name            string `json:"name"`
	Icon            string `json:"icon,omitempty"`    // market apps (catalog apps: see the catalog)
	Source          string `json:"source,omitempty"`  // market key ID; empty for catalog apps
	Version         string `json:"version,omitempty"` // market version; empty for catalog apps
	State           string `json:"state"`
	Image           string `json:"image"`
	HostPort        int    `json:"host_port"`
	UpdateAvailable bool   `json:"update_available"`
	Updating        bool   `json:"updating,omitempty"` // a job for this app is running
}

// Manager implements the app lifecycle on top of Docker. The operations are
// synchronous; the HTTP server runs them as Jobs.
type Manager struct {
	d       *Docker
	catalog []CatalogEntry
	byID    map[string]CatalogEntry
	market  *Market // nil: no market apps

	portMu sync.Mutex // serializes host port allocation and container creation

	seenMu sync.Mutex
	seen   map[string]bool // catalog id -> last update pull saw a new image ID
	active map[string]int  // catalog id -> running operations
	prior  map[string]bool // catalog id -> was running before an update started
}

// NewManager returns a manager for the given (validated) catalog.
func NewManager(d *Docker, catalog []CatalogEntry) *Manager {
	m := &Manager{d: d, catalog: catalog, byID: map[string]CatalogEntry{}, seen: map[string]bool{}, active: map[string]int{}, prior: map[string]bool{}}
	for _, e := range catalog {
		m.byID[e.ID] = e
	}
	return m
}

// SetMarket enables market apps from the verified indexes of mk. Call it
// before the server starts.
func (m *Manager) SetMarket(mk *Market) { m.market = mk }

// Market returns the market indexes (nil without market apps).
func (m *Manager) Market() *Market { return m.market }

// Catalog returns the catalog entries.
func (m *Manager) Catalog() []CatalogEntry { return m.catalog }

// app is a resolved installable app: a catalog entry, or the entry of a
// version of a verified market index.
type app struct {
	CatalogEntry
	Source, Version string // market key ID and version; empty for catalog apps
}

func containerName(id string) string { return containerPrefix + id }

func volumeName(id, vol string) string { return containerPrefix + id + "-" + vol }

func (m *Manager) entry(id string) (CatalogEntry, error) {
	e, ok := m.byID[id]
	if !ok {
		return CatalogEntry{}, ErrUnknownCatalog
	}
	return e, nil
}

// knows reports ErrUnknownCatalog unless id is a catalog entry or an app of
// an imported market index.
func (m *Manager) knows(id string) error {
	if _, ok := m.byID[id]; ok {
		return nil
	}
	if m.market != nil && m.market.Has(id) {
		return nil
	}
	return ErrUnknownCatalog
}

// resolve returns the app to install: the catalog entry id (source empty,
// then version must be empty too) or version ("" = newest release) of app id
// in the market index of key source.
func (m *Manager) resolve(ctx context.Context, id, source, version string) (app, error) {
	if source == "" {
		if version != "" {
			return app{}, fmt.Errorf("%w: version needs a market source", ErrInvalidRequest)
		}
		e, err := m.entry(id)
		return app{CatalogEntry: e}, err
	}
	if m.market == nil {
		return app{}, ErrUnknownKey
	}
	if _, ok := m.market.trust[source]; !ok {
		return app{}, ErrUnknownKey
	}
	e, v, err := m.market.Entry(source, id, version)
	if err != nil {
		return app{}, err
	}
	if err := m.checkNames(ctx, e); err != nil {
		return app{}, err
	}
	return app{CatalogEntry: e, Source: source, Version: v}, nil
}

// checkNames refuses a market app whose container or volume names could be
// those of another app: the names join id and volume with "-", and the
// publisher controls both. An id may not end in a swap suffix nor be
// another app's id plus one, and no volume name may equal one of another
// catalog, imported or installed app; installed apps are found by the
// labels of their containers and volumes, as an index may have dropped
// them. (ensureVolumes checks a volume's label again before mounting it.)
func (m *Manager) checkNames(ctx context.Context, e CatalogEntry) error {
	for _, suf := range []string{oldSuffix, retiredSuffix} {
		if strings.HasSuffix(e.ID, suf) {
			return fmt.Errorf("%w: id %q ends in %s", ErrNameTaken, e.ID, suf)
		}
		if _, ok := m.byID[e.ID+suf]; ok || m.market.Has(e.ID+suf) {
			return fmt.Errorf("%w: %s", ErrNameTaken, containerName(e.ID+suf))
		}
	}
	owners := map[string]map[string]bool{} // volume name -> app ids
	add := func(id, vol string) {
		n := volumeName(id, vol)
		if owners[n] == nil {
			owners[n] = map[string]bool{}
		}
		owners[n][id] = true
	}
	for _, c := range m.catalog {
		for _, v := range c.Volumes {
			add(c.ID, v.Name)
		}
	}
	m.market.volumeOwners(add)
	// Installed apps count as well: an index can drop an app (or be
	// replaced) while its container and volumes stay.
	list, err := m.d.ListManaged(ctx)
	if err != nil {
		return err
	}
	installed := map[string]bool{}
	for _, c := range list {
		owner := c.Labels[LabelCatalogID]
		if owner == "" || owner == e.ID {
			continue
		}
		for _, suf := range []string{"", oldSuffix, retiredSuffix} {
			if c.Name == containerName(e.ID)+suf {
				return fmt.Errorf("%w: %s belongs to %s", ErrNameTaken, c.Name, owner)
			}
		}
		installed[owner] = true
	}
	for owner := range installed {
		vols, err := m.d.ListManagedVolumes(ctx, LabelCatalogID, owner)
		if err != nil {
			return err
		}
		for _, n := range vols {
			if owners[n] == nil {
				owners[n] = map[string]bool{}
			}
			owners[n][owner] = true
		}
	}
	for _, v := range e.Volumes {
		n := volumeName(e.ID, v.Name)
		for o := range owners[n] {
			if o != e.ID {
				return fmt.Errorf("%w: volume %s is also %s's", ErrNameTaken, n, o)
			}
		}
	}
	return nil
}

// ensureVolumes creates the missing volumes of e, labeled with its id. An
// existing volume of the same name that belongs to another app (or to none)
// is refused, never mounted.
func (m *Manager) ensureVolumes(ctx context.Context, e app) error {
	for _, v := range e.Volumes {
		n := volumeName(e.ID, v.Name)
		labels, ok, err := m.d.VolumeLabels(ctx, n)
		if err != nil {
			return err
		}
		if ok {
			if labels[LabelManaged] != "true" || labels[LabelCatalogID] != e.ID {
				return fmt.Errorf("%w: volume %s", ErrNameTaken, n)
			}
			continue
		}
		if err := m.d.CreateVolume(ctx, n, map[string]string{LabelCatalogID: e.ID}); err != nil {
			return err
		}
	}
	return nil
}

// target returns what an update of the installed container c of app id
// goes to: the catalog entry, or for a market app the given version from
// the source recorded in its label, never another one. A market app needs
// an explicit version: the core records it in market_installed.
func (m *Manager) target(ctx context.Context, c Container, id, version string) (app, error) {
	source := c.Labels[LabelMarketSource]
	if source != "" && version == "" {
		return app{}, fmt.Errorf("%w: a market app is updated to an explicit version", ErrInvalidRequest)
	}
	return m.resolve(ctx, id, source, version)
}

// UpdateTarget checks synchronously what UpdateTo would go to; an app that
// is not installed is left to Prepare.
func (m *Manager) UpdateTarget(ctx context.Context, id, version string) error {
	c, ok, err := m.find(ctx, id)
	if err != nil || !ok {
		return err
	}
	_, err = m.target(ctx, c, id, version)
	return err
}

// pick returns the primary, the -old and the -retired container of a catalog
// entry from a ListManaged result (nil when absent).
func pick(list []Container, id string) (primary, old, retired *Container) {
	for i, c := range list {
		if c.Labels[LabelCatalogID] != id {
			continue
		}
		switch c.Name {
		case containerName(id):
			primary = &list[i]
		case containerName(id) + oldSuffix:
			old = &list[i]
		case containerName(id) + retiredSuffix:
			retired = &list[i]
		}
	}
	return primary, old, retired
}

// find returns the container of a catalog entry. While an update swaps the
// containers only the -old one exists; it stands in for the app then.
func (m *Manager) find(ctx context.Context, id string) (Container, bool, error) {
	list, err := m.d.ListManaged(ctx)
	if err != nil {
		return Container{}, false, err
	}
	primary, old, _ := pick(list, id)
	switch {
	case primary != nil:
		return *primary, true, nil
	case old != nil:
		return *old, true, nil
	}
	return Container{}, false, nil
}

// track marks an operation on id as running; call the result when it ends.
func (m *Manager) track(id string) func() {
	m.seenMu.Lock()
	m.active[id]++
	m.seenMu.Unlock()
	return func() {
		m.seenMu.Lock()
		defer m.seenMu.Unlock()
		if m.active[id]--; m.active[id] <= 0 {
			delete(m.active, id)
		}
	}
}

// Prepare checks that the catalog entry exists and that the install state
// fits (install: not installed yet; otherwise: installed). The server calls
// it before it starts a job so that the caller gets the error synchronously.
func (m *Manager) Prepare(ctx context.Context, id string, install bool) error {
	return m.prepare(ctx, id, install, false)
}

// PrepareLoose is Prepare for operations on installed apps that must work
// even when the catalog entry is gone (stop, remove).
func (m *Manager) PrepareLoose(ctx context.Context, id string) error {
	return m.prepare(ctx, id, false, true)
}

func (m *Manager) prepare(ctx context.Context, id string, install, loose bool) error {
	entryErr := m.knows(id)
	if entryErr != nil && !loose {
		return entryErr
	}
	_, ok, err := m.find(ctx, id)
	if err != nil {
		return err
	}
	switch {
	case install && ok:
		return ErrAlreadyInstalled
	case !install && !ok && entryErr != nil:
		return entryErr
	case !install && !ok:
		return ErrNotInstalled
	}
	return nil
}

func isRunning(state string) bool { return state == "running" || state == "restarting" }

// Reconcile repairs the leftovers of an interrupted update.
//
// A -retired container (see Update) is always removed first; a failure is
// only logged. A -old container only exists while an update has not completed: Update
// removes it as its last step, and a rollback renames it back. So -old is the
// last copy known to have worked. If the primary container runs, the swap
// succeeded and -old is removed. If the primary is in any other state
// (created after a failed start, exited, dead, paused), it is the half-made
// copy: it is removed and -old takes its place, so a double fault or a crash
// can never delete the only good copy. Without a primary, -old is renamed
// back. The restored container is started unless it is known to have been
// stopped before the update. A failed start is logged and recorded as job
// step, but does not fail the caller: the app is back under its name, and
// the caller (for example Remove) can go on.
func (m *Manager) Reconcile(ctx context.Context, id string) error {
	list, err := m.d.ListManaged(ctx)
	if err != nil {
		return err
	}
	primary, old, retired := pick(list, id)
	if retired != nil {
		// A completed swap whose old container could not be removed: it is
		// never the good copy, whatever state the primary is in.
		// A failure does not block the job: -retired is never restored, it
		// only holds a host port until a later Reconcile removes it.
		reportStep(ctx, "reconcile")
		if err := m.d.Remove(ctx, retired.ID); err != nil && !errors.Is(err, ErrNotFound) {
			slog.Warn("retired container could not be removed", "catalog_id", id, "err", err)
			reportStep(ctx, "reconcile: retired container not removed: "+err.Error())
		}
	}
	if old == nil {
		return nil
	}
	reportStep(ctx, "reconcile")
	if primary != nil {
		if isRunning(primary.State) {
			// The swap succeeded. If -old cannot be removed it is retired
			// (or, failing that too, left for a later Reconcile); either way
			// the running primary is fine and the job goes on.
			if err := m.removeOrRetire(ctx, old.ID, id); err != nil {
				slog.Warn("leftover container could not be removed", "catalog_id", id, "err", err)
				reportStep(ctx, "reconcile: leftover container not removed: "+err.Error())
			}
			m.takePrior(id)
			return nil
		}
		if err := m.d.Remove(ctx, primary.ID); err != nil {
			return fmt.Errorf("remove incomplete container %s: %w", primary.Name, err)
		}
	}
	if err := m.d.Rename(ctx, old.ID, containerName(id)); err != nil {
		return fmt.Errorf("restore container %s: %w", old.Name, err)
	}
	slog.Warn("restored the container of an interrupted update", "catalog_id", id)
	if m.takePrior(id) {
		if err := m.d.Start(ctx, old.ID); err != nil {
			slog.Warn("restored container did not start", "catalog_id", id, "err", err)
			reportStep(ctx, "reconcile: restored container did not start: "+err.Error())
		}
	}
	return nil
}

func (m *Manager) setPrior(id string, running bool) {
	m.seenMu.Lock()
	defer m.seenMu.Unlock()
	m.prior[id] = running
}

// takePrior returns and forgets the recorded pre-update state; unknown means
// running.
func (m *Manager) takePrior(id string) bool {
	m.seenMu.Lock()
	defer m.seenMu.Unlock()
	running, ok := m.prior[id]
	delete(m.prior, id)
	return !ok || running
}

// Installed lists the installed apps sorted by name. During an update swap
// the -old container is reported in place of the missing primary one.
func (m *Manager) Installed(ctx context.Context) ([]Installed, error) {
	list, err := m.d.ListManaged(ctx)
	if err != nil {
		return nil, err
	}
	m.seenMu.Lock()
	defer m.seenMu.Unlock()
	out := []Installed{}
	for _, c := range list {
		id := c.Labels[LabelCatalogID]
		if id == "" {
			continue // foreign
		}
		switch c.Name {
		case containerName(id):
		case containerName(id) + oldSuffix:
			if primary, _, _ := pick(list, id); primary != nil {
				continue // the swap already created the new container
			}
		default:
			continue
		}
		img := c.Labels[LabelImage]
		if img == "" {
			img = c.Image
		}
		it := Installed{CatalogID: id, Name: id, State: c.State, Image: img, HostPort: c.HostPort, Updating: m.active[id] > 0}
		if src := c.Labels[LabelMarketSource]; src != "" {
			// The core decides about market updates (market_installed).
			it.Source, it.Version = src, c.Labels[LabelMarketVersion]
			if m.market != nil {
				if e, _, err := m.market.Entry(src, id, it.Version); err == nil {
					it.Name, it.Icon = e.Name, e.Icon
				}
			}
		} else if e, ok := m.byID[id]; ok {
			it.Name = e.Name
			it.UpdateAvailable = c.Labels[LabelImage] != e.Image || m.seen[id]
		}
		out = append(out, it)
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := strings.ToLower(out[i].Name), strings.ToLower(out[j].Name)
		if a != b {
			return a < b
		}
		return out[i].CatalogID < out[j].CatalogID
	})
	return out, nil
}

func (m *Manager) spec(e app, hostPort int) ContainerSpec {
	vols := make(map[string]string, len(e.Volumes))
	for _, v := range e.Volumes {
		vols[volumeName(e.ID, v.Name)] = v.Path
	}
	keys := make([]string, 0, len(e.Env))
	for k := range e.Env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	env := make([]string, 0, len(keys))
	for _, k := range keys {
		env = append(env, k+"="+e.Env[k])
	}
	labels := map[string]string{LabelManaged: "true", LabelCatalogID: e.ID, LabelImage: e.Image}
	if e.Source != "" {
		labels[LabelMarketSource], labels[LabelMarketVersion] = e.Source, e.Version
	}
	return ContainerSpec{
		Image:  e.Image,
		Labels: labels,
		Env:    env, WebPort: e.WebPort, HostPort: hostPort,
		Volumes: vols, CapAdd: e.CapAdd, MemoryMB: e.MemoryMB,
	}
}

// freePort returns the lowest port of 18100-18199 not used by a managed
// container. The caller holds portMu.
func (m *Manager) freePort(ctx context.Context) (int, error) {
	list, err := m.d.ListManaged(ctx)
	if err != nil {
		return 0, err
	}
	used := map[int]bool{}
	for _, c := range list {
		used[c.HostPort] = true
	}
	for p := portRangeStart; p <= portRangeEnd; p++ {
		if !used[p] {
			return p, nil
		}
	}
	return 0, ErrNoFreePort
}

// createContainer allocates a port (or reuses hostPort when > 0) and creates
// the container under name.
func (m *Manager) createContainer(ctx context.Context, name string, e app, hostPort int) (string, error) {
	m.portMu.Lock()
	defer m.portMu.Unlock()
	if hostPort == 0 {
		p, err := m.freePort(ctx)
		if err != nil {
			return "", err
		}
		hostPort = p
	}
	return m.d.Create(ctx, name, m.spec(e, hostPort))
}

// cleanupCtx returns a context for rollback work that survives the job
// context being cancelled.
func cleanupCtx(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout)
}

// Install installs the catalog entry id, see InstallFrom.
func (m *Manager) Install(ctx context.Context, id string) (string, error) {
	return m.InstallFrom(ctx, id, "", "")
}

// InstallFrom pulls the image, creates the volumes and the container and
// starts it. source and version select a market app (see resolve); both
// empty mean the catalog entry. On failure the container created by this
// call is removed; the volumes stay.
func (m *Manager) InstallFrom(ctx context.Context, id, source, version string) (string, error) {
	e, err := m.resolve(ctx, id, source, version)
	if err != nil {
		return "", err
	}
	defer m.track(id)()
	if err := m.Reconcile(ctx, id); err != nil {
		return "", err
	}
	if err := m.Prepare(ctx, id, true); err != nil {
		return "", err
	}
	reportStep(ctx, "pull")
	if err := m.d.Pull(ctx, e.Image); err != nil {
		return "", err
	}
	reportStep(ctx, "volumes")
	if err := m.ensureVolumes(ctx, e); err != nil {
		return "", err
	}
	reportStep(ctx, "create")
	cid, err := m.createContainer(ctx, containerName(id), e, 0)
	if err != nil {
		return "", err
	}
	reportStep(ctx, "start")
	if err := m.d.Start(ctx, cid); err != nil {
		cctx, cancel := cleanupCtx(ctx)
		defer cancel()
		if rerr := m.d.Remove(cctx, cid); rerr != nil {
			return "", fmt.Errorf("%w (cleanup of the new container also failed: %v)", err, rerr)
		}
		return "", err
	}
	return "installed", nil
}

func (m *Manager) simple(ctx context.Context, id, step string, loose bool, op func(context.Context, string) error, result string) (string, error) {
	defer m.track(id)()
	if err := m.Reconcile(ctx, id); err != nil {
		return "", err
	}
	if err := m.prepare(ctx, id, false, loose); err != nil {
		return "", err
	}
	reportStep(ctx, step)
	if err := op(ctx, containerName(id)); err != nil {
		return "", err
	}
	return result, nil
}

// Start starts the app container.
func (m *Manager) Start(ctx context.Context, id string) (string, error) {
	return m.simple(ctx, id, "start", false, m.d.Start, "started")
}

// Stop stops the app container. It also works for apps that are no longer
// in the catalog.
func (m *Manager) Stop(ctx context.Context, id string) (string, error) {
	return m.simple(ctx, id, "stop", true, m.d.Stop, "stopped")
}

// Restart restarts the app container.
func (m *Manager) Restart(ctx context.Context, id string) (string, error) {
	return m.simple(ctx, id, "restart", false, m.d.Restart, "restarted")
}

// Logs returns the last tail lines of the app container.
func (m *Manager) Logs(ctx context.Context, id string, tail int) ([]string, error) {
	if err := m.Prepare(ctx, id, false); err != nil {
		return nil, err
	}
	return m.d.Logs(ctx, containerName(id), tail)
}

// Remove stops and removes the container. The volumes (every managed
// volume labeled with the catalog id) are removed only with deleteData. It
// also works for apps that are no longer in the catalog.
func (m *Manager) Remove(ctx context.Context, id string, deleteData bool) (string, error) {
	defer m.track(id)()
	if err := m.Reconcile(ctx, id); err != nil {
		return "", err
	}
	if err := m.PrepareLoose(ctx, id); err != nil {
		return "", err
	}
	reportStep(ctx, "stop")
	if err := m.d.Stop(ctx, containerName(id)); err != nil {
		return "", err
	}
	reportStep(ctx, "remove")
	if err := m.d.Remove(ctx, containerName(id)); err != nil {
		return "", err
	}
	m.setSeen(id, false)
	if !deleteData {
		return "removed", nil
	}
	reportStep(ctx, "delete_data")
	// Only volumes labeled with this id (every volume the supervisor creates
	// is): a same-named volume of another app is never deleted.
	names := map[string]bool{}
	labeled, err := m.d.ListManagedVolumes(ctx, LabelCatalogID, id)
	if err != nil {
		return "", fmt.Errorf("container removed, but the volumes could not be listed: %w", err)
	}
	for _, n := range labeled {
		names[n] = true
	}
	sorted := make([]string, 0, len(names))
	for n := range names {
		sorted = append(sorted, n)
	}
	sort.Strings(sorted)
	for _, n := range sorted {
		if err := m.d.RemoveVolume(ctx, n); err != nil && !errors.Is(err, ErrNotFound) {
			return "", fmt.Errorf("container removed, but volume %s was not: %w", n, err)
		}
	}
	return "removed_with_data", nil
}

func (m *Manager) setSeen(id string, v bool) {
	m.seenMu.Lock()
	defer m.seenMu.Unlock()
	if v {
		m.seen[id] = true
	} else {
		delete(m.seen, id)
	}
}

// Update updates an installed app to its catalog entry or, for a market
// app, to the newest release of its source; see UpdateTo.
func (m *Manager) Update(ctx context.Context, id string) (string, error) {
	return m.UpdateTo(ctx, id, "")
}

// UpdateTo pulls the target image (see target; version only for market
// apps) and, if it is new, replaces the container.
// The old container is kept (renamed to -old) until the new one runs, and is
// restored if anything fails. The running or stopped state is preserved.
// Volumes are never touched.
func (m *Manager) UpdateTo(ctx context.Context, id, version string) (string, error) {
	if err := m.knows(id); err != nil {
		return "", err
	}
	defer m.track(id)()
	if err := m.Reconcile(ctx, id); err != nil {
		return "", err
	}
	if err := m.Prepare(ctx, id, false); err != nil {
		return "", err
	}
	old, _, err := m.find(ctx, id)
	if err != nil {
		return "", err
	}
	e, err := m.target(ctx, old, id, version)
	if err != nil {
		return "", err
	}

	reportStep(ctx, "pull")
	before, _ := m.d.ImageID(ctx, e.Image) // "" when not present locally
	if err := m.d.Pull(ctx, e.Image); err != nil {
		return "", err
	}
	after, err := m.d.ImageID(ctx, e.Image)
	if err != nil {
		return "", err
	}
	if before != "" && before == after && old.Labels[LabelImage] == e.Image &&
		old.Labels[LabelMarketVersion] == e.Version {
		m.setSeen(id, false)
		return ResultUpToDate, nil
	}
	m.setSeen(id, true)

	// A new version may bring new volumes; a volume name must still be this
	// app's own.
	if err := m.ensureVolumes(ctx, e); err != nil {
		return "", err
	}
	reportStep(ctx, "replace")
	wasRunning := isRunning(old.State)
	m.setPrior(id, wasRunning) // lets Reconcile repair a swap cut short by a crash
	oldName := containerName(id) + oldSuffix
	rb := func(newID string, renamed bool, cause error) error {
		return m.rollbackUpdate(ctx, id, old.ID, newID, renamed, wasRunning, cause)
	}
	if err := m.d.Stop(ctx, old.ID); err != nil {
		return "", rb("", false, fmt.Errorf("stop old container: %w", err))
	}
	if err := m.d.Rename(ctx, old.ID, oldName); err != nil {
		return "", rb("", false, fmt.Errorf("rename old container: %w", err))
	}
	newID, err := m.createContainer(ctx, containerName(id), e, old.HostPort)
	if err != nil {
		return "", rb("", true, fmt.Errorf("create new container: %w", err))
	}
	if wasRunning {
		if err := m.d.Start(ctx, newID); err != nil {
			return "", rb(newID, true, fmt.Errorf("start new container: %w", err))
		}
	}
	reportStep(ctx, "cleanup")
	if err := m.removeOrRetire(ctx, old.ID, id); err != nil {
		return "", fmt.Errorf("updated, but %w", err)
	}
	m.takePrior(id)
	m.setSeen(id, false)
	return "updated", nil
}

// removeOrRetire removes the old container after a completed swap. If that
// fails twice it is renamed to -retired, so that Reconcile can never mistake
// it for the good copy and revert the update. If even the rename fails, -old
// stays and the job reports it; a later Reconcile may then revert the update.
// That is the one remaining edge case.
// It uses a cleanup context, so a cancelled job still finishes the swap.
func (m *Manager) removeOrRetire(ctx context.Context, oldID, id string) error {
	cctx, cancel := cleanupCtx(ctx)
	defer cancel()
	err := m.d.Remove(cctx, oldID)
	if err != nil && !errors.Is(err, ErrNotFound) {
		if err = m.d.Remove(cctx, oldID); err != nil && !errors.Is(err, ErrNotFound) {
			if rerr := m.d.Rename(cctx, oldID, containerName(id)+retiredSuffix); rerr != nil {
				return fmt.Errorf("the old container %s could be neither removed (%v) nor retired: %w",
					containerName(id)+oldSuffix, err, rerr)
			}
			slog.Warn("old container could not be removed; retired it", "catalog_id", id, "err", err)
		}
	}
	return nil
}

// rollbackUpdate removes the new container (if any), restores the old name
// and starts the old container again if it was running. cause is the error
// that triggered it. A failed rollback leaves the prior state recorded so
// that Reconcile can finish the job.
func (m *Manager) rollbackUpdate(ctx context.Context, id, oldID, newID string, renamed, wasRunning bool, cause error) error {
	cctx, cancel := cleanupCtx(ctx)
	defer cancel()
	var errs []string
	if newID != "" {
		if err := m.d.Remove(cctx, newID); err != nil {
			errs = append(errs, "remove new container: "+err.Error())
		}
	}
	if renamed {
		if err := m.d.Rename(cctx, oldID, containerName(id)); err != nil {
			errs = append(errs, "rename old container back: "+err.Error())
		}
	}
	if wasRunning {
		if err := m.d.Start(cctx, oldID); err != nil {
			errs = append(errs, "start old container: "+err.Error())
		}
	}
	if len(errs) > 0 {
		slog.Error("update rollback failed", "err", cause, "rollback", strings.Join(errs, "; "))
		return fmt.Errorf("update failed: %v; rollback failed: %s", cause, strings.Join(errs, "; "))
	}
	m.takePrior(id)
	return fmt.Errorf("update failed, previous version restored: %w", cause)
}
