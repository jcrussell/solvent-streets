// Package featurelist is what `pvmt roads|parking|sidewalks list` shows: one
// row per feature compute measures (cityfeatures), classified by the
// jurisdiction rules of this binary and sized at the width compute buffers
// it to, and the same rows narrowed by a Filter and added up by Group. It
// shows what the next compute would do, so a rule change can be seen, by
// size, before it is run: list `--group-by rule_tags` on two commits and
// join the rows.
package featurelist

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/jcrussell/solvent-streets/internal/filter"
	"github.com/jcrussell/solvent-streets/internal/forecast"
	"github.com/jcrussell/solvent-streets/internal/geo"
	"github.com/jcrussell/solvent-streets/internal/resource"

	"github.com/peterstace/simplefeatures/geom"
)

// Row is one feature as list shows it.
type Row struct {
	City   string
	ID     string
	Source string // the API it was ingested from (resource.SourceOverpass, ...)
	// Class is a road's class as compute files it (forecast.NormalizeClass),
	// the class 'pvmt roads metrics' reports; Kind is a lot's kind of parking
	// (resource.ParkingKind). A sidewalk has neither. The raw highway and
	// parking tags are in Tags.
	Class, Kind  string
	Jurisdiction string
	Rule         string // the ladder rung that decided Jurisdiction
	Oneway       bool   // oneway=yes, as the width priors read it
	// WidthM is the width compute buffers a road or sidewalk to, and
	// WidthSource where it comes from: a resource.WidthSource label, or for
	// a width from tags "tags:" and the tag it is read from
	// (resource.TagWidthBasis). A sidewalk's is "tags"; a lot has neither.
	WidthM      float64
	WidthSource string
	// LengthM is the projected length of a line inside the city boundary,
	// and Area that length times WidthM; a lot's Area is its whole projected
	// polygon's. Area is 0 for a
	// feature that is not pavement at ground level (an underground garage,
	// an unpaved lot or road: resource.PavedAtGround), which compute measures but
	// adds no paved area for. Unlike compute, which unions the buffered
	// shapes and clips them to the city, it counts overlaps twice, and a
	// lot that crosses the boundary whole.
	LengthM float64
	Area    float64
	Tags    map[string]string
}

// Rows is a row for each of a city's features of resource t (cityfeatures:
// the features compute measures, at its widths) inside its boundary b
// (RowOf), measured in b's projection.
func Rows(ctx context.Context, city string, t resource.Type, features []resource.Feature, b *geo.Boundary) []Row {
	return geo.ParallelMap(ctx, features, func(_ int, f resource.Feature) []Row {
		if r, inside := RowOf(city, t, f, b); inside {
			return []Row{r}
		}
		return nil
	}, nil)
}

// RowOf is feature f of resource t as a row, measured in b's projection,
// and whether any of it lies inside the boundary b. Features are stored by
// the boundary's bounding box, so some lie outside the city; each is
// counted as compute's summaries count it (results.LengthInside,
// SummarizeParking): a line by the length of it inside the boundary
// (geo.Boundary.LengthInside), and a polygon, which cannot be clipped so,
// whole when its center is inside. A feature whose geometry does not parse
// is inside, with no size.
func RowOf(city string, t resource.Type, f resource.Feature, b *geo.Boundary) (Row, bool) {
	j, rule := filter.Classify(f.Tags)
	r := Row{
		City: city, ID: f.ID, Source: f.SourceAPI,
		Jurisdiction: j.String(), Rule: string(rule),
		Oneway: f.Tags["oneway"] == "yes", Tags: f.Tags,
	}
	g, _, err := geo.GeoJSONToProjectedGeometry(f.GeometryJSON, b.Proj)
	switch t.Bare() { //nolint:exhaustive // the three pavement resources list
	case resource.TypeRoads:
		r.Class = forecast.NormalizeClass(f.Tags["highway"])
		r.WidthM, r.WidthSource = resource.BufferWidth(f), f.WidthFrom.String()
		if f.WidthFrom == resource.WidthFromTags {
			r.WidthSource += ":" + resource.TagWidthBasis(f)
		}
	case resource.TypeSidewalks:
		r.WidthM, r.WidthSource = geo.InferSidewalkWidth(f.Tags), resource.WidthFromTags.String()
	case resource.TypeParking:
		r.Kind = resource.ParkingKind(f.Tags)
	}
	if err != nil {
		return r, true
	}
	switch g.Type() {
	case geom.TypeLineString, geom.TypeMultiLineString:
		r.LengthM = b.LengthInside(g)
		if !(r.LengthM > 0) {
			return r, false
		}
		r.Area = r.LengthM * r.WidthM
	case geom.TypePolygon, geom.TypeMultiPolygon, geom.TypePoint, geom.TypeMultiPoint, geom.TypeGeometryCollection:
		if center := g.Centroid(); center.IsEmpty() || !b.Contains(center) {
			return r, false
		}
		r.Area = g.Area()
	}
	if !resource.PavedAtGround(f.Tags) {
		// compute measures no paved area under it (resource.AtSurface),
		// though a lot's spaces still count.
		r.Area = 0
	}
	return r, true
}

