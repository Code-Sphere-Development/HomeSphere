package pluginutil

import (
	"sync"
	"time"
)

// SeqGen hands out the seq of event reports: strictly increasing per
// capability, and across plugin restarts because the first number is the
// start time in Unix milliseconds.
type SeqGen struct {
	mu   sync.Mutex
	base int64
	seqs map[string]int64
}

func NewSeqGen(start time.Time) *SeqGen {
	return &SeqGen{base: start.UnixMilli(), seqs: map[string]int64{}}
}

func (g *SeqGen) Next(capID string) int64 {
	g.mu.Lock()
	defer g.mu.Unlock()
	n, ok := g.seqs[capID]
	if !ok {
		n = g.base
	}
	n++
	g.seqs[capID] = n
	return n
}
