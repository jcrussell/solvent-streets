package config

import (
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/jcrussell/solvent-streets/internal/forecast"
)

func TestForecastConfig_Validate_RejectsBad(t *testing.T) {
	cases := map[string]ForecastConfig{
		"initial too high":    {InitialPCI: 200},
		"initial negative":    {InitialPCI: -5},
		"decay negative":      {DecayRate: -0.1},
		"decay too high":      {DecayRate: 1.5},
		"growth too high":     {GrowthRate: 1.5},
		"growth too negative": {GrowthRate: -1.0},
		"years negative":      {HorizonYears: -1},
		"years over maximum":  {HorizonYears: forecast.MaxHorizonYears + 1},
		"tier negative cost":  {CostTiers: []CostTierCfg{{MinPCI: 0, MaxPCI: 40, CostPerSqM: -5, Label: "x"}}},
		"tier zero cost":      {CostTiers: []CostTierCfg{{MinPCI: 0, MaxPCI: 40, CostPerSqM: 0, Label: "x"}}},
		"tier inverted band":  {CostTiers: []CostTierCfg{{MinPCI: 70, MaxPCI: 40, CostPerSqM: 5, Label: "x"}}},
		"tier min negative":   {CostTiers: []CostTierCfg{{MinPCI: -1, MaxPCI: 40, CostPerSqM: 5, Label: "x"}}},
		"tier max over 101":   {CostTiers: []CostTierCfg{{MinPCI: 0, MaxPCI: 150, CostPerSqM: 5, Label: "x"}}},
		// NaN is false against every ordered comparison, so a tier check
		// written as one admits it, and a NaN tier kills `pvmt export` at
		// json.Marshal, after ingest and compute have run.
		"tier NaN cost":    {CostTiers: []CostTierCfg{{MinPCI: 0, MaxPCI: 40, CostPerSqM: math.NaN(), Label: "x"}}},
		"tier +Inf cost":   {CostTiers: []CostTierCfg{{MinPCI: 0, MaxPCI: 40, CostPerSqM: math.Inf(1), Label: "x"}}},
		"tier NaN min":     {CostTiers: []CostTierCfg{{MinPCI: math.NaN(), MaxPCI: 40, CostPerSqM: 5, Label: "x"}}},
		"tier NaN max":     {CostTiers: []CostTierCfg{{MinPCI: 0, MaxPCI: math.NaN(), CostPerSqM: 5, Label: "x"}}},
		"tier +Inf max":    {CostTiers: []CostTierCfg{{MinPCI: 0, MaxPCI: math.Inf(1), CostPerSqM: 5, Label: "x"}}},
		"tier empty label": {CostTiers: []CostTierCfg{{MinPCI: 0, MaxPCI: 40, CostPerSqM: 5, Label: ""}}},
		// NaN is the case a bare range check cannot catch: every ordered
		// comparison against it is false, so `x < 0 || x > 100` admits it and
		// the value reaches `pvmt forecast`, which prints "Initial PCI: NaN"
		// and every dollar column as NaN with exit code 0. cost_multiplier was
		// already covered by its `!(x > 0 && x <= 5)` form; these five were not.
		"initial NaN": {InitialPCI: math.NaN()},
		"decay NaN":   {DecayRate: math.NaN()},
		"growth NaN":  {GrowthRate: math.NaN()},
		"budget NaN":  {CurrentBudget: math.NaN()},
		"cycle NaN":   {TreatmentCycleYears: math.NaN()},
		// +Inf slips past every "must be non-negative" check for the same
		// reason a negative literal does not.
		"budget +Inf":  {CurrentBudget: math.Inf(1)},
		"initial +Inf": {InitialPCI: math.Inf(1)},
		"cycle +Inf":   {TreatmentCycleYears: math.Inf(1)},
	}
	for name, fc := range cases {
		t.Run(name, func(t *testing.T) {
			if err := fc.Validate(); err == nil {
				t.Errorf("expected error for %+v, got nil", fc)
			}
		})
	}
}

func TestForecastConfig_Validate_AcceptsOK(t *testing.T) {
	ok := ForecastConfig{InitialPCI: 85, DecayRate: 0.05, GrowthRate: 0.02, HorizonYears: 20}
	if err := ok.Validate(); err != nil {
		t.Errorf("unexpected error: %v", err)
	}
	// A valid four-tier custom schedule (the los-angeles-ca example shape).
	customTiers := ForecastConfig{
		InitialPCI: 80,
		CostTiers: []CostTierCfg{
			{MinPCI: 0, MaxPCI: 25, CostPerSqM: 150, Label: "Failed"},
			{MinPCI: 25, MaxPCI: 50, CostPerSqM: 90, Label: "Poor"},
			{MinPCI: 50, MaxPCI: 70, CostPerSqM: 50, Label: "Fair"},
			{MinPCI: 70, MaxPCI: 101, CostPerSqM: 5, Label: "Good"},
		},
	}
	if err := customTiers.Validate(); err != nil {
		t.Errorf("valid custom cost_tiers rejected: %v", err)
	}
	zero := ForecastConfig{}
	if err := zero.Validate(); err != nil {
		t.Errorf("zero values must be allowed (used as 'default' sentinels): %v", err)
	}
	longest := ForecastConfig{HorizonYears: forecast.MaxHorizonYears}
	if err := longest.Validate(); err != nil {
		t.Errorf("the maximum horizon must be allowed: %v", err)
	}
}

