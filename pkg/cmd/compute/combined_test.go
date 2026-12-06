package compute

import (
	"context"
	"errors"
	"io"
	"maps"
	"testing"

	"github.com/jcrussell/solvent-streets/internal/config"
	"github.com/jcrussell/solvent-streets/internal/db"
	"github.com/jcrussell/solvent-streets/internal/db/dbtest"
	"github.com/jcrussell/solvent-streets/internal/filter"
	"github.com/jcrussell/solvent-streets/internal/geo"
	"github.com/jcrussell/solvent-streets/internal/resource"
	"github.com/jcrussell/solvent-streets/internal/results"
	"github.com/jcrussell/solvent-streets/internal/units"
	"github.com/jcrussell/solvent-streets/pkg/cmdutil"
	"github.com/jcrussell/solvent-streets/pkg/iostreams"

	"github.com/peterstace/simplefeatures/geom"
)

// boundary is a ~600m square at lat 38°, lon -120°, sized so the fixture road
// and parking lot fit inside the bbox-derived hex grid with margin.
const boundary = `{"type":"Polygon","coordinates":[[[-120.003,37.998],[-119.997,37.998],[-119.997,38.002],[-120.003,38.002],[-120.003,37.998]]]}`

// roadFeature is a horizontal road, ~440m long; explicit width=20m so the
// buffer is a 440m × 20m rectangle (~8800 sqm before clipping).
var roadFeature = db.Feature{
	ID:           "road1",
	ResourceType: resource.TypeRoads,
	Tags:         map[string]string{"highway": "residential", "width": "20"},
	GeometryJSON: `{"type":"LineString","coordinates":[[-120.0025,38.0],[-119.9975,38.0]]}`,
}

// parkingFeature is a ~50m × 10m lot centered on roadFeature and entirely
// inside its 20m-wide buffer, so their union equals the road buffer alone.
var parkingFeature = db.Feature{
	ID:           "park1",
	ResourceType: resource.TypeParking,
	Tags:         map[string]string{"amenity": "parking"},
	GeometryJSON: `{"type":"Polygon","coordinates":[[[-120.000285,37.99996],[-119.999715,37.99996],[-119.999715,38.00004],[-120.000285,38.00004],[-120.000285,37.99996]]]}`,
}

// roadAndParking is a ListFeatures that holds roadFeature and parkingFeature
// and no sidewalks.
func roadAndParking(_ context.Context, rt resource.Type) ([]db.Feature, error) {
	switch rt { //nolint:exhaustive // test fixture: other resource types are intentionally empty
	case resource.TypeRoads:
		return []db.Feature{roadFeature}, nil
	case resource.TypeParking:
		return []db.Feature{parkingFeature}, nil
	default:
		return nil, nil
	}
}

// combinedFactory is a Factory for one test city over store.
func combinedFactory(store db.Store) (*config.Config, *cmdutil.Factory) {
	cfg := &config.Config{Cities: []config.CityConfig{{Name: "Test City"}}}
	ios, _, _, _ := iostreams.Test()
	return cfg, &cmdutil.Factory{
		IOStreams:   ios,
		UnitSystem:  func() units.System { return units.Metric },
		CityDB:      func() (db.Store, error) { return store, nil },
		CurrentCity: func() (*config.CityConfig, error) { return &cfg.Cities[0], nil },
		Config:      func() (*config.Config, error) { return cfg, nil },
	}
}

