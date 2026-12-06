package streetwidth

import (
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"strconv"
	"strings"
)

// ReadReadings reads a readings CSV (see ReadingHeader) into the readings of
// the crops that were read, by crop name.
func ReadReadings(r io.Reader) (map[string]Reading, error) {
	recs, err := csv.NewReader(r).ReadAll()
	if err != nil {
		return nil, err
	}
	if len(recs) == 0 || !slices.Equal(recs[0], ReadingHeader) {
		return nil, errors.New("readings: unexpected header")
	}
	out := make(map[string]Reading, len(recs)-1)
	for _, rec := range recs[1:] {
		if rec[1] == "" {
			continue // not read
		}
		var v [6]float64
		for _, i := range []int{1, 2, 4, 5} {
			if v[i], err = strconv.ParseFloat(rec[i], 64); err != nil {
				return nil, fmt.Errorf("readings: crop %s: %w", rec[0], err)
			}
		}
		out[rec[0]] = Reading{Left: v[1], Right: v[2], LeftConf: v[4], RightConf: v[5]}
	}
	return out, nil
}

// A StreetWidth is the width read for one street segment from the crops
// along it.
type StreetWidth struct {
	// Width is NaN when no crop of the segment was read with confidence:
	// the reader abstains.
	Width float64
	// Windows is how many of the segment's crops were read at all, Kept how
	// many with a confidence of at least the floor.
	Windows, Kept int
}

// StreetWidths gives each segment of samples a width from the readings of
// its crops whose confidence (see Reading.Conf) is at least floor: their
// widths' median, since the crops along a segment are many and a few of
// them are of a junction or a hidden curb.
func StreetWidths(samples []Sample, readings map[string]Reading, floor float64) map[string]StreetWidth {
	kept := map[string][]float64{}
	out := map[string]StreetWidth{}
	for _, s := range samples {
		w := out[s.ID]
		if r, ok := readings[s.Crop]; ok {
			w.Windows++
			if r.Conf() >= floor {
				w.Kept++
				kept[s.ID] = append(kept[s.ID], r.Width())
			}
		}
		out[s.ID] = w
	}
	for id, w := range out {
		w.Width = math.NaN()
		if len(kept[id]) > 0 {
			w.Width = median(kept[id])
		}
		out[id] = w
	}
	return out
}

// ReadPopulation reads the CSV WritePopulation writes.
func ReadPopulation(r io.Reader) ([]Candidate, error) {
	recs, err := csv.NewReader(r).ReadAll()
	if err != nil {
		return nil, err
	}
	if len(recs) == 0 || !slices.Equal(recs[0], populationHeader) {
		return nil, errors.New("population: unexpected header")
	}
	out := make([]Candidate, 0, len(recs)-1)
	for _, rec := range recs[1:] {
		c := Candidate{ID: rec[0], City: rec[1], Class: rec[2], Name: rec[3], Lanes: rec[5], Oneway: rec[6], WidthTag: rec[7], Drawn: rec[12] == "1"}
		for _, f := range []struct {
			to *float64
			s  string
		}{{&c.LengthM, rec[4]}, {&c.InferWidthM, rec[8]}, {&c.Lon, rec[10]}, {&c.Lat, rec[11]}} {
			if *f.to, err = strconv.ParseFloat(f.s, 64); err != nil {
				return nil, fmt.Errorf("population: street %s: %w", c.ID, err)
			}
		}
		if c.Junctions, err = strconv.Atoi(rec[9]); err != nil {
			return nil, fmt.Errorf("population: street %s: %w", c.ID, err)
		}
		out = append(out, c)
	}
	return out, nil
}

// WriteFullWidths writes the widths of a city read all along every street,
// one row per candidate street in population's order, as 'pvmt attributes
// import width' takes them: the width column, in meters, is empty where the
// reader abstains. It returns how many streets have a width and the share of
// the candidates' length they are.
func WriteFullWidths(w io.Writer, population []Candidate, widths map[string]StreetWidth) (read int, lengthShare float64, err error) {
	cw := csv.NewWriter(w)
	if err := cw.Write(fullWidthHeader); err != nil {
		return 0, 0, err
	}
	var total, readLength float64
	for _, c := range population {
		sw := widths[c.ID]
		width := ""
		total += c.LengthM
		if sw.Kept > 0 {
			width = strconv.FormatFloat(sw.Width, 'f', 2, 64)
			read++
			readLength += c.LengthM
		}
		if err := cw.Write(fullWidthRecord(c, width, sw)); err != nil {
			return 0, 0, err
		}
	}
	cw.Flush()
	if total > 0 {
		lengthShare = readLength / total
	}
	return read, lengthShare, cw.Error()
}

// shareLength sets in stands the meters of street each of streets, the read
// streets of one class, stands for, of the class's length. As Draw takes a
// segment at least as long as its step, a street longer than an equal share
// stands for itself, as often as that makes another street longer than the
// share that is left; the others share what is left equally.
func shareLength(stands map[string]float64, length float64, streets []Sample) {
	left, n := length, len(streets)
	own := map[string]bool{}
	for changed := true; changed && n > 0; {
		changed = false
		for _, s := range streets {
			if !own[s.ID] && n > 0 && s.LengthM > left/float64(n) {
				own[s.ID], changed = true, true
				stands[s.ID] = s.LengthM
				left -= s.LengthM
				n--
			}
		}
	}
	for _, s := range streets {
		if !own[s.ID] {
			stands[s.ID] = left / float64(n)
		}
	}
}

