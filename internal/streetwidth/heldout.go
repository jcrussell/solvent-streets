package streetwidth

import (
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"strconv"

	"github.com/jcrussell/solvent-streets/internal/stats"
)

// How good a forest is, from readings of crops it was not fitted on: a
// forest fitted without a set reads that set's marked crops, and the
// readings are held against the marks.

// A HeldOut is one marked crop as a forest that never saw it read it.
type HeldOut struct {
	Crop string
	// Marked is the curb-to-curb width the crop was marked with.
	Marked float64
	// Reading is the forest's, when Read.
	Reading Reading
	Read    bool
}

// ReadMarked reads every marked crop of set with forest, in the grid's
// order: all of them, whatever the set's Cap.
func ReadMarked(forest Forest, set LabeledSet) ([]HeldOut, error) {
	var out []HeldOut
	var profiles []Profile
	flush := func() {
		readings, oks := readBatch(forest, profiles)
		from := len(out) - len(profiles)
		for i := range profiles {
			out[from+i].Reading, out[from+i].Read = readings[i], oks[i]
		}
		profiles = profiles[:0]
	}
	err := ReadGrid(set.Grid, func(crop string, p *Profile) error {
		curbs, marked := set.Curbs[crop]
		if !marked {
			return nil
		}
		out = append(out, HeldOut{Crop: crop, Marked: curbs[1] - curbs[0]})
		if profiles = append(profiles, *p); len(profiles) == readBatchSize {
			flush()
		}
		return nil
	})
	flush()
	return out, err
}

// heldOutHeader names the columns of a held-out readings CSV: the set and
// the mark before a readings CSV's.
var heldOutHeader = append([]string{"set", "marked_m"}, ReadingHeader...)

// WriteHeldOut writes every held-out reading beside its mark, the sets in
// the order of names.
func WriteHeldOut(w io.Writer, names []string, readings map[string][]HeldOut) error {
	cw := csv.NewWriter(w)
	_ = cw.Write(heldOutHeader) // cw.Error says if a write failed
	for _, name := range names {
		for _, h := range readings[name] {
			rec := ReadingRecord(h.Crop, h.Reading, h.Read)
			_ = cw.Write(append([]string{name, strconv.FormatFloat(h.Marked, 'f', 4, 64)}, rec...))
		}
	}
	cw.Flush()
	return cw.Error()
}

// HeldOutFloorShare is the share of held-out readings a forest's confidence
// floor leaves out: the fifth it was least sure of.
const HeldOutFloorShare = 20

// ConfidenceFloor is the confidence the least sure fifth of readings fall
// below.
func ConfidenceFloor(sets ...[]HeldOut) float64 {
	var conf []float64
	for _, set := range sets {
		for _, h := range set {
			if h.Read {
				conf = append(conf, h.Reading.Conf())
			}
		}
	}
	return percentile(conf, HeldOutFloorShare)
}

// A CropStreet says which street a crop is a point of.
type CropStreet struct {
	Street string
	// LengthM is the street's length.
	LengthM float64
}

// ReadCropStreets reads the streets of sets' crops, by set and crop: a CSV
// with columns set, crop, street and length_m.
func ReadCropStreets(r io.Reader) (map[string]map[string]CropStreet, error) {
	cr := csv.NewReader(r)
	header, err := cr.Read()
	if err != nil {
		return nil, err
	}
	var col [4]int
	for i, name := range []string{"set", "crop", "street", "length_m"} {
		if col[i] = slices.Index(header, name); col[i] < 0 {
			return nil, fmt.Errorf("no %s column", name)
		}
	}
	out := map[string]map[string]CropStreet{}
	for {
		rec, err := cr.Read()
		if errors.Is(err, io.EOF) {
			return out, nil
		}
		if err != nil {
			return nil, err
		}
		length, err := strconv.ParseFloat(rec[col[3]], 64)
		if err != nil {
			return nil, fmt.Errorf("crop %s of %s: length %q", rec[col[1]], rec[col[0]], rec[col[3]])
		}
		if out[rec[col[0]]] == nil {
			out[rec[col[0]]] = map[string]CropStreet{}
		}
		out[rec[col[0]]][rec[col[1]]] = CropStreet{Street: rec[col[2]], LengthM: length}
	}
}

// minStreetMarks is the fewest marked crops a street is scored on.
const minStreetMarks = 3

// A SetScore holds a set's held-out readings against its marks.
type SetScore struct {
	Set string
	// Marked crops, those of them read, and those read at or above the floor.
	Marked, Read, Kept int
	// CropLean is the mean of reading less mark over the kept crops, and
	// CropOff the mean of its size, in meters.
	CropLean, CropOff float64
	// Streets is how many streets were scored: those with minStreetMarks
	// marked crops and a kept reading. A street's reading is the median of
	// its kept crops and its mark the mean of its marked ones.
	Streets int
	// StreetLean and StreetOff are CropLean and CropOff by street.
	StreetLean, StreetOff float64
	// Area is the scored streets' read area over their marked area, each
	// street's width times its length.
	Area float64

	// The scored streets' readings and marks, for the pooled figures.
	read, marked, length []float64
}

// A HeldOutScore is the score of every set and of all together.
type HeldOutScore struct {
	Floor float64
	Sets  []SetScore
	// Crop figures over every set's kept crops.
	Marked, Read, Kept int
	CropLean, CropOff  float64
	// Street figures over every scored street: StreetR is the correlation
	// of reading and mark, Area the pooled area ratio, and AreaSpread the
	// standard deviation of the sets' own ratios.
	Streets               int
	StreetLean, StreetOff float64
	StreetR               float64
	Area, AreaSpread      float64
}

