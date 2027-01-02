package config

import (
	"fmt"

	"github.com/jcrussell/solvent-streets/internal/units"
)

// Layered resolution.
//
// Every multi-layer config field is resolved through a fixed precedence
// chain and carries a Source describing which layer supplied the value:
//
//	flag    (highest, when a CLI flag is available for the field)
//	env     (PVMT_<UPPER_SNAKE> environment variable)
//	city    (per-city [[cities]] override inside the file)
//	file    (top-level pvmt.toml value)
//	default (built-in fallback, lowest)
//
// The SourceKind string values ("flag", "env", "file", "default") are
// part of the public contract — `config show --json` writes them and
// downstream jq/template consumers parse them. `Source.Detail` names
// the specific origin within a kind (`PVMT_UNITS`, `grid.hex_edge_m`,
// `cities[detroit].forecast.horizon_years`, `--units`); the format is
// `<kind>[:<detail>]` via Source.String, also stable.
//
// Invalid or out-of-range env values are ignored at parse time and fall
// through to the next layer down so the merged config remains
// well-typed. The rule for each variable is its parse function in env.go,
// and EnvProblems reports the values those functions refuse.

type SourceKind string

const (
	SourceDefault SourceKind = "default"
	SourceEnv     SourceKind = "env"
	SourceFile    SourceKind = "file"
	SourceFlag    SourceKind = "flag"
)

type Source struct {
	Kind   SourceKind `json:"kind"`
	Detail string     `json:"detail,omitempty"`
}

func (s Source) String() string {
	if s.Detail == "" {
		return string(s.Kind)
	}
	return string(s.Kind) + ":" + s.Detail
}

type ResolvedField struct {
	Key    string `json:"key"`
	Value  any    `json:"value"`
	Source Source `json:"source"`
}

// ExportData satisfies cmdutil.RowExporter for --json output. Source is
// flattened to a map so gojq (which requires JSON-native types) can
// traverse into .source.kind / .source.detail via --jq expressions.
func (r ResolvedField) ExportData(fields []string) map[string]any {
	m := make(map[string]any, len(fields))
	for _, f := range fields {
		switch f {
		case "key":
			m[f] = r.Key
		case "value":
			m[f] = r.Value
		case "source":
			src := map[string]any{"kind": string(r.Source.Kind)}
			if r.Source.Detail != "" {
				src["detail"] = r.Source.Detail
			}
			m[f] = src
		}
	}
	return m
}

// ResolvedFieldNames is the closed vocabulary accepted by --json.
var ResolvedFieldNames = []string{"key", "value", "source"}

// resolveUnits returns the resolved unit system and its source. flagUnits
// is the --units flag value ("" when unset) — passed in rather than read
// from cobra so this package stays framework-free.
func (c *Config) resolveUnits(flagUnits string) (units.System, Source) {
	if flagUnits != "" {
		return units.ParseSystem(flagUnits), Source{Kind: SourceFlag, Detail: "--units"}
	}
	if v, ok := envOverride(EnvUnits, parseUnitsEnv); ok {
		return v, Source{Kind: SourceEnv, Detail: EnvUnits}
	}
	if c.Display.Units != "" {
		return units.ParseSystem(c.Display.Units), Source{Kind: SourceFile, Detail: "display.units"}
	}
	return units.Imperial, Source{Kind: SourceDefault}
}

// hexEdgeFromEnv reads the PVMT_HEX_EDGE_M override (parseHexEdgeEnv). The
// bool reports whether a usable value was present. Shared by resolveHexEdge
// and resolveHexEdgeForCity so the env layer is read identically in both.
func hexEdgeFromEnv() (float64, Source, bool) {
	f, ok := envOverride(EnvHexEdgeM, parseHexEdgeEnv)
	if !ok {
		return 0, Source{}, false
	}
	return f, Source{Kind: SourceEnv, Detail: EnvHexEdgeM}, true
}

// resolveHexEdge returns the top-level hex edge and its source.
func (c *Config) resolveHexEdge() (float64, Source) {
	if f, src, ok := hexEdgeFromEnv(); ok {
		return f, src
	}
	if c.Grid.HexEdgeM > 0 {
		return c.Grid.HexEdgeM, Source{Kind: SourceFile, Detail: "grid.hex_edge_m"}
	}
	return DefaultHexEdgeM, Source{Kind: SourceDefault}
}

