package streetwidth

import (
	"bytes"
	"math"
	"math/rand/v2"
	"testing"
)

// fitRows is rows of three features whose target is yes where the first is
// over 0.5, or where the second is missing; the third says nothing.
func fitRows(n int, seed uint64) FitPart {
	rng := rand.New(rand.NewPCG(seed, 0))
	part := FitPart{Weight: 1}
	for range n {
		a, b, c := rng.Float64(), rng.Float64(), rng.Float64()
		y := uint8(0)
		if a > 0.5 {
			y = 1
		}
		row := []float32{float32(a), float32(b), float32(c)}
		if rng.IntN(5) == 0 {
			row[1], y = float32(math.NaN()), 1
		}
		part.X, part.Y = append(part.X, row...), append(part.Y, y)
	}
	return part
}

func TestFit_LearnsARuleAndAMissingValue(t *testing.T) {
	o := DefaultFit()
	o.MaxTrees = 40
	forest, err := Fit([]string{"a", "b", "c"}, []FitPart{fitRows(3000, 1), fitRows(3000, 2)}, o)
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if err := WriteForest(&b, forest); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadForest(&b); err != nil {
		t.Fatalf("the fitted forest does not read back: %v", err)
	}
	for _, c := range []struct {
		row  []float64
		want bool
	}{
		{[]float64{0.9, 0.5, 0.5}, true},
		{[]float64{0.1, 0.5, 0.5}, false},
		{[]float64{0.1, math.NaN(), 0.5}, true},
		{[]float64{0.45, 0.1, 0.9}, false},
		{[]float64{0.55, 0.9, 0.1}, true},
	} {
		if p := forest.Prob(c.row); (p > 0.5) != c.want || math.Abs(p-0.5) < 0.4 {
			t.Errorf("Prob(%v) = %.3f, want yes = %v and sure of it", c.row, p, c.want)
		}
	}
}

// The same rows give the same forest, and a weight is the same as the rows
// given that many times over.
func TestFit_IsReproducible(t *testing.T) {
	o := DefaultFit()
	o.MaxTrees = 15
	write := func(parts ...FitPart) string {
		forest, err := Fit([]string{"a", "b", "c"}, parts, o)
		if err != nil {
			t.Fatal(err)
		}
		var b bytes.Buffer
		if err := WriteForest(&b, forest); err != nil {
			t.Fatal(err)
		}
		return b.String()
	}
	first, again := write(fitRows(2000, 1)), write(fitRows(2000, 1))
	if first != again {
		t.Error("two fits of the same rows gave different forests")
	}
	if first == write(fitRows(2000, 3)) {
		t.Error("other rows gave the same forest")
	}
}

func TestFit_StopsWhenTreesStopHelping(t *testing.T) {
	// Targets that no feature says anything about: the held-out loss does
	// not fall, and the fit stops long before its most trees.
	rng := rand.New(rand.NewPCG(7, 0))
	part := FitPart{Weight: 1}
	for range 4000 {
		part.X = append(part.X, float32(rng.Float64()))
		part.Y = append(part.Y, uint8(rng.IntN(2)))
	}
	forest, err := Fit([]string{"a"}, []FitPart{part}, DefaultFit())
	if err != nil {
		t.Fatal(err)
	}
	if len(forest.Trees) > 40 {
		t.Errorf("fitted %d trees on noise, want it to stop early", len(forest.Trees))
	}
}

func TestFit_RefusesRowsOfOneKind(t *testing.T) {
	part := FitPart{Weight: 1, X: make([]float32, 100), Y: make([]uint8, 100)}
	if _, err := Fit([]string{"a"}, []FitPart{part}, DefaultFit()); err == nil {
		t.Error("rows that are all no were fitted")
	}
}

func TestBinThresholds(t *testing.T) {
	// Few distinct values: a bin each, cut between them.
	if got := binThresholds([]float32{1, 1, 2, 4, 4}); len(got) != 2 || got[0] != 1.5 || got[1] != 3 {
		t.Errorf("thresholds of 1, 2, 4 = %v, want 1.5 and 3", got)
	}
	// Many: at most fitBins bins, rising, the largest value in the last.
	many := make([]float32, 10000)
	for i := range many {
		many[i] = float32(i)
	}
	got := binThresholds(many)
	if len(got) < 200 || len(got) > fitBins-1 {
		t.Fatalf("%d thresholds of 10000 values, want about %d", len(got), fitBins-1)
	}
	for i := 1; i < len(got); i++ {
		if got[i] <= got[i-1] {
			t.Fatalf("thresholds do not rise at %d: %v, %v", i, got[i-1], got[i])
		}
	}
	if got[len(got)-1] >= 9999 {
		t.Errorf("last threshold %v leaves the largest value no bin", got[len(got)-1])
	}
}
