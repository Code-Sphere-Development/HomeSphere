package market

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	appsup "smarthome/internal/apps/supervisor"
	"smarthome/internal/supervisor"
)

const (
	appJobPoll    = time.Second
	appJobTimeout = 30 * time.Minute // the supervisor's own job limit
	pushTimeout   = 2 * time.Minute
)

// SupervisorClient is what SupervisorApps uses of the supervisor
// (internal/apps/supervisor.Client).
type SupervisorClient interface {
	Market(ctx context.Context) (supervisor.MarketResponse, error)
	ImportMarket(ctx context.Context, keyID string, index []byte, sig string) error
	Installed(ctx context.Context) ([]supervisor.Installed, error)
	InstallMarket(ctx context.Context, id, source, version string) (string, error)
	UpdateTo(ctx context.Context, id, version string) (string, error)
	Remove(ctx context.Context, id string, deleteData bool) (string, error)
	Job(ctx context.Context, id string) (supervisor.JobResponse, error)
}

var _ SupervisorClient = (*appsup.Client)(nil)

// SupervisorApps is the AppInstaller of the core: it hands the signed
// indexes of sources with app packages to the app supervisor, which verifies
// them against its own trust root, and runs the supervisor's install,
// update and remove jobs to their end. The supervisor names a source by the
// key ID of its public key.
type SupervisorApps struct {
	Client  SupervisorClient
	Sources *Sources
	// Catalog is the supervisor's embedded catalog (supervisor.LoadCatalog);
	// its IDs are taken.
	Catalog []supervisor.CatalogEntry
	// AfterChange, if set, runs after a finished job (api.AppService.Sync:
	// reconcile the app records; removedID names a removed app).
	AfterChange func(ctx context.Context, removedID string) error
	// PollInterval is how often a job is polled (default 1 s).
	PollInterval time.Duration
}

var _ AppInstaller = (*SupervisorApps)(nil)

// Taken reports an ID of the embedded catalog.
func (a *SupervisorApps) Taken(id string) bool {
	for _, e := range a.Catalog {
		if e.ID == id {
			return true
		}
	}
	return false
}

// Installed reports whether the supervisor lists app id.
func (a *SupervisorApps) Installed(ctx context.Context, id string) (bool, error) {
	list, err := a.Client.Installed(ctx)
	if err != nil {
		return false, err
	}
	for _, in := range list {
		if in.CatalogID == id {
			return true, nil
		}
	}
	return false, nil
}

// Install installs version of app id from source sourceID.
func (a *SupervisorApps) Install(ctx context.Context, id, sourceID, version string) error {
	keyID, err := a.ensureIndex(ctx, sourceID)
	if err != nil {
		return err
	}
	jobID, err := a.Client.InstallMarket(ctx, id, keyID, version)
	if err != nil {
		return err
	}
	return a.finish(ctx, jobID, "")
}

// Update moves app id to version. The supervisor stays within the source
// recorded on the container; its index is pushed first so the version is
// known there.
func (a *SupervisorApps) Update(ctx context.Context, id, version string) error {
	in, err := a.Sources.GetInstalled(ctx, TypeApp, id)
	if err != nil {
		return err
	}
	if _, err := a.ensureIndex(ctx, in.SourceID); err != nil {
		return err
	}
	jobID, err := a.Client.UpdateTo(ctx, id, version)
	if err != nil {
		return err
	}
	return a.finish(ctx, jobID, "")
}

// Remove removes the container of app id; its volumes stay.
func (a *SupervisorApps) Remove(ctx context.Context, id string) error {
	jobID, err := a.Client.Remove(ctx, id, false)
	if errors.Is(err, appsup.ErrNotInstalled) || errors.Is(err, appsup.ErrNotFound) {
		return a.afterChange(ctx, id) // already gone
	}
	if err != nil {
		return err
	}
	return a.finish(ctx, jobID, id)
}

// finish waits for the job and then reconciles the app records.
func (a *SupervisorApps) finish(ctx context.Context, jobID, removedID string) error {
	if err := a.wait(ctx, jobID); err != nil {
		// A failed job may still have changed something (a rolled back
		// update keeps the app): reconcile anyway, but never delete.
		_ = a.afterChange(context.WithoutCancel(ctx), "")
		return err
	}
	return a.afterChange(context.WithoutCancel(ctx), removedID)
}

func (a *SupervisorApps) afterChange(ctx context.Context, removedID string) error {
	if a.AfterChange == nil {
		return nil
	}
	if err := a.AfterChange(ctx, removedID); err != nil {
		slog.Warn("market: reconciling the apps failed", "err", err)
	}
	return nil
}

