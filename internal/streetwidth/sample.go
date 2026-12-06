// Package streetwidth measures the curb-to-curb width of a city's streets
// from aerial imagery. It draws streets and the points to measure them at
// from a city's stored roads, makes an aerial crop of each point with a
// ruler across the street, and reads the two curbs off the crop with a
// fitted forest (Read), which costs nothing per street and so can read
// every street of a city. Run does this for a list of cities and writes
// each one's widths as a file 'pvmt widths import' stores; compute then
// buffers each road to its width. docs/widths.md says how well it reads.
package streetwidth

import (
	"cmp"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"math"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"

	"github.com/jcrussell/solvent-streets/internal/geo"
)

// Sample is one street segment drawn for measuring.
type Sample struct {
	// Crop is the opaque name the crop is shown under, so a measurer sees
	// neither the street's class nor its tags.
	Crop string
	// ID is the stored road's feature id, City the city's name.
	ID, City string
	// Class is the highway value the sample was drawn under.
	Class, Name string
	// Lon and Lat are the point to measure at (see SamplePoints); Bearing is
	// the street's compass direction there, in degrees. A segment measured at
	// several points has one Sample per point, alike but for these and Crop.
	Lon, Lat, Bearing float64
	LengthM           float64
	// WidthTag, Lanes, Oneway and Source are the OSM tags of those names.
	WidthTag, Lanes, Oneway, Source string
	// InferWidthM is what geo.InferWidth gives the segment today.
	InferWidthM float64
	// Line is the segment's vertices, lon/lat degrees.
	Line [][2]float64
	// Others are the other carriageway centerlines passing near the point: a
	// street's opposite direction when it is mapped as two lines, and side
	// streets. A measurer needs them to tell which pavement is this line's.
	Others [][][2]float64
	// Tags is the full tag set as JSON.
	Tags string
}

var sampleHeader = []string{
	"crop", "id", "city", "class", "name", "lon", "lat", "bearing", "length_m",
	"width_tag", "lanes", "oneway", "source", "infer_width_m", "line", "others", "tags",
}