// TestRunCombined_DedupesCrossResourceOverlap exercises the combined dedupe end-to-end:
// when a road buffer and a parking polygon overlap, the "combined" row's area
// is strictly less than the sum of per-resource areas computed against the same
// hex grid; summing per-resource rows instead would inflate paved_share by
// the overlap.
func TestRunCombined_DedupesCrossResourceOverlap(t *testing.T) {
	ctx := context.Background()

	store := &dbtest.MockStore{
		GetBoundaryFunc:  func(_ context.Context) (string, error) { return boundary, nil },
		ListFeaturesFunc: roadAndParking,
		Digests:          map[string]string{"boundary": "b", "roads": "r", "parking": "p", "facility-fire": "f"},
	}

	cfg, f := combinedFactory(store)

	if err := RunCombined(ctx, f, nil, nil); err != nil {
		t.Fatalf("RunCombined: %v", err)
	}

	combined, ok, err := results.LoadTotal(ctx, store, resource.CombinedAll)
	if err != nil || !ok {
		t.Fatalf("no %q totals were saved (got: %+v, %v)", resource.CombinedAll, store.CityMetrics, err)
	}
	// The combined run records the boundary, every pavement input and the
	// road widths, and only those (an absent one as "").
	if want := map[string]string{"boundary": "b", "roads": "r", "parking": "p", "sidewalks": "", "attr:roads:width": ""}; !maps.Equal(store.RunInputs[combined.RunID], want) {
		t.Errorf("combined run inputs = %v, want %v", store.RunInputs[combined.RunID], want)
	}
	if combined.Area <= 0 {
		t.Fatalf("combined.Area = %v; want > 0", combined.Area)
	}

	// Compute per-resource areas against the same projection and hex grid
	// RunCombined uses internally. Anything else would compare apples to
	// oranges (different hex tiling clips features differently).
	bbox, err := geo.BBoxFromGeoJSON(boundary)
	if err != nil {
		t.Fatalf("BBoxFromGeoJSON: %v", err)
	}
	lon, lat := geo.CenterFromBBox(bbox)
	proj := geo.NewUTMProjector(lon, lat)
	hexEdge := cfg.ResolvedHexEdge(&cfg.Cities[0])
	minX, minY := proj.ToProjected(bbox[1], bbox[0])
	maxX, maxY := proj.ToProjected(bbox[3], bbox[2])
	hexes := geo.HexGrid(minX, minY, maxX, maxY, hexEdge)
	if bg, _, err := geo.GeoJSONToProjectedGeometry(boundary, proj); err == nil && !bg.IsEmpty() {
		hexes = geo.NewBoundary(bg).ClipHexes(t.Context(), hexes, nil)
	}

	areaForResource := func(t *testing.T, rt resource.Source, feat db.Feature) float64 {
		t.Helper()
		bufs := resource.Geoms(rt.BufferFeaturesPaired(t.Context(), []resource.Feature{{
			ID:           feat.ID,
			Tags:         feat.Tags,
			GeometryJSON: feat.GeometryJSON,
		}}, proj))
		stats := geo.ComputeHexStats(t.Context(), hexes, geo.NewGeomIndexFromGeoms(bufs), string(rt.Type()), nil)
		var sum float64
		for _, s := range stats {
			sum += s.Area
		}
		return sum
	}

	roadsArea := areaForResource(t, &resource.Pavement{}, roadFeature)
	parkingArea := areaForResource(t, &resource.Parking{}, parkingFeature)

	if roadsArea <= 0 || parkingArea <= 0 {
		t.Fatalf("expected positive per-resource areas; got roads=%v parking=%v", roadsArea, parkingArea)
	}

	sum := roadsArea + parkingArea
	if combined.Area >= sum {
		t.Errorf("combined area %v >= per-resource sum %v (roads=%v, parking=%v) — overlap was not deduped",
			combined.Area, sum, roadsArea, parkingArea)
	}
}

// TestRunCombined_NoFeaturesSkipsSave verifies the early-return path when no
// resource has any features: RunCombined logs and skips without writing a
// "combined" row that would later be misread as zero-paved.
func TestRunCombined_NoFeaturesSkipsSave(t *testing.T) {
	ctx := context.Background()

	store := &dbtest.MockStore{
		GetBoundaryFunc:  func(_ context.Context) (string, error) { return boundary, nil },
		ListFeaturesFunc: func(_ context.Context, _ resource.Type) ([]db.Feature, error) { return nil, nil },
	}

	_, f := combinedFactory(store)

	if err := RunCombined(ctx, f, nil, nil); err != nil {
		t.Fatalf("RunCombined: %v", err)
	}
	if len(store.CityMetrics) > 0 {
		t.Errorf("city totals were saved on the no-features path; expected early return: %+v", store.CityMetrics)
	}
}

// commitSpy records whether store's latest compute was committed.
func commitSpy(store *dbtest.MockStore) *bool {
	committed := new(bool)
	store.CommitLatestFunc = func(context.Context, string, map[string]int64) error {
		*committed = true
		return nil
	}
	return committed
}

