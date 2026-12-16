package geo

import (
	"context"
	"fmt"
	"math"
	"slices"
	"sync/atomic"

	"github.com/peterstace/simplefeatures/geom"
)

// Boundary is a city boundary prepared once for every test against it:
// projected and cleaned, validated, and its ring segments indexed. A large
// city's boundary has hundreds of thousands of vertices, and preparing it
// takes seconds, so a city's passes share one (CityGeometry) rather than
// each parsing the GeoJSON again. A Boundary is read-only once built and
// safe for concurrent use.
type Boundary struct {
	// GeoJSON is the boundary as stored, in lon/lat.
	GeoJSON string
	// BBox is GeoJSON's [south, west, north, east].
	BBox [4]float64
	// Proj is the projection Geom is in. PrepareBoundary derives it from the
	// boundary (ProjectorForBoundary), the one projection of a city.
	Proj *UTMProjector
	// Geom is the boundary projected and cleaned
	// (GeoJSONToProjectedGeometryDropped), never empty.
	Geom geom.Geometry
	// Dropped is how many sub-polygons cleaning dropped from Geom.
	Dropped int

	valid bool            // Geom.Validate() == nil
	segs  []geom.Geometry // every ring's two-point segments (boundarySegments)
	idx   *GeomIndex      // over segs
	maxX  float64         // Geom's east edge, where a ray cast stops
}

// CityGeometry is a city's prepared boundary and the hex grid clipped to it:
// what every per-city pass measures against. Both depend only on (boundary,
// hex edge), so `all compute` builds one per city and shares it, read-only,
// across every pass: the pavement computes, the combined pass, service
// routing and the census apportionment.
type CityGeometry struct {
	Boundary *Boundary
	Grid     []Hex
}

// PrepareBoundary parses boundaryGJSON in the city's own projection
// (ProjectorForBoundary) and prepares it. A boundary that is absent, does not
// parse, or is empty after cleaning is an error wrapping ErrNoClipBoundary.
func PrepareBoundary(boundaryGJSON string) (*Boundary, error) {
	if boundaryGJSON == "" {
		return nil, fmt.Errorf("%w: none stored", ErrNoClipBoundary)
	}
	_, proj, err := ProjectorForBoundary(boundaryGJSON)
	if err != nil {
		return nil, fmt.Errorf("%w: boundary parse failed: %w", ErrNoClipBoundary, err)
	}
	return PrepareBoundaryIn(boundaryGJSON, proj)
}

// PrepareBoundaryIn is PrepareBoundary in proj, for a caller that holds the
// projection its results are in (the exporter, which reads it from the
// snapshot).
func PrepareBoundaryIn(boundaryGJSON string, proj *UTMProjector) (*Boundary, error) {
	if boundaryGJSON == "" {
		return nil, fmt.Errorf("%w: none stored", ErrNoClipBoundary)
	}
	bbox, err := BBoxFromGeoJSON(boundaryGJSON)
	if err != nil {
		return nil, fmt.Errorf("%w: boundary parse failed: %w", ErrNoClipBoundary, err)
	}
	g, _, dropped, err := GeoJSONToProjectedGeometryDropped(boundaryGJSON, proj)
	switch {
	case err != nil:
		return nil, fmt.Errorf("%w: boundary parse failed: %w", ErrNoClipBoundary, err)
	case g.IsEmpty():
		return nil, fmt.Errorf("%w: boundary empty after cleaning", ErrNoClipBoundary)
	}
	b := NewBoundary(g)
	b.GeoJSON, b.BBox, b.Proj, b.Dropped = boundaryGJSON, bbox, proj, dropped
	return b, nil
}

// NewBoundary prepares g, a projected polygonal boundary, for the tests
// below. It has no GeoJSON, BBox or Proj, so PointsInside cannot be used on
// it; the projected-coordinate methods can.
func NewBoundary(g geom.Geometry) *Boundary {
	segs := boundarySegments(g)
	b := &Boundary{
		Geom:  g,
		valid: g.Validate() == nil,
		segs:  segs,
		idx:   NewGeomIndexFromGeoms(segs),
		maxX:  math.Inf(1),
	}
	if _, hi, ok := g.Envelope().MinMaxXYs(); ok {
		b.maxX = hi.X
	}
	return b
}

// Contains reports whether p, in projected coordinates, lies inside the
// boundary (a point on its edge counts as in).
//
// Every answer is the one geom.Intersects gives for the point and the
// boundary. That test walks every vertex of the boundary for each point,
// which for a city of 100,000 roads inside a 200,000-vertex boundary takes
// minutes, so a point takes it only when it must: when the boundary is not
// valid (the ray cast below counts overlapping rings by parity and can
// disagree), or when the point is within onBoundaryTol of a boundary segment
// (on the edge, where the two could round differently). Any other point is
// decided by centerInside's ray cast over the boundary's indexed segments.
func (b *Boundary) Contains(p geom.Point) bool {
	if !b.valid || nearSegment(p, b.segs, b.idx, onBoundaryTol) {
		return geom.Intersects(p.AsGeometry(), b.Geom)
	}
	return centerInside(p, b.segs, b.idx, b.maxX)
}

