package export

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/BurntSushi/toml"

	httpcache "github.com/jcrussell/solvent-streets/internal/cache"
	"github.com/jcrussell/solvent-streets/internal/config"
	"github.com/jcrussell/solvent-streets/internal/export/exporttest"
	"github.com/jcrussell/solvent-streets/internal/forecast"
	"github.com/jcrussell/solvent-streets/internal/resource"
	"github.com/jcrussell/solvent-streets/internal/results"
	"github.com/jcrussell/solvent-streets/internal/services"
)

// The export's JSON artifacts are pinned here by contract, not by bytes:
// every key the dashboard reads must exist with the right
// JSON type, and the numbers must satisfy invariants that hold for any
// correct forecast. Prose, key order, extra fields and the last digit of a
// float are free to change. The one whole-output check — a small,
// summary-shaped golden — lives in the integration tier
// (integration/export_summary_test.go).

// fixtureEntry is the deterministic city every export contract test builds
// from: exporttest's in-memory store under a fixed name and slug.
func fixtureEntry(t *testing.T) CityEntry {
	t.Helper()
	return CityEntry{
		Config: &config.Config{},
		City:   config.CityConfig{Name: exporttest.CityName},
		Store:  exporttest.Store(),
		Slug:   exporttest.Slug,
	}
}

// binding is one key path the dashboard reads and the JSON types it accepts
// there. "[]" stands for every element of an array.
// binding is one JSON path the dashboard reads and the JSON types it accepts
// there. The pseudo-type "absent" marks a key that may be omitted.
type binding struct {
	path  string
	types []string
}

// seriesBindings are the keys app.js reads off one scenario series (an entry
// of scenarios.json's city/all arrays, or forecast.json's baseline,
// city_baseline and scenarios[]).
func seriesBindings(prefix string) []binding {
	b := []binding{{prefix, []string{"object"}}}
	for _, k := range []string{"scenario.name", "scenario.label", "scenario.strategy"} {
		b = append(b, binding{prefix + "." + k, []string{"string"}})
	}
	// A do-nothing or full-funding scenario has no budget.
	b = append(b, binding{prefix + ".scenario.annual_budget", []string{"number", "absent"}})
	b = append(b, binding{prefix + ".years[]", []string{"object"}})
	for _, k := range []string{"year", "pci", "area", "annual_need", "annual_spend", "deferred_backlog"} {
		b = append(b, binding{prefix + ".years[]." + k, []string{"number"}})
	}
	b = append(b, binding{prefix + ".years[].cost_tier", []string{"string"}})
	b = append(b, binding{prefix + ".years[].need_by_tier[].tier", []string{"string"}})
	b = append(b, binding{prefix + ".years[].need_by_tier[].need", []string{"number"}})
	b = append(b, binding{prefix + ".final_cohorts[]", []string{"object"}})
	b = append(b, binding{prefix + ".final_cohorts[].classification", []string{"string"}})
	for _, k := range []string{"area", "decay_rate", "end_pci", "deferred_backlog", "total_spend"} {
		b = append(b, binding{prefix + ".final_cohorts[]." + k, []string{"number"}})
	}
	return b
}

// jsonTypes flattens a decoded JSON document into path -> the set of JSON
// types seen there.
func jsonTypes(v any, path string, out map[string]map[string]bool) {
	var typ string
	switch x := v.(type) {
	case map[string]any:
		typ = "object"
		for k, child := range x {
			jsonTypes(child, path+"."+k, out)
		}
	case []any:
		typ = "array"
		for _, child := range x {
			jsonTypes(child, path+"[]", out)
		}
	case string:
		typ = "string"
	case float64:
		typ = "number"
	case bool:
		typ = "bool"
	case nil:
		typ = "null"
	}
	if out[path] == nil {
		out[path] = map[string]bool{}
	}
	out[path][typ] = true
}

// checkBindings fails t for every binding missing from doc or carrying a type
// the consumer does not accept.
func checkBindings(t *testing.T, doc []byte, bindings []binding) {
	t.Helper()
	var v any
	if err := json.Unmarshal(doc, &v); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	seen := map[string]map[string]bool{}
	jsonTypes(v, "", seen)
	for _, b := range bindings {
		got, ok := seen[b.path]
		if !ok {
			if slices.Contains(b.types, "absent") {
				continue
			}
			t.Errorf("%s: missing; the dashboard reads it", b.path)
			continue
		}
		for typ := range got {
			if !slices.Contains(b.types, typ) {
				t.Errorf("%s: JSON type %s, want one of %v", b.path, typ, b.types)
			}
		}
	}
}

