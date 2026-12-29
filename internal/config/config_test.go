package config

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/jcrussell/solvent-streets/internal/forecast"
	"github.com/jcrussell/solvent-streets/internal/units"
)

func TestSlugify(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{"Livermore, CA", "livermore-ca"},
		{"Oakland, CA", "oakland-ca"},
		{"San Francisco", "san-francisco"},
		{"simple", "simple"},
		{"  spaces  ", "spaces"},
		{"UPPER CASE", "upper-case"},
		{"a--b", "a-b"},
		{"La Cañada Flintridge, CA", "la-canada-flintridge-ca"},
		{"La Can\u0303ada", "la-canada"}, // the same letter, as two code points
		{"ÉVREUX", "evreux"},
	}
	for _, tt := range tests {
		got := Slugify(tt.input)
		if got != tt.want {
			t.Errorf("Slugify(%q) = %q, want %q", tt.input, got, tt.want)
		}
	}
}

func TestCitySlug(t *testing.T) {
	c := CityConfig{Name: "Livermore, CA"}
	if got := c.Slug(); got != "livermore-ca" {
		t.Errorf("Slug() = %q, want %q", got, "livermore-ca")
	}
}

func TestLoadMultiCity(t *testing.T) {
	toml := `
[grid]
hex_edge_m = 100

[[cities]]
name = "Livermore, CA"
overpass = true

[[cities]]
name = "Oakland, CA"
overpass = true
`
	fsys := fstest.MapFS{"pvmt.toml": &fstest.MapFile{Data: []byte(toml)}}

	cfg, err := LoadFS(fsys, "pvmt.toml")
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Cities) != 2 {
		t.Fatalf("expected 2 cities, got %d", len(cfg.Cities))
	}
	if cfg.Cities[0].Name != "Livermore, CA" {
		t.Errorf("expected Livermore, got %q", cfg.Cities[0].Name)
	}
	if cfg.Cities[1].Slug() != "oakland-ca" {
		t.Errorf("expected oakland-ca slug, got %q", cfg.Cities[1].Slug())
	}
	if cfg.Grid.HexEdgeM != 100 {
		t.Errorf("expected hex_edge_m 100, got %f", cfg.Grid.HexEdgeM)
	}
}

func TestValidateNoCities(t *testing.T) {
	toml := `[grid]
hex_edge_m = 100
`
	fsys := fstest.MapFS{"pvmt.toml": &fstest.MapFile{Data: []byte(toml)}}
	_, err := LoadFS(fsys, "pvmt.toml")
	if err == nil {
		t.Fatal("expected error for no cities")
	}
}

func TestValidateDuplicateCities(t *testing.T) {
	toml := `
[[cities]]
name = "Livermore, CA"
overpass = true

[[cities]]
name = "Livermore, CA"
overpass = true
`
	fsys := fstest.MapFS{"pvmt.toml": &fstest.MapFile{Data: []byte(toml)}}
	_, err := LoadFS(fsys, "pvmt.toml")
	if err == nil {
		t.Fatal("expected error for duplicate city names")
	}
}

func TestResolvedForecast_CityOverride(t *testing.T) {
	cfg := &Config{
		Forecast: ForecastConfig{
			DecayRate:    0.05,
			GrowthRate:   0.01,
			HorizonYears: 20,
			InitialPCI:   85,
		},
	}

	// No per-city override: inherits top-level.
	city := &CityConfig{Name: "Test"}
	fc := cfg.ResolvedForecast(city)
	if fc.DecayRate != 0.05 {
		t.Errorf("expected 0.05, got %f", fc.DecayRate)
	}

	// With per-city override: override wins, unoverridden fields inherit.
	cityOverride := &CityConfig{
		Name: "Test",
		Forecast: &ForecastConfig{
			DecayRate: 0.08,
		},
	}
	fc2 := cfg.ResolvedForecast(cityOverride)
	if fc2.DecayRate != 0.08 {
		t.Errorf("expected 0.08, got %f", fc2.DecayRate)
	}
	if fc2.HorizonYears != 20 {
		t.Errorf("expected the top-level horizon 20, got %d", fc2.HorizonYears)
	}
	if fc2.GrowthRate != 0.01 {
		t.Errorf("expected inherited 0.01, got %f", fc2.GrowthRate)
	}
}

func TestResolvedForecast_InitialPCICityOverride(t *testing.T) {
	cfg := &Config{
		Forecast: ForecastConfig{
			InitialPCI: 85,
			DecayRate:  0.05,
		},
	}

	city := &CityConfig{
		Name:     "Test",
		Forecast: &ForecastConfig{InitialPCI: 77},
	}
	fc := cfg.ResolvedForecast(city)
	if fc.InitialPCI != 77 {
		t.Errorf("expected InitialPCI 77, got %f", fc.InitialPCI)
	}
	if fc.DecayRate != 0.05 {
		t.Errorf("expected inherited DecayRate 0.05, got %f", fc.DecayRate)
	}

	cityNoOverride := &CityConfig{Name: "Default"}
	fc2 := cfg.ResolvedForecast(cityNoOverride)
	if fc2.InitialPCI != 85 {
		t.Errorf("expected inherited InitialPCI 85, got %f", fc2.InitialPCI)
	}
}

// TestNormalizeForecast locks in the clamp/default semantics in one
// place so ResolvedForecast and export.ResolvedTOML can rely on them.
func TestNormalizeForecast(t *testing.T) {
	tests := []struct {
		name      string
		input     ForecastConfig
		wantPCI   float64
		wantYears int
	}{
		{"zeros become defaults", ForecastConfig{}, DefaultInitialPCI, DefaultHorizonYears},
		{"explicit in-range preserved", ForecastConfig{InitialPCI: 77, HorizonYears: 30}, 77, 30},
		{"negative PCI becomes default", ForecastConfig{InitialPCI: -10, HorizonYears: 15}, DefaultInitialPCI, 15},
		{"over-100 PCI becomes default", ForecastConfig{InitialPCI: 150, HorizonYears: 15}, DefaultInitialPCI, 15},
		{"PCI boundary 100 preserved", ForecastConfig{InitialPCI: 100, HorizonYears: 5}, 100, 5},
		{"small positive PCI preserved", ForecastConfig{InitialPCI: 0.5, HorizonYears: 5}, 0.5, 5},
		{"negative HorizonYears becomes default", ForecastConfig{InitialPCI: 77, HorizonYears: -3}, 77, DefaultHorizonYears},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fc := tt.input
			NormalizeForecast(&fc)
			if fc.InitialPCI != tt.wantPCI {
				t.Errorf("InitialPCI = %v, want %v", fc.InitialPCI, tt.wantPCI)
			}
			if fc.HorizonYears != tt.wantYears {
				t.Errorf("HorizonYears = %v, want %v", fc.HorizonYears, tt.wantYears)
			}
		})
	}
}

func TestResolvedHexEdge(t *testing.T) {
	cfg := &Config{Grid: GridConfig{HexEdgeM: 100}}
	city := &CityConfig{Name: "A"}
	if got := cfg.ResolvedHexEdge(city); got != 100 {
		t.Errorf("expected 100, got %f", got)
	}
	cityOverride := &CityConfig{Name: "B", HexEdgeM: 50}
	if got := cfg.ResolvedHexEdge(cityOverride); got != 50 {
		t.Errorf("expected 50, got %f", got)
	}
}

func TestUnitSystem_Precedence(t *testing.T) {
	tests := []struct {
		name string
		env  string // "" means unset
		file string
		want units.System
	}{
		{"env beats file", "metric", "imperial", units.Metric},
		{"file beats default", "", "metric", units.Metric},
		{"default when nothing set", "", "", units.Imperial},
		{"empty env falls through to file", "", "metric", units.Metric},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.env == "" {
				os.Unsetenv("PVMT_UNITS")
				t.Cleanup(func() { os.Unsetenv("PVMT_UNITS") })
			} else {
				t.Setenv("PVMT_UNITS", tt.env)
			}
			cfg := &Config{Display: DisplayConfig{Units: tt.file}}
			if got := cfg.UnitSystem(); got != tt.want {
				t.Errorf("UnitSystem() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestHexEdge_Precedence(t *testing.T) {
	t.Run("env beats file", func(t *testing.T) {
		t.Setenv("PVMT_HEX_EDGE_M", "250")
		cfg := &Config{Grid: GridConfig{HexEdgeM: 100}}
		if got := cfg.ResolvedHexEdge(nil); got != 250 {
			t.Errorf("HexEdge() = %v, want 250", got)
		}
	})
	t.Run("file used when env unset", func(t *testing.T) {
		os.Unsetenv("PVMT_HEX_EDGE_M")
		t.Cleanup(func() { os.Unsetenv("PVMT_HEX_EDGE_M") })
		cfg := &Config{Grid: GridConfig{HexEdgeM: 75}}
		if got := cfg.ResolvedHexEdge(nil); got != 75 {
			t.Errorf("HexEdge() = %v, want 75", got)
		}
	})
	t.Run("default when nothing set", func(t *testing.T) {
		os.Unsetenv("PVMT_HEX_EDGE_M")
		t.Cleanup(func() { os.Unsetenv("PVMT_HEX_EDGE_M") })
		cfg := &Config{}
		if got := cfg.ResolvedHexEdge(nil); got != DefaultHexEdgeM {
			t.Errorf("HexEdge() = %v, want %v", got, DefaultHexEdgeM)
		}
	})
	t.Run("unparseable env falls through to file", func(t *testing.T) {
		t.Setenv("PVMT_HEX_EDGE_M", "not-a-number")
		cfg := &Config{Grid: GridConfig{HexEdgeM: 75}}
		if got := cfg.ResolvedHexEdge(nil); got != 75 {
			t.Errorf("HexEdge() = %v, want 75", got)
		}
	})
	t.Run("non-positive env falls through to file", func(t *testing.T) {
		t.Setenv("PVMT_HEX_EDGE_M", "-5")
		cfg := &Config{Grid: GridConfig{HexEdgeM: 75}}
		if got := cfg.ResolvedHexEdge(nil); got != 75 {
			t.Errorf("HexEdge() = %v, want 75", got)
		}
	})
}

// TestResolvedForecast_EnvYears is the regression guard for the layered
// resolution: PVMT_FORECAST_HORIZON_YEARS must actually reach callers of
// ResolvedForecast, which was not the case before the env layer was
// plumbed through the city-merge path.
func TestResolvedForecast_EnvYears(t *testing.T) {
	t.Setenv("PVMT_FORECAST_HORIZON_YEARS", "5")
	cfg := &Config{Forecast: ForecastConfig{HorizonYears: 20, InitialPCI: 85}}
	fc := cfg.ResolvedForecast(&CityConfig{Name: "Test"})
	if fc.HorizonYears != 5 {
		t.Errorf("expected env override to win, got %d", fc.HorizonYears)
	}
}

// TestResolvedForecast_EnvYearsNonPositiveIgnored guards the validation
// on the env-parse path: zero and negative values must not silently
// corrupt the forecast horizon.
func TestResolvedForecast_EnvYearsNonPositiveIgnored(t *testing.T) {
	t.Setenv("PVMT_FORECAST_HORIZON_YEARS", "0")
	cfg := &Config{Forecast: ForecastConfig{HorizonYears: 20, InitialPCI: 85}}
	fc := cfg.ResolvedForecast(&CityConfig{Name: "Test"})
	if fc.HorizonYears != 20 {
		t.Errorf("invalid env should fall through to file, got %d", fc.HorizonYears)
	}
}

// TestResolvedForecast_EnvInitialPCIClamped is the range-clamp guard:
// an out-of-range env value must be rejected at the resolve site so the
// forecast math never sees a PCI > 100 or ≤ 0.
func TestResolvedForecast_EnvInitialPCIClamped(t *testing.T) {
	t.Setenv("PVMT_FORECAST_INITIAL_PCI", "500")
	cfg := &Config{Forecast: ForecastConfig{InitialPCI: 70, HorizonYears: 20}}
	fc := cfg.ResolvedForecast(&CityConfig{Name: "Test"})
	if fc.InitialPCI != 70 {
		t.Errorf("out-of-range env should fall through to file value 70, got %f", fc.InitialPCI)
	}
}

// TestResolvedForecast_EnvBeatsCity covers the precedence ordering:
// env > city > top-level. Without this, a future refactor could silently
// swap the order and break user expectations.
func TestResolvedForecast_EnvBeatsCity(t *testing.T) {
	t.Setenv("PVMT_FORECAST_HORIZON_YEARS", "7")
	cfg := &Config{Forecast: ForecastConfig{HorizonYears: 20, InitialPCI: 85}}
	city := &CityConfig{Name: "Test", Forecast: &ForecastConfig{HorizonYears: 15}}
	fc := cfg.ResolvedForecast(city)
	if fc.HorizonYears != 7 {
		t.Errorf("env should beat city override, got %d", fc.HorizonYears)
	}
}

// TestResolvedForecast_DefaultsApplied confirms ResolvedForecast returns
// fully-normalized fields even when file and city leave everything zero, or
// there is no city.
// This is the invariant that lets callers read fc.InitialPCI / fc.HorizonYears
// directly without re-checking.
func TestResolvedForecast_DefaultsApplied(t *testing.T) {
	cfg := &Config{Forecast: ForecastConfig{}} // all zeros
	for name, city := range map[string]*CityConfig{"city": {Name: "Test"}, "nil city": nil} {
		fc := cfg.ResolvedForecast(city)
		if fc.InitialPCI != DefaultInitialPCI {
			t.Errorf("%s: InitialPCI = %v, want %v", name, fc.InitialPCI, DefaultInitialPCI)
		}
		if fc.HorizonYears != DefaultHorizonYears {
			t.Errorf("%s: HorizonYears = %v, want %v", name, fc.HorizonYears, DefaultHorizonYears)
		}
	}
}

// TestLoad verifies that Load sets an absolute-style SourcePath that
// callers can later hand back to os.ReadFile, unlike LoadFS which sets
// the fs-relative name.
func TestLoad(t *testing.T) {
	dir := t.TempDir()
	path := dir + "/pvmt.toml"
	data := []byte(`[[cities]]
name = "Testville"
overpass = true
`)
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.SourcePath != path {
		t.Errorf("SourcePath = %q, want %q", cfg.SourcePath, path)
	}
	if len(cfg.Cities) != 1 || cfg.Cities[0].Name != "Testville" {
		t.Errorf("unexpected cities: %+v", cfg.Cities)
	}
}

// TestLoad_ConfigIDDefault verifies that Load fills ConfigID with a
// deterministic 16-hex sha256 prefix of the absolute path when the TOML
// did not set config_id explicitly.
func TestLoad_ConfigIDDefault(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "pvmt.toml")
	if err := os.WriteFile(path, []byte(`[[cities]]
name = "Hashville"
overpass = true
`), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.ConfigID) != 16 {
		t.Errorf("ConfigID = %q, want 16-char hex", cfg.ConfigID)
	}
	for _, r := range cfg.ConfigID {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			t.Errorf("ConfigID = %q contains non-hex character %q", cfg.ConfigID, r)
			break
		}
	}

	// Determinism: a second load of the same absolute path produces
	// the same ConfigID.
	cfg2, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg2.ConfigID != cfg.ConfigID {
		t.Errorf("ConfigID not deterministic: first=%q second=%q", cfg.ConfigID, cfg2.ConfigID)
	}
}

// TestLoad_ConfigIDExplicit verifies that a user-supplied config_id in
// the TOML wins over the auto-computed default. This is the escape
// hatch for power users who want a key stable across repo moves /
// renames / cross-machine sharing.
func TestLoad_ConfigIDExplicit(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "pvmt.toml")
	if err := os.WriteFile(path, []byte(`config_id = "my-stable-id"
[[cities]]
name = "Explictville"
overpass = true
`), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ConfigID != "my-stable-id" {
		t.Errorf("ConfigID = %q, want %q (user override should win)", cfg.ConfigID, "my-stable-id")
	}
}

// TestLoad_ConfigIDStableAcrossPathSpellings: the same file loaded via an absolute path and via a relative
// path (different cwd) must produce the same ConfigID, since both
// callers should reach the same cities row.
func TestLoad_ConfigIDStableAcrossPathSpellings(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "pvmt.toml")
	if err := os.WriteFile(path, []byte(`[[cities]]
name = "Stableville"
overpass = true
`), 0o644); err != nil {
		t.Fatal(err)
	}

	cfgAbs, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	cfgRel, err := Load("pvmt.toml")
	if err != nil {
		t.Fatal(err)
	}

	if cfgAbs.ConfigID != cfgRel.ConfigID {
		t.Errorf("ConfigID mismatch: abs=%q rel=%q", cfgAbs.ConfigID, cfgRel.ConfigID)
	}
}

// TestLoad_MissingFileReportsFullPath locks in the B2 fix: a bad
// --config path must surface in the error so the user can see which
// path they mistyped. The old LoadFS-delegating Load leaked only the
// basename.
func TestLoad_MissingFileReportsFullPath(t *testing.T) {
	dir := t.TempDir()
	path := dir + "/does-not-exist.toml"
	_, err := Load(path)
	if err == nil {
		t.Fatal("expected error for missing file")
	}
	if !strings.Contains(err.Error(), path) {
		t.Errorf("error %q should contain full path %q", err.Error(), path)
	}
}

// TestResolvedForecast_NilCity guards the B3 fix: ResolvedForecast must
// tolerate a nil *CityConfig and return fully-normalized defaults,
// rather than panicking on a nil city deref inside the merge.
func TestResolvedForecast_NilCity(t *testing.T) {
	cfg := &Config{Forecast: ForecastConfig{HorizonYears: 15, InitialPCI: 70}}
	fc := cfg.ResolvedForecast(nil)
	if fc.HorizonYears != 15 {
		t.Errorf("HorizonYears = %d, want 15 (top-level preserved)", fc.HorizonYears)
	}
	if fc.InitialPCI != 70 {
		t.Errorf("InitialPCI = %v, want 70 (top-level preserved)", fc.InitialPCI)
	}
}

