package resource

import (
	"fmt"
	"math"
	"slices"
	"testing"
)

// widthRoad is a 100 m east-west road whose west end is (x, y) meters from
// testProj's origin area, so tests can place roads by distance.
func widthRoad(id, name, class string, x, y float64, tags ...string) Feature {
	lon0, lat0 := testProj.FromProjected(600000+x, 4170000+y)
	lon1, lat1 := testProj.FromProjected(600000+x+100, 4170000+y)
	t := map[string]string{"highway": class}
	if name != "" {
		t["name"] = name
	}
	for i := 0; i+1 < len(tags); i += 2 {
		t[tags[i]] = tags[i+1]
	}
	// As ingest stores an OSM way: one without a name is displayed as its kind.
	display := name
	if display == "" {
		display = class
	}
	return Feature{ID: id, Name: display, Tags: t, SourceAPI: SourceOverpass,
		GeometryJSON: fmt.Sprintf(`{"type":"LineString","coordinates":[[%.8f,%.8f],[%.8f,%.8f]]}`, lon0, lat0, lon1, lat1)}
}

func widthsOf(features []Feature) map[string]float64 {
	out := map[string]float64{}
	for _, f := range features {
		out[f.ID] = f.WidthM
	}
	return out
}

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

// readings are widths measured on roads that each stand for themselves, as
// in a city measured street by street.
func readings(widths map[string]float64) map[string]WidthReading {
	out := make(map[string]WidthReading, len(widths))
	for id, w := range widths {
		out[id] = WidthReading{WidthM: w}
	}
	return out
}

// shrunk is the class width n effective readings of mean m give a two-way
// residential road, whose cross-city mean is 9.19.
func shrunk(n, m float64) float64 { return (n*m + fillPriorK*9.19) / (n + fillPriorK) }

// TestResolveWidths_NoReadings: in a city with nothing measured a road of a
// class the cross-city table holds takes that mean, whatever its tags say,
// and any other road is left to its tags. The input is not written to.
func TestResolveWidths_NoReadings(t *testing.T) {
	features := []Feature{
		widthRoad("a", "Elm", "residential", 0, 0, "width", "20"),
		widthRoad("b", "Oak", "primary", 500, 0, "oneway", "yes"),
		widthRoad("c", "", "service", 1000, 0),
	}
	for name, read := range map[string]map[string]WidthReading{"nil": nil, "empty": {}} {
		got, basis := ResolveWidths(features, read, testProj)
		if w := widthsOf(got); w["a"] != 9.19 || w["b"] != 10.69 || w["c"] != 0 {
			t.Errorf("%s readings: widths %v, want the cross-city means 9.19 and 10.69 and none for the service road", name, w)
		}
		if got[0].WidthFrom != WidthFromPrior || got[2].WidthFrom != WidthFromTags {
			t.Errorf("%s readings: sources %q and %q, want prior and tags", name, got[0].WidthFrom, got[2].WidthFrom)
		}
		if want := (WidthBasis{Prior: 2, Inferred: 1}); basis != want {
			t.Errorf("%s readings: basis %+v, want %+v with nothing measured", name, basis, want)
		}
		if features[0].WidthM != 0 || features[0].WidthFrom != WidthFromTags {
			t.Errorf("%s readings: the input was written to: %+v", name, features[0])
		}
	}
}

