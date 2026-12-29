package export

import (
	"context"
	"fmt"

	"github.com/jcrussell/solvent-streets/internal/geo"
	"github.com/jcrussell/solvent-streets/internal/resource"
	"github.com/jcrussell/solvent-streets/internal/results"
)

// StatClassJSON is one highway class's part of the roads stat.
type StatClassJSON struct {
	Class string  `json:"class"`
	Area  float64 `json:"area"`
	// LengthM is the class's carriageway length inside the boundary.
	// Omitted for a city whose roads compute stored no width summary.
	LengthM float64 `json:"length_m,omitempty"`
}

// ParkingJSON is what the parking stat is made of (results.Parking).
type ParkingJSON struct {
	// ParkingLotCount is the parking features whose center lies inside the
	// boundary.
	ParkingLotCount int `json:"parking_lot_count"`
	// ParkingSpacesTagged is the part of the stat's spaces that comes from
	// mappers' capacity tags; the rest is estimated from lot area.
	ParkingSpacesTagged int `json:"parking_spaces_tagged"`
	// ParkingLotAreaQuantiles is the 10th, 25th, 50th, 75th and 90th
	// percentile of the surface lots' ground area, lot by lot. Omitted when
	// the city has no surface lot inside its boundary.
	ParkingLotAreaQuantiles []float64 `json:"parking_lot_area_quantiles,omitempty"`
	// Kinds is the stat by kind of parking, ordered by kind.
	Kinds []ParkingKindJSON `json:"kinds"`
}

// ParkingKindJSON is one kind of parking's part of the parking stat
// (resource.ParkingKind). The kinds' spaces sum to the stat's; their areas
// are each feature's own ground, so need not sum to its area.
type ParkingKindJSON struct {
	Kind            string  `json:"kind"`
	ParkingLotCount int     `json:"parking_lot_count"`
	ParkingLotArea  float64 `json:"parking_lot_area"`
	ParkingSpaces   int     `json:"parking_spaces"`
}

// scopeStats is meta.json's per-resource cards in scope, each with what the
// computes stored beyond its area: the roads' length and split by class, the
// sidewalks' length, and what the parking is made of. A resource with no
// total in scope has no card, and a card lacks whatever its compute did not
// store, which a city computed before the figure existed does not have.
func scopeStats(ctx context.Context, entry CityEntry, scope resource.Scope) ([]StatJSON, error) {
	totals, cohorts, err := results.Load(ctx, entry.Store, resource.AllTypes(scope))
	if err != nil {
		return nil, err
	}
	stats := statsFromTotals(totals, scope)
	for i := range stats {
		st := &stats[i]
		t := resource.Type(st.ResourceType).With(scope)
		switch t.Bare() { //nolint:exhaustive // only the pavement resources have cards
		case resource.TypeRoads:
			if err := addRoadClasses(ctx, entry, t, cohorts[t], st); err != nil {
				return nil, err
			}
			st.UnpavedLengthM = geo.RoundTo(totals[t].UnpavedLength, 1)
		case resource.TypeSidewalks:
			if tot := totals[t]; tot.HasLength {
				st.LengthM = geo.RoundTo(tot.Length, 1)
			}
		case resource.TypeParking:
			p, ok, err := results.LoadParking(ctx, entry.Store, t)
			if err != nil {
				return nil, fmt.Errorf("parking kinds: %w", err)
			}
			if ok {
				st.Parking = parkingJSON(p)
			}
		}
	}
	return stats, nil
}

// addRoadClasses fills the roads stat's length and classes: each class's area
// from the cohort split, and the lengths from the width summary where the
// roads compute stored one.
func addRoadClasses(ctx context.Context, entry CityEntry, t resource.Type, cohorts []results.Cohort, st *StatJSON) error {
	widths, err := results.LoadRoadWidths(ctx, entry.Store, t)
	if err != nil {
		return fmt.Errorf("road widths: %w", err)
	}
	length := map[string]float64{}
	for _, w := range widths {
		length[w.Class] = w.Length
	}
	st.LengthM = geo.RoundTo(length[""], 1)
	for _, c := range cohorts {
		st.Classes = append(st.Classes, StatClassJSON{Class: c.Class, Area: c.Area, LengthM: geo.RoundTo(length[c.Class], 1)})
	}
	return nil
}

func parkingJSON(p results.Parking) *ParkingJSON {
	out := &ParkingJSON{ParkingLotCount: p.Lots, ParkingSpacesTagged: p.TaggedSpaces, Kinds: []ParkingKindJSON{}}
	if p.HasSizes {
		out.ParkingLotAreaQuantiles = roundedQuantiles(p.SurfaceSizes)
	}
	for _, k := range p.Kinds {
		out.Kinds = append(out.Kinds, ParkingKindJSON{
			Kind: k.Kind, ParkingLotCount: k.Lots, ParkingLotArea: geo.RoundTo(k.Area, 1), ParkingSpaces: k.Spaces,
		})
	}
	return out
}
