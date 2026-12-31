package widths

import (
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/jcrussell/solvent-streets/internal/db"
	"github.com/jcrussell/solvent-streets/internal/fsutil"
	"github.com/jcrussell/solvent-streets/internal/hint"
	"github.com/jcrussell/solvent-streets/internal/streetwidth"
	"github.com/jcrussell/solvent-streets/pkg/cmdutil"
	"github.com/jcrussell/solvent-streets/pkg/iostreams"

	"github.com/spf13/cobra"
)

type ReviewOptions struct {
	IO     *iostreams.IOStreams
	RootDB func(context.Context) (*db.RootStore, error)
	// HttpClient is the uncached client the true-color imagery is fetched
	// with.
	HttpClient func() (*http.Client, error)
	runFlags

	Streets      string
	Out          string
	Model        string
	InfraredOnly bool
	// Record, Keep and Blank record decisions and draw nothing.
	Record      string
	Keep, Blank []string
	JSON        *cmdutil.DocumentExporter
}

// reviewDrawDoc is the --json report of a review that drew a page: the
// page and the streets on it.
type reviewDrawDoc struct {
	Run         string `json:"run"`
	Page        string `json:"page"`
	StreetCount int    `json:"street_count"`
}

// reviewRecordDoc is the --json report of a review that recorded decisions:
// the run's decisions file, and the decisions this command recorded.
type reviewRecordDoc struct {
	Run           string `json:"run"`
	DecisionsFile string `json:"decisions_file"`
	KeepCount     int    `json:"keep_count"`
	BlankCount    int    `json:"blank_count"`
}

func NewCmdReview(f *cmdutil.Factory, runF func(context.Context, *ReviewOptions) error) *cobra.Command {
	opts := &ReviewOptions{IO: f.IOStreams, RootDB: f.RootDB, HttpClient: f.UncachedHttpClient}
	cmd := &cobra.Command{
		Use:   "review",
		Args:  cobra.NoArgs,
		Short: "Review a run's streets against the curbs the reader found",
		Long: `Write a page of the streets named in --streets: for each, up to 8 of its
measuring points spread along it, each point's aerial crop with the ruler
across the street and the two curbs the reader found, and what the reader
made of the point. The top row is color infrared, the imagery the reader
read; the bottom row is the same crops in true color, fetched for the page.

--streets is a CSV with slug and id columns, as 'pvmt widths status
--extremes' writes. A reviewer judges each street's curb-to-curb width from
the ruler against the width the run wrote, and records the decision: keep
for a width that is right, blank for one that is wrong. Fill in the
decision column of the same CSV and give it back with --record, or name
streets one at a time with --keep and --blank. The decisions are kept in
the run (review.csv); the width files are not changed. 'pvmt widths import'
stores no width decided against, and holds a city that has a width outside
3.5 to 25 m with no decision.

The points are drawn again from the city's stored roads. When those are no
longer the roads the run drew its streets from, the city is refused: its
points would not be the ones the run read.`,
		Example: `  pvmt widths status --extremes extremes.csv
  pvmt widths review --streets extremes.csv --out review
  # open review/index.html, fill in the decision column of extremes.csv, then
  pvmt widths review --record extremes.csv

  # or one street at a time
  pvmt widths review --blank vallejo-ca=osm:way:8719748 \
      --keep vallejo-ca=osm:way:8723292`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := opts.Validate(); err != nil {
				return err
			}
			if runF != nil {
				return runF(cmd.Context(), opts)
			}
			return runReview(cmd.Context(), opts)
		},
	}
	opts.add(cmd, f)
	cmd.Flags().StringVar(&opts.Streets, "streets", "", "CSV of the streets to draw, with slug and id columns")
	cmd.Flags().StringVar(&opts.Out, "out", "", "Directory to write the page and its crops to")
	cmd.Flags().StringVar(&opts.Record, "record", "", "CSV of decisions to record, with slug, id and decision columns (keep or blank)")
	cmd.Flags().StringArrayVar(&opts.Keep, "keep", nil, "SLUG=ID: record that this street's width is right (repeat)")
	cmd.Flags().StringArrayVar(&opts.Blank, "blank", nil, "SLUG=ID: record that this street's width is wrong and is not to be stored (repeat)")
	cmd.Flags().StringVar(&opts.Model, "model", "", "The forest the run read with, for its confidence floor (default: the one built in)")
	cmd.Flags().BoolVar(&opts.InfraredOnly, "infrared-only", false, "Skip the true-color row, which is fetched from the imagery service")
	// For a run read with another forest than the one built in, as
	// 'measure --model' is.
	_ = cmd.Flags().MarkHidden("model") // the flag is defined above
	cmdutil.AddDocumentJSONFlags(cmd, &opts.JSON, "Emit the report as JSON instead of text")
	return cmd
}

// Validate checks the flags.
func (o *ReviewOptions) Validate() error {
	recording := o.Record != "" || len(o.Keep) > 0 || len(o.Blank) > 0
	switch {
	case recording && (o.Streets != "" || o.Out != ""):
		return cmdutil.FlagErrorf("draw streets (--streets and --out) or record decisions (--record, --keep, --blank), not both at once")
	case !recording && (o.Streets == "" || o.Out == ""):
		return cmdutil.FlagErrorf("--streets and --out are required to draw streets; --record, --keep or --blank to record decisions")
	}
	for _, v := range slices.Concat(o.Keep, o.Blank) {
		if slug, id, ok := strings.Cut(v, "="); !ok || slug == "" || id == "" {
			return cmdutil.FlagErrorf("want SLUG=ID, got %q", v)
		}
	}
	return o.validate()
}

// runRecord records review decisions in the run.
func runRecord(opts *ReviewOptions) error {
	layout, err := opts.layout()
	if err != nil {
		return err
	}
	decided, err := streetwidth.ReadDecisions(layout)
	if err != nil {
		return err
	}
	given, err := opts.given()
	if err != nil {
		return err
	}
	// A decision is of a street the run has a width of.
	counts := map[string]int{}
	for _, slug := range slices.Sorted(maps.Keys(given)) {
		file, err := streetwidth.ReadWidthFile(layout.Widths(slug))
		if err != nil {
			return fmt.Errorf("%s has no widths in run %s: %w", slug, layout.Run, err)
		}
		widths := file.ByID()
		for id, d := range given[slug] {
			if _, ok := widths[id]; !ok {
				return fmt.Errorf("%s is not a street of %s's width file in run %s", id, slug, layout.Run)
			}
			if err := decided.Set(slug, id, d.Decision, d.Note); err != nil {
				return err
			}
			counts[d.Decision]++
		}
	}
	if counts[streetwidth.DecideKeep]+counts[streetwidth.DecideBlank] == 0 {
		return errors.New("no decision to record: every row's decision column is empty")
	}
	if err := decided.Write(layout); err != nil {
		return err
	}
	doc := reviewRecordDoc{Run: layout.Run, DecisionsFile: layout.Decisions(), KeepCount: counts[streetwidth.DecideKeep], BlankCount: counts[streetwidth.DecideBlank]}
	if opts.JSON != nil {
		return opts.JSON.Write(opts.IO, doc)
	}
	fmt.Fprintf(opts.IO.Out, "Recorded %d widths to keep and %d to leave out, in %s.\n", doc.KeepCount, doc.BlankCount, doc.DecisionsFile)
	return nil
}

// given are the decisions the flags name: those of --record's list, then
// --keep's and --blank's.
func (o *ReviewOptions) given() (streetwidth.Decisions, error) {
	given := streetwidth.Decisions{}
	if o.Record != "" {
		f, err := os.Open(o.Record)
		if err != nil {
			return nil, err
		}
		err = given.Merge(f, o.Record)
		_ = f.Close() // a file that was only read
		if err != nil {
			return nil, err
		}
	}
	for _, v := range o.Keep {
		slug, id, _ := strings.Cut(v, "=")                  // checked by Validate
		_ = given.Set(slug, id, streetwidth.DecideKeep, "") // keep is a decision
	}
	for _, v := range o.Blank {
		slug, id, _ := strings.Cut(v, "=")
		_ = given.Set(slug, id, streetwidth.DecideBlank, "") // as keep
	}
	return given, nil
}

func runReview(ctx context.Context, opts *ReviewOptions) error {
	if opts.Record != "" || len(opts.Keep) > 0 || len(opts.Blank) > 0 {
		return runRecord(opts)
	}
	ctx = cmdutil.ContextOr(ctx)
	layout, err := opts.layout()
	if err != nil {
		return err
	}
	model, err := streetwidth.LoadModel(opts.Model)
	if err != nil {
		return fmt.Errorf("model: %w", err)
	}
	slugs, ids, err := wantedStreets(opts.Streets)
	if err != nil {
		return err
	}
	streets, err := opts.draw(ctx, layout, slugs, ids, model.Forest.ConfFloor)
	if err != nil {
		return err
	}
	if len(streets) == 0 {
		return fmt.Errorf("none of the streets in %s could be drawn", opts.Streets)
	}
	if err := os.MkdirAll(opts.Out, 0o750); err != nil {
		return err
	}
	page := filepath.Join(opts.Out, "index.html")
	if err := fsutil.WriteFileFunc(page, outputPerm, func(w io.Writer) error {
		return streetwidth.WriteReviewPage(w, layout.Run, model.Forest.ConfFloor, streets)
	}); err != nil {
		return err
	}
	if opts.JSON != nil {
		return opts.JSON.Write(opts.IO, reviewDrawDoc{Run: layout.Run, Page: page, StreetCount: len(streets)})
	}
	fmt.Fprintf(opts.IO.Out, "Drew %d streets to %s.\n", len(streets), page)
	return nil
}

// draw draws the streets ids names of each city of slugs, in that order,
// with the curbs the run read at or above floor.
func (o *ReviewOptions) draw(ctx context.Context, layout streetwidth.Layout, slugs []string, ids map[string][]string,
	floor float64) ([]streetwidth.ReviewStreet, error) {
	rows, err := streetwidth.ReadTable(layout.Table())
	if err != nil {
		return nil, err
	}
	root, err := o.RootDB(ctx)
	if err != nil {
		return nil, err
	}
	imagery := map[string]cityImagery{} // by the name of the source a city was read on
	var streets []streetwidth.ReviewStreet
	for _, slug := range slugs {
		i := slices.IndexFunc(rows, func(r streetwidth.CityRow) bool { return r.Slug == slug && r.Status == streetwidth.StatusDone })
		if i < 0 {
			cmdutil.Warnf(o.IO, "%s is not a done city of run %s; its %d streets are left out", slug, layout.Run, len(ids[slug]))
			continue
		}
		file, err := streetwidth.ReadWidthFile(layout.Widths(slug))
		if err != nil {
			return nil, err
		}
		name := rows[i].Imagery
		im, ok := imagery[name]
		if !ok {
			if im, err = o.imagery(layout, name); err != nil {
				return nil, fmt.Errorf("%s: %w", slug, err)
			}
			imagery[name] = im
		}
		city, err := streetwidth.ReviewCity(ctx, root, layout, rows[i], ids[slug], file.ByID(), floor,
			im.infrared, im.trueColor, im.zoom, o.Out)
		if err != nil {
			return nil, reviewFailed(slug, err)
		}
		if len(city) < len(ids[slug]) {
			cmdutil.Warnf(o.IO, "%s: %d of its %d streets are not in its width file or are no longer stored roads", slug, len(ids[slug])-len(city), len(ids[slug]))
		}
		streets = append(streets, city...)
	}
	return streets, nil
}

// reviewFailed says why slug's streets could not be drawn.
func reviewFailed(slug string, err error) error {
	if errors.Is(err, streetwidth.ErrRoadsChanged) || errors.Is(err, streetwidth.ErrDrawChanged) {
		return hint.Withf(fmt.Errorf("%s: %w, so its points cannot be drawn as the run read them", slug, err),
			"measure it again in a new run ('pvmt --city %s widths measure --run <name>')", slug)
	}
	return fmt.Errorf("%s: %w", slug, err)
}

// cityImagery is what a city's crops are drawn from.
type cityImagery struct {
	infrared  streetwidth.TileFetcher
	trueColor streetwidth.TileFetcher // nil with --infrared-only
	zoom      int
}

// imagery is the imagery of the source named name: the infrared the reader
// read, from the cache, and the same flights in true color.
func (o *ReviewOptions) imagery(layout streetwidth.Layout, name string) (cityImagery, error) {
	src, ok := streetwidth.Sources[name]
	if !ok {
		return cityImagery{}, fmt.Errorf("was read on imagery this pvmt does not know: %q", name)
	}
	im := cityImagery{zoom: src.Zoom,
		infrared: streetwidth.SharedTiles(streetwidth.CachedTiles(layout.TileCache(name)), streetwidth.SharedTilesKept)}
	if o.InfraredOnly {
		return im, nil
	}
	var err error
	im.trueColor, err = o.trueColor(layout, src.TrueColor)
	return im, err
}

// trueColor is the fetcher of the true-color crops of the source named name.
func (o *ReviewOptions) trueColor(layout streetwidth.Layout, name string) (streetwidth.TileFetcher, error) {
	client, err := imageryClient(o.HttpClient, time.Minute)
	if err != nil {
		return nil, err
	}
	tiles := streetwidth.HTTPTiles(client, streetwidth.Sources[name], layout.TileCache(name), 2)
	return streetwidth.SharedTiles(tiles, streetwidth.SharedTilesKept), nil
}

// wantedStreets reads the streets to draw from the CSV at path: the cities
// in the order they first appear, and each one's street ids.
func wantedStreets(path string) (slugs []string, ids map[string][]string, err error) {
	want, err := readCSV(path)
	if err != nil {
		return nil, nil, err
	}
	slugCol, idCol := slices.Index(want[0], "slug"), slices.Index(want[0], "id")
	if slugCol < 0 || idCol < 0 {
		return nil, nil, fmt.Errorf("%s: no slug or id column", path)
	}
	ids = map[string][]string{}
	for _, rec := range want[1:] {
		if len(ids[rec[slugCol]]) == 0 {
			slugs = append(slugs, rec[slugCol])
		}
		ids[rec[slugCol]] = append(ids[rec[slugCol]], rec[idCol])
	}
	return slugs, ids, nil
}

// readCSV reads the CSV at path, which must have a header.
func readCSV(path string) ([][]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }() // a file that was only read
	recs, err := csv.NewReader(f).ReadAll()
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if len(recs) == 0 {
		return nil, fmt.Errorf("%s: %w", path, errors.New("empty file"))
	}
	return recs, nil
}
