package forecast

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"strings"

	"github.com/jcrussell/solvent-streets/internal/stats"
)

// Strategy determines how maintenance budget is allocated. In JSON it is its
// snake_case name ("worst_first"); see MarshalText and UnmarshalJSON.
type Strategy int

const (
	StrategyDoNothing       Strategy = iota
	StrategyWorstFirst               // prioritize lowest-PCI segments (reconstruction first)
	StrategyPreventiveFirst          // prioritize highest-PCI segments (preventive first)
)

// strategyNames are the strategies' names, indexed by Strategy.
var strategyNames = [...]string{
	StrategyDoNothing:       "do_nothing",
	StrategyWorstFirst:      "worst_first",
	StrategyPreventiveFirst: "preventive_first",
}

func (s Strategy) String() string {
	if s >= 0 && int(s) < len(strategyNames) {
		return strategyNames[s]
	}
	return fmt.Sprintf("strategy(%d)", int(s))
}

// ParseStrategy converts a strategy name to a Strategy. It takes the
// snake_case name, and also the kebab-case ("worst-first") and run-together
// ("worstfirst") spellings, in any case.
func ParseStrategy(s string) (Strategy, error) {
	key := strings.ToLower(strings.TrimSpace(s))
	key = strings.ReplaceAll(key, "-", "_")
	for i, name := range strategyNames {
		if key == name || key == strings.ReplaceAll(name, "_", "") {
			return Strategy(i), nil
		}
	}
	return 0, fmt.Errorf("unknown strategy %q", s)
}

// MarshalText writes the strategy's name.
func (s Strategy) MarshalText() ([]byte, error) {
	if s < 0 || int(s) >= len(strategyNames) {
		return nil, fmt.Errorf("unknown strategy %d", int(s))
	}
	return []byte(strategyNames[s]), nil
}

// UnmarshalText reads any spelling ParseStrategy takes.
func (s *Strategy) UnmarshalText(b []byte) error {
	v, err := ParseStrategy(string(b))
	if err != nil {
		return err
	}
	*s = v
	return nil
}

// UnmarshalJSON reads a strategy name, or its integer form (0 do-nothing,
// 1 worst-first, 2 preventive-first).
// Any other value is an unknown strategy.
func (s *Strategy) UnmarshalJSON(b []byte) error {
	var name string
	if err := json.Unmarshal(b, &name); err == nil {
		return s.UnmarshalText([]byte(name))
	}
	var n int
	if err := json.Unmarshal(b, &n); err != nil || n < 0 || n >= len(strategyNames) {
		return fmt.Errorf("unknown strategy %s", bytes.TrimSpace(b))
	}
	*s = Strategy(n)
	return nil
}

// Scenario describes a maintenance funding scenario.
type Scenario struct {
	Name  string `json:"name"`
	Label string `json:"label"`
	// AnnualBudget is the yearly spend. It does not apply to a do-nothing or
	// full-funding scenario, and MarshalJSON omits it there.
	AnnualBudget float64  `json:"annual_budget"`
	FullFunding  bool     `json:"full_funding,omitempty"`
	Strategy     Strategy `json:"strategy"`
}

// MarshalJSON writes the scenario, leaving annual_budget out where it does
// not apply (a do-nothing or full-funding scenario).
func (s Scenario) MarshalJSON() ([]byte, error) {
	var budget *float64
	if s.Strategy != StrategyDoNothing && !s.FullFunding {
		budget = &s.AnnualBudget
	}
	return json.Marshal(struct {
		Name         string   `json:"name"`
		Label        string   `json:"label"`
		AnnualBudget *float64 `json:"annual_budget,omitempty"`
		FullFunding  bool     `json:"full_funding,omitempty"`
		Strategy     Strategy `json:"strategy"`
	}{s.Name, s.Label, budget, s.FullFunding, s.Strategy})
}

