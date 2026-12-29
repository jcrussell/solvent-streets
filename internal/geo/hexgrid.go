package geo

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"sync/atomic"

	"github.com/peterstace/simplefeatures/geom"

	"github.com/jcrussell/solvent-streets/internal/stats"
)

// Hex represents a single hexagon in a flat-top hex grid.
type Hex struct {
	ID      string  // "hex:{col}:{row}"
	CenterX float64 // projected X
	CenterY float64 // projected Y
	Col     int
	Row     int
	Geom    geom.Geometry
}

// InteriorXY returns a projected point inside the hex as stored: its center
// when that lies within Geom (every unclipped hex, and most clipped ones),
// else a point on the surface of its clipped geometry. A hex clipped to the
// boundary keeps the lattice center in CenterX/CenterY, which for an edge
// sliver can lie across a river or in the neighboring city; anything that
// measures from "the hex" (services routing) should start here instead. A
// hex with no geometry returns its center.
func (h Hex) InteriorXY() (float64, float64) {
	if h.Geom.IsEmpty() {
		return h.CenterX, h.CenterY
	}
	center := geom.NewPoint(geom.Coordinates{X: h.CenterX, Y: h.CenterY}).AsGeometry()
	if geom.Intersects(center, h.Geom) {
		return h.CenterX, h.CenterY
	}
	if xy, ok := h.Geom.PointOnSurface().XY(); ok {
		return xy.X, xy.Y
	}
	return h.CenterX, h.CenterY
}

// IsWhole reports whether h's geometry is exactly the lattice hexagon of
// the given edge at its center, as HexGrid built it: a hex no clip has cut.
// A reader that knows the lattice (hexgrid.geojson's "lattice") can rebuild
// such a hex from its id alone.
func (h Hex) IsWhole(edge float64) bool {
	return geom.ExactEquals(h.Geom, hexPolygon(h.CenterX, h.CenterY, edge))
}

// HexGrid generates a flat-top hex tiling over a projected bounding box.
// edge is the hex edge length in projected units (meters for UTM).
// Returns hexes that intersect the bounding box.
func HexGrid(minX, minY, maxX, maxY, edge float64) []Hex {
	// Guard degenerate inputs. A non-positive edge makes the hex spacings zero,
	// so the startCol/endCol divisions below become ±Inf/NaN loop bounds; an
	// inverted or zero-extent bbox (maxX<=minX or maxY<=minY) has no interior to
	// tile. Return nil — the same result the loops produce when they cover no
	// cell — so callers need no new error channel.
	//
	// NaN and ±Inf each need their own test, because `edge <= 0` is false for
	// all three. A non-finite edge produces exactly one hex whose polygon is
	// entirely NaN, and the hexArea <= 0 guard further down never sees it: a
	// NaN envelope overlaps nothing, so the R-tree search in ComputeHexStats
	// returns zero candidates and the function returns early. The result is a
	// silently EMPTY hex layer — a blank city — not NaN coverage.
	//
	// +Inf is the reachable one. config rejects non-finite hex_edge_m at load,
	// but HexGrid is exported, so keep the check here too.
	if !stats.IsFinite(edge) || edge <= 0 || maxX <= minX || maxY <= minY {
		return nil
	}

	// Flat-top hex dimensions
	w := 2 * edge            // width of hex
	h := math.Sqrt(3) * edge // height of hex
	colSpacing := w * 3 / 4  // horizontal distance between hex centers
	rowSpacing := h          // vertical distance between hex centers

	// Determine grid bounds with some margin
	startCol := int(math.Floor((minX - edge) / colSpacing))
	endCol := int(math.Ceil((maxX + edge) / colSpacing))
	startRow := int(math.Floor((minY - h/2) / rowSpacing))
	endRow := int(math.Ceil((maxY + h/2) / rowSpacing))

	var hexes []Hex
	for col := startCol; col <= endCol; col++ {
		for row := startRow; row <= endRow; row++ {
			cx := float64(col) * colSpacing
			cy := float64(row) * rowSpacing
			// Odd columns are offset vertically by half a row
			if col%2 != 0 {
				cy += h / 2
			}

			// Quick envelope reject
			if cx+edge < minX || cx-edge > maxX || cy+h/2 < minY || cy-h/2 > maxY {
				continue
			}

			poly := hexPolygon(cx, cy, edge)
			hexes = append(hexes, Hex{
				ID:      fmt.Sprintf("hex:%d:%d", col, row),
				CenterX: cx,
				CenterY: cy,
				Col:     col,
				Row:     row,
				Geom:    poly,
			})
		}
	}
	return hexes
}

