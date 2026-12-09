package ingest

import (
	"context"

	"github.com/jcrussell/solvent-streets/internal/geo"
	"github.com/jcrussell/solvent-streets/internal/logs"
)

// waterClipPadM is how far past the query bbox the water polygons are
// clipped (clipWaterToBBox). The city boundary lies inside the bbox, so the
// clip's edges, which can run back and forth along the clip line where a
// concave polygon leaves and re-enters it, stay clear of the boundary.
const waterClipPadM = 100

// clipWaterToBBox clips every water polygon (outer and holes) to bbox
// padded by waterClipPadM. Only the part of the water inside the city
// boundary is ever used, and the boundary lies inside bbox, so subtracting
// the clipped water gives the same boundary; but a lake or river relation
// far larger than the city (Lake Michigan beside Milwaukee) otherwise
// reaches geo.SubtractGeoJSON with every vertex, and its projection and
// cleanup dominate the run. A polygon already inside the padded bbox is
// returned unchanged; one with no water left inside the padded bbox
// (waterless) is dropped.
func clipWaterToBBox(ctx context.Context, polys []ringPolygon, bbox [4]float64) []ringPolygon {
	clip := geo.PadBBox(bbox, waterClipPadM)
	out := make([]ringPolygon, 0, len(polys))
	for _, p := range polys {
		outer, ok := clipRingToBBox(p.outer, clip)
		if !ok {
			continue
		}
		cp := ringPolygon{outer: outer}
		for _, h := range p.holes {
			// A hole wholly outside the padded bbox (one of Lake
			// Champlain's big islands, miles from Burlington) can change
			// nothing inside it, and kept unclipped its area would count
			// against the clipped outer's in waterless.
			if disjointFromBBox(h, clip) {
				continue
			}
			if hole, ok := clipRingToBBox(h, clip); ok {
				cp.holes = append(cp.holes, hole)
			}
		}
		if waterless(cp) {
			logs.From(ctx).Debug("water: dropped a polygon with no water left inside the bbox",
				"outer_vertices", len(p.outer), "holes", len(p.holes))
			continue
		}
		out = append(out, cp)
	}
	return out
}

// waterless reports a clipped polygon with no water left: its outer has no
// area, or its holes cover it, as when the city lies wholly on an island
// (an inner ring) of a lake that also encloses the bbox, so that the outer
// and the island both clip to the padded bbox itself. Left in, it would reach
// the subtract as an empty polygon and fail it.
func waterless(p ringPolygon) bool {
	outer, holes := p.areas()
	return outer == 0 || holes >= outer*(1-1e-9)
}
