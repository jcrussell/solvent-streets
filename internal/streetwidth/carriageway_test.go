package streetwidth

import (
	"strings"
	"testing"

	"github.com/jcrussell/solvent-streets/internal/db"
	"github.com/jcrussell/solvent-streets/internal/resource"
)

// TestCarriageway_AgencyWidthIsNotAnInput: an ArcGIS row's width is in the
// agency's unit, so it reaches neither the sample's width tag nor the tags
// the street model reads; an OSM way's width does.
func TestCarriageway_AgencyWidthIsNotAnInput(t *testing.T) {
	const line = `{"type":"LineString","coordinates":[[-121.77,37.69],[-121.765,37.69]]}`
	for _, tc := range []struct {
		source string
		want   string
	}{{resource.SourceArcGIS, ""}, {resource.SourceOverpass, "36"}} {
		road := db.Feature{ID: "r", SourceAPI: tc.source, GeometryJSON: line,
			Tags: map[string]string{"highway": "residential", "width": "36"}}
		c, ok := carriageway("Testville", road)
		if !ok {
			t.Fatalf("%s: not a carriageway", tc.source)
		}
		if c.WidthTag != tc.want || strings.Contains(c.Tags, `"width"`) != (tc.want != "") {
			t.Errorf("%s: width tag %q, tags %s; want width %q", tc.source, c.WidthTag, c.Tags, tc.want)
		}
	}
}
