package pluginutil

import (
	"testing"
	"time"
)

func TestXYRoundTrip(t *testing.T) {
	for _, hex := range []string{"#ff0000", "#00ff00", "#0000ff", "#ffa500"} {
		x, y, ok := HexToXY(hex)
		if !ok {
			t.Fatal(hex)
		}
		if got := XYToHex(x, y); got != hex {
			t.Errorf("%s -> %v,%v -> %s", hex, x, y, got)
		}
	}
	if _, _, ok := HexToXY("red"); ok {
		t.Error("bad color accepted")
	}
	if _, _, ok := HexToXY("#000000"); ok {
		t.Error("black has no xy")
	}
}

func TestHSToHex(t *testing.T) {
	for _, c := range []struct {
		h, s float64
		want string
	}{{0, 100, "#ff0000"}, {120, 100, "#00ff00"}, {240, 0, "#ffffff"}} {
		if got := HSToHex(c.h, c.s); got != c.want {
			t.Errorf("HSToHex(%v,%v) = %s, want %s", c.h, c.s, got, c.want)
		}
	}
}

func TestSeqGen(t *testing.T) {
	start := time.UnixMilli(1_700_000_000_000)
	g := NewSeqGen(start)
	a, b := g.Next("c"), g.Next("c")
	if a != 1_700_000_000_001 || b != a+1 || g.Next("d") != a {
		t.Errorf("seq %d %d", a, b)
	}
	if g2 := NewSeqGen(start.Add(10 * time.Millisecond)); g2.Next("c") <= b {
		t.Error("seq must grow across restarts")
	}
}
