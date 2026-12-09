package streetwidth

import (
	"bytes"
	"reflect"
	"testing"
)

func TestReadPolygonCurbs_RoundTrip(t *testing.T) {
	samples := []Sample{{Crop: "c1"}, {Crop: "c2"}, {Crop: "c3"}}
	truths := []Truth{
		{LeftM: 20.5, RightM: 27.25},
		{Flag: TruthNoPavement},
		{LeftM: 18, RightM: 64, Flag: TruthReachesEnd + ";" + TruthSplit},
	}
	var buf bytes.Buffer
	if _, err := WritePolygonCurbs(&buf, samples, truths); err != nil {
		t.Fatal(err)
	}
	got, err := ReadPolygonCurbs(&buf)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]Truth{"c1": truths[0], "c2": truths[1], "c3": truths[2]}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("read back %+v, want %+v", got, want)
	}
}

// The polygon curbs a fit is taught are a city's crops the polygons measured
// cleanly (or split between two carriageways), less those the junction rule
// takes for a junction or a lot: over 2.5 lanes of 3.5 m, 14 m at least,
// where lanes are tagged, over 25 m where they are not, and under 2 m.
func TestPolygonCurbs(t *testing.T) {
	samples := []Sample{
		{Crop: "plain"}, {Crop: "split"}, {Crop: "off"}, {Crop: "reach"}, {Crop: "reach-split"},
		{Crop: "wide-untagged"}, {Crop: "one-lane-15", Lanes: "1"}, {Crop: "one-lane-14", Lanes: "1"},
		{Crop: "four-lanes", Lanes: "4;2"}, {Crop: "narrow"}, {Crop: "zero-lanes", Lanes: "0"},
	}
	truths := map[string]Truth{
		"plain":         {LeftM: 20, RightM: 28},
		"split":         {LeftM: 21, RightM: 27, Flag: TruthSplit},
		"off":           {Flag: TruthNoPavement},
		"reach":         {LeftM: 2, RightM: 28, Flag: TruthReachesEnd},
		"reach-split":   {LeftM: 2, RightM: 28, Flag: TruthReachesEnd + ";" + TruthSplit},
		"wide-untagged": {LeftM: 0, RightM: 25.5},
		"one-lane-15":   {LeftM: 10, RightM: 25},
		"one-lane-14":   {LeftM: 10, RightM: 24},
		"four-lanes":    {LeftM: 0, RightM: 35},
		"narrow":        {LeftM: 23, RightM: 24.5},
		"zero-lanes":    {LeftM: 0, RightM: 20},
		"no-point":      {LeftM: 20, RightM: 28},
	}
	want := map[string][2]float64{
		"plain": {20, 28}, "split": {21, 27}, "one-lane-14": {10, 24}, "four-lanes": {0, 35}, "zero-lanes": {0, 20},
	}
	if got := PolygonCurbs(truths, samples); !reflect.DeepEqual(got, want) {
		t.Errorf("PolygonCurbs = %v, want %v", got, want)
	}
}
