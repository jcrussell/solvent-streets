package compute

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jcrussell/solvent-streets/internal/cityfeatures"
	"github.com/jcrussell/solvent-streets/internal/config"
	"github.com/jcrussell/solvent-streets/internal/db"
	"github.com/jcrussell/solvent-streets/internal/filter"
	"github.com/jcrussell/solvent-streets/internal/forecast"
	"github.com/jcrussell/solvent-streets/internal/geo"
	"github.com/jcrussell/solvent-streets/internal/hint"
	"github.com/jcrussell/solvent-streets/internal/metric"
	"github.com/jcrussell/solvent-streets/internal/resource"
	"github.com/jcrussell/solvent-streets/internal/results"
	"github.com/jcrussell/solvent-streets/internal/tui"
	"github.com/jcrussell/solvent-streets/internal/units"
	"github.com/jcrussell/solvent-streets/internal/warn"
	"github.com/jcrussell/solvent-streets/pkg/cmdutil"
	"github.com/jcrussell/solvent-streets/pkg/iostreams"

	"github.com/spf13/cobra"
)

type Options struct {
	IO *iostreams.IOStreams
	cmdutil.CityScope
	UnitSystem     func() units.System
	ResourceType   resource.Source
	MaintainedOnly bool
	Exporter       cmdutil.Exporter
	rows           *[]computeRow // multi-city accumulator; nil for single-pass JSON
	// Prebuilt, when non-nil, is the city's prepared boundary and clipped hex
	// grid, built once for the city and reused as-is (read-only) instead of
	// parsing the boundary and clipping the lattice here. Set by `all compute`
	// via RunResourceForCity so the expensive boundary preparation and clip run
	// once per city rather than once per resource. nil means build both in
	// this run (the standalone `roads/parking/... compute` path). Both depend
	// only on (boundary, hex edge), identical across resources for a city.
	Prebuilt *geo.CityGeometry
	// Draft, when non-nil, is the latest-compute update the caller is
	// assembling (`all compute` commits one per city once all its steps are
	// done). nil means this run owns its draft and commits it (see WithDraft).
	Draft *db.Draft
}

type computeRow struct {
	City         string  `json:"city"`
	ResourceType string  `json:"resource_type"`
	Scope        string  `json:"scope"` // "all" or "city"
	FeatureCount int     `json:"feature_count"`
	Area         float64 `json:"area"`
	// ParkingSpaces is the parking resource's estimated vehicle capacity
	// (0 and omitted for every other resource).
	ParkingSpaces int `json:"parking_spaces,omitempty"`
	// RunID is the run this compute wrote. Under `all compute` it is
	// committed into the city's latest compute once all of the city's steps
	// are done.
	RunID int64 `json:"run_id,omitempty"`
}

var _ cmdutil.RowExporter = computeRow{}

func (r computeRow) ExportData(fields []string) map[string]any {
	return computeFields.Export(r, fields)
}

var computeFields = cmdutil.Fields[computeRow]{
	cmdutil.Always("city", func(r computeRow) any { return r.City }),
	cmdutil.Always("resource_type", func(r computeRow) any { return r.ResourceType }),
	cmdutil.Always("scope", func(r computeRow) any { return r.Scope }),
	cmdutil.Always("feature_count", func(r computeRow) any { return r.FeatureCount }),
	cmdutil.Always("area", func(r computeRow) any { return r.Area }),
	cmdutil.OmitZero("parking_spaces", func(r computeRow) int { return r.ParkingSpaces }),
	cmdutil.OmitZero("run_id", func(r computeRow) int64 { return r.RunID }),
}

// Short is the one-line help of the coverage compute subcommand of a
// command group whose features are noun ("roads", "parking lots").
func Short(noun string) string {
	return "Compute paved area per hex from the stored " + noun
}

// Long is the --help description of the coverage compute subcommand of the
// command group named group, whose features are noun.
func Long(group, noun string, rt resource.Source) string {
	surface, also := "areas as mapped", ""
	switch rt.Type() {
	case resource.TypeRoads:
		surface = "each road buffered to its measured width, or to one filled from measured roads or implied by its tags: " +
			cmdutil.HelpTopic("methodology", "road-widths")
	case resource.TypeSidewalks:
		surface = "each line buffered to the width its tags imply"
	case resource.TypeParking:
		also = " Parking also stores an estimate of spaces."
	case resource.TypeCombined:
	}
	return fmt.Sprintf(`Turn the stored %s of every configured city, or the one --city
names, into paved surface (%s), clip it to the city boundary, and measure
its area in each hex of the city's grid.%s Totals are kept for every
jurisdiction and for the city-maintained subset. The result updates this
resource's part of the city's latest compute, under the current config
hash; run 'pvmt snapshots create <name>' to publish it.

Needs a prior 'pvmt %s ingest'. Rerun after re-ingesting or after changing a
setting that affects results.`, noun, surface, also, group)
}

// Example is the --help example text for the coverage compute subcommand of
// the command group named group (`pvmt <group> compute`), whose features are
// noun.
func Example(group, noun string) string {
	return fmt.Sprintf(`  # Compute per-hex coverage for %s across every configured city
  pvmt %s compute

  # Print only the city-maintained results
  pvmt %s compute --maintained-only

  # Scope to a single city
  pvmt --city oakland-ca %s compute`, noun, group, group, group)
}

