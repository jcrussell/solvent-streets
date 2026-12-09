package ingest

import (
	"math"

	"github.com/jcrussell/solvent-streets/internal/db"
	"github.com/jcrussell/solvent-streets/internal/geo"
)

// LandProbes are the lon/lat points the water strip treats as city land: a
// candidate water polygon that holds more than MaxHits of them is land-side
// and is dropped (see FetchOSMWater).
//
// Sparse probes (Dense == false) are a handful of interior points of the
// boundary, one per sub-polygon (InteriorLandProbes), and MaxHits is 0: a
// single hit rejects a candidate. Dense probes are thousands of points taken
// from the city's roads, and MaxHits allows the few that legitimately sit in
// water.
type LandProbes struct {
	Points  [][2]float64
	MaxHits int
	Dense   bool
	// Boundary is the unstripped city boundary (GeoJSON) dense probes were
	// taken in. It decides nothing; the coastline faces use it to warn only
	// about faces that matter to the city (coastlineFaces).
	Boundary string
}

// InteriorLandProbes returns one probe per sub-polygon of boundaryGJSON
// (geo.InteriorPoints): sparse, with no hit allowance.
func InteriorLandProbes(boundaryGJSON string) (LandProbes, error) {
	pts, err := geo.InteriorPoints(boundaryGJSON)
	if err != nil {
		return LandProbes{}, err
	}
	return LandProbes{Points: pts}, nil
}

// RoadLandProbes returns dense land probes taken from roads: one point per
// road that is not built over or through water, kept only when it lies
// inside boundaryGJSON (the unstripped boundary), at most one per
// roadProbeCellDeg grid cell. The point is the road's middle vertex (the
// midpoint of a two-vertex road), not its first: a bridge approach starts on
// the shore, and a road's middle is the part least likely to be at a
// shoreline. MaxHits is waterLandHitFloor, or waterLandHitFrac of the
// probes when that is more. It returns no points when fewer than
// RoadProbeMinCells cells qualify, or when boundaryGJSON is not a polygon;
// the caller then falls back to InteriorLandProbes.
func RoadLandProbes(roads []db.Feature, boundaryGJSON string) LandProbes {
	return roadLandProbes(roads, boundaryGJSON, RoadProbeMinCells)
}

// RoadProbeMinCells is the fewest road probes (grid cells) that make dense
// probes. Dense probes reject a water candidate only above the allowance,
// at least waterLandHitFloor hits, and lift the bbox-area cap; a handful of
// probes could hardly ever exceed that floor, so they would reject almost
// nothing, which is weaker than the one-hit rule of the interior points.
// Ten times the floor keeps a land-side candidate of a sparsely-roaded city
// (or one whose road fetch came back nearly empty) clearly over it.
const RoadProbeMinCells = 10 * waterLandHitFloor

func roadLandProbes(roads []db.Feature, boundaryGJSON string, minCells int) LandProbes {
	_, polys, err := geo.ParseLonLatPolygons(boundaryGJSON)
	if err != nil || len(roads) == 0 {
		return LandProbes{}
	}
	inBoundary := geo.NewPolygonsTester(polys)
	seen := make(map[[2]int64]bool)
	var pts [][2]float64
	for _, r := range roads {
		if overWater(r.Tags) {
			continue
		}
		p, ok := middlePoint(r.GeometryJSON)
		if !ok {
			continue
		}
		cell := [2]int64{int64(math.Floor(p[0] / roadProbeCellDeg)), int64(math.Floor(p[1] / roadProbeCellDeg))}
		if seen[cell] || !inBoundary(p) {
			continue
		}
		seen[cell] = true
		pts = append(pts, p)
	}
	if len(pts) == 0 || len(pts) < minCells {
		return LandProbes{}
	}
	return LandProbes{Points: pts, MaxHits: waterLandHitAllowance(len(pts)), Dense: true, Boundary: boundaryGJSON}
}

// waterLandHitAllowance is the MaxHits of n dense probes.
func waterLandHitAllowance(n int) int {
	return max(waterLandHitFloor, int(math.Ceil(waterLandHitFrac*float64(n))))
}

