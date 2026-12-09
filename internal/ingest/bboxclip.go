package ingest

import (
	"math"
	"sort"

	"github.com/jcrussell/solvent-streets/internal/geo"
)

// clipChainToBBox clips a polyline to bbox, returning one or more
// sub-chains that lie inside (or on the boundary of) bbox. Segments
// are clipped per-edge via Liang-Barsky so the both-endpoints-outside
// case where the segment still crosses the bbox is handled.
func clipChainToBBox(chain [][2]float64, bbox [4]float64) [][][2]float64 {
	if len(chain) < 2 {
		return nil
	}
	var result [][][2]float64
	var current [][2]float64

	flush := func() {
		if len(current) >= 2 {
			result = append(result, current)
		}
		current = nil
	}

	for i := 1; i < len(chain); i++ {
		p, q, ok := liangBarsky(chain[i-1], chain[i], bbox)
		if !ok {
			flush()
			continue
		}
		// Start the sub-chain if we just entered the bbox or are at the
		// first segment.
		if len(current) == 0 {
			current = append(current, p)
		} else if p != current[len(current)-1] {
			// Clip cut off something at the previous segment's tail —
			// emit the existing run and begin a new one.
			flush()
			current = append(current, p)
		}
		current = append(current, q)
		// If the clipped segment ended at a bbox edge that the original
		// `chain[i]` does not equal, then chain[i] is outside bbox: the
		// next segment will reopen.
		if q != chain[i] {
			flush()
		}
	}
	flush()
	return result
}

// liangBarsky clips segment a→b to bbox, returning the in-bbox portion
// (p, q) with ok=true. If the segment lies entirely outside bbox,
// returns ok=false.
func liangBarsky(a, b [2]float64, bbox [4]float64) (p, q [2]float64, ok bool) {
	south, west, north, east := bbox[0], bbox[1], bbox[2], bbox[3]
	dx := b[0] - a[0]
	dy := b[1] - a[1]
	t0, t1 := 0.0, 1.0
	for _, c := range [4]struct {
		num, denom float64
	}{
		{west - a[0], dx},   // left edge: x ≥ west
		{a[0] - east, -dx},  // right edge: x ≤ east
		{south - a[1], dy},  // bottom: y ≥ south
		{a[1] - north, -dy}, // top: y ≤ north
	} {
		if !clipEdge(c.num, c.denom, &t0, &t1) {
			return p, q, false
		}
	}
	// Preserve the original endpoints when the parametric bounds are
	// untouched — otherwise float multiplication drifts and the
	// clipped endpoint stops exactly equaling the input point, which
	// breaks downstream identity checks (chain continuation, ring
	// closure).
	if t0 == 0 {
		p = a
	} else {
		p = [2]float64{a[0] + t0*dx, a[1] + t0*dy}
	}
	if t1 == 1 {
		q = b
	} else {
		q = [2]float64{a[0] + t1*dx, a[1] + t1*dy}
	}
	return p, q, true
}

// clipEdge updates the [t0, t1] parametric window against one bbox
// half-plane constraint expressed as denom*t ≥ num. Returns false when
// the constraint shrinks the window to empty (segment outside).
func clipEdge(num, denom float64, t0, t1 *float64) bool {
	if denom == 0 {
		return num <= 0
	}
	t := num / denom
	if denom > 0 {
		if t > *t1 {
			return false
		}
		if t > *t0 {
			*t0 = t
		}
		return true
	}
	if t < *t0 {
		return false
	}
	if t < *t1 {
		*t1 = t
	}
	return true
}

// onBBoxEdge reports whether p lies on (within float epsilon of) any
// bbox edge.
func onBBoxEdge(p [2]float64, bbox [4]float64) bool {
	return bboxPerimeterPos(p, bbox) >= 0
}

// bboxPerimeterPos returns the arc-length position of p along the bbox
// boundary, parametrized CW from the NE corner (pos 0). Returns -1 if
// p is not on the boundary. The CW cycle is:
//
//	NE (pos 0) → SE (height) → SW (height+width) → NW (2h+w) → NE (perim).
func bboxPerimeterPos(p [2]float64, bbox [4]float64) float64 {
	south, west, north, east := bbox[0], bbox[1], bbox[2], bbox[3]
	height := north - south
	width := east - west
	const eps = 1e-9
	switch {
	case math.Abs(p[0]-east) < eps && p[1] >= south-eps && p[1] <= north+eps:
		return north - p[1]
	case math.Abs(p[1]-south) < eps && p[0] >= west-eps && p[0] <= east+eps:
		return height + (east - p[0])
	case math.Abs(p[0]-west) < eps && p[1] >= south-eps && p[1] <= north+eps:
		return height + width + (p[1] - south)
	case math.Abs(p[1]-north) < eps && p[0] >= west-eps && p[0] <= east+eps:
		return 2*height + width + (p[0] - west)
	}
	return -1
}

// bboxWalkCW returns the bbox corner points encountered when walking
// CW from `from` to `to` along the bbox boundary. Both points must lie
// on the boundary; if either does not, nil is returned. Corners are
// listed in CW order of encounter. When from and to share the same
// edge and the CW-shortest path goes directly to `to`, no corners are
// emitted.
func bboxWalkCW(from, to [2]float64, bbox [4]float64) [][2]float64 {
	return bboxWalk(from, to, bbox, true)
}

// bboxWalkCCW is the CCW mirror of bboxWalkCW. Returned corners are in
// CCW order of encounter.
func bboxWalkCCW(from, to [2]float64, bbox [4]float64) [][2]float64 {
	return bboxWalk(from, to, bbox, false)
}

