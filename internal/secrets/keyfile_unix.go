//go:build unix

package secrets

import (
	"fmt"
	"os"
	"syscall"
)

const oNoFollow = syscall.O_NOFOLLOW

// checkOwner requires the key file to belong to the current user.
func checkOwner(path string, fi os.FileInfo) error {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return nil
	}
	if uid := os.Geteuid(); int(st.Uid) != uid {
		return fmt.Errorf("secrets: key file %s is owned by uid %d, not by the current user %d; run: chown %d %s",
			path, st.Uid, uid, uid, path)
	}
	return nil
}
