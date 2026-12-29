package resource

import (
	"fmt"
	"math"
	"testing"

	"github.com/peterstace/simplefeatures/geom"
)

func TestEstimateParkingSpaces(t *testing.T) {
	// Areas are written in spaces' worth of ParkingSpaceAreaM2, so the cases
	// pin the rules (capacity precedence, flooring, the level multiplier),
	// not the constant's value.
	const s = ParkingSpaceAreaM2
	cases := []struct {
		name   string
		tags   map[string]string
		area   float64
		want   float64
		source SpaceSource
	}{
		{"capacity wins over area", map[string]string{"capacity": "40"}, 100 * s, 40, SpaceSourceCapacity},
		{"capacity with whitespace", map[string]string{"capacity": " 12 "}, 0, 12, SpaceSourceCapacity},
		{"area fallback floors", map[string]string{}, 3.9 * s, 3, SpaceSourceArea},
		{"garbage capacity falls back", map[string]string{"capacity": "yes"}, 10 * s, 10, SpaceSourceArea},
		{"range capacity falls back", map[string]string{"capacity": "50;60"}, 10 * s, 10, SpaceSourceArea},
		{"approximate capacity falls back", map[string]string{"capacity": "~50"}, 10 * s, 10, SpaceSourceArea},
		{"zero capacity falls back", map[string]string{"capacity": "0"}, 10 * s, 10, SpaceSourceArea},
		{"multi-storey × parking:levels", map[string]string{"parking": "multi-storey", "parking:levels": "3"}, 100 * s, 300, SpaceSourceArea},
		{"underground × levels fallback key", map[string]string{"parking": "underground", "levels": "2"}, 100 * s, 200, SpaceSourceArea},
		{"rooftop is one deck whatever stands under it", map[string]string{"parking": "rooftop", "building:levels": "4"}, 10 * s, 10, SpaceSourceArea},
		{"rooftop ignores parking:levels too", map[string]string{"parking": "rooftop", "parking:levels": "3"}, 10 * s, 10, SpaceSourceArea},
		{"underground ignores the stories of the building above", map[string]string{"parking": "underground", "building:levels": "30"}, 100 * s, 100, SpaceSourceArea},
		{"multi-storey × building:levels", map[string]string{"parking": "multi-storey", "building:levels": "5"}, 100 * s, 500, SpaceSourceArea},
		{"levels 1 is no multiplier", map[string]string{"parking": "multi-storey", "parking:levels": "1"}, 100 * s, 100, SpaceSourceArea},
		{"levels garbage is no multiplier", map[string]string{"parking": "multi-storey", "parking:levels": "abc"}, 100 * s, 100, SpaceSourceArea},
		{"surface lot ignores levels", map[string]string{"parking": "surface", "levels": "3"}, 100 * s, 100, SpaceSourceArea},
		{"capacity still wins for a garage", map[string]string{"parking": "multi-storey", "parking:levels": "3", "capacity": "250"}, 100 * s, 250, SpaceSourceCapacity},
		{"a mapped lot holds at least two", map[string]string{}, 0.7 * s, 2, SpaceSourceArea},
		{"one space and a half is two", map[string]string{}, 1.5 * s, 2, SpaceSourceArea},
		{"the minimum is taken after the levels", map[string]string{"parking": "multi-storey", "parking:levels": "3"}, 1.5 * s, 3, SpaceSourceArea},
		{"a tiny garage", map[string]string{"parking": "multi-storey", "parking:levels": "3"}, 0.7 * s, 2, SpaceSourceArea},
		{"capacity of one wins over the minimum", map[string]string{"capacity": "1"}, 1.5 * s, 1, SpaceSourceCapacity},
		{"negative area", map[string]string{}, -s, 0, SpaceSourceNone},
		{"area not a number", map[string]string{}, math.NaN(), 0, SpaceSourceNone},
		{"infinite area", map[string]string{}, math.Inf(1), 0, SpaceSourceNone},
		{"zero area", map[string]string{}, 0, 0, SpaceSourceNone},
		{"nil tags", nil, 2 * s, 2, SpaceSourceArea},
	}
	for _, tc := range cases {
		got, src := EstimateParkingSpaces(tc.tags, tc.area)
		if got != tc.want || src != tc.source {
			t.Errorf("%s: EstimateParkingSpaces(%v, %v) = (%v, %q), want (%v, %q)", tc.name, tc.tags, tc.area, got, src, tc.want, tc.source)
		}
	}
}

