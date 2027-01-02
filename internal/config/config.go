package config

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
	"golang.org/x/text/unicode/norm"

	"github.com/jcrussell/solvent-streets/internal/forecast"
	"github.com/jcrussell/solvent-streets/internal/hint"
	"github.com/jcrussell/solvent-streets/internal/redact"
	"github.com/jcrussell/solvent-streets/internal/resource"
	"github.com/jcrussell/solvent-streets/internal/stats"
	"github.com/jcrussell/solvent-streets/internal/units"
)

// Default values applied by ResolvedForecast / NormalizeForecast / HexEdge
// when the corresponding field is unset (zero) or out of range. Exported so
// callers that build config views outside ResolvedForecast (e.g.
// export.ResolvedTOML) can apply the same rules without re-hardcoding
// the numbers.
const (
	DefaultHexEdgeM = 100.0
	// MinHexEdgeM is the smallest hex edge (in projected meters) a config may
	// resolve. Cell count grows as 1/edge^2 with no upper bound anywhere in the
	// pipeline: geo.HexGrid rejects only NaN/+/-Inf/<=0, and compute.BuildClippedHexGrid
	// caps nothing. A 2 km x 2 km bbox at edge=1 already yields 1,542,592 hexes;
	// a real 20 km city bbox is ~100x that area, i.e. ~1.5e8 Hex values each
	// carrying a polygon. That is an OOM kill with no diagnostic -- the process
	// just dies mid-compute. A mistyped decimal point is all it takes.
	//
	// 10 m is chosen for headroom, not precision: the finest grid any shipped
	// example uses is 60 m (greater-boston-ma's Cambridge/Somerville), so the
	// floor cannot reject a legitimate config, while capping a large city near
	// ~1.5e6 cells -- slow but survivable.
	MinHexEdgeM       = 10.0
	DefaultInitialPCI = 70.0
	// DefaultHorizonYears is the forecast horizon when forecast.horizon_years is
	// unset. One config has one horizon: forecast.horizon_years is top-level only, and
	// [[include]]d files must agree with the file that includes them, so
	// cities compared side by side are always forecast over the same years.
	DefaultHorizonYears = 30
	// DefaultExcessInflation is forecast.excess_inflation when unset: budgets
	// grow, but repair prices grow a point a year faster. That is the low end
	// of what California's cities saw (docs/validation.md, "Inflation").
	DefaultExcessInflation = 0.01
	// DefaultMinHexArea is the minimum projected hex area (in square
	// meters) below which a clipped boundary sliver is dropped from the
	// heatmap. A single feature inside a tiny clipped hex would render as
	// 100%-covered and visually misrepresent the edge. Cities with smaller
	// hex_edge_m may want to tune this via grid.min_hex_area.
	DefaultMinHexArea = 100.0
	// DefaultCoordinateDecimals is the precision of [lon, lat] floats
	// emitted in exported GeoJSON (the hex grid and the display boundary).
	//
	// 5 decimals is ~1.1 m of latitude and ~0.79 m of longitude at mid
	// latitudes, against a hex edge of 80-300 m — between two and three orders
	// of magnitude below anything the heatmap can express. It costs a digit per
	// coordinate across the two largest files in the export.
	//
	// This does NOT open gaps between adjacent hexes: neighbors share vertices
	// computed from the same col*colSpacing arithmetic, so identical inputs
	// round identically and the shared edge stays shared.
	//
	// Raise it via export.coordinate_decimals if a downstream consumer needs
	// finer resolution than the display does.
	DefaultCoordinateDecimals = 5
	// DefaultBoundarySimplifyM is the Ramer-Douglas-Peucker tolerance, in
	// meters, applied to the DISPLAY copy of the city boundary before it is
	// written to boundary.geojson (or served from /data/boundary.geojson).
	// Nominatim boundaries carry far more vertices than a dashed outline at
	// city zoom can resolve — Jacksonville alone is 205,961 coordinate pairs
	// across 7,371 rings — and 10 m retains ~23.5% of them for a ~0.15%
	// change in enclosed area.
	//
	// This never touches the authoritative boundary: hex clipping
	// (export.cityHexGrid) and the area figures behind
	// meta.json's CityArea/PavedShare read store.GetBoundary directly.
	DefaultBoundarySimplifyM = 10.0
	// DefaultCostMultiplier is 1.0 — no multiplier. Read docs/validation.md §3
	// and §6 before changing it.
	//
	// The cost tiers sit well under Berkeley's loaded StreetSaver schedule
	// (+20% ADA, +15% soft costs, +10% contingency), which invites loading
	// them by ~1.5x. But they are what cities' own reports say they pay, and
	// the annual cost the model makes of them already comes out above what
	// most of those reports publish. A load would widen that gap.
	//
	// The knob exists so the regime is EXPLICIT and adjustable — a city whose
	// own numbers say otherwise sets it, and the Forecast page exposes it as a
	// live slider — not because the shipped default needs it.
	DefaultCostMultiplier = 1.0
)

// Sentinels for failure modes that warrant a remediation hint at the call
// site. Declared here (not in cmdutil) to avoid an import cycle: cmdutil
// imports config. Callers detect these with errors.Is and wrap with
// hint.Withf before returning to the runner.
var (
	ErrConfigNotFound = errors.New("pvmt.toml not found (searched from working directory to root)")
	ErrNoCities       = errors.New("at least one [[cities]] entry is required")
	// ErrInvalidConfig marks the chain returned by Config.Validate. The
	// runner detects it (via errors.Is) and maps the failure to exit
	// code 2 by wrapping in cmdutil.FlagError at the cmdutil/factory
	// boundary -- internal/config cannot import cmdutil without a cycle.
	ErrInvalidConfig = errors.New("invalid config")
)

type Config struct {
	Grid     GridConfig     `toml:"grid"`
	Display  DisplayConfig  `toml:"display"`
	Export   ExportConfig   `toml:"export"`
	Forecast ForecastConfig `toml:"forecast"`
	Cache    CacheConfig    `toml:"cache"`
	Overpass OverpassConfig `toml:"overpass"`
	Cities   []CityConfig   `toml:"cities"`

	// Include pulls cities from other pvmt.toml files into this one, tagging
	// each pulled-in city at the include site. A city present in several
	// includes is merged once with the union of their tags. Resolved by Load
	// (relative to this file's directory); see include.go. When Include is
	// non-empty the file may omit [[cities]] of its own — the ≥1-city
	// requirement is enforced after the merge.
	Include []IncludeSpec `toml:"include,omitempty"`

	// Services overrides the per-service coverage parameters
	// (internal/services.Registry) by name. Only the fields set are applied.
	// Whether each name is a registered service is checked where a command
	// loads the config (the factory), since this package does not import the
	// registry. An array of tables (not a map) so `config show` and the
	// exported Settings tab render it in a stable order.
	Services []ServiceOverride `toml:"services,omitempty"`

	// ConfigID is the opaque identifier used as part of the cities
	// table key (UNIQUE(slug, config_id)). Optional in TOML; when
	// absent it is filled at load time with the 16-char sha256 prefix
	// of the absolute path the config was loaded from (Load) or of
	// the fs.FS-relative name (LoadFS). Users who want a key that is
	// stable across repo moves, renames, or cross-machine sharing set
	// it explicitly. Distinct values disambiguate two configs that
	// happen to define the same city slug (e.g. two examples that both
	// define "Austin").
	ConfigID string `toml:"config_id,omitempty"`

	// SourcePath is the filesystem path of the loaded pvmt.toml file.
	// Set programmatically by Load/FindAndLoad, not a TOML field.
	// Used by export/server to read the raw TOML back for the "Config"
	// tab; not used as a database key (see ConfigID).
	SourcePath string `toml:"-"`

	// loadWarnings holds the non-fatal notices raised while resolving
	// [[include]] blocks — today, one per city whose calibration was
	// superseded by an earlier include under first-include-wins (see
	// include.go). Set by Load; read via LoadWarnings() and printed by
	// factory.warnAfterLoad, since this package has no IOStreams.
	//
	// Unexported so it never decodes from or encodes to TOML. It cannot
	// perturb a snapshot hash: CityHash reads only the resolved compute
	// inputs (hash.go). See TestLoadWarnings_DoNotAffectHash.
	loadWarnings []string `toml:"-"`
}

