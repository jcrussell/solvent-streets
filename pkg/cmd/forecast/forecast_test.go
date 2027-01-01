package forecast

import (
	"context"
	"errors"
	"math"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/jcrussell/solvent-streets/internal/config"
	"github.com/jcrussell/solvent-streets/internal/db"
	"github.com/jcrussell/solvent-streets/internal/db/dbtest"
	fcpkg "github.com/jcrussell/solvent-streets/internal/forecast"
	"github.com/jcrussell/solvent-streets/internal/resource"
	"github.com/jcrussell/solvent-streets/internal/units"
	"github.com/jcrussell/solvent-streets/pkg/cmd/cmdtest"
	"github.com/jcrussell/solvent-streets/pkg/cmdutil"
	"github.com/jcrussell/solvent-streets/pkg/iostreams"

	"github.com/spf13/cobra"
)

// TestForecastAllResources_PropagatesNonNoRowsError: a genuine
// query failure (locked DB, dropped table) must propagate, not fold into the
// "no compute results, skipping" path, which exits 0.
func TestForecastAllResources_PropagatesNonNoRowsError(t *testing.T) {
	ios, _, _, _ := iostreams.Test()
	opts := &Options{IO: ios}
	fc := &config.ForecastConfig{InitialPCI: 85, HorizonYears: 5}

	boom := errors.New("database is locked")
	store := &dbtest.MockStore{
		ListCityMetricsFunc: func(context.Context, []string) ([]db.CityMetric, error) {
			return nil, boom
		},
	}

	_, err := forecastAllResources(context.Background(), opts, store, "c", fc, units.Metric)
	if err == nil {
		t.Fatal("expected error to propagate, got nil")
	}
	if !errors.Is(err, boom) {
		t.Fatalf("expected wrapped %v, got: %v", boom, err)
	}
	if errors.Is(err, cmdutil.ErrNoResults) {
		t.Fatalf("real query failure must not be ErrNoResults, got: %v", err)
	}
}

// TestForecastAllResources_AllSkippedReturnsNoResults: when every
// resource is un-computed (no city totals) the command returns ErrNoResults
// (exit 3), not (nil, nil) → exit 0.
func TestForecastAllResources_AllSkippedReturnsNoResults(t *testing.T) {
	ios, _, _, _ := iostreams.Test()
	opts := &Options{IO: ios}
	fc := &config.ForecastConfig{InitialPCI: 85, HorizonYears: 5}

	store := &dbtest.MockStore{}

	results, err := forecastAllResources(context.Background(), opts, store, "c", fc, units.Metric)
	if !errors.Is(err, cmdutil.ErrNoResults) {
		t.Fatalf("expected ErrNoResults, got: %v", err)
	}
	if results != nil {
		t.Fatalf("expected nil results, got: %v", results)
	}
}

// TestNewCmdForecast_Defaults pins what a bare `pvmt forecast` hands runF:
// the factory's streams, with the scenarios on.
func TestNewCmdForecast_Defaults(t *testing.T) {
	ios, _, _, _ := iostreams.Test()
	f := &cmdutil.Factory{IOStreams: ios}
	got, err := cmdtest.Capture(func(runF func(context.Context, *Options) error) *cobra.Command {
		return NewCmdForecast(f, runF)
	})
	if err != nil || got == nil {
		t.Fatalf("runF reached = %v, err = %v", got != nil, err)
	}
	if got.IO != ios || !got.Scenarios {
		t.Errorf("options = %+v, want the factory's streams with Scenarios on", *got)
	}
}

