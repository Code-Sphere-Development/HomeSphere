//go:build !unix

package health

import "errors"

// systemResources cannot measure the disk on this platform (not a target).
type systemResources struct{}

func (systemResources) Disk(string) (uint64, uint64, error) {
	return 0, 0, errors.New("health: disk usage not supported on this platform")
}

func (systemResources) Memory() uint64 { return memoryBytes() }
