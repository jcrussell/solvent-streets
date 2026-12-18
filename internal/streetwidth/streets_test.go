package streetwidth

import (
	"math"
	"slices"
	"strings"
	"testing"
)

// streetReadings are crops of three streets: a read all along with one crop
// under the floor and one not read, b read on one of two crops, c not read
// with confidence at all.
func streetReadings(t *testing.T) ([]Sample, map[string]Reading) {
	t.Helper()
	var b strings.Builder
	rows := []struct {
		crop        string
		left, right float64
		lc, rc      float64
		read        bool
	}{
		{"c1", 20, 30, 5, 4, true}, {"c2", 20, 32, 9, 3, true}, {"c3", 20, 39, 3, 6, true},
		{"c4", 10, 50, 2.9, 9, true}, // one curb under the floor
		{"c5", 0, 0, 0, 0, false},
		{"c6", 19, 27.5, 4, 4, true}, {"c7", 0, 0, 0, 0, false},
		{"c8", 20, 26, 1, 1, true},
	}
	b.WriteString(strings.Join(ReadingHeader, ",") + "\n")
	for _, r := range rows {
		b.WriteString(strings.Join(ReadingRecord(r.crop, Reading{Left: r.left, Right: r.right, LeftConf: r.lc, RightConf: r.rc}, r.read), ",") + "\n")
	}
	readings, err := ReadReadings(strings.NewReader(b.String()))
	if err != nil {
		t.Fatal(err)
	}
	if len(readings) != 6 {
		t.Fatalf("%d readings, want the 6 that were read", len(readings))
	}
	street := func(crop, id, class string) Sample {
		return Sample{Crop: crop, ID: id, Class: class, Name: "street " + id, Oneway: "no"}
	}
	return []Sample{
		street("c1", "a", "residential"), street("c6", "b", "residential"), street("c2", "a", "residential"),
		street("c3", "a", "residential"), street("c4", "a", "residential"), street("c5", "a", "residential"),
		street("c7", "b", "residential"), street("c8", "c", "primary"),
	}, readings
}

func TestStreetWidths(t *testing.T) {
	samples, readings := streetReadings(t)
	along := StreetWidths(samples, readings, 3)
	if a := along["a"]; a.Width != 12 || a.Windows != 4 || a.Kept != 3 {
		t.Errorf("a, read all along: %+v; want the median 12 of 10, 12 and 19, 4 windows, 3 kept", a)
	}
	if b := along["b"]; b.Width != 8.5 || b.Windows != 1 || b.Kept != 1 {
		t.Errorf("b: %+v; want 8.5 from its one reading", b)
	}
	if c := along["c"]; !math.IsNaN(c.Width) || c.Windows != 1 || c.Kept != 0 {
		t.Errorf("c: %+v; want no width from a reading under the floor", c)
	}
}

