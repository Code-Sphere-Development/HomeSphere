package pluginpkg

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
)

type ent struct {
	h    tar.Header
	body string
}

func file(name, body string) ent {
	return ent{h: tar.Header{Name: name, Typeflag: tar.TypeReg, Mode: 0o777, Size: int64(len(body))}, body: body}
}
func dir(name string) ent { return ent{h: tar.Header{Name: name, Typeflag: tar.TypeDir, Mode: 0o700}} }

func build(t *testing.T, es ...ent) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, e := range es {
		if err := tw.WriteHeader(&e.h); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(e.body)); err != nil {
			t.Fatal(err)
		}
	}
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

func extract(t *testing.T, l Limits, es ...ent) (string, error) {
	t.Helper()
	dst := filepath.Join(t.TempDir(), "dst")
	if err := os.Mkdir(dst, 0o700); err != nil {
		t.Fatal(err)
	}
	return dst, ExtractTarGz(bytes.NewReader(build(t, es...)), dst, l)
}

func wantUnsafe(t *testing.T, err error) {
	t.Helper()
	if !errors.Is(err, ErrUnsafe) {
		t.Fatalf("want ErrUnsafe, got %v", err)
	}
}

func TestExtractOK(t *testing.T) {
	dst, err := extract(t, PluginLimits,
		dir("./"), dir("a/"), file("a/b/c.txt", "hi"), file("manifest.json", "{}"))
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dst, "a/b/c.txt"))
	if err != nil || string(b) != "hi" {
		t.Fatalf("content %q %v", b, err)
	}
	for p, want := range map[string]os.FileMode{"a": 0o755, "a/b": 0o755, "a/b/c.txt": 0o644, "manifest.json": 0o644} {
		fi, err := os.Stat(filepath.Join(dst, p))
		if err != nil {
			t.Fatal(err)
		}
		if fi.Mode().Perm() != want {
			t.Errorf("%s mode %v want %v", p, fi.Mode().Perm(), want)
		}
	}
	if err := CheckTree(dst, PluginLimits); err != nil {
		t.Fatal(err)
	}
}

func TestExtractRejectsTraversal(t *testing.T) {
	for _, n := range []string{"../x", "a/../../x", "a/..", "a//b"} {
		dst, err := extract(t, PluginLimits, file(n, "x"))
		wantUnsafe(t, err)
		if _, e := os.Stat(filepath.Join(filepath.Dir(dst), "x")); e == nil {
			t.Fatalf("%s escaped", n)
		}
	}
}

func TestExtractRejectsAbsolute(t *testing.T) {
	_, err := extract(t, PluginLimits, file("/etc/x", "x"))
	wantUnsafe(t, err)
}

func TestExtractRejectsSymlink(t *testing.T) {
	_, err := extract(t, PluginLimits, ent{h: tar.Header{Name: "l", Typeflag: tar.TypeSymlink, Linkname: "/etc"}})
	wantUnsafe(t, err)
}

func TestExtractRejectsHardlink(t *testing.T) {
	_, err := extract(t, PluginLimits, file("a", "x"), ent{h: tar.Header{Name: "l", Typeflag: tar.TypeLink, Linkname: "a"}})
	wantUnsafe(t, err)
}

func TestExtractRejectsDevice(t *testing.T) {
	_, err := extract(t, PluginLimits, ent{h: tar.Header{Name: "d", Typeflag: tar.TypeChar, Devmajor: 1, Devminor: 3}})
	wantUnsafe(t, err)
}

func TestExtractRejectsTooManyEntries(t *testing.T) {
	l := PluginLimits
	l.MaxEntries = 2
	_, err := extract(t, l, file("a", ""), file("b", ""), file("c", ""))
	wantUnsafe(t, err)
}

func TestExtractRejectsUnpackedSize(t *testing.T) {
	l := PluginLimits
	l.MaxUnpacked = 1000
	_, err := extract(t, l, file("a", strings.Repeat("x", 600)), file("b", strings.Repeat("y", 600)))
	wantUnsafe(t, err)
	if _, err := extract(t, l, file("a", strings.Repeat("x", 500)), file("b", strings.Repeat("y", 500))); err != nil {
		t.Fatalf("exactly at limit must pass: %v", err)
	}
}

