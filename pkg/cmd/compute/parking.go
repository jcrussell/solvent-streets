package compute

import (
	"context"
	"fmt"
	"maps"
	"slices"

	"github.com/jcrussell/solvent-streets/internal/db"
	"github.com/jcrussell/solvent-streets/internal/geo"
	"github.com/jcrussell/solvent-streets/internal/resource"
	"github.com/jcrussell/solvent-streets/internal/results"
)

// parkingLots describes each parking feature for the parking resource
// (resource.ParkingLots), index-aligned with buffered, and returns nil for
// every other resource: spaces and kinds are parking concepts, so roads and
// sidewalks carry none.
func (c *computer) parkingLots(buffered []resource.BufferedFeature) []resource.ParkingLot {
	if c.opts.ResourceType.Type() != resource.TypeParking {
		return nil
	}
	return resource.ParkingLots(buffered)
}

// The weight columns mergeSpaces apportions: the spaces every hex stores,
// those of them from capacity tags, then a spaces and a ground-area column
// per kind.
const (
	parkingColSpaces = iota
	parkingColTagged
	parkingColKinds
)

// mergeSpaces apportions the parking-space estimate onto the hex grid and
// folds it into stats by hex id. A hex whose only parking is underground has
// spaces but no coverage, and gets a row with no area, under rt. The same
// clip apportions each kind's spaces and ground area, which come back summed
// over the grid. Returns stats unchanged and no sums for resources without
// lots.
func (c *computer) mergeSpaces(ctx context.Context, stats []geo.HexStat, rt resource.Type, buffered []resource.BufferedFeature, lots []resource.ParkingLot, hexes []geo.Hex) ([]geo.HexStat, results.ParkingSums, error) {
	if lots == nil {
		return stats, results.ParkingSums{}, nil
	}
	kinds := resource.LotKinds(lots)
	cols := make([][]float64, parkingColKinds+2*len(kinds))
	for i := range cols {
		cols[i] = make([]float64, len(lots))
	}
	for i, lot := range lots {
		k := parkingColKinds + 2*slices.Index(kinds, lot.Kind)
		cols[parkingColSpaces][i] = lot.Spaces
		if lot.Source == resource.SpaceSourceCapacity {
			cols[parkingColTagged][i] = lot.Spaces
		}
		cols[k][i], cols[k+1][i] = lot.Spaces, lot.Ground
	}
	shares, err := geo.ComputeHexWeightedSharesN(ctx, hexes, resource.Geoms(buffered), cols, nil)
	if err != nil {
		return nil, results.ParkingSums{}, fmt.Errorf("spread %s spaces over the hexes: %w", rt, resource.NameFeature(err, buffered))
	}
	if len(shares) == 0 {
		return stats, results.ParkingSums{}, nil
	}
	sums := results.ParkingSums{Spaces: map[string]float64{}, Ground: map[string]float64{}}
	byHex := make(map[string]float64, len(shares))
	for _, sh := range shares {
		if v := sh.Values[parkingColSpaces]; v > 0 {
			byHex[sh.HexID] += v
		}
		sums.Tagged += sh.Values[parkingColTagged]
		for i, kind := range kinds {
			sums.Spaces[kind] += sh.Values[parkingColKinds+2*i]
			sums.Ground[kind] += sh.Values[parkingColKinds+2*i+1]
		}
	}
	for i := range stats {
		stats[i].ParkingSpaces = byHex[stats[i].HexID]
		delete(byHex, stats[i].HexID)
	}
	// Sorted, so the stored rows do not depend on map order.
	for _, hexID := range slices.Sorted(maps.Keys(byHex)) {
		stats = append(stats, geo.HexStat{HexID: hexID, ResourceType: string(rt), ParkingSpaces: byHex[hexID]})
	}
	return stats, sums, nil
}

// parkingRows returns the rows saying what rt's parking total is made of
// (results.SummarizeParking), for parking; no other resource has lots.
func (c *computer) parkingRows(rt resource.Type, buffered []resource.BufferedFeature, lots []resource.ParkingLot, sums results.ParkingSums) []db.CityMetric {
	if lots == nil {
		return nil
	}
	return results.ParkingRows(rt, results.SummarizeParking(buffered, lots, sums, c.boundary))
}
