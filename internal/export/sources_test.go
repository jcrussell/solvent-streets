package export

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/jcrussell/solvent-streets/internal/db"
	"github.com/jcrussell/solvent-streets/internal/db/dbtest"
	"github.com/jcrussell/solvent-streets/internal/resource"
	"github.com/jcrussell/solvent-streets/internal/results"
)

// sourcesStore is a city whose roads came from two upstreams, whose parking
// has been stored anew since it was computed, whose sidewalks upstream
// answered with none, and whose newest ArcGIS fetch failed after a good one.
func sourcesStore() *dbtest.MockStore {
	day := func(d int) time.Time { return time.Date(2026, 3, d, 23, 30, 0, 0, time.UTC) }
	ok := func(input, source string, d, n int) db.IngestHistory {
		a := db.IngestAttempt{Input: input, Source: source, FinishedAt: day(d), Outcome: db.IngestOK, FeatureCount: n}
		return db.IngestHistory{Input: input, Source: source, Latest: a, LastSuccess: &a}
	}
	arcgis := ok("roads", "arcgis", 4, 300)
	arcgis.Latest = db.IngestAttempt{Input: "roads", Source: "arcgis", FinishedAt: day(9), Outcome: db.IngestFailed,
		Error: "GET https://example.test/secret-token: 503"}
	arcgis.LastFailure = &arcgis.Latest
	empty := db.IngestAttempt{Input: "sidewalks", Source: "overpass", FinishedAt: day(5), Outcome: db.IngestEmpty}
	return &dbtest.MockStore{
		CityMetrics:     results.TotalRows(resource.TypeRoads, results.Totals{Area: 1000, Features: 3}),
		GetBoundaryFunc: func(context.Context) (string, error) { return boundaryGeoJSON, nil },
		IngestHistoryFunc: func(context.Context) ([]db.IngestHistory, error) {
			return []db.IngestHistory{
				ok("roads", "overpass", 5, 1200), arcgis,
				ok("parking", "overpass", 8, 90),
				{Input: "sidewalks", Source: "overpass", Latest: empty, LastSuccess: &empty},
				ok(db.InputBoundary, "nominatim", 3, 1),
				ok("facility-fire", "overpass", 6, 4),
				// Never read by any part of the results.
				ok("census-blocks", "tigerweb", 6, 800),
			}, nil
		},
		InputStatesFunc: func(context.Context) ([]db.InputState, error) {
			return []db.InputState{
				{Input: "roads", Digest: "r1"}, {Input: "parking", Digest: "p2"}, {Input: "sidewalks", Digest: ""},
				{Input: db.InputBoundary, Digest: "b1"}, {Input: "facility-fire", Digest: "f1"},
			}, nil
		},
	}
}

var sourcesParts = []db.SnapshotPart{
	{Part: "roads", ComputedAt: time.Date(2026, 3, 6, 1, 0, 0, 0, time.UTC), Inputs: map[string]string{db.InputBoundary: "b1", "roads": "r1"}},
	{Part: "parking", ComputedAt: time.Date(2026, 3, 6, 2, 0, 0, 0, time.UTC), Inputs: map[string]string{db.InputBoundary: "b1", "parking": "p1"}},
	{Part: "sidewalks", ComputedAt: time.Date(2026, 3, 6, 3, 0, 0, 0, time.UTC), Inputs: map[string]string{db.InputBoundary: "b1", "sidewalks": ""}},
	{Part: "service:fire", ComputedAt: time.Date(2026, 3, 7, 3, 0, 0, 0, time.UTC), Inputs: map[string]string{"roads": "r1", "facility-fire": "f1"}},
}

var wantSources = &SourcesJSON{
	Parts: []SourcePartJSON{
		{Part: "parking", ComputedDate: "2026-03-06"}, {Part: "roads", ComputedDate: "2026-03-06"},
		{Part: "service:fire", ComputedDate: "2026-03-07"}, {Part: "sidewalks", ComputedDate: "2026-03-06"},
	},
	Layers: []SourceLayerJSON{
		{Layer: "boundary", Source: "nominatim", FetchedDate: "2026-03-03", FeatureCount: 1},
		// The city has both road sources and is measured on OpenStreetMap's
		// alone, so ArcGIS, whose rows no figure comes from, is not listed.
		{Layer: "roads", Source: "overpass", FetchedDate: "2026-03-05", FeatureCount: 1200},
		// Stored anew since the results were computed: the newest fetch is
		// not theirs, so it is not dated.
		{Layer: "parking", Source: "overpass"},
		{Layer: "fire_stations", Source: "overpass", FetchedDate: "2026-03-06", FeatureCount: 4},
	},
}

