package forecast

import (
	"slices"
	"testing"
)

// TestHoldSteady_OtherCities sets the hold-steady estimate against what cities
// other than Berkeley publish. The mark was fixed in solvent-streets-w2oi
// before the model was run on any of them: two of the three within 25% and all
// within a factor of 1.5. It reports and does not gate; docs/validation.md §6
// has the result.
func TestHoldSteady_OtherCities(t *testing.T) {
	const albanyPublished = 5158526 * 0.3048 * 0.3048
	type areas = []CohortInput
	for _, c := range []struct {
		name      string
		pci       float64
		years     int
		published float64 // $/yr
		roads     areas   // city-maintained, m², examples as of 2026-12
		scale     float64
	}{
		{"Berkeley", 55, 5, 18.3e6, areas{{"roads", 3359791}}, 1},
		{"Albany", 56, 5, 2.8e6, areas{{"residential", 315944}, {"secondary", 59048}, {"service", 518}, {"tertiary", 101556}}, 1},
		{"Albany, published area", 56, 5, 2.8e6, areas{{"residential", 315944}, {"secondary", 59048}, {"service", 518}, {"tertiary", 101556}}, albanyPublished / 477066},
		{"San Diego", 65, 10, 180e6, areas{{"primary", 8056105}, {"residential", 27316206}, {"secondary", 8163529}, {"service", 1352796}, {"tertiary", 10638120}}, 1},
		{"Long Beach", 61, 5, 95e6, areas{{"primary", 1221202}, {"residential", 8077949}, {"secondary", 2617364}, {"service", 1080599}, {"tertiary", 2089392}}, 1},
	} {
		var area float64
		in := make(areas, len(c.roads))
		for i, r := range c.roads {
			in[i] = CohortInput{r.Classification, r.Area * c.scale}
			area += in[i].Area
		}
		got := BreakEvenBudget(CohortsFromInputs(in, c.pci, 0), c.years, NewParams(0, nil, DefaultTreatmentCycleYears, 1), StrategyWorstFirst)
		t.Logf("%-24s PCI %.0f, %.2fM m²: model $%.1fM ($%.2f/m²), published $%.1fM ($%.2f/m²), ratio %.2f",
			c.name, c.pci, area/1e6, got/1e6, got/area, c.published/1e6, c.published/area, got/c.published)
	}
}

// TestHoldSteady_CityReports is the second round: every city found whose own
// report, 2015 or later, gives a measured average PCI, a yearly cost to hold
// it and the pavement area both cover. Two readers worked separately on each
// report. The set, the inputs and the marks were fixed in
// solvent-streets-w2oi before the model was run on any of them. The report's
// own area takes our area error out, so this tests prices, treatment cycle and
// the assumed spread of conditions. It logs and does not gate;
// docs/validation.md §6 has the result.
func TestHoldSteady_CityReports(t *testing.T) {
	const sf, sy = 0.09290304, 0.83612736
	type report struct {
		name      string
		pci       float64
		years     int
		published float64 // $M/yr
		area      float64
		unit      float64
	}
	run := func(set string, reports []report) {
		var ratios, model, published []float64
		var within int
		for _, r := range reports {
			area := r.area * r.unit
			in := []CohortInput{{"residential", area}}
			got := BreakEvenBudget(CohortsFromInputs(in, r.pci, 0), r.years, NewParams(0, nil, DefaultTreatmentCycleYears, 1), StrategyWorstFirst)
			ratio := got / (r.published * 1e6)
			ratios, model, published = append(ratios, ratio), append(model, got/area), append(published, r.published*1e6/area)
			if ratio >= 0.67 && ratio <= 1.5 {
				within++
			}
			t.Logf("%-26s PCI %4.1f %2d yr  model $%5.2f/m²  published $%5.2f/m²  ratio %.2f", r.name, r.pci, r.years, got/area, r.published*1e6/area, ratio)
		}
		sorted := slices.Clone(ratios)
		slices.Sort(sorted)
		t.Logf("%s: %d cities, median ratio %.2f, range %.2f to %.2f, %d within 0.67 to 1.5, rank correlation %.2f",
			set, len(ratios), median(sorted), sorted[0], sorted[len(sorted)-1], within, pearson(ranks(model), ranks(published)))
	}
	run("CITY REPORTS", []report{
		{"Gardena, CA", 80.6, 5, 4.1327, 21564568, sf},
		{"Hermosa Beach, CA", 70, 10, 1.0, 6900000, sf},
		{"Lomita, CA", 74.8, 5, 0.807, 5825619, sf},
		{"Oxnard, CA", 67, 5, 23.3, 95450658, sf},
		{"Sierra Madre, CA", 76.7, 3, 0.7435, 5905861, sf},
		{"South Gate, CA", 51.6, 5, 2.0, 25126523, sf},
		{"West Covina, CA", 71.3, 5, 5.1042, 47638280, sf},
		{"Signal Hill, CA", 73.7, 5, 0.6812, 7256964, sf},
		{"Rohnert Park, CA", 66, 5, 4.016, 19050000, sf},
		{"West Linn, OR", 65, 5, 1.529, 16106683, sf},
		{"Veneta, OR", 84, 6, 0.4248, 3454018, sf},
		{"Oak Harbor, WA", 78, 5, 0.5, 11710360, sf},
		{"Glendale, AZ", 58, 10, 20.8, 15829355, sy},
		{"Manhattan, KS", 70, 5, 3.0, 3747214, sy},
		{"Berwyn, IL", 54, 5, 1.1, 1189901, sy},
		{"Cincinnati, OH", 61, 5, 21.0, 17957188, sy},
		{"Dunwoody, GA", 75, 5, 3.6, 22385181, sf},
		{"Salem, NH", 79.77, 5, 5.25, 2777119, sy},
	})
	// Not part of the mark: reports the rules left out, and why.
	run("LEFT OUT", []report{
		{"Payson, AZ (ride)", 61, 5, 3.75, 1739697, sy},
		{"Watertown, SD (ride)", 61, 5, 2.1, 3148757, sy},
		{"Federal Way, WA (ride)", 75, 5, 10.86, 4708440, sy},
		{"Tucker, GA (ride)", 71, 5, 3.65, 2698643, sy},
		{"Oviedo, FL (other PCI)", 76, 10, 1.3, 17975854, sf},
		{"Johnsburg, IL (partial)", 55, 5, 0.111, 6401763, sf},
		{"Rolling Hills Est. (part.)", 68.6, 5, 0.55, 5242000, sf},
		{"Palm Coast, FL (per year?)", 72, 5, 12.355, 7778334, sy},
		{"Greensboro, NC (press)", 61, 5, 16.0, 18300000, sy},
	})
	// Not part of the mark: the area comes from the Fresno Council of
	// Governments' 2025 memo, not from the city's own report.
	run("FRESNO COUNTY", []report{
		{"Coalinga, CA", 58, 10, 3.6, 10940289, sf},
		{"Kerman, CA", 71, 10, 2.86, 12152573, sf},
		{"Reedley, CA", 51, 10, 5.6, 19528938, sf},
		{"San Joaquin, CA", 34, 10, 0.64, 2836451, sf},
		{"Firebaugh, CA", 54, 10, 1.12, 4337338, sf},
		{"Fowler, CA", 63, 10, 2.15, 7883475, sf},
		{"Huron, CA", 46, 10, 0.7, 2324152, sf},
		{"Kingsburg, CA", 66, 10, 2.4, 9379632, sf},
		{"Orange Cove, CA", 34, 10, 2.0, 6207592, sf},
		{"Sanger, CA", 66, 10, 6.5, 17694229, sf},
		{"Selma, CA", 60, 10, 5.68, 16832112, sf},
	})
}