func NewCmdCompute(f *cmdutil.Factory, rt resource.Source, runF func(context.Context, *Options) error) *cobra.Command {
	opts := &Options{
		IO:           f.IOStreams,
		CityScope:    f.CityScope(),
		UnitSystem:   f.UnitSystem,
		ResourceType: rt,
	}

	t := rt.Type()
	cmd := &cobra.Command{
		Use:     "compute",
		Args:    cobra.NoArgs,
		Short:   Short(string(t)),
		Long:    Long(string(t), string(t), rt),
		Example: Example(string(t), string(t)),
		RunE: func(cmd *cobra.Command, args []string) error {
			if runF != nil {
				return runF(cmd.Context(), opts)
			}
			return runComputeAllCities(cmd.Context(), f, opts)
		},
	}

	cmd.Flags().BoolVar(&opts.MaintainedOnly, "maintained-only", false, "Print only the city-maintained results (--json still includes every jurisdiction)")
	cmdutil.AddJSONFlags(cmd, &opts.Exporter, computeFields.Names())

	return cmd
}

// RunResourceForCity computes stats for a single resource type against the
// already city-scoped factory f, reusing geometry, the caller-supplied
// boundary and clipped hex grid (nil = build them for this run). `all
// compute` calls it in-process — instead of executing a nested cobra command
// — so one boundary and grid can be shared across the per-resource passes.
// It mirrors the Options NewCmdCompute builds and runs the same single-city
// path (TTY/JSON routing included).
//
// draft is the latest-compute update the caller is assembling; nil commits
// this run's own.
func RunResourceForCity(ctx context.Context, f *cmdutil.Factory, rt resource.Source, geometry *geo.CityGeometry, draft *db.Draft) error {
	// Pre-check cancellation before doing any work. The `all` fan-out calls
	// this in-process, bypassing cmdutil.ForEachCity's pre-check, so without it
	// a mid-fan-out cancellation aborts only because the store or HTTP layer happens to
	// surface context.Canceled. Real sqlite does; a ctx-ignoring store —
	// dbtest.MockStore — would run every remaining resource after cancellation.
	if err := ctx.Err(); err != nil {
		return err
	}
	opts := &Options{
		IO:           f.IOStreams,
		CityScope:    f.CityScope(),
		UnitSystem:   f.UnitSystem,
		ResourceType: rt,
		Prebuilt:     geometry,
		Draft:        draft,
	}
	return runCompute(ctx, opts)
}

func runComputeAllCities(ctx context.Context, f *cmdutil.Factory, opts *Options) error {
	return cmdutil.ForEachCityRows(ctx, f, opts.IO, opts.Exporter, func(ctx context.Context, cf *cmdutil.Factory, rows *[]computeRow) error {
		cityOpts := *opts
		cityOpts.CityScope, cityOpts.rows = cf.CityScope(), rows
		return runCompute(ctx, &cityOpts)
	})
}

// Phase indices for the TUI step checklist.
const (
	phaseProcess = iota
	phaseHexGrid
	phaseClip
	phaseStats
	phaseSave
)

func runCompute(ctx context.Context, opts *Options) error {
	// JSON mode (--json set) routes prose to discard and disables TUI so
	// only the final JSON payload reaches stdout (data to Out, chatter
	// to ErrOut).
	if opts.Exporter != nil {
		// JSON mode: the final payload is written separately by WriteRows, so
		// result DATA is discarded here and human progress is discarded too —
		// only warnings (errOut) reach the user.
		return doCompute(ctx, io.Discard, io.Discard, opts.IO.ErrOut, tui.NoopNotifier{}, opts)
	}
	if opts.IO.CanRunTUI() {
		return runComputeTUI(ctx, opts)
	}
	// Plain (non-TTY, non-JSON): result DATA goes to Out; human progress
	// chatter and warnings go to ErrOut so a redirected stdout captures only
	// the command's data.
	return doCompute(ctx, opts.IO.Out, opts.IO.ErrOut, opts.IO.ErrOut, tui.NoopNotifier{}, opts)
}

func runComputeTUI(ctx context.Context, opts *Options) error {
	city, err := opts.CurrentCity()
	if err != nil {
		return err
	}
	label := fmt.Sprintf("Computing %s · %s", opts.ResourceType.Type(), city.Name)
	steps := []tui.Step{
		{Name: "Processing features"},
		{Name: "Generating hex grid"},
		{Name: "Clipping hexes to boundary"},
		{Name: "Computing hex stats"},
		{Name: "Saving results"},
	}
	done := tui.DoneConfig{
		SuccessMsg: fmt.Sprintf("%s compute complete for %s", opts.ResourceType.Type(), city.Name),
	}
	return tui.Run(ctx, tui.Terminal{In: opts.IO.In, Out: opts.IO.ErrOut}, label, steps, done, func(ctx context.Context, out io.Writer, errOut io.Writer, notify tui.PhaseNotifier) error {
		// In the TUI both result DATA and progress chatter render through the
		// progress writer (out); warnings render through the warn writer
		// (errOut), so chatter shows as progress detail rather than as
		// warnings.
		return doCompute(ctx, out, out, errOut, notify, opts)
	})
}

// computer bundles the per-run environment shared by the hex-pipeline methods
// built once in doCompute, then computeHexPipeline / processCityResults
// are invoked as methods with only the varying payload
// (resFeatures, clippedHexes, buffered) as explicit args.
type computer struct {
	opts     *Options
	cfg      *config.Config
	city     *config.CityConfig
	store    db.Store
	proj     *geo.UTMProjector // boundary.Proj
	boundary *geo.Boundary     // the city boundary, prepared
	runID    int64             // the run every row of this compute is tagged with
	sys      units.System
	notify   tui.PhaseNotifier
	out      io.Writer // result DATA (printResults / printCohortBreakdown)
	progress io.Writer // human progress chatter ("Loading...", "Generated N hexes")
	errOut   io.Writer // warnings
}

func doCompute(ctx context.Context, out, progress, errOut io.Writer, notify tui.PhaseNotifier, opts *Options) error {
	cfg, city, store, err := opts.Load(ctx)
	if err != nil {
		return err
	}

	producer := string(opts.ResourceType.Type())
	// Digests first: an ingest landing after this makes the run stale, never
	// falsely current.
	inputs, err := db.ReadProducerInputs(ctx, store, producer)
	if err != nil {
		return err
	}
	var boundary *geo.Boundary
	if opts.Prebuilt != nil {
		boundary = opts.Prebuilt.Boundary
	} else if boundary, err = LoadBoundary(ctx, store, city, opts.IO.ErrOut); err != nil {
		return err
	}

	c := &computer{
		opts:     opts,
		cfg:      cfg,
		city:     city,
		store:    store,
		proj:     boundary.Proj,
		boundary: boundary,
		sys:      opts.UnitSystem(),
		notify:   notify,
		out:      out,
		progress: progress,
		errOut:   errOut,
	}

	// No features is an empty result (ErrNoResults) that removes the
	// resource's part, so coverage computed from features
	// that are gone (a source removed and swept) stops being published. A
	// city that never had the part is unchanged: dropping an absent part is a
	// no-op commit.
	resFeatures, err := c.loadResourceFeatures(ctx)
	if errors.Is(err, cmdutil.ErrNoResults) {
		return WithDraft(ctx, opts.Draft, store, cfg, city, func(draft *db.Draft) error {
			draft.Drop(producer)
			return err
		})
	}
	if err != nil {
		return err
	}
	return WithDraft(ctx, opts.Draft, store, cfg, city, func(draft *db.Draft) error {
		runID, err := draft.NewRun(ctx, producer, inputs)
		if err != nil {
			return err
		}
		c.runID = runID
		if err := c.computeAndSave(ctx, resFeatures); err != nil {
			return geometryHint(err, city, opts.ResourceType.Type())
		}
		draft.Put(producer, runID)
		return nil
	})
}

// computeAndSave runs the coverage passes over resFeatures and saves every
// result row under c.runID.
func (c *computer) computeAndSave(ctx context.Context, resFeatures []resource.Feature) error {
	opts, notify, progress, proj := c.opts, c.notify, c.progress, c.proj
	jurisdictionCounts := filter.Summary(resFeatures)
	fmt.Fprintf(progress, "  Total: %d features (%s)\n", len(resFeatures), jurisdictionBreakdown(jurisdictionCounts))

	// Buffer every feature exactly once. The "all" and "city" passes share
	// this slice; the city pass filters on jurisdiction without invoking
	// BufferFeaturesPaired again, and cohort stats re-use the same polygons.
	allBuffered := opts.ResourceType.BufferFeaturesPaired(ctx, resFeatures, proj)
	// BufferFeaturesPaired is ParallelMap-backed and returns an empty (partial)
	// slice with no error on cancellation. Distinguish a real "no valid
	// geometries" from a SIGINT so a canceled run reports context.Canceled
	// rather than a misleading buffer error — and so callers up the chain
	// (forEachResource, all compute) can special-case cancellation.
	if err := ctx.Err(); err != nil {
		notify.PhaseDone(phaseProcess, err)
		return fmt.Errorf("compute canceled: %w", err)
	}
	if len(allBuffered) == 0 {
		err := errors.New("buffer features: no valid geometries to process")
		notify.PhaseDone(phaseProcess, err)
		return err
	}
	notify.PhaseDone(phaseProcess, nil)
	// Parking only: each lot's kind and estimated spaces, taken over every
	// feature so a lot's estimate is the same in both scopes (nil for other
	// resources).
	lots := c.parkingLots(allBuffered)
	cityBuffered, cityLots := filterBufferedByJurisdiction(allBuffered, lots, filter.JurisdictionCity)

	// Coverage is measured over the features that are pavement at ground
	// level; spaces are estimated from all of them (see resource.AtSurface).
	paved := resource.AtSurface(allBuffered)
	hexStats, shares, clippedHexes, err := c.computeHexPipeline(ctx, paved)
	if err != nil {
		return err
	}
	hexStats, sums, err := c.mergeSpaces(ctx, hexStats, opts.ResourceType.Type(), allBuffered, lots, clippedHexes)
	if err != nil {
		return err
	}
	// Roads only: each hex's mean width and how local the evidence for it is.
	widthHexes, err := c.widthHexRows(ctx, paved, clippedHexes)
	if err != nil {
		return err
	}
	// ParallelMap returns partial results (no error) on cancellation, so a
	// SIGINT'd run would otherwise persist truncated hex stats. Guard between
	// compute and persistence: bail on cancellation without saving anything
	// (the run is then discarded, never committed).
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("compute canceled: %w", err)
	}
	parkingRows := c.parkingRows(opts.ResourceType.Type(), allBuffered, lots, sums)
	if err := c.saveAllJurisdictionsResult(ctx, resFeatures, shares, hexStats, parkingRows); err != nil {
		return err
	}
	if err := c.store.SaveHexMetrics(ctx, c.runID, widthHexes); err != nil {
		return fmt.Errorf("save hex widths: %w", err)
	}

	var cityFeatures []resource.Feature
	for _, f := range resFeatures {
		if filter.IsCity(f.Tags) {
			cityFeatures = append(cityFeatures, f)
		}
	}
	if err := c.processCityResults(ctx, cityFeatures, cityBuffered, cityLots, cityShares(shares), clippedHexes); err != nil {
		return err
	}

	return c.saveHexStats(ctx, hexStats)
}

// partitionRoads splits the road area of each hex among road classes and
// jurisdictions (resource.PartitionRoadAreas), each square meter counted
// once. Both scopes read the one split: a class's all-owner area is its
// shares summed over every jurisdiction, and its city-maintained area is the
// city's shares alone, so a class can never hold more city-maintained area
// than all-owner area and each scope's classes sum to its total.
func partitionRoads(ctx context.Context, buffered []resource.BufferedFeature, hexes []geo.Hex, counter *atomic.Int64) ([]resource.RoadShare, error) {
	return resource.PartitionRoadAreas(ctx, buffered, filter.Owners(buffered), filter.RoadOwnerPrecedence(), hexes, counter)
}

// cityShares returns the city-maintained shares, in order.
func cityShares(shares []resource.RoadShare) []resource.RoadShare {
	var out []resource.RoadShare
	for _, sh := range shares {
		if sh.Owner == filter.JurisdictionCity.String() {
			out = append(out, sh)
		}
	}
	return out
}

// jurisdictionBreakdown renders feature counts per bucket for the progress
// line, "12 city, 3 state": the city count always, the others when present.
func jurisdictionBreakdown(counts map[filter.Jurisdiction]int) string {
	var parts []string
	for _, j := range filter.Jurisdictions {
		if n := counts[j]; n > 0 || j == filter.JurisdictionCity {
			parts = append(parts, fmt.Sprintf("%d %s", n, j))
		}
	}
	return strings.Join(parts, ", ")
}

// sumSpaces totals the apportioned spaces over a hex-stat slice, rounded to
// a whole count: the city-level figure is the sum of the hex-clipped shares,
// so it stays consistent with area (also a sum over clipped hexes).
func sumSpaces(stats []geo.HexStat) int {
	var s float64
	for _, st := range stats {
		s += st.ParkingSpaces
	}
	return int(math.Round(s))
}

// filterBufferedByJurisdiction returns the subset of buffered features whose
// source feature tags classify as j, sharing the same geom values rather than
// re-buffering, and the matching subset of lots (nil when lots is nil).
func filterBufferedByJurisdiction(bufs []resource.BufferedFeature, lots []resource.ParkingLot, j filter.Jurisdiction) ([]resource.BufferedFeature, []resource.ParkingLot) {
	out := make([]resource.BufferedFeature, 0, len(bufs))
	var outLots []resource.ParkingLot
	for i, b := range bufs {
		if filter.ClassifyJurisdiction(b.Feature.Tags) != j {
			continue
		}
		out = append(out, b)
		if lots != nil {
			outLots = append(outLots, lots[i])
		}
	}
	return out, outLots
}

// LoadBoundary reads the city's stored boundary and prepares it
// (geo.PrepareBoundary: its bbox, its UTM projection, the projected geometry
// and its segment index), warning on warnOut (nil: not at all) about an
// oversized bbox or dropped sub-polygons. It is the single source of the
// projection every per-city pass (coverage, the combined pass, service
// routing) must share so their hex ids and meters agree. A boundary the hex
// grid cannot be clipped against fails the city (the error wraps
// geo.ErrNoClipBoundary): results over the unclipped lattice would take paved
// share and coverage over the whole bbox and read as the city's.
func LoadBoundary(ctx context.Context, store db.Store, city *config.CityConfig, warnOut io.Writer) (*geo.Boundary, error) {
	boundaryGJSON, err := store.GetBoundary(ctx)
	if err != nil {
		return nil, fmt.Errorf("get boundary: %w", err)
	}
	if boundaryGJSON == "" {
		return nil, cmdutil.NeedsFirst(fmt.Errorf("no boundary stored for %s", city.Name),
			"pvmt --city "+city.Slug()+" all ingest")
	}
	b, err := geo.PrepareBoundary(boundaryGJSON)
	if err != nil {
		return nil, hint.Withf(fmt.Errorf("%s: %w", city.Name, err),
			rebuildBoundaryHint, city.Slug())
	}
	if warnOut == nil {
		return b, nil
	}
	// A single UTM zone is picked from the bbox center; a bbox much wider than
	// one 6° zone gets distorted metric areas/lengths near its edges. Warn so an
	// oversized city isn't silently mis-measured (bbox is [south,west,north,east],
	// so the lon span is east-west = bbox[3]-bbox[1]).
	if geo.BBoxExceedsUTMZone(b.BBox) {
		warn.Fprintf(warnOut, "%s: its boundary spans %.1f° of longitude, more than one UTM zone (%d); metric areas near the edges may be distorted",
			city.Name, b.BBox[3]-b.BBox[1], b.Proj.Zone)
	}
	// Surface partial boundary loss: a degenerate sub-polygon that fails
	// cleaning silently drops a whole landmass from the boundary, shrinking
	// computed area and hex coverage. Warn so operators can fix the source.
	if b.Dropped > 0 {
		warn.Fprintf(warnOut, "%s: %d degenerate boundary sub-polygons dropped, so its area and hex coverage leave them out", city.Name, b.Dropped)
	}
	return b, nil
}

// rebuildBoundaryHint is the hint for a boundary compute cannot use.
const rebuildBoundaryHint = "re-resolve the stored boundary with 'pvmt --city %s roads ingest --rebuild-boundary'"

// geometryHint is err with what to do about a hex whose geometry failed
// (geo.HexError): the boundary when the grid could not be clipped to it, else
// the feature of rt it names. Any other error is returned as it is.
func geometryHint(err error, city *config.CityConfig, rt resource.Type) error {
	he, ok := errors.AsType[*geo.HexError](err)
	switch {
	case !ok:
		return err
	case he.Geom < 0:
		return hint.Withf(err, rebuildBoundaryHint, city.Slug())
	case he.Name == "":
		return err
	}
	return hint.Withf(err, "look at the feature with 'pvmt --city %s %s show %s'; once its shape is corrected at its source, run 'pvmt --city %s %s ingest --force'",
		city.Slug(), rt, he.Name, city.Slug(), rt)
}

// loadResourceFeatures reads features for opts.ResourceType from store and
// returns them in resource.Feature form. out/errOut come from the computer
// so prose honors the JSON/TTY routing chosen by doCompute's caller.
func (c *computer) loadResourceFeatures(ctx context.Context) ([]resource.Feature, error) {
	c.notify.PhaseStart(phaseProcess)
	t := c.opts.ResourceType.Type()
	fmt.Fprintf(c.progress, "Loading %s features from database...\n", t)
	loaded, err := cityfeatures.Measured(ctx, c.store, t)
	if err != nil {
		c.notify.PhaseDone(phaseProcess, err)
		return nil, err
	}
	if loaded.Stored == 0 {
		c.notify.PhaseDone(phaseProcess, errors.New("no features"))
		return nil, cmdutil.SkipNeedsFirst(c.errOut, fmt.Errorf("no %s features stored for %s", t, c.city.Name),
			fmt.Sprintf("pvmt --city %s %s ingest", c.city.Slug(), t))
	}
	if len(loaded.Features) == 0 {
		// Rows are stored, but none is pavement to measure: the same as none,
		// except that another ingest would fetch the same rows.
		c.notify.PhaseDone(phaseProcess, errors.New("no features"))
		warn.Fprint(c.errOut, hint.With(
			fmt.Errorf("none of the %d %s features stored for %s is a road surface", loaded.Stored, t, c.city.Name),
			"check the highway values its source gives; platforms, closed and planned ways are not measured"))
		return nil, cmdutil.ErrNoResults
	}
	if loaded.LeftOut > 0 {
		warn.Fprint(c.errOut, fmt.Errorf("%s holds roads from two sources; measuring its %d %s roads and leaving out the %d others",
			c.city.Name, len(loaded.Features), loaded.Source, loaded.LeftOut))
	}
	features, basis, err := cityfeatures.Widths(ctx, c.store, t, loaded.Features, c.proj)
	if err != nil {
		c.notify.PhaseDone(phaseProcess, err)
		return nil, err
	}
	fmt.Fprintf(c.progress, "Processing %d features (UTM zone %d)...\n", len(features), c.proj.Zone)
	if basis != (resource.WidthBasis{}) {
		fmt.Fprintln(c.progress, widthBasisLine(basis))
	}
	if basis.Unmatched > 0 {
		warn.Fprintf(c.errOut, "%s: %d stored width readings are of no road the city has now, or of one no longer of a measured class, and were not used (ingested again since they were measured?)",
			c.city.Name, basis.Unmatched)
	}
	return features, nil
}

// saveAllJurisdictionsResult persists the every-jurisdiction city totals,
// cohort stats, and prose summary, with parkingRows (nil but for parking).
// features is every input feature, including any dropped by the buffer step:
// the total and the cohorts both count them.
func (c *computer) saveAllJurisdictionsResult(ctx context.Context, features []resource.Feature, shares []resource.RoadShare, hexStats []geo.HexStat, parkingRows []db.CityMetric) error {
	featureCount := len(features)
	// Each hex counts overlapping features once (computeHexPipeline), so
	// summing the hexes does not double-count a crossing.
	var area float64
	for _, s := range hexStats {
		area += s.Area
	}

	rtAll := c.opts.ResourceType.Type()
	spaces := sumSpaces(hexStats)
	cohorts := c.buildCohorts(features, shares, area)
	length, err := c.lineLength(ctx, rtAll, features)
	if err != nil {
		return err
	}
	rows := append(results.TotalRows(rtAll, results.Totals{Area: area, Features: featureCount, Spaces: spaces, Length: length}),
		results.CohortRows(rtAll, cohorts)...)
	widthRows, err := c.widthRows(ctx, rtAll, features)
	if err != nil {
		return err
	}
	rows = append(append(rows, widthRows...), parkingRows...)
	if err := c.store.SaveCityMetrics(ctx, c.runID, rows); err != nil {
		return fmt.Errorf("save result: %w", err)
	}
	c.recordRow(resource.ScopeAll.Name(), featureCount, area, spaces)
	if len(cohorts) > 0 && !c.opts.MaintainedOnly && c.opts.ResourceType.HasCohorts() {
		printCohortBreakdown(c.out, c.city.Slug(), "Cohort breakdown", cohorts, area, c.sys)
	}
	if !c.opts.MaintainedOnly {
		printResults(c.out, c.city.Slug(), fmt.Sprintf("%s Results (all)", rtAll.Bare()), featureCount, area, spaces, c.sys)
	}
	return nil
}

