package streetwidth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"math/rand/v2"
	"slices"
	"strconv"

	"github.com/peterstace/simplefeatures/geom"

	"github.com/jcrussell/solvent-streets/internal/config"
	"github.com/jcrussell/solvent-streets/internal/db"
	"github.com/jcrussell/solvent-streets/internal/filter"
	"github.com/jcrussell/solvent-streets/internal/geo"
	"github.com/jcrussell/solvent-streets/internal/resource"
)

// SampleClasses are the highway classes a street's width is measured for.
var SampleClasses = []string{"primary", "residential", "secondary", "tertiary"}

// Roads is where a city's stored roads are read from, by the city's slug:
// db.RootStore.
type Roads interface {
	CityRoads(ctx context.Context, slug string) (db.CityRoads, error)
	CityRoadsDigest(ctx context.Context, slug string) (string, error)
}

// A StreetDraw says which streets of the stored cities to draw and where on
// each to measure.
//
// A run draws one city at a time, every class at once (DrawEvery, and Total
// for a sample). The several cities, the quotas by class and the counts by
// class (ClassDraw) are what the corpus behind docs/widths.md was drawn
// with, and are kept because they decide the order the points are shuffled
// into crop names: a stored run's draw digest (Drawn.Draw), which a review
// checks, and the crop names its readings are kept under are reproduced
// only by this draw.
type StreetDraw struct {
	// Cities are the cities' names, as the database has them.
	Cities []string
	// Want is how many segments to draw of each class in each city. A class
	// with fewer candidates than that has every one drawn, which is how a
	// whole city is drawn (DrawEvery).
	Want map[string]int
	// Total, when positive, is used in place of Want: that many segments
	// are drawn of the city's sampled classes together, so each class has
	// its share of the city's street length in the draw.
	Total int
	Seed  uint64
	// PerSegment is how many points a drawn segment is measured at, about
	// its middle (see SamplePoints). With Along set, a segment is measured
	// all along it instead, at points that many meters apart (see
	// AlongPoints).
	PerSegment int
	Along      float64
}

// A ClassDraw counts what was drawn of one class in one city. A run reads
// no count: they come with the draw stored runs are reproduced by (see
// StreetDraw), and say what it drew.
type ClassDraw struct {
	City, Class               string
	Drawn, Candidates, Points int
}

// candidate is a segment that may be drawn, with the places on it to measure.
type candidate struct {
	Sample
	points []Point
	// junctions is how many of the segment's vertices another carriageway shares.
	junctions int
}

// DrawStreets draws the street segments to measure from the roads stored in
// db: for each city and class, or for each city with d.Total set, a seeded
// sample (see Draw) of the segments compute counts as the city's own road
// surface, the population road area is summed over. It returns one Sample per measuring point, in a shuffled order
// under opaque crop names, so a measurer cannot tell which crops are of one
// street; every candidate segment, with its length and whether it was drawn;
// and the counts by city and class.
func DrawStreets(ctx context.Context, db Roads, d StreetDraw) ([]Sample, []Candidate, []ClassDraw, error) {
	var samples []Sample
	var population []Candidate
	var counts []ClassDraw
	for _, city := range d.Cities {
		byClass, others, err := cityCandidates(ctx, db, city, d.PerSegment, d.Along)
		if err != nil {
			return nil, nil, nil, err
		}
		drawn, candidates, classes := drawCity(city, byClass, d, others)
		samples = append(samples, drawn...)
		population = append(population, candidates...)
		counts = append(counts, classes...)
	}
	// The shuffle hides a street's points among the others' from a measurer
	// (a reader needs no such thing), and is kept because the crop names a
	// stored run's readings are kept under, and its draw digest, follow it.
	rng := rand.New(rand.NewPCG(d.Seed, 0)) //nolint:gosec // a reproducible order, not a secret
	rng.Shuffle(len(samples), func(i, j int) { samples[i], samples[j] = samples[j], samples[i] })
	// Crop names are zero-padded to one width: three digits, or as many as
	// the count needs, so that names stay unique past 999 samples.
	width := max(3, len(strconv.Itoa(len(samples))))
	for i := range samples {
		samples[i].Crop = fmt.Sprintf("c%0*d", width, i+1)
	}
	return samples, population, counts, nil
}

