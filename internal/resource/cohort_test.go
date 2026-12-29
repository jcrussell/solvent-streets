package resource

import (
	"fmt"
	"math"
	"slices"
	"testing"

	"github.com/jcrussell/solvent-streets/internal/forecast"
	"github.com/jcrussell/solvent-streets/internal/geo"
	"github.com/jcrussell/solvent-streets/internal/geo/geotest"

	"github.com/peterstace/simplefeatures/geom"
)

// owned buffers a rectangle [x0,x1]x[y0,y1] as a road of the given class.
func owned(t *testing.T, class string, x0, y0, x1, y1 float64) BufferedFeature {
	t.Helper()
	g, err := geom.UnmarshalWKT(fmt.Sprintf("POLYGON((%f %f,%f %f,%f %f,%f %f,%f %f))",
		x0, y0, x1, y0, x1, y1, x0, y1, x0, y0))
	if err != nil {
		t.Fatalf("UnmarshalWKT: %v", err)
	}
	return BufferedFeature{Feature: Feature{Tags: map[string]string{"highway": class}}, Geom: g}
}

// areaBy totals shares by a key.
func areaBy(shares []RoadShare, key func(RoadShare) string) map[string]float64 {
	out := map[string]float64{}
	for _, sh := range shares {
		out[key(sh)] += sh.Area
	}
	return out
}

func classOf(sh RoadShare) string    { return sh.Class }
func ownerOf(sh RoadShare) string    { return sh.Owner }
func classOwner(sh RoadShare) string { return sh.Class + "/" + sh.Owner }

func assertShares(t *testing.T, got, want map[string]float64) {
	t.Helper()
	for k := range got {
		if _, ok := want[k]; !ok {
			t.Errorf("unexpected share %q = %v", k, got[k])
		}
	}
	for k, w := range want {
		if math.Abs(got[k]-w) > 1e-6 {
			t.Errorf("%q = %v, want %v", k, got[k], w)
		}
	}
}

// TestPartitionRoadAreas_CrossingGoesToTheHigherClass: where two roads cross,
// the shared pavement is counted once, under the higher class and so under
// that road's owner, whichever order the roads are stored in.
func TestPartitionRoadAreas_CrossingGoesToTheHigherClass(t *testing.T) {
	hexes := geo.HexGrid(0, 0, 100, 100, 20)
	precedence := []string{"state", "city", "private"}
	// A 10 m state primary running east-west, crossed by a 6 m city
	// residential street and a 4 m private driveway running north-south.
	primary := owned(t, "primary", 10, 45, 90, 55)         // 800 m²
	residential := owned(t, "residential", 30, 20, 36, 80) // 360 m², 60 under the primary
	driveway := owned(t, "service", 60, 20, 64, 80)        // 240 m², 40 under the primary
	want := map[string]float64{
		"primary/state":    800,
		"residential/city": 360 - 60,
		"service/private":  240 - 40,
	}
	features := []BufferedFeature{primary, residential, driveway}
	owners := []string{"state", "city", "private"}
	for _, order := range [][]int{{0, 1, 2}, {2, 1, 0}, {1, 0, 2}} {
		var fs []BufferedFeature
		var os []string
		for _, i := range order {
			fs = append(fs, features[i])
			os = append(os, owners[i])
		}
		shares := geotest.Must(PartitionRoadAreas(t.Context(), fs, os, precedence, hexes, nil))
		assertShares(t, areaBy(shares, classOwner), want)
	}
}