// resolveHexEdgeForCity returns the hex edge for a city and its source.
// Precedence is env > city > file > default, matching the package contract
// and resolveForecast: PVMT_HEX_EDGE_M beats a per-city override, which in
// turn beats the top-level grid value.
func (c *Config) resolveHexEdgeForCity(city *CityConfig) (float64, Source) {
	if f, src, ok := hexEdgeFromEnv(); ok {
		return f, src
	}
	if city != nil && city.HexEdgeM > 0 {
		return city.HexEdgeM, citySource(city.Slug(), "hex_edge_m")
	}
	return c.resolveHexEdge()
}

// resolveMinHexArea returns the top-level heatmap sliver threshold and its
// source. There is no PVMT_ env override for grid.min_hex_area, so the
// chain is file > default — one layer shorter than resolveHexEdge's.
func (c *Config) resolveMinHexArea() (float64, Source) {
	if c.Grid.MinHexArea > 0 {
		return c.Grid.MinHexArea, Source{Kind: SourceFile, Detail: "grid.min_hex_area"}
	}
	return DefaultMinHexArea, Source{Kind: SourceDefault}
}

// resolveMinHexAreaForCity returns the sliver threshold for a city and its
// source (city > file > default), mirroring resolveHexEdgeForCity — the two
// fields are coupled, so they resolve through the same shape.
func (c *Config) resolveMinHexAreaForCity(city *CityConfig) (float64, Source) {
	if city != nil && city.MinHexArea > 0 {
		return city.MinHexArea, citySource(city.Slug(), "min_hex_area")
	}
	return c.resolveMinHexArea()
}

// forecastProvenance records a source label for each resolved forecast
// field. Every field is populated after resolveForecast returns.
type forecastProvenance struct {
	InitialPCI          Source
	DecayRate           Source
	GrowthRate          Source
	HorizonYears        Source
	CostTiers           Source
	CurrentBudget       Source
	HoldPCIBudget       Source
	TreatmentCycleYears Source
	CostMultiplier      Source
	ExcessInflation     Source
}

// resolveForecast returns the merged forecast config (env > city > file >
// default) with a source for each field. Mirrors ResolvedForecast's
// precedence exactly — ResolvedForecast is a thin wrapper over it.
//
// Fields that config can't default (DecayRate, GrowthRate, CostTiers) are
// reported as SourceDefault when no layer supplies them; callers that need
// the forecast-package defaults apply them downstream.
func (c *Config) resolveForecast(city *CityConfig) (ForecastConfig, forecastProvenance) {
	fc := c.Forecast
	prov := fileForecastProv(&c.Forecast)
	applyCityForecastProv(&fc, &prov, city)
	applyEnvForecastProv(&fc, &prov)
	applyDefaultForecastProv(&fc, &prov)
	return fc, prov
}

// InitialPCISource returns the layer city's resolved initial_pci comes from,
// as `config show` reports it. Kind SourceDefault means no layer sets one and
// the forecast starts at DefaultInitialPCI.
func (c *Config) InitialPCISource(city *CityConfig) Source {
	_, prov := c.resolveForecast(city)
	return prov.InitialPCI
}

func fileForecastProv(fc *ForecastConfig) forecastProvenance {
	var p forecastProvenance
	if validInitialPCI(fc.InitialPCI) {
		p.InitialPCI = Source{Kind: SourceFile, Detail: "forecast.initial_pci"}
	}
	if fc.DecayRate > 0 {
		p.DecayRate = Source{Kind: SourceFile, Detail: "forecast.decay_rate"}
	}
	// GrowthRate has no "unset" sentinel (0 is a legitimate "no growth"), so
	// the ForecastConfig.growthRateSet presence bit marks an explicit
	// `growth_rate = 0` as SourceFile. The same bit in
	// applyCityForecastProv lets a city opt out of a positive top-level growth
	// rate.
	if fc.GrowthRate != 0 || fc.growthRateSet {
		p.GrowthRate = Source{Kind: SourceFile, Detail: "forecast.growth_rate"}
	}
	if fc.HorizonYears > 0 {
		p.HorizonYears = Source{Kind: SourceFile, Detail: "forecast.horizon_years"}
	}
	if len(fc.CostTiers) > 0 {
		p.CostTiers = Source{Kind: SourceFile, Detail: "forecast.cost_tiers"}
	}
	if fc.CurrentBudget > 0 {
		p.CurrentBudget = Source{Kind: SourceFile, Detail: "forecast.current_budget"}
	}
	if fc.HoldPCIBudget > 0 {
		p.HoldPCIBudget = Source{Kind: SourceFile, Detail: "forecast.hold_pci_budget"}
	}
	if fc.TreatmentCycleYears > 0 {
		p.TreatmentCycleYears = Source{Kind: SourceFile, Detail: "forecast.treatment_cycle_years"}
	}
	if fc.CostMultiplier > 0 {
		p.CostMultiplier = Source{Kind: SourceFile, Detail: "forecast.cost_multiplier"}
	}
	if fc.ExcessInflation != nil {
		p.ExcessInflation = Source{Kind: SourceFile, Detail: "forecast.excess_inflation"}
	}
	return p
}

