package streetwidth

import (
	"math"
	"slices"
	"strconv"

	"github.com/jcrussell/solvent-streets/internal/stats"
)

// The mechanical width reader. It works on a Profile: the transects are
// lined up on the street's mapped line, each quarter-meter column across the
// street is summarized along the street, and going outward from the line on
// each side a Forest scores every column as still pavement or not. The curb
// is put where those scores change over.
//
// The forest is fitted by Fit ('pvmt widths fit') on the rows of crops whose
// curbs were marked (TrainingRows), which are these same features.

const (
	// readerReach is how many cells out from the line a side is read: 22 m.
	readerReach = 88
	// lineCell is the column the mapped line is moved to.
	lineCell = ProfileCells / 2
	// centerHalf is the half-width in cells of the strip around the line
	// taken as the street's own pavement: a meter either side.
	centerHalf = 4
)

// windowOffsets are the columns, relative to the one being scored and
// counted outward, whose statistics it is shown: two meters either way.
var windowOffsets = []int{-8, -6, -4, -3, -2, -1, 0, 1, 2, 3, 4, 6, 8}

// columnStats are the per-column statistics, in feature order: the names of
// the stat constants, which index columnValues.
var columnStats = [numColumnStats]string{
	"b_rel", "v_rel", "b_std", "like", "gcoh", "gabs", "q20", "q80",
	"nir", "red", "grn", "v_q80", "vegf", "darkf", "b_nv", "like_nv", "g_nv",
}

// The per-column statistics by their place in columnStats.
const (
	statBRel = iota
	statVRel
	statBStd
	statLike
	statGcoh
	statGabs
	statQ20
	statQ80
	statNIR
	statRed
	statGrn
	statVQ80
	statVegf
	statDarkf
	statBnv
	statLikeNv
	statGnv
	numColumnStats
)

// columnValues are a crop's per-column statistics, by the stat constants.
type columnValues [numColumnStats][ProfileCells]float64

// keepsNaN are the statistics of the visible ground alone, which stay NaN
// where nothing of a column is visible; the others read 0 there.
var keepsNaN = [numColumnStats]bool{statBnv: true, statLikeNv: true, statGnv: true}

// summaryFeatures follow the windows in a row: what lies between the line
// and the column, then the column's distance and the crop's own constants.
var summaryFeatures = []string{
	"cmax_b", "cmax_v", "cmin_like", "csum_unlike", "cmax_g", "cmax_std", "csum_veg",
	"csum_vegf", "csum_darkf", "cmax_bnv", "dist", "b0", "v0", "nr", "gr", "sharp",
	"other_minus_k", "other", "valid",
}

// lookFeatures follow the street's own: what lies past the column's window
// (2 to 6 m and 6 to 14 m out: street-like? visible ground street-like?
// vegetation? shadow?), how far the next street-like run starts, how much
// vegetation or shadow runs up to the column, and what lay 2 to 6 m behind
// it; then the other side of the street at the same distance (how
// street-like, how green, whether its street-like run has broken yet), where
// the other side first breaks, and the column's distance less that one.
var lookFeatures = []string{
	"ah1_like", "ah2_like", "ah1_lnv", "ah2_lnv", "ah1_veg", "ah2_veg", "ah1_dark", "next_run", "hid_run", "bh_like",
	"o_like", "o_veg", "o_cmin", "o_break", "o_sym",
}

// ReaderFeatures names the columns of a row the reader's forest scores, in
// the order a forest is fitted on them.
func ReaderFeatures() []string {
	names := baseFeatures()
	names = append(names, streetFeatures...)
	return append(names, lookFeatures...)
}

func baseFeatures() []string {
	var names []string
	for _, stat := range columnStats {
		for _, o := range windowOffsets {
			names = append(names, stat+"@"+itoa(o))
		}
	}
	return append(names, summaryFeatures...)
}

// validColumn is where in a row its "valid" feature is.
var validColumn = len(baseFeatureNames) - 1

// baseFeatureNames is baseFeatures, named once for the look features to
// find their columns by.
var baseFeatureNames = baseFeatures()

