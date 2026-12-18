package widths

import (
	"cmp"
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/jcrussell/solvent-streets/internal/fsutil"
	"github.com/jcrussell/solvent-streets/internal/stats"
	"github.com/jcrussell/solvent-streets/internal/streetwidth"
	"github.com/jcrussell/solvent-streets/pkg/cmdutil"
	"github.com/jcrussell/solvent-streets/pkg/iostreams"

	"github.com/spf13/cobra"
)

type StatusOptions struct {
	IO *iostreams.IOStreams
	runFlags

	// Extremes is a file to list the widths outside
	// streetwidth.ExtremeLowM to ExtremeHighM in.
	Extremes string
	JSON     *cmdutil.DocumentExporter
}

// statusDoc is the --json report of a run.
type statusDoc struct {
	Run    string `json:"run"`
	RunDir string `json:"run_dir"`
	// Cities is the status table, one entry a city.
	Cities []statusCity `json:"cities"`
	// Problems are the faults of the run's bookkeeping; none in a sound run.
	Problems []string `json:"problems"`
	// LowReadRate names the sampled cities that read under 80% of their
	// sample, by slug; lowReadRate says so of each for the text output.
	LowReadRate []string `json:"low_read_rate_cities"`
	lowReadRate []string
	// ResidentialOutliers names the cities whose median residential width is far
	// from the other cities'.
	ResidentialOutliers []string `json:"residential_outlier_cities"`
	residentialOutliers []string
	// ExtremeCount is the widths outside 3.5 to 25 m, and
	// ExtremeUndecidedCount those of them no review decision has been made
	// of ('pvmt widths review'): 'import' holds a city that has any.
	ExtremeCount          int `json:"extreme_count"`
	ExtremeUndecidedCount int `json:"extreme_undecided_count"`
}

type statusCity struct {
	Slug   string `json:"slug"`
	Name   string `json:"name"`
	Status string `json:"status"`
	Reason string `json:"reason,omitempty"`
	Mode   string `json:"mode,omitempty"`
	// Points is known once the city's streets are drawn, and CoveredShare
	// once the imagery service has said what it holds of them; the other
	// counts, the flights and what read them only for a city that is done,
	// and the incidental counts only for a sampled one.
	CandidateWays    int       `json:"candidate_way_count,omitempty"`
	CoveredShare     *float64  `json:"covered_share,omitempty"`
	Streets          *int      `json:"street_count,omitempty"`
	StreetsRead      *int      `json:"read_count,omitempty"`
	Incidental       *int      `json:"incidental_count,omitempty"`
	Points           *int      `json:"point_count,omitempty"`
	IncidentalPoints *int      `json:"incidental_point_count,omitempty"`
	FlownFrom        string    `json:"flown_from_date,omitempty"`
	FlownTo          string    `json:"flown_to_date,omitempty"`
	ResolutionsM     []float64 `json:"resolutions_m,omitempty"`
	Revision         string    `json:"revision,omitempty"`
	ModelSHA         string    `json:"model_sha,omitempty"`
	Source           string    `json:"source,omitempty"`
	Observed         string    `json:"observed_date,omitempty"`
}

func NewCmdStatus(f *cmdutil.Factory, runF func(context.Context, *StatusOptions) error) *cobra.Command {
	opts := &StatusOptions{IO: f.IOStreams}
	cmd := &cobra.Command{
		Use:   "status",
		Args:  cobra.NoArgs,
		Short: "Report each city's outcome in a run and check the run",
		Long: `Report a run of 'pvmt widths measure': how many cities ended in each
status, the cities that are not done with the reason, and a check of the
run's files against its status table (a done city with no width file, a
width file with no done row, counts that differ, a street written twice).

It also names what is worth a look before the widths are stored: sampled
cities that read under 80% of their sample, cities whose median residential
width is far from the other cities', and how many widths are outside 3.5 to
25 m. Those are to be looked at before the run is stored: --extremes writes
them to a CSV with a decision column, 'pvmt widths review --streets' draws
them, and 'pvmt widths review --record' takes the CSV back with each
decision filled in (keep or blank). 'pvmt widths import' holds a city with
a width outside the range that has no decision.

Exits with an error when the files and the table disagree.`,
		Example: `  pvmt widths status

  # The widths to look at before importing
  pvmt widths status --extremes extremes.csv`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := opts.Validate(); err != nil {
				return err
			}
			if runF != nil {
				return runF(cmd.Context(), opts)
			}
			return runStatus(opts)
		},
	}
	opts.add(cmd, f)
	cmd.Flags().StringVar(&opts.Extremes, "extremes", "", "Write the widths outside 3.5 to 25 m to this CSV")
	cmdutil.AddDocumentJSONFlags(cmd, &opts.JSON, "Emit the report as JSON instead of text")
	return cmd
}

// Validate checks the flags.
func (o *StatusOptions) Validate() error { return o.validate() }

// extreme is one width outside streetwidth.ExtremeLowM to ExtremeHighM: a
// row of the list 'status --extremes' writes and 'review' reads.
type extreme struct {
	slug string
	streetwidth.WidthStreet
	decision, note string
}

