package resource

import (
	"cmp"
	"math"
	"slices"
	"strings"

	"github.com/jcrussell/solvent-streets/internal/geo"
	"github.com/jcrussell/solvent-streets/internal/stats"
)

// The constants of the fill ResolveWidths gives a road that has no reading
// of its own. They are compute logic: changing one changes what a compute
// stores (config.ComputeEpoch).
const (
	// fillNearest is how many of the nearest read roads of a road's class and
	// direction its width is averaged from.
	fillNearest = 5
	// fillNearM is how far, midpoint to midpoint, such a road may be.
	fillNearM = 400.0
	// fillNearMin is how many of them there must be within fillNearM.
	fillNearMin = 3
	// fillPriorK is how many readings the cross-city mean (widthPrior) counts
	// for where a city's class mean is taken: with n effective readings the
	// city's own mean has weight n/(n+fillPriorK). It is the variance of
	// widths within a city over the variance of class means between cities,
	// pooled over the eight groups of widthPrior; the per-group estimates
	// are too uncertain to tell apart from it.
	fillPriorK = 4.5
)

// widthPrior is the mean measured width, in meters, of each class and
// direction across cities: what an unread road's width is taken from when
// its city read few roads of its class and direction or none, which is
// every road of these classes in a city with no readings. A class that is
// not here has no class width at all, and its unread roads are left to
// their tags.
//
// The values are the means over the sampled streets of 30 US cities, read
// curb to curb by the width reader on NAIP 2024 imagery (2026-11).
// The table and fillPriorK are compute logic like the constants above.
var widthPrior = map[widthGroup]float64{
	{class: "residential", oneway: false}: 9.19,
	{class: "residential", oneway: true}:  7.62,
	{class: "tertiary", oneway: false}:    11.34,
	{class: "tertiary", oneway: true}:     8.54,
	{class: "secondary", oneway: false}:   13.14,
	{class: "secondary", oneway: true}:    9.57,
	{class: "primary", oneway: false}:     15.54,
	{class: "primary", oneway: true}:      10.69,
}

// MeasuredWidthClass reports whether roads of highway class are ones the
// width reader measures (streetwidth.SampleClasses), the classes widthPrior
// holds. Only a reading of a road of such a class takes part in
// ResolveWidths: a reading kept by way id on a road since retagged to
// another class (a residential street become a service road) is not used,
// and so no road of a class the reader does not measure is filled from one.
func MeasuredWidthClass(class string) bool {
	_, ok := widthPrior[widthGroup{class: class}]
	return ok
}

// usableReading is road f's own reading, ok false when it has none that
// ResolveWidths uses: no positive width, or a road of a class the reader does
// not measure (MeasuredWidthClass).
func usableReading(f Feature, read map[string]WidthReading) (WidthReading, bool) {
	r, ok := read[f.ID]
	if !ok || !(r.WidthM > 0) || !MeasuredWidthClass(groupOf(f).class) {
		return WidthReading{}, false
	}
	return r, true
}

// WidthReading is one road's measured width and what it stands for.
type WidthReading struct {
	WidthM float64
	// RepresentsM is the meters of street the reading stands for where the
	// city's class mean is taken (the attribute's represents): the same for
	// every street of a length-proportional sample, so their mean is a
	// plain one. 0 is the road's own length, which makes the mean of a city
	// measured street by street a length-weighted one.
	RepresentsM float64
}

// WidthSource is where a road's width comes from.
type WidthSource string

// The sources, in the order ResolveWidths tries them.
const (
	WidthFromTags  WidthSource = ""      // its tags (geo.InferWidth): no measurement reaches it
	WidthFromRead  WidthSource = "read"  // its own reading
	WidthFromName  WidthSource = "name"  // read roads of the same name, class and direction
	WidthFromNear  WidthSource = "near"  // the nearest read roads of its class and direction
	WidthFromClass WidthSource = "class" // the city's read roads of its class and direction, shrunk toward widthPrior
	WidthFromPrior WidthSource = "prior" // widthPrior alone
)

// Local reports whether a width from s was measured on the city's own
// streets: the road's reading, or readings of its namesakes or neighbors.
func (s WidthSource) Local() bool {
	switch s {
	case WidthFromRead, WidthFromName, WidthFromNear:
		return true
	case WidthFromClass, WidthFromPrior, WidthFromTags:
	}
	return false
}

// String is s as a label: its value, or "tags" for WidthFromTags.
func (s WidthSource) String() string {
	if s == WidthFromTags {
		return "tags"
	}
	return string(s)
}

