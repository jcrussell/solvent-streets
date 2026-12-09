package streetwidth

import (
	"math"
	"slices"

	"github.com/jcrussell/solvent-streets/internal/stats"
)

// appendLook appends the street and look features (ReaderFeatures after the
// base ones) to the rows of both sides. They are computed from the rows'
// own, single-precision values, as the fitting table holds them, and kept
// single precision too.
func appendLook(rows *[2][][]float64, street [StreetFeatureCount]float64) {
	s := [2]lookSide{newLookSide(rows[0]), newLookSide(rows[1])}
	for i := range 2 {
		o := s[1-i]
		for k := range rows[i] {
			base := len(rows[i][k])
			row := slices.Concat(rows[i][k], street[:])
			for _, name := range lookFeatures[:10] {
				row = append(row, s[i].f[name][k])
			}
			row = append(row, o.like[k], o.veg[k], o.cmin[k], o.breakAtM, float64(k)*ProfileCellMeters-o.breakAtM)
			for j := base; j < len(row); j++ {
				row[j] = float64(float32(row[j]))
			}
			rows[i][k] = row
		}
	}
}

// A lookSide is one side's look features and what the other side is told
// of it.
type lookSide struct {
	f               map[string][]float64
	like, veg, cmin []float64
	// breakAtM is where the side's street-like run first breaks, in meters.
	breakAtM float64
}

func newLookSide(r [][]float64) lookSide {
	take := func(name string) []float64 {
		c := slices.Index(baseFeatureNames, name)
		out := make([]float64, len(r))
		for k := range r {
			out[k] = r[k][c]
		}
		return out
	}
	l, v, d, n, cm := take("like@0"), take("vegf@0"), take("darkf@0"), take("like_nv@0"), take("cmin_like")
	f := map[string][]float64{
		"ah1_like": windowMeans(l, 9, 24), "ah2_like": windowMeans(l, 25, 56),
		"ah1_lnv": windowMeans(n, 9, 24), "ah2_lnv": windowMeans(n, 25, 56),
		"ah1_veg": windowMeans(v, 9, 24), "ah2_veg": windowMeans(v, 25, 56),
		"ah1_dark": windowMeans(d, 9, 24), "bh_like": windowMeans(l, -24, -9),
		"next_run": nextRuns(l), "hid_run": hiddenRuns(v, d),
	}
	brk := slices.IndexFunc(cm, func(x float64) bool { return x < 0.5 })
	if brk < 0 {
		brk = len(cm)
	}
	return lookSide{f: f, like: l, veg: v, cmin: cm, breakAtM: float64(brk) * ProfileCellMeters}
}

// nextRuns is, for each column, how far out the next run of four
// street-like columns starts past the column's window: 30 m for none.
func nextRuns(like []float64) []float64 {
	nk := len(like)
	run4 := make([]bool, nk)
	for k := 0; k+4 <= nk; k++ {
		run4[k] = like[k] >= 0.6 && like[k+1] >= 0.6 && like[k+2] >= 0.6 && like[k+3] >= 0.6
	}
	out := make([]float64, nk)
	for k := range nk {
		out[k] = 30
		if j := slices.Index(run4[min(k+9, nk):], true); j >= 0 {
			out[k] = float64(j+9) * ProfileCellMeters
		}
	}
	return out
}

// hiddenRuns is, for each column, how many meters of vegetation or shadow
// run up to and through it.
func hiddenRuns(veg, dark []float64) []float64 {
	out := make([]float64, len(veg))
	count := 0
	for k := range veg {
		count++
		if veg[k] < 0.5 && dark[k] < 0.5 {
			count = 0
		}
		out[k] = float64(count) * ProfileCellMeters
	}
	return out
}

// windowMeans is, for each k, the mean of the finite x[k+lo .. k+hi] (the
// window cut to x's ends), NaN when there are none; summed as numpy sums, so
// that the fitting scripts' values are matched to the bit.
func windowMeans(x []float64, lo, hi int) []float64 {
	out := make([]float64, len(x))
	buf := make([]float64, 0, hi-lo+1)
	for k := range x {
		buf = buf[:0]
		for j := max(0, k+lo); j < min(len(x), k+hi+1); j++ {
			if stats.IsFinite(x[j]) {
				buf = append(buf, x[j])
			}
		}
		out[k] = math.NaN()
		if len(buf) > 0 {
			out[k] = pairwiseSum(buf) / float64(len(buf))
		}
	}
	return out
}

// pairwiseSum adds as numpy's pairwise summation does for up to 128 values:
// fewer than 8 one by one; else eight running sums over strided elements,
// combined in pairs, then the rest one by one.
func pairwiseSum(a []float64) float64 {
	n := len(a)
	if n < 8 {
		s := 0.0
		for _, v := range a {
			s += v
		}
		return s
	}
	if n > 128 {
		half := n / 2
		half -= half % 8
		return pairwiseSum(a[:half]) + pairwiseSum(a[half:])
	}
	var r [8]float64
	copy(r[:], a[:8])
	i := 8
	for ; i < n-n%8; i += 8 {
		for j := range 8 {
			r[j] += a[i+j]
		}
	}
	s := (r[0] + r[1]) + (r[2] + r[3]) + ((r[4] + r[5]) + (r[6] + r[7]))
	for ; i < n; i++ {
		s += a[i]
	}
	return s
}
