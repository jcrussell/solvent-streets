package export

import (
	"context"
	"errors"
	"math"
	"testing"
	"time"

	"github.com/jcrussell/solvent-streets/internal/config"
	"github.com/jcrussell/solvent-streets/internal/db"
	"github.com/jcrussell/solvent-streets/internal/db/dbtest"
	"github.com/jcrussell/solvent-streets/internal/forecast"
	"github.com/jcrussell/solvent-streets/internal/resource"
	"github.com/jcrussell/solvent-streets/internal/results"
)

// TestCityFiles_ForecastFilesPropagateDBError: a buildResourceForecast that
// swallowed the underlying error would break errors.Is and let the export
// write forecast.json, hex-cost-summary.json and scenarios.json as if the
// city had no forecasts. Mirrors internal/server/handlers_test.go
// TestBuildForecasts_DBErrorEvicts for the server's path.
func TestCityFiles_ForecastFilesPropagateDBError(t *testing.T) {
	sentinel := errors.New("db unavailable")
	store := &dbtest.MockStore{
		ListCityMetricsFunc: func(context.Context, []string) ([]db.CityMetric, error) {
			return nil, sentinel
		},
	}
	entry := CityEntry{
		Config: &config.Config{Cities: []config.CityConfig{{Name: "Test City"}}},
		City:   config.CityConfig{Name: "Test City"},
		Store:  store,
		Slug:   "test-city",
	}
	src := NewCitySource(t.Context(), entry, 0, nil)
	for _, f := range CityFiles {
		switch f.Name {
		case ForecastFileName, HexCostSummaryFileName, ScenariosFileName:
		default:
			continue
		}
		if _, _, err := f.Build(t.Context(), src); !errors.Is(err, sentinel) {
			t.Errorf("%s: errors.Is(err, sentinel) = false; err = %v", f.Name, err)
		}
	}
}

// TestBuildResourceForecast_CityBaselineGatedOnCityScope pins the contract
// that CityBaseline is only populated when city-scope cohorts exist, and that
// Baseline is the all-jurisdiction run either way. Without a city scope the
// reference run already is the all-jurisdiction one, so a second Simulate
// would be wasted work: (a) CityBaseline is nil when city stats are empty,
// (b) with city stats, Baseline covers the larger all-jurisdiction system.
func TestBuildResourceForecast_CityBaselineGatedOnCityScope(t *testing.T) {
	now := time.Now()
	fc := &config.ForecastConfig{InitialPCI: 85, GrowthRate: 0.01, HorizonYears: 5}

	pavement := &resource.Pavement{}
	tAll := pavement.Type()
	tCity := tAll.With(resource.ScopeCity)

	t.Run("no_city_scope_skips_city_baseline", func(t *testing.T) {
		latest := map[resource.Type]results.Totals{
			tAll: {Area: 1000, ComputedAt: now},
		}
		// Empty maps for both all and city scopes — no cohort stats stored.
		cohorts := map[resource.Type][]results.Cohort{}

		fe, err := buildResourceForecast(pavement, fc, latest, newCityCohorts(latest, cohorts, fc))
		if err != nil {
			t.Fatalf("buildResourceForecast: %v", err)
		}
		if fe.CityBaseline != nil {
			t.Errorf("CityBaseline = %+v; want nil when city stats are empty", fe.CityBaseline)
		}
		if len(fe.Baseline.Years) != fc.HorizonYears {
			t.Errorf("Baseline.Years length = %d; want %d", len(fe.Baseline.Years), fc.HorizonYears)
		}
	})

	t.Run("city_scope_populates_city_baseline", func(t *testing.T) {
		latest := map[resource.Type]results.Totals{
			tAll: {Area: 2000, ComputedAt: now},
		}
		cohorts := map[resource.Type][]results.Cohort{
			tCity: {{Class: "residential", Area: 500}},
		}

		fe, err := buildResourceForecast(pavement, fc, latest, newCityCohorts(latest, cohorts, fc))
		if err != nil {
			t.Fatalf("buildResourceForecast: %v", err)
		}
		if fe.CityBaseline == nil {
			t.Fatal("CityBaseline = nil; want non-nil when city stats are present")
		}
		// All-scope area (2000) > city-area (500), so Baseline must reflect a
		// larger system than CityBaseline.
		if len(fe.CityBaseline.Years) == 0 || len(fe.Baseline.Years) == 0 {
			t.Fatalf("expected non-empty year slices; baseline=%d city=%d", len(fe.Baseline.Years), len(fe.CityBaseline.Years))
		}
		if fe.Baseline.Years[0].AnnualNeed <= fe.CityBaseline.Years[0].AnnualNeed {
			t.Errorf("Baseline.year0 AnnualNeed = %v; want > CityBaseline.year0 AnnualNeed = %v",
				fe.Baseline.Years[0].AnnualNeed, fe.CityBaseline.Years[0].AnnualNeed)
		}
	})
}

