package export

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"html/template"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jcrussell/solvent-streets/internal/config"
	"github.com/jcrussell/solvent-streets/internal/db"
	"github.com/jcrussell/solvent-streets/internal/forecast"
	"github.com/jcrussell/solvent-streets/internal/game"
	"github.com/jcrussell/solvent-streets/internal/geo"
	"github.com/jcrussell/solvent-streets/internal/hexmetric"
	"github.com/jcrussell/solvent-streets/internal/logs"
	"github.com/jcrussell/solvent-streets/internal/resource"
	"github.com/jcrussell/solvent-streets/internal/results"
)

// CityInfo holds city metadata for the frontend city switcher.
type CityInfo struct {
	Slug string `json:"slug"`
	Name string `json:"name"`
	// BBox is [west, south, east, north] (GeoJSON order; see geoJSONBBox).
	BBox [4]float64 `json:"bbox"`
	// Center is the map's initial view, [lon, lat].
	Center [2]float64 `json:"center"`
	// Tags are optional grouping labels (e.g. "Bay Area", "Top 50"). Omitted
	// from JSON when empty. Used by the template to build city-selector
	// optgroups (a city appears under each of its tags) and by app.js to scope
	// compare/aggregate to a tagged subset.
	Tags []string `json:"tags,omitempty"`
	// Population is the city's census residents, omitted when none is stored.
	Population float64 `json:"population,omitempty"`
}

// CityGroup is one tag value with the cities that carry it. Tag is the full
// tag string as it appears in config ("Bay Area", "state:CA") and is what the
// client filters on; Label is its display form without the dimension prefix
// ("Bay Area", "CA"). Used by the template to render the city selector as
// <optgroup>s and each dimension's filter as <option>s. A group with an empty
// Tag holds the untagged ("Other") cities and is rendered as bare options; it
// only ever appears in the default dimension. A city with multiple tags in one
// dimension appears in multiple groups.
type CityGroup struct {
	Tag    string
	Label  string
	Cities []CityInfo
}

// TagDimension is one axis of tags ("group", "state", "metro") with its
// cities grouped by value. Name is the config.ParseTag dimension; Label is the
// selector heading ("Group", "State"). Groups are ordered non-empty tags first,
// ascending by label, with cities ascending by name within each group.
type TagDimension struct {
	Name   string
	Label  string
	Groups []CityGroup
}

// Values returns the dimension's groups minus the untagged bucket: the
// options a filter for this dimension offers.
func (d TagDimension) Values() []CityGroup {
	out := make([]CityGroup, 0, len(d.Groups))
	for _, g := range d.Groups {
		if g.Tag != "" {
			out = append(out, g)
		}
	}
	return out
}

// TemplateData wraps MetaJSON with the forecast seed for the interactive controls.
type TemplateData struct {
	MetaJSON
	ForecastSeed template.JS
	LayerColors  template.JS // JSON map of resource type → color
	RawTOML      string      // original pvmt.toml contents
	ResolvedTOML string      // config with all defaults filled in
	UnitSystem   string      // "metric" or "imperial"
	Cities       []CityInfo
	// TagDimensions is the same cities as Cities, grouped per tag dimension
	// (see GroupCitiesByDimension): the default "group" dimension first, whose
	// groups drive the city selector's <optgroup>s via CityGroups, then the
	// other dimensions in name order; every dimension renders as one filter.
	// Built alongside Cities; the flat Cities slice is kept for the CITIES JS
	// array and cities.json.
	TagDimensions []TagDimension
	// ActiveSlug is the slug of the city this page was rendered against, set
	// only in multi-city mode (empty single-city). The game page (/play) renders
	// per-city and uses it to emit DATA_PREFIX ('cities/<slug>/') and pre-select
	// the city dropdown; the index ignores it (it switches cities client-side).
	ActiveSlug string
	// DefaultSlug is the city the selector opens on when ActiveSlug names
	// none: the config's export.default_city, or "" for the first option.
	// Unlike ActiveSlug it says nothing about which city's data the page was
	// rendered with.
	DefaultSlug string
	AboutHTML   template.HTML
	// IsLiveServer is true when rendered by pvmt serve; false for static
	// export. Gates server-only UI (e.g. the snapshot picker) that depends
	// on live /api endpoints absent from the static output.
	IsLiveServer bool
	// BuildVersion is the pvmt version that rendered the page, shown in the
	// footer. A release names its tag, and a development build's version
	// already carries its commit (v0.4.1-532-gb5bbc142).
	BuildVersion string
	// Assets are the site-root browser files the pages load: by their
	// content-hashed URLs (Assets.URL), and the third-party libraries from
	// the site root when the site carries them (Assets.Vendored), else from
	// their CDN. Nil renders bare names and the CDN libraries.
	Assets *Assets
}

// IndexLibs is the third-party library tags the index page renders.
func (d TemplateData) IndexLibs() []LibTag { return pageLibs(false, d.Assets) }

// GameLibs is the third-party library tags the play page renders.
func (d TemplateData) GameLibs() []LibTag { return pageLibs(true, d.Assets) }