// LoadWarnings returns the non-fatal notices collected while this config was
// loaded, in the order they were raised. Currently these describe per-city
// calibration superseded by an earlier [[include]]: the merge picks the first
// include's numbers, and this is how that choice reaches the user. Empty for a
// config with no includes or no disagreements.
//
// The returned slice is owned by the Config; callers must not mutate it.
func (c *Config) LoadWarnings() []string { return c.loadWarnings }

// CacheConfig tunes the on-disk HTTP response cache (internal/cache).
type CacheConfig struct {
	// TTL is how long a cached upstream response is served before pvmt asks
	// the upstream again, written as a Go duration ("24h", "72h"). Zero or
	// unset uses cache.DefaultTTL (one week). Overpass and Nominatim send no
	// validators, so a stale entry is re-downloaded in full: a shorter TTL
	// picks up OpenStreetMap edits sooner at the cost of more upstream load.
	// It is read from the loaded config only; an [[include]]d file's [cache]
	// is ignored. A file value must be a duration string of at least
	// MinCacheTTL (checkCacheTTL); negative values are rejected by Validate.
	TTL time.Duration `toml:"ttl"`
}

type DisplayConfig struct {
	Units string `toml:"units"` // "metric" or "imperial" (default: "imperial")
}

// ResolvedMinHexArea returns the heatmap sliver threshold for a city:
// per-city override if set, else the top-level resolution. Mirrors
// ResolvedHexEdge, to which it is coupled — the threshold is an area in the
// same projected units the hex edge sizes, so a city that tunes hex_edge_m
// usually has to tune min_hex_area with it. There is no env layer (none
// exists for grid.min_hex_area), so the chain is city > file > default.
func (c *Config) ResolvedMinHexArea(city *CityConfig) float64 {
	v, _ := c.resolveMinHexAreaForCity(city)
	return v
}

// UnitSystem returns the resolved display unit system. Precedence:
// PVMT_UNITS env > Display.Units file > imperial. Callers that need the
// source label (including --units flag support) use resolveUnits
// directly via Config.Resolve.
func (c *Config) UnitSystem() units.System {
	v, _ := c.resolveUnits("")
	return v
}

type ExportConfig struct {
	// Title names a multi-city site's cities taken together, on its first
	// page. The site itself is always called Solvent Streets.
	Title string `toml:"title"`
	// DefaultCity is the city a multi-city site features, by name or slug.
	// Resolve via Config.DefaultCitySlug(); unset, it is the first city in
	// the city menu.
	DefaultCity string `toml:"default_city,omitempty"`
	// SiteURL is the address the exported site is published at. Resolve via
	// Config.SiteURL(). A link works without it: it is for what has to name a
	// page in full (canonical and og:url tags, sitemap.xml, the 404 page's
	// link home), each left out when unset.
	SiteURL string `toml:"site_url,omitempty"`
	// CoordinateDecimals sets the precision of emitted GeoJSON
	// coordinates — the hex grid and the display boundary. Resolve via
	// Config.CoordinateDecimals(); zero or unset falls back to
	// DefaultCoordinateDecimals.
	CoordinateDecimals int `toml:"coordinate_decimals"`
	// BoundarySimplifyM is the RDP tolerance in meters for the display
	// boundary. Resolve via Config.BoundarySimplifyM(); zero or unset falls
	// back to DefaultBoundarySimplifyM, and a NEGATIVE value opts out
	// entirely (the stored GeoJSON is emitted byte-for-byte).
	BoundarySimplifyM float64 `toml:"boundary_simplify_m"`
}

// DefaultCitySlug is the slug of the city a multi-city site features, or ""
// when export.default_city is unset.
func (c *Config) DefaultCitySlug() string {
	return Slugify(c.Export.DefaultCity)
}

// SiteURL is export.site_url with the trailing slash of the site's first page,
// or "" when unset.
func (c *Config) SiteURL() string {
	if c.Export.SiteURL == "" {
		return ""
	}
	return strings.TrimRight(c.Export.SiteURL, "/") + "/"
}

// CoordinateDecimals returns the effective GeoJSON coordinate precision:
// the configured value if positive, else DefaultCoordinateDecimals.
func (c *Config) CoordinateDecimals() int {
	if c.Export.CoordinateDecimals > 0 {
		return c.Export.CoordinateDecimals
	}
	return DefaultCoordinateDecimals
}

// BoundarySimplifyM returns the effective display-boundary simplification
// tolerance in meters.
//
// Unlike CoordinateDecimals this keys on zero-vs-nonzero, NOT on positive:
// a negative tolerance is the documented byte-exact opt-out, so it has to
// survive the resolver rather than being folded into the default. Only an
// unset (zero) value falls back.
func (c *Config) BoundarySimplifyM() float64 {
	return cmp.Or(c.Export.BoundarySimplifyM, DefaultBoundarySimplifyM)
}

// The URL schemes a config may name.
const (
	schemeHTTPS = "https"
	schemeHTTP  = "http"
)

