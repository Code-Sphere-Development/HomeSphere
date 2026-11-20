package app

import (
	"context"
	"errors"
	"fmt"
	"os"

	"smarthome/internal/audit"
	"smarthome/internal/backup"
	"smarthome/internal/paths"
	"smarthome/internal/plugins"
	"smarthome/internal/secrets"
	"smarthome/internal/store"
)

// openCurrent opens the existing database below layout for an offline
// command; its schema must be the one of this version (the server
// migrates, these commands do not).
func openCurrent(ctx context.Context, layout paths.Layout, cmd string) (*store.DB, error) {
	if _, err := os.Stat(layout.DB()); err != nil {
		return nil, fmt.Errorf("%s: database %s: %w", cmd, layout.DB(), err)
	}
	db, err := store.Open(layout.DB())
	if err != nil {
		return nil, err
	}
	switch err := store.CheckSchema(ctx, db); {
	case err == nil:
		return db, nil
	case errors.Is(err, store.ErrSchemaOutdated):
		db.Close()
		return nil, fmt.Errorf("%s: the database is from an older version; start the server once to migrate it", cmd)
	default:
		db.Close()
		return nil, fmt.Errorf("%s: %w", cmd, err)
	}
}

// Export writes the configuration below layout as YAML files into dir
// ("smarthome export"); see backup.Service.Export. The manifests in
// pluginDirs name the plugins' secret fields. It is audited as the system.
func Export(ctx context.Context, layout paths.Layout, pluginDirs []string, dir string) error {
	db, err := openCurrent(ctx, layout, "export")
	if err != nil {
		return err
	}
	defer db.Close()
	codec := plugins.NewConfigCodec(plugins.Discover(pluginDirs), nil)
	b, err := backup.New(backup.Config{DB: db, Layout: layout, Settings: newSettings(db), Plugins: codec}).Export(ctx)
	if err != nil {
		return err
	}
	if err := b.WriteDir(dir); err != nil {
		return err
	}
	e := audit.AdminEntry(audit.Actor{Kind: "system", Name: "smarthome export"}, "config.export", "config", "", "",
		map[string]any{"via": "cli"})
	return audit.New(db).Record(ctx, e)
}

// Import applies the YAML files of dir to the database below layout
// ("smarthome import"); see backup.Service.Import. A dry run only returns
// the changes. Plugin configurations are checked against the manifests in
// pluginDirs (the server's --plugin-dir) and their secrets sealed with the
// secret key. Meant for a stopped server: a running one does not notice
// imported settings and plugin configuration until it is restarted (the
// API import, POST /api/v1/admin/import, applies them at once). An import
// is audited as the system.
func Import(ctx context.Context, layout paths.Layout, pluginDirs []string, dir string, dryRun bool) ([]backup.Change, error) {
	b, err := backup.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	db, err := openCurrent(ctx, layout, "import")
	if err != nil {
		return nil, err
	}
	defer db.Close()
	box, err := secrets.LoadOrCreate(layout.SecretKey())
	if err != nil {
		return nil, err
	}
	codec := plugins.NewConfigCodec(plugins.Discover(pluginDirs), box)
	changes, err := backup.New(backup.Config{DB: db, Layout: layout, Settings: newSettings(db), Plugins: codec}).
		Import(ctx, b, backup.ImportOptions{DryRun: dryRun})
	if err != nil || dryRun {
		return changes, err
	}
	e := audit.AdminEntry(audit.Actor{Kind: "system", Name: "smarthome import"}, "config.import", "config", "", "",
		map[string]any{"via": "cli", "changes": backup.Summarize(changes)})
	return changes, audit.New(db).Record(ctx, e)
}

// StageRestore checks the backup file and stages it for restore at the
// next start of the server ("smarthome restore"); see
// backup.ApplyPendingRestore.
func StageRestore(layout paths.Layout, file string) error {
	f, err := os.Open(file)
	if err != nil {
		return fmt.Errorf("restore: %w", err)
	}
	defer f.Close()
	return backup.New(backup.Config{Layout: layout}).StageUpload(f)
}
