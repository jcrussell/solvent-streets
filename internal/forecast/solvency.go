package forecast

import "slices"

// breakEvenEpsilonFraction is the solvency tolerance for break-even search,
// expressed as a fraction of year-1 network need. Backlog spans $M to $B
// across cities, so the threshold must be relative, not an absolute dollar
// amount. A budget whose final DeferredBacklog falls below this fraction of
// year-1 need is treated as "holds the network steady."
const breakEvenEpsilonFraction = 1e-3

// breakEvenRelTol bounds the bisection: it stops once the search interval
// narrows below this fraction of the (provably sufficient) upper bound.
const breakEvenRelTol = 1e-4

// TippingPointYear reports the first forecast year in which the cumulative
// DeferredBacklog reaches one full treatment cycle of deferred work — i.e. the
// city has deferred an entire network's worth of treatment. With the
// treatment-cycle gating in Simulate, AnnualNeed is one cycle-slice (~1/N of the
// full network), so the threshold is cycleYears * year-1 need, which restores
// the full-network dollar figure but is *reachable* because backlog accrues
// against the small annual slice rather than tripping on the whole network in
// year 1. Because DeferredBacklog is a monotonically non-decreasing accumulator
// (scenario.go), once crossed it never recovers, so this is the civic
// "unrecoverable" threshold.
//
// A do-nothing network defers a full slice every year and crosses at ~cycleYears
// (not year 1, as in the pre-gating model that saturated Finding D). A city
// funding fraction f of each slice defers (1-f) per year and crosses at
// ~cycleYears/(1-f), so well-funded cities return ok=false ("solvent through
// horizon") and the metric discriminates among the genuinely underfunded.
// Cities near or above break-even rely on funding_gap as the primary metric
// (FundingGap), by design.
//
// year is 1-based (matching ScenarioYear.Year). ok is false when the backlog
// never reaches the threshold within the horizon or when the result has no years
// / a non-positive year-1 need. Note the three-way interaction between cycleYears,
// f, and the forecast horizon: a long cycle on a short horizon can push every
// city to ok=false. Callers should run this on a current-budget, worst-first
// scenario and pass the same cycleYears used to build the run's Params.
func TippingPointYear(result ScenarioResult, cycleYears float64) (year int, ok bool) {
	if len(result.Years) == 0 {
		return 0, false
	}
	threshold := TippingPointThreshold(result.Years[0].AnnualNeed, cycleYears)
	if threshold <= 0 {
		return 0, false
	}
	for _, y := range result.Years {
		if y.DeferredBacklog >= threshold {
			return y.Year, true
		}
	}
	return 0, false
}

// TippingPointThreshold is the cumulative deferred backlog at which a network is
// insolvent: one full treatment cycle of year-1 need. It is the one definition
// shared by TippingPointYear (the Financials headline and the Play projection)
// and the live game's loss condition (internal/game).
func TippingPointThreshold(year1Need, cycleYears float64) float64 {
	return year1Need * ResolveCycleYears(cycleYears)
}

// BreakEvenBudget returns the smallest constant annual budget whose final
// DeferredBacklog falls to within breakEvenEpsilonFraction of year-1 need —
// the "hold the network steady" budget. With Simulate's treatment-cycle gating
// (annual need = full-network cost / N), this is the budget to fund the network's
// annually-scheduled treatment slice, i.e. to keep pace with the cycle. Because
// gating is a pure 1/N rescaling in dollar-space that leaves the PCI trajectory
// identical, break_even scales exactly: break_even(N) == break_even(1) / N (up to
// bisection tolerance). A 1-year cycle reproduces the legacy full-network number.
//
// Final backlog is monotone non-increasing in budget (more budget -> higher
// maintained PCI -> lower future need -> less cumulative backlog; the surplus
// branch in applyCohortSpend only pushes it further down), so the budgets
// achieving the tolerance form an upper interval and we bisect for its
// infimum. The upper bound starts at the peak do-nothing annual need over the
// horizon (not year-1 need, which break-even exceeds for high-decay / growing
// networks). With the default tiers that is sufficient: maintained pavement is
// cheaper to treat, so a funded year's need never exceeds the do-nothing need
// for that year, and funding the peak leaves no backlog. Custom tiers where
// better pavement costs more can break that on a growing network, so the bound
// is checked and doubled until it holds.
//
// Returns 0 when there is no need to fund (zero years, zero area, or a
// network that already holds steady at $0).
//
// Caveat: bisection requires final backlog to be monotone non-increasing in
// budget. This holds for StrategyWorstFirst with the default (monotone) cost
// tiers — the only configuration the export uses. It is NOT guaranteed for
// StrategyPreventiveFirst (its higher efficiency bends the partial-funding curve
// and scales the surplus response in applyCohortSpend; monotonicity of final
// backlog in budget has not been verified for it) nor for a
// pathological custom cost_tiers curve; either can make bisection land off the
// true infimum. Pass worst-first unless you have verified monotonicity for
// your inputs. Documented in the methodology.
func BreakEvenBudget(cohorts []Cohort, years int, p *Params, strategy Strategy) float64 {
	if years <= 0 {
		return 0
	}
	doNothing := Simulate(Scenario{Strategy: StrategyDoNothing}, cohorts, years, p)
	if len(doNothing.Years) == 0 {
		return 0
	}
	upper := 0.0
	for _, y := range doNothing.Years {
		if y.AnnualNeed > upper {
			upper = y.AnnualNeed
		}
	}
	if upper <= 0 {
		// Zero-area / no-need network: nothing to fund.
		return 0
	}
	eps := breakEvenEpsilonFraction * doNothing.Years[0].AnnualNeed

	final := func(budget float64) float64 {
		r := Simulate(Scenario{AnnualBudget: budget, Strategy: strategy}, cohorts, years, p)
		return r.Years[len(r.Years)-1].DeferredBacklog
	}

	// If $0 already holds steady there is nothing to fund.
	if final(0) <= eps {
		return 0
	}

	// Invariant: final(lo) > eps, final(hi) <= eps. lo=0 satisfies the first
	// (checked above); doubling hi satisfies the second, since a budget past
	// every year's need leaves no backlog. The cap only bounds the loop.
	lo, hi := 0.0, upper
	for range 32 {
		if final(hi) <= eps {
			break
		}
		lo, hi = hi, 2*hi
	}
	tol := upper * breakEvenRelTol
	for hi-lo > tol {
		mid := lo + (hi-lo)/2
		if final(mid) <= eps {
			hi = mid
		} else {
			lo = mid
		}
	}
	return hi
}