// TestFindAndLoad_StartDir is the base case for the walk-up search:
// pvmt.toml in the starting directory must be picked up directly.
func TestFindAndLoad_StartDir(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "pvmt.toml")
	if err := os.WriteFile(path, []byte(`[[cities]]
name = "Here"
overpass = true
`), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := FindAndLoad(dir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.SourcePath != path {
		t.Errorf("SourcePath = %q, want %q", cfg.SourcePath, path)
	}
	if len(cfg.Cities) != 1 || cfg.Cities[0].Name != "Here" {
		t.Errorf("unexpected cities: %+v", cfg.Cities)
	}
}

// TestFindAndLoad_WalksUp guards the central walk-up invariant: starting
// from a deep subdirectory must climb to an ancestor pvmt.toml. This is
// what lets `pvmt` work from anywhere inside a project tree.
func TestFindAndLoad_WalksUp(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "pvmt.toml")
	if err := os.WriteFile(path, []byte(`[[cities]]
name = "Up"
overpass = true
`), 0o644); err != nil {
		t.Fatal(err)
	}
	deep := filepath.Join(root, "a", "b", "c")
	if err := os.MkdirAll(deep, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg, err := FindAndLoad(deep)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.SourcePath != path {
		t.Errorf("SourcePath = %q, want %q", cfg.SourcePath, path)
	}
}

// TestFindAndLoad_StatErrorIsNotAbsent: a directory the search cannot look
// into is an error, not "no pvmt.toml here". Walking past it would load an
// ancestor's config (or none) while the closer one is merely unreadable.
func TestFindAndLoad_StatErrorIsNotAbsent(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "pvmt.toml"), []byte(`[[cities]]
name = "Ancestor"
overpass = true
`), 0o644); err != nil {
		t.Fatal(err)
	}
	locked := filepath.Join(root, "locked")
	start := filepath.Join(locked, "inner")
	if err := os.MkdirAll(start, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(locked, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o700) })

	cfg, err := FindAndLoad(start)
	if !errors.Is(err, os.ErrPermission) {
		t.Errorf("FindAndLoad() = (%v, %v), want a permission error, not the ancestor's config", cfg, err)
	}
}

