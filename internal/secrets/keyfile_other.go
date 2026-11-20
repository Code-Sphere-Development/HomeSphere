//go:build !unix

package secrets

import "os"

// oNoFollow is not available: the Lstat check in readKey still refuses
// symlinks.
const oNoFollow = 0

// checkOwner cannot check file owners on this OS.
func checkOwner(string, os.FileInfo) error { return nil }