// widthRows returns the rows saying where the widths of rt's features come
// from (results.SummarizeRoadWidths) and how much road was left out as
// unpaved, for roads; no other resource is buffered by a width.
func (c *computer) widthRows(ctx context.Context, rt resource.Type, features []resource.Feature) ([]db.CityMetric, error) {
	if rt.Bare() != resource.TypeRoads {
		return nil, nil
	}
	widths, err := results.SummarizeRoadWidths(ctx, features, c.boundary)
	if err != nil {
		return nil, err
	}
	var unpaved []resource.Feature
	for _, f := range features {
		if resource.Unpaved(f.Tags) {
			unpaved = append(unpaved, f)
		}
	}
	length, err := results.LengthInside(ctx, unpaved, c.boundary)
	if err != nil {
		return nil, err
	}
	return append(results.RoadWidthRows(rt, widths), results.UnpavedLengthRow(rt, length)), nil
}

func (c *computer) saveHexStats(ctx context.Context, hexStats []geo.HexStat) error {
	c.notify.PhaseStart(phaseSave)
	defer c.notify.PhaseDone(phaseSave, nil)
	rt := c.opts.ResourceType.Type()
	if err := c.store.SaveHexMetrics(ctx, c.runID, hexRows(rt, hexStats)); err != nil {
		return fmt.Errorf("save hex stats: %w", err)
	}
	return nil
}

// hexRows returns rt's per-hex coverage as metric rows, plus, for parking,
// each hex's estimated spaces (metric.ParkingSpaces) under the same
// run, so the snapshot always pairs them. Hexes with no spaces get no spaces
// row.
func hexRows(rt resource.Type, stats []geo.HexStat) []db.HexMetric {
	cov := make([]results.HexCoverage, len(stats))
	for i, s := range stats {
		cov[i] = results.HexCoverage{HexID: s.HexID, Area: s.Area, Share: s.PctCovered / 100}
	}
	rows := results.HexCoverageRows(rt, cov)
	if rt.Bare() != resource.TypeParking {
		return rows
	}
	for _, s := range stats {
		if s.ParkingSpaces > 0 {
			rows = append(rows, db.HexMetric{HexID: s.HexID, Metric: metric.ParkingSpaces, Subject: resource.Subject(rt), Value: s.ParkingSpaces})
		}
	}
	return rows
}

// processCityResults persists the :city coverage, totals, cohort stats and
// prose summary of the pre-buffered city subset. A resource with cohorts
// (roads) takes its coverage from shares, the city's part of the road
// partition, so pavement a city street shares with a higher-class road of
// another owner is not the city's; every other resource takes the union of
// its city features. cityFeatures is every city-classified input feature,
// including any later dropped by the buffer step: the total and the cohorts
// both count them.
//
// A resource none of whose features are the city's stores no :city rows.
// Export reads that as a resource the city maintains none of, and a city
// with no :city rows for any resource as one with no city-maintained view,
// which it then shows on every owner's pavement.
func (c *computer) processCityResults(ctx context.Context, cityFeatures []resource.Feature, cityBuffered []resource.BufferedFeature, cityLots []resource.ParkingLot, shares []resource.RoadShare, clippedHexes []geo.Hex) error {
	featureCount := len(cityFeatures)
	if len(cityBuffered) == 0 {
		return nil
	}

	rtCity := c.opts.ResourceType.Type().With(resource.ScopeCity)
	cityPaved := resource.AtSurface(cityBuffered)
	var cityStats []geo.HexStat
	if c.opts.ResourceType.HasCohorts() {
		cityStats = resource.HexStatsFromShares(shares, clippedHexes, rtCity)
	} else {
		cityIdx := geo.NewGeomIndexFromGeoms(resource.Geoms(cityPaved))
		var err error
		if cityStats, err = geo.ComputeHexStats(ctx, clippedHexes, cityIdx, string(rtCity), nil); err != nil {
			return fmt.Errorf("measure %s: %w", rtCity, resource.NameFeature(err, cityPaved))
		}
	}
	cityStats, sums, err := c.mergeSpaces(ctx, cityStats, rtCity, cityBuffered, cityLots, clippedHexes)
	if err != nil {
		return err
	}
	// ComputeHexStats (ParallelMap-backed) yields partial results on cancel;
	// bail before persisting truncated city stats.
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("compute canceled: %w", err)
	}

	var cityArea float64
	for _, s := range cityStats {
		cityArea += s.Area
	}
	citySpaces := sumSpaces(cityStats)
	cityCohorts := c.buildCohorts(cityFeatures, shares, cityArea)
	// The Play board's per-hex decay rate rides on the same shares, so it
	// costs no second clip (decayRows).
	hexMetrics := append(hexRows(rtCity, cityStats), decayRows(rtCity, shares)...)
	if err := c.store.SaveHexMetrics(ctx, c.runID, hexMetrics); err != nil {
		return fmt.Errorf("save city hex stats: %w", err)
	}

	length, err := c.lineLength(ctx, rtCity, cityFeatures)
	if err != nil {
		return err
	}
	rows := append(results.TotalRows(rtCity, results.Totals{Area: cityArea, Features: featureCount, Spaces: citySpaces, Length: length}),
		results.CohortRows(rtCity, cityCohorts)...)
	widthRows, err := c.widthRows(ctx, rtCity, cityFeatures)
	if err != nil {
		return err
	}
	parkingRows := c.parkingRows(rtCity, cityBuffered, cityLots, sums)
	rows = append(append(rows, widthRows...), parkingRows...)
	if err := c.store.SaveCityMetrics(ctx, c.runID, rows); err != nil {
		return fmt.Errorf("save city result: %w", err)
	}
	c.recordRow(resource.ScopeCity.Name(), featureCount, cityArea, citySpaces)
	if len(cityCohorts) > 0 && c.opts.ResourceType.HasCohorts() {
		printCohortBreakdown(c.out, c.city.Slug(), "City cohort breakdown", cityCohorts, cityArea, c.sys)
	}

	printResults(c.out, c.city.Slug(), fmt.Sprintf("%s Results (city only)", c.opts.ResourceType.Type()), featureCount, cityArea, citySpaces, c.sys)
	return nil
}

