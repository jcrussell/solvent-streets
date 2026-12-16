//go:build release

package db

import (
	"io/fs"
	"strings"
	"testing"
)

// TestReleasedMigrations_EveryFilePinned fails a release that would ship a
// migration releasedMigrations does not pin, which
// TestReleasedMigrations_Unchanged alone lets through. It builds only with
// the release tag (make release-check, which the release workflow runs):
// between releases a new migration may still change, and is pinned in the
// release that ships it.
func TestReleasedMigrations_EveryFilePinned(t *testing.T) {
	entries, err := fs.ReadDir(migrationsFS, "migrations")
	if err != nil {
		t.Fatalf("read migrations: %v", err)
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".sql") {
			continue
		}
		if _, ok := releasedMigrations.files[e.Name()]; !ok {
			t.Errorf("%s is not pinned in releasedMigrations: add its sha256 in the release that ships it (CONTRIBUTING.md, \"Schema changes\")", e.Name())
		}
	}
}
