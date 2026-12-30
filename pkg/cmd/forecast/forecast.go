package forecast

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"

	"github.com/jcrussell/solvent-streets/internal/config"
	"github.com/jcrussell/solvent-streets/internal/db"
	"github.com/jcrussell/solvent-streets/internal/export"
	fcpkg "github.com/jcrussell/solvent-streets/internal/forecast"
	"github.com/jcrussell/solvent-streets/internal/hint"
	"github.com/jcrussell/solvent-streets/internal/resource"
	"github.com/jcrussell/solvent-streets/internal/units"
	"github.com/jcrussell/solvent-streets/pkg/cmdutil"
	"github.com/jcrussell/solvent-streets/pkg/iostreams"

	"github.com/spf13/cobra"
)

type Options struct {
	IO *iostreams.IOStreams
	cmdutil.CityScope
	UnitSystem func() units.System
	Scenarios  bool
	// Scope is "city" (the default: city-maintained pavement when the city
	// has any, as the dashboard's headline) or "all" (every jurisdiction).
	Scope    string
	Exporter cmdutil.Exporter
	// Snapshot names the snapshot to forecast from; "" forecasts from the
	// latest compute under the current settings.
	Snapshot string
	rows     *[]forecastRow // multi-city accumulator; nil for single-pass JSON
}

// forecastScopes are the --scope values.
var forecastScopes = []string{export.ForecastScopeCity, export.ForecastScopeAll}

// forecastRow is one simulated baseline year of one resource, the unit of
// the --json output. City is the city slug, so multi-city output stays
// distinguishable. Scope is the pavement the forecast covers: "city"
// (city-maintained) or "all" (every jurisdiction).
type forecastRow struct {
	City         string
	Scope        string
	ResourceType resource.Type
	Year         int
	PCI          float64
	Area         float64
	AnnualNeed   float64
	CostTier     string

	// Budget is the same year at the city's current_budget: roads only, and
	// nil when no budget is set or the scope is not the one it pays for.
	Budget *fcpkg.ScenarioYear
}

// budgetValue is get of r's current-budget year, nil without one.
func budgetValue(get func(*fcpkg.ScenarioYear) *float64) func(forecastRow) *float64 {
	return func(r forecastRow) *float64 {
		if r.Budget == nil {
			return nil
		}
		return get(r.Budget)
	}
}

var _ cmdutil.RowExporter = forecastRow{}

func (r forecastRow) ExportData(fields []string) map[string]any {
	return forecastFields.Export(r, fields)
}

var forecastFields = cmdutil.Fields[forecastRow]{
	cmdutil.Always("city", func(r forecastRow) any { return r.City }),
	cmdutil.Always("scope", func(r forecastRow) any { return r.Scope }),
	cmdutil.Always("resource_type", func(r forecastRow) any { return string(r.ResourceType) }),
	cmdutil.Always("year", func(r forecastRow) any { return r.Year }),
	cmdutil.Always("pci", func(r forecastRow) any { return r.PCI }),
	cmdutil.Always("area", func(r forecastRow) any { return r.Area }),
	cmdutil.Always("annual_need", func(r forecastRow) any { return r.AnnualNeed }),
	cmdutil.Always("cost_tier", func(r forecastRow) any { return r.CostTier }),
	cmdutil.OmitNil("budget_pci", budgetValue(func(y *fcpkg.ScenarioYear) *float64 { return &y.PCI })),
	cmdutil.OmitNil("budget_spend", budgetValue(func(y *fcpkg.ScenarioYear) *float64 { return &y.AnnualSpend })),
	cmdutil.OmitNil("budget_backlog", budgetValue(func(y *fcpkg.ScenarioYear) *float64 { return &y.DeferredBacklog })),
}

