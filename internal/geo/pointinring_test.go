package geo

import (
	"math"
	"math/rand/v2"
	"testing"
)

// wobblyRing is a closed CW ring of n vertices around (cx, cy): a circle of
// radius r scaled at each vertex by scale(angle).
func wobblyRing(cx, cy, r float64, n int, scale func(a float64) float64) [][2]float64 {
	ring := make([][2]float64, 0, n+1)
	for i := range n {
		a := -2 * math.Pi * float64(i) / float64(n) // negative: CW
		rr := r * scale(a)
		ring = append(ring, [2]float64{cx + rr*math.Cos(a), cy + rr*math.Sin(a)})
	}
	return append(ring, ring[0])
}

// noisyRing is non-convex, its edges straddling many latitude bands;
// coastRing has smooth bays and headlands and short edges.
func noisyRing(rng *rand.Rand, cx, cy, r float64, n int) [][2]float64 {
	return wobblyRing(cx, cy, r, n, func(float64) float64 { return 0.7 + 0.3*rng.Float64() })
}

func coastRing(cx, cy, r float64, n int) [][2]float64 {
	return wobblyRing(cx, cy, r, n, func(a float64) float64 { return 1 + 0.15*math.Sin(9*a) + 0.05*math.Sin(41*a) })
}

func randomPoints(rng *rand.Rand, n int, minX, minY, maxX, maxY float64) [][2]float64 {
	pts := make([][2]float64, n)
	for i := range pts {
		pts[i] = [2]float64{minX + rng.Float64()*(maxX-minX), minY + rng.Float64()*(maxY-minY)}
	}
	return pts
}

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
	for _, ring := range [][][2]float64{noisyRing(rng, 0, 0, 1, 1000), coastRing(0, 0, 1, 1000)} {
		ir := newIndexedRing(ring)
		pts := randomPoints(rng, 20000, -1.2, -1.2, 1.2, 1.2)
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
	outer := noisyRing(rng, 0, 0, 1, 400)
	polys := []LonLatPolygon{
		{outer, noisyRing(rng, 0.1, 0.1, 0.3, 60), coastRing(-0.4, -0.2, 0.15, 80)},
		{coastRing(3, 0, 0.8, 300)},
		{{{5, 5}, {6, 5}, {5, 5}}}, // too few vertices: holds nothing
	}
	in := NewPolygonsTester(polys)
	pts := randomPoints(rng, 20000, -1.5, -1.5, 4.5, 1.5)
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
