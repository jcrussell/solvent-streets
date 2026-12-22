package forecast

import (
	"encoding/json"
	"math"
	"os"
	"testing"
)

// TestConditionSpread_AgainstOaklandSurvey checks the assumed condition spread
// against a measured one: Oakland's 2024 survey, by segment. At the survey's
// own mean PCI, the hold-steady budget over the assumed spread must stay within
// a tenth of the budget over the surveyed conditions, and closer than pricing
// every street at the mean. docs/validation.md §4 quotes the figures logged.
func TestConditionSpread_AgainstOaklandSurvey(t *testing.T) {
	b, err := os.ReadFile("testdata/oakland_condition_2024.json")
	if err != nil {
		t.Fatal(err)
	}
	var survey struct {
		Area map[string]map[int]float64 `json:"area_m2_by_pci"`
	}
	if err := json.Unmarshal(b, &survey); err != nil {
		t.Fatal(err)
	}
	var measured, atMean []Cohort
	var area, pciArea float64
	for class, byPCI := range survey.Area {
		var classArea float64
		for pci, a := range byPCI {
			measured = append(measured, Cohort{Classification: class, Area: a, DecayRate: ClassDecayRate(class, 0), InitialPCI: float64(pci)})
			classArea += a
			pciArea += a * float64(pci)
		}
		atMean = append(atMean, Cohort{Classification: class, Area: classArea, DecayRate: ClassDecayRate(class, 0)})
		area += classArea
	}
	mean := pciArea / area
	for i := range atMean {
		atMean[i].InitialPCI = mean
	}

	p := NewParams(0, nil, 0, 1)
	perArea := func(cohorts []Cohort) float64 { return BreakEvenBudget(cohorts, 30, p, StrategyWorstFirst) / area }
	want, spread, flat := perArea(measured), perArea(applyConditionSpread(atMean)), perArea(atMean)
	t.Logf("mean PCI %.1f: hold steady $%.2f/m² surveyed, $%.2f assumed spread (%+.0f%%), $%.2f at the mean (%+.0f%%)",
		mean, want, spread, 100*(spread/want-1), flat, 100*(flat/want-1))
	if off := math.Abs(spread/want - 1); off > 0.10 {
		t.Errorf("the assumed spread is %.0f%% off the surveyed one, want within 10%%", 100*off)
	}
	if math.Abs(flat-want) <= math.Abs(spread-want) {
		t.Errorf("the spread ($%.2f) is no closer to the survey ($%.2f) than the plain mean ($%.2f)", spread, want, flat)
	}
}