// citySource is the source of a value the config sets for one city, under key
// in its [[cities]] entry.
func citySource(slug, key string) Source {
	return Source{Kind: SourceFile, Detail: fmt.Sprintf("cities[%s].%s", slug, key)}
}

// cityField is a per-city override as config show lists it.
func cityField(slug, key string, value any) ResolvedField {
	src := citySource(slug, key)
	return ResolvedField{Key: src.Detail, Value: value, Source: src}
}

func applyCityForecastProv(fc *ForecastConfig, p *forecastProvenance, city *CityConfig) {
	if city == nil || city.Forecast == nil {
		return
	}
	slug := city.Slug()
	ov := city.Forecast
	if validInitialPCI(ov.InitialPCI) {
		fc.InitialPCI, fc.InitialPCICite = ov.InitialPCI, ov.InitialPCICite
		p.InitialPCI = citySource(slug, "forecast.initial_pci")
	}
	if ov.DecayRate > 0 {
		fc.DecayRate = ov.DecayRate
		p.DecayRate = citySource(slug, "forecast.decay_rate")
	}
	// growth_rate is the one field here where 0 is a value, not a sentinel: a
	// city that does not grow is a real thing to say, and saying it must
	// override a positive top-level rate. So this consults the presence bit
	// rather than testing != 0. A negative rate (shrinking network) is likewise
	// valid per ForecastConfig.Validate and passes on its own.
	if ov.GrowthRate != 0 || ov.growthRateSet {
		fc.GrowthRate = ov.GrowthRate
		fc.growthRateSet = true
		p.GrowthRate = citySource(slug, "forecast.growth_rate")
	}
	if len(ov.CostTiers) > 0 {
		fc.CostTiers = ov.CostTiers
		p.CostTiers = citySource(slug, "forecast.cost_tiers")
	}
	if ov.CurrentBudget > 0 {
		fc.CurrentBudget, fc.Funding = ov.CurrentBudget, ov.Funding
		p.CurrentBudget = citySource(slug, "forecast.current_budget")
	}
	if ov.HoldPCIBudget > 0 {
		fc.HoldPCIBudget, fc.HoldPCIBudgetCite = ov.HoldPCIBudget, ov.HoldPCIBudgetCite
		p.HoldPCIBudget = citySource(slug, "forecast.hold_pci_budget")
	}
	// A positive test is the correct presence check here, unlike growth_rate
	// above: cost_multiplier has no meaningful 0 (Validate rejects it), so 0 is
	// unambiguously "unset". A city that wants bare pricing writes 1.0.
	if ov.CostMultiplier > 0 {
		fc.CostMultiplier = ov.CostMultiplier
		p.CostMultiplier = citySource(slug, "forecast.cost_multiplier")
	}
	if ov.TreatmentCycleYears > 0 {
		fc.TreatmentCycleYears = ov.TreatmentCycleYears
		p.TreatmentCycleYears = citySource(slug, "forecast.treatment_cycle_years")
	}
}

func applyEnvForecastProv(fc *ForecastConfig, p *forecastProvenance) {
	if n, ok := envOverride(EnvForecastHorizonYears, parseHorizonYearsEnv); ok {
		fc.HorizonYears = n
		p.HorizonYears = Source{Kind: SourceEnv, Detail: EnvForecastHorizonYears}
	}
	if f, ok := envOverride(EnvForecastInitialPCI, parseInitialPCIEnv); ok {
		fc.InitialPCI, fc.InitialPCICite = f, nil
		p.InitialPCI = Source{Kind: SourceEnv, Detail: EnvForecastInitialPCI}
	}
}