// ScoreHeldOut scores each set's held-out readings, keeping those at or
// above floor. streets, which may be nil, names the streets of a set's
// crops; a set without them has no street figures.
func ScoreHeldOut(names []string, readings map[string][]HeldOut, floor float64, streets map[string]map[string]CropStreet) HeldOutScore {
	score := HeldOutScore{Floor: floor}
	var cropDiff, streetRead, streetMarked, streetLength, areas []float64
	for _, name := range names {
		s, diff := scoreSet(name, readings[name], floor, streets[name])
		cropDiff = append(cropDiff, diff...)
		if s.Streets > 0 {
			areas = append(areas, s.Area)
			streetRead, streetMarked, streetLength = append(streetRead, s.read...), append(streetMarked, s.marked...), append(streetLength, s.length...)
		}
		score.Marked, score.Read, score.Kept = score.Marked+s.Marked, score.Read+s.Read, score.Kept+s.Kept
		score.Sets = append(score.Sets, s)
	}
	score.CropLean, score.CropOff = stats.Mean(cropDiff), meanAbs(cropDiff)
	if score.Streets = len(streetRead); score.Streets > 0 {
		d := differences(streetRead, streetMarked)
		score.StreetLean, score.StreetOff = stats.Mean(d), meanAbs(d)
		score.StreetR = correlation(streetRead, streetMarked)
		score.Area, score.AreaSpread = areaRatio(streetRead, streetMarked, streetLength), stddev(areas)
	}
	return score
}

// scoreSet scores one set's held-out readings and returns, with the score,
// each kept crop's reading less its mark.
func scoreSet(name string, held []HeldOut, floor float64, streets map[string]CropStreet) (SetScore, []float64) {
	s := SetScore{Set: name}
	type street struct {
		marks, kept []float64
		length      float64
	}
	byStreet := map[string]*street{}
	var order []string
	var diff []float64
	for _, h := range held {
		s.Marked++
		var st *street
		if cs, ok := streets[h.Crop]; ok {
			if st = byStreet[cs.Street]; st == nil {
				st = &street{length: cs.LengthM}
				byStreet[cs.Street] = st
				order = append(order, cs.Street)
			}
			st.marks = append(st.marks, h.Marked)
		}
		if !h.Read {
			continue
		}
		s.Read++
		if h.Reading.Conf() < floor {
			continue
		}
		s.Kept++
		diff = append(diff, h.Reading.Width()-h.Marked)
		if st != nil {
			st.kept = append(st.kept, h.Reading.Width())
		}
	}
	s.CropLean, s.CropOff = stats.Mean(diff), meanAbs(diff)
	for _, id := range order {
		st := byStreet[id]
		if len(st.marks) < minStreetMarks || len(st.kept) == 0 {
			continue
		}
		s.read, s.marked, s.length = append(s.read, median(st.kept)), append(s.marked, stats.Mean(st.marks)), append(s.length, st.length)
	}
	if s.Streets = len(s.read); s.Streets > 0 {
		d := differences(s.read, s.marked)
		s.StreetLean, s.StreetOff, s.Area = stats.Mean(d), meanAbs(d), areaRatio(s.read, s.marked, s.length)
	}
	return s, diff
}

func differences(a, b []float64) []float64 {
	d := make([]float64, len(a))
	for i := range a {
		d[i] = a[i] - b[i]
	}
	return d
}

func meanAbs(v []float64) float64 {
	abs := make([]float64, len(v))
	for i, x := range v {
		abs[i] = math.Abs(x)
	}
	return stats.Mean(abs)
}

func areaRatio(read, marked, length []float64) float64 {
	var r, m float64
	for i := range read {
		r, m = r+read[i]*length[i], m+marked[i]*length[i]
	}
	return r / m
}

func correlation(a, b []float64) float64 {
	ma, mb := stats.Mean(a), stats.Mean(b)
	var ab, aa, bb float64
	for i := range a {
		ab += (a[i] - ma) * (b[i] - mb)
		aa += (a[i] - ma) * (a[i] - ma)
		bb += (b[i] - mb) * (b[i] - mb)
	}
	return ab / math.Sqrt(aa*bb)
}

// Write writes the score as a table, a set a row. It does not report a
// failed write: w is a report's file, whose Close does.
func (s HeldOutScore) Write(w io.Writer) {
	p := func(format string, args ...any) { _, _ = fmt.Fprintf(w, format, args...) } // a report; the caller's writer says if it failed
	p("Held-out readings, kept at confidence %.4f or more.\n\n", s.Floor)
	p("%-44s %6s %6s %6s %7s %6s %7s %7s %6s %6s\n", "set", "marked", "read", "kept", "lean", "off", "streets", "lean", "off", "area")
	row := func(name string, marked, read, kept int, lean, off float64, streets int, slean, soff, area float64) {
		p("%-44s %6d %6d %6d %+7.2f %6.2f", name, marked, read, kept, lean, off)
		if streets > 0 {
			p(" %7d %+7.2f %6.2f %6.3f", streets, slean, soff, area)
		}
		p("\n")
	}
	for _, set := range s.Sets {
		row(set.Set, set.Marked, set.Read, set.Kept, set.CropLean, set.CropOff, set.Streets, set.StreetLean, set.StreetOff, set.Area)
	}
	row("all", s.Marked, s.Read, s.Kept, s.CropLean, s.CropOff, s.Streets, s.StreetLean, s.StreetOff, s.Area)
	if s.Streets > 0 {
		p("\nStreets: correlation of reading and mark %.3f; the sets' area ratios spread %.3f (one standard deviation).\n", s.StreetR, s.AreaSpread)
	}
	p("Lean and off are reading less mark and its size, in meters: by crop, then by street.\n")
}
