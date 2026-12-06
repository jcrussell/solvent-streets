package geo

import (
	"context"
	"math"
	"sync/atomic"
	"testing"

	"github.com/peterstace/simplefeatures/geom"
)

// wigglyBoundary is a many-vertex MultiPolygon shaped like a real city
// limit: a ring whose radius wanders (so its edge passes through hundreds of
// hexes, enough for ClipHexes's quadtree to split many
// times), with a hole (interior water) and a detached island.
func wigglyBoundary() geom.Geometry {
	ring := func(cx, cy, r, amp float64, n int, reverse bool) geom.LineString {
		coords := make([]float64, 0, 2*(n+1))
		for i := range n {
			k := i
			if reverse {
				k = n - i
			}
			a := 2 * math.Pi * float64(k) / float64(n)
			rr := r + amp*math.Sin(7*a) + amp/3*math.Sin(31*a)
			coords = append(coords, cx+rr*math.Cos(a), cy+rr*math.Sin(a))
		}
		coords = append(coords, coords[0], coords[1])
		return geom.NewLineString(geom.NewSequence(coords, geom.DimXY))
	}
	main := geom.NewPolygon([]geom.LineString{
		ring(0, 0, 2000, 250, 3000, false),
		ring(-300, 200, 400, 60, 500, true),
	})
	island := geom.NewPolygon([]geom.LineString{ring(2900, 0, 300, 40, 400, false)})
	return geom.NewMultiPolygon([]geom.Polygon{main, island}).AsGeometry()
}

// TestClipHexes_MatchesWholeClip pins the localized clip to the clip
// against the whole boundary (clipHexesWhole): the same hexes, in the same
// order, with the same clipped areas (to rounding), over a boundary with
// concave wiggles, a hole and an island, so every path runs: interior keep,
// exterior drop (outside, in the hole, between the parts), and straddling
// hexes clipped through several quadtree levels.
func TestClipHexes_MatchesWholeClip(t *testing.T) {
	boundary := wigglyBoundary()
	hexes := HexGrid(-2500, -2500, 3400, 2500, 60)
	ctx := context.Background()
	want := NewBoundary(boundary).clipHexesWhole(ctx, hexes, nil)
	var counter atomic.Int64
	got := NewBoundary(boundary).ClipHexes(ctx, hexes, &counter)
	if n := counter.Load(); n != int64(len(hexes)) {
		t.Errorf("counter = %d, want one count for each of the %d hexes", n, len(hexes))
	}

	if len(got) != len(want) {
		t.Fatalf("local clip kept %d hexes, the whole clip %d", len(got), len(want))
	}
	straddling := 0
	for i := range want {
		if got[i].ID != want[i].ID {
			t.Fatalf("hex %d: id %s, want %s (same hexes in the same order)", i, got[i].ID, want[i].ID)
		}
		g, w := got[i].Geom.Area(), want[i].Geom.Area()
		if math.Abs(g-w) > 1e-6*math.Max(1, w) {
			t.Errorf("hex %s: area %.9f, want %.9f", want[i].ID, g, w)
		}
		if math.Abs(w-hexes[0].Geom.Area()) > 1e-6 {
			straddling++
		}
	}
	// Guard the fixture: the quadtree only splits past localClipLeafHexes
	// straddling hexes, so make sure there are many.
	if straddling < 20*localClipLeafHexes {
		t.Fatalf("fixture clips only %d hexes; want enough to split the quadtree", straddling)
	}
}

// TestClipHexes_Canceled returns nothing rather than a
// partial grid when the context is already canceled.
func TestClipHexes_Canceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if got := NewBoundary(wigglyBoundary()).ClipHexes(ctx, HexGrid(-2500, -2500, 3400, 2500, 60), nil); len(got) != 0 {
		t.Errorf("canceled clip returned %d hexes, want none", len(got))
	}
}

// TestClipHexes_InvalidBoundaryMatches: an invalid boundary (here two
// overlapping holes) would flip whole interior hexes under the local clip's
// ray-cast parity test, so it takes the whole clip (clipHexesWhole), which
// decides each hex by geom.Intersects. Peer review found 16 of
// the 407 release boundaries invalid.
func TestClipHexes_InvalidBoundaryMatches(t *testing.T) {
	square := func(x0, y0, x1, y1 float64, cw bool) geom.LineString {
		c := []float64{x0, y0, x1, y0, x1, y1, x0, y1, x0, y0}
		if cw {
			c = []float64{x0, y0, x0, y1, x1, y1, x1, y0, x0, y0}
		}
		return geom.NewLineString(geom.NewSequence(c, geom.DimXY))
	}
	boundary := geom.NewPolygon([]geom.LineString{
		square(-2000, -2000, 2000, 2000, false),
		square(-1000, -1000, 500, 500, true),
		square(-500, -500, 1000, 1000, true),
	}).AsGeometry()
	if boundary.Validate() == nil {
		t.Fatal("fixture boundary is valid; it must have overlapping holes")
	}
	hexes := HexGrid(-2500, -2500, 2500, 2500, 60)
	ctx := context.Background()
	want := NewBoundary(boundary).clipHexesWhole(ctx, hexes, nil)
	got := NewBoundary(boundary).ClipHexes(ctx, hexes, nil)
	if len(got) != len(want) {
		t.Fatalf("ClipHexes kept %d hexes, the whole clip %d", len(got), len(want))
	}
	for i := range want {
		if got[i].ID != want[i].ID {
			t.Fatalf("hex %d: id %s, want %s", i, got[i].ID, want[i].ID)
		}
	}
}