// AssetURL is the URL the pages load the site-root asset name by
// (Assets.URL).
func (d TemplateData) AssetURL(name string) string {
	if d.Assets == nil {
		return name
	}
	return d.Assets.URL(name)
}

// scriptAssets are the assets common.js loads itself rather than through a
// tag: PVMT_CONFIG.assets carries their URLs.
var scriptAssets = []string{"pvmt.wasm", "wasm_exec.js"}

// scriptAssetURLs is PVMT_CONFIG.assets: each of scriptAssets's URL.
func (d TemplateData) scriptAssetURLs() map[string]string {
	out := make(map[string]string, len(scriptAssets))
	for _, name := range scriptAssets {
		out[name] = d.AssetURL(name)
	}
	return out
}

// CityGroups returns the default-dimension groups the city selector renders
// as <optgroup>s (non-empty tags first, untagged "Other" last), or nil when
// there are no dimensions. A method rather than an `index` in the template so
// a single-city page with a nil TagDimensions cannot panic the render.
func (d TemplateData) CityGroups() []CityGroup {
	if len(d.TagDimensions) == 0 {
		return nil
	}
	return d.TagDimensions[0].Groups
}

// CityOption is one <option> of the city selector: the city's slug as the
// value, its name as the label, and its bbox ("west,south,east,north", which
// the index page reads to fit the map) as data-bbox. Selected marks the one
// option the selector opens on.
type CityOption struct {
	Slug     string
	Name     string
	BBox     string
	Selected bool
}

// CityOptionGroup is a run of city options: one <optgroup> labeled Label
// when Grouped, bare options otherwise (the untagged cities).
type CityOptionGroup struct {
	Grouped bool
	Label   string
	Options []CityOption
}

// CitySelect is the city selector as the city_select partial renders it and
// as selectors.js rebuildCitySelect rebuilds it: CityGroups' layout, one
// option shape, and exactly one option selected. That is ActiveSlug's first
// occurrence (a multi-tag city is listed under each of its groups), else
// DefaultSlug's, or the first option when neither names a listed city.
func (d TemplateData) CitySelect() []CityOptionGroup {
	groups := d.CityGroups()
	out := make([]CityOptionGroup, 0, len(groups))
	var first, active, fallback *CityOption
	for _, g := range groups {
		og := CityOptionGroup{Grouped: g.Tag != "", Label: g.Label, Options: make([]CityOption, len(g.Cities))}
		for i, c := range g.Cities {
			og.Options[i] = CityOption{Slug: c.Slug, Name: c.Name, BBox: bboxAttr(c.BBox)}
			opt := &og.Options[i]
			if first == nil {
				first = opt
			}
			if active == nil && d.ActiveSlug != "" && c.Slug == d.ActiveSlug {
				active = opt
			}
			if fallback == nil && d.DefaultSlug != "" && c.Slug == d.DefaultSlug {
				fallback = opt
			}
		}
		out = append(out, og)
	}
	if selected := cmp.Or(active, fallback, first); selected != nil {
		selected.Selected = true
	}
	return out
}

// bboxAttr joins a bbox as the comma-separated decimals JavaScript's
// Array.join gives the same numbers, so the server-rendered data-bbox and the
// one rebuildCitySelect writes are the same string.
func bboxAttr(b [4]float64) string {
	parts := make([]string, len(b))
	for i, v := range b {
		parts[i] = strconv.FormatFloat(v, 'f', -1, 64)
	}
	return strings.Join(parts, ",")
}

// HeadingName is the name the page title and panel heading show before any
// script runs: in multi-city mode the city the selector opens on (CitySelect's
// selected option), else Name. The pages then keep it in step with the
// selected city.
func (d TemplateData) HeadingName() string {
	if opt, ok := d.selectedCity(); ok {
		return opt.Name
	}
	if len(d.Cities) > 0 {
		return d.Cities[0].Name
	}
	return d.Name
}

// selectedCity is the option CitySelect marks selected.
func (d TemplateData) selectedCity() (CityOption, bool) {
	for _, g := range d.CitySelect() {
		for _, opt := range g.Options {
			if opt.Selected {
				return opt, true
			}
		}
	}
	return CityOption{}, false
}

// DefaultCitySlug is the city a multi-city page opens on when none is asked
// for: the config's export.default_city when it is listed, else the selector's
// first option, which follows the tag groups rather than the config order.
// Empty when no city is listed.
func DefaultCitySlug(cfg *config.Config, cities []CityInfo) string {
	opt, _ := TemplateData{
		Cities:        cities,
		TagDimensions: GroupCitiesByDimension(cities),
		DefaultSlug:   cfg.DefaultCitySlug(),
	}.selectedCity()
	return opt.Slug
}

// HasTagFilters reports whether any dimension offers a real choice (two or
// more values). The templates omit the filter row entirely when it is false —
// a single-value dimension cannot narrow anything.
func (d TemplateData) HasTagFilters() bool {
	for _, dim := range d.TagDimensions {
		if len(dim.Values()) >= 2 {
			return true
		}
	}
	return false
}

