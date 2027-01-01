package forecast

import (
	"math"
	"slices"
	"sort"
	"sync"

	"github.com/jcrussell/solvent-streets/internal/stats"
)

// CostTier is one PCI band's treatment cost ($/sq m). The defaults are
// bare-construction contractor bid prices (docs/validation.md §3).
type CostTier struct {
	MinPCI     float64 `json:"min_pci"` // inclusive
	MaxPCI     float64 `json:"max_pci"` // exclusive; last tier uses 101 as sentinel so PCI=100 matches via pci < 101
	CostPerSqM float64 `json:"cost_per_sqm"`
	Label      string  `json:"label"`
}

// Default tier labels, shared by the cost and material schedules. The
// export page colors a tier by these names (DEFAULT_TIER_LABELS in
// internal/export/templates/app.js), so keep the two in step.
const (
	TierPreventive     = "preventive"
	TierRehab          = "rehab"
	TierReconstruction = "reconstruction"
)

var DefaultCostTiers = []CostTier{
	{MinPCI: 70, MaxPCI: MaxTierPCI, CostPerSqM: 5.00, Label: TierPreventive}, // microsurfacing + crack seal (~$3-5/sq m)
	{MinPCI: 40, MaxPCI: 70, CostPerSqM: 50.00, Label: TierRehab},             // mill & overlay ($30-72/sq m median)
	{MinPCI: 0, MaxPCI: 40, CostPerSqM: 150.00, Label: TierReconstruction},    // full-depth reconstruction ($96-239/sq m median)
}

var DefaultSidewalkCostTiers = []CostTier{
	{MinPCI: 70, MaxPCI: MaxTierPCI, CostPerSqM: 3.00, Label: TierPreventive}, // crack sealing, joint repair
	{MinPCI: 40, MaxPCI: 70, CostPerSqM: 30.00, Label: TierRehab},             // panel replacement
	{MinPCI: 0, MaxPCI: 40, CostPerSqM: 90.00, Label: TierReconstruction},     // full replacement
}

// costAnchor is a PCI→cost anchor point derived from a tier's midpoint.
type costAnchor struct {
	pci  float64
	cost float64
}

// buildAnchors creates sorted (descending PCI) anchor points from tier midpoints.
// A MaxPCI of MaxTierPCI is capped to the scale's top for the midpoint.
func buildAnchors(tiers []CostTier) []costAnchor {
	anchors := make([]costAnchor, len(tiers))
	for i, t := range tiers {
		maxPCI := t.MaxPCI
		if maxPCI > MaxPCI {
			maxPCI = MaxPCI
		}
		anchors[i] = costAnchor{
			pci:  (t.MinPCI + maxPCI) / 2,
			cost: t.CostPerSqM,
		}
	}
	// Stable sort so equal-midpoint tiers keep their input order deterministically.
	sort.SliceStable(anchors, func(i, j int) bool {
		return anchors[i].pci > anchors[j].pci
	})
	return anchors
}

// interpolateCost returns the cost-per-sqm for a given PCI by linearly
// interpolating between tier midpoint anchors.
func interpolateCost(anchors []costAnchor, pci float64) float64 {
	if len(anchors) == 0 {
		return 0
	}
	// Clamp at extremes
	if pci >= anchors[0].pci {
		return anchors[0].cost
	}
	last := anchors[len(anchors)-1]
	if pci <= last.pci {
		return last.cost
	}
	// Find the two anchors that bracket this PCI (anchors sorted descending)
	for i := range len(anchors) - 1 {
		hi := anchors[i]
		lo := anchors[i+1]
		if pci <= hi.pci && pci >= lo.pci {
			span := hi.pci - lo.pci
			if span == 0 {
				return hi.cost
			}
			t := (hi.pci - pci) / span
			return hi.cost + t*(lo.cost-hi.cost)
		}
	}
	return last.cost
}

// TieredCostProjector uses PCI-based cost tiers to estimate treatment costs.
// Cost-per-sqm is linearly interpolated between tier midpoints to produce
// smooth cost curves instead of step-function jumps at tier boundaries.
type TieredCostProjector struct {
	Tiers []CostTier // if nil, uses DefaultCostTiers

	// Multiplier multiplies every tier's cost to turn a BARE construction price
	// into the LOADED program cost a municipality actually budgets: ADA
	// curb-ramp compliance, design/inspection/project management, and
	// contingency (docs/validation.md §3). It is a separate knob from Tiers
	// because the two vary independently — regional construction pricing
	// belongs in the tiers, while the overhead stack is policy-driven and
	// roughly structural everywhere.
	//
	// A value <= 0 means 1.0 (bare), NOT the config default. Two reasons this
	// matters and must not be "helpfully" changed to default to
	// DefaultCostMultiplier here:
	//
	//  1. The zero value of a freshly-constructed projector would silently
	//     acquire whatever the config default happens to be, so any
	//     construction site that forgot to set it would move dollars rather
	//     than fail. That the default is currently 1.0 (making the divergence
	//     zero today) is exactly why the rule has to be structural: it would
	//     otherwise look safe to drop right up until the default moves.
	//  2. Tests and the WASM bridge build Params directly, without going
	//     through config. Defaulting in this package would move every
	//     dollar those paths produce, and every export golden with them.
	//
	// The default is injected by config resolution
	// (config.ForecastConfig.CostMultiplier, currently
	// config.DefaultCostMultiplier = 1.0). This package never defaults it.
	Multiplier float64

	// anchors is memoized from Tiers on first use. ProjectCost runs once per
	// cohort per year in Simulate, and the tier set is immutable for a
	// projector's lifetime, so buildAnchors runs once rather than per call.
	anchorsOnce sync.Once
	anchors     []costAnchor
}