// recordRow appends a computeRow to the multi-city accumulator if the
// caller set one up. No-op when --json is not active.
func (c *computer) recordRow(scope string, featureCount int, area float64, spaces int) {
	if c.opts.rows == nil {
		return
	}
	row := computeRow{
		City:          c.city.Slug(),
		ResourceType:  string(c.opts.ResourceType.Type()),
		Scope:         scope,
		FeatureCount:  featureCount,
		Area:          area,
		ParkingSpaces: spaces,
	}
	row.RunID = c.runID
	*c.opts.rows = append(*c.opts.rows, row)
}

// ResultHeader is the header of a compute's result block on stdout,
// "<slug>: <label>:". It names the city because the per-city "=== <city> ==="
// header of a multi-city run goes to stderr, so 'pvmt roads compute > out.txt'
// still says whose block each is.
func ResultHeader(slug, label string) string {
	return "\n" + slug + ": " + label + ":\n"
}

func printResults(out io.Writer, slug, label string, featureCount int, area float64, spaces int, sys units.System) {
	fmt.Fprint(out, ResultHeader(slug, label))
	// Features counts the fetched input (bounding box, before the buffer step
	// and the boundary clip); Area is clipped, so N features beside zero area
	// means they all lie outside the boundary or none of them is paved.
	fmt.Fprintf(out, "  Features:  %d (fetched)\n", featureCount)
	fmt.Fprintf(out, "  Area:      %s\n", units.FormatArea(area, sys))
	fmt.Fprintf(out, "  Area:      %s\n", units.FormatAreaLarge(area, sys))
	fmt.Fprintf(out, "  Area:      %s\n", units.FormatAreaVeryLarge(area, sys))
	if spaces > 0 {
		fmt.Fprintf(out, "  Spaces:    ~%d (estimated)\n", spaces)
	}
}

func printCohortBreakdown(out io.Writer, slug, title string, stats []results.Cohort, totalArea float64, sys units.System) {
	fmt.Fprint(out, ResultHeader(slug, title))
	for _, cs := range stats {
		pct := 0.0
		if totalArea > 0 {
			pct = cs.Area / totalArea * 100
		}
		fmt.Fprintf(out, "  %-12s %6.1f%% (%s, %d features)\n",
			cs.Class, pct, units.FormatArea(cs.Area, sys), cs.Features)
	}
}

// computeHexPipeline runs the hex-grid stages (generate, clip, stats) over
// paved, every owner's features, and returns the per-hex coverage plus the
// clipped hex slice, which the caller reuses for the city scope.
//
// A resource with cohorts (roads) is measured by one split of its area among
// classes and owners (partitionRoads), returned as shares: the per-hex
// coverage is the shares summed, so the hexes, the totals, the cohorts and
// the city scope cannot disagree. Every other resource's coverage is the
// union of its features in each hex, and it has no shares.
func (c *computer) computeHexPipeline(ctx context.Context, paved []resource.BufferedFeature) ([]geo.HexStat, []resource.RoadShare, []geo.Hex, error) {
	hexes, err := c.hexGrid(ctx)
	if err != nil {
		return nil, nil, nil, err
	}

	// --- Phase 3: Compute hex stats ---
	c.notify.PhaseStart(phaseStats)
	rt := c.opts.ResourceType.Type()

	var statsCounter atomic.Int64
	stopStatsProgress := startProgressTicker(ctx, c.notify, phaseStats, len(hexes), &statsCounter)
	var geoStats []geo.HexStat
	var shares []resource.RoadShare
	if c.opts.ResourceType.HasCohorts() {
		shares, err = partitionRoads(ctx, paved, hexes, &statsCounter)
		geoStats = resource.HexStatsFromShares(shares, hexes, rt)
	} else {
		idx := geo.NewGeomIndexFromGeoms(resource.Geoms(paved))
		geoStats, err = geo.ComputeHexStats(ctx, hexes, idx, string(rt), &statsCounter)
		err = resource.NameFeature(err, paved)
	}
	stopStatsProgress()
	if err != nil {
		c.notify.PhaseDone(phaseStats, err)
		return nil, nil, nil, fmt.Errorf("measure %s: %w", rt, err)
	}
	fmt.Fprintf(c.progress, "  %d hexes with coverage\n", len(geoStats))
	c.notify.PhaseDone(phaseStats, nil)

	return geoStats, shares, hexes, nil
}

