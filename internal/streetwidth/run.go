package streetwidth

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/jcrussell/solvent-streets/internal/fsutil"
)

// The settings every city of a run is read with. Every stored width
// was read with these; changing one changes the method, and the widths.
const (
	// alongSpacingM is how far apart the points of a street read all along
	// it are.
	alongSpacingM = 30
	// fullUnderWays: a city with fewer candidate streets is read in full.
	fullUnderWays = 400
	// minCoveredPct: a city with imagery over a smaller share of its points
	// is held back.
	minCoveredPct = 90
	// fetchFill is the least share of an export rectangle's tiles that must
	// be wanted.
	fetchFill = 0.1
	// incidentalMinKept is the points a street outside the sample must have
	// read with confidence to be written.
	incidentalMinKept = 2
	// samplePoints is the points a street of the sample's own draw carries.
	// Only the draw's streets and population are used: the streets are read
	// all along, from the draw of every street.
	samplePoints = 2
	// allPoints is the same of the draw of every street, which with a
	// spacing set only places a street's first point.
	allPoints = 3
	// drawSeed seeds both draws.
	//
	// samplePoints and allPoints place a street's first point, by which a
	// draw orders the streets it takes from, and with drawSeed they decide
	// which streets a sample takes and the crop names the points are
	// shuffled into. A stored run's sample, its draw digest (Drawn.Draw) and
	// the crop names its readings are kept under are drawn again only with
	// these values, so they stay as they are.
	drawSeed = 1
	// SampleStreets is how many streets a sampled city's sample has. The
	// sampling error the site quotes for a measured city is that of a
	// sample of this many (docs/widths.md), so a run cannot draw another
	// number.
	SampleStreets = 120
	// minFreeBytes of disk is what a run needs to start a city: room for
	// the largest city's tiles, which is seldom over a gigabyte (a sampled
	// city's are about a tenth of one), and some to spare.
	minFreeBytes = 2 << 30
)

// A City is a city to measure: the name the database has it under and its
// slug.
type City struct{ Name, Slug string }

// A Run measures cities: for each, one width file ready to import, and a row
// of the status table saying what became of it.
type Run struct {
	Layout Layout
	// DB is the database the cities' roads are drawn from; it is only read.
	DB Roads
	// Client asks the imagery service for its catalog and its exports.
	Client *http.Client
	Model  Model
	// Revision names the binary in every row (CityRow.Revision).
	Revision string
	// Fetchers is how many exports are in flight at once.
	Fetchers int
	// StopAfter is how many cities in a row may fail on the first imagery
	// service before the run stops: that many is the service or the network,
	// not the cities. A city that fails on a later service does not count,
	// since the first answered and may cover the cities after it.
	StopAfter int
	// Full reads every street of every city, whatever its size.
	Full bool
	// KeepGrids keeps each city's grids of crops in its work directory,
	// for 'pvmt widths fit' to fit a forest on.
	KeepGrids bool
	// Log takes a line for each thing that happens to a city.
	Log io.Writer
	// streets is the sample's size; zero for SampleStreets.
	streets int
	// sources are the imagery sources, in the order a city is looked for in
	// them; nil for the production ones.
	sources []runSource
	// freeBytes reports the free disk under a directory; nil for the real one.
	freeBytes func(dir string) (uint64, error)
}

// A runSource is an imagery source and the name its tiles are cached under.
type runSource struct {
	name string
	Source
}

func (r *Run) sampleStreets() int {
	if r.streets > 0 {
		return r.streets
	}
	return SampleStreets
}

// ErrServiceDown stops a run after StopAfter cities in a row failed on the
// first imagery service.
var ErrServiceDown = errors.New("the imagery service keeps failing")

