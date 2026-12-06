package results

import (
	"math"
	"testing"

	"github.com/jcrussell/solvent-streets/internal/geo"
	"github.com/jcrussell/solvent-streets/internal/resource"

	"github.com/peterstace/simplefeatures/geom"
)

// summaryBoundary is a square of 0.01° whose midpoint-inside and
// length-inside rules part on summaryLines.
const summaryBoundary = `{"type":"Polygon","coordinates":[[[-121.78,37.68],[-121.77,37.68],[-121.77,37.69],[-121.78,37.69],[-121.78,37.68]]]}`

// summaryLines are four lines against summaryBoundary: one inside, two that
// cross its east edge, and one outside.
var summaryLines = []string{
	`{"type":"LineString","coordinates":[[-121.776,37.685],[-121.774,37.685]]}`,
	// Its midpoint is inside although one end is not.
	`{"type":"LineString","coordinates":[[-121.774,37.686],[-121.769,37.686]]}`,
	// Its midpoint is outside although a quarter of it is inside.
	`{"type":"LineString","coordinates":[[-121.772,37.687],[-121.764,37.687]]}`,
	`{"type":"LineString","coordinates":[[-121.766,37.685],[-121.764,37.685]]}`,
}

// insideByOverlay is the length of summaryLines inside summaryBoundary, by
// the overlay itself. It fails the test when that is close to the whole
// length of the two lines whose midpoints are inside, which a rule by
// midpoints would count.
func insideByOverlay(t *testing.T, proj geo.Projector) float64 {
	t.Helper()
	var inside, midpointsIn float64
	b, _, err := geo.GeoJSONToProjectedGeometry(summaryBoundary, proj)
	if err != nil {
		t.Fatal(err)
	}
	for i, gj := range summaryLines {
		line, _, err := geo.GeoJSONToProjectedGeometry(gj, proj)
		if err != nil {
			t.Fatal(err)
		}
		in, err := geom.Intersection(line, b)
		if err != nil {
			t.Fatal(err)
		}
		inside += in.Length()
		if i < 2 {
			midpointsIn += line.Length()
		}
	}
	if math.Abs(inside-midpointsIn) < 50 {
		t.Fatalf("fixture: the two rules should differ (inside %.1f m, midpoints-in lines %.1f m)", inside, midpointsIn)
	}
	return inside
}

func near(got, want float64) bool { return math.Abs(got-want) <= 1e-6*math.Max(math.Abs(want), 1) }

// TestSummarizeRoadWidths_OnlyInsideTheBoundary: stored roads cover the
// city's bounding box while the stored areas are clipped to its boundary, so
// the summary counts each road by its length inside the boundary, as the
// area counts its pavement there: a road whose midpoint is outside still
// counts its part inside, and one whose midpoint is inside does not count
// the rest.
func TestSummarizeRoadWidths_OnlyInsideTheBoundary(t *testing.T) {
	prepared, err := geo.PrepareBoundary(summaryBoundary)
	if err != nil {
		t.Fatalf("PrepareBoundary: %v", err)
	}
	var features []resource.Feature
	for _, gj := range summaryLines {
		features = append(features, resource.Feature{Tags: map[string]string{"highway": "residential"}, GeometryJSON: gj, SourceAPI: "overpass"})
	}
	got, err := SummarizeRoadWidths(t.Context(), features, prepared)
	if err != nil {
		t.Fatalf("SummarizeRoadWidths: %v", err)
	}
	want := insideByOverlay(t, prepared.Proj)
	if len(got) != 2 || got[0].Class != "" || !near(got[0].Length, want) || !near(got[1].Length, want) {
		t.Errorf("summary %+v, want the total and residential, each the %.1f m of road inside the boundary", got, want)
	}
}

// TestLengthInside: a sidewalk counts by the length of it inside the
// boundary, as a road does, and a feature that is no line counts nothing.
func TestLengthInside(t *testing.T) {
	prepared, err := geo.PrepareBoundary(summaryBoundary)
	if err != nil {
		t.Fatalf("PrepareBoundary: %v", err)
	}
	var features []resource.Feature
	for _, gj := range summaryLines {
		features = append(features, resource.Feature{Tags: map[string]string{"footway": "sidewalk"}, GeometryJSON: gj})
	}
	features = append(features, resource.Feature{GeometryJSON: `{"type":"Point","coordinates":[-121.775,37.685]}`})
	got, err := LengthInside(t.Context(), features, prepared)
	if err != nil {
		t.Fatalf("LengthInside: %v", err)
	}
	if want := insideByOverlay(t, prepared.Proj); !near(got, want) {
		t.Errorf("length %.3f m, want the %.3f m inside the boundary", got, want)
	}
}