// TestResolveWidths_Order walks the order of precedence on one small city.
func TestResolveWidths_Order(t *testing.T) {
	features := []Feature{
		// Read roads: three residential streets close together, two of them Elm.
		widthRoad("r1", "Elm", "residential", 0, 0),
		widthRoad("r2", "Elm", "residential", 0, 100),
		widthRoad("r3", "Oak", "residential", 0, 200),
		// Its own reading wins over its namesakes.
		widthRoad("own", "Elm", "residential", 0, 50),
		// Same name, class and direction: the mean of r1 and r2 and own.
		widthRoad("name", "Elm", "residential", 5000, 5000),
		// No namesake, three read residential roads within 400 m: their mean.
		widthRoad("near", "Ash", "residential", 100, 100),
		// A namesake of another class or direction is no namesake, and nothing
		// of its own class and direction is read at all: the cross-city mean.
		widthRoad("otherclass", "Elm", "tertiary", 0, 20),
		widthRoad("oneway", "Elm", "residential", 0, 30, "oneway", "yes"),
		// No namesake and nothing read within 400 m: the four read
		// residential roads' mean, shrunk toward the cross-city one, whatever
		// its own width tag says.
		widthRoad("far", "Fir", "residential", 9000, 9000, "width", "30"),
		// A class the cross-city table does not hold: left to its tags.
		widthRoad("noprior", "Elm", "unclassified", 0, 40),
	}
	read := readings(map[string]float64{"r1": 8, "r2": 10, "r3": 12, "own": 20, "gone": 99})
	got, basis := ResolveWidths(features, read, testProj)
	if &got[0] == &features[0] {
		t.Fatal("the input slice was returned; want a copy")
	}
	if features[0].WidthM != 0 {
		t.Error("the input features were modified")
	}
	w := widthsOf(got)
	want := map[string]float64{
		"r1": 8, "r2": 10, "r3": 12, "own": 20,
		"name":       (8.0 + 10 + 20) / 3,
		"near":       (8.0 + 10 + 12 + 20) / 4,
		"otherclass": 11.34, "oneway": 7.62,
		"far":     shrunk(4, 12.5),
		"noprior": 0,
	}
	for id, v := range want {
		// The 100 m roads are a few parts in a million off 100 m once
		// projected, which a class mean weighted by length shows.
		if math.Abs(w[id]-v) > 1e-3 {
			t.Errorf("%s: width %v, want %v", id, w[id], v)
		}
	}
	if want := (WidthBasis{Read: 4, Name: 1, Near: 1, Class: 1, Prior: 2, Inferred: 1, Unmatched: 1}); basis != want {
		t.Errorf("basis = %+v, want %+v", basis, want)
	}
}

// TestResolveWidths_Near: the nearest read roads fill a road only when
// fillNearMin of them are within fillNearM, and only the fillNearest nearest
// count.
func TestResolveWidths_Near(t *testing.T) {
	target := widthRoad("t", "", "residential", 0, 0)
	two := []Feature{target, widthRoad("a", "", "residential", 0, 100), widthRoad("b", "", "residential", 0, 200),
		widthRoad("c", "", "residential", 0, 450)} // c is beyond 400 m
	got, basis := ResolveWidths(two, readings(map[string]float64{"a": 8, "b": 10, "c": 30}), testProj)
	if want := shrunk(3, 16); math.Abs(got[0].WidthM-want) > 1e-3 || basis.Near != 0 || basis.Class != 1 {
		t.Errorf("two read roads within 400 m: width %v, basis %+v; want the class mean %v, not the neighbors'", got[0].WidthM, basis, want)
	}

	var many []Feature
	read := map[string]WidthReading{}
	many = append(many, target)
	for i := range 7 { // 50, 100, ... 350 m away, widths 1..7
		id := fmt.Sprintf("n%d", i+1)
		many = append(many, widthRoad(id, "", "residential", 0, float64(50*(i+1))))
		read[id] = WidthReading{WidthM: float64(i + 1)}
	}
	got, basis = ResolveWidths(many, read, testProj)
	if want := (1.0 + 2 + 3 + 4 + 5) / 5; !near(got[0].WidthM, want) || basis.Near != 1 {
		t.Errorf("seven read roads nearby: width %v, basis %+v; want the nearest five's mean %v", got[0].WidthM, basis, want)
	}
}

// classCity is a target road with no namesake and no neighbor, a one-way
// road likewise, and n read residential roads 1 km apart (so no three are
// within 400 m of anything), each 100 m long and 10 m wide.
func classCity(n int) ([]Feature, map[string]WidthReading) {
	features := []Feature{widthRoad("t", "", "residential", 50000, 50000), widthRoad("tow", "", "residential", 50000, 51000, "oneway", "yes")}
	read := map[string]WidthReading{}
	for i := range n {
		id := fmt.Sprintf("c%02d", i)
		features = append(features, widthRoad(id, "", "residential", float64(1000*i), 0))
		read[id] = WidthReading{WidthM: 10}
	}
	return features, read
}

// lengthen makes f a 300 m road.
func lengthen(f *Feature) {
	lon0, lat0 := testProj.FromProjected(600000, 4170000)
	lon1, lat1 := testProj.FromProjected(600300, 4170000)
	f.GeometryJSON = fmt.Sprintf(`{"type":"LineString","coordinates":[[%.8f,%.8f],[%.8f,%.8f]]}`, lon0, lat0, lon1, lat1)
}

