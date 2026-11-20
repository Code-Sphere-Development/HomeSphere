package health

import (
	"bufio"
	"os"
	"runtime"
	"strconv"
	"strings"
)

// memoryBytes is the resident set size from /proc/self/status (VmRSS),
// or the memory obtained by the Go runtime if that cannot be read.
func memoryBytes() uint64 {
	if f, err := os.Open("/proc/self/status"); err == nil {
		defer f.Close()
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			if v, ok := parseVmRSS(sc.Text()); ok {
				return v
			}
		}
	}
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	return ms.Sys
}

// parseVmRSS parses a "VmRSS:   1234 kB" line.
func parseVmRSS(line string) (uint64, bool) {
	rest, ok := strings.CutPrefix(line, "VmRSS:")
	if !ok {
		return 0, false
	}
	fields := strings.Fields(rest)
	if len(fields) != 2 || fields[1] != "kB" {
		return 0, false
	}
	kb, err := strconv.ParseUint(fields[0], 10, 64)
	if err != nil {
		return 0, false
	}
	return kb * 1024, true
}
