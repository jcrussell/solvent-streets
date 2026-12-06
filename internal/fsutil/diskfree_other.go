//go:build !unix

package fsutil

import "errors"

// FreeDisk is not measured on this system: a caller that checks the disk
// before a large write goes on without the check.
func FreeDisk(string) (uint64, error) {
	return 0, errors.New("free disk is not measured on this system")
}
