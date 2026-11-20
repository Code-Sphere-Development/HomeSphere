//go:build !linux

package health

import "runtime"

// memoryBytes is the memory obtained by the Go runtime (no /proc here).
func memoryBytes() uint64 {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	return ms.Sys
}