// TestRunCombined_ResourceLoadFailureSavesNothing: when a resource's features
// cannot be read, the pass fails naming that resource and saves no total. A
// total of the remaining layers would read as the city's whole paved area.
func TestRunCombined_ResourceLoadFailureSavesNothing(t *testing.T) {
	errLocked := errors.New("database is locked")
	store := &dbtest.MockStore{
		GetBoundaryFunc: func(_ context.Context) (string, error) { return boundary, nil },
		ListFeaturesFunc: func(ctx context.Context, rt resource.Type) ([]db.Feature, error) {
			if rt == resource.TypeParking {
				return nil, errLocked
			}
			return roadAndParking(ctx, rt)
		},
	}
	committed := commitSpy(store)
	_, f := combinedFactory(store)

	err := RunCombined(t.Context(), f, nil, nil)

	var resErr *CombinedResourceError
	if !errors.As(err, &resErr) || resErr.Resource != resource.TypeParking {
		t.Fatalf("RunCombined error = %v, want a CombinedResourceError for parking", err)
	}
	if !errors.Is(err, errLocked) {
		t.Errorf("RunCombined error = %v, want it to wrap the store's error", err)
	}
	if len(store.CityMetrics) > 0 {
		t.Errorf("a combined total was saved without parking: %+v", store.CityMetrics)
	}
	if *committed {
		t.Error("the failed pass committed its draft")
	}
}

// unbufferable is a Source whose features never yield a geometry.
type unbufferable struct{ resource.Source }

func (unbufferable) BufferFeaturesPaired(context.Context, []resource.Feature, geo.Projector) []resource.BufferedFeature {
	return nil
}

// TestBufferAllResources: a source with no stored features is left out of the
// union, while one whose stored features yield no geometry fails it.
func TestBufferAllResources(t *testing.T) {
	store := &dbtest.MockStore{ListFeaturesFunc: roadAndParking}
	b, err := LoadBoundary(t.Context(), &dbtest.MockStore{
		GetBoundaryFunc: func(_ context.Context) (string, error) { return boundary, nil },
	}, &config.CityConfig{Name: "Test City"}, io.Discard)
	if err != nil {
		t.Fatalf("LoadBoundary: %v", err)
	}
	proj := b.Proj

	t.Run("empty source is left out", func(t *testing.T) {
		bufs, err := bufferAllResources(t.Context(), store, resource.All, proj, io.Discard)
		if err != nil {
			t.Fatalf("bufferAllResources: %v", err)
		}
		if len(bufs.all) != 2 || bufs.allCount != 2 {
			t.Errorf("got %d geometries from %d features, want the road and the lot", len(bufs.all), bufs.allCount)
		}
	})

	t.Run("a source with nothing to measure is left out", func(t *testing.T) {
		platforms := &dbtest.MockStore{ListFeaturesFunc: func(ctx context.Context, rt resource.Type) ([]db.Feature, error) {
			if rt == resource.TypeRoads {
				return []db.Feature{{ID: "p", ResourceType: rt, Tags: map[string]string{"highway": "platform"}, GeometryJSON: roadFeature.GeometryJSON}}, nil
			}
			return roadAndParking(ctx, rt)
		}}
		bufs, err := bufferAllResources(t.Context(), platforms, resource.All, proj, io.Discard)
		if err != nil {
			t.Fatalf("bufferAllResources: %v", err)
		}
		if len(bufs.all) != 1 || bufs.allCount != 1 {
			t.Errorf("got %d geometries from %d features, want the lot alone", len(bufs.all), bufs.allCount)
		}
	})

	t.Run("unbufferable source fails", func(t *testing.T) {
		sources := []resource.Source{&resource.Pavement{}, unbufferable{&resource.Parking{}}}
		_, err := bufferAllResources(t.Context(), store, sources, proj, io.Discard)
		var resErr *CombinedResourceError
		if !errors.As(err, &resErr) || resErr.Resource != resource.TypeParking {
			t.Fatalf("bufferAllResources error = %v, want a CombinedResourceError for parking", err)
		}
	})

	t.Run("cancellation is not a resource failure", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		_, err := bufferAllResources(ctx, store, resource.All, proj, io.Discard)
		var resErr *CombinedResourceError
		if !errors.Is(err, context.Canceled) || errors.As(err, &resErr) {
			t.Fatalf("bufferAllResources error = %v, want context.Canceled and no CombinedResourceError", err)
		}
	})
}

