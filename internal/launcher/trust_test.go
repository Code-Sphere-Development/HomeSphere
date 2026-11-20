package launcher

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// pluginTree creates a plugin directory with a manifest and an executable.
func pluginTree(t *testing.T) string {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(base, "p")
	if err := os.MkdirAll(filepath.Join(dir, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "plugin.yaml"), []byte("id: x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "bin", "run"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestTrustedExecutableRefusesNonRootOwner(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("files created as root are root-owned")
	}
	dir := pluginTree(t)
	if _, err := TrustedExecutable(dir, "plugin.yaml", "bin/run"); err == nil || !strings.Contains(err.Error(), "owned by root") {
		t.Fatalf("err = %v, want refusal of a plugin directory not owned by root", err)
	}
}

func TestTrustedExecutableAsRoot(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root (run with make test-linux)")
	}
	t.Run("ok", func(t *testing.T) {
		dir := pluginTree(t)
		exe, err := TrustedExecutable(dir, "plugin.yaml", "bin/run")
		if err != nil || exe != filepath.Join(dir, "bin", "run") {
			t.Fatalf("exe = %q, %v", exe, err)
		}
	})
	t.Run("symlink inside", func(t *testing.T) {
		dir := pluginTree(t)
		if err := os.Symlink("bin/run", filepath.Join(dir, "link")); err != nil {
			t.Fatal(err)
		}
		exe, err := TrustedExecutable(dir, "plugin.yaml", "link")
		if err != nil || exe != filepath.Join(dir, "bin", "run") {
			t.Fatalf("exe = %q, %v", exe, err)
		}
	})
	for name, tamper := range map[string]func(t *testing.T, dir string){
		"writable executable": func(t *testing.T, dir string) { chmod(t, filepath.Join(dir, "bin", "run"), 0o777) },
		"setuid executable":   func(t *testing.T, dir string) { chmod(t, filepath.Join(dir, "bin", "run"), 0o755|os.ModeSetuid) },
		"setgid executable":   func(t *testing.T, dir string) { chmod(t, filepath.Join(dir, "bin", "run"), 0o755|os.ModeSetgid) },
		"writable manifest":   func(t *testing.T, dir string) { chmod(t, filepath.Join(dir, "plugin.yaml"), 0o666) },
		"writable dir":        func(t *testing.T, dir string) { chmod(t, dir, 0o777) },
		"writable bin dir":    func(t *testing.T, dir string) { chmod(t, filepath.Join(dir, "bin"), 0o775) },
		"foreign executable": func(t *testing.T, dir string) {
			if err := os.Chown(filepath.Join(dir, "bin", "run"), 10000, 10000); err != nil {
				t.Fatal(err)
			}
		},
		"symlink outside": func(t *testing.T, dir string) {
			outside := filepath.Join(filepath.Dir(dir), "outside")
			if err := os.WriteFile(outside, nil, 0o755); err != nil {
				t.Fatal(err)
			}
			os.Remove(filepath.Join(dir, "bin", "run"))
			if err := os.Symlink(outside, filepath.Join(dir, "bin", "run")); err != nil {
				t.Fatal(err)
			}
		},
		"symlinked manifest": func(t *testing.T, dir string) {
			m := filepath.Join(dir, "plugin.yaml")
			if err := os.Rename(m, m+".real"); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(m+".real", m); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir := pluginTree(t)
			tamper(t, dir)
			if exe, err := TrustedExecutable(dir, "plugin.yaml", "bin/run"); err == nil {
				t.Fatalf("accepted: %s", exe)
			}
		})
	}
}

func chmod(t *testing.T, path string, mode os.FileMode) {
	t.Helper()
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}
