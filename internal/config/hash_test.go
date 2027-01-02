package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// loadCity loads the config at path and returns it with the named city.
func loadCity(t *testing.T, path, slug string) (*Config, *CityConfig) {
	t.Helper()
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("load %s: %v", path, err)
	}
	for i := range cfg.Cities {
		if cfg.Cities[i].Slug() == slug {
			return cfg, &cfg.Cities[i]
		}
	}
	t.Fatalf("city %q not in %s", slug, path)
	return nil, nil
}

// cityHashOf loads TOML text and returns the named city's hash.
func cityHashOf(t *testing.T, data, slug string) string {
	t.Helper()
	cfg, city := loadCity(t, writeTOML(t, t.TempDir(), "pvmt.toml", data), slug)
	return cfg.CityHash(city)
}

const twoCities = `
[grid]
hex_edge_m = 120

[forecast]
horizon_years = 25

[[cities]]
name = "Reno, NV"
overpass = true

[[cities]]
name = "Boise, ID"
overpass = true
hex_edge_m = 90
`

// TestCityHash_Format pins the on-disk shape: 16 lowercase hex characters,
// the width of snapshots.config_hash.
func TestCityHash_Format(t *testing.T) {
	h := cityHashOf(t, twoCities, "reno-nv")
	if len(h) != 16 || strings.Trim(h, "0123456789abcdef") != "" {
		t.Errorf("CityHash = %q, want 16 lowercase hex chars", h)
	}
}

// TestCityHash_ComputeEpochMovesEveryHash: a code change
// that alters stored results is invisible to every setting, so the epoch is
// part of the key and bumping it invalidates every city's snapshots.
func TestCityHash_ComputeEpochMovesEveryHash(t *testing.T) {
	cfg, _ := loadCity(t, writeTOML(t, t.TempDir(), "pvmt.toml", twoCities), "reno-nv")
	for i := range cfg.Cities {
		city := &cfg.Cities[i]
		in := cfg.cityComputeInputs(city)
		if got, want := cfg.CityHash(city), hashComputeInputs(ComputeEpoch, in); got != want {
			t.Fatalf("%s: CityHash = %q, want the hash at ComputeEpoch %d (%q)", city.Name, got, ComputeEpoch, want)
		}
		if hashComputeInputs(ComputeEpoch+1, in) == cfg.CityHash(city) {
			t.Errorf("%s: bumping ComputeEpoch left the hash unchanged", city.Name)
		}
	}
}

// TestCityHash_DeterministicInMemory: two identical in-memory configs, each
// carrying a per-city *ForecastConfig, hash identically (no pointer addresses
// or map order can leak into the encoding).
func TestCityHash_DeterministicInMemory(t *testing.T) {
	newCfg := func() *Config {
		return &Config{
			Grid:     GridConfig{HexEdgeM: 100},
			Forecast: ForecastConfig{HorizonYears: 20},
			Services: []ServiceOverride{{Name: "fire", TurnoutS: new(60.0)}, {Name: "ems", TurnoutS: new(30.0)}},
			Cities: []CityConfig{{
				Name:     "Detroit",
				Forecast: &ForecastConfig{HorizonYears: 30, TreatmentCycleYears: 8},
			}},
		}
	}
	a, b := newCfg(), newCfg()
	if got, want := a.CityHash(&a.Cities[0]), b.CityHash(&b.Cities[0]); got != want {
		t.Errorf("CityHash of identical configs: %q vs %q", got, want)
	}
	// [[services]] are looked up by name, so their order is not an input.
	b.Services[0], b.Services[1] = b.Services[1], b.Services[0]
	if got, want := b.CityHash(&b.Cities[0]), a.CityHash(&a.Cities[0]); got != want {
		t.Errorf("reordering [[services]] moved the hash: %q vs %q", got, want)
	}
}

// TestCityHash_FormattingEditsDoNotMove: the hash is of the resolved settings,
// not the file's bytes, so a comment, whitespace or key-order edit keeps it.
// A hash that moved would make the next single-resource compute commit a
// partial snapshot under a new hash, and export would publish the city without
// coverage, census or the combined total.
func TestCityHash_FormattingEditsDoNotMove(t *testing.T) {
	edited := `# A comment that was not there before.
[forecast]
  horizon_years   =   25   # trailing comment

[grid]
hex_edge_m = 120.0

[[cities]]
overpass = true
name = "Reno, NV"


[[cities]]
hex_edge_m = 90
name = "Boise, ID"
overpass = true
`
	for _, slug := range []string{"reno-nv", "boise-id"} {
		if got, want := cityHashOf(t, edited, slug), cityHashOf(t, twoCities, slug); got != want {
			t.Errorf("%s: a formatting-only edit moved the hash: %q vs %q", slug, got, want)
		}
	}
}