// strip is a parking feature whose footprint holds `spaces` spaces by the
// area rule, laid along the x axis from space `from`: two strips overlap by
// as many spaces as their ranges share.
func strip(t *testing.T, from, spaces float64, tags map[string]string) BufferedFeature {
	t.Helper()
	const depth = ParkingSpaceAreaM2 // meters, so one meter of length is one space
	g, err := geom.UnmarshalWKT(fmt.Sprintf("POLYGON((%f 0,%f 0,%f %f,%f %f,%f 0))",
		from, from+spaces, from+spaces, depth, from, depth, from))
	if err != nil {
		t.Fatal(err)
	}
	return BufferedFeature{Feature: Feature{Tags: tags}, Geom: g}
}

// TestParkingLots_StructureInsideALot: a garage or rooftop deck
// mapped inside a surface lot estimates its own spaces, so the lot's estimate
// covers only the ground around it. Structures elsewhere change nothing.
func TestParkingLots_StructureInsideALot(t *testing.T) {
	lot := map[string]string{"amenity": "parking"}
	garage := map[string]string{"amenity": "parking", "parking": "multi-storey", "parking:levels": "4"}
	tests := []struct {
		name     string
		features []BufferedFeature
		want     []float64
	}{
		{
			"lot alone",
			[]BufferedFeature{strip(t, 0, 100, lot)},
			[]float64{100},
		},
		{
			"garage inside the lot is counted once, by the garage",
			[]BufferedFeature{strip(t, 0, 100, lot), strip(t, 10, 20, garage)},
			[]float64{80, 20 * 4},
		},
		{
			"garage half inside the lot takes only the half",
			[]BufferedFeature{strip(t, 0, 100, lot), strip(t, 90, 20, garage)},
			[]float64{90, 20 * 4},
		},
		{
			"rooftop deck inside the lot",
			[]BufferedFeature{strip(t, 0, 100, lot), strip(t, 10, 20, map[string]string{"parking": "rooftop"})},
			[]float64{80, 20},
		},
		{
			"underground garage takes nothing from the lot above it",
			[]BufferedFeature{strip(t, 0, 100, lot), strip(t, 0, 100, map[string]string{"parking": "underground", "levels": "2"})},
			[]float64{100, 200},
		},
		{
			"garage and rooftop deck on one outline cover the ground once",
			[]BufferedFeature{strip(t, 0, 100, lot), strip(t, 10, 40, garage), strip(t, 10, 40, map[string]string{"parking": "rooftop"})},
			[]float64{60, 40 * 4, 40},
		},
		{
			"garage beside the lot",
			[]BufferedFeature{strip(t, 0, 100, lot), strip(t, 500, 20, garage)},
			[]float64{100, 20 * 4},
		},
		{
			"two overlapping surface lots are each counted whole",
			[]BufferedFeature{strip(t, 0, 100, lot), strip(t, 50, 100, lot)},
			[]float64{100, 100},
		},
		{
			"a sliver of lot left around a garage is not given the minimum",
			[]BufferedFeature{strip(t, 0, 20.5, lot), strip(t, 0, 20, garage)},
			[]float64{0, 20 * 4},
		},
		{
			"a small lot whose outline overlaps a garage's by a hair is",
			[]BufferedFeature{strip(t, 18.501, 1.5, lot), strip(t, 20, 20, garage)},
			[]float64{2, 20 * 4},
		},
		{
			"a small lot beside a garage is",
			[]BufferedFeature{strip(t, 0, 1.5, lot), strip(t, 500, 20, garage)},
			[]float64{2, 20 * 4},
		},
		{
			"a mapper's capacity is not reduced",
			[]BufferedFeature{
				strip(t, 0, 100, map[string]string{"amenity": "parking", "capacity": "70"}),
				strip(t, 10, 20, garage),
			},
			[]float64{70, 20 * 4},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ParkingLots(tt.features)
			for i := range tt.want {
				if got[i].Spaces != tt.want[i] {
					t.Errorf("feature %d: %v spaces, want %v (all: %+v)", i, got[i].Spaces, tt.want[i], got)
				}
			}
		})
	}
}

