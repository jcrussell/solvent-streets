package forecast

import (
	"fmt"
	"math"
	"slices"
	"testing"

	"github.com/jcrussell/solvent-streets/internal/stats"
)

// scoCity is a city of testdata/sco_backtest.json: the paving spending it
// reported to the California State Controller for FY2020 to FY2024, and its MTC
// condition before and after.
type scoCity struct {
	Slug       string           `json:"slug"`
	PCI2019    float64          `json:"pci_2019"`
	PCI2024    float64          `json:"pci_2024"`
	GrowthRate float64          `json:"growth_rate"`
	Spending   []float64        `json:"spending"`
	Cohorts    []BacktestCohort `json:"cohorts"`
}

// scoGateCities are the cities the worst-first response was fitted on
// (TestBacktest_BudgetedFiveYears), which cannot also check it.
var scoGateCities = []string{"berkeley-ca", "dublin-ca", "hayward-ca", "livermore-ca", "oakland-ca", "pleasanton-ca"}

// runSpending simulates cohorts under the status quo with a budget of its own
// each year and returns the last year's PCI.
func runSpending(cohorts []Cohort, spending []float64, p *Params) float64 {
	return runBudgets(cohorts, len(spending), p, func(year int, _ float64) float64 { return spending[year] })
}

// runBudgets is runSpending with each year's budget worked out from that
// year's hold-steady need.
func runBudgets(cohorts []Cohort, years int, p *Params, budgetFor func(year int, need float64) float64) float64 {
	r := simulateBudgets(Scenario{Strategy: StatusQuoStrategy}, cohorts, years, p, budgetFor)
	return r.Years[years-1].PCI
}

func loadSCOCities(t *testing.T, path string) []scoCity {
	t.Helper()
	var f struct {
		Cities []scoCity `json:"cities"`
	}
	readJSON(t, path, &f)
	return f.Cities
}

func (c scoCity) cohorts(pci float64) []Cohort {
	inputs := make([]CohortInput, len(c.Cohorts))
	for i, k := range c.Cohorts {
		inputs[i] = CohortInput(k)
	}
	return CohortsFromInputs(inputs, pci, 0)
}

// TestRunSpending_MatchesSimulate: a constant budget run year by year lands
// where one run at that budget does.
func TestRunSpending_MatchesSimulate(t *testing.T) {
	for _, c := range loadSCOCities(t, "testdata/sco_backtest.json") {
		p := NewParams(c.GrowthRate, nil, DefaultTreatmentCycleYears, 1)
		const pci, budget = 65, 3e6
		whole := Simulate(Scenario{Strategy: StrategyWorstFirst, AnnualBudget: budget}, c.cohorts(pci), BacktestYears, p)
		got := runSpending(c.cohorts(pci), slices.Repeat([]float64{budget}, BacktestYears), p)
		if want := whole.Years[BacktestYears-1].PCI; math.Abs(got-want) > 0.05 {
			t.Errorf("%s: year by year %.3f, one run %.3f", c.Slug, got, want)
		}
	}
}

// TestBacktest_ReportedSpending asks whether the model, given what each city
// spent, lands on its 2024 condition. The pass mark was fixed in
// solvent-streets-e5pa before any run.
func TestBacktest_ReportedSpending(t *testing.T) {
	var cities []scoCity
	var predicted []float64
	for _, c := range loadSCOCities(t, "testdata/sco_backtest.json") {
		got := runSpending(c.cohorts(c.PCI2019), c.Spending, NewParams(c.GrowthRate, nil, DefaultTreatmentCycleYears, 1))
		gate := slices.Contains(scoGateCities, c.Slug)
		t.Logf("%-22s 2019 %2.0f -> %5.1f, audited %2.0f, residual %+5.1f, in the fit: %v", c.Slug, c.PCI2019, got, c.PCI2024, got-c.PCI2024, gate)
		if !gate {
			cities, predicted = append(cities, c), append(predicted, got)
		}
	}
	s := scoreOf(cities, predicted)
	t.Log(s)
	if !s.passes() {
		t.Error("the backtest does not meet its pass mark (solvent-streets-e5pa)")
	}
}

// score is how predicted 2024 scores compare with the audited ones.
type score struct {
	n                                   int
	median, within, rho, rmse, noChange float64
}

func (s score) String() string {
	return fmt.Sprintf("%d cities: median residual %+.2f, within 6 PCI %.0f%%, Spearman %.2f, RMSE %.2f against %.2f for no change",
		s.n, s.median, 100*s.within, s.rho, s.rmse, s.noChange)
}

// passes is the mark fixed in solvent-streets-e5pa.
func (s score) passes() bool {
	return math.Abs(s.median) <= 3 && s.within >= 2.0/3 && s.rho >= 0.3 && s.rmse < s.noChange
}

func scoreOf(cities []scoCity, predicted []float64) score {
	var change, actual, resid []float64
	var sse, still, within float64
	n := float64(len(cities))
	for i, c := range cities {
		r, moved := predicted[i]-c.PCI2024, c.PCI2024-c.PCI2019
		change, actual, resid = append(change, predicted[i]-c.PCI2019), append(actual, moved), append(resid, r)
		sse += r * r
		still += moved * moved
		if math.Abs(r) <= 6 {
			within++
		}
	}
	slices.Sort(resid)
	return score{
		n: len(cities), median: stats.Median(resid), within: within / n,
		rho:  stats.Spearman(change, actual),
		rmse: math.Sqrt(sse / n), noChange: math.Sqrt(still / n),
	}
}