// overWater reports a road whose tags put it on a structure over or through
// water (a bridge, tunnel, pier, breakwater, groyne, ford, embankment,
// causeway or ferry route), so its points are not evidence of land. ArcGIS
// centerlines carry no such tags; the hit allowance absorbs their bridges.
func overWater(tags map[string]string) bool {
	for _, k := range []string{"bridge", "tunnel"} {
		if v, ok := tags[k]; ok && v != "no" {
			return true
		}
	}
	switch tags["man_made"] {
	case "pier", "breakwater", "groyne":
		return true
	}
	if _, ok := tags["causeway"]; ok {
		return true
	}
	return tags["ford"] == osmYes || tags["embankment"] == osmYes || tags["route"] == "ferry"
}

// osmYes is the OSM tag value "yes".
const osmYes = "yes"

// middlePoint returns the middle vertex of a road's first line (the
// midpoint of its only segment when it has two vertices).
func middlePoint(geometryJSON string) ([2]float64, bool) {
	_, lines := geo.LonLatParts(geometryJSON)
	if len(lines) == 0 || len(lines[0]) == 0 {
		return [2]float64{}, false
	}
	l := lines[0]
	if len(l) == 2 {
		return [2]float64{(l[0][0] + l[1][0]) / 2, (l[0][1] + l[1][1]) / 2}, true
	}
	return l[len(l)/2], true
}

// FeaturesTouchingBBox returns the features with any segment (or, for a
// single point, the point) inside or crossing bbox ([south, west, north,
// east]): the set an Overpass way(bbox) or ArcGIS envelope query over bbox
// returns. A road fetched over a larger bbox and filtered with it is
// therefore the row a fetch over bbox itself would have stored.
func FeaturesTouchingBBox(features []db.Feature, bbox [4]float64) []db.Feature {
	var out []db.Feature
	for _, f := range features {
		if _, parts := geo.LonLatParts(f.GeometryJSON); touchesBBox(parts, bbox) {
			out = append(out, f)
		}
	}
	return out
}

func touchesBBox(parts [][][2]float64, bbox [4]float64) bool {
	for _, part := range parts {
		if len(part) == 1 {
			if _, _, ok := liangBarsky(part[0], part[0], bbox); ok {
				return true
			}
		}
		for i := 1; i < len(part); i++ {
			if _, _, ok := liangBarsky(part[i-1], part[i], bbox); ok {
				return true
			}
		}
	}
	return false
}

// landProbeIndex answers "how many probes lie inside this ring" for the
// many candidate rings of one water fetch. Probes are bucketed into a
// uniform grid over their bbox, so a ring visits only the cells its own
// bbox overlaps; with many probes in a ring's bbox the ring is edge-indexed
// (geo.NewRingTester), so each point-in-ring test reads one band of edges rather
// than every vertex. A ring with few probes in its bbox is tested with
// geo.PointInRing directly. Both paths compute the same ray-cast parity, so the
// count does not depend on which one ran. Coastal cities produce hundreds
// of water polygons, and dense road probes number in the hundreds of
// thousands.
type landProbeIndex struct {
	probes [][2]float64
	// maxHits is LandProbes.MaxHits: a candidate holding more probes than
	// this holds city land (landHit).
	maxHits int
	// dense is LandProbes.Dense.
	dense bool
	// Overall bbox of every probe (lon/lat). Inclusive; degenerate when
	// len(probes)==1.
	minX, minY, maxX, maxY float64

	// Grid buckets: cells[row*cols+col] holds indexes into probes.
	cols, rows   int
	cellW, cellH float64
	cells        [][]int32
}

// probeGridTarget is the mean number of probes per grid cell the index aims
// for. Small enough that a ring's bbox reads few probes outside it, large
// enough that the grid stays a small fraction of the probe slice.
const probeGridTarget = 4

// newLandProbeIndexFor indexes lp's points with its allowance.
func newLandProbeIndexFor(lp LandProbes) *landProbeIndex {
	idx := newLandProbeIndex(lp.Points)
	idx.maxHits, idx.dense = lp.MaxHits, lp.Dense
	return idx
}

// landHit reports whether a candidate holding hits probes holds city land:
// more hits than the allowance (any hit, for sparse probes).
func (l *landProbeIndex) landHit(hits int) bool { return hits > l.maxHits }

// capArea is the bbox area acceptWaterPolygon caps a water way or relation
// outer at (maxOuterBboxAreaFraction): bboxArea for sparse probes, and 0,
// no cap, for dense ones, whose hit count is the land test instead.
func (l *landProbeIndex) capArea(bboxArea float64) float64 {
	if l.dense {
		return 0
	}
	return bboxArea
}