// ScenarioYear holds the projected state for a single year within a scenario.
type ScenarioYear struct {
	Year            int     `json:"year"`
	PCI             float64 `json:"pci"`
	Area            float64 `json:"area"`
	AnnualNeed      float64 `json:"annual_need"`
	AnnualSpend     float64 `json:"annual_spend"`
	DeferredBacklog float64 `json:"deferred_backlog"`
	CostTier        string  `json:"cost_tier"`
	// NeedByTier splits AnnualNeed by the cost tier of each cohort's own
	// condition, in tier order, leaving out tiers with no need. CostTier is
	// the tier of the network's average, which a spread of conditions
	// straddles.
	NeedByTier []TierNeed `json:"need_by_tier,omitempty"`
	// Materials is the asphalt the year's spending lays. Set by
	// WithMaterials; nil from Simulate.
	Materials *MaterialQuantities `json:"materials,omitempty"`
	// MaterialsByTier splits Materials' mix by material tier
	// (MaterialTierForPCI), in tier order, leaving out tiers that laid none.
	// A material tier need not share a name or band with CostTier when the
	// city's cost tiers are its own. Set with Materials.
	MaterialsByTier []TierMix `json:"materials_by_tier,omitempty"`

	// treated is the area the year's spending treated, per cohort, at the
	// condition it was treated in: what WithMaterials prices.
	treated []treatedSlice
}

// TierNeed is the part of a year's need that falls in one cost tier.
type TierNeed struct {
	Tier string  `json:"tier"`
	Need float64 `json:"need"`
}

// treatedSlice is one cohort's area treated in a year and the PCI it was
// treated at (its post-decay condition, which its need was priced at).
type treatedSlice struct {
	pci, area float64
}

// ScenarioResult is the full output of running a scenario simulation.
type ScenarioResult struct {
	Scenario     Scenario        `json:"scenario"`
	Years        []ScenarioYear  `json:"years"`
	FinalCohorts []CohortSummary `json:"final_cohorts,omitempty"`
}

// cohortState tracks per-cohort PCI during simulation.
type cohortState struct {
	forecaster *ExponentialPCIForecaster
	currentPCI float64
	areaFrac   float64 // fraction of total area
	costScale  float64 // resolved Cohort.CostScale
}

// simulator holds the per-cohort state and scratch/accumulator slices for one
// scenario run. decayed and need are scratch, overwritten each simulated year;
// spendAcc and deficitAcc accumulate across years into the final CohortSummary.
type simulator struct {
	states     []cohortState
	decayed    []float64      // per-year scratch: post-decay PCI per cohort
	need       []float64      // per-year scratch: maintenance need per cohort
	slice      []float64      // per-year scratch: area scheduled for treatment per cohort
	treated    []treatedSlice // per-year scratch: area the spend treated per cohort
	spendAcc   []float64      // cumulative actual spend per cohort
	deficitAcc []float64      // cumulative unmet need per cohort
}

func initCohortStates(cohorts []Cohort) ([]cohortState, float64) {
	var totalArea float64
	for _, c := range cohorts {
		totalArea += c.Area
	}
	states := make([]cohortState, len(cohorts))
	for i, c := range cohorts {
		frac := 0.0
		if totalArea > 0 {
			frac = c.Area / totalArea
		}
		states[i] = cohortState{
			forecaster: &ExponentialPCIForecaster{DecayRate: c.DecayRate},
			currentPCI: c.InitialPCI,
			areaFrac:   frac,
			costScale:  resolveCostScale(c.CostScale),
		}
	}
	return states, totalArea
}

const maxPCI = 100.0

// DefaultTreatmentCycleYears is the assumed pavement treatment cycle N: each
// simulated year roughly 1/N of the network is scheduled for treatment, so the
// annual need is the full-network retreatment cost divided by N. ~12 yr is the
// midpoint of the 10-14 yr band documented in docs/validation.md §5; an
// ungated model (N = 1) prices the entire network every year, overstating
// break_even 3.6x-9.6x.
const DefaultTreatmentCycleYears = 12.0

