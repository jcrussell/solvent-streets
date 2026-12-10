package streetwidth

import (
	"bytes"
	"cmp"
	"encoding/json"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// streetFeatures name what the reader is told of the street itself, from
// its sample's OSM tags: the same for every column of a crop. A value the
// tags do not give is NaN, and the forest learns where a missing value goes.
// t_class and t_width are the street's class and its width tag; a width tag
// of the 2007 MassGIS import (a right-of-way width) or of Columbus (the
// travel lanes only) is not given.
var streetFeatures = []string{
	"t_lanes", "t_turnlanes", "t_oneway", "t_parking", "t_sidewalk", "t_cycle", "t_maxspeed",
	"t_class", "t_width",
}

// lanesOnlyWidthTags are the cities, by name in lower case, whose OSM width
// tags are of the travel lanes and not curb to curb.
// The names are whole: a city that only has one of them in its name is not
// meant.
var lanesOnlyWidthTags = map[string]bool{"columbus, oh": true}

// StreetFeatureCount is how many values a Profile carries of its street.
const StreetFeatureCount = 9

// classOrder ranks the highway classes by size.
var classOrder = map[string]float64{
	"residential": 0, "unclassified": 0, "living_street": -1, "tertiary": 1, "tertiary_link": 1,
	"secondary": 2, "secondary_link": 2, "primary": 3, "primary_link": 3, "trunk": 4, "trunk_link": 4,
}

var (
	leadingNumber = regexp.MustCompile(`^\s*([0-9]+(?:\.[0-9]+)?)`)
	parkingSide   = regexp.MustCompile(`^parking(?::lane)?:(both|left|right)$`)
)

// StreetValues returns s's street features, in streetFeatures order.
func StreetValues(s Sample) [StreetFeatureCount]float64 {
	nan := math.NaN()
	keys, tags := orderedTags(s.Tags)
	var v [StreetFeatureCount]float64
	for i := range v {
		v[i] = nan
	}
	pick := func(sampleValue, tag string) string { return cmp.Or(sampleValue, tags[tag]) }
	v[0] = firstLanes(pick(s.Lanes, "lanes"))
	turn, haveTurn := 0.0, false
	for _, k := range []string{"turn:lanes", "turn:lanes:forward", "turn:lanes:backward"} {
		if x, ok := tags[k]; ok {
			turn += float64(strings.Count(x, "|") + 1)
			haveTurn = true
		}
	}
	if haveTurn {
		v[1] = turn
	}
	switch pick(s.Oneway, "oneway") {
	case "yes", "1", "-1", "true":
		v[2] = 1
	default:
		v[2] = 0
	}
	v[3] = parkingSides(keys, tags)
	v[4] = sidewalkSides(tags)
	v[5] = cycleLanes(tags, v[2] == 1)
	if ms := tags["maxspeed"]; ms != "" {
		x := leadingNum(ms)
		if strings.Contains(ms, "mph") {
			x *= 1.609
		}
		v[6] = x
	}
	if c, ok := classOrder[pick(s.Class, "highway")]; ok {
		v[7] = c
	}
	// A MassGIS width tag is a right-of-way width (docs/widths.md), so the
	// reader is not told it. This is not compute's test of the same import
	// (resource.massGISImport, which drops the tag before buffering): this
	// one also takes "massgis" anywhere in source:width or a key, and does
	// not read attribution. It is part of the reader's inputs, the rows the
	// built-in forest was fitted on, and stays as the forest was fitted
	// unless the forest is fitted again with it.
	source := strings.ToLower(s.Source + " " + tags["source"] + " " + tags["source:width"])
	massgis := strings.Contains(source, "massgis") ||
		slices.ContainsFunc(keys, func(k string) bool { return strings.HasPrefix(k, "massgis") })
	if !massgis && !lanesOnlyWidthTags[strings.ToLower(s.City)] {
		v[8] = leadingNum(pick(s.WidthTag, "width"))
	}
	return v
}

// orderedTags parses a sample's tag JSON, keeping the keys' order: where two
// tags say the same thing, the later one is the one taken.
func orderedTags(raw string) ([]string, map[string]string) {
	tags := map[string]string{}
	var keys []string
	if raw == "" {
		return keys, tags
	}
	dec := json.NewDecoder(bytes.NewReader([]byte(raw)))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return keys, tags
	}
	for dec.More() {
		kt, err := dec.Token()
		if err != nil {
			break
		}
		k, _ := kt.(string)
		var val any
		if err := dec.Decode(&val); err != nil {
			break
		}
		sv, ok := val.(string)
		if !ok {
			b, _ := json.Marshal(val)
			sv = string(b)
		}
		if _, seen := tags[k]; !seen {
			keys = append(keys, k)
		}
		tags[k] = sv
	}
	return keys, tags
}

