package streetwidth

import (
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestStreetValues(t *testing.T) {
	nan := math.NaN()
	for _, tc := range []struct {
		name string
		s    Sample
		want [StreetFeatureCount]float64
	}{
		{"bare residential", Sample{Class: "residential"},
			[StreetFeatureCount]float64{nan, nan, 0, nan, nan, nan, nan, 0, nan}},
		{"tagged arterial", Sample{Class: "secondary", Lanes: "4;2", Oneway: "yes", WidthTag: "12.5 m", Tags: `{"turn:lanes":"left|through|right",` +
			`"parking:lane:right":"parallel","parking:lane:left":"no_stopping","sidewalk":"both","cycleway":"lane","maxspeed":"30 mph"}`},
			[StreetFeatureCount]float64{4, 3, 1, 1, 2, 1, 30 * 1.609, 2, 12.5}},
		{"later tag wins, both sides", Sample{Class: "tertiary", Tags: `{"parking:both":"no","parking:lane:both":"parallel",` +
			`"sidewalk:left":"yes","cycleway:both":"lane","cycleway":"track"}`},
			[StreetFeatureCount]float64{nan, nan, 0, 2, 1, 2, nan, 1, nan}},
		{"MassGIS width is not a pavement width", Sample{Class: "primary", WidthTag: "18.3", Tags: `{"massgis:way_id":"7"}`},
			[StreetFeatureCount]float64{nan, nan, 0, nan, nan, nan, nan, 3, nan}},
		{"nor is Columbus's", Sample{Class: "primary", City: "Columbus, OH", WidthTag: "7"},
			[StreetFeatureCount]float64{nan, nan, 0, nan, nan, nan, nan, 3, nan}},
		{"a city that only has Columbus in its name keeps its tag", Sample{Class: "primary", City: "Columbus Grove, OH", WidthTag: "7"},
			[StreetFeatureCount]float64{nan, nan, 0, nan, nan, nan, nan, 3, 7}},
		{"two-way plain cycleway counts both sides", Sample{Class: "residential", Tags: `{"cycleway":"lane","sidewalk":"separate"}`},
			[StreetFeatureCount]float64{nan, nan, 0, nan, -1, 2, nan, 0, nan}},
	} {
		got := StreetValues(tc.s)
		for i := range got {
			if math.IsNaN(got[i]) != math.IsNaN(tc.want[i]) || (!math.IsNaN(got[i]) && math.Abs(got[i]-tc.want[i]) > 1e-9) {
				t.Errorf("%s: %s = %v, want %v", tc.name, streetFeatures[i], got[i], tc.want[i])
			}
		}
	}
}

func TestGrid_StreetColumn(t *testing.T) {
	p := syntheticProfile()
	p.Street = StreetValues(Sample{Class: "secondary", Lanes: "3", Tags: `{"maxspeed":"35 mph"}`})
	dir := t.TempDir()
	w, err := CreateGrid(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Add("c001", p); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	var got Profile
	read := func() {
		t.Helper()
		if err := ReadGrid(dir, func(_ string, q *Profile) error { got = *q; return nil }); err != nil {
			t.Fatal(err)
		}
	}
	read()
	for i := range p.Street {
		if math.IsNaN(p.Street[i]) != math.IsNaN(got.Street[i]) || (!math.IsNaN(p.Street[i]) && p.Street[i] != got.Street[i]) {
			t.Errorf("%s: %v after the round trip, want %v", streetFeatures[i], got.Street[i], p.Street[i])
		}
	}

	// A grid without the street column is no grid of this reader's.
	index := filepath.Join(dir, gridIndexFile)
	body, err := os.ReadFile(index)
	if err != nil {
		t.Fatal(err)
	}
	var old []string
	for line := range strings.SplitSeq(strings.TrimSpace(string(body)), "\n") {
		old = append(old, line[:strings.LastIndexByte(line, ',')])
	}
	if err := os.WriteFile(index, []byte(strings.Join(old, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := ReadGrid(dir, func(string, *Profile) error { return nil }); err == nil {
		t.Error("a grid without the street column was read")
	}
}

func TestReaderRows_LookFeatures(t *testing.T) {
	p := syntheticProfile()
	p.Street = StreetValues(Sample{Class: "tertiary", Lanes: "2"})
	rows, _, ok := readerRows(p)
	if !ok {
		t.Fatal("readerRows: not ok")
	}
	names := ReaderFeatures()
	at := func(side, k int, name string) float64 {
		if i := slices.Index(names, name); i >= 0 {
			return rows[side][k][i]
		}
		t.Fatalf("no feature %s", name)
		return 0
	}
	for side := range 2 {
		for k := range rows[side] {
			if len(rows[side][k]) != len(names) {
				t.Fatalf("side %d column %d: %d values, want %d", side, k, len(rows[side][k]), len(names))
			}
		}
		if at(side, 3, "t_lanes") != 2 || at(side, 3, "t_class") != 1 {
			t.Errorf("side %d: street values not carried", side)
		}
	}
	// The other side's features are that side's own at the same column.
	if at(0, 20, "o_like") != at(1, 20, "like@0") || at(1, 20, "o_veg") != at(0, 20, "vegf@0") {
		t.Error("o_like / o_veg are not the other side's like@0 / vegf@0")
	}
	// ah1_like is the mean of like@0 from 9 to 24 columns out.
	sum := 0.0
	for k := 5 + 9; k <= 5+24; k++ {
		sum += at(1, k, "like@0")
	}
	if got, want := at(1, 5, "ah1_like"), float64(float32(sum/16)); math.Abs(got-want) > 1e-6 {
		t.Errorf("ah1_like = %v, want %v", got, want)
	}
	if got := at(0, 87, "ah2_like"); !math.IsNaN(got) {
		t.Errorf("ah2_like at the last column = %v, want NaN (nothing past the reach)", got)
	}
}

func TestPairwiseSum(t *testing.T) {
	a := make([]float64, 300)
	for i := range a {
		a[i] = 0.1 * float64(i%7)
	}
	plain := 0.0
	for _, v := range a {
		plain += v
	}
	if got := pairwiseSum(a); math.Abs(got-plain) > 1e-9 {
		t.Errorf("pairwiseSum = %v, plain sum %v", got, plain)
	}
}
