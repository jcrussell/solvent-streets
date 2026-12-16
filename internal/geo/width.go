package geo

import (
	"strconv"
	"strings"

	"github.com/jcrussell/solvent-streets/internal/units"
)

// metersPerInch converts the inches of an imperial OSM width to meters.
const metersPerInch = 0.0254

// parseOSMWidth parses an OSM width tag value into meters. OSM width values
// are commonly bare meters ("5", "5.5"), explicitly meters ("5 m", "5m"), or
// imperial: feet/inches via the apostrophe/quote notation ("12'", "3'6\"") or
// a unit suffix ("12 ft", "12ft"). It returns (meters, true) on a successful
// parse of a positive width, or (0, false) when the value is empty, malformed,
// or non-positive so callers fall through to lower-priority estimates.
func parseOSMWidth(raw string) (float64, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, false
	}

	// Feet/inches apostrophe notation: 12', 3'6", 3'6 (the trailing inch
	// quote is optional). Detect by the foot apostrophe.
	if i := strings.IndexByte(s, '\''); i >= 0 {
		return parseFeetInches(s, i)
	}

	// Unit suffixes. Order matters: check "ft"/"feet"/"in" before the bare
	// "m" so "12 ft" doesn't accidentally match an "m" trim.
	lower := strings.ToLower(s)
	switch {
	case strings.HasSuffix(lower, "ft"):
		return parseScaled(s[:len(s)-len("ft")], units.MetersPerFoot)
	case strings.HasSuffix(lower, "feet"):
		return parseScaled(s[:len(s)-len("feet")], units.MetersPerFoot)
	case strings.HasSuffix(lower, "\""): // inches: 16"
		return parseScaled(s[:len(s)-1], metersPerInch)
	case strings.HasSuffix(lower, "in"):
		return parseScaled(s[:len(s)-len("in")], metersPerInch)
	case strings.HasSuffix(lower, "m"):
		return parseScaled(s[:len(s)-1], 1.0)
	default:
		return parseScaled(s, 1.0) // bare value is meters
	}
}

// parseScaled trims surrounding space, parses a float, and multiplies by
// scale. Returns false on parse failure or non-positive result.
func parseScaled(s string, scale float64) (float64, bool) {
	v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil || v <= 0 {
		return 0, false
	}
	return v * scale, true
}

// parseFeetInches parses a feet/inches value where apostropheIdx is the index
// of the foot apostrophe, e.g. "3'6\"" -> 3 ft 6 in. The inches portion (and
// its closing quote) is optional.
func parseFeetInches(s string, apostropheIdx int) (float64, bool) {
	feet, err := strconv.ParseFloat(strings.TrimSpace(s[:apostropheIdx]), 64)
	if err != nil || feet < 0 {
		return 0, false
	}
	meters := feet * units.MetersPerFoot

	rest := strings.TrimSpace(s[apostropheIdx+1:])
	rest = strings.TrimSuffix(rest, "\"")
	rest = strings.TrimSpace(rest)
	if rest != "" {
		inches, err := strconv.ParseFloat(rest, 64)
		if err != nil || inches < 0 {
			return 0, false
		}
		meters += inches * metersPerInch
	}
	if meters <= 0 {
		return 0, false
	}
	return meters, true
}

// Default road widths by highway classification (meters)
var defaultWidths = map[string]float64{
	"motorway":       14.0,
	"motorway_link":  7.0,
	"trunk":          12.0,
	"trunk_link":     6.0,
	"primary":        10.0,
	"primary_link":   5.0,
	"secondary":      8.0,
	"secondary_link": 4.5,
	"tertiary":       7.0,
	"tertiary_link":  4.0,
	"residential":    5.5,
	"unclassified":   5.0,
	"service":        3.5,
	"living_street":  4.0,
}

// laneWidth is the assumed width of a single travel lane.
// Source: AASHTO "A Policy on Geometric Design of Highways and Streets" (Green Book),
// Table 4-1 — standard lane width for urban arterials is 3.6 m (12 ft); 3.7 m is a
// common metric rounding used in FHWA models.
const laneWidth = 3.7 // meters per lane