// TestCityHash_EditOneCityMovesOnlyThatCity: per-city keys, so recalibrating
// one city leaves every other city's snapshots readable.
func TestCityHash_EditOneCityMovesOnlyThatCity(t *testing.T) {
	edited := strings.Replace(twoCities, "hex_edge_m = 90", "hex_edge_m = 95", 1)
	if cityHashOf(t, edited, "boise-id") == cityHashOf(t, twoCities, "boise-id") {
		t.Error("editing Boise's hex_edge_m must change Boise's hash")
	}
	if got, want := cityHashOf(t, edited, "reno-nv"), cityHashOf(t, twoCities, "reno-nv"); got != want {
		t.Errorf("editing Boise moved Reno's hash: %q vs %q", got, want)
	}
	// A per-city facility is the same story.
	edited = strings.Replace(twoCities, "hex_edge_m = 90",
		"hex_edge_m = 90\n[[cities.facilities]]\nservice = \"fire\"\nlat = 43.6\nlon = -116.2", 1)
	if cityHashOf(t, edited, "boise-id") == cityHashOf(t, twoCities, "boise-id") {
		t.Error("a Boise facility must change Boise's hash")
	}
	if got, want := cityHashOf(t, edited, "reno-nv"), cityHashOf(t, twoCities, "reno-nv"); got != want {
		t.Errorf("Boise's facility moved Reno's hash: %q vs %q", got, want)
	}
}

// TestCityHash_ForecastEditsDoNotMove: no forecast is
// stored — export, serve, `pvmt forecast` and the site simulate it on demand
// from stored cohort stats — so no [forecast] setting, at any layer or through
// PVMT_FORECAST_*, invalidates any city's snapshots.
func TestCityHash_ForecastEditsDoNotMove(t *testing.T) {
	base := map[string]string{"reno-nv": cityHashOf(t, twoCities, "reno-nv"), "boise-id": cityHashOf(t, twoCities, "boise-id")}
	check := func(t *testing.T, data string) {
		t.Helper()
		for slug, want := range base {
			if got := cityHashOf(t, data, slug); got != want {
				t.Errorf("%s: hash %q, want the unedited %q", slug, got, want)
			}
		}
	}
	for name, edit := range map[string]func(string) string{
		"decay_rate": func(s string) string {
			return strings.Replace(s, "horizon_years = 25", "horizon_years = 25\ndecay_rate = 0.05", 1)
		},
		"horizon_years": func(s string) string { return strings.Replace(s, "horizon_years = 25", "horizon_years = 40", 1) },
		"initial_pci": func(s string) string {
			return strings.Replace(s, "horizon_years = 25", "horizon_years = 25\ninitial_pci = 60", 1)
		},
		"growth_rate": func(s string) string {
			return strings.Replace(s, "horizon_years = 25", "horizon_years = 25\ngrowth_rate = 0.02", 1)
		},
		"treatment_cycle_years": func(s string) string {
			return strings.Replace(s, "horizon_years = 25", "horizon_years = 25\ntreatment_cycle_years = 8", 1)
		},
		"cost_multiplier": func(s string) string {
			return strings.Replace(s, "horizon_years = 25", "horizon_years = 25\ncost_multiplier = 1.5", 1)
		},
		"current_budget": func(s string) string {
			return strings.Replace(s, "horizon_years = 25", "horizon_years = 25\ncurrent_budget = 5000000", 1)
		},
		"cost_tiers": func(s string) string {
			return strings.Replace(s, "[[cities]]", "[[forecast.cost_tiers]]\nmin_pci = 0\nmax_pci = 101\ncost_per_sqm = 9\nlabel = \"flat\"\n\n[[cities]]", 1)
		},
		"per-city [cities.forecast]": func(s string) string {
			return strings.Replace(s, "hex_edge_m = 90", "hex_edge_m = 90\n[cities.forecast]\ninitial_pci = 70", 1)
		},
	} {
		t.Run(name, func(t *testing.T) { check(t, edit(twoCities)) })
	}
	for _, env := range []struct {
		key, val string
		reached  func(ForecastConfig) bool
	}{
		{"PVMT_FORECAST_HORIZON_YEARS", "40", func(f ForecastConfig) bool { return f.HorizonYears == 40 }},
		{"PVMT_FORECAST_INITIAL_PCI", "60", func(f ForecastConfig) bool { return f.InitialPCI == 60 }},
	} {
		t.Run(env.key, func(t *testing.T) {
			t.Setenv(env.key, env.val)
			cfg, city := loadCity(t, writeTOML(t, t.TempDir(), "pvmt.toml", twoCities), "reno-nv")
			if got := cfg.ResolvedForecast(city); !env.reached(got) {
				t.Fatalf("fixture: %s=%s did not reach the resolved forecast (%+v)", env.key, env.val, got)
			}
			check(t, twoCities)
		})
	}
}

