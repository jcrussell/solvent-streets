// Package corpustest lets a test measure a rule over a real ingested
// database, so a rule change is checked against measured movement instead of
// reasoning. Tests built on it are integration tests (CONTRIBUTING.md,
// "Testing"): they live in *_integration_test.go files built only with the
// integration tag, their package's TestMain calls Main, which opens the
// database once, and they skip unless PVMT_CORPUS_DB names a database:
//
//	PVMT_CORPUS_DB=~/.local/share/pvmt/pvmt.db go test -tags integration -p 1 ./... -run TestIntegration_ -v
//
// Run them before and after a change and diff the output. The database is
// opened read-only (db.OpenReadOnly); -p 1 runs the packages one at a time,
// because two readers starting at once can find it locked.
package corpustest

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"testing"

	"github.com/jcrussell/solvent-streets/internal/db"
	"github.com/jcrussell/solvent-streets/internal/geo"
	"github.com/jcrussell/solvent-streets/internal/resource"

	"github.com/peterstace/simplefeatures/geom"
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

// Feature is one distinct (city, source, tags) group of a resource in the
// corpus, with the number of stored features sharing it. City is the city's
// name and CityID its row; two cities of one name under different configs
// are scanned separately.
type Feature struct {
	City   string
	CityID int64
	// Source is the features' source_api (resource.SourceOverpass, ...).
	Source string
	Tags   map[string]string
	N      int
	// Size is the N features' summed centerline length in meters, for
	// lines, or area in square meters, for polygons, in their city's
	// projection. Only ScanSized measures it.
	Size float64
}

// Scan calls fn for every distinct (city, source, tags) group of
// resourceType that compute measures (resource.MeasuredFeatures: for roads,
// the carriageways of the one network a city is measured on), and returns
// the number of features seen. It skips the test when EnvDB is unset (see DB)
// and fails it when the database holds no such features.
func Scan(t *testing.T, resourceType string, fn func(Feature)) int {
	t.Helper()
	return scan(t, resource.Type(resourceType), false, fn)
}

// ScanSized is Scan with each group's Size measured. It reads every stored
// geometry, so it takes minutes.
func ScanSized(t *testing.T, resourceType string, fn func(Feature)) int {
	t.Helper()
	return scan(t, resource.Type(resourceType), true, fn)
}

func scan(t *testing.T, rt resource.Type, sized bool, fn func(Feature)) int {
	t.Helper()
	root := DB(t)
	ctx := t.Context()
	cities, err := root.ListCities(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var scanned int
	for _, city := range cities {
		scanned += scanCity(t, root.ForCity(city.ID), city, rt, sized, fn)
	}
	if scanned == 0 {
		t.Fatalf("no %s features in %s -- wrong database?", rt, shared.path)
	}
	return scanned
}

// scanCity calls fn for every (source, tags) group of city's features of rt
// that compute measures, and returns the number of features seen.
func scanCity(t *testing.T, store db.Store, city db.City, rt resource.Type, sized bool, fn func(Feature)) int {
	t.Helper()
	ctx := t.Context()
	rows, err := store.ListFeatures(ctx, rt)
	if err != nil {
		t.Fatalf("%s: %v", city.Name, err)
	}
	features, _, _ := resource.MeasuredFeatures(rt, db.ResourceFeatures(rows))
	if len(features) == 0 {
		return 0
	}
	var proj geo.Projector
	if sized {
		boundary, err := store.GetBoundary(ctx)
		if err != nil {
			t.Fatalf("%s: %v", city.Name, err)
		}
		if _, proj, err = geo.ProjectorForBoundary(boundary); err != nil {
			t.Fatalf("%s: boundary: %v", city.Name, err)
		}
	}
	type key struct{ source, tags string }
	groups := map[key]*Feature{}
	var order []key
	for _, f := range features {
		tags, err := json.Marshal(f.Tags) // keys sorted, as stored
		if err != nil {
			t.Fatalf("%s: %v", city.Name, err)
		}
		k := key{f.SourceAPI, string(tags)}
		g := groups[k]
		if g == nil {
			g = &Feature{City: city.Name, CityID: city.ID, Source: f.SourceAPI, Tags: f.Tags}
			groups[k] = g
			order = append(order, k)
		}
		g.N++
		if sized {
			g.Size += size(f.GeometryJSON, proj)
		}
	}
	for _, k := range order {
		fn(*groups[k])
	}
	return len(features)
}

// size is a geometry's length in meters, for a line, or its area in square
// meters, for a polygon, in proj; 0 for any other or one that does not parse.
func size(geoJSON string, proj geo.Projector) float64 {
	g, _, err := geo.GeoJSONToProjectedGeometry(geoJSON, proj)
	if err != nil {
		return 0
	}
	switch g.Type() {
	case geom.TypeLineString, geom.TypeMultiLineString:
		return g.Length()
	case geom.TypePolygon, geom.TypeMultiPolygon:
		return g.Area()
	case geom.TypePoint, geom.TypeMultiPoint, geom.TypeGeometryCollection:
	}
	return 0
}