// ResolveCycleYears applies DefaultTreatmentCycleYears when the configured value
// is unset (<= 0). This is the load-bearing guard: Params is built directly via
// NewParams on the WASM bridge and in tests without passing through config
// normalization, so resolving here (not in config) guarantees Simulate never
// divides by zero (1/0 = +Inf would poison every cohort's need).
func ResolveCycleYears(years float64) float64 {
	if years <= 0 {
		return DefaultTreatmentCycleYears
	}
	return years
}

// distribute spreads totalSpend across cohorts proportional to need, applies
// PCI recovery, accumulates per-cohort spend and deficit, and returns the
// actual total spend. Reads this year's scratch (decayed, need) and mutates
// states plus the cumulative accumulators.
//
// fullFund selects exact allocation instead of the proportional split: each
// cohort is handed its own need_j rather than totalSpend * (need_j/totalNeed).
// With totalSpend == totalNeed the two are the same number in exact arithmetic,
// but not in floating point: round-tripping through the ratio lands a cohort a
// hair either side of spend == need. Exact allocation keeps full funding
// exactly at need, so the fully funded run never moves with the cost scale.
func (sm *simulator) distribute(totalNeed, totalSpend float64, strategy Strategy, fullFund bool) float64 {
	actualSpend := 0.0
	for j := range sm.states {
		cohortSpend := 0.0
		switch {
		case fullFund:
			cohortSpend = sm.need[j]
		case totalNeed > 0:
			cohortSpend = totalSpend * (sm.need[j] / totalNeed)
		}

		actual := applyCohortSpend(&sm.states[j], sm.decayed[j], cohortSpend, sm.need[j], strategy)
		actualSpend += actual
		// The spend treats the cohort's scheduled slice in proportion to
		// the share of its need it covers; a surplus treats extra area at
		// the same cost.
		if actual > 0 && sm.need[j] > 0 {
			sm.treated = append(sm.treated, treatedSlice{pci: sm.decayed[j], area: sm.slice[j] * actual / sm.need[j]})
		}
		sm.spendAcc[j] += actual
		sm.deficitAcc[j] += math.Max(0, sm.need[j]-actual)
	}
	return actualSpend
}

// surplusGapYears is how many years of surplus, each the size of the year's
// hold-steady need, it takes to close a cohort's gap to maxPCI at efficiency
// 1. It is a calibration constant equal to the DEFAULT treatment cycle, and it
// is deliberately not the configured one.
//
// Physically a need is the cost of treating 1/N of the cohort, so a second
// need's worth would treat another 1/N and restore 1/N of the gap. At the
// default N = 12 that is exactly what this computes. For any other configured
// N the surplus response stays at 1/12: a 1-year cycle's surplus buys a
// twelfth of the area it pays for, a 40-year cycle's about 3.3x. That is the
// price of the property the solvency math relies on: with the constant fixed,
// the response depends on spend only through spend/need, so the cycle gating
// is a pure 1/N rescaling in dollars and BreakEvenBudget scales exactly 1/N
// (TestBreakEvenBudget_ScalesInverselyWithCycle,
// TestBacktest_TreatmentCycleClosesSec5Gap). Reading Params.CycleYears here
// breaks both. The methodology states the 1/12 ("How spending moves
// condition").
const surplusGapYears = DefaultTreatmentCycleYears

