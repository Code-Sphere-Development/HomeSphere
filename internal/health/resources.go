//go:build unix

package health

import "golang.org/x/sys/unix"

// systemResources measures the host the core runs on.
type systemResources struct{}

// Disk returns the bytes available to unprivileged users and the total
// size of the file system holding path.
func (systemResources) Disk(path string) (uint64, uint64, error) {
	var st unix.Statfs_t
	if err := unix.Statfs(path, &st); err != nil {
		return 0, 0, err
	}
	bs := uint64(st.Bsize)
	return uint64(st.Bavail) * bs, uint64(st.Blocks) * bs, nil
}

// Memory is the process's memory use (see memoryBytes).
func (systemResources) Memory() uint64 { return memoryBytes() }
