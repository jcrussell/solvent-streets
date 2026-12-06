// Package census implements `pvmt census`: 2020 Census block ingest (from
// TIGERweb), the population compute that apportions block counts onto the
// hex grid as per-hex metrics, and status — built on the same resource
// command group as roads/parking/sidewalks/services.
package census

import (
	"context"
	"fmt"
	"io"

	"github.com/jcrussell/solvent-streets/internal/config"
	"github.com/jcrussell/solvent-streets/internal/db"
	"github.com/jcrussell/solvent-streets/internal/geo"
	"github.com/jcrussell/solvent-streets/internal/metric"
	"github.com/jcrussell/solvent-streets/internal/population"
	"github.com/jcrussell/solvent-streets/internal/resource"
	"github.com/jcrussell/solvent-streets/pkg/cmd/compute"
	"github.com/jcrussell/solvent-streets/pkg/cmd/ingest"
	"github.com/jcrussell/solvent-streets/pkg/cmd/resourcecmd"
	"github.com/jcrussell/solvent-streets/pkg/cmdutil"
	"github.com/jcrussell/solvent-streets/pkg/iostreams"

	"github.com/spf13/cobra"
)

// blocks is the Source every census subcommand acts on.
var blocks = &resource.CensusBlocks{}

// NewCmdCensus builds the `census` group.
func NewCmdCensus(f *cmdutil.Factory) *cobra.Command {
	return resourcecmd.New(f, blocks, resourcecmd.Spec{
		Use:   "census",
		Noun:  "Census blocks",
		Short: "Manage 2020 Census blocks and per-hex population",
		Long: `Ingest 2020 Census blocks with their population and housing-unit counts
(from the Census Bureau's TIGERweb service), apportion those counts onto the
hex grid by area, and view status. The results land as per-hex metrics —
population, housing_units, population_density — that the dashboard offers
under "Color by", together with per-resident ratios (maintained area
and year-1 need per resident) it derives from them.

US cities only: TIGERweb has no blocks elsewhere. Set census = false on a
city to keep it out of every census step, here and in 'pvmt all'.`,
		Example: `  # Pull Census blocks for every configured city
  pvmt census ingest

  # Apportion them onto the hex grid (after the ingest)
  pvmt census compute

  # Show block counts and last ingest
  pvmt census status`,
		Compute: func(f *cmdutil.Factory, _ resource.Source) *cobra.Command {
			return NewCmdCompute(f, nil)
		},
	})
}

// RunIngestForCity ingests the city's Census blocks against the city-scoped
// factory cf. `pvmt all ingest` calls it in-process after the pavement
// resources; a city with census = false is skipped as an empty result.
func RunIngestForCity(ctx context.Context, cf *cmdutil.Factory) error {
	if skip, err := optedOut(cf); skip || err != nil {
		return err
	}
	return ingest.RunResourceForCity(ctx, cf, blocks)
}

// RunComputeForCity apportions the city's blocks onto geometry, the city's
// boundary and hex grid (nil builds them).
// `pvmt all compute` calls it in-process after the pavement passes, with the
// city's draft (nil commits this run's own update).
func RunComputeForCity(ctx context.Context, cf *cmdutil.Factory, geometry *geo.CityGeometry, draft *db.Draft) error {
	// Fail fast on a canceled run, as the pavement and services computes do,
	// rather than open the store and start a pass that cannot finish.
	if err := ctx.Err(); err != nil {
		return err
	}
	return runCompute(ctx, &Options{
		IO: cf.IOStreams, CityDB: cf.CityDB, Config: cf.Config, CurrentCity: cf.CurrentCity, Prebuilt: geometry, Draft: draft,
	})
}

// Producer is the snapshot part the population metrics fill.
const Producer = db.ProducerCensus

// optedOut reports a city with census = false as ErrNoResults (a quiet skip
// in `pvmt all`).
func optedOut(cf *cmdutil.Factory) (bool, error) {
	city, err := cf.CurrentCity()
	if err != nil {
		return true, err
	}
	if !city.CensusEnabled() {
		noteDisabled(cf.IOStreams.ErrOut, city)
		return true, cmdutil.ErrNoResults
	}
	return false, nil
}

// noteDisabled says why a city with census = false is skipped.
func noteDisabled(errOut io.Writer, city *config.CityConfig) {
	fmt.Fprintf(errOut, "Census disabled for %s (census = false); skipping.\n", city.Name)
}

// Options for the population compute.
type Options struct {
	IO          *iostreams.IOStreams
	CityDB      func() (db.Store, error)
	Config      func() (*config.Config, error)
	CurrentCity func() (*config.CityConfig, error)
	Exporter    cmdutil.Exporter
	// Prebuilt is the prepared boundary and clipped hex grid when `all
	// compute` already built them for the city; nil builds them here.
	Prebuilt *geo.CityGeometry
	// Draft is the latest-compute update `all compute` is assembling; nil commits this
	// run's own (see compute.WithDraft).
	Draft *db.Draft
	rows  *[]computeRow
}

type computeRow struct {
	City       string  `json:"city"`
	BlockCount int     `json:"block_count"`
	HexCount   int     `json:"hex_count"`
	Population float64 `json:"population"`
	RunID      int64   `json:"run_id,omitempty"`
}

var _ cmdutil.RowExporter = computeRow{}

func (r computeRow) ExportData(fields []string) map[string]any {
	out := make(map[string]any, len(fields))
	for _, f := range fields {
		switch f {
		case "city":
			out[f] = r.City
		case "block_count":
			out[f] = r.BlockCount
		case "hex_count":
			out[f] = r.HexCount
		case "population":
			out[f] = r.Population
		case "run_id":
			if r.RunID != 0 {
				out[f] = r.RunID
			}
		}
	}
	return out
}

var computeFields = []string{"city", "block_count", "hex_count", "population", "run_id"}

// NewCmdCompute builds `census compute`.
func NewCmdCompute(f *cmdutil.Factory, runF func(context.Context, *Options) error) *cobra.Command {
	opts := &Options{IO: f.IOStreams, CityDB: f.CityDB, Config: f.Config, CurrentCity: f.CurrentCity}
	cmd := &cobra.Command{
		Use:   "compute",
		Args:  cobra.NoArgs,
		Short: "Apportion Census block counts onto the hex grid",
		Long: `Spread each stored Census block's population and housing units onto the
hexes it overlaps, in proportion to the overlapping area, and store per hex:
population, housing_units and population_density (residents per m² of the hex's
own boundary-clipped area). The result updates the census part of the
city's latest compute, so a later roads compute leaves it in place; run
'pvmt snapshots create <name>' to publish it. A city
with census = false, or with no stored blocks, has its census part removed
rather than keeping an old result.`,
		Example: `  # Every configured city
  pvmt census compute

  # One city, as JSON
  pvmt --city oakland-ca census compute --json city,hex_count,population`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if runF != nil {
				return runF(cmd.Context(), opts)
			}
			return runComputeAllCities(cmd.Context(), f, opts)
		},
	}
	cmdutil.AddJSONFlags(cmd, &opts.Exporter, computeFields)
	return cmd
}

func runComputeAllCities(ctx context.Context, f *cmdutil.Factory, opts *Options) error {
	return cmdutil.ForEachCityRows(ctx, f, opts.IO, opts.Exporter, func(ctx context.Context, cf *cmdutil.Factory, rows *[]computeRow) error {
		cityOpts := *opts
		cityOpts.CurrentCity, cityOpts.CityDB, cityOpts.rows = cf.CurrentCity, cf.CityDB, rows
		return runCompute(ctx, &cityOpts)
	})
}

func runCompute(ctx context.Context, opts *Options) error {
	out, errOut := opts.IO.Out, opts.IO.ErrOut
	if opts.Exporter != nil {
		out = io.Discard
	}
	cfg, err := opts.Config()
	if err != nil {
		return err
	}
	city, err := opts.CurrentCity()
	if err != nil {
		return err
	}
	store, err := opts.CityDB()
	if err != nil {
		return fmt.Errorf("database: %w", err)
	}

	return compute.WithDraft(ctx, opts.Draft, store, cfg, city, func(draft *db.Draft) error {
		// Opted out, or no blocks: an empty result (ErrNoResults, a quiet skip
		// in `pvmt all`) that drops the census part, so a city that had
		// population before stops publishing it.
		if !city.CensusEnabled() {
			noteDisabled(errOut, city)
			draft.Drop(Producer)
			return cmdutil.ErrNoResults
		}
		// Digests first: an ingest landing after this makes the run stale,
		// never falsely current.
		inputs, err := db.ReadProducerInputs(ctx, store, Producer)
		if err != nil {
			return err
		}
		rows, err := store.ListFeatures(ctx, resource.TypeCensusBlocks)
		if err != nil {
			return fmt.Errorf("list census blocks: %w", err)
		}
		if len(rows) == 0 {
			draft.Drop(Producer)
			return cmdutil.SkipNeedsFirst(errOut, fmt.Errorf("no Census blocks stored for %s", city.Name),
				"pvmt --city "+city.Slug()+" census ingest")
		}
		target, err := compute.LoadMetricTarget(ctx, store, cfg, city, opts.Prebuilt, errOut)
		if err != nil {
			return err
		}
		return apportion(ctx, out, errOut, opts, city, store, rows, target, draft, inputs)
	})
}

// apportion spreads the blocks' counts onto the grid and saves the three
// population metrics as the draft's census run.
func apportion(ctx context.Context, out, errOut io.Writer, opts *Options, city *config.CityConfig, store db.Store,
	rows []db.Feature, target *compute.MetricTarget, draft *db.Draft, inputs map[string]string) error {
	feats := db.ResourceFeatures(rows)
	// Progress, like the pavement and services computes', is not shown under
	// --json; out is discarded then.
	if out != io.Discard {
		fmt.Fprintf(errOut, "Apportioning %d Census blocks onto %d hexes for %s...\n", len(feats), len(target.Grid), city.Name)
	}
	projected := blocks.BufferFeaturesPaired(ctx, feats, target.Proj)
	m := population.Apportion(ctx, target.Grid, projected, nil)
	// Partial results come back without an error on cancellation; never save
	// a truncated set.
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("compute canceled: %w", err)
	}
	// All three keys in one transaction under one run. The run is committed
	// even when it apportioned nothing, so an empty rerun hides the metrics
	// instead of leaving the previous run's on the map.
	runID, err := draft.NewRun(ctx, Producer, inputs)
	if err != nil {
		return err
	}
	var metrics []db.HexMetric
	for _, set := range []struct {
		key  string
		rows []db.HexMetric
	}{
		{metric.Population, m.Population},
		{metric.HousingUnits, m.HousingUnits},
		{metric.PopulationDensity, m.Density},
	} {
		for _, r := range set.rows {
			r.Metric = set.key
			metrics = append(metrics, r)
		}
	}
	if err := store.SaveHexMetrics(ctx, runID, metrics); err != nil {
		return fmt.Errorf("save population metrics: %w", err)
	}

	draft.Put(Producer, runID)

	row := computeRow{City: city.Slug(), BlockCount: len(projected), HexCount: len(m.Population), Population: m.Total, RunID: runID}
	if opts.rows != nil {
		*opts.rows = append(*opts.rows, row)
	}
	fmt.Fprint(out, compute.ResultHeader(city.Slug(), "Population Results"))
	fmt.Fprintf(out, "  Blocks:            %d\n", row.BlockCount)
	fmt.Fprintf(out, "  Hexes populated:   %d\n", row.HexCount)
	fmt.Fprintf(out, "  Residents in grid: %.0f\n", row.Population)
	return nil
}