// TestRunCombined_UnusableBoundaryFails: a standalone combined pass builds its
// own grid, and fails rather than union over the unclipped lattice.
func TestRunCombined_UnusableBoundaryFails(t *testing.T) {
	const collinear = `{"type":"MultiPolygon","coordinates":[[[[-120.003,37.998],[-119.997,38.002],[-120.003,37.998]]]]}`
	store := &dbtest.MockStore{
		GetBoundaryFunc:  func(_ context.Context) (string, error) { return collinear, nil },
		ListFeaturesFunc: roadAndParking,
	}
	committed := commitSpy(store)
	_, f := combinedFactory(store)

	err := RunCombined(t.Context(), f, nil, nil)
	if !errors.Is(err, geo.ErrNoClipBoundary) {
		t.Fatalf("RunCombined error = %v, want one wrapping geo.ErrNoClipBoundary", err)
	}
	if len(store.CityMetrics) > 0 || *committed {
		t.Errorf("saved %d rows, committed=%v; want nothing stored", len(store.CityMetrics), *committed)
	}
}

// TestCityFootprint_NeverExceedsTheCityParts: a city street crossing a
// state road of a higher class gives the crossing to the state in the road
// split (roads:city), and the city footprint must agree: a union of whole
// city features would keep the crossing, and the footprint would come out
// larger than roads:city + parking:city + sidewalks:city. A city lot over
// the city street is counted once.
func TestCityFootprint_NeverExceedsTheCityParts(t *testing.T) {
	state := db.Feature{
		ID: "state1", ResourceType: resource.TypeRoads,
		Tags:         map[string]string{"highway": "primary", "ref": "SR 84", "width": "20"},
		GeometryJSON: `{"type":"LineString","coordinates":[[-120.0,37.9985],[-120.0,38.0015]]}`,
	}
	store := &dbtest.MockStore{ListFeaturesFunc: func(_ context.Context, rt resource.Type) ([]db.Feature, error) {
		switch rt { //nolint:exhaustive // test fixture: other resource types are intentionally empty
		case resource.TypeRoads:
			return []db.Feature{roadFeature, state}, nil
		case resource.TypeParking:
			return []db.Feature{parkingFeature}, nil
		default:
			return nil, nil
		}
	}}
	city := &config.CityConfig{Name: "Test City"}
	b, err := LoadBoundary(t.Context(), &dbtest.MockStore{
		GetBoundaryFunc: func(_ context.Context) (string, error) { return boundary, nil },
	}, city, io.Discard)
	if err != nil {
		t.Fatalf("LoadBoundary: %v", err)
	}
	proj := b.Proj
	hexes := BuildClippedHexGrid(t.Context(), &config.Config{Cities: []config.CityConfig{*city}}, city, b)
	bufs, err := bufferAllResources(t.Context(), store, resource.All, proj, io.Discard)
	if err != nil {
		t.Fatalf("bufferAllResources: %v", err)
	}
	if filter.ClassifyJurisdiction(state.Tags) == filter.JurisdictionCity || filter.ClassifyJurisdiction(roadFeature.Tags) != filter.JurisdictionCity {
		t.Fatal("fixture: the crossing road must be another owner's and the street the city's")
	}

	// The city's parts, as their own passes measure them.
	var roadsCity float64
	for _, sh := range cityShares(partitionRoads(t.Context(), bufs.roads, hexes, nil)) {
		roadsCity += sh.Area
	}
	var parkingCity float64
	for _, s := range geo.ComputeHexStats(t.Context(), hexes, geo.NewGeomIndexFromGeoms(bufs.cityOver), "parking", nil) {
		parkingCity += s.Area
	}
	// The whole city street, crossing included.
	var wholeStreet float64
	for _, s := range geo.ComputeHexStats(t.Context(), hexes, geo.NewGeomIndexFromGeoms([]geom.Geometry{bufs.roads[0].Geom}), "roads", nil) {
		wholeStreet += s.Area
	}
	if !(roadsCity < wholeStreet-100) {
		t.Fatalf("fixture: the state road should take the ~400 m² crossing from the city street (city share %v, whole %v)", roadsCity, wholeStreet)
	}

	got := cityFootprint(t.Context(), bufs, hexes)
	if got > roadsCity+parkingCity+1e-6 {
		t.Errorf("city footprint %v exceeds roads:city %v + parking:city %v", got, roadsCity, parkingCity)
	}
	// The lot sits on the crossing: the part of it inside the state road is
	// the city's parking, so it counts, but the rest of the crossing does
	// not, so the footprint is short of the whole street (as a union of
	// whole city features would not be).
	if !(got > roadsCity+1) || !(got < wholeStreet-1) {
		t.Errorf("city footprint = %v, want between the city's road share %v and the whole street %v", got, roadsCity, wholeStreet)
	}
}