// applyCohortSpend applies one year's spend on one cohort and returns the
// spend actually used. need is the cost of holding the cohort steady: treating
// its scheduled slice at the tier cost of its decayed condition. The response
// is continuous and monotone in spend, and depends on it only through
// spend/need:
//
//   - spend <= need recovers fundedFraction(spend/need) of the year's decay,
//     from 0 (decays like doing nothing) to 1 (holds at the current PCI). The
//     strategy's partial-funding efficiency (partialEfficiency) bends the
//     curve between the ends, so a worst-first program buys less recovery per
//     partial dollar than a preventive-first one, without changing what full
//     funding means.
//   - spend > need buys treatment of extra area at the same tier cost, with
//     diminishing returns: the surplus closes
//     (eff/surplusGapYears) * (1 - exp(-surplus/need)) of the gap to maxPCI,
//     eff being the strategy's surplus efficiency (surplusEfficiency). A
//     small surplus closes about eff*(surplus/need)/12 of it, as treating
//     that much more area would; no surplus closes more than eff/12 of the
//     gap in one year, so condition approaches maxPCI but never reaches it.
//     Surplus beyond surplusSaturationNeeds needs buys almost nothing and is
//     not spent.
//
// The per-year ceiling is what keeps a surplus from snapping a cohort to 100:
// once PCI passes the preventive threshold the need falls tenfold, so a fixed
// budget becomes a large multiple of it. A response that let the surplus treat
// the whole cohort closed the gap in one year, then held the cohort at 100 at
// preventive cost for the rest of the horizon.
func applyCohortSpend(st *cohortState, decayedPCI, spend, need float64, strategy Strategy) float64 {
	if spend <= 0 || need <= 0 {
		st.currentPCI = decayedPCI
		return 0
	}
	if spend <= need {
		recovery := (st.currentPCI - decayedPCI) * fundedFraction(spend/need, partialEfficiency(strategy))
		st.currentPCI = math.Min(maxPCI, decayedPCI+recovery)
		return spend
	}
	// Held steady by the first need dollars; the surplus treats extra area.
	gap := maxPCI - st.currentPCI
	if gap <= 0 {
		return need
	}
	usable := math.Min(spend-need, need*surplusSaturationNeeds)
	treated := surplusEfficiency(strategy) / surplusGapYears * -math.Expm1(-usable/need)
	st.currentPCI = math.Min(maxPCI, st.currentPCI+gap*treated)
	return need + usable
}

// surplusSaturationNeeds is how many needs' worth of surplus a cohort can use
// in a year. At 3 the surplus has bought 1 - e^-3 (95%) of the year's largest
// possible gain, and the next dollar buys under 5% of what the first surplus
// dollar did, so the rest is left unspent rather than counted as spend that
// buys nothing.
const surplusSaturationNeeds = 3.0

// fundedFraction is the share of a year's decay that funding ratio r (0..1) of
// the hold-steady need recovers: r^(1/eff). It is 0 at r = 0 and 1 at r = 1
// for every efficiency, so full funding holds steady under any strategy; a
// higher efficiency bends it further above the diagonal (more recovery per
// partial dollar), and an efficiency below 1 would bend it below.
func fundedFraction(r, eff float64) float64 {
	return math.Pow(r, 1/eff)
}

// partialEfficiency is a strategy's efficiency below need: how much of a
// year's decay a partial budget recovers (fundedFraction). It is fitted to the
// budgeted MTC 2019-2024 backtest, in which every city runs below need
// (TestBacktest_BudgetedFiveYears). The surplus
// response keeps its own, smaller multipliers (surplusEfficiency): the
// backtest says nothing about spending above need, and at these levels a 10%
// surplus would drive a network to PCI ~100 within 20 years.
func partialEfficiency(strategy Strategy) float64 {
	switch strategy {
	case StrategyPreventiveFirst:
		// Preventive maintenance yields better cost-effectiveness per
		// FHWA-HIF-12-042 "Pavement Preservation" (Fig. 3) — every $1 of
		// preventive work avoids $6-10 in future reconstruction. 1.5x
		// worst-first's efficiency, the ratio that source motivates.
		return 4.5
	case StrategyWorstFirst:
		// Worst-first reconstruction is less cost-effective per unit spend
		// than preventive work because it addresses pavement already past its
		// economic service life (FHWA-HIF-12-042, Section 3.2). The level is
		// set by the budgeted MTC 2019-2024 backtest at the LTPP decay rates
		// (TestBacktest_BudgetedFiveYears): the
		// backtest constrains decay and efficiency only together, and the
		// cited decay rates are kept.
		return 3.0
	case StrategyDoNothing:
		// Spend is 0 for do-nothing scenarios; the efficiency is unused.
	}
	return 1.0
}

