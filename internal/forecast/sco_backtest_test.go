package forecast

import (
	"encoding/json"
	"math"
	"os"
	"slices"
	"testing"
)

// scoCity is a city of testdata/sco_backtest.json: the paving spending it
// reported to the California State Controller for FY2020 to FY2024, and its MTC
// condition before and after. PCI2019 is nil until MTC's 2019 table is in hand.
type scoCity struct {
	Slug       string           `json:"slug"`
	PCI2019    *float64         `json:"pci_2019"`
	PCI2024    float64          `json:"pci_2024"`
	GrowthRate float64          `json:"growth_rate"`
	Spending   []float64        `json:"spending"`
	Cohorts    []BacktestCohort `json:"cohorts"`
}

// scoGateCities are the cities the worst-first response was fitted on
// (TestBacktest_BudgetedFiveYears), which cannot also check it.
var scoGateCities = []string{"berkeley-ca", "dublin-ca", "hayward-ca", "livermore-ca", "oakland-ca", "pleasanton-ca"}

// runSpending simulates cohorts worst-first with a budget of its own each year
// and returns the last year's PCI. Simulate takes one budget, so each year is a
// run of its own from the state the last one left.
func runSpending(cohorts []Cohort, spending []float64, p *Params) float64 {
	pci := blendCohorts(cohorts)
	for _, budget := range spending {
		r := Simulate(Scenario{Strategy: StrategyWorstFirst, AnnualBudget: budget}, cohorts, 1, p)
		pci = r.Years[0].PCI
		next := slices.Clone(cohorts)
		for i, f := range r.FinalCohorts {
			next[i].InitialPCI = f.EndPCI
			next[i].Area = f.Area
		}
		cohorts = next
	}
	return pci
}

func blendCohorts(cohorts []Cohort) float64 {
	var sum, area float64
	for _, c := range cohorts {
		sum += c.InitialPCI * c.Area
		area += c.Area
	}
	return sum / area
}

func loadSCOBacktest(t *testing.T) []scoCity {
	t.Helper()
	raw, err := os.ReadFile("testdata/sco_backtest.json")
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		Cities []scoCity `json:"cities"`
	}
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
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
	for _, c := range loadSCOBacktest(t) {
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
	var predicted, actual, resid []float64
	var sse, still float64
	for _, c := range loadSCOBacktest(t) {
		if c.PCI2019 == nil {
			t.Skip("sco_backtest.json has no 2019 PCI yet (solvent-streets-e5pa)")
		}
		got := runSpending(c.cohorts(*c.PCI2019), c.Spending, NewParams(c.GrowthRate, nil, DefaultTreatmentCycleYears, 1))
		r := got - c.PCI2024
		gate := slices.Contains(scoGateCities, c.Slug)
		t.Logf("%-22s 2019 %2.0f -> %5.1f, audited %2.0f, residual %+5.1f, in the fit: %v", c.Slug, *c.PCI2019, got, c.PCI2024, r, gate)
		if gate {
			continue
		}
		predicted, actual = append(predicted, got-*c.PCI2019), append(actual, c.PCI2024-*c.PCI2019)
		resid = append(resid, r)
		sse += r * r
		still += (c.PCI2024 - *c.PCI2019) * (c.PCI2024 - *c.PCI2019)
	}
	n := float64(len(resid))
	within := 0.0
	for _, r := range resid {
		if math.Abs(r) <= 6 {
			within++
		}
	}
	slices.Sort(resid)
	mid := (resid[(len(resid)-1)/2] + resid[len(resid)/2]) / 2
	rho := pearson(ranks(predicted), ranks(actual))
	rmse, noChange := math.Sqrt(sse/n), math.Sqrt(still/n)
	t.Logf("%d cities: median residual %+.2f, within 6 PCI %.0f%%, Spearman %.2f, RMSE %.2f against %.2f for no change",
		len(resid), mid, 100*within/n, rho, rmse, noChange)
	if math.Abs(mid) > 3 || within/n < 2.0/3 || rho < 0.3 || rmse >= noChange {
		t.Error("the backtest does not meet its pass mark (solvent-streets-e5pa)")
	}
}

// ranks are the 1-based ranks of v, ties sharing their mean.
func ranks(v []float64) []float64 {
	out := make([]float64, len(v))
	for i, x := range v {
		below, same := 0, 0
		for _, y := range v {
			if y < x {
				below++
			} else if y == x {
				same++
			}
		}
		out[i] = float64(below) + float64(same+1)/2
	}
	return out
}

func pearson(a, b []float64) float64 {
	var ma, mb float64
	for i := range a {
		ma += a[i] / float64(len(a))
		mb += b[i] / float64(len(b))
	}
	var ab, aa, bb float64
	for i := range a {
		ab += (a[i] - ma) * (b[i] - mb)
		aa += (a[i] - ma) * (a[i] - ma)
		bb += (b[i] - mb) * (b[i] - mb)
	}
	return ab / math.Sqrt(aa*bb)
}