// drawCity makes d's draw of one city's candidates by class: d.Want of each
// class, or with d.Total set that many of the sampled classes taken together.
// It returns what drawClass does and the counts by class, in class order.
func drawCity(city string, byClass map[string][]candidate, d StreetDraw, others func(Sample) [][][2]float64) ([]Sample, []Candidate, []ClassDraw) {
	var samples []Sample
	var population []Candidate
	if d.Total > 0 {
		var pooled []candidate
		for _, class := range SampleClasses {
			pooled = append(pooled, byClass[class]...)
		}
		samples, population = drawClass(pooled, d.Total, d.Seed, others)
	} else {
		for _, class := range slices.Sorted(maps.Keys(d.Want)) {
			drawn, candidates := drawClass(byClass[class], d.Want[class], d.Seed, others)
			samples = append(samples, drawn...)
			population = append(population, candidates...)
		}
	}
	classes := slices.Sorted(maps.Keys(d.Want))
	if d.Total > 0 {
		classes = SampleClasses
	}
	counts := make([]ClassDraw, len(classes))
	at := map[string]int{}
	for i, class := range classes {
		counts[i], at[class] = ClassDraw{City: city, Class: class}, i
	}
	for _, c := range population {
		counts[at[c.Class]].Candidates++
		if c.Drawn {
			counts[at[c.Class]].Drawn++
		}
	}
	for _, s := range samples {
		counts[at[s.Class]].Points++
	}
	return samples, population, counts
}

// drawClass draws want of one class's candidates and returns a Sample per
// measuring point of the drawn ones and every candidate with whether it was
// drawn.
func drawClass(candidates []candidate, want int, seed uint64, others func(Sample) [][][2]float64) ([]Sample, []Candidate) {
	points := map[string][]Point{}
	segments := make([]Sample, len(candidates))
	for i, c := range candidates {
		segments[i], points[c.ID] = c.Sample, c.points
	}
	drawn := Draw(segments, want, seed)
	isDrawn := map[string]bool{}
	for _, s := range drawn {
		isDrawn[s.ID] = true
	}
	population := make([]Candidate, 0, len(candidates))
	for _, c := range candidates {
		population = append(population, Candidate{
			ID: c.ID, City: c.City, Class: c.Class, Name: c.Name, LengthM: c.LengthM,
			Lanes: c.Lanes, Oneway: c.Oneway, WidthTag: c.WidthTag, InferWidthM: c.InferWidthM,
			Junctions: c.junctions, Lon: c.Lon, Lat: c.Lat, Drawn: isDrawn[c.ID],
		})
	}
	var samples []Sample
	for _, s := range drawn {
		for _, p := range points[s.ID] {
			s.Lon, s.Lat, s.Bearing = p.Lon, p.Lat, p.Bearing
			s.Others = others(s)
			samples = append(samples, s)
		}
	}
	return samples, population
}

// nearMeters is how close another carriageway's extent must come to a point
// for its centerline to be drawn on the point's crop.
const nearMeters = 40

