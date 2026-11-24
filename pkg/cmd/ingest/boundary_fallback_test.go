package ingest

import (
	"strings"
	"testing"
)

// TestNonCityBoundaryWarning: when Nominatim's match is not city-typed, the
// operator is told which city, what kind of place came back, and the
// setting that pins the right boundary.
func TestNonCityBoundaryWarning(t *testing.T) {
	got := nonCityBoundaryWarning("Springfield, NJ", "county")
	for _, want := range []string{"Springfield, NJ", `"county"`, "boundary_relation_id"} {
		if !strings.Contains(got, want) {
			t.Errorf("warning = %q, want it to mention %s", got, want)
		}
	}
}