// MaxScoredCoverage is the largest multiple of its hold-steady cost a city's
// budget is scored at. No city plausibly spends three times what its streets
// need: a figure past it prices streets the forecast does not (private ones,
// or a neighbor's), or work beyond pavement. So past it the budget is shown
// as dollars, never as a share of the cost.
const MaxScoredCoverage = 3

// FundingGap returns (breakEven - current) / current — the share by which the
// hold-steady budget exceeds today's budget. This is the primary discriminating
// leaderboard metric. Negative when the city is over-funded (break-even below
// current budget); not clamped, so an over-funded city ranks below an
// underfunded one. Returns 0 when current is non-positive (gap undefined
// without a configured budget).
func FundingGap(breakEven, current float64) float64 {
	if current <= 0 {
		return 0
	}
	return (breakEven - current) / current
}

// BreakEvenScale is the CostScale that brings cohorts' break-even budget up
// to holdPCI, the city's own published cost of holding its average PCI: 1 when
// the modeled budget is already at least that, or nothing is published.
// Keeping the backlog from growing should cost no less than keeping the
// average level, so a published figure above the modeled one says the model
// prices this city too low. One below it says nothing against the model.
// Scaling every dollar of its streets together keeps the rest of the forecast
// in step with the budget.
func BreakEvenScale(holdPCI float64, cohorts []Cohort, years int, p *Params) float64 {
	if holdPCI <= 0 {
		return 1
	}
	modeled := BreakEvenBudget(cohorts, years, p, StatusQuoStrategy)
	if modeled <= 0 {
		return 1
	}
	return max(1, holdPCI/modeled)
}

// Solvency is how a city's street budget stands against the cost of holding
// its streets steady.
type Solvency struct {
	// BreakEvenBudget is the hold-steady budget (BreakEvenBudget).
	BreakEvenBudget float64
	// CurrentRun is the forecast at the current budget. It, TippingPointYear
	// and FundingGap are nil without a budget, or with no pavement to spend it
	// on.
	CurrentRun *ScenarioResult
	// TippingPointYear is also nil when the city does not reach it within the
	// horizon.
	TippingPointYear *int
	FundingGap       *float64
}

// NewSolvency is the Solvency of cohorts under budget, 0 for a city with none
// on file. Every surface that states a city's solvency takes it from here.
func NewSolvency(budget float64, cohorts []Cohort, years int, p *Params) Solvency {
	sv := Solvency{BreakEvenBudget: BreakEvenBudget(cohorts, years, p, StatusQuoStrategy)}
	// A class can be stored with no area (every road in it unpaved), so the
	// test is on the area, not on having classes.
	paved := slices.ContainsFunc(cohorts, func(c Cohort) bool { return c.Area > 0 })
	if budget <= 0 || !paved {
		return sv
	}
	run := CurrentBudgetRun(budget, cohorts, years, p)
	sv.CurrentRun = &run
	if yr, ok := TippingPointYear(run, p.CycleYears); ok {
		sv.TippingPointYear = &yr
	}
	gap := FundingGap(sv.BreakEvenBudget, budget)
	sv.FundingGap = &gap
	return sv
}

// CurrentBudgetRun simulates cohorts at the city's current annual budget: the
// status quo the solvency figures describe.
func CurrentBudgetRun(budget float64, cohorts []Cohort, years int, p *Params) ScenarioResult {
	return Simulate(Scenario{Name: "current-budget", Label: "Current Budget", AnnualBudget: budget, Strategy: StatusQuoStrategy}, cohorts, years, p)
}
