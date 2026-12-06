package streetwidth

import (
	"math"
	"slices"
	"testing"
)

// syntheticProfile is a street of asphalt from 19 to 29 m with a sidewalk
// either side and vegetation beyond, a tree over part of the right curb, a
// line that drifts a little and stops short of the crop's bottom, and
// another roadway at 36 m. The values the tests below expect were worked
// out apart from this code, by a second implementation of the features, when
// the reader was made.
func syntheticProfile() Profile {
	var p Profile
	for t := range ProfileTransects {
		for x := range ProfileCells {
			n := (t*31+x*17)%13 - 6
			var nir, red, grn int
			switch {
			case x >= 76 && x < 116:
				nir, red, grn = 110+n, 120+n, 125+n
			case (x >= 70 && x < 76) || (x >= 116 && x < 124):
				nir, red, grn = 200+n, 205+n, 210+n
			default:
				nir, red, grn = 190+n, 80+n, 90+n
			}
			if t >= 10 && t < 30 && x >= 110 && x < 130 {
				nir, red, grn = 200, 70, 80
			}
			p.Cells[t][x] = [3]uint8{uint8(nir), uint8(red), uint8(grn)}
		}
		p.LineM[t] = 24 + 0.02*float64(t)
		if t >= 44 {
			p.LineM[t] = math.NaN()
		}
		p.OthersM[t] = []float64{36}
	}
	return p
}

func TestReaderRows(t *testing.T) {
	names := ReaderFeatures()
	if len(names) != 264 {
		t.Fatalf("%d features, want 264", len(names))
	}
	rows, x0, ok := readerRows(syntheticProfile())
	if !ok {
		t.Fatal("readerRows: not ok")
	}
	if math.Abs(x0-24.47) > 1e-9 {
		t.Errorf("x0 = %v, want 24.47", x0)
	}
	nan := math.NaN()
	for _, tc := range []struct {
		side, k int
		name    string
		want    float64
	}{
		{0, 10, "b_rel@0", 0.0},
		{0, 24, "b_rel@0", 0.7323943376541138},
		{0, 24, "like@-2", 0.5681818127632141},
		{1, 20, "vegf@0", 0.4545454680919647},
		{1, 20, "b_nv@2", 0.7323943376541138},
		{1, 22, "q80@4", 0.7002816796302795},
		{1, 30, "cmax_bnv", 0.7408450841903687},
		{1, 30, "csum_vegf", 11.045454978942871},
		{1, 5, "other_minus_k", 10.279999732971191},
		{0, 5, "other", 100.0},
		{1, 40, "v_q80@-8", 0.4899982213973999},
		{0, 27, "gcoh@0", -0.0676056370139122},
		{1, 27, "g_nv@0", -0.7605633735656738},
		{1, 60, "b_nv@0", nan},
		{0, 87, "valid", 1.0},
		{1, 18, "b_std@1", 0.3635903298854828},
		{0, 21, "gabs@-1", 0.05492957681417465},
		{1, 33, "cmin_like", 0.0},
		{1, 12, "sharp", 0.0422535203397274},
		{0, 12, "nr", 0.9090909361839294},
	} {
		got := rows[tc.side][tc.k][slices.Index(names, tc.name)]
		if math.IsNaN(tc.want) != math.IsNaN(got) || math.Abs(got-tc.want) > 1e-6 {
			t.Errorf("side %d, column %d, %s = %v, want %v", tc.side, tc.k, tc.name, got, tc.want)
		}
	}
}

func TestRead(t *testing.T) {
	// A forest of one tree that calls a column pavement when most of it
	// looks like the street's center.
	names := ReaderFeatures()
	f := Forest{Features: names, Trees: []Tree{{
		Feature: []int{slices.Index(names, "like@0"), -1, -1}, Threshold: []float64{0.5, 0, 0},
		Left: []int{1, 0, 0}, Right: []int{2, 0, 0}, MissingLeft: []bool{false, false, false}, Value: []float64{0, -4, 4},
	}}}
	r, ok := Read(f, syntheticProfile())
	if !ok {
		t.Fatal("Read: not ok")
	}
	if math.Abs(r.Left-(24.47-5.625)) > 1e-9 || math.Abs(r.Right-(24.47+4.125)) > 1e-9 {
		t.Errorf("curbs at %.3f and %.3f, want 18.845 and 28.595", r.Left, r.Right)
	}
	if math.Abs(r.Conf()-20) > 1e-6 {
		t.Errorf("confidence %v, want 20", r.Conf())
	}

	// A crop the line does not cross has nothing to read.
	var empty Profile
	for i := range empty.LineM {
		empty.LineM[i] = math.NaN()
	}
	if _, ok := Read(f, empty); ok {
		t.Error("Read of a crop without the line: ok")
	}

	// The edge of a flight to one side of the street: black from 34 m on,
	// 10 m from the line, which the forest would take for a curb.
	edge := syntheticProfile()
	for i := range edge.Cells {
		for x := 136; x < ProfileCells; x++ {
			edge.Cells[i][x] = [3]uint8{0, 2, 1}
		}
	}
	if _, ok := Read(f, edge); ok {
		t.Error("Read of a crop black to one side of the street: ok")
	}
}

