package streetwidth

import (
	"math"
	"testing"

	"github.com/peterstace/simplefeatures/geom"

	"github.com/jcrussell/solvent-streets/internal/geo"
)

// eastWestBox is a polygon, in WGS84, of the ground from south to north
// meters of s's point (negative is south) and 30 m either way east-west,
// built in plain east/north meters so the test does not share TruthAt's
// frame.
func eastWestBox(t *testing.T, s Sample, south, north float64) geom.Geometry {
	t.Helper()
	proj := geo.NewUTMProjector(s.Lon, s.Lat)
	cx, cy := proj.ToProjected(s.Lon, s.Lat)
	var coords []float64
	for _, c := range [][2]float64{{-30, south}, {30, south}, {30, north}, {-30, north}, {-30, south}} {
		lon, lat := proj.FromProjected(cx+c[0], cy+c[1])
		coords = append(coords, lon, lat)
	}
	ring := geom.NewLineString(geom.NewSequence(coords, geom.DimXY))
	return geom.NewPolygon([]geom.LineString{ring}).AsGeometry()
}

// TestTruthAt: a street running east (bearing 90) has its right to the
// south, so pavement from 7 m south to 3 m north is a left curb 3 m and a
// right curb 7 m from the line.
func TestTruthAt(t *testing.T) {
	s := Sample{Crop: "c1", Lon: -73.95, Lat: 40.7, Bearing: 90}
	near := func(got, want float64) bool { return math.Abs(got-want) < 0.02 }
	for _, tc := range []struct {
		name        string
		boxes       [][2]float64 // south, north
		left, right float64
		flag        string
	}{
		{"one surface", [][2]float64{{-7, 3}}, 24 - 3, 24 + 7, ""},
		{"two polygons meeting", [][2]float64{{-7, 0.5}, {0.6, 3}}, 24 - 3, 24 + 7, ""},
		{"divided street: the median ends it", [][2]float64{{-4, 4}, {6, 14}}, 24 - 4, 24 + 4, ""},
		{"line off the pavement", [][2]float64{{3, 10}}, 0, 0, TruthNoPavement},
		{"pavement past the reach", [][2]float64{{-60, 3}}, 24 - 3, 24 + TruthReach, TruthReachesEnd},
		{"no polygons", nil, 0, 0, TruthNoPavement},
	} {
		var polys []geom.Geometry
		for _, b := range tc.boxes {
			polys = append(polys, eastWestBox(t, s, b[0], b[1]))
		}
		got := TruthAt(s, polys)
		if got.Flag != tc.flag || !near(got.LeftM, tc.left) || !near(got.RightM, tc.right) {
			t.Errorf("%s: got left %.2f right %.2f flag %q, want %.2f %.2f %q",
				tc.name, got.LeftM, got.RightM, got.Flag, tc.left, tc.right, tc.flag)
		}
	}
}

// TestTruthRuler: the ruler's ends are TruthReach either side of the
// point, left first: for a street running north, west then east.
func TestTruthRuler(t *testing.T) {
	s := Sample{Lon: -73.95, Lat: 40.7, Bearing: 0}
	left, right := TruthRuler(s)
	if !(left.X < s.Lon && right.X > s.Lon) {
		t.Errorf("ruler of a northbound street runs %v to %v, want west to east", left, right)
	}
	proj := geo.NewUTMProjector(s.Lon, s.Lat)
	lx, ly := proj.ToProjected(left.X, left.Y)
	rx, ry := proj.ToProjected(right.X, right.Y)
	if d := math.Hypot(rx-lx, ry-ly); math.Abs(d-2*TruthReach) > 0.01 {
		t.Errorf("ruler is %.3f m long, want %.0f", d, 2*TruthReach)
	}
}

// TestTruthAt_Twins: another carriageway of the street (a line running east
// 8 m south of the point) cuts the pavement halfway to it; a side street
// crossing at a steep angle does not.
func TestTruthAt_Twins(t *testing.T) {
	s := Sample{Crop: "c1", Lon: -73.95, Lat: 40.7, Bearing: 90}
	proj := geo.NewUTMProjector(s.Lon, s.Lat)
	cx, cy := proj.ToProjected(s.Lon, s.Lat)
	line := func(pts ...[2]float64) [][2]float64 {
		var out [][2]float64
		for _, p := range pts {
			lon, lat := proj.FromProjected(cx+p[0], cy+p[1])
			out = append(out, [2]float64{lon, lat})
		}
		return out
	}
	twin := line([2]float64{-50, -8}, [2]float64{50, -8})
	side := line([2]float64{-20, -30}, [2]float64{20, 30})
	polys := []geom.Geometry{eastWestBox(t, s, -14, 3)}
	near := func(got, want float64) bool { return math.Abs(got-want) < 0.02 }

	s.Others = [][][2]float64{twin}
	got := TruthAt(s, polys)
	if got.Flag != TruthSplit || !near(got.LeftM, 24-3) || !near(got.RightM, 24+4) {
		t.Errorf("twin 8 m south: got %.2f-%.2f %q, want %.2f-%.2f %q", got.LeftM, got.RightM, got.Flag, 24-3.0, 24+4.0, TruthSplit)
	}
	s.Others = [][][2]float64{side}
	got = TruthAt(s, polys)
	if got.Flag != "" || !near(got.RightM, 24+14) {
		t.Errorf("side street: got %.2f-%.2f %q, want the whole 14 m south and no flag", got.LeftM, got.RightM, got.Flag)
	}
}

// TestTruthAt_NearestTwin: of two carriageways on one side, the surface is
// cut halfway to the nearer, whichever of them is listed first.
func TestTruthAt_NearestTwin(t *testing.T) {
	s := Sample{Crop: "c1", Lon: -73.95, Lat: 40.7, Bearing: 90}
	proj := geo.NewUTMProjector(s.Lon, s.Lat)
	cx, cy := proj.ToProjected(s.Lon, s.Lat)
	line := func(y float64) [][2]float64 {
		var out [][2]float64
		for _, x := range []float64{-50, 50} {
			lon, lat := proj.FromProjected(cx+x, cy+y)
			out = append(out, [2]float64{lon, lat})
		}
		return out
	}
	polys := []geom.Geometry{eastWestBox(t, s, -14, 3)}
	for _, others := range [][][][2]float64{{line(-10), line(-7)}, {line(-7), line(-10)}} {
		s.Others = others
		got := TruthAt(s, polys)
		if got.Flag != TruthSplit || math.Abs(got.RightM-(24+3.5)) > 0.02 {
			t.Errorf("twins 7 and 10 m south: got %.2f-%.2f %q, want the right curb at %.2f", got.LeftM, got.RightM, got.Flag, 24+3.5)
		}
	}
}