// TestParkingLots_KindGroundAndSource: beside its spaces a feature carries
// its kind, how the spaces were reached, and the ground it paves: its
// footprint less a structure standing in it, and none for an underground
// garage or an unpaved lot, which still hold their spaces.
func TestParkingLots_KindGroundAndSource(t *testing.T) {
	got := ParkingLots([]BufferedFeature{
		strip(t, 0, 100, map[string]string{"amenity": "parking", "capacity": "70"}),
		strip(t, 10, 20, map[string]string{"parking": "multi-storey", "parking:levels": "4"}),
		strip(t, 0, 100, map[string]string{"parking": "underground", "levels": "2"}),
		strip(t, 500, 10, map[string]string{"parking": "surface"}),
		strip(t, 1000, 10, map[string]string{"amenity": "parking", "parking": "surface", "surface": "gravel"}),
	})
	want := []ParkingLot{
		{Kind: ParkingUnspecified, Spaces: 70, Source: SpaceSourceCapacity, Ground: 80 * ParkingSpaceAreaM2},
		{Kind: ParkingMultiStory, Spaces: 80, Source: SpaceSourceArea, Ground: 20 * ParkingSpaceAreaM2},
		{Kind: ParkingUnderground, Spaces: 200, Source: SpaceSourceArea, Ground: 0},
		{Kind: ParkingSurface, Spaces: 10, Source: SpaceSourceArea, Ground: 10 * ParkingSpaceAreaM2},
		{Kind: ParkingSurface, Spaces: 10, Source: SpaceSourceArea, Ground: 0},
	}
	for i := range want {
		if got[i].Kind != want[i].Kind || got[i].Spaces != want[i].Spaces || got[i].Source != want[i].Source ||
			math.Abs(got[i].Ground-want[i].Ground) > 1e-6 {
			t.Errorf("feature %d: %+v, want %+v", i, got[i], want[i])
		}
	}
}

// TestParkingKind names every parking value's kind, and holds the kinds to
// the rules the space estimate and the coverage pass already apply: a garage
// is multi-story or underground, and only underground is off the surface.
func TestParkingKind(t *testing.T) {
	kinds := map[string]string{
		"": ParkingUnspecified, "surface": ParkingSurface,
		"street_side": ParkingStreetSide, "lane": ParkingStreetSide, "on_kerb": ParkingStreetSide,
		"half_on_kerb": ParkingStreetSide, "shoulder": ParkingStreetSide,
		"multi-storey": ParkingMultiStory, "rooftop": ParkingRooftop, "underground": ParkingUnderground,
		"carports": ParkingOther, "yes": ParkingOther,
	}
	for value, want := range kinds {
		tags := map[string]string{"amenity": "parking"}
		if value != "" {
			tags["parking"] = value
		}
		got := ParkingKind(tags)
		if got != want {
			t.Errorf("parking=%q is %q, want %q", value, got, want)
		}
		if garage := got == ParkingMultiStory || got == ParkingUnderground; garage != isGarage(value) {
			t.Errorf("parking=%q: kind %q, but isGarage is %v", value, got, isGarage(value))
		}
		if onGround := got == ParkingMultiStory || got == ParkingRooftop; onGround != standsOnGround(value) {
			t.Errorf("parking=%q: kind %q, but standsOnGround is %v", value, got, standsOnGround(value))
		}
		surface := len(AtSurface([]BufferedFeature{{Feature: Feature{Tags: tags}}})) == 1
		if surface == (got == ParkingUnderground) {
			t.Errorf("parking=%q: kind %q, but AtSurface keeps it: %v", value, got, surface)
		}
	}
}