// InferWidth returns the estimated road width in meters based on OSM tags.
// Priority: explicit width tag > lanes-based > highway classification fallback.
//
// oneway is not read. A one-way street and one half of a divided road both
// take the whole class default, which looks like it should double a divided
// road's width but does not on the evidence: across the corpus the one-way
// ways that do carry a lanes tag (87-93% of one-way primaries, secondaries
// and trunks) average 11.0 m on primary, 10.0 m on secondary, 7.6 m on
// tertiary and 11.3 m on trunk, at or above the defaults of 10, 8, 7 and
// 12 m. Halving the default for a one-way way would move the untagged ones
// away from their tagged neighbors.
func InferWidth(tags map[string]string) float64 {
	// 1. Explicit width tag — use as-is (surveyed width includes or
	// intentionally excludes parking; adding parkingAddon would double-count).
	if w, ok := tags["width"]; ok {
		if v, ok := parseOSMWidth(w); ok {
			return v
		}
	}

	// 2. Lanes-based
	if l, ok := tags["lanes"]; ok {
		if v, err := strconv.ParseFloat(l, 64); err == nil && v > 0 {
			return v*laneWidth + parkingAddon(tags)
		}
	}

	// 3. Highway classification fallback
	if hw, ok := tags["highway"]; ok {
		if w, ok := defaultWidths[hw]; ok {
			return w + parkingAddon(tags)
		}
	}

	// A class with no default of its own is taken as a residential street.
	return 5.5 + parkingAddon(tags)
}

// InferWidthBasis names the tag InferWidth reads its width from: "width",
// "lanes", or "highway" for its class's default (or the residential one).
func InferWidthBasis(tags map[string]string) string {
	if _, ok := parseOSMWidth(tags["width"]); ok {
		return "width"
	}
	if v, err := strconv.ParseFloat(tags["lanes"], 64); err == nil && v > 0 {
		return "lanes"
	}
	return "highway"
}

// Default sidewalk widths by highway classification (meters)
var defaultSidewalkWidths = map[string]float64{
	"footway":    1.5,
	"pedestrian": 3.0,
	"corridor":   2.0,
}

// InferSidewalkWidth returns the estimated sidewalk width in meters based on OSM tags.
// Priority: explicit width tag > highway classification fallback.
func InferSidewalkWidth(tags map[string]string) float64 {
	if w, ok := tags["width"]; ok {
		if v, ok := parseOSMWidth(w); ok {
			return v
		}
	}
	if hw, ok := tags["highway"]; ok {
		if w, ok := defaultSidewalkWidths[hw]; ok {
			return w
		}
	}
	return 1.5 // fallback: standard sidewalk width
}

// parkingLaneWidth is the width of one on-street parallel parking lane:
// 2.4 m, the 8 ft minimum stall width of AASHTO Green Book Table 4-20.
const parkingLaneWidth = 2.4

// parkingAddon returns the width on-street parallel parking adds to a
// carriageway: one parkingLaneWidth for each side that has a parking lane.
func parkingAddon(tags map[string]string) float64 {
	addon := 0.0
	for _, side := range []string{"left", "right"} {
		if hasParkingLane(tags, side) {
			addon += parkingLaneWidth
		}
	}
	return addon
}

// hasParkingLane reports whether tags put a parking lane on the carriageway
// at side ("left" or "right"). OSM has two schemes for street parking and
// mappers use both:
//
//   - parking:<side>=lane says where the cars stand, with the angle in
//     parking:<side>:orientation;
//   - the older parking:lane:<side>=parallel|diagonal|perpendicular says the
//     angle, with where in parking:lane:<side>:<angle>.
//
// Either may be given for one side or for "both", so one street has four
// spellings, and all four count the same. A side-specific key outranks
// "both", and the current scheme outranks the older one when a way carries
// both. Parking beside the carriageway (street_side, on_kerb, separate,
// shoulder) does not widen it. Angled parking on the carriageway counts as
// one parking lane, which understates it: it is wider than a parallel lane.
func hasParkingLane(tags map[string]string, side string) bool {
	sided := func(prefix, suffix string) string {
		if v := tags[prefix+side+suffix]; v != "" {
			return v
		}
		return tags[prefix+"both"+suffix]
	}
	if position := sided("parking:", ""); position != "" {
		return position == "lane" || position == "parallel"
	}
	angle := sided("parking:lane:", "")
	switch angle {
	case "parallel", "diagonal", "perpendicular":
	default:
		return false
	}
	position := sided("parking:lane:", ":"+angle)
	return position == "" || position == "on_street" || position == "painted_area_only"
}