func leadingNum(s string) float64 {
	m := leadingNumber.FindStringSubmatch(s)
	if m == nil {
		return math.NaN()
	}
	x, err := strconv.ParseFloat(m[1], 64)
	if err != nil {
		return math.NaN()
	}
	return x
}

func firstLanes(s string) float64 {
	first, _, _ := strings.Cut(s, ";")
	x, err := strconv.ParseFloat(strings.TrimSpace(first), 64)
	if err != nil || s == "" {
		return math.NaN()
	}
	return x
}

var noParking = map[string]bool{"no": true, "no_parking": true, "no_stopping": true, "separate": true, "none": true, "fire_lane": true}

// parkingSides counts the sides tagged with parking: 0 to 2, NaN untagged.
func parkingSides(keys []string, tags map[string]string) float64 {
	sides := map[string]bool{}
	for _, k := range keys {
		if m := parkingSide.FindStringSubmatch(k); m != nil {
			sides[m[1]] = !noParking[tags[k]]
		}
	}
	if len(sides) == 0 {
		return math.NaN()
	}
	if both, ok := sides["both"]; ok {
		return 2 * b2f(both)
	}
	return b2f(sides["left"]) + b2f(sides["right"])
}

// sidewalkSides counts the sides with a sidewalk drawn on the street: -1 for
// one drawn as its own way, NaN untagged.
func sidewalkSides(tags map[string]string) float64 {
	if s, ok := tags["sidewalk"]; ok {
		switch s {
		case "both":
			return 2
		case "left", "right":
			return 1
		case "no", "none":
			return 0
		case "separate":
			return -1
		}
		return math.NaN()
	}
	yes := func(k string) float64 {
		x, ok := tags[k]
		if !ok {
			x = "no"
		}
		return b2f(x != "no" && x != "none" && x != "separate")
	}
	if _, ok := tags["sidewalk:both"]; ok {
		return 2 * yes("sidewalk:both")
	}
	_, l := tags["sidewalk:left"]
	_, r := tags["sidewalk:right"]
	if !l && !r {
		return math.NaN()
	}
	return yes("sidewalk:left") + yes("sidewalk:right")
}

// cycleLanes counts the bike lanes painted on the street, NaN untagged.
func cycleLanes(tags map[string]string, oneway bool) float64 {
	lane := func(k string) float64 {
		x, ok := tags[k]
		if !ok {
			x = "no"
		}
		return b2f(x == "lane" || x == "buffered_lane" || x == "shared_lane" || x == "opposite_lane")
	}
	_, both := tags["cycleway:both"]
	_, plain := tags["cycleway"]
	_, l := tags["cycleway:left"]
	_, r := tags["cycleway:right"]
	switch {
	case !both && !plain && !l && !r:
		return math.NaN()
	case both:
		return 2 * lane("cycleway:both")
	case plain && !l && !r:
		if oneway {
			return lane("cycleway")
		}
		return 2 * lane("cycleway")
	}
	return lane("cycleway:left") + lane("cycleway:right")
}

func b2f(b bool) float64 {
	if b {
		return 1
	}
	return 0
}
