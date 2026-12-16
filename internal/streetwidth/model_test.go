package streetwidth

import (
	"strconv"
	"testing"
)

// The forest built in loads: it was fitted on the features this reader
// computes, all of them, and names a confidence floor.
func TestLoadModel_Embedded(t *testing.T) {
	m, err := LoadModel("")
	if err != nil {
		t.Fatal(err)
	}
	if len(m.SHA) != 12 {
		t.Errorf("embedded model is named %q, want twelve digits of its hash", m.SHA)
	}
	if got, want := len(m.Forest.Features), len(ReaderFeatures()); got != want {
		t.Errorf("embedded model was fitted on %d features, want the reader's %d", got, want)
	}
	if m.Forest.ConfFloor <= 0 || len(m.Forest.Trees) == 0 {
		t.Errorf("embedded model has confidence floor %v and %d trees, want both above 0", m.Forest.ConfFloor, len(m.Forest.Trees))
	}
}

// TestLoadModel_EmbeddedIsPinned: every stored width was read with the
// forest built in, so it is pinned by hash, tree count and confidence floor.
// A forest fitted again changes these, and docs/widths.md with them.
func TestLoadModel_EmbeddedIsPinned(t *testing.T) {
	m, err := LoadModel("")
	if err != nil {
		t.Fatal(err)
	}
	const sha, trees, floor = "f3aec8b038ae", 300, "3.1223"
	if m.SHA != sha || len(m.Forest.Trees) != trees || strconv.FormatFloat(m.Forest.ConfFloor, 'f', 4, 64) != floor {
		t.Errorf("embedded forest %s, %d trees, floor %.4f; want %s, %d and %s", m.SHA, len(m.Forest.Trees), m.Forest.ConfFloor, sha, trees, floor)
	}
}
