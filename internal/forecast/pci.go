package forecast

import (
	"cmp"
	"maps"
	"math"
	"slices"
	"strings"
)

const ClassResidential = "residential"

// defaultDecayRate is the decay rate of pavement with no class of its own: the
// fallback for an unknown class, and the rate of the aggregate "roads" type.
// Units: per year.
const defaultDecayRate = 0.035

// highwayDecayRates holds the decay rate of each highway class that is its own
// cohort. Its keys are the classes NormalizeClass keeps.
// Higher k = faster decay. Units: per year.
// Derived from FHWA-RD-01-156 "Long-Term Pavement Performance" data:
// higher-class roads (motorway, trunk) decay slower due to thicker pavement
// sections and more rigorous design standards.
var highwayDecayRates = map[string]float64{
	"motorway":       0.015,
	"trunk":          0.020,
	"primary":        0.025,
	"secondary":      0.030,
	"tertiary":       0.035,
	ClassResidential: 0.040,
	"service":        0.045,
}

// RoadDecayRates holds the decay rates of the road types: every highway class
// plus "roads", the aggregate resource type, which decays at the default rate.
var RoadDecayRates = func() map[string]float64 {
	m := maps.Clone(highwayDecayRates)
	m["roads"] = defaultDecayRate
	return m
}()

// DefaultDecayRates is the full lookup table (roads + non-road + fallback).
var DefaultDecayRates = func() map[string]float64 {
	m := maps.Clone(RoadDecayRates)
	m["sidewalks"] = 0.025 // key must match resource.TypeSidewalks ("sidewalks")
	m["default"] = defaultDecayRate
	return m
}()

// ResolveDecayRate applies the default decay rate when k is unset (<= 0). It
// is the one fallback for a decay rate that was not configured: the forecast
// core, the cohort builders and the exported seed and scenarios all resolve
// through it, so they simulate and report the same rate.
func ResolveDecayRate(k float64) float64 {
	if k <= 0 {
		return defaultDecayRate
	}
	return k
}

// ExponentialPCIForecaster models PCI decay as PCI(t) = PCI_0 * exp(-k * t).
type ExponentialPCIForecaster struct {
	DecayRate float64 // k value, resolved through ResolveDecayRate
}

// decayOneStep returns the PCI after a single year of decay. Simulate's inner
// loop calls it once per cohort per year.
//
// NOTE: this file feeds the forecast WASM binary. math.Exp can differ by ~1
// ULP between the WASM and native builds, so any cross-build comparison of
// these outputs must use a tolerance, not exact equality.
func (f *ExponentialPCIForecaster) decayOneStep(currentPCI float64) float64 {
	k := ResolveDecayRate(f.DecayRate)
	pci := currentPCI * math.Exp(-k)
	if pci < 0 {
		pci = 0
	}
	return pci
}

// parentClass strips one trailing _link, so a link ramp ("motorway_link")
// reads as the class it connects ("motorway").
func parentClass(highway string) string {
	return strings.TrimSuffix(highway, "_link")
}

// HighwayClasses are the classes NormalizeClass files roads under, from the
// slowest decaying to the fastest.
func HighwayClasses() []string {
	classes := slices.Collect(maps.Keys(highwayDecayRates))
	slices.SortFunc(classes, func(a, b string) int { return cmp.Compare(highwayDecayRates[a], highwayDecayRates[b]) })
	return classes
}

// NormalizeClass maps a highway tag value to the cohort class it is filed
// under: a link ramp's parent class (parentClass), kept when it is a highway
// class with its own decay rate (highwayDecayRates), and residential for
// everything else.
func NormalizeClass(highway string) string {
	class := parentClass(highway)
	if _, ok := highwayDecayRates[class]; ok {
		return class
	}
	return ClassResidential
}

// DecayRateForClass returns the decay rate for a classification, a link ramp
// taking its parent class's rate (parentClass). Unlike NormalizeClass, unknown
// values are NOT collapsed to residential — they get the default rate, so
// non-road classes (e.g. "sidewalks") keep their own entry.
func DecayRateForClass(highway string) float64 {
	if k, ok := DefaultDecayRates[parentClass(highway)]; ok {
		return k
	}
	return defaultDecayRate
}
