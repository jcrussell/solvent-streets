package resource

import (
	"context"
	"maps"
	"strings"
	"testing"

	"github.com/jcrussell/solvent-streets/internal/geo"
)

var testProj = geo.NewUTMProjector(-121.76, 37.68)

func TestPavement_OverpassQuery(t *testing.T) {
	p := &Pavement{}
	q := p.OverpassQuery([4]float64{37.64, -121.84, 37.72, -121.68})
	if !strings.Contains(q, "highway") {
		t.Error("query should contain highway filter")
	}
	if !strings.Contains(q, "proposed") {
		t.Error("query should contain exclusion for proposed")
	}
	if !strings.Contains(q, "37.64") {
		t.Error("query should contain bbox south coordinate")
	}
}

func TestPavement_BufferFeatures_LineString(t *testing.T) {
	features := []Feature{
		{
			ID:           "test1",
			Name:         "Test Rd",
			Tags:         map[string]string{"highway": "residential"},
			GeometryJSON: `{"type":"LineString","coordinates":[[-121.7700,37.6800],[-121.7690,37.6810]]}`,
		},
	}
	p := &Pavement{}
	geoms := Geoms(p.BufferFeaturesPaired(context.Background(), features, testProj))
	if len(geoms) != 1 {
		t.Fatalf("expected 1 buffered geometry, got %d", len(geoms))
	}
	if geoms[0].Area() <= 0 {
		t.Errorf("expected positive area, got %f", geoms[0].Area())
	}
}

func TestPavement_BufferFeatures_MultiLineString(t *testing.T) {
	// ArcGIS f=geojson emits MultiLineString for multi-part centerlines, and
	// they must not be dropped. Two disjoint parts buffer to one merged
	// corridor with positive area.
	features := []Feature{
		{
			ID:   "test-mls",
			Name: "Split Rd",
			Tags: map[string]string{"highway": "residential"},
			GeometryJSON: `{"type":"MultiLineString","coordinates":[` +
				`[[-121.7700,37.6800],[-121.7690,37.6810]],` +
				`[[-121.7670,37.6820],[-121.7660,37.6830]]]}`,
		},
	}
	p := &Pavement{}
	geoms := Geoms(p.BufferFeaturesPaired(context.Background(), features, testProj))
	if len(geoms) != 1 {
		t.Fatalf("expected 1 buffered geometry, got %d", len(geoms))
	}
	if geoms[0].Area() <= 0 {
		t.Errorf("expected positive area, got %f", geoms[0].Area())
	}
}

func TestPavement_BufferFeatures_Polygon(t *testing.T) {
	features := []Feature{
		{
			ID:           "test2",
			Name:         "Test Lot",
			Tags:         map[string]string{},
			GeometryJSON: `{"type":"Polygon","coordinates":[[[-121.7700,37.6800],[-121.7690,37.6800],[-121.7690,37.6810],[-121.7700,37.6810],[-121.7700,37.6800]]]}`,
		},
	}
	p := &Pavement{}
	geoms := Geoms(p.BufferFeaturesPaired(context.Background(), features, testProj))
	if len(geoms) != 1 {
		t.Fatalf("expected 1 buffered geometry, got %d", len(geoms))
	}
	if geoms[0].Area() <= 0 {
		t.Errorf("expected positive area, got %f", geoms[0].Area())
	}
}

func TestPavement_BufferFeatures_InvalidSkipped(t *testing.T) {
	features := []Feature{
		{
			ID:           "bad",
			GeometryJSON: `not json`,
		},
		{
			ID:           "good",
			Name:         "Good Rd",
			Tags:         map[string]string{"highway": "residential"},
			GeometryJSON: `{"type":"LineString","coordinates":[[-121.7700,37.6800],[-121.7690,37.6810]]}`,
		},
	}
	p := &Pavement{}
	geoms := Geoms(p.BufferFeaturesPaired(context.Background(), features, testProj))
	if len(geoms) != 1 {
		t.Errorf("expected 1 valid buffered geometry, got %d", len(geoms))
	}
}

// TestPavement_BuffersOnlyCarriageways: a stored way that is not a road
// surface adds no geometry, while a road of any class, a road with no class
// and a value no rule knows are all buffered.
func TestPavement_BuffersOnlyCarriageways(t *testing.T) {
	line := `{"type":"LineString","coordinates":[[-121.77,37.68],[-121.76,37.68]]}`
	tests := []struct {
		highway string
		want    bool
	}{
		{"residential", true},
		{"service", true},
		{"motorway_link", true},
		{"busway", true},
		{"road", true},
		{"", true},       // an agency row with no class
		{"HWY 99", true}, // an agency's own highway field
		{"platform", false},
		{"elevator", false},
		{"bus_stop", false},
		{"services", false},
		{"raceway", false},
		{"planned", false},
		{"razed", false},
		{"platform;bus_stop", false},
		{"residential;platform", true},
	}
	proj := geo.NewUTMProjector(-121.77, 37.68)
	for _, tt := range tests {
		t.Run(tt.highway, func(t *testing.T) {
			tags := map[string]string{}
			if tt.highway != "" {
				tags["highway"] = tt.highway
			}
			got := (&Pavement{}).BufferFeaturesPaired(t.Context(), []Feature{{ID: "w", Tags: tags, GeometryJSON: line}}, proj)
			if (len(got) == 1) != tt.want {
				t.Errorf("highway=%q buffered %d features, want buffered=%v", tt.highway, len(got), tt.want)
			}
		})
	}
}