// WidthBasis counts the roads ResolveWidths looked at by where each one's
// width comes from.
type WidthBasis struct {
	Read     int // its own reading
	Name     int // read roads of the same name, class and direction
	Near     int // the nearest read roads of its class and direction
	Class    int // the city's read roads of its class and direction, shrunk toward widthPrior
	Prior    int // widthPrior alone: the city read no road of its class and direction
	Inferred int // none of those: left to its tags
	// Unmatched is not a road but a reading: one of no road the city has
	// now, or of a road now of a class the reader does not measure
	// (MeasuredWidthClass), which took no part. Its road was re-ingested
	// under another id or retagged, or it was measured for another city.
	Unmatched int
}

// countWidth adds to b one road whose width comes from src.
func countWidth(b *WidthBasis, src WidthSource) {
	switch src {
	case WidthFromRead:
		b.Read++
	case WidthFromName:
		b.Name++
	case WidthFromNear:
		b.Near++
	case WidthFromClass:
		b.Class++
	case WidthFromPrior:
		b.Prior++
	case WidthFromTags:
		b.Inferred++
	}
}

// widthGroup is the roads one road's width may be filled from: those of its
// highway class (the first value of the tag) and direction of travel.
type widthGroup struct {
	class  string
	oneway bool
}

// readRoad is a road with a reading, as the fill uses it.
type readRoad struct {
	id         string
	width      float64
	represents float64 // meters of street the reading stands for; 0 for its own length
	x, y       float64 // midpoint, projected
	length     float64 // projected meters; 0 when the geometry gave none
}

// ResolveWidths sets WidthM on the road features of a city from read, the
// measured curb-to-curb width of some of them by feature id, and reports
// where each road's width comes from. A road with a reading takes it. Any
// other takes, in this order:
//
//  1. the mean of the read roads with its name, class and direction;
//  2. the mean of the fillNearest nearest read roads of its class and
//     direction, when at least fillNearMin of them lie within fillNearM;
//  3. the mean of the city's read roads of its class and direction, each
//     weighted by the meters of street it stands for (WidthReading), shrunk
//     toward the cross-city mean of the class and direction (widthPrior):
//     (n*mean + fillPriorK*prior) / (n + fillPriorK), where n is the
//     effective number of readings, (sum a)^2 / sum a^2 over the weights a;
//  4. that cross-city mean alone, when the city read no road of the class
//     and direction, as in a city with no readings at all;
//  5. nothing, for a class widthPrior does not hold: WidthM stays 0 and the
//     road's tags decide (geo.InferWidth).
//
// Only readings of roads of the classes the reader measures take part
// (MeasuredWidthClass): a road of another class keeps its tags' width even
// when a reading is stored for it, and fills no other road.
//
// Steps 1 and 2 are plain means of readings; what a reading stands for
// matters only to the class mean. Where any read road of a class and
// direction stands for street beyond itself, its readings are a sample drawn
// for the class mean, and that mean is of them alone: other readings of the
// class, of streets that happened to be in the imagery fetched for the
// sample, still give their own roads, namesakes and neighbors their width,
// but are no sample of the city (in a pilot of ten cities they read the
// tertiary class 0.27 m wider than its sample, one-way secondary 1.2 m).
//
// The fill ranks above a road's own width tag: a curb-to-curb reading, of a
// neighbor or of the same class in other cities, is better evidence of a
// street's width than a tag whose meaning varies by importer. Only readings
// of roads in features take part, because a reading whose road is gone has
// no name, class or place: a city whose stored readings all name roads a
// re-ingest has since replaced is filled as a city with none.
//
// It returns a copy of features. The result depends only on features, in
// their order, and read.
func ResolveWidths(features []Feature, read map[string]WidthReading, proj geo.Projector) ([]Feature, WidthBasis) {
	var basis WidthBasis
	fill := newWidthFill(features, read, proj)
	out := slices.Clone(features)
	for i := range out {
		f := &out[i]
		if r, ok := usableReading(*f, read); ok {
			f.WidthM, f.WidthFrom, f.WidthStandsForM = r.WidthM, WidthFromRead, max(r.RepresentsM, 0)
		} else {
			f.WidthM, f.WidthFrom = fill.width(*f)
		}
		countWidth(&basis, f.WidthFrom)
	}
	for _, r := range read {
		if r.WidthM > 0 {
			basis.Unmatched++
		}
	}
	basis.Unmatched = max(0, basis.Unmatched-basis.Read)
	return out, basis
}

// widthFill is what a city's readings say about a road without one.
type widthFill struct {
	proj   geo.Projector
	byName map[widthGroup]map[string][]float64 // readings by group and road name
	index  map[widthGroup]*nearIndex           // read roads by place
	class  map[widthGroup]float64              // the shrunk mean of groups with readings and a prior
}

