package geo

import (
	"errors"
	"math"
	"strings"
	"testing"

	"github.com/peterstace/simplefeatures/geom"

	"github.com/jcrussell/solvent-streets/internal/geo/geotest"
)

// bowtie is a self-intersecting polygon around (x, y): parsed without
// validation, it makes every overlay it takes part in fail.
func bowtie(t *testing.T, x, y float64) geom.Geometry {
	t.Helper()
	ring := geom.NewLineString(geom.NewSequence([]float64{
		x - 50, y - 50, x + 50, y + 50, x + 50, y - 50, x - 50, y + 50, x - 50, y - 50}, geom.DimXY))
	g := geom.NewPolygon([]geom.LineString{ring}).AsGeometry()
	if _, err := geom.Intersection(g, makeRect(x-40, y-40, x+200, y+200)); err == nil {
		t.Fatal("fixture: the overlay accepted the bowtie, so no test here reaches a failure")
	}
	return g
}

// TestHexPasses_OverlayFailureIsAnError: a geometry that cannot be measured in
// a hex fails the pass, naming the hex. Leaving it out would store the city
// with part of its pavement missing and nothing to say so.
func TestHexPasses_OverlayFailureIsAnError(t *testing.T) {
	hexes := HexGrid(0, 0, 400, 400, 60)
	good, bad := makeRect(0, 180, 400, 190), bowtie(t, 200, 200)
	geoms := []geom.Geometry{good, bad}
	for name, pass := range map[string]func() (int, error){
		"coverage": func() (int, error) {
			out, err := ComputeHexStats(t.Context(), hexes, NewGeomIndexFromGeoms(geoms), "roads", nil)
			return len(out), err
		},
		"partition": func() (int, error) {
			_, out, err := ComputeHexPartition(t.Context(), hexes, geoms, []string{"a", "b"}, []string{"a", "b"}, nil)
			return len(out), err
		},
		"weighted shares": func() (int, error) {
			// A weight is spread over the geom's area, and the lobes of an even
			// bowtie cancel.
			lopsided := geom.NewPolygon([]geom.LineString{geom.NewLineString(geom.NewSequence([]float64{
				100, 100, 300, 300, 300, 100, 100, 220, 100, 100}, geom.DimXY))}).AsGeometry()
			out, err := ComputeHexWeightedSharesN(t.Context(), hexes, []geom.Geometry{good, lopsided}, [][]float64{{1, 1}}, nil)
			return len(out), err
		},
		"clip, whole": func() (int, error) {
			out, err := NewBoundary(bad).ClipHexes(t.Context(), hexes, nil)
			return len(out), err
		},
		"clip, local": func() (int, error) {
			b := NewBoundary(bad)
			b.valid = true // as if it had passed, to take the quadtree
			out, err := b.ClipHexes(t.Context(), hexes, nil)
			return len(out), err
		},
	} {
		t.Run(name, func(t *testing.T) {
			n, err := pass()
			if err == nil || !strings.Contains(err.Error(), "hex:") {
				t.Fatalf("error = %v, want one naming a hex", err)
			}
			if n != 0 {
				t.Errorf("%d results beside the error, want none", n)
			}
		})
	}
}

// TestHexError_NamesTheGeometry: the error points at the input geometry that
// failed, so the caller can name the feature.
func TestHexError_NamesTheGeometry(t *testing.T) {
	hexes := HexGrid(0, 0, 400, 400, 60)
	geoms := []geom.Geometry{makeRect(0, 180, 400, 190), bowtie(t, 200, 200)}
	_, _, err := ComputeHexPartition(t.Context(), hexes, geoms, []string{"a", "b"}, []string{"a", "b"}, nil)
	names := []string{"way 1", "way 2"}
	err = NameGeom(err, func(i int) string { return names[i] })
	if err == nil || !strings.Contains(err.Error(), " at way 2: ") {
		t.Errorf("error = %v, want it to name way 2", err)
	}
	if _, err := NewBoundary(geoms[1]).ClipHexes(t.Context(), hexes, nil); err != nil {
		if got := NameGeom(err, func(int) string { return "a feature" }).Error(); strings.Contains(got, "a feature") {
			t.Errorf("a boundary failure names a feature: %s", got)
		}
	}
}

