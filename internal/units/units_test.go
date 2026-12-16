package units

import (
	"math"
	"testing"
)

// TestSqMConversions: each conversion maps one of its target unit's worth of
// square meters to ~1 (sq ft the other way round: 1 sq m ~ 10.7639 sq ft).
func TestSqMConversions(t *testing.T) {
	cases := []struct {
		name string
		fn   func(float64) float64
		in   float64
		want float64
		tol  float64
	}{
		{"SqMToSqFt", SqMToSqFt, 1, 10.7639, 0.001},
		{"SqMToAcres", SqMToAcres, 4046.86, 1, 0.01},
		{"SqMToSqMi", SqMToSqMi, 2_589_988, 1, 0.01},
		{"SqMToHectares", SqMToHectares, 10_000, 1, 0},
		{"SqMToSqKm", SqMToSqKm, 1_000_000, 1, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.fn(tc.in); math.Abs(got-tc.want) > tc.tol {
				t.Errorf("%s(%g) = %f, want %g (tol %g)", tc.name, tc.in, got, tc.want, tc.tol)
			}
		})
	}
}

func TestFormatArea(t *testing.T) {
	got := FormatArea(100, Imperial)
	if got != "1076 sq ft" {
		t.Errorf("FormatArea(100, Imperial) = %q", got)
	}
	got = FormatArea(100, Metric)
	if got != "100 sq m" {
		t.Errorf("FormatArea(100, Metric) = %q", got)
	}
}

func TestFormatAreaLarge(t *testing.T) {
	got := FormatAreaLarge(10_000, Metric)
	if got != "1.00 ha" {
		t.Errorf("FormatAreaLarge(10000, Metric) = %q", got)
	}
}

func TestParseSystem(t *testing.T) {
	if ParseSystem(MetricName) != Metric {
		t.Error("ParseSystem(metric) should be Metric")
	}
	if ParseSystem("imperial") != Imperial {
		t.Error("ParseSystem(imperial) should be Imperial")
	}
	if ParseSystem("") != Imperial {
		t.Error("ParseSystem('') should default to Imperial")
	}
	// Normalization: case-insensitive and whitespace-trimmed, so these all
	// resolve to Metric rather than silently falling through to Imperial.
	for _, s := range []string{"Metric", "METRIC", "MeTrIc", " metric", "metric ", "\tmetric\n"} {
		if ParseSystem(s) != Metric {
			t.Errorf("ParseSystem(%q) should normalize to Metric", s)
		}
	}
}

// TestSystemString_RoundTrips: every System's name parses back to it.
func TestSystemString_RoundTrips(t *testing.T) {
	for _, s := range allSystems {
		if got := ParseSystem(s.String()); got != s {
			t.Errorf("ParseSystem(%q) = %v, want %v", s.String(), got, s)
		}
	}
}

// allSystems must include every System value. The completeness check
// in TestSystemExhaustiveness_AllSystemsListed pins this against
// numSystems, so adding a System without extending this slice fails
// loudly instead of leaving a helper silently uncovered.
var allSystems = []System{Metric, Imperial}

func TestSystemExhaustiveness_AllSystemsListed(t *testing.T) {
	if len(allSystems) != int(numSystems) {
		t.Fatalf("allSystems has %d entries, want %d (numSystems sentinel) — add the new System value here so exhaustiveness coverage stays honest",
			len(allSystems), int(numSystems))
	}
}

// TestSystemExhaustiveness_FormatHelpers runs every System value
// through every format/label/value helper and asserts a non-default
// result (non-empty string, non-zero numeric for non-zero input). A
// future enum addition that forgets a branch in any of these helpers
// either falls through to "" / 0 here (caught directly) or gets
// caught by TestSystemExhaustiveness_AllSystemsListed for missing
// from the table.
func TestSystemExhaustiveness_FormatHelpers(t *testing.T) {
	const sqm = 12345.6
	for _, sys := range allSystems {
		t.Run(sys.String(), func(t *testing.T) {
			stringHelpers := map[string]string{
				"FormatArea":          FormatArea(sqm, sys),
				"FormatAreaLarge":     FormatAreaLarge(sqm, sys),
				"FormatAreaVeryLarge": FormatAreaVeryLarge(sqm, sys),
				"AreaLabel":           AreaLabel(sys),
				"AreaLargeLabel":      AreaLargeLabel(sys),
				"LengthLabel":         LengthLabel("Length", sys),
				"String":              sys.String(),
			}
			for name, got := range stringHelpers {
				if got == "" {
					t.Errorf("%s(%s) returned empty string", name, sys)
				}
			}
			floatHelpers := map[string]float64{
				"AreaValue":      AreaValue(sqm, sys),
				"AreaLargeValue": AreaLargeValue(sqm, sys),
				"LengthValue":    LengthValue(sqm, sys),
			}
			for name, got := range floatHelpers {
				if got == 0 {
					t.Errorf("%s(%v, %s) returned zero for non-zero input", name, sqm, sys)
				}
			}
		})
	}
}

// TestIsKnown covers the divergence from ParseSystem: IsKnown returns
// false for the empty string and for unrecognized values, even though
// ParseSystem treats both as Imperial by default. Consumers like the
// warnInvalidEnv middleware and Config.validate rely on this to distinguish
// "user set a typo" from "user set nothing." Input is normalized
// (case-insensitive, whitespace-trimmed) so ParseSystem and IsKnown agree.
func TestIsKnown(t *testing.T) {
	known := []string{"metric", "Metric", "METRIC", "MeTrIc", "imperial", "Imperial", "IMPERIAL", " metric", "imperial\t"}
	for _, s := range known {
		if !IsKnown(s) {
			t.Errorf("IsKnown(%q) = false, want true", s)
		}
	}
	// Empty is unset (not known); typos and unrelated words are rejected.
	unknown := []string{"", "furlongs", "SI", "metirc", "metres"} //nolint:misspell // the British spelling is the input under test
	for _, s := range unknown {
		if IsKnown(s) {
			t.Errorf("IsKnown(%q) = true, want false", s)
		}
	}
}

func TestLength(t *testing.T) {
	if got := LengthValue(3.048, Imperial); math.Abs(got-10) > 1e-9 {
		t.Errorf("LengthValue(3.048 m, imperial) = %v, want 10", got)
	}
	if got := LengthValue(5, Metric); got != 5 {
		t.Errorf("LengthValue(5 m, metric) = %v, want 5", got)
	}
	if got := LengthLabel("Width", Imperial); got != "Width (ft)" {
		t.Errorf("LengthLabel = %q, want \"Width (ft)\"", got)
	}
	if got := LengthLabel("Width", Metric); got != "Width (m)" {
		t.Errorf("LengthLabel = %q, want \"Width (m)\"", got)
	}
}
