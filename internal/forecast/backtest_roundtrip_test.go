package forecast_test

import (
	"bytes"
	"encoding/json"
	"os"
	"testing"

	"github.com/jcrussell/solvent-streets/internal/corpustest"
	"github.com/jcrussell/solvent-streets/internal/forecast"
)

// TestGoldenFiles_RoundTrip: encoding a committed file as corpustest.Golden
// does changes no byte, so an -update of the integration tests diffs only
// figures that moved.
func TestGoldenFiles_RoundTrip(t *testing.T) {
	for _, tt := range []struct {
		path, indent string
		v            any
	}{
		{"testdata/mtc_budgeted_backtest.json", " ", &forecast.BudgetedBacktest{}},
		{forecast.BreakEvenReferencePath, "  ", &forecast.BreakEvenReference{}},
	} {
		t.Run(tt.path, func(t *testing.T) {
			raw, err := os.ReadFile(tt.path)
			if err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(raw, tt.v); err != nil {
				t.Fatal(err)
			}
			got, err := corpustest.MarshalWithComment(raw, tt.v, tt.indent)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, raw) {
				t.Errorf("%s does not round-trip:\n%s", tt.path, got)
			}
		})
	}
}