// TestOverlay_RetriesRebuilt: an overlay that fails is tried again on rebuilt
// shapes, which must cover the same ground; an invalid shape is never rebuilt,
// since that can drop part of it.
func TestOverlay_RetriesRebuilt(t *testing.T) {
	failure := errors.New("side location conflict")
	calls := 0
	failsOnce := func(gs []geom.Geometry) (geom.Geometry, error) {
		if calls++; calls == 1 {
			return geom.Geometry{}, failure
		}
		return UnionAll(gs)
	}
	got, err := overlay([]geom.Geometry{makeRect(0, 0, 10, 10), makeRect(5, 0, 15, 10)}, failsOnce)
	if err != nil || calls != 2 || got.Area() != 150 {
		t.Errorf("area %v after %d calls, error %v; want 150 after 2", got.Area(), calls, err)
	}

	calls = 0
	if _, err := overlay([]geom.Geometry{makeRect(0, 0, 10, 10), bowtie(t, 0, 0)}, failsOnce); !errors.Is(err, failure) || calls != 1 {
		t.Errorf("an invalid shape: error %v after %d calls, want the first failure and no retry", err, calls)
	}

	always := func([]geom.Geometry) (geom.Geometry, error) { return geom.Geometry{}, failure }
	if _, err := overlay([]geom.Geometry{makeRect(0, 0, 10, 10)}, always); !errors.Is(err, failure) {
		t.Errorf("error = %v, want the failure", err)
	}
}

// TestClipHexesPartial_KeepsTheRest: a clip for display returns the hexes that
// did clip beside the error, by either route.
func TestClipHexesPartial_KeepsTheRest(t *testing.T) {
	hexes := HexGrid(-600, -600, 700, 700, 60)
	city := geom.NewMultiPolygon([]geom.Polygon{
		makeRect(-500, -500, 0, 600).MustAsPolygon(), bowtie(t, 400, 200).MustAsPolygon()}).AsGeometry()
	for _, local := range []bool{false, true} {
		b := NewBoundary(city)
		b.valid = local
		kept, err := b.ClipHexesPartial(t.Context(), hexes, nil)
		he, ok := errors.AsType[*HexError](err)
		if !ok {
			t.Fatalf("local %v: error = %v, want a HexError", local, err)
		}
		var area float64
		for _, h := range kept {
			area += h.Geom.Area()
		}
		if he.Failed == 0 || area < 500*1100-1 {
			t.Errorf("local %v: %d failed and %.0f m² kept; want the whole rectangle, %d m²", local, he.Failed, area, 500*1100)
		}
		if all, err := b.ClipHexes(t.Context(), hexes, nil); err == nil || all != nil {
			t.Errorf("local %v: ClipHexes returned %d hexes and error %v, want only an error", local, len(all), err)
		}
	}
}

// TestPrepareBoundary_RepairsOverlappingHoles: holes that overlap by more than
// a sliver, or repeat, are merged too. The stored shape's own area counts their
// shared ground twice, so it is no measure of the repair.
func TestPrepareBoundary_RepairsOverlappingHoles(t *testing.T) {
	const hole = `[[-122.46,37.54],[-122.46,37.56],[-122.44,37.56],[-122.44,37.54],[-122.46,37.54]]`
	for name, second := range map[string]string{
		"the same hole twice": hole,
		"a quarter shared":    `[[-122.45,37.55],[-122.45,37.57],[-122.43,37.57],[-122.43,37.55],[-122.45,37.55]]`,
		"one in the other":    `[[-122.455,37.545],[-122.455,37.55],[-122.45,37.55],[-122.45,37.545],[-122.455,37.545]]`,
	} {
		t.Run(name, func(t *testing.T) {
			b, err := PrepareBoundary(`{"type":"Polygon","coordinates":[
				[[-122.5,37.5],[-122.4,37.5],[-122.4,37.6],[-122.5,37.6],[-122.5,37.5]],` + hole + `,` + second + `]}`)
			if err != nil {
				t.Fatal(err)
			}
			if err := b.Geom.Validate(); err != nil {
				t.Fatalf("the prepared boundary is invalid: %v", err)
			}
			// Each hundredth of a degree square holds the same ground here, near
			// enough: the outline is 100 of them.
			missing := map[string]float64{"the same hole twice": 4, "a quarter shared": 7, "one in the other": 4}[name]
			outline := geom.NewPolygon([]geom.LineString{b.Geom.MustAsPolygon().ExteriorRing()}).AsGeometry().Area()
			if got := 100 * (1 - b.Geom.Area()/outline); math.Abs(got-missing) > 0.05 {
				t.Errorf("the holes take %.2f%% of the outline, want %.0f%%", got, missing)
			}
			if area, err := BoundaryArea(t.Context(), b.GeoJSON); err != nil || math.Abs(area-b.Geom.Area()) > 1 {
				t.Errorf("BoundaryArea = %.0f m² (%v), want the prepared boundary's %.0f", area, err, b.Geom.Area())
			}
			if _, err := b.ClipHexes(t.Context(), CityLattice(b.Proj, b.BBox, 200), nil); err != nil {
				t.Error(err)
			}
		})
	}
}