// Measure reads each of cities that the run has no width file of, in order,
// and returns their rows. It stops with ErrServiceDown when the service
// keeps failing, and with an error when the disk is nearly full or the
// status table cannot be written; a city that fails is recorded and the run
// goes on.
func (r *Run) Measure(ctx context.Context, cities []City) ([]CityRow, error) {
	if err := r.start(); err != nil {
		return nil, err
	}
	var rows []CityRow
	serviceFailures := 0
	for _, city := range cities {
		if err := ctx.Err(); err != nil {
			return rows, err
		}
		if exists(r.Layout.Widths(city.Slug)) {
			r.say("%s: already done, skipped", city.Slug)
			continue
		}
		if n, err := r.freeBytes(r.Layout.Dir); err == nil && n < minFreeBytes {
			return rows, fmt.Errorf("free disk under %s is %d MB, and a run needs %d MB", r.Layout.Dir, n>>20, minFreeBytes>>20)
		}
		row, service := r.measureCity(ctx, city)
		// A city that was being read when the run was stopped is not
		// recorded: what it has is part of a reading.
		if ctx.Err() != nil {
			return rows, ctx.Err()
		}
		if err := r.record(row); err != nil {
			return rows, err
		}
		rows = append(rows, row)
		switch service {
		case serviceAnswered:
			serviceFailures = 0
		case serviceFailed:
			if serviceFailures++; serviceFailures >= r.StopAfter {
				r.say("STOP: %d cities in a row failed on the imagery service; run again when it answers", serviceFailures)
				return rows, ErrServiceDown
			}
		}
	}
	return rows, nil
}

// record writes a city's row and, for a done city, puts its width file in
// place. The row first, then the file whose presence says the city is
// done: a run killed between the two measures the city again.
func (r *Run) record(row CityRow) error {
	if err := putRow(r.Layout.Table(), row); err != nil {
		return err
	}
	if row.Status != StatusDone {
		return nil
	}
	return os.Rename(pendingWidths(r.Layout.Work(row.Slug)), r.Layout.Widths(row.Slug))
}

// start makes the run's directories, checks that its status table is one
// this build reads, and fills in what a caller left unset.
func (r *Run) start() error {
	for _, dir := range []string{r.Layout.WidthsDir(), r.Layout.Tiles()} {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			return err
		}
	}
	if _, err := ReadTable(r.Layout.Table()); err != nil {
		return err
	}
	if r.freeBytes == nil {
		r.freeBytes = fsutil.FreeDisk
	}
	if r.sources == nil {
		for _, name := range []string{ReaderSource, FallbackSource} {
			r.sources = append(r.sources, runSource{name, Sources[name]})
		}
	}
	return nil
}

func (r *Run) say(format string, args ...any) {
	if r.Log != nil {
		fmt.Fprintf(r.Log, format+"\n", args...)
	}
}

// What a city's reading says of the first imagery service.
const (
	// serviceUnasked: the city failed before the service was asked.
	serviceUnasked = iota
	// serviceAnswered: the service answered, whatever it holds of the city.
	serviceAnswered
	// serviceFailed: its catalog or its fetch failed.
	serviceFailed
)

// failedOn is what a failure of src says of the first service: nothing
// against it when src is a later one, which is only asked once it answered.
func (r *Run) failedOn(src runSource) int {
	if src.name == r.sources[0].name {
		return serviceFailed
	}
	return serviceAnswered
}

// pendingWidths is where a city's width file is written under its work
// directory before its row is recorded.
func pendingWidths(work string) string { return filepath.Join(work, "widths.csv") }

