package geo

import (
	"math"
	"testing"

	"github.com/peterstace/simplefeatures/geom"
)

func TestLengthsInside(t *testing.T) {
	square, err := geom.UnmarshalWKT("POLYGON((0 0,100 0,100 100,0 100,0 0))")
	if err != nil {
		t.Fatal(err)
	}
	lines := map[string]struct {
		wkt  string
		want float64
	}{
		"wholly inside":                     {"LINESTRING(10 50,90 50)", 80},
		"wholly outside":                    {"LINESTRING(150 50,250 50)", 0},
		"straddling, midpoint outside":      {"LINESTRING(60 50,260 50)", 40},
		"straddling, midpoint inside":       {"LINESTRING(-20 50,80 50)", 80},
		"crossing twice":                    {"LINESTRING(-50 50,150 50)", 100},
		"two parts, one in":                 {"MULTILINESTRING((10 10,30 10),(200 10,260 10))", 20},
		"around the square, never entering": {"LINESTRING(-10 -10,110 -10,110 110)", 0},
		"along an edge":                     {"LINESTRING(20 0,80 0)", 60},
		"along an edge, then out":           {"LINESTRING(20 0,100 0,150 0)", 80},
		"in, then along an edge":            {"LINESTRING(50 50,50 100,80 100)", 80},
		"corner to corner":                  {"LINESTRING(-10 -10,110 110)", 100 * math.Sqrt2},
		"through a vertex, touching only":   {"LINESTRING(-10 110,10 90,-10 70)", 2 * 10 * math.Sqrt2},
		"touching an edge from outside":     {"LINESTRING(150 50,100 50,150 60)", 0},
	}
	names := make([]string, 0, len(lines))
	geoms := make([]geom.Geometry, 0, len(lines))
	for name, l := range lines {
		g, err := geom.UnmarshalWKT(l.wkt)
		if err != nil {
			t.Fatal(name, err)
		}
		names, geoms = append(names, name), append(geoms, g)
	}
	got := NewBoundary(square).LengthsInside(t.Context(), geoms)
	if len(got) != len(geoms) {
		t.Fatalf("got %d lengths for %d lines", len(got), len(geoms))
	}
	for i, name := range names {
		if math.Abs(got[i]-lines[name].want) > 1e-9 {
			t.Errorf("%s: length inside = %v, want %v", name, got[i], lines[name].want)
		}
	}
}
