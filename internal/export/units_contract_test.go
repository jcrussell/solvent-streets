package export

import (
	"strconv"
	"strings"
	"testing"

	"github.com/jcrussell/solvent-streets/internal/forecast"
	"github.com/jcrussell/solvent-streets/internal/units"
)

// TestAppJS_AreaFactorsMatchUnits pins the site's area conversions to
// internal/units, which the CLI's imperial output uses, so the two cannot
// show the same area as different acreages.
func TestAppJS_AreaFactorsMatchUnits(t *testing.T) {
	f := func(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }
	for _, decl := range []string{
		"const SQM_TO_SQFT = " + f(units.SqFtPerSqM) + ";",
		"const SQM_TO_ACRE = SQM_TO_SQFT / " + f(units.SqFtPerAcre) + ";",
		"const SQM_TO_SQMI = SQM_TO_ACRE / " + f(units.AcresPerSqMi) + ";",
		"const SQM_TO_HA = 1 / " + f(units.SqMPerHa) + ";",
		"const SQM_TO_SQKM = 1 / " + f(units.SqMPerSqKm) + ";",
	} {
		if !strings.Contains(string(appJS), decl) {
			t.Errorf("app.js lacks %q", decl)
		}
	}
}

// TestAppJS_StrategiesMatchForecast pins the site's strategy names to
// forecast.Strategy's JSON names: the WASM model reads the strategy the page
// sends, and the reference runs the site makes are worst-first, as the export's
// break-even and current-budget runs are.
func TestAppJS_StrategiesMatchForecast(t *testing.T) {
	q := func(s forecast.Strategy) string { return "'" + s.String() + "'" }
	for _, decl := range []string{
		"const STRATEGIES = [" + q(forecast.StrategyWorstFirst) + ", " + q(forecast.StrategyPreventiveFirst) + "];",
		"const DEFAULT_STRATEGY = " + q(forecast.StrategyWorstFirst) + ";",
	} {
		if !strings.Contains(string(appJS), decl) {
			t.Errorf("app.js lacks %q", decl)
		}
	}
}

// TestAppJS_TierLabelsMatchForecast pins the tier names the page colors by to
// the default schedules' labels: a renamed tier would lose its color.
func TestAppJS_TierLabelsMatchForecast(t *testing.T) {
	labels := []string{forecast.TierPreventive, forecast.TierRehab, forecast.TierReconstruction}
	decl := "const DEFAULT_TIER_LABELS = ['" + strings.Join(labels, "', '") + "'];"
	if !strings.Contains(string(appJS), decl) {
		t.Errorf("app.js lacks %q", decl)
	}
}