// surplusEfficiency is a strategy's efficiency above need, scaling how much
// of the gap to maxPCI a surplus closes. Worst-first 0.8 and preventive-first
// 1.2 reflect the direction of FHWA-HIF-12-042's preservation benefit
// (Section 3.2, Fig. 3), the same 1.5x ratio partialEfficiency keeps.
func surplusEfficiency(strategy Strategy) float64 {
	switch strategy {
	case StrategyPreventiveFirst:
		return 1.2
	case StrategyWorstFirst:
		return 0.8
	case StrategyDoNothing:
	}
	return 1.0
}

func blendedPCI(states []cohortState) float64 {
	var pci float64
	for j := range states {
		pci += states[j].currentPCI * states[j].areaFrac
	}
	return pci
}

// EmitPCIDecimals is the precision the export writes a PCI at
// (EmittedPCI): two digits past the whole number the site shows.
const EmitPCIDecimals = 2

// EmittedPCI is pci at the precision the export writes it (EmitPCIDecimals).
func EmittedPCI(pci float64) float64 {
	if pci == 0 || !stats.IsFinite(pci) {
		return pci
	}
	pow := math.Pow(10, EmitPCIDecimals)
	return math.Round(pci*pow) / pow
}

// ShownPCI is the whole number the site shows for pci: the emitted value
// (EmittedPCI), rounded. The site shows PCI as a whole number everywhere,
// and a year's cost tier, its label and its material quantities are taken
// at this shown number, so a year shown at PCI 70 is in the band that starts
// at 70.
func ShownPCI(pci float64) float64 { return math.Round(EmittedPCI(pci)) }

// StatusQuoStrategy is how a city is taken to spend its budget: the strategy
// of every figure that describes the city rather than a what-if (the
// current-budget run, the hold-steady budget, the comparison runs).
const StatusQuoStrategy = StrategyWorstFirst

// Simulate runs one scenario over the given number of years with per-cohort
// decay rates. Each cohort decays independently; budget is distributed
// proportional to need; PCI is area-weighted blended. Dollars are at today's
// repair prices, so s.AnnualBudget is the first year's budget, and buys less
// each year after when prices outrun it (Params.ExcessInflation).
func Simulate(s Scenario, cohorts []Cohort, years int, p *Params) ScenarioResult {
	return simulateBudgets(s, cohorts, years, p, func(i int, _ float64) float64 { return s.AnnualBudget * p.BuyingPower(i) })
}

