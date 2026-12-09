package streetwidth

import (
	"bytes"
	"errors"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// Add appends the profile of the crop named crop: the tests' way to write a
// grid without running the sampling steps.
func (w *GridWriter) Add(crop string, p Profile) error {
	return w.addRecord(appendCells(nil, &p), indexRecord(crop, p))
}

func TestGrid_RoundTrip(t *testing.T) {
	var a, b Profile
	for tr := range ProfileTransects {
		for c := range ProfileCells {
			a.Cells[tr][c] = [3]uint8{uint8(tr), uint8(c), uint8(tr + c)}
			b.Cells[tr][c] = [3]uint8{uint8(c), 7, uint8(tr)}
		}
		a.LineM[tr], b.LineM[tr] = 24+float64(tr)/100, math.NaN()
		if tr%2 == 0 {
			a.OthersM[tr] = []float64{36, 41.25}
		}
	}
	b.LineM[3] = 12.5

	dir := t.TempDir()
	w, err := CreateGrid(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []struct {
		crop string
		p    Profile
	}{{"c001", a}, {"c002", b}} {
		if err := w.Add(p.crop, p.p); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}

	var crops []string
	var got []Profile
	if err := ReadGrid(dir, func(crop string, p *Profile) error {
		crops, got = append(crops, crop), append(got, *p)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(crops, []string{"c001", "c002"}) {
		t.Fatalf("crops = %v", crops)
	}
	for i, want := range []Profile{a, b} {
		if got[i].Cells != want.Cells {
			t.Errorf("profile %d: cells differ", i)
		}
		for tr := range ProfileTransects {
			g, w := got[i].LineM[tr], want.LineM[tr]
			if math.IsNaN(g) != math.IsNaN(w) || (!math.IsNaN(w) && math.Abs(g-w) > 0.005) {
				t.Errorf("profile %d transect %d: line %v, want %v", i, tr, g, w)
			}
			if !reflect.DeepEqual(got[i].OthersM[tr], want.OthersM[tr]) {
				t.Errorf("profile %d transect %d: others %v, want %v", i, tr, got[i].OthersM[tr], want.OthersM[tr])
			}
		}
	}

	// A grid cut short, as by a run killed while writing, is an error and
	// not a shorter grid: an index that ends before the cells do,
	index := filepath.Join(dir, gridIndexFile)
	whole, err := os.ReadFile(index)
	if err != nil {
		t.Fatal(err)
	}
	firstRows := whole[:len(whole)-len(whole[bytes.LastIndexByte(whole[:len(whole)-1], '\n')+1:])]
	if err := os.WriteFile(index, firstRows, 0o600); err != nil {
		t.Fatal(err)
	}
	seen := 0
	if err := ReadGrid(dir, func(string, *Profile) error { seen++; return nil }); err == nil || seen != 1 {
		t.Errorf("an index one row short: %d profiles, err %v; want 1 and an error", seen, err)
	}
	if err := os.WriteFile(index, whole, 0o600); err != nil {
		t.Fatal(err)
	}
	// and cells that end before the index does.
	cells := filepath.Join(dir, gridCellsFile)
	if err := os.Truncate(cells, profileBytes+100); err != nil {
		t.Fatal(err)
	}
	n := 0
	err = ReadGrid(dir, func(string, *Profile) error { n++; return nil })
	if err == nil || n != 1 {
		t.Errorf("a truncated grid: %d profiles, err %v; want 1 and an error", n, err)
	}
	stop := errors.New("stop")
	if err := ReadGrid(dir, func(string, *Profile) error { return stop }); !errors.Is(err, stop) {
		t.Errorf("each's error: got %v", err)
	}
}