// TestResolveWidths_ClassMean: a road with no namesake and no neighbors
// takes its class and direction's mean, each reading weighted by what it
// stands for, shrunk toward the cross-city mean by how few they are.
func TestResolveWidths_ClassMean(t *testing.T) {
	// Roads that stand for themselves: the length-weighted mean. Nine 100 m
	// roads at 10 and one 300 m road at 20 are 12.5 over 1200 m, and count
	// for 1200^2 / (9*100^2 + 300^2) = 8 readings.
	features, read := classCity(10)
	lengthen(&features[2])
	read["c00"] = WidthReading{WidthM: 20}
	got, basis := ResolveWidths(features, read, testProj)
	if want := shrunk(8, 12.5); math.Abs(got[0].WidthM-want) > 1e-3 || basis.Class != 1 {
		t.Errorf("roads standing for themselves: width %v, basis %+v; want the length-weighted mean shrunk, %v", got[0].WidthM, basis, want)
	}
	// The one-way road has no read road of its direction: its own prior.
	if got[1].WidthM != 7.62 || basis.Prior != 1 {
		t.Errorf("a one-way road: width %v, basis %+v; want the one-way cross-city mean 7.62", got[1].WidthM, basis)
	}

	// The same roads as a length-proportional sample, each standing for the
	// same 500 m: the plain mean, 11, of ten readings, whatever their length.
	for id, r := range read {
		r.RepresentsM = 500
		read[id] = r
	}
	got, _ = ResolveWidths(features, read, testProj)
	if want := shrunk(10, 11); math.Abs(got[0].WidthM-want) > 1e-9 {
		t.Errorf("a sample with equal weights: width %v, want the plain mean shrunk, %v", got[0].WidthM, want)
	}

	// Weights that differ: 9 roads standing for 100 m at 10, one for 900 m
	// at 20, is 15 over 1800 m, counting for 1800^2 / (9*100^2 + 900^2) = 3.6.
	for id, r := range read {
		r.RepresentsM = 100
		read[id] = r
	}
	read["c00"] = WidthReading{WidthM: 20, RepresentsM: 900}
	got, _ = ResolveWidths(features, read, testProj)
	if want := shrunk(3.6, 15); math.Abs(got[0].WidthM-want) > 1e-9 {
		t.Errorf("unequal weights: width %v, want %v", got[0].WidthM, want)
	}

	// Readings with no represents beside a sample, of streets the sample's
	// imagery also showed: they are no part of the class mean, which stays
	// the sample's 15 over 1800 m.
	for i := range features[2:] {
		if id := features[2+i].ID; read[id].RepresentsM == 0 {
			t.Fatalf("road %s has no represents yet", id)
		}
	}
	incidental := append([]Feature(nil), features...)
	extra := len(incidental)
	incidental = append(incidental, widthRoad("h0", "", "residential", 20000, 0), widthRoad("h1", "", "residential", 21000, 0))
	read["h0"], read["h1"] = WidthReading{WidthM: 40}, WidthReading{WidthM: 40}
	got, _ = ResolveWidths(incidental, read, testProj)
	if want := shrunk(3.6, 15); math.Abs(got[0].WidthM-want) > 1e-9 || got[extra].WidthM != 40 {
		t.Errorf("a sample and incidental roads: width %v and %v, want the sample's %v and the incidental road's own 40", got[0].WidthM, got[extra].WidthM, want)
	}
	delete(read, "h0")
	delete(read, "h1")

	// One reading is enough for a class mean: there is no minimum count.
	features, read = classCity(1)
	got, basis = ResolveWidths(features, read, testProj)
	if want := shrunk(1, 10); math.Abs(got[0].WidthM-want) > 1e-9 || basis.Class != 1 {
		t.Errorf("one read road: width %v, basis %+v; want %v", got[0].WidthM, basis, want)
	}
}

// TestResolveWidths_Prior: where a city has readings, an unread road whose
// class and direction has none takes the cross-city mean of its own class
// and direction; a class the table does not hold has no class width, and a
// reading of a road of it is not used.
func TestResolveWidths_Prior(t *testing.T) {
	features, read := classCity(3)
	features = append(features,
		widthRoad("ter", "", "tertiary", 60000, 0),
		widthRoad("terow", "", "tertiary", 61000, 0, "oneway", "yes"),
		widthRoad("alley", "", "service", 62000, 0),
		widthRoad("svc", "", "service", 63000, 0),
		widthRoad("unc", "", "unclassified", 64000, 0),
	)
	read["alley"] = WidthReading{WidthM: 3}
	got, basis := ResolveWidths(features, read, testProj)
	w := widthsOf(got)
	for id, want := range map[string]float64{"ter": 11.34, "terow": 8.54, "tow": 7.62, "alley": 0, "svc": 0, "unc": 0} {
		if w[id] != want {
			t.Errorf("%s: width %v, want %v", id, w[id], want)
		}
	}
	if want := (WidthBasis{Read: 3, Class: 1, Prior: 3, Inferred: 3, Unmatched: 1}); basis != want {
		t.Errorf("basis %+v, want %+v", basis, want)
	}
}