// series mirrors the parts of one scenario series the invariants read.
type series struct {
	Scenario struct {
		Name string `json:"name"`
	} `json:"scenario"`
	Years []struct {
		Year            int     `json:"year"`
		PCI             float64 `json:"pci"`
		Area            float64 `json:"area"`
		AnnualNeed      float64 `json:"annual_need"`
		AnnualSpend     float64 `json:"annual_spend"`
		DeferredBacklog float64 `json:"deferred_backlog"`
	} `json:"years"`
}

// checkSeries asserts what holds for any correct series: one row per
// forecast year, numbered 1..N; PCI within [0, 100]; non-negative money and
// positive area; and a do-nothing baseline that spends nothing.
func checkSeries(t *testing.T, where string, s series, years int) {
	t.Helper()
	if len(s.Years) != years {
		t.Errorf("%s/%s: %d years, want %d", where, s.Scenario.Name, len(s.Years), years)
	}
	for i, y := range s.Years {
		at := fmt.Sprintf("%s/%s year %d", where, s.Scenario.Name, y.Year)
		if y.Year != i+1 {
			t.Errorf("%s: at index %d, want year %d", at, i, i+1)
		}
		if y.PCI < 0 || y.PCI > 100 || math.IsNaN(y.PCI) {
			t.Errorf("%s: pci %v outside [0, 100]", at, y.PCI)
		}
		if y.Area <= 0 {
			t.Errorf("%s: area %v, want > 0", at, y.Area)
		}
		if y.AnnualNeed < 0 || y.AnnualSpend < 0 || y.DeferredBacklog < 0 {
			t.Errorf("%s: negative money: need %v spend %v backlog %v", at, y.AnnualNeed, y.AnnualSpend, y.DeferredBacklog)
		}
		if s.Scenario.Name == "baseline" && y.AnnualSpend != 0 {
			t.Errorf("%s: baseline spends %v, want 0", at, y.AnnualSpend)
		}
	}
}

func finalPCI(s series) float64 {
	if len(s.Years) == 0 {
		return math.NaN()
	}
	return s.Years[len(s.Years)-1].PCI
}

func names(ss []series) []string {
	out := make([]string, len(ss))
	for i, s := range ss {
		out[i] = s.Scenario.Name
	}
	return out
}

// checkFundingLadder asserts the funded scenarios order as the dashboard
// presents them: more funding never ends at a lower PCI, and full funding
// holds the network at its starting PCI.
func checkFundingLadder(t *testing.T, where string, ss []series, initialPCI float64) {
	t.Helper()
	sorted := slices.Clone(ss)
	sort.SliceStable(sorted, func(i, j int) bool { return fundOrder(sorted[i].Scenario.Name) < fundOrder(sorted[j].Scenario.Name) })
	for i := 1; i < len(sorted); i++ {
		lo, hi := sorted[i-1], sorted[i]
		if finalPCI(hi) < finalPCI(lo) {
			t.Errorf("%s: %s ends at PCI %.2f, below %s at %.2f", where, hi.Scenario.Name, finalPCI(hi), lo.Scenario.Name, finalPCI(lo))
		}
	}
	for _, s := range ss {
		if s.Scenario.Name != "fund-100pct" {
			continue
		}
		for _, y := range s.Years {
			if math.Abs(y.PCI-initialPCI) > 1e-6 {
				t.Errorf("%s/fund-100pct year %d: pci %v, want it held at %v", where, y.Year, y.PCI, initialPCI)
			}
		}
	}
}

func fundOrder(name string) int {
	return slices.Index([]string{"baseline", "fund-25pct", "fund-50pct", "fund-100pct"}, name)
}

// TestScenariosJSON_Contract pins scenarios.json, which app.js loads per city
// and reads per scope (data.city[...] / data.all[...]).
func TestScenariosJSON_Contract(t *testing.T) {
	fc := exporttest.ForecastConfig()
	got, err := BuildScenariosData(context.Background(), fixtureEntry(t), &fc)
	if err != nil {
		t.Fatalf("BuildScenariosData: %v", err)
	}
	doc, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	var bindings []binding
	for _, scope := range []string{"city", "all"} {
		bindings = append(bindings, binding{"." + scope, []string{"array"}})
		bindings = append(bindings, seriesBindings("."+scope+"[]")...)
	}
	checkBindings(t, doc, bindings)

	var data struct {
		City []series `json:"city"`
		All  []series `json:"all"`
	}
	if err := json.Unmarshal(doc, &data); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	want := []string{"baseline", "fund-25pct", "fund-50pct", "fund-100pct"}
	for scope, ss := range map[string][]series{"city": data.City, "all": data.All} {
		if got := names(ss); !slices.Equal(got, want) {
			t.Errorf("%s scenarios = %v, want %v (app.js indexes them by name and order)", scope, got, want)
		}
		for _, s := range ss {
			checkSeries(t, scope, s, fc.HorizonYears)
		}
		checkFundingLadder(t, scope, ss, fc.InitialPCI)
	}
	// The fixture's city scope is a strict subset of its all.
	if len(data.City) > 0 && len(data.All) > 0 && len(data.City[0].Years) > 0 && len(data.All[0].Years) > 0 {
		if c, b := data.City[0].Years[0].Area, data.All[0].Years[0].Area; c >= b {
			t.Errorf("city-scope area %v >= all-scope area %v; the scopes are swapped or merged", c, b)
		}
	}
}

