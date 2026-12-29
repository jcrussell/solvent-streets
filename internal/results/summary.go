package results

import (
	"context"
	"fmt"
	"maps"
	"math"
	"slices"

	"github.com/jcrussell/solvent-streets/internal/forecast"
	"github.com/jcrussell/solvent-streets/internal/geo"
	"github.com/jcrussell/solvent-streets/internal/resource"
	"github.com/jcrussell/solvent-streets/internal/stats"

	"github.com/peterstace/simplefeatures/geom"
)

// This file sums up the features a compute measured into the figures it
// stores beside the clipped areas: where road widths come from, what a
// parking total is made of, and the sidewalks' length. Features cover the
// city's bounding box while the stored areas are clipped to its boundary, so
// each figure counts only what lies inside the boundary: a line by the
// length of it inside (geo.Boundary.LengthsInside), and a whole feature
// that cannot be clipped, a parking lot, by its center.

// LengthInside is the centerline length, in meters, of the line features
// inside the boundary (geo.Boundary.LengthsInside): the sidewalks' length.
// A feature whose geometry is no line has no part in it. The sum runs in
// feature order, so it is the same on every run.
func LengthInside(ctx context.Context, features []resource.Feature, boundary *geo.Boundary) (float64, error) {
	var lines []geom.Geometry
	for _, f := range features {
		if line, ok := projectedLine(f, boundary.Proj); ok {
			lines = append(lines, line)
		}
	}
	inside := boundary.LengthsInside(ctx, lines)
	if err := ctx.Err(); err != nil {
		return 0, fmt.Errorf("length inside the boundary: %w", err)
	}
	var total float64
	for _, l := range inside {
		total += l
	}
	return total, nil
}

// projectedLine is f's geometry in proj, when it is a line of some length.
func projectedLine(f resource.Feature, proj geo.Projector) (geom.Geometry, bool) {
	line, _, err := geo.GeoJSONToProjectedGeometry(f.GeometryJSON, proj)
	if err != nil || !(line.Length() > 0) {
		return geom.Geometry{}, false
	}
	return line, true
}

// SummarizeRoadWidths sums up where the widths of the features inside the
// city boundary come from: the total (class "") and one entry per cohort
// class, in class order. features are roads as the compute buffers them,
// after resource.ResolveWidths. A road counts by the length of it inside the
// boundary, and its width by that length: a class's area is then about its
// length times its mean width. A road's reading counts once however little
// of it is inside. A feature whose geometry gives no length, or none inside,
// has no part in it. The sums run in feature order, so they are the same on
// every run.
//
// Each entry also says what its readings look like: how many roads have one,
// how many of those are a sample's, how many are beside a sample, and the
// quantiles of the measured widths (stats.WeightedQuantiles). They follow the
// class means the fill takes (resource.ResolveWidths). A reading beside a
// sample (resource.WidthSampleGroups: of a highway value and direction that
// has sampled streets, and not one of them) takes no part in a class mean,
// and is described apart, by length, as IncidentalQuantiles. Every other reading
// is in ReadQuantiles, weighted as a class mean weights it: by the street it
// stands for, its own length when it stands for no more. The fill takes its
// means over every stored road and this summary counts the roads inside the
// boundary, so at a city's edge the two are not quite the same readings. Nor
// are they where a road is unpaved: its reading counts in the means, but the
// road is not pavement (resource.PavedAtGround) and is not summed here.
func SummarizeRoadWidths(ctx context.Context, features []resource.Feature, boundary *geo.Boundary) ([]RoadWidth, error) {
	proj := boundary.Proj
	var roads []widthRoad
	var lines []geom.Geometry
	beside := resource.WidthSampleGroups(features)
	for _, f := range features {
		if !resource.PavedAtGround(f.Tags) {
			continue
		}
		length, width, tagWidth, _, _, ok := resource.RoadWidths(f, proj)
		if !ok {
			continue
		}
		line, ok := projectedLine(f, proj)
		if !ok {
			continue
		}
		lines = append(lines, line)
		roads = append(roads, widthRoad{forecast.NormalizeClass(f.Tags["highway"]), f.WidthFrom, length, width, tagWidth, f.WidthStandsForM, beside(f)})
	}
	inside := boundary.LengthsInside(ctx, lines)
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("road widths: %w", err)
	}
	byClass := map[string]*widthSums{"": {}}
	for i, r := range roads {
		// The length inside, as a share of the line's own so that it is
		// in RoadWidths' measure of the road.
		r.length *= min(1, inside[i]/lines[i].Length())
		if !(r.length > 0) {
			continue
		}
		if byClass[r.class] == nil {
			byClass[r.class] = &widthSums{w: RoadWidth{Class: r.class}}
		}
		byClass[""].add(r)
		byClass[r.class].add(r)
	}
	out := make([]RoadWidth, 0, len(byClass))
	for _, class := range slices.Sorted(maps.Keys(byClass)) {
		out = append(out, byClass[class].summary())
	}
	return out, nil
}

