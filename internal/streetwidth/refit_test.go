package streetwidth

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// streetGrid writes a grid directory of n crops of streetProfile's street.
func streetGrid(t *testing.T, n int) string {
	t.Helper()
	grid := filepath.Join(t.TempDir(), "grid")
	w, err := CreateGrid(grid)
	if err != nil {
		t.Fatal(err)
	}
	for i := range n {
		if err := w.Add(string(rune('a'+i)), streetProfile()); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return grid
}

// A refit by folds reads each fold's sets with a forest fitted without
// them, takes the floor from the readings, writes it into every forest, and
// when run again fits nothing: the forests in its directory are kept.
func TestRefit_Folds(t *testing.T) {
	curbs := map[string][2]float64{}
	for i := range 6 {
		curbs[string(rune('a'+i))] = [2]float64{19, 29}
	}
	r := &Refit{
		Sets:    []LabeledSet{{Name: "one", Grid: streetGrid(t, 6), Curbs: curbs}, {Name: "two", Grid: streetGrid(t, 6), Curbs: curbs}},
		Weight:  map[string]float64{"two": 2},
		Holdout: map[string]bool{},
		Seed:    1, MaxTrees: 5,
	}
	folds := Folds{Of: map[string]int{"one": 0, "two": 1}, Floor: map[string]bool{"one": true, "two": true}}
	dir := filepath.Join(t.TempDir(), "fit")
	res, err := r.Folds(dir, folds, 0)
	if err != nil {
		t.Fatal(err)
	}
	if !(res.Floor > 0) || res.FinalFloorDiffers || res.Final.ConfFloor != res.Floor || len(res.Score.Sets) != 2 || res.Score.Marked != 12 {
		t.Errorf("result: floor %v, final floor %v, %d sets scored of %d crops; want a floor from the readings in the final forest, both sets",
			res.Floor, res.Final.ConfFloor, len(res.Score.Sets), res.Score.Marked)
	}
	for _, name := range []string{RefitForestFile, RefitFoldFile(0), RefitFoldFile(1), RefitReportFile, RefitHeldOutFile} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Errorf("no %s: %v", name, err)
		}
	}
	fold, err := ReadForestFile(filepath.Join(dir, RefitFoldFile(0)))
	if err != nil || fold.ConfFloor != res.Floor {
		t.Errorf("fold 0's forest: floor %v, %v; want the refit's %v", fold.ConfFloor, err, res.Floor)
	}

	// Again, with another floor: nothing is fitted, and the final forest
	// keeps the floor it has.
	before, _ := os.Stat(filepath.Join(dir, RefitFoldFile(1)))
	again, err := r.Folds(dir, folds, res.Floor+1)
	if err != nil {
		t.Fatal(err)
	}
	after, _ := os.Stat(filepath.Join(dir, RefitFoldFile(1)))
	if !after.ModTime().Equal(before.ModTime()) || !reflect.DeepEqual(again.Final, res.Final) || !again.FinalFloorDiffers {
		t.Errorf("a second refit fitted again, or did not say the final forest keeps its own floor")
	}

	if _, err := r.Folds(t.TempDir(), Folds{Of: map[string]int{"one": 0}}, 1); err == nil {
		t.Error("a refit with a set in no fold ran")
	}
}

// A polygon set's curbs are those PolygonCurbs keeps of its polygon curbs
// and its streets its points'; a set whose curbs the labels give too is
// refused.
func TestLoadRefit_PolygonSets(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	points := filepath.Join(dir, "along.csv")
	line := [][2]float64{{-122, 38}, {-122.001, 38}}
	samples := []Sample{{Crop: "c1", ID: "osm:way:1", LengthM: 120, Line: line}, {Crop: "c2", ID: "osm:way:2", LengthM: 80, Lanes: "1", Line: line}}
	f, err := os.Create(points)
	if err != nil {
		t.Fatal(err)
	}
	if err := WriteSamples(f, samples); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	polygons := write("truth.csv", "crop,left_m,right_m,width_m,flag\nc1,20.0000,28.0000,8.0000,\nc2,10.0000,26.0000,16.0000,\n")
	labels := write("labels.csv", "run_id,crop,left_m,right_m\nagents,c1,19,29\n")
	spec := RefitSpec{Labels: labels, Sets: []RefitSet{
		{Name: "agents", Grid: "g1"},
		{Name: "poly", Grid: "g2", Curbs: polygons, Points: points},
	}, Caps: map[string]int{"poly": 600}}
	r, err := LoadRefit(spec, 1, 10)
	if err != nil {
		t.Fatal(err)
	}
	want := []LabeledSet{
		{Name: "agents", Grid: "g1", Curbs: map[string][2]float64{"c1": {19, 29}}},
		// c2 is 16 m on a street of one lane tagged: a junction.
		{Name: "poly", Grid: "g2", Curbs: map[string][2]float64{"c1": {20, 28}}, Cap: 600},
	}
	if !reflect.DeepEqual(r.Sets, want) {
		t.Errorf("sets %+v, want %+v", r.Sets, want)
	}
	if got := r.Streets["poly"]["c2"]; got != (CropStreet{Street: "osm:way:2", LengthM: 80}) {
		t.Errorf("c2's street %+v, want its point's", got)
	}
	spec.Labels = write("both.csv", "run_id,crop,left_m,right_m\nagents,c1,19,29\npoly,c1,19,29\n")
	if _, err := LoadRefit(spec, 1, 10); err == nil {
		t.Error("a set with curbs in the labels and polygons too was taken")
	}
}
