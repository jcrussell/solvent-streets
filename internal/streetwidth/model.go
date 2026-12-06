package streetwidth

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	_ "embed" // the reader's forest
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"strings"
)

// embeddedForest is the reader's fitted forest, gzipped JSON: the model
// every stored width was read with unless its run names another.
//
//go:embed model/forest.json.gz
var embeddedForest []byte

// A Model is a reader's forest and the name it is known by: the first twelve
// hex digits of the SHA-256 of its JSON, which a run records beside every
// city it reads.
type Model struct {
	Forest Forest
	SHA    string
}

// LoadModel reads the forest at path, JSON or gzipped JSON, or the embedded
// one when path is empty, and checks it was fitted on the features this
// build computes, in the same order. A forest with no confidence floor is
// refused: every reading would be kept.
func LoadModel(path string) (Model, error) {
	raw, name := embeddedForest, "the embedded forest"
	if path != "" {
		var err error
		if raw, err = os.ReadFile(path); err != nil {
			return Model{}, err
		}
		name = path
	}
	if path == "" || strings.HasSuffix(path, ".gz") {
		zr, err := gzip.NewReader(bytes.NewReader(raw))
		if err != nil {
			return Model{}, fmt.Errorf("%s: %w", name, err)
		}
		if raw, err = io.ReadAll(zr); err != nil {
			return Model{}, fmt.Errorf("%s: %w", name, err)
		}
	}
	forest, err := ReadForest(bytes.NewReader(raw))
	if err != nil {
		return Model{}, fmt.Errorf("%s: %w", name, err)
	}
	want := ReaderFeatures()
	if len(forest.Features) != len(want) {
		return Model{}, fmt.Errorf("%s: fitted on %d features, this reader computes %d", name, len(forest.Features), len(want))
	}
	for i, feature := range forest.Features {
		if want[i] != feature {
			return Model{}, fmt.Errorf("%s: feature %d is %q, this reader computes %q", name, i, feature, want[i])
		}
	}
	if !(forest.ConfFloor > 0) {
		return Model{}, fmt.Errorf("%s names no confidence floor: fit it with --conf-floor", name)
	}
	sum := sha256.Sum256(raw)
	return Model{Forest: forest, SHA: hex.EncodeToString(sum[:])[:12]}, nil
}
