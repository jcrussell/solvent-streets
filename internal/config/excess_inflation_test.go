package config

import "testing"

// TestExcessInflation_Default: an absent excess_inflation is the default, and
// an explicit 0 is a budget that keeps pace with prices.
func TestExcessInflation_Default(t *testing.T) {
	for _, tt := range []struct {
		name, forecast string
		want           float64
		source         SourceKind
	}{
		{"unset", "", DefaultExcessInflation, SourceDefault},
		{"zero", "[forecast]\nexcess_inflation = 0\n", 0, SourceFile},
		{"set", "[forecast]\nexcess_inflation = 0.03\n", 0.03, SourceFile},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := Load(writeTOML(t, t.TempDir(), "pvmt.toml", tt.forecast+"[[cities]]\nname = \"Alpha\"\noverpass = true\n"))
			if err != nil {
				t.Fatal(err)
			}
			city := cityBySlug(t, cfg, "alpha")
			fc, prov := cfg.resolveForecast(&city)
			if got := fc.Params("roads").ExcessInflation; got != tt.want {
				t.Errorf("excess_inflation = %v, want %v", got, tt.want)
			}
			if prov.ExcessInflation.Kind != tt.source {
				t.Errorf("source = %v, want %v", prov.ExcessInflation.Kind, tt.source)
			}
		})
	}
}