type ForecastConfig struct {
	InitialPCI   float64       `toml:"initial_pci"`            // starting PCI, in (0, 100]; 0 means "use default 70"
	DecayRate    float64       `toml:"decay_rate"`             // PCI decay k-value, 0 = use class defaults
	GrowthRate   float64       `toml:"growth_rate"`            // annual pavement growth rate (0.01 = 1%)
	HorizonYears int           `toml:"horizon_years,omitzero"` // forecast horizon, default 30; top-level only
	CostTiers    []CostTierCfg `toml:"cost_tiers"`             // custom cost tiers
	// TreatmentCycleYears is the pavement treatment cycle N: the model schedules
	// ~1/N of the network for treatment each year, so annual need = full-network
	// cost / N. 0 = use forecast.DefaultTreatmentCycleYears (~12); the default is
	// resolved in the forecast core (ResolveCycleYears), not here, so every
	// construction path gets a safe divisor. Scales break_even by 1/N and drives
	// the insolvency threshold. A value type (not *float64): 0 is never a real
	// cycle, so it serves as the unset sentinel.
	TreatmentCycleYears float64 `toml:"treatment_cycle_years"`
	// CurrentBudget is the city's annual pavement-repair budget in
	// dollars, used by the solvency export (insolvency year, break-even,
	// funding gap). A value type, NOT *float64: 0 means
	// "not provided" — no real city budgets a literal $0 — and disables
	// the budget-dependent metrics for that city. Must be a cited figure
	// in shipped examples (the site makes dollar claims about named cities).
	CurrentBudget float64 `toml:"current_budget,omitzero"`

	// InitialPCICite and Budget say where InitialPCI and CurrentBudget come
	// from. Each belongs to the figure beside it: a layer that sets the figure
	// also replaces (or clears) its source.
	InitialPCICite *Citation `toml:"initial_pci_cite,omitempty"`
	Funding        *Funding  `toml:"funding,omitempty"`

	// HoldPCIBudget is the city's own published cost of holding its streets'
	// average PCI, in dollars a year. That usually lets the backlog grow, so
	// it does not stand for the break-even budget, which is never below it
	// (forecast.BreakEvenScale). 0 means none is published.
	HoldPCIBudget float64 `toml:"hold_pci_budget,omitzero"`
	// HoldPCIBudgetCite says where HoldPCIBudget comes from, as
	// InitialPCICite does for InitialPCI.
	HoldPCIBudgetCite *Citation `toml:"hold_pci_budget_cite,omitempty"`

	// CostMultiplier multiplies the cost tiers to turn BARE construction prices
	// into the LOADED program cost a municipality actually budgets. Berkeley's
	// StreetSaver schedule itemizes the stack as +20% ADA curb-ramp compliance
	// (federal law: touch a street, rebuild the ramps), +15% soft costs
	// (design, inspection, project management) and +10% contingency —
	// 1.20 x 1.15 x 1.10 = 1.518. That stack is what this knob EXPRESSES, but
	// it is NOT the default: DefaultCostMultiplier is 1.0, because the model's
	// annual cost already comes out above what most cities publish, and
	// applying 1.5 on top would widen that. See DefaultCostMultiplier and docs/validation.md §3.
	//
	// This is a separate knob from cost_tiers because the two vary
	// independently: regional construction PRICING belongs in the tiers, which
	// are already per-city, while the overhead stack is policy-driven and
	// roughly structural everywhere. A city that commits its own already-loaded
	// [[forecast.cost_tiers]] schedule keeps the multiplier at 1.0 so the load
	// is not applied twice.
	//
	// 0 = unset, resolved to DefaultCostMultiplier. Set 1.0 for bare
	// construction pricing. Validate rejects non-positive and absurd values.
	CostMultiplier float64 `toml:"cost_multiplier,omitempty"`

	// ExcessInflation is how much faster than the budget repair prices rise,
	// per year (forecast.Params.ExcessInflation). A pointer because 0 is a
	// value, a budget that keeps pace; nil is DefaultExcessInflation. Top-level
	// only, so cities shown side by side share one outlook.
	ExcessInflation *float64 `toml:"excess_inflation,omitempty"`

	// growthRateSet records that growth_rate was written explicitly in the
	// TOML, as opposed to being absent and decoding to 0. GrowthRate is the one
	// field here where 0 is a legitimate value a user might mean — "this city
	// does not grow" — rather than an unset sentinel: initial_pci, decay_rate,
	// horizon_years, treatment_cycle_years and current_budget all have no real 0 case,
	// so zero-as-unset is correct for them and they need no presence bit.
	//
	// It tells a per-city `growth_rate = 0` from an absent one, so a city can
	// opt out of a positive top-level rate. Unexported on purpose: it must not decode from
	// TOML and must not be emitted by `config show`; the snapshot hash sees
	// only the resolved growth rate it produces. It rides along on struct copies, which is
	// exactly what the [[include]] merge does.
	growthRateSet bool
}

// forecastInputNames is what pvmt.toml calls the inputs forecast.Inputs
// validates, where the key differs from the forecast package's name.
var forecastInputNames = map[string]string{
	forecast.FieldBudget: "current_budget",
}

// ForecastCostTiers is fc's cost tiers as the forecast takes them; nil when
// none are configured (the forecast's defaults apply).
func (fc *ForecastConfig) ForecastCostTiers() []forecast.CostTier {
	var tiers []forecast.CostTier
	for _, t := range fc.CostTiers {
		tiers = append(tiers, forecast.CostTier{MinPCI: t.MinPCI, MaxPCI: t.MaxPCI, CostPerSqM: t.CostPerSqM, Label: t.Label})
	}
	return tiers
}

// Params is the forecast's parameters under fc for one resource's own
// forecast, priced at that resource's rates (forecast.NewParamsForResource);
// an empty resourceType prices at the road tiers, for cohorts that carry
// their own cost scale.
func (fc *ForecastConfig) Params(resourceType string) *forecast.Params {
	p := forecast.NewParamsForResource(resourceType, fc.GrowthRate, fc.ForecastCostTiers(), fc.TreatmentCycleYears, fc.ResolvedCostMultiplier())
	p.ExcessInflation = fc.ResolvedExcessInflation()
	return p
}

// Validate rejects forecast settings outside the bounds the forecast package
// states (forecast.Inputs.Validate), naming the TOML key. Zero is allowed for
// the fields where it means "use the default" (initial_pci, decay_rate, horizon_years,
// treatment_cycle_years, cost_multiplier); growth_rate has no such sentinel, so
// its 0 is a legitimate "no growth".
//
// The bounds are the forecast package's because the browser forecast and the
// game validate the exported seed against the same ones: a config that loads
// cannot export a seed they refuse.
func (fc *ForecastConfig) Validate() error {
	in := forecast.Inputs{
		InitialPCI:      fc.InitialPCI,
		DecayRate:       fc.DecayRate,
		GrowthRate:      fc.GrowthRate,
		Years:           float64(fc.HorizonYears),
		Budget:          fc.CurrentBudget,
		CycleYears:      fc.TreatmentCycleYears,
		CostMultiplier:  fc.CostMultiplier,
		ExcessInflation: fc.ResolvedExcessInflation(),
		CostTiers:       fc.ForecastCostTiers(),
	}
	// An unset horizon is the default one; a negative one stays out of range.
	if fc.HorizonYears == 0 {
		in.Years = DefaultHorizonYears
	}
	if err := in.Validate(forecastInputNames); err != nil {
		return fmt.Errorf("forecast.%w", err)
	}
	if !(fc.HoldPCIBudget >= 0) || !stats.IsFinite(fc.HoldPCIBudget) {
		return fmt.Errorf("forecast.hold_pci_budget %v must be a positive number of dollars a year", fc.HoldPCIBudget)
	}
	for _, f := range []struct {
		name  string
		unset bool
		cite  *Citation
	}{
		{"initial_pci", fc.InitialPCI == 0, fc.InitialPCICite},
		{"hold_pci_budget", fc.HoldPCIBudget == 0, fc.HoldPCIBudgetCite},
	} {
		if err := validateCite(f.cite, f.name, f.unset); err != nil {
			return fmt.Errorf("forecast.%w", err)
		}
	}
	if fc.Funding != nil {
		if err := fc.Funding.validate(fc.CurrentBudget); err != nil {
			return fmt.Errorf("forecast.%w", err)
		}
	}
	return nil
}

type CostTierCfg struct {
	MinPCI     float64 `toml:"min_pci"`
	MaxPCI     float64 `toml:"max_pci"`
	CostPerSqM float64 `toml:"cost_per_sqm"`
	Label      string  `toml:"label"`
}

