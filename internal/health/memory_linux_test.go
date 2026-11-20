package health

import "testing"

func TestParseVmRSS(t *testing.T) {
	if v, ok := parseVmRSS("VmRSS:\t   2048 kB"); !ok || v != 2048*1024 {
		t.Fatalf("%d %v", v, ok)
	}
	for _, l := range []string{"VmSize:  1 kB", "VmRSS: x kB", "VmRSS: 1 MB"} {
		if _, ok := parseVmRSS(l); ok {
			t.Errorf("%q parsed", l)
		}
	}
	if memoryBytes() == 0 {
		t.Fatal("no memory reading")
	}
}
