package forecast

import (
	"encoding/json"
	"maps"
	"math"
	"os"
	"slices"
	"testing"

	"github.com/jcrussell/solvent-streets/internal/stats"
)

// BreakEvenReferencePath is what cities publish about holding their streets
// steady, which the modeled break-even budget is checked against.
const BreakEvenReferencePath = "testdata/break_even_reference.json"

// BreakEvenReference is the file at BreakEvenReferencePath, less its _comment:
// field order and tags are the file's layout, which
// TestIntegration_ReferencePavedAreas reproduces when it rewrites the paved
// areas.
type BreakEvenReference struct {
	Yardstick Yardstick       `json:"yardstick_per_sqm_year"`
	Cities    []ReferenceCity `json:"cities"`
	Reports   []CityReport    `json:"reports"`
}

// Yardstick is the cited hold-steady cost per m² a year and its bracket.
type Yardstick struct {
	Value  float64 `json:"value"`
	Low    float64 `json:"low"`
	High   float64 `json:"high"`
	Source string  `json:"source"`
}

// ReferenceCity is a city with published condition and budget figures. The
// file's _comment says what is cited and what is derived: PavedAreaSqM is the
// tool's own output, so it is not independent evidence about geometry.
type ReferenceCity struct {
	Slug                     string   `json:"slug"`
	Name                     string   `json:"name"`
	PCI                      float64  `json:"pci"`
	DecayRate                float64  `json:"decay_rate"`
	PavedAreaSqM             float64  `json:"paved_area_sqm"`
	CurrentBudget            float64  `json:"current_budget"`
	PublishedBreakEvenBudget float64  `json:"published_break_even_budget,omitempty"`
	Sources                  []string `json:"sources"`
}

// BreakEvenBudget is the model's hold-steady budget for c, as one residential
// cohort spread as the export spreads it, at the default prices and cycle.
func (c ReferenceCity) BreakEvenBudget() float64 {
	cohorts := SpreadCohorts([]RawCohort{{
		Classification: "residential",
		Area:           c.PavedAreaSqM,
		DecayRate:      c.DecayRate,
	}}, c.PCI)
	return BreakEvenBudget(cohorts, backtestYears, NewParams(0.005, nil, DefaultTreatmentCycleYears, 1), StatusQuoStrategy)
}

// The sets of city reports: where the area comes from, and whether the report
// counts toward the mark its comparison was given.
const (
	reportSetOwn     = "own report"
	reportSetTool    = "tool area"
	reportSetCouncil = "council area"
	reportSetLeftOut = "left out"
)

// CityReport is a city whose own pavement report publishes what holding its
// condition costs a year.
type CityReport struct {
	Name string `json:"name"`
	Set  string `json:"set"`
	// LeftOut is the rule a reportSetLeftOut report fails.
	LeftOut                  string  `json:"left_out,omitempty"`
	PCI                      float64 `json:"pci"`
	Years                    int     `json:"years"`
	PublishedBreakEvenBudget float64 `json:"published_break_even_budget"`
	PavedAreaSqM             float64 `json:"paved_area_sqm"`
	// ClassAreasSqM splits the area by road class; without it the network is
	// priced as residential.
	ClassAreasSqM map[string]float64 `json:"class_areas_sqm,omitempty"`
	// CostPerSqM is the city's own price for each of DefaultCostTiers.
	CostPerSqM []float64 `json:"cost_per_sqm,omitempty"`
	Source     string    `json:"source"`
}

func loadBreakEvenReference(t *testing.T) BreakEvenReference {
	t.Helper()
	raw, err := os.ReadFile(BreakEvenReferencePath)
	if err != nil {
		t.Fatal(err)
	}
	var ref BreakEvenReference
	if err := json.Unmarshal(raw, &ref); err != nil {
		t.Fatal(err)
	}
	return ref
}

// breakEvenTolerance is how far the modeled break-even budget may be from the
// one a city publishes. It is deliberately loose: the model is calibrated on
// one city, with a decay rate public data cannot check and an assumed spread
// of conditions (docs/validation.md §7). It catches a change to the prices or
// the cycle that moves the dollars by a factor.
const breakEvenTolerance = 0.25