// hexPolygon creates a flat-top regular hexagon as a Geometry.
func hexPolygon(cx, cy, edge float64) geom.Geometry {
	// Flat-top hex vertices at angles 0, 60, 120, 180, 240, 300 degrees
	coords := make([]float64, 14) // 7 points * 2 coords (close the ring)
	for i := range 6 {
		angle := float64(i) * math.Pi / 3
		coords[i*2] = cx + edge*math.Cos(angle)
		coords[i*2+1] = cy + edge*math.Sin(angle)
	}
	// Close the ring
	coords[12] = coords[0]
	coords[13] = coords[1]

	seq := geom.NewSequence(coords, geom.DimXY)
	ring := geom.NewLineString(seq)
	poly := geom.NewPolygon([]geom.LineString{ring})
	return poly.AsGeometry()
}

// HexStat holds per-hex coverage statistics.
type HexStat struct {
	HexID        string
	ResourceType string
	Area         float64
	PctCovered   float64
	// ParkingSpaces is the parking spaces apportioned to this hex
	// (ComputeHexWeightedSharesN, folded in by the compute pass); 0 for every
	// other resource. In-memory only: compute persists it to hex_metrics
	// under metric.ParkingSpaces, beside the coverage rows.
	ParkingSpaces float64
}

// ComputeHexStats intersects each hex with the geometries indexed by idx and
// computes coverage using parallel workers. Candidates returned from the
// R-tree may overlap (e.g. when idx holds buffered feature polygons directly),
// so we union them per-hex before intersecting to avoid double-counting.
// If counter is non-nil it is incremented after each hex is processed.
// ctx cancellation stops dispatching further hexes; in-flight hexes complete.
// A hex whose coverage cannot be computed is an error (mapHexes).
func ComputeHexStats(ctx context.Context, hexes []Hex, idx *GeomIndex, resourceType string, counter *atomic.Int64) ([]HexStat, error) {
	return mapHexes(ctx, hexes, func(h Hex) ([]HexStat, error) {
		hexEnv := h.Geom.Envelope()
		ids := idx.SearchIDs(hexEnv)
		if len(ids) == 0 {
			return nil, nil
		}

		hexArea := h.Geom.Area()
		if hexArea <= 0 {
			// Degenerate hex (zero/negative area): the totalArea/hexArea below
			// would divide by zero. Skip it rather than emit an Inf/NaN pct.
			return nil, nil
		}
		totalArea, err := hexCoverageArea(h.Geom, idx, ids)
		if err != nil || totalArea <= 0 {
			return nil, err
		}
		pct := min(totalArea/hexArea*100, 100)

		return []HexStat{{
			HexID:        h.ID,
			ResourceType: resourceType,
			Area:         totalArea,
			PctCovered:   pct,
		}}, nil
	}, counter)
}

// HexGroupArea is the part of one hex's coverage that belongs to one group,
// produced by ComputeHexPartition, in m².
type HexGroupArea struct {
	HexID string
	Label string
	Area  float64
}

