package tasks

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// recurFixture is one case shared with the web port of Next and
// Occurrences (web/src/lib/recur/fixtures, see the README there).
type recurFixture struct {
	Name string `json:"name"`
	Rule Rule   `json:"rule"`
	Next []struct {
		Due     string   `json:"due"`
		DoneOn  string   `json:"done_on"`
		Today   string   `json:"today"`
		Next    string   `json:"next"`
		Skipped []string `json:"skipped"`
	} `json:"next"`
	Occurrences []struct {
		First string   `json:"first"`
		From  string   `json:"from"`
		To    string   `json:"to"`
		Dates []string `json:"dates"`
	} `json:"occurrences"`
}

// TestRecurFixtures runs the cases the web preview of the rule editor is
// tested against, so both implementations stay identical.
func TestRecurFixtures(t *testing.T) {
	files, err := filepath.Glob("../../web/src/lib/recur/fixtures/*.json")
	if err != nil || len(files) == 0 {
		t.Fatalf("no fixtures: %v", err)
	}
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		var fx recurFixture
		if err := json.Unmarshal(raw, &fx); err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		t.Run(filepath.Base(f), func(t *testing.T) {
			if err := fx.Rule.Validate(); err != nil {
				t.Fatalf("rule: %v", err)
			}
			for _, c := range fx.Next {
				next, skipped := Next(fx.Rule, d(c.Due), d(c.DoneOn), d(c.Today))
				if next.String() != c.Next || !slices.Equal(append([]string{}, ds(skipped)...), c.Skipped) {
					t.Errorf("next(%s, %s, %s) = %s %v, want %s %v", c.Due, c.DoneOn, c.Today, next, ds(skipped), c.Next, c.Skipped)
				}
			}
			for _, c := range fx.Occurrences {
				got := ds(Occurrences(fx.Rule, d(c.First), d(c.From), d(c.To)))
				if !slices.Equal(append([]string{}, got...), c.Dates) {
					t.Errorf("occurrences(%s, %s, %s) = %v, want %v", c.First, c.From, c.To, got, c.Dates)
				}
			}
		})
	}
}