// Sort orders rows by city, then id.
func Sort(rows []Row) {
	slices.SortFunc(rows, func(a, b Row) int {
		return cmp.Or(cmp.Compare(a.City, b.City), cmp.Compare(a.ID, b.ID))
	})
}

// Filter narrows rows to those that match every field set ("" matches any)
// and every tag in Tags.
type Filter struct {
	Jurisdiction, Rule, Source, Class, Kind string
	Tags                                    []Tag
}

// A Tag is an OSM tag a row must carry: Key with Value, or with Value ""
// a row without Key, or with it empty.
type Tag struct{ Key, Value string }

// ParseTag reads a --tag value, key=value or key= .
func ParseTag(s string) (Tag, error) {
	k, v, ok := strings.Cut(s, "=")
	if !ok || k == "" {
		return Tag{}, fmt.Errorf("%q is not key=value (key= for a feature without the tag)", s)
	}
	return Tag{k, v}, nil
}

// Match reports whether r passes the filter.
func (f Filter) Match(r Row) bool {
	for _, t := range f.Tags {
		if r.Tags[t.Key] != t.Value {
			return false
		}
	}
	return match(f.Jurisdiction, r.Jurisdiction) && match(f.Rule, r.Rule) &&
		match(f.Source, r.Source) && match(f.Class, r.Class) && match(f.Kind, r.Kind)
}

func match(want, got string) bool { return want == "" || want == got }

// The keys rows can be grouped on (Group), in the order help lists them,
// and KeyTagPrefix and an OSM key.
const (
	KeyCity         = "city"
	KeySource       = "source"
	KeyClass        = "class"
	KeyKind         = "kind"
	KeyJurisdiction = "jurisdiction"
	KeyRule         = "rule"
	KeyOneway       = "oneway"
	KeyWidthSource  = "width_source"
	KeyRuleTags     = "rule_tags"
	// KeyTagPrefix and an OSM key, tag:highway, groups on that tag's value.
	KeyTagPrefix = "tag:"
)

// GroupKeys lists the fixed keys Group takes.
var GroupKeys = []string{KeyCity, KeySource, KeyClass, KeyKind, KeyJurisdiction, KeyRule, KeyOneway, KeyWidthSource, KeyRuleTags}

// TagKey is the OSM key of a tag:<key> group-by key, and whether key is one.
func TagKey(key string) (string, bool) {
	k, ok := strings.CutPrefix(key, KeyTagPrefix)
	return k, ok && k != ""
}

// UnknownKeyError is ParseGroupBy's error for a key not in GroupKeys and
// not tag:<key>.
type UnknownKeyError struct{ Key string }

func (e *UnknownKeyError) Error() string {
	return fmt.Sprintf("unknown group-by key %q (valid: %s, tag:<key>)", e.Key, strings.Join(GroupKeys, ", "))
}

// ParseGroupBy splits a comma-separated list of GroupKeys and tag:<key>
// keys, in the order given, dropping blanks and repeats. A fixed key may be
// spelled with hyphens (width-source), as flags are. An unknown key is an
// *UnknownKeyError.
func ParseGroupBy(s string) ([]string, error) {
	var keys []string
	for k := range strings.SplitSeq(s, ",") {
		k = strings.TrimSpace(k)
		if _, isTag := TagKey(k); !isTag {
			k = strings.ReplaceAll(k, "-", "_")
		}
		_, isTag := TagKey(k)
		switch {
		case k == "" || slices.Contains(keys, k):
		case !isTag && !slices.Contains(GroupKeys, k):
			return nil, &UnknownKeyError{k}
		default:
			keys = append(keys, k)
		}
	}
	return keys, nil
}

// value is r's value for key: a string, or for KeyOneway a bool.
func value(r Row, key string) any {
	switch key {
	case KeyCity:
		return r.City
	case KeySource:
		return r.Source
	case KeyClass:
		return r.Class
	case KeyKind:
		return r.Kind
	case KeyJurisdiction:
		return r.Jurisdiction
	case KeyRule:
		return r.Rule
	case KeyOneway:
		return r.Oneway
	case KeyWidthSource:
		return r.WidthSource
	case KeyRuleTags:
		return Signature(r.Tags)
	}
	if k, ok := TagKey(key); ok {
		return r.Tags[k]
	}
	panic("featurelist: unknown group-by key " + key)
}

