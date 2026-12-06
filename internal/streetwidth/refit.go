package streetwidth

import (
	"cmp"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"

	"github.com/jcrussell/solvent-streets/internal/fsutil"
)

// Fitting the reader's forest again ('pvmt widths fit', docs/widths.md):
// the sets of marked crops it is fitted on, a fit of them all, and a fit
// without each fold of them that reads the fold's crops as a forest that
// never saw them, which scores the recipe and gives the confidence floor.

// A RefitSpec names what a refit is fitted on.
type RefitSpec struct {
	// Labels is a CSV of marked curbs (ReadCurbs); empty for none.
	Labels string
	// Sets are the sets, in the order they are fitted and reported in.
	Sets []RefitSet
	// Caps, Weights and Holdouts are by set: the most crops to take
	// (LabeledSet.Cap), what a row counts for (1 for a set not named), and
	// the sets left out of every fit.
	Caps     map[string]int
	Weights  map[string]float64
	Holdouts []string
	// Streets is a CSV of the street of each set's crops (ReadCropStreets),
	// for a report's figures by street; empty for none.
	Streets string
}

// A RefitSet is one set of marked crops: its name, the grid directory of
// its crops (ReadGrid) and, for a set whose curbs are a city's pavement
// polygons, the polygon curbs 'pvmt widths polygons' wrote (Curbs) of the
// points file it measured (Points). Any other set's curbs are its rows of
// the labels.
type RefitSet struct {
	Name, Grid    string
	Curbs, Points string
}

// A Refit fits a reader's forest on marked crops.
type Refit struct {
	Sets []LabeledSet
	// Weight is what a row of a set counts for, by set; 1 for one not in it.
	Weight map[string]float64
	// Holdout are the sets left out of every fit; they are only read.
	Holdout map[string]bool
	// Streets are the streets of the sets' crops, by set and crop.
	Streets map[string]map[string]CropStreet
	// Seed draws a capped set's crops and the rows held out to stop a fit.
	Seed     uint64
	MaxTrees int
	// Log, when not nil, is told how the fit is going.
	Log func(format string, args ...any)

	rows []TrainingSet
}

// LoadRefit reads the files spec names into a refit of seed and at most
// maxTrees trees. A polygon set keeps the crops PolygonCurbs keeps and takes
// its streets from its points; a set with curbs in the labels may not be a
// polygon set too.
func LoadRefit(spec RefitSpec, seed uint64, maxTrees int) (*Refit, error) {
	labels := map[string]map[string][2]float64{}
	if spec.Labels != "" {
		var err error
		if labels, err = readFile(spec.Labels, ReadCurbs); err != nil {
			return nil, err
		}
	}
	streets := map[string]map[string]CropStreet{}
	if spec.Streets != "" {
		var err error
		if streets, err = readFile(spec.Streets, ReadCropStreets); err != nil {
			return nil, err
		}
	}
	r := &Refit{Weight: spec.Weights, Holdout: map[string]bool{}, Streets: streets, Seed: seed, MaxTrees: maxTrees}
	for _, name := range spec.Holdouts {
		r.Holdout[name] = true
	}
	for _, set := range spec.Sets {
		curbs := labels[set.Name]
		if set.Curbs != "" {
			if len(curbs) > 0 {
				return nil, fmt.Errorf("%s has marked curbs for run %q, whose curbs are its polygons'", spec.Labels, set.Name)
			}
			var err error
			if curbs, err = polygonSet(set, r.Streets); err != nil {
				return nil, err
			}
		}
		if len(curbs) == 0 {
			return nil, fmt.Errorf("no marked curbs for run %q", set.Name)
		}
		r.Sets = append(r.Sets, LabeledSet{Name: set.Name, Grid: set.Grid, Curbs: curbs, Cap: spec.Caps[set.Name]})
	}
	return r, nil
}

// polygonSet reads the marked curbs of a set of polygon curbs, and puts the
// streets of its crops in streets.
func polygonSet(set RefitSet, streets map[string]map[string]CropStreet) (map[string][2]float64, error) {
	truths, err := readFile(set.Curbs, ReadPolygonCurbs)
	if err != nil {
		return nil, err
	}
	points, err := LoadSamples(set.Points)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", set.Points, err)
	}
	streets[set.Name] = PolygonStreets(points)
	return PolygonCurbs(truths, points), nil
}