// ComputeHexPartition splits each hex's coverage among groups so that every
// square meter has one owner. geoms and labels are parallel slices: geoms[i]
// belongs to group labels[i]. precedence lists the group labels from the
// strongest claim to the weakest: where groups overlap inside a hex, the
// overlap belongs to the one listed first. A label missing from precedence
// ranks after every listed one, by name.
//
// It returns each group's total, and the per-hex breakdown the totals are
// summed from: one entry per (hex, group) with area above minShareArea, in hex order
// and, within a hex, in precedence order, so a caller folding them gets the
// same float sums every run. Two properties hold by construction:
//
//   - within a hex, the groups' areas sum to the union of all the geoms
//     clipped to that hex, which is the hex's ComputeHexStats area;
//   - a group's area is the union of its own geoms less whatever stronger
//     groups cover, so the strongest group present gets its whole union.
//
// The totals have exactly one key per distinct input label: a label whose
// geoms cover no hex, or lie wholly under stronger groups, maps to 0.
//
// It is one pass: one R-tree search per hex, then one running union per group
// present in that hex. If counter is non-nil it is incremented after each hex
// is processed. ctx cancellation stops dispatching further hexes; in-flight
// hexes complete. A length mismatch between geoms and labels returns empty
// results rather than indexing out of range. A hex that cannot be split is an
// error (mapHexes).
func ComputeHexPartition(ctx context.Context, hexes []Hex, geoms []geom.Geometry, labels, precedence []string, counter *atomic.Int64) (map[string]float64, []HexGroupArea, error) {
	if len(geoms) != len(labels) {
		return map[string]float64{}, nil, nil
	}
	rank := make(map[string]int, len(precedence))
	for i, label := range precedence {
		rank[label] = i
	}
	stronger := func(a, b string) int {
		ra, aok := rank[a]
		rb, bok := rank[b]
		switch {
		case aok && bok:
			return cmp.Compare(ra, rb)
		case aok:
			return -1
		case bok:
			return 1
		}
		return cmp.Compare(a, b)
	}
	idx := NewGeomIndexFromGeoms(geoms)

	perHex, err := mapHexes(ctx, hexes, func(h Hex) ([]HexGroupArea, error) {
		return hexPartition(h, idx, labels, stronger)
	}, counter)
	if err != nil {
		return nil, nil, err
	}

	areas := make(map[string]float64)
	for _, label := range labels {
		areas[label] = 0
	}
	for _, ga := range perHex {
		areas[ga.Label] += ga.Area
	}
	return areas, perHex, nil
}

// minShareArea is the smallest area, in m², a group can hold in a hex. A
// group lying wholly under stronger ones adds nothing to the union, but the
// two areas subtracted differ by the overlay's float noise, which must not
// become a share. That noise grows with the size of the coordinates: about
// 1e-11 m² near the origin and 1e-3 m² at UTM northings in the millions of
// meters. A square centimeter clears it and is no pavement.
const minShareArea = 1e-2

// hexPartition is the per-hex body of ComputeHexPartition. It walks the groups
// present in h from strongest to weakest, growing one union: a group's area is
// what its fragments add to the union of every stronger group's.
func hexPartition(h Hex, idx *GeomIndex, labels []string, stronger func(a, b string) int) ([]HexGroupArea, error) {
	ids := idx.SearchIDs(h.Geom.Envelope())
	if len(ids) == 0 {
		return nil, nil
	}
	byLabel := make(map[string][]int)
	for _, id := range ids {
		byLabel[labels[id]] = append(byLabel[labels[id]], id)
	}
	present := slices.SortedFunc(maps.Keys(byLabel), stronger)

	var claimed []geom.Geometry // the union so far, as one geometry
	var claimedArea float64
	var pieces []geom.Geometry // every fragment so far and its id, to say which failed
	var pieceIDs []int
	out := make([]HexGroupArea, 0, len(present))
	for _, label := range present {
		fragments, kept, err := clipToHex(h.Geom, idx, byLabel[label])
		if err != nil {
			return nil, err
		}
		if len(fragments) == 0 {
			continue
		}
		pieces, pieceIDs = append(pieces, fragments...), append(pieceIDs, kept...)
		union, err := unionFragments(append(fragments, claimed...))
		if err != nil {
			return nil, &geomError{geom: unionCulprit(pieces, pieceIDs), err: err}
		}
		area := union.Area() - claimedArea
		claimed, claimedArea = []geom.Geometry{union}, union.Area()
		if area > minShareArea {
			out = append(out, HexGroupArea{HexID: h.ID, Label: label, Area: area})
		}
	}
	return out, nil
}

