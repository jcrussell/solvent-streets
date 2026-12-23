package checksite

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/jcrussell/solvent-streets/internal/config"
	"github.com/jcrussell/solvent-streets/internal/export"
	"github.com/jcrussell/solvent-streets/internal/stats"
)

// minBudgetCorpus is the fewest budgeted cities a site needs before
// checkBudgets compares one against the rest.
const minBudgetCorpus = 10

// highBudgetRatio and lowBudgetRatio bound a budget per m² of road against the
// site median. Budgets are lumpier than areas, so the band is wide: of the
// release site's 207 budgets (2026-12) 6 are above it and 7 below. The median
// falls little with city size ($1.70 per m² under 25,000 residents, $1.50 at
// 100,000 to 500,000), so cities are not banded by size.
const (
	highBudgetRatio = 3.0
	lowBudgetRatio  = 0.2
)

// maxBudgetAge is how many years before the current one a budget's last fiscal
// year may be.
const maxBudgetAge = 2

// cityBudget is one city's cited budget.
type cityBudget struct {
	label   string
	perSqM  float64
	funding export.FundingJSON
}

// checkBudgets WARNs on a cited budget that is unlike the rest of the site's,
// or old, or undated. A budget far above the median for the roads the city
// maintains usually pays for more than pavement, or for one large project; one
// far below it usually misses a fund. Nothing here can tell those from a city
// that really spends so, so it never FAILs: the source needs another look.
//
// A partial or one-off budget (grade C) is low by its own account, and is
// judged only against the upper bound. A forecast.json that cannot be read is
// skipped, since checkForecast fails it.
func (r *runner) checkBudgets(s *site) {
	budgets := siteBudgets(s)
	if len(budgets) == 0 {
		return
	}
	outliers := r.judgeBudgetSize(budgets)
	oldest := r.now().Year() - maxBudgetAge
	var old, undated []string
	for _, b := range budgets {
		switch years := b.funding.Years; {
		case len(years) == 0:
			undated = append(undated, b.label)
		case years[len(years)-1] < oldest:
			old = append(old, fmt.Sprintf("%s (FY%d)", b.label, years[len(years)-1]))
		}
	}
	if len(old) > 0 {
		r.warnf(chkBudgets, "%d budgets end before FY%d; look for a newer one: %s", len(old), oldest, strings.Join(old, ", "))
	}
	if len(undated) > 0 {
		r.warnf(chkBudgets, "%d budgets name no fiscal year (funding.years): %s", len(undated), strings.Join(undated, ", "))
	}
	switch {
	case outliers+len(old)+len(undated) > 0:
	case len(budgets) < minBudgetCorpus:
		r.passf(chkBudgets, "%d budgets are dated and recent; too few to compare with each other", len(budgets))
	default:
		r.passf(chkBudgets, "%d budgets are dated and recent, and none is far from the rest", len(budgets))
	}
}

// siteBudgets is every cited budget in the site, by label. A city that appears
// in several examples counts once, by the first that cites its budget.
func siteBudgets(s *site) []cityBudget {
	var out []cityBudget
	seen := make(map[string]bool)
	for _, d := range s.dataDirsWithLabel() {
		if seen[d.slug] {
			continue
		}
		var forecasts []export.ForecastExport
		data, err := os.ReadFile(filepath.Join(d.dir, export.ForecastFileName))
		if err != nil || json.Unmarshal(data, &forecasts) != nil {
			continue
		}
		for _, fc := range forecasts {
			if fc.CurrentBudget > 0 && fc.RoadsArea > 0 && fc.Funding != nil {
				out = append(out, cityBudget{d.label, fc.CurrentBudget / fc.RoadsArea, *fc.Funding})
				seen[d.slug] = true
			}
		}
	}
	slices.SortFunc(out, func(a, b cityBudget) int { return strings.Compare(a.label, b.label) })
	return out
}

// judgeBudgetSize WARNs on each budget outside the band around the site median
// and returns how many there were.
func (r *runner) judgeBudgetSize(budgets []cityBudget) int {
	if len(budgets) < minBudgetCorpus {
		return 0
	}
	vals := make([]float64, len(budgets))
	for i, b := range budgets {
		vals[i] = b.perSqM
	}
	slices.Sort(vals)
	med := stats.Median(vals)
	n := 0
	for _, b := range budgets {
		var how, why string
		switch ratio := b.perSqM / med; {
		case ratio > highBudgetRatio:
			how, why = fmt.Sprintf("%.1f times", ratio), "it may pay for more than pavement, or for one large project"
		case ratio < lowBudgetRatio && b.funding.Grade != config.BudgetGradeC:
			how, why = fmt.Sprintf("%.0f%% of", ratio*100), "it may miss a fund that also pays for paving"
		default:
			continue
		}
		n++
		r.warnf(chkBudgets, "%s: $%.2f per m² of road a year, %s the site median ($%.2f) — check the source: %s",
			b.label, b.perSqM, how, med, why)
	}
	return n
}