// TestWidthPrior: the cross-city table holds the four classes the reader was
// run on, each in both directions, and a one-way road is the narrower.
func TestWidthPrior(t *testing.T) {
	if len(widthPrior) != 8 {
		t.Errorf("widthPrior holds %d groups, want 8", len(widthPrior))
	}
	for _, class := range []string{"residential", "tertiary", "secondary", "primary"} {
		two, ok2 := widthPrior[widthGroup{class: class}]
		one, ok1 := widthPrior[widthGroup{class: class, oneway: true}]
		if !ok2 || !ok1 || one >= two || one < 5 || two > 20 {
			t.Errorf("%s: two-way %v (%v), one-way %v (%v)", class, two, ok2, one, ok1)
		}
	}
}

// TestResolveWidths_Deterministic: the result does not depend on map order,
// with more neighbors than are used at all but the same distance.
func TestResolveWidths_Deterministic(t *testing.T) {
	features := []Feature{widthRoad("t", "", "residential", 0, 0), widthRoad("lone", "", "residential", 80000, 80000)}
	read := map[string]WidthReading{}
	for i := range 8 { // eight read roads all 100 m away, four north and four south
		id := fmt.Sprintf("n%d", i)
		y := 100.0
		if i%2 == 1 {
			y = -100
		}
		features = append(features, widthRoad(id, "", "residential", 0, y))
		read[id] = WidthReading{WidthM: 5 + float64(i)*1.1, RepresentsM: float64(100 * (i%3 + 1))} // mixed weights, for the class mean of "lone"
	}
	first, _ := ResolveWidths(features, read, testProj)
	for range 20 {
		again, _ := ResolveWidths(features, read, testProj)
		if !slices.EqualFunc(first, again, func(a, b Feature) bool { return a.ID == b.ID && a.WidthM == b.WidthM }) {
			t.Fatalf("two runs differ: %v then %v", widthsOf(first), widthsOf(again))
		}
	}
	if first[0].WidthM < 5 || first[0].WidthM > 13 {
		t.Errorf("width %v, want a mean of five of the readings", first[0].WidthM)
	}
	if first[1].WidthM < 5 || first[1].WidthM > 13 {
		t.Errorf("width %v, want the class mean of the readings", first[1].WidthM)
	}
}

// TestResolveWidths_UnnamedRoadsAreNotNamesakes: an unnamed way's stored
// name is its kind, which every other unnamed way of the class shares; one
// street's reading must not become the width of every unnamed street of its
// class.
func TestResolveWidths_UnnamedRoadsAreNotNamesakes(t *testing.T) {
	features := []Feature{
		widthRoad("read", "", "residential", 0, 0),
		widthRoad("far", "", "residential", 100000, 0),
	}
	got, basis := ResolveWidths(features, readings(map[string]float64{"read": 3}), testProj)
	if got[1].WidthFrom != WidthFromClass {
		t.Errorf("far: source %q, want %q, not its namesake's reading", got[1].WidthFrom, WidthFromClass)
	}
	if want := (WidthBasis{Read: 1, Class: 1}); basis != want {
		t.Errorf("basis %+v, want %+v", basis, want)
	}
}

// TestResolveWidths_ReadingsOfUnmeasuredClassesAreNotUsed: a reading is kept
// by way id, so a road retagged since it was read (a residential street
// become a service road) keeps its reading. A road of a class the reader
// does not measure takes its tags' width whatever is stored for it, and its
// reading neither fills its namesakes and neighbors nor makes its class one
// with a class width; it is counted as unmatched.
func TestResolveWidths_ReadingsOfUnmeasuredClassesAreNotUsed(t *testing.T) {
	for _, class := range []string{"service", "unclassified", "primary_link", "motorway"} {
		t.Run(class, func(t *testing.T) {
			features := []Feature{
				widthRoad("r1", "Elm", class, 0, 0),
				widthRoad("r2", "Elm", class, 0, 100),
				widthRoad("r3", "", class, 0, 200),
				widthRoad("namesake", "Elm", class, 5000, 5000),
				widthRoad("neighbor", "", class, 100, 100),
				widthRoad("far", "", class, 9000, 9000),
			}
			read := readings(map[string]float64{"r1": 5, "r2": 5, "r3": 5})
			got, basis := ResolveWidths(features, read, testProj)
			for _, f := range got {
				if f.WidthM != 0 || f.WidthFrom != WidthFromTags {
					t.Errorf("%s: width %v from %q, want none, from its tags", f.ID, f.WidthM, f.WidthFrom)
				}
			}
			if want := (WidthBasis{Inferred: 6, Unmatched: 3}); basis != want {
				t.Errorf("basis %+v, want %+v", basis, want)
			}
		})
	}
}

