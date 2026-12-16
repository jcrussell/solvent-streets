package streetwidth

import (
	"strings"
	"testing"

	"github.com/jcrussell/solvent-streets/internal/db"
	"github.com/jcrussell/solvent-streets/internal/resource"
)

// TestCarriageway_AgencyWidthIsNotAnInput: an agency's width, an ArcGIS
// row's (in the agency's unit) or a MassGIS import's (a right of way, here
// marked only by its attribution), reaches neither the sample's width tag
// nor the tags the street model reads, and InferWidthM is compute's width
// (resource.TagWidth); an OSM way's own width does. The stored tags are
// left as they are.
func TestCarriageway_AgencyWidthIsNotAnInput(t *testing.T) {
	const line = `{"type":"LineString","coordinates":[[-121.77,37.69],[-121.765,37.69]]}`
	for _, tc := range []struct {
		name, source, attribution string
		want                      string
	}{
		{"arcgis", resource.SourceArcGIS, "", ""},
		{"massgis", resource.SourceOverpass, "Office of Geographic and Environmental Information (MassGIS)", ""},
		{"osm", resource.SourceOverpass, "", "36"},
	} {
		tags := map[string]string{"highway": "residential", "width": "36"}
		if tc.attribution != "" {
			tags["attribution"] = tc.attribution
		}
		road := db.Feature{ID: "r", SourceAPI: tc.source, GeometryJSON: line, Tags: tags}
		c, ok := carriageway("Testville", road)
		if !ok {
			t.Fatalf("%s: not a carriageway", tc.name)
		}
		if c.WidthTag != tc.want || strings.Contains(c.Tags, `"width"`) != (tc.want != "") {
			t.Errorf("%s: width tag %q, tags %s; want width %q", tc.name, c.WidthTag, c.Tags, tc.want)
		}
		if want := resource.TagWidth(resource.Feature{SourceAPI: tc.source, Tags: tags}); c.InferWidthM != want {
			t.Errorf("%s: InferWidthM %v, want compute's %v", tc.name, c.InferWidthM, want)
		}
		if road.Tags["width"] != "36" {
			t.Errorf("%s: the stored tags lost their width", tc.name)
		}
	}
}
