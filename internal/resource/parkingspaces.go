package resource

import (
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/peterstace/simplefeatures/geom"

	"github.com/jcrussell/solvent-streets/internal/stats"
)

// ParkingSpaceAreaM2 is the gross area one surface parking space consumes,
// including its share of aisles and circulation: 35 m² (~375 sq ft). Planning
// references put a surface lot at 300–400 sq ft per space all-in (VTPI,
// Transportation Cost and Benefit Analysis II — Parking Costs, Litman; the
// bare 9×18 ft stall is ~15 m², the rest is drive aisle). 35 m² sits in the
// middle of that range: an OSM lot polygon takes in landscaped islands,
// internal drives and walkways, so the efficient end over-counts large
// campus and retail lots. A constant rather than a config knob, so changing it is a
// change to stored results: bump config.ComputeEpoch with it. Should it become
// a knob, add it to the compute-inputs hash (internal/config/hash.go) as an
// omitempty field whose zero value means this constant, so stored snapshots
// stay valid.
const ParkingSpaceAreaM2 = 35.0

// SpaceSource says how a parking-space estimate was derived.
type SpaceSource string

const (
	// SpaceSourceCapacity means the OSM capacity tag was used verbatim.
	SpaceSourceCapacity SpaceSource = "capacity"
	// SpaceSourceArea means the estimate is footprint area / ParkingSpaceAreaM2
	// (times the level count for a garage).
	SpaceSourceArea SpaceSource = "area"
	// SpaceSourceNone means no estimate could be made (no capacity, no area).
	SpaceSourceNone SpaceSource = ""
)

// EstimateParkingSpaces estimates how many vehicles a parking feature holds.
// A parseable positive-integer `capacity` tag wins outright (that is the
// mapper's count). Otherwise the footprint area in m² is divided by
// ParkingSpaceAreaM2, and for a garage (parking=multi-storey or underground)
// multiplied by the level count from the first of parking:levels, levels and,
// for multi-story, building:levels that parses to an integer above 1 — a
// garage footprint is one deck, not the whole structure. Rooftop parking is one deck however many
// stories stand under it, so its levels are not read. An estimate from area is
// rounded down and is at least minLotSpaces. A capacity like "yes", "~50" or
// "50;60" is not a count and falls through to the area rule. Returns 0 and
// SpaceSourceNone when there is nothing to go on.
func EstimateParkingSpaces(tags map[string]string, areaM2 float64) (float64, SpaceSource) {
	return estimateSpaces(tags, areaM2, minLotSpaces)
}

// minLotSpaces is the fewest spaces an estimate from area gives a mapped lot.
// Rounded down, the smallest would otherwise hold one or none.
const minLotSpaces = 2

// estimateSpaces is EstimateParkingSpaces with the fewest spaces an estimate
// from area may give.
func estimateSpaces(tags map[string]string, areaM2, fewest float64) (float64, SpaceSource) {
	if n, ok := parsePositiveInt(tags["capacity"]); ok {
		return float64(n), SpaceSourceCapacity
	}
	if areaM2 <= 0 || !stats.IsFinite(areaM2) {
		return 0, SpaceSourceNone
	}
	spaces := math.Floor(areaM2 / ParkingSpaceAreaM2)
	if isGarage(tags["parking"]) {
		if levels, ok := parkingLevels(tags); ok && levels > 1 {
			spaces *= float64(levels)
		}
	}
	spaces = max(spaces, fewest)
	if spaces <= 0 {
		return 0, SpaceSourceNone
	}
	return spaces, SpaceSourceArea
}

// The kinds of parking a parking feature is one of (ParkingKind).
const (
	ParkingSurface     = "surface"
	ParkingUnspecified = "unspecified"
	ParkingStreetSide  = "street_side"
	ParkingMultiStory  = "multi_story"
	ParkingRooftop     = "rooftop"
	ParkingUnderground = "underground"
	ParkingOther       = "other"
)

// ParkingKinds lists every value ParkingKind gives.
var ParkingKinds = []string{ParkingSurface, ParkingUnspecified, ParkingStreetSide, ParkingMultiStory, ParkingRooftop, ParkingUnderground, ParkingOther}