// cityCandidates returns, by highway class, every segment of the city
// named name that compute measures in the city's own scope and that has a
// point to measure at (see SamplePoints) inside the city boundary. It also
// returns a function giving the other carriageway centerlines near a sample.
//
// A candidate's first point, which Draw orders candidates by, is the same
// whether along is set or not, so the same segments are drawn either way;
// with along set each is then measured at AlongPoints.
func cityCandidates(ctx context.Context, db Roads, name string, perSegment int, along float64) (map[string][]candidate, func(Sample) [][][2]float64, error) {
	bySource, uses, boundary, err := cityCarriageways(ctx, db, name)
	if err != nil {
		return nil, nil, err
	}
	kept, shared := preferredNetwork(bySource, uses)
	isJunction := func(p [2]float64) bool { return shared[p] > 1 }

	// A city's rows cover its whole bounding box; compute clips them to the
	// boundary, so a sample must lie inside it.
	var free []candidate
	var first [][2]float64
	for _, c := range kept {
		if c.points == nil {
			continue
		}
		for _, p := range c.Line {
			if isJunction(p) {
				c.junctions++
			}
		}
		if c.points, c.LengthM = SamplePoints(c.Line, isJunction, perSegment); len(c.points) > 0 {
			c.Lon, c.Lat, c.Bearing = c.points[0].Lon, c.points[0].Lat, c.points[0].Bearing
			if along > 0 {
				c.points = AlongPoints(c.Line, isJunction, along)
			}
			free = append(free, c)
			first = append(first, [2]float64{c.Lon, c.Lat})
		}
	}
	prepared, err := geo.PrepareBoundary(boundary)
	if err != nil {
		return nil, nil, fmt.Errorf("city %q boundary: %w", name, err)
	}
	inside := prepared.PointsInside(first)
	byClass := map[string][]candidate{}
	for i, c := range free {
		if inside[i] {
			byClass[c.Class] = append(byClass[c.Class], c)
		}
	}

	index := newLineIndex(kept)
	return byClass, index.near, nil
}

// preferredNetwork is the one road network a city is computed on, as
// resource.PreferredRoads picks it, and how many of its carriageways pass
// through each vertex: the Overpass rows when any exist, else every row.
func preferredNetwork(bySource map[string][]candidate, uses map[string]map[vertex]int) ([]candidate, map[vertex]int) {
	kept, shared := bySource[resource.SourceOverpass], uses[resource.SourceOverpass]
	if len(kept) > 0 {
		return kept, shared
	}
	shared = map[vertex]int{}
	for source, rows := range bySource {
		kept = append(kept, rows...)
		for v, n := range uses[source] {
			shared[v] += n
		}
	}
	return kept, shared
}

// vertex is a point of a centerline.
type vertex = [2]float64

// cityCarriageways reads the carriageways of the city named name: the rows by source, per source how many carriageways pass
// through each vertex (a vertex two of them share is a junction), and the
// city's boundary. Every carriageway row marks its source as present, as in
// resource.PreferredRoads, and may be the line beside a sample; only the
// city's own streets of a sampled class are candidates, marked by a non-nil
// points slice.
func cityCarriageways(ctx context.Context, roads Roads, name string) (map[string][]candidate, map[string]map[vertex]int, string, error) {
	stored, err := roads.CityRoads(ctx, config.Slugify(name))
	if errors.Is(err, db.ErrNoStoredRoads) {
		return nil, nil, "", fmt.Errorf("%w: ingest the city first ('pvmt all ingest')", err)
	}
	if err != nil {
		return nil, nil, "", err
	}
	bySource := map[string][]candidate{}
	uses := map[string]map[vertex]int{}
	for _, row := range stored.Roads {
		c, ok := carriageway(name, row)
		if !ok {
			continue
		}
		if uses[row.SourceAPI] == nil {
			uses[row.SourceAPI] = map[vertex]int{}
		}
		for _, p := range c.Line {
			uses[row.SourceAPI][p]++
		}
		bySource[row.SourceAPI] = append(bySource[row.SourceAPI], c)
	}
	return bySource, uses, stored.Boundary, nil
}