// ForecastDefaults are the forecast settings a page shows in its static markup
// and falls back on in script wherever a city's own forecast_seed.json has not
// loaded or omits a value. The browser reads them as
// PVMT_CONFIG.forecast_defaults, so it carries no copy of these numbers.
type ForecastDefaults struct {
	InitialPCI          float64 `json:"initial_pci"`
	HorizonYears        int     `json:"horizon_years"`
	TreatmentCycleYears float64 `json:"treatment_cycle_years"`
	BarrelsPerTonBinder float64 `json:"barrels_per_ton_binder"`
	// PCIDecimals is the precision the export writes PCI at
	// (forecast.EmitPCIDecimals), so the page rounds a live PCI the same way
	// before it shows the whole number (forecast.ShownPCI).
	PCIDecimals int `json:"pci_decimals"`
}

// PCISlider is InitialPCI on the Initial PCI slider's whole-number track,
// rounded half up, for the markup shown before the script runs. The script
// then seeds the slider at the exact InitialPCI.
func (f ForecastDefaults) PCISlider() int { return int(math.Floor(f.InitialPCI + 0.5)) }

// ForecastDefaults returns the page's forecast settings: those of the seed it
// was rendered with (resolved from the config), and the Go defaults for a
// page with no seed or a value the seed leaves unset.
func (d TemplateData) ForecastDefaults() ForecastDefaults {
	out := ForecastDefaults{
		InitialPCI:          config.DefaultInitialPCI,
		HorizonYears:        config.DefaultHorizonYears,
		TreatmentCycleYears: forecast.DefaultTreatmentCycleYears,
		BarrelsPerTonBinder: forecast.BarrelsPerTonBinder,
		PCIDecimals:         forecast.EmitPCIDecimals,
	}
	var seed ForecastSeedJSON
	if d.ForecastSeed == "" || json.Unmarshal([]byte(d.ForecastSeed), &seed) != nil {
		return out
	}
	if seed.InitialPCI > 0 {
		out.InitialPCI = seed.InitialPCI
	}
	if seed.HorizonYears > 0 {
		out.HorizonYears = seed.HorizonYears
	}
	if seed.TreatmentCycleYears > 0 {
		out.TreatmentCycleYears = seed.TreatmentCycleYears
	}
	if seed.BarrelsPerTonBinder > 0 {
		out.BarrelsPerTonBinder = seed.BarrelsPerTonBinder
	}
	return out
}

// BandCount exposes game.BandCount to the game template, which checks its
// BAND_COLORS palette against it at boot. A method (not a field) so every
// TemplateData construction site — static export and live server — gets it
// without remembering to set it.
func (TemplateData) BandCount() int { return game.BandCount }

// resourceColorsJSOnce lazily marshals ResourceColors. Lazy so a binary
// like `pvmt --version` that never touches the exporter doesn't pay
// the marshal cost at import time. ResourceColors is a constant
// map[string]string so the marshal cannot realistically fail; the
// closure swallows the error for the same reason fmt.Sprintf does not
// — the inputs are statically known.
var resourceColorsJSOnce = sync.OnceValue(func() template.JS {
	data, _ := json.Marshal(ResourceColors)
	return template.JS(data)
})

// ResourceColorsJS returns ResourceColors as a template.JS JSON object.
func ResourceColorsJS() template.JS { return resourceColorsJSOnce() }

// parkingConfig is PVMT_CONFIG.parking: what the Data tab's parking view
// needs from compute, so the page holds no copy of it. SpaceM2 is the ground
// one parked car takes, aisles included (resource.ParkingSpaceAreaM2), and
// Kinds groups meta.json's kinds of parking for a reader, in the order shown.
type parkingConfig struct {
	SpaceM2 float64            `json:"space_area"`
	Kinds   []parkingKindGroup `json:"kinds"`
}

type parkingKindGroup struct {
	Label string   `json:"label"`
	Kinds []string `json:"kinds"`
}

// parkingPageConfig is the one parkingConfig. A feature with no parking
// value is nearly always a surface lot a mapper did not label, so it is
// shown as one.
var parkingPageConfig = parkingConfig{
	SpaceM2: resource.ParkingSpaceAreaM2,
	Kinds: []parkingKindGroup{
		{Label: "Surface lots", Kinds: []string{resource.ParkingSurface, resource.ParkingUnspecified}},
		{Label: "Multi-story garages", Kinds: []string{resource.ParkingMultiStory}},
		{Label: "Underground garages", Kinds: []string{resource.ParkingUnderground}},
		{Label: "Rooftop decks", Kinds: []string{resource.ParkingRooftop}},
		{Label: "Street-side bays", Kinds: []string{resource.ParkingStreetSide}},
		{Label: "Other", Kinds: []string{resource.ParkingOther}},
	},
}

// jsTagDimension / jsTagValue are the PVMT_CONFIG.tag_dimensions payload both
// pages read to drive their tag filters and to rebuild the city selector
// client-side: one entry per dimension, values in selector order, each value
// carrying the full tag string (what a city's tags contain) and its label.
type jsTagDimension struct {
	Name   string       `json:"name"`
	Label  string       `json:"label"`
	Values []jsTagValue `json:"values"`
}

type jsTagValue struct {
	Tag   string `json:"tag"`
	Label string `json:"label"`
}

