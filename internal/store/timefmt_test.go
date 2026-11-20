package store

import (
	"sort"
	"testing"
	"time"
)

// TestFormatTimeSortsAsText: stored timestamps are compared as text in
// ORDER BY and WHERE, so text order must equal time order, also for values
// that differ only in trailing-zero nanoseconds (RFC3339Nano drops those).
func TestFormatTimeSortsAsText(t *testing.T) {
	base := time.Date(2026, 11, 20, 11, 35, 36, 0, time.UTC)
	times := []time.Time{
		base.Add(724800 * time.Microsecond), // .7248
		base.Add(724815 * time.Microsecond), // .724815
		base.Add(724336 * time.Microsecond), // .724336
		base,                                // whole second
		base.Add(time.Nanosecond),
		base.Add(724800000), // .7248 again, as nanoseconds
	}
	strs := make([]string, len(times))
	for i, tm := range times {
		strs[i] = FormatTime(tm.In(time.FixedZone("CET", 3600))) // zone must not matter
		if len(strs[i]) != len(strs[0]) {
			t.Fatalf("not fixed width: %q vs %q", strs[i], strs[0])
		}
	}
	idx := make([]int, len(times))
	for i := range idx {
		idx[i] = i
	}
	sort.SliceStable(idx, func(a, b int) bool { return strs[idx[a]] < strs[idx[b]] })
	for k := 1; k < len(idx); k++ {
		if times[idx[k]].Before(times[idx[k-1]]) {
			t.Fatalf("text order != time order: %q before %q", strs[idx[k-1]], strs[idx[k]])
		}
	}
	// round trip, and the old variable-width form still parses
	for i, s := range strs {
		got, err := ParseTime(s)
		if err != nil || !got.Equal(times[i]) {
			t.Fatalf("round trip %q: %v %v", s, got, err)
		}
	}
	if got, err := ParseTime("2026-11-20T11:35:36.7248Z"); err != nil || !got.Equal(times[0]) {
		t.Fatalf("legacy form: %v %v", got, err)
	}
}