// WriteSamples writes samples as CSV with a header row.
func WriteSamples(w io.Writer, samples []Sample) error {
	cw := csv.NewWriter(w)
	if err := cw.Write(sampleHeader); err != nil {
		return err
	}
	for _, s := range samples {
		others := make([]string, len(s.Others))
		for i, line := range s.Others {
			others[i] = formatLine(line)
		}
		if err := cw.Write([]string{
			s.Crop, s.ID, s.City, s.Class, s.Name,
			fmt.Sprintf("%.7f", s.Lon), fmt.Sprintf("%.7f", s.Lat),
			fmt.Sprintf("%.3f", s.Bearing), fmt.Sprintf("%.1f", s.LengthM),
			s.WidthTag, s.Lanes, s.Oneway, s.Source,
			fmt.Sprintf("%.2f", s.InferWidthM), formatLine(s.Line), strings.Join(others, "|"), s.Tags,
		}); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}

// Candidate is one candidate segment of a draw: a row of the population the
// sample stands for. A width model is fitted on the drawn streets and applied
// to all of them, so the columns are what such a model can use.
type Candidate struct {
	ID, City, Class, Name string
	LengthM               float64
	// Lanes, Oneway and WidthTag are the OSM tags of those names. A one-way
	// street is usually one half of a road mapped as two lines.
	Lanes, Oneway, WidthTag string
	// InferWidthM is what geo.InferWidth gives the segment today.
	InferWidthM float64
	// Junctions is how many of the segment's vertices another carriageway
	// shares, so LengthM over Junctions is its block length.
	Junctions int
	// Lon and Lat are the segment's first measuring point.
	Lon, Lat float64
	// Drawn is whether the segment is in the sample.
	Drawn bool
}

var populationHeader = []string{
	"id", "city", "class", "name", "length_m", "lanes", "oneway", "width_tag",
	"infer_width_m", "junctions", "lon", "lat", "drawn",
}

// WritePopulation writes streets as CSV with a header row.
func WritePopulation(w io.Writer, streets []Candidate) error {
	cw := csv.NewWriter(w)
	if err := cw.Write(populationHeader); err != nil {
		return err
	}
	for _, s := range streets {
		drawn := "0"
		if s.Drawn {
			drawn = "1"
		}
		if err := cw.Write([]string{
			s.ID, s.City, s.Class, s.Name, fmt.Sprintf("%.1f", s.LengthM),
			s.Lanes, s.Oneway, s.WidthTag, fmt.Sprintf("%.2f", s.InferWidthM),
			strconv.Itoa(s.Junctions), fmt.Sprintf("%.7f", s.Lon), fmt.Sprintf("%.7f", s.Lat), drawn,
		}); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}

// ReadSamples reads what WriteSamples wrote.
func ReadSamples(r io.Reader) ([]Sample, error) {
	recs, err := csv.NewReader(r).ReadAll()
	if err != nil {
		return nil, err
	}
	if len(recs) == 0 || !slices.Equal(recs[0], sampleHeader) {
		return nil, errors.New("samples: unexpected header")
	}
	var out []Sample
	for n, rec := range recs[1:] {
		s, err := parseSample(rec)
		if err != nil {
			return nil, fmt.Errorf("samples row %d: %w", n+2, err)
		}
		out = append(out, s)
	}
	return out, nil
}

func parseSample(rec []string) (Sample, error) {
	s := Sample{
		Crop: rec[0], ID: rec[1], City: rec[2], Class: rec[3], Name: rec[4],
		WidthTag: rec[9], Lanes: rec[10], Oneway: rec[11], Source: rec[12], Tags: rec[16],
	}
	var err error
	for i, dst := range []*float64{&s.Lon, &s.Lat, &s.Bearing, &s.LengthM} {
		if *dst, err = strconv.ParseFloat(rec[5+i], 64); err != nil {
			return s, err
		}
	}
	if s.InferWidthM, err = strconv.ParseFloat(rec[13], 64); err != nil {
		return s, err
	}
	if s.Line, err = parseLine(rec[14]); err != nil {
		return s, fmt.Errorf("line: %w", err)
	}
	if rec[15] == "" {
		return s, nil
	}
	for other := range strings.SplitSeq(rec[15], "|") {
		line, err := parseLine(other)
		if err != nil {
			return s, fmt.Errorf("others: %w", err)
		}
		s.Others = append(s.Others, line)
	}
	return s, nil
}

func formatLine(line [][2]float64) string {
	pts := make([]string, len(line))
	for i, p := range line {
		pts[i] = fmt.Sprintf("%.7f %.7f", p[0], p[1])
	}
	return strings.Join(pts, ";")
}

func parseLine(text string) ([][2]float64, error) {
	var line [][2]float64
	for pt := range strings.SplitSeq(text, ";") {
		var p [2]float64
		if _, err := fmt.Sscanf(pt, "%f %f", &p[0], &p[1]); err != nil {
			return nil, err
		}
		line = append(line, p)
	}
	return line, nil
}

// junctionClearMeters is how far a sample point stays from any junction, so
// the ruler does not cross a side street's mouth or a curb return.
const junctionClearMeters = 15

// pointSpacingMeters separates the points measured on one segment: far
// enough that one parked car or one shadow does not cover two of them, near
// enough that the street has not changed.
const pointSpacingMeters = 20

// Point is one place on a segment to measure at.
type Point struct {
	Lon, Lat float64
	// Bearing is the street's compass direction there, taken across the ten
	// meters around the point so one short kinked segment does not set it.
	Bearing float64
}

// SamplePoints returns up to n places on line (lon/lat degrees) to measure
// at, and the line's whole length in meters. The first is the point nearest
// the line's middle that is at least 15 m along the line from every junction;
// the line's ends and every vertex isJunction reports count as junctions. The
// rest lie 20 m apart on either side of it, alternately, as far as the same
// junction-free stretch allows: several readings of one street catch what a
// single spot hides. No points are returned when the line has no stretch that
// clear.
func SamplePoints(line [][2]float64, isJunction func([2]float64) bool, n int) ([]Point, float64) {
	if len(line) < 2 {
		return nil, 0
	}
	w := newWalk(line)
	at, lo, hi, ok := clearStretch(line, w.cum, isJunction)
	if !ok {
		return nil, w.length()
	}
	var points []Point
	for k := 0; len(points) < n && k < 2*n; k++ {
		// Offsets 0, -20, +20, -40, +40, ...
		d := at + float64((k+1)/2)*pointSpacingMeters*float64(1-2*(k%2))
		if d < lo || d > hi {
			continue
		}
		points = append(points, w.point(d))
	}
	return points, w.length()
}

// AlongPoints returns places to measure at all along line (lon/lat degrees):
// in every stretch between junctions, as SamplePoints counts them, points
// spacing meters apart that keep 15 m from the junctions at its ends. A
// street read for its whole length is read at these.
func AlongPoints(line [][2]float64, isJunction func([2]float64) bool, spacing float64) []Point {
	if len(line) < 2 || spacing <= 0 {
		return nil
	}
	w := newWalk(line)
	var points []Point
	prev := 0.0
	for i := 1; i < len(line); i++ {
		if i < len(line)-1 && !isJunction(line[i]) {
			continue
		}
		from, to := prev+junctionClearMeters, w.cum[i]-junctionClearMeters
		prev = w.cum[i]
		if from > to {
			continue
		}
		// As many points as fit, centered in the stretch.
		n := int((to-from)/spacing) + 1
		start := (from + to - float64(n-1)*spacing) / 2
		for k := range n {
			points = append(points, w.point(start+float64(k)*spacing))
		}
	}
	return points
}

// walk is a line in projected meters with the distance along it to each
// vertex.
type walk struct {
	proj geo.Projector
	xy   [][2]float64
	cum  []float64
}

func newWalk(line [][2]float64) walk {
	w := walk{proj: geo.NewUTMProjector(line[0][0], line[0][1]), xy: make([][2]float64, len(line)), cum: make([]float64, len(line))}
	for i, p := range line {
		w.xy[i][0], w.xy[i][1] = w.proj.ToProjected(p[0], p[1])
		if i > 0 {
			w.cum[i] = w.cum[i-1] + math.Hypot(w.xy[i][0]-w.xy[i-1][0], w.xy[i][1]-w.xy[i-1][1])
		}
	}
	return w
}

func (w walk) length() float64 { return w.cum[len(w.cum)-1] }

// pos is the projected position d meters along the line.
func (w walk) pos(d float64) (float64, float64) {
	d = min(max(d, 0), w.length())
	i := 1
	for i < len(w.cum)-1 && w.cum[i] < d {
		i++
	}
	t := 0.0
	if seg := w.cum[i] - w.cum[i-1]; seg > 0 {
		t = (d - w.cum[i-1]) / seg
	}
	return w.xy[i-1][0] + t*(w.xy[i][0]-w.xy[i-1][0]), w.xy[i-1][1] + t*(w.xy[i][1]-w.xy[i-1][1])
}

// point is the place d meters along the line, with the street's direction
// taken across the ten meters around it.
func (w walk) point(d float64) Point {
	mx, my := w.pos(d)
	ax, ay := w.pos(d - 5)
	bx, by := w.pos(d + 5)
	var p Point
	p.Bearing = math.Mod(math.Atan2(bx-ax, by-ay)*180/math.Pi+360, 360)
	p.Lon, p.Lat = w.proj.FromProjected(mx, my)
	return p
}

// clearStretch walks the stretches of line between consecutive junctions and
// returns the position along it (meters; cum holds each vertex's) closest to
// the middle among those 15 m inside a stretch, with the range of positions
// that clear in the same stretch.
func clearStretch(line [][2]float64, cum []float64, isJunction func([2]float64) bool) (at, lo, hi float64, ok bool) {
	mid, best, prev := cum[len(cum)-1]/2, math.Inf(1), 0.0
	for i := 1; i < len(line); i++ {
		if i < len(line)-1 && !isJunction(line[i]) {
			continue
		}
		from, to := prev+junctionClearMeters, cum[i]-junctionClearMeters
		prev = cum[i]
		if from > to {
			continue
		}
		if p := min(max(mid, from), to); math.Abs(p-mid) < best {
			best, at, lo, hi = math.Abs(p-mid), p, from, to
		}
	}
	return at, lo, hi, !math.IsInf(best, 1)
}

// gridCells is the side of the grid Draw orders candidates by.
const gridCells = 4

// Draw picks n of cands with probability proportional to length, spread over
// the city. Candidates are ordered along a serpentine path through a 4x4 grid
// over their extent and then sampled systematically along cumulative length
// from a seeded random start. It returns fewer than n only when cands holds
// fewer. So the plain mean of a measurement over the
// draw estimates its length-weighted mean over cands, which is what road area
// depends on, and every part of the city is represented in proportion to the
// street length it holds: center and edge, old and new.
func Draw(cands []Sample, n int, seed uint64) []Sample {
	if n <= 0 || len(cands) == 0 {
		return nil
	}
	ordered, total := serpentine(cands)
	// A segment at least as long as the sampling step would be passed over
	// by several picks: it is taken outright and the rest share the picks
	// left, as often as that makes another segment that long.
	var out []Sample
	for {
		step := total / float64(n-len(out))
		rest := ordered[:0:0]
		for _, c := range ordered {
			if c.LengthM >= step && len(out) < n {
				out = append(out, c)
				total -= c.LengthM
			} else {
				rest = append(rest, c)
			}
		}
		if len(rest) == len(ordered) || len(out) == n {
			break
		}
		ordered = rest
	}
	if len(out) == n || total <= 0 {
		return out
	}
	rng := rand.New(rand.NewPCG(seed, seed)) //nolint:gosec // a reproducible sample, not a secret
	step := total / float64(n-len(out))
	next := rng.Float64() * step
	var cum float64
	for _, c := range ordered {
		cum += c.LengthM
		if cum > next && len(out) < n {
			out = append(out, c)
			next += step
		}
	}
	return out
}

// serpentine returns cands ordered along a back-and-forth path through a grid
// over their extent, then by id, and their summed length.
func serpentine(cands []Sample) ([]Sample, float64) {
	minLon, minLat := math.Inf(1), math.Inf(1)
	maxLon, maxLat := math.Inf(-1), math.Inf(-1)
	var total float64
	for _, c := range cands {
		minLon, maxLon = min(minLon, c.Lon), max(maxLon, c.Lon)
		minLat, maxLat = min(minLat, c.Lat), max(maxLat, c.Lat)
		total += c.LengthM
	}
	idx := func(v, lo, hi float64) int {
		if hi <= lo {
			return 0
		}
		return min(int((v-lo)/(hi-lo)*gridCells), gridCells-1)
	}
	cell := func(c Sample) int {
		row, col := idx(c.Lat, minLat, maxLat), idx(c.Lon, minLon, maxLon)
		if row%2 == 1 {
			col = gridCells - 1 - col
		}
		return row*gridCells + col
	}
	ordered := slices.Clone(cands)
	slices.SortFunc(ordered, func(a, b Sample) int {
		return cmp.Or(cmp.Compare(cell(a), cell(b)), cmp.Compare(a.ID, b.ID))
	})
	return ordered, total
}