type CityConfig struct {
	Name      string  `toml:"name"`
	Overpass  bool    `toml:"overpass"`
	ArcGISURL string  `toml:"arcgis_url"`
	HexEdgeM  float64 `toml:"hex_edge_m"`
	// MinHexArea overrides [grid].min_hex_area for this city (square
	// meters; see DefaultMinHexArea). It exists because the threshold is
	// coupled to HexEdgeM — a finer grid needs a smaller sliver threshold —
	// and HexEdgeM is per-city. It is flattened onto the city by the
	// [[include]] merge alongside hex_edge_m (see effectiveMinHexArea): an
	// included example's [grid].min_hex_area would otherwise be lost,
	// since the including file's top-level tables are the parent's and the
	// child's are discarded. Resolve via Config.ResolvedMinHexArea; zero or
	// unset falls back to the top level, then to DefaultMinHexArea.
	// Negative values are rejected at config load.
	MinHexArea float64         `toml:"min_hex_area"`
	Forecast   *ForecastConfig `toml:"forecast,omitempty"`
	// Tags are optional grouping labels for the city selector and the
	// dashboard's tag filters. A tag is either a plain label ("Bay Area",
	// "Top 50"), which belongs to the default "group" dimension, or a
	// "dimension:value" pair ("state:CA", "metro:Bay Area"); each dimension
	// renders as its own filter and the city selector is grouped by the default
	// dimension. A city may carry several values in one dimension
	// (multi-membership); cities with no group tag fall into an ungrouped
	// "Other" set. A "state:XX" tag is derived from the ", XX" name suffix at
	// export time unless one is given explicitly (see EffectiveTags). Tags are
	// usually assigned at the [[include]] site so a city pulled in by several
	// includes (e.g. a Bay Area metro that is also a top-50 city) accumulates
	// the union of their tags.
	Tags []string `toml:"tags,omitempty"`
	// BoundaryRelationID is the OSM relation ID for the city's admin
	// boundary (admin_level typically 8). Set this for cities whose
	// boundary is reachable only via Overpass — e.g. Albuquerque, NM
	// (relation 171262), where OSM models the city as a place=city
	// node and Nominatim's index doesn't surface the admin boundary.
	// When unset (the common case), the ingest path uses Nominatim
	// search by Name.
	BoundaryRelationID int64 `toml:"boundary_relation_id"`

	// Facilities are hand-placed points of service for this city, used by
	// `pvmt services compute` alongside (or instead of) the OSM-ingested
	// ones when OpenStreetMap coverage is poor — e.g. a fire station that
	// is unmapped or mapped as an untagged building. Each carries the
	// service name it belongs to.
	Facilities []FacilityConfig `toml:"facilities,omitempty"`

	// AllowPrivateArcGIS opts this city's ArcGISURL out of the
	// loopback / link-local / private-IP defense.
	// Required only for staging or self-hosted ArcGIS endpoints on
	// internal networks; public ArcGIS endpoints work without it.
	AllowPrivateArcGIS bool `toml:"allow_private_arcgis"`

	// Census opts the city out of the 2020 Census population layer when set
	// to false (unset means enabled). The census steps of `pvmt all ingest`
	// and `pvmt all compute` skip a city that opts out — set it for a city
	// outside the US, where TIGERweb has no blocks. Read via CensusEnabled.
	Census *bool `toml:"census,omitempty"`

	// --- Source identity: set by the [[include]] merge, never by a user. ---
	//
	// A city reached through [[include]] belongs to the file that declared it,
	// not to the file that included it. Without SourceConfigID, a union config
	// gets its own cities rows (keyed on ConfigID), so it cannot see any of the
	// data the source example ingested and computed — which is exactly why
	// `make site` could not run. (The snapshot key needs no stamp: CityHash is
	// a function of the city's resolved inputs, so it already matches the
	// source's whenever the inputs do.)
	//
	// Both are toml:"-" or unexported: BurntSushi skips them, so they never
	// appear in a user's file and never round-trip through ResolvedTOML.
	//
	// They are stamped ONLY when still empty, so a city that arrives through
	// nested includes keeps the identity of the file that actually declared it
	// rather than the middle file's.

	// SourceConfigID is the ConfigID of the config that declared this city.
	// Empty means "declared directly by the config holding it".
	SourceConfigID string `toml:"-"`

	// sourceInputs is the source config's resolution of this city's compute
	// inputs (hex edge, census, services, facilities). It decides nothing; it
	// lets SourceDivergence say which setting makes this config's hash for
	// the city differ from the source's. nil for a hand-built CityConfig.
	sourceInputs *computeInputs

	// sourceServices is the [[services]] list of the config that declared this
	// city, stamped with SourceConfigID. [[services]] are a top-level table,
	// so the [[include]] merge would otherwise drop an included file's list
	// and run its cities under the including file's.
	// ResolvedServices reads it.
	sourceServices []ServiceOverride
}

// ResolvedServices is the [[services]] list that applies to city: its
// declaring config's for a city reached through [[include]], else this
// config's own. Every reader of service settings for a city goes through it
// (the hash, services compute, export), so an included city is computed,
// hashed and published under the settings its own config states. A nil city
// gets this config's list.
func (c *Config) ResolvedServices(city *CityConfig) []ServiceOverride {
	if city != nil && city.SourceConfigID != "" {
		return city.sourceServices
	}
	return c.Services
}

// ServiceOverride adjusts one service's coverage parameters. A nil numeric
// field keeps the registry default; a set one replaces it, 0 included
// (turnout_s = 0 times travel alone). Pointers rather than zero-as-unset
// because 0 is a value a user can mean, and because BurntSushi's MetaData
// cannot address one element of a [[services]] array to tell absent from 0.
type ServiceOverride struct {
	// Name is the service key ("fire").
	Name string `toml:"name"`
	// TurnoutS is the fixed overhead in seconds added to every travel time.
	TurnoutS *float64 `toml:"turnout_s,omitempty"`
	// TravelThresholdS is the travel time within which a hex counts as covered.
	TravelThresholdS *float64 `toml:"travel_threshold_s,omitempty"`
}

// FacilityConfig is one hand-placed facility (see CityConfig.Facilities).
type FacilityConfig struct {
	Service string  `toml:"service"`
	Name    string  `toml:"name,omitempty"`
	Lat     float64 `toml:"lat"`
	Lon     float64 `toml:"lon"`
}

type GridConfig struct {
	HexEdgeM float64 `toml:"hex_edge_m"`
	// MinHexArea drops boundary-sliver hexes, in square meters, from the map,
	// the stats and the play board (see DefaultMinHexArea). It sits beside
	// HexEdgeM because the two are coupled: a threshold above a full hex's
	// area drops every hex. Resolve via Config.ResolvedMinHexArea; a zero or unset
	// value falls back to the default, which is what most cities want.
	// Negative values are rejected at config load.
	MinHexArea float64 `toml:"min_hex_area"`
}

// ResolvedHexEdge returns the hex edge for a city: per-city override if
// set, else the top-level resolution.
func (c *Config) ResolvedHexEdge(city *CityConfig) float64 {
	v, _ := c.resolveHexEdgeForCity(city)
	return v
}

// CityConfigID returns the ConfigID that owns city's row in the cities table.
//
// For a city declared directly this is the config's own ConfigID. That is a
// deliberate divergence from CityHash: the snapshot key says what results were
// computed FROM, so two files resolving the same settings for a city hash the
// same, while the row key says which config OWNS the city, so two unrelated
// files that happen to define the same slug get distinct rows — and, since
// snapshots belong to a row, never read each other's results even when their
// hashes agree (see TestHash_SameContentDiffPath). A city reached through
// [[include]] is not that case — it IS the included file's city — so it keeps
// the source's id and resolves to the same row the source example ingested
// into.
func (c *Config) CityConfigID(city *CityConfig) string {
	if city != nil && city.SourceConfigID != "" {
		return city.SourceConfigID
	}
	return c.ConfigID
}

// ResolvedForecast returns the forecast config for city with all layers
// merged (env > per-city > top-level) and defaults applied. Every field
// that NormalizeForecast owns (InitialPCI, HorizonYears) is guaranteed valid on
// the returned value — callers read them directly. A nil city is treated
// as "no per-city overrides."
//
// Invalid or out-of-range env values are ignored so the merged config
// still reflects the next layer down; EnvProblems reports them.
func (c *Config) ResolvedForecast(city *CityConfig) ForecastConfig {
	fc, _ := c.resolveForecast(city)
	return fc
}