// jsTagDimensions flattens TagDimensions for the config payload, dropping the
// untagged group (it is not a filter value). Never nil, so the client can read
// `.tag_dimensions.length` without a guard.
func jsTagDimensions(dims []TagDimension) []jsTagDimension {
	out := make([]jsTagDimension, 0, len(dims))
	for _, d := range dims {
		vals := make([]jsTagValue, 0, len(d.Groups))
		for _, g := range d.Groups {
			if g.Tag == "" {
				continue
			}
			vals = append(vals, jsTagValue{Tag: g.Tag, Label: g.Label})
		}
		out = append(out, jsTagDimension{Name: d.Name, Label: d.Label, Values: vals})
	}
	return out
}

// geoJSONBBox reorders an internal [south, west, north, east] bbox (the
// Overpass order geo and the config use) into the [west, south, east, north]
// order every emitted bbox uses, matching GeoJSON and the [lon, lat] centers.
func geoJSONBBox(b [4]float64) [4]float64 {
	return [4]float64{b[1], b[0], b[3], b[2]}
}

// citiesOrEmpty returns cities, or an empty slice so the payload carries []
// rather than null.
func citiesOrEmpty(cities []CityInfo) []CityInfo {
	if cities == nil {
		return []CityInfo{}
	}
	return cities
}

// rawOrNull adapts a template.JS holding a pre-marshaled JSON fragment (e.g.
// LayerColors, ForecastSeed) into a json.RawMessage for nesting inside the
// PVMT_CONFIG object. An empty fragment becomes `null` so the enclosing
// json.Marshal cannot fail on invalid JSON — a zero TemplateData (rendered by
// the a11y tests) leaves these fields empty.
func rawOrNull(js template.JS) json.RawMessage {
	if js == "" {
		return json.RawMessage("null")
	}
	return json.RawMessage(js)
}

// IndexConfigJSON is the window.PVMT_CONFIG payload for index.html, consumed by
// templates/app.js. It is a method (like BandCount) so both the static exporter
// and the live server emit it without any change to how they build TemplateData.
// json.Marshal's default HTML escaping renders a city name containing
// "</script>" as an escaped fragment, so the template.JS blob is safe inside an
// inline <script> — the same guarantee LayerColors/ForecastSeed already rely on.
func (d TemplateData) IndexConfigJSON() template.JS {
	cfg := struct {
		Cities        []CityInfo        `json:"cities"`
		TagDimensions []jsTagDimension  `json:"tag_dimensions"`
		Center        [2]float64        `json:"center"`
		LayerColors   json.RawMessage   `json:"layer_colors"`
		UnitSystem    string            `json:"unit_system"`
		ForecastSeed  json.RawMessage   `json:"forecast_seed"`
		Defaults      ForecastDefaults  `json:"forecast_defaults"`
		HexMetrics    []hexmetric.Spec  `json:"hex_metrics"`
		HexGridV      int               `json:"hexgrid_version"`
		HexMetricsV   int               `json:"hex_metrics_version"`
		CompareV      int               `json:"compare_version"`
		Parking       parkingConfig     `json:"parking"`
		Assets        map[string]string `json:"assets"`
	}{
		Cities:        citiesOrEmpty(d.Cities),
		TagDimensions: jsTagDimensions(d.TagDimensions),
		Center:        d.Center,
		LayerColors:   rawOrNull(d.LayerColors),
		UnitSystem:    d.UnitSystem,
		ForecastSeed:  rawOrNull(d.ForecastSeed),
		Defaults:      d.ForecastDefaults(),
		// The derived "Color by" metrics (coverage, area, spaces, est. cost):
		// static registry data, so every city offers them with or without
		// a hex-metrics.json.
		HexMetrics:  hexmetric.DerivedSpecs(),
		HexGridV:    HexGridFileVersion,
		HexMetricsV: HexMetricsFileVersion,
		CompareV:    CompareFileVersion,
		Parking:     parkingPageConfig,
		Assets:      d.scriptAssetURLs(),
	}
	data, _ := json.Marshal(cfg)
	return template.JS(data)
}

// GameConfigJSON is the window.PVMT_CONFIG payload for play.html, consumed by
// templates/game.js. data_prefix is empty when there is no ActiveSlug (the
// client resolves the city itself); map_href is the back-to-map link, relative
// on a static host. It carries no forecast seed: the board fetches the active
// city's forecast_seed.json, and the only seed a multi-city page could embed
// is the region's. For the same reason its forecast_defaults are the package
// defaults alone, the fallback for a value the city's seed omits, never the
// page seed's. cities/tag_dimensions carry the same payload the index page
// gets so the play page's tag filters can rebuild its city selector
// client-side from the same data. hexgrid_version is the hexgrid.geojson
// "v" the board reads (HexGridFileVersion), as on the index page.
func (d TemplateData) GameConfigJSON() template.JS {
	dataPrefix := ""
	if d.ActiveSlug != "" {
		dataPrefix = CityDataPrefix(d.ActiveSlug)
	}
	mapHref := IndexFileName
	if d.IsLiveServer {
		mapHref = "/"
	}
	cfg := struct {
		Cities        []CityInfo        `json:"cities"`
		TagDimensions []jsTagDimension  `json:"tag_dimensions"`
		Center        [2]float64        `json:"center"`
		Defaults      ForecastDefaults  `json:"forecast_defaults"`
		DataPrefix    string            `json:"data_prefix"`
		MapHref       string            `json:"map_href"`
		BandCount     int               `json:"band_count"`
		HexGridV      int               `json:"hexgrid_version"`
		Assets        map[string]string `json:"assets"`
	}{
		Assets:        d.scriptAssetURLs(),
		Cities:        citiesOrEmpty(d.Cities),
		TagDimensions: jsTagDimensions(d.TagDimensions),
		Center:        d.Center,
		Defaults:      TemplateData{}.ForecastDefaults(),
		DataPrefix:    dataPrefix,
		MapHref:       mapHref,
		BandCount:     d.BandCount(),
		HexGridV:      HexGridFileVersion,
	}
	data, _ := json.Marshal(cfg)
	return template.JS(data)
}

