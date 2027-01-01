package config

import (
	"errors"
	"fmt"

	"github.com/BurntSushi/toml"
)

// zeroIsUnset lists the keys whose zero value the resolver reads as "not
// set" and replaces with a default. Writing one of them as 0 (or units as "")
// therefore cannot mean what it says: `current_budget = 0` would silently
// disable the budget metrics, `hex_edge_m = 0` would silently tile at the
// default. Such a key is refused at load, so only an absent key falls back
// to the default.
//
// growth_rate is not here: 0 is a real rate, tracked by its presence bit.
// export.coordinate_decimals and export.boundary_simplify_m are not either:
// their documented meaning of 0 is "the default".
var (
	zeroIsUnsetGrid     = []string{"hex_edge_m", "min_hex_area"}
	zeroIsUnsetForecast = []string{
		"initial_pci", "decay_rate", "horizon_years",
		"treatment_cycle_years", "current_budget", "hold_pci_budget", "cost_multiplier",
	}
)

// refuseExplicitZeros returns an error naming each key of zeroIsUnset that
// data states as zero, in the top-level tables or in any [[cities]] entry.
func refuseExplicitZeros(data []byte) error {
	var raw map[string]any
	if _, err := toml.Decode(string(data), &raw); err != nil {
		return nil //nolint:nilerr // the full decode reported this error already
	}
	var errs []error
	zero := func(where string, table map[string]any, keys []string) {
		for _, k := range keys {
			if v, ok := table[k]; ok && isZeroNumber(v) {
				errs = append(errs, fmt.Errorf("%s%s = 0 is not a value; omit the key for the default", where, k))
			}
		}
	}
	if display, ok := raw["display"].(map[string]any); ok {
		if u, ok := display["units"].(string); ok && u == "" {
			errs = append(errs, errors.New(`display.units = "" is not a value; omit the key for the default`))
		}
	}
	if grid, ok := raw["grid"].(map[string]any); ok {
		zero("grid.", grid, zeroIsUnsetGrid)
	}
	if fc, ok := raw["forecast"].(map[string]any); ok {
		zero("forecast.", fc, zeroIsUnsetForecast)
	}
	cities, _ := raw["cities"].([]map[string]any)
	for i, city := range cities {
		where := fmt.Sprintf("cities[%d].", i)
		if name, ok := city["name"].(string); ok && name != "" {
			where = fmt.Sprintf("cities[%s].", name)
		}
		zero(where, city, zeroIsUnsetGrid)
		if fc, ok := city["forecast"].(map[string]any); ok {
			zero(where+"forecast.", fc, zeroIsUnsetForecast)
		}
	}
	if len(errs) == 0 {
		return nil
	}
	return errors.Join(append([]error{ErrInvalidConfig}, errs...)...)
}

func isZeroNumber(v any) bool {
	switch n := v.(type) {
	case int64:
		return n == 0
	case float64:
		return n == 0
	}
	return false
}