// TestRenderBaselineTable_AreaPctSumsTo100UnderGrowth pins the cohort "Area %"
// column against a base-mixing regression: CohortSummary.Area is the final-year
// *grown* area, so normalizing it by the year-0 network area made the column sum
// to the growth factor (120% at 20yr / 1%) rather than 100%, contradicting the
// "Current area" line printed directly above it. The denominator must be derived
// from the cohort areas themselves.
func TestRenderBaselineTable_AreaPctSumsTo100UnderGrowth(t *testing.T) {
	const growthRate = 0.01
	const years = 20

	params := fcpkg.NewParams(growthRate, nil, 12, 1)
	cohorts := []fcpkg.Cohort{
		{Classification: "primary", Area: 250_000, DecayRate: 0.05, InitialPCI: 85},
		{Classification: "secondary", Area: 500_000, DecayRate: 0.04, InitialPCI: 75},
		{Classification: "residential", Area: 750_000, DecayRate: 0.03, InitialPCI: 65},
	}
	// year0Area is what the caller passes as `area` (result.Area): the
	// un-grown network area. The grown cohort areas exceed it by 1+r*N = 1.20.
	var year0Area float64
	for _, c := range cohorts {
		year0Area += c.Area
	}

	baseline := fcpkg.Simulate(
		fcpkg.Scenario{Name: "dn", Label: "DN", Strategy: fcpkg.StrategyDoNothing},
		cohorts, years, params,
	)

	var grownArea float64
	for _, c := range baseline.FinalCohorts {
		grownArea += c.Area
	}
	if wantGrown := year0Area * (1 + growthRate*years); math.Abs(grownArea-wantGrown) > 1e-6 {
		t.Fatalf("precondition: grown cohort area = %.4f, want %.4f", grownArea, wantGrown)
	}
	if grownArea <= year0Area {
		t.Fatal("precondition: growth must make the two bases differ, else the test is vacuous")
	}

	ios, _, out, _ := iostreams.Test()
	err := renderBaselineTable(ios, resource.ByType(resource.TypeRoads), "all", year0Area, 75,
		baseline, 0, years, units.Metric)
	if err != nil {
		t.Fatalf("renderBaselineTable: %v", err)
	}

	pcts := regexp.MustCompile(`(\d+\.\d)%`).FindAllStringSubmatch(out.String(), -1)
	if len(pcts) != len(cohorts) {
		t.Fatalf("expected %d percentage cells, got %d\noutput:\n%s", len(cohorts), len(pcts), out.String())
	}
	var sum float64
	for _, m := range pcts {
		v, perr := strconv.ParseFloat(m[1], 64)
		if perr != nil {
			t.Fatalf("parse %q: %v", m[1], perr)
		}
		sum += v
	}
	// Tolerance covers only the %.1f rounding of each of the 3 cells.
	if math.Abs(sum-100) > 0.15 {
		t.Errorf("Area %% column sums to %.1f%%, want 100%%; the denominator is "+
			"mixing the year-0 network area with grown cohort areas\noutput:\n%s", sum, out.String())
	}
}

// TestRunForecast_StaleSnapshotsSayWhy: a city computed only under other
// settings says why once, with export's wording, rather than "no compute
// results for roads, skipping" per resource, and exits 3 (ErrNoResults).
func TestRunForecast_StaleSnapshotsSayWhy(t *testing.T) {
	ios, _, _, stderr := iostreams.Test()
	cfg := &config.Config{}
	city := &config.CityConfig{Name: "Test City"}
	store := &dbtest.MockStore{
		ListSnapshotsFunc: func(context.Context) ([]db.SnapshotCity, error) {
			return []db.SnapshotCity{{ID: 1, ConfigHash: "0ld0ld0ld0ld0ld0"}}, nil
		},
	}
	opts := &Options{
		IO:          ios,
		Config:      cmdtest.Const(cfg),
		CurrentCity: cmdtest.Const(city),
		CityDB:      cmdtest.ConstCtx[db.Store](store),
		UnitSystem:  cmdtest.Units(units.Metric),
	}
	err := runForecast(context.Background(), opts)
	if !errors.Is(err, cmdutil.ErrNoResults) {
		t.Fatalf("err = %v, want ErrNoResults (exit 3)", err)
	}
	out := stderr.String()
	if want := cfg.StaleHint(city); !strings.Contains(out, want) {
		t.Errorf("stderr lacks the shared stale-snapshot hint:\n%s", out)
	}
	// That one warning replaces the per-resource ones ("warning: " is the
	// prefix cmdutil.Warnf gives each).
	if n := strings.Count(out, "warning: "); n != 1 {
		t.Errorf("stderr has %d warnings, want the stale one alone:\n%s", n, out)
	}
}

