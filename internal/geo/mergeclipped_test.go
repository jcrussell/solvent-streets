package geo

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/peterstace/simplefeatures/geom"

	"github.com/jcrussell/solvent-streets/internal/logs"
)

// A failed union warns through the context's logger, not slog.Default, so
// the warning follows the command's --log-level and output (byob-logging.2).
func TestMergeClipped_UnionFailureWarnsOnContextLogger(t *testing.T) {
	// A bowtie is self-intersecting; parsed without validation, it makes
	// the overlay fail.
	bowtie, err := geom.UnmarshalWKT("POLYGON((0 0,2 2,2 0,0 2,0 0))", geom.NoValidate{})
	if err != nil {
		t.Fatal(err)
	}
	square, err := geom.UnmarshalWKT("POLYGON((1 1,3 1,3 3,1 3,1 1))")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := geom.Union(bowtie, square); err == nil {
		t.Skip("simplefeatures unioned the bowtie; the failure path is unreachable")
	}

	var buf bytes.Buffer
	ctx := logs.WithLogger(context.Background(), slog.New(slog.NewTextHandler(&buf, nil)))
	mergeClipped(ctx, bowtie, square)
	if !strings.Contains(buf.String(), "mergeClipped union failed") {
		t.Errorf("context logger got %q, want the union-failure warning", buf.String())
	}
}
