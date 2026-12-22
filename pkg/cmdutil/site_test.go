package cmdutil

import (
	"context"
	"errors"
	"testing"

	"github.com/jcrussell/solvent-streets/internal/config"
	"github.com/jcrussell/solvent-streets/internal/db"
	"github.com/jcrussell/solvent-streets/internal/db/dbtest"
)

// TestSiteLoad_UnknownSnapshotIsAUsageError: a --snapshot name no snapshot
// has is refused with the shared unknown-snapshot usage error (exit 2)
// before any city is read, for export and serve alike.
func TestSiteLoad_UnknownSnapshotIsAUsageError(t *testing.T) {
	root := dbtest.OpenRoot(t)
	cfg := &config.Config{ConfigID: "test", Cities: []config.CityConfig{{Name: "Alpha, CA"}}}
	site := Site{
		Config: func() (*config.Config, error) { return cfg, nil },
		RootDB: func(context.Context) (*db.RootStore, error) { return root, nil },
		Cities: func() ([]config.CityConfig, error) {
			t.Fatal("cities read before the snapshot was checked")
			return nil, nil
		},
	}
	_, _, err := site.Load(t.Context(), "nope")
	_, ok := errors.AsType[*FlagError](err)
	if !ok || err.Error() != `no snapshot named "nope"` {
		t.Errorf("err = %v, want the unknown-snapshot usage error", err)
	}
}
