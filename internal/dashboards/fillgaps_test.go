package dashboards

import (
	"context"
	"testing"
)

func TestFillGapsDefaultsToTrueAndPatches(t *testing.T) {
	f, d, _ := bgFixture(t)
	ctx := context.Background()
	if !d.FillGaps {
		t.Fatal("new dashboard: FillGaps should default to true")
	}
	off := false
	got, err := f.svc.Update(ctx, d.ID, Patch{FillGaps: &off})
	if err != nil || got.FillGaps {
		t.Fatalf("patch false: %v %v", got.FillGaps, err)
	}
	title := "Neu"
	got, err = f.svc.Update(ctx, d.ID, Patch{Title: &title})
	if err != nil || got.FillGaps {
		t.Fatalf("unrelated patch changed it: %v %v", got.FillGaps, err)
	}
	on := true
	got, err = f.svc.Update(ctx, d.ID, Patch{FillGaps: &on})
	if err != nil || !got.FillGaps {
		t.Fatalf("patch true: %v %v", got.FillGaps, err)
	}
}