func TestWriteWidths(t *testing.T) {
	samples, readings := streetReadings(t)
	population := []Candidate{
		{ID: "a", Class: "residential", Name: "street a", LengthM: 300, InferWidthM: 5.5, Lon: -122.5, Lat: 37.5, Drawn: true},
		{ID: "b", Class: "residential", Name: "street b", LengthM: 100, Oneway: "yes", InferWidthM: 5.5, Drawn: true},
		{ID: "c", Class: "primary", Name: "street c", LengthM: 400, Lanes: "4", InferWidthM: 14, Drawn: true},
		{ID: "d", Class: "residential", Name: "street d", LengthM: 200, InferWidthM: 5.5},
	}
	var pop strings.Builder
	if err := WritePopulation(&pop, population); err != nil {
		t.Fatal(err)
	}
	back, err := ReadPopulation(strings.NewReader(pop.String()))
	if err != nil || !slices.Equal(back, population) {
		t.Fatalf("population read back: %+v, %v", back, err)
	}

	var full strings.Builder
	read, share, err := WriteFullWidths(&full, population, StreetWidths(samples, readings, 3))
	if err != nil || read != 2 || math.Abs(share-0.4) > 1e-9 {
		t.Errorf("full: read %d, share %v, err %v; want 2 streets, 400 of 1000 m", read, share, err)
	}
	wantFull := "id,class,name,length_m,lanes,oneway,width_tag,infer_width_m,lon,lat,width,lanes_seen,windows,windows_kept\n" +
		"a,residential,street a,300.0,,,,5.50,-122.5000000,37.5000000,12.00,,4,3\n" +
		"b,residential,street b,100.0,,yes,,5.50,0.0000000,0.0000000,8.50,,1,1\n" +
		"c,primary,street c,400.0,4,,,14.00,0.0000000,0.0000000,,,1,0\n" +
		"d,residential,street d,200.0,,,,5.50,0.0000000,0.0000000,,,0,0\n"
	if full.String() != wantFull {
		t.Errorf("full widths:\n%s\nwant:\n%s", full.String(), wantFull)
	}

	// Sampled: the 600 m of residential street stand behind the two read
	// streets of the class, 300 m each; the primary street was not read.
	var sampled strings.Builder
	streets, read, _, err := WriteSampleWidths(&sampled, samples, population, StreetWidths(samples, readings, 3), Incidental{})
	if err != nil || streets != 3 || read != 2 {
		t.Errorf("sampled: %d streets, %d read, err %v; want 3 and 2", streets, read, err)
	}
	// A read street longer than an equal share of its class stands for its
	// own length, and the other read streets share the rest: of 600 m, a
	// 400 m street leaves 200 m to the other.
	long := slices.Clone(samples)
	for i := range long {
		if long[i].ID == "a" {
			long[i].LengthM = 400
		}
	}
	var outright strings.Builder
	if _, _, _, err := WriteSampleWidths(&outright, long, population, StreetWidths(samples, readings, 3), Incidental{}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{",400.0,sample\n", ",200.0,sample\n"} {
		if !strings.Contains(outright.String(), want) {
			t.Errorf("a street taken outright: want a represents of %q in\n%s", strings.TrimSpace(want), outright.String())
		}
	}

	// A second city's streets of the class stand behind its own read
	// streets, not the first city's.
	other := Sample{Crop: "c9", ID: "z", City: "Elsewhere", Class: "residential", Name: "street z", Oneway: "no"}
	readings["c9"] = Reading{Left: 20, Right: 31, LeftConf: 5, RightConf: 5}
	two := append(slices.Clone(samples), other)
	both := append(slices.Clone(population), Candidate{ID: "z", City: "Elsewhere", Class: "residential", LengthM: 5000})
	var twoCities strings.Builder
	if _, _, _, err := WriteSampleWidths(&twoCities, two, both, StreetWidths(two, readings, 3), Incidental{}); err != nil {
		t.Fatal(err)
	}
	if got := twoCities.String(); !strings.Contains(got, "a,residential,street a,no,12.00,300.0,sample\n") ||
		!strings.Contains(got, "z,residential,street z,no,11.00,5000.0,sample\n") {
		t.Errorf("two cities:\n%s", got)
	}
	wantSampled := "id,class,name,oneway,width,represented_length_m,basis\n" +
		"a,residential,street a,no,12.00,300.0,sample\n" +
		"b,residential,street b,no,8.50,300.0,sample\n" +
		"c,primary,street c,no,,,sample\n"
	if sampled.String() != wantSampled {
		t.Errorf("sampled widths:\n%s\nwant:\n%s", sampled.String(), wantSampled)
	}

	// Incidental streets follow the sample's, with no represents: one read at
	// enough points; one sampled already, which is not written twice; one
	// read at too few points; and one not read at all.
	incidental := Incidental{
		Samples: []Sample{
			{ID: "h1", Class: "tertiary", Name: "street h1", Oneway: "yes"},
			{ID: "h1", Class: "tertiary", Name: "street h1", Oneway: "yes"},
			{ID: "a", Class: "residential", Name: "street a"},
			{ID: "h2", Class: "residential", Name: "street h2"},
			{ID: "h3", Class: "residential", Name: "street h3"},
		},
		Widths: map[string]StreetWidth{
			"h1": {Width: 9.25, Windows: 3, Kept: 2}, "a": {Width: 99, Windows: 5, Kept: 5},
			"h2": {Width: 7, Windows: 2, Kept: 1}, "h3": {Width: math.NaN(), Windows: 1},
		},
		MinKept: 2,
	}
	var withIncidental strings.Builder
	_, _, incidentalRead, err := WriteSampleWidths(&withIncidental, samples, population, StreetWidths(samples, readings, 3), incidental)
	if err != nil || incidentalRead != 1 {
		t.Errorf("incidental: %d read, err %v; want 1", incidentalRead, err)
	}
	if want := wantSampled + "h1,tertiary,street h1,yes,9.25,,incidental\n"; withIncidental.String() != want {
		t.Errorf("with incidental:\n%s\nwant:\n%s", withIncidental.String(), want)
	}
}

// TestImplausiblyWide: the review's wide readings, by the tags that tell the
// wrong ones from the right.
func TestImplausiblyWide(t *testing.T) {
	for _, c := range []struct {
		name, class, oneway, lanes string
		width                      float64
		want                       bool
	}{
		{"Callahan Court, graded land", "residential", "", "", 30.6, true},
		{"University Park Blvd, a parking aisle", "residential", "", "", 25.8, true},
		{"West Citracado Pkwy, one way on a curve", "secondary", "yes", "3", 28.0, true},
		{"Day Miar Rd, two lanes", "tertiary", "", "2", 27.4, true},
		{"Baker Pkwy, six lanes tagged residential", "residential", "", "6", 28.0, false},
		{"East Brundage Ln, two-way secondary", "secondary", "", "", 26.2, false},
		{"North Douglas St, six lanes", "secondary", "", "6", 29.4, false},
		{"a lanes tag of two values", "residential", "", "2;3", 26, true},
		{"narrow tags, not wide", "residential", "yes", "1", 25, false},
	} {
		if got := ImplausiblyWide(c.class, c.oneway, c.lanes, c.width); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
	widths := map[string]StreetWidth{"a": {Width: 30, Kept: 2, Windows: 2}, "b": {Width: 30, Kept: 1, Windows: 1}, "c": {Width: 9, Kept: 3, Windows: 3}}
	tags := SampleTags([]Sample{{ID: "a", Class: "residential"}, {ID: "b", Class: "primary", Lanes: "6"}, {ID: "c", Class: "residential"}})
	if n := GateWide(widths, tags); n != 1 || widths["a"].Kept != 0 || !math.IsNaN(widths["a"].Width) || widths["b"].Kept != 1 || widths["c"].Kept != 3 {
		t.Errorf("GateWide: %d left unread, widths %+v; want a alone", n, widths)
	}
}