// measureCity reads one city and returns its row, with the width file of a
// done city at pendingWidths, and what the reading says of the imagery
// service.
func (r *Run) measureCity(ctx context.Context, city City) (row CityRow, service int) {
	row = CityRow{Slug: city.Slug, Name: city.Name, Revision: r.Revision, ModelSHA: r.Model.SHA}
	failed := func(status string, err error) CityRow {
		row.Status, row.Reason = status, err.Error()
		r.say("%s: %s, %v", city.Slug, strings.ToUpper(status), err)
		return row
	}
	work := r.Layout.Work(city.Slug)
	if err := os.MkdirAll(work, 0o750); err != nil {
		return failed(StatusFailedDraw, err), serviceUnasked
	}

	// The sample is drawn first, its population saying how many candidate
	// streets the city has, then every street all along it.
	points, incidental, population, err := r.draw(ctx, city, work, &row)
	if err != nil {
		return failed(StatusFailedDraw, err), serviceUnasked
	}

	src, enough, err := r.cover(ctx, points, &row)
	if err != nil {
		return failed(StatusFailedCoverage, err), r.failedOn(src)
	}
	if !enough {
		if row.Status == StatusNoImagery {
			r.say("%s: NO IMAGERY, no service holds anything of it (%d ways)", city.Slug, row.CandidateWays)
		} else {
			r.say("%s: HELD BACK, imagery covers %d%% of its points (%d ways)", city.Slug, row.CoveredPct, row.CandidateWays)
		}
		return row, serviceAnswered
	}

	r.say("%s: %s, %d ways, %d points, %s flown %s to %s at %s m; fetching",
		city.Slug, row.Mode, row.CandidateWays, row.Points, src.name, row.FlownFrom, row.FlownTo, row.ResolutionM)
	if err := r.fetch(ctx, src, points); err != nil {
		return failed(StatusFailedFetch, err), r.failedOn(src)
	}
	if err := r.read(ctx, src, work, points, incidental, population, &row); err != nil {
		return failed(StatusFailedRead, err), serviceAnswered
	}
	row.Status, row.Observed = StatusDone, row.FlownTo
	row.Source = fmt.Sprintf("pvmt %s reader %s on %s; %s, %s m, flown %s to %s",
		r.Revision, r.Model.SHA, designOf(row.Mode), src.Cite, row.ResolutionM, row.FlownFrom, row.FlownTo)
	r.say("%s: DONE; %s, read %d of %d streets and %d more", city.Slug, row.Mode, row.StreetsRead, row.Streets, row.Incidental)
	return row, serviceAnswered
}

// cover picks the first of the run's sources whose flights cover enough of
// points, asking each one's catalog and no imagery, and fills in row's
// coverage. When none does, enough is false and row is of the source that
// covers the most, the first of equals, with its status saying which of the
// two ways the city fell short. With an error, src is the source that failed.
func (r *Run) cover(ctx context.Context, points []Sample, row *CityRow) (src runSource, enough bool, err error) {
	west, south, east, north := bounds(points)
	best := -1 // the most points covered by a source before
	for _, s := range r.sources {
		var rasters []Raster
		if err := tryAgain(ctx, func() (err error) {
			rasters, err = Catalog(ctx, r.Client, s.Source, west, south, east, north)
			return err
		}); err != nil {
			return s, false, err
		}
		flights, uncovered := Coverage(rasters, points)
		covered := len(points) - uncovered
		if covered <= best {
			continue
		}
		best, src = covered, s
		row.Imagery = s.name
		summarizeFlights(row, flights, uncovered)
		if covered > 0 && row.CoveredPct >= minCoveredPct {
			return s, true, nil
		}
	}
	row.Status = StatusHeld
	if best <= 0 {
		row.Status = StatusNoImagery
		row.FlownFrom, row.FlownTo, row.ResolutionM, row.Imagery = "", "", "", ""
	}
	return src, false, nil
}

// cache is the tile cache of src.
func (r *Run) cache(src runSource) string { return r.Layout.TileCache(src.name) }

// fetch fills the tile cache with the tiles the crops of points draw on and
// the cache lacks, planned into exports. One export that fails after its
// tries fails the city: its widths would be read from part of its imagery
// and pass for all of it. The tiles that did come are kept, so the next run
// asks for less.
func (r *Run) fetch(ctx context.Context, src runSource, points []Sample) error {
	exports := PlanRects(Missing(NeededTiles(points, src.Zoom), r.cache(src), src.Zoom), fetchFill, MaxExportTilesWide, MaxExportTilesHigh)
	if len(exports) == 0 {
		return nil
	}
	stats, err := FetchExports(ctx, r.Client, src.Source, r.cache(src), src.Zoom, exports, r.Fetchers, max(3, len(exports)/50), nil)
	if err == nil && stats.Failed > 0 {
		err = fmt.Errorf("%d of %d exports failed", stats.Failed, len(exports))
	}
	return err
}