// validInitialPCI reports whether v states a starting PCI, a value in
// (0, forecast.MaxPCI]. Every layer reads anything else as unset: 0 is the
// "use the default" sentinel, and a negative, above-scale or NaN value never
// overrides the layer below it.
func validInitialPCI(v float64) bool { return v > 0 && v <= forecast.MaxPCI }

// horizonOrDefault is the forecast horizon a horizon_years setting stands for:
// DefaultHorizonYears when it is unset (<= 0).
func horizonOrDefault(years int) int {
	if years <= 0 {
		return DefaultHorizonYears
	}
	return years
}

// ResolvedExcessInflation is ExcessInflation, or DefaultExcessInflation when
// unset.
func (fc *ForecastConfig) ResolvedExcessInflation() float64 {
	if fc.ExcessInflation == nil {
		return DefaultExcessInflation
	}
	return *fc.ExcessInflation
}

// forecastDefaulted names the fields applyForecastDefaults filled.
type forecastDefaulted struct {
	InitialPCI, HorizonYears, CostMultiplier, ExcessInflation bool
}

// applyForecastDefaults is the one default step for a forecast config: it
// fills an unset or out-of-range InitialPCI, HorizonYears, CostMultiplier and
// ExcessInflation with the package defaults and reports which it filled. DecayRate, GrowthRate,
// CostTiers and TreatmentCycleYears take their defaults in the forecast
// package and are left alone. Idempotent.
func applyForecastDefaults(fc *ForecastConfig) forecastDefaulted {
	var d forecastDefaulted
	if !validInitialPCI(fc.InitialPCI) {
		fc.InitialPCI, d.InitialPCI = DefaultInitialPCI, true
	}
	if y := horizonOrDefault(fc.HorizonYears); y != fc.HorizonYears {
		fc.HorizonYears, d.HorizonYears = y, true
	}
	if mult := fc.ResolvedCostMultiplier(); mult != fc.CostMultiplier {
		fc.CostMultiplier, d.CostMultiplier = mult, true
	}
	if fc.ExcessInflation == nil {
		fc.ExcessInflation, d.ExcessInflation = new(fc.ResolvedExcessInflation()), true
	}
	return d
}

// NormalizeForecast applies the forecast defaults (applyForecastDefaults) to a
// config that did not come through ResolvedForecast.
func NormalizeForecast(fc *ForecastConfig) {
	applyForecastDefaults(fc)
}

// ResolvedCostMultiplier is the effective loaded-cost multiplier: the configured
// value when positive, else DefaultCostMultiplier.
//
// Unlike DecayRate and CostTiers, this default is applied HERE rather than
// downstream in the forecast package. The forecast core treats a zero multiplier
// as 1.0 (bare) on purpose — a projector built without going through config,
// as tests and the WASM bridge do, must not silently acquire the config
// default — so if
// config did not resolve it, an unset config would price at bare and the
// default would never take effect.
func (fc *ForecastConfig) ResolvedCostMultiplier() float64 {
	if fc == nil || fc.CostMultiplier <= 0 {
		return DefaultCostMultiplier
	}
	return fc.CostMultiplier
}

// Slug returns a URL-safe slug for the city name.
func (c *CityConfig) Slug() string {
	return Slugify(c.Name)
}

var (
	nonAlnum       = regexp.MustCompile(`[^a-z0-9]+`)
	combiningMarks = regexp.MustCompile(`\p{Mn}+`)
)

// Slugify converts a name to a URL-safe slug: lowercase, each accented letter
// as the plain one, and every run of anything else as one hyphen.
func Slugify(name string) string {
	s := combiningMarks.ReplaceAllString(norm.NFD.String(name), "")
	s = strings.ToLower(s)
	s = nonAlnum.ReplaceAllString(s, "-")
	s = strings.Trim(s, "-")
	return s
}

// LoadFS reads a pvmt.toml config from fsys at the given name. This is
// the fs.FS-oriented entrypoint for hermetic tests; production callers
// should use Load.
//
// SourcePath is set to name (the fs-relative name). ConfigID is filled
// from a hash of name when the TOML did not set it explicitly — this
// is deterministic but not meaningful, since LoadFS is test-only and
// the fs-relative name is not a real filesystem path.
func LoadFS(fsys fs.FS, name string) (*Config, error) {
	data, err := fs.ReadFile(fsys, name)
	if err != nil {
		return nil, fmt.Errorf("read config: %w", err)
	}
	cfg, err := parseConfig(data)
	if err != nil {
		return nil, err
	}
	// Includes resolve against the real filesystem relative to the including
	// file's directory, which the fs.FS-relative LoadFS cannot do. Rather than
	// silently ignore them, reject — include-using configs must go through Load.
	if len(cfg.Include) > 0 {
		return nil, errors.Join(ErrInvalidConfig,
			errors.New("[[include]] is not supported via LoadFS; load the config from a real path with Load"))
	}
	cfg.SourcePath = name
	if cfg.ConfigID == "" {
		cfg.ConfigID = hashBytes([]byte(name))
	}
	return cfg, nil
}

// Load reads a pvmt.toml config from the given filesystem path.
//
// SourcePath is the caller-supplied path verbatim (used by export/server
// to read the raw TOML back).
//
// ConfigID is filled from the 16-char sha256 prefix of the absolute form
// of path when the TOML did not set it explicitly. Absolutizing the path
// before hashing means two callers that point at the same file with
// different spellings (a relative path from `make site` and `pvmt all`'s
// absolute-path FindAndLoad) produce the same ConfigID, so they reach
// the same cities row.
//
// Load uses os.ReadFile directly (rather than delegating to LoadFS) so
// the read error carries the full path the caller supplied — a caller that
// passes a wrong path wants to see which path failed, not just the basename.
func Load(path string) (*Config, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("resolve config path %q: %w", path, err)
	}
	warn := &calibrationWarnings{}
	cfg, err := loadResolved(abs, map[string]bool{}, 0, map[string]*Config{}, warn)
	if err != nil {
		return nil, err
	}
	// Non-fatal include notices ride out on the Config because this package
	// cannot print; the CLI boundary emits them. Rendered here because this is
	// where the top-level config's directory is known — every include path in
	// a warning is anchored to it, so a nested tree cannot produce two
	// different files that both print as "../pvmt.toml". Assigned before
	// Validate so a config that then fails validation still carries them for
	// any caller that inspects it.
	cfg.loadWarnings = warn.render(filepath.Dir(abs))
	// SourcePath keeps the caller's spelling (used by export/server to read the
	// raw TOML back); ConfigID keys on the absolute path so two spellings of the
	// same file agree.
	cfg.SourcePath = path
	if cfg.ConfigID == "" {
		cfg.ConfigID = hashBytes([]byte(abs))
	}
	// Post-merge: enforce the full invariants the relaxed per-file parse defers
	// (≥1 city across the merged set, unique slugs, per-city shape).
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

// parseConfig decodes and validates TOML bytes into a Config. Shared
// between Load and LoadFS.
//
// Unknown TOML keys are rejected: a typo
// in a key name would otherwise unmarshal as the zero value and
// silently produce a degenerate config. Using toml.Decode lets us
// inspect MetaData.Undecoded() to surface the typo at load time
// instead of hours later in production.
func parseConfig(data []byte) (*Config, error) {
	var cfg Config
	md, err := toml.Decode(string(data), &cfg)
	if err != nil {
		if misplaced := misplacedOverpassFlag(data); misplaced != nil {
			return nil, misplaced
		}
		return nil, fmt.Errorf("parse config: %w", err)
	}
	if undecoded := md.Undecoded(); len(undecoded) > 0 {
		return nil, unknownKeysError(undecoded, data)
	}
	if err := checkCacheTTL(md, cfg.Cache.TTL); err != nil {
		return nil, err
	}
	if err := refuseExplicitZeros(data); err != nil {
		return nil, err
	}
	// A file that declares [[include]] may legitimately have no [[cities]] of
	// its own — the cities arrive from the merge in Load. Defer the ≥1-city
	// requirement to the post-merge Validate then; still validate every other
	// invariant (grid, forecast, per-city shape) on whatever cities are present.
	//
	// applyForecastPresence must run BEFORE validate: the [[include]]
	// calibration gate asks forecastIsZero whether this file states a
	// top-level [forecast], and an explicit `growth_rate = 0` is only
	// distinguishable from an absent one via the presence bit this sets.
	// Validating first left the bit false, so a transitive parent could
	// smuggle a zero growth rate past the per-file gate.
	applyForecastPresence(&cfg, data)
	if err := cfg.validate(len(cfg.Include) == 0); err != nil {
		return nil, err
	}
	return &cfg, nil
}

