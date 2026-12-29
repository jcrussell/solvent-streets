package resource

import (
	"context"
	"fmt"
	"sync/atomic"

	"github.com/jcrussell/solvent-streets/internal/forecast"
	"github.com/jcrussell/solvent-streets/internal/geo"

	"github.com/peterstace/simplefeatures/geom"
)

// RoadClassPrecedence lists the road cohort classes (forecast.NormalizeClass)
// from the highest to the lowest. Where two roads overlap, at a junction or
// where one is drawn along another, the pavement they share belongs to the
// higher class: a crossing is built and kept up to the standard of the larger
// road.
var RoadClassPrecedence = []string{
	"motorway", "trunk", "primary", "secondary", "tertiary", forecast.ClassResidential, "service",
}

// RoadShare is the road area in one hex that belongs to one owner's roads of
// one class, in m². Every square meter of road is in exactly one share.
type RoadShare struct {
	HexID string
	Owner string
	Class string
	Area  float64
}

// HexStatsFromShares folds shares into one coverage row per hex, in the
// shares' hex order, labeled rt: the hex's area is the sum of its shares.
func HexStatsFromShares(shares []RoadShare, hexes []geo.Hex, rt Type) []geo.HexStat {
	hexArea := make(map[string]float64, len(hexes))
	for _, h := range hexes {
		hexArea[h.ID] = h.Geom.Area()
	}
	var stats []geo.HexStat
	for i := 0; i < len(shares); {
		id := shares[i].HexID
		var area float64
		for ; i < len(shares) && shares[i].HexID == id; i++ {
			area += shares[i].Area
		}
		if area <= 0 || hexArea[id] <= 0 {
			continue
		}
		stats = append(stats, geo.HexStat{HexID: id, ResourceType: string(rt), Area: area, PctCovered: min(100, area/hexArea[id]*100)})
	}
	return stats
}

// PartitionRoadAreas splits the road area of each hex among (class, owner)
// groups, so that each square meter is counted once, under one class and one
// owner (geo.ComputeHexPartition). owners is index-aligned with buffered and
// names who maintains each feature; ownerPrecedence lists every owner from
// the strongest claim to the weakest. Overlapping pavement goes to the higher
// class (RoadClassPrecedence), and between two roads of one class to the
// stronger owner.
//
// The shares come back in hex order, each hex's together, by class precedence
// and then owner precedence, and only where the area is positive. Summed over
// a hex they equal the hex's road coverage; summed over the grid, the city's.
// Buffering happens once at the caller; this only indexes and intersects. If
// counter is non-nil it is incremented after each hex. ctx cancellation
// returns the shares of the hexes already done. A hex that cannot be split is
// an error.
func PartitionRoadAreas(ctx context.Context, buffered []BufferedFeature, owners, ownerPrecedence []string, hexes []geo.Hex, counter *atomic.Int64) ([]RoadShare, error) {
	return PartitionRoadAreasUnder(ctx, nil, buffered, owners, ownerPrecedence, hexes, counter)
}

// OverRoadsOwner is the Owner of the shares PartitionRoadAreasUnder gives
// the features laid over the roads.
const OverRoadsOwner = "\x00over"

// PartitionRoadAreasUnder is PartitionRoadAreas with over laid on top of
// the roads: over claims its whole union in each hex first (shares with
// Owner OverRoadsOwner and no class), and the roads split what is left as
// PartitionRoadAreas splits it. The combined city pass lays the city's
// parking and sidewalks over every owner's roads, so its footprint is those
// plus the city's road shares less what they cover.
func PartitionRoadAreasUnder(ctx context.Context, over, buffered []BufferedFeature, owners, ownerPrecedence []string, hexes []geo.Hex, counter *atomic.Int64) ([]RoadShare, error) {
	if len(owners) != len(buffered) {
		return nil, nil
	}
	type group struct{ class, owner string }
	label := func(g group) string { return g.class + "\x00" + g.owner }
	groups := make(map[string]group)
	var precedence []string
	overGroup := group{owner: OverRoadsOwner}
	if len(over) > 0 {
		groups[label(overGroup)] = overGroup
		precedence = append(precedence, label(overGroup))
	}
	for _, class := range RoadClassPrecedence {
		for _, owner := range ownerPrecedence {
			g := group{class, owner}
			groups[label(g)] = g
			precedence = append(precedence, label(g))
		}
	}
	geoms := make([]geom.Geometry, 0, len(over)+len(buffered))
	labels := make([]string, 0, len(over)+len(buffered))
	for _, bf := range over {
		geoms, labels = append(geoms, bf.Geom), append(labels, label(overGroup))
	}
	for i, bf := range buffered {
		g := group{forecast.NormalizeClass(bf.Feature.Tags["highway"]), owners[i]}
		groups[label(g)] = g
		geoms, labels = append(geoms, bf.Geom), append(labels, label(g))
	}
	_, perHex, err := geo.ComputeHexPartition(ctx, hexes, geoms, labels, precedence, counter)
	if err != nil {
		return nil, fmt.Errorf("split road area: %w", geo.NameGeom(err, func(i int) string {
			if i < len(over) {
				return over[i].Feature.ID
			}
			return buffered[i-len(over)].Feature.ID
		}))
	}
	shares := make([]RoadShare, len(perHex))
	for i, e := range perHex {
		g := groups[e.Label]
		shares[i] = RoadShare{HexID: e.HexID, Owner: g.owner, Class: g.class, Area: e.Area}
	}
	return shares, nil
}

// HexDecayRate is one hex's road decay rate, per year.
type HexDecayRate struct {
	HexID string
	K     float64
}

// DefaultDecayBlends folds road shares into each hex's default-rate blend of
// road class decay rates, weighted by in-hex class area:
//
//	k0 = Σ_c(area_c · ClassDecayRate(c, 0)) / Σ_c area_c
//
// so a hex of arterials holds while one of residential and service streets
// rots first. It is the rate at no decay_rate override: every road class
// scales linearly in the override (forecast.ScaleRoadDecay), so the blend does
// too, and a reader applies the override to k0 itself. shares must keep each
// hex's entries together, as PartitionRoadAreas returns them; pass one
// owner's shares for that owner's blend. Output follows the shares' hex order.
func DefaultDecayBlends(shares []RoadShare) []HexDecayRate {
	var out []HexDecayRate
	for i := 0; i < len(shares); {
		id := shares[i].HexID
		var area, weighted float64
		for ; i < len(shares) && shares[i].HexID == id; i++ {
			area += shares[i].Area
			weighted += shares[i].Area * forecast.ClassDecayRate(shares[i].Class, 0)
		}
		if area > 0 {
			out = append(out, HexDecayRate{HexID: id, K: forecast.ResolveDecayRate(weighted / area)})
		}
	}
	return out
}