// TestForecastJSON_Contract pins forecast.json: per-resource baselines and
// funded scenarios, plus the roads-only solvency metrics behind the
// Financials headline, Explore and Compare.
func TestForecastJSON_Contract(t *testing.T) {
	fc := exporttest.ForecastConfig()
	got, err := BuildForecastsForCity(context.Background(), fixtureEntry(t), &fc)
	if err != nil {
		t.Fatalf("BuildForecastsForCity: %v", err)
	}
	doc, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	bindings := []binding{
		{"", []string{"array"}},
		{"[].resource_type", []string{"string"}},
		{"[].scenarios", []string{"array"}},
		// Omitted when the budget never runs out / when there is no budget.
		{"[].tipping_point_year", []string{"number", "absent"}},
		{"[].funding_gap", []string{"number", "absent"}},
		{"[].break_even_budget", []string{"number"}},
		{"[].current_budget", []string{"number"}},
	}
	bindings = append(bindings, seriesBindings("[].baseline")...)
	bindings = append(bindings, seriesBindings("[].city_baseline")...)
	bindings = append(bindings, seriesBindings("[].scenarios[]")...)
	checkBindings(t, doc, bindings)

	var entries []struct {
		ResourceType     string   `json:"resource_type"`
		Baseline         series   `json:"baseline"`
		CityBaseline     *series  `json:"city_baseline"`
		Scenarios        []series `json:"scenarios"`
		TippingPointYear *int     `json:"tipping_point_year"`
		FundingGap       *float64 `json:"funding_gap"`
		BreakEvenBudget  *float64 `json:"break_even_budget"`
		CurrentBudget    *float64 `json:"current_budget"`
	}
	if err := json.Unmarshal(doc, &entries); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	var types []string
	for _, e := range entries {
		types = append(types, e.ResourceType)
		checkSeries(t, e.ResourceType+"/baseline", e.Baseline, fc.HorizonYears)
		// Scenarios run on the primary scope: the city one when present.
		primary := e.Baseline
		if e.CityBaseline != nil {
			checkSeries(t, e.ResourceType+"/city_baseline", *e.CityBaseline, fc.HorizonYears)
			primary = *e.CityBaseline
		}
		for _, s := range e.Scenarios {
			checkSeries(t, e.ResourceType, s, fc.HorizonYears)
		}
		checkFundingLadder(t, e.ResourceType, append([]series{primary}, e.Scenarios...), fc.InitialPCI)
		if got, want := names(e.Scenarios), []string{"fund-25pct", "fund-50pct", "fund-100pct"}; !slices.Equal(got, want) {
			t.Errorf("%s scenarios = %v, want %v", e.ResourceType, got, want)
		}

		if e.ResourceType != "roads" {
			// Solvency is a roads-budget concept; other resources carry none.
			if e.BreakEvenBudget != nil || e.CurrentBudget != nil || e.FundingGap != nil || e.TippingPointYear != nil {
				t.Errorf("%s: carries roads-only solvency metrics", e.ResourceType)
			}
			continue
		}
		if e.CurrentBudget == nil || *e.CurrentBudget != fc.CurrentBudget {
			t.Errorf("roads current_budget = %v, want the configured %v", e.CurrentBudget, fc.CurrentBudget)
			continue
		}
		if e.BreakEvenBudget == nil || *e.BreakEvenBudget <= 0 || e.FundingGap == nil {
			t.Errorf("roads break_even_budget = %v, funding_gap = %v; want a positive break-even and a gap", e.BreakEvenBudget, e.FundingGap)
			continue
		}
		// The gap is the shortfall relative to the current budget.
		if want := (*e.BreakEvenBudget - *e.CurrentBudget) / *e.CurrentBudget; math.Abs(*e.FundingGap-want) > 1e-9 {
			t.Errorf("roads funding_gap = %v, want (break_even - current) / current = %v", *e.FundingGap, want)
		}
		// The fixture budget exceeds break-even, so it never runs out. Assert
		// the premise too: a fixture change that drops the budget below
		// break-even must fail here, not quietly skip the insolvency check.
		if *e.FundingGap >= 0 {
			t.Errorf("roads funding_gap = %v; exporttest.ForecastConfig's budget must exceed break-even", *e.FundingGap)
		} else if e.TippingPointYear != nil {
			t.Errorf("roads tipping_point_year = %d with a budget above break-even", *e.TippingPointYear)
		}
	}
	if want := []string{"roads", "parking", "sidewalks"}; !slices.Equal(types, want) {
		t.Errorf("resource types = %v, want %v", types, want)
	}
}

