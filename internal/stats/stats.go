// Package stats holds small, dependency-free numeric helpers shared by the
// exporter, check-site, the game, the width reader and the width summary.
package stats

import (
	"cmp"
	"math"
	"slices"
)

// Median is the middle of sorted vals, or the mean of the two middle values
// for an even count. sorted must be non-empty.
//
// For an even count it can differ in the last bit from Percentile(sorted,
// 50), which steps from the lower middle value towards the upper one; the
// width reader takes the latter, and its readings depend on that.
func Median(sorted []float64) float64 {
	n := len(sorted)
	if n%2 == 1 {
		return sorted[n/2]
	}
	return (sorted[n/2-1] + sorted[n/2]) / 2
}

// Percentile is the q-th percentile (0 to 100) of sorted, taken between the
// two nearest ranks: at rank q/100*(n-1), the value of the rank below plus
// that fraction of the step to the rank above. NaN for none.
func Percentile(sorted []float64, q float64) float64 {
	if len(sorted) == 0 {
		return math.NaN()
	}
	at := q / 100 * float64(len(sorted)-1)
	lo := int(math.Floor(at))
	hi := min(lo+1, len(sorted)-1)
	return sorted[lo] + (at-float64(lo))*(sorted[hi]-sorted[lo])
}

// Mean is the mean of v, summed in v's order; NaN for none.
func Mean(v []float64) float64 {
	if len(v) == 0 {
		return math.NaN()
	}
	sum := 0.0
	for _, x := range v {
		sum += x
	}
	return sum / float64(len(v))
}

// Stddev is the population standard deviation of v, summed in v's order;
// NaN for none. v must hold no NaN.
func Stddev(v []float64) float64 {
	if len(v) == 0 {
		return math.NaN()
	}
	m, sum := Mean(v), 0.0
	for _, x := range v {
		sum += (x - m) * (x - m)
	}
	return math.Sqrt(sum / float64(len(v)))
}

// Spearman is the rank correlation of a and b, which are the same length; ties
// share their mean rank. NaN when either holds one value throughout.
func Spearman(a, b []float64) float64 {
	return pearson(ranks(a), ranks(b))
}

// ranks are the 1-based ranks of v, ties sharing their mean.
func ranks(v []float64) []float64 {
	out := make([]float64, len(v))
	for i, x := range v {
		below, same := 0, 0
		for _, y := range v {
			if y < x {
				below++
			} else if y == x {
				same++
			}
		}
		out[i] = float64(below) + float64(same+1)/2
	}
	return out
}

func pearson(a, b []float64) float64 {
	ma, mb := Mean(a), Mean(b)
	var ab, aa, bb float64
	for i := range a {
		ab += (a[i] - ma) * (b[i] - mb)
		aa += (a[i] - ma) * (a[i] - ma)
		bb += (b[i] - mb) * (b[i] - mb)
	}
	return ab / math.Sqrt(aa*bb)
}

// AppendFinite appends the values of v that are not NaN to dst, in v's
// order.
func AppendFinite(dst, v []float64) []float64 {
	for _, x := range v {
		if !math.IsNaN(x) {
			dst = append(dst, x)
		}
	}
	return dst
}

// Weighted is one value and the weight it has among others.
type Weighted struct {
	Value, Weight float64
}

// WeightedQuantiles returns the weighted quantiles of ws at the proportions
// ps, index-aligned, all zero for no values: for each proportion p, the
// smallest value such that the values up to it carry at least p of the total
// weight. It is always one of the values, and a value of negligible weight
// (a stub of a street, by length) cannot move it, as it cannot move a
// weighted mean. With equal weights the median of an even number of values
// is the lower of the middle two. A value whose weight is not a positive
// finite number takes no part. The result does not depend on the order of
// ws.
func WeightedQuantiles(ws []Weighted, ps ...float64) []float64 {
	q := make([]float64, len(ps))
	// Weights are taken relative to the largest, so that their sum cannot
	// overflow however large a weight is.
	var largest float64
	for _, w := range ws {
		if w.Weight > 0 && !math.IsInf(w.Weight, 0) {
			largest = max(largest, w.Weight)
		}
	}
	if largest <= 0 {
		return q
	}
	sorted := make([]Weighted, 0, len(ws))
	var total float64
	for _, w := range ws {
		if w.Weight > 0 && !math.IsInf(w.Weight, 0) {
			sorted = append(sorted, Weighted{w.Value, w.Weight / largest})
			total += w.Weight / largest
		}
	}
	slices.SortFunc(sorted, func(a, b Weighted) int {
		return cmp.Or(cmp.Compare(a.Value, b.Value), cmp.Compare(a.Weight, b.Weight))
	})
	// A proportion that falls exactly on the boundary between two values
	// takes the lower, whatever the last bits of the running sum say.
	const slack = 1e-9
	for i, p := range ps {
		var upTo float64
		q[i] = sorted[len(sorted)-1].Value
		for _, w := range sorted {
			upTo += w.Weight
			if upTo >= (p-slack)*total {
				q[i] = w.Value
				break
			}
		}
	}
	return q
}

// IsFinite reports whether v is neither NaN nor an infinity.
func IsFinite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }
