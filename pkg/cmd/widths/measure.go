package widths

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/jcrussell/solvent-streets/internal/build"
	"github.com/jcrussell/solvent-streets/internal/config"
	"github.com/jcrussell/solvent-streets/internal/db"
	"github.com/jcrussell/solvent-streets/internal/hint"
	"github.com/jcrussell/solvent-streets/internal/streetwidth"
	"github.com/jcrussell/solvent-streets/pkg/cmdutil"
	"github.com/jcrussell/solvent-streets/pkg/iostreams"

	"github.com/spf13/cobra"
)

type MeasureOptions struct {
	IO     *iostreams.IOStreams
	Cities func() ([]config.CityConfig, error)
	RootDB func() (*db.RootStore, error)
	// HttpClient is the uncached client the imagery service is asked with.
	HttpClient func() (*http.Client, error)
	// Revision names this binary in a run's rows; nil for the build's own.
	Revision func() (string, error)
	runFlags

	Model     string
	Full      bool
	KeepGrids bool
	Fetchers  int
	StopAfter int
	JSON      *cmdutil.DocumentExporter
}

// measureDoc is the --json report of a measure.
type measureDoc struct {
	Run       string `json:"run"`
	WidthsDir string `json:"widths_dir"`
	// CityCount is the cities configured, or the one --city names; Cities
	// are those this command measured, a city the run had done already not
	// among them.
	CityCount      int          `json:"city_count"`
	MeasuredCount  int          `json:"measured_count"`
	DoneCount      int          `json:"done_count"`
	NoImageryCount int          `json:"no_imagery_count"`
	HeldCount      int          `json:"held_count"`
	FailedCount    int          `json:"failed_count"`
	Cities         []statusCity `json:"cities"`
}

func NewCmdMeasure(f *cmdutil.Factory, runF func(context.Context, *MeasureOptions) error) *cobra.Command {
	opts := &MeasureOptions{
		IO:         f.IOStreams,
		Cities:     func() ([]config.CityConfig, error) { return cmdutil.ResolveCities(f) },
		RootDB:     f.RootDB,
		HttpClient: f.UncachedHttpClient,
	}
	cmd := &cobra.Command{
		Use:   "measure",
		Args:  cobra.NoArgs,
		Short: "Read street widths off aerial imagery, city by city",
		Long: `Measure the streets of every configured city, or of the one --city names,
that the run has no widths of yet.

A city with fewer than 400 candidate streets is read in full: every street,
at a point every 30 m. Any other is read by a sample of 120 streets
drawn of all classes together in proportion to length, each read all along
it, and the streets outside the sample that the imagery fetched for it also
shows are read too. A street's width is the median of the points the reader
is confident of. --full reads every street of a larger city too, which
takes the sampling out of its error and many times as long.

For each city the streets are drawn from its stored roads, the flights of
the imagery service over them are looked up, the imagery the points need is
fetched into the tile cache, and the reader finds the curbs. The city's
width file is written to the run's widths directory and its row of the
status table says what became of it:

  done                 its width file is written
  no-imagery           the service holds nothing of it
  held-partly-covered  imagery covers under 90% of its points
  failed-draw, failed-coverage, failed-fetch, failed-read
                       with the reason; the next run tries the city again

Without --run the newest run is gone on with, and the first run is named
for the day it starts. The run can be stopped and run again: a city that is
done is skipped, and tiles are kept. It stops by itself when --stop-after cities in a row fail on
the imagery service, which is the service or the network and not the
cities, and when under 2 GB of disk is free.

The command fails when a city failed, so that a script does not go on to
import a run that is not whole; 'pvmt widths status' says which.

Nothing is stored in the database: 'pvmt widths import' does that.`,
		Example: `  # Every configured city that is not done
  pvmt widths measure

  # One city, into a run of its own
  pvmt --city springfield-il widths measure --run trial`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := opts.Validate(); err != nil {
				return err
			}
			if runF != nil {
				return runF(cmd.Context(), opts)
			}
			return runMeasure(cmd.Context(), opts)
		},
	}
	opts.add(cmd, f)
	cmd.Flags().StringVar(&opts.Model, "model", "", "The reader's fitted forest, JSON or gzipped JSON (default: the one built in)")
	cmd.Flags().BoolVar(&opts.Full, "full", false, "Read every street of a city, whatever its size, instead of a sample")
	cmd.Flags().BoolVar(&opts.KeepGrids, "keep-grids", false, "Keep each city's grids of crops in its work directory, for 'pvmt widths fit'")
	cmd.Flags().IntVar(&opts.Fetchers, "fetchers", streetwidth.MaxFetchers,
		fmt.Sprintf("Imagery requests in flight at once, at most %d", streetwidth.MaxFetchers))
	cmd.Flags().IntVar(&opts.StopAfter, "stop-after", 3, "Stop when this many cities in a row fail on the imagery service")
	// For fitting the reader again, which a run does not need.
	_ = cmd.Flags().MarkHidden("model")      // the flag is defined above
	_ = cmd.Flags().MarkHidden("keep-grids") // as model
	cmdutil.AddDocumentJSONFlags(cmd, &opts.JSON, "Emit the report of the cities measured as JSON instead of text")
	return cmd
}

// Validate checks the flags.
func (o *MeasureOptions) Validate() error {
	if err := o.validate(); err != nil {
		return err
	}
	if o.Fetchers < 1 || o.Fetchers > streetwidth.MaxFetchers {
		return cmdutil.FlagErrorf("--fetchers must be 1 to %d, got %d", streetwidth.MaxFetchers, o.Fetchers)
	}
	if o.StopAfter < 1 {
		return cmdutil.FlagErrorf("--stop-after must be at least 1, got %d", o.StopAfter)
	}
	return nil
}