// The blended scenarios and the per-resource forecasts price the same network
// the same way: the baseline's year-1 need in scenarios.json is the sum of
// forecast.json's per-resource baselines, sidewalks at the sidewalk rate in
// both.
func TestScenarios_Year1NeedMatchesPerResourceForecasts(t *testing.T) {
	var rows []db.CityMetric
	rows = append(rows, results.TotalRows(resource.TypeRoads, results.Totals{Area: 9000})...)
	rows = append(rows, results.CohortRows(resource.TypeRoads, []results.Cohort{{Class: "primary", Area: 4000}, {Class: "residential", Area: 5000}})...)
	rows = append(rows, results.TotalRows(resource.TypeSidewalks, results.Totals{Area: 3000})...)
	rows = append(rows, results.CohortRows(resource.TypeSidewalks, []results.Cohort{{Class: "sidewalks", Area: 3000}})...)
	cfg := &config.Config{Cities: []config.CityConfig{{Name: "A"}}}
	entry := CityEntry{Config: cfg, City: cfg.Cities[0], Store: &dbtest.MockStore{CityMetrics: rows}, Slug: "a"}
	fc := cfg.ResolvedForecast(&entry.City)
	ctx := context.Background()

	forecasts, err := BuildForecastsForCity(ctx, entry, &fc)
	if err != nil {
		t.Fatal(err)
	}
	var perResource float64
	for _, fe := range forecasts {
		perResource += fe.Baseline.Years[0].AnnualNeed
	}

	data, err := BuildScenariosData(ctx, entry, &fc)
	if err != nil {
		t.Fatal(err)
	}
	blended := data["all"].([]forecast.ScenarioResult)[0].Years[0].AnnualNeed

	if perResource <= 0 || math.Abs(blended-perResource) > 1e-6*perResource {
		t.Errorf("year-1 need: scenarios.json %.2f, sum of forecast.json baselines %.2f", blended, perResource)
	}
}

// A city whose maintained roads are stored with no paved area has nothing to
// fund, so its export states no hold-steady budget and no funding gap: a gap
// of -100% would read as a city that overspends on its streets.
func TestBuildForecasts_NoFundingGapWithoutPavedRoads(t *testing.T) {
	roadsCity := resource.TypeRoads.With(resource.ScopeCity)
	for _, tt := range []struct {
		name string
		area float64
		gap  bool
	}{{"no paved area", 0, false}, {"some paved area", 5000, true}} {
		t.Run(tt.name, func(t *testing.T) {
			var rows []db.CityMetric
			rows = append(rows, results.TotalRows(resource.TypeRoads, results.Totals{Area: 9000})...)
			rows = append(rows, results.CohortRows(resource.TypeRoads, []results.Cohort{{Class: "residential", Area: 9000}})...)
			rows = append(rows, results.TotalRows(roadsCity, results.Totals{Area: tt.area})...)
			rows = append(rows, results.CohortRows(roadsCity, []results.Cohort{{Class: "residential", Area: tt.area}})...)
			cfg := &config.Config{Cities: []config.CityConfig{{Name: "A"}}}
			entry := CityEntry{Config: cfg, City: cfg.Cities[0], Store: &dbtest.MockStore{CityMetrics: rows}, Slug: "a"}
			fc := cfg.ResolvedForecast(&entry.City)
			fc.CurrentBudget = 1e6
			forecasts, err := BuildForecastsForCity(context.Background(), entry, &fc)
			if err != nil {
				t.Fatal(err)
			}
			if len(forecasts) != 1 {
				t.Fatalf("%d forecasts, want the roads one", len(forecasts))
			}
			fe := forecasts[0]
			if (fe.FundingGap != nil) != tt.gap || (fe.BreakEvenBudget > 0) != tt.gap {
				t.Errorf("funding gap %v, hold-steady budget %v; want them stated: %v", fe.FundingGap, fe.BreakEvenBudget, tt.gap)
			}
			if !tt.gap && fe.TippingPointYear != nil {
				t.Errorf("tipping point in year %d with no paved roads", *fe.TippingPointYear)
			}
		})
	}
}