// read makes the crops of points and of beside, the streets beside the
// sample, from the cache alone, reads them, and writes the city's width file
// to pendingWidths, filling in row's counts. Most of beside's points have no
// tiles and are left out; incidental streets that cannot be read cost the
// city nothing but themselves.
func (r *Run) read(ctx context.Context, src runSource, work string, points, beside []Sample, population []Candidate, row *CityRow) error {
	widths, _, err := r.widthsOf(ctx, src, work, "", points)
	if err != nil {
		return err
	}
	GateWide(widths, SampleTags(points))
	var incidental Incidental
	if len(beside) > 0 {
		hw, n, err := r.widthsOf(ctx, src, work, "h", beside)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err == nil {
			incidental = Incidental{Samples: beside, Widths: hw, MinKept: incidentalMinKept}
			GateWide(hw, SampleTags(beside))
			row.IncidentalPoints = n
		}
	}
	return fsutil.WriteFileFunc(pendingWidths(work), resultPerm, func(w io.Writer) error {
		if row.Mode == ModeFull {
			read, _, err := WriteFullWidths(w, population, widths)
			row.Streets, row.StreetsRead = len(population), read
			return err
		}
		var err error
		row.Streets, row.StreetsRead, row.Incidental, err = WriteSampleWidths(w, points, population, widths, incidental)
		return err
	})
}

// widthsOf profiles samples from the cache, reads them into
// <prefix>readings.csv under work, and returns each street's width and how
// many samples had imagery. The grid is removed unless KeepGrids is set: it
// is made again from the cache in seconds.
func (r *Run) widthsOf(ctx context.Context, src runSource, work, prefix string, samples []Sample) (map[string]StreetWidth, int, error) {
	grid := filepath.Join(work, prefix+"grid")
	if !r.KeepGrids {
		defer func() { _ = os.RemoveAll(grid) }() // best effort: a grid left behind is overwritten
	}
	n, err := ProfileCached(ctx, grid, CachedTiles(r.cache(src)), src.Zoom, samples)
	if err != nil {
		return nil, 0, err
	}
	path := filepath.Join(work, prefix+"readings.csv")
	if err := fsutil.WriteFileFunc(path, resultPerm, func(w io.Writer) error {
		_, _, err := WriteReadings(w, grid, r.Model.Forest)
		return err
	}); err != nil {
		return nil, 0, err
	}
	readings, err := readFile(path, ReadReadings)
	if err != nil {
		return nil, 0, err
	}
	return StreetWidths(samples, readings, r.Model.Forest.ConfFloor), n.Profiled, nil
}

// designOf says in a source's words how a city of mode was read.
func designOf(mode string) string {
	if mode == ModeSample {
		return "a street sample read all along, a point every 30 m, and the streets its imagery shows"
	}
	return "every street, a point every 30 m"
}

// drawEvery draws every street of the city and records in work what the
// draw is of, for a later review to draw the same points or to see that it
// no longer can: the roads read, and the digest of the points the crop
// names are kept by.
func (r *Run) drawEvery(ctx context.Context, city City, work string) ([]Sample, []Candidate, error) {
	roads, err := RoadsDigest(ctx, r.DB, city.Name)
	if err != nil {
		return nil, nil, err
	}
	samples, candidates, err := DrawEvery(ctx, r.DB, city.Name)
	if err != nil {
		return nil, nil, err
	}
	return samples, candidates, writeDrawn(work, Drawn{Roads: roads, Draw: DrawDigest(samples)})
}