// applyDefaultForecastProv fills the forecast defaults (applyForecastDefaults)
// and labels every field no layer supplied as SourceDefault.
func applyDefaultForecastProv(fc *ForecastConfig, p *forecastProvenance) {
	d := applyForecastDefaults(fc)
	if d.InitialPCI {
		p.InitialPCI = Source{Kind: SourceDefault}
	}
	if d.HorizonYears {
		p.HorizonYears = Source{Kind: SourceDefault}
	}
	if (p.DecayRate == Source{}) {
		p.DecayRate = Source{Kind: SourceDefault}
	}
	if d.ExcessInflation {
		p.ExcessInflation = Source{Kind: SourceDefault}
	}
	if (p.GrowthRate == Source{}) {
		p.GrowthRate = Source{Kind: SourceDefault}
	}
	if (p.CostTiers == Source{}) {
		p.CostTiers = Source{Kind: SourceDefault}
	}
	if (p.CurrentBudget == Source{}) {
		p.CurrentBudget = Source{Kind: SourceDefault}
	}
	if (p.HoldPCIBudget == Source{}) {
		p.HoldPCIBudget = Source{Kind: SourceDefault}
	}
	// Resolved to forecast.DefaultTreatmentCycleYears downstream (in the forecast
	// core, like DecayRate), so config reports SourceDefault when no layer set it.
	if (p.TreatmentCycleYears == Source{}) {
		p.TreatmentCycleYears = Source{Kind: SourceDefault}
	}
	// Unlike TreatmentCycleYears, the VALUE is resolved here and not downstream:
	// the forecast core reads a zero multiplier as bare (1.0) on purpose, so a
	// default applied there would silently load every directly-constructed
	// projector. See ForecastConfig.ResolvedCostMultiplier.
	if d.CostMultiplier {
		p.CostMultiplier = Source{Kind: SourceDefault}
	}
}

// appendServiceFields emits the configured [[services]] overrides. Only set
// values appear, an explicit 0 included: an unset override leaves the
// registry default in force, and that default is a Go constant rather than a
// config layer.
//
// The top-level list is the including file's own. An [[include]]d city runs
// under its declaring file's list instead (ResolvedServices), so it gets its
// own block, keyed cities[<slug>].services[...] and sourced to that file by
// its config_id.
func (c *Config) appendServiceFields(fields []ResolvedField) []ResolvedField {
	fields = appendServiceList(fields, c.Services, "", "")
	for i := range c.Cities {
		city := &c.Cities[i]
		if city.SourceConfigID == "" {
			continue
		}
		fields = appendServiceList(fields, c.ResolvedServices(city),
			fmt.Sprintf("cities[%s].", city.Slug()), fmt.Sprintf("config[%s].", city.SourceConfigID))
	}
	return fields
}

// appendServiceList emits one [[services]] list's set overrides. keyPrefix
// scopes the key to a city; detailPrefix names the declaring file.
func appendServiceList(fields []ResolvedField, services []ServiceOverride, keyPrefix, detailPrefix string) []ResolvedField {
	emit := func(field string, v *float64, name string) {
		if v == nil {
			return
		}
		path := fmt.Sprintf("services[%s].%s", name, field)
		fields = append(fields, ResolvedField{
			Key:    keyPrefix + path,
			Value:  *v,
			Source: Source{Kind: SourceFile, Detail: detailPrefix + path},
		})
	}
	for _, s := range services {
		emit("turnout_s", s.TurnoutS, s.Name)
		emit("travel_threshold_s", s.TravelThresholdS, s.Name)
	}
	return fields
}

