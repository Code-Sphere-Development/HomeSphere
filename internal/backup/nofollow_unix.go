//go:build unix

package backup

import "syscall"

// oNoFollow: backup files are opened without following a symlink.
const oNoFollow = syscall.O_NOFOLLOW
