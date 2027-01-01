package forecast

// BudgetedBacktest is the budgeted five-year backtest of docs/validation.md
// ("Budgeted backtest"): Bay Area cities with a cited roads budget, their MTC
// PCI in 2019 and 2024, and their city-maintained road classes from a compute
// of examples/bay-area-ca. Its committed copy is
// testdata/mtc_budgeted_backtest.json, which TestBacktest_BudgetedFiveYears
// gates and TestIntegration_BacktestCohorts checks against a computed
// database (and rewrites with -update). The file's _comment is not a field:
// a rewrite carries it over as it is (corpustest.Golden).
type BudgetedBacktest struct {
	Cities []BacktestCity `json:"cities"`
}

// BacktestCity is one city of a BudgetedBacktest.
type BacktestCity struct {
	Slug          string           `json:"slug"`
	PCI2019       float64          `json:"pci_2019"`
	PCI2024       float64          `json:"pci_2024"`
	CurrentBudget float64          `json:"current_budget"`
	GrowthRate    float64          `json:"growth_rate"`
	Cohorts       []BacktestCohort `json:"cohorts"`
}

// BacktestCohort is one road class of a BacktestCity and its area in m².
type BacktestCohort struct {
	Classification string  `json:"classification"`
	Area           float64 `json:"area"`
}

// BacktestYears is the backtest's horizon: 2019 to 2024.
const BacktestYears = 5

// backtestCohorts are the cohorts of a backtest city at a starting PCI, at the
// default decay rates.
func backtestCohorts(stored []BacktestCohort, initialPCI float64) []Cohort {
	inputs := make([]CohortInput, len(stored))
	for i, k := range stored {
		inputs[i] = CohortInput{Classification: k.Classification, Area: k.Area}
	}
	return CohortsFromInputs(inputs, initialPCI, 0)
}

// Run simulates c worst-first at its cited budget for BacktestYears from its
// 2019 PCI, as the dashboard's "Today's budget" line runs it, and doing
// nothing over the same years. It returns the final year's PCI of each.
// Default cost tiers, cost multiplier 1, the default treatment cycle.
func (c BacktestCity) Run() (budgeted, doNothing float64) {
	cohorts := backtestCohorts(c.Cohorts, c.PCI2019)
	p := NewParams(c.GrowthRate, nil, DefaultTreatmentCycleYears, 1)
	r := Simulate(Scenario{Strategy: StatusQuoStrategy, AnnualBudget: c.CurrentBudget}, cohorts, BacktestYears, p)
	dn := Simulate(Scenario{Strategy: StrategyDoNothing}, cohorts, BacktestYears, p)
	return r.Years[BacktestYears-1].PCI, dn.Years[BacktestYears-1].PCI
}
