package geo

import (
	"context"
	"errors"
	"math"
	"testing"

	"github.com/peterstace/simplefeatures/geom"

	"github.com/jcrussell/solvent-streets/internal/geo/geotest"
)

// TestHexGrid_Count pins the tiling of a 1 km square at a 100 m edge: the
// lattice is deterministic, so any change to the spacing, the margin or the
// envelope reject moves the count or the corner ids.
func TestHexGrid_Count(t *testing.T) {
	hexes := HexGrid(0, 0, 1000, 1000, 100)
	if len(hexes) != 56 {
		t.Fatalf("HexGrid over 1 km² at 100 m edge = %d hexes, want 56", len(hexes))
	}
	if first, last := hexes[0].ID, hexes[len(hexes)-1].ID; first != "hex:0:0" || last != "hex:7:5" {
		t.Errorf("corner ids = %s, %s; want hex:0:0, hex:7:5", first, last)
	}
}

func TestHexGrid_HexArea(t *testing.T) {
	hexes := HexGrid(0, 0, 500, 500, 100)
	if len(hexes) == 0 {
		t.Fatal("expected at least one hex")
	}
	// Area of regular hex with edge e: (3*sqrt(3)/2) * e^2
	expectedArea := 3 * math.Sqrt(3) / 2 * 100 * 100
	area := hexes[0].Geom.Area()
	if math.Abs(area-expectedArea)/expectedArea > 0.01 {
		t.Errorf("hex area = %f, want ~%f", area, expectedArea)
	}
}

func TestHexGrid_UniqueIDs(t *testing.T) {
	hexes := HexGrid(0, 0, 500, 500, 100)
	seen := make(map[string]bool)
	for _, h := range hexes {
		if seen[h.ID] {
			t.Errorf("duplicate hex ID: %s", h.ID)
		}
		seen[h.ID] = true
	}
}

func TestHexGrid_DegenerateInputsReturnNil(t *testing.T) {
	cases := []struct {
		name                   string
		minX, minY, maxX, maxY float64
		edge                   float64
	}{
		{"zero_edge", 0, 0, 100, 100, 0},
		{"negative_edge", 0, 0, 100, 100, -10},
		{"inverted_x", 100, 0, 0, 100, 10},
		{"inverted_y", 0, 100, 100, 0, 10},
		{"empty_x", 50, 0, 50, 100, 10},
		{"empty_y", 0, 50, 100, 50, 10},
		// The non-finite edges each need their own case: `edge <= 0` is false
		// for all three, so they slipped past the guard entirely and produced
		// one hex whose polygon was all NaN. That hex does NOT poison the
		// coverage math — its NaN envelope overlaps nothing, so the R-tree
		// search returns no candidates and ComputeHexStats returns early. The
		// outcome is a silently empty hex layer, i.e. a blank city.
		//
		// +Inf is the reachable one: resolveHexEdge gates on `> 0`, which is
		// false for NaN but true for +Inf, so a `hex_edge_m = inf` config
		// landed here before config grew its own finite guard.
		{"nan_edge", 0, 0, 1000, 1000, math.NaN()},
		{"pos_inf_edge", 0, 0, 1000, 1000, math.Inf(1)},
		{"neg_inf_edge", 0, 0, 1000, 1000, math.Inf(-1)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := HexGrid(tc.minX, tc.minY, tc.maxX, tc.maxY, tc.edge); got != nil {
				t.Errorf("expected nil for degenerate input, got %d hexes", len(got))
			}
		})
	}
}

func TestComputeHexStats_NoIntersection(t *testing.T) {
	hexes := HexGrid(0, 0, 500, 500, 100)
	// Index a geometry far away
	idx := NewGeomIndexFromGeoms([]geom.Geometry{makeRect(10000, 10000, 10100, 10100)})
	stats := geotest.Must(ComputeHexStats(context.Background(), hexes, idx, "roads", nil))
	if len(stats) != 0 {
		t.Errorf("expected 0 stats for non-intersecting, got %d", len(stats))
	}
}