// TestConfig_Validate_HexEdgeNonNegative:
// a negative hex_edge_m at any layer is rejected, and the failure chains
// to ErrInvalidConfig so the cmdutil boundary can map it to FlagError.
// Zero is explicitly accepted because HexEdge() falls back to default.
//
// The floor is MinHexEdgeM, not zero: rejecting only negatives would leave
// `hex_edge_m = 1` accepted everywhere, and cell count grows as
// 1/edge², so that typo OOM-kills compute with no diagnostic. The valid subtest
// is the load-bearing half -- it pins that 0 (meaning "unset") and the floor
// itself stay accepted, so the new gate cannot creep into rejecting a config
// that must keep loading.
func TestConfig_Validate_HexEdgeNonNegative(t *testing.T) {
	cases := map[string]Config{
		"top-level negative": {
			Grid:   GridConfig{HexEdgeM: -10},
			Cities: []CityConfig{{Name: "Oakland", Overpass: true}},
		},
		"per-city negative": {
			Cities: []CityConfig{{Name: "Oakland", Overpass: true, HexEdgeM: -1}},
		},
		// Positive but below MinHexEdgeM. Cell count
		// grows as 1/edge², so a mistyped decimal point here is an OOM kill
		// mid-compute with no diagnostic. Rejected at both layers.
		"top-level below floor": {
			Grid:   GridConfig{HexEdgeM: 1},
			Cities: []CityConfig{{Name: "Oakland", Overpass: true}},
		},
		"per-city below floor": {
			Cities: []CityConfig{{Name: "Oakland", Overpass: true, HexEdgeM: 1}},
		},
	}
	for name, cfg := range cases {
		t.Run(name, func(t *testing.T) {
			err := cfg.Validate()
			if err == nil {
				t.Fatal("expected error for out-of-range hex_edge_m, got nil")
			}
			if !errors.Is(err, ErrInvalidConfig) {
				t.Errorf("error %v does not chain to ErrInvalidConfig", err)
			}
		})
	}

	valid := map[string]Config{
		// 0 means "unset" at both layers; resolveHexEdge falls back to
		// DefaultHexEdgeM. The floor must not swallow it.
		"top-level zero": {
			Grid:   GridConfig{HexEdgeM: 0},
			Cities: []CityConfig{{Name: "Oakland", Overpass: true}},
		},
		"per-city zero": {
			Cities: []CityConfig{{Name: "Oakland", Overpass: true, HexEdgeM: 0}},
		},
		"exactly the floor": {
			Grid:   GridConfig{HexEdgeM: MinHexEdgeM},
			Cities: []CityConfig{{Name: "Oakland", Overpass: true}},
		},
		// The finest grid any shipped example uses (greater-boston-ma's
		// Cambridge/Somerville). If the floor ever rises above this, every
		// one of those configs stops loading.
		"finest shipped example": {
			Cities: []CityConfig{{Name: "Cambridge", Overpass: true, HexEdgeM: 60}},
		},
	}
	for name, cfg := range valid {
		t.Run(name, func(t *testing.T) {
			if err := cfg.Validate(); err != nil {
				t.Fatalf("expected valid hex_edge_m to pass, got %v", err)
			}
		})
	}
}

// TestConfig_Validate_DisplayUnits: an unknown
// display.units is rejected up front (chaining to ErrInvalidConfig) rather than
// silently resolving to imperial via ParseSystem's default. Empty is allowed
// (means "use the default"), and the canonical/normalized spellings pass.
func TestConfig_Validate_DisplayUnits(t *testing.T) {
	city := []CityConfig{{Name: "Oakland", Overpass: true}}

	bad := map[string]string{
		"typo":       "metirc",
		"wrong word": "metres", //nolint:misspell // the British spelling is the input under test
		"nonsense":   "furlongs",
	}
	for name, u := range bad {
		t.Run("reject_"+name, func(t *testing.T) {
			cfg := Config{Display: DisplayConfig{Units: u}, Cities: city}
			err := cfg.Validate()
			if err == nil {
				t.Fatalf("expected error for display.units=%q, got nil", u)
			}
			if !errors.Is(err, ErrInvalidConfig) {
				t.Errorf("error %v does not chain to ErrInvalidConfig", err)
			}
		})
	}

	for _, u := range []string{"", "metric", "imperial", "Metric", " imperial "} {
		t.Run("accept_"+u, func(t *testing.T) {
			cfg := Config{Display: DisplayConfig{Units: u}, Cities: city}
			if err := cfg.Validate(); err != nil {
				t.Errorf("display.units=%q should be accepted, got %v", u, err)
			}
		})
	}
}

// TestConfig_MinHexArea_FallsBackToDefault pins the resolved-value
// contract: an unset (zero) or negative DisplayConfig.MinHexArea uses
// DefaultMinHexArea at read time, while a positive override wins. The
// validator rejects strictly-negative values up front, so the runtime
// only sees zero (= default) or positive overrides.
func TestConfig_MinHexArea_FallsBackToDefault(t *testing.T) {
	cases := map[string]struct {
		set  float64
		want float64
	}{
		"unset":         {0, DefaultMinHexArea},
		"override 500":  {500, 500},
		"override 50":   {50, 50},
		"override tiny": {0.01, 0.01},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			c := &Config{Grid: GridConfig{MinHexArea: tc.set}}
			if got := c.ResolvedMinHexArea(nil); got != tc.want {
				t.Errorf("MinHexArea() = %v; want %v", got, tc.want)
			}
		})
	}
}

// TestSiteURL: export.site_url is an http(s) address with nothing after its
// path, and always reads back as the folder the site's first page is.
func TestSiteURL(t *testing.T) {
	for in, want := range map[string]string{
		"":                             "",
		"https://example.org":          "https://example.org/",
		"https://example.org/streets":  "https://example.org/streets/",
		"http://localhost:8000/a/b/":   "http://localhost:8000/a/b/",
		"example.org/streets":          "refused",
		"/streets/":                    "refused",
		"ftp://example.org/":           "refused",
		"https://":                     "refused",
		"https://example.org/?a=b":     "refused",
		"https://example.org/#streets": "refused",
		"https://me:pw@example.org/":   "refused",
	} {
		c := &Config{Export: ExportConfig{SiteURL: in}, Cities: []CityConfig{{Name: "Reno, NV", Overpass: true}}}
		err := c.Validate()
		if want == "refused" {
			if !errors.Is(err, ErrInvalidConfig) || !strings.Contains(err.Error(), "export.site_url") {
				t.Errorf("%q: error = %v, want ErrInvalidConfig naming export.site_url", in, err)
			}
			continue
		}
		if err != nil || c.SiteURL() != want {
			t.Errorf("SiteURL() of %q = %q (%v), want %q", in, c.SiteURL(), err, want)
		}
	}
}