func NewCmdForecast(f *cmdutil.Factory, runF func(context.Context, *Options) error) *cobra.Command {
	opts := &Options{
		IO:         f.IOStreams,
		CityScope:  f.ReadCityScope(),
		UnitSystem: f.UnitSystem,
	}

	cmd := &cobra.Command{
		Use:   "forecast",
		Args:  cobra.NoArgs,
		Short: "Project pavement deterioration and maintenance costs",
		Long: `Project PCI decay and maintenance costs over the [forecast] horizon.

The forecast is simulated each time from the city's latest compute (its
compute results and cohort stats), or from the snapshot --snapshot names,
the one export and serve would publish, under the current [forecast]
settings.
By default it covers the pavement the city maintains, as the dashboard's
headline does, when the city has any city-maintained pavement computed, and
every jurisdiction's otherwise. --scope all forecasts every jurisdiction's
pavement, the dashboard's "All owners" view. Nothing is stored and no snapshot
is committed, and [forecast] settings are not part of the config hash, so a
forecast edit takes effect here without a recompute. A city with nothing
computed under its current settings exits 3.

The yearly table is the do-nothing run. Funding Levels compares it with other
budgets and, for roads, with the city's current_budget when one is set: the
run the dashboard's Financials headline describes. In --json the budget_
fields hold that run beside each do-nothing year. They are left out
for a resource other than roads, without a current_budget, and under --scope
all, since a city's budget pays for the pavement the city maintains.`,
		Example: `  # Run baseline + scenario comparisons for every configured city
  pvmt forecast

  # Skip scenario comparisons (baseline only)
  pvmt forecast --scenarios=false

  # Every jurisdiction's pavement, not only what the city maintains
  pvmt forecast --scope all

  # Forecast from a published snapshot rather than the latest compute
  pvmt forecast --snapshot 2026-11

  # Emit machine-readable JSON instead of the formatted table
  pvmt forecast --json city,year,pci,annual_need`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if opts.Scope != export.ForecastScopeCity && opts.Scope != export.ForecastScopeAll {
				return cmdutil.UnknownValueErrorf("scope", opts.Scope, forecastScopes)
			}
			if err := cmdutil.CheckSnapshotFlag(opts.Snapshot); err != nil {
				return err
			}
			if runF != nil {
				return runF(cmd.Context(), opts)
			}
			return runForecastAllCities(cmd.Context(), f, opts)
		},
	}

	cmd.Flags().BoolVar(&opts.Scenarios, "scenarios", true, "Run scenario comparisons")
	cmd.Flags().StringVar(&opts.Scope, "scope", export.ForecastScopeCity, "Pavement to forecast: city (city-maintained, when the city has any) or all (every jurisdiction)")
	cmdutil.MustRegisterFlagCompletion(cmd, "scope", cobra.FixedCompletions(forecastScopes, cobra.ShellCompDirectiveNoFileComp))
	cmdutil.AddSnapshotFlag(cmd, f, &opts.Snapshot, "Forecast from the snapshot with this name instead of each city's latest compute (pvmt snapshots list)")
	cmdutil.AddJSONFlags(cmd, &opts.Exporter, forecastFields.Names())

	return cmd
}

// baselineRows is rt's baseline (do-nothing) forecast as per-year rows, and
// its total deferred cost.
func baselineRows(city, scope string, rt resource.Source, baseline fcpkg.ScenarioResult) ([]forecastRow, float64) {
	var rows []forecastRow
	var totalDeferredCost float64
	for _, y := range baseline.Years {
		totalDeferredCost += y.AnnualNeed
		rows = append(rows, forecastRow{
			City:         city,
			Scope:        scope,
			ResourceType: rt.Type(),
			Year:         y.Year,
			PCI:          y.PCI,
			Area:         y.Area,
			AnnualNeed:   y.AnnualNeed,
			CostTier:     y.CostTier,
		})
	}
	return rows, totalDeferredCost
}

