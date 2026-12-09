package dashboards

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

var pngBytes = append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte{0}, 32)...)

func bgFixture(t *testing.T) (*fixture, Dashboard, string) {
	t.Helper()
	f := newFixture(t)
	dir := filepath.Join(t.TempDir(), "core", "dashboards", "backgrounds")
	f.svc.SetBackgroundDir(dir)
	d, err := f.svc.Create(context.Background(), NewDashboard{Title: "Haus"})
	if err != nil {
		t.Fatal(err)
	}
	return f, d, dir
}

func TestBackgroundDefaultsToNone(t *testing.T) {
	_, d, _ := bgFixture(t)
	if d.Background.Kind != BackgroundNone {
		t.Fatalf("default: %+v", d.Background)
	}
}

func TestBackgroundAuroraPresetIsValid(t *testing.T) {
	if err := ValidateBackground(Background{Kind: BackgroundPreset, Preset: "aurora"}, false); err != nil {
		t.Fatalf("aurora preset refused: %v", err)
	}
}

func TestBackgroundPresetValidation(t *testing.T) {
	f, d, _ := bgFixture(t)
	ctx := context.Background()
	got, err := f.svc.Update(ctx, d.ID, Patch{Background: &Background{Kind: BackgroundPreset, Preset: "ocean"}})
	if err != nil || got.Background != (Background{Kind: BackgroundPreset, Preset: "ocean"}) {
		t.Fatalf("preset: %+v %v", got.Background, err)
	}
	for _, b := range []Background{
		{Kind: BackgroundPreset, Preset: "neon"},
		{Kind: BackgroundPreset},
		{Kind: "gif"},
		{Kind: BackgroundImage, Dim: 40}, // no image yet
	} {
		if _, err := f.svc.Update(ctx, d.ID, Patch{Background: &b}); !errors.Is(err, ErrInvalid) {
			t.Errorf("%+v: %v", b, err)
		}
	}
}

func TestBackgroundImageStoreAndDim(t *testing.T) {
	f, d, dir := bgFixture(t)
	ctx := context.Background()
	got, err := f.svc.SetBackgroundImage(ctx, d.ID, pngBytes)
	if err != nil || got.Background != (Background{Kind: BackgroundImage, Dim: 40}) {
		t.Fatalf("put: %+v %v", got.Background, err)
	}
	fi, err := os.Stat(filepath.Join(dir, d.ID))
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("file: %v %v", fi, err)
	}
	if di, _ := os.Stat(dir); di.Mode().Perm() != 0o700 {
		t.Fatalf("dir mode %v", di.Mode().Perm())
	}
	for _, dim := range []int{0, 80} {
		if _, err := f.svc.Update(ctx, d.ID, Patch{Background: &Background{Kind: BackgroundImage, Dim: dim}}); err != nil {
			t.Fatalf("dim %d: %v", dim, err)
		}
	}
	for _, dim := range []int{85, -10, 90} {
		if _, err := f.svc.Update(ctx, d.ID, Patch{Background: &Background{Kind: BackgroundImage, Dim: dim}}); !errors.Is(err, ErrInvalid) {
			t.Fatalf("dim %d: %v", dim, err)
		}
	}
	// A replacement keeps the chosen dim.
	if got, err = f.svc.SetBackgroundImage(ctx, d.ID, pngBytes); err != nil || got.Background.Dim != 80 {
		t.Fatalf("replace: %+v %v", got.Background, err)
	}
	img, err := f.svc.BackgroundImage(ctx, d.ID)
	if err != nil || img.ContentType != "image/png" || !bytes.Equal(img.Data, pngBytes) || img.Hash == "" {
		t.Fatalf("read: %+v %v", img, err)
	}
}