// TestAtSurface_UnpavedIsNotPavement: a road or parking lot whose surface tag
// says it is unpaved is not pavement at ground level, judged on the first of
// a list of values; a paved, semi-paved, unknown or missing surface is. A
// sidewalk is not judged on its surface.
func TestAtSurface_UnpavedIsNotPavement(t *testing.T) {
	tests := []struct {
		name string
		tags map[string]string
		want bool
	}{
		{"no surface", map[string]string{"amenity": "parking"}, true},
		{"asphalt", map[string]string{"amenity": "parking", "surface": "asphalt"}, true},
		{"paved", map[string]string{"amenity": "parking", "surface": "paved"}, true},
		{"concrete", map[string]string{"amenity": "parking", "surface": "concrete"}, true},
		{"grass paver", map[string]string{"amenity": "parking", "surface": "grass_paver"}, true},
		{"unknown value", map[string]string{"amenity": "parking", "surface": "concreteq42303557"}, true},
		{"paved first in a list", map[string]string{"amenity": "parking", "surface": "asphalt;ground"}, true},
		{"gravel", map[string]string{"amenity": "parking", "surface": "gravel"}, false},
		{"unpaved", map[string]string{"amenity": "parking", "surface": "unpaved"}, false},
		{"dirt", map[string]string{"amenity": "parking", "surface": "dirt"}, false},
		{"grass", map[string]string{"amenity": "parking", "surface": "grass"}, false},
		{"ground", map[string]string{"amenity": "parking", "surface": "ground"}, false},
		{"compacted", map[string]string{"amenity": "parking", "surface": "compacted"}, false},
		{"fine gravel", map[string]string{"amenity": "parking", "surface": "fine_gravel"}, false},
		{"case and space", map[string]string{"amenity": "parking", "surface": " Gravel "}, false},
		{"unpaved first in a list", map[string]string{"amenity": "parking", "surface": "grass_paver;gravel"}, true},
		{"gravel first in a list", map[string]string{"amenity": "parking", "surface": "gravel;asphalt"}, false},
		{"unpaved surface lot", map[string]string{"amenity": "parking", "parking": "surface", "surface": "dirt"}, false},
		{"unpaved road", map[string]string{"highway": "residential", "surface": "gravel"}, false},
		{"road paved first in a list", map[string]string{"highway": "residential", "surface": "asphalt;gravel"}, true},
		{"road with no surface", map[string]string{"highway": "residential"}, true},
		{"unpaved sidewalk", map[string]string{"highway": "footway", "footway": "sidewalk", "surface": "dirt"}, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := len(AtSurface([]BufferedFeature{{Feature: Feature{Tags: tc.tags}}})) == 1
			if got != tc.want {
				t.Errorf("AtSurface keeps %v: %v, want %v", tc.tags, got, tc.want)
			}
		})
	}
}

// TestAtSurface: of the kinds of parking, only an underground garage is not
// pavement at ground level.
func TestAtSurface(t *testing.T) {
	var features []BufferedFeature
	for _, kind := range []string{"", "surface", "underground", "multi-storey", "rooftop"} {
		features = append(features, BufferedFeature{Feature: Feature{ID: kind, Tags: map[string]string{"parking": kind}}})
	}
	features = append(features, BufferedFeature{Feature: Feature{ID: "road"}})
	var got []string
	for _, b := range AtSurface(features) {
		got = append(got, b.Feature.ID)
	}
	want := []string{"", "surface", "multi-storey", "rooftop", "road"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("AtSurface kept %q, want %q", got, want)
	}
}
