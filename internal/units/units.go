package units

import (
	"fmt"
	"strconv"
	"strings"
)

// System represents a unit system for display.
type System int

const (
	Metric   System = iota // sq m, hectares, sq km, $/sq m
	Imperial               // sq ft, acres, sq mi, $/sq ft

	// numSystems is the count of declared System values. Tests use it
	// to pin the exhaustiveness coverage list — see units_test.go.
	numSystems
)

// Canonical lowercase spellings of the two unit systems. Kept as named
// constants so goconst doesn't complain about repeated literals in
// ParseSystem / IsKnown / String, and so the user-facing spelling lives
// in exactly one place.
const (
	MetricName   = "metric"
	ImperialName = "imperial"
)

// Names lists the unit systems' spellings, metric first.
func Names() []string { return []string{MetricName, ImperialName} }

// FormatDollars renders a dollar amount to the whole dollar, "$1234567".
func FormatDollars(v float64) string { return fmt.Sprintf("$%.0f", v) }

// Conversion constants.
const (
	SqFtPerSqM    = 10.763910417
	SqMPerHa      = 10_000.0
	SqMPerSqKm    = 1_000_000.0
	SqFtPerAcre   = 43_560.0
	AcresPerSqMi  = 640.0
	MetersPerFoot = 0.3048
)

// --- Area conversions (from internal sq m) ---

func SqMToSqFt(sqm float64) float64     { return sqm * SqFtPerSqM }
func SqMToAcres(sqm float64) float64    { return SqMToSqFt(sqm) / SqFtPerAcre }
func SqMToSqMi(sqm float64) float64     { return SqMToAcres(sqm) / AcresPerSqMi }
func SqMToHectares(sqm float64) float64 { return sqm / SqMPerHa }
func SqMToSqKm(sqm float64) float64     { return sqm / SqMPerSqKm }

// --- Display formatting ---

// FormatArea returns area in the base unit of the given system.
func FormatArea(sqm float64, sys System) string {
	if sys == Imperial {
		return fmt.Sprintf("%.0f sq ft", SqMToSqFt(sqm))
	}
	return fmt.Sprintf("%.0f sq m", sqm)
}

// FormatAreaLarge returns area in a larger unit (acres or hectares).
func FormatAreaLarge(sqm float64, sys System) string {
	if sys == Imperial {
		return fmt.Sprintf("%.1f acres", SqMToAcres(sqm))
	}
	return fmt.Sprintf("%.2f ha", SqMToHectares(sqm))
}

// FormatAreaVeryLarge returns area in the largest unit (sq mi or sq km).
func FormatAreaVeryLarge(sqm float64, sys System) string {
	if sys == Imperial {
		return fmt.Sprintf("%.2f sq mi", SqMToSqMi(sqm))
	}
	return fmt.Sprintf("%.2f sq km", SqMToSqKm(sqm))
}

// --- Column header labels ---

// AreaUnit is the name of the system's base area unit.
func AreaUnit(sys System) string {
	if sys == Imperial {
		return "sq ft"
	}
	return "sq m"
}

func AreaLabel(sys System) string { return "Area (" + AreaUnit(sys) + ")" }

func AreaLargeLabel(sys System) string {
	if sys == Imperial {
		return "Area (acres)"
	}
	return "Area (ha)"
}

// LengthLabel is the header of a length column in meters or feet; what
// names the length ("Length", "Width").
func LengthLabel(what string, sys System) string { return what + " (" + LengthUnit(sys) + ")" }

// LengthUnit is the name of the system's base length unit.
func LengthUnit(sys System) string {
	if sys == Imperial {
		return "ft"
	}
	return "m"
}

// LengthValue returns a length in meters in the base unit for the system.
func LengthValue(m float64, sys System) float64 {
	if sys == Imperial {
		return m / MetersPerFoot
	}
	return m
}

// AreaText is an area in square meters as a table cell in the system's base
// unit (AreaValue), to one decimal.
func AreaText(sqm float64, sys System) string {
	return strconv.FormatFloat(AreaValue(sqm, sys), 'f', 1, 64)
}

// LengthText is a length in meters as a table cell in the system's base
// unit (LengthValue), to prec decimals.
func LengthText(m float64, sys System, prec int) string {
	return strconv.FormatFloat(LengthValue(m, sys), 'f', prec, 64)
}

// AreaValue returns the area numeric value in the base unit for the system.
func AreaValue(sqm float64, sys System) float64 {
	if sys == Imperial {
		return SqMToSqFt(sqm)
	}
	return sqm
}

// AreaLargeValue returns the area numeric value in the large unit for the system.
func AreaLargeValue(sqm float64, sys System) float64 {
	if sys == Imperial {
		return SqMToAcres(sqm)
	}
	return SqMToHectares(sqm)
}

// ParseSystem converts a string to a System. Input is normalized
// (case-insensitive, surrounding whitespace trimmed). Returns Imperial for
// unrecognized values, so callers that must reject typos should gate on
// IsKnown first (e.g. "metirc" would otherwise silently render imperial).
func ParseSystem(s string) System {
	if normalizeSystem(s) == MetricName {
		return Metric
	}
	return Imperial
}

// IsKnown reports whether s names a recognized unit system, normalized
// case-insensitively with surrounding whitespace trimmed. The empty string is
// not known (it maps to Imperial by default in ParseSystem, but callers that
// want to distinguish "unset" from "explicitly imperial" need this).
func IsKnown(s string) bool {
	switch normalizeSystem(s) {
	case MetricName, ImperialName:
		return true
	default:
		return false
	}
}

// normalizeSystem lower-cases and trims a unit-system string so ParseSystem and
// IsKnown agree on exactly which spellings are recognized.
func normalizeSystem(s string) string {
	return strings.ToLower(strings.TrimSpace(s))
}

func (s System) String() string {
	if s == Metric {
		return MetricName
	}
	return ImperialName
}