// TestPartitionRoadAreas_SameClassGoesToTheStrongerOwner: between two roads
// of one class the precedence among owners decides, so a city street does not
// take pavement from a county road of its own class, nor lose any to a
// private one.
func TestPartitionRoadAreas_SameClassGoesToTheStrongerOwner(t *testing.T) {
	hexes := geo.HexGrid(0, 0, 100, 100, 20)
	precedence := []string{"county", "city", "private"}
	features := []BufferedFeature{
		owned(t, "residential", 10, 45, 90, 55), // city, 800 m²
		owned(t, "residential", 30, 20, 36, 80), // county, 360 m², 60 shared
		owned(t, "residential", 60, 20, 64, 80), // private, 240 m², 40 shared
	}
	shares := geotest.Must(PartitionRoadAreas(t.Context(), features, []string{"city", "county", "private"}, precedence, hexes, nil))
	assertShares(t, areaBy(shares, ownerOf), map[string]float64{
		"county":  360,
		"city":    800 - 60,
		"private": 240 - 40,
	})
	assertShares(t, areaBy(shares, classOf), map[string]float64{"residential": 800 + 360 + 240 - 60 - 40})
}

// TestPartitionRoadAreas_EveryClassHasAPlace: every cohort class the forecast
// knows is ranked, a link ramp files under its parent class, and a highway
// value outside the canonical set files under residential rather than under a
// class of its own.
func TestPartitionRoadAreas_EveryClassHasAPlace(t *testing.T) {
	for class := range forecast.RoadDecayRates {
		if class != "roads" && !slices.Contains(RoadClassPrecedence, class) {
			t.Errorf("class %q has a decay rate and no place in RoadClassPrecedence", class)
		}
	}

	hexes := geo.HexGrid(0, 0, 200, 100, 20)
	var features []BufferedFeature
	var owners []string
	values := append(slices.Clone(RoadClassPrecedence), "primary_link", "rocket_road")
	for i, v := range values {
		x := float64(10 + 20*i)
		features = append(features, owned(t, v, x, 40, x+10, 50)) // 100 m² each, apart
		owners = append(owners, "city")
	}
	shares := geotest.Must(PartitionRoadAreas(t.Context(), features, owners, []string{"city"}, hexes, nil))
	want := map[string]float64{}
	for _, class := range RoadClassPrecedence {
		want[class] = 100
	}
	want["primary"] += 100                 // primary_link
	want[forecast.ClassResidential] += 100 // rocket_road
	assertShares(t, areaBy(shares, classOf), want)
}

// TestPartitionRoadAreas_NoFeatures: nothing in, nothing out.
func TestPartitionRoadAreas_NoFeatures(t *testing.T) {
	if shares := geotest.Must(PartitionRoadAreas(t.Context(), nil, nil, []string{"city"}, geo.HexGrid(0, 0, 100, 100, 20), nil)); len(shares) != 0 {
		t.Errorf("shares = %+v, want none", shares)
	}
}

// TestDefaultDecayBlends pins the per-hex blend the Play board's k is built
// from: each hex's class decay rates at no override, weighted by in-hex class
// area. A hex of 300 m² primary and 100 m² residential blends to
// (300·0.025 + 100·0.040) / 400 = 0.02875, not the unweighted 0.0325; a
// one-class hex keeps its class rate; a hex with no area is omitted.
func TestDefaultDecayBlends(t *testing.T) {
	got := DefaultDecayBlends([]RoadShare{
		{HexID: "hex:0:0", Class: "primary", Area: 300},
		{HexID: "hex:0:0", Class: "residential", Area: 100},
		{HexID: "hex:0:1", Class: "service", Area: 50},
		{HexID: "hex:0:2", Class: "primary", Area: 0},
	})
	primary, residential := forecast.DecayRateForClass("primary"), forecast.DecayRateForClass("residential")
	want := []HexDecayRate{
		{HexID: "hex:0:0", K: (300*primary + 100*residential) / 400},
		{HexID: "hex:0:1", K: forecast.DecayRateForClass("service")},
	}
	if len(got) != len(want) {
		t.Fatalf("DefaultDecayBlends = %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i].HexID != want[i].HexID || math.Abs(got[i].K-want[i].K) > 1e-12 {
			t.Errorf("[%d] = %+v, want %+v", i, got[i], want[i])
		}
	}
	if math.Abs(got[0].K-0.02875) > 1e-12 {
		t.Errorf("two-class blend = %v, want 0.02875", got[0].K)
	}
}