// TestCityHash_ExplicitDefaultEqualsOmitted: the hash is over resolved values,
// so spelling out a default config owns is the same as leaving it out.
func TestCityHash_ExplicitDefaultEqualsOmitted(t *testing.T) {
	omitted := "[[cities]]\nname = \"Reno, NV\"\noverpass = true\n"
	explicit := `
[grid]
hex_edge_m = 100

[forecast]
initial_pci = 85
horizon_years = 20
cost_multiplier = 1.0
growth_rate = 0

[[cities]]
name = "Reno, NV"
overpass = true
census = true
`
	if got, want := cityHashOf(t, explicit, "reno-nv"), cityHashOf(t, omitted, "reno-nv"); got != want {
		t.Errorf("explicit defaults hash %q, omitted %q; want equal", got, want)
	}
	// The same value set at another layer resolves identically too.
	perCity := "[[cities]]\nname = \"Reno, NV\"\noverpass = true\nhex_edge_m = 100\n"
	if got, want := cityHashOf(t, perCity, "reno-nv"), cityHashOf(t, omitted, "reno-nv"); got != want {
		t.Errorf("per-city hex_edge_m = default hashes %q, omitted %q; want equal", got, want)
	}
}

// TestCityHash_DownstreamDefaultsAreHashedAsStated pins the documented
// exception: [[services]] defaults live in the internal/services registry,
// unknown to config, so stating one is a (harmless) change. If config ever
// learns those defaults, flip this test and update hash.go's doc comment.
func TestCityHash_DownstreamDefaultsAreHashedAsStated(t *testing.T) {
	omitted := "[[cities]]\nname = \"Reno, NV\"\noverpass = true\n"
	stated := "[[services]]\nname = \"fire\"\nturnout_s = 80\n" + omitted // services.Registry["fire"].TurnoutS
	if cityHashOf(t, stated, "reno-nv") == cityHashOf(t, omitted, "reno-nv") {
		t.Error("turnout_s = 80 hashed like an omitted one; hash.go documents the opposite")
	}
}

// TestCityHash_EnvOverridesMoveTheHash: an env
// override that changes stored results must change the key, or its results
// would be read back as the file's. (PVMT_FORECAST_* changes no stored result;
// see TestCityHash_ForecastEditsDoNotMove.)
func TestCityHash_EnvOverridesMoveTheHash(t *testing.T) {
	path := writeTOML(t, t.TempDir(), "pvmt.toml", twoCities)
	baseCfg, baseCity := loadCity(t, path, "reno-nv")
	base := baseCfg.CityHash(baseCity)
	t.Run("PVMT_HEX_EDGE_M", func(t *testing.T) {
		t.Setenv("PVMT_HEX_EDGE_M", "300")
		cfg, city := loadCity(t, path, "reno-nv")
		if cfg.CityHash(city) == base {
			t.Error("PVMT_HEX_EDGE_M=300 did not change the hash")
		}
	})
	// An override equal to the file's value is no change at all.
	t.Run("equal to file", func(t *testing.T) {
		t.Setenv("PVMT_HEX_EDGE_M", "120")
		cfg, city := loadCity(t, path, "reno-nv")
		if got := cfg.CityHash(city); got != base {
			t.Errorf("PVMT_HEX_EDGE_M equal to the file's hex_edge_m moved the hash: %q vs %q", got, base)
		}
	})
}

// TestCityHash_PresentationAndIngestEditsDoNotMove: settings that only shape
// what export renders, or what ingest fetches, leave stored results valid.
func TestCityHash_PresentationAndIngestEditsDoNotMove(t *testing.T) {
	base := "[[cities]]\nname = \"Reno, NV\"\noverpass = true\n"
	for name, data := range map[string]string{
		"display.units":      "[display]\nunits = \"metric\"\n" + base,
		"grid.min_hex_area":  "[grid]\nmin_hex_area = 500\n" + base,
		"export":             "[export]\ntitle = \"T\"\ncoordinate_decimals = 6\nboundary_simplify_m = 25\n" + base,
		"tags":               base + "tags = [\"West\", \"state:NV\"]\n",
		"city min_hex_area":  base + "min_hex_area = 300\n",
		"sources":            base + "arcgis_url = \"https://example.com/arcgis\"\nallow_private_arcgis = true\nboundary_relation_id = 42\n",
		"travel_threshold_s": "[[services]]\nname = \"fire\"\ntravel_threshold_s = 300\n" + base,
		"facility name":      base + "[[cities.facilities]]\nservice = \"fire\"\nlat = 39.5\nlon = -119.8\n",
	} {
		t.Run(name, func(t *testing.T) {
			ref := base
			if name == "facility name" {
				// Compare against the same facility with a different name.
				ref = data + "name = \"Station 1\"\n"
			}
			if got, want := cityHashOf(t, data, "reno-nv"), cityHashOf(t, ref, "reno-nv"); got != want {
				t.Errorf("%s edit moved the hash: %q vs %q", name, got, want)
			}
		})
	}
	// The city's name is not an input either (it keys the cities row).
	a := &Config{Cities: []CityConfig{{Name: "Reno, NV", Overpass: true}}}
	b := &Config{Cities: []CityConfig{{Name: "Sparks, NV", Overpass: true}}}
	if a.CityHash(&a.Cities[0]) != b.CityHash(&b.Cities[0]) {
		t.Error("a city's name must not be a compute input")
	}
}

