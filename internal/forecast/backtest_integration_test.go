//go:build integration

package forecast_test

import (
	"encoding/json"
	"flag"
	"math"
	"os"
	"testing"

	"github.com/jcrussell/solvent-streets/internal/corpustest"
	"github.com/jcrussell/solvent-streets/internal/forecast"
)

var update = flag.Bool("update", false, "rewrite testdata/mtc_budgeted_backtest.json from the corpus's newest snapshot")

func TestMain(m *testing.M) { corpustest.Main(m) }

const (
	backtestPath  = "testdata/mtc_budgeted_backtest.json"
	bayAreaConfig = "../../examples/bay-area-ca/pvmt.toml"
)

// TestIntegration_BacktestCohorts checks that each city's cohorts in the
// budgeted backtest fixture are its city-maintained road classes in the
// corpus's newest snapshot of examples/bay-area-ca, areas rounded to the m².
// With -update it rewrites the fixture; every other field is published and
// kept as it is.
//
// It logs the "Budgeted backtest" table of docs/validation.md as the
// fixture's figures run, so the page can be brought up to date by hand.
func TestIntegration_BacktestCohorts(t *testing.T) {
	snap := corpustest.NewestSnapshot(t, bayAreaConfig)
	raw, err := os.ReadFile(backtestPath)
	if err != nil {
		t.Fatal(err)
	}
	var bt forecast.BudgetedBacktest
	if err := json.Unmarshal(raw, &bt); err != nil {
		t.Fatal(err)
	}
	for i, c := range bt.Cities {
		roads := snap.CityRoads(t, c.Slug)
		if len(roads.Cohorts) == 0 {
			t.Fatalf("%s: no city-maintained road classes", c.Slug)
		}
		cohorts := make([]forecast.BacktestCohort, len(roads.Cohorts))
		for j, k := range roads.Cohorts {
			cohorts[j] = forecast.BacktestCohort{Classification: k.Classification, Area: math.Round(k.Area)}
		}
		bt.Cities[i].Cohorts = cohorts
	}
	corpustest.Golden(t, backtestPath, bt, " ", *update)

	t.Log("| City | Budget | PCI 2019 | Predicted 2024 | Audited 2024 | Residual |")
	var sse, bias float64
	for _, c := range bt.Cities {
		got, _ := c.Run()
		resid := got - c.PCI2024
		sse += resid * resid
		bias += resid
		t.Logf("| %s | $%.3gM | %.0f | %.1f | %.0f | %+.1f |", c.Slug, c.CurrentBudget/1e6, c.PCI2019, got, c.PCI2024, resid)
	}
	n := float64(len(bt.Cities))
	t.Logf("RMSE %.2f PCI, mean residual %+.2f", math.Sqrt(sse/n), bias/n)
}