// HexShares is one hex's apportioned shares of several per-feature weight
// columns, produced by ComputeHexWeightedSharesN. Values is index-aligned with
// the weight columns passed in.
type HexShares struct {
	HexID  string
	Values []float64
}

// ComputeHexWeightedSharesN apportions each geom's weights onto the hexes it
// overlaps by area fraction: in column c a hex receives
// Σᵢ weights[c][i] × Area(h ∩ geomᵢ) / Area(geomᵢ) over the candidates
// touching it, so a feature's weight is split across the hexes it straddles
// and sums back to the weight when the feature lies within the grid. Several
// columns (e.g. population and housing units of the same census blocks) share
// one R-tree search and one hex ∩ geom clip, the expensive part, per (hex,
// geom) pair.
//
// Unlike ComputeHexStats this does NOT union overlapping candidates — the
// weight belongs to the feature, not to the paved surface — so two overlapping
// lots, or a multipolygon relation and a separately tagged member way, both
// contribute their full weight. Zero-area geoms contribute nothing. A hex is
// omitted when no column receives a positive share. ctx cancellation stops
// dispatching further hexes and yields a partial result, exactly like
// ComputeHexStats; callers guard with ctx.Err() before persisting. Any column
// whose length differs from geoms, or an empty column list, returns nil. A hex
// a geom cannot be clipped to is an error (mapHexes).
func ComputeHexWeightedSharesN(ctx context.Context, hexes []Hex, geoms []geom.Geometry, weights [][]float64, counter *atomic.Int64) ([]HexShares, error) {
	if len(weights) == 0 {
		return nil, nil
	}
	for _, col := range weights {
		if len(col) != len(geoms) {
			return nil, nil
		}
	}
	totals := make([]float64, len(geoms))
	for i, g := range geoms {
		totals[i] = g.Area()
	}
	idx := NewGeomIndexFromGeoms(geoms)
	return mapHexes(ctx, hexes, func(h Hex) ([]HexShares, error) {
		sums, err := hexWeightedSums(h, idx, totals, weights)
		if err != nil {
			return nil, err
		}
		for _, v := range sums {
			if v > 0 {
				return []HexShares{{HexID: h.ID, Values: sums}}, nil
			}
		}
		return nil, nil
	}, counter)
}

// hexWeightedSums is the per-hex body of ComputeHexWeightedSharesN: one
// R-tree search for h's candidates, then each candidate's in-hex area
// fraction times every weight column. Each geom is its own group, so there is
// nothing to union: the in-hex area is the single-candidate clip. Returns nil
// when no candidate touches h.
func hexWeightedSums(h Hex, idx *GeomIndex, totals []float64, weights [][]float64) ([]float64, error) {
	ids := idx.SearchIDs(h.Geom.Envelope())
	if len(ids) == 0 {
		return nil, nil
	}
	sums := make([]float64, len(weights))
	for _, id := range ids {
		if totals[id] <= 0 {
			continue
		}
		area, err := hexCoverageArea(h.Geom, idx, []int{id})
		if err != nil {
			return nil, err
		}
		if area <= 0 {
			continue
		}
		frac := area / totals[id]
		for c, col := range weights {
			sums[c] += col[id] * frac
		}
	}
	return sums, nil
}

