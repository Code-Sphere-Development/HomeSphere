package market

import (
	"context"
	"errors"
	"log/slog"

	"smarthome/internal/audit"
	"smarthome/internal/plugins"
)

// restoreActor is recorded for reinstalls after a restore.
var restoreActor = audit.Actor{Kind: "system", Name: "smarthome"}

// Restore reconciles market_installed with the disk (spec §13): every
// installed package whose files (or app container) are missing – after a
// database restore – is reinstalled in its stored version from its
// source, one after the other. A version the source no longer offers
// leaves the package failed with ErrorVersionGone, a disabled source with
// ErrorSourceDisabled, and an artifact whose hash differs from the
// recorded one with ErrorArtifactChanged (nothing is installed then);
// other failures leave it failed with their message. A plugin whose ID
// now belongs to a bundled or hand-placed plugin is failed with
// ErrorIDTaken instead of being reinstalled (as one whose ID belongs to a
// plugin installed from GitHub). Plugins installed from GitHub have no
// market_installed row and are not touched. Rows a crash left installing
// or removing are failed with ErrorInterrupted first. Failed rows (an
// incomplete removal among them) are left alone. Plugins keep their
// stored configuration and enabled flag. Called once at start, after the
// sources and the plugin host are up and before jobs are accepted (ErrBusy
// otherwise).
//
// Each reinstall gets restoreTimeout; one that runs out is failed like any
// other failure. When ctx ends (or the installer closes) Restore stops and
// leaves the packages it did not finish as they are, so the next start
// tries them again.
func (i *Installer) Restore(ctx context.Context) error {
	if err := i.acquire(); err != nil {
		return err
	}
	defer i.release()
	i.takeStaged().discard(i.d.StagingDir)
	ctx, unbind := i.bound(ctx)
	defer unbind()
	rows, err := i.d.Sources.ListInstalled(ctx)
	if err != nil {
		return err
	}
	changed := false
	for _, in := range rows {
		if in.State == StateInstalling || in.State == StateRemoving {
			// No job runs before Restore: this one was cut off.
			slog.Warn("market: job was interrupted", "type", in.Type, "id", in.PackageID, "state", in.State)
			i.logDB(i.setInstalledState(ctx, in.Type, in.PackageID, StateFailed, ErrorInterrupted))
			changed = true
		}
	}
	for _, in := range rows {
		if ctx.Err() != nil {
			break
		}
		if in.State != StateInstalled || !i.supports(in.Type) {
			continue
		}
		if in.Type == TypePlugin && (i.shadowed(in.PackageID) || i.githubOwned(ctx, in.PackageID)) {
			slog.Warn("market: plugin ID now belongs to another plugin", "id", in.PackageID)
			i.logDB(i.setInstalledState(ctx, in.Type, in.PackageID, StateFailed, ErrorIDTaken))
			changed = true
			continue
		}
		ok, err := i.present(ctx, in.Type, in.PackageID)
		if err != nil {
			slog.Error("market: check installed package", "type", in.Type, "id", in.PackageID, "err", err)
			continue
		}
		if ok {
			continue
		}
		changed = true
		rctx, cancel := context.WithTimeout(ctx, i.restoreTimeout)
		i.reinstall(rctx, ctx, in)
		cancel()
	}
	if changed {
		i.notify()
	}
	return nil
}

// shadowed reports whether market plugin id is found as a bundled or
// hand-placed plugin, which wins over the market directory.
func (i *Installer) shadowed(id string) bool {
	if i.d.Plugins.HasBundled(id) {
		return true
	}
	o, ok := i.d.Plugins.Origin(id)
	return ok && o != plugins.OriginMarket
}

// reinstall puts the stored version of a missing package back (within
// ctx) and records the outcome. If parent ended (shutdown) the row is left
// alone.
func (i *Installer) reinstall(ctx, parent context.Context, in Installed) {
	fail := func(msg string) {
		if parent.Err() != nil {
			slog.Warn("market: reinstall interrupted", "type", in.Type, "id", in.PackageID, "err", msg)
			return
		}
		slog.Warn("market: reinstall failed", "type", in.Type, "id", in.PackageID, "version", in.Version, "err", msg)
		i.logDB(i.setInstalledState(context.WithoutCancel(ctx), in.Type, in.PackageID, StateFailed, msg))
	}
	failErr := func(err error) {
		slog.Warn("market: reinstall error", "type", in.Type, "id", in.PackageID, "err", err)
		fail(publicError(err))
	}
	src, err := i.d.Sources.Get(ctx, in.SourceID)
	if err != nil {
		failErr(err)
		return
	}
	if !src.Enabled {
		fail(ErrorSourceDisabled)
		return
	}
	t, err := i.resolve(ctx, src, in.Type, in.PackageID, in.Version)
	switch {
	case errors.Is(err, ErrNotFound), errors.Is(err, ErrIncompatible): // version, package or index gone
		fail(ErrorVersionGone)
		return
	case err != nil:
		failErr(err)
		return
	}
	// The recorded hash pins the bytes: a source must not swap what an
	// installed version is (apps have no artifact and record none).
	if in.SHA256 != "" && in.Type != TypeApp {
		if a, ok := t.ver.ArtifactFor(platform); !ok || a.SHA256 != in.SHA256 {
			fail(ErrorArtifactChanged)
			return
		}
	}
	sum, err := i.put(ctx, func(string) {}, t, false)
	if err != nil {
		failErr(err)
		return
	}
	// The previous version's files are gone as well.
	in.PreviousVersion, in.PreviousSHA256, in.SHA256, in.State, in.Error = "", "", sum, StateInstalled, ""
	if err := i.saveInstalled(context.WithoutCancel(ctx), in); err != nil {
		failErr(err)
		return
	}
	i.audit(ctx, restoreActor, ActionReinstall, in.Type, in.PackageID, map[string]any{"source": in.SourceID, "version": in.Version})
	slog.Info("market: package reinstalled", "type", in.Type, "id", in.PackageID, "version", in.Version)
}
