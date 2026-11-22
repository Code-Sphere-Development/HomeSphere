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
	State           string `json:"state"`
	Image           string `json:"image"`
	HostPort        int    `json:"host_port"`
	UpdateAvailable bool   `json:"update_available"`
}

// Manager implements the app lifecycle on top of Docker. The operations are
// synchronous; the HTTP server runs them as Jobs.
type Manager struct {
	d       *Docker
	catalog []CatalogEntry
	byID    map[string]CatalogEntry

	portMu sync.Mutex // serializes host port allocation and container creation

	seenMu sync.Mutex
	seen   map[string]bool // catalog id -> last update pull saw a new image ID
}

// NewManager returns a manager for the given (validated) catalog.
func NewManager(d *Docker, catalog []CatalogEntry) *Manager {
	m := &Manager{d: d, catalog: catalog, byID: map[string]CatalogEntry{}, seen: map[string]bool{}}
	for _, e := range catalog {
		m.byID[e.ID] = e
	}
	return m
}

// Catalog returns the catalog entries.
func (m *Manager) Catalog() []CatalogEntry { return m.catalog }

func containerName(id string) string { return containerPrefix + id }

func volumeName(id, vol string) string { return containerPrefix + id + "-" + vol }

func (m *Manager) entry(id string) (CatalogEntry, error) {
	e, ok := m.byID[id]
	if !ok {
		return CatalogEntry{}, ErrUnknownCatalog
	}
	return e, nil
}

// find returns the container of a catalog entry (not the -old one).
func (m *Manager) find(ctx context.Context, id string) (Container, bool, error) {
	list, err := m.d.ListManaged(ctx)
	if err != nil {
		return Container{}, false, err
	}
	for _, c := range list {
		if c.Name == containerName(id) && c.Labels[LabelCatalogID] == id {
			return c, true, nil
		}
	}
	return Container{}, false, nil
}

// Prepare checks that op may run for the catalog entry: the entry exists and
// the install state fits. The server calls it before it starts a job so that
// the caller gets the error synchronously.
func (m *Manager) Prepare(ctx context.Context, id string, install bool) error {
	if _, err := m.entry(id); err != nil {
		return err
	}
	_, ok, err := m.find(ctx, id)
	if err != nil {
		return err
	}
	if install && ok {
		return ErrAlreadyInstalled
	}
	if !install && !ok {
		return ErrNotInstalled
	}
	return nil
}