func TestBackgroundImageRefusals(t *testing.T) {
	f, d, _ := bgFixture(t)
	ctx := context.Background()
	if _, err := f.svc.SetBackgroundImage(ctx, d.ID, []byte(`<svg xmlns="http://www.w3.org/2000/svg"></svg>`)); !errors.Is(err, ErrImageType) {
		t.Fatalf("svg: %v", err)
	}
	big := append(append([]byte{}, pngBytes...), make([]byte, MaxBackgroundBytes)...)
	if _, err := f.svc.SetBackgroundImage(ctx, d.ID, big); !errors.Is(err, ErrImageTooLarge) {
		t.Fatalf("big: %v", err)
	}
	if _, err := f.svc.SetBackgroundImage(ctx, "gibts-nicht", pngBytes); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing: %v", err)
	}
}

func TestBackgroundImageDeleteAndDashboardDelete(t *testing.T) {
	f, d, dir := bgFixture(t)
	ctx := context.Background()
	if _, err := f.svc.SetBackgroundImage(ctx, d.ID, pngBytes); err != nil {
		t.Fatal(err)
	}
	got, err := f.svc.DeleteBackgroundImage(ctx, d.ID)
	if err != nil || got.Background.Kind != BackgroundNone {
		t.Fatalf("delete: %+v %v", got.Background, err)
	}
	if _, err := os.Stat(filepath.Join(dir, d.ID)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("file stays: %v", err)
	}
	if _, err := f.svc.SetBackgroundImage(ctx, d.ID, pngBytes); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.Delete(ctx, d.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, d.ID)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("file survives the dashboard: %v", err)
	}
}

func TestBackgroundDeleteKeepsPreset(t *testing.T) {
	f, d, _ := bgFixture(t)
	ctx := context.Background()
	if _, err := f.svc.SetBackgroundImage(ctx, d.ID, pngBytes); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Update(ctx, d.ID, Patch{Background: &Background{Kind: BackgroundPreset, Preset: "sand"}}); err != nil {
		t.Fatal(err)
	}
	got, err := f.svc.DeleteBackgroundImage(ctx, d.ID)
	if err != nil || got.Background.Kind != BackgroundPreset {
		t.Fatalf("%+v %v", got.Background, err)
	}
}

// A replacement of the same size within the file system's mtime
// granularity must still change the hash (the ?v= of the image url).
func TestBackgroundImageHashSameSizeReplacement(t *testing.T) {
	f, d, dir := bgFixture(t)
	ctx := context.Background()
	other := append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte{1}, 32)...)
	p := filepath.Join(dir, d.ID)
	if _, err := f.svc.SetBackgroundImage(ctx, d.ID, pngBytes); err != nil {
		t.Fatal(err)
	}
	first := f.svc.BackgroundImageHash(ctx, d.ID)
	fi, err := os.Stat(p)
	if err != nil || first == "" {
		t.Fatalf("first: %q %v", first, err)
	}
	if _, err := f.svc.SetBackgroundImage(ctx, d.ID, other); err != nil {
		t.Fatal(err)
	}
	// Same size, same mtime as the first file (coarse timestamps).
	if err := os.Chtimes(p, fi.ModTime(), fi.ModTime()); err != nil {
		t.Fatal(err)
	}
	second := f.svc.BackgroundImageHash(ctx, d.ID)
	if second == "" || second == first {
		t.Fatalf("hash after replacement: %q (first %q)", second, first)
	}
	// Removed and stored again: same story.
	if _, err := f.svc.DeleteBackgroundImage(ctx, d.ID); err != nil {
		t.Fatal(err)
	}
	if got := f.svc.BackgroundImageHash(ctx, d.ID); got != "" {
		t.Fatalf("hash without image: %q", got)
	}
	if _, err := f.svc.SetBackgroundImage(ctx, d.ID, pngBytes); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(p, fi.ModTime(), fi.ModTime()); err != nil {
		t.Fatal(err)
	}
	if got := f.svc.BackgroundImageHash(ctx, d.ID); got != first {
		t.Fatalf("hash after re-upload: %q, want %q", got, first)
	}
}