// wait polls the supervisor job until it ends.
func (a *SupervisorApps) wait(ctx context.Context, jobID string) error {
	every := a.PollInterval
	if every <= 0 {
		every = appJobPoll
	}
	ctx, cancel := context.WithTimeout(ctx, appJobTimeout)
	defer cancel()
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		j, err := a.Client.Job(ctx, jobID)
		switch {
		case err == nil && j.State == supervisor.JobDone:
			return nil
		case err == nil && j.State == supervisor.JobFailed:
			return kindError{ErrApp, fmt.Errorf("market: App-Supervisor: %s", j.Error)}
		case errors.Is(err, appsup.ErrNotFound):
			return kindError{ErrApp, errors.New("market: der App-Supervisor kennt den Auftrag nicht mehr")}
		case err != nil:
			slog.Debug("market: supervisor job poll failed", "job", jobID, "err", err)
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("market: Warten auf den App-Supervisor: %w", ctx.Err())
		case <-t.C:
		}
	}
}

// keyID returns the key ID of a source's public key.
func keyID(src Source) (string, error) {
	pk, err := ParsePublicKey(src.PublicKey)
	if err != nil {
		return "", err
	}
	return pk.ID(), nil
}

// ensureIndex pushes the stored index of a source and returns its key ID.
// A supervisor that already holds a newer index of the key keeps it.
func (a *SupervisorApps) ensureIndex(ctx context.Context, sourceID string) (string, error) {
	src, err := a.Sources.Get(ctx, sourceID)
	if err != nil {
		return "", err
	}
	kid, err := keyID(src)
	if err != nil {
		return "", err
	}
	_, data, sig, err := a.Sources.Index(ctx, src.ID)
	if err != nil {
		return "", err
	}
	if err := a.Client.ImportMarket(ctx, kid, data, sig); err != nil {
		var se *appsup.Error
		if errors.As(err, &se) && se.Code == "serial_rollback" {
			return kid, nil
		}
		if errors.As(err, &se) && se.Code == "unknown_key" {
			return "", kindError{ErrApp, fmt.Errorf("market: der App-Supervisor vertraut dem Schlüssel dieser Quelle nicht (%s in SMARTHOME_SUPERVISOR_MARKET_KEYS eintragen)", src.PublicKey)}
		}
		return "", err
	}
	return kid, nil
}

// hasApps reports whether an index offers app packages.
func hasApps(idx Index) bool {
	for _, p := range idx.Packages {
		if p.Type == TypeApp {
			return true
		}
	}
	return false
}

// OnIndex is the Sources.OnIndex hook: an index with app packages goes to
// the supervisor right after a refresh (in the background, within ctx and
// pushTimeout). An absent supervisor or an untrusted key is not an error
// of the refresh; Sync catches up later.
func (a *SupervisorApps) OnIndex(ctx context.Context, src Source, data []byte, sig string) {
	idx, err := ParseIndex(data)
	if err != nil || !hasApps(idx) {
		return
	}
	kid, err := keyID(src)
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, pushTimeout)
	defer cancel()
	a.push(ctx, src.ID, kid, data, sig)
}

func (a *SupervisorApps) push(ctx context.Context, sourceID, kid string, data []byte, sig string) {
	err := a.Client.ImportMarket(ctx, kid, data, sig)
	var se *appsup.Error
	switch {
	case err == nil:
	case errors.Is(err, appsup.ErrUnavailable):
		slog.Debug("market: supervisor unavailable, index not pushed", "source", sourceID)
	case errors.As(err, &se) && (se.Code == "unknown_key" || se.Code == "serial_rollback"):
		slog.Debug("market: supervisor refused the index", "source", sourceID, "code", se.Code)
	default:
		slog.Warn("market: pushing the index to the supervisor failed", "source", sourceID, "err", err)
	}
}

// Sync pushes the index of every enabled source with app packages whose key
// the supervisor trusts but holds at a lower serial (or not at all), e.g.
// after the supervisor was (re)started with an empty state directory. It is
// meant for the apps checker's round (apps.Checker.SetSupervisorSync).
func (a *SupervisorApps) Sync(ctx context.Context) {
	state, err := a.Client.Market(ctx)
	if err != nil {
		return // unavailable: the next round tries again
	}
	trusted := map[string]bool{}
	for _, k := range state.Trusted {
		trusted[k] = true
	}
	serials := map[string]int64{}
	for _, im := range state.Imports {
		serials[im.KeyID] = im.Serial
	}
	sources, err := a.Sources.List(ctx)
	if err != nil {
		return
	}
	for _, src := range sources {
		kid, err := keyID(src)
		if err != nil || !src.Enabled || !trusted[kid] {
			continue
		}
		if have, ok := serials[kid]; ok && have >= src.Serial {
			continue
		}
		idx, data, sig, err := a.Sources.Index(ctx, src.ID)
		if err != nil || !hasApps(idx) {
			continue
		}
		a.push(ctx, src.ID, kid, data, sig)
	}
}
