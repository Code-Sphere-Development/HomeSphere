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
	_, rootDev, haveDev := fileIdentity(fi)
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
		if !d.IsDir() && !d.Type().IsRegular() {
			return unsafef("%q is not a regular file or directory (%s)", d.Name(), d.Type())
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		nlink, dev, ok := fileIdentity(info)
		if ok && haveDev && dev != rootDev {
			return unsafef("%q is on a different device (mount point)", d.Name())
		}
		if d.Type().IsRegular() {
			if ok && nlink != 1 {
				return unsafef("%q is a hardlink (link count %d)", d.Name(), nlink)
			}
			total += info.Size()
			if total > l.MaxUnpacked {
				return unsafef("unpacked size exceeds %d bytes", l.MaxUnpacked)
			}
		}
		return nil
	})
}
