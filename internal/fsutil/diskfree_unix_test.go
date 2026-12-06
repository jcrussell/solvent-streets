//go:build unix

package fsutil_test

import (
	"testing"

	"github.com/jcrussell/solvent-streets/internal/fsutil"
)

func TestFreeDisk(t *testing.T) {
	if n, err := fsutil.FreeDisk(t.TempDir()); err != nil || n == 0 {
		t.Errorf("FreeDisk = %d, %v; want the bytes free under a temp directory", n, err)
	}
	if _, err := fsutil.FreeDisk("/no/such/directory"); err == nil {
		t.Error("FreeDisk of a directory that is not there gave no error")
	}
}