// widthRoad is one road as SummarizeRoadWidths counts it.
type widthRoad struct {
	class                   string
	from                    resource.WidthSource
	length, width, tagWidth float64
	standsFor               float64 // of a sampled reading; 0 for any other
	beside                  bool    // its reading is beside its group's sample
}

// widthSums gathers the roads of one SummarizeRoadWidths entry.
type widthSums struct {
	w                RoadWidth
	width, tagWidth  float64 // length-weighted sums
	main, incidental []stats.Weighted
}

// add counts r in s.
func (s *widthSums) add(r widthRoad) {
	s.w.Length += r.length
	s.width += r.length * r.width
	s.tagWidth += r.length * r.tagWidth
	switch r.from {
	case resource.WidthFromRead:
		s.w.Read += r.length
		s.w.ReadCount++
		switch {
		case r.standsFor > 0:
			s.w.SampleCount++
			s.main = append(s.main, stats.Weighted{Value: r.width, Weight: r.standsFor})
		case r.beside:
			s.w.IncidentalCount++
			s.incidental = append(s.incidental, stats.Weighted{Value: r.width, Weight: r.length})
		default:
			s.main = append(s.main, stats.Weighted{Value: r.width, Weight: r.length})
		}
	case resource.WidthFromName:
		s.w.Name += r.length
	case resource.WidthFromNear:
		s.w.Near += r.length
	case resource.WidthFromClass:
		s.w.ClassMean += r.length
	case resource.WidthFromPrior:
		s.w.Prior += r.length
	case resource.WidthFromTags:
	}
}

// summary is the entry s adds up to.
func (s *widthSums) summary() RoadWidth {
	w := s.w
	if w.Length > 0 {
		w.MeanWidth, w.MeanTagWidth = s.width/w.Length, s.tagWidth/w.Length
	}
	w.ReadQuantiles, w.IncidentalQuantiles = quantiles(s.main), quantiles(s.incidental)
	return w
}

// quantiles is ws's weighted quantiles at QuantilePoints, zero for none.
func quantiles(ws []stats.Weighted) Quantiles {
	return Quantiles(stats.WeightedQuantiles(ws, QuantilePoints[:]...))
}

// ParkingSums is a scope's parking apportioned onto the city's hexes and
// summed over them: the part of each figure inside the boundary.
type ParkingSums struct {
	Tagged float64            // spaces from capacity tags
	Spaces map[string]float64 // spaces by kind
	Ground map[string]float64 // m² at ground level by kind
}

// SummarizeParking says what a scope's parking total is made of. lots is
// index-aligned with buffered (resource.ParkingLots). Spaces and ground area
// are sums' (clipped to the boundary hex by hex, as the total's are). A
// count, and a lot's size, describe a whole feature, which cannot be
// clipped: a feature counts when the center of its footprint lies inside the
// boundary. The sizes are of the surface lots alone (surface, and lots with
// no parking value): a garage's footprint is one deck and curbside bays are
// slivers, and neither is a lot's size.
func SummarizeParking(buffered []resource.BufferedFeature, lots []resource.ParkingLot, sums ParkingSums, boundary *geo.Boundary) Parking {
	counts := map[string]int{}
	var sizes []stats.Weighted
	var p Parking
	for i, b := range buffered {
		if center := b.Geom.Centroid(); center.IsEmpty() || !boundary.Contains(center) {
			continue
		}
		lot := lots[i]
		p.Lots++
		counts[lot.Kind]++
		if (lot.Kind == resource.ParkingSurface || lot.Kind == resource.ParkingUnspecified) && lot.Ground > 0 {
			sizes = append(sizes, stats.Weighted{Value: lot.Ground, Weight: 1})
		}
	}
	p.TaggedSpaces = int(math.Round(sums.Tagged))
	p.SurfaceSizes, p.HasSizes = quantiles(sizes), len(sizes) > 0
	for _, kind := range resource.LotKinds(lots) {
		p.Kinds = append(p.Kinds, ParkingKind{
			Kind: kind, Lots: counts[kind], Area: sums.Ground[kind], Spaces: int(math.Round(sums.Spaces[kind])),
		})
	}
	return p
}