// TestRunForecast_LatestComputeIsNotStale: forecast reads the latest compute,
// so a city recomputed under the current settings but never snapshotted under
// them is current; the stale hint is for a city with nothing computed under
// them.
func TestRunForecast_LatestComputeIsNotStale(t *testing.T) {
	ios, _, _, stderr := iostreams.Test()
	cfg := &config.Config{}
	city := &config.CityConfig{Name: "Test City"}
	store := &dbtest.MockStore{
		ListSnapshotsFunc: func(context.Context) ([]db.SnapshotCity, error) {
			return []db.SnapshotCity{{ID: 1, ConfigHash: "0ld0ld0ld0ld0ld0"}}, nil
		},
		LatestComputeFunc: func(context.Context, string) ([]db.LatestPart, error) {
			return []db.LatestPart{{Part: "roads", RunID: 2}}, nil
		},
	}
	opts := &Options{
		IO:          ios,
		Config:      cmdtest.Const(cfg),
		CurrentCity: cmdtest.Const(city),
		CityDB:      cmdtest.ConstCtx[db.Store](store),
		UnitSystem:  cmdtest.Units(units.Metric),
	}
	_ = runForecast(context.Background(), opts)
	if out := stderr.String(); strings.Contains(out, cfg.StaleHint(city)) {
		t.Errorf("stale hint printed for a city with a latest compute under the current settings:\n%s", out)
	}
}

// TestRunForecast_Snapshot: --snapshot forecasts from the named snapshot's
// view of the city, skipping the latest-compute staleness check, and a
// snapshot that does not cover the city says so.
func TestRunForecast_Snapshot(t *testing.T) {
	cfg := &config.Config{}
	city := &config.CityConfig{Name: "Test City"}
	var pinned int64
	var pinnedName string
	view := &dbtest.MockStore{}
	store := &dbtest.MockStore{
		ResolveSnapshotFunc: func(_ context.Context, name string) (int64, error) {
			if name == "2026-11" {
				return 7, nil
			}
			return 0, db.ErrSnapshotNotFound
		},
		WithSnapshotFunc: func(id int64, name string) db.Store { pinned, pinnedName = id, name; return view },
		LatestComputeFunc: func(context.Context, string) ([]db.LatestPart, error) {
			t.Error("--snapshot read the latest compute")
			return nil, nil
		},
	}
	run := func(name string) error {
		ios, _, _, _ := iostreams.Test()
		return runForecast(context.Background(), &Options{
			IO:          ios,
			Config:      cmdtest.Const(cfg),
			CurrentCity: cmdtest.Const(city),
			CityDB:      cmdtest.ConstCtx[db.Store](store),
			UnitSystem:  cmdtest.Units(units.Metric),
			Snapshot:    name,
		})
	}
	if err := run("2026-11"); !errors.Is(err, cmdutil.ErrNoResults) || pinned != 7 || pinnedName != "2026-11" {
		t.Errorf("err = %v, pinned %d %q; want the empty snapshot view (ErrNoResults) of snapshot 7, 2026-11", err, pinned, pinnedName)
	}
	pinned = 0
	err := run("2025-01")
	if err == nil || errors.Is(err, cmdutil.ErrNoResults) || pinned != 0 {
		t.Fatalf("err = %v, pinned %d; want a refusal before any snapshot view is opened", err, pinned)
	}
	// The refusal names the snapshot and the city it does not cover.
	if msg := err.Error(); !strings.Contains(msg, `"2025-01"`) || !strings.Contains(msg, city.Name) {
		t.Errorf("err = %v, want it to name the snapshot and the city", err)
	}
}