// TestLoad_DefaultCity: export.default_city takes a city's name or slug, may
// name a city an [[include]] brings in, and is refused when it names none.
func TestLoad_DefaultCity(t *testing.T) {
	const cities = "[[cities]]\nname = \"Reno, NV\"\noverpass = true\n"
	for name, tc := range map[string]struct {
		value, want string
		include     bool
	}{
		"unset":            {},
		"name":             {value: "Reno, NV", want: "reno-nv"},
		"slug":             {value: "reno-nv", want: "reno-nv"},
		"included city":    {value: "Reno, NV", want: "reno-nv", include: true},
		"unknown":          {value: "Rneo, NV"},
		"unknown, include": {value: "Rneo, NV", include: true},
		"no letters":       {value: "?"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			export := ""
			if tc.value != "" {
				export = "[export]\ndefault_city = \"" + tc.value + "\"\n"
			}
			body := export + cities
			if tc.include {
				if err := os.WriteFile(filepath.Join(dir, "child.toml"), []byte(cities), 0o600); err != nil {
					t.Fatal(err)
				}
				body = export + "[[include]]\npath = \"child.toml\"\ntags = [\"T\"]\n"
			}
			path := filepath.Join(dir, "pvmt.toml")
			if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
			cfg, err := Load(path)
			if tc.value != "" && tc.want == "" {
				if !errors.Is(err, ErrInvalidConfig) || !strings.Contains(err.Error(), "export.default_city") {
					t.Fatalf("Load error = %v, want ErrInvalidConfig naming export.default_city", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got := cfg.DefaultCitySlug(); got != tc.want {
				t.Errorf("DefaultCitySlug() = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestConfig_CoordinateDecimals_FallsBackToDefault pins the resolved-value
// contract for the hex GeoJSON precision knob: an unset (zero) or negative
// Export.CoordinateDecimals uses DefaultCoordinateDecimals at read time,
// while a positive override wins. Mirrors MinHexArea's accessor shape so
// every "config knob with a default" follows one pattern.
func TestConfig_CoordinateDecimals_FallsBackToDefault(t *testing.T) {
	cases := map[string]struct {
		set  int
		want int
	}{
		"unset":       {0, DefaultCoordinateDecimals},
		"override 7":  {7, 7},
		"override 5":  {5, 5},
		"override 10": {10, 10},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			c := &Config{Export: ExportConfig{CoordinateDecimals: tc.set}}
			if got := c.CoordinateDecimals(); got != tc.want {
				t.Errorf("CoordinateDecimals() = %v; want %v", got, tc.want)
			}
		})
	}
}

// TestConfig_BoundarySimplifyM_FallsBackToDefault pins the one place this knob
// deliberately DIVERGES from CoordinateDecimals above: it keys on
// zero-vs-nonzero, not on positive. A negative tolerance is the documented
// byte-exact opt-out, so folding it into the default (as a `> 0` resolver
// would) makes the opt-out unreachable from config.
func TestConfig_BoundarySimplifyM_FallsBackToDefault(t *testing.T) {
	cases := map[string]struct {
		set  float64
		want float64
	}{
		"unset":        {0, DefaultBoundarySimplifyM},
		"override 25":  {25, 25},
		"override 0.5": {0.5, 0.5},
		"negative opts out of simplification, does NOT take the default": {-1, -1},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			c := &Config{Export: ExportConfig{BoundarySimplifyM: tc.set}}
			if got := c.BoundarySimplifyM(); got != tc.want {
				t.Errorf("BoundarySimplifyM() = %v; want %v", got, tc.want)
			}
		})
	}
}

// TestConfig_Validate_BoundarySimplifyM covers the non-obvious rejections. NaN
// is the one that matters: TOML accepts the `nan` literal, every ordered
// comparison against it is false so a range check alone lets it through, and
// simplefeatures' RDP never terminates on a NaN threshold — the export hangs
// instead of failing. Negatives stay legal; they are the opt-out.
func TestConfig_Validate_BoundarySimplifyM(t *testing.T) {
	cases := map[string]struct {
		set     float64
		wantErr bool
	}{
		"default":       {0, false},
		"10 m":          {10, false},
		"negative":      {-1, false},
		"at max":        {1000, false},
		"over max":      {1000.1, true},
		"NaN hangs RDP": {math.NaN(), true},
		"+Inf":          {math.Inf(1), true},
		"-Inf":          {math.Inf(-1), true},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			cfg := Config{
				Cities: []CityConfig{{Name: "Oakland", Overpass: true}},
				Export: ExportConfig{BoundarySimplifyM: tc.set},
			}
			err := cfg.Validate()
			if tc.wantErr && err == nil {
				t.Fatalf("Validate() = nil; want an error for boundary_simplify_m %g", tc.set)
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("Validate() = %v; want nil for boundary_simplify_m %g", err, tc.set)
			}
			if tc.wantErr && !errors.Is(err, ErrInvalidConfig) {
				t.Errorf("error %v does not wrap ErrInvalidConfig", err)
			}
		})
	}
}

// TestLoadFS_BoundarySimplifyM_RejectsNaNLiteral closes the loop through the
// actual ingress path. TOML has a `nan` float literal and BurntSushi decodes it
// without error, so this is reachable from a real pvmt.toml — and it is the one
// bad value a range check cannot catch, since every ordered comparison against
// NaN is false. Left unguarded it does not misconfigure the export, it HANGS it.
func TestLoadFS_BoundarySimplifyM_RejectsNaNLiteral(t *testing.T) {
	for _, lit := range []string{"nan", "inf", "-inf"} {
		t.Run(lit, func(t *testing.T) {
			toml := "[export]\nboundary_simplify_m = " + lit + "\n\n[[cities]]\nname = \"Oakland, CA\"\n"
			fsys := fstest.MapFS{"pvmt.toml": &fstest.MapFile{Data: []byte(toml)}}
			_, err := LoadFS(fsys, "pvmt.toml")
			if err == nil {
				t.Fatalf("boundary_simplify_m = %s loaded clean; want a validation error", lit)
			}
			if !errors.Is(err, ErrInvalidConfig) {
				t.Errorf("error %v does not chain to ErrInvalidConfig", err)
			}
		})
	}
}

func TestConfig_Validate_BoundaryRelationID_RejectsNegative(t *testing.T) {
	cfg := Config{
		Cities: []CityConfig{{Name: "Oakland", Overpass: true, BoundaryRelationID: -1}},
	}
	err := cfg.Validate()
	if err == nil {
		t.Fatal("expected error for negative boundary_relation_id, got nil")
	}
	if !errors.Is(err, ErrInvalidConfig) {
		t.Errorf("error %v does not chain to ErrInvalidConfig", err)
	}
}

func TestConfig_Validate_BoundaryRelationID_AcceptsZeroAndPositive(t *testing.T) {
	cases := []int64{0, 1, 171262, 4108817}
	for _, id := range cases {
		cfg := Config{
			Cities: []CityConfig{{Name: "Oakland", Overpass: true, BoundaryRelationID: id}},
		}
		if err := cfg.Validate(); err != nil {
			t.Errorf("Validate() rejected id=%d: %v", id, err)
		}
	}
}

// TestConfig_Validate_Tags_RejectsBlank pins blank tags being caught at the
// config boundary. A blank tag groups the city under the exporter's "untagged"
// bucket instead of a named optgroup — a silent mis-grouping the author never
// asked for. unionTags strips empties, but only for cities arriving through
// [[include]]; a directly declared city reaches the exporter unfiltered.
func TestConfig_Validate_Tags_RejectsBlank(t *testing.T) {
	for _, tag := range []string{"", " ", "\t"} {
		cfg := Config{
			Cities: []CityConfig{{Name: "Oakland", Overpass: true, Tags: []string{"Bay Area", tag}}},
		}
		err := cfg.Validate()
		if err == nil {
			t.Fatalf("expected error for blank tag %q, got nil", tag)
		}
		if !errors.Is(err, ErrInvalidConfig) {
			t.Errorf("tag %q: error %v does not chain to ErrInvalidConfig", tag, err)
		}
	}
}

func TestConfig_Validate_Tags_AcceptsLabels(t *testing.T) {
	cfg := Config{
		Cities: []CityConfig{{Name: "San Jose", Overpass: true, Tags: []string{"Bay Area", "Top 50"}}},
	}
	if err := cfg.Validate(); err != nil {
		t.Errorf("Validate() rejected valid tags: %v", err)
	}
}

// TestLoad_CacheTTL pins the [cache] ttl surface: a Go duration string decodes
// into CacheConfig.TTL, an omitted table leaves it zero (the factory then uses
// cache.DefaultTTL), and a bare number (which the decoder would read as
// nanoseconds) or a duration under MinCacheTTL is rejected at load.
func TestLoad_CacheTTL(t *testing.T) {
	const city = "\n[[cities]]\nname = \"Oakland, CA\"\noverpass = true\n"
	tests := map[string]struct {
		toml    string
		want    time.Duration
		wantErr bool
	}{
		"set":      {toml: "[cache]\nttl = \"48h\"\n" + city, want: 48 * time.Hour},
		"omitted":  {toml: city, want: 0},
		"negative": {toml: "[cache]\nttl = \"-1h\"\n" + city, wantErr: true},
		"zero":     {toml: "[cache]\nttl = \"0s\"\n" + city, wantErr: true},
		"sub-min":  {toml: "[cache]\nttl = \"30s\"\n" + city, wantErr: true},
		"minimum":  {toml: "[cache]\nttl = \"1m\"\n" + city, want: time.Minute},
		"integer":  {toml: "[cache]\nttl = 86400\n" + city, wantErr: true},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			cfg, err := Load(writeTOML(t, t.TempDir(), "pvmt.toml", tc.toml))
			if tc.wantErr {
				if !errors.Is(err, ErrInvalidConfig) {
					t.Fatalf("Load err = %v; want ErrInvalidConfig", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if cfg.Cache.TTL != tc.want {
				t.Errorf("Cache.TTL = %s; want %s", cfg.Cache.TTL, tc.want)
			}
		})
	}
}

// TestLoad_OverpassURL pins the [overpass] url surface: a usable endpoint
// decodes into OverpassConfig.URL, an omitted table leaves it empty (the
// factory then uses ingest.DefaultOverpassURL), and an endpoint that is not
// https, names an IP, carries credentials, a query or a fragment, or is not an
// /interpreter path is rejected at load.
func TestLoad_OverpassURL(t *testing.T) {
	const city = "\n[[cities]]\nname = \"Oakland, CA\"\noverpass = true\n"
	table := func(u string) string { return "[overpass]\nurl = \"" + u + "\"\n" + city }
	tests := map[string]struct {
		toml    string
		want    string
		wantErr string
	}{
		"set":        {toml: table("https://overpass.example.org/api/interpreter"), want: "https://overpass.example.org/api/interpreter"},
		"with port":  {toml: table("https://overpass.example.org:8443/api/interpreter"), want: "https://overpass.example.org:8443/api/interpreter"},
		"omitted":    {toml: city, want: ""},
		"empty":      {toml: table(""), want: ""},
		"http":       {toml: table("http://overpass.example.org/api/interpreter"), wantErr: "https://"},
		"userinfo":   {toml: table("https://u:p@overpass.example.org/api/interpreter"), wantErr: "credentials"},
		"query":      {toml: table("https://overpass.example.org/api/interpreter?key=x"), wantErr: "query"},
		"bare query": {toml: table("https://overpass.example.org/api/interpreter?"), wantErr: "query"},
		"fragment":   {toml: table("https://overpass.example.org/api/interpreter#x"), wantErr: "fragment"},
		"ipv4":       {toml: table("https://203.0.113.7/api/interpreter"), wantErr: "IP address"},
		"ipv6":       {toml: table("https://[2001:db8::1]/api/interpreter"), wantErr: "IP address"},
		"no host":    {toml: table("https:///api/interpreter"), wantErr: "no host"},
		"web page":   {toml: table("https://overpass.example.org/"), wantErr: "/interpreter"},
		"not a URL":  {toml: table("overpass.example.org/api/interpreter"), wantErr: "https://"},
		"bad escape": {toml: table("https://overpass.example.org/%zz/interpreter"), wantErr: "not a valid URL"},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			cfg, err := Load(writeTOML(t, t.TempDir(), "pvmt.toml", tc.toml))
			if tc.wantErr != "" {
				if !errors.Is(err, ErrInvalidConfig) || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("Load err = %v; want ErrInvalidConfig mentioning %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if cfg.Overpass.URL != tc.want {
				t.Errorf("Overpass.URL = %q; want %q", cfg.Overpass.URL, tc.want)
			}
		})
	}
}

// TestOverpassURL_Precedence pins config.OverpassURL's layers: a usable
// PVMT_OVERPASS_URL wins over the file, the file over the default, and a nil
// Config (no pvmt.toml) still honors the env.
func TestOverpassURL_Precedence(t *testing.T) {
	const fileURL = "https://overpass.example.org/api/interpreter"
	const envURL = "https://overpass.example.net/api/interpreter"
	file := &Config{Overpass: OverpassConfig{URL: fileURL}}
	tests := map[string]struct {
		cfg     *Config
		env     string
		want    string
		wantSrc Source
	}{
		"default":       {cfg: &Config{}, want: "", wantSrc: Source{Kind: SourceDefault}},
		"nil config":    {cfg: nil, want: "", wantSrc: Source{Kind: SourceDefault}},
		"file":          {cfg: file, want: fileURL, wantSrc: Source{Kind: SourceFile, Detail: "overpass.url"}},
		"env over file": {cfg: file, env: envURL, want: envURL, wantSrc: Source{Kind: SourceEnv, Detail: EnvOverpassURL}},
		"env, nil cfg":  {cfg: nil, env: envURL, want: envURL, wantSrc: Source{Kind: SourceEnv, Detail: EnvOverpassURL}},
		"bad env":       {cfg: file, env: "https://overpass.example.net/", want: fileURL, wantSrc: Source{Kind: SourceFile, Detail: "overpass.url"}},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Setenv(EnvOverpassURL, tc.env)
			got, src := OverpassURL(tc.cfg)
			if got != tc.want || src != tc.wantSrc {
				t.Errorf("OverpassURL = (%q, %v); want (%q, %v)", got, src, tc.want, tc.wantSrc)
			}
		})
	}
}