// simulateBudgets is Simulate with a budget of its own each year: budgetFor
// gives the one for the year at index i, whose need is need. s.AnnualBudget is
// not read.
func simulateBudgets(s Scenario, cohorts []Cohort, years int, p *Params, budgetFor func(i int, need float64) float64) ScenarioResult {
	// Clamp negative years to 0 (house style: clamp-in-place, not error-return);
	// make([]ScenarioYear, years) panics on a negative length. EstimateGrowth
	// below already self-clamps, so this is the remaining panic site.
	if years < 0 {
		years = 0
	}
	states, totalArea := initCohortStates(cohorts)
	n := len(cohorts)
	sm := &simulator{
		states:     states,
		decayed:    make([]float64, n),
		need:       make([]float64, n),
		slice:      make([]float64, n),
		spendAcc:   make([]float64, n),
		deficitAcc: make([]float64, n),
	}
	areaValues := p.Growth.EstimateGrowth(totalArea, years)

	result := ScenarioResult{
		Scenario: s,
		Years:    make([]ScenarioYear, years),
	}

	var deferredBacklog float64

	// eligibleFrac gates annual need to one treatment-cycle slice: only ~1/N of
	// the network is scheduled for treatment each year, so the annual need is the
	// full-network retreatment cost / N. Budget-independent and PCI-independent,
	// so it is a pure 1/N rescaling in dollar-space that preserves the
	// PCI trajectory and BreakEvenBudget's monotonicity (solvency.go). MVP uses a
	// single global cycle; per-class cycles would move this inside the loop keyed
	// on cohorts[j].Classification.
	eligibleFrac := 1.0 / ResolveCycleYears(p.CycleYears)

	for i := range years {
		area := areaValues[i]

		var totalNeed float64
		for j := range sm.states {
			sm.decayed[j] = sm.states[j].forecaster.decayOneStep(sm.states[j].currentPCI)
			fullNeed := p.Cost.ProjectCost(area*sm.states[j].areaFrac, sm.decayed[j]) * sm.states[j].costScale
			need := fullNeed * eligibleFrac
			sm.need[j] = need
			sm.slice[j] = area * sm.states[j].areaFrac * eligibleFrac
			totalNeed += need
		}

		needByTier := p.Cost.needByTier(sm.decayed, sm.need)

		var totalSpend float64
		// fullFund is derived here rather than read off s.FullFunding inside
		// distribute: StrategyDoNothing forces totalSpend to 0 even when
		// FullFunding is set, and exact allocation must not resurrect spending
		// on that path.
		fullFund := false
		switch s.Strategy {
		case StrategyDoNothing:
			totalSpend = 0
		case StrategyWorstFirst, StrategyPreventiveFirst:
			if s.FullFunding {
				totalSpend = totalNeed
				fullFund = true
			} else {
				totalSpend = budgetFor(i, totalNeed)
			}
		}

		sm.treated = nil
		totalSpend = sm.distribute(totalNeed, totalSpend, s.Strategy, fullFund)

		deferredBacklog += math.Max(0, totalNeed-totalSpend)

		blended := blendedPCI(sm.states)
		result.Years[i] = ScenarioYear{
			Year:            i + 1,
			PCI:             blended,
			Area:            area,
			AnnualNeed:      totalNeed,
			AnnualSpend:     totalSpend,
			DeferredBacklog: deferredBacklog,
			// Label from the active tier set (custom/sidewalk), not the hardcoded
			// defaults, at the PCI the site shows (ShownPCI).
			CostTier:   p.Cost.TierForPCI(ShownPCI(blended)),
			NeedByTier: needByTier,
			treated:    sm.treated,
		}
	}

	// FinalCohorts reports each cohort's terminal (final-year, grown) area rather
	// than its year-0 area. This is NOT the basis TotalSpend was computed on —
	// spend accumulates against every year's area, so the consistent denominator
	// for a $/m² would be the area-integral mean, (1/N)*Σ_i areaValues[i]*areaFrac
	// (factor 1 + r(N+1)/2 = 1.055*A₀ at r=0.01, N=10). Year-N area is chosen
	// because it is unambiguous and matches EndPCI's terminal semantics, at a
	// known cost: it is the larger denominator (1.10*A₀), so a $/m² derived from
	// this summary is *understated* by ~4.1%, where reporting year-0 (1.00*A₀,
	// the smaller denominator) *overstated* it by ~5.5%. The two errors have
	// opposite sign and are not equal in magnitude.
	//
	// With years == 0 nothing was simulated and areaValues is empty, so fall back
	// to the year-0 area. No production path reaches years == 0 — bridge.
	// validateInput rejects it (bridge.go, in.Years <= 0) and game.go guards
	// horizon <= 0 before calling — so this guard exists to keep Simulate total
	// for tests and direct library use, not to serve a live caller.
	result.FinalCohorts = make([]CohortSummary, n)
	for j, c := range cohorts {
		area := c.Area
		if len(areaValues) > 0 {
			area = areaValues[len(areaValues)-1] * sm.states[j].areaFrac
		}
		result.FinalCohorts[j] = CohortSummary{
			Classification:  c.Classification,
			EndPCI:          sm.states[j].currentPCI,
			Area:            area,
			DecayRate:       c.DecayRate,
			TotalSpend:      sm.spendAcc[j],
			DeferredBacklog: sm.deficitAcc[j],
		}
	}

	return result
}