// A city that has a city-maintained view but maintains none of one resource
// (every road tagged county, state or federal) gets the same answer from every
// file: that resource is absent from the city set of scenarios.json and the
// seed, and its forecast.json entry is an empty city forecast beside the
// all-jurisdiction one, not the all-jurisdiction roads under the city's name.
func TestCityScope_AResourceTheCityMaintainsNoneOfIsEmptyEverywhere(t *testing.T) {
	var rows []db.CityMetric
	rows = append(rows, results.TotalRows(resource.TypeRoads, results.Totals{Area: 9000})...)
	rows = append(rows, results.CohortRows(resource.TypeRoads, []results.Cohort{{Class: "primary", Area: 9000}})...)
	parkingCity := resource.TypeParking.With(resource.ScopeCity)
	rows = append(rows, results.TotalRows(resource.TypeParking, results.Totals{Area: 4000})...)
	rows = append(rows, results.CohortRows(resource.TypeParking, []results.Cohort{{Class: "parking", Area: 4000}})...)
	rows = append(rows, results.TotalRows(parkingCity, results.Totals{Area: 3000})...)
	rows = append(rows, results.CohortRows(parkingCity, []results.Cohort{{Class: "parking", Area: 3000}})...)
	cfg := &config.Config{Cities: []config.CityConfig{{Name: "A"}}}
	entry := CityEntry{Config: cfg, City: cfg.Cities[0], Store: &dbtest.MockStore{CityMetrics: rows}, Slug: "a"}
	fc := cfg.ResolvedForecast(&entry.City)
	fc.CurrentBudget = 1e6
	ctx := context.Background()

	forecasts, err := BuildForecastsForCity(ctx, entry, &fc)
	if err != nil {
		t.Fatal(err)
	}
	var cityNeed float64
	for _, fe := range forecasts {
		if fe.CityBaseline == nil {
			t.Fatalf("%s: no city baseline in a city that has city scope", fe.ResourceType)
		}
		cityNeed += fe.CityBaseline.Years[0].AnnualNeed
		if fe.ResourceType != string(resource.TypeRoads) {
			continue
		}
		if y := fe.CityBaseline.Years[0]; y.Area != 0 || y.AnnualNeed != 0 {
			t.Errorf("roads city forecast: area %.0f, need %.0f; want an empty forecast", y.Area, y.AnnualNeed)
		}
		if fe.Baseline.Years[0].Area == 0 {
			t.Error("roads all-jurisdiction baseline is empty")
		}
		if fe.BreakEvenBudget != 0 || fe.RoadsArea != 0 || fe.TippingPointYear != nil || fe.FundingGap != nil {
			t.Errorf("roads solvency stated with no city-maintained roads: %+v", fe)
		}
	}

	data, err := BuildScenariosData(ctx, entry, &fc)
	if err != nil {
		t.Fatal(err)
	}
	blended := data["city"].([]forecast.ScenarioResult)[0].Years[0].AnnualNeed
	if cityNeed <= 0 || math.Abs(blended-cityNeed) > 1e-6*cityNeed {
		t.Errorf("city year-1 need: scenarios.json %.2f, sum of forecast.json baselines %.2f", blended, cityNeed)
	}

	cohorts, err := collectCohortSeeds(ctx, entry.Store, &fc)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range cohorts.City {
		if c.ResourceType == string(resource.TypeRoads) {
			t.Errorf("seed city cohorts include roads: %+v", c)
		}
	}
}