// TestFindAndLoad_FirstMatchWins covers the precedence rule: when both
// the start dir and an ancestor have pvmt.toml, the closer one wins.
// Without this guard, a future refactor could invert the walk order.
func TestFindAndLoad_FirstMatchWins(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "pvmt.toml"), []byte(`[[cities]]
name = "Ancestor"
overpass = true
`), 0o644); err != nil {
		t.Fatal(err)
	}
	child := filepath.Join(root, "child")
	if err := os.MkdirAll(child, 0o755); err != nil {
		t.Fatal(err)
	}
	childPath := filepath.Join(child, "pvmt.toml")
	if err := os.WriteFile(childPath, []byte(`[[cities]]
name = "Child"
overpass = true
`), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := FindAndLoad(child)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.SourcePath != childPath {
		t.Errorf("SourcePath = %q, want %q (closer wins)", cfg.SourcePath, childPath)
	}
	if cfg.Cities[0].Name != "Child" {
		t.Errorf("expected Child to win, got %q", cfg.Cities[0].Name)
	}
}

// TestFindAndLoad_NotFound locks in the typed-sentinel contract:
// callers (the factory boundary) check errors.Is(err, ErrConfigNotFound)
// to attach the hint.Withf remediation hint. A plain wrapped error
// would silently break that hint.
func TestFindAndLoad_NotFound(t *testing.T) {
	dir := t.TempDir()
	_, err := FindAndLoad(dir)
	if !errors.Is(err, ErrConfigNotFound) {
		t.Fatalf("expected ErrConfigNotFound, got %v", err)
	}
}

// TestResolvedForecast_EnvYearsOverMaximumIgnored holds the env layer to the
// horizon bound the file layer is validated against: the env value never
// passes through Validate.
func TestResolvedForecast_EnvYearsOverMaximumIgnored(t *testing.T) {
	cfg := &Config{Forecast: ForecastConfig{HorizonYears: 20}}
	t.Setenv("PVMT_FORECAST_HORIZON_YEARS", strconv.Itoa(forecast.MaxHorizonYears+1))
	if got := cfg.ResolvedForecast(nil).HorizonYears; got != 20 {
		t.Errorf("an env horizon over the maximum should fall through to the file, got %d", got)
	}
	t.Setenv("PVMT_FORECAST_HORIZON_YEARS", strconv.Itoa(forecast.MaxHorizonYears))
	if got := cfg.ResolvedForecast(nil).HorizonYears; got != forecast.MaxHorizonYears {
		t.Errorf("the maximum horizon should be honored, got %d", got)
	}
}

// TestForecastDefaults_OneStep pins the three places that fill the forecast
// defaults to one answer: NormalizeForecast, the layered resolve, and the
// horizon an [[include]] is checked against.
func TestForecastDefaults_OneStep(t *testing.T) {
	for _, fc := range []ForecastConfig{
		{},
		{InitialPCI: 77, HorizonYears: 15, CostMultiplier: 1.5},
		{InitialPCI: -10, HorizonYears: -3, CostMultiplier: -1},
		{InitialPCI: 150},
		{InitialPCI: 100, HorizonYears: 1},
	} {
		normalized := fc
		NormalizeForecast(&normalized)

		cfg := &Config{Forecast: fc}
		resolved, prov := cfg.resolveForecast(nil)
		if resolved.InitialPCI != normalized.InitialPCI || resolved.HorizonYears != normalized.HorizonYears ||
			resolved.CostMultiplier != normalized.CostMultiplier {
			t.Errorf("%+v: resolveForecast = (pci %v, years %v, multiplier %v), NormalizeForecast = (pci %v, years %v, multiplier %v)",
				fc, resolved.InitialPCI, resolved.HorizonYears, resolved.CostMultiplier,
				normalized.InitialPCI, normalized.HorizonYears, normalized.CostMultiplier)
		}
		if got := fileHorizon(cfg); got != normalized.HorizonYears {
			t.Errorf("%+v: fileHorizon = %d, NormalizeForecast years = %d", fc, got, normalized.HorizonYears)
		}
		// A field is labeled default exactly when the default step filled it.
		for name, c := range map[string]struct {
			filled bool
			src    Source
		}{
			"initial_pci":     {normalized.InitialPCI != fc.InitialPCI, prov.InitialPCI},
			"years":           {normalized.HorizonYears != fc.HorizonYears, prov.HorizonYears},
			"cost_multiplier": {normalized.CostMultiplier != fc.CostMultiplier, prov.CostMultiplier},
		} {
			if isDefault := c.src.Kind == SourceDefault; isDefault != c.filled {
				t.Errorf("%+v: %s source = %v, but default filled = %v", fc, name, c.src, c.filled)
			}
		}
	}
}
