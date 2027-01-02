package export

import (
	"context"
	"encoding/json"
	"math"
	"testing"

	"github.com/jcrussell/solvent-streets/internal/config"
	"github.com/jcrussell/solvent-streets/internal/export/exporttest"
	"github.com/jcrussell/solvent-streets/internal/forecast"
	"github.com/jcrussell/solvent-streets/internal/forecast/bridge"
	"github.com/jcrussell/solvent-streets/internal/resource"
)

// TestHoldPCIBudget_RaisesBreakEvenEverywhere: a published cost above the
// modeled one is the break-even budget the headline, the browser's simulator
// and pvmt forecast all state, and it prices the roads alone. One below the
// modeled cost is shown and changes nothing.
func TestHoldPCIBudget_RaisesBreakEvenEverywhere(t *testing.T) {
	ctx := context.Background()
	entry := fixtureEntry(t)
	build := func(fc config.ForecastConfig) map[string]ForecastExport {
		fes, err := BuildForecastsForCity(ctx, entry, &fc)
		if err != nil {
			t.Fatal(err)
		}
		byType := map[string]ForecastExport{}
		for _, fe := range fes {
			byType[fe.ResourceType] = fe
		}
		return byType
	}
	same := func(t *testing.T, got, want float64) {
		t.Helper()
		if math.Abs(got-want) > 1e-6*want {
			t.Errorf("break-even budget %.2f, want %.2f", got, want)
		}
	}
	fc := exporttest.ForecastConfig()
	fc.ExcessInflation = new(0.02)
	modeled := build(fc)
	published := 2 * modeled["roads"].BreakEvenBudget
	fc.HoldPCIBudgetCite = &config.Citation{Source: "report", URL: "https://example.com"}
	fc.HoldPCIBudget = published / 4
	below := build(fc)["roads"]
	fc.HoldPCIBudget = published
	scaled := build(fc)

	t.Run("below the modeled cost", func(t *testing.T) {
		same(t, below.BreakEvenBudget, modeled["roads"].BreakEvenBudget)
		same(t, below.HoldPCIBudget, published/4)
		if below.ModeledBreakEvenBudget != 0 || below.HoldPCIBudgetCite == nil {
			t.Errorf("modeled = %v and cite = %v, want the source alone", below.ModeledBreakEvenBudget, below.HoldPCIBudgetCite)
		}
	})

	t.Run("export", func(t *testing.T) {
		roads := scaled["roads"]
		same(t, roads.BreakEvenBudget, published)
		same(t, roads.ModeledBreakEvenBudget, modeled["roads"].BreakEvenBudget)
		if roads.HoldPCIBudgetCite == nil || roads.HoldPCIBudgetCite.Source != "report" {
			t.Errorf("cite = %+v, want the report", roads.HoldPCIBudgetCite)
		}
		if fe := modeled["roads"]; fe.ModeledBreakEvenBudget != 0 || fe.HoldPCIBudgetCite != nil {
			t.Errorf("with nothing published, modeled = %v and cite = %v, want neither", fe.ModeledBreakEvenBudget, fe.HoldPCIBudgetCite)
		}
		for _, rt := range []string{"parking", "sidewalks"} {
			same(t, scaled[rt].Baseline.Years[0].AnnualNeed, modeled[rt].Baseline.Years[0].AnnualNeed)
		}
	})
	t.Run("browser", func(t *testing.T) {
		js, err := BuildForecastSeed(ctx, &fc, entry.Store)
		if err != nil {
			t.Fatal(err)
		}
		var s ForecastSeedJSON
		if err := json.Unmarshal([]byte(js), &s); err != nil {
			t.Fatal(err)
		}
		in := bridge.Input{InitialPCI: s.InitialPCI, DecayRate: s.DecayRate, GrowthRate: s.GrowthRate,
			HorizonYears: s.HorizonYears, CycleYears: s.TreatmentCycleYears, CostTiers: s.CostTiers,
			CostMultiplier: s.CostMultiplier, ExcessInflation: s.ExcessInflation, Strategy: "worst_first", Solvency: true}
		for _, c := range s.CityCohorts {
			if c.ResourceType == string(resource.TypeRoads) {
				in.Cohorts, in.Area = append(in.Cohorts, c), in.Area+c.Area
			}
		}
		raw, err := json.Marshal(in)
		if err != nil {
			t.Fatal(err)
		}
		out, err := bridge.Run(raw)
		if err != nil {
			t.Fatal(err)
		}
		var got struct {
			BreakEvenBudget float64 `json:"break_even_budget"`
		}
		if err := json.Unmarshal(out, &got); err != nil {
			t.Fatal(err)
		}
		same(t, got.BreakEvenBudget, published)
	})
	t.Run("pvmt forecast", func(t *testing.T) {
		scoped, _, err := BuildScopedCohorts(ctx, entry.Store, &fc, false)
		if err != nil {
			t.Fatal(err)
		}
		roads := scoped[resource.TypeRoads].Cohorts
		same(t, forecast.NewSolvency(0, roads, fc.HorizonYears, fc.Params("roads")).BreakEvenBudget, published)
	})
}