// TestCityHash_ResultSettingsMove: the other side of the classification, one
// representative per group of result-affecting settings.
func TestCityHash_ResultSettingsMove(t *testing.T) {
	base := "[[cities]]\nname = \"Reno, NV\"\noverpass = true\n"
	ref := cityHashOf(t, base, "reno-nv")
	for name, data := range map[string]string{
		"census off": base + "census = false\n",
		"turnout_s":  "[[services]]\nname = \"fire\"\nturnout_s = 60\n" + base,
		// An explicit 0 is a value services.Resolve applies (travel time
		// alone), not "unset", so it must not hash like an absent turnout_s.
		"turnout_s = 0": "[[services]]\nname = \"fire\"\nturnout_s = 0\n" + base,
		"facility":      base + "[[cities.facilities]]\nservice = \"fire\"\nlat = 39.5\nlon = -119.8\n",
		"hex_edge_m":    "[grid]\nhex_edge_m = 150\n" + base,
	} {
		if cityHashOf(t, data, "reno-nv") == ref {
			t.Errorf("%s did not change the hash", name)
		}
	}
}

// TestHash_SameContentDiffPath pins the intentional divergence documented on
// Config.CityConfigID: two byte-identical pvmt.toml files at different paths
// give a city the same hash (it would compute the same results) but different
// ConfigIDs (distinct cities rows, so their snapshots never mix).
func TestHash_SameContentDiffPath(t *testing.T) {
	dir := t.TempDir()
	data := "[[cities]]\nname = \"Reno, NV\"\noverpass = true\n"
	ca, cityA := loadCity(t, writeTOML(t, dir, "a/pvmt.toml", data), "reno-nv")
	cb, cityB := loadCity(t, writeTOML(t, dir, "b/pvmt.toml", data), "reno-nv")
	if ca.CityHash(cityA) != cb.CityHash(cityB) {
		t.Errorf("identical configs at different paths must share CityHash: %q vs %q",
			ca.CityHash(cityA), cb.CityHash(cityB))
	}
	if ca.ConfigID == cb.ConfigID {
		t.Errorf("configs at different paths must get distinct ConfigID, both = %q", ca.ConfigID)
	}
}

// TestCityHash_IncludedCityMatchesSource: an [[include]]d city hashes exactly
// as its own config hashes it, whatever that config's layout — so a union
// reads the snapshots each example computed.
func TestCityHash_IncludedCityMatchesSource(t *testing.T) {
	dir := t.TempDir()
	leaf := writeTOML(t, dir, "leaf/pvmt.toml", `
config_id = "leaf"
[grid]
hex_edge_m = 80
[forecast]
horizon_years = 30
decay_rate = 0.04
[[services]]
name = "fire"
travel_threshold_s = 200
[[cities]]
name = "Reno, NV"
overpass = true
  [[cities.facilities]]
  service = "fire"
  lat = 39.5
  lon = -119.8
`)
	top := writeTOML(t, dir, "all/pvmt.toml", "[export]\ntitle = \"All\"\n[[include]]\npath = \"../leaf/pvmt.toml\"\ntags = [\"West\"]\n")

	src, srcCity := loadCity(t, leaf, "reno-nv")
	union, city := loadCity(t, top, "reno-nv")
	if got, want := union.CityHash(city), src.CityHash(srcCity); got != want {
		t.Errorf("included city hashes %q under the union, %q under its own config", got, want)
	}
	if d := union.SourceDivergence(city); len(d) != 0 {
		t.Errorf("SourceDivergence = %q, want none", d)
	}
}

// TestCityHash_IncludedForecastBackfillKeepsSourceHash: the per-field merge may
// give an included city forecast fields its source lacks (examples/all does
// this for ten cities). [forecast] is not a compute input — every reader
// simulates the forecast from its own config — so the union still hashes the
// city as its source does and reads the source's snapshots.
func TestCityHash_IncludedForecastBackfillKeepsSourceHash(t *testing.T) {
	dir := t.TempDir()
	metro := writeTOML(t, dir, "metro/pvmt.toml", "config_id = \"metro\"\n[grid]\nhex_edge_m = 300\n[[cities]]\nname = \"San Diego, CA\"\noverpass = true\n")
	writeTOML(t, dir, "top50/pvmt.toml", "config_id = \"top50\"\n[[cities]]\nname = \"San Diego, CA\"\noverpass = true\n[cities.forecast]\ninitial_pci = 63\n")
	top := writeTOML(t, dir, "all/pvmt.toml", "[[include]]\npath = \"../metro/pvmt.toml\"\n[[include]]\npath = \"../top50/pvmt.toml\"\n")

	src, srcCity := loadCity(t, metro, "san-diego-ca")
	union, city := loadCity(t, top, "san-diego-ca")
	if got := union.ResolvedForecast(city).InitialPCI; got != 63 {
		t.Fatalf("fixture: union initial_pci = %g, want the backfilled 63", got)
	}
	if got, want := union.CityHash(city), src.CityHash(srcCity); got != want {
		t.Errorf("a forecast backfill moved the included city off its source's hash: %q vs %q", got, want)
	}
}

