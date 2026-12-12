package db

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/jcrussell/solvent-streets/internal/resource"
)

// TestCityRoads: a city's roads read by its slug come back decoded, in id
// order, with its boundary, and their digest is the roads input's. The digest
// is pinned: street draws record it and every compute run pins it, so a
// change to it reads every recorded draw as made from roads since changed and
// every run as stale. A retag moves it. A slug two configs hold roads under,
// and one with no roads, are refused.
func TestCityRoads(t *testing.T) {
	ctx := context.Background()
	root, err := Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	const boundary = `{"type":"Polygon","coordinates":[[[-121.78,37.68],[-121.76,37.68],[-121.76,37.70],[-121.78,37.70],[-121.78,37.68]]]}`
	roads := []Feature{
		{ID: "osm:way:2", Name: "Elm Street", Tags: map[string]string{"highway": "residential", "name": "Elm Street"},
			GeometryJSON: `{"type":"LineString","coordinates":[[-121.77,37.69],[-121.765,37.69]]}`, SourceAPI: resource.SourceOverpass},
		{ID: "osm:way:1", Tags: map[string]string{"highway": "primary", "lanes": "4"},
			GeometryJSON: `{"type":"LineString","coordinates":[[-121.7712345,37.6812345],[-121.7612345,37.6812345]]}`, SourceAPI: resource.SourceOverpass},
	}
	_, store, err := CityStore(ctx, root, "testville", "Testville", "a")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SaveBoundary(ctx, boundary, "test"); err != nil {
		t.Fatal(err)
	}
	if err := store.UpsertFeatures(ctx, resource.TypeRoads, roads, nil); err != nil {
		t.Fatal(err)
	}

	got, err := root.CityRoads(ctx, "testville")
	if err != nil {
		t.Fatalf("CityRoads: %v", err)
	}
	if ids := []string{got.Roads[0].ID, got.Roads[1].ID}; len(got.Roads) != 2 || !slices.Equal(ids, []string{"osm:way:1", "osm:way:2"}) {
		t.Errorf("roads %+v, want osm:way:1 and osm:way:2 in id order", got.Roads)
	}
	if r := got.Roads[1]; r.Tags["name"] != "Elm Street" || r.SourceAPI != resource.SourceOverpass ||
		r.GeometryJSON != `{"type":"LineString","coordinates":[[-121.77,37.69],[-121.765,37.69]]}` {
		t.Errorf("road %+v, want it decoded as stored", r)
	}
	if got.Boundary != boundary {
		t.Errorf("boundary %q, want the stored one", got.Boundary)
	}
	digest, err := root.CityRoadsDigest(ctx, "testville")
	stored, _ := store.InputDigests(ctx, string(resource.TypeRoads))
	if err != nil || digest != stored[string(resource.TypeRoads)] {
		t.Errorf("CityRoadsDigest = %s, %v; want the roads input's %s", digest, err, stored[string(resource.TypeRoads)])
	}
	if want := "dd25bd97e6d8d49b"; digest[:16] != want {
		t.Errorf("digest %s, want %s", digest[:16], want)
	}
	if _, err := root.CityRoadsDigest(ctx, "elsewhere"); !errors.Is(err, ErrNoStoredRoads) {
		t.Errorf("CityRoadsDigest of a city with no roads: %v, want ErrNoStoredRoads", err)
	}
	retagged := slices.Clone(roads)
	retagged[1].Tags = map[string]string{"highway": "primary", "lanes": "2"}
	if err := store.UpsertFeatures(ctx, resource.TypeRoads, retagged, nil); err != nil {
		t.Fatal(err)
	}
	if again, err := root.CityRoadsDigest(ctx, "testville"); err != nil || again == digest {
		t.Errorf("CityRoadsDigest after a retag = %s, %v; want it moved from %s", again, err, digest)
	}

	if _, err := root.CityRoads(ctx, "nowhere"); !errors.Is(err, ErrNoStoredRoads) {
		t.Errorf("a slug of no city: %v, want ErrNoStoredRoads", err)
	}
	_, other, err := CityStore(ctx, root, "testville", "Testville", "b")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := root.CityRoads(ctx, "testville"); err != nil {
		t.Errorf("a second config's city with no roads: %v, want the first one's roads", err)
	}
	if err := other.UpsertFeatures(ctx, resource.TypeRoads, roads[:1], nil); err != nil {
		t.Fatal(err)
	}
	if _, err := root.CityRoads(ctx, "testville"); err == nil {
		t.Error("two configs' cities hold roads under one slug, and one was read")
	}
}

// TestOpenReadOnly: a database opened read-only reads as it was written and
// refuses a write, and a path with no database is an error rather than a
// new file.
func TestOpenReadOnly(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "pvmt.db")
	root, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := root.EnsureCity(ctx, "testville", "Testville", "a"); err != nil {
		t.Fatal(err)
	}
	if err := root.Close(); err != nil {
		t.Fatal(err)
	}
	ro, err := OpenReadOnly(ctx, path)
	if err != nil {
		t.Fatalf("OpenReadOnly: %v", err)
	}
	t.Cleanup(func() { _ = ro.Close() })
	cities, err := ro.ListCities(ctx)
	if err != nil || len(cities) != 1 || cities[0].Slug != "testville" {
		t.Errorf("cities %+v, %v; want Testville", cities, err)
	}
	if id, err := ro.LookupCity(ctx, "testville", "a"); err != nil || id != cities[0].ID {
		t.Errorf("LookupCity = %d, %v; want %d", id, err, cities[0].ID)
	}
	if _, err := ro.LookupCity(ctx, "testville", "b"); !errors.Is(err, ErrCityNotFound) {
		t.Errorf("LookupCity under another config = %v; want ErrCityNotFound", err)
	}
	if _, err := ro.EnsureCity(ctx, "other", "Other", "a"); err == nil {
		t.Error("a read-only database took a write")
	}
	missing := filepath.Join(t.TempDir(), "none.db")
	if _, err := OpenReadOnly(ctx, missing); err == nil {
		t.Error("opened a database that does not exist")
	}
	if _, err := os.Stat(missing); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("OpenReadOnly created %s", missing)
	}
}
