package forecast

import "testing"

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