// TestResolvedTOML_StripsConfigID guards against config_id leaking into
// the published static site. ResolvedTOML powers the Settings tab visible
// to anyone who loads the rendered index.html, so an auto-computed
// host-path-derived ConfigID hash (or even a user-set value treated as
// internal plumbing) must not appear there.
func TestResolvedTOML_StripsConfigID(t *testing.T) {
	cfg := &config.Config{
		ConfigID: "secret-host-hash",
		Cities:   []config.CityConfig{{Name: "Test"}},
	}
	out := ResolvedTOML(cfg)
	if strings.Contains(out, "config_id") {
		t.Errorf("ResolvedTOML output contains config_id; must be stripped.\nOutput:\n%s", out)
	}
	if strings.Contains(out, "secret-host-hash") {
		t.Errorf("ResolvedTOML output leaked ConfigID value.\nOutput:\n%s", out)
	}
}

// TestResolvedTOML_RedactsArcGISToken: the published Settings tab (ResolvedTOML,
// and each city's meta.json settings_toml from CityResolvedTOML) never
// carries an arcgis_url's token, while the city's hash, which arcgis_url does
// not feed, is unchanged by the redaction.
func TestResolvedTOML_RedactsArcGISToken(t *testing.T) {
	city := config.CityConfig{Name: "Test", ArcGISURL: "https://gis.example/FeatureServer/0/query?token=s3cr3t&f=json"}
	cfg := &config.Config{Cities: []config.CityConfig{city}}
	hash := cfg.CityHash(&cfg.Cities[0])
	for name, out := range map[string]string{
		"ResolvedTOML":     ResolvedTOML(cfg),
		"CityResolvedTOML": CityResolvedTOML(cfg, city, 0),
	} {
		if strings.Contains(out, "s3cr3t") || !strings.Contains(out, "token=REDACTED") {
			t.Errorf("%s does not redact the token:\n%s", name, out)
		}
	}
	if cfg.Cities[0].ArcGISURL != city.ArcGISURL || cfg.CityHash(&cfg.Cities[0]) != hash {
		t.Error("rendering the view changed the live config or its hash")
	}
}

// TestResolvedTOML_StripsZeroCurrentBudget guards the Settings tab against a
// fabricated `current_budget = 0.0` for uncalibrated cities. current_budget
// uses 0 as a "not provided" sentinel and BurntSushi emits zero floats
// (its isEmpty has no float case), so the encoded TOML must be stripped.
// A configured budget must still survive.
func TestResolvedTOML_StripsZeroCurrentBudget(t *testing.T) {
	uncalibrated := &config.Config{
		Cities: []config.CityConfig{{Name: "Nowhere", Forecast: &config.ForecastConfig{}}},
	}
	if out := ResolvedTOML(uncalibrated); strings.Contains(out, "current_budget") {
		t.Errorf("ResolvedTOML leaked a zero current_budget for an uncalibrated config:\n%s", out)
	}

	calibrated := &config.Config{
		Forecast: config.ForecastConfig{CurrentBudget: 4_850_000},
		Cities:   []config.CityConfig{{Name: "Somewhere"}},
	}
	out := ResolvedTOML(calibrated)
	if !strings.Contains(out, "current_budget") {
		t.Errorf("ResolvedTOML dropped a configured current_budget:\n%s", out)
	}
}

// TestResolvedTOML_ShowsPerCityMinHexArea pins the per-city min_hex_area's Config-tab half: the
// per-city min_hex_area must be published as its *resolved* value. CityConfig
// emits the field unconditionally, so an unresolved city would print
// `min_hex_area = 0.0` right below a top level showing the resolved default —
// a misleading published artifact.
func TestResolvedTOML_ShowsPerCityMinHexArea(t *testing.T) {
	cfg := &config.Config{
		Grid: config.GridConfig{MinHexArea: 40},
		Cities: []config.CityConfig{
			{Name: "Inherits"},
			{Name: "Fine City", HexEdgeM: 25, MinHexArea: 5},
		},
	}
	out := ResolvedTOML(cfg)
	if strings.Contains(out, "min_hex_area = 0.0") {
		t.Errorf("Settings tab published an unresolved min_hex_area = 0.0:\n%s", out)
	}
	// The inheriting city resolves to the top-level 40 (so 40 appears twice:
	// top-level [display] plus that city), and the override keeps its 5.
	if got := strings.Count(out, "min_hex_area = 40.0"); got != 2 {
		t.Errorf("expected top-level and inherited min_hex_area = 40.0 (2 occurrences), got %d:\n%s", got, out)
	}
	if !strings.Contains(out, "min_hex_area = 5.0") {
		t.Errorf("per-city min_hex_area override (5) not shown in Settings tab:\n%s", out)
	}
}