// hexGrid returns the clipped hex grid for this run. When the caller injected a
// Prebuilt grid (all compute sharing one grid across the per-resource passes),
// it is reused as-is and the generate + clip phases are skipped — the grid is
// treated read-only, matching how clippedHexes is already shared across the
// all/city/cohort passes within one run. Otherwise the grid is generated and
// clipped to the boundary here (the standalone `<resource> compute` path).
func (c *computer) hexGrid(ctx context.Context) ([]geo.Hex, error) {
	if c.opts.Prebuilt != nil {
		// Fire the phase notifications so the TUI checklist still advances past
		// the (skipped) grid + clip steps.
		c.notify.PhaseStart(phaseHexGrid)
		c.notify.PhaseDone(phaseHexGrid, nil)
		c.notify.PhaseStart(phaseClip)
		c.notify.PhaseDone(phaseClip, nil)
		fmt.Fprintf(c.progress, "\nReusing shared clipped hex grid: %d hexes\n", len(c.opts.Prebuilt.Grid))
		return c.opts.Prebuilt.Grid, nil
	}

	// --- Phase 1: Generate hex grid ---
	c.notify.PhaseStart(phaseHexGrid)

	hexEdge := c.cfg.ResolvedHexEdge(c.city)

	fmt.Fprintf(c.progress, "\nComputing hex grid (edge=%.0fm)...\n", hexEdge)
	hexes := geo.CityLattice(c.proj, c.boundary.BBox, hexEdge)
	fmt.Fprintf(c.progress, "  Generated %d hexes\n", len(hexes))
	c.notify.PhaseDone(phaseHexGrid, nil)

	// --- Phase 2: Clip hexes to boundary ---
	c.notify.PhaseStart(phaseClip)

	var clipCounter atomic.Int64
	stopClipProgress := startProgressTicker(ctx, c.notify, phaseClip, len(hexes), &clipCounter)
	hexes, err := c.boundary.ClipHexes(ctx, hexes, &clipCounter)
	stopClipProgress()
	c.notify.PhaseDone(phaseClip, err)
	if err != nil {
		return nil, fmt.Errorf("clip the hex grid: %w", err)
	}
	fmt.Fprintf(c.progress, "  Clipped to boundary: %d hexes\n", len(hexes))
	return hexes, nil
}

// startProgressTicker launches a goroutine that sends PhaseProgress updates
// every 200ms based on counter / total. Returns a stop function that must be
// called when the phase is done. The goroutine also exits when ctx is canceled,
// so a parent context teardown won't leak the goroutine even if the caller's
// stop is skipped (panic, early return).
func startProgressTicker(ctx context.Context, notify tui.PhaseNotifier, phase, total int, counter *atomic.Int64) func() {
	if total == 0 {
		return func() {}
	}
	done := make(chan struct{})
	go func() {
		ticker := time.NewTicker(200 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				n := int(counter.Load())
				notify.PhaseProgress(phase, float64(n)/float64(total),
					fmt.Sprintf("%d / %d hexes", n, total))
			case <-done:
				return
			case <-ctx.Done():
				return
			}
		}
	}()
	stop := sync.OnceFunc(func() { close(done) })
	return func() {
		stop()
		notify.PhaseProgress(phase, 1.0, fmt.Sprintf("%d / %d hexes", total, total))
	}
}

// decayRows returns, for road resources, each hex's default-rate blend of its
// road class decay rates (resource.DefaultDecayBlends over shares) as
// metric.DefaultDecayRate rows under rt's subject. Export scales it by the
// decay_rate override into the Play board's k. Empty for resources without
// cohorts (shares is nil there).
func decayRows(rt resource.Type, shares []resource.RoadShare) []db.HexMetric {
	blends := resource.DefaultDecayBlends(shares)
	rows := make([]db.HexMetric, 0, len(blends))
	for _, b := range blends {
		rows = append(rows, db.HexMetric{HexID: b.HexID, Metric: metric.DefaultDecayRate, Subject: resource.Subject(rt), Value: b.K})
	}
	return rows
}

// buildCohorts builds one scope's cohort rows. features is every input
// feature of the scope, the ones its total counts, including any that failed
// to buffer, so the cohorts' feature counts sum to the total's. A resource
// without cohorts is a single cohort named after the resource, holding
// totalArea. A resource with them (roads) gets one cohort per class among
// features, sorted by class, whose area is that class's part of shares;
// shares must be the scope's own (every owner's, or the city's). A class with
// features and no share (its roads lie outside the boundary, or wholly under
// a higher class) still gets a row, with no area.
func (c *computer) buildCohorts(features []resource.Feature, shares []resource.RoadShare, totalArea float64) []results.Cohort {
	if !c.opts.ResourceType.HasCohorts() {
		return []results.Cohort{{
			Class:    string(c.opts.ResourceType.Type()),
			Area:     totalArea,
			Features: len(features),
		}}
	}
	counts := make(map[string]int)
	for _, f := range features {
		counts[forecast.NormalizeClass(f.Tags["highway"])]++
	}
	// Shares arrive in a fixed order, so each class's sum is the same from
	// run to run.
	areas := make(map[string]float64, len(counts))
	for _, sh := range shares {
		areas[sh.Class] += sh.Area
	}
	cohorts := make([]results.Cohort, 0, len(counts))
	for _, class := range slices.Sorted(maps.Keys(counts)) {
		cohorts = append(cohorts, results.Cohort{Class: class, Area: areas[class], Features: counts[class]})
	}
	return cohorts
}