func TestDecodeEdge(t *testing.T) {
	// Pavement for 8 columns, a paint stripe the forest was unsure of, then
	// none: the curb is where the probability crosses one half, between the
	// eighth column and the ninth.
	prob := []float64{.99, .99, .99, .6, .99, .99, .99, .9, .1, .01, .01, .01, .01, .01, .01, .01}
	d, conf, found := decodeEdge(prob)
	if want := (7 + 0.4/0.8) * ProfileCellMeters; !found || math.Abs(d-want) > 1e-9 {
		t.Errorf("curb at %v m (found %v), want %v", d, found, want)
	}
	if conf <= 0 {
		t.Errorf("confidence %v, want positive", conf)
	}
	// Pavement out to the last column has its curb past the reach, and no
	// pavement at the line has none: neither is a curb at the end column.
	for name, p := range map[string]float64{"all pavement": .99, "no pavement": .01} {
		all := make([]float64, 16)
		for i := range all {
			all[i] = p
		}
		if d, conf, found := decodeEdge(all); found {
			t.Errorf("%s: a curb at %v m with confidence %v, want none found", name, d, conf)
		}
	}
}

// offCenterProfile is a street whose mapped line is at lineM meters, 6 m
// right of the crop's middle, with pavement from fromM to toM and vegetation
// beyond.
func offCenterProfile(lineM, fromM, toM float64) Profile {
	var p Profile
	for t := range ProfileTransects {
		for x := range ProfileCells {
			n := (t*31+x*17)%13 - 6
			at := float64(x) * ProfileCellMeters
			nir, red, grn := 190+n, 80+n, 90+n
			if at >= fromM && at < toM {
				nir, red, grn = 110+n, 120+n, 125+n
			}
			p.Cells[t][x] = [3]uint8{uint8(nir), uint8(red), uint8(grn)}
		}
		p.LineM[t] = lineM
	}
	return p
}

// pavementWithin is a forest that takes every column nearer the line than
// meters for pavement, whatever the crop shows.
func pavementWithin(meters float64) Forest {
	names := ReaderFeatures()
	return Forest{Features: names, Trees: []Tree{{
		Feature: []int{slices.Index(names, "dist"), -1, -1}, Threshold: []float64{meters, 0, 0},
		Left: []int{1, 0, 0}, Right: []int{2, 0, 0}, MissingLeft: []bool{false, false, false}, Value: []float64{0, 8, -8},
	}}}
}

// A side's reach ends at the crop's edge: with the line 6 m off the middle,
// the columns past the edge are not scored, and pavement out to the edge is
// a curb the crop does not show.
func TestRead_StopsAtTheCropsEdge(t *testing.T) {
	// The line is at 30 m, cell 120 of the crop's 192: 72 columns to the
	// right are inside the crop, 18 m of it, and every column to the left.
	p := offCenterProfile(30, 25, 35)
	rows, _, ok := readerRows(p)
	if !ok {
		t.Fatal("readerRows: not ok")
	}
	for side, want := range [2]int{readerReach, 72} {
		inside := 0
		for _, row := range rows[side] {
			if row[validColumn] > 0 {
				inside++
			}
		}
		if inside != want {
			t.Errorf("side %d: %d columns inside the crop, want %d", side, inside, want)
		}
	}
	// Curbs 10 m either side of the line are inside the crop, and read.
	r, ok := Read(pavementWithin(10), p)
	if !ok || math.Abs(r.Left-20) > 0.3 || math.Abs(r.Right-40) > 0.3 {
		t.Errorf("curbs 10 m from the line: read %v to %v, ok %v; want 20 to 40", r.Left, r.Right, ok)
	}
	// Curbs 20 m either side: the right one would be at 50 m, 2 m past the
	// crop's edge. There is no curb to read, where scoring the columns past
	// the edge put one there.
	if r, ok := Read(pavementWithin(20), p); ok {
		t.Errorf("a curb past the crop's edge was read: %v to %v", r.Left, r.Right)
	}
}