func TestConfig_Validate_MinHexArea_RejectsNegative(t *testing.T) {
	cfg := Config{
		Grid:   GridConfig{MinHexArea: -1},
		Cities: []CityConfig{{Name: "Oakland", Overpass: true}},
	}
	err := cfg.Validate()
	if err == nil {
		t.Fatal("expected error for negative min_hex_area, got nil")
	}
	if !errors.Is(err, ErrInvalidConfig) {
		t.Errorf("error %v does not chain to ErrInvalidConfig", err)
	}
}

// TestConfig_Validate_PerCityMinHexArea_RejectsNegative mirrors the top-level
// check for the per-city override: ResolvedMinHexArea guards on `> 0`,
// so a negative literal would silently fall through to the top-level value and
// discard the threshold the author wrote. 0 is allowed — it means "inherit".
func TestConfig_Validate_PerCityMinHexArea_RejectsNegative(t *testing.T) {
	cfg := Config{
		Cities: []CityConfig{{Name: "Oakland", Overpass: true, MinHexArea: -1}},
	}
	err := cfg.Validate()
	if err == nil {
		t.Fatal("expected error for negative cities[].min_hex_area, got nil")
	}
	if !errors.Is(err, ErrInvalidConfig) {
		t.Errorf("error %v does not chain to ErrInvalidConfig", err)
	}
	if !strings.Contains(err.Error(), "min_hex_area") {
		t.Errorf("error %v should name the offending field", err)
	}

	ok := Config{
		Cities: []CityConfig{{Name: "Oakland", Overpass: true, MinHexArea: 0}},
	}
	if err := ok.Validate(); err != nil {
		t.Errorf("cities[].min_hex_area = 0 should be accepted (inherit), got %v", err)
	}
}