// newWidthFill gathers the readings of the roads in features.
func newWidthFill(features []Feature, read map[string]WidthReading, proj geo.Projector) *widthFill {
	fill := &widthFill{proj: proj, byName: map[widthGroup]map[string][]float64{},
		index: map[widthGroup]*nearIndex{}, class: map[widthGroup]float64{}}
	groups := map[widthGroup][]readRoad{}
	for _, f := range features {
		reading, ok := usableReading(f, read)
		if !ok {
			continue
		}
		w := reading.WidthM
		g := groupOf(f)
		if name := roadName(f); name != "" {
			if fill.byName[g] == nil {
				fill.byName[g] = map[string][]float64{}
			}
			fill.byName[g][name] = append(fill.byName[g][name], w)
		}
		if x, y, length, ok := LineMidpoint(f, proj); ok {
			groups[g] = append(groups[g], readRoad{id: f.ID, width: w, represents: reading.RepresentsM, x: x, y: y, length: length})
		}
	}
	for g, roads := range groups {
		fill.index[g] = newNearIndex(roads)
		if prior, ok := widthPrior[g]; ok {
			if w, ok := shrunkMean(sampleOf(roads), prior); ok {
				fill.class[g] = w
			}
		}
	}
	return fill
}

// WidthSampleGroups tells apart, among the road features of a city after
// ResolveWidths, the readings a class mean is taken from and the ones beside
// it. It returns a function reporting whether feature f's own reading is
// beside its group's sample: f is no sampled street itself, and some road of
// its highway value and direction is (sampleOf's rule, over the same
// features the fill reads). Such a reading gives its road, namesakes and
// neighbors a width but takes no part in the class mean. It is false for a
// road without a reading of its own.
func WidthSampleGroups(features []Feature) func(f Feature) bool {
	sampled := map[widthGroup]bool{}
	for _, f := range features {
		if f.WidthFrom == WidthFromRead && f.WidthStandsForM > 0 {
			sampled[groupOf(f)] = true
		}
	}
	return func(f Feature) bool {
		return f.WidthFrom == WidthFromRead && !(f.WidthStandsForM > 0) && sampled[groupOf(f)]
	}
}

// sampleOf is the roads of roads that stand for street beyond themselves,
// when any do, else all of them.
func sampleOf(roads []readRoad) []readRoad {
	var sample []readRoad
	for _, r := range roads {
		if r.represents > 0 {
			sample = append(sample, r)
		}
	}
	if len(sample) == 0 {
		return roads
	}
	return sample
}

// width is the width the readings give unread road f, 0 for none, and where
// it came from.
func (fill *widthFill) width(f Feature) (float64, WidthSource) {
	g := groupOf(f)
	if ws := fill.byName[g][roadName(f)]; len(ws) > 0 {
		return stats.Mean(ws), WidthFromName
	}
	if idx := fill.index[g]; idx != nil {
		if x, y, _, ok := LineMidpoint(f, fill.proj); ok {
			if ws := idx.nearest(x, y); len(ws) >= fillNearMin {
				return stats.Mean(ws), WidthFromNear
			}
		}
	}
	if prior, ok := widthPrior[g]; ok {
		if w, ok := fill.class[g]; ok {
			return w, WidthFromClass
		}
		return prior, WidthFromPrior
	}
	return 0, WidthFromTags
}

// RoadWidths is what the roads compute buffers carriageway f to and what its
// tags alone would have given, both in meters, with its centerline length
// and its midpoint (x, y) in proj. ok is false for a feature whose geometry
// gives no length, and for one whose width or tags' width is not a positive
// finite number (width=nan, lanes=1e308): the buffer refuses such a width,
// and it has no place in a mean.
func RoadWidths(f Feature, proj geo.Projector) (length, width, tagWidth, x, y float64, ok bool) {
	x, y, length, ok = LineMidpoint(f, proj)
	if !ok || length <= 0 {
		return 0, 0, 0, 0, 0, false
	}
	f = withoutAgencyWidth(f)
	width, tagWidth = pavementWidth(f), geo.InferWidth(f.Tags)
	if !(width > 0) || !(tagWidth > 0) || math.IsInf(width, 0) || math.IsInf(tagWidth, 0) {
		return 0, 0, 0, 0, 0, false
	}
	return length, width, tagWidth, x, y, true
}