func itoa(n int) string {
	if n < 0 {
		return "-" + itoa(-n)
	}
	if n < 10 {
		return string(rune('0' + n))
	}
	return itoa(n/10) + string(rune('0'+n%10))
}

// A Reading is the reader's measurement of one crop.
type Reading struct {
	// Left and Right are the curbs in ruler meters, as a Measurement's.
	Left, Right float64
	// LeftConf and RightConf say how far each curb's place stands out from
	// the alternatives more than a meter away: the higher, the surer.
	LeftConf, RightConf float64
}

// ReadingHeader names the columns of a readings CSV, which ReadingRecord
// writes a row of and ReadReadings reads.
var ReadingHeader = []string{"crop", "left_m", "right_m", "width_m", "left_conf", "right_conf"}

// ReadingRecord is crop's row of a readings CSV: r to a tenth of a
// millimeter, or empty but for the crop's name when it was not read.
func ReadingRecord(crop string, r Reading, read bool) []string {
	if !read {
		return []string{crop, "", "", "", "", ""}
	}
	f := func(v float64) string { return strconv.FormatFloat(v, 'f', 4, 64) }
	return []string{crop, f(r.Left), f(r.Right), f(r.Width()), f(r.LeftConf), f(r.RightConf)}
}

// Width is the curb-to-curb width read.
func (r Reading) Width() float64 { return r.Right - r.Left }

// Conf is the confidence of the less sure curb.
func (r Reading) Conf() float64 { return min(r.LeftConf, r.RightConf) }

// Read measures p with forest f. It reports false when there is nothing to
// read: the mapped line does not run through the middle of the crop, the
// crop is of no imagery, or a side has no curb within the reader's reach
// (pavement out to the last column, or none at the line). The last column
// is the last one inside the crop: where the line is off the crop's middle
// a side's reach ends at the crop's edge, and pavement out to there is a
// curb the crop does not show.
func Read(f Forest, p Profile) (Reading, bool) {
	rows, x0, ok := readerRows(p)
	if !ok {
		return Reading{}, false
	}
	var r Reading
	for side := range 2 {
		var prob []float64
		for _, row := range rows[side] {
			if row[validColumn] <= 0 { // the column is outside the crop, and so is every one after it
				break
			}
			prob = append(prob, f.Prob(row))
		}
		d, conf, found := decodeEdge(prob)
		if !found {
			return Reading{}, false
		}
		if side == 0 {
			r.Left, r.LeftConf = x0-d, conf
		} else {
			r.Right, r.RightConf = x0+d, conf
		}
	}
	return r, true
}

// decodeEdge turns the still-pavement probabilities of a side's columns,
// going outward, into the curb's distance from the line in meters: the split
// that best has pavement inside it and none outside. conf is how much better
// that split is than any more than a meter from it. found is false when the
// best split is at either end: every column pavement, so the curb lies past
// the last one, or none, so there is no pavement at the line.
func decodeEdge(prob []float64) (d, conf float64, found bool) {
	total := make([]float64, len(prob)+1)
	for k, p := range prob {
		p = min(max(p, 1e-4), 1-1e-4)
		total[k+1] = total[k] + math.Log(p) - math.Log(1-p)
	}
	score := func(e int) float64 { return 2*total[e] - total[len(prob)] }
	best := 0
	for e := range total {
		if score(e) > score(best) {
			best = e
		}
	}
	if best == 0 || best == len(prob) {
		return 0, 0, false // which is also every side with no column to score
	}
	d = float64(best)*ProfileCellMeters - ProfileCellMeters/2
	if prob[best-1] > 0.5 && prob[best] < 0.5 {
		// Between the last column inside and the first outside, where the
		// probability crosses one half.
		d = (float64(best-1) + (prob[best-1]-0.5)/(prob[best-1]-prob[best])) * ProfileCellMeters
	}
	rival := math.Inf(-1)
	for e := range total {
		if e < best-4 || e > best+4 {
			rival = max(rival, score(e))
		}
	}
	if !math.IsInf(rival, -1) {
		conf = (score(best) - rival) / 2
	}
	return d, conf, true
}