// Intersects reports whether g, in projected coordinates, has any point
// inside the boundary or on its edge: the answer geom.Intersects gives,
// without walking the whole boundary for each geometry. A part of g whose
// first vertex is inside answers at once. Otherwise g meets the boundary
// only where one of its segments meets an indexed boundary edge
// (segmentCuts), or where a boundary ring lies wholly inside a polygon of
// g, which a vertex of an edge in g's envelope then shows.
func (b *Boundary) Intersects(g geom.Geometry) bool {
	if g.IsEmpty() {
		return false
	}
	parts := g.Dump()
	for _, part := range parts {
		if xy, ok := firstXY(part); ok && b.Contains(xy.AsPoint()) {
			return true
		}
	}
	ids := b.idx.SearchIDs(g.Envelope())
	if len(ids) == 0 {
		// No boundary edge near g: every part is wholly inside or
		// outside, and none is inside.
		return false
	}
	for _, part := range parts {
		for _, seq := range partSequences(part) {
			for i := 0; i+1 < seq.Length(); i++ {
				a, c := seq.GetXY(i), seq.GetXY(i+1)
				for _, id := range b.idx.SearchIDs(geom.NewEnvelope(a, c)) {
					edge, ok := b.segs[id].AsLineString()
					if !ok {
						continue
					}
					es := edge.Coordinates()
					if cuts, _ := segmentCuts(a, c, es.GetXY(0), es.GetXY(1), nil, nil); len(cuts) > 0 {
						return true
					}
				}
			}
		}
	}
	if g.Dimension() < 2 {
		return false
	}
	for _, id := range ids {
		if xy, ok := firstXY(b.segs[id]); ok && geom.Intersects(xy.AsPoint().AsGeometry(), g) {
			return true
		}
	}
	return false
}

// firstXY is the first vertex of a part of a geometry (Dump's).
func firstXY(part geom.Geometry) (geom.XY, bool) {
	if pt, ok := part.AsPoint(); ok {
		return pt.XY()
	}
	for _, seq := range partSequences(part) {
		if seq.Length() > 0 {
			return seq.GetXY(0), true
		}
	}
	return geom.XY{}, false
}

// partSequences is the coordinates of a part of a geometry (Dump's): a
// line's, or each of a polygon's rings.
func partSequences(part geom.Geometry) []geom.Sequence {
	if ls, ok := part.AsLineString(); ok {
		return []geom.Sequence{ls.Coordinates()}
	}
	poly, ok := part.AsPolygon()
	if !ok {
		return nil
	}
	var seqs []geom.Sequence
	for _, ring := range poly.DumpRings() {
		seqs = append(seqs, ring.Coordinates())
	}
	return seqs
}

// PointsInside reports, for each lon/lat point, whether it lies inside the
// boundary (Contains). Points are tested on every core. The boundary must
// have a projection (PrepareBoundary).
func (b *Boundary) PointsInside(pts [][2]float64) []bool {
	// ParallelMap returns short only when its context is canceled, and this
	// one cannot be.
	return ParallelMap(context.Background(), pts, func(_ int, p [2]float64) []bool {
		return []bool{b.Contains(projectedPoint(p, b.Proj))}
	}, nil)
}

// LengthsInside returns, for each of lines, the length of it that lies
// inside the boundary, in the same projected coordinates (a stretch on the
// boundary's edge counts as in). Each part of a line is measured on its own.
// A part that meets no boundary edge is wholly inside or wholly outside, and
// its first vertex decides which (Contains). A part that meets one is cut
// wherever its segments meet the boundary's indexed edges, and each piece
// between two cuts counts when its midpoint is inside. That is the length
// geom.Intersection(part, boundary) gives, to rounding, without the overlay,
// which converts the whole boundary on every call: for Houston, a third of
// every byte compute allocated. An invalid boundary still takes the overlay
// (falling back to the cut walk if it fails). Lines are measured on every
// core; ctx cancellation returns the lengths done so far.
func (b *Boundary) LengthsInside(ctx context.Context, lines []geom.Geometry) []float64 {
	return ParallelMap(ctx, lines, func(_ int, line geom.Geometry) []float64 {
		var l float64
		var cuts []float64
		for _, part := range line.Dump() {
			ls, ok := part.AsLineString()
			if !ok || ls.IsEmpty() {
				continue
			}
			var in float64
			in, cuts = b.lineStringInside(ls, cuts)
			l += in
		}
		return []float64{l}
	}, nil)
}

