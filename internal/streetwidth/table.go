package streetwidth

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/jcrussell/solvent-streets/internal/fsutil"
)

// The statuses a city ends a run with.
const (
	// StatusDone: the city's width file is in the run's widths directory.
	StatusDone = "done"
	// StatusNoImagery: no imagery service holds anything of the city.
	StatusNoImagery = "no_imagery"
	// StatusHeld: imagery covers less than minCoveredPct of the city's
	// points, so its widths would stand for part of it.
	StatusHeld = "held_low_coverage"
	// The failed statuses carry a reason; the next run tries the city again.
	// StatusFailedDraw is the drawing of the city's sample of streets.
	StatusFailedDraw     = "failed_sample_draw"
	StatusFailedCoverage = "failed_coverage"
	StatusFailedFetch    = "failed_fetch"
	StatusFailedRead     = "failed_read"
)

// failedPrefix begins every failed status.
const failedPrefix = "failed_"

// Failed reports whether status is one of the failed statuses.
func Failed(status string) bool { return strings.HasPrefix(status, failedPrefix) }

// The modes a city is read in.
const (
	// ModeFull: every street, a point every alongSpacingM.
	ModeFull = "full"
	// ModeSample: a sample of streets read all along, and the streets
	// outside it that its imagery also shows.
	ModeSample = "sampled"
)

// oldSpellings are the statuses and modes as runs before v0.6.0 was tagged
// wrote them; readTable reads each as the current one.
var oldSpellings = map[string]string{
	"no-imagery": StatusNoImagery, "held-partly-covered": StatusHeld, "failed-draw": StatusFailedDraw,
	"failed-coverage": StatusFailedCoverage, "failed-fetch": StatusFailedFetch, "failed-read": StatusFailedRead,
	"sample-along": ModeSample,
}

// current is v as this pvmt spells it.
func current(v string) string {
	if c, ok := oldSpellings[v]; ok {
		return c
	}
	return v
}

// A CityRow is what became of one city in a run: a row of the run's status
// table.
type CityRow struct {
	Slug, Name string
	// Mode is ModeFull or ModeSample; empty for a city that failed before
	// its streets were counted.
	Mode string
	// CandidateWays is the city's streets that could be drawn.
	CandidateWays int
	// Streets were to be read (the sample, or every street), StreetsRead of
	// them have a width, and Incidental more were read from the sample's
	// imagery.
	Streets, StreetsRead, Incidental int
	// Points is the measuring points of Streets; IncidentalPoints those of the
	// streets outside the sample that the cache had imagery of.
	Points, IncidentalPoints int
	// CoveredPct is the share of Points the service has imagery of.
	CoveredPct int
	// FlownFrom and FlownTo are the first and last flight dates over the
	// points, YYYY-MM-DD; ResolutionM the flights' pixel sizes, in meters,
	// joined by "+".
	FlownFrom, FlownTo, ResolutionM string
	Status, Reason                  string
	// Revision is the commit the reading binary was built from, with
	// "+dirty" when its tree had uncommitted changes; ModelSHA names the
	// forest (Model.SHA).
	Revision, ModelSHA string
	// Source and Observed are what an import stores the widths under: what
	// they came from, and the date the streets were seen (FlownTo).
	Source, Observed string
	// Imagery is the name in Sources of the imagery the row is of.
	Imagery string
}

var tableHeader = []string{"slug", "name", "mode", "candidate_ways", "streets", "streets_read", "incidental",
	"points", "incidental_points", "covered_pct", "flown_from", "flown_to", "resolution_m", "status", "reason",
	"revision", "model_sha", "source", "observed", "imagery"}

// tableHeaderNoImagery is the header of runs that read ReaderSource alone
// and so did not name it.
var tableHeaderNoImagery = tableHeader[:len(tableHeader)-1]

// tableHeaderOld is the header runs before v0.6.0 was tagged wrote, which
// called the incidental streets harvested. readTable reads all three, and the
// old statuses and modes (oldSpellings) in any.
var tableHeaderOld = func() []string {
	h := slices.Clone(tableHeaderNoImagery)
	h[slices.Index(h, "incidental")], h[slices.Index(h, "incidental_points")] = "harvested", "harvest_points"
	return h
}()

func (r CityRow) record() []string {
	n := func(v int) string {
		if r.Mode == "" && v == 0 {
			return ""
		}
		return strconv.Itoa(v)
	}
	return []string{r.Slug, r.Name, r.Mode, n(r.CandidateWays), n(r.Streets), n(r.StreetsRead), n(r.Incidental),
		n(r.Points), n(r.IncidentalPoints), n(r.CoveredPct), r.FlownFrom, r.FlownTo, r.ResolutionM, r.Status, oneLine(r.Reason),
		r.Revision, r.ModelSHA, oneLine(r.Source), r.Observed, r.Imagery}
}

