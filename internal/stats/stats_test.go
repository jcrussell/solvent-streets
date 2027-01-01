package stats

import (
	"math"
	"slices"
	"testing"
)

// TestMedian: an odd count takes the middle value and an even count the
// mean of the two middle values.
func TestMedian(t *testing.T) {
	for _, tc := range []struct {
		vals []float64
		want float64
	}{
		{[]float64{5}, 5},
		{[]float64{1, 3}, 2},
		{[]float64{1, 2, 9}, 2},
		{[]float64{1, 2, 4, 9}, 3},
	} {
		if got := Median(tc.vals); got != tc.want {
			t.Errorf("Median(%v) = %v, want %v", tc.vals, got, tc.want)
		}
	}
}

// TestPercentile: the rank q/100*(n-1), between the two nearest ranks.
func TestPercentile(t *testing.T) {
	for _, tc := range []struct {
		sorted []float64
		q      float64
		want   float64
	}{
		{[]float64{5}, 50, 5},
		{[]float64{1, 3}, 50, 2},
		{[]float64{1, 2, 9}, 50, 2},
		{[]float64{0, 10, 20, 30, 40}, 20, 8},
		{[]float64{0, 10, 20, 30, 40}, 80, 32},
		{[]float64{0, 10, 20, 30, 40}, 100, 40},
		{[]float64{0, 10, 20, 30, 40}, 0, 0},
	} {
		if got := Percentile(tc.sorted, tc.q); got != tc.want {
			t.Errorf("Percentile(%v, %v) = %v, want %v", tc.sorted, tc.q, got, tc.want)
		}
	}
	if got := Percentile(nil, 50); !math.IsNaN(got) {
		t.Errorf("Percentile(nil) = %v, want NaN", got)
	}
}

// TestPercentile_StepsFromTheLowerMiddle: for an even count the median is
// the lower middle value plus half the step, which is not always the mean
// of the two in floating point.
func TestPercentile_StepsFromTheLowerMiddle(t *testing.T) {
	a, b := 0.1, 0.7
	s := []float64{a, b}
	if got, want := Percentile(s, 50), a+0.5*(b-a); got != want {
		t.Errorf("Percentile = %v, want %v", got, want)
	}
}

// TestMeanStddev: the population standard deviation, NaN for none.
func TestMeanStddev(t *testing.T) {
	v := []float64{2, 4, 4, 4, 5, 5, 7, 9}
	if got := Mean(v); got != 5 {
		t.Errorf("Mean = %v, want 5", got)
	}
	if got := Stddev(v); got != 2 {
		t.Errorf("Stddev = %v, want 2", got)
	}
	if !math.IsNaN(Mean(nil)) || !math.IsNaN(Stddev(nil)) {
		t.Error("Mean and Stddev of none are not NaN")
	}
}

// TestAppendFinite drops NaN and keeps the order.
func TestAppendFinite(t *testing.T) {
	got := AppendFinite([]float64{1}, []float64{3, math.NaN(), 2})
	if len(got) != 3 || got[0] != 1 || got[1] != 3 || got[2] != 2 {
		t.Errorf("AppendFinite = %v, want [1 3 2]", got)
	}
}

// TestWeightedQuantiles: a quantile is the smallest value that, with the
// smaller ones, carries that share of the weight. A heavier value holds more
// of the quantiles, a value of next to no weight moves none, and neither the
// order of the values nor one without a usable weight changes the answer.
func TestWeightedQuantiles(t *testing.T) {
	ps := []float64{0.10, 0.25, 0.50, 0.75, 0.90}
	check := func(name string, ws []Weighted, want []float64) {
		t.Helper()
		if got := WeightedQuantiles(ws, ps...); !slices.Equal(got, want) {
			t.Errorf("%s: %v, want %v", name, got, want)
		}
	}
	check("no values", nil, []float64{0, 0, 0, 0, 0})
	plain := []Weighted{{3, 2}, {1, 2}, {5, 2}, {2, 2}, {4, 2}, {99, 0}, {98, math.NaN()}, {97, math.Inf(1)}, {96, -1}}
	check("equal weights", plain, []float64{1, 2, 3, 4, 5})
	reversed := slices.Clone(plain)
	slices.Reverse(reversed)
	check("the same values in another order", reversed, []float64{1, 2, 3, 4, 5})
	// 8 stands for 85% of the weight: it is every quantile but the 90th.
	check("unequal weights", []Weighted{{12, 150}, {8, 850}}, []float64{8, 8, 8, 8, 12})
	// A stub of a street, by length, among two long ones: it moves no
	// quantile, as it would move no mean.
	check("a value of next to no weight", []Weighted{{8, 1e-6}, {10, 1}, {12, 1}}, []float64{10, 10, 10, 12, 12})
	check("one value", []Weighted{{7.5, 40}}, []float64{7.5, 7.5, 7.5, 7.5, 7.5})
	// Weights too large to add up still give the values' quantiles.
	check("huge weights", []Weighted{{9, 1e308}, {11, 1e308}}, []float64{9, 9, 9, 11, 11})
}

func TestSpearman(t *testing.T) {
	for _, tt := range []struct {
		name string
		a, b []float64
		want float64
	}{
		{"same order, any spacing", []float64{1, 2, 3}, []float64{10, 11, 500}, 1},
		{"opposite order", []float64{1, 2, 3}, []float64{3, 2, 1}, -1},
		{"ties share a rank", []float64{1, 1, 2, 2}, []float64{5, 5, 9, 9}, 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := Spearman(tt.a, tt.b); math.Abs(got-tt.want) > 1e-12 {
				t.Errorf("Spearman = %g, want %g", got, tt.want)
			}
		})
	}
}