var extremesHeader = []string{"slug", "id", "class", "name", "oneway", "width", "basis", "decision", "note"}

// statusCityOf is a city's row of the status table as --json reports it.
func statusCityOf(r streetwidth.CityRow) statusCity {
	c := statusCity{Slug: r.Slug, Name: r.Name, Status: r.Status, Reason: r.Reason, Mode: r.Mode,
		CandidateWays: r.CandidateWays, FlownFrom: dateOrNone(r.FlownFrom), FlownTo: dateOrNone(r.FlownTo),
		Revision: r.Revision, ModelSHA: r.ModelSHA, Source: r.Source, Observed: r.Observed}
	if r.Status != streetwidth.StatusFailedDraw {
		c.Points = &r.Points
		if r.Status != streetwidth.StatusFailedCoverage {
			share := float64(r.CoveredPct) / 100
			c.CoveredShare = &share
		}
	}
	for v := range strings.SplitSeq(r.ResolutionM, "+") {
		if m, err := strconv.ParseFloat(v, 64); err == nil {
			c.ResolutionsM = append(c.ResolutionsM, m)
		}
	}
	if r.Status == streetwidth.StatusDone {
		c.Streets, c.StreetsRead = &r.Streets, &r.StreetsRead
		if r.Mode != streetwidth.ModeFull {
			c.Incidental, c.IncidentalPoints = &r.Incidental, &r.IncidentalPoints
		}
	}
	return c
}

// dateOrNone is a flight date of the status table, or "" for its "-".
func dateOrNone(d string) string {
	if d == "-" {
		return ""
	}
	return d
}

func runStatus(opts *StatusOptions) error {
	layout, err := opts.layout()
	if err != nil {
		return err
	}
	rows, err := streetwidth.ReadTable(layout.Table())
	if err != nil {
		return err
	}
	if len(rows) == 0 {
		return cmdutil.NeedsFirst(fmt.Errorf("run %s has no status table at %s", layout.Run, layout.Table()), "pvmt widths measure")
	}
	doc := statusDoc{Run: layout.Run, RunDir: layout.RunDir(), Problems: []string{}, LowReadRate: []string{}, ResidentialOutliers: []string{}}
	for _, r := range rows {
		doc.Cities = append(doc.Cities, statusCityOf(r))
		if r.Status == streetwidth.StatusDone && r.Mode != streetwidth.ModeFull && float64(r.StreetsRead) < 0.8*float64(r.Streets) {
			doc.LowReadRate = append(doc.LowReadRate, r.Slug)
			doc.lowReadRate = append(doc.lowReadRate, fmt.Sprintf("%s read %d of %d", r.Slug, r.StreetsRead, r.Streets))
		}
	}
	extremes, residential, err := checkFiles(layout, rows, &doc)
	if err != nil {
		return err
	}
	decided, err := streetwidth.ReadDecisions(layout)
	if err != nil {
		return err
	}
	doc.ExtremeCount = len(extremes)
	for i, e := range extremes {
		d, ok := decided[e.slug][e.ID]
		if !ok {
			doc.ExtremeUndecidedCount++
		}
		extremes[i].decision, extremes[i].note = d.Decision, d.Note
	}
	doc.ResidentialOutliers, doc.residentialOutliers = outliers(residential)
	if opts.Extremes != "" {
		if err := writeExtremes(opts.Extremes, extremes); err != nil {
			return err
		}
	}
	if opts.JSON != nil {
		if err := opts.JSON.Write(opts.IO, doc); err != nil {
			return err
		}
	} else {
		printStatus(opts.IO.Out, rows, doc, opts.Extremes)
	}
	if len(doc.Problems) > 0 {
		return fmt.Errorf("run %s: %d faults in its files; the first: %s", layout.Run, len(doc.Problems), doc.Problems[0])
	}
	return nil
}

// checkFiles reads every width file of the run against its row and returns
// the extreme widths and each city's median residential width, where it has
// at least 15 sampled ones. Faults go to doc.Problems.
func checkFiles(layout streetwidth.Layout, rows []streetwidth.CityRow, doc *statusDoc) ([]extreme, map[string]float64, error) {
	bySlug := map[string]streetwidth.CityRow{}
	for _, r := range rows {
		bySlug[r.Slug] = r
		if r.Status == streetwidth.StatusDone {
			if _, err := os.Stat(layout.Widths(r.Slug)); err != nil {
				doc.Problems = append(doc.Problems, r.Slug+": done, but no width file")
			}
		}
	}
	files, err := filepath.Glob(layout.Widths("*"))
	if err != nil {
		return nil, nil, err
	}
	slices.Sort(files)
	var extremes []extreme
	residential := map[string]float64{}
	for _, path := range files {
		slug := strings.TrimSuffix(filepath.Base(path), ".csv")
		r, ok := bySlug[slug]
		if !ok || r.Status != streetwidth.StatusDone {
			doc.Problems = append(doc.Problems, slug+": a width file, but no done row")
			continue
		}
		file, err := streetwidth.ReadWidthFile(path)
		if errors.Is(err, streetwidth.ErrNotWidthFile) {
			doc.Problems = append(doc.Problems, slug+": its width file has no id, class or width column")
			continue
		}
		if err != nil {
			return nil, nil, err
		}
		doc.Problems = append(doc.Problems, file.Faults(r)...)
		for _, s := range file.Extremes() {
			extremes = append(extremes, extreme{slug: slug, WidthStreet: s})
		}
		if widths := sampledResidential(file); len(widths) >= 15 {
			residential[slug] = median(widths)
		}
	}
	return extremes, residential, nil
}

