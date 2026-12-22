package config

import (
	"errors"
	"strings"
	"testing"
)

// A key whose zero the resolver reads as "unset" is refused when written as
// zero, so the file can never say one thing and run as another.
func TestParseConfig_RefusesZeroThatMeansUnset(t *testing.T) {
	const city = "[[cities]]\nname = \"Z\"\noverpass = true\n"
	cases := map[string]struct{ toml, key string }{
		"units":               {"[display]\nunits = \"\"\n" + city, "display.units"},
		"grid hex edge":       {"[grid]\nhex_edge_m = 0\n" + city, "grid.hex_edge_m"},
		"grid min area":       {"[grid]\nmin_hex_area = 0.0\n" + city, "grid.min_hex_area"},
		"forecast budget":     {"[forecast]\ncurrent_budget = 0\n" + city, "forecast.current_budget"},
		"forecast horizon":    {"[forecast]\nhorizon_years = 0\n" + city, "forecast.horizon_years"},
		"forecast cycle":      {"[forecast]\ntreatment_cycle_years = 0\n" + city, "forecast.treatment_cycle_years"},
		"forecast multiplier": {"[forecast]\ncost_multiplier = 0\n" + city, "forecast.cost_multiplier"},
		"forecast decay":      {"[forecast]\ndecay_rate = 0\n" + city, "forecast.decay_rate"},
		"forecast pci":        {"[forecast]\ninitial_pci = 0\n" + city, "forecast.initial_pci"},
		"city hex edge":       {city + "hex_edge_m = 0\n", "cities[Z].hex_edge_m"},
		"city budget":         {city + "[cities.forecast]\ncurrent_budget = 0\n", "cities[Z].forecast.current_budget"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := parseConfig([]byte(tc.toml))
			if !errors.Is(err, ErrInvalidConfig) {
				t.Fatalf("parseConfig() error = %v, want ErrInvalidConfig", err)
			}
			if !strings.Contains(err.Error(), tc.key) {
				t.Errorf("parseConfig() error = %q, want it to name %s", err, tc.key)
			}
		})
	}
}

// Zero stays a value where it is one, and absent keys still fall back.
func TestParseConfig_AllowsMeaningfulZero(t *testing.T) {
	for name, src := range map[string]string{
		"growth rate":  "[forecast]\ngrowth_rate = 0\n[[cities]]\nname = \"Z\"\noverpass = true\n",
		"absent keys":  "[grid]\n[forecast]\n[[cities]]\nname = \"Z\"\noverpass = true\n",
		"export zeros": "[export]\ncoordinate_decimals = 0\n[[cities]]\nname = \"Z\"\noverpass = true\n",
	} {
		if _, err := parseConfig([]byte(src)); err != nil {
			t.Errorf("%s: parseConfig() = %v, want nil", name, err)
		}
	}
}
