package export

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/jcrussell/solvent-streets/internal/config"
	"github.com/jcrussell/solvent-streets/internal/db"
	"github.com/jcrussell/solvent-streets/internal/db/dbtest"
	"github.com/jcrussell/solvent-streets/internal/forecast"
	"github.com/jcrussell/solvent-streets/internal/resource"
	"github.com/jcrussell/solvent-streets/internal/results"
)

// TestCohortSeeds_KeepResourcesApart: a class two resources share ("default"
// roads and "default" parking) stays two cohorts, each priced and worn as its
// own pavement.
func TestCohortSeeds_KeepResourcesApart(t *testing.T) {
	store := &dbtest.MockStore{CityMetrics: cohortsFixture(map[resource.Type][]results.Cohort{
		resource.TypeRoads:   {{Class: "primary", Area: 1000}, {Class: "default", Area: 500}},
		resource.TypeParking: {{Class: "default", Area: 300}},
	})}
	got, err := collectCohortSeeds(context.Background(), store, &config.ForecastConfig{})
	if err != nil {
		t.Fatal(err)
	}
	// resource.All order, then each resource's cohorts by class.
	want := []CohortSeed{
		{ResourceType: "roads", Classification: "default", Area: 500},
		{ResourceType: "roads", Classification: "primary", Area: 1000},
		{ResourceType: "parking", Classification: "default", Area: 300},
	}
	if diff := cmp.Diff(want, got.All, cmpopts.IgnoreFields(CohortSeed{}, "DecayRate")); diff != "" {
		t.Errorf("cohorts (-want +got):\n%s", diff)
	}
}

// TestForecastSeed_CarriesTreatmentCycleYears: the seed carries the resolved
// treatment_cycle_years, so the interactive scenario line uses the same cycle
// N as the static lines. A missing field decodes as 0, which the WASM bridge
// silently resolves to the default, discarding a configured value.
func TestForecastSeed_CarriesTreatmentCycleYears(t *testing.T) {
	for configured, want := range map[float64]float64{8: 8, 0: forecast.DefaultTreatmentCycleYears} {
		seed := decodeSeed(t, &config.ForecastConfig{TreatmentCycleYears: configured})
		if seed.TreatmentCycleYears != want {
			t.Errorf("configured %v: TreatmentCycleYears = %v, want %v", configured, seed.TreatmentCycleYears, want)
		}
	}
}

// TestForecastSeed_CarriesMaterialTiers: the seed ships the default material
// tiers, label-aligned with the cost tiers. Without them the Materials view has
// no per-tier intensity to multiply treated area by.
func TestForecastSeed_CarriesMaterialTiers(t *testing.T) {
	seed := decodeSeed(t, &config.ForecastConfig{})
	if len(seed.MaterialTiers) == 0 {
		t.Fatalf("MaterialTiers is empty; want the default asphalt tiers")
	}
	// The binder→oil factor must ship so the Materials view shares the Go
	// model's constant instead of its own duplicated literal.
	if seed.BarrelsPerTonBinder != forecast.BarrelsPerTonBinder {
		t.Errorf("BarrelsPerTonBinder = %v, want %v", seed.BarrelsPerTonBinder, forecast.BarrelsPerTonBinder)
	}
	for _, ct := range seed.CostTiers {
		if !slices.ContainsFunc(seed.MaterialTiers, func(mt MaterialTierSeed) bool { return mt.Label == ct.Label }) {
			t.Errorf("no material tier for cost tier %q", ct.Label)
		}
	}
}

// decodeSeed is the seed of a city with no results, under fc.
func decodeSeed(t *testing.T, fc *config.ForecastConfig) ForecastSeedJSON {
	t.Helper()
	js, err := BuildForecastSeed(context.Background(), fc, &dbtest.MockStore{})
	if err != nil {
		t.Fatalf("BuildForecastSeed: %v", err)
	}
	var seed ForecastSeedJSON
	if err := json.Unmarshal([]byte(js), &seed); err != nil {
		t.Fatalf("unmarshal seed: %v", err)
	}
	return seed
}