type MetaJSON struct {
	// Name is the display name: the city's, or the multi-city
	// page's title.
	Name string `json:"name"`
	// City is the city's slug; omitted on a multi-city page's own meta.
	City         string     `json:"city,omitempty"`
	BBox         [4]float64 `json:"bbox"`   // [west, south, east, north]
	Center       [2]float64 `json:"center"` // [lon, lat]
	SnapshotDate string     `json:"snapshot_date"`
	// Snapshot names the snapshot the city's data comes from; omitted for a
	// latest compute, which LatestCompute marks instead (pvmt serve shows it
	// for a city with no snapshot, and for ?snapshot=latest).
	Snapshot      string     `json:"snapshot,omitempty"`
	LatestCompute bool       `json:"latest_compute,omitempty"`
	Stats         []StatJSON `json:"stats"`
	CityArea      float64    `json:"city_area,omitempty"`
	TotalPaved    float64    `json:"total_paved,omitempty"`
	PavedShare    float64    `json:"paved_share,omitempty"` // total_paved / city_area, 0..1
	// CityStats, CityTotalPaved and CityPavedShare are Stats, TotalPaved and
	// PavedShare over the pavement the city maintains. Omitted for a city
	// with no city-maintained view, and on a multi-city page's own meta.
	CityStats      []StatJSON `json:"city_stats,omitempty"`
	CityTotalPaved float64    `json:"city_total_paved,omitempty"`
	CityPavedShare float64    `json:"city_paved_share,omitempty"`
	// Metrics summarizes each per-hex metric (hex-metrics.json) over the
	// painted hexes, for the Map stats card. Omitted when none has rows.
	Metrics map[string]MetricSummaryJSON `json:"metrics,omitempty"`
	// MissingResources names, in resource.All order, each resource the
	// city's compute had no features for (or never computed): a layer whose
	// ingest failed or never ran, not a real zero. The dashboard says the
	// data is unavailable and keeps the city out of rankings that need the
	// layer; check-site lists such cities. Omitted when
	// every resource has data, and on a multi-city page's own meta.
	MissingResources []string `json:"missing_resources,omitempty"`
	// FailingSources maps a resource to the configured sources whose newest
	// ingest attempt failed and that hold none of its rows (no earlier
	// fetch of theirs left any): resource -> sources, in source order. A
	// resource also in MissingResources failed outright; one with data is
	// partial (Albany: OpenStreetMap roads failed, ArcGIS answered). The
	// dashboard marks a partial layer and ranks the city like one missing
	// it; check-site warns. Read from the city's
	// ingest history at export time. Omitted when no source is failing.
	FailingSources map[string][]string `json:"failing_sources,omitempty"`
	// EmptySources maps each resource in MissingResources that every
	// configured source last answered with no rows to those sources: upstream
	// maps none there (a small town with no sidewalks in OpenStreetMap), so a
	// re-ingest cannot fill it. The dashboard says none is mapped and
	// check-site does not ask for a re-ingest; the layer stays missing, out
	// of rankings, since no data is not a measured zero.
	// Read from the city's ingest history at export time. Omitted when none.
	EmptySources map[string][]string `json:"empty_sources,omitempty"`
	// SettingsTOML is the settings the city's figures are computed under
	// (CityResolvedTOML), which a multi-city page's Settings tab shows for
	// the city in view. Omitted when the entry carries no config.
	SettingsTOML string `json:"settings_toml,omitempty"`
	// Widths says where the city's road widths come from (WidthsJSON).
	// Omitted when the roads compute stored no width summary.
	Widths *WidthsJSON `json:"widths,omitempty"`
	// Sources says when the city's results were computed and where the
	// layers behind them were fetched from (SourcesJSON). Omitted for a city
	// with no results, and on a multi-city page's own meta.
	Sources *SourcesJSON `json:"sources,omitempty"`
}

