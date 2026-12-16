// Package corpustest lets a test check figures against a real ingested and
// computed database: the published validation figures and the forecast
// backtest, kept as golden files (Golden) that -update refreshes. Tests
// built on it are integration tests (CONTRIBUTING.md, "Testing"): they live
// in *_integration_test.go files built only with the integration tag, their
// package's TestMain calls Main, which opens the database once, and they
// skip unless PVMT_CORPUS_DB names a database:
//
//	PVMT_CORPUS_DB=~/.local/share/pvmt/pvmt.db go test -tags integration -p 1 ./pkg/cmd/validate ./internal/forecast -run TestIntegration_ -v
//
// The database is opened read-only (db.OpenReadOnly); -p 1 runs the
// packages one at a time, because two readers starting at once can find it
// locked. To see what a rule change does to the corpus, use
// 'pvmt roads list --group-by ...' instead.
package corpustest

import (
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/jcrussell/solvent-streets/internal/db"
)

// EnvDB is the environment variable naming the corpus database.
const EnvDB = "PVMT_CORPUS_DB"

// shared is the database Main opened for the package's tests: nil when EnvDB
// is unset.
var shared struct {
	root *db.RootStore
	path string
	main bool
}

// Main is TestMain for a package of integration tests: it opens the database
// EnvDB names once, read-only, runs the tests, closes it and exits. With
// EnvDB unset it opens nothing, and every test that asks for the database
// skips.
//
//	func TestMain(m *testing.M) { corpustest.Main(m) }
func Main(m *testing.M) {
	os.Exit(run(m))
}

func run(m *testing.M) int {
	shared.main = true
	if path := os.Getenv(EnvDB); path != "" {
		root, err := db.OpenReadOnly(context.Background(), path)
		if err != nil {
			fmt.Fprintf(os.Stderr, "corpustest: %v\n", err)
			return 1
		}
		defer func() { _ = root.Close() }() // a read-only handle
		shared.root, shared.path = root, path
	}
	return m.Run()
}

// DB is the database Main opened. It skips the test when EnvDB is unset, and
// fails it when the package's TestMain does not call Main.
func DB(t *testing.T) *db.RootStore {
	t.Helper()
	if !shared.main {
		t.Fatal("call corpustest.Main from the package's TestMain")
	}
	if shared.root == nil {
		t.Skip("set " + EnvDB + " to a pvmt.db to run the integration tests over a real corpus")
	}
	return shared.root
}