// TestConfig_ResolvedMinHexArea pins the per-city resolution chain:
// per-city override > top-level [display] > DefaultMinHexArea, with a nil city
// treated as "no override". Mirrors ResolvedHexEdge, to which the threshold is
// coupled.
func TestConfig_ResolvedMinHexArea(t *testing.T) {
	cases := map[string]struct {
		top  float64
		city *CityConfig
		want float64
	}{
		"nothing set":            {0, &CityConfig{Name: "A"}, DefaultMinHexArea},
		"top level only":         {400, &CityConfig{Name: "A"}, 400},
		"city wins over top":     {400, &CityConfig{Name: "A", MinHexArea: 25}, 25},
		"city wins over default": {0, &CityConfig{Name: "A", MinHexArea: 25}, 25},
		"nil city uses top":      {400, nil, 400},
		"nil city uses default":  {0, nil, DefaultMinHexArea},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			c := &Config{Grid: GridConfig{MinHexArea: tc.top}}
			if got := c.ResolvedMinHexArea(tc.city); got != tc.want {
				t.Errorf("ResolvedMinHexArea() = %v; want %v", got, tc.want)
			}
		})
	}
}

// TestConfig_Validate_CoordinateDecimals: a negative or absurdly large
// export.coordinate_decimals is rejected up front rather than silently
// falling back to DefaultCoordinateDecimals and losing the intended
// precision. 0 means "use the default" and passes.
func TestConfig_Validate_CoordinateDecimals(t *testing.T) {
	city := []CityConfig{{Name: "Oakland", Overpass: true}}

	for name, dec := range map[string]int{"negative": -1, "very negative": -100, "too large": 16, "absurd": 1000} {
		t.Run("reject_"+name, func(t *testing.T) {
			cfg := Config{Export: ExportConfig{CoordinateDecimals: dec}, Cities: city}
			err := cfg.Validate()
			if err == nil {
				t.Fatalf("expected error for coordinate_decimals=%d, got nil", dec)
			}
			if !errors.Is(err, ErrInvalidConfig) {
				t.Errorf("error %v does not chain to ErrInvalidConfig", err)
			}
		})
	}

	for _, dec := range []int{0, 1, 6, 7, 15} {
		t.Run("accept", func(t *testing.T) {
			cfg := Config{Export: ExportConfig{CoordinateDecimals: dec}, Cities: city}
			if err := cfg.Validate(); err != nil {
				t.Errorf("coordinate_decimals=%d should be accepted, got %v", dec, err)
			}
		})
	}
}

// TestConfig_Validate_DataSource: a city with neither overpass
// nor an arcgis_url has no data source and would silently produce an empty
// dataset, so it is rejected (chaining ErrInvalidConfig). A city with either
// source — or both — is accepted.
func TestConfig_Validate_DataSource(t *testing.T) {
	t.Run("reject no source", func(t *testing.T) {
		cfg := Config{Cities: []CityConfig{{Name: "Oakland"}}}
		err := cfg.Validate()
		if err == nil {
			t.Fatal("expected error for a city with no data source, got nil")
		}
		if !errors.Is(err, ErrInvalidConfig) {
			t.Errorf("error %v does not chain to ErrInvalidConfig", err)
		}
	})

	t.Run("reject whitespace arcgis_url", func(t *testing.T) {
		cfg := Config{Cities: []CityConfig{{Name: "Oakland", ArcGISURL: "   "}}}
		if err := cfg.Validate(); err == nil || !errors.Is(err, ErrInvalidConfig) {
			t.Fatalf("whitespace-only arcgis_url should be rejected, got %v", err)
		}
	})

	accept := map[string]CityConfig{
		"overpass only":   {Name: "Oakland", Overpass: true},
		"arcgis only":     {Name: "Oakland", ArcGISURL: "https://example.com/arcgis"},
		"overpass+arcgis": {Name: "Oakland", Overpass: true, ArcGISURL: "https://example.com/arcgis"},
	}
	for name, city := range accept {
		t.Run("accept "+name, func(t *testing.T) {
			cfg := Config{Cities: []CityConfig{city}}
			if err := cfg.Validate(); err != nil {
				t.Errorf("city with a data source should be accepted, got %v", err)
			}
		})
	}
}

// TestParseConfig_RejectsUnknownKeys:
// a typo in a top-level table, scalar field, per-city override, or
// cost tier must fail at load time rather than silently unmarshal to
// the zero value. The error chains to ErrInvalidConfig so the cmdutil
// boundary maps it to a FlagError (exit code 2).
func TestParseConfig_RejectsUnknownKeys(t *testing.T) {
	cases := map[string]struct {
		toml    string
		wantKey string
	}{
		"typo in top-level table": {
			toml: `[forcast]
years = 10

[[cities]]
name = "Oakland, CA"
`,
			wantKey: "forcast",
		},
		"typo in forecast field": {
			toml: `[forecast]
initialpci = 85

[[cities]]
name = "Oakland, CA"
`,
			wantKey: "forecast.initialpci (did you mean initial_pci?)",
		},
		"typo in city field": {
			toml: `[[cities]]
name = "Oakland, CA"
overpas = true
`,
			wantKey: "cities[oakland-ca].overpas (did you mean overpass?)",
		},
		"typo in cost tier": {
			toml: `[[forecast.cost_tiers]]
min_pci = 0
max_pci = 40
cost_per_smq = 100
label = "Reconstruct"

[[cities]]
name = "Oakland, CA"
`,
			wantKey: "forecast.cost_tiers.cost_per_smq (did you mean cost_per_sqm?)",
		},
		"word missing from a key": {
			toml:    "[[cities]]\nname = \"Oakland, CA\"\noverpass = true\n[cities.forecast]\nmultiplier = 5\n",
			wantKey: "cities[oakland-ca].forecast.multiplier (did you mean cost_multiplier?)",
		},
		"near a renamed key": {
			toml:    "[forecast]\nyeers = 20\n[[cities]]\nname = \"Oakland, CA\"\noverpass = true\n",
			wantKey: "forecast.yeers (did you mean horizon_years?)",
		},
		"service key": {
			toml:    "[[services]]\nname = \"fire\"\nturnout = 60\n[[cities]]\nname = \"Oakland, CA\"\noverpass = true\n",
			wantKey: "services[fire].turnout (did you mean turnout_s?)",
		},
		// A [[layers]] section is not a config key, so the unknown-key guard
		// catches it rather than letting it silently no-op.
		"removed layers section": {
			toml: `[[layers]]
name = "sidewalks"
type = "geojson"
path = "sidewalks.geojson"
id_prop = "OBJECTID"

[[cities]]
name = "Oakland, CA"
`,
			wantKey: "layers",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			fsys := fstest.MapFS{"pvmt.toml": &fstest.MapFile{Data: []byte(tc.toml)}}
			_, err := LoadFS(fsys, "pvmt.toml")
			if err == nil {
				t.Fatal("expected error for unknown key, got nil")
			}
			if !errors.Is(err, ErrInvalidConfig) {
				t.Errorf("error %v does not chain to ErrInvalidConfig", err)
			}
			if !strings.Contains(err.Error(), tc.wantKey) {
				t.Errorf("error %q should name the offending key %q", err.Error(), tc.wantKey)
			}
		})
	}
}

