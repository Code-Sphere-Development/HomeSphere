//go:build !unix

package pluginpkg

import "io/fs"

// fileIdentity ist auf Nicht-Unix-Systemen nicht verfügbar.
func fileIdentity(fs.FileInfo) (nlink, dev uint64, ok bool) { return 0, 0, false }