// Load reads every set's rows from its grid, and returns them in the sets'
// order.
func (r *Refit) Load() ([]TrainingSet, error) {
	rows, err := LoadTrainingSets(r.Sets, r.Seed)
	if err != nil {
		return nil, err
	}
	r.rows = rows
	return rows, nil
}

// Fit fits a forest on the rows Load read of every set but those of without
// and the held-out ones. Its confidence floor is left zero.
func (r *Refit) Fit(without map[string]bool) (Forest, error) {
	if r.rows == nil {
		if _, err := r.Load(); err != nil {
			return Forest{}, err
		}
	}
	var parts []FitPart
	for _, s := range r.rows {
		if without[s.Name] || r.Holdout[s.Name] {
			continue
		}
		w, ok := r.Weight[s.Name]
		if !ok {
			w = 1
		}
		parts = append(parts, FitPart{X: s.X, Y: s.Y, Weight: w})
	}
	o := DefaultFit()
	o.Seed, o.MaxTrees = r.Seed, r.MaxTrees
	if r.Log != nil {
		o.Log = func(format string, args ...any) { r.Log("  "+format, args...) }
	}
	return Fit(ReaderFeatures(), parts, o)
}

// Folds are each set's fold, and whether the confidence floor is taken from
// its held-out readings.
type Folds struct {
	Of    map[string]int
	Floor map[string]bool
	// Path is the file the folds were read from, to name in an error.
	Path string
}

// ReadFolds reads a CSV of each set's fold, with columns set, fold and
// floor (1 for a set the floor is taken from).
func ReadFolds(path string) (Folds, error) {
	folds, err := readFile(path, readFolds)
	folds.Path = path
	return folds, err
}

func readFolds(r io.Reader) (Folds, error) {
	recs, err := csv.NewReader(r).ReadAll()
	if err != nil {
		return Folds{}, err
	}
	if len(recs) == 0 || !slices.Equal(recs[0], []string{"set", "fold", "floor"}) {
		return Folds{}, errors.New("want the columns set, fold and floor")
	}
	f := Folds{Of: map[string]int{}, Floor: map[string]bool{}}
	for _, rec := range recs[1:] {
		n, err := strconv.Atoi(rec[1])
		if err != nil || n < 0 {
			return Folds{}, fmt.Errorf("set %s: fold %q", rec[0], rec[1])
		}
		f.Of[rec[0]], f.Floor[rec[0]] = n, rec[2] == "1"
	}
	return f, nil
}

// The files of a refit's directory.
const (
	RefitForestFile  = "forest.json"
	RefitReportFile  = "report.txt"
	RefitHeldOutFile = "heldout.csv"
)

// RefitFoldFile is the forest fitted without one fold.
func RefitFoldFile(fold int) string { return fmt.Sprintf("forest-fold%d.json", fold) }

// A FoldsResult is what a refit by folds found.
type FoldsResult struct {
	// Score is the held-out readings against the marks, at Floor.
	Score HeldOutScore
	Floor float64
	// Final is the forest of every set. A forest that was in the directory
	// already keeps its own floor, which FinalFloorDiffers says differs
	// from Floor.
	Final             Forest
	FinalFloorDiffers bool
}