// TestCityHash_IncludedServicesFollowTheSource: an
// [[include]]d city runs under its declaring file's [[services]], so it hashes
// as its source does and reads the source's coverage, instead of the merge
// dropping the leaf's turnout and resolving registry defaults.
func TestCityHash_IncludedServicesFollowTheSource(t *testing.T) {
	dir := t.TempDir()
	leaf := writeTOML(t, dir, "leaf/pvmt.toml", `
config_id = "leaf"
[[services]]
name = "fire"
turnout_s = 60
[[cities]]
name = "Reno, NV"
overpass = true
`)
	top := writeTOML(t, dir, "all/pvmt.toml", "[[include]]\npath = \"../leaf/pvmt.toml\"\n")

	src, srcCity := loadCity(t, leaf, "reno-nv")
	union, city := loadCity(t, top, "reno-nv")
	if city.SourceConfigID != "leaf" {
		t.Fatalf("SourceConfigID = %q, want the leaf's", city.SourceConfigID)
	}
	if got, want := union.CityHash(city), src.CityHash(srcCity); got != want {
		t.Errorf("included city hashes %q under the union, %q under its own config", got, want)
	}
	if d := union.SourceDivergence(city); len(d) != 0 {
		t.Errorf("SourceDivergence = %q, want none", d)
	}
	if got := union.ResolvedServices(city); len(got) != 1 || got[0].TurnoutS == nil || *got[0].TurnoutS != 60 {
		t.Errorf("ResolvedServices = %+v, want the leaf's fire turnout_s = 60", got)
	}

	// The union's own [[services]] apply to its own cities, not to the leaf's.
	other := writeTOML(t, dir, "other/pvmt.toml", "[[services]]\nname = \"fire\"\nturnout_s = 90\n[[include]]\npath = \"../leaf/pvmt.toml\"\n")
	otherCfg, otherCity := loadCity(t, other, "reno-nv")
	if got, want := otherCfg.CityHash(otherCity), src.CityHash(srcCity); got != want {
		t.Errorf("a differing top-level [[services]] moved the included city off its source's hash: %q vs %q", got, want)
	}
}

// TestSourceDivergence_NamesTheSetting: when an included city's compute
// inputs under the union differ from its source's, SourceDivergence names the
// setting. No shipped merge path diverges today, so the source's stamp is
// edited by hand.
func TestSourceDivergence_NamesTheSetting(t *testing.T) {
	dir := t.TempDir()
	writeTOML(t, dir, "leaf/pvmt.toml", "config_id = \"leaf\"\n[[cities]]\nname = \"Reno, NV\"\noverpass = true\n")
	union, city := loadCity(t, writeTOML(t, dir, "all/pvmt.toml", "[[include]]\npath = \"../leaf/pvmt.toml\"\n"), "reno-nv")
	diverged := *city.sourceInputs
	diverged.Services = []serviceInputs{{Name: "fire", TurnoutS: 60}}
	city.sourceInputs = &diverged
	d := union.SourceDivergence(city)
	if len(d) != 1 || !strings.Contains(d[0], "[[services]]") {
		t.Errorf("SourceDivergence = %q, want one [[services]] entry", d)
	}
	if h := union.StaleHint(city); !strings.Contains(h, "[[include]]") || !strings.Contains(h, "[[services]]") {
		t.Errorf("divergence hint = %q; want it to name the [[include]] and [[services]]", h)
	}
}

// TestCityHash_ExamplesAllMatchesEachExample runs the include rule over the
// shipped configs: every city examples/all pulls in hashes as the example that
// declares it does, so `make site` reads the examples' snapshots. Ten of these
// cities get forecast fields their example lacks, which no hash sees; none
// differs in compute inputs.
func TestCityHash_ExamplesAllMatchesEachExample(t *testing.T) {
	root := filepath.Join("..", "..", "examples")
	union, err := Load(filepath.Join(root, "all", "pvmt.toml"))
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]*Config{}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if !e.IsDir() || e.Name() == "all" {
			continue
		}
		p := filepath.Join(root, e.Name(), "pvmt.toml")
		if _, err := os.Stat(p); err != nil {
			continue
		}
		cfg, err := Load(p)
		if err != nil {
			t.Fatal(err)
		}
		byID[cfg.ConfigID] = cfg
	}
	for i := range union.Cities {
		city := &union.Cities[i]
		src := byID[city.SourceConfigID]
		if src == nil {
			t.Errorf("%s: no example with config_id %q", city.Name, city.SourceConfigID)
			continue
		}
		var srcCity *CityConfig
		for j := range src.Cities {
			if src.Cities[j].Slug() == city.Slug() {
				srcCity = &src.Cities[j]
			}
		}
		if srcCity == nil {
			t.Errorf("%s: not declared by %q", city.Name, city.SourceConfigID)
			continue
		}
		if got, want := union.CityHash(city), src.CityHash(srcCity); got != want {
			t.Errorf("%s: hash %q under examples/all, %q under %s (divergence: %q)",
				city.Name, got, want, city.SourceConfigID, union.SourceDivergence(city))
		}
	}
}