// blackLevel is the brightness, of 255, at or under which imagery is no
// imagery: what isBlack takes a blank tile's pixels to be.
const blackLevel = 8

// maxBlankShare is how much of the cells within the reader's reach may be
// blank before a crop is not read. Shadow is not as dark as blackLevel in
// all three bands: of 3,579 crops in 16 wholly covered cities none has a
// blank cell, where in Washington, DC, half of it not flown, 9 of the 891
// crops with imagery at their middle have from 0.4% to 67% (2026-11-28).
const maxBlankShare = 0.002

// blankShare is the share of al's cells within the reader's reach of the
// line that are blank: all three bands at or under blackLevel.
func blankShare(al *aligned) float64 {
	blank, seen := 0, 0
	for t := range al {
		for c := lineCell - readerReach; c <= lineCell+readerReach; c++ {
			cell := al[t][c]
			if math.IsNaN(cell[0]) {
				continue
			}
			seen++
			if max(cell[0], cell[1], cell[2]) <= blackLevel {
				blank++
			}
		}
	}
	if seen == 0 {
		return 0
	}
	return float64(blank) / float64(seen)
}

// readerRows returns the feature rows of p's two sides, left then right, one
// row per column going outward, and where the line crosses the crop's
// middle in ruler meters.
func readerRows(p Profile) (rows [2][][]float64, x0 float64, ok bool) {
	x0, ok = lineMiddle(p)
	if !ok {
		return rows, 0, false
	}
	al := alignOnLine(p)
	cols, crop := summarize(al)
	// A crop with nothing visible at its middle, or of a place the imagery
	// leaves black (the edge of a flight inside a tile), is not a street.
	// Nor is one with that edge to one side of the street: the forest takes
	// the step into black for a curb, and is sure of it.
	if math.IsNaN(crop.b0) || crop.b0 <= blackLevel || blankShare(al) > maxBlankShare {
		return rows, 0, false
	}
	other := roadwaysBeside(p)
	// How far the line is from the crop's middle, where the aligned columns
	// were moved from.
	shift := int(math.RoundToEven(x0/ProfileCellMeters)) - lineCell
	rows[0] = sideRows(cols, crop, other[0], -1, shift)
	rows[1] = sideRows(cols, crop, other[1], 1, shift)
	appendLook(&rows, p.Street)
	return rows, x0, true
}

// lineMiddle is where the mapped line crosses the four transects at the
// crop's middle, in ruler meters. It reports false when the line misses
// them, or crosses fewer than a third of the crop's transects.
func lineMiddle(p Profile) (float64, bool) {
	var mid []float64
	crossed := 0
	for t, m := range p.LineM {
		if math.IsNaN(m) {
			continue
		}
		crossed++
		if t >= ProfileTransects/2-2 && t < ProfileTransects/2+2 {
			mid = append(mid, m)
		}
	}
	if len(mid) == 0 || crossed < 16 {
		return 0, false
	}
	return mean(mid), true
}

// roadwaysBeside returns, for the left and the right of the line, how many
// cells away another roadway runs beside it at the crop's middle, or 400 for
// none.
func roadwaysBeside(p Profile) [2]float64 {
	other := [2]float64{400, 400}
	for side, sign := range []float64{-1, 1} {
		var off []float64
		for t := ProfileTransects/2 - 4; t < ProfileTransects/2+4; t++ {
			for _, o := range p.OthersM[t] {
				// A transect the line misses has NaN here and adds nothing.
				if d := (o - p.LineM[t]) * sign; d > 1 {
					off = append(off, d)
				}
			}
		}
		if len(off) > 0 {
			other[side] = median(off) / ProfileCellMeters
		}
	}
	return other
}

// cropConstants describe the street's own pavement in a crop.
type cropConstants struct {
	b0, v0, nr, gr, sharp float64
}