// ParkingKind names the kind of parking a feature's tags describe, from its
// parking value: a surface lot, curbside bays mapped as an area
// (street_side, lane, on_kerb, half_on_kerb, shoulder), a multi-story
// garage, a rooftop deck or an underground garage. A feature with no parking
// value is ParkingUnspecified, which mappers mostly leave on surface lots,
// and any other value is ParkingOther.
func ParkingKind(tags map[string]string) string {
	switch v := tags["parking"]; v {
	case "":
		return ParkingUnspecified
	case "surface":
		return ParkingSurface
	case "street_side", "lane", "on_kerb", "half_on_kerb", "shoulder":
		return ParkingStreetSide
	case parkingMultiStorey:
		return ParkingMultiStory
	case ParkingRooftop, ParkingUnderground:
		// The tag's value is the kind's name.
		return v
	default:
		return ParkingOther
	}
}

// ParkingLot is what the parking compute takes from one parking feature.
type ParkingLot struct {
	// Kind is the feature's ParkingKind.
	Kind string
	// Spaces is the estimated vehicle capacity (EstimateParkingSpaces) and
	// Source how it was reached.
	Spaces float64
	Source SpaceSource
	// Ground is the pavement at ground level the feature is, in m²: its
	// cleaned footprint, less the structures mapped inside it for a feature
	// that is not one itself, and nothing for an underground garage or an
	// unpaved lot (AtSurface).
	Ground float64
}

// ParkingLots describes each buffered parking feature, index-aligned with
// buffered. The area a feature's spaces are estimated from is its cleaned
// projected footprint, the same geometry the coverage pass measures, less
// any multi-story garage or rooftop deck mapped inside a surface lot: that
// structure stands on the lot's ground and estimates its own spaces, so
// counting its footprint in the lot as well would count it twice. An
// underground garage takes nothing from the lot above it. What is left of a lot
// mostly under structures may be only the gap between two outlines, so it is
// not given the least a whole lot holds (minLotSpaces). Pass every parking
// feature, whichever scope the result is for, so a lot's estimate does not
// depend on who owns the garage inside it.
func ParkingLots(buffered []BufferedFeature) []ParkingLot {
	var structures []structure
	for _, b := range buffered {
		if standsOnGround(b.Feature.Tags["parking"]) {
			structures = append(structures, structure{geom: b.Geom, env: b.Geom.Envelope()})
		}
	}
	lots := make([]ParkingLot, len(buffered))
	for i, b := range buffered {
		area, fewest := b.Geom.Area(), float64(minLotSpaces)
		if !isStructure(b.Feature.Tags["parking"]) {
			covered := overlapArea(b.Geom, structures)
			if covered > area/2 {
				fewest = 0
			}
			area -= covered
		}
		lot := ParkingLot{Kind: ParkingKind(b.Feature.Tags)}
		lot.Spaces, lot.Source = estimateSpaces(b.Feature.Tags, area, fewest)
		if PavedAtGround(b.Feature.Tags) && area > 0 && stats.IsFinite(area) {
			lot.Ground = area
		}
		lots[i] = lot
	}
	return lots
}

// LotKinds returns the kinds among lots, sorted.
func LotKinds(lots []ParkingLot) []string {
	seen := map[string]bool{}
	for _, lot := range lots {
		seen[lot.Kind] = true
	}
	return slices.Sorted(maps.Keys(seen))
}

// structure is a parking structure's footprint with its envelope, computed
// once: every lot is tested against every structure's.
type structure struct {
	geom geom.Geometry
	env  geom.Envelope
}

// overlapArea returns the area of lot covered by structures. Structures that
// overlap each other (a garage and a deck mapped on one outline) cover their
// shared ground once.
func overlapArea(lot geom.Geometry, structures []structure) float64 {
	if len(structures) == 0 {
		return 0
	}
	lotEnv := lot.Envelope()
	var covered []geom.Geometry
	for _, st := range structures {
		if !lotEnv.Intersects(st.env) {
			continue
		}
		inter, err := geom.Intersection(lot, st.geom)
		if err != nil || inter.IsEmpty() {
			continue // an overlap that cannot be computed is not subtracted
		}
		covered = append(covered, inter)
	}
	switch len(covered) {
	case 0:
		return 0
	case 1:
		return covered[0].Area()
	}
	union, err := geom.UnionMany(covered)
	if err != nil {
		// A rare topology error. Take the largest single overlap: it is
		// ground the lot certainly lacks, and never more than it lacks.
		var largest float64
		for _, g := range covered {
			largest = max(largest, g.Area())
		}
		return largest
	}
	return union.Area()
}