// fieldClass is how a config field relates to the snapshot hash.
type fieldClass int

const (
	// nested holds config structs whose own fields are classified.
	nested fieldClass = iota + 1
	// hashed reaches computeInputs: changing it changes stored results.
	hashed
	// presentation is read only when rendering or exporting.
	presentation
	// simulated feeds only the forecast, which is simulated on demand
	// (export, serve, `pvmt forecast`, the site's WASM) from stored cohort
	// stats and the settings in force. No stored row depends on it.
	simulated
	// ingest decides what gets fetched and stored; compute reads the stored
	// copy, so it does not invalidate results by itself.
	ingest
	// plumbing is identity, keys, include layout, merge stamps and presence
	// bits: not a setting in its own right.
	plumbing
)

// fieldRule classifies one field. mutate (required for hashed, presentation,
// simulated and ingest fields) changes that field on baseHashConfig, so the test can
// check the classification against what CityHash actually does.
type fieldRule struct {
	class  fieldClass
	mutate func(c *Config)
}

func baseHashConfig() *Config {
	return &Config{
		Forecast: ForecastConfig{
			CostTiers: []CostTierCfg{{MinPCI: 0, MaxPCI: 101, CostPerSqM: 10, Label: "flat"}},
		},
		Services: []ServiceOverride{{Name: "fire", TurnoutS: new(70.0), TravelThresholdS: new(240.0)}},
		Include:  []IncludeSpec{{Path: "../x/pvmt.toml", Tags: []string{"X"}}},
		Cities: []CityConfig{{
			Name: "Reno, NV", Overpass: true,
			Forecast:   &ForecastConfig{},
			Facilities: []FacilityConfig{{Service: "fire", Name: "Station 1", Lat: 39.5, Lon: -119.8}},
		}},
	}
}

// fundingLine is a mutation that gives the config a budget of the one line l.
func fundingLine(l FundingLine) func(c *Config) {
	return func(c *Config) { c.Forecast.Funding = &Funding{Lines: []FundingLine{l}} }
}

