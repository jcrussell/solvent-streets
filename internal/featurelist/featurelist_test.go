package featurelist

import (
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"testing"

	"github.com/jcrussell/solvent-streets/internal/geo"
	"github.com/jcrussell/solvent-streets/internal/resource"
)

// A boundary near Berkeley, and lines across it about 100 m long.
const boundary = `{"type":"Polygon","coordinates":[[[-122.30,37.86],[-122.25,37.86],[-122.25,37.89],[-122.30,37.89],[-122.30,37.86]]]}`

func line(lat float64) string {
	return `{"type":"LineString","coordinates":[[-122.280,` + ftoa(lat) + `],[-122.27886,` + ftoa(lat) + `]]}`
}

func ftoa(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }

func prepared(t *testing.T) *geo.Boundary {
	t.Helper()
	b, err := geo.PrepareBoundary(boundary)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestRows(t *testing.T) {
	b := prepared(t)
	roads := []resource.Feature{
		{ID: "city", SourceAPI: resource.SourceOverpass, GeometryJSON: line(37.870),
			Tags: map[string]string{"highway": "residential", "oneway": "yes"}},
		{ID: "interstate", SourceAPI: resource.SourceOverpass, GeometryJSON: line(37.872),
			Tags: map[string]string{"highway": "motorway", "ref": "I 80"}},
		{ID: "agency", SourceAPI: resource.SourceArcGIS, GeometryJSON: line(37.874),
			Tags: map[string]string{"highway": "residential", "width": "36"}},
		{ID: "read", SourceAPI: resource.SourceOverpass, GeometryJSON: line(37.876),
			Tags: map[string]string{"highway": "residential"}, WidthM: 10, WidthFrom: resource.WidthFromRead},
		{ID: "broken", SourceAPI: resource.SourceOverpass, GeometryJSON: `{`,
			Tags: map[string]string{"highway": "residential", "lanes": "2"}},
	}
	rows := Rows(t.Context(), "berkeley-ca", resource.TypeRoads, roads, b)
	if len(rows) != len(roads) {
		t.Fatalf("%d rows, want %d", len(rows), len(roads))
	}
	byID := map[string]Row{}
	for _, r := range rows {
		byID[r.ID] = r
	}

	city := byID["city"]
	if city.City != "berkeley-ca" || city.Jurisdiction != "city" || city.Rule != "default" || !city.Oneway || city.Class != "residential" {
		t.Errorf("city road: %+v", city)
	}
	if city.WidthSource != "tags:highway" || city.WidthM != geo.InferWidth(city.Tags) {
		t.Errorf("city road: width %v from %q, want %v from tags:highway", city.WidthM, city.WidthSource, geo.InferWidth(city.Tags))
	}
	if math.Abs(city.LengthM-100) > 2 || math.Abs(city.Area-city.LengthM*city.WidthM) > 1e-9 {
		t.Errorf("city road: length %v, area %v; want about 100 m, area = length x width", city.LengthM, city.Area)
	}
	if r := byID["interstate"]; r.Jurisdiction == "city" || r.Tags["ref"] != "I 80" || r.Rule == "default" {
		t.Errorf("interstate: %+v, want a non-city jurisdiction from a ref rule", r)
	}
	// compute does not read an agency's width tag, so neither does list.
	if r := byID["agency"]; r.WidthSource != "tags:highway" || r.WidthM != byID["city"].WidthM {
		t.Errorf("agency road: width %v from %q, want the class width from tags:highway", r.WidthM, r.WidthSource)
	}
	if r := byID["read"]; r.WidthSource != "read" || r.WidthM != 10 {
		t.Errorf("read road: width %v from %q, want 10 from read", r.WidthM, r.WidthSource)
	}
	if r := byID["broken"]; r.LengthM != 0 || r.Area != 0 || r.WidthSource != "tags:lanes" {
		t.Errorf("broken geometry: %+v, want listed with no size", r)
	}
}

func TestRowsSidewalksAndLots(t *testing.T) {
	b := prepared(t)
	sw := Rows(t.Context(), "c", resource.TypeSidewalks, []resource.Feature{{ID: "s", GeometryJSON: line(37.87),
		Tags: map[string]string{"highway": "footway", "footway": "sidewalk"}}}, b)
	if sw[0].WidthM != geo.InferSidewalkWidth(sw[0].Tags) || sw[0].WidthSource != "tags" || sw[0].Area <= 0 {
		t.Errorf("sidewalk: %+v", sw[0])
	}
	lot := Rows(t.Context(), "c", resource.TypeParking, []resource.Feature{{ID: "l",
		GeometryJSON: `{"type":"Polygon","coordinates":[[[-122.28,37.87],[-122.279,37.87],[-122.279,37.871],[-122.28,37.871],[-122.28,37.87]]]}`,
		Tags:         map[string]string{"amenity": "parking", "parking": "surface"}}}, b)
	if r := lot[0]; r.Kind != "surface" || r.Class != "" || r.WidthM != 0 || r.WidthSource != "" || r.LengthM != 0 || r.Area < 8000 || r.Area > 10000 {
		t.Errorf("lot: %+v, want kind surface, no class, and the polygon's area (about 9,800 m²)", r)
	}
}

// Features are stored by the boundary's bounding box; each is counted as
// compute's summaries count it. A line counts the length of it inside the
// city and is not listed with none; a lot is listed whole when its center
// is inside, and not at all when it is not.
func TestRowsInsideBoundary(t *testing.T) {
	b := prepared(t)
	roads := Rows(t.Context(), "c", resource.TypeRoads, []resource.Feature{
		{ID: "inside", GeometryJSON: line(37.87), Tags: map[string]string{"highway": "residential"}},
		{ID: "outside", GeometryJSON: `{"type":"LineString","coordinates":[[-122.40,37.87],[-122.39,37.87]]}`,
			Tags: map[string]string{"highway": "residential"}},
		{ID: "crossing", GeometryJSON: `{"type":"LineString","coordinates":[[-122.301,37.87],[-122.299,37.87]]}`,
			Tags: map[string]string{"highway": "residential"}},
		{ID: "broken", GeometryJSON: `{`, Tags: map[string]string{"highway": "residential"}},
	}, b)
	got := map[string]Row{}
	for _, r := range roads {
		got[r.ID] = r
	}
	if _, ok := got["outside"]; ok || len(roads) != 3 {
		t.Fatalf("roads %v, want inside, crossing and broken", slices.Collect(maps.Keys(got)))
	}
	// Half of the crossing road, about 88 m of its 176, is inside.
	if r := got["crossing"]; math.Abs(r.LengthM-88) > 2 || math.Abs(r.Area-r.LengthM*r.WidthM) > 1e-9 {
		t.Errorf("crossing road: length %v, area %v; want about 88 m inside, area = length x width", r.LengthM, r.Area)
	}

	lot := func(west float64) string {
		w, e := ftoa(west), ftoa(west+0.002)
		return `{"type":"Polygon","coordinates":[[[` + w + `,37.87],[` + e + `,37.87],[` + e + `,37.871],[` + w + `,37.871],[` + w + `,37.87]]]}`
	}
	tags := map[string]string{"amenity": "parking", "parking": "surface"}
	lots := Rows(t.Context(), "c", resource.TypeParking, []resource.Feature{
		{ID: "center-in", GeometryJSON: lot(-122.3005), Tags: tags},
		{ID: "center-out", GeometryJSON: lot(-122.3015), Tags: tags},
	}, b)
	if len(lots) != 1 || lots[0].ID != "center-in" || lots[0].Area < 15000 {
		t.Errorf("lots %+v, want center-in alone, whole (about 19,500 m²)", lots)
	}

	// RowOf still classifies and sizes a feature that is outside, for show.
	r, inside := RowOf("c", resource.TypeRoads, resource.Feature{ID: "outside",
		GeometryJSON: `{"type":"LineString","coordinates":[[-122.40,37.87],[-122.39,37.87]]}`,
		Tags:         map[string]string{"highway": "residential"}}, b)
	if inside || r.ID != "outside" || r.Jurisdiction != "city" || r.WidthM <= 0 {
		t.Errorf("RowOf outside: %+v inside %v, want a classified row, not inside", r, inside)
	}
}

// A feature compute adds no paved area for (resource.AtSurface) is listed,
// with area 0: an underground garage of any resource, or an unpaved lot or road.
func TestRowsNotPavedAtGround(t *testing.T) {
	b := prepared(t)
	poly := `{"type":"Polygon","coordinates":[[[-122.28,37.87],[-122.279,37.87],[-122.279,37.871],[-122.28,37.871],[-122.28,37.87]]]}`
	lots := Rows(t.Context(), "c", resource.TypeParking, []resource.Feature{
		{ID: "paved", GeometryJSON: poly, Tags: map[string]string{"amenity": "parking", "parking": "surface", "surface": "asphalt"}},
		{ID: "gravel", GeometryJSON: poly, Tags: map[string]string{"amenity": "parking", "parking": "surface", "surface": "gravel"}},
		{ID: "underground", GeometryJSON: poly, Tags: map[string]string{"amenity": "parking", "parking": "underground"}},
	}, b)
	for _, r := range lots {
		if want := r.ID == "paved"; (r.Area > 0) != want {
			t.Errorf("lot %s: area %v, want area > 0 %v", r.ID, r.Area, want)
		}
	}
	for name, tags := range map[string]map[string]string{
		"underground": {"highway": "service", "parking": "underground"},
		"gravel":      {"highway": "residential", "surface": "gravel"},
	} {
		road := Rows(t.Context(), "c", resource.TypeRoads, []resource.Feature{{ID: "r", GeometryJSON: line(37.87), Tags: tags}}, b)
		if r := road[0]; r.Area != 0 || r.LengthM <= 0 || r.WidthM <= 0 {
			t.Errorf("%s road: %+v, want its length and width, area 0", name, r)
		}
	}
}

func TestFilter(t *testing.T) {
	r := Row{Jurisdiction: "city", Rule: "default", Source: "overpass", Class: "residential", Tags: map[string]string{"ref": "A", "highway": "living_street"}}
	for _, tt := range []struct {
		f    Filter
		want bool
	}{
		{Filter{}, true},
		{Filter{Jurisdiction: "city", Rule: "default", Source: "overpass", Class: "residential", Tags: []Tag{{"ref", "A"}, {"highway", "living_street"}}}, true},
		{Filter{Jurisdiction: "state"}, false},
		{Filter{Rule: "trunk"}, false},
		{Filter{Source: "arcgis"}, false},
		{Filter{Class: "primary"}, false},
		{Filter{Kind: "surface"}, false},
		{Filter{Tags: []Tag{{"ref", "B"}}}, false},
		{Filter{Tags: []Tag{{"ref", "A"}, {"highway", "residential"}}}, false},
		// key= is a feature without the tag, or with it empty.
		{Filter{Tags: []Tag{{"operator", ""}}}, true},
		{Filter{Tags: []Tag{{"ref", ""}}}, false},
	} {
		if got := tt.f.Match(r); got != tt.want {
			t.Errorf("%+v.Match = %v, want %v", tt.f, got, tt.want)
		}
	}
}

func TestParseTag(t *testing.T) {
	for in, want := range map[string]Tag{"highway=residential": {"highway", "residential"}, "ref=": {"ref", ""}, "a=b=c": {"a", "b=c"}} {
		if got, err := ParseTag(in); err != nil || got != want {
			t.Errorf("ParseTag(%q) = %v, %v; want %v", in, got, err, want)
		}
	}
	for _, in := range []string{"highway", "=residential", ""} {
		if _, err := ParseTag(in); err == nil {
			t.Errorf("ParseTag(%q) took it", in)
		}
	}
}

func TestParseGroupBy(t *testing.T) {
	// A fixed key may be spelled with hyphens; a tag key keeps its own.
	got, err := ParseGroupBy(" class, jurisdiction,,class,width-source,tag:parking:lane,rule_tags,rule-tags")
	if err != nil || !slices.Equal(got, []string{"class", "jurisdiction", "width_source", "tag:parking:lane", "rule_tags"}) {
		t.Errorf("ParseGroupBy = %v, %v", got, err)
	}
	for _, bad := range []string{"tag:", "ref"} {
		if _, err := ParseGroupBy(bad); err == nil {
			t.Errorf("ParseGroupBy(%q) took it", bad)
		}
	}
	if got, err := ParseGroupBy(""); err != nil || got != nil {
		t.Errorf("ParseGroupBy(\"\") = %v, %v; want none", got, err)
	}
	_, err = ParseGroupBy("class,bucket")
	if unknown, ok := errors.AsType[*UnknownKeyError](err); !ok || unknown.Key != "bucket" {
		t.Errorf("ParseGroupBy(bucket) error = %v, want an UnknownKeyError for bucket", err)
	}
}

func TestGroupRows(t *testing.T) {
	rows := []Row{
		{City: "b", Jurisdiction: "city", LengthM: 10, WidthM: 6, Area: 60},
		{City: "a", Jurisdiction: "state", LengthM: 5, WidthM: 10, Area: 50, Oneway: true},
		{City: "a", Jurisdiction: "city", LengthM: 30, WidthM: 10, Area: 300},
		{City: "a", Jurisdiction: "city", LengthM: 10, WidthM: 6, Area: 60, Oneway: true},
	}
	groups := GroupRows(rows, []string{"jurisdiction"})
	if len(groups) != 2 {
		t.Fatalf("%d groups, want 2", len(groups))
	}
	c := groups[0]
	if v, _ := c.Value("jurisdiction"); v != "city" || c.FeatureCount != 3 || c.LengthM != 50 || c.Area != 420 {
		t.Errorf("city group: %+v", c)
	}
	if got, want := c.MeanWidthM(), (10*6+30*10+10*6)/50.0; math.Abs(got-want) > 1e-9 {
		t.Errorf("city mean width %v, want the length-weighted %v", got, want)
	}
	if _, ok := c.Value("city"); ok {
		t.Error("Value(city) reported a key the rows were not grouped on")
	}

	// Keys sort in turn; false before true.
	groups = GroupRows(rows, []string{"city", "oneway"})
	var order []string
	for _, g := range groups {
		order = append(order, fmt.Sprint(g.Values[0])+"/"+fmt.Sprint(g.Values[1]))
	}
	if want := []string{"a/false", "a/true", "b/false"}; !slices.Equal(order, want) {
		t.Errorf("order %v, want %v", order, want)
	}
	if g := groups[1]; g.FeatureCount != 2 {
		t.Errorf("a/true: %d features, want 2", g.FeatureCount)
	}

	// Values that concatenate alike are still apart.
	split := GroupRows([]Row{{City: "ab", Tags: map[string]string{"ref": "c"}}, {City: "a", Tags: map[string]string{"ref": "bc"}}}, []string{"city", "tag:ref"})
	if len(split) != 2 {
		t.Errorf("%d groups for (ab, c) and (a, bc), want 2", len(split))
	}
}

func TestGroupRowsByTags(t *testing.T) {
	rows := []Row{
		{Tags: map[string]string{"highway": "residential", "name": "A St"}},
		{Tags: map[string]string{"highway": "residential", "name": "B St"}},
		{Tags: map[string]string{"highway": "residential", "ref": "CA 13"}},
	}
	groups := GroupRows(rows, []string{"rule_tags"})
	if len(groups) != 2 {
		t.Fatalf("%d groups, want 2: name is not a signature key", len(groups))
	}
	if v, _ := groups[1].Value("rule_tags"); v != `{"highway":"residential"}` || groups[1].FeatureCount != 2 {
		t.Errorf("second group %v with %d features", v, groups[1].FeatureCount)
	}
}

func TestSignature(t *testing.T) {
	tags := map[string]string{"width": "8", "highway": "primary", "name": "Main", "ref": "CA 13"}
	got := Signature(tags)
	if want := `{"highway":"primary","ref":"CA 13","width":"8"}`; got != want {
		t.Errorf("Signature = %s, want %s", got, want)
	}
	for range 10 {
		if again := Signature(tags); again != got {
			t.Fatalf("Signature changed between calls: %s, then %s", got, again)
		}
	}
	if got := Signature(nil); got != "{}" {
		t.Errorf("Signature(nil) = %s, want {}", got)
	}
}

func TestSort(t *testing.T) {
	rows := []Row{{City: "b", ID: "1"}, {City: "a", ID: "2"}, {City: "a", ID: "1"}}
	Sort(rows)
	var got []string
	for _, r := range rows {
		got = append(got, r.City+r.ID)
	}
	if want := []string{"a1", "a2", "b1"}; !slices.Equal(got, want) {
		t.Errorf("Sort = %v, want %v", got, want)
	}
}