// hexCoverageArea returns the area within h covered by the candidate features,
// those at ids in idx.
// It clips first: each candidate is intersected with h, reduced to its
// polygonal parts, and only the small in-hex fragments are unioned. This is
// exactly area-preserving versus unioning the candidates at full extent and
// then intersecting (Area(h ∩ ∪cᵢ) == Area(∪(h ∩ cᵢ)) by distributivity), but
// the union runs on hex-sized inputs instead of re-noding each city-spanning
// buffered feature in every hex its envelope touches.
//
// Unioning the fragments dedupes overlap between adjacent buffered features —
// two roads crossing at a junction share a width² patch that must be counted
// once, not twice. RetainPolygonal drops the 1-D shared-edge artifacts that
// Intersection can emit as mixed-dimension GeometryCollections. UnionMany
// accepts those collections without error (v0.60.0) and Area() ignores their
// 1-D parts, so the strip isn't strictly required for the area this function
// returns; it is kept for parity with clipHexToCandidates, where it IS
// required because the result geometry is retained.
func hexCoverageArea(h geom.Geometry, idx *GeomIndex, ids []int) (float64, error) {
	clipped, kept, err := clipToHex(h, idx, ids)
	if err != nil || len(clipped) == 0 {
		return 0, err
	}
	unioned, err := unionFragments(clipped)
	if err != nil {
		return 0, &geomError{geom: unionCulprit(clipped, kept), err: err}
	}
	return unioned.Area(), nil
}

// clipToHex returns the polygonal part of the intersection with hex h of each
// candidate, those at ids in idx, leaving out candidates that do not reach it.
// kept is the id of each piece's candidate.
// A candidate that cannot be intersected is an error (geomError), not one left
// out.
func clipToHex(h geom.Geometry, idx *GeomIndex, ids []int) (clipped []geom.Geometry, kept []int, err error) {
	ring := convexRing(h)
	for _, id := range ids {
		cand := idx.parts[id]
		// A polygon wholly inside the hex is its own clip: skip the overlay,
		// which would convert, node and rebuild it only to return it.
		if ring != nil && (cand.IsPolygon() || cand.IsMultiPolygon()) && insideConvex(cand, ring) {
			clipped, kept = append(clipped, cand), append(kept, id)
			continue
		}
		poly, err := polygonalIntersection(h, cand)
		if err != nil {
			return nil, nil, &geomError{geom: id, err: err}
		}
		if !poly.IsEmpty() {
			clipped, kept = append(clipped, poly), append(kept, id)
		}
	}
	return clipped, kept, nil
}

// polygonalIntersection is the polygonal part of a ∩ b, empty when they share
// no area.
func polygonalIntersection(a, b geom.Geometry) (geom.Geometry, error) {
	inter, err := overlay([]geom.Geometry{a, b}, func(gs []geom.Geometry) (geom.Geometry, error) {
		return geom.Intersection(gs[0], gs[1])
	})
	if err != nil {
		return geom.Geometry{}, fmt.Errorf("intersection: %w", err)
	}
	poly, err := RetainPolygonal(inter)
	if err != nil {
		return geom.Geometry{}, fmt.Errorf("polygonal part of an intersection: %w", err)
	}
	return poly, nil
}

// unionFragments is UnionAll of the pieces of features cut to one hex.
func unionFragments(fragments []geom.Geometry) (geom.Geometry, error) {
	u, err := overlay(fragments, UnionAll)
	if err != nil {
		return geom.Geometry{}, fmt.Errorf("union: %w", err)
	}
	return u, nil
}

// unionCulprit is the id of the piece a failed union is put down to: the first
// that is invalid (a candidate wholly inside the hex is not cut, so its own
// shape reaches the union), else the last, the group being added.
func unionCulprit(pieces []geom.Geometry, ids []int) int {
	for i, p := range pieces {
		if p.Validate() != nil {
			return ids[i]
		}
	}
	return ids[len(ids)-1]
}