// forecastPresence shadows just the forecast fields whose absence is
// meaningful, using pointers so "absent" and "explicitly zero" are
// distinguishable. It exists because BurntSushi's MetaData cannot address an
// individual [[cities]] element — IsDefined("cities", "forecast",
// "growth_rate") is false even when a city sets it, and Keys() flattens every
// array element into one undifferentiated list — so per-city presence has to
// come from a second decode rather than from decode metadata.
type forecastPresence struct {
	Forecast struct {
		GrowthRate *float64 `toml:"growth_rate"`
	} `toml:"forecast"`
	Cities []struct {
		Forecast *struct {
			GrowthRate *float64 `toml:"growth_rate"`
		} `toml:"forecast"`
	} `toml:"cities"`
}

// applyForecastPresence records which forecast fields the TOML stated
// explicitly. Decode errors are impossible here (the same bytes already decoded
// into a full Config above) and are ignored rather than reported: presence is a
// refinement, and failing the whole load over it would be worse than falling
// back to the zero-as-unset behavior.
func applyForecastPresence(cfg *Config, data []byte) {
	var p forecastPresence
	if _, err := toml.Decode(string(data), &p); err != nil {
		return
	}
	cfg.Forecast.growthRateSet = p.Forecast.GrowthRate != nil
	for i := range cfg.Cities {
		if i >= len(p.Cities) || cfg.Cities[i].Forecast == nil {
			continue
		}
		pc := p.Cities[i].Forecast
		cfg.Cities[i].Forecast.growthRateSet = pc != nil && pc.GrowthRate != nil
	}
}

// misplacedOverpassFlag explains a top-level `overpass = true` (or false), the city data
// source written above the first [[cities]]. The top-level key is the
// [overpass] table, so the decoder's own error is a type mismatch naming a Go
// type. Returns nil when the file has no such key.
func misplacedOverpassFlag(data []byte) error {
	// A decode error leaves probe with whatever parsed before it, which is
	// still a fair reading of the key, so the error itself is not needed.
	var probe map[string]any
	_, _ = toml.Decode(string(data), &probe)
	flag, isFlag := probe["overpass"].(bool)
	if !isFlag {
		return nil
	}
	return errors.Join(ErrInvalidConfig, fmt.Errorf(
		"overpass = %t belongs inside [[cities]] (move it below a city's name); "+
			"the top-level [overpass] table takes url", flag))
}

// MinCacheTTL is the shortest [cache] ttl a config may set. Anything shorter
// is almost certainly a unit slip, and it re-fetches every upstream response
// on every run.
const MinCacheTTL = time.Minute

// checkCacheTTL rejects a [cache] ttl that is not a duration string, or is
// shorter than MinCacheTTL. It reads the decode metadata because the decoder
// accepts a bare integer as nanoseconds: `ttl = 86400` would load as 86.4µs.
func checkCacheTTL(md toml.MetaData, ttl time.Duration) error {
	if !md.IsDefined("cache", "ttl") {
		return nil
	}
	if typ := md.Type("cache", "ttl"); typ != "String" {
		return errors.Join(ErrInvalidConfig, fmt.Errorf(
			"cache.ttl must be a duration string such as \"24h\" or \"168h\", not a bare %s", strings.ToLower(typ)))
	}
	if ttl < MinCacheTTL {
		return errors.Join(ErrInvalidConfig, fmt.Errorf(
			"cache.ttl %s is shorter than the one-minute minimum (omit it for the one-week default; use --force to bypass the cache for one run)",
			ttl))
	}
	return nil
}

