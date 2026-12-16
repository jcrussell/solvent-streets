package resource

import (
	"context"
	"fmt"
	"maps"
	"strings"

	"github.com/jcrussell/solvent-streets/internal/geo"

	"github.com/peterstace/simplefeatures/geom"
)

type Pavement struct{}

func (p *Pavement) Type() Type            { return TypeRoads }
func (p *Pavement) HasCohorts() bool      { return true }
func (p *Pavement) AsphaltSurfaced() bool { return true }

func (p *Pavement) OverpassQuery(bbox [4]float64) string {
	return fmt.Sprintf(`[out:json][timeout:%d];
(
  way["highway"]["highway"!~"^(proposed|construction|bridleway|steps|footway|cycleway|path|track|pedestrian|corridor)$"](%f,%f,%f,%f);
);
out geom;`, OverpassTimeoutS, bbox[0], bbox[1], bbox[2], bbox[3])
}

// BufferFeaturesPaired buffers each carriageway by its width (pavementWidth).
// Stored ways that are not carriageways (notCarriageway) are left out.
func (p *Pavement) BufferFeaturesPaired(ctx context.Context, features []Feature, proj geo.Projector) []BufferedFeature {
	carriageways := Carriageways(features)
	for i, f := range carriageways {
		carriageways[i] = WithoutAgencyWidth(f)
	}
	return bufferFeaturesPaired(ctx, carriageways, proj, pavementWidth)
}

// pavementWidth is the width a carriageway is buffered to: its measured
// width when it has one, as it stands (a curb-to-curb width already holds
// the parking lanes geo.InferWidth would add), else the width its tags imply.
func pavementWidth(f Feature) float64 {
	if f.WidthM > 0 {
		return f.WidthM
	}
	return geo.InferWidth(f.Tags)
}

// BufferWidth is the width compute buffers carriageway f to: its measured
// width, else its tags' less an agency's width (WithoutAgencyWidth).
func BufferWidth(f Feature) float64 {
	return pavementWidth(WithoutAgencyWidth(f))
}

// TagWidth is the width f's tags imply as compute reads them: geo.InferWidth
// over its tags less a width that is an agency's figure (WithoutAgencyWidth).
func TagWidth(f Feature) float64 {
	return geo.InferWidth(WithoutAgencyWidth(f).Tags)
}

// TagWidthBasis names the tag TagWidth reads f's width from: "width", or
// "lanes", or else "highway", its class's default (geo.InferWidth's order).
func TagWidthBasis(f Feature) string {
	return geo.InferWidthBasis(WithoutAgencyWidth(f).Tags)
}

// WithoutAgencyWidth returns f without a "width" tag that is an agency's
// figure rather than a pavement width, so the road is measured on its class:
//
//   - an ArcGIS row's: an agency layer's attributes are stored as tags, and
//     its width is in the agency's unit, almost always feet, with no unit in
//     the value; read as an OSM width, a bare number in meters, a 36 ft
//     street would be buffered as a 36 m one.
//   - an OSM way's from the 2007 MassGIS import (massGISImport), which is
//     the street's right-of-way: residential p50 12.2 m (40 ft), including
//     one-lane one-way streets. It is 91-95% of the streets of the eight
//     Massachusetts corpus cities. The measured-width fill already replaces
//     it on the four classes with a prior; this is for the rest
//     (unclassified, links, service), about 0.3-1.5% of each city's area.
func WithoutAgencyWidth(f Feature) Feature {
	if f.SourceAPI != SourceArcGIS && !massGISImport(f.Tags) {
		return f
	}
	if _, ok := f.Tags["width"]; !ok {
		return f
	}
	f.Tags = maps.Clone(f.Tags)
	delete(f.Tags, "width")
	return f
}

// massGISImport reports whether an OSM way came from the 2007 MassGIS road
// import, by any of the marks the import left: a massgis:way_id, a source
// naming the import (alone or in a ';' list, "massgis_import_v0.1_2007..."),
// or its attribution. A later mapper's width on such a way cannot be told
// from the import's, so it goes too; of 49,000 width-tagged MassGIS ways in
// the corpus, under 100 name a source beside the import.
//
// The street-width model has a MassGIS check of its own
// (internal/streetwidth, StreetValues), which decides whether a width tag is
// one of the model's inputs. It is deliberately separate: it is part of the
// fitted model, whose inputs must stay as they were when it was fitted,
// while this one decides what compute buffers.
func massGISImport(tags map[string]string) bool {
	if tags["massgis:way_id"] != "" {
		return true
	}
	for s := range strings.SplitSeq(strings.ToLower(tags["source"]), ";") {
		if strings.HasPrefix(strings.TrimSpace(s), "massgis_import") {
			return true
		}
	}
	return strings.Contains(strings.ToLower(tags["attribution"]), "massgis")
}

// notCarriageway lists the highway values the roads query stores that are not
// a road surface a vehicle drives along: things beside or on a road (a
// platform, a bus stop, an island), places (services, a rest area), ways that
// are not there (planned, demolished, razed) and tracks no road budget pays
// for (a raceway, a guided busway, an escape lane). With no width rule of
// their own they would each be buffered as a 5.5 m street. It is a deny list
// of the values measured in the corpus, 5,032 of 9,042,805 road features
// (platform 1,689, raceway 1,176, elevator 861, bus_stop 435, services 338),
// because an agency feed may put anything in a highway field and an unknown
// value is more likely a road than not.
var notCarriageway = map[string]bool{
	"platform": true, "elevator": true, "bus_stop": true, "services": true,
	"rest_area": true, "planned": true, "traffic_island": true, "raceway": true,
	"bus_guideway": true, "emergency_bay": true, "escape": true,
	"crossing": true, "via_ferrata": true, "ladder": true, "street_lamp": true,
	"trailhead": true, "traffic_calming": true, "mini_roundabout": true,
	"turning_loop": true, "hitchhiking": true, "emergency_access_point": true,
	"demolished": true, "destroyed": true, "removed": true, "razed": true,
	"abandoned": true, "disused": true, "closed": true, "no": true,
}

// Carriageways returns the road features that are road surfaces, in order:
// what the roads compute measures and service routing drives on.
func Carriageways(features []Feature) []Feature {
	out := make([]Feature, 0, len(features))
	for _, f := range features {
		if IsCarriageway(f.Tags) {
			out = append(out, f)
		}
	}
	return out
}

// IsCarriageway reports whether a road feature's tags describe a road
// surface. A feature with several highway values is judged on its first.
func IsCarriageway(tags map[string]string) bool {
	first, _, _ := strings.Cut(tags["highway"], ";")
	return !notCarriageway[strings.TrimSpace(first)]
}

func extractLineCoords(g geom.Geometry) [][2]float64 {
	ls, ok := g.AsLineString()
	if !ok {
		return nil
	}
	return geo.SequenceToCoords(ls.Coordinates())
}