// shrunkMean is the class width a city's read roads of one class and
// direction give: their mean, each weighted by the meters of street it
// stands for (its own length when it says none), shrunk toward prior by how
// few they effectively are. roads is in feature order, so the sums are the
// same on every run. ok is false when no road carries a weight.
func shrunkMean(roads []readRoad, prior float64) (float64, bool) {
	weight := func(r readRoad) float64 {
		if r.represents > 0 {
			return r.represents
		}
		return max(r.length, 0)
	}
	// Weights are taken relative to the largest, so that squaring one neither
	// overflows nor vanishes however large or small a stored amount is.
	var largest float64
	for _, r := range roads {
		largest = max(largest, weight(r))
	}
	if largest <= 0 || math.IsInf(largest, 0) {
		return 0, false
	}
	var sumA, sumA2, sumAW float64
	for _, r := range roads {
		a := weight(r) / largest
		if a <= 0 {
			continue
		}
		sumA += a
		sumA2 += a * a
		sumAW += a * r.width
	}
	if sumA <= 0 {
		return 0, false
	}
	n := sumA * sumA / sumA2
	return (n*(sumAW/sumA) + fillPriorK*prior) / (n + fillPriorK), true
}

func groupOf(f Feature) widthGroup {
	first, _, _ := strings.Cut(f.Tags["highway"], ";")
	return widthGroup{class: strings.TrimSpace(first), oneway: f.Tags["oneway"] == "yes"}
}

// roadName is the name a road is matched to its namesakes by: its name tag,
// else the name its source gave the row, "" for a road without one. Ingest
// names an unnamed OSM way after its kind (its highway or amenity value) for
// display; that is not a name, and taking it for one would make every
// unnamed service road in a city the namesake of every other.
func roadName(f Feature) string {
	if name := f.Tags["name"]; name != "" {
		return name
	}
	if f.Name == f.Tags["highway"] || f.Name == f.Tags["amenity"] {
		return ""
	}
	return f.Name
}

// LineMidpoint returns the point halfway along a line feature, in projected
// meters, and the line's length; for a MultiLineString, of its longest part,
// with the length of all parts. ok is false for any other geometry, and for
// a line without two points.
func LineMidpoint(f Feature, proj geo.Projector) (x, y, length float64, ok bool) {
	g, gtype, err := geo.GeoJSONToProjectedGeometry(f.GeometryJSON, proj)
	if err != nil {
		return 0, 0, 0, false
	}
	var parts [][][2]float64
	switch gtype {
	case geo.GeomLineString:
		parts = [][][2]float64{extractLineCoords(g)}
	case geo.GeomMultiLineString:
		mls, isMulti := g.AsMultiLineString()
		if !isMulti {
			return 0, 0, 0, false
		}
		for i := range mls.NumLineStrings() {
			parts = append(parts, geo.SequenceToCoords(mls.LineStringN(i).Coordinates()))
		}
	default:
		return 0, 0, 0, false
	}
	longest := -1.0
	for _, coords := range parts {
		if len(coords) < 2 {
			continue
		}
		line := geo.NewPolyline(coords)
		l := line.Length()
		length += l
		if l > longest {
			longest = l
			x, y = line.At(l / 2)
		}
	}
	return x, y, length, longest >= 0
}

// nearIndex finds the read roads near a point: a grid of fillNearM cells, so
// every road within fillNearM of a point is in the point's cell or one of the
// eight around it.
type nearIndex struct {
	cells map[[2]int][]readRoad
}

func nearCell(x, y float64) [2]int {
	return [2]int{int(math.Floor(x / fillNearM)), int(math.Floor(y / fillNearM))}
}

func newNearIndex(roads []readRoad) *nearIndex {
	idx := &nearIndex{cells: map[[2]int][]readRoad{}}
	for _, r := range roads {
		c := nearCell(r.x, r.y)
		idx.cells[c] = append(idx.cells[c], r)
	}
	return idx
}

// nearest returns the widths of the read roads within fillNearM of (x, y),
// the fillNearest nearest of them at most, nearest first; roads equally far
// are ordered by id.
func (idx *nearIndex) nearest(x, y float64) []float64 {
	type hit struct {
		d  float64
		id string
		w  float64
	}
	var hits []hit
	c := nearCell(x, y)
	for dx := -1; dx <= 1; dx++ {
		for dy := -1; dy <= 1; dy++ {
			for _, r := range idx.cells[[2]int{c[0] + dx, c[1] + dy}] {
				if d := math.Hypot(r.x-x, r.y-y); d <= fillNearM {
					hits = append(hits, hit{d, r.id, r.width})
				}
			}
		}
	}
	slices.SortFunc(hits, func(a, b hit) int {
		return cmp.Or(cmp.Compare(a.d, b.d), cmp.Compare(a.id, b.id))
	})
	if len(hits) > fillNearest {
		hits = hits[:fillNearest]
	}
	out := make([]float64, len(hits))
	for i, h := range hits {
		out[i] = h.w
	}
	return out
}