// bboxWalk is the shared CW/CCW corner walker. Direction is a parameter
// so the two public wrappers don't fork parallel implementations.
func bboxWalk(from, to [2]float64, bbox [4]float64, cw bool) [][2]float64 {
	south, west, north, east := bbox[0], bbox[1], bbox[2], bbox[3]
	height := north - south
	width := east - west
	perim := 2 * (height + width)

	posFrom := bboxPerimeterPos(from, bbox)
	posTo := bboxPerimeterPos(to, bbox)
	if posFrom < 0 || posTo < 0 {
		return nil
	}

	corners := [4]struct {
		pos float64
		pt  [2]float64
	}{
		{0, [2]float64{east, north}},                // NE
		{height, [2]float64{east, south}},           // SE
		{height + width, [2]float64{west, south}},   // SW
		{2*height + width, [2]float64{west, north}}, // NW
	}

	arc := cwArc
	if !cw {
		arc = ccwArc
	}
	target := arc(posFrom, posTo, perim)
	type withDist struct {
		d  float64
		pt [2]float64
	}
	visited := make([]withDist, 0, 4)
	for _, c := range corners {
		d := arc(posFrom, c.pos, perim)
		// Strict inequality skips the case where from or to is a corner
		// (no spurious self-visit).
		if d > 0 && d < target {
			visited = append(visited, withDist{d, c.pt})
		}
	}
	if len(visited) == 0 {
		return nil
	}
	sort.Slice(visited, func(i, j int) bool { return visited[i].d < visited[j].d })
	out := make([][2]float64, len(visited))
	for i, v := range visited {
		out[i] = v.pt
	}
	return out
}

// cwArc returns the CW arc-length from a to b on a cycle of length
// perim. Result is in [0, perim).
func cwArc(a, b, perim float64) float64 {
	d := b - a
	for d < 0 {
		d += perim
	}
	for d >= perim {
		d -= perim
	}
	return d
}

// ccwArc returns the CCW arc-length from a to b on a cycle of length
// perim. Equivalent to cwArc with a and b swapped: walking CCW from a
// to b covers the same distance as walking CW from b to a.
func ccwArc(a, b, perim float64) float64 {
	return cwArc(b, a, perim)
}

// clipRingToBBox clips a closed ring to bbox ([south, west, north, east])
// with Sutherland-Hodgman, one half-plane per bbox edge. A ring inside bbox,
// or wholly outside it, is returned as is (the same slice). ok is false
// when a ring crossing the bbox edge leaves nothing inside. Where a concave ring leaves bbox and comes back, the result runs
// along the bbox edge and back, a zero-width spur that the subtract's
// polygon cleanup removes; clipWaterToBBox keeps such spurs off the city
// boundary by padding the bbox.
func clipRingToBBox(ring [][2]float64, bbox [4]float64) ([][2]float64, bool) {
	if len(ring) < 4 {
		return nil, false
	}
	south, west, north, east := bbox[0], bbox[1], bbox[2], bbox[3]
	minX, minY, maxX, maxY := geo.RingBBox(ring)
	inside := minX >= west && maxX <= east && minY >= south && maxY <= north
	disjoint := maxX < west || minX > east || maxY < south || minY > north
	if inside || disjoint {
		// A ring wholly outside bbox cannot touch the boundary; it is kept
		// as is rather than dropped, which Overpass, answering only water
		// that touches the bbox, never sends anyway.
		return ring, true
	}
	pts := ring[:len(ring)-1] // open: the closing vertex repeats the first
	for _, e := range [4]struct {
		in    func(p [2]float64) bool
		cross func(a, b [2]float64) [2]float64
	}{
		{func(p [2]float64) bool { return p[0] >= west }, func(a, b [2]float64) [2]float64 { return atX(a, b, west) }},
		{func(p [2]float64) bool { return p[0] <= east }, func(a, b [2]float64) [2]float64 { return atX(a, b, east) }},
		{func(p [2]float64) bool { return p[1] >= south }, func(a, b [2]float64) [2]float64 { return atY(a, b, south) }},
		{func(p [2]float64) bool { return p[1] <= north }, func(a, b [2]float64) [2]float64 { return atY(a, b, north) }},
	} {
		if len(pts) == 0 {
			return nil, false
		}
		next := make([][2]float64, 0, len(pts))
		prev := pts[len(pts)-1]
		for _, cur := range pts {
			switch curIn, prevIn := e.in(cur), e.in(prev); {
			case curIn && prevIn:
				next = append(next, cur)
			case curIn:
				next = append(next, e.cross(prev, cur), cur)
			case prevIn:
				next = append(next, e.cross(prev, cur))
			}
			prev = cur
		}
		pts = next
	}
	if len(pts) < 3 {
		return nil, false
	}
	return append(pts, pts[0]), true
}

// atX and atY are where segment a→b crosses the line x = v (y = v).
func atX(a, b [2]float64, v float64) [2]float64 {
	t := (v - a[0]) / (b[0] - a[0])
	return [2]float64{v, a[1] + t*(b[1]-a[1])}
}

func atY(a, b [2]float64, v float64) [2]float64 {
	t := (v - a[1]) / (b[1] - a[1])
	return [2]float64{a[0] + t*(b[0]-a[0]), v}
}

// disjointFromBBox reports a ring whose envelope misses bbox.
func disjointFromBBox(ring [][2]float64, bbox [4]float64) bool {
	if len(ring) == 0 {
		return true
	}
	minX, minY, maxX, maxY := geo.RingBBox(ring)
	return maxX < bbox[1] || minX > bbox[3] || maxY < bbox[0] || minY > bbox[2]
}