type StatJSON struct {
	ResourceType string  `json:"resource_type"`
	Color        string  `json:"color"`
	Area         float64 `json:"area"`
	// ParkingSpaces is the parking resource's estimated vehicle capacity
	// (OSM capacity tags, else footprint area over a per-space constant; see
	// resource.EstimateParkingSpaces). Omitted for other resources.
	ParkingSpaces int `json:"parking_spaces,omitempty"`
	// LengthM is the centerline length inside the boundary of the roads'
	// carriageways or of the sidewalks. Omitted for parking, and for a city
	// whose compute did not store it.
	LengthM float64 `json:"length_m,omitempty"`
	// Classes is the roads split by highway class. Omitted for the other
	// resources.
	Classes []StatClassJSON `json:"classes,omitempty"`
	// Parking is what the parking is made of. Omitted for the other
	// resources, and for a city whose parking compute did not store it.
	Parking *ParkingJSON `json:"parking,omitempty"`
}

// ResourceColors maps resource type names to their display colors.
var ResourceColors = map[string]string{
	string(resource.TypeRoads):     "#6b7280",
	string(resource.TypeParking):   "#3b82f6",
	string(resource.TypeSidewalks): "#f59e0b",
}

// GroupCitiesByDimension groups cities per tag dimension for the selectors.
// The default dimension (config.DefaultTagDimension) always comes first — even
// when no city carries a plain tag, so the city selector's <optgroup> source is
// always index 0 and untagged cities still render as bare options — followed by
// the other dimensions (config.CompareTagDimensions). Within a dimension, groups are ordered
// non-empty tags first, ascending by label, with cities ascending by name. The untagged ("Other") group appears only in the
// default dimension: a city lacking a tag in some other dimension is simply not
// a member of that dimension. The input slice is not mutated. Returns nil when
// cities is empty.
func GroupCitiesByDimension(cities []CityInfo) []TagDimension {
	if len(cities) == 0 {
		return nil
	}
	seen := map[string]bool{config.DefaultTagDimension: true}
	for _, c := range cities {
		for _, t := range c.Tags {
			dim, _ := config.ParseTag(t)
			seen[dim] = true
		}
	}
	names := make([]string, 0, len(seen))
	for d := range seen {
		if d != config.DefaultTagDimension {
			names = append(names, d)
		}
	}
	names = append(names, config.DefaultTagDimension)
	slices.SortFunc(names, config.CompareTagDimensions)

	dims := make([]TagDimension, 0, len(names))
	for _, name := range names {
		dims = append(dims, TagDimension{
			Name:   name,
			Label:  dimensionLabel(name),
			Groups: groupCitiesInDimension(cities, name),
		})
	}
	return dims
}

// dimensionLabel is the selector heading for a dimension name: the name with
// its first letter upper-cased ("group" → "Group", "state" → "State").
func dimensionLabel(name string) string {
	if name == "" {
		return ""
	}
	return strings.ToUpper(name[:1]) + name[1:]
}

// groupCitiesInDimension groups cities by their tags in one dimension. Only
// the default dimension collects an untagged group (last); for any other
// dimension a city with no tag there is omitted.
func groupCitiesInDimension(cities []CityInfo, dim string) []CityGroup {
	byTag := make(map[string][]CityInfo)
	for _, c := range cities {
		matched := false
		for _, t := range c.Tags {
			if d, _ := config.ParseTag(t); d != dim {
				continue
			}
			if t == "" {
				// An explicit empty tag parses into the default dimension; keep
				// it in the untagged bucket rather than a group labeled "".
				continue
			}
			matched = true
			byTag[t] = append(byTag[t], c)
		}
		if !matched && dim == config.DefaultTagDimension {
			byTag[""] = append(byTag[""], c)
		}
	}

	tags := make([]string, 0, len(byTag))
	for t := range byTag {
		if t != "" {
			tags = append(tags, t)
		}
	}
	// Tiebreak on the raw tag. tags is filled by ranging byTag (randomized
	// order), and a case-only comparator makes "Bay Area" and "bay area" compare
	// equal — the sort is not stable, so the pair kept whatever order the map
	// handed out and index.html differed byte-for-byte across regens of
	// unchanged data. Case-differing tags do coexist: unionTags dedupes on exact
	// equality and validateTags only rejects blanks and malformed prefixes. A
	// stable sort alone would not fix this; the comparator itself has to be
	// total. Compare on the label (the value) so "state:CA" sorts by "CA".
	slices.SortFunc(tags, func(a, b string) int { return tagCompare(dim, a, b) })

	groups := make([]CityGroup, 0, len(byTag))
	appendSortedGroup := func(tag string) {
		group := byTag[tag]
		sortCitiesByName(group)
		groups = append(groups, CityGroup{Tag: tag, Label: config.TagLabel(tag), Cities: group})
	}
	for _, t := range tags {
		appendSortedGroup(t)
	}
	// Untagged cities last, only if any exist. Keyed off the map rather than a
	// flag so a city carrying an explicit empty tag string (rejected by config,
	// but possible for a CityInfo built outside that path) still renders.
	if _, ok := byTag[""]; ok {
		appendSortedGroup("")
	}
	return groups
}

// tagCompare orders two tags of dimension dim for the selectors: a derived
// dimension's values in their own order (config.TagValueRank), then every tag
// by its label, case-insensitively, then by the raw tag, so the order is
// total.
func tagCompare(dim, x, y string) int {
	return cmp.Or(
		cmp.Compare(config.TagValueRank(dim, config.TagLabel(x)), config.TagValueRank(dim, config.TagLabel(y))),
		strings.Compare(strings.ToLower(config.TagLabel(x)), strings.ToLower(config.TagLabel(y))),
		strings.Compare(x, y))
}

