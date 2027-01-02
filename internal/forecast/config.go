package forecast

import "math"

// Params holds the forecasting components, constructed from config values.
// Shared by the forecast command and export to avoid duplicate construction (DRY).
type Params struct {
	Cost   *TieredCostProjector
	Growth *LinearGrowthEstimator
	// CycleYears is the pavement treatment cycle N: each simulated year ~1/N of
	// the network is scheduled for treatment (see Simulate). 0 means "use
	// DefaultTreatmentCycleYears" — resolved in the forecast core via
	// ResolveCycleYears, NOT in config, so every construction path (export, CLI,
	// WASM bridge, tests) gets a safe non-zero divisor.
	CycleYears float64
	// ExcessInflation is how much faster than the budget repair prices rise,
	// per year (0.02 = 2 points a year). Every dollar of a forecast is at
	// today's repair prices, so the gap shows as a budget that buys less each
	// year (BuyingPower). 0 means the budget keeps pace with prices.
	ExcessInflation float64
}

// BuyingPower is the share of its first-year work a budget still buys at year
// index i.
func (p *Params) BuyingPower(i int) float64 {
	return math.Pow(1+p.ExcessInflation, -float64(i))
}

// NewParams builds forecasting parameters from config values.
//
// costMultiplier is the loaded-cost multiplier (TieredCostProjector.Multiplier);
// pass 0 or 1 for bare construction pricing. It is a separate parameter rather
// than folded into costTiers so that the tiers a user sees and edits stay the
// bare per-m2 schedule they typed, with the multiplier applied once, at pricing
// time — see the seed/Config-tab note in internal/export.
func NewParams(growthRate float64, costTiers []CostTier, cycleYears, costMultiplier float64) *Params {
	p := &Params{
		Cost:       &TieredCostProjector{Multiplier: costMultiplier},
		Growth:     &LinearGrowthEstimator{AnnualGrowthRate: growthRate},
		CycleYears: cycleYears,
	}
	if len(costTiers) > 0 {
		p.Cost.Tiers = costTiers
	}
	return p
}

// SidewalkCostRatio is the sidewalk-to-road cost ratio implied by the default
// tiers: DefaultSidewalkCostTiers is exactly 0.6× DefaultCostTiers in every
// band (3/5, 21/35, 75/125). See sidewalkCostTiers.
const SidewalkCostRatio = 0.6

// ResourceCostScale is what treating a resource costs relative to the road
// tiers: SidewalkCostRatio for sidewalks, 1 for roads, parking and anything
// else. NewParamsForResource applies it to the tiers of a single-resource
// simulation; a simulation that blends resources applies it per cohort
// (Cohort.CostScale). Either way a sidewalk is priced once, at the same rate.
func ResourceCostScale(resourceType string) float64 {
	if resourceType == sidewalksResource {
		return SidewalkCostRatio
	}
	return 1
}

// sidewalksResource must match resource.TypeSidewalks; forecast does not
// import resource.
const sidewalksResource = "sidewalks"

// resolveCostScale applies the default (1) to an unset Cohort.CostScale.
func resolveCostScale(scale float64) float64 {
	if scale <= 0 {
		return 1
	}
	return scale
}

// sidewalkCostTiers resolves the cost tiers to use for sidewalks. With no
// custom config tiers it returns the discounted DefaultSidewalkCostTiers. When
// a config supplies custom cost_tiers, those describe a *road* schedule (there
// is no separate sidewalk schedule in config), so sidewalk tiers are derived
// by scaling the custom road tiers by SidewalkCostRatio. Applying the custom
// road tiers to sidewalks at full price would mis-price sidewalks at road cost
// (LA/Boston sidewalks would run ~1.7× too high — sidewalk/road eff ≈ 0.98
// instead of ≈ 0.6).
func sidewalkCostTiers(costTiers []CostTier) []CostTier {
	if len(costTiers) == 0 {
		return DefaultSidewalkCostTiers
	}
	scaled := make([]CostTier, len(costTiers))
	for i, t := range costTiers {
		scaled[i] = t
		scaled[i].CostPerSqM = t.CostPerSqM * SidewalkCostRatio
	}
	return scaled
}

// NewParamsForResource builds forecasting parameters with resource-specific defaults.
// Sidewalks get lower cost tiers. Other resource types fall back to NewParams.
// The cost multiplier applies to sidewalks as well: ADA compliance, design and contingency
// load a sidewalk project the same way they load a road project. It composes
// with SidewalkCostRatio by plain multiplication, so the order the two are
// applied in does not matter.
func NewParamsForResource(resourceType string, growthRate float64, costTiers []CostTier, cycleYears, costMultiplier float64) *Params {
	if resourceType == sidewalksResource {
		return &Params{
			Cost:       &TieredCostProjector{Tiers: sidewalkCostTiers(costTiers), Multiplier: costMultiplier},
			Growth:     &LinearGrowthEstimator{AnnualGrowthRate: growthRate},
			CycleYears: cycleYears,
		}
	}
	return NewParams(growthRate, costTiers, cycleYears, costMultiplier)
}
