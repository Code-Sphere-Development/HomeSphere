//go:build unix

package pluginpkg

import (
	"io/fs"
	"syscall"
)

// fileIdentity liefert Linkzahl und Geräte-ID; ok=false, wenn nicht ermittelbar.
func fileIdentity(info fs.FileInfo) (nlink, dev uint64, ok bool) {
	st, isStat := info.Sys().(*syscall.Stat_t)
	if !isStat {
		return 0, 0, false
	}
	return uint64(st.Nlink), uint64(st.Dev), true //nolint:unconvert // Typen sind je Plattform verschieden
}