// WriteSampleWidths writes the widths of a city's sampled streets, one row
// per sampled street in the order samples first names them. represents is
// the meters of street a read street stands for where pvmt takes the city's
// class mean: the candidate length of its class in the city, shared equally
// among the sampled streets of that class that were read. The sample is
// drawn in proportion to length (Draw), so the read streets of a class stand
// for the same length each, but for a street longer than that share, which
// Draw takes outright: it stands for its own length and the others share
// what is left. Sharing among the streets read, not drawn, spreads the
// streets the reader could not read over the ones it could, as if they were
// like them. width and represents are empty where the reader abstains.
//
// The streets of harvest follow, with basis BasisHarvest: streets outside the
// sample that the imagery fetched for it also shows, each with at least
// harvest.MinKept points read. They are no part of the sample and stand for
// nothing beyond themselves, so they have no represents. It returns how many
// streets were sampled, how many of them read, and how many harvested.
func WriteSampleWidths(w io.Writer, samples []Sample, population []Candidate, widths map[string]StreetWidth, harvest Harvest) (streets, read, harvested int, err error) {
	type group struct{ city, class string }
	length := map[group]float64{}
	for _, c := range population {
		length[group{c.City, c.Class}] += c.LengthM
	}
	var order []Sample
	seen := map[string]bool{}
	readOf := map[group][]Sample{}
	for _, s := range samples {
		if seen[s.ID] {
			continue
		}
		seen[s.ID] = true
		order = append(order, s)
		if widths[s.ID].Kept > 0 {
			g := group{s.City, s.Class}
			readOf[g] = append(readOf[g], s)
		}
	}
	stands := map[string]float64{}
	for g, streets := range readOf {
		shareLength(stands, length[g], streets)
	}
	cw := csv.NewWriter(w)
	if err := cw.Write(sampleWidthHeader); err != nil {
		return 0, 0, 0, err
	}
	for _, s := range order {
		width, represents := "", ""
		if sw := widths[s.ID]; sw.Kept > 0 {
			width = strconv.FormatFloat(sw.Width, 'f', 2, 64)
			represents = strconv.FormatFloat(stands[s.ID], 'f', 1, 64)
			read++
		}
		if err := cw.Write(sampleWidthRecord(s, width, represents, BasisSample)); err != nil {
			return 0, 0, 0, err
		}
	}
	for _, s := range harvest.Samples {
		sw := harvest.Widths[s.ID]
		if seen[s.ID] || sw.Kept < max(harvest.MinKept, 1) {
			continue
		}
		seen[s.ID] = true
		if err := cw.Write(sampleWidthRecord(s, strconv.FormatFloat(sw.Width, 'f', 2, 64), "", BasisHarvest)); err != nil {
			return 0, 0, 0, err
		}
		harvested++
	}
	cw.Flush()
	return len(order), read, harvested, cw.Error()
}

// Harvest is the streets outside a sample read from the imagery fetched for
// it: their points, the widths StreetWidths gives them, and the fewest
// points read with confidence a street must have to be written.
type Harvest struct {
	Samples []Sample
	Widths  map[string]StreetWidth
	MinKept int
}

// MaxPlausibleWidth is the widest reading taken as it is from a street whose
// tags say it is narrow: one-way, of one to three lanes, or residential with
// no lanes tag. In a review of the readings over it, such streets were
// graded land, a parking aisle, the other carriageway or a curve across the
// crop; the wide readings that were right were all of streets tagged four
// lanes or more, or of two-way secondary and primary streets.
const MaxPlausibleWidth = 25.0

// ImplausiblyWide reports whether a street of class, oneway and lanes tags
// read at width is one MaxPlausibleWidth leaves unread.
func ImplausiblyWide(class, oneway, lanes string, width float64) bool {
	if width <= MaxPlausibleWidth {
		return false
	}
	n, err := strconv.Atoi(strings.TrimSpace(strings.Split(lanes, ";")[0]))
	switch {
	case oneway == "yes":
		return true
	case err == nil:
		return n >= 1 && n <= 3
	default:
		return class == "residential"
	}
}

// GateWide leaves unread each street of widths whose reading ImplausiblyWide
// rejects, its tags given by tags, and returns how many it left unread.
func GateWide(widths map[string]StreetWidth, tags func(id string) (class, oneway, lanes string, ok bool)) int {
	n := 0
	for id, w := range widths {
		if w.Kept == 0 {
			continue
		}
		if class, oneway, lanes, ok := tags(id); ok && ImplausiblyWide(class, oneway, lanes, w.Width) {
			w.Width, w.Kept = math.NaN(), 0
			widths[id] = w
			n++
		}
	}
	return n
}

// SampleTags is GateWide's tags of the streets of samples.
func SampleTags(samples []Sample) func(id string) (string, string, string, bool) {
	by := map[string]Sample{}
	for _, s := range samples {
		by[s.ID] = s
	}
	return func(id string) (string, string, string, bool) {
		s, ok := by[id]
		return s.Class, s.Oneway, s.Lanes, ok
	}
}