// carriageway makes a candidate of one stored road, or reports false for a
// row that is not a carriageway. Its points slice is non-nil when it is one
// of the city's own streets of a sampled class.
func carriageway(city string, road db.Feature) (candidate, bool) {
	if !resource.IsCarriageway(road.Tags) {
		return candidate{}, false
	}
	// An agency's width (an ArcGIS row's, or a MassGIS import's right of
	// way) is dropped as compute drops it, so InferWidthM is the width
	// compute gives the street and the model reads no width of that kind.
	// The model's own MassGIS check (StreetValues) stays as the forest was
	// fitted; this one also takes a way marked only by its attribution.
	tags := resource.WithoutAgencyWidth(resource.Feature{SourceAPI: road.SourceAPI, Tags: road.Tags}).Tags
	// The tags as they are stored, keys sorted, which is how a samples file
	// and the street model (orderedTags) take them.
	tagsJSON, err := json.Marshal(tags)
	if err != nil {
		return candidate{}, false
	}
	var c candidate
	c.Sample = Sample{
		ID: road.ID, City: city, Class: tags["highway"], Name: tags["name"],
		WidthTag: tags["width"], Lanes: tags["lanes"], Oneway: tags["oneway"], Source: tags["source"],
		InferWidthM: geo.InferWidth(tags), Tags: string(tagsJSON), Line: decodeLine(road.GeometryJSON),
	}
	if slices.Contains(SampleClasses, c.Class) {
		if filter.IsCity(tags) {
			c.points = []Point{}
		}
	}
	return c, true
}

// DrawEvery draws every street of the city named name, all along it: the
// points a run reads, under the crop names it reads them by, for as long as
// the city's stored roads are the ones the run drew from.
func DrawEvery(ctx context.Context, db Roads, name string) ([]Sample, []Candidate, error) {
	d := StreetDraw{Cities: []string{name}, Seed: drawSeed, PerSegment: allPoints, Along: alongSpacingM, Want: map[string]int{}}
	for _, class := range SampleClasses {
		d.Want[class] = math.MaxInt
	}
	samples, candidates, _, err := DrawStreets(ctx, db, d)
	return samples, candidates, err
}

// lineIndex finds the carriageways near a point without scanning a city's
// every one: an R-tree of their extents. The lines it gives are what
// scanning every carriageway's extent gives, in the city's order
// (TestLineIndex_FindsWhatAScanFinds): they are drawn on each point's crop
// and are part of the draw a stored run is read and reviewed by.
type lineIndex struct {
	kept  []candidate
	index *geo.GeomIndex
}

func newLineIndex(kept []candidate) *lineIndex {
	extents := make([]geom.Geometry, len(kept))
	for i, c := range kept {
		var env geom.Envelope
		for _, p := range c.Line {
			env = env.ExpandToIncludeXY(geom.XY{X: p[0], Y: p[1]})
		}
		// A line with no vertices has an empty extent, which the index
		// leaves out.
		extents[i] = env.AsGeometry()
	}
	return &lineIndex{kept: kept, index: geo.NewGeomIndexFromGeoms(extents)}
}

// near returns the centerlines of the carriageways, other than s's own,
// whose extent comes within nearMeters of s's point, in the city's order.
func (ix *lineIndex) near(s Sample) [][][2]float64 {
	dLat := nearMeters / geo.MetersPerDegreeEquator
	dLon := dLat / math.Cos(s.Lat*math.Pi/180)
	hits := ix.index.SearchIDs(geom.NewEnvelope(geom.XY{X: s.Lon - dLon, Y: s.Lat - dLat}, geom.XY{X: s.Lon + dLon, Y: s.Lat + dLat}))
	slices.Sort(hits)
	near := make([][][2]float64, 0, len(hits))
	for _, i := range hits {
		if ix.kept[i].ID != s.ID {
			near = append(near, ix.kept[i].Line)
		}
	}
	return near
}

// decodeLine returns the vertices of a stored road's GeoJSON LineString, or
// nil for any other geometry.
func decodeLine(geoJSON string) [][2]float64 {
	typ, parts := geo.LonLatParts(geoJSON)
	if typ != geo.GeomLineString || len(parts) == 0 {
		return nil
	}
	return parts[0]
}