// Installed lists the installed apps sorted by name.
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
		if id == "" || c.Name != containerName(id) {
			continue // foreign or the -old container of a running update
		}
		img := c.Labels[LabelImage]
		if img == "" {
			img = c.Image
		}
		it := Installed{CatalogID: id, Name: id, State: c.State, Image: img, HostPort: c.HostPort}
		if e, ok := m.byID[id]; ok {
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

func (m *Manager) spec(e CatalogEntry, hostPort int) ContainerSpec {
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
	return ContainerSpec{
		Image: e.Image,
		Labels: map[string]string{
			LabelManaged: "true", LabelCatalogID: e.ID, LabelImage: e.Image,
		},
		Env: env, WebPort: e.WebPort, HostPort: hostPort,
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
func (m *Manager) createContainer(ctx context.Context, name string, e CatalogEntry, hostPort int) (string, error) {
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

// Install pulls the image, creates the volumes and the container and starts
// it. On failure the container created by this call is removed; the volumes
// stay.
func (m *Manager) Install(ctx context.Context, id string) (string, error) {
	e, err := m.entry(id)
	if err != nil {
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
	for _, v := range e.Volumes {
		if err := m.d.CreateVolume(ctx, volumeName(id, v.Name), map[string]string{LabelCatalogID: id}); err != nil {
			return "", err
		}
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

func (m *Manager) simple(ctx context.Context, id, step string, op func(context.Context, string) error, result string) (string, error) {
	if err := m.Prepare(ctx, id, false); err != nil {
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
	return m.simple(ctx, id, "start", m.d.Start, "started")
}

// Stop stops the app container.
func (m *Manager) Stop(ctx context.Context, id string) (string, error) {
	return m.simple(ctx, id, "stop", m.d.Stop, "stopped")
}

// Restart restarts the app container.
func (m *Manager) Restart(ctx context.Context, id string) (string, error) {
	return m.simple(ctx, id, "restart", m.d.Restart, "restarted")
}

// Logs returns the last tail lines of the app container.
func (m *Manager) Logs(ctx context.Context, id string, tail int) ([]string, error) {
	if err := m.Prepare(ctx, id, false); err != nil {
		return nil, err
	}
	return m.d.Logs(ctx, containerName(id), tail)
}

// Remove stops and removes the container. The volumes are removed only with
// deleteData.
func (m *Manager) Remove(ctx context.Context, id string, deleteData bool) (string, error) {
	e, err := m.entry(id)
	if err != nil {
		return "", err
	}
	if err := m.Prepare(ctx, id, false); err != nil {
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
	for _, v := range e.Volumes {
		if err := m.d.RemoveVolume(ctx, volumeName(id, v.Name)); err != nil && !errors.Is(err, ErrNotFound) {
			return "", fmt.Errorf("container removed, but volume %s was not: %w", v.Name, err)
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

// Update pulls the catalog image and, if it is new, replaces the container.
// The old container is kept (renamed to -old) until the new one runs, and
// is restored if anything fails. Volumes are never touched.
func (m *Manager) Update(ctx context.Context, id string) (string, error) {
	e, err := m.entry(id)
	if err != nil {
		return "", err
	}
	if err := m.Prepare(ctx, id, false); err != nil {
		return "", err
	}
	old, _, err := m.find(ctx, id)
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
	if before != "" && before == after && old.Labels[LabelImage] == e.Image {
		m.setSeen(id, false)
		return ResultUpToDate, nil
	}
	m.setSeen(id, true)

	reportStep(ctx, "replace")
	oldName := containerName(id) + oldSuffix
	if err := m.d.Stop(ctx, old.ID); err != nil {
		return "", err
	}
	if err := m.d.Rename(ctx, old.ID, oldName); err != nil {
		return "", m.rollbackUpdate(ctx, old.ID, old.Name, "", false, fmt.Errorf("rename old container: %w", err))
	}
	newID, err := m.createContainer(ctx, containerName(id), e, old.HostPort)
	if err != nil {
		return "", m.rollbackUpdate(ctx, old.ID, old.Name, "", true, fmt.Errorf("create new container: %w", err))
	}
	if err := m.d.Start(ctx, newID); err != nil {
		return "", m.rollbackUpdate(ctx, old.ID, old.Name, newID, true, fmt.Errorf("start new container: %w", err))
	}
	reportStep(ctx, "cleanup")
	if err := m.d.Remove(ctx, old.ID); err != nil {
		return "", fmt.Errorf("updated, but the old container %s could not be removed: %w", oldName, err)
	}
	m.setSeen(id, false)
	return "updated", nil
}

// rollbackUpdate removes the new container (if any), restores the old name
// and starts the old container again. cause is the error that triggered it.
func (m *Manager) rollbackUpdate(ctx context.Context, oldID, origName, newID string, renamed bool, cause error) error {
	cctx, cancel := cleanupCtx(ctx)
	defer cancel()
	var errs []string
	if newID != "" {
		if err := m.d.Remove(cctx, newID); err != nil {
			errs = append(errs, "remove new container: "+err.Error())
		}
	}
	if renamed {
		if err := m.d.Rename(cctx, oldID, origName); err != nil {
			errs = append(errs, "rename old container back: "+err.Error())
		}
	}
	if err := m.d.Start(cctx, oldID); err != nil {
		errs = append(errs, "start old container: "+err.Error())
	}
	if len(errs) > 0 {
		slog.Error("update rollback failed", "err", cause, "rollback", strings.Join(errs, "; "))
		return fmt.Errorf("update failed: %v; rollback failed: %s", cause, strings.Join(errs, "; "))
	}
	return fmt.Errorf("update failed, previous version restored: %w", cause)
}