// alignOnLine returns p's cells as numbers, each transect shifted so the
// mapped line is at lineCell. A transect the line misses, and the cells
// shifted in from outside the crop, are NaN.
func alignOnLine(p Profile) *aligned {
	var out aligned
	for t := range out {
		shift := 0
		has := !math.IsNaN(p.LineM[t])
		if has {
			shift = int(math.RoundToEven(p.LineM[t]/ProfileCellMeters)) - lineCell
		}
		for c := range out[t] {
			src := c + shift
			for b := range 3 {
				out[t][c][b] = math.NaN()
				if has && src >= 0 && src < ProfileCells {
					out[t][c][b] = float64(p.Cells[t][src][b])
				}
			}
		}
	}
	return &out
}

type (
	aligned [ProfileTransects][ProfileCells][3]float64
	layer   [ProfileTransects][ProfileCells]float64
)

// column is the values of l down column c, one per transect.
func (l *layer) column(c int) [ProfileTransects]float64 {
	var col [ProfileTransects]float64
	for t := range col {
		col[t] = l[t][c]
	}
	return col
}

// center is the part of a row or of a set of column values around the line.
func center(row []float64) []float64 { return row[lineCell-centerHalf : lineCell+centerHalf+1] }

// layers are the per-cell quantities the statistics are taken of.
type layers struct {
	// band holds the three bands; bright is their mean and veg the
	// vegetation index, high where leaves are.
	band        [3]layer
	bright, veg layer
	// like is 1 where a cell looks like its own transect's center, 0 where
	// it does not; grad is the brightness step across a cell.
	like, grad layer
}

func newLayers(al *aligned) *layers {
	var l layers
	for t := range ProfileTransects {
		for c := range ProfileCells {
			nir, red, grn := al[t][c][0], al[t][c][1], al[t][c][2]
			l.band[0][t][c], l.band[1][t][c], l.band[2][t][c] = nir, red, grn
			l.bright[t][c] = (nir + red + grn) / 3
			l.veg[t][c] = (nir - red) / (nir + red + 1)
		}
		b0, v0 := median(center(l.bright[t][:])), median(center(l.veg[t][:]))
		for c := range ProfileCells {
			switch {
			case math.IsNaN(l.bright[t][c]):
				l.like[t][c] = math.NaN()
			// The cut-offs here and in the look features are part of the
			// features the forest was fitted on: change one and the
			// forest must be fitted again.
			case math.Abs(l.bright[t][c]-b0) < 0.25*b0 && l.veg[t][c]-v0 < 0.06:
				l.like[t][c] = 1
			}
			l.grad[t][c] = math.NaN()
			if c > 0 && c < ProfileCells-1 {
				l.grad[t][c] = l.bright[t][c+1] - l.bright[t][c-1]
			}
		}
	}
	return &l
}

// ranked is a set of values without their NaNs, in their own order and
// sorted, so that every statistic of a column is taken of one sort.
type ranked struct{ vals, sorted []float64 }

// of sets r to the values of v that are not NaN, reusing r's buffers.
func (r *ranked) of(v []float64) *ranked {
	r.vals = stats.AppendFinite(r.vals[:0], v)
	r.sorted = append(r.sorted[:0], r.vals...)
	slices.Sort(r.sorted)
	return r
}

func (r *ranked) percentile(q float64) float64 { return stats.Percentile(r.sorted, q) }