// lineStringInside is the length of ls inside the boundary (LengthsInside).
// cuts is scratch space, returned for reuse.
func (b *Boundary) lineStringInside(ls geom.LineString, cuts []float64) (float64, []float64) {
	if !b.valid {
		// The cut walk's point tests count overlapping rings by parity;
		// an invalid boundary takes the overlay itself.
		if inter, err := geom.Intersection(ls.AsGeometry(), b.Geom); err == nil {
			return inter.Length(), cuts
		}
	}
	seq := ls.Coordinates()
	var pieces []linePiece
	meets := false
	for i := 0; i+1 < seq.Length(); i++ {
		p := linePiece{a: seq.GetXY(i), c: seq.GetXY(i + 1)}
		start := len(cuts)
		for _, id := range b.idx.SearchIDs(geom.NewEnvelope(p.a, p.c)) {
			if edge, ok := b.segs[id].AsLineString(); ok {
				es := edge.Coordinates()
				cuts, p.along = segmentCuts(p.a, p.c, es.GetXY(0), es.GetXY(1), cuts, p.along)
			}
		}
		p.cuts = cuts[start:len(cuts):len(cuts)]
		meets = meets || len(p.cuts) > 0
		pieces = append(pieces, p)
	}
	if !meets {
		if seq.Length() > 0 && b.Contains(geom.NewPoint(seq.Get(0))) {
			return ls.Length(), cuts[:0]
		}
		return 0, cuts[:0]
	}
	var total float64
	for _, p := range pieces {
		total += b.pieceInside(p)
	}
	return total, cuts[:0]
}

// linePiece is one segment a-c of a line that meets the boundary's edge:
// where it meets an edge (cuts) and the stretches of it that lie on one
// (along), as fractions of it.
type linePiece struct {
	a, c  geom.XY
	cuts  []float64
	along [][2]float64
}

// pieceInside is the length of p inside the boundary: each stretch between
// two cuts counts when it lies on an edge or its midpoint is inside.
func (b *Boundary) pieceInside(p linePiece) float64 {
	d := p.c.Sub(p.a)
	segLen := d.Length()
	if segLen == 0 {
		return 0
	}
	slices.Sort(p.cuts)
	var total float64
	t0 := 0.0
	for _, t1 := range append(p.cuts, 1) {
		if t1 > t0 {
			// A stretch on an edge is on the boundary, so inside: its
			// midpoint rounds to either side of the edge, and the point test
			// cannot be trusted with it.
			t := (t0 + t1) / 2
			onEdge := slices.ContainsFunc(p.along, func(iv [2]float64) bool { return iv[0] <= t && t <= iv[1] })
			if onEdge || b.Contains(p.a.Add(d.Scale(t)).AsPoint()) {
				total += (t1 - t0) * segLen
			}
		}
		t0 = max(t0, t1)
	}
	return total
}

// segmentCuts appends to cuts where the segment a-c meets the edge p-q, as
// fractions of a-c in [0, 1]: the one point where they cross or touch, or
// both ends of the stretch where they lie along each other (within
// onBoundaryTol), which it also appends to along.
func segmentCuts(a, c, p, q geom.XY, cuts []float64, along [][2]float64) ([]float64, [][2]float64) {
	d, e, r := c.Sub(a), q.Sub(p), p.Sub(a)
	dd := d.Dot(d)
	if dd == 0 {
		return cuts, along
	}
	denom := d.Cross(e)
	if math.Abs(denom) > 1e-12*math.Sqrt(dd*e.Dot(e)) {
		t, u := r.Cross(e)/denom, r.Cross(d)/denom
		if t >= 0 && t <= 1 && u >= 0 && u <= 1 {
			cuts = append(cuts, t)
		}
		return cuts, along
	}
	// Parallel: along each other only when p lies on a-c's line.
	if math.Abs(r.Cross(d))/math.Sqrt(dd) > onBoundaryTol {
		return cuts, along
	}
	tp, tq := r.Dot(d)/dd, q.Sub(a).Dot(d)/dd
	lo, hi := max(min(tp, tq), 0), min(max(tp, tq), 1)
	if hi < lo {
		return cuts, along
	}
	return append(cuts, lo, hi), append(along, [2]float64{lo, hi})
}

// clipHexesWhole is ClipHexes with every straddling hex intersected with the
// whole boundary parts it meets, in parallel. It is the clip for an invalid
// boundary, which the local clip's pieces cannot be cut from safely.
func (b *Boundary) clipHexesWhole(ctx context.Context, hexes []Hex, counter *atomic.Int64) []Hex {
	// Polygon-part index: whole boundary parts, for clipping straddling hexes.
	polyIdx := NewGeomIndex(b.Geom)

	return ParallelMap(ctx, hexes, func(_ int, h Hex) []Hex {
		hexEnv := h.Geom.Envelope()

		if len(b.idx.SearchIDs(hexEnv)) == 0 {
			// No boundary edge in the hex envelope: the whole hex is on one
			// side of the boundary. Classify by the hex center.
			if b.Contains(h.Geom.Centroid()) {
				return []Hex{h} // fully interior, keep unclipped
			}
			return nil // fully exterior, drop
		}

		// Boundary edges straddle the hex envelope: clip against the
		// overlapping boundary polygon part(s).
		candidates := polyIdx.Search(hexEnv)
		if len(candidates) == 0 {
			return nil
		}
		clipped, ok := clipHexToCandidates(h, candidates)
		if !ok {
			return nil
		}
		return []Hex{clipped}
	}, counter)
}
