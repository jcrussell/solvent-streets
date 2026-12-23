package checksite

import (
	"fmt"
	"path/filepath"
	"testing"

	"github.com/jcrussell/solvent-streets/internal/config"
	"github.com/jcrussell/solvent-streets/internal/export"
)

// writeBudget gives a city's roads a budget of perSqM dollars a year per m².
func writeBudget(t *testing.T, dir, slug string, perSqM float64, funding export.FundingJSON) {
	t.Helper()
	const area = 1000
	writeJSONFile(t, filepath.Join(dir, "budget-ca", "cities", slug, "data", "forecast.json"), []map[string]any{{
		"resource_type": "roads", "roads_area": area, "current_budget": perSqM * area, "funding": funding,
	}})
}

// budgetSite is a site of n cities that each spend $2 per m² under a dated
// grade A budget.
func budgetSite(t *testing.T, n int) string {
	t.Helper()
	dir := buildValidSite(t)
	for i := range n {
		slug := fmt.Sprintf("city-%02d", i)
		addMultiCityExample(t, dir, "budget-ca", slug, 20000, 0.2)
		writeBudget(t, dir, slug, 2, export.FundingJSON{Grade: config.BudgetGradeA, Years: []int{2025}})
	}
	return dir
}

func TestCheckSite_BudgetFarFromTheRestWarns(t *testing.T) {
	dated := func(g config.BudgetGrade) export.FundingJSON {
		return export.FundingJSON{Grade: g, Years: []int{2025}}
	}
	dir := budgetSite(t, 12)
	writeBudget(t, dir, "city-00", 6.2, dated(config.BudgetGradeB))  // over 3 times
	writeBudget(t, dir, "city-01", 5.8, dated(config.BudgetGradeB))  // under it
	writeBudget(t, dir, "city-02", 0.3, dated(config.BudgetGradeA))  // 15%
	writeBudget(t, dir, "city-03", 0.3, dated(config.BudgetGradeC))  // a lower bound by its own account
	writeBudget(t, dir, "city-04", 0.42, dated(config.BudgetGradeA)) // 21%

	out, err := run(t, dir, false)
	if err != nil {
		t.Fatalf("an odd budget warns, it does not fail: %v\n%s", err, out)
	}
	if len(find(out, "WARN", chkBudgets, "budget-ca/city-00", "$6.20", "3.1 times")) != 1 {
		t.Errorf("no warning for the high budget:\n%s", out)
	}
	if len(find(out, "WARN", chkBudgets, "budget-ca/city-02", "$0.30", "15% of")) != 1 {
		t.Errorf("no warning for the low budget:\n%s", out)
	}
	if got := find(out, "WARN", chkBudgets); len(got) != 2 {
		t.Errorf("got %d budget warnings, want 2: %+v", len(got), got)
	}
}

// With few budgets there is no meaningful median to judge one against.
func TestCheckSite_BudgetsOfASmallSiteAreNotRanked(t *testing.T) {
	dir := budgetSite(t, 5)
	writeBudget(t, dir, "city-00", 100, export.FundingJSON{Grade: config.BudgetGradeA, Years: []int{2025}})
	out, _ := run(t, dir, false)
	if got := find(out, "WARN", chkBudgets); len(got) != 0 {
		t.Errorf("a five-city site was judged against its median: %+v", got)
	}
	if got := find(out, "PASS", chkBudgets, "too few to compare"); len(got) != 1 {
		t.Errorf("the pass does not say the budgets were not compared:\n%s", out)
	}
}

// A city exported twice is judged by the copy that cites its budget.
func TestCheckSite_BudgetFoundBehindAnUncitedCopy(t *testing.T) {
	dir := budgetSite(t, 5)
	addMultiCityExample(t, dir, "another-ca", "city-00", 20000, 0.2)
	writeBudget(t, dir, "city-00", 2, export.FundingJSON{Grade: config.BudgetGradeA, Years: []int{2019}})
	out, _ := run(t, dir, false)
	if got := find(out, "WARN", chkBudgets, "budget-ca/city-00", "FY2019"); len(got) != 1 {
		t.Errorf("no warning for the old budget:\n%s", out)
	}
}

// The clock is testNow, in 2026.
func TestCheckSite_OldAndUndatedBudgetsWarn(t *testing.T) {
	dir := budgetSite(t, 5)
	for slug, years := range map[string][]int{
		"city-00": {2023}, "city-01": {2024}, "city-02": {2015, 2023}, "city-03": {2015, 2024}, "city-04": nil,
	} {
		writeBudget(t, dir, slug, 2, export.FundingJSON{Grade: config.BudgetGradeA, Years: years})
	}
	out, _ := run(t, dir, false)
	old := find(out, "WARN", chkBudgets, "FY2024", "budget-ca/city-00", "budget-ca/city-02")
	undated := find(out, "WARN", chkBudgets, "budget-ca/city-04")
	if len(old) != 1 || len(undated) != 1 {
		t.Errorf("want one warning for the old budgets and one for the undated:\n%s", out)
	}
	for _, recent := range []string{"budget-ca/city-01", "budget-ca/city-03"} {
		if got := find(out, "WARN", chkBudgets, recent); len(got) != 0 {
			t.Errorf("%s runs to FY2024 and was warned: %+v", recent, got)
		}
	}
}

func TestCheckSite_OrdinaryBudgetsPass(t *testing.T) {
	out, _ := run(t, budgetSite(t, 12), false)
	if len(find(out, "PASS", chkBudgets, "12 budgets")) != 1 || len(find(out, "WARN", chkBudgets)) != 0 {
		t.Errorf("twelve like, recent budgets did not pass:\n%s", out)
	}
}
