package dbtest

import (
	"testing"

	"github.com/jcrussell/solvent-streets/internal/db"
)

// OpenRoot opens a fresh in-memory database, closed when tb ends.
func OpenRoot(tb testing.TB) *db.RootStore {
	tb.Helper()
	root, err := db.Open(tb.Context(), ":memory:")
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(func() { _ = root.Close() })
	return root
}

// OpenCity opens a fresh in-memory database, closed when tb ends, holding
// one city stored under slug, name and configID. It returns the root, the
// city's id and its store.
func OpenCity(tb testing.TB, slug, name, configID string) (*db.RootStore, int64, db.Store) {
	tb.Helper()
	root := OpenRoot(tb)
	id, store, err := db.CityStore(tb.Context(), root, slug, name, configID)
	if err != nil {
		tb.Fatal(err)
	}
	return root, id, store
}