// Group is the rows that share a value for each of Keys.
type Group struct {
	Keys []string
	// Values are the group's value for each of Keys, in order: a string, or
	// for KeyOneway a bool. KeyRuleTags's is the Signature.
	Values       []any
	FeatureCount int
	LengthM      float64
	Area         float64
	widthLength  float64 // the sum of each row's length times its width
}

// Value is g's value for key, and whether g is grouped on it.
func (g Group) Value(key string) (any, bool) {
	if i := slices.Index(g.Keys, key); i >= 0 {
		return g.Values[i], true
	}
	return nil, false
}

// MeanWidthM is the group's width, each row's weighted by its length: 0
// for rows with no length (lots).
func (g Group) MeanWidthM() float64 {
	if g.LengthM <= 0 {
		return 0
	}
	return g.widthLength / g.LengthM
}

// Grouper adds rows up by keys (ParseGroupBy's) as they come, so rows can
// be added a city at a time and dropped.
type Grouper struct {
	keys  []string
	byKey map[string]*Group
}

// NewGrouper is a Grouper over keys.
func NewGrouper(keys []string) *Grouper {
	return &Grouper{keys: keys, byKey: map[string]*Group{}}
}

// Add counts rows into their groups.
func (gr *Grouper) Add(rows []Row) {
	values := make([]any, len(gr.keys))
	parts := make([]string, len(gr.keys))
	for _, r := range rows {
		for i, k := range gr.keys {
			values[i] = value(r, k)
			parts[i] = fmt.Sprint(values[i])
		}
		id := strings.Join(parts, "\x00")
		g := gr.byKey[id]
		if g == nil {
			g = &Group{Keys: gr.keys, Values: slices.Clone(values)}
			gr.byKey[id] = g
		}
		g.FeatureCount++
		g.LengthM += r.LengthM
		g.Area += r.Area
		g.widthLength += r.LengthM * r.WidthM
	}
}

// Groups is the groups so far, ordered by the keys' values in turn so that
// two runs give the same order.
func (gr *Grouper) Groups() []Group {
	groups := make([]Group, 0, len(gr.byKey))
	for _, g := range gr.byKey {
		groups = append(groups, *g)
	}
	slices.SortFunc(groups, func(a, b Group) int {
		for i := range a.Values {
			if c := compareValues(a.Values[i], b.Values[i]); c != 0 {
				return c
			}
		}
		return 0
	})
	return groups
}

// GroupRows adds rows up by keys: Grouper over one batch.
func GroupRows(rows []Row, keys []string) []Group {
	gr := NewGrouper(keys)
	gr.Add(rows)
	return gr.Groups()
}

// compareValues orders two values of one key: strings as strings, false
// before true.
func compareValues(a, b any) int {
	if a, ok := a.(bool); ok {
		b, _ := b.(bool)
		return cmp.Compare(boolRank(a), boolRank(b))
	}
	as, _ := a.(string)
	bs, _ := b.(string)
	return cmp.Compare(as, bs)
}

func boolRank(b bool) int {
	if b {
		return 1
	}
	return 0
}

// SignatureKeys are the tags Signature keeps: every tag the jurisdiction
// rules and the width inference read. Two features that agree on all of
// them are classified alike. (The marks of a MassGIS import, which drop a
// width tag, are not among them: each feature's width is taken on its own
// tags.)
var SignatureKeys = []string{
	"highway", "service", "footway", "amenity", "parking",
	"ref", "operator", "network", "owner", "ownership", "operator:type",
	"access", "motorcar", "motor_vehicle", "vehicle", "foot", "bicycle", "bus", "psv",
	"oneway", "lanes", "width",
	"parking:both", "parking:left", "parking:right",
	"parking:lane:both", "parking:lane:left", "parking:lane:right",
	"parking:lane:both:parallel", "parking:lane:both:diagonal", "parking:lane:both:perpendicular",
	"parking:lane:left:parallel", "parking:lane:left:diagonal", "parking:lane:left:perpendicular",
	"parking:lane:right:parallel", "parking:lane:right:diagonal", "parking:lane:right:perpendicular",
	"bridge", "tunnel", "layer", "building", "building:levels", "parking:levels", "capacity",
	"surface",
}

// Signature is the tags of SignatureKeys that tags holds, as a JSON object
// with its keys sorted.
func Signature(tags map[string]string) string {
	kept := map[string]string{}
	for _, k := range SignatureKeys {
		if v, ok := tags[k]; ok {
			kept[k] = v
		}
	}
	// A map of strings always marshals; its keys marshal sorted.
	b, err := json.Marshal(kept)
	if err != nil {
		panic(err)
	}
	return string(b)
}