// BuildMetaOn builds metadata JSON for a city entry over grid, the city's
// DrawnGrid, which an export and the live server share with hexgrid.geojson
// and hex-metrics.json. snapshotID is the pinned
// snapshot the entry's Store was scoped to (<= 0: whatever the Store reads).
// SnapshotDate is the date of the data, not today: the snapshot's created_at,
// or for a latest compute its newest run's computed_at — a time-travel view of
// a months-old snapshot must show when it was computed, not the render date
// (which would freeze at first-request date in the lifetime cache).
func BuildMetaOn(ctx context.Context, entry CityEntry, snapshotID int64, grid *DrawnGrid) (MetaJSON, error) {
	bbox, lon, lat, err := entry.BBoxAndCenter(ctx)
	if err != nil {
		return MetaJSON{}, fmt.Errorf("city %s: %w", entry.City.Name, err)
	}
	stamp, err := dataStamp(ctx, entry, snapshotID)
	if err != nil {
		return MetaJSON{}, fmt.Errorf("city %s snapshot date: %w", entry.City.Name, err)
	}
	meta := MetaJSON{
		Name:          entry.City.Name,
		City:          entry.Slug,
		BBox:          geoJSONBBox(bbox),
		Center:        [2]float64{lon, lat},
		SnapshotDate:  stamp.date,
		Snapshot:      stamp.snapshot,
		LatestCompute: stamp.latest,
		Stats:         []StatJSON{},
	}
	if err := addPavementStats(ctx, entry, &meta); err != nil {
		return MetaJSON{}, err
	}

	if meta.FailingSources, meta.EmptySources, err = ingestGaps(ctx, entry, meta.MissingResources); err != nil {
		return MetaJSON{}, fmt.Errorf("city %s ingest history: %w", entry.City.Name, err)
	}

	metrics, err := buildMetricSummaries(ctx, entry, grid)
	if err != nil {
		return MetaJSON{}, err
	}
	meta.Metrics = metrics

	if err := addWidths(ctx, entry, stamp.latest, &meta); err != nil {
		return MetaJSON{}, fmt.Errorf("city %s: %w", entry.City.Name, err)
	}
	if err := addSources(ctx, entry, &meta); err != nil {
		return MetaJSON{}, fmt.Errorf("city %s sources: %w", entry.City.Name, err)
	}

	if entry.Config != nil {
		edge, err := entry.HexEdge(ctx)
		if err != nil {
			return MetaJSON{}, fmt.Errorf("hex edge for %s: %w", entry.City.Name, err)
		}
		meta.SettingsTOML = CityResolvedTOML(entry.Config, entry.City, edge)
	}

	if err := addPavedTotals(ctx, entry, &meta); err != nil {
		return MetaJSON{}, err
	}

	return meta, nil
}

// addPavedTotals fills meta's paved totals, city area and paved shares, for
// every owner's pavement and for the city's own.
func addPavedTotals(ctx context.Context, entry CityEntry, meta *MetaJSON) error {
	// Total paved area across all resource types: prefer the cross-resource
	// union row written by `pvmt all compute` (RunCombined). Fall back to
	// summing per-resource rows when the combined row is missing — the sum
	// inflates paved_share by the road/sidewalk/parking buffer overlap, but
	// keeps single-resource workflows usable until `all compute` runs.
	var err error
	meta.TotalPaved, _, err = results.PavedArea(ctx, entry.Store, resource.ScopeAll)
	if err != nil {
		return fmt.Errorf("paved area for %s: %w", entry.City.Name, err)
	}

	if len(meta.CityStats) > 0 {
		meta.CityTotalPaved, _, err = results.PavedArea(ctx, entry.Store, resource.ScopeCity)
		if err != nil {
			return fmt.Errorf("city paved area for %s: %w", entry.City.Name, err)
		}
	}

	// Compute city boundary area and the paved share of it. A read failure
	// (a pinned snapshot gone above all) fails the build; an unparsable
	// boundary only leaves the area out.
	boundaryGJSON, err := entry.Store.GetBoundary(ctx)
	if err != nil {
		return fmt.Errorf("boundary for %s: %w", entry.City.Name, err)
	}
	if boundaryGJSON != "" {
		if cityArea, err := geo.BoundaryArea(cityLogCtx(ctx, entry), boundaryGJSON); err == nil && cityArea > 0 {
			meta.CityArea = cityArea
			if meta.TotalPaved > 0 {
				meta.PavedShare = meta.TotalPaved / cityArea
			}
			if meta.CityTotalPaved > 0 {
				meta.CityPavedShare = meta.CityTotalPaved / cityArea
			}
		}
	}
	return nil
}

// cityLogCtx attaches the entry's city to ctx's logger, so a warning a geo
// helper emits from deep inside an export run (BoundaryArea's dropped
// sub-polygons) says which of many cities it is about.
func cityLogCtx(ctx context.Context, entry CityEntry) context.Context {
	return logs.WithLogger(ctx, logs.From(ctx).With("city", entry.City.Name))
}