// AtSurface returns the buffered features whose footprint is pavement at
// ground level, in order (PavedAtGround). An underground garage is not: its
// outline is whatever stands above it. Nor is a road or a parking lot whose
// surface tag says it is unpaved (gravel, dirt, grass). None adds paved area,
// though a garage and a lot hold spaces and a road is still driven on.
func AtSurface(buffered []BufferedFeature) []BufferedFeature {
	out := make([]BufferedFeature, 0, len(buffered))
	for _, b := range buffered {
		if PavedAtGround(b.Feature.Tags) {
			out = append(out, b)
		}
	}
	return out
}

// PavedAtGround reports whether a feature's footprint is pavement at ground
// level: it is not an underground garage, nor a road or parking lot of an
// unpaved surface (unpavedSurface). A sidewalk (footway=sidewalk, all that is
// fetched as one) is judged by the first rule alone.
func PavedAtGround(tags map[string]string) bool {
	if tags["parking"] == "underground" {
		return false
	}
	return tags["footway"] == "sidewalk" || !unpavedSurface(tags["surface"])
}

// Unpaved reports whether a feature's surface tag says it is unpaved, whatever
// else keeps it out of the paved area (PavedAtGround).
func Unpaved(tags map[string]string) bool { return unpavedSurface(tags["surface"]) }

// unpavedSurfaces are the OSM surface values of ground that is not paved.
// Semi-paved values (grass_paver, paving_stones) are paved; a value not
// here, or no value, is taken as paved, as most roads and lots are.
var unpavedSurfaces = map[string]bool{
	"unpaved": true, "gravel": true, "fine_gravel": true, "compacted": true,
	"dirt": true, "earth": true, "ground": true, "grass": true, "mud": true,
	"sand": true, "rock": true, "pebblestone": true, "woodchips": true,
	"shells": true,
}

// unpavedSurface reports whether a surface value names unpaved ground. A
// list of values ("gravel;asphalt") is judged on its first.
func unpavedSurface(v string) bool {
	first, _, _ := strings.Cut(v, ";")
	return unpavedSurfaces[strings.ToLower(strings.TrimSpace(first))]
}

// parkingMultiStorey is the parking value of a garage that is its own
// building.
const parkingMultiStorey = "multi-storey"

// isGarage reports whether a parking value names a structure with a deck per
// level.
func isGarage(v string) bool {
	return v == parkingMultiStorey || v == "underground"
}

// isStructure reports whether a parking value names a structure rather than
// a surface lot.
func isStructure(v string) bool {
	return isGarage(v) || v == "rooftop"
}

// standsOnGround reports whether a parking value names a structure that
// occupies the ground it is drawn on, so a surface lot around it has no
// spaces there.
func standsOnGround(v string) bool {
	return v == parkingMultiStorey || v == "rooftop"
}

// parkingLevels returns the number of parking decks tags give a garage. A
// multi-story garage is its building, so its building:levels count; an
// underground one sits beneath whatever its outline shows, and that
// building's stories are not its decks.
func parkingLevels(tags map[string]string) (int, bool) {
	keys := []string{"parking:levels", "levels"}
	if tags["parking"] == parkingMultiStorey {
		keys = append(keys, "building:levels")
	}
	for _, key := range keys {
		if n, ok := parsePositiveInt(tags[key]); ok {
			return n, true
		}
	}
	return 0, false
}

// parsePositiveInt accepts only a whole string that is a positive base-10
// integer (surrounding whitespace allowed). Anything else — ranges, lists,
// approximations, words — is not a count.
func parsePositiveInt(s string) (int, bool) {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil || n <= 0 {
		return 0, false
	}
	return n, true
}