func TestConfig_Validate_ErrChainsErrInvalidConfig(t *testing.T) {
	cfg := Config{} // no cities
	err := cfg.Validate()
	if err == nil {
		t.Fatal("expected error for empty cities, got nil")
	}
	if !errors.Is(err, ErrInvalidConfig) {
		t.Errorf("error %v does not chain to ErrInvalidConfig", err)
	}
	if !errors.Is(err, ErrNoCities) {
		t.Errorf("error %v does not chain to ErrNoCities", err)
	}
}

// TestLoadFS_RejectsNonFiniteFloatKnobs sweeps every float knob in the package
// through the real TOML ingress. BurntSushi/toml accepts the `nan`, `inf` and
// `-inf` literals, so all of these are reachable from a hand-written pvmt.toml.
//
// Before the finite guards, this sweep passed for six of the eight knobs below:
// forecast.{decay_rate,growth_rate,current_budget,treatment_cycle_years,
// initial_pci} and grid.min_hex_area all loaded clean with a NaN value, and
// grid.hex_edge_m accepted +Inf. Only forecast.cost_multiplier and
// export.boundary_simplify_m (its own test above) rejected anything.
//
// grid.hex_edge_m is the worst of them: +Inf passes resolveHexEdge's `> 0`
// gate, reaches geo.HexGrid, and yields a silently empty hex layer.
func TestLoadFS_RejectsNonFiniteFloatKnobs(t *testing.T) {
	// %s is the non-finite literal under test.
	knobs := map[string]string{
		"forecast.initial_pci":           "[forecast]\ninitial_pci = %s\n",
		"forecast.decay_rate":            "[forecast]\ndecay_rate = %s\n",
		"forecast.growth_rate":           "[forecast]\ngrowth_rate = %s\n",
		"forecast.current_budget":        "[forecast]\ncurrent_budget = %s\n",
		"forecast.treatment_cycle_years": "[forecast]\ntreatment_cycle_years = %s\n",
		"forecast.cost_multiplier":       "[forecast]\ncost_multiplier = %s\n",
		"forecast.excess_inflation":      "[forecast]\nexcess_inflation = %s\n",
		"grid.min_hex_area":              "[grid]\nmin_hex_area = %s\n",
		"grid.hex_edge_m":                "[grid]\nhex_edge_m = %s\n",
	}
	const city = "\n[[cities]]\nname = \"Oakland, CA\"\noverpass = true\n"
	for knob, tmpl := range knobs {
		for _, lit := range []string{"nan", "inf", "-inf"} {
			t.Run(knob+"="+lit, func(t *testing.T) {
				toml := fmt.Sprintf(tmpl, lit) + city
				fsys := fstest.MapFS{"pvmt.toml": &fstest.MapFile{Data: []byte(toml)}}
				if _, err := LoadFS(fsys, "pvmt.toml"); err == nil {
					t.Fatalf("%s = %s loaded clean; want a validation error", knob, lit)
				}
			})
		}
	}
}

// TestLoadFS_RejectsNonFinitePerCityKnobs mirrors the sweep above for the
// per-city overrides. validateCityFields' comments already promise these track
// the top-level checks; without the finite guard they did not.
func TestLoadFS_RejectsNonFinitePerCityKnobs(t *testing.T) {
	knobs := map[string]string{
		"cities[0].hex_edge_m":           "hex_edge_m = %s\n",
		"cities[0].min_hex_area":         "min_hex_area = %s\n",
		"cities[0].forecast.initial_pci": "[cities.forecast]\ninitial_pci = %s\n",
	}
	for knob, tmpl := range knobs {
		for _, lit := range []string{"nan", "inf", "-inf"} {
			t.Run(knob+"="+lit, func(t *testing.T) {
				toml := "[[cities]]\nname = \"Oakland, CA\"\noverpass = true\n" + fmt.Sprintf(tmpl, lit)
				fsys := fstest.MapFS{"pvmt.toml": &fstest.MapFile{Data: []byte(toml)}}
				if _, err := LoadFS(fsys, "pvmt.toml"); err == nil {
					t.Fatalf("%s = %s loaded clean; want a validation error", knob, lit)
				}
			})
		}
	}
}

// TestLoadFS_RejectsNonFiniteCostTiers closes the gap the first non-finite sweep
// left: it covered the eight scalar knobs but not forecast.cost_tiers, whose
// three floats reach the same seed through the same Validate call. Found in peer
// review of that change.
func TestLoadFS_RejectsNonFiniteCostTiers(t *testing.T) {
	// %s is the non-finite literal under test.
	fields := map[string]string{
		"cost_per_sqm": "min_pci = 0\nmax_pci = 40\ncost_per_sqm = %s\nlabel = \"Failed\"\n",
		"min_pci":      "min_pci = %s\nmax_pci = 40\ncost_per_sqm = 5\nlabel = \"Failed\"\n",
		"max_pci":      "min_pci = 0\nmax_pci = %s\ncost_per_sqm = 5\nlabel = \"Failed\"\n",
	}
	for field, tmpl := range fields {
		for _, lit := range []string{"nan", "inf", "-inf"} {
			t.Run(field+"="+lit, func(t *testing.T) {
				toml := "[[forecast.cost_tiers]]\n" + fmt.Sprintf(tmpl, lit) +
					"\n[[cities]]\nname = \"Oakland, CA\"\noverpass = true\n"
				fsys := fstest.MapFS{"pvmt.toml": &fstest.MapFile{Data: []byte(toml)}}
				if _, err := LoadFS(fsys, "pvmt.toml"); err == nil {
					t.Fatalf("cost_tiers %s = %s loaded clean; want a validation error", field, lit)
				}
			})
		}
	}
}

