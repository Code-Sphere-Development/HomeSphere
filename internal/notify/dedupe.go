package notify

import (
	"fmt"
	"sync"
	"time"
)

// Deduplication of the same key within DedupeWindow happens in the store
// (see db.upsert: the occurrence joins the entry and counts). The flap
// guard works across recipients, in memory (a restart forgets it).

type flapVerdict int

const (
	flapPass    flapVerdict = iota
	flapTripped             // this send trips the guard: summarize, then pause
	flapPaused              // the key is in its pause: drop
)

type flapState struct {
	times       []time.Time
	pausedUntil time.Time
}

type flapGuard struct {
	mu   sync.Mutex
	keys map[string]*flapState
}

// note counts one send of key at now.
func (g *flapGuard) note(key string, now time.Time) flapVerdict {
	g.mu.Lock()
	defer g.mu.Unlock()
	if len(g.keys) > 256 {
		for k, s := range g.keys { // forget idle keys
			if !now.Before(s.pausedUntil) && (len(s.times) == 0 || now.Sub(s.times[len(s.times)-1]) > FlapWindow) {
				delete(g.keys, k)
			}
		}
	}
	s := g.keys[key]
	if s == nil {
		s = &flapState{}
		g.keys[key] = s
	}
	if now.Before(s.pausedUntil) {
		return flapPaused
	}
	keep := s.times[:0]
	for _, t := range s.times {
		if now.Sub(t) <= FlapWindow {
			keep = append(keep, t)
		}
	}
	s.times = append(keep, now)
	if len(s.times) > FlapLimit {
		s.times = nil
		s.pausedUntil = now.Add(FlapPause)
		return flapTripped
	}
	return flapPass
}

// flapSummary replaces a message of a flapping key by one summary (texts
// in the recipient's language).
func flapSummary(orig Notification) message {
	m := message{Notification: Notification{
		Level:         orig.Level,
		Key:           orig.Key + "#flapping",
		CapabilityIDs: orig.CapabilityIDs,
		Recipients:    orig.Recipients,
	}}
	mins := int(FlapPause / time.Minute)
	m.texts = func(locale string) (string, string) {
		if locale == "en" {
			return orig.Title + " (flapping)",
				fmt.Sprintf("This message changed more than %d times within %d minutes. Further messages of it are paused for %d minutes.",
					FlapLimit, int(FlapWindow/time.Minute), mins)
		}
		return orig.Title + " (flattert)",
			fmt.Sprintf("Diese Meldung hat mehr als %d-mal innerhalb von %d Minuten gewechselt. Weitere Meldungen dazu pausieren für %d Minuten.",
				FlapLimit, int(FlapWindow/time.Minute), mins)
	}
	return m
}