// draw draws the city's streets into work and returns the points to read,
// the points of the streets outside the sample (none for a city read in
// full) and the population the widths are written against, with row's mode
// and counts filled in. The files are written and read back as the steps
// after them take them, so what is read is what the files hold.
func (r *Run) draw(ctx context.Context, city City, work string, row *CityRow) (points, incidental []Sample, population []Candidate, err error) {
	samplePath, everyPath := filepath.Join(work, "samples.csv"), filepath.Join(work, "all.csv")
	draws := []struct {
		path string
		draw func() ([]Sample, []Candidate, error)
	}{
		{samplePath, func() ([]Sample, []Candidate, error) {
			d := StreetDraw{Cities: []string{city.Name}, Total: r.sampleStreets(), Seed: drawSeed, PerSegment: samplePoints, Want: map[string]int{}}
			samples, candidates, _, err := DrawStreets(ctx, r.DB, d)
			return samples, candidates, err
		}},
		{everyPath, func() ([]Sample, []Candidate, error) { return r.drawEvery(ctx, city, work) }},
	}
	for _, d := range draws {
		samples, candidates, err := d.draw()
		if err != nil {
			return nil, nil, nil, err
		}
		if len(samples) == 0 {
			return nil, nil, nil, errors.New("no street to measure")
		}
		if err := fsutil.WriteFileFunc(populationBeside(d.path), resultPerm, func(w io.Writer) error { return WritePopulation(w, candidates) }); err != nil {
			return nil, nil, nil, err
		}
		if err := fsutil.WriteFileFunc(d.path, resultPerm, func(w io.Writer) error { return WriteSamples(w, samples) }); err != nil {
			return nil, nil, nil, err
		}
	}
	sampled, err := LoadSamples(samplePath)
	if err != nil {
		return nil, nil, nil, err
	}
	all, err := LoadSamples(everyPath)
	if err != nil {
		return nil, nil, nil, err
	}
	samplePopulation, err := readFile(populationBeside(samplePath), ReadPopulation)
	if err != nil {
		return nil, nil, nil, err
	}
	row.CandidateWays = len(samplePopulation)
	if r.Full || row.CandidateWays < fullUnderWays {
		row.Mode, row.Points = ModeFull, len(all)
		_ = os.Remove(filepath.Join(work, "along.csv")) // best effort: a sample draw's split, stale here
		population, err = readFile(populationBeside(everyPath), ReadPopulation)
		return all, nil, population, err
	}
	// The points of every street, split into the sample's streets and the
	// rest. The split is kept; the draw of every street, tens of megabytes
	// drawn again in seconds, is not.
	points, incidental = splitBySample(all, sampled)
	alongPath := filepath.Join(work, "along.csv")
	if err := fsutil.WriteFileFunc(alongPath, resultPerm, func(w io.Writer) error { return WriteSamples(w, points) }); err != nil {
		return nil, nil, nil, err
	}
	_ = os.Remove(everyPath) // best effort: a stale draw is overwritten by the next
	row.Mode, row.Points = ModeSample, len(points)
	return points, incidental, samplePopulation, nil
}

// splitBySample splits the points of every street into those of the
// sample's streets and the rest.
func splitBySample(all, sampled []Sample) (points, incidental []Sample) {
	inSample := map[string]bool{}
	for _, s := range sampled {
		inSample[s.ID] = true
	}
	for _, s := range all {
		if inSample[s.ID] {
			points = append(points, s)
		} else {
			incidental = append(incidental, s)
		}
	}
	return points, incidental
}

// bounds is the box around samples: west, south, east, north.
func bounds(samples []Sample) (minLon, minLat, maxLon, maxLat float64) {
	minLon, minLat, maxLon, maxLat = math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, s := range samples {
		minLon, maxLon = min(minLon, s.Lon), max(maxLon, s.Lon)
		minLat, maxLat = min(minLat, s.Lat), max(maxLat, s.Lat)
	}
	return minLon, minLat, maxLon, maxLat
}

// summarizeFlights fills row's coverage: the share of points under any
// flight, the first and last flight dates and the pixel sizes.
func summarizeFlights(row *CityRow, flights []Flight, uncovered int) {
	covered := 0
	var sizes []string
	row.FlownFrom, row.FlownTo, row.ResolutionM = "-", "-", "-"
	for _, f := range flights {
		covered += f.Samples
		if f.Flown == "" {
			continue
		}
		if row.FlownFrom == "-" || f.Flown < row.FlownFrom {
			row.FlownFrom = f.Flown
		}
		if row.FlownTo == "-" || f.Flown > row.FlownTo {
			row.FlownTo = f.Flown
		}
		if size := strconv.FormatFloat(f.ResolutionM, 'f', 2, 64); !slices.Contains(sizes, size) {
			sizes = append(sizes, size)
		}
	}
	if len(sizes) > 0 {
		slices.Sort(sizes)
		row.ResolutionM = strings.Join(sizes, "+")
	}
	if covered+uncovered > 0 {
		row.CoveredPct = 100 * covered / (covered + uncovered)
	}
}