func runMeasure(ctx context.Context, opts *MeasureOptions) error {
	ctx = cmdutil.ContextOr(ctx)
	layout, err := opts.layoutToMeasure(time.Now())
	if err != nil {
		return err
	}
	model, err := streetwidth.LoadModel(opts.Model)
	if err != nil {
		return fmt.Errorf("model: %w", err)
	}
	cities, err := opts.Cities()
	if err != nil {
		return err
	}
	root, err := opts.RootDB()
	if err != nil {
		return fmt.Errorf("database: %w", err)
	}
	if err := os.MkdirAll(layout.RunDir(), 0o750); err != nil {
		return err
	}
	logFile, err := os.OpenFile(layout.Log(), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644) //nolint:gosec // a log beside the results it describes
	if err != nil {
		return err
	}
	defer func() { _ = logFile.Close() }() // a log: a line lost at close is no failure of the run

	// The timeout covers one export with the transport's own retries of it.
	client, err := imageryClient(opts.HttpClient, 5*time.Minute)
	if err != nil {
		return err
	}
	if opts.Revision == nil {
		opts.Revision = func() (string, error) { return revision(build.Current()) }
	}
	rev, err := opts.Revision()
	if err != nil {
		return err
	}
	run := &streetwidth.Run{
		Layout: layout, DB: root, Client: client, Model: model, Revision: rev,
		Fetchers: opts.Fetchers, StopAfter: opts.StopAfter, KeepGrids: opts.KeepGrids, Full: opts.Full,
		Log: io.MultiWriter(opts.IO.ErrOut, stamped{logFile}),
	}
	fmt.Fprintf(run.Log, "START run %s (pvmt %s, model %s; %d streets a sampled city)\n", layout.Run, run.Revision, model.SHA, streetwidth.SampleStreets)
	list := make([]streetwidth.City, len(cities))
	for i, c := range cities {
		list[i] = streetwidth.City{Name: c.Name, Slug: c.Slug()}
	}
	rows, err := run.Measure(ctx, list)
	fmt.Fprintln(run.Log, "END")

	doc := measureDoc{Run: layout.Run, WidthsDir: layout.WidthsDir(), CityCount: len(cities), MeasuredCount: len(rows), Cities: []statusCity{}}
	for _, r := range rows {
		switch r.Status {
		case streetwidth.StatusDone:
			doc.DoneCount++
		case streetwidth.StatusNoImagery:
			doc.NoImageryCount++
		case streetwidth.StatusHeld:
			doc.HeldCount++
		default:
			doc.FailedCount++
		}
		doc.Cities = append(doc.Cities, statusCityOf(r))
	}
	if opts.JSON != nil {
		if werr := opts.JSON.Write(opts.IO, doc); werr != nil {
			return errors.Join(err, werr)
		}
	} else {
		fmt.Fprintf(opts.IO.Out, "Measured %d of %d cities in run %s: %d done, %d without imagery, %d held, %d failed.\n",
			doc.MeasuredCount, doc.CityCount, doc.Run, doc.DoneCount, doc.NoImageryCount, doc.HeldCount, doc.FailedCount)
	}
	fmt.Fprintf(opts.IO.ErrOut, "Widths are in %s; 'pvmt widths import' stores them.\n", layout.WidthsDir())
	if errors.Is(err, streetwidth.ErrServiceDown) {
		return hint.Withf(fmt.Errorf("stopped after %d cities in a row failed on the imagery service: %w", opts.StopAfter, err),
			"run 'pvmt widths measure' again when the service answers")
	}
	if err != nil {
		return err
	}
	if failed := failedCities(rows); len(failed) > 0 {
		return hint.Withf(fmt.Errorf("%d of %d cities failed (%s)", len(failed), len(rows), strings.Join(failed, ", ")),
			"'pvmt widths status' has the reasons, and running 'pvmt widths measure' again tries them again")
	}
	return nil
}

// failedCities names the cities of rows that failed, the first few of many.
func failedCities(rows []streetwidth.CityRow) []string {
	var failed []string
	for _, r := range rows {
		if strings.HasPrefix(r.Status, "failed-") {
			failed = append(failed, r.Slug)
		}
	}
	const show = 5
	if len(failed) > show {
		failed = append(failed[:show:show], fmt.Sprintf("and %d more", len(failed)-show))
	}
	return failed
}

// revision names the binary in a run's rows: the first twelve digits of its
// commit, with "+dirty" when it was built from a tree with uncommitted
// changes, or its released version when 'go install' built it, which
// records no commit. A build that records neither cannot say what read the
// streets and is refused.
func revision(info build.Info) (string, error) {
	if !info.HasCommit() {
		if info.Sum != "" && info.Version != "" && info.Version != build.VersionDev {
			return info.Version, nil
		}
		return "", hint.Withf(errors.New("this pvmt records neither the commit nor the release it was built from, which a run names beside every city"),
			"install a release (go install ...@latest) or build it with make build")
	}
	rev := info.Commit
	if len(rev) > 12 {
		rev = rev[:12]
	}
	if info.Modified {
		rev += "+dirty"
	}
	return rev, nil
}

// stamped writes each line it is given with the time before it.
type stamped struct{ w io.Writer }

func (s stamped) Write(p []byte) (int, error) {
	if _, err := fmt.Fprintf(s.w, "%s %s", time.Now().Format("2006-01-02 15:04:05"), p); err != nil {
		return 0, err
	}
	return len(p), nil
}