func TestExtractRejectsPackedSize(t *testing.T) {
	data := build(t, file("a", "hello"))
	dst := t.TempDir()
	l := PluginLimits
	l.MaxPacked = int64(len(data)) - 1
	wantUnsafe(t, ExtractTarGz(bytes.NewReader(data), dst, l))
}

func TestExtractRejectsLongName(t *testing.T) {
	_, err := extract(t, PluginLimits, file("a/"+strings.Repeat("n", 256), "x"))
	wantUnsafe(t, err)
	if _, err := extract(t, PluginLimits, file(strings.Repeat("n", 255), "x")); err != nil {
		t.Fatal(err)
	}
}

func TestExtractRejectsDuplicate(t *testing.T) {
	_, err := extract(t, PluginLimits, file("a", "1"), file("./a", "2"))
	wantUnsafe(t, err)
}

func TestExtractNeedsEmptyDst(t *testing.T) {
	dst := t.TempDir()
	os.WriteFile(filepath.Join(dst, "x"), nil, 0o600)
	wantUnsafe(t, ExtractTarGz(bytes.NewReader(build(t, file("a", ""))), dst, PluginLimits))
	if err := ExtractTarGz(bytes.NewReader(nil), filepath.Join(dst, "missing"), PluginLimits); err == nil {
		t.Fatal("missing dst must fail")
	}
}

func TestExtractRejectsGarbage(t *testing.T) {
	wantUnsafe(t, ExtractTarGz(strings.NewReader("not gzip"), t.TempDir(), PluginLimits))
}

func TestCheckTreeRejectsSymlink(t *testing.T) {
	d := t.TempDir()
	os.WriteFile(filepath.Join(d, "f"), []byte("x"), 0o644)
	if err := os.Symlink("/etc", filepath.Join(d, "l")); err != nil {
		t.Skip(err)
	}
	wantUnsafe(t, CheckTree(d, PluginLimits))
}

func TestCheckTreeRejectsFifo(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no fifo")
	}
	d := t.TempDir()
	if err := syscall.Mkfifo(filepath.Join(d, "p"), 0o600); err != nil {
		t.Skip(err)
	}
	wantUnsafe(t, CheckTree(d, PluginLimits))
}

func TestCheckTreeLimits(t *testing.T) {
	d := t.TempDir()
	os.Mkdir(filepath.Join(d, "s"), 0o755)
	os.WriteFile(filepath.Join(d, "s", "a"), []byte("12345"), 0o644)
	if err := CheckTree(d, PluginLimits); err != nil {
		t.Fatal(err)
	}
	wantUnsafe(t, CheckTree(d, Limits{MaxUnpacked: 4, MaxEntries: 10, MaxName: 10}))
	wantUnsafe(t, CheckTree(d, Limits{MaxUnpacked: 100, MaxEntries: 1, MaxName: 10}))
	wantUnsafe(t, CheckTree(d, Limits{MaxUnpacked: 100, MaxEntries: 10, MaxName: 0}))
	// Wurzel als Symlink wird abgelehnt (kein Folgen).
	ln := filepath.Join(t.TempDir(), "ln")
	if err := os.Symlink(d, ln); err == nil {
		wantUnsafe(t, CheckTree(ln, PluginLimits))
	}
}

func TestCheckTreeRejectsHardlink(t *testing.T) {
	d := t.TempDir()
	os.WriteFile(filepath.Join(d, "a"), []byte("x"), 0o644)
	if err := os.Link(filepath.Join(d, "a"), filepath.Join(d, "b")); err != nil {
		t.Skip(err)
	}
	wantUnsafe(t, CheckTree(d, PluginLimits))
}

func TestExtractCountsImplicitDirs(t *testing.T) {
	l := PluginLimits
	l.MaxEntries = 2
	_, err := extract(t, l, file("a/b/c", "x"))
	wantUnsafe(t, err)
	l.MaxEntries = 3
	if _, err := extract(t, l, file("a/b/c", "x")); err != nil {
		t.Fatal(err)
	}
}

func TestExtractRejectsImplicitThenExplicitDir(t *testing.T) {
	_, err := extract(t, PluginLimits, file("a/f", "x"), dir("a/"))
	wantUnsafe(t, err)
}

func TestExtractRejectsLongPath(t *testing.T) {
	_, err := extract(t, PluginLimits, file(strings.Repeat("a/", 2100)+"f", "x"))
	wantUnsafe(t, err)
}
