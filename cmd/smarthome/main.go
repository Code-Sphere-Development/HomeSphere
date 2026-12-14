// Command smarthome is the smart-home platform core.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"smarthome/internal/app"
	"smarthome/internal/applog"
	"smarthome/internal/backup"
	"smarthome/internal/market"
	"smarthome/internal/paths"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	switch os.Args[1] {
	case "serve":
		err := serve(os.Args[2:])
		if errors.Is(err, app.ErrRestart) {
			// A restart was requested (a staged restore, or an administrator):
			// the restart policy starts the core again, which applies a
			// staged restore.
			os.Exit(backup.ExitRestart)
		}
		if err != nil {
			slog.Error("serve failed", "err", err)
			os.Exit(1)
		}
	case "unlock":
		if err := unlock(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "unlock failed:", err)
			os.Exit(1)
		}
	case "restore":
		if err := restore(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "restore failed:", err)
			os.Exit(1)
		}
	case "export":
		if err := export(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "export failed:", err)
			os.Exit(1)
		}
	case "import":
		if err := importConfig(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "import failed:", err)
			os.Exit(1)
		}
	case "market":
		os.Exit(market.RunCLI(os.Args[2:], os.Stdout, os.Stderr, os.Getenv, http.DefaultClient))
	case "launcher":
		if err := runLauncher(os.Args[2:]); err != nil {
			slog.Error("launcher failed", "err", err)
			os.Exit(1)
		}
	default:
		usage()
		os.Exit(2)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: smarthome serve [--data-dir DIR] [--listen ADDR] [--plugin-dir DIR]... [--dev]")
	fmt.Fprintln(os.Stderr, "       smarthome unlock [--data-dir DIR] USERNAME (lift an account lock, e.g. of the last admin)")
	fmt.Fprintln(os.Stderr, "       smarthome restore [--data-dir DIR] FILE (check a backup and restore it at the next start)")
	fmt.Fprintln(os.Stderr, "       smarthome export [--data-dir DIR] [--plugin-dir DIR]... DIR (write the configuration as YAML, without secrets)")
	fmt.Fprintln(os.Stderr, "       smarthome import [--data-dir DIR] [--plugin-dir DIR]... [--dry-run] DIR (apply exported YAML; stop the server first)")
	fmt.Fprintln(os.Stderr, "       smarthome market keygen|pack|index|sign|verify (publisher tools of a marketplace source; see `smarthome market`)")
	fmt.Fprintln(os.Stderr, "       smarthome launcher (started by serve; not for direct use)")
}

// unlock lifts the account lock of a user (app.Unlock). It must run as the
// user owning the database, so that SQLite files it may create (-wal,
// -shm) stay readable for the core.
func unlock(args []string) error {
	dataDir, username, err := parseUnlockArgs(args)
	if err != nil {
		usage()
		return err
	}
	layout, err := offlineLayout(dataDir, true)
	if err != nil {
		return err
	}
	if err := app.Unlock(context.Background(), layout, username); err != nil {
		return err
	}
	fmt.Printf("account %q unlocked\n", username)
	return nil
}

// parseUnlockArgs reads "[--data-dir DIR] USERNAME" with the flag before
// or after the username.
func parseUnlockArgs(args []string) (dataDir, username string, err error) {
	o, err := parseOfflineArgs("unlock", args, false, false)
	return o.dataDir, o.arg, err
}

// offlineArgs are the arguments of an offline command.
type offlineArgs struct {
	dataDir    string
	arg        string
	dryRun     bool
	pluginDirs []string // absolute; ./plugins if none given
}

// parseOfflineArgs reads "[--data-dir DIR] [--plugin-dir DIR]... [--dry-run]
// ARG" of an offline command, flags before or after the argument (the flag
// package stops at the first non-flag); --dry-run only if allowDryRun,
// --plugin-dir only if allowPluginDirs.
func parseOfflineArgs(cmd string, args []string, allowDryRun, allowPluginDirs bool) (offlineArgs, error) {
	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	dir := fs.String("data-dir", "./data", "data directory")
	var dry *bool
	if allowDryRun {
		dry = fs.Bool("dry-run", false, "only show the changes")
	}
	var pluginDirs stringList
	if allowPluginDirs {
		fs.Var(&pluginDirs, "plugin-dir", "plugin directory, repeatable (default ./plugins)")
	}
	if err := fs.Parse(args); err != nil {
		return offlineArgs{}, err
	}
	if fs.NArg() == 0 {
		return offlineArgs{}, fmt.Errorf("%s: argument required", cmd)
	}
	o := offlineArgs{arg: fs.Arg(0)}
	if err := fs.Parse(fs.Args()[1:]); err != nil {
		return offlineArgs{}, err
	}
	if fs.NArg() != 0 {
		return offlineArgs{}, fmt.Errorf("%s: exactly one argument required", cmd)
	}
	o.dataDir, o.dryRun = *dir, dry != nil && *dry
	if allowPluginDirs {
		if len(pluginDirs) == 0 {
			pluginDirs = stringList{"./plugins"}
		}
		abs, err := pluginDirs.abs()
		if err != nil {
			return offlineArgs{}, err
		}
		o.pluginDirs = abs
	}
	return o, nil
}

