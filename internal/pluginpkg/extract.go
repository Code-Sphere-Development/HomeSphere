// Package pluginpkg entpackt Plugin-Pakete (tar.gz) sicher und prüft
// entpackte Verzeichnisbäume. Das Paket ist sicherheitskritisch: der Core nutzt
// es für heruntergeladene Archive, der Launcher prüft das Staging-Verzeichnis
// des Cores mit CheckTree erneut, weil er dem Core nicht vertraut.
package pluginpkg

import (
	"archive/tar"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"
)

// ErrUnsafe wird (gewrappt) für jedes abgelehnte Archiv bzw. jeden abgelehnten
// Baum geliefert. Der Grund steht im Fehlertext (Log).
var ErrUnsafe = errors.New("unsafe plugin package")

// Limits begrenzt Größe, Eintragszahl und Namenslänge eines Pakets.
type Limits struct {
	MaxPacked, MaxUnpacked int64
	MaxEntries, MaxName    int
}

// PluginLimits sind die Grenzen für Plugin-Artefakte.
var PluginLimits = Limits{MaxPacked: 100 << 20, MaxUnpacked: 300 << 20, MaxEntries: 5000, MaxName: 255}

// maxPath begrenzt die Gesamtlänge eines Archivpfads.
const maxPath = 4096

func unsafef(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrUnsafe, fmt.Sprintf(format, args...))
}

// countingReader zählt die gelesenen Rohbytes und bricht über dem Limit ab.
type countingReader struct {
	r     io.Reader
	n     int64
	limit int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	if c.n > c.limit {
		return n, unsafef("packed size exceeds %d bytes", c.limit)
	}
	return n, err
}

// ExtractTarGz entpackt ein tar.gz nach dst (muss ein leeres, existierendes
// Verzeichnis sein). Erlaubt sind nur reguläre Dateien und Verzeichnisse.
// Geschrieben wird ausschließlich über os.Root, also nie außerhalb von dst.
// Nach einem Fehler können Teilergebnisse in dst verbleiben; der Aufrufer leert
// das Staging.
func ExtractTarGz(r io.Reader, dst string, l Limits) error {
	entries, err := os.ReadDir(dst)
	if err != nil {
		return fmt.Errorf("read destination: %w", err)
	}
	if len(entries) != 0 {
		return unsafef("destination %q is not empty", dst)
	}
	root, err := os.OpenRoot(dst)
	if err != nil {
		return fmt.Errorf("open destination: %w", err)
	}
	defer root.Close()

	raw := &countingReader{r: r, limit: l.MaxPacked}
	gz, err := gzip.NewReader(raw)
	if err != nil {
		return wrapRead(err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)

	seen := map[string]struct{}{}
	var count int
	var total int64
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return wrapRead(err)
		}
		count++
		if count > l.MaxEntries {
			return unsafef("more than %d entries", l.MaxEntries)
		}
		if hdr.Typeflag != tar.TypeReg && hdr.Typeflag != tar.TypeDir {
			return unsafef("entry %q has unsupported type %q", hdr.Name, string(hdr.Typeflag))
		}
		name, err := cleanName(hdr.Name, l.MaxName)
		if err != nil {
			return err
		}
		if name == "" { // "./" selbst
			if hdr.Typeflag == tar.TypeDir {
				continue
			}
			return unsafef("entry %q has an empty name", hdr.Name)
		}
		if _, dup := seen[name]; dup {
			return unsafef("duplicate entry %q", name)
		}
		// Jedes tatsächlich angelegte Verzeichnis zählt als Eintrag und ist
		// damit bekannt (Duplikate, MaxEntries) – auch implizite Elternpfade.
		track := func(created []string) error {
			for _, c := range created {
				if _, ok := seen[c]; !ok {
					seen[c] = struct{}{}
					if c != name {
						count++
					}
				}
			}
			if count > l.MaxEntries {
				return unsafef("more than %d entries", l.MaxEntries)
			}
			return nil
		}

		if hdr.Typeflag == tar.TypeDir {
			created, err := mkdirAll(root, name)
			if err != nil {
				return err
			}
			if err := track(created); err != nil {
				return err
			}
			continue
		}
		seen[name] = struct{}{}
		if hdr.Size < 0 || hdr.Size > l.MaxUnpacked-total {
			return unsafef("unpacked size exceeds %d bytes", l.MaxUnpacked)
		}
		if i := strings.LastIndexByte(name, '/'); i >= 0 {
			created, err := mkdirAll(root, name[:i])
			if err != nil {
				return err
			}
			if err := track(created); err != nil {
				return err
			}
		}
		n, err := writeFile(root, name, tr, l.MaxUnpacked-total)
		total += n
		if err != nil {
			return err
		}
	}
	// Rest des gzip-Streams lesen, damit Trailing-Daten das Paketlimit zählen.
	if _, err := io.Copy(io.Discard, gz); err != nil {
		return wrapRead(err)
	}
	return nil
}

func wrapRead(err error) error {
	if errors.Is(err, ErrUnsafe) {
		return err
	}
	return unsafef("invalid archive: %v", err)
}

// cleanName prüft einen Archivnamen und liefert ihn ohne führendes "./" und
// abschließenden "/". Leer bedeutet: das Wurzelverzeichnis selbst.
func cleanName(name string, maxName int) (string, error) {
	if name == "" || strings.ContainsRune(name, 0) || strings.ContainsRune(name, '\\') {
		return "", unsafef("invalid entry name %q", name)
	}
	if strings.HasPrefix(name, "/") {
		return "", unsafef("absolute entry name %q", name)
	}
	if len(name) > maxPath {
		return "", unsafef("entry name longer than %d bytes", maxPath)
	}
	var segs []string
	for i, s := range strings.Split(name, "/") {
		switch {
		case s == "..":
			return "", unsafef("entry name %q contains '..'", name)
		case s == "." && i == 0, s == "" && i == len(strings.Split(name, "/"))-1:
			// führendes "./" und abschließendes "/" sind harmlos
		case s == "" || s == ".":
			return "", unsafef("invalid entry name %q", name)
		default:
			if len(s) > maxName {
				return "", unsafef("name segment longer than %d bytes", maxName)
			}
			segs = append(segs, s)
		}
	}
	return strings.Join(segs, "/"), nil
}

// mkdirAll legt dir (relativ, bereinigt) samt Eltern mit Modus 0755 an und
// liefert die dabei neu angelegten Verzeichnisse.
func mkdirAll(root *os.Root, dir string) ([]string, error) {
	var created []string
	cur := ""
	for _, s := range strings.Split(dir, "/") {
		if cur != "" {
			cur += "/"
		}
		cur += s
		err := root.Mkdir(cur, 0o755)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return created, fmt.Errorf("create directory %q: %w", cur, err)
		}
		created = append(created, cur)
		if err := root.Chmod(cur, 0o755); err != nil {
			return created, fmt.Errorf("chmod directory %q: %w", cur, err)
		}
	}
	return created, nil
}

// writeFile schreibt höchstens limit Bytes und meldet, wie viele geschrieben
// wurden. Liefert die Quelle mehr, ist das Paket zu groß.
func writeFile(root *os.Root, name string, src io.Reader, limit int64) (int64, error) {
	f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return 0, fmt.Errorf("create file %q: %w", name, err)
	}
	n, err := io.Copy(f, io.LimitReader(src, limit+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return n, wrapRead(err)
	}
	if n > limit {
		return n, unsafef("unpacked size exceeded")
	}
	if err := root.Chmod(name, 0o644); err != nil {
		return n, fmt.Errorf("chmod file %q: %w", name, err)
	}
	return n, nil
}
