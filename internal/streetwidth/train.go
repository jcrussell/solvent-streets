package streetwidth

import (
	"encoding/csv"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"math"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
)

// The rows a reader's forest is fitted on. A crop whose curbs a measurer
// marked gives, for each side, one row per column going outward from the
// mapped line: the features Read scores the column by (ReaderFeatures), and
// whether the column lies inside the marked curb. Every column within
// trainNearMeters of the curb is a row, since that is where the forest has
// to tell pavement from what lies beyond it; of the columns further off,
// which are many and easy, every trainFarKeep-th.
const (
	trainNearMeters = 4.0
	trainFarKeep    = 3
	// trainMinMeters is the least distance from the line a marked curb may
	// lie for its side to be used: nearer, the line is not on the street
	// the measurer marked.
	trainMinMeters = 0.5
)

// A TrainingRow is one column of one side of a labeled crop.
type TrainingRow struct {
	// Side is 0 for the left of the line and 1 for the right; Column counts
	// outward from the line in cells.
	Side, Column int
	// Features are the column's row, in ReaderFeatures order.
	Features []float64
	// Inside is whether the column lies inside the marked curb.
	Inside bool
}

// TrainingRows returns the rows of the crop named crop, whose profile is p
// and whose curbs were marked at left and right, in ruler meters. It
// reports false where Read would read nothing: the mapped line misses the
// crop's middle. Which far columns are kept turns on the crop's name, so the
// same crop gives the same rows every time.
func TrainingRows(crop string, p Profile, left, right float64) ([]TrainingRow, bool) {
	sides, x0, ok := readerRows(p)
	if !ok {
		return nil, false
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(crop)) // a hash's Write does not fail
	phase := int(h.Sum32() % trainFarKeep)

	var rows []TrainingRow
	for side, curb := range [2]float64{x0 - left, right - x0} {
		if curb <= trainMinMeters {
			continue
		}
		for k, row := range sides[side] {
			if row[validColumn] <= 0 { // the column is outside the crop
				continue
			}
			at := float64(k) * ProfileCellMeters
			if math.Abs(at-curb) < trainNearMeters || k%trainFarKeep == phase {
				rows = append(rows, TrainingRow{Side: side, Column: k, Features: row, Inside: at < curb})
			}
		}
	}
	return rows, true
}

// A LabeledSet is the crops of one grid directory that a measurer marked
// the curbs of.
type LabeledSet struct {
	// Name says whose readings of which crops these are: a run of the
	// labels.
	Name string
	// Grid is the grid directory of the crops (see ReadGrid).
	Grid string
	// Curbs are the marked left and right curbs, in ruler meters, by crop.
	Curbs map[string][2]float64
	// Cap, when positive, is the most crops to take, drawn by seed: for a
	// set so large that it would outweigh every other.
	Cap int
}

// A TrainingSet is the fitting rows of one LabeledSet.
type TrainingSet struct {
	Name string
	// Crops is how many crops gave rows.
	Crops int
	// X holds the rows one after another, each of ReaderFeatures; Y is 1
	// where a row's column is inside the marked curb.
	X []float32
	Y []uint8
}

// Rows is how many rows the set has.
func (s TrainingSet) Rows() int { return len(s.Y) }

// LoadTrainingSets returns the fitting rows of sets: the TrainingRows of
// every marked crop of each, or of the crops drawn by seed for a set with a
// Cap.
func LoadTrainingSets(sets []LabeledSet, seed uint64) ([]TrainingSet, error) {
	out := make([]TrainingSet, len(sets))
	for i, set := range sets {
		ts, err := loadTrainingSet(set, seed)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", set.Name, err)
		}
		out[i] = ts
	}
	return out, nil
}

func loadTrainingSet(set LabeledSet, seed uint64) (TrainingSet, error) {
	take, capped, err := cappedCrops(set, seed)
	if err != nil {
		return TrainingSet{}, err
	}
	ts := TrainingSet{Name: set.Name}
	err = ReadGrid(set.Grid, func(crop string, p *Profile) error {
		curbs, marked := set.Curbs[crop]
		if !marked || (capped && !take[crop]) {
			return nil
		}
		rows, ok := TrainingRows(crop, *p, curbs[0], curbs[1])
		if !ok || len(rows) == 0 {
			return nil
		}
		for _, r := range rows {
			for _, v := range r.Features {
				ts.X = append(ts.X, float32(v))
			}
			inside := uint8(0)
			if r.Inside {
				inside = 1
			}
			ts.Y = append(ts.Y, inside)
		}
		ts.Crops++
		return nil
	})
	return ts, err
}

// cappedCrops returns the crops to take of a set with a Cap its marked
// crops exceed, drawn by seed from those of them the grid holds. It reports
// false for a set every marked crop of which is taken.
func cappedCrops(set LabeledSet, seed uint64) (take map[string]bool, capped bool, err error) {
	if set.Cap <= 0 || len(set.Curbs) <= set.Cap {
		return nil, false, nil
	}
	var marked []string
	err = ReadGrid(set.Grid, func(crop string, _ *Profile) error {
		if _, ok := set.Curbs[crop]; ok {
			marked = append(marked, crop)
		}
		return nil
	})
	if err != nil {
		return nil, false, err
	}
	slices.Sort(marked)
	rng := rand.New(rand.NewPCG(seed, 0)) //nolint:gosec // a reproducible draw, not a secret
	rng.Shuffle(len(marked), func(i, j int) { marked[i], marked[j] = marked[j], marked[i] })
	take = map[string]bool{}
	for _, crop := range marked[:min(set.Cap, len(marked))] {
		take[crop] = true
	}
	return take, true, nil
}

// ReadCurbs reads the marked curbs of a labels table by run and crop: a CSV
// with columns run_id, crop, left_m and right_m. A row without both curbs,
// a crop the measurer could not read, is skipped.
func ReadCurbs(r io.Reader) (map[string]map[string][2]float64, error) {
	cr := csv.NewReader(r)
	header, err := cr.Read()
	if err != nil {
		return nil, err
	}
	var col [4]int
	for i, name := range []string{"run_id", "crop", "left_m", "right_m"} {
		if col[i] = slices.Index(header, name); col[i] < 0 {
			return nil, fmt.Errorf("labels: no %s column", name)
		}
	}
	out := map[string]map[string][2]float64{}
	for {
		rec, err := cr.Read()
		if errors.Is(err, io.EOF) {
			return out, nil
		}
		if err != nil {
			return nil, err
		}
		left, lerr := strconv.ParseFloat(strings.TrimSpace(rec[col[2]]), 64)
		right, rerr := strconv.ParseFloat(strings.TrimSpace(rec[col[3]]), 64)
		if lerr != nil || rerr != nil {
			continue
		}
		run := rec[col[0]]
		if out[run] == nil {
			out[run] = map[string][2]float64{}
		}
		out[run][rec[col[1]]] = [2]float64{left, right}
	}
}