// offlineLayout resolves the data directory of an offline command and
// checks that it runs as the user owning the database (or, without one,
// core/), so that files it creates stay readable for the core.
func offlineLayout(dataDir string, needDB bool) (paths.Layout, error) {
	data, err := filepath.Abs(dataDir)
	if err != nil {
		return paths.Layout{}, err
	}
	layout := paths.New(data)
	if needDB {
		err = checkDBOwner(layout.DB())
	} else {
		err = checkOwnDir(layout.Core())
	}
	if err != nil {
		return paths.Layout{}, err
	}
	syscall.Umask(0o077)
	return layout, nil
}

// restore checks a backup file and stages it; the server applies it at
// its next start (a running one keeps running until restarted).
func restore(args []string) error {
	o, err := parseOfflineArgs("restore", args, false, false)
	if err != nil {
		usage()
		return err
	}
	file := o.arg
	layout, err := offlineLayout(o.dataDir, false)
	if err != nil {
		return err
	}
	if err := app.StageRestore(layout, file); err != nil {
		return err
	}
	fmt.Printf("backup %s staged; it is restored at the next start of the server (the current database is kept in %s)\n",
		file, layout.Backups())
	return nil
}

// export writes the configuration as YAML files into a directory.
func export(args []string) error {
	o, err := parseOfflineArgs("export", args, false, true)
	if err != nil {
		usage()
		return err
	}
	dir := o.arg
	layout, err := offlineLayout(o.dataDir, true)
	if err != nil {
		return err
	}
	if err := app.Export(context.Background(), layout, o.pluginDirs, dir); err != nil {
		return err
	}
	fmt.Printf("configuration exported to %s\n", dir)
	return nil
}

// importConfig applies exported YAML files and prints the changes.
func importConfig(args []string) error {
	o, err := parseOfflineArgs("import", args, true, true)
	if err != nil {
		usage()
		return err
	}
	dryRun := o.dryRun
	layout, err := offlineLayout(o.dataDir, true)
	if err != nil {
		return err
	}
	if !dryRun {
		// Applying while the server runs would bypass its caches and
		// events; a dry run only reads.
		release, err := acquireServeLock(layout)
		if err != nil {
			return err
		}
		defer release()
	}
	changes, err := app.Import(context.Background(), layout, o.pluginDirs, o.arg, dryRun)
	if err != nil {
		return err
	}
	for _, c := range changes {
		if c.Action != backup.ActionUnchanged {
			fmt.Printf("%-9s %-10s %s %s\n", c.Action, c.Kind, c.ID, c.Reason)
		}
	}
	n := backup.Summarize(changes)
	verb := "applied"
	if dryRun {
		verb = "dry run, nothing applied"
	}
	fmt.Printf("%d created, %d updated, %d unchanged, %d skipped (%s)\n",
		n[backup.ActionCreate], n[backup.ActionUpdate], n[backup.ActionUnchanged], n[backup.ActionSkipped], verb)
	return nil
}

func serve(args []string) error {
	// Warnings and errors are kept in the database (Verwaltung > System >
	// Fehlerprotokoll); until it is open they wait in the sink's buffer.
	appLog := applog.NewSink()
	slog.SetDefault(slog.New(applog.NewHandler(slog.NewTextHandler(os.Stderr, nil), appLog)))
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	dataDir := fs.String("data-dir", "./data", "data directory")
	listen := fs.String("listen", ":8080", "listen address")
	dev := fs.Bool("dev", false, "development mode (no launcher, isolation off)")
	var pluginDirs stringList
	fs.Var(&pluginDirs, "plugin-dir", "plugin directory, repeatable (default ./plugins)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if len(pluginDirs) == 0 {
		pluginDirs = stringList{"./plugins"}
	}
	data, err := filepath.Abs(*dataDir)
	if err != nil {
		return err
	}
	dirs, err := pluginDirs.abs()
	if err != nil {
		return err
	}
	syscall.Umask(0o077) // everything the core creates is private
	layout := paths.New(data)
	if err := refuseLegacyLayout(layout); err != nil {
		return err
	}
	// As root on Linux this forks the launcher and drops to the core user;
	// everything below runs (and creates files) as that user.
	pl, err := startPluginLauncher(layout, dirs, *dev)
	if err != nil {
		return err
	}
	defer pl.stop()
	if err := hardenCoreDir(layout); err != nil {
		return err
	}
	// Held until serve returns (and by the kernel until the process ends):
	// "smarthome import" refuses to apply changes meanwhile.
	release, err := acquireServeLock(layout)
	if err != nil {
		return err
	}
	defer release()
	a, err := app.New(app.Config{Layout: layout, Listen: *listen, PluginDirs: dirs, Dev: *dev, Launcher: pl.launcher, AppLog: appLog})
	if err != nil {
		return err
	}
	if err := hardenDBFiles(layout.DB()); err != nil {
		a.Close()
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	return a.Run(ctx)
}