// TestCohortSeeds_ScopesStayApart: each scope's cohorts are the ones stored
// under that scope alone.
func TestCohortSeeds_ScopesStayApart(t *testing.T) {
	store := &dbtest.MockStore{CityMetrics: cohortsFixture(map[resource.Type][]results.Cohort{
		resource.TypeRoads:                          {{Class: "residential", Area: 700}},
		resource.TypeRoads.With(resource.ScopeCity): {{Class: "arterial", Area: 400}},
	})}
	got, err := collectCohortSeeds(context.Background(), store, &config.ForecastConfig{})
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name  string
		seeds []CohortSeed
		class string
	}{
		{"all", got.All, "residential"},
		{"city", got.City, "arterial"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if len(tt.seeds) != 1 || tt.seeds[0].Classification != tt.class {
				t.Errorf("seeds = %+v, want the one %s cohort", tt.seeds, tt.class)
			}
		})
	}
}

// TestForecastSeed_AsphaltShareNetsOutSidewalks:
// DefaultMaterialTiers describes flexible (asphalt) pavement — mix mass and
// asphalt-cement binder per m² — and forecast/material.go says outright that
// sidewalks are concrete. But the tiers were attached to the seed
// unconditionally, and the areas the Materials view multiplies them by
// (scenario.years[].area) sum every resource in resource.All. So the mix,
// binder and "Annual Binder (Oil)" headlines billed concrete sidewalk panels,
// which consume zero bitumen, as hot-mix asphalt — overstated by the sidewalk
// share, measured at 1.4% (alameda-ca) to 8.9% (austin-tx) in a real export.
//
// The share must be computed on the COHORT area basis, because that is what
// scenario.years[].area sums; the combined compute rows behind area are
// deduped union geometry and would give a slightly different, wrong answer.
func TestForecastSeed_AsphaltShareNetsOutSidewalks(t *testing.T) {
	ctx := context.Background()
	fc := &config.ForecastConfig{HorizonYears: 5, InitialPCI: 80}

	// Roads 700 + parking 300 = 1000 asphalt, sidewalks 250 concrete, in the
	// all scope; a deliberately different split in the city scope so a swapped
	// or shared share shows up.
	cohorts := map[resource.Type][]results.Cohort{
		resource.TypeRoads:                              {{Class: "residential", Area: 700}},
		resource.TypeParking:                            {{Class: "parking", Area: 300}},
		resource.TypeSidewalks:                          {{Class: "sidewalks", Area: 250}},
		resource.TypeRoads.With(resource.ScopeCity):     {{Class: "residential", Area: 400}},
		resource.TypeParking.With(resource.ScopeCity):   {{Class: "parking", Area: 100}},
		resource.TypeSidewalks.With(resource.ScopeCity): {{Class: "sidewalks", Area: 100}},
	}
	store := &dbtest.MockStore{CityMetrics: cohortsFixture(cohorts)}

	got, err := collectCohortSeeds(ctx, store, fc)
	if err != nil {
		t.Fatalf("collectCohortSeeds: %v", err)
	}
	// 1000 asphalt of 1250 total.
	if want := 1000.0 / 1250.0; got.AllAsphaltShare != want {
		t.Errorf("AllAsphaltShare = %v; want %v (roads 700 + parking 300 of 1250)", got.AllAsphaltShare, want)
	}
	// 500 asphalt of 600 total — a different ratio, so the two are not shared.
	if want := 500.0 / 600.0; got.CityAsphaltShare != want {
		t.Errorf("CityAsphaltShare = %v; want %v (roads 400 + parking 100 of 600)", got.CityAsphaltShare, want)
	}

	// And it reaches the browser under the keys app.js reads.
	seedJS, err := BuildForecastSeed(ctx, fc, store)
	if err != nil {
		t.Fatalf("BuildForecastSeed: %v", err)
	}
	var seed map[string]any
	if err := json.Unmarshal([]byte(seedJS), &seed); err != nil {
		t.Fatalf("unmarshal seed: %v", err)
	}
	if got, want := seed["asphalt_area_share"], 1000.0/1250.0; got != want {
		t.Errorf("seed asphalt_area_share = %v; want %v", got, want)
	}
	if got, want := seed["city_asphalt_area_share"], 500.0/600.0; got != want {
		t.Errorf("seed city_asphalt_area_share = %v; want %v", got, want)
	}
}

