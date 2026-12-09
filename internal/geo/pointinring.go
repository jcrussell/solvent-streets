package geo

import "math"

// PointInRing reports whether p is inside ring by ray casting (even-odd).
// The ring is in lon/lat order; that's fine because point-in-polygon is
// topological — it does not require an equal-area projection. A ring of
// fewer than 4 vertices (not a closed ring) holds nothing.
func PointInRing(p [2]float64, ring [][2]float64) bool {
	if len(ring) < 4 {
		return false
	}
	x, y := p[0], p[1]
	inside := false
	for i, j := 0, len(ring)-1; i < len(ring); j, i = i, i+1 {
		xi, yi := ring[i][0], ring[i][1]
		xj, yj := ring[j][0], ring[j][1]
		if (yi > y) != (yj > y) && x < (xj-xi)*(y-yi)/(yj-yi)+xi {
			inside = !inside
		}
	}
	return inside
}

// PolygonsContain reports whether p is inside some polygon's outer ring and
// none of its holes, by PointInRing on every ring. For many points against
// the same polygons, NewPolygonsTester is faster.
func PolygonsContain(polys []LonLatPolygon, p [2]float64) bool {
	for _, poly := range polys {
		if !PointInRing(p, poly[0]) {
			continue
		}
		inHole := false
		for _, h := range poly[1:] {
			if PointInRing(p, h) {
				inHole = true
				break
			}
		}
		if !inHole {
			return true
		}
	}
	return false
}

// IndexedRingMinProbes is the number of points a ring will be asked about
// from which NewRingTester edge-indexes it. Below it, building the index
// costs more than the plain O(V) ray casts it saves.
const IndexedRingMinProbes = 16

// polygonTester is one polygon of a boundary with its rings edge-indexed.
type polygonTester struct {
	minX, minY, maxX, maxY float64
	outer                  func([2]float64) bool
	holes                  []func([2]float64) bool
}

func (t polygonTester) contains(p [2]float64) bool {
	if p[0] < t.minX || p[0] > t.maxX || p[1] < t.minY || p[1] > t.maxY || !t.outer(p) {
		return false
	}
	for _, hole := range t.holes {
		if hole(p) {
			return false
		}
	}
	return true
}

// NewPolygonsTester returns a point-in-polygons predicate (inside some
// polygon's outer ring and none of its holes) for testing many points
// against a city boundary. Each polygon first rejects points outside its
// outer ring's inclusive bbox, and each ring is edge-indexed
// (NewRingTester). Polygons whose outer ring has fewer than 4 vertices
// hold nothing and are skipped.
func NewPolygonsTester(polys []LonLatPolygon) func([2]float64) bool {
	var ts []polygonTester
	for _, rings := range polys {
		if len(rings) == 0 || len(rings[0]) < 4 {
			continue
		}
		t := polygonTester{outer: NewRingTester(rings[0], IndexedRingMinProbes)}
		t.minX, t.minY, t.maxX, t.maxY = RingBBox(rings[0])
		for _, h := range rings[1:] {
			t.holes = append(t.holes, NewRingTester(h, IndexedRingMinProbes))
		}
		ts = append(ts, t)
	}
	return func(p [2]float64) bool {
		for _, t := range ts {
			if t.contains(p) {
				return true
			}
		}
		return false
	}
}

// NewRingTester returns a point-in-ring predicate for ring that will be
// asked about n points: PointInRing itself for a few, an indexedRing for
// many. Both give PointInRing's answer.
func NewRingTester(ring [][2]float64, n int) func([2]float64) bool {
	if n < IndexedRingMinProbes || len(ring) < 4 {
		return func(p [2]float64) bool { return PointInRing(p, ring) }
	}
	return newIndexedRing(ring).contains
}

// indexedRing is a ring with its edges bucketed into horizontal bands, so
// a ray cast reads only the edges that span the point's latitude band.
// One band per four vertices keeps a band to a handful of edges on a
// coastline-like ring (short edges), at an O(V) build cost: on
// BenchmarkRingHits_150kRoads_10kRing (internal/ingest) that is about 3x
// faster than sqrt(V) bands.
type indexedRing struct {
	ring       [][2]float64
	minY, step float64
	bands      [][]int32 // edge i joins ring[i] and ring[i-1] (ring[0] and ring[len-1] for i == 0)
}

func newIndexedRing(ring [][2]float64) *indexedRing {
	n := len(ring)
	minY, maxY := ring[0][1], ring[0][1]
	for _, p := range ring[1:] {
		minY = math.Min(minY, p[1])
		maxY = math.Max(maxY, p[1])
	}
	nb := max(1, n/4)
	r := &indexedRing{ring: ring, minY: minY, step: (maxY - minY) / float64(nb), bands: make([][]int32, nb)}
	for i := range n {
		j := i - 1
		if i == 0 {
			j = n - 1
		}
		lo, hi := ring[i][1], ring[j][1]
		if lo > hi {
			lo, hi = hi, lo
		}
		if lo == hi {
			continue // a horizontal edge never satisfies the crossing test
		}
		for b := r.band(lo); b <= r.band(hi); b++ {
			r.bands[b] = append(r.bands[b], int32(i))
		}
	}
	return r
}

func (r *indexedRing) band(y float64) int { return GridStep(y, r.minY, r.step, len(r.bands)) }

// contains is PointInRing over only the edges in p's band. An edge outside
// the band cannot straddle p's latitude, and the crossing test evaluates
// the identical expression on the identical (i, j) vertex pair, so the
// parity is PointInRing's exactly.
func (r *indexedRing) contains(p [2]float64) bool {
	x, y := p[0], p[1]
	inside := false
	n := len(r.ring)
	for _, e := range r.bands[r.band(y)] {
		i := int(e)
		j := i - 1
		if i == 0 {
			j = n - 1
		}
		xi, yi := r.ring[i][0], r.ring[i][1]
		xj, yj := r.ring[j][0], r.ring[j][1]
		if (yi > y) != (yj > y) && x < (xj-xi)*(y-yi)/(yj-yi)+xi {
			inside = !inside
		}
	}
	return inside
}

// GridStep is the cell that v falls in, of n cells of the given size
// starting at origin, clamped to [0, n-1]. A non-positive size puts every
// value in cell 0.
func GridStep(v, origin, size float64, n int) int {
	if size <= 0 {
		return 0
	}
	return min(n-1, max(0, int((v-origin)/size)))
}