// TestBuildMeta_Sources_Snapshot: a snapshot's meta.json names its parts'
// compute dates and, per layer its runs read, each upstream that holds rows.
// A fetch is dated only while the layer is stored as the results read it;
// an upstream that answered with nothing, and a layer no part read, are left
// out; and a failure's message never reaches the page.
func TestBuildMeta_Sources_Snapshot(t *testing.T) {
	store := sourcesStore()
	store.ViewSnapshotFunc = func(context.Context) (*db.SnapshotCity, error) {
		return &db.SnapshotCity{ID: 7, Name: "v1", CreatedAt: time.Date(2026, 3, 8, 0, 0, 0, 0, time.UTC), Parts: sourcesParts}, nil
	}
	entry := sourcesEntry(store, true, "https://gis.invalid/roads")
	meta, err := BuildMeta(context.Background(), entry, 0)
	if err != nil {
		t.Fatalf("BuildMeta: %v", err)
	}
	if diff := cmp.Diff(wantSources, meta.Sources); diff != "" {
		t.Errorf("sources (-want +got):\n%s", diff)
	}
	raw, err := json.Marshal(meta)
	if err != nil {
		t.Fatal(err)
	}
	for _, leak := range []string{"secret-token", "503", "example.test"} {
		if strings.Contains(string(raw), leak) {
			t.Errorf("meta.json carries %q from a failed attempt's error", leak)
		}
	}
}

// TestBuildMeta_Sources_LatestCompute: a latest compute reads the same from
// the parts serve resolved.
func TestBuildMeta_Sources_LatestCompute(t *testing.T) {
	var latest []db.LatestPart
	for i, p := range sourcesParts {
		latest = append(latest, db.LatestPart{Part: p.Part, RunID: int64(i + 1), ComputedAt: p.ComputedAt, Inputs: p.Inputs})
	}
	entry := sourcesEntry(sourcesStore(), true, "")
	meta, err := BuildMeta(context.Background(), LatestComputeEntry(entry, latest), 0)
	if err != nil {
		t.Fatalf("BuildMeta: %v", err)
	}
	if diff := cmp.Diff(wantSources, meta.Sources); diff != "" {
		t.Errorf("sources (-want +got):\n%s", diff)
	}
}

// sourcesEntry is a city reading store, configured with the given road
// sources.
func sourcesEntry(store *dbtest.MockStore, overpass bool, arcgisURL string) CityEntry {
	entry := newMockEntry(nil)
	entry.Store = store
	entry.City.Overpass, entry.City.ArcGISURL = overpass, arcgisURL
	return entry
}

// roadSources is the upstreams meta.json's sources list for the roads.
func roadSources(t *testing.T, entry CityEntry) []string {
	t.Helper()
	meta, err := BuildMeta(context.Background(), entry, 0)
	if err != nil {
		t.Fatalf("BuildMeta: %v", err)
	}
	var out []string
	for _, l := range meta.Sources.Layers {
		if l.Layer == "roads" {
			out = append(out, l.Source)
		}
	}
	return out
}

// TestBuildMeta_Sources_OnlyTheSourcesInUse: the ingest history outlives the
// rows it fetched, so a road source the city no longer uses is not listed
// for its last good fetch (the Alameda County cities, whose ArcGIS feed was
// turned off a day after it was last fetched), and a city on ArcGIS alone
// lists ArcGIS.
func TestBuildMeta_Sources_OnlyTheSourcesInUse(t *testing.T) {
	snapshot := func() *dbtest.MockStore {
		store := sourcesStore()
		store.ViewSnapshotFunc = func(context.Context) (*db.SnapshotCity, error) {
			return &db.SnapshotCity{ID: 7, Name: "v1", CreatedAt: time.Date(2026, 3, 8, 0, 0, 0, 0, time.UTC), Parts: sourcesParts}, nil
		}
		return store
	}
	for _, c := range []struct {
		name      string
		overpass  bool
		arcgisURL string
		want      []string
	}{
		{"ArcGIS turned off, its history still on record", true, "", []string{"overpass"}},
		{"both configured: measured on OpenStreetMap alone", true, "https://gis.invalid/roads", []string{"overpass"}},
		{"ArcGIS alone", false, "https://gis.invalid/roads", []string{"arcgis"}},
	} {
		if got := roadSources(t, sourcesEntry(snapshot(), c.overpass, c.arcgisURL)); !slices.Equal(got, c.want) {
			t.Errorf("%s: roads listed from %v, want %v", c.name, got, c.want)
		}
	}
	// Parking and sidewalks come from the configured sources too: none
	// configured, none listed, while the layers with one fixed source stay.
	meta, err := BuildMeta(context.Background(), sourcesEntry(snapshot(), false, "https://gis.invalid/roads"), 0)
	if err != nil {
		t.Fatalf("BuildMeta: %v", err)
	}
	var layers []string
	for _, l := range meta.Sources.Layers {
		layers = append(layers, l.Layer+"/"+l.Source)
	}
	if want := []string{"boundary/nominatim", "roads/arcgis", "fire_stations/overpass"}; !slices.Equal(layers, want) {
		t.Errorf("layers = %v, want %v", layers, want)
	}
}

// TestBuildMeta_Sources_None: a city with no results has no sources.
func TestBuildMeta_Sources_None(t *testing.T) {
	entry := newMockEntry(nil)
	entry.Store = sourcesStore()
	meta, err := BuildMeta(context.Background(), entry, 0)
	if err != nil {
		t.Fatalf("BuildMeta: %v", err)
	}
	if meta.Sources != nil {
		t.Errorf("sources = %+v, want none without a snapshot or a latest compute", meta.Sources)
	}
}