// TestForecastSeed_AsphaltShareIsOneWithoutCohorts: 1 is the identity for the
// browser's multiplication, so a store with no cohort stats — a fresh DB, where
// BuildScenariosData falls back to singleCohortScenarios over the aggregate
// compute area — must behave exactly as it did before the netting existed.
// A 0 here would blank every Materials figure.
func TestForecastSeed_AsphaltShareIsOneWithoutCohorts(t *testing.T) {
	store := &dbtest.MockStore{}
	got, err := collectCohortSeeds(context.Background(), store, &config.ForecastConfig{})
	if err != nil {
		t.Fatalf("collectCohortSeeds: %v", err)
	}
	if got.AllAsphaltShare != 1 || got.CityAsphaltShare != 1 {
		t.Errorf("shares = all %v, city %v; want 1 and 1 (no cohorts means no netting)",
			got.AllAsphaltShare, got.CityAsphaltShare)
	}
}

// TestSeedDecayRate_MatchesForecastCohorts: the
// seed cohorts the dashboard and WASM simulate, and the game's hexes, resolve
// each class's decay (forecast.ClassDecayRate) exactly as forecast.json's
// cohorts (forecast.CohortsFromInputs) do. With a
// decay_rate override the seeds once set every road class to the override
// while forecast.json scaled each class around it, so the Financials headline
// changed numbers once the WASM run replaced the forecast.json one.
func TestSeedDecayRate_MatchesForecastCohorts(t *testing.T) {
	classes := []string{"parking", "sidewalks", "footway", "unknown", "primary_link"}
	for c := range forecast.RoadDecayRates {
		classes = append(classes, c)
	}
	for _, override := range []float64{0, 0.03, 0.06} {
		for _, c := range classes {
			want := forecast.CohortsFromInputs([]forecast.CohortInput{{Classification: c, Area: 1}}, 85, override)[0].DecayRate
			if got := forecast.ClassDecayRate(c, override); got != want {
				t.Errorf("override %g, class %q: seed decay %g, forecast.json decay %g", override, c, got, want)
			}
		}
	}
}

// TestForecastSeed_CohortReadErrorIsReturned: a seed quietly missing its
// cohorts would publish a forecast of an empty network.
func TestForecastSeed_CohortReadErrorIsReturned(t *testing.T) {
	down := errors.New("db unavailable")
	store := &dbtest.MockStore{ListCityMetricsFunc: func(context.Context, []string) ([]db.CityMetric, error) { return nil, down }}
	if _, err := BuildForecastSeed(context.Background(), &config.ForecastConfig{}, store); !errors.Is(err, down) {
		t.Errorf("err = %v, want the read error", err)
	}
}

// TestForecastSeed_AreasAreTheMaintainedArea:
// the seed's areas are the maintained area — roads + parking + sidewalks
// summed, the basis the cohorts sum to and the forecast prices — not the
// deduplicated paved footprint meta.json publishes as total_paved. The
// browser divides the forecast's dollars by them for every per-area figure,
// so a footprint here would mix two bases in one ratio.
func TestForecastSeed_AreasAreTheMaintainedArea(t *testing.T) {
	ctx := context.Background()
	totals := map[resource.Type]results.Totals{
		resource.TypeRoads:                              {Area: 700},
		resource.TypeParking:                            {Area: 300},
		resource.TypeSidewalks:                          {Area: 250},
		resource.TypeRoads.With(resource.ScopeCity):     {Area: 400},
		resource.TypeSidewalks.With(resource.ScopeCity): {Area: 100},
		// The footprint: smaller than the sum by the overlap.
		resource.CombinedAll:  {Area: 1100},
		resource.CombinedCity: {Area: 450},
	}
	entry := newMockEntry(totals)
	seedJS, err := BuildForecastSeed(ctx, &config.ForecastConfig{HorizonYears: 5, InitialPCI: 80}, entry.Store)
	if err != nil {
		t.Fatalf("BuildForecastSeed: %v", err)
	}
	var seed map[string]any
	if err := json.Unmarshal([]byte(seedJS), &seed); err != nil {
		t.Fatalf("unmarshal seed: %v", err)
	}
	if seed["maintained_area"] != 1250.0 || seed["city_maintained_area"] != 500.0 {
		t.Errorf("seed areas = %v / %v, want the per-resource sums 1250 / 500, not the footprint 1100 / 450",
			seed["maintained_area"], seed["city_maintained_area"])
	}
	for _, old := range []string{"total_area", "city_paved"} {
		if _, ok := seed[old]; ok {
			t.Errorf("seed still carries %q", old)
		}
	}
	meta, err := BuildMeta(ctx, entry, 0)
	if err != nil {
		t.Fatalf("BuildMeta: %v", err)
	}
	if meta.TotalPaved != 1100 {
		t.Errorf("meta total_paved = %v, want the footprint 1100", meta.TotalPaved)
	}
}