// Folds fits, into dir, a forest without each fold's sets and reads their
// marked crops with it, so every set is read by a forest that never saw
// it; scores the readings, with the streets of the sets' crops where
// r.Streets has them; and fits the final forest of every set. floor is the
// confidence floor, or when not positive the one the held-out readings of
// folds' floor sets give (ConfidenceFloor); it is written into the final
// forest and into each fold's that has none, which can then read a city of
// its fold as one that never saw it ('pvmt widths measure --model').
//
// A forest already in dir is read and not fitted again, so a refit that was
// stopped goes on where it stopped. dir holds the forests, the held-out
// readings and the report when it returns.
func (r *Refit) Folds(dir string, folds Folds, floor float64) (FoldsResult, error) {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return FoldsResult{}, err
	}
	readings, err := r.heldOut(dir, folds)
	if err != nil {
		return FoldsResult{}, err
	}
	// The sets in the order they were given, not the folds'.
	var names []string
	var floorReadings [][]HeldOut
	for _, set := range r.Sets {
		if _, ok := readings[set.Name]; !ok {
			continue
		}
		names = append(names, set.Name)
		if folds.Floor[set.Name] {
			floorReadings = append(floorReadings, readings[set.Name])
		}
	}
	if !(floor > 0) {
		if len(floorReadings) == 0 {
			return FoldsResult{}, errors.New("the folds mark no set to take the confidence floor from, and no floor was given")
		}
		floor = ConfidenceFloor(floorReadings...)
	}
	res := FoldsResult{Score: ScoreHeldOut(names, readings, floor, r.Streets), Floor: floor}
	if err := fsutil.WriteFileFunc(filepath.Join(dir, RefitHeldOutFile), resultPerm, func(w io.Writer) error {
		return WriteHeldOut(w, names, readings)
	}); err != nil {
		return res, err
	}
	if err := fsutil.WriteFileFunc(filepath.Join(dir, RefitReportFile), resultPerm, func(w io.Writer) error {
		res.Score.Write(w)
		return nil
	}); err != nil {
		return res, err
	}
	if err := floorFolds(dir, floor); err != nil {
		return res, err
	}
	if res.Final, err = r.forestIn(filepath.Join(dir, RefitForestFile), "every set", nil, floor); err != nil {
		return res, err
	}
	res.FinalFloorDiffers = math.Abs(res.Final.ConfFloor-floor) > 1e-9
	return res, nil
}

// heldOut fits, for each fold, a forest without the fold's sets, and
// returns each set's marked crops as the forest that never saw it read them.
func (r *Refit) heldOut(dir string, of Folds) (map[string][]HeldOut, error) {
	foldOf := of.Of
	var folds []int
	for _, set := range r.Sets {
		fold, ok := foldOf[set.Name]
		if !ok {
			return nil, fmt.Errorf("%s: no fold for the set %q", cmp.Or(of.Path, "the folds"), set.Name)
		}
		if !slices.Contains(folds, fold) {
			folds = append(folds, fold)
		}
	}
	slices.Sort(folds)
	readings := map[string][]HeldOut{}
	for _, fold := range folds {
		without := r.setsOf(foldOf, fold)
		forest, err := r.forestIn(filepath.Join(dir, RefitFoldFile(fold)), fmt.Sprintf("fold %d", fold), without, 0)
		if err != nil {
			return nil, err
		}
		for _, set := range r.Sets {
			if !without[set.Name] {
				continue
			}
			held, err := ReadMarked(forest, set)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", set.Name, err)
			}
			readings[set.Name] = held
		}
	}
	return readings, nil
}

// setsOf are the sets of one fold.
func (r *Refit) setsOf(foldOf map[string]int, fold int) map[string]bool {
	sets := map[string]bool{}
	for _, set := range r.Sets {
		if foldOf[set.Name] == fold {
			sets[set.Name] = true
		}
	}
	return sets
}

// floorFolds writes floor into the fold forests in dir that have none.
func floorFolds(dir string, floor float64) error {
	paths, err := filepath.Glob(filepath.Join(dir, "forest-fold*.json"))
	if err != nil {
		return err
	}
	for _, path := range paths {
		forest, err := ReadForestFile(path)
		if err != nil {
			return err
		}
		if forest.ConfFloor > 0 {
			continue
		}
		forest.ConfFloor = floor
		if err := WriteForestFile(path, forest); err != nil {
			return err
		}
	}
	return nil
}

// forestIn returns the forest at path, fitting it without the sets of
// without, with floor, and writing it there when there is none yet. what
// names it in the log.
func (r *Refit) forestIn(path, what string, without map[string]bool, floor float64) (Forest, error) {
	say := r.Log
	if say == nil {
		say = func(string, ...any) {}
	}
	forest, err := ReadForestFile(path)
	if err == nil {
		say("%s: %s is there already; not fitted again", what, path)
		return forest, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return Forest{}, err
	}
	say("%s:", what)
	if forest, err = r.Fit(without); err != nil {
		return Forest{}, err
	}
	forest.ConfFloor = floor
	return forest, WriteForestFile(path, forest)
}

// ReadForestFile reads the forest JSON at path.
func ReadForestFile(path string) (Forest, error) {
	return readFile(path, ReadForest)
}

// WriteForestFile writes forest as JSON to path, whole or not at all.
func WriteForestFile(path string, forest Forest) error {
	return fsutil.WriteFileFunc(path, resultPerm, func(w io.Writer) error { return WriteForest(w, forest) })
}
