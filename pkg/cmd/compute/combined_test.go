package compute

import (
	"context"
	"errors"
	"io"
	"maps"
	"strings"
	"testing"

	"github.com/jcrussell/solvent-streets/internal/config"
	"github.com/jcrussell/solvent-streets/internal/db"
	"github.com/jcrussell/solvent-streets/internal/db/dbtest"
	"github.com/jcrussell/solvent-streets/internal/filter"
	"github.com/jcrussell/solvent-streets/internal/geo"
	"github.com/jcrussell/solvent-streets/internal/geo/geotest"
	"github.com/jcrussell/solvent-streets/internal/hint"
	"github.com/jcrussell/solvent-streets/internal/resource"
	"github.com/jcrussell/solvent-streets/internal/results"
	"github.com/jcrussell/solvent-streets/pkg/cmd/cmdtest"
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
	Tags:         map[string]string{"amenity": "parking", "access": "yes"},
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
	return cfg, cmdtest.Factory(ios, store, &cfg.Cities[0], cfg)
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
		hexes = geotest.Must(geo.NewBoundary(bg).ClipHexes(t.Context(), hexes, nil))
	}

	areaForResource := func(t *testing.T, rt resource.Source, feat db.Feature) float64 {
		t.Helper()
		bufs := resource.Geoms(rt.BufferFeaturesPaired(t.Context(), []resource.Feature{{
			ID:           feat.ID,
			Tags:         feat.Tags,
			GeometryJSON: feat.GeometryJSON,
		}}, proj))
		stats := geotest.Must(geo.ComputeHexStats(t.Context(), hexes, geo.NewGeomIndexFromGeoms(bufs), string(rt.Type()), nil))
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

// TestRunCombined_UnpavedRoads: a gravel street adds nothing to either
// combined total, and a city whose own streets are all gravel still has a
// city total, of nothing, beside its every-owner one.
func TestRunCombined_UnpavedRoads(t *testing.T) {
	gravel := db.Feature{ID: "gravel", ResourceType: resource.TypeRoads,
		Tags:         map[string]string{"highway": "residential", "width": "20", "surface": "gravel"},
		GeometryJSON: `{"type":"LineString","coordinates":[[-120.0025,38.001],[-119.9975,38.001]]}`}
	state := roadFeature
	state.Tags = map[string]string{"highway": "primary", "width": "20", "ref": "CA 84"}
	totals := func(t *testing.T, roads ...db.Feature) (all, city results.Totals) {
		t.Helper()
		store := &dbtest.MockStore{
			GetBoundaryFunc: func(_ context.Context) (string, error) { return boundary, nil },
			ListFeaturesFunc: func(_ context.Context, rt resource.Type) ([]db.Feature, error) {
				if rt != resource.TypeRoads {
					return nil, nil
				}
				return roads, nil
			},
		}
		_, f := combinedFactory(store)
		if err := RunCombined(t.Context(), f, nil, nil); err != nil {
			t.Fatal(err)
		}
		for rt, into := range map[resource.Type]*results.Totals{resource.CombinedAll: &all, resource.CombinedCity: &city} {
			got, ok, err := results.LoadTotal(t.Context(), store, rt)
			if err != nil || !ok {
				t.Fatalf("no %s total (%v)", rt, err)
			}
			*into = got
		}
		return all, city
	}

	wantAll, wantCity := totals(t, roadFeature)
	all, city := totals(t, roadFeature, gravel)
	if all.Area != wantAll.Area || city.Area != wantCity.Area || city.Area <= 0 {
		t.Errorf("areas %v and %v with a gravel street, want the paved street's %v and %v", all.Area, city.Area, wantAll.Area, wantCity.Area)
	}

	all, city = totals(t, state, gravel)
	if all.Area <= 0 || city.Area != 0 || city.Features != 1 {
		t.Errorf("a city with only gravel streets: every owner %v m², city %v m² of %d features; want the state road's area, and none of 1", all.Area, city.Area, city.Features)
	}

	// With no pavement at all the totals are zeros, not absent: a city with a
	// roads part and no combined one could never be put in a snapshot.
	all, city = totals(t, gravel)
	if all.Area != 0 || all.Features != 1 || city.Area != 0 || city.Features != 1 {
		t.Errorf("only gravel: every owner %+v, city %+v; want no area of 1 feature in both", all, city)
	}
}

// TestCombined_FailureNamesTheFeature: a shape neither combined pass can
// measure fails it with the feature and the command that shows it.
func TestCombined_FailureNamesTheFeature(t *testing.T) {
	rect := func(x0, y0, x1, y1 float64) geom.Geometry {
		return geom.NewPolygon([]geom.LineString{geom.NewLineString(geom.NewSequence(
			[]float64{x0, y0, x1, y0, x1, y1, x0, y1, x0, y0}, geom.DimXY))}).AsGeometry()
	}
	crossed := geom.NewPolygon([]geom.LineString{geom.NewLineString(geom.NewSequence(
		[]float64{180, 180, 220, 220, 220, 180, 180, 220, 180, 180}, geom.DimXY))}).AsGeometry()
	road := resource.BufferedFeature{Feature: resource.Feature{ID: "osm:way:1", Tags: map[string]string{"highway": "residential"}}, Geom: rect(0, 180, 400, 190)}
	lot := resource.BufferedFeature{Feature: resource.Feature{ID: "osm:way:2"}, Geom: crossed}
	bufs := combinedBuffers{
		all: []resource.BufferedFeature{road, lot}, allTypes: []resource.Type{resource.TypeRoads, resource.TypeParking},
		roads: []resource.BufferedFeature{road}, cityOver: []resource.BufferedFeature{lot}, overTypes: []resource.Type{resource.TypeParking},
	}
	hexes := geo.HexGrid(0, 0, 400, 400, 60)
	ios, _, _, _ := iostreams.Test()
	store := &dbtest.MockStore{}
	cr := &combinedRunner{store: store, io: ios, city: &config.CityConfig{Name: "Test City"}}
	for name, pass := range map[string]combinedPass{
		"every owner": {hexes: hexes, buffered: bufs.all, typeOf: bufs.allType, label: resource.CombinedAll},
		"the city": {hexes: hexes, typeOf: bufs.footprintType, label: resource.CombinedCity,
			area: func(ctx context.Context) (float64, error) { return cityFootprint(ctx, bufs, hexes) }},
	} {
		err := cr.save(t.Context(), pass)
		if err == nil || !strings.Contains(err.Error(), " at osm:way:2: ") {
			t.Errorf("%s: error = %v, want one naming the lot", name, err)
			continue
		}
		if got := strings.Join(hint.Hints(err), "\n"); !strings.Contains(got, "pvmt --city test-city parking show osm:way:2") {
			t.Errorf("%s: hint = %q, want the lot shown", name, got)
		}
	}
	if len(store.CityMetrics) > 0 {
		t.Error("a total was saved beside the failure")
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
	_, f := combinedFactory(store)

	err := RunCombined(t.Context(), f, nil, nil)

	resErr, ok := errors.AsType[*CombinedResourceError](err)
	if !ok || resErr.Resource != resource.TypeParking {
		t.Fatalf("RunCombined error = %v, want a CombinedResourceError for parking", err)
	}
	if !errors.Is(err, errLocked) {
		t.Errorf("RunCombined error = %v, want it to wrap the store's error", err)
	}
	if len(store.CityMetrics) > 0 {
		t.Errorf("a combined total was saved without parking: %+v", store.CityMetrics)
	}
	if len(store.Commits) != 0 {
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
		resErr, ok := errors.AsType[*CombinedResourceError](err)
		if !ok || resErr.Resource != resource.TypeParking {
			t.Fatalf("bufferAllResources error = %v, want a CombinedResourceError for parking", err)
		}
	})

	t.Run("cancellation is not a resource failure", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		_, err := bufferAllResources(ctx, store, resource.All, proj, io.Discard)
		_, ok := errors.AsType[*CombinedResourceError](err)
		if !errors.Is(err, context.Canceled) || ok {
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
	_, f := combinedFactory(store)

	err := RunCombined(t.Context(), f, nil, nil)
	if !errors.Is(err, geo.ErrNoClipBoundary) {
		t.Fatalf("RunCombined error = %v, want one wrapping geo.ErrNoClipBoundary", err)
	}
	if len(store.CityMetrics) > 0 || len(store.Commits) != 0 {
		t.Errorf("saved %d rows, commits %v; want nothing stored", len(store.CityMetrics), store.Commits)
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
	hexes := geotest.Must(BuildClippedHexGrid(t.Context(), &config.Config{Cities: []config.CityConfig{*city}}, city, b))
	bufs, err := bufferAllResources(t.Context(), store, resource.All, proj, io.Discard)
	if err != nil {
		t.Fatalf("bufferAllResources: %v", err)
	}
	if filter.IsCity(state.Tags) || !filter.IsCity(roadFeature.Tags) {
		t.Fatal("fixture: the crossing road must be another owner's and the street the city's")
	}

	// The city's parts, as their own passes measure them.
	var roadsCity float64
	for _, sh := range cityShares(geotest.Must(partitionRoads(t.Context(), bufs.roads, hexes, nil))) {
		roadsCity += sh.Area
	}
	var parkingCity float64
	for _, s := range geotest.Must(geo.ComputeHexStats(t.Context(), hexes, geo.NewGeomIndexFromGeoms(resource.Geoms(bufs.cityOver)), "parking", nil)) {
		parkingCity += s.Area
	}
	// The whole city street, crossing included.
	var wholeStreet float64
	for _, s := range geotest.Must(geo.ComputeHexStats(t.Context(), hexes, geo.NewGeomIndexFromGeoms([]geom.Geometry{bufs.roads[0].Geom}), "roads", nil)) {
		wholeStreet += s.Area
	}
	if !(roadsCity < wholeStreet-100) {
		t.Fatalf("fixture: the state road should take the ~400 m² crossing from the city street (city share %v, whole %v)", roadsCity, wholeStreet)
	}

	got := geotest.Must(cityFootprint(t.Context(), bufs, hexes))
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
