package geo

import (
	"context"
	"maps"
	"math"
	"slices"
	"testing"

	"github.com/peterstace/simplefeatures/geom"

	"github.com/jcrussell/solvent-streets/internal/geo/geotest"
)

// partitionFixture is a set of labeled rectangles on a hex grid that covers
// them all, built to hold every kind of overlap:
//
//   - two residential blocks that overlap each other, [10,60]x[30,70] in all
//     (2000 m²);
//   - two primary strips that overlap each other, [30,95]x[40,60] in all
//     (1300 m²), crossing the residential block over [30,60]x[40,60] (600 m²);
//   - a secondary strip that touches nothing else (1200 m²);
//   - a service square wholly inside the residential block (100 m²);
//   - an "offgrid" square that lies outside the grid.
func partitionFixture() (hexes []Hex, geoms []geom.Geometry, labels []string) {
	add := func(g geom.Geometry, label string) {
		geoms = append(geoms, g)
		labels = append(labels, label)
	}
	add(makeRect(10, 30, 40, 70), "residential")
	add(makeRect(30, 30, 60, 70), "residential")
	add(makeRect(30, 40, 80, 60), "primary")
	add(makeRect(70, 40, 95, 60), "primary")
	add(makeRect(10, 80, 90, 95), "secondary")
	add(makeRect(12, 32, 22, 42), "service")
	add(makeRect(-500, -500, -400, -400), "offgrid")
	return HexGrid(0, 0, 100, 100, 20), geoms, labels
}

// sumByHex totals a per-hex breakdown by hex id.
func sumByHex(perHex []HexGroupArea) map[string]float64 {
	sums := map[string]float64{}
	for _, e := range perHex {
		sums[e.HexID] += e.Area
	}
	return sums
}

func assertAreas(t *testing.T, got, want map[string]float64) {
	t.Helper()
	keys := slices.Sorted(maps.Keys(want))
	if !slices.Equal(slices.Sorted(maps.Keys(got)), keys) {
		t.Fatalf("keys = %v, want %v", slices.Sorted(maps.Keys(got)), keys)
	}
	for _, k := range keys {
		if math.Abs(got[k]-want[k]) > 1e-6 {
			t.Errorf("%q = %v, want %v", k, got[k], want[k])
		}
	}
}

// TestComputeHexPartition_OverlapGoesToTheStrongerGroup: where two groups
// overlap, the area is counted once, under the group that comes first in the
// precedence, and a group wholly under a stronger one keeps its key at zero.
func TestComputeHexPartition_OverlapGoesToTheStrongerGroup(t *testing.T) {
	hexes, geoms, labels := partitionFixture()
	tests := []struct {
		name       string
		precedence []string
		want       map[string]float64
	}{
		{
			"primary over residential over service",
			[]string{"primary", "secondary", "residential", "service"},
			map[string]float64{"primary": 1300, "secondary": 1200, "residential": 2000 - 600, "service": 0, "offgrid": 0},
		},
		{
			"residential over primary",
			[]string{"residential", "primary", "secondary", "service"},
			map[string]float64{"primary": 1300 - 600, "secondary": 1200, "residential": 2000, "service": 0, "offgrid": 0},
		},
		{
			"service first takes its square out of the block",
			[]string{"service", "primary", "residential", "secondary"},
			map[string]float64{"primary": 1300, "secondary": 1200, "residential": 2000 - 600 - 100, "service": 100, "offgrid": 0},
		},
		{
			// primary and service are unlisted, so they rank after the
			// listed labels and, between themselves, by name.
			"an unlisted label ranks after every listed one",
			[]string{"residential", "secondary"},
			map[string]float64{"primary": 1300 - 600, "secondary": 1200, "residential": 2000, "service": 0, "offgrid": 0},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			totals, _ := mustPartition(t.Context(), hexes, geoms, labels, tt.precedence)
			assertAreas(t, totals, tt.want)
		})
	}
}

// TestComputeHexPartition_CoveredGroupHasNoEntry: a group lying wholly under
// stronger ones holds no share at all, not a sliver of float noise that a
// caller would store as a covered hex. The noise grows with the coordinates,
// so the case is run near the origin and at real UTM coordinates.
func TestComputeHexPartition_CoveredGroupHasNoEntry(t *testing.T) {
	for _, origin := range [][2]float64{{0, 0}, {583000, 4170000}} {
		ox, oy := origin[0], origin[1]
		hexes := HexGrid(ox, oy, ox+600, oy+600, 40)
		var geoms []geom.Geometry
		var labels []string
		// Primaries at many angles, each with a narrower residential way
		// drawn along it, wholly inside its buffer.
		for i := range 40 {
			f := float64(i)
			x0, y0 := ox+20+13.7*f, oy+15+7.3*f
			x1, y1 := x0+180-3.1*f, y0+40+9.9*f
			geoms = append(geoms, bufferedLine(t, x0, y0, x1, y1, 14), bufferedLine(t, x0, y0, x1, y1, 5))
			labels = append(labels, "primary", "residential")
		}
		totals, perHex := mustPartition(t.Context(), hexes, geoms, labels, []string{"primary", "residential"})
		for _, e := range perHex {
			if e.Label == "residential" {
				t.Errorf("at origin %v the covered group holds a share: %+v", origin, e)
			}
		}
		if totals["residential"] != 0 || totals["primary"] <= 0 {
			t.Errorf("at origin %v totals = %v, want all of it primary", origin, totals)
		}
	}
}