// summarize reduces the aligned cells to the per-column statistics. Each
// column of a layer is sorted once, and each of its statistics is taken of
// that sort.
func summarize(al *aligned) (*columnValues, cropConstants) {
	l := newLayers(al)
	var s columnValues
	var bMed, vMed [ProfileCells]float64
	var bandMed [3][ProfileCells]float64
	var r ranked
	// First the columns' medians, which the street's own pavement is
	// judged by. The bright and vegetation columns' other statistics come
	// of the same sorts, and are scaled once that pavement is known.
	for c := range ProfileCells {
		b := l.bright.column(c)
		r.of(b[:])
		bMed[c] = r.percentile(50)
		s[statQ20][c], s[statQ80][c] = r.percentile(20), r.percentile(80)
		s[statBStd][c] = stats.Stddev(r.vals)
		v := l.veg.column(c)
		r.of(v[:])
		vMed[c], s[statVQ80][c] = r.percentile(50), r.percentile(80)
		for k := range 3 {
			band := l.band[k].column(c)
			bandMed[k][c] = r.of(band[:]).percentile(50)
		}
	}
	b0, v0 := median(center(bMed[:])), median(center(vMed[:]))
	var band0 [3]float64
	for k := range 3 {
		band0[k] = median(center(bandMed[k][:]))
	}
	var steps []float64
	var h hidden
	for c := range ProfileCells {
		g := l.grad.column(c)
		var absG [ProfileTransects]float64
		for t, x := range g {
			absG[t] = math.Abs(x)
		}
		steps = stats.AppendFinite(steps, absG[:])
		like := l.like.column(c)
		s[statBRel][c] = (bMed[c] - b0) / b0
		s[statVRel][c] = vMed[c] - v0
		s[statBStd][c] /= b0
		s[statLike][c] = stats.Mean(r.of(like[:]).vals)
		s[statGcoh][c] = r.of(g[:]).percentile(50) / b0
		s[statGabs][c] = r.of(absG[:]).percentile(50) / b0
		s[statQ20][c] = (s[statQ20][c] - b0) / b0
		s[statQ80][c] = (s[statQ80][c] - b0) / b0
		s[statNIR][c] = (bandMed[0][c] - band0[0]) / b0
		s[statRed][c] = (bandMed[1][c] - band0[1]) / b0
		s[statGrn][c] = (bandMed[2][c] - band0[2]) / b0
		s[statVQ80][c] -= v0
		l.hiddenStats(c, b0, v0, &s, &h)
	}
	return &s, cropConstants{b0: b0, v0: v0, nr: band0[0] / (band0[1] + 1), gr: band0[2] / (band0[1] + 1), sharp: median(steps) / b0}
}

// hidden holds the buffers hiddenStats reuses from column to column.
type hidden struct {
	bright, like, grad []float64
	r                  ranked
}

// hiddenStats fills column c's statistics of what hides the ground there
// (vegetation overhead and deep shadow, judged against the street's open
// pavement, brightness b0 and vegetation index v0) and of the ground still
// visible, which are NaN when fewer than five transects show it.
func (l *layers) hiddenStats(c int, b0, v0 float64, s *columnValues, h *hidden) {
	rows, nVeg, nDark := 0, 0, 0
	h.bright, h.like, h.grad = h.bright[:0], h.like[:0], h.grad[:0]
	for t := range ProfileTransects {
		b := l.bright[t][c]
		if math.IsNaN(b) {
			continue
		}
		rows++
		// Fitted feature definitions, as the cut-offs of like are.
		isVeg, isDark := l.veg[t][c]-v0 > 0.10, b < 0.55*b0
		if isVeg {
			nVeg++
		}
		if isDark {
			nDark++
		}
		if !isVeg && !isDark {
			h.bright, h.like, h.grad = append(h.bright, b), append(h.like, l.like[t][c]), append(h.grad, l.grad[t][c])
		}
	}
	s[statVegf][c] = float64(nVeg) / float64(max(rows, 1))
	s[statDarkf][c] = float64(nDark) / float64(max(rows, 1))
	s[statBnv][c], s[statLikeNv][c], s[statGnv][c] = math.NaN(), math.NaN(), math.NaN()
	if len(h.bright) >= 5 {
		s[statBnv][c] = (h.r.of(h.bright).percentile(50) - b0) / b0
		s[statLikeNv][c] = stats.Mean(h.like)
		s[statGnv][c] = h.r.of(h.grad).percentile(50) / b0
	}
}