// Resolve returns the layered config fields with their resolved values
// and sources. flagUnits is the --units flag ("" when unset).
//
// Scope: only fields with multi-layer resolution (env/flag/city/file/
// default) are emitted — that's the diagnostic surface "--sources" is
// actually for. Fields with single-layer resolution (forecast.decay_rate,
// forecast.growth_rate, forecast.cost_tiers, export.*) are visible in
// the default TOML output and would be misleading here: decay_rate and
// cost_tiers pull their zero-value defaults from the forecast package
// downstream of config resolution, so the value config holds for them is
// not the effective one.
//
// Fields are emitted in a stable order: top-level first, then one block
// per city containing only the fields that city explicitly overrides.
func (c *Config) Resolve(flagUnits string) []ResolvedField {
	fields := make([]ResolvedField, 0, 6+4*len(c.Cities))

	unitsVal, unitsSrc := c.resolveUnits(flagUnits)
	fields = append(fields, ResolvedField{Key: "display.units", Value: unitsVal.String(), Source: unitsSrc})

	hexVal, hexSrc := c.resolveHexEdge()
	fields = append(fields, ResolvedField{Key: "grid.hex_edge_m", Value: hexVal, Source: hexSrc})

	areaVal, areaSrc := c.resolveMinHexArea()
	fields = append(fields, ResolvedField{Key: "grid.min_hex_area", Value: areaVal, Source: areaSrc})

	fc, fprov := c.resolveForecast(nil)
	fields = append(fields,
		ResolvedField{Key: "forecast.initial_pci", Value: fc.InitialPCI, Source: fprov.InitialPCI},
		ResolvedField{Key: "forecast.horizon_years", Value: fc.HorizonYears, Source: fprov.HorizonYears},
	)
	// current_budget is emitted only when configured (>0); uncalibrated
	// configs omit it rather than reporting a fabricated $0.
	if fc.CurrentBudget > 0 {
		fields = append(fields, ResolvedField{Key: "forecast.current_budget", Value: fc.CurrentBudget, Source: fprov.CurrentBudget})
	}
	if fc.HoldPCIBudget > 0 {
		fields = append(fields, ResolvedField{Key: "forecast.hold_pci_budget", Value: fc.HoldPCIBudget, Source: fprov.HoldPCIBudget})
	}
	// Emitted only when configured (>0); when unset the effective value is the
	// forecast-package default, resolved downstream like decay_rate.
	if fc.TreatmentCycleYears > 0 {
		fields = append(fields, ResolvedField{Key: "forecast.treatment_cycle_years", Value: fc.TreatmentCycleYears, Source: fprov.TreatmentCycleYears})
	}
	// Emitted unconditionally, unlike treatment_cycle_years: applyDefaultForecastProv
	// resolves the VALUE here rather than downstream, so fc.CostMultiplier is
	// always a concrete positive multiplier by this point. It is a multi-layer
	// field (file -> per-city -> default) exactly like initial_pci, so leaving it
	// out made `config show --sources` unable to report which layer set the knob
	// every priced dollar passes through.
	fields = append(fields, ResolvedField{Key: "forecast.cost_multiplier", Value: fc.CostMultiplier, Source: fprov.CostMultiplier})
	fields = append(fields, ResolvedField{Key: "forecast.excess_inflation", Value: fc.ResolvedExcessInflation(), Source: fprov.ExcessInflation})

	// The fetch settings are emitted only when a layer sets them: their
	// defaults are constants of the ingest and cache packages, applied
	// downstream like treatment_cycle_years'.
	if u, src := OverpassURL(c); src.Kind != SourceDefault {
		fields = append(fields, ResolvedField{Key: "overpass.url", Value: u, Source: src})
	}
	if c.Cache.TTL > 0 {
		fields = append(fields, ResolvedField{Key: "cache.ttl", Value: c.Cache.TTL.String(), Source: Source{Kind: SourceFile, Detail: "cache.ttl"}})
	}

	fields = c.appendServiceFields(fields)

	for i := range c.Cities {
		fields = appendCityFields(fields, &c.Cities[i])
	}

	return fields
}

// appendCityFields adds the fields city overrides.
func appendCityFields(fields []ResolvedField, city *CityConfig) []ResolvedField {
	slug := city.Slug()
	if city.HexEdgeM > 0 {
		fields = append(fields, cityField(slug, "hex_edge_m", city.HexEdgeM))
	}
	if city.MinHexArea > 0 {
		fields = append(fields, cityField(slug, "min_hex_area", city.MinHexArea))
	}
	if city.Forecast == nil {
		return fields
	}
	if validInitialPCI(city.Forecast.InitialPCI) {
		fields = append(fields, cityField(slug, "forecast.initial_pci", city.Forecast.InitialPCI))
	}
	if city.Forecast.CurrentBudget > 0 {
		fields = append(fields, cityField(slug, "forecast.current_budget", city.Forecast.CurrentBudget))
	}
	if city.Forecast.HoldPCIBudget > 0 {
		fields = append(fields, cityField(slug, "forecast.hold_pci_budget", city.Forecast.HoldPCIBudget))
	}
	if city.Forecast.TreatmentCycleYears > 0 {
		fields = append(fields, cityField(slug, "forecast.treatment_cycle_years", city.Forecast.TreatmentCycleYears))
	}
	// Without this the top-level forecast.cost_multiplier line misleads: a
	// city overriding the multiplier to 1.8
	// would print `forecast.cost_multiplier = 1 (default)` and nothing else,
	// reading as "every city prices bare". A positive test is the right
	// presence check (Validate rejects 0), matching applyCityForecastProv.
	if city.Forecast.CostMultiplier > 0 {
		fields = append(fields, cityField(slug, "forecast.cost_multiplier", city.Forecast.CostMultiplier))
	}
	return fields
}