// sampledResidential are the widths of the residential streets of file's
// streets to read.
func sampledResidential(file *streetwidth.WidthFile) []float64 {
	var widths []float64
	for _, s := range file.Streets {
		if w, err := strconv.ParseFloat(s.Width, 64); err == nil && s.Class == "residential" && s.Basis == streetwidth.BasisSample {
			widths = append(widths, w)
		}
	}
	return widths
}

// median is the median of v, which it does not reorder.
func median(v []float64) float64 { return stats.Median(slices.Sorted(slices.Values(v))) }

// outliers names the cities whose median residential width is more than 3.5
// robust standard deviations from the median of the cities', by slug and in
// a line for the text output each.
func outliers(residential map[string]float64) (slugs, lines []string) {
	slugs = []string{}
	if len(residential) < 3 {
		return slugs, nil
	}
	var all []float64
	for _, v := range residential {
		all = append(all, v)
	}
	m := median(all)
	dev := make([]float64, len(all))
	for i, v := range all {
		dev[i] = math.Abs(v - m)
	}
	mad := max(median(dev), 1e-9)
	type city struct {
		slug string
		v    float64
	}
	var far []city
	for slug, v := range residential {
		if math.Abs(0.6745*(v-m)/mad) > 3.5 {
			far = append(far, city{slug, v})
		}
	}
	slices.SortFunc(far, func(a, b city) int { return cmp.Or(cmp.Compare(a.v, b.v), cmp.Compare(a.slug, b.slug)) })
	for _, c := range far {
		slugs = append(slugs, c.slug)
		lines = append(lines, fmt.Sprintf("%s %.2f m (the cities' median %.2f m)", c.slug, c.v, m))
	}
	return slugs, lines
}

func writeExtremes(path string, extremes []extreme) error {
	return fsutil.WriteFileFunc(path, outputPerm, func(w io.Writer) error {
		cw := csv.NewWriter(w)
		_ = cw.Write(extremesHeader) // cw.Error says if a write failed
		for _, e := range extremes {
			_ = cw.Write([]string{e.slug, e.ID, e.Class, e.Name, e.Oneway, e.Width, e.Basis, e.decision, e.note})
		}
		cw.Flush()
		return cw.Error()
	})
}

func printStatus(out io.Writer, rows []streetwidth.CityRow, doc statusDoc, extremesPath string) {
	counts := map[string]int{}
	var order []string
	for _, r := range rows {
		if counts[r.Status] == 0 {
			order = append(order, r.Status)
		}
		counts[r.Status]++
	}
	slices.SortFunc(order, func(a, b string) int { return cmp.Or(cmp.Compare(counts[b], counts[a]), cmp.Compare(a, b)) })
	parts := make([]string, len(order))
	for i, s := range order {
		parts[i] = fmt.Sprintf("%d %s", counts[s], s)
	}
	fmt.Fprintf(out, "Run %s, %d cities: %s.\n", doc.Run, len(rows), strings.Join(parts, ", "))
	for _, r := range rows {
		switch r.Status {
		case streetwidth.StatusDone:
		case streetwidth.StatusHeld:
			fmt.Fprintf(out, "  %s: %s, imagery covers %d%% of its points\n", r.Slug, r.Status, r.CoveredPct)
		default:
			fmt.Fprintf(out, "  %s: %s%s\n", r.Slug, r.Status, prefixed(": ", r.Reason))
		}
	}
	section := func(title string, lines []string) {
		if len(lines) == 0 {
			return
		}
		fmt.Fprintf(out, "%s:\n", title)
		for _, l := range lines {
			fmt.Fprintf(out, "  %s\n", l)
		}
	}
	section("Faults in the run's files", doc.Problems)
	section("Sampled cities that read under 80% of their sample", doc.lowReadRate)
	section("Cities whose median residential width is far from the others'", doc.residentialOutliers)
	fmt.Fprintf(out, "%d widths are outside %g to %g m", doc.ExtremeCount, streetwidth.ExtremeLowM, streetwidth.ExtremeHighM)
	if doc.ExtremeCount > 0 {
		fmt.Fprintf(out, ", %d of them not reviewed yet", doc.ExtremeUndecidedCount)
	}
	if extremesPath != "" {
		fmt.Fprintf(out, "; listed in %s", extremesPath)
	}
	fmt.Fprintln(out, ".")
	if doc.ExtremeUndecidedCount > 0 {
		fmt.Fprintln(out, "Look at them ('pvmt widths review --streets') and record what you decide ('pvmt widths review --record'): 'pvmt widths import' holds their cities until then.")
	}
}

func prefixed(prefix, s string) string {
	if s == "" {
		return ""
	}
	return prefix + s
}