func renderBaselineTable(ios *iostreams.IOStreams, rt resource.Source, scope string, area, currentPCI float64,
	baseline fcpkg.ScenarioResult, totalDeferredCost float64, years int, sys units.System) error {
	fmt.Fprintf(ios.Out, "=== %s (%s) ===\n", rt.Type(), scopeLabel(scope))
	fmt.Fprintf(ios.Out, "  Current area: %s (%s)\n", units.FormatArea(area, sys), units.FormatAreaLarge(area, sys))
	fmt.Fprintf(ios.Out, "  Initial PCI: %.0f\n\n", currentPCI)

	tp := iostreams.NewTablePrinter(ios)
	tp.AddHeader("Year", "PCI", units.AreaLargeLabel(sys), "Annual Need", "Cost Tier")
	for _, y := range baseline.Years {
		if y.Year <= 5 || y.Year%5 == 0 || y.Year == years {
			tp.AddRow(
				strconv.Itoa(y.Year),
				fmt.Sprintf("%.1f", y.PCI),
				fmt.Sprintf("%.1f", units.AreaLargeValue(y.Area, sys)),
				units.FormatDollars(y.AnnualNeed),
				y.CostTier,
			)
		}
	}
	if err := tp.Render(); err != nil {
		return err
	}
	fmt.Fprintf(ios.Out, "\n  Total %d-year deferred maintenance: %s\n\n", years, units.FormatDollars(totalDeferredCost))

	if len(baseline.FinalCohorts) > 1 {
		fmt.Fprintf(ios.Out, "  Cohort Breakdown:\n")
		cp := iostreams.NewTablePrinter(ios)
		cp.AddHeader("Classification", "Area %", "Decay Rate", "End PCI")
		// Self-normalize over the cohort areas rather than dividing by the
		// year-0 network area: CohortSummary.Area is the final-year *grown*
		// area, so mixing bases would make the column sum to the growth factor
		// (120% at 20yr / growth_rate=0.01) instead of 100%, contradicting the
		// "Current area" line printed above. Mirrors renderCohortBreakdown in
		// internal/export/templates/app.js.
		var cohortArea float64
		for _, c := range baseline.FinalCohorts {
			cohortArea += c.Area
		}
		for _, c := range baseline.FinalCohorts {
			if c.Area <= 0 {
				continue // no pavement of this class, so no condition to show
			}
			areaPct := c.Area / cohortArea * 100
			cp.AddRow(
				c.Classification,
				fmt.Sprintf("%.1f%%", areaPct),
				fmt.Sprintf("%.3f", c.DecayRate),
				fmt.Sprintf("%.1f", c.EndPCI),
			)
		}
		if err := cp.Render(); err != nil {
			return err
		}
		fmt.Fprintln(ios.Out)
	}
	return nil
}

// scopeLabel names a forecast scope in the table headings.
func scopeLabel(scope string) string {
	if scope == export.ForecastScopeCity {
		return "city-maintained"
	}
	return "all jurisdictions"
}

// currentRun is the forecast at a city's current_budget with what it takes to
// hold the streets steady.
type currentRun struct {
	result    fcpkg.ScenarioResult
	breakEven float64
	// tippingPoint is 0 when the city does not reach it within the horizon.
	tippingPoint int
}

// runCurrentBudget is t's run at fc's current_budget, computed as the
// dashboard's headline is (export.buildResourceForecast). nil when there is no
// budget, it does not pay for what is being forecast, or there is no pavement
// to spend it on.
func runCurrentBudget(t resource.Type, scopeFlag string, fc *config.ForecastConfig, cohorts []fcpkg.Cohort) *currentRun {
	paved := slices.ContainsFunc(cohorts, func(c fcpkg.Cohort) bool { return c.Area > 0 })
	if t != resource.TypeRoads || scopeFlag != export.ForecastScopeCity || fc.CurrentBudget <= 0 || !paved {
		return nil
	}
	p := fc.Params(string(t))
	run := &currentRun{
		result:    fcpkg.CurrentBudgetRun(fc.CurrentBudget, cohorts, fc.HorizonYears, p),
		breakEven: fcpkg.BreakEvenBudget(cohorts, fc.HorizonYears, p, fcpkg.StrategyWorstFirst),
	}
	if yr, ok := fcpkg.TippingPointYear(run.result, p.CycleYears); ok {
		run.tippingPoint = yr
	}
	return run
}

// addTo sets each baseline row's Budget to run's same year. A nil run adds
// nothing.
func (run *currentRun) addTo(rows []forecastRow) {
	if run == nil {
		return
	}
	for i := range min(len(rows), len(run.result.Years)) {
		rows[i].Budget = &run.result.Years[i]
	}
}

// renderFundingLevels prints the funding levels, led by the current budget
// when there is one.
func renderFundingLevels(ios *iostreams.IOStreams, current *currentRun, levels []fcpkg.ScenarioResult, funding *config.Funding, years int) error {
	if current != nil {
		levels = append([]fcpkg.ScenarioResult{current.result}, levels...)
	}
	if err := renderScenarioComparisons(ios, levels, years); err != nil {
		return err
	}
	renderCurrentBudget(ios, current, funding, years)
	return nil
}