// FindAndLoad searches for pvmt.toml starting from dir, walking up to root.
// Only a missing file moves the search up a directory: a pvmt.toml that is
// there but cannot be stat'ed (a permission or I/O error) is returned as an
// error, never treated as absent, which would silently run on defaults or
// on a config further up.
func FindAndLoad(dir string) (*Config, error) {
	for {
		path := filepath.Join(dir, "pvmt.toml")
		_, err := os.Stat(path)
		if err == nil {
			return Load(path)
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("looking for config: %w", err)
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return nil, ErrConfigNotFound
}

// Validate rejects a parsed Config that violates a shape invariant before
// any consumer trusts its values. Errors are joined under ErrInvalidConfig
// so the cmdutil boundary can wrap them in FlagError (exit code 2).
// Note: hex-edge values of 0 are explicitly allowed; ResolvedHexEdge falls back
// to DefaultHexEdgeM. Only negative values are rejected.
func (c *Config) Validate() error {
	return c.validate(true)
}

// validateIngestTables checks the root-only tables that steer ingest:
// [cache] and [overpass].
func (c *Config) validateIngestTables() error {
	if c.Cache.TTL < 0 {
		return errors.Join(ErrInvalidConfig,
			fmt.Errorf("cache.ttl %s must not be negative (omit it for the default; use --force to bypass the cache)", c.Cache.TTL))
	}
	if c.Overpass.URL != "" {
		if reason := checkOverpassURL(c.Overpass.URL); reason != "" {
			return errors.Join(ErrInvalidConfig, fmt.Errorf("overpass.url %q %s", c.Overpass.URL, reason))
		}
	}
	return nil
}

// validate is Validate with a switch for the ≥1-city requirement. parseConfig
// passes requireCities=false for an include-bearing file (its cities arrive
// during the Load merge); Load re-runs the full check post-merge.
func (c *Config) validate(requireCities bool) error {
	if requireCities && len(c.Cities) == 0 {
		return errors.Join(ErrInvalidConfig, ErrNoCities)
	}
	// A config that pulls cities in via [[include]] must keep its own top-level
	// calibration empty. The merge flattens each included example's calibration
	// into per-city overrides only for the fields that example set, so a
	// non-empty top-level here would silently re-calibrate every city that
	// inherited a package default — hundreds of forecast numbers changing with no
	// diagnostic. Reject it (documented invariant; no shipped example violates
	// it). Runs both per-file (a bad including file, incl. transitive parents)
	// and post-merge, where Include is still populated and the top-level tables
	// are unchanged, so it stays satisfied.
	//
	// grid.min_hex_area is gated with hex_edge_m because the two are coupled
	// (effectiveMinHexArea): a parent threshold sized for the default 100 m
	// grid can silently blank a metro that flattened a fine hex edge —
	// greater-boston's 60 m Cambridge grid has ~9.4k m² hexes, and
	// filterHexSlivers drops every one of them under a 20k parent threshold
	// with no error from BuildHexGeoJSONOn. [display] and [export] carry no
	// per-city layer and stay legal in an including file (examples/all relies
	// on them).
	//
	// forecast.horizon_years and forecast.excess_inflation are the exceptions:
	// they are not per-city calibrations but the config's one outlook, which
	// included files must already agree with (checkIncludedOutlook), so
	// stating them here re-calibrates nothing.
	calibration := c.Forecast
	calibration.HorizonYears, calibration.ExcessInflation = 0, nil
	if len(c.Include) > 0 && (!forecastIsZero(calibration) || c.Grid.HexEdgeM > 0 || c.Grid.MinHexArea > 0) {
		return errors.Join(ErrInvalidConfig, errors.New(
			"a config with [[include]] must keep top-level [grid] and [forecast] (other than forecast.horizon_years and forecast.excess_inflation) empty; "+
				"they would silently re-calibrate included cities (set per-city or per-example instead)"))
	}
	if err := validateGrid("grid", c.Grid.HexEdgeM, c.Grid.MinHexArea); err != nil {
		return err
	}
	if err := c.validateIngestTables(); err != nil {
		return err
	}
	// Only once every city is known: a file with [[include]] is first checked
	// before its includes are merged.
	if requireCities {
		if err := c.validateDefaultCity(); err != nil {
			return err
		}
	}
	if err := c.validateSiteURL(); err != nil {
		return err
	}
	// export.coordinate_decimals feeds CoordinateDecimals(), which silently
	// falls back to DefaultCoordinateDecimals for any non-positive value — so a
	// negative literal (a typo) loads clean and the intended precision is lost
	// with no diagnostic. Reject it up front. maxCoordinateDecimals caps the
	// upper end: a float64 lon/lat carries ~15 significant decimal digits, so
	// anything beyond that is spurious precision (almost certainly a typo) and
	// bloats the emitted GeoJSON. 0 is allowed (means "use the default").
	const maxCoordinateDecimals = 15
	if c.Export.CoordinateDecimals < 0 || c.Export.CoordinateDecimals > maxCoordinateDecimals {
		return errors.Join(ErrInvalidConfig,
			fmt.Errorf("export.coordinate_decimals %d out of range (0-%d, or 0 for default)",
				c.Export.CoordinateDecimals, maxCoordinateDecimals))
	}
	// export.boundary_simplify_m is deliberately permissive about sign — a
	// negative value is the byte-exact opt-out (see BoundarySimplifyM) — but
	// NaN and ±Inf must be rejected, and not for tidiness: TOML accepts the
	// `nan` and `inf` float literals, `NaN > maxBoundarySimplifyM` is false, so
	// such a value loads clean and reaches the simplifier. simplefeatures'
	// Ramer-Douglas-Peucker breaks its inner loop on `maxDist <= threshold`,
	// which is never true for NaN, so the search interval never collapses and
	// the export HANGS rather than failing. (A negative threshold has the same
	// non-termination property, which is why the simplifier short-circuits the
	// opt-out before calling Simplify rather than passing it through.)
	//
	// The upper bound is a typo guard: past a kilometer the "boundary" is no
	// longer recognizable as the city, and nobody wants that on purpose.
	const maxBoundarySimplifyM = 1000.0
	if !stats.IsFinite(c.Export.BoundarySimplifyM) {
		return errors.Join(ErrInvalidConfig,
			fmt.Errorf("export.boundary_simplify_m must be a finite number, got %g",
				c.Export.BoundarySimplifyM))
	}
	if c.Export.BoundarySimplifyM > maxBoundarySimplifyM {
		return errors.Join(ErrInvalidConfig,
			fmt.Errorf("export.boundary_simplify_m %g exceeds the %g m maximum (0 for default, negative to disable)",
				c.Export.BoundarySimplifyM, maxBoundarySimplifyM))
	}
	// Reject an unknown display.units rather than silently rendering imperial:
	// units.ParseSystem maps any unrecognized string (incl. typos like "metirc")
	// to Imperial, so without this a misspelling loads clean and misreports every
	// area. The PVMT_UNITS env path gates on IsKnown too, so both sources are
	// checked the same way. Empty is allowed (means "default").
	if c.Display.Units != "" && !units.IsKnown(c.Display.Units) {
		return errors.Join(ErrInvalidConfig,
			fmt.Errorf("display.units %q is not a known unit system (want \"metric\" or \"imperial\")", c.Display.Units))
	}
	if err := c.Forecast.Validate(); err != nil {
		return errors.Join(ErrInvalidConfig, err)
	}
	if err := c.validateServices(); err != nil {
		return err
	}
	return c.validateCities()
}

// validateDefaultCity rejects an export.default_city that names no configured
// city, which would otherwise open the site on another one without a word.
func (c *Config) validateDefaultCity() error {
	if c.Export.DefaultCity == "" {
		return nil
	}
	slug := c.DefaultCitySlug()
	if slices.ContainsFunc(c.Cities, func(city CityConfig) bool { return city.Slug() == slug }) {
		return nil
	}
	return errors.Join(ErrInvalidConfig,
		fmt.Errorf("export.default_city %q is not a configured city (want a city's name or slug)", c.Export.DefaultCity))
}

// validateSiteURL holds export.site_url to an address pages can be named
// under: http(s), with a host and no query or fragment.
func (c *Config) validateSiteURL() error {
	raw := c.Export.SiteURL
	if raw == "" {
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != schemeHTTPS && u.Scheme != schemeHTTP) || u.Host == "" || u.User != nil ||
		strings.ContainsAny(raw, "?# ") {
		return errors.Join(ErrInvalidConfig,
			fmt.Errorf("export.site_url %q is not a site's address (want one like https://example.org/streets/)", raw))
	}
	return nil
}

// validateServices checks the shape of [[services]] overrides: a name, and
// non-negative finite numbers. Whether the name is a registered service is
// checked when a command loads the config (services.ValidateConfig, called
// by the factory), since internal/config does not import the registry.
func (c *Config) validateServices() error {
	seen := make(map[string]bool)
	for i, s := range c.Services {
		if strings.TrimSpace(s.Name) == "" {
			return errors.Join(ErrInvalidConfig, fmt.Errorf("services[%d].name is required", i))
		}
		if seen[s.Name] {
			return errors.Join(ErrInvalidConfig, fmt.Errorf("services[%s] is listed twice", s.Name))
		}
		seen[s.Name] = true
		if v := s.TurnoutS; v != nil && (!stats.IsFinite(*v) || *v < 0) {
			return errors.Join(ErrInvalidConfig, fmt.Errorf("%s.turnout_s %g must be a non-negative finite number", serviceOverridePath(i, s), *v))
		}
		if v := s.TravelThresholdS; v != nil && (!stats.IsFinite(*v) || *v < 0) {
			return errors.Join(ErrInvalidConfig, fmt.Errorf("%s.travel_threshold_s %g must be a non-negative finite number", serviceOverridePath(i, s), *v))
		}
	}
	return nil
}

// validateFacilities checks one city's hand-placed facilities: a service
// name and a lat/lon inside the WGS84 range. A facility outside the city is
// legal (a station just over the line still serves the edge of town).
// Whether the service is registered is checked when a command loads the
// config (services.ValidateConfig), as for [[services]] names.
func validateFacilities(i int, city CityConfig) error {
	for j, f := range city.Facilities {
		if strings.TrimSpace(f.Service) == "" {
			return errors.Join(ErrInvalidConfig, fmt.Errorf("%s.facilities[%d].service is required", CityPath(i, &city), j))
		}
		if !stats.IsFinite(f.Lat) || f.Lat < -90 || f.Lat > 90 || !stats.IsFinite(f.Lon) || f.Lon < -180 || f.Lon > 180 {
			return errors.Join(ErrInvalidConfig, fmt.Errorf("%s.facilities[%d] (%s) lat/lon %g,%g out of range", CityPath(i, &city), j, f.Service, f.Lat, f.Lon))
		}
	}
	return nil
}

// validateTags rejects blank or malformed tags on one city (see validateTag
// in tags.go for the rules). unionTags strips empties, but only for cities
// arriving through [[include]]; a directly declared city bypasses it.
func validateTags(i int, city CityConfig) error {
	for j, tag := range city.Tags {
		if err := validateTag(tag); err != nil {
			return errors.Join(ErrInvalidConfig,
				fmt.Errorf("%s.tags[%d] %w", CityPath(i, &city), j, err))
		}
	}
	return nil
}

// validateCities checks per-city shape invariants and slug uniqueness. Split
// from validate to keep each function's cognitive complexity in bounds.
func (c *Config) validateCities() error {
	seen := make(map[string]bool)
	for i, city := range c.Cities {
		if city.Name == "" {
			return errors.Join(ErrInvalidConfig, fmt.Errorf("cities[%d].name is required", i))
		}
		slug := city.Slug()
		if slug == "" {
			return errors.Join(ErrInvalidConfig,
				fmt.Errorf("cities[%d].name %q produces empty slug", i, city.Name))
		}
		if seen[slug] {
			return errors.Join(ErrInvalidConfig,
				fmt.Errorf("duplicate city name %q (slug: %s)", city.Name, slug))
		}
		if err := validateCityFields(i, city); err != nil {
			return err
		}
		seen[slug] = true
	}
	return nil
}

// validateArcGISURL requires a set arcgis_url to be an https:// URL with a
// host, so its token and responses never cross the network in the clear. A
// city with allow_private_arcgis = true may use http://, for a self-hosted
// endpoint on an internal network.
func validateArcGISURL(at string, city CityConfig) error {
	raw := strings.TrimSpace(city.ArcGISURL)
	if raw == "" {
		return nil
	}
	u, err := url.Parse(raw)
	switch {
	case err != nil || u.Host == "":
		return errors.Join(ErrInvalidConfig,
			fmt.Errorf("%s.arcgis_url %q is not a URL with a host", at, redact.URL(raw)))
	case u.Scheme == schemeHTTPS:
		return nil
	case u.Scheme == schemeHTTP && city.AllowPrivateArcGIS:
		return nil
	case u.Scheme == schemeHTTP:
		return errors.Join(ErrInvalidConfig, hint.With(
			fmt.Errorf("%s.arcgis_url %q must be an https:// URL", at, redact.URL(raw)),
			"use the layer's https:// URL, or set allow_private_arcgis = true for a self-hosted http:// endpoint"))
	}
	return errors.Join(ErrInvalidConfig,
		fmt.Errorf("%s.arcgis_url %q must be an https:// URL", at, redact.URL(raw)))
}

// validateGrid checks a [grid]'s hex_edge_m and min_hex_area, the top-level
// one (at "grid") or a city's (at its CityPath). 0 is legal for both: it
// means unset, or for a city inherit.
//
// The finite check on the edge is load-bearing, not tidiness. resolveHexEdge
// gates on `> 0`, which is false for NaN (so a NaN edge harmlessly falls back
// to the default) but TRUE for +Inf, making +Inf the only non-finite edge
// that can reach geo.HexGrid from the CLI. There it produces a single hex
// with an all-NaN polygon whose envelope overlaps nothing, so the R-tree
// search returns no candidates and the city exports with an empty hex layer
// and no error anywhere. Only a positive-but-tiny edge is rejected below the
// floor: that is the decimal-point typo that OOMs mid-compute with no
// diagnostic. A negative min_hex_area would fall through ResolvedMinHexArea's
// `> 0` guard to the inherited value, silently discarding the threshold the
// author meant to set.
func validateGrid(at string, edge, minArea float64) error {
	if !stats.IsFinite(edge) || edge < 0 {
		return errors.Join(ErrInvalidConfig,
			fmt.Errorf("%s.hex_edge_m %g must be a non-negative finite number", at, edge))
	}
	if edge > 0 && edge < MinHexEdgeM {
		return errors.Join(ErrInvalidConfig, fmt.Errorf(
			"%s.hex_edge_m %g is below the %g m floor; hex count grows as 1/edge² and a grid "+
				"this fine will exhaust memory on a city-sized bbox", at, edge, MinHexEdgeM))
	}
	if !stats.IsFinite(minArea) || minArea < 0 {
		return errors.Join(ErrInvalidConfig,
			fmt.Errorf("%s.min_hex_area %g must be a non-negative finite number", at, minArea))
	}
	return nil
}

// validateCityFields checks the per-city field-shape invariants (hex edge,
// min hex area, boundary relation, data source, tags, forecast) for one city.
// Split from validateCities, which keeps the name/slug/uniqueness loop, to hold each
// function's cognitive complexity in bounds.
func validateCityFields(i int, city CityConfig) error {
	at := CityPath(i, &city)
	if err := validateGrid(at, city.HexEdgeM, city.MinHexArea); err != nil {
		return err
	}
	if city.BoundaryRelationID < 0 {
		return errors.Join(ErrInvalidConfig,
			fmt.Errorf("%s.boundary_relation_id %d must be non-negative", at, city.BoundaryRelationID))
	}
	// A city with neither Overpass nor an ArcGIS URL has no data source.
	// ingest.AllSources includes OverpassSource only when overpass = true and
	// ArcGISSource only when arcgis_url is set, so this combination resolves to
	// zero sources: the ingest pipeline has nothing to fetch and the city
	// silently produces an empty dataset (zero roads/parking/sidewalks) that
	// renders as a blank heatmap with no error. Reject it at load time — every
	// shipped example sets overpass = true. Note overpass defaults to Go's zero
	// value false when the key is omitted; a city that wants Overpass must set
	// it explicitly. Empty/whitespace arcgis_url counts as unset.
	if !city.Overpass && strings.TrimSpace(city.ArcGISURL) == "" {
		return errors.Join(ErrInvalidConfig,
			fmt.Errorf("%s has no data source; set overpass = true or provide arcgis_url", at))
	}
	if err := validateArcGISURL(at, city); err != nil {
		return err
	}
	if err := validateTags(i, city); err != nil {
		return err
	}
	if err := validateFacilities(i, city); err != nil {
		return err
	}
	if city.Forecast != nil {
		if city.Forecast.HorizonYears != 0 {
			return errors.Join(ErrInvalidConfig, fmt.Errorf(
				"%s.forecast.horizon_years is set per config, not per city; "+
					"move it to the top-level [forecast] (every city in a config shares one horizon)",
				at))
		}
		if city.Forecast.ExcessInflation != nil {
			return errors.Join(ErrInvalidConfig, fmt.Errorf(
				"%s.forecast.excess_inflation is set per config, not per city; "+
					"move it to the top-level [forecast] (every city in a config shares one)",
				at))
		}
		if err := city.Forecast.Validate(); err != nil {
			return errors.Join(ErrInvalidConfig,
				fmt.Errorf("%s.%w", at, err))
		}
	}
	return nil
}

// PavementSources names the sources the city's pavement resources come from:
// resource.SourceOverpass when overpass is on, then resource.SourceArcGIS when
// arcgis_url is set. Own-sourced resources (resource.OwnSourced) ignore it.
func (c *CityConfig) PavementSources() []string {
	var sources []string
	if c.Overpass {
		sources = append(sources, resource.SourceOverpass)
	}
	if c.ArcGISURL != "" {
		sources = append(sources, resource.SourceArcGIS)
	}
	return sources
}

// CensusEnabled reports whether the city takes part in the Census
// population steps of `pvmt all` (CityConfig.Census unset or true).
func (c *CityConfig) CensusEnabled() bool {
	return c.Census == nil || *c.Census
}