// bufferedLine is a straight road from (x0,y0) to (x1,y1), width meters wide.
func bufferedLine(t *testing.T, x0, y0, x1, y1, width float64) geom.Geometry {
	t.Helper()
	g, err := BufferLineString([][2]float64{{x0, y0}, {x1, y1}}, width)
	if err != nil {
		t.Fatal(err)
	}
	return g
}

// TestComputeHexPartition_GroupsSumToHexCoverage: whatever the precedence,
// the groups in a hex sum to that hex's coverage by all the geometries
// together, so a partition never loses or double-counts area.
func TestComputeHexPartition_GroupsSumToHexCoverage(t *testing.T) {
	hexes, geoms, labels := partitionFixture()
	coverage := map[string]float64{}
	for _, st := range geotest.Must(ComputeHexStats(t.Context(), hexes, NewGeomIndexFromGeoms(geoms), "all", nil)) {
		coverage[st.HexID] = st.Area
	}
	if len(coverage) < 2 {
		t.Fatal("fixture covers fewer than two hexes")
	}
	distinct := slices.Compact(slices.Sorted(slices.Values(labels)))
	for _, precedence := range [][]string{distinct, reversed(distinct), nil} {
		_, perHex := mustPartition(t.Context(), hexes, geoms, labels, precedence)
		assertAreas(t, sumByHex(perHex), coverage)
	}
}

// TestComputeHexPartition_InputOrderDoesNotMatter: the result depends on the
// geometries and the precedence, not on the order the geometries arrive in.
func TestComputeHexPartition_InputOrderDoesNotMatter(t *testing.T) {
	hexes, geoms, labels := partitionFixture()
	precedence := []string{"primary", "secondary", "residential", "service"}
	want, wantPerHex := mustPartition(t.Context(), hexes, geoms, labels, precedence)

	slices.Reverse(geoms)
	slices.Reverse(labels)
	got, gotPerHex := mustPartition(t.Context(), hexes, geoms, labels, precedence)
	assertAreas(t, got, want)
	if len(gotPerHex) != len(wantPerHex) {
		t.Fatalf("per-hex entries = %d, want %d", len(gotPerHex), len(wantPerHex))
	}
	for i := range wantPerHex {
		g, w := gotPerHex[i], wantPerHex[i]
		if g.HexID != w.HexID || g.Label != w.Label || math.Abs(g.Area-w.Area) > 1e-6 {
			t.Errorf("entry %d = %+v, want %+v", i, g, w)
		}
	}
}

// TestComputeHexPartition_PerHexOrder: entries come grouped by hex in grid
// order and, within a hex, in precedence order, each with positive area, so a
// caller folding them sums in the same order every run.
func TestComputeHexPartition_PerHexOrder(t *testing.T) {
	hexes, geoms, labels := partitionFixture()
	precedence := []string{"primary", "secondary", "residential", "service"}
	totals, perHex := mustPartition(t.Context(), hexes, geoms, labels, precedence)

	hexOrder := map[string]int{}
	for i, h := range hexes {
		hexOrder[h.ID] = i
	}
	sums := map[string]float64{"offgrid": 0, "service": 0}
	twoGroupHex := false
	for i, e := range perHex {
		if e.Area <= 0 {
			t.Errorf("entry %d has no area: %+v", i, e)
		}
		sums[e.Label] += e.Area
		if i == 0 {
			continue
		}
		prev := perHex[i-1]
		switch {
		case hexOrder[prev.HexID] > hexOrder[e.HexID]:
			t.Errorf("entries %d,%d out of hex order: %+v then %+v", i-1, i, prev, e)
		case prev.HexID == e.HexID:
			twoGroupHex = true
			if slices.Index(precedence, prev.Label) >= slices.Index(precedence, e.Label) {
				t.Errorf("entries %d,%d out of precedence order: %+v then %+v", i-1, i, prev, e)
			}
		}
	}
	if !twoGroupHex {
		t.Error("fixture has no hex holding two groups")
	}
	assertAreas(t, sums, totals)
}

// TestComputeHexPartition_LenMismatchReturnsEmpty: geoms and labels must be
// parallel; a mismatch returns empty results instead of indexing out of range.
func TestComputeHexPartition_LenMismatchReturnsEmpty(t *testing.T) {
	hexes := HexGrid(0, 0, 100, 100, 50)
	geoms := []geom.Geometry{makeRect(0, 0, 50, 50), makeRect(50, 50, 100, 100)}
	totals, perHex := mustPartition(t.Context(), hexes, geoms, []string{"only-one"}, nil)
	if totals == nil || len(totals) != 0 || len(perHex) != 0 {
		t.Errorf("mismatched lengths gave totals=%v perHex=%v, want empty", totals, perHex)
	}
}

func reversed(s []string) []string {
	out := slices.Clone(s)
	slices.Reverse(out)
	return out
}

// mustPartition is ComputeHexPartition where the test expects no failure.
func mustPartition(ctx context.Context, hexes []Hex, geoms []geom.Geometry, labels, precedence []string) (map[string]float64, []HexGroupArea) {
	totals, perHex, err := ComputeHexPartition(ctx, hexes, geoms, labels, precedence, nil)
	if err != nil {
		panic(err)
	}
	return totals, perHex
}