// TestHoldSteady_OwnPrices prices each network at the unit prices its own city
// publishes, which leaves the amount of work the model schedules as the main
// thing under test. It was run after TestHoldSteady_CityReports missed, to
// split price from work, so it has no mark and logs only. Each price is the
// city's median for local streets, in $/m², read by two readers; 5 stands in
// for the seal coat price Berwyn and Salem do not give. docs/validation.md §6
// has the result.
func TestHoldSteady_OwnPrices(t *testing.T) {
	const sf, sy = 0.09290304, 0.83612736
	var good, poor []float64
	for _, c := range []struct {
		name                       string
		pci                        float64
		years                      int
		published                  float64 // $M/yr
		area                       float64 // m²
		seal, overlay, reconstruct float64
	}{
		{"Veneta, OR", 84, 6, 0.4248, 3454018 * sf, 3.9, 23.3, 52.6},
		{"Salem, NH", 79.77, 5, 5.25, 2777119 * sy, 5, 40.7, 257.1},
		{"Oak Harbor, WA", 78, 5, 0.5, 11710360 * sf, 2.8, 14.3, 37.1},
		{"Dunwoody, GA", 75, 5, 3.6, 22385181 * sf, 4.3, 38.3, 53.8},
		{"Hermosa Beach, CA", 70, 10, 1.0, 6900000 * sf, 3.3, 21.6, 102.4},
		{"West Linn, OR", 65, 5, 1.529, 16106683 * sf, 5.9, 31.7, 203.3},
		{"Cincinnati, OH", 61, 5, 21.0, 17957188 * sy, 15.7, 53.8, 313.9},
		{"Berkeley, CA", 55, 5, 18.3, 3359791, 41.3, 148.3, 318.1},
		{"Berwyn, IL", 54, 5, 1.1, 1189901 * sy, 5, 32.3, 70.0},
	} {
		tiers := slices.Clone(DefaultCostTiers)
		for i, price := range []float64{c.seal, c.overlay, c.reconstruct} {
			tiers[i].CostPerSqM = price
		}
		cohorts := func() []Cohort { return CohortsFromInputs([]CohortInput{{"residential", c.area}}, c.pci, 0) }
		own := BreakEvenBudget(cohorts(), c.years, NewParams(0, tiers, DefaultTreatmentCycleYears, 1), StrategyWorstFirst) / (c.published * 1e6)
		def := BreakEvenBudget(cohorts(), c.years, NewParams(0, nil, DefaultTreatmentCycleYears, 1), StrategyWorstFirst) / (c.published * 1e6)
		t.Logf("%-18s PCI %2.0f: model over published %.2f at the default prices, %.2f at its own", c.name, c.pci, def, own)
		if c.pci >= 70 {
			good = append(good, own)
		} else {
			poor = append(poor, own)
		}
	}
	slices.Sort(good)
	slices.Sort(poor)
	t.Logf("at their own prices: median %.2f for PCI 70 and over (%d), %.2f below (%d)", median(good), len(good), median(poor), len(poor))
}