// TestEnvOverrides_RejectNonFinite pins the OTHER half of the same peer-review
// finding. The env layer wins over the file value and never passes through
// Validate, so the load-time guards on grid.hex_edge_m and forecast.initial_pci
// do not cover it at all.
//
// Each of these was accepted before, and each lands on exactly the failure its
// file-layer twin was fixed for:
//
//	PVMT_HEX_EDGE_M=inf           -> +Inf > 0 is true -> geo.HexGrid -> empty hex layer, exit 0
//	PVMT_FORECAST_INITIAL_PCI=nan -> NaN is false against both <=0 and >100 -> "Initial PCI: NaN", exit 0
//
// The asymmetry is the point: +Inf is the one that escapes the edge check and
// NaN is the one that escapes the PCI range check, so testing a single literal
// against a single knob would have missed one of them.
func TestEnvOverrides_RejectNonFinite(t *testing.T) {
	for _, lit := range []string{"nan", "inf", "-inf", "Infinity"} {
		t.Run("PVMT_HEX_EDGE_M="+lit, func(t *testing.T) {
			t.Setenv("PVMT_HEX_EDGE_M", lit)
			if v, _, ok := hexEdgeFromEnv(); ok {
				t.Errorf("hexEdgeFromEnv accepted %s (%g); a non-finite edge reaches geo.HexGrid "+
					"and exports an empty hex layer with exit 0", lit, v)
			}
			// And the resolver falls back rather than propagating it.
			c := &Config{}
			if got, _ := c.resolveHexEdge(); got != DefaultHexEdgeM {
				t.Errorf("resolveHexEdge() = %g; want the default %g", got, DefaultHexEdgeM)
			}
		})
		t.Run("PVMT_FORECAST_INITIAL_PCI="+lit, func(t *testing.T) {
			t.Setenv("PVMT_FORECAST_INITIAL_PCI", lit)
			if v, ok := envOverride(EnvForecastInitialPCI, parseInitialPCIEnv); ok {
				t.Errorf("parseInitialPCIEnv accepted %s (%g); `pvmt forecast` then prints "+
					"NaN in every column with exit code 0", lit, v)
			}
		})
	}
}

// TestEnvOverrides_StillAcceptFiniteValues: the guards above must not have
// broken the override itself, which is the whole point of the env layer.
func TestEnvOverrides_StillAcceptFiniteValues(t *testing.T) {
	t.Setenv("PVMT_HEX_EDGE_M", "60")
	if v, _, ok := hexEdgeFromEnv(); !ok || v != 60 {
		t.Errorf("hexEdgeFromEnv() = %g, ok %v; want 60, true", v, ok)
	}
	t.Setenv("PVMT_FORECAST_INITIAL_PCI", "72.5")
	if v, ok := envOverride(EnvForecastInitialPCI, parseInitialPCIEnv); !ok || v != 72.5 {
		t.Errorf("parseInitialPCIEnv() = %g, ok %v; want 72.5, true", v, ok)
	}
}

// TestConfig_Validate_Services pins the shape checks on [[services]]
// overrides and [[cities.facilities]]: names required, no duplicate service,
// non-negative finite numbers, lat/lon in range. Known-service membership is
// not checked here (internal/config does not import the registry).
func TestConfig_Validate_Services(t *testing.T) {
	ok := Config{
		Services: []ServiceOverride{{Name: "fire", TurnoutS: new(60.0), TravelThresholdS: new(300.0)}},
		Cities: []CityConfig{{Name: "Oakland, CA", Overpass: true, Facilities: []FacilityConfig{
			{Service: "fire", Name: "Station 1", Lat: 37.8, Lon: -122.27},
		}}},
	}
	if err := ok.Validate(); err != nil {
		t.Fatalf("valid services config rejected: %v", err)
	}
	bad := map[string]Config{
		"service without name":      {Services: []ServiceOverride{{TurnoutS: new(60.0)}}, Cities: []CityConfig{{Name: "O", Overpass: true}}},
		"duplicate service":         {Services: []ServiceOverride{{Name: "fire"}, {Name: "fire"}}, Cities: []CityConfig{{Name: "O", Overpass: true}}},
		"negative turnout":          {Services: []ServiceOverride{{Name: "fire", TurnoutS: new(-1.0)}}, Cities: []CityConfig{{Name: "O", Overpass: true}}},
		"negative threshold":        {Services: []ServiceOverride{{Name: "fire", TravelThresholdS: new(-1.0)}}, Cities: []CityConfig{{Name: "O", Overpass: true}}},
		"facility without service":  {Cities: []CityConfig{{Name: "O", Overpass: true, Facilities: []FacilityConfig{{Lat: 1, Lon: 1}}}}},
		"facility lat out of range": {Cities: []CityConfig{{Name: "O", Overpass: true, Facilities: []FacilityConfig{{Service: "fire", Lat: 91, Lon: 1}}}}},
		"facility lon out of range": {Cities: []CityConfig{{Name: "O", Overpass: true, Facilities: []FacilityConfig{{Service: "fire", Lat: 1, Lon: -181}}}}},
	}
	for name, cfg := range bad {
		err := cfg.Validate()
		if err == nil {
			t.Errorf("%s: expected error", name)
			continue
		}
		if !errors.Is(err, ErrInvalidConfig) {
			t.Errorf("%s: %v does not chain to ErrInvalidConfig", name, err)
		}
	}
}

// TestForecastConfig_Validate_NamesTheTOMLKey pins the wording a user reads:
// the bounds are the forecast package's, the key is pvmt.toml's.
func TestForecastConfig_Validate_NamesTheTOMLKey(t *testing.T) {
	cases := []struct {
		fc   ForecastConfig
		want string
	}{
		{ForecastConfig{InitialPCI: 200}, "forecast.initial_pci 200 out of range (0-100)"},
		{ForecastConfig{HorizonYears: 500}, "forecast.horizon_years 500 out of range (1-200)"},
		{ForecastConfig{CurrentBudget: -1}, "forecast.current_budget -1 must be a non-negative finite number"},
		{ForecastConfig{TreatmentCycleYears: 50}, "forecast.treatment_cycle_years 50 out of range (1-40, or 0 for default)"},
		{
			ForecastConfig{CostTiers: []CostTierCfg{{MinPCI: 0, MaxPCI: 40, CostPerSqM: 0, Label: "x"}}},
			"forecast.cost_tiers[0] (x): cost_per_sqm 0 must be a positive finite number",
		},
	}
	for _, tc := range cases {
		err := tc.fc.Validate()
		if err == nil || err.Error() != tc.want {
			t.Errorf("Validate() = %v, want %q", err, tc.want)
		}
	}
}

