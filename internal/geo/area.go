package geo

import (
	"context"
	"errors"
	"fmt"
	"math"

	"github.com/jcrussell/solvent-streets/internal/logs"

	"github.com/peterstace/simplefeatures/geom"
)

// BoundaryArea computes the area in square meters of a GeoJSON boundary
// polygon. ctx carries the run logger; when a multi-part boundary loses
// sub-polygons to cleaning failures, the logger records it at info level so
// an operator running with -v can fix the source data (see
// GeoJSONToProjectedGeometryDropped). It is not a warning: the dropped parts
// have no area, so the result is the same, and a raw log line would be the
// one machine-format line in an export's output.
// The record carries no city of its own: a caller looping over cities
// attaches one to ctx's logger (export's cityLogCtx).
func BoundaryArea(ctx context.Context, boundaryGJSON string) (float64, error) {
	_, proj, err := ProjectorForBoundary(boundaryGJSON)
	if err != nil {
		return 0, err
	}
	g, _, dropped, err := GeoJSONToProjectedGeometryDropped(boundaryGJSON, proj)
	if err != nil {
		return 0, err
	}
	if dropped > 0 {
		logs.From(ctx).Info("boundary area: dropped degenerate sub-polygons", "dropped", dropped)
	}
	if g.IsEmpty() {
		return 0, nil
	}
	// The area of the boundary the hex grid is clipped to (PrepareBoundary):
	// an invalid one's own area subtracts ground under two holes twice.
	if g.Validate() != nil {
		g = repairBoundary(NewBoundary(g)).Geom
	}
	return g.Area(), nil
}

// onBoundaryTol is how close to a boundary segment, in meters, a point is
// taken to be on the boundary by Boundary.Contains, and so decided by the
// exact test. Rounding in a ray cast at projected coordinates is nanometers.
const onBoundaryTol = 1e-3

// NearestOnSegment returns where on the segment a→b the point nearest p
// lies, as the fraction t in [0, 1] of the way from a, and its distance
// from p. A zero-length segment is its point a.
func NearestOnSegment(a, b, p geom.XY) (t, dist float64) {
	dx, dy := b.X-a.X, b.Y-a.Y
	if l2 := dx*dx + dy*dy; l2 > 0 {
		t = math.Max(0, math.Min(1, ((p.X-a.X)*dx+(p.Y-a.Y)*dy)/l2))
	}
	return t, math.Hypot(p.X-(a.X+t*dx), p.Y-(a.Y+t*dy))
}

// nearSegment reports whether p is within tol of one of segs, the two-point
// lines idx indexes.
func nearSegment(p geom.Point, segs []geom.Geometry, idx *GeomIndex, tol float64) bool {
	c, ok := p.XY()
	if !ok {
		return true
	}
	env := geom.NewEnvelope(geom.XY{X: c.X - tol, Y: c.Y - tol}, geom.XY{X: c.X + tol, Y: c.Y + tol})
	for _, id := range idx.SearchIDs(env) {
		ls, ok := segs[id].AsLineString()
		if !ok {
			return true
		}
		seq := ls.Coordinates()
		if _, d := NearestOnSegment(seq.GetXY(0), seq.GetXY(1), c); d <= tol {
			return true
		}
	}
	return false
}

// InteriorPoints returns one lon/lat point per sub-polygon of the
// polygon or multipolygon described by boundaryGJSON. For a Polygon
// the slice has one element; for a MultiPolygon it has one element
// per sub-polygon. Each point is computed via simplefeatures'
// PointOnSurface, which guarantees a point in the sub-polygon's
// interior (not on its boundary).
//
// Callers treat the returned points as presumed-land probes: a
// candidate water polygon that contains any of them is land-side
// (wrong). Sampling per sub-polygon catches cities whose boundary
// includes multiple disjoint landmasses (NYC's five boroughs, SF
// proper vs. Treasure Island), where a single point would miss
// landmasses other than the largest.
//
// Returns an error when the GeoJSON cannot be parsed, the geometry
// is empty, or the type is neither Polygon nor MultiPolygon.
func InteriorPoints(boundaryGJSON string) ([][2]float64, error) {
	g, err := geom.UnmarshalGeoJSON([]byte(boundaryGJSON))
	if err != nil {
		return nil, fmt.Errorf("parse geojson: %w", err)
	}
	if g.IsEmpty() {
		return nil, errors.New("empty geometry")
	}
	var probes [][2]float64
	add := func(p geom.Point) {
		xy, ok := p.XY()
		if ok {
			probes = append(probes, [2]float64{xy.X, xy.Y})
		}
	}
	switch g.Type() { //nolint:exhaustive // boundary geometries are only ever Polygon/MultiPolygon; other types fall through to the default error
	case geom.TypePolygon:
		add(g.MustAsPolygon().PointOnSurface())
	case geom.TypeMultiPolygon:
		mp := g.MustAsMultiPolygon()
		for i := range mp.NumPolygons() {
			poly := mp.PolygonN(i)
			if poly.IsEmpty() {
				continue
			}
			add(poly.PointOnSurface())
		}
	default:
		return nil, fmt.Errorf("unsupported geometry type for interior points: %s", g.Type())
	}
	if len(probes) == 0 {
		return nil, errors.New("no interior points produced")
	}
	return probes, nil
}