func TestComputeHexStats_PartialIntersection(t *testing.T) {
	hexes := HexGrid(0, 0, 500, 500, 100)
	// Small rect that should intersect a few hexes
	idx := NewGeomIndexFromGeoms([]geom.Geometry{makeRect(100, 100, 200, 200)})
	stats := geotest.Must(ComputeHexStats(context.Background(), hexes, idx, "roads", nil))
	if len(stats) == 0 {
		t.Error("expected some hex stats for intersecting geometry")
	}
	for _, s := range stats {
		if s.PctCovered <= 0 || s.PctCovered > 100 {
			t.Errorf("invalid pct_covered: %f", s.PctCovered)
		}
		if s.Area <= 0 {
			t.Errorf("expected positive area, got %f", s.Area)
		}
	}
}

func TestComputeHexStats_DedupesOverlappingCandidates(t *testing.T) {
	// Two buffered "roads" overlap heavily at a crossing point inside one hex.
	// A sum-of-intersections approach would double-count the overlap and
	// report area greater than the hex area; the per-hex local union must
	// collapse the overlap so area stays bounded by hex area.
	hexes := HexGrid(0, 0, 100, 100, 50)
	horizontal := makeRect(0, 40, 100, 60)
	vertical := makeRect(40, 0, 60, 100)
	idx := NewGeomIndexFromGeoms([]geom.Geometry{horizontal, vertical})
	stats := geotest.Must(ComputeHexStats(context.Background(), hexes, idx, "roads", nil))
	if len(stats) == 0 {
		t.Fatal("expected at least one stat")
	}
	for _, s := range stats {
		if s.PctCovered > 100 {
			t.Errorf("pct_covered exceeded 100 despite clamp: %f", s.PctCovered)
		}
		// Overlap at the crossing is a 20x20 patch; summing intersections
		// naively would inflate area by ~400 sqm per hex that contains
		// both arms. Confirm we stay close to the true unioned area.
		hexArea := 3 * math.Sqrt(3) / 2 * 50 * 50
		if s.Area > hexArea {
			t.Errorf("area %f exceeds hex area %f — overlap not deduped", s.Area, hexArea)
		}
	}
}

func TestComputeHexStats_KeepsSubHundredSqMHexes(t *testing.T) {
	// A clipped boundary sliver hex (<100 sqm) must be kept: dropping it would
	// under-count the paved_share numerator while the denominator stays full.
	// The sliver filter lives in the display layer; aggregate stats include
	// slivers so numerator/denominator scope matches.
	tinyHex := Hex{ID: "tiny", Geom: makeRect(0, 0, 9, 9)} // 81 sqm
	idx := NewGeomIndexFromGeoms([]geom.Geometry{makeRect(0, 0, 5, 5)})
	stats := geotest.Must(ComputeHexStats(context.Background(), []Hex{tinyHex}, idx, "roads", nil))
	if len(stats) != 1 {
		t.Fatalf("expected 1 stat for sub-100sqm hex, got %d", len(stats))
	}
	if stats[0].Area <= 0 {
		t.Errorf("expected positive area for sliver coverage, got %f", stats[0].Area)
	}
}

func TestClipHexes(t *testing.T) {
	hexes := HexGrid(0, 0, 500, 500, 100)
	// Boundary covers only part of the hex grid
	boundary := makeRect(50, 50, 250, 250)
	clipped := geotest.Must(NewBoundary(boundary).ClipHexes(context.Background(), hexes, nil))
	if len(clipped) == 0 {
		t.Error("expected some hexes after clipping")
	}
	if len(clipped) >= len(hexes) {
		t.Error("expected fewer hexes after clipping to smaller boundary")
	}
}