// overlay is op over gs. An op that fails is tried once more with every shape
// rebuilt: a valid shape with nearly coincident edges can fail an overlay on
// rounding, and its rebuilt twin covers the same ground with those edges
// noded. A shape that is invalid, or that rebuilding would change, is not
// replaced (rebuilt), and the first failure stands.
func overlay(gs []geom.Geometry, op func([]geom.Geometry) (geom.Geometry, error)) (geom.Geometry, error) {
	out, err := op(gs)
	if err == nil {
		return out, nil
	}
	again := make([]geom.Geometry, len(gs))
	for i, g := range gs {
		var ok bool
		if again[i], ok = rebuilt(g); !ok {
			return geom.Geometry{}, err
		}
	}
	if out, retryErr := op(again); retryErr == nil {
		return out, nil
	}
	return geom.Geometry{}, err
}

// rebuilt is g passed through a zero-width buffer (ValidatePolygon), and
// whether it covers the same ground: false for an invalid g, whose rebuild can
// lose a lobe, and for one whose area moves by more than minShareArea.
func rebuilt(g geom.Geometry) (geom.Geometry, bool) {
	if g.Validate() != nil {
		return g, false
	}
	r, err := ValidatePolygon(g)
	if err != nil {
		return g, false
	}
	return r, math.Abs(r.Area()-g.Area()) <= minShareArea
}

// convexRing is the exterior ring of h, a polygon without holes, as
// counter-clockwise vertices with the closing vertex dropped, when it is
// strictly convex; nil otherwise. A hex is, and most clipped hexes too.
func convexRing(h geom.Geometry) []geom.XY {
	poly, ok := h.AsPolygon()
	if !ok || poly.IsEmpty() || poly.NumInteriorRings() > 0 {
		return nil
	}
	seq := poly.ExteriorRing().Coordinates()
	n := seq.Length() - 1
	if n < 3 {
		return nil
	}
	ring := make([]geom.XY, n)
	for i := range n {
		ring[i] = seq.GetXY(i)
	}
	var sign float64
	for i := range n {
		a, b, c := ring[i], ring[(i+1)%n], ring[(i+2)%n]
		cr := b.Sub(a).Cross(c.Sub(b))
		switch {
		case cr == 0:
			return nil
		case sign == 0:
			sign = cr
		case (cr > 0) != (sign > 0):
			return nil
		}
	}
	if sign < 0 {
		slices.Reverse(ring)
	}
	return ring
}

// insideConvex reports whether every vertex of g lies strictly inside ring,
// a convex counter-clockwise ring (convexRing). A polygon whose vertices all
// do lies wholly inside it.
func insideConvex(g geom.Geometry, ring []geom.XY) bool {
	lo, hi, ok := g.Envelope().MinMaxXYs()
	if !ok {
		return false
	}
	for _, c := range [4]geom.XY{lo, hi, {X: lo.X, Y: hi.Y}, {X: hi.X, Y: lo.Y}} {
		if insideConvexXY(c, ring) {
			continue
		}
		// The envelope is not inside: test the vertices themselves.
		return allVertices(g, func(v geom.XY) bool { return insideConvexXY(v, ring) })
	}
	return true
}

// insideConvexXY reports whether p lies strictly inside ring.
func insideConvexXY(p geom.XY, ring []geom.XY) bool {
	n := len(ring)
	for i := range n {
		a, b := ring[i], ring[(i+1)%n]
		if b.Sub(a).Cross(p.Sub(a)) <= 0 {
			return false
		}
	}
	return true
}

// allVertices reports whether f holds for every vertex of polygonal g.
func allVertices(g geom.Geometry, f func(geom.XY) bool) bool {
	for _, part := range g.Dump() {
		poly, ok := part.AsPolygon()
		if !ok {
			return false
		}
		for _, r := range poly.DumpRings() {
			seq := r.Coordinates()
			for i := range seq.Length() {
				if !f(seq.GetXY(i)) {
					return false
				}
			}
		}
	}
	return true
}

