package forecast

import (
	"cmp"
	"math"
	"reflect"
	"testing"
)

// solvencyCohorts builds a single road cohort for solvency tests. A high decay
// rate and low starting PCI keep the network firmly underfunded so the metrics
// have something to measure.
func solvencyCohorts(area, initialPCI, decay float64) []Cohort {
	return []Cohort{{
		Classification: "residential",
		Area:           area,
		DecayRate:      decay,
		InitialPCI:     initialPCI,
	}}
}

func TestTippingPointYear_DoNothingCrossesYearOne(t *testing.T) {
	cohorts := solvencyCohorts(100_000, 70, 0.08)
	p := NewParams(0.01, nil, 1, 1) // N=1: un-gated baseline (full network priced yearly)
	res := Simulate(Scenario{Strategy: StrategyDoNothing}, cohorts, 20, p)

	year, ok := TippingPointYear(res, 1)
	if !ok {
		t.Fatal("do-nothing scenario should be insolvent within the horizon")
	}
	if year != 1 {
		t.Fatalf("do-nothing defers the entire year-1 need, so insolvency year should be 1, got %d", year)
	}
}

func TestTippingPointYear_FullFundingNeverInsolvent(t *testing.T) {
	cohorts := solvencyCohorts(100_000, 70, 0.08)
	p := NewParams(0.01, nil, 1, 1) // N=1: un-gated baseline (full network priced yearly)
	res := Simulate(Scenario{FullFunding: true, Strategy: StrategyWorstFirst}, cohorts, 20, p)

	if year, ok := TippingPointYear(res, 1); ok {
		t.Fatalf("a fully funded network should stay solvent through the horizon, got insolvency year %d", year)
	}
}

func TestTippingPointYear_NoYears(t *testing.T) {
	if _, ok := TippingPointYear(ScenarioResult{}, 1); ok {
		t.Fatal("empty result should report not-ok")
	}
}

func TestBreakEvenBudget_HoldsNetworkSteady(t *testing.T) {
	cohorts := solvencyCohorts(100_000, 70, 0.08)
	years := 20
	p := NewParams(0.01, nil, 1, 1) // N=1: un-gated baseline (full network priced yearly)

	be := BreakEvenBudget(cohorts, years, p, StrategyWorstFirst)
	if be <= 0 {
		t.Fatalf("break-even should be positive for an underfunded network, got %g", be)
	}

	// year-1 need sets the relative tolerance the search targets.
	doNothing := Simulate(Scenario{Strategy: StrategyDoNothing}, cohorts, years, p)
	year1Need := doNothing.Years[0].AnnualNeed
	eps := breakEvenEpsilonFraction * year1Need

	finalAt := func(budget float64) float64 {
		r := Simulate(Scenario{AnnualBudget: budget, Strategy: StrategyWorstFirst}, cohorts, years, p)
		return r.Years[len(r.Years)-1].DeferredBacklog
	}

	if got := finalAt(be); got > eps {
		t.Fatalf("at break-even budget %g, final backlog %g should be <= eps %g", be, got, eps)
	}

	// Infimum check: a budget meaningfully below break-even must leave the
	// network insolvent (final backlog above tolerance). Step down by 5%.
	if got := finalAt(be * 0.95); got <= eps {
		t.Fatalf("break-even %g is not the infimum: 5%% less still holds steady (backlog %g <= eps %g)", be, got, eps)
	}
}

func TestBreakEvenBudget_ExceedsYearOneNeedForGrowingNetwork(t *testing.T) {
	// High decay + steady area growth makes later-year do-nothing need exceed
	// year-1 need, so the hold-steady budget must fund the peak — exceeding
	// year-1 need. This exercises the max-over-horizon upper bound (a year-1
	// upper bound would be provably too low here).
	cohorts := solvencyCohorts(100_000, 60, 0.12)
	years := 25
	p := NewParams(0.03, nil, 1, 1) // 3%/yr growth; N=1 un-gated baseline

	doNothing := Simulate(Scenario{Strategy: StrategyDoNothing}, cohorts, years, p)
	year1Need := doNothing.Years[0].AnnualNeed

	be := BreakEvenBudget(cohorts, years, p, StrategyWorstFirst)
	if be <= year1Need {
		t.Fatalf("for a high-decay growing network, break-even %g should exceed year-1 need %g", be, year1Need)
	}
}

func TestBreakEvenBudget_ZeroAreaReturnsZero(t *testing.T) {
	cohorts := solvencyCohorts(0, 70, 0.08)
	p := NewParams(0.01, nil, 1, 1) // N=1: un-gated baseline (full network priced yearly)
	if be := BreakEvenBudget(cohorts, 20, p, StrategyWorstFirst); be != 0 {
		t.Fatalf("zero-area network needs no funding, break-even should be 0, got %g", be)
	}
}

