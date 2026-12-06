package streetwidth

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
)

// A Forest is a fitted gradient-boosted tree ensemble that scores one row of
// features as a probability: the model the width reader is fitted as, written
// by Fit.
type Forest struct {
	// Features names the row's columns, in order.
	Features []string `json:"features"`
	// Baseline is the score before any tree adds to it.
	Baseline float64 `json:"baseline"`
	// ConfFloor is the confidence a reading by this forest must have for a
	// street's width to rest on it (see StreetWidths): the fifth of the
	// forest's readings of cities it was not fitted on that it was least
	// sure of fall below it. It is zero in a file that does not say.
	ConfFloor float64 `json:"conf_floor"`
	Trees     []Tree  `json:"trees"`
}

// A Tree is one tree as parallel arrays over its nodes; node 0 is the root.
type Tree struct {
	// Feature is the column a node splits on, or -1 for a leaf.
	Feature []int `json:"f"`
	// Threshold sends a row left when its value is at most this.
	Threshold []float64 `json:"t"`
	Left      []int     `json:"l"`
	Right     []int     `json:"r"`
	// MissingLeft sends a row whose value is NaN left.
	MissingLeft []bool `json:"m"`
	// Value is a leaf's addition to the score.
	Value []float64 `json:"v"`
}

// ReadForest reads a Forest from its JSON form and checks that every tree is
// well formed, so that scoring a row cannot walk outside a tree.
func ReadForest(r io.Reader) (Forest, error) {
	var f Forest
	if err := json.NewDecoder(r).Decode(&f); err != nil {
		return Forest{}, fmt.Errorf("forest: %w", err)
	}
	for i, t := range f.Trees {
		if err := t.check(len(f.Features)); err != nil {
			return Forest{}, fmt.Errorf("forest: tree %d: %w", i, err)
		}
	}
	return f, nil
}

// WriteForest writes f in the JSON form ReadForest reads.
func WriteForest(w io.Writer, f Forest) error {
	b, err := json.Marshal(f)
	if err != nil {
		return fmt.Errorf("forest: %w", err)
	}
	_, err = w.Write(b)
	return err
}

func (t Tree) check(features int) error {
	n := len(t.Feature)
	if n == 0 || len(t.Threshold) != n || len(t.Left) != n || len(t.Right) != n || len(t.MissingLeft) != n || len(t.Value) != n {
		return errors.New("arrays of unequal or zero length")
	}
	for i, feature := range t.Feature {
		if feature < 0 {
			continue
		}
		// Children come after their parent, so a walk always ends.
		if feature >= features || t.Left[i] <= i || t.Left[i] >= n || t.Right[i] <= i || t.Right[i] >= n {
			return fmt.Errorf("node %d: feature %d, children %d and %d out of range", i, feature, t.Left[i], t.Right[i])
		}
	}
	return nil
}

// Prob is the probability f gives row, which must hold len(f.Features)
// values.
func (f Forest) Prob(row []float64) float64 {
	score := f.Baseline
	for _, t := range f.Trees {
		n := 0
		for t.Feature[n] >= 0 {
			v := row[t.Feature[n]]
			if v <= t.Threshold[n] || (math.IsNaN(v) && t.MissingLeft[n]) {
				n = t.Left[n]
			} else {
				n = t.Right[n]
			}
		}
		score += t.Value[n]
	}
	return 1 / (1 + math.Exp(-score))
}