// TestValidInitialPCIPredicate pins the one test of "this layer states a starting
// PCI" that the file, city, env and default layers all read.
func TestValidInitialPCIPredicate(t *testing.T) {
	for v, want := range map[float64]bool{
		0: false, -1: false, 0.5: true, 85: true, 100: true, 100.5: false,
	} {
		if got := validInitialPCI(v); got != want {
			t.Errorf("validInitialPCI(%g) = %v, want %v", v, got, want)
		}
	}
	for _, v := range []float64{math.NaN(), math.Inf(1)} {
		if validInitialPCI(v) {
			t.Errorf("validInitialPCI(%g) = true, want false", v)
		}
	}
}

// TestLoad_TopLevelOverpassFlag pins the message for `overpass = true` written
// above the first [[cities]]: it names where the key belongs rather than the
// decoder's type mismatch.
func TestLoad_TopLevelOverpassFlag(t *testing.T) {
	for _, v := range []string{"true", "false"} {
		_, err := Load(writeTOML(t, t.TempDir(), "pvmt.toml",
			"overpass = "+v+"\n\n[[cities]]\nname = \"Oakland, CA\"\n"))
		if !errors.Is(err, ErrInvalidConfig) {
			t.Fatalf("overpass = %s: Load err = %v; want ErrInvalidConfig", v, err)
		}
		if msg := err.Error(); !strings.Contains(msg, "overpass = "+v+" belongs inside [[cities]]") || strings.Contains(msg, "OverpassConfig") {
			t.Errorf("overpass = %s: Load err = %q; want the misplaced-key message, echoing the value, without the Go type", v, msg)
		}
	}
}

// TestUnknownKeys_TableReportedOnce pins that an unknown table is named once,
// not once more for every key inside it, and that a key far from every known
// one gets no suggestion.
func TestUnknownKeys_TableReportedOnce(t *testing.T) {
	_, err := Load(writeTOML(t, t.TempDir(), "pvmt.toml",
		"[layers]\nname = \"x\"\npath = \"y\"\n\n[[cities]]\nname = \"Oakland, CA\"\noverpass = true\n"))
	if !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("Load err = %v; want ErrInvalidConfig", err)
	}
	if msg := err.Error(); !strings.HasSuffix(msg, "unknown config key(s): layers") {
		t.Errorf("Load err = %q; want only the table named, with no suggestion", msg)
	}
}

// TestUnknownKeys_EveryCityNamed pins that an unknown per-city key is
// addressed at each city that sets it.
func TestUnknownKeys_EveryCityNamed(t *testing.T) {
	_, err := Load(writeTOML(t, t.TempDir(), "pvmt.toml",
		"[[cities]]\nname = \"Oakland, CA\"\noverpass = true\nhex_edge = 50\n"+
			"[[cities]]\nname = \"Alameda, CA\"\noverpass = true\n"+
			"[[cities]]\nname = \"Berkeley, CA\"\noverpass = true\nhex_edge = 60\n"))
	want := "unknown config key(s): cities[oakland-ca].hex_edge (did you mean hex_edge_m?), cities[berkeley-ca].hex_edge (did you mean hex_edge_m?)"
	if err == nil || !strings.HasSuffix(err.Error(), want) {
		t.Errorf("Load err = %v; want it to end with exactly %q", err, want)
	}
}

// TestUnknownKeys_AmbiguousSuggestsNothing pins that a key equally near two
// known keys gets no suggestion rather than the alphabetically first one.
func TestUnknownKeys_AmbiguousSuggestsNothing(t *testing.T) {
	_, err := Load(writeTOML(t, t.TempDir(), "pvmt.toml",
		"[forecast]\nrate = 0.01\n[[cities]]\nname = \"Oakland, CA\"\noverpass = true\n"))
	if err == nil || !strings.HasSuffix(err.Error(), "unknown config key(s): forecast.rate") {
		t.Errorf("Load err = %v; want forecast.rate named with no suggestion", err)
	}
}

// TestLoad_RenamedKeys pins that a key pvmt.toml no longer takes fails the load
// with a message naming its replacement, at each place it is set.
func TestLoad_RenamedKeys(t *testing.T) {
	const city = "[[cities]]\nname = \"Oakland, CA\"\noverpass = true\n"
	tests := map[string]struct{ toml, want string }{
		"top-level years": {
			toml: "[forecast]\nyears = 20\n" + city,
			want: "forecast.years was renamed to forecast.horizon_years",
		},
		"per-city years": {
			toml: city + "[cities.forecast]\nyears = 20\n",
			want: "cities[oakland-ca].forecast.years was renamed to forecast.horizon_years",
		},
		"display min_hex_area": {
			toml: "[display]\nmin_hex_area = 200\n" + city,
			want: "display.min_hex_area was renamed to grid.min_hex_area",
		},
		"top-level cost_overhead": {
			toml: "[forecast]\ncost_overhead = 1.5\n" + city,
			want: "forecast.cost_overhead was renamed to forecast.cost_multiplier",
		},
		"per-city cost_overhead": {
			toml: city + "[cities.forecast]\ncost_overhead = 1.5\n",
			want: "cities[oakland-ca].forecast.cost_overhead was renamed to cities[oakland-ca].forecast.cost_multiplier",
		},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := Load(writeTOML(t, t.TempDir(), "pvmt.toml", tc.toml))
			if !errors.Is(err, ErrInvalidConfig) {
				t.Fatalf("Load err = %v; want ErrInvalidConfig", err)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("Load err = %q; want it to contain %q", err, tc.want)
			}
		})
	}
}

// TestValidate_ArcGISURLScheme: arcgis_url must be https://, unless the city
// sets allow_private_arcgis, which also allows http://; the refusal never
// echoes the token.
func TestValidate_ArcGISURLScheme(t *testing.T) {
	cases := []struct {
		url          string
		allowPrivate bool
		ok           bool
	}{
		{"https://gis.example/FeatureServer/0/query", false, true},
		{"http://gis.example/FeatureServer/0/query?token=s3cr3t", false, false},
		{"http://10.0.0.5/FeatureServer/0/query", true, true},
		{"ftp://gis.example/query", true, false},
		{"gis.example/query", false, false},
	}
	for _, tc := range cases {
		cfg := Config{Cities: []CityConfig{{Name: "Oakland", ArcGISURL: tc.url, AllowPrivateArcGIS: tc.allowPrivate}}}
		err := cfg.Validate()
		if tc.ok != (err == nil) {
			t.Errorf("arcgis_url %q (allow_private_arcgis=%v): err = %v, want ok=%v", tc.url, tc.allowPrivate, err, tc.ok)
		}
		if err != nil && (!errors.Is(err, ErrInvalidConfig) || strings.Contains(err.Error(), "s3cr3t")) {
			t.Errorf("arcgis_url %q: err = %v, want an ErrInvalidConfig naming no token", tc.url, err)
		}
	}
}
