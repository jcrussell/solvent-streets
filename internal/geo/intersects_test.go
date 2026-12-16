package geo

import (
	"testing"

	"github.com/peterstace/simplefeatures/geom"
)

// Intersects gives geom.Intersects's answer, against a boundary with a hole
// and a second part.
func TestBoundaryIntersects(t *testing.T) {
	bg, err := geom.UnmarshalWKT("MULTIPOLYGON(((0 0,100 0,100 100,0 100,0 0),(40 40,60 40,60 60,40 60,40 40)),((200 0,210 0,210 10,200 10,200 0)))")
	if err != nil {
		t.Fatal(err)
	}
	b := NewBoundary(bg)
	cases := map[string]struct {
		wkt  string
		want bool
	}{
		"line inside":                   {"LINESTRING(10 10,30 10)", true},
		"line outside, far":             {"LINESTRING(500 500,600 500)", false},
		"line outside, envelope over":   {"LINESTRING(-10 -10,-10 110,110 110)", false},
		"line crossing in":              {"LINESTRING(-10 50,10 50)", true},
		"line crossing, ends outside":   {"LINESTRING(-10 50,110 50)", true},
		"line in the hole":              {"LINESTRING(45 50,55 50)", false},
		"line touching an edge":         {"LINESTRING(100 50,150 50)", true},
		"line along an edge":            {"LINESTRING(20 0,80 0)", true},
		"line in the second part":       {"LINESTRING(202 5,208 5)", true},
		"two parts, the second inside":  {"MULTILINESTRING((500 500,600 500),(10 10,20 10))", true},
		"lot inside":                    {"POLYGON((10 10,20 10,20 20,10 20,10 10))", true},
		"lot straddling":                {"POLYGON((90 10,110 10,110 20,90 20,90 10))", true},
		"lot outside, envelope over":    {"POLYGON((105 0,120 0,120 120,-20 120,-20 105,105 105,105 0))", false},
		"lot in the hole":               {"POLYGON((45 45,55 45,55 55,45 55,45 45))", false},
		"lot around the second part":    {"POLYGON((190 -10,220 -10,220 20,190 20,190 -10))", true},
		"lot around the whole boundary": {"POLYGON((-50 -50,300 -50,300 150,-50 150,-50 -50))", true},
		"lot with the boundary in hole": {"POLYGON((-50 -50,300 -50,300 150,-50 150,-50 -50),(-10 -10,250 -10,250 120,-10 120,-10 -10))", false},
		"point inside":                  {"POINT(10 10)", true},
		"point outside":                 {"POINT(150 50)", false},
		"empty":                         {"LINESTRING EMPTY", false},
	}
	for name, c := range cases {
		g, err := geom.UnmarshalWKT(c.wkt)
		if err != nil {
			t.Fatal(name, err)
		}
		if got := b.Intersects(g); got != c.want {
			t.Errorf("%s: Intersects = %v, want %v", name, got, c.want)
		}
		if got := geom.Intersects(g, bg); got != c.want {
			t.Errorf("%s: geom.Intersects = %v; the case's want is wrong", name, got)
		}
	}
}
