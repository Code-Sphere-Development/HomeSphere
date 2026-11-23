package market

import (
	"context"
	"errors"
	"log/slog"

	"smarthome/internal/audit"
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
// other failures leave it failed with their message. Failed rows (an
// incomplete removal among them) are left alone. Plugins keep their stored configuration and
// enabled flag. Called once at start, after the sources and the plugin
// host are up and before jobs are accepted (ErrBusy otherwise).
func (i *Installer) Restore(ctx context.Context) error {
	if err := i.acquire(); err != nil {
		return err
	}
	defer i.release()
	i.takeStaged().discard(i.d.StagingDir)
	rows, err := i.d.Sources.ListInstalled(ctx)
	if err != nil {
		return err
	}
	changed := false
	for _, in := range rows {
		if in.State != StateInstalled || !i.supports(in.Type) {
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
		i.reinstall(ctx, in)
	}
	if changed {
		i.notify()
	}
	return nil
}

// reinstall puts the stored version of a missing package back and
// records the outcome.
func (i *Installer) reinstall(ctx context.Context, in Installed) {
	fail := func(msg string) {
		slog.Warn("market: reinstall failed", "type", in.Type, "id", in.PackageID, "version", in.Version, "err", msg)
		i.logDB(i.setInstalledState(ctx, in.Type, in.PackageID, StateFailed, msg))
	}
	src, err := i.d.Sources.Get(ctx, in.SourceID)
	if err != nil {
		fail(err.Error())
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
		fail(err.Error())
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
		fail(err.Error())
		return
	}
	// The previous version's files are gone as well.
	in.PreviousVersion, in.SHA256, in.State, in.Error = "", sum, StateInstalled, ""
	if err := i.saveInstalled(ctx, in); err != nil {
		fail(err.Error())
		return
	}
	i.audit(ctx, restoreActor, ActionReinstall, in.Type, in.PackageID, map[string]any{"source": in.SourceID, "version": in.Version})
	slog.Info("market: package reinstalled", "type", in.Type, "id", in.PackageID, "version", in.Version)
}