// TestHex_IsWhole: a hex the clip keeps as is reads as whole, one it cuts
// does not, and neither does a whole hex asked about at another edge.
func TestHex_IsWhole(t *testing.T) {
	hexes := HexGrid(0, 0, 500, 500, 100)
	clipped := geotest.Must(NewBoundary(makeRect(50, 50, 450, 450)).ClipHexes(context.Background(), hexes, nil))
	var whole, cut int
	for _, h := range clipped {
		if h.IsWhole(100) {
			whole++
			if h.IsWhole(101) {
				t.Errorf("%s reads as whole at an edge of 101 m", h.ID)
			}
		} else {
			cut++
		}
	}
	if whole == 0 || cut == 0 {
		t.Errorf("whole = %d, cut = %d; want some of each", whole, cut)
	}
	for _, h := range hexes {
		if !h.IsWhole(100) {
			t.Errorf("unclipped %s does not read as whole", h.ID)
		}
	}
}

func BenchmarkComputeHexStats(b *testing.B) {
	// Realistic workload: grid of hexes + scattered rectangles as candidates.
	hexes := HexGrid(0, 0, 10000, 10000, 100) // ~4400 hexes
	var geoms []geom.Geometry
	for i := range 100 {
		x := float64(i%10) * 1000
		y := float64(i/10) * 1000
		geoms = append(geoms, makeRect(x, y, x+200, y+50))
	}
	idx := NewGeomIndexFromGeoms(geoms)
	b.ResetTimer()
	for range b.N {
		geotest.Must(ComputeHexStats(context.Background(), hexes, idx, "roads", nil))
	}
}

func TestComputeHexStats_SkipsZeroAreaHex(t *testing.T) {
	// A degenerate hex whose Geom has a real envelope but zero area (a line):
	// candidates are found, but hexArea==0 would divide-by-zero. It must be
	// skipped, not emit an Inf/NaN pct.
	line, err := geom.UnmarshalWKT("LINESTRING(0 0, 200 200)")
	if err != nil {
		t.Fatalf("build line: %v", err)
	}
	hexes := []Hex{{ID: "hex:0:0", Geom: line}}
	idx := NewGeomIndexFromGeoms([]geom.Geometry{makeRect(0, 0, 200, 200)})
	stats := geotest.Must(ComputeHexStats(context.Background(), hexes, idx, "roads", nil))
	if len(stats) != 0 {
		t.Errorf("expected zero-area hex to be skipped, got %d stats: %+v", len(stats), stats)
	}
}

// A boundary that is absent or does not parse is an error the caller can tell
// apart (ErrNoClipBoundary) and warn about; a usable one clips the lattice.
func TestPrepareBoundaryIn_NoUsableBoundary(t *testing.T) {
	proj := NewUTMProjector(-122.45, 37.55)
	lattice := CityLattice(proj, [4]float64{37.5, -122.5, 37.6, -122.4}, 500)
	if len(lattice) == 0 {
		t.Fatal("empty lattice")
	}
	for name, gjson := range map[string]string{"none stored": "", "unparseable": `{"type":"Polygon","coordinates":`} {
		if _, err := PrepareBoundaryIn(gjson, proj); !errors.Is(err, ErrNoClipBoundary) {
			t.Errorf("%s: err = %v, want ErrNoClipBoundary", name, err)
		}
	}

	inner := `{"type":"Polygon","coordinates":[[[-122.47,37.53],[-122.43,37.53],[-122.43,37.57],[-122.47,37.57],[-122.47,37.53]]]}`
	b, err := PrepareBoundaryIn(inner, proj)
	if err != nil {
		t.Fatal(err)
	}
	got := geotest.Must(b.ClipHexes(context.Background(), lattice, nil))
	if len(got) == 0 || len(got) >= len(lattice) {
		t.Errorf("clipped to an inner boundary: %d of %d hexes kept", len(got), len(lattice))
	}
}