// scenarios.json carries the material each year's spending lays, with the
// concrete sidewalk area netted out by the scope's asphalt share: sidewalks
// are a quarter of this network. Doing nothing lays none; full funding lays
// three quarters of its whole scheduled slice, at tiers between the lightest
// and the heaviest, and its split by tier adds up to its mix.
func TestScenarios_YearsCarryMaterialsNetOfConcrete(t *testing.T) {
	var rows []db.CityMetric
	rows = append(rows, results.TotalRows(resource.TypeRoads, results.Totals{Area: 9000})...)
	rows = append(rows, results.CohortRows(resource.TypeRoads, []results.Cohort{{Class: "residential", Area: 9000}})...)
	rows = append(rows, results.TotalRows(resource.TypeSidewalks, results.Totals{Area: 3000})...)
	rows = append(rows, results.CohortRows(resource.TypeSidewalks, []results.Cohort{{Class: "sidewalks", Area: 3000}})...)
	cfg := &config.Config{Cities: []config.CityConfig{{Name: "A"}}}
	entry := CityEntry{Config: cfg, City: cfg.Cities[0], Store: &dbtest.MockStore{CityMetrics: rows}, Slug: "a"}
	fc := cfg.ResolvedForecast(&entry.City)

	data, err := BuildScenariosData(context.Background(), entry, &fc)
	if err != nil {
		t.Fatal(err)
	}
	cycle := forecast.ResolveCycleYears(fc.TreatmentCycleYears)
	tiers := forecast.DefaultMaterialTiers
	lightest, heaviest := tiers[0].MixKgPerSqM, tiers[0].MixKgPerSqM
	for _, tr := range tiers {
		lightest, heaviest = math.Min(lightest, tr.MixKgPerSqM), math.Max(heaviest, tr.MixKgPerSqM)
	}
	sawFull := false
	for _, sr := range data["all"].([]forecast.ScenarioResult) {
		for _, y := range sr.Years {
			if y.Materials == nil {
				t.Fatalf("%s year %d carries no materials", sr.Scenario.Name, y.Year)
			}
			var split float64
			for _, m := range y.MaterialsByTier {
				split += m.MixTonnes
			}
			if math.Abs(split-y.Materials.MixTonnes) > 1e-9*math.Max(1, y.Materials.MixTonnes) {
				t.Errorf("%s year %d: tiers add to %.4f t, the year lays %.4f t", sr.Scenario.Name, y.Year, split, y.Materials.MixTonnes)
			}
			switch {
			case sr.Scenario.Strategy == forecast.StrategyDoNothing:
				if y.Materials.MixTonnes != 0 {
					t.Errorf("Do Nothing year %d lays %.4f t", y.Year, y.Materials.MixTonnes)
				}
			case sr.Scenario.FullFunding:
				sawFull = true
				asphalt := y.Area * 0.75 / cycle
				lo, hi := asphalt*lightest/1000, asphalt*heaviest/1000
				if m := y.Materials.MixTonnes; m < lo*(1-1e-9) || m > hi*(1+1e-9) {
					t.Errorf("full funding year %d: mix %.4f t, want between %.4f and %.4f t (3/4 of the slice is asphalt)", y.Year, m, lo, hi)
				}
			}
		}
	}
	if !sawFull {
		t.Fatal("no full-funding scenario in the set")
	}
	// Exactly three quarters of what the same treatment takes with no
	// concrete netted out.
	all := data["all"].([]forecast.ScenarioResult)
	whole := withMaterials(all, 1)
	for i, sr := range all {
		for k, y := range sr.Years {
			if got, want := y.Materials.MixTonnes, 0.75*whole[i].Years[k].Materials.MixTonnes; math.Abs(got-want) > 1e-9*math.Max(1, want) {
				t.Errorf("%s year %d: mix %.4f t, want 3/4 of %.4f t", sr.Scenario.Name, y.Year, got, whole[i].Years[k].Materials.MixTonnes)
			}
		}
	}
}

// forecast.json's roads entry states the area its solvency figures are
// measured on, so the live server's Compare tab (which reads forecast.json,
// with no compare.json rollup) shows the same "City-Maintained Roads" row a
// static export does.
func TestBuildForecastsForCity_RoadsEntryCarriesItsArea(t *testing.T) {
	var rows []db.CityMetric
	rows = append(rows, results.TotalRows(resource.TypeRoads, results.Totals{Area: 9000})...)
	rows = append(rows, results.CohortRows(resource.TypeRoads, []results.Cohort{{Class: "residential", Area: 9000}})...)
	rows = append(rows, results.TotalRows(resource.TypeParking, results.Totals{Area: 500})...)
	cfg := &config.Config{Cities: []config.CityConfig{{Name: "A"}}}
	entry := CityEntry{Config: cfg, City: cfg.Cities[0], Store: &dbtest.MockStore{CityMetrics: rows}, Slug: "a"}
	fc := cfg.ResolvedForecast(&entry.City)

	forecasts, err := BuildForecastsForCity(context.Background(), entry, &fc)
	if err != nil {
		t.Fatal(err)
	}
	for _, fe := range forecasts {
		switch fe.ResourceType {
		case "roads":
			if fe.RoadsArea <= 0 || fe.RoadsArea != fe.Primary().Years[0].Area {
				t.Errorf("roads_area = %v, want the primary baseline's year-1 area %v", fe.RoadsArea, fe.Primary().Years[0].Area)
			}
		default:
			if fe.RoadsArea != 0 {
				t.Errorf("%s carries roads_area %v; it belongs to the roads entry only", fe.ResourceType, fe.RoadsArea)
			}
		}
	}
}