func newLandProbeIndex(probes [][2]float64) *landProbeIndex {
	idx := &landProbeIndex{probes: probes}
	if len(probes) == 0 {
		return idx
	}
	idx.minX, idx.maxX = probes[0][0], probes[0][0]
	idx.minY, idx.maxY = probes[0][1], probes[0][1]
	for _, p := range probes[1:] {
		idx.minX = math.Min(idx.minX, p[0])
		idx.maxX = math.Max(idx.maxX, p[0])
		idx.minY = math.Min(idx.minY, p[1])
		idx.maxY = math.Max(idx.maxY, p[1])
	}
	side := max(1, int(math.Sqrt(float64(len(probes))/probeGridTarget)))
	idx.cols, idx.rows = side, side
	idx.cellW = (idx.maxX - idx.minX) / float64(side)
	idx.cellH = (idx.maxY - idx.minY) / float64(side)
	idx.cells = make([][]int32, side*side)
	for i, p := range probes {
		c := idx.cellOf(p[0], p[1])
		idx.cells[c] = append(idx.cells[c], int32(i))
	}
	return idx
}

// col, row and cellOf map a coordinate to its grid cell, clamped to the
// grid so a coordinate outside the probe bbox maps to the nearest edge cell.
func (l *landProbeIndex) col(x float64) int { return geo.GridStep(x, l.minX, l.cellW, l.cols) }
func (l *landProbeIndex) row(y float64) int { return geo.GridStep(y, l.minY, l.cellH, l.rows) }
func (l *landProbeIndex) cellOf(x, y float64) int {
	return l.row(y)*l.cols + l.col(x)
}

func (l *landProbeIndex) Len() int { return len(l.probes) }

// inBBox returns the probes inside the inclusive bbox, read from the grid
// cells it overlaps.
func (l *landProbeIndex) inBBox(minX, minY, maxX, maxY float64) [][2]float64 {
	var out [][2]float64
	for r := l.row(minY); r <= l.row(maxY); r++ {
		for c := l.col(minX); c <= l.col(maxX); c++ {
			for _, i := range l.cells[r*l.cols+c] {
				p := l.probes[i]
				if p[0] < minX || p[0] > maxX || p[1] < minY || p[1] > maxY {
					continue
				}
				out = append(out, p)
			}
		}
	}
	return out
}

// candidates returns the probes inside ring's bbox, or nil when the ring
// cannot contain any.
func (l *landProbeIndex) candidates(ring [][2]float64) [][2]float64 {
	if len(ring) == 0 || len(l.probes) == 0 {
		return nil
	}
	rMinX, rMinY, rMaxX, rMaxY := geo.RingBBox(ring)
	if rMaxX < l.minX || rMinX > l.maxX || rMaxY < l.minY || rMinY > l.maxY {
		return nil
	}
	return l.inBBox(rMinX, rMinY, rMaxX, rMaxY)
}

// RingHits returns the number of probes inside ring. Used by the
// coastline closure rule to detect candidate rings that overlap city
// land (those rings are land-side and would over-subtract).
func (l *landProbeIndex) RingHits(ring [][2]float64) int {
	pts := l.candidates(ring)
	if len(pts) == 0 {
		return 0
	}
	in := geo.NewRingTester(ring, len(pts))
	hits := 0
	for _, p := range pts {
		if in(p) {
			hits++
		}
	}
	return hits
}

// PolygonHits returns the number of probes that lie set-theoretic-
// inside the polygon (inside the outer ring AND outside every hole).
// A probe that lands in a hole is geometrically NOT in the water
// polygon — the hole represents a non-water region (typically a real
// island within a lake), so the polygon doesn't claim that area.
func (l *landProbeIndex) PolygonHits(p waterPolygon) int {
	pts := l.candidates(p.outer)
	if len(pts) == 0 {
		return 0
	}
	inOuter := geo.NewRingTester(p.outer, len(pts))
	var inside [][2]float64
	for _, probe := range pts {
		if inOuter(probe) {
			inside = append(inside, probe)
		}
	}
	for _, hole := range p.holes {
		if len(inside) == 0 {
			break
		}
		inHole := geo.NewRingTester(hole, len(inside))
		kept := inside[:0]
		for _, probe := range inside {
			if !inHole(probe) {
				kept = append(kept, probe)
			}
		}
		inside = kept
	}
	return len(inside)
}
