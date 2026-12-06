package streetwidth

import (
	"math"
	"strings"
	"testing"
)

func TestForestProb(t *testing.T) {
	// One tree: left when a <= 1 or a is missing, right otherwise; the right
	// side splits again on b.
	const src = `{"features":["a","b"],"baseline":0.5,"trees":[
		{"f":[0,-1,1,-1,-1],"t":[1,0,2,0,0],"l":[1,0,3,0,0],"r":[2,0,4,0,0],"m":[true,false,false,false,false],"v":[0,-1,0,2,3]}]}`
	f, err := ReadForest(strings.NewReader(src))
	if err != nil {
		t.Fatal(err)
	}
	sigmoid := func(x float64) float64 { return 1 / (1 + math.Exp(-x)) }
	for _, tc := range []struct {
		row  []float64
		want float64
	}{
		{[]float64{1, 0}, sigmoid(0.5 - 1)},
		{[]float64{math.NaN(), 0}, sigmoid(0.5 - 1)},
		{[]float64{5, 2}, sigmoid(0.5 + 2)},
		{[]float64{5, math.NaN()}, sigmoid(0.5 + 3)}, // missing b goes right: MissingLeft is false
	} {
		if got := f.Prob(tc.row); math.Abs(got-tc.want) > 1e-12 {
			t.Errorf("Prob(%v) = %v, want %v", tc.row, got, tc.want)
		}
	}
}

func TestReadForest_Malformed(t *testing.T) {
	for name, src := range map[string]string{
		"child before parent": `{"features":["a"],"trees":[{"f":[0,-1],"t":[0,0],"l":[0,0],"r":[1,0],"m":[false,false],"v":[0,1]}]}`,
		"unknown feature":     `{"features":["a"],"trees":[{"f":[3,-1,-1],"t":[0,0,0],"l":[1,0,0],"r":[2,0,0],"m":[false,false,false],"v":[0,1,2]}]}`,
		"unequal arrays":      `{"features":["a"],"trees":[{"f":[-1],"t":[],"l":[0],"r":[0],"m":[false],"v":[1]}]}`,
	} {
		if _, err := ReadForest(strings.NewReader(src)); err == nil {
			t.Errorf("%s: got no error", name)
		}
	}
}