// renderCurrentBudget prints what the current budget funds.
func renderCurrentBudget(ios *iostreams.IOStreams, run *currentRun, funding *config.Funding, years int) {
	if run == nil || run.breakEven <= 0 {
		return
	}
	budget := run.result.Scenario.AnnualBudget
	what, atLeast := "Current budget", ""
	if funding != nil && funding.Reported {
		what = "Reported spending"
	}
	if funding.Grade() == config.BudgetGradeC {
		atLeast = "at least "
	}
	if budget > fcpkg.MaxScoredCoverage*run.breakEven {
		fmt.Fprintf(ios.Out, "  %s is %s%s a year, and holding these streets steady takes %s. Not scored: the budget is over %d times that, so the two likely cover different streets.\n\n",
			what, atLeast, units.FormatDollars(budget), units.FormatDollars(run.breakEven), fcpkg.MaxScoredCoverage)
		return
	}
	// Rounded down, like the dashboard, so a city short of need never reads 100%.
	fmt.Fprintf(ios.Out, "  %s funds %s%.0f%% of the %s a year it takes to hold these streets steady.\n",
		what, atLeast, math.Floor(100*budget/run.breakEven), units.FormatDollars(run.breakEven))
	if run.tippingPoint > 0 {
		fmt.Fprintf(ios.Out, "  A full round of repairs behind: year %d, when the repairs put off add up to a full treatment cycle.\n\n", run.tippingPoint)
		return
	}
	fmt.Fprintf(ios.Out, "  A full round of repairs behind: not within %d years.\n\n", years)
}

func renderScenarioComparisons(ios *iostreams.IOStreams, scenarios []fcpkg.ScenarioResult, years int) error {
	fmt.Fprintf(ios.Out, "  Funding Levels:\n")
	tp := iostreams.NewTablePrinter(ios)
	tp.AddHeader("Scenario", "End PCI", "Annual Budget", fmt.Sprintf("%dyr Backlog", years))
	for _, sr := range scenarios {
		last := sr.Years[len(sr.Years)-1]
		budgetStr := units.FormatDollars(sr.Scenario.AnnualBudget)
		if sr.Scenario.FullFunding {
			budgetStr = "unconstrained"
		}
		tp.AddRow(
			sr.Scenario.Label,
			fmt.Sprintf("%.1f", last.PCI),
			budgetStr,
			units.FormatDollars(last.DeferredBacklog),
		)
	}
	if err := tp.Render(); err != nil {
		return err
	}
	fmt.Fprintln(ios.Out)
	return nil
}

// runForecastAllCities fans the forecast out across every configured city
// (or the single --city target); ForEachCityRows writes all cities' JSON rows
// as one document.
func runForecastAllCities(ctx context.Context, f *cmdutil.Factory, opts *Options) error {
	if err := checkSnapshotExists(ctx, f, opts.Snapshot); err != nil {
		return err
	}
	return cmdutil.ForEachCityRows(ctx, f, opts.IO, opts.Exporter, func(ctx context.Context, cf *cmdutil.Factory, rows *[]forecastRow) error {
		cityOpts := *opts
		cityOpts.CityScope, cityOpts.rows = cf.ReadCityScope(), rows
		return runForecast(ctx, &cityOpts)
	})
}

// checkSnapshotExists refuses a --snapshot name no snapshot has, once,
// before any city runs; "" (no --snapshot) passes.
func checkSnapshotExists(ctx context.Context, f *cmdutil.Factory, name string) error {
	if name == "" || f.RootDB == nil {
		return nil
	}
	root, err := f.RootDB(ctx)
	if err != nil {
		return err
	}
	_, err = cmdutil.LookupSnapshot(ctx, root, name)
	return err
}

// runForecast simulates and prints one city's forecast. It only reads: the
// store view (CityDB) resolves the city's snapshot for its current settings,
// and nothing is written back.
func runForecast(ctx context.Context, opts *Options) error {
	ios := opts.IO

	cfg, city, store, err := opts.Load(ctx)
	if err != nil {
		return err
	}

	fc := cfg.ResolvedForecast(city)
	sys := opts.UnitSystem()

	if opts.Snapshot != "" {
		id, err := store.ResolveSnapshot(ctx, opts.Snapshot)
		if errors.Is(err, db.ErrSnapshotNotFound) {
			return hint.Withf(fmt.Errorf("snapshot %q does not cover %s", opts.Snapshot, city.Name),
				"check 'pvmt snapshots show %s' for the cities it covers, or pick one with --city", opts.Snapshot)
		}
		if err != nil {
			return fmt.Errorf("resolve snapshot %q for %s: %w", opts.Snapshot, city.Name, err)
		}
		return forecastStore(ctx, opts, store.WithSnapshot(id, opts.Snapshot), city, &fc, sys)
	}

	// Computed, but not under the current settings: the latest compute it
	// forecasts from is empty, and "no compute results" for every resource
	// would hide why. Say it once.
	snaps, err := store.ListSnapshots(ctx)
	if err != nil {
		return fmt.Errorf("list snapshots: %w", err)
	}
	latest, err := store.LatestCompute(ctx, cfg.CityHash(city))
	if err != nil {
		return fmt.Errorf("latest compute: %w", err)
	}
	if export.StaleSettings(cfg, city, snaps, latest) {
		cmdutil.Warnf(ios, "%s", cfg.StaleHint(city))
		return cmdutil.ErrNoResults
	}

	return forecastStore(ctx, opts, store, city, &fc, sys)
}

// forecastStore simulates city from the compute results store reads and
// prints or collects the rows.
func forecastStore(ctx context.Context, opts *Options, store db.Store, city *config.CityConfig, fc *config.ForecastConfig, sys units.System) error {
	ios := opts.IO
	if opts.Exporter == nil {
		fmt.Fprintf(ios.ErrOut, "Running %d-year forecast for %s...\n\n", fc.HorizonYears, city.Name)
	}
	rows, err := forecastAllResources(ctx, opts, store, city.Slug(), fc, sys)
	if err != nil {
		return err
	}
	if opts.Exporter == nil {
		return nil
	}
	// Multi-city: append to the shared accumulator, written once by the
	// caller. Single-pass (direct runForecast, no accumulator): write here.
	if opts.rows != nil {
		*opts.rows = append(*opts.rows, rows...)
		return nil
	}
	return cmdutil.WriteRows(ios, opts.Exporter, rows)
}

// forecastAllResources simulates every computed resource from store and
// renders the tables (unless --json). Cohorts and cost tiers come from the
// same builders export uses (export.BuildScopedCohorts), so the CLI's figures
// match the dashboard's for the same scope.
func forecastAllResources(ctx context.Context, opts *Options, store db.Store, citySlug string,
	fc *config.ForecastConfig, sys units.System) ([]forecastRow, error) {
	ios := opts.IO
	years := fc.HorizonYears
	var all []forecastRow
	forecasted := false

	// A real DB failure (locked DB, dropped table) propagates; only a
	// resource with no compute result is skipped below.
	scoped, scope, err := export.BuildScopedCohorts(ctx, store, fc, opts.Scope == export.ForecastScopeAll)
	if err != nil {
		return nil, fmt.Errorf("forecast: %w", err)
	}
	if opts.Scope == export.ForecastScopeCity && scope == export.ForecastScopeAll {
		fmt.Fprintf(ios.ErrOut, "No city-maintained pavement is computed for this city, so the forecast covers every jurisdiction.\n\n")
	}

	for _, rt := range resource.All {
		t := rt.Type()
		sc := scoped[t]
		if !sc.Computed {
			cmdutil.Warnf(ios, "no compute results for %s, skipping", t)
			continue
		}
		// The dashboard's reference set (export.buildResourceForecast): the
		// baseline, then the funding levels sized off its year-1 need, with the
		// per-band sub-cohorts collapsed to one row per classification.
		reference := fcpkg.CollapseAllBands(fcpkg.ReferenceScenarios(sc.Cohorts, years, fc.Params(string(t))))
		baseline := reference[0]
		rows, total := baselineRows(citySlug, scope, rt, baseline)
		current := runCurrentBudget(t, opts.Scope, fc, sc.Cohorts)
		current.addTo(rows)
		all = append(all, rows...)
		forecasted = true
		if opts.Exporter != nil {
			continue
		}
		if sc.Area <= 0 {
			fmt.Fprintf(ios.Out, "=== %s (%s) ===\n  None to forecast.\n\n", rt.Type(), scopeLabel(scope))
			continue
		}
		if err := renderBaselineTable(ios, rt, scope, sc.Area, fc.InitialPCI, baseline, total, years, sys); err != nil {
			return nil, err
		}
		if opts.Scenarios {
			if err := renderFundingLevels(ios, current, reference[1:], fc.Funding, years); err != nil {
				return nil, err
			}
		}
	}

	// Every resource was skipped (none computed) — signal exit 3 rather than
	// succeeding with an empty forecast.
	if !forecasted {
		return nil, cmdutil.ErrNoResults
	}
	return all, nil
}