// TestForecast_UnknownSnapshotRefusedOnce: a --snapshot no snapshot has is
// refused before any city runs, not once per city.
func TestForecast_UnknownSnapshotRefusedOnce(t *testing.T) {
	root := dbtest.OpenRoot(t)
	ios, _, _, _ := iostreams.Test()
	cfg := &config.Config{Cities: []config.CityConfig{{Name: "Alpha, CA"}, {Name: "Beta, CA"}}}
	f := &cmdutil.Factory{
		IOStreams:   ios,
		RootDB:      cmdtest.ConstCtx(root),
		Config:      cmdtest.Const(cfg),
		CurrentCity: cmdtest.Const(&cfg.Cities[0]),
		CityFlagSet: func() bool { return false },
		CityDB:      func(context.Context) (db.Store, error) { t.Fatal("a city ran"); return nil, errors.New("unreachable") },
		UnitSystem:  cmdtest.Units(units.Metric),
	}
	cmd := NewCmdForecast(f, nil)
	if err := cmdtest.Run(cmd, "--snapshot", "2025-01"); err == nil || err.Error() != `no snapshot named "2025-01"` {
		t.Errorf("err = %v, want one no-snapshot error", err)
	}
}

// A budget over forecast.MaxScoredCoverage times the hold-steady cost gets its
// dollars and no share, as the dashboard's headline does.
func TestRenderCurrentBudget_MismatchedBudgetIsNotScored(t *testing.T) {
	for _, tc := range []struct {
		budget float64
		scored bool
	}{{25_000, true}, {75_000, true}, {555_722, false}} {
		ios, _, out, _ := iostreams.Test()
		renderCurrentBudget(ios, &fcpkg.Solvency{
			CurrentRun:      &fcpkg.ScenarioResult{Scenario: fcpkg.Scenario{AnnualBudget: tc.budget}},
			BreakEvenBudget: 25_000,
		}, nil, 30)
		if got := strings.Contains(out.String(), "%"); got != tc.scored {
			t.Errorf("budget %.0f: shows a share = %v, want %v:\n%s", tc.budget, got, tc.scored, out.String())
		}
		if got := strings.Contains(out.String(), "Not scored"); got == tc.scored {
			t.Errorf("budget %.0f: says it is not scored = %v:\n%s", tc.budget, got, out.String())
		}
	}
}

// A class with no pavement has no condition to print, and a $0 budget is not
// an unlimited one.
func TestRender_NothingToForecast(t *testing.T) {
	params := fcpkg.NewParams(0, nil, 0, 1)
	cohorts := []fcpkg.Cohort{
		{Classification: "primary", Area: 0, DecayRate: 0.05, InitialPCI: 70},
		{Classification: "secondary", Area: 1000, DecayRate: 0.04, InitialPCI: 70},
		{Classification: "residential", Area: 1000, DecayRate: 0.03, InitialPCI: 70},
	}
	reference := fcpkg.ReferenceScenarios(cohorts, 5, params)
	ios, _, out, _ := iostreams.Test()
	if err := renderBaselineTable(ios, resource.ByType(resource.TypeRoads), "city", 2000, 70, reference[0], 0, 5, units.Metric); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "primary") {
		t.Errorf("a class with no area is listed:\n%s", out.String())
	}

	ios, _, out, _ = iostreams.Test()
	empty := fcpkg.ReferenceScenarios(nil, 5, params)
	if err := renderScenarioComparisons(ios, empty[1:], 5); err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(out.String(), "unconstrained"); n != 1 {
		t.Errorf("%d funding levels read unconstrained, want Full Funding alone:\n%s", n, out.String())
	}
}
