package health

import (
	"fmt"
	"testing"
	"time"
)

type outageFixture struct {
	clock *clock
	d     *OutageDetector
}

func newOutageFixture(total int) *outageFixture {
	c := &clock{t: t0}
	d := NewOutageDetector(c.now)
	d.SetTotals(map[string]int{"zigbee": total})
	return &outageFixture{clock: c, d: d}
}

func devID(i int) string { return fmt.Sprintf("dev%d", i) }

// down marks devices [from, to) unavailable at the current time.
func (f *outageFixture) down(from, to int) {
	for i := from; i < to; i++ {
		f.d.Observe("zigbee", devID(i), false, f.clock.now())
	}
}

func (f *outageFixture) up(from, to int) {
	for i := from; i < to; i++ {
		f.d.Observe("zigbee", devID(i), true, f.clock.now())
	}
}

func TestMassOutageOpens(t *testing.T) {
	f := newOutageFixture(12)
	for i := 0; i < 10; i++ {
		f.down(i, i+1)
		f.clock.add(15 * time.Second) // 2.5 min in total
	}
	ps := f.d.Problems()
	if len(ps) != 1 {
		t.Fatalf("problems: %+v", ps)
	}
	p := ps[0]
	if p.Kind != KindMassOutage || p.Severity != SeverityProblem || p.PluginID != "zigbee" || p.IsDevice() ||
		p.Detail["unavailable"] != 10 || p.Detail["total"] != 12 || p.Since.IsZero() {
		t.Fatalf("%+v", p)
	}
}

func TestMassOutageNeedsMinimumDevices(t *testing.T) {
	f := newOutageFixture(4)
	f.down(0, 4)
	if ps := f.d.Problems(); len(ps) != 0 {
		t.Fatalf("%+v", ps)
	}
}

func TestMassOutageSpreadOverTime(t *testing.T) {
	f := newOutageFixture(12)
	for i := 0; i < 10; i++ {
		f.down(i, i+1)
		f.clock.add(2 * time.Minute) // 20 min in total
		if ps := f.d.Problems(); len(ps) != 0 {
			t.Fatalf("after %d: %+v", i+1, ps)
		}
	}
}

func TestMassOutageResolves(t *testing.T) {
	f := newOutageFixture(12)
	f.down(0, 10)
	if len(f.d.Problems()) != 1 {
		t.Fatal("not open")
	}
	f.clock.add(10 * time.Minute) // the window passes, the problem stays
	f.up(0, 5)
	if len(f.d.Problems()) != 1 {
		t.Fatal("resolved at 7 of 12 available")
	}
	f.up(5, 9) // 11 of 12 available
	if ps := f.d.Problems(); len(ps) != 0 {
		t.Fatalf("%+v", ps)
	}
}

func TestMassOutageOldOutageDoesNotOpen(t *testing.T) {
	f := newOutageFixture(12)
	for i := 0; i < 10; i++ { // unavailable for an hour already (e.g. after a restart)
		f.d.Observe("zigbee", devID(i), false, t0.Add(-time.Hour))
	}
	if ps := f.d.Problems(); len(ps) != 0 {
		t.Fatalf("%+v", ps)
	}
}