// TestResolvedTOML_MinHexAreaFallsBackToDefault: a config that sets no
// threshold anywhere publishes the applied default for both the top level and
// every city, rather than a zero that reads as "slivers are never dropped".
func TestResolvedTOML_MinHexAreaFallsBackToDefault(t *testing.T) {
	cfg := &config.Config{Cities: []config.CityConfig{{Name: "Nowhere"}}}
	out := ResolvedTOML(cfg)
	want := fmt.Sprintf("min_hex_area = %.1f", config.DefaultMinHexArea)
	if got := strings.Count(out, want); got != 2 {
		t.Errorf("expected %q twice (top level + city), got %d:\n%s", want, got, out)
	}
}

// TestResolvedTOML_MaterializesExportDefaults pins that the [export] block
// reports the values the pipeline actually uses. Both fields resolve lazily
// through Config accessors and neither has omitempty, so without
// materialization an unset block would publish sentinel zeros, contradicting
// docs/configuration.md (5 and 10) and every other section, which
// materializes its defaults.
func TestResolvedTOML_MaterializesExportDefaults(t *testing.T) {
	cfg := &config.Config{Cities: []config.CityConfig{{Name: "Nowhere"}}}
	out := ResolvedTOML(cfg)
	for _, want := range []string{
		fmt.Sprintf("coordinate_decimals = %d", config.DefaultCoordinateDecimals),
		fmt.Sprintf("boundary_simplify_m = %.1f", config.DefaultBoundarySimplifyM),
	} {
		if !strings.Contains(out, want) {
			t.Errorf("expected %q in resolved TOML:\n%s", want, out)
		}
	}
}

// TestResolvedTOML_PreservesBoundarySimplifyOptOut guards the asymmetry in
// Config.BoundarySimplifyM: it keys on zero-vs-nonzero, not positive, because a
// NEGATIVE tolerance is the documented byte-exact opt-out. Materializing the
// default with a `<= 0` guard would silently convert that opt-out into 10 m.
func TestResolvedTOML_PreservesBoundarySimplifyOptOut(t *testing.T) {
	cfg := &config.Config{
		Export: config.ExportConfig{BoundarySimplifyM: -1, CoordinateDecimals: 7},
		Cities: []config.CityConfig{{Name: "Nowhere"}},
	}
	out := ResolvedTOML(cfg)
	if !strings.Contains(out, "boundary_simplify_m = -1.0") {
		t.Errorf("the negative opt-out must survive resolution:\n%s", out)
	}
	if !strings.Contains(out, "coordinate_decimals = 7") {
		t.Errorf("an explicit coordinate_decimals must survive resolution:\n%s", out)
	}
}

// TestResolvedTOML_ShowsPerCityResolvedCalibration:
// the Settings tab must reflect each city's effective, resolved calibration
// (the per-metro hex_edge/forecast an [[include]] flattens onto the city),
// not a parent-only view that hides those overrides.
func TestResolvedTOML_ShowsPerCityResolvedCalibration(t *testing.T) {
	cfg := &config.Config{
		Grid:     config.GridConfig{HexEdgeM: 100},
		Forecast: config.ForecastConfig{DecayRate: 0.088},
		Cities: []config.CityConfig{
			{Name: "Default City"},
			{Name: "Fine City", HexEdgeM: 250},
		},
	}
	out := ResolvedTOML(cfg)
	if !strings.Contains(out, "250") {
		t.Errorf("per-city hex_edge_m override (250) not shown in Settings tab:\n%s", out)
	}
	// Every city carries its resolved forecast, so decay_rate appears
	// per-city (2 cities) on top of the top-level occurrence.
	if got := strings.Count(out, "decay_rate"); got < 2 {
		t.Errorf("expected per-city resolved forecast (decay_rate ≥2 occurrences), got %d:\n%s", got, out)
	}
}

