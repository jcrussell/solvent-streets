package streetwidth

import (
	"math"
	"path/filepath"
	"testing"
)

// streetProfile is a crop of a street 10 m wide about a line at 24 m: gray
// pavement between bright verges.
func streetProfile() Profile {
	var p Profile
	for t := range ProfileTransects {
		for c := range ProfileCells {
			at := float64(c) * ProfileCellMeters
			v := [3]uint8{200, 90, 100}
			if at >= 19 && at < 29 {
				v = [3]uint8{110, 120, 125}
			}
			v[0] += uint8((t*7 + c*3) % 5)
			p.Cells[t][c] = v
		}
		p.LineM[t] = 24
	}
	return p
}

func TestTrainingRows(t *testing.T) {
	p := streetProfile()
	rows, ok := TrainingRows("c001", p, 19, 29)
	if !ok {
		t.Fatal("a crop with its line down the middle gave no rows")
	}
	names := ReaderFeatures()
	perSide := [2]int{}
	for _, r := range rows {
		perSide[r.Side]++
		if len(r.Features) != len(names) {
			t.Fatalf("row has %d features, want %d", len(r.Features), len(names))
		}
		// The curb is 5 m from the line: columns under 20 cells are inside.
		if r.Inside != (r.Column < 20) {
			t.Errorf("side %d column %d: inside = %v", r.Side, r.Column, r.Inside)
		}
	}
	// Each side: every column within 4 m of the curb (cells 5 to 35, that
	// is 31) and every third of the other 57 inside the crop's 88, which is
	// 18 to 20 by where the crop's name starts the count.
	for side, n := range perSide {
		if n < 31+18 || n > 31+20 {
			t.Errorf("side %d: %d rows, want 49 to 51", side, n)
		}
	}
	again, _ := TrainingRows("c001", p, 19, 29)
	if len(again) != len(rows) || again[7].Column != rows[7].Column {
		t.Error("the same crop gave other rows the second time")
	}

	// A curb marked within half a meter of the line: that side is not used.
	oneSide, _ := TrainingRows("c001", p, 23.8, 29)
	for _, r := range oneSide {
		if r.Side == 0 {
			t.Fatal("a row of the side whose curb is on the line")
		}
	}
	// A line that misses the crop: nothing to fit on, as nothing to read.
	for tr := range p.LineM {
		p.LineM[tr] = math.NaN()
	}
	if _, ok := TrainingRows("c001", p, 19, 29); ok {
		t.Error("a crop the line misses gave rows")
	}
}

func TestLoadTrainingSets(t *testing.T) {
	grid := filepath.Join(t.TempDir(), "grid")
	w, err := CreateGrid(grid)
	if err != nil {
		t.Fatal(err)
	}
	for _, crop := range []string{"c001", "c002", "c003", "c004"} {
		if err := w.Add(crop, streetProfile()); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	curbs := map[string][2]float64{"c001": {19, 29}, "c002": {19, 29}, "c004": {19, 29}, "c009": {1, 2}}
	sets, err := LoadTrainingSets([]LabeledSet{
		{Name: "all", Grid: grid, Curbs: curbs},
		{Name: "capped", Grid: grid, Curbs: curbs, Cap: 2},
	}, 1)
	if err != nil {
		t.Fatal(err)
	}
	want, _ := TrainingRows("c001", streetProfile(), 19, 29)
	features := len(ReaderFeatures())
	// c003 is not marked and c009 is not in the grid; every crop is the
	// same street, so each gives the same rows.
	if all := sets[0]; all.Crops != 3 || all.Rows() != 3*len(want) || len(all.X) != all.Rows()*features {
		t.Errorf("first set: %d crops, %d rows, %d values; want the three marked crops of the grid and their %d rows",
			all.Crops, all.Rows(), len(all.X), 3*len(want))
	}
	if capped := sets[1]; capped.Crops != 2 || capped.Rows() != 2*len(want) {
		t.Errorf("capped set: %d crops, %d rows; want 2 crops", capped.Crops, capped.Rows())
	}
	// The first row is the first crop's first column, with the features the
	// reader scores that column by.
	for i, v := range want[0].Features {
		got := sets[0].X[i]
		if got != float32(v) && (!math.IsNaN(v) || !math.IsNaN(float64(got))) {
			t.Fatalf("feature %d of the first row: %v, want %v", i, got, float32(v))
		}
	}
	if (sets[0].Y[0] == 1) != want[0].Inside {
		t.Errorf("first target %d, want inside = %v", sets[0].Y[0], want[0].Inside)
	}
}