// configFieldRules is the classification CONTRIBUTING.md asks a new config
// field to be added to. Keys are "Type.Field" for every struct type reachable
// from Config through nested fields.
var configFieldRules = map[string]fieldRule{
	"Config.Grid":         {class: nested},
	"Config.Display":      {class: nested},
	"Config.Export":       {class: nested},
	"Config.Forecast":     {class: nested},
	"Config.Cache":        {class: nested},
	"Config.Overpass":     {class: nested},
	"Config.Cities":       {class: nested},
	"Config.Include":      {class: nested},
	"Config.Services":     {class: nested},
	"Config.ConfigID":     {class: plumbing},
	"Config.SourcePath":   {class: plumbing},
	"Config.loadWarnings": {class: plumbing},

	"GridConfig.HexEdgeM": {hashed, func(c *Config) { c.Grid.HexEdgeM = 250 }},

	"DisplayConfig.Units":   {presentation, func(c *Config) { c.Display.Units = "metric" }},
	"GridConfig.MinHexArea": {presentation, func(c *Config) { c.Grid.MinHexArea = 500 }},

	// The cache TTL only decides whether a response is re-fetched; what is
	// stored comes from the response, so it is ingest-class.
	"CacheConfig.TTL": {ingest, func(c *Config) { c.Cache.TTL = time.Hour }},

	// The Overpass endpoint decides which instance answers a fetch, not what
	// compute does with the features, so it is ingest-class.
	"OverpassConfig.URL": {ingest, func(c *Config) {
		c.Overpass.URL = "https://overpass.example.org/api/interpreter"
	}},

	"ExportConfig.Title":              {presentation, func(c *Config) { c.Export.Title = "T" }},
	"ExportConfig.DefaultCity":        {presentation, func(c *Config) { c.Export.DefaultCity = "D" }},
	"ExportConfig.SiteURL":            {presentation, func(c *Config) { c.Export.SiteURL = "https://s.test/" }},
	"ExportConfig.CoordinateDecimals": {presentation, func(c *Config) { c.Export.CoordinateDecimals = 7 }},
	"ExportConfig.BoundarySimplifyM":  {presentation, func(c *Config) { c.Export.BoundarySimplifyM = 25 }},

	// The whole [forecast] block is simulated: no forecast is stored, so a
	// forecast edit takes effect on the next read and invalidates nothing.
	"ForecastConfig.InitialPCI":          {simulated, func(c *Config) { c.Forecast.InitialPCI = 70 }},
	"ForecastConfig.DecayRate":           {simulated, func(c *Config) { c.Forecast.DecayRate = 0.05 }},
	"ForecastConfig.GrowthRate":          {simulated, func(c *Config) { c.Forecast.GrowthRate = 0.02 }},
	"ForecastConfig.HorizonYears":        {simulated, func(c *Config) { c.Forecast.HorizonYears = 30 }},
	"ForecastConfig.CostTiers":           {class: nested},
	"ForecastConfig.TreatmentCycleYears": {simulated, func(c *Config) { c.Forecast.TreatmentCycleYears = 8 }},
	"ForecastConfig.CurrentBudget":       {simulated, func(c *Config) { c.Forecast.CurrentBudget = 1e6 }},
	"ForecastConfig.InitialPCICite":      {class: nested},
	"ForecastConfig.HoldPCIBudget":       {simulated, func(c *Config) { c.Forecast.HoldPCIBudget = 1e6 }},
	"ForecastConfig.HoldPCIBudgetCite":   {class: nested},
	"ForecastConfig.Funding":             {class: nested},
	"ForecastConfig.CostMultiplier":      {simulated, func(c *Config) { c.Forecast.CostMultiplier = 1.5 }},
	"ForecastConfig.ExcessInflation":     {simulated, func(c *Config) { c.Forecast.ExcessInflation = new(0.01) }},
	"ForecastConfig.growthRateSet":       {class: plumbing},

	// Where a figure comes from: shown on the site, read by no producer.
	"Citation.Source":      {presentation, func(c *Config) { c.Forecast.InitialPCICite = &Citation{Source: "s"} }},
	"Citation.URL":         {presentation, func(c *Config) { c.Forecast.InitialPCICite = &Citation{URL: "https://example.com"} }},
	"Citation.Accessed":    {presentation, func(c *Config) { c.Forecast.InitialPCICite = &Citation{Accessed: "2026-01-01"} }},
	"Funding.Scope":        {presentation, func(c *Config) { c.Forecast.Funding = &Funding{Scope: BudgetScopeStreets} }},
	"Funding.OneOff":       {presentation, func(c *Config) { c.Forecast.Funding = &Funding{OneOff: true} }},
	"Funding.Partial":      {presentation, func(c *Config) { c.Forecast.Funding = &Funding{Partial: true} }},
	"Funding.Years":        {presentation, func(c *Config) { c.Forecast.Funding = &Funding{Years: []int{2026}} }},
	"Funding.Lines":        {class: nested},
	"Funding.Reported":     {presentation, func(c *Config) { c.Forecast.Funding = &Funding{Reported: true} }},
	"FundingLine.Amount":   {presentation, fundingLine(FundingLine{Amount: 1})},
	"FundingLine.Source":   {presentation, fundingLine(FundingLine{Source: "s"})},
	"FundingLine.URL":      {presentation, fundingLine(FundingLine{URL: "https://example.com"})},
	"FundingLine.Accessed": {presentation, fundingLine(FundingLine{Accessed: "2026-01-01"})},

	"CostTierCfg.MinPCI":     {simulated, func(c *Config) { c.Forecast.CostTiers[0].MinPCI = 1 }},
	"CostTierCfg.MaxPCI":     {simulated, func(c *Config) { c.Forecast.CostTiers[0].MaxPCI = 100 }},
	"CostTierCfg.CostPerSqM": {simulated, func(c *Config) { c.Forecast.CostTiers[0].CostPerSqM = 11 }},
	"CostTierCfg.Label":      {simulated, func(c *Config) { c.Forecast.CostTiers[0].Label = "other" }},

	"CityConfig.Name":               {ingest, func(c *Config) { c.Cities[0].Name = "Sparks, NV" }},
	"CityConfig.Overpass":           {ingest, func(c *Config) { c.Cities[0].Overpass = false }},
	"CityConfig.ArcGISURL":          {ingest, func(c *Config) { c.Cities[0].ArcGISURL = "https://example.com" }},
	"CityConfig.HexEdgeM":           {hashed, func(c *Config) { c.Cities[0].HexEdgeM = 250 }},
	"CityConfig.MinHexArea":         {presentation, func(c *Config) { c.Cities[0].MinHexArea = 300 }},
	"CityConfig.Forecast":           {class: nested},
	"CityConfig.Tags":               {presentation, func(c *Config) { c.Cities[0].Tags = []string{"West"} }},
	"CityConfig.BoundaryRelationID": {ingest, func(c *Config) { c.Cities[0].BoundaryRelationID = 42 }},
	"CityConfig.Facilities":         {class: nested},
	"CityConfig.AllowPrivateArcGIS": {ingest, func(c *Config) { c.Cities[0].AllowPrivateArcGIS = true }},
	"CityConfig.Census": {hashed, func(c *Config) {
		off := false
		c.Cities[0].Census = &off
	}},
	"CityConfig.SourceConfigID": {class: plumbing},
	"CityConfig.sourceInputs":   {class: plumbing},
	// Read through ResolvedServices, whose values the ServiceOverride rules
	// below classify; the field itself only carries the source's list.
	"CityConfig.sourceServices": {class: plumbing},

	"ServiceOverride.Name":             {hashed, func(c *Config) { c.Services[0].Name = "ems" }},
	"ServiceOverride.TurnoutS":         {hashed, func(c *Config) { c.Services[0].TurnoutS = new(60.0) }},
	"ServiceOverride.TravelThresholdS": {presentation, func(c *Config) { c.Services[0].TravelThresholdS = new(300.0) }},

	"FacilityConfig.Service": {hashed, func(c *Config) { c.Cities[0].Facilities[0].Service = "ems" }},
	"FacilityConfig.Name":    {presentation, func(c *Config) { c.Cities[0].Facilities[0].Name = "Station 2" }},
	"FacilityConfig.Lat":     {hashed, func(c *Config) { c.Cities[0].Facilities[0].Lat = 39.6 }},
	"FacilityConfig.Lon":     {hashed, func(c *Config) { c.Cities[0].Facilities[0].Lon = -119.7 }},

	"IncludeSpec.Path": {class: plumbing},
	"IncludeSpec.Tags": {class: plumbing},
}