// sideRows builds the rows of one side: sign is -1 for the left, +1 for the
// right. Gradients are turned so that outward is positive on both sides.
// shift is how many cells the line is right of the crop's middle: a column
// is inside the crop, its "valid" feature 1, when the column it was moved
// from is one the crop has.
func sideRows(s *columnValues, crop cropConstants, otherCells float64, sign, shift int) [][]float64 {
	base := turned(s, sign)
	clamp := func(c int) int { return min(max(c, 0), ProfileCells-1) }
	rows := make([][]float64, readerReach)
	run := newRunning()
	for k := range readerReach {
		pos := lineCell + sign*k
		valid := 0.0
		if from := pos + shift; from >= 0 && from < ProfileCells {
			valid = 1
		}
		pos = clamp(pos)
		row := make([]float64, 0, numColumnStats*len(windowOffsets)+len(summaryFeatures))
		for stat := range numColumnStats {
			for _, o := range windowOffsets {
				row = append(row, base[stat][clamp(pos+sign*o)])
			}
		}
		run.add(base, pos)
		row = append(row, run.values()...)
		row = append(row, float64(k)*ProfileCellMeters, crop.b0, crop.v0, crop.nr, crop.gr, crop.sharp,
			(otherCells-float64(k))*ProfileCellMeters, otherCells*ProfileCellMeters, valid)
		// The forest was fitted on single-precision rows.
		for i, v := range row {
			row[i] = float64(float32(v))
		}
		rows[k] = row
	}
	return rows
}

// turned returns the statistics as a side's rows take them: 0 where a
// statistic has no value, but for those of keepsNaN, and gradients turned so
// that outward is positive.
func turned(s *columnValues, sign int) *columnValues {
	base := *s
	for stat := range numColumnStats {
		col := &base[stat]
		for c, v := range col {
			if math.IsNaN(v) && !keepsNaN[stat] {
				col[c] = 0
			}
			if stat == statGcoh || stat == statGnv {
				col[c] *= float64(sign)
			}
		}
	}
	return &base
}

// running summarizes the columns between the line and the one being scored.
type running struct {
	maxB, maxV, minLike, sumUnlike, maxG, maxStd, sumVeg, sumVegf, sumDarkf, maxBnv float64
}

func newRunning() *running {
	return &running{maxV: math.Inf(-1), minLike: math.Inf(1), maxG: math.Inf(-1), maxBnv: math.NaN()}
}

// add takes in the column at pos.
func (r *running) add(base *columnValues, pos int) {
	r.maxB = max(r.maxB, math.Abs(base[statBRel][pos]))
	r.maxV = max(r.maxV, base[statVRel][pos])
	r.minLike = min(r.minLike, base[statLike][pos])
	r.sumUnlike += 1 - base[statLike][pos]
	r.maxG = max(r.maxG, base[statGcoh][pos])
	r.maxStd = max(r.maxStd, base[statBStd][pos])
	if base[statVRel][pos] > 0.05 {
		r.sumVeg++
	}
	r.sumVegf += base[statVegf][pos]
	r.sumDarkf += base[statDarkf][pos]
	// The largest so far among the columns with visible ground.
	if v := math.Abs(base[statBnv][pos]); !math.IsNaN(v) && (math.IsNaN(r.maxBnv) || v > r.maxBnv) {
		r.maxBnv = v
	}
}

// values are the summaries in feature order.
func (r *running) values() []float64 {
	return []float64{r.maxB, r.maxV, r.minLike, r.sumUnlike, r.maxG, r.maxStd, r.sumVeg, r.sumVegf, r.sumDarkf, r.maxBnv}
}

// finite returns the values of v that are not NaN.
func finite(v []float64) []float64 { return stats.AppendFinite(make([]float64, 0, len(v)), v) }

// mean is the mean of v, NaN for none.
func mean(v []float64) float64 { return stats.Mean(v) }

// median is the median of v's values that are not NaN, NaN for none.
func median(v []float64) float64 { return percentile(v, 50) }

// percentile is the q-th percentile of v's values that are not NaN, taken
// between the two nearest ranks (stats.Percentile); NaN for none.
func percentile(v []float64, q float64) float64 {
	s := finite(v)
	slices.Sort(s)
	return stats.Percentile(s, q)
}

// stddev is the population standard deviation of v's values that are not
// NaN, NaN for none.
func stddev(v []float64) float64 { return stats.Stddev(finite(v)) }