// oneLine is s with its tabs and line breaks turned to spaces, as a
// tab-separated row needs.
func oneLine(s string) string {
	return strings.Join(strings.FieldsFunc(s, func(c rune) bool { return c == '\t' || c == '\n' || c == '\r' }), " ")
}

// ReadTable reads a run's status table; a run with none yet has no rows.
func ReadTable(path string) ([]CityRow, error) {
	rows, err := readFile(path, readTable)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return rows, nil
}

// readTable reads the table as WriteTable writes it: lines of fields with
// tabs between, nothing quoted.
func readTable(r io.Reader) ([]CityRow, error) {
	raw, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	lines := strings.Split(strings.TrimRight(string(raw), "\n"), "\n")
	header := strings.Split(lines[0], "\t")
	named := slices.Equal(header, tableHeader)
	if !named && !slices.Equal(header, tableHeaderNoImagery) && !slices.Equal(header, tableHeaderOld) {
		return nil, errors.New("not a status table of this pvmt: its header differs")
	}
	rows := make([]CityRow, 0, len(lines)-1)
	for i, line := range lines[1:] {
		rec := strings.Split(line, "\t")
		if len(rec) != len(header) {
			return nil, fmt.Errorf("line %d has %d fields, want %d", i+2, len(rec), len(header))
		}
		if !named {
			rec = append(rec, ReaderSource)
		}
		n := func(i int) int { v, _ := strconv.Atoi(rec[i]); return v } // empty for a city that was not counted
		rows = append(rows, CityRow{Slug: rec[0], Name: rec[1], Mode: current(rec[2]), CandidateWays: n(3), Streets: n(4),
			StreetsRead: n(5), Incidental: n(6), Points: n(7), IncidentalPoints: n(8), CoveredPct: n(9),
			FlownFrom: rec[10], FlownTo: rec[11], ResolutionM: rec[12], Status: current(rec[13]), Reason: rec[14],
			Revision: rec[15], ModelSHA: rec[16], Source: rec[17], Observed: rec[18], Imagery: rec[19]})
	}
	return rows, nil
}

// WriteTable writes rows as the status table at path, whole or not at all.
func WriteTable(path string, rows []CityRow) error {
	return fsutil.WriteFileFunc(path, resultPerm, func(w io.Writer) error {
		var b strings.Builder
		for _, rec := range append([][]string{tableHeader}, recordsOf(rows)...) {
			b.WriteString(strings.Join(rec, "\t"))
			b.WriteByte('\n')
		}
		_, err := io.WriteString(w, b.String())
		return err
	})
}

func recordsOf(rows []CityRow) [][]string {
	out := make([][]string, len(rows))
	for i, r := range rows {
		out[i] = r.record()
	}
	return out
}

// putRow writes row into the table at path in place of the row its city has
// there, or after the others.
func putRow(path string, row CityRow) error {
	rows, err := ReadTable(path)
	if err != nil {
		return err
	}
	if i := slices.IndexFunc(rows, func(r CityRow) bool { return r.Slug == row.Slug }); i >= 0 {
		rows[i] = row
	} else {
		rows = append(rows, row)
	}
	return WriteTable(path, rows)
}

// Layout is where a run's files are under the data directory dir.
type Layout struct{ Dir, Run string }

// Tiles is the tile cache every run shares.
func (l Layout) Tiles() string { return filepath.Join(l.Dir, "tiles") }

// TileCache is the tile cache of one imagery source, by the name Sources
// has it under.
func (l Layout) TileCache(source string) string { return filepath.Join(l.Tiles(), source) }

// RunDir holds everything of the run.
func (l Layout) RunDir() string { return filepath.Join(l.Dir, "runs", l.Run) }

// Table is the run's status table.
func (l Layout) Table() string { return filepath.Join(l.RunDir(), "status.tsv") }

// Log is the run's log.
func (l Layout) Log() string { return filepath.Join(l.RunDir(), "run.log") }

// WidthsDir holds the run's width files.
func (l Layout) WidthsDir() string { return filepath.Join(l.RunDir(), "widths") }

// Widths is a city's width file: its presence is what says the city is done.
func (l Layout) Widths(slug string) string { return filepath.Join(l.WidthsDir(), slug+".csv") }

// Decisions is the run's review decisions (see Decisions).
func (l Layout) Decisions() string { return filepath.Join(l.RunDir(), "review.csv") }

// Work holds a city's sample, points and readings.
func (l Layout) Work(slug string) string { return filepath.Join(l.RunDir(), "work", slug) }

// exists reports whether path is a file with something in it.
func exists(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.Size() > 0
}