// TestPavement_AgencyWidthIsNotAnOSMWidth: an ArcGIS row's width attribute,
// whose unit is unknown, does not set the road's width; the same tag on an
// OSM way does.
func TestPavement_AgencyWidthIsNotAnOSMWidth(t *testing.T) {
	line := `{"type":"LineString","coordinates":[[-121.77,37.68],[-121.76,37.68]]}`
	proj := geo.NewUTMProjector(-121.77, 37.68)
	area := func(source string, tags map[string]string) float64 {
		got := (&Pavement{}).BufferFeaturesPaired(t.Context(), []Feature{{ID: "w", Tags: tags, GeometryJSON: line, SourceAPI: source}}, proj)
		if len(got) != 1 {
			t.Fatalf("buffered %d features, want 1", len(got))
		}
		return got[0].Geom.Area()
	}
	byClass := area(SourceArcGIS, map[string]string{"highway": "residential"})
	if got := area(SourceArcGIS, map[string]string{"highway": "residential", "width": "36"}); got != byClass {
		t.Errorf("an agency row with width=36 covers %.0f m², want its class default's %.0f", got, byClass)
	}
	if got := area(SourceOverpass, map[string]string{"highway": "residential", "width": "36"}); got <= 2*byClass {
		t.Errorf("an OSM way with width=36 covers %.0f m², want its tagged 36 m", got)
	}
	for name, mark := range map[string]map[string]string{
		"massgis:way_id":          {"massgis:way_id": "171099"},
		"source, the import":      {"source": "massgis_import_v0.1_20071008193615"},
		"source, a list with it":  {"source": "Bing;MassGIS_Import_v0.1_20071009093301"},
		"attribution, the office": {"attribution": "Office of Geographic and Environmental Information (MassGIS)"},
	} {
		tags := map[string]string{"highway": "residential", "width": "36"}
		maps.Copy(tags, mark)
		if got := area(SourceOverpass, tags); got != byClass {
			t.Errorf("%s: a MassGIS-imported way with width=36 covers %.0f m², want its class default's %.0f", name, got, byClass)
		}
	}
	if got := area(SourceOverpass, map[string]string{"highway": "residential", "width": "36", "source": "massgis_survey"}); got <= 2*byClass {
		t.Errorf("a way whose source only mentions MassGIS covers %.0f m², want its tagged 36 m", got)
	}
}

// TestPavement_MeasuredWidthIsTheWholeWidth: a feature with a measured width
// is buffered to exactly that, whatever its tags say (a width tag, lanes, a
// parking lane the class rule would add to); one without is buffered as its
// tags imply.
func TestPavement_MeasuredWidthIsTheWholeWidth(t *testing.T) {
	line := `{"type":"LineString","coordinates":[[-121.77,37.68],[-121.76,37.68]]}`
	proj := geo.NewUTMProjector(-121.77, 37.68)
	area := func(widthM float64, tags map[string]string) float64 {
		got := (&Pavement{}).BufferFeaturesPaired(t.Context(), []Feature{{ID: "w", Tags: tags, GeometryJSON: line, SourceAPI: SourceOverpass, WidthM: widthM}}, proj)
		if len(got) != 1 {
			t.Fatalf("buffered %d features, want 1", len(got))
		}
		return got[0].Geom.Area()
	}
	plain := map[string]string{"highway": "residential"}
	measured := area(11, plain)
	if tagged := area(0, map[string]string{"highway": "residential", "width": "11"}); measured != tagged {
		t.Errorf("a measured 11 m covers %.1f m², an OSM width of 11 covers %.1f; want the same", measured, tagged)
	}
	for name, tags := range map[string]map[string]string{
		"a width tag":    {"highway": "residential", "width": "30"},
		"a lanes tag":    {"highway": "residential", "lanes": "6"},
		"a parking lane": {"highway": "residential", "parking:lane:both": "parallel"},
		"another class":  {"highway": "primary"},
	} {
		if got := area(11, tags); got != measured {
			t.Errorf("with %s a measured 11 m covers %.1f m², want %.1f", name, got, measured)
		}
	}
	if got, want := area(0, plain), area(geo.InferWidth(plain), plain); got != want {
		t.Errorf("no measured width covers %.1f m², want the inferred width's %.1f", got, want)
	}
}

func TestTagWidthBasis(t *testing.T) {
	for _, tt := range []struct {
		name string
		src  string
		tags map[string]string
		want string
	}{
		{"width", SourceOverpass, map[string]string{"highway": "residential", "width": "8", "lanes": "2"}, "width"},
		{"unparsable width falls to lanes", SourceOverpass, map[string]string{"highway": "residential", "width": "wide", "lanes": "2"}, "lanes"},
		{"class", SourceOverpass, map[string]string{"highway": "residential"}, "highway"},
		{"an agency's width is not read", SourceArcGIS, map[string]string{"highway": "residential", "width": "36"}, "highway"},
	} {
		f := Feature{SourceAPI: tt.src, Tags: tt.tags}
		if got := TagWidthBasis(f); got != tt.want {
			t.Errorf("%s: TagWidthBasis = %q, want %q", tt.name, got, tt.want)
		}
	}
}
