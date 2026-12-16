package forecast_test

import (
	"bytes"
	"encoding/json"
	"os"
	"testing"

	"github.com/jcrussell/solvent-streets/internal/corpustest"
	"github.com/jcrussell/solvent-streets/internal/forecast"
)

// TestBudgetedBacktest_RoundTrips: encoding the committed fixture as
// corpustest.Golden does changes no byte, so an -update of the integration
// test (TestIntegration_BacktestCohorts) diffs only figures that moved.
func TestBudgetedBacktest_RoundTrips(t *testing.T) {
	raw, err := os.ReadFile("testdata/mtc_budgeted_backtest.json")
	if err != nil {
		t.Fatal(err)
	}
	var bt forecast.BudgetedBacktest
	if err := json.Unmarshal(raw, &bt); err != nil {
		t.Fatal(err)
	}
	got, err := corpustest.MarshalWithComment(raw, bt, " ")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, raw) {
		t.Errorf("the backtest fixture does not round-trip:\n%s", got)
	}
}