// clipHexToCandidates intersects a hex with candidate boundary fragments and
// returns the clipped hex. The second return value is false if the hex has no
// intersection with any candidate.
//
// Each Intersection result is reduced to its polygonal parts via
// RetainPolygonal before merging. When a hex shares a boundary edge segment
// that lies outside the 2-D overlap, geom.Intersection emits a mixed-dimension
// GeometryCollection (the 2-D overlap plus the 1-D shared edge). The strip is
// REQUIRED here: unlike Difference, geom.Union/UnionMany propagate the 1-D
// parts into their output, so without it the retained h.Geom becomes a
// GeometryCollection carrying a stray LineString and serializes as a malformed
// hex feature. (The overlay ops do not error on a mixed GC — this is about
// keeping the stored geometry clean, not avoiding a panic.) For the
// normal clean-polygon case Intersection already returns a pure polygon and
// RetainPolygonal is a no-op.
//
// An overlay that fails is an error, never a skipped fragment, which would
// store the hex with part of its area gone and nothing to say so.
func clipHexToCandidates(h Hex, candidates []geom.Geometry) (Hex, bool, error) {
	var clipped geom.Geometry
	for _, cand := range candidates {
		poly, err := polygonalIntersection(h.Geom, cand)
		switch {
		case err != nil:
			return h, false, err
		case poly.IsEmpty():
			continue
		case clipped.IsEmpty():
			clipped = poly
			continue
		}
		clipped, err = overlay([]geom.Geometry{clipped, poly}, func(gs []geom.Geometry) (geom.Geometry, error) {
			return geom.Union(gs[0], gs[1])
		})
		if err != nil {
			return h, false, fmt.Errorf("union: %w", err)
		}
	}
	if clipped.IsEmpty() {
		return h, false, nil
	}
	h.Geom = clipped
	return h, true, nil
}

// boundarySegments decomposes every ring (exterior + interior) of every
// Polygon in g into 2-point LineStrings, one per consecutive vertex pair.
// Indexing these instead of whole rings lets a hex-envelope Search return only
// the boundary edges near that hex (a thin perimeter band) rather than the
// entire boundary, which is what makes interior-hex pruning possible.
func boundarySegments(g geom.Geometry) []geom.Geometry {
	var segs []geom.Geometry
	for _, part := range g.Dump() {
		if !part.IsPolygon() {
			continue
		}
		poly, ok := part.AsPolygon()
		if !ok {
			continue
		}
		for _, ring := range poly.DumpRings() {
			seq := ring.Coordinates()
			n := seq.Length()
			for i := 0; i+1 < n; i++ {
				a := seq.GetXY(i)
				b := seq.GetXY(i + 1)
				coords := []float64{a.X, a.Y, b.X, b.Y}
				ls := geom.NewLineString(geom.NewSequence(coords, geom.DimXY))
				segs = append(segs, ls.AsGeometry())
			}
		}
	}
	return segs
}

// CityLattice generates the unclipped hex lattice covering bbox
// ([south, west, north, east]) in proj's coordinates. Hex ids depend only on
// the projection, the bbox and the edge, so every producer and reader of a
// city's per-hex results must build its lattice here.
func CityLattice(proj *UTMProjector, bbox [4]float64, hexEdge float64) []Hex {
	minX, minY, maxX, maxY := ProjectedBBoxExtent(proj, bbox)
	return HexGrid(minX, minY, maxX, maxY, hexEdge)
}

// ErrNoClipBoundary reports that a city has no usable boundary to clip its
// hex grid against (PrepareBoundary): none is stored, it does not parse, or it
// is empty after cleaning. Compute fails on it; export tolerates it, drawing
// the unclipped lattice, to redraw a run an older compute stored over it.
var ErrNoClipBoundary = errors.New("no usable boundary to clip the hex grid against")
