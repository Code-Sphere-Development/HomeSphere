package pluginpkg

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// CheckTree prüft einen entpackten Baum, ohne Links zu folgen: erlaubt sind nur
// reguläre Dateien und Verzeichnisse, dazu gelten die Grenzen für Einträge
// (Nachfahren der Wurzel), Gesamtgröße und Namenslänge je Pfadsegment.
func CheckTree(root string, l Limits) error {
	fi, err := os.Lstat(root)
	if err != nil {
		return fmt.Errorf("stat root: %w", err)
	}
	if !fi.IsDir() {
		return unsafef("root %q is not a directory", root)
	}
	var count int
	var total int64
	return filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path == root {
			return nil
		}
		count++
		if count > l.MaxEntries {
			return unsafef("more than %d entries", l.MaxEntries)
		}
		if len(d.Name()) > l.MaxName {
			return unsafef("name longer than %d bytes: %q", l.MaxName, d.Name())
		}
		switch {
		case d.IsDir():
		case d.Type().IsRegular():
			info, err := d.Info()
			if err != nil {
				return err
			}
			total += info.Size()
			if total > l.MaxUnpacked {
				return unsafef("unpacked size exceeds %d bytes", l.MaxUnpacked)
			}
		default:
			return unsafef("%q is not a regular file or directory (%s)", d.Name(), d.Type())
		}
		return nil
	})
}