// stamp is where a city's meta.json says its data comes from.
type stamp struct {
	date     string // YYYY-MM-DD
	snapshot string // the snapshot's name; "" for a latest compute, or none
	latest   bool   // a latest compute (CityEntry.ReadsLatest)
}

// dataStamp dates the data entry reads. A pinned snapshotID (> 0) is looked
// up in ListSnapshots (the snapshot-unaware list, which a WithSnapshot-scoped
// store still exposes); an id that resolved elsewhere but is absent from the
// list is a transient inconsistency (error) rather than a silent fallback to
// today, so the server's cache evicts and retries. Otherwise the snapshot
// the store reads (ViewSnapshot) gives its created_at, and a latest compute
// its newest run's computed_at. Only a store that reads neither (an
// uncomputed city) reports today.
func dataStamp(ctx context.Context, entry CityEntry, snapshotID int64) (stamp, error) {
	if snapshotID > 0 {
		snaps, err := entry.Store.ListSnapshots(ctx)
		if err != nil {
			return stamp{}, fmt.Errorf("list snapshots: %w", err)
		}
		for _, snap := range snaps {
			if snap.ID == snapshotID {
				return stamp{date: snap.CreatedAt.Format(time.DateOnly), snapshot: snap.Name}, nil
			}
		}
		return stamp{}, fmt.Errorf("%s: the snapshot it is pinned to is not listed", entry.City.Name)
	}
	if entry.ReadsLatest() {
		var newest time.Time
		for _, p := range entry.Latest {
			if p.ComputedAt.After(newest) {
				newest = p.ComputedAt
			}
		}
		// An empty latest compute has no date: it was never computed, and
		// today's date would claim it was.
		st := stamp{latest: true}
		if !newest.IsZero() {
			st.date = newest.Format(time.DateOnly)
		}
		return st, nil
	}
	snap, err := entry.Store.ViewSnapshot(ctx)
	if err != nil {
		return stamp{}, err
	}
	if snap != nil {
		return stamp{date: snap.CreatedAt.Format(time.DateOnly), snapshot: snap.Name}, nil
	}
	return stamp{date: time.Now().Format(time.DateOnly)}, nil
}

// ingestGaps reads entry's ingest history for MetaJSON's FailingSources and
// EmptySources. failures: per pavement resource, the city's configured
// sources whose newest attempt failed and whose last answer, if any, left no
// rows. A failed source keeps the rows an earlier fetch stored (the save
// replaces only the sources that answered), so a source with a successful
// past is stale at worst, not missing. empty: per resource in missing, the
// configured sources when every one of them last answered with no rows
// (db.AnsweredEmpty).
func ingestGaps(ctx context.Context, entry CityEntry, missing []string) (failures, empty map[string][]string, err error) {
	history, err := entry.Store.IngestHistory(ctx)
	if err != nil {
		return nil, nil, err
	}
	configured := entry.City.PavementSources()
	for _, rt := range resource.All {
		input, name := string(rt.Type()), string(rt.Type().Bare())
		if failing := db.FailingSources(history, input, configured); len(failing) > 0 {
			if failures == nil {
				failures = map[string][]string{}
			}
			failures[name] = failing
		}
		if slices.Contains(missing, name) && db.AnsweredEmpty(history, input, configured) {
			if empty == nil {
				empty = map[string][]string{}
			}
			empty[name] = slices.Clone(configured)
		}
	}
	return failures, empty, nil
}

// addPavementStats fills meta's Stats, CityStats and MissingResources from
// each pavement resource's stored results.
func addPavementStats(ctx context.Context, entry CityEntry, meta *MetaJSON) error {
	totals, err := results.LoadTotals(ctx, entry.Store, resource.AllTypes(resource.ScopeAll))
	if err != nil {
		// A real DB failure is propagated so the server's cache evicts
		// and retries instead of memoizing a partial meta for the
		// server's lifetime.
		return fmt.Errorf("latest compute results: %w", err)
	}
	for _, rt := range resource.All {
		if result, ok := totals[rt.Type()]; !ok || result.Features == 0 {
			meta.MissingResources = append(meta.MissingResources, string(rt.Type()))
		}
	}
	if meta.Stats, err = scopeStats(ctx, entry, resource.ScopeAll); err != nil {
		return fmt.Errorf("pavement stats: %w", err)
	}
	if meta.CityStats, err = scopeStats(ctx, entry, resource.ScopeCity); err != nil {
		return fmt.Errorf("city pavement stats: %w", err)
	}
	return nil
}

// statsFromTotals is meta.json's per-resource cards from scope's totals: one
// per resource in totals, in resource.All order, nil when there is none.
func statsFromTotals(totals map[resource.Type]results.Totals, scope resource.Scope) []StatJSON {
	var out []StatJSON
	for _, rt := range resource.All {
		result, ok := totals[rt.Type().With(scope)]
		if !ok {
			continue
		}
		name := string(rt.Type())
		out = append(out, StatJSON{
			ResourceType:  name,
			Color:         ResourceColors[name],
			Area:          result.Area,
			ParkingSpaces: result.Spaces,
		})
	}
	return out
}