// TestMeasuredWidthClass: the classes whose readings ResolveWidths uses are
// the classes widthPrior holds.
func TestMeasuredWidthClass(t *testing.T) {
	for g := range widthPrior {
		if !MeasuredWidthClass(g.class) {
			t.Errorf("MeasuredWidthClass(%q) = false, want true for a class widthPrior holds", g.class)
		}
	}
	for _, class := range []string{"service", "unclassified", "primary_link", "trunk", "motorway", ""} {
		if MeasuredWidthClass(class) {
			t.Errorf("MeasuredWidthClass(%q) = true, want false", class)
		}
	}
}

// TestRoadWidths_UnusableTagWidth: a road whose tags give no usable width is
// no part of the width summary, as it is no part of the buffered area.
func TestRoadWidths_UnusableTagWidth(t *testing.T) {
	if _, _, _, _, _, ok := RoadWidths(widthRoad("a", "Elm", "service", 0, 0), testProj); !ok {
		t.Fatal("a plain service road has no widths")
	}
	for _, tag := range [][2]string{{"width", "nan"}, {"width", "inf"}, {"lanes", "inf"}, {"lanes", "1e308"}} {
		if length, width, tagWidth, _, _, ok := RoadWidths(widthRoad("a", "Elm", "service", 0, 0, tag[0], tag[1]), testProj); ok {
			t.Errorf("%s=%s: length %v, width %v, tag width %v, want the road left out", tag[0], tag[1], length, width, tagWidth)
		}
	}
}

// TestResolveWidths_ReadingsOfNoRoad: a city whose stored readings all name
// roads it no longer has is filled as a city without measurements.
func TestResolveWidths_ReadingsOfNoRoad(t *testing.T) {
	features := []Feature{widthRoad("a", "Elm", "residential", 0, 0), widthRoad("b", "", "tertiary", 500, 0)}
	got, basis := ResolveWidths(features, map[string]WidthReading{"gone": {WidthM: 12}}, testProj)
	if w := widthsOf(got); w["a"] != 9.19 || w["b"] != 11.34 {
		t.Errorf("widths %v, want the cross-city means 9.19 and 11.34", w)
	}
	if want := (WidthBasis{Prior: 2, Unmatched: 1}); basis != want {
		t.Errorf("basis %+v, want %+v: a reading of no road measures nothing and is counted as unmatched", basis, want)
	}
}

// TestResolveWidths_ExtremeWeights: a stored amount of any finite size gives
// a finite class width, the same as the amounts scaled to ordinary sizes.
func TestResolveWidths_ExtremeWeights(t *testing.T) {
	for _, scale := range []float64{1e-200, 1, 1e200} {
		features := []Feature{
			widthRoad("r1", "", "residential", 0, 0), widthRoad("r2", "", "residential", 5000, 0),
			widthRoad("u", "", "residential", 50000, 0),
		}
		read := map[string]WidthReading{"r1": {WidthM: 10, RepresentsM: 500 * scale}, "r2": {WidthM: 12, RepresentsM: 500 * scale}}
		got, _ := ResolveWidths(features, read, testProj)
		if want := (2*11 + fillPriorK*9.19) / (2 + fillPriorK); math.Abs(got[2].WidthM-want) > 1e-9 {
			t.Errorf("weights scaled by %g: class width %v, want %v", scale, got[2].WidthM, want)
		}
	}
}

func TestWidthSourceLocalAndString(t *testing.T) {
	for _, tt := range []struct {
		src   WidthSource
		local bool
		label string
	}{
		{WidthFromRead, true, "read"},
		{WidthFromName, true, "name"},
		{WidthFromNear, true, "near"},
		{WidthFromClass, false, "class"},
		{WidthFromPrior, false, "prior"},
		{WidthFromTags, false, "tags"},
	} {
		if got := tt.src.Local(); got != tt.local {
			t.Errorf("%s.Local() = %v, want %v", tt.label, got, tt.local)
		}
		if got := tt.src.String(); got != tt.label {
			t.Errorf("String() = %q, want %q", got, tt.label)
		}
	}
}