// TestPrepareBoundary_RepairsInvalid: a stored boundary whose holes overlap by
// a sliver is repaired to one valid shape, so the clip has nothing to fail on:
// the grid covers the outline less both holes, whole and to the edge.
func TestPrepareBoundary_RepairsInvalid(t *testing.T) {
	const invalid = `{"type":"Polygon","coordinates":[
		[[-121.80,37.66],[-121.76,37.66],[-121.76,37.70],[-121.80,37.70],[-121.80,37.66]],
		[[-121.79,37.67],[-121.79,37.685],[-121.775,37.685],[-121.775,37.67],[-121.79,37.67]],
		[[-121.7751,37.675],[-121.7751,37.69],[-121.77,37.69],[-121.77,37.675],[-121.7751,37.675]]]}`
	b, err := PrepareBoundary(invalid)
	if err != nil {
		t.Fatal(err)
	}
	stored, _, _, err := GeoJSONToProjectedGeometryDropped(invalid, b.Proj)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Validate() == nil {
		t.Fatal("fixture: the stored boundary is valid")
	}
	if err := b.Geom.Validate(); err != nil {
		t.Fatalf("the prepared boundary is invalid: %v", err)
	}

	ring := func(lo, la, hi, ha float64) geom.Geometry {
		x0, y0 := b.Proj.ToProjected(lo, la)
		x1, y1 := b.Proj.ToProjected(hi, la)
		x2, y2 := b.Proj.ToProjected(hi, ha)
		x3, y3 := b.Proj.ToProjected(lo, ha)
		return geom.NewPolygon([]geom.LineString{geom.NewLineString(geom.NewSequence(
			[]float64{x0, y0, x1, y1, x2, y2, x3, y3, x0, y0}, geom.DimXY))}).AsGeometry()
	}
	holes := geotest.Must(geom.Union(ring(-121.79, 37.67, -121.775, 37.685), ring(-121.7751, 37.675, -121.77, 37.69)))
	want := geotest.Must(geom.Difference(ring(-121.80, 37.66, -121.76, 37.70), holes)).Area()

	var got float64
	for _, h := range geotest.Must(b.ClipHexes(t.Context(), CityLattice(b.Proj, b.BBox, 100), nil)) {
		got += h.Geom.Area()
	}
	if diff := got - want; diff > 1 || diff < -1 {
		t.Errorf("the grid covers %.0f m², want the outline less its holes, %.0f m²", got, want)
	}
}

// TestPrepareBoundary_LeavesAFigureEight: a ring that crosses itself has no one
// reading, and rebuilding it can drop a lobe, so it is left as stored for the
// clip to report rather than quietly replaced by part of the city.
func TestPrepareBoundary_LeavesAFigureEight(t *testing.T) {
	for name, ring := range map[string]string{
		"two large lobes": `[[-122.5,37.5],[-122.4,37.6],[-122.4,37.5],[-122.5,37.62],[-122.5,37.5]]`,
		// A ten-thousandth of the city: rebuilding drops it.
		"a small lobe": `[[-122.5,37.5],[-122.4,37.5],[-122.4,37.6],[-122.45,37.6],[-122.452,37.602],[-122.45,37.602],[-122.452,37.6],[-122.5,37.6],[-122.5,37.5]]`,
	} {
		t.Run(name, func(t *testing.T) {
			b, err := PrepareBoundary(`{"type":"Polygon","coordinates":[` + ring + `]}`)
			if err != nil {
				t.Fatal(err)
			}
			if b.valid {
				t.Error("the boundary was repaired")
			}
			if _, err := b.ClipHexes(t.Context(), CityLattice(b.Proj, b.BBox, 200), nil); err == nil {
				t.Error("the clip reports no failure")
			}
		})
	}
}