// A hex clipped so that its lattice center falls outside what remains is
// measured from a point on the remaining part; a hex that still holds its
// center (and an unclipped one) is measured from the center.
func TestHex_InteriorXY(t *testing.T) {
	hexes := HexGrid(0, 0, 500, 500, 100)
	h := hexes[len(hexes)/2]
	if x, y := h.InteriorXY(); x != h.CenterX || y != h.CenterY {
		t.Errorf("unclipped hex: InteriorXY = (%v, %v), want its center (%v, %v)", x, y, h.CenterX, h.CenterY)
	}
	// Keep only a 40 m strip along the hex's north edge: the center is gone.
	strip := makeRect(h.CenterX-40, h.CenterY+45, h.CenterX+40, h.CenterY+85)
	clipped := geotest.Must(NewBoundary(strip).ClipHexes(context.Background(), []Hex{h}, nil))
	if len(clipped) != 1 {
		t.Fatalf("clip = %d hexes, want 1", len(clipped))
	}
	c := clipped[0]
	x, y := c.InteriorXY()
	pt := geom.NewPoint(geom.Coordinates{X: x, Y: y}).AsGeometry()
	if !geom.Intersects(pt, c.Geom) || y < h.CenterY+45 {
		t.Errorf("clipped hex: InteriorXY = (%v, %v), want a point on the strip (y >= %v)", x, y, h.CenterY+45)
	}
	// A clip that keeps the center leaves it in use.
	half := makeRect(h.CenterX-200, h.CenterY-200, h.CenterX+200, h.CenterY+10)
	kept := geotest.Must(NewBoundary(half).ClipHexes(context.Background(), []Hex{h}, nil))
	if x, y := kept[0].InteriorXY(); x != h.CenterX || y != h.CenterY {
		t.Errorf("clip keeping the center: InteriorXY = (%v, %v), want the center", x, y)
	}
}

// TestClipToHex_InsideShortcutMatchesOverlay: a candidate wholly inside a
// convex hex skips the overlay and is its own clip; one that is not takes
// the overlay. Either way each fragment's area is the overlay's, for a whole
// hex, a hex clipped convex, a clipped hex that is not convex, and
// candidates inside, straddling, touching a vertex from inside, and outside.
func TestClipToHex_InsideShortcutMatchesOverlay(t *testing.T) {
	whole := HexGrid(0, 0, 400, 400, 100)
	if len(whole) == 0 {
		t.Fatal("empty grid")
	}
	h := whole[len(whole)/2]
	c := h.Geom.Centroid()
	cxy, _ := c.XY()
	convexCut, err := geom.Intersection(h.Geom, makeRect(cxy.X-200, cxy.Y-200, cxy.X+30, cxy.Y+200))
	if err != nil {
		t.Fatal(err)
	}
	notch, err := geom.Difference(h.Geom, makeRect(cxy.X-10, cxy.Y-10, cxy.X+200, cxy.Y+10))
	if err != nil {
		t.Fatal(err)
	}
	if convexRing(h.Geom) == nil || convexRing(convexCut) == nil || convexRing(notch) != nil {
		t.Fatal("fixture: want the whole and the cut hex convex and the notched one not")
	}
	cands := []geom.Geometry{
		makeRect(cxy.X-5, cxy.Y-5, cxy.X+5, cxy.Y+5),     // inside
		makeRect(cxy.X-5, cxy.Y+20, cxy.X+5, cxy.Y+40),   // inside, above the notch
		makeRect(cxy.X+20, cxy.Y-5, cxy.X+60, cxy.Y+5),   // straddles the cut
		makeRect(cxy.X-500, cxy.Y-5, cxy.X+500, cxy.Y+5), // through the hex
		makeRect(cxy.X+500, cxy.Y, cxy.X+510, cxy.Y+10),  // outside
	}
	for name, hg := range map[string]geom.Geometry{"whole": h.Geom, "convex cut": convexCut, "notched": notch} {
		for i, cand := range cands {
			got, kept, err := clipToHex(hg, NewGeomIndexFromGeoms([]geom.Geometry{cand}), []int{0})
			if err != nil || len(kept) != len(got) {
				t.Fatalf("%s, candidate %d: %d pieces of %d candidates (%v)", name, i, len(got), len(kept), err)
			}
			var gotArea float64
			for _, g := range got {
				gotArea += g.Area()
			}
			inter, err := geom.Intersection(hg, cand)
			if err != nil {
				t.Fatal(err)
			}
			if math.Abs(gotArea-inter.Area()) > 1e-6 {
				t.Errorf("%s, candidate %d: clipped area %v, overlay %v", name, i, gotArea, inter.Area())
			}
		}
	}
}