// resolvedMultiplier is the effective multiplier: Multiplier when positive, else
// 1.0. Non-finite values are also treated as 1.0 — a NaN would otherwise turn
// every dollar on the page into NaN, which renders as blank rather than wrong,
// and is the harder failure to trace.
func (p *TieredCostProjector) resolvedMultiplier() float64 {
	if p.Multiplier <= 0 || !stats.IsFinite(p.Multiplier) {
		return 1
	}
	return p.Multiplier
}

// LoadedTiers is the schedule with the multiplier applied: what ProjectCost
// charges at each tier's midpoint.
func (p *TieredCostProjector) LoadedTiers() []CostTier {
	tiers := slices.Clone(p.resolvedTiers())
	for i := range tiers {
		tiers[i].CostPerSqM *= p.resolvedMultiplier()
	}
	return tiers
}

// resolvedAnchors returns the memoized anchor set, building it lazily from Tiers
// (falling back to DefaultCostTiers when Tiers is empty) on first call.
// The multiplier is folded into the memoized anchors rather than applied at each
// ProjectCost call: it is immutable for a projector's lifetime exactly like
// Tiers, and applying it once here means every consumer of the anchors gets it
// by construction rather than by remembering to multiply.
func (p *TieredCostProjector) resolvedAnchors() []costAnchor {
	p.anchorsOnce.Do(func() {
		p.anchors = buildAnchors(p.LoadedTiers())
	})
	return p.anchors
}

func (p *TieredCostProjector) ProjectCost(area float64, pci float64) float64 {
	return area * interpolateCost(p.resolvedAnchors(), pci)
}

// TierIndexForPCI returns the index of the tier that treats pavement at pci:
// the tier whose [MinPCI, MaxPCI) band contains it, else the tier whose band
// is nearest, or -1 for no tiers. Operators may leave coverage gaps
// (config.ForecastConfig.Validate permits them); there the tier named and the tier
// the game applies are the nearest band's, while interpolateCost charges on
// the line between the neighboring midpoints. Ties go to the earlier tier.
func TierIndexForPCI(tiers []CostTier, pci float64) int {
	return bandIndex(len(tiers), func(i int) (float64, float64) { return tiers[i].MinPCI, tiers[i].MaxPCI }, pci)
}

// bandIndex is the index of the first of n [min, max) PCI bands that
// contains pci, else of the band nearest it (ties to the earlier band), or
// -1 when n is 0.
func bandIndex(n int, band func(i int) (lo, hi float64), pci float64) int {
	best, bestDist := -1, math.Inf(1)
	for i := range n {
		lo, hi := band(i)
		var d float64
		switch {
		case pci < lo:
			d = lo - pci
		case pci >= hi:
			d = pci - hi
		default:
			return i
		}
		if d < bestDist {
			best, bestDist = i, d
		}
	}
	return best
}

// TierForPCI returns the cost tier label for a PCI value using the projector's
// configured tiers (falling back to DefaultCostTiers exactly as ProjectCost
// does). Simulate labels a year at its shown blended PCI (ShownPCI); the
// year's dollars are priced per cohort at the model's unrounded PCI.
func (p *TieredCostProjector) TierForPCI(pci float64) string {
	tiers := p.resolvedTiers()
	if i := TierIndexForPCI(tiers, pci); i >= 0 {
		return tiers[i].Label
	}
	return ""
}

// needByTier sums need, one amount per cohort, by the cost tier of the
// cohort's condition in pci, taken at the number the site shows (ShownPCI)
// as material tiers are. Tiers with no need are left out.
func (p *TieredCostProjector) needByTier(pci, need []float64) []TierNeed {
	tiers := p.resolvedTiers()
	sums := make([]float64, len(tiers))
	for j, n := range need {
		if i := TierIndexForPCI(tiers, ShownPCI(pci[j])); i >= 0 {
			sums[i] += n
		}
	}
	var out []TierNeed
	for i, sum := range sums {
		if sum > 0 {
			out = append(out, TierNeed{Tier: tiers[i].Label, Need: sum})
		}
	}
	return out
}

// resolvedTiers is the configured tiers, or DefaultCostTiers when none are.
func (p *TieredCostProjector) resolvedTiers() []CostTier {
	if len(p.Tiers) == 0 {
		return DefaultCostTiers
	}
	return p.Tiers
}