// TestBreakEven_PublishedCities checks the modeled break-even budget against
// the one a city publishes. Berkeley is the only city found with a clean,
// independent {budget, hold-steady $/m²·yr, paving cadence} triplet, so it is
// the only one checked; the others are logged for context.
func TestBreakEven_PublishedCities(t *testing.T) {
	ref := loadBreakEvenReference(t)
	checked := 0
	for _, c := range ref.Cities {
		t.Run(c.Slug, func(t *testing.T) {
			got := c.BreakEvenBudget()
			perSqM := got / c.PavedAreaSqM
			if got <= 0 {
				t.Fatalf("break-even %g, want a positive budget", got)
			}
			if c.PublishedBreakEvenBudget == 0 {
				t.Logf("break-even $%.1fM, $%.2f/m²·yr; the city publishes none", got/1e6, perSqM)
				return
			}
			checked++
			residual := got/c.PublishedBreakEvenBudget - 1
			t.Logf("break-even $%.1fM, $%.2f/m²·yr, %+.1f%% against the published $%.1fM", got/1e6, perSqM, 100*residual, c.PublishedBreakEvenBudget/1e6)
			if math.Abs(residual) > breakEvenTolerance {
				t.Errorf("break-even is %+.1f%% off the published figure, want within %.0f%%", 100*residual, 100*breakEvenTolerance)
			}
			// Checked apart from the total, which would still pass if the area
			// and the cost moved by compensating factors.
			if math.Abs(perSqM/ref.Yardstick.Value-1) > breakEvenTolerance {
				t.Errorf("break-even is $%.2f/m²·yr, want within %.0f%% of the cited $%.2f", perSqM, 100*breakEvenTolerance, ref.Yardstick.Value)
			}
		})
	}
	if checked == 0 {
		t.Error("no city was checked: the reference data lost its published figures")
	}
}

// TestBreakEvenReference_EveryCityIsCited: an uncited row is a number someone
// made up.
func TestBreakEvenReference_EveryCityIsCited(t *testing.T) {
	seen := map[string]bool{}
	for _, c := range loadBreakEvenReference(t).Cities {
		if len(c.Sources) == 0 || c.PCI <= 0 || c.PCI > 100 || c.PavedAreaSqM <= 0 || c.DecayRate <= 0 {
			t.Errorf("%s: incomplete: %+v", c.Slug, c)
		}
		if seen[c.Slug] {
			t.Errorf("duplicate slug %s", c.Slug)
		}
		seen[c.Slug] = true
	}
}

// breakEvenBudget is the model's hold-steady budget for r's own area, PCI and
// years, at tiers (nil for the defaults) and every other setting the default.
func (r CityReport) breakEvenBudget(tiers []CostTier) float64 {
	classes := r.ClassAreasSqM
	if classes == nil {
		classes = map[string]float64{"residential": r.PavedAreaSqM}
	}
	var in []CohortInput
	for _, class := range slices.Sorted(maps.Keys(classes)) {
		in = append(in, CohortInput{Classification: class, Area: classes[class]})
	}
	return BreakEvenBudget(CohortsFromInputs(in, r.PCI, 0), r.Years,
		NewParams(0, tiers, DefaultTreatmentCycleYears, 1), StatusQuoStrategy)
}

// ownTiers is the default schedule at r's own prices.
func (r CityReport) ownTiers() []CostTier {
	tiers := slices.Clone(DefaultCostTiers)
	for i, price := range r.CostPerSqM {
		tiers[i].CostPerSqM = price
	}
	return tiers
}

// TestCityReports sets the modeled hold-steady cost against what cities' own
// reports publish. The reports and the mark of reportSetOwn were fixed in
// solvent-streets-w2oi before the model was run on any of them. Pricing a
// report's own area takes the tool's area error out, so this tests prices,
// treatment cycle and the assumed spread of conditions. It logs and does not
// gate; docs/validation.md §6 has the result.
func TestCityReports(t *testing.T) {
	reports := loadBreakEvenReference(t).Reports
	for _, set := range []string{reportSetTool, reportSetOwn, reportSetLeftOut, reportSetCouncil} {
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
	for _, r := range loadBreakEvenReference(t).Reports {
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
	for _, r := range loadBreakEvenReference(t).Reports {
		if r.Source == "" || r.PCI <= 0 || r.Years <= 0 || r.PublishedBreakEvenBudget <= 0 || r.PavedAreaSqM <= 0 {
			t.Errorf("%s: incomplete: %+v", r.Name, r)
		}
		if (r.Set == reportSetLeftOut) != (r.LeftOut != "") {
			t.Errorf("%s: set %q with reason %q", r.Name, r.Set, r.LeftOut)
		}
		if n := len(r.CostPerSqM); n != 0 && n != len(DefaultCostTiers) {
			t.Errorf("%s: %d prices, want one per tier", r.Name, n)
		}
	}
}
