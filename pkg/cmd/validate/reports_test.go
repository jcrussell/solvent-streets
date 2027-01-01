package validate

import (
	"encoding/json"
	"maps"
	"slices"
	"testing"

	"github.com/jcrussell/solvent-streets/internal/forecast"
	"github.com/jcrussell/solvent-streets/internal/stats"
)

func loadReports(t *testing.T) []CityReport {
	t.Helper()
	var ref Reference
	if err := json.Unmarshal(referenceJSON, &ref); err != nil {
		t.Fatal(err)
	}
	return ref.Reports
}

// breakEvenBudget is the model's hold-steady budget for r's own area, PCI and
// years, at tiers (nil for the defaults) and every other setting the default.
func (r CityReport) breakEvenBudget(tiers []forecast.CostTier) float64 {
	classes := r.ClassAreasSqM
	if classes == nil {
		classes = map[string]float64{"residential": r.PavedAreaSqM}
	}
	var in []forecast.CohortInput
	for _, class := range slices.Sorted(maps.Keys(classes)) {
		in = append(in, forecast.CohortInput{Classification: class, Area: classes[class]})
	}
	return forecast.BreakEvenBudget(forecast.CohortsFromInputs(in, r.PCI, 0), r.Years,
		forecast.NewParams(0, tiers, forecast.DefaultTreatmentCycleYears, 1), forecast.StatusQuoStrategy)
}

// ownTiers is the default schedule at r's own prices.
func (r CityReport) ownTiers() []forecast.CostTier {
	tiers := slices.Clone(forecast.DefaultCostTiers)
	for i, price := range r.CostPerSqM {
		tiers[i].CostPerSqM = price
	}
	return tiers
}

// TestCityReports sets the modeled hold-steady cost against what cities' own
// reports publish. The reports and the mark of ReportSetOwn were fixed in
// solvent-streets-w2oi before the model was run on any of them. Pricing a
// report's own area takes the tool's area error out, so this tests prices,
// treatment cycle and the assumed spread of conditions. It logs and does not
// gate; docs/validation.md §6 has the result.
func TestCityReports(t *testing.T) {
	reports := loadReports(t)
	for _, set := range []string{ReportSetTool, ReportSetOwn, ReportSetLeftOut, ReportSetCouncil} {
		t.Run(set, func(t *testing.T) {
			var ratios, model, published []float64
			within := 0
			for _, r := range reports {
				if r.Set != set {
					continue
				}
				got := r.breakEvenBudget(nil)
				ratio := got / r.PublishedBreakEvenBudget
				ratios = append(ratios, ratio)
				model, published = append(model, got/r.PavedAreaSqM), append(published, r.PublishedBreakEvenBudget/r.PavedAreaSqM)
				if ratio >= 0.67 && ratio <= 1.5 {
					within++
				}
				t.Logf("%-26s PCI %4.1f %2d yr  model $%5.2f/m²  published $%5.2f/m²  ratio %.2f", r.Name, r.PCI, r.Years, model[len(model)-1], published[len(published)-1], ratio)
			}
			if len(ratios) == 0 {
				t.Fatal("no reports")
			}
			rho := stats.Spearman(model, published)
			slices.Sort(ratios)
			t.Logf("%d cities, median ratio %.2f, range %.2f to %.2f, %d within 0.67 to 1.5, rank correlation %.2f",
				len(ratios), stats.Median(ratios), ratios[0], ratios[len(ratios)-1], within, rho)
		})
	}
}

// TestCityReports_OwnPrices prices each network at the unit prices its own
// city publishes, which leaves the amount of work the model schedules as the
// main thing under test. It has no mark and logs only.
func TestCityReports_OwnPrices(t *testing.T) {
	var good, poor []float64
	for _, r := range loadReports(t) {
		if r.CostPerSqM == nil {
			continue
		}
		def, own := r.breakEvenBudget(nil)/r.PublishedBreakEvenBudget, r.breakEvenBudget(r.ownTiers())/r.PublishedBreakEvenBudget
		t.Logf("%-18s PCI %2.0f: model over published %.2f at the default prices, %.2f at its own", r.Name, r.PCI, def, own)
		if r.PCI >= 70 {
			good = append(good, own)
		} else {
			poor = append(poor, own)
		}
	}
	slices.Sort(good)
	slices.Sort(poor)
	t.Logf("at their own prices: median %.2f for PCI 70 and over (%d), %.2f below (%d)", stats.Median(good), len(good), stats.Median(poor), len(poor))
}

// TestCityReports_Cited: every row says where it came from, and a left-out one
// why.
func TestCityReports_Cited(t *testing.T) {
	for _, r := range loadReports(t) {
		if r.Source == "" || r.PCI <= 0 || r.Years <= 0 || r.PublishedBreakEvenBudget <= 0 || r.PavedAreaSqM <= 0 {
			t.Errorf("%s: incomplete: %+v", r.Name, r)
		}
		if (r.Set == ReportSetLeftOut) != (r.LeftOut != "") {
			t.Errorf("%s: set %q with reason %q", r.Name, r.Set, r.LeftOut)
		}
		if n := len(r.CostPerSqM); n != 0 && n != len(forecast.DefaultCostTiers) {
			t.Errorf("%s: %d prices, want one per tier", r.Name, n)
		}
	}
}