func TestBreakEvenBudget_ZeroYearsReturnsZero(t *testing.T) {
	cohorts := solvencyCohorts(100_000, 70, 0.08)
	p := NewParams(0.01, nil, 1, 1) // N=1: un-gated baseline (full network priced yearly)
	if be := BreakEvenBudget(cohorts, 0, p, StrategyWorstFirst); be != 0 {
		t.Fatalf("zero-horizon break-even should be 0, got %g", be)
	}
}

func TestFundingGap(t *testing.T) {
	if g := FundingGap(150, 100); g != 0.5 {
		t.Fatalf("expected gap 0.5, got %g", g)
	}
	if g := FundingGap(80, 100); g != -0.2 {
		t.Fatalf("over-funded city should have negative gap -0.2, got %g", g)
	}
	if g := FundingGap(150, 0); g != 0 {
		t.Fatalf("undefined gap (no current budget) should be 0, got %g", g)
	}
}

// Tiers where worse pavement is cheaper, on a growing network: a funded year
// can need more than any do-nothing year, so the do-nothing peak is not enough
// and the search must look past it.
func TestBreakEvenBudget_HoldsSteadyWhenBetterPavementCostsMore(t *testing.T) {
	inverted := []CostTier{
		{MinPCI: 70, MaxPCI: 101, CostPerSqM: 60, Label: "best"},
		{MinPCI: 40, MaxPCI: 70, CostPerSqM: 50, Label: "middle"},
		{MinPCI: 0, MaxPCI: 40, CostPerSqM: 20, Label: "worst"},
	}
	cohorts := solvencyCohorts(1_000_000, 75, 0.04)
	const years = 30
	for _, growth := range []float64{0, 0.005, 0.01, 0.04} {
		p := NewParams(growth, inverted, 0, 1)
		be := BreakEvenBudget(cohorts, years, p, StrategyWorstFirst)
		run := Simulate(Scenario{AnnualBudget: be, Strategy: StrategyWorstFirst}, cohorts, years, p)
		backlog := run.Years[years-1].DeferredBacklog
		if limit := breakEvenEpsilonFraction * run.Years[0].AnnualNeed; backlog > limit*1.001 {
			t.Errorf("growth %v: at the hold-steady budget %.0f the final backlog is %.0f, want at most %.0f", growth, be, backlog, limit)
		}
	}
}

// TestExcessInflation: when prices outrun the budget, the same first-year
// budget buys less each year, so it holds less and costs more to hold steady.
// Full funding and the year-1 figures do not move.
func TestExcessInflation(t *testing.T) {
	const years = 30
	cohorts := cycleCohorts(70, 0.05)
	params := func(gap float64) *Params {
		p := NewParams(0, nil, 0, 1)
		p.ExcessInflation = gap
		return p
	}
	level := params(0)
	hold := BreakEvenBudget(cohorts, years, level, StatusQuoStrategy)
	base := CurrentBudgetRun(hold/2, cohorts, years, level)

	for _, tt := range []struct {
		name  string
		gap   float64
		worse int // the direction the gap moves costs and backlog
	}{
		{"prices outrun the budget", 0.03, 1},
		{"budget outruns prices", -0.03, -1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			p := params(tt.gap)
			gapHold := BreakEvenBudget(cohorts, years, p, StatusQuoStrategy)
			if cmp.Compare(gapHold, hold) != tt.worse {
				t.Errorf("hold-steady budget %.0f against %.0f with no gap", gapHold, hold)
			}
			run := CurrentBudgetRun(gapHold, cohorts, years, p)
			if left, limit := run.Years[years-1].DeferredBacklog, breakEvenEpsilonFraction*run.Years[0].AnnualNeed; left > limit {
				t.Errorf("the hold-steady budget leaves a backlog of %.0f, over %.0f", left, limit)
			}
			half := CurrentBudgetRun(hold/2, cohorts, years, p)
			if half.Years[0].AnnualSpend != base.Years[0].AnnualSpend {
				t.Errorf("year 1 spend %.0f, want %.0f", half.Years[0].AnnualSpend, base.Years[0].AnnualSpend)
			}
			want := base.Years[1].AnnualSpend / (1 + tt.gap)
			if got := half.Years[1].AnnualSpend; math.Abs(got-want) > 1e-6*want {
				t.Errorf("year 2 spend %.2f at today's prices, want %.2f", got, want)
			}
			if got := cmp.Compare(half.Years[years-1].DeferredBacklog, base.Years[years-1].DeferredBacklog); got != tt.worse {
				t.Errorf("final backlog compares %d with no gap's, want %d", got, tt.worse)
			}
			full := Scenario{Strategy: StatusQuoStrategy, FullFunding: true}
			if !reflect.DeepEqual(Simulate(full, cohorts, years, p), Simulate(full, cohorts, years, level)) {
				t.Error("full funding moved with the gap")
			}
		})
	}
}