// TestCityResolvedTOML_OneCity pins the multi-city Settings tab:
// one city's settings, with its resolved forecast
// and the edge its snapshot is drawn at, and nothing of the other cities.
func TestCityResolvedTOML_OneCity(t *testing.T) {
	cfg := &config.Config{
		Grid:     config.GridConfig{HexEdgeM: 100},
		Forecast: config.ForecastConfig{DecayRate: 0.088},
		Cities: []config.CityConfig{
			{Name: "Default City, CA"},
			{Name: "Fine City, CA", HexEdgeM: 250, Tags: []string{"Bay Area"},
				Forecast: &config.ForecastConfig{CurrentBudget: 4.2e6}},
		},
	}
	out := CityResolvedTOML(cfg, cfg.Cities[1], 150)
	// The horizon is top-level only, so the city's view shows it there.
	horizon := fmt.Sprintf("[forecast]\n  horizon_years = %d", config.DefaultHorizonYears)
	for _, want := range []string{`name = "Fine City, CA"`, "hex_edge_m = 150.0", "decay_rate = 0.088", "current_budget = 4200000.0", `units = "imperial"`, horizon} {
		if !strings.Contains(out, want) {
			t.Errorf("city settings lack %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "Default City") || strings.Count(out, "[[cities]]") != 1 {
		t.Errorf("city settings carry another city:\n%s", out)
	}
	// No published edge: the configured one.
	if out := CityResolvedTOML(cfg, cfg.Cities[1], 0); !strings.Contains(out, "hex_edge_m = 250.0") {
		t.Errorf("with no snapshot edge the configured 250 m edge should show:\n%s", out)
	}
}

// TestCityPage_ShowsOnlyItsOwnSettings: a multi-city site's page renders neither
// the combined file nor its resolved form (the city's settings come from
// meta.json), and a single-city site's renders its resolved config.
func TestCityPage_ShowsOnlyItsOwnSettings(t *testing.T) {
	cfg := &config.Config{Cities: []config.CityConfig{{Name: "A, CA"}, {Name: "B, CA"}}}
	cityPage := func(cfg *config.Config, cities []CityInfo, meta MetaJSON) string {
		t.Helper()
		site, err := NewSite(cfg, cities, SiteOptions{UnitSystem: "imperial"})
		if err != nil {
			t.Fatal(err)
		}
		page, err := site.CityPage(CityDocs{Meta: meta})
		if err != nil {
			t.Fatal(err)
		}
		return html.UnescapeString(string(page))
	}
	settings := CityResolvedTOML(cfg, cfg.Cities[0], 0)

	multi := cityPage(cfg, []CityInfo{{Slug: "a-ca", Name: "A, CA"}, {Slug: "b-ca", Name: "B, CA"}}, MetaJSON{Name: "A, CA", City: "a-ca", SettingsTOML: settings})
	if strings.Contains(multi, "[[cities]]") {
		t.Error("a multi-city site's page carries settings inline")
	}
	single := cityPage(&config.Config{Cities: cfg.Cities[:1]}, nil, MetaJSON{Name: "A, CA"})
	if !strings.Contains(single, `name = "A, CA"`) {
		t.Error("a single-city site's page lost its resolved config")
	}
	// One city's site from a multi-city config (export --city, a one-city
	// serve) shows that city's settings only, not every [[cities]] entry.
	one := cityPage(cfg, nil, MetaJSON{Name: "A, CA", SettingsTOML: settings})
	if strings.Count(one, "[[cities]]") != 1 || strings.Contains(one, `"B, CA"`) {
		t.Error("one city of a multi-city config shows other cities' settings")
	}
}

// TestCityResolvedTOML_ShowsEffectiveForecast pins the Settings tab's "with
// defaults filled in": a city that leaves the decay rate, treatment cycle
// and cost tiers to the defaults shows the values the forecast runs on (as
// the forecast seed resolves them), not decay_rate = 0.0,
// treatment_cycle_years = 0.0 and no tiers. A configured value still shows
// as configured, and so does an unset growth rate: a growth of 0.
func TestCityResolvedTOML_ShowsEffectiveForecast(t *testing.T) {
	tiers := []config.CostTierCfg{{MinPCI: 0, MaxPCI: 100, CostPerSqM: 9, Label: "all"}}
	cfg := &config.Config{Cities: []config.CityConfig{
		{Name: "Default City, CA"},
		{Name: "Tuned City, CA", Forecast: &config.ForecastConfig{DecayRate: 0.05, TreatmentCycleYears: 20, CostTiers: tiers}},
	}}
	settings := func(city config.CityConfig) config.ForecastConfig {
		t.Helper()
		var view struct{ Cities []config.CityConfig }
		if _, err := toml.Decode(CityResolvedTOML(cfg, city, 0), &view); err != nil {
			t.Fatal(err)
		}
		if len(view.Cities) != 1 || view.Cities[0].Forecast == nil {
			t.Fatalf("settings carry no forecast: %+v", view.Cities)
		}
		return *view.Cities[0].Forecast
	}

	def := settings(cfg.Cities[0])
	if def.DecayRate != forecast.ResolveDecayRate(0) || def.TreatmentCycleYears != forecast.DefaultTreatmentCycleYears {
		t.Errorf("default city shows decay_rate %g, treatment_cycle_years %g; want the defaults %g, %g",
			def.DecayRate, def.TreatmentCycleYears, forecast.ResolveDecayRate(0), forecast.DefaultTreatmentCycleYears)
	}
	if len(def.CostTiers) != len(forecast.DefaultCostTiers) || def.CostTiers[0].CostPerSqM != forecast.DefaultCostTiers[0].CostPerSqM {
		t.Errorf("default city shows cost tiers %+v; want the %d default tiers", def.CostTiers, len(forecast.DefaultCostTiers))
	}
	if def.GrowthRate != 0 {
		t.Errorf("default city shows growth_rate %g; want 0", def.GrowthRate)
	}

	tuned := settings(cfg.Cities[1])
	if tuned.DecayRate != 0.05 || tuned.TreatmentCycleYears != 20 || len(tuned.CostTiers) != 1 || tuned.CostTiers[0].CostPerSqM != 9 {
		t.Errorf("tuned city shows %+v; want its configured decay 0.05, cycle 20 and one tier", tuned)
	}
	if cfg.Cities[0].Forecast != nil || cfg.Forecast.CostTiers != nil || cfg.Forecast.DecayRate != 0 {
		t.Error("resolving the Settings tab wrote defaults into the live config")
	}
}

// TestResolvedTOML_ShowsWhatTheModelRunsOn: the resolved view prints the
// settings a reader can reproduce a figure from. Large floats read as plain
// decimals, not 4.85e+06; a city's forecast block carries no horizon (a
// top-level setting it cannot override); the cache TTL is the one ingest
// uses, not 0s; every service shows the turnout and threshold its coverage
// is computed with; and each city says whether it takes part in census.
func TestResolvedTOML_ShowsWhatTheModelRunsOn(t *testing.T) {
	turnout := 30.0
	cfg := &config.Config{
		Forecast: config.ForecastConfig{CurrentBudget: 4_850_000},
		Services: []config.ServiceOverride{{Name: "fire", TurnoutS: &turnout}},
		Cities:   []config.CityConfig{{Name: "Somewhere, CA", Forecast: &config.ForecastConfig{CurrentBudget: 1.25e7}}},
	}
	out := ResolvedTOML(cfg)
	for _, want := range []string{"current_budget = 4850000.0", "current_budget = 12500000.0", "census = true",
		`ttl = "` + httpcache.DefaultTTL.String() + `"`} {
		if !strings.Contains(out, want) {
			t.Errorf("resolved config lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "e+") {
		t.Errorf("resolved config prints a float in exponent form:\n%s", out)
	}
	var view struct {
		Forecast config.ForecastConfig
		Services []config.ServiceOverride
		Cities   []config.CityConfig
	}
	md, err := toml.Decode(out, &view)
	if err != nil {
		t.Fatal(err)
	}
	if view.Forecast.HorizonYears == 0 {
		t.Errorf("the top-level horizon is missing:\n%s", out)
	}
	if md.IsDefined("cities", "forecast", "horizon_years") {
		t.Errorf("a city's forecast block carries a horizon_years key:\n%s", out)
	}
	// Only the configured override is a [[services]] entry: an explicit
	// value is hashed, so a default printed as one would change the hash of
	// a config pasted back from this view. The values in force are comments.
	fire := services.Registry["fire"]
	if len(view.Services) != 1 || view.Services[0].Name != "fire" ||
		view.Services[0].TurnoutS == nil || *view.Services[0].TurnoutS != 30 || view.Services[0].TravelThresholdS != nil {
		t.Errorf("services = %+v; want only the configured fire turnout of 30", view.Services)
	}
	inForce := fmt.Sprintf("#   fire: turnout_s = 30, travel_threshold_s = %g", fire.TravelThresholdS)
	if !strings.Contains(out, inForce) {
		t.Errorf("resolved config lacks the comment %q:\n%s", inForce, out)
	}
	if city := CityResolvedTOML(cfg, cfg.Cities[0], 0); !strings.Contains(city, "turnout_s = 30.0") || !strings.Contains(city, inForce) {
		t.Errorf("one city's settings lack its services:\n%s", city)
	}
	if cfg.Cache.TTL != 0 || cfg.Cities[0].Census != nil || len(cfg.Services) != 1 || cfg.Services[0].TravelThresholdS != nil {
		t.Error("resolving the config view wrote defaults into the live config")
	}
}

// TestResolvedTOML_RoundTripKeepsTheHash: the resolved view reads back as a
// config with the same compute hash for every city, so pasting `pvmt config
// show` into pvmt.toml neither invalidates stored results nor freezes
// today's defaults into hashed settings.
func TestResolvedTOML_RoundTripKeepsTheHash(t *testing.T) {
	withOverride := fstest.MapFS{"pvmt.toml": {Data: []byte(`
[[services]]
name = "fire"
turnout_s = 30.0

[[cities]]
name = "Livermore, CA"
overpass = true
`)}}
	for _, dir := range []string{"livermore-ca", "denver-metro-co", "inline config with a [[services]] override"} {
		var fsys fs.FS = withOverride
		if !strings.Contains(dir, " ") {
			fsys = os.DirFS(filepath.Join("..", "..", "examples", dir))
		}
		cfg, err := config.LoadFS(fsys, "pvmt.toml")
		if err != nil {
			t.Fatalf("%s: %v", dir, err)
		}
		out := ResolvedTOML(cfg)
		back, err := config.LoadFS(fstest.MapFS{"pvmt.toml": {Data: []byte(out)}}, "pvmt.toml")
		if err != nil {
			t.Fatalf("%s: the resolved view does not load: %v\n%s", dir, err, out)
		}
		if len(back.Cities) != len(cfg.Cities) {
			t.Fatalf("%s: %d cities read back, want %d", dir, len(back.Cities), len(cfg.Cities))
		}
		for i := range cfg.Cities {
			if got, want := back.CityHash(&back.Cities[i]), cfg.CityHash(&cfg.Cities[i]); got != want {
				t.Errorf("%s: %s hash %s after a round trip, want %s", dir, cfg.Cities[i].Name, got, want)
			}
		}
	}
}

// TestExport_PublishesNoArcGISToken: a single-city export of a config whose
// file carries an arcgis_url token writes it into no file of the site: not
// the Settings tab's raw file view, nor its resolved view, nor any data file.
func TestExport_PublishesNoArcGISToken(t *testing.T) {
	const secret = "s3cr3t-tok"
	arcgis := "https://gis.example/FeatureServer/0/query?token=" + secret
	src := filepath.Join(t.TempDir(), "pvmt.toml")
	if err := os.WriteFile(src, []byte("[[cities]]\nname = \"Solo\"\narcgis_url = \""+arcgis+"\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{SourcePath: src}
	entry := exportTestEntry(cfg, "Solo", "solo", exportBoundaryA, map[resource.Type]results.Totals{
		resource.TypeRoads: {Area: 1000, Features: 10},
	})
	entry.City.ArcGISURL = arcgis
	cfg.Cities = []config.CityConfig{entry.City}
	dir := filepath.Join(t.TempDir(), "site")
	if err := New([]CityEntry{entry}, cfg, dir, "metric", testAssets(t)).Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	checked := 0
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, _ := os.ReadFile(p)
		if strings.Contains(string(data), secret) {
			t.Errorf("%s publishes the arcgis_url token", p)
		}
		checked++
		return nil
	})
	if checked == 0 {
		t.Fatal("the export wrote no files")
	}
	index, _ := os.ReadFile(filepath.Join(dir, IndexFileName))
	if !strings.Contains(string(index), "token=REDACTED") {
		t.Error("index.html's Settings tab does not show the redacted arcgis_url")
	}
}

// TestPublishableRawTOML_FailsClosed: a token TOML escapes hide from the
// text-level redaction withholds the raw file view rather than publish it,
// while a plain token is redacted and a file without one shows as written.
func TestPublishableRawTOML_FailsClosed(t *testing.T) {
	const secret = "SECRETVALUE"
	city := func(arcgis string) string { return "[[cities]]\nname = \"A\"\narcgis_url = " + arcgis + "\n" }
	withheld := map[string]string{
		"escaped name":            city(`"https://h.example/q?\u0074oken=` + secret + `"`),
		"escaped separator":       city(`"https://h.example/q?f=json\u0026token=` + secret + `"`),
		"escaped name and value":  city(`"https://h.example/q?\u0074oken=\u0053ECRETVALUE"`),
		"line-ending backslash":   "[[cities]]\nname = \"A\"\narcgis_url = \"\"\"https://h.example/q?tok\\\n  en=" + secret + "\"\"\"\n",
		"escaped quote in value":  city(`"https://h.example/q?token=SECRET\"VALUE"`),
		"undecodable after edits": city(`"https://h.example/q?token=` + secret + `" junk`),
	}
	for name, raw := range withheld {
		got := publishableRawTOML(raw)
		if got != rawTOMLWithheld {
			t.Errorf("%s: raw view published as\n%s", name, got)
		}
		if strings.Contains(got, secret) || strings.Contains(got, "SECRET") {
			t.Errorf("%s: published text carries the token", name)
		}
	}
	plain := city(`"https://h.example/q?f=json&token=` + secret + `"`)
	if got := publishableRawTOML(plain); strings.Contains(got, secret) || !strings.Contains(got, "token=REDACTED") {
		t.Errorf("plain token: got\n%s", got)
	}
	clean := city(`"https://h.example/q?f=json&where=1%3D1"`) + "# a comment\n"
	if got := publishableRawTOML(clean); got != clean {
		t.Errorf("a file without a token changed:\n%s", got)
	}
}
