package geo

import (
	"math/rand/v2"
	"testing"

	"github.com/jcrussell/solvent-streets/internal/geo/geotest"
)

func TestPointInRing(t *testing.T) {
	ring := [][2]float64{{0, 0}, {10, 0}, {10, 10}, {0, 10}, {0, 0}}
	cases := []struct {
		p    [2]float64
		want bool
	}{
		{[2]float64{5, 5}, true},
		{[2]float64{-1, 5}, false},
		{[2]float64{11, 5}, false},
		{[2]float64{5, -1}, false},
		{[2]float64{5, 11}, false},
	}
	for _, c := range cases {
		if got := PointInRing(c.p, ring); got != c.want {
			t.Errorf("PointInRing(%v) = %v, want %v", c.p, got, c.want)
		}
	}
	if PointInRing([2]float64{0.2, 0.2}, [][2]float64{{0, 0}, {1, 0}, {0, 1}}) {
		t.Error("an open 3-vertex ring holds a point")
	}
}

// TestIndexedRing_ContainsMatchesPointInRing checks the edge index alone,
// with points on band boundaries and outside the ring's latitude range.
func TestIndexedRing_ContainsMatchesPointInRing(t *testing.T) {
	rng := rand.New(rand.NewPCG(3, 4))
	for _, ring := range [][][2]float64{geotest.NoisyRing(rng, 0, 0, 1, 1000), geotest.CoastRing(0, 0, 1, 1000)} {
		ir := newIndexedRing(ring)
		pts := geotest.RandomPoints(rng, 20000, -1.2, -1.2, 1.2, 1.2)
		for b := range len(ir.bands) + 1 {
			pts = append(pts, [2]float64{0, ir.minY + float64(b)*ir.step})
		}
		pts = append(pts, ring[:50]...)
		for _, p := range pts {
			if got, want := ir.contains(p), PointInRing(p, ring); got != want {
				t.Fatalf("contains(%v) = %v, PointInRing = %v", p, got, want)
			}
		}
	}
}

// TestNewPolygonsTester_MatchesPolygonsContain: the bbox reject and the
// edge index change only how much is read, never the answer, for
// multi-part boundaries with holes, points on vertices, and degenerate
// parts.
func TestNewPolygonsTester_MatchesPolygonsContain(t *testing.T) {
	rng := rand.New(rand.NewPCG(5, 6))
	outer := geotest.NoisyRing(rng, 0, 0, 1, 400)
	polys := []LonLatPolygon{
		{outer, geotest.NoisyRing(rng, 0.1, 0.1, 0.3, 60), geotest.CoastRing(-0.4, -0.2, 0.15, 80)},
		{geotest.CoastRing(3, 0, 0.8, 300)},
		{{{5, 5}, {6, 5}, {5, 5}}}, // too few vertices: holds nothing
	}
	in := NewPolygonsTester(polys)
	pts := geotest.RandomPoints(rng, 20000, -1.5, -1.5, 4.5, 1.5)
	pts = append(pts, outer[:40]...)
	for _, p := range pts {
		if got, want := in(p), PolygonsContain(polys, p); got != want {
			t.Fatalf("tester(%v) = %v, PolygonsContain = %v", p, got, want)
		}
	}
	if in([2]float64{0.1, 0.1}) {
		t.Error("a point in a hole is inside")
	}
	if !in([2]float64{3, 0}) {
		t.Error("a point in the second part is outside")
	}
}