// TestComputeInputs_EveryFieldClassified is the contract that keeps the hash
// honest as Config grows: every field of every config struct must be in
// configFieldRules, and each classification is checked against CityHash. A new
// field fails here until someone decides whether it changes stored results
// (and, if so, adds it to computeInputs in hash.go). See CONTRIBUTING.md.
func TestComputeInputs_EveryFieldClassified(t *testing.T) {
	seen := map[string]bool{}
	var walk func(rt reflect.Type)
	walk = func(rt reflect.Type) {
		for f := range rt.Fields() {
			key := rt.Name() + "." + f.Name
			seen[key] = true
			rule, ok := configFieldRules[key]
			if !ok {
				t.Errorf("%s is not classified: add it to configFieldRules as hashed, simulated, "+
					"presentation, ingest or plumbing (see CONTRIBUTING.md, \"Adding a config field\")", key)
				continue
			}
			if rule.class != nested {
				continue
			}
			ft := f.Type
			for ft.Kind() == reflect.Pointer || ft.Kind() == reflect.Slice {
				ft = ft.Elem()
			}
			if ft.Kind() != reflect.Struct || ft.PkgPath() != rt.PkgPath() {
				t.Errorf("%s is classified nested but %s is not a config struct", key, f.Type)
				continue
			}
			walk(ft)
		}
	}
	walk(reflect.TypeFor[Config]())
	for key := range configFieldRules {
		if !seen[key] {
			t.Errorf("configFieldRules has %s, which no longer exists", key)
		}
	}

	base := baseHashConfig()
	want := base.CityHash(&base.Cities[0])
	for key, rule := range configFieldRules {
		if rule.class == nested || rule.class == plumbing {
			continue
		}
		if rule.mutate == nil {
			t.Errorf("%s needs a mutate func to check its classification", key)
			continue
		}
		c := baseHashConfig()
		rule.mutate(c)
		moved := c.CityHash(&c.Cities[0]) != want
		switch {
		case rule.class == hashed && !moved:
			t.Errorf("%s is classified hashed but changing it leaves CityHash unchanged", key)
		case rule.class != hashed && moved:
			t.Errorf("%s is classified as not affecting results but changing it moves CityHash", key)
		}
	}
}

// TestCityHash_PinnedValue pins the encoding: a refactor of hashEnvelope or
// computeInputs that changes the hashed bytes, even by accident, fails here.
// If the change is intended, update the value and say so in the commit. Bump
// computeInputsScheme too when the change re-encodes the same inputs in a way
// that could collide with hashes already stored by a readable database.
// (The scheme starts at v1 with v0.5.0: no released database holds a hash
// under an earlier encoding, and schema generation 1 refuses every one that
// could.)
func TestCityHash_PinnedValue(t *testing.T) {
	c := &Config{
		Services: []ServiceOverride{{Name: "fire", TurnoutS: new(60.0)}},
		Forecast: ForecastConfig{HorizonYears: 25, CostTiers: []CostTierCfg{{MinPCI: 0, MaxPCI: 101, CostPerSqM: 10, Label: "flat"}}},
		Cities: []CityConfig{{
			Name: "Reno, NV", Overpass: true, HexEdgeM: 120,
			Facilities: []FacilityConfig{{Service: "fire", Lat: 39.5, Lon: -119.8}},
		}},
	}
	if got, want := c.CityHash(&c.Cities[0]), "03d20cd0fe156b18"; got != want {
		t.Errorf("CityHash = %q, want %q (scheme %s, epoch %d)", got, want, computeInputsScheme, ComputeEpoch)
	}
}

// TestStaleHint: export, forecast and status share one explanation, and for
// an [[include]]d city whose data inputs diverge it names the diverging
// setting rather than suggesting the settings changed since a compute.
func TestStaleHint(t *testing.T) {
	plain := &Config{Cities: []CityConfig{{Name: "Reno, NV", Overpass: true}}}
	h := plain.StaleHint(&plain.Cities[0])
	// docs/troubleshooting.md quotes "<slug> was computed, but not under the
	// current settings"; this is the one test that pins it.
	if !strings.HasPrefix(h, "reno-nv was computed, but not under the current settings") || !strings.Contains(h, "pvmt --city reno-nv all compute") {
		t.Errorf("stale hint = %q", h)
	}

	// The divergence wording for an included city is pinned by
	// TestSourceDivergence_NamesTheSetting.
}
