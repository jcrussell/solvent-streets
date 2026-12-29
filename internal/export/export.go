package export

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/BurntSushi/toml"

	httpcache "github.com/jcrussell/solvent-streets/internal/cache"
	"github.com/jcrussell/solvent-streets/internal/config"
	"github.com/jcrussell/solvent-streets/internal/forecast"
	"github.com/jcrussell/solvent-streets/internal/geo"
	"github.com/jcrussell/solvent-streets/internal/hint"
	"github.com/jcrussell/solvent-streets/internal/redact"
	"github.com/jcrussell/solvent-streets/internal/services"
	"github.com/jcrussell/solvent-streets/internal/warn"
)

// --- Exporter (static site generation) ---

type Exporter struct {
	entries    []CityEntry
	cfg        *config.Config
	outputDir  string
	unitSystem string
	errOut     io.Writer   // progress/warning sink; nil means discard
	assets     *Assets     // site-root browser files written beside index.html
	pinned     bool        // Pin has run
	snapshot   string      // SetSnapshot: the snapshot to publish; "" = each city's newest
	site       *siteWriter // Run: writes the files and keeps the manifest
	root       *os.Root    // PrepareOutput: the output dir, for Run to write through
}

// SetErrOut routes the exporter's progress and warning output (chatter, not
// data). Unset, warnings are discarded.
func (e *Exporter) SetErrOut(w io.Writer) { e.errOut = w }

// warnOut returns the warning sink, defaulting to io.Discard when unset so
// build tools and tests stay silent without special-casing.
func (e *Exporter) warnOut() io.Writer {
	if e.errOut == nil {
		return io.Discard
	}
	return e.errOut
}

// New returns an Exporter that writes entries' site into outputDir, with
// assets (EmbeddedAssets in production) at its root.
func New(entries []CityEntry, cfg *config.Config, outputDir, unitSystem string, assets *Assets) *Exporter {
	return &Exporter{entries: entries, cfg: cfg, outputDir: outputDir, unitSystem: unitSystem, assets: assets}
}

// SetSnapshot makes the export publish the snapshot named name
// (PinSnapshot) instead of each city's newest. "" restores the newest.
func (e *Exporter) SetSnapshot(name string) { e.snapshot = name }

// Pin pins every city for the whole export: to the snapshot SetSnapshot
// named (PinSnapshot), else to its newest (PinNewest), warning on the
// exporter's warning sink, and refuses the export, before anything is
// written, when any city has none or, in a multi-city export, when no city
// has a boundary stored. Run calls it when the caller has not, so
// a caller that must not touch the output directory before the refusal (pvmt
// export's --clean) calls it first.
func (e *Exporter) Pin(ctx context.Context) error {
	if e.pinned {
		return nil
	}
	// One snapshot per city: each read would otherwise resolve on its own,
	// and a snapshot created mid-export could leave a city's files (and the
	// multi-city totals) built from two different snapshots.
	skip := len(e.entries) > 1
	pin := func() error { return PinNewest(ctx, e.entries, skip, e.warnOut()) }
	if e.snapshot != "" {
		pin = func() error { return PinSnapshot(ctx, e.entries, e.snapshot, skip, "exporting", e.warnOut()) }
	}
	if err := pin(); err != nil {
		return err
	}
	if skip {
		if err := anyBoundary(ctx, e.entries); err != nil {
			return err
		}
	}
	e.pinned = true
	return nil
}

// anyBoundary refuses a multi-city export in which every city would be
// skipped for want of a stored boundary, so nothing is deleted or written for
// a site that could hold no city.
func anyBoundary(ctx context.Context, entries []CityEntry) error {
	for _, entry := range entries {
		gj, err := entry.Store.GetBoundary(ctx)
		if err != nil {
			return fmt.Errorf("boundary for %s: %w", entry.City.Name, err)
		}
		if gj != "" {
			return nil
		}
	}
	return hint.NeedsFirst(fmt.Errorf("nothing to export: none of the %d cities has a boundary stored", len(entries)), "pvmt all ingest")
}

// Run writes the site into the output directory, which must be missing,
// empty or readied by PrepareOutput. Every file it writes is listed in the
// site's manifest (ManifestFileName) before it is written, and the manifest
// is marked complete once the export finished, so a later --clean removes
// exactly these files even after a failed run. Run refuses to overwrite a
// file the manifest does not list.
func (e *Exporter) Run(ctx context.Context) (err error) {
	if err := e.Pin(ctx); err != nil {
		return err
	}
	if !e.assets.Vendored() {
		warn.Fprintf(e.warnOut(), "%s", CDNFallbackNote)
	}
	root := e.root // PrepareOutput's, when it ran
	e.root = nil
	if root == nil {
		if err := os.MkdirAll(e.outputDir, 0o755); err != nil {
			return fmt.Errorf("create output dir: %w", err)
		}
		if root, err = os.OpenRoot(e.outputDir); err != nil {
			return fmt.Errorf("open output dir: %w", err)
		}
	}
	site, err := openSite(e.outputDir, root)
	if err != nil {
		return err
	}
	e.site = site
	defer func() {
		if cerr := site.close(err == nil); err == nil {
			err = cerr
		}
	}()
	if len(e.entries) == 1 {
		return e.runSingleCity(ctx)
	}
	return e.runMultiCity(ctx)
}

func (e *Exporter) runSingleCity(ctx context.Context) error {
	entry := e.entries[0]
	if err := e.writeNojekyll(); err != nil {
		return err
	}
	docs, err := e.exportCityData(ctx, entry, filepath.Join(e.outputDir, DataDirName))
	if err != nil {
		return err
	}
	if err := e.assets.WriteTo(e.outputDir, e.site.write); err != nil {
		return err
	}
	return e.writePages(ctx, nil, map[string]CityDocs{"": docs})
}

// exportOneCity writes one sub-city's data directory and returns its
// CityInfo and the documents its pages are written from. Skips (kept=false,
// no error) WITHOUT creating the directory when the city has no boundary
// stored — typically because ingest tripped a hard error like NYC's
// water-strip backstop or Nominatim returning a Point.
func (e *Exporter) exportOneCity(ctx context.Context, entry CityEntry) (info CityInfo, docs CityDocs, kept bool, err error) {
	// Decide whether to skip BEFORE writing anything; the writer creates a
	// file's directories only as it writes the file. A skipped city that left
	// cities/<slug>/data/ behind, empty, would break check-site: its
	// discover.go enumerates every directory under cities/ regardless of what
	// cities.json lists, so `pvmt check-site` would fail on a city the
	// exporter had deliberately dropped.
	info, listed, err := entry.listedInfo(ctx)
	if err != nil {
		return CityInfo{}, CityDocs{}, false, err
	}
	if !listed {
		warn.Fprintf(e.warnOut(), "skipping %s: no boundary stored", entry.City.Name)
		return CityInfo{}, CityDocs{}, false, nil
	}
	docs, err = e.exportCityData(ctx, entry, CityDataDir(e.outputDir, entry.Slug))
	if err != nil {
		return CityInfo{}, CityDocs{}, false, fmt.Errorf("export %s: %w", entry.Slug, err)
	}
	return info, docs, true, nil
}

// writeCompareRollup writes compare.json for the exported cities, built from
// the files just written so each value is the one its city's file carries.
func (e *Exporter) writeCompareRollup(cities []CityInfo) error {
	compare := CompareJSON{V: CompareFileVersion, Cities: make([]CompareCity, 0, len(cities))}
	for _, c := range cities {
		cc, err := compareCityFromDir(e.site.root, c.Slug, filepath.Join(CitiesDirName, c.Slug, DataDirName))
		if err != nil {
			return fmt.Errorf("build %s for %s: %w", CompareFileName, c.Slug, err)
		}
		compare.Cities = append(compare.Cities, cc)
	}
	if err := e.site.writeJSON(filepath.Join(e.outputDir, CompareFileName), compare); err != nil {
		return fmt.Errorf("write %s: %w", CompareFileName, err)
	}
	return nil
}

func (e *Exporter) runMultiCity(ctx context.Context) error {
	if err := e.writeNojekyll(); err != nil {
		return err
	}

	// Pin refused a config with no boundary at all, so this lists a city.
	var cities []CityInfo
	docs := make(map[string]CityDocs, len(e.entries))
	for _, entry := range e.entries {
		info, cityDocs, kept, err := e.exportOneCity(ctx, entry)
		if err != nil {
			return err
		}
		if kept {
			cities = append(cities, info)
			docs[info.Slug] = cityDocs
		}
	}

	// cities.json, in the order /api/cities serves through CityInfos.
	sortCitiesByName(cities)
	if err := e.site.writeJSON(filepath.Join(e.outputDir, CitiesFileName), cities); err != nil {
		return fmt.Errorf("write %s: %w", CitiesFileName, err)
	}
	if err := e.site.write(filepath.Join(e.outputDir, SiteDataFileName), SiteDataJS(cities)); err != nil {
		return fmt.Errorf("write %s: %w", SiteDataFileName, err)
	}
	if err := e.writeCompareRollup(cities); err != nil {
		return err
	}

	if err := e.assets.WriteTo(e.outputDir, e.site.write); err != nil {
		return err
	}

	return e.writePages(ctx, cities, docs)
}

// listedInfo is the one rule for which cities a multi-city site lists: a city
// with no boundary stored is left out (listed=false), and any other failure
// to read it is an error, so a transient database error fails the export or
// the request rather than quietly publishing a site without the city.
func (entry CityEntry) listedInfo(ctx context.Context) (info CityInfo, listed bool, err error) {
	info, err = entry.Info(ctx)
	switch {
	case errors.Is(err, ErrNoBoundary):
		return CityInfo{}, false, nil
	case err != nil:
		return CityInfo{}, false, fmt.Errorf("city %s info: %w", entry.Slug, err)
	}
	return info, true, nil
}

// CityInfos returns the cities a multi-city site lists, in selector order
// (sortCitiesByName): cities.json, the pages' CITIES array and /api/cities all
// carry this list. unlisted, when non-nil, is told about each city left out
// for want of a boundary. The result is never nil, so it marshals as [].
func CityInfos(ctx context.Context, entries []CityEntry, unlisted func(CityEntry)) ([]CityInfo, error) {
	cities := make([]CityInfo, 0, len(entries))
	for _, entry := range entries {
		info, listed, err := entry.listedInfo(ctx)
		if err != nil {
			return nil, err
		}
		if !listed {
			if unlisted != nil {
				unlisted(entry)
			}
			continue
		}
		cities = append(cities, info)
	}
	sortCitiesByName(cities)
	return cities, nil
}

// sortCitiesByName orders the city selector alphabetically by Name
// (compareCityNames). Stable, so exact ties keep config order.
func sortCitiesByName(cities []CityInfo) {
	slices.SortStableFunc(cities, func(a, b CityInfo) int { return compareCityNames(a.Name, b.Name) })
}

// compareCityNames orders city names the way a reader alphabetizes them:
// case-insensitively (a byte sort would put "apple" after "Banana") by the
// place, the name before its last ", " ("Bell" of "Bell, CA"), then by what
// follows it (the state). Comparing whole names would put "Bell Gardens, CA"
// before "Bell, CA", since ' ' sorts before ','. selectors.js byName is the
// same rule for the client's rebuilt selector.
func compareCityNames(a, b string) int {
	ap, as := splitCityName(strings.ToLower(a))
	bp, bs := splitCityName(strings.ToLower(b))
	return cmp.Or(cmp.Compare(ap, bp), cmp.Compare(as, bs))
}

// splitCityName splits "place, ST" at its last ", " into place and state; a
// name with none is all place.
func splitCityName(name string) (place, state string) {
	if place, state, ok := strings.CutLast(name, ", "); ok {
		return place, state
	}
	return name, ""
}

// exportCityData writes a city's data directory and returns the documents its
// pages are written from, so writing the pages builds neither again.
func (e *Exporter) exportCityData(ctx context.Context, entry CityEntry, dataDir string) (CityDocs, error) {
	snap, err := entry.Store.ViewSnapshot(ctx)
	if err != nil {
		return CityDocs{}, fmt.Errorf("snapshot for %s: %w", entry.City.Name, err)
	}
	if err := RequirePavement(entry, snap); err != nil {
		return CityDocs{}, err
	}
	bbox, lon, lat, err := entry.BBoxAndCenter(ctx)
	if err != nil {
		return CityDocs{}, fmt.Errorf("city bbox: %w", err)
	}
	proj := geo.NewUTMProjector(lon, lat)
	if err := e.warnGrid(ctx, entry, bbox, proj); err != nil {
		return CityDocs{}, err
	}
	// One lattice and clip for the three files that describe the drawn grid:
	// hexgrid.geojson draws it, and meta.json's metric summaries and
	// hex-metrics.json cover exactly its hexes, reading each stored metric's
	// rows once between them (keepRows).
	grid := NewDrawnGrid(ctx, entry, proj)
	grid.keepRows()

	// The per-city data files are enumerated for the publish-readiness
	// checker by AllDataFileNames (checkassets.go): keep it in sync with
	// CityFiles and the boundary when adding or removing a file.
	if err := e.writeBoundary(ctx, entry, proj, dataDir); err != nil {
		return CityDocs{}, err
	}
	src := NewCitySource(ctx, entry, 0, grid)
	var docs CityDocs
	for _, f := range CityFiles {
		doc, written, err := f.Build(ctx, src)
		if err != nil {
			return CityDocs{}, fmt.Errorf("build %s: %w", f.Name, err)
		}
		docs.keep(f.Name, doc)
		if !written {
			continue
		}
		if err := e.site.writeJSON(filepath.Join(dataDir, f.Name), doc); err != nil {
			return CityDocs{}, fmt.Errorf("write %s: %w", f.Name, err)
		}
	}
	return docs, nil
}

// warnGrid warns about a city whose map will be distorted or empty.
//
// A single UTM zone is picked from the bbox center; a bbox much wider than
// one 6° zone gets distorted areas near its edges. Warn so an oversized city
// isn't silently exported with skewed metrics (bbox is [south,west,north,
// east], so the lon span is east-west = bbox[3]-bbox[1]). And min_hex_area is
// checked against the edge the snapshot is drawn at (sliverThresholdWarning).
func (e *Exporter) warnGrid(ctx context.Context, entry CityEntry, bbox [4]float64, proj *geo.UTMProjector) error {
	if geo.BBoxExceedsUTMZone(bbox) {
		warn.Fprintf(e.warnOut(),
			"city %q bbox spans %.1f° of longitude; a single UTM zone (%d) is used, so exported areas near the edges may be distorted",
			entry.City.Name, bbox[3]-bbox[1], proj.Zone)
	}
	edge, err := entry.HexEdge(ctx)
	if err != nil {
		return err
	}
	if w := sliverThresholdWarning(entry, edge); w != "" {
		warn.Fprintf(e.warnOut(), "%s", w)
	}
	return nil
}

// ResolvedTOML returns the config serialized as TOML with all defaults filled in.
func ResolvedTOML(cfg *config.Config) string { return ResolvedTOMLWithEdges(cfg, nil) }

// ResolvedTOMLWithEdges is ResolvedTOML with each city's hex_edge_m taken
// from hexEdges (slug -> edge; see HexEdges) where it has one: the edge of the
// snapshot the site publishes, which is what its map is drawn at, rather than
// the edge the config has now.
func ResolvedTOMLWithEdges(cfg *config.Config, hexEdges map[string]float64) string {
	resolved := resolvedConfig(cfg, hexEdges)
	return encodeResolvedTOML(resolved) + serviceDefaultsComment(cfg.Services)
}

// CityResolvedTOML returns the settings one city's figures are computed
// under: its [[cities]] entry as ResolvedTOMLWithEdges shows it (resolved hex
// edge, sliver threshold and forecast), with hexEdge the edge its published
// snapshot is drawn at, plus the display units and any service overrides. A
// multi-city site's Settings tab shows this for the city in view (meta.json
// settings_toml) instead of the whole combined file.
func CityResolvedTOML(cfg *config.Config, city config.CityConfig, hexEdge float64) string {
	one := *cfg
	one.Cities = []config.CityConfig{city}
	var edges map[string]float64
	if hexEdge > 0 {
		edges = map[string]float64{city.Slug(): hexEdge}
	}
	resolved := resolvedConfig(&one, edges)
	// The horizon is a top-level setting that a city's block does not carry
	// (resolvedConfig), so it is shown at the top level: the About tab
	// sends readers here for it.
	view := struct {
		Display struct {
			Units string `toml:"units"`
		} `toml:"display"`
		Forecast struct {
			HorizonYears int `toml:"horizon_years"`
		} `toml:"forecast"`
		Services []config.ServiceOverride `toml:"services,omitempty"`
		Cities   []config.CityConfig      `toml:"cities"`
	}{Services: cfg.ResolvedServices(&city), Cities: resolved.Cities}
	view.Display.Units = resolved.Display.Units
	view.Forecast.HorizonYears = cfg.ResolvedForecast(&city).HorizonYears
	return encodeResolvedTOML(view) + serviceDefaultsComment(view.Services)
}

// serviceDefaultsComment lists, as TOML comments, the coverage parameters
// every registered service runs with under overrides: the registry default
// unless overrides set it. They are comments, not [[services]] entries,
// because an explicit value is a hashed setting (Config.CityHash): pasting the
// view back into pvmt.toml must leave the config, and every city's hash, as
// it was, and must not freeze today's registry defaults into it.
func serviceDefaultsComment(overrides []config.ServiceOverride) string {
	var b strings.Builder
	b.WriteString("\n# Service coverage in force ([[services]] overrides above, registry defaults otherwise):\n")
	for _, name := range services.Names() {
		spec := services.Resolve(services.Registry[name], overrides)
		fmt.Fprintf(&b, "#   %s: turnout_s = %g, travel_threshold_s = %g\n", name, spec.TurnoutS, spec.TravelThresholdS)
	}
	return b.String()
}

// encodeResolvedTOML encodes a resolved config view for the Settings tab.
func encodeResolvedTOML(v any) string {
	var buf bytes.Buffer
	enc := toml.NewEncoder(&buf)
	if err := enc.Encode(v); err != nil {
		return "# error encoding config"
	}
	return plainFloats(stripZeroCurrentBudget(buf.String()))
}

// plainFloats rewrites the floats BurntSushi encodes in exponent form
// (`current_budget = 4.85e+06`; it formats with 'g') as plain decimals, so
// the published settings read as the numbers a config would hold.
func plainFloats(s string) string {
	lines := strings.Split(s, "\n")
	for i, ln := range lines {
		key, val, ok := strings.Cut(ln, " = ")
		if !ok || !strings.ContainsAny(val, "eE") || strings.ContainsAny(val, "\"'[{") {
			continue
		}
		f, err := strconv.ParseFloat(strings.TrimSpace(val), 64)
		if err != nil {
			continue
		}
		plain := strconv.FormatFloat(f, 'f', -1, 64)
		if !strings.Contains(plain, ".") {
			plain += ".0"
		}
		lines[i] = key + " = " + plain
	}
	return strings.Join(lines, "\n")
}

// resolvedConfig is cfg with every default filled in, as the Settings tab shows
// it (ResolvedTOMLWithEdges). cfg is not mutated.
func resolvedConfig(cfg *config.Config, hexEdges map[string]float64) config.Config {
	resolved := *cfg

	// ConfigID is internal plumbing for cities-table keying — not a
	// user-visible setting. Strip it so the published site's Settings tab
	// doesn't expose either the user's explicit ID or the auto-computed
	// host-path-derived hash.
	resolved.ConfigID = ""

	if resolved.Grid.HexEdgeM <= 0 {
		resolved.Grid.HexEdgeM = config.DefaultHexEdgeM
	}
	// Display defaults: resolve via UnitSystem() so PVMT_UNITS env wins
	// over an empty file value (same precedence config show --sources uses).
	resolved.Display.Units = cfg.UnitSystem().String()
	if resolved.Grid.MinHexArea <= 0 {
		resolved.Grid.MinHexArea = config.DefaultMinHexArea
	}
	// Export defaults resolve lazily through the accessors, and ExportConfig
	// emits both fields unconditionally (no omitempty), so an unset [export]
	// block published `coordinate_decimals = 0` / `boundary_simplify_m = 0.0`
	// — sentinel zeros the pipeline never uses, contradicting the documented
	// defaults of 5 and 10 while [grid]/[display]/[forecast] all materialized
	// theirs. Go through the accessors so the negative byte-exact opt-out for
	// boundary_simplify_m survives (it keys on zero-vs-nonzero, not positive).
	resolved.Export.CoordinateDecimals = cfg.CoordinateDecimals()
	resolved.Export.BoundarySimplifyM = cfg.BoundarySimplifyM()
	config.NormalizeForecast(&resolved.Forecast)
	effectiveForecast(&resolved.Forecast)
	if resolved.Cache.TTL <= 0 {
		resolved.Cache.TTL = httpcache.DefaultTTL
	}

	// Per-city calibration: with [[include]] the top-level grid/forecast are
	// empty and each city carries its own flattened hex_edge/forecast/tags
	// (from the include merge). Populate every city's effective, resolved
	// values so the Settings tab reflects what the pipeline actually used, not a
	// parent-only view that hides per-metro overrides. Copy the slice first so
	// we never mutate the live config.
	if len(resolved.Cities) > 0 {
		cities := slices.Clone(resolved.Cities)
		for i := range cities {
			rf := cfg.ResolvedForecast(&cities[i])
			cities[i].HexEdgeM = cfg.ResolvedHexEdge(&cities[i])
			if edge, ok := hexEdges[cities[i].Slug()]; ok && edge > 0 {
				cities[i].HexEdgeM = edge
			}
			// min_hex_area is flattened per-city by the include merge like
			// hex_edge_m, and CityConfig emits it unconditionally (no
			// omitempty), so without this every city would publish a
			// fabricated `min_hex_area = 0.0` next to a top level showing the
			// resolved default.
			cities[i].MinHexArea = cfg.ResolvedMinHexArea(&cities[i])
			effectiveForecast(&rf)
			// The horizon is a top-level setting; a city's block does not
			// carry one.
			rf.HorizonYears = 0
			cities[i].Forecast = &rf
			census := cities[i].CensusEnabled()
			cities[i].Census = &census
			// The view is published (the site's Settings tab, meta.json
			// settings_toml) and printed by 'pvmt config show': never with an
			// arcgis_url's token. arcgis_url is not hashed (Config.CityHash),
			// and this copy is display only.
			cities[i].ArcGISURL = redact.URL(cities[i].ArcGISURL)
		}
		resolved.Cities = cities
	}
	return resolved
}

// effectiveForecast fills the forecast settings config leaves for the
// forecast package to default (applyForecastDefaults) with the values the
// forecast runs on, as the forecast seed resolves them (marshalForecastSeed):
// the default decay rate, treatment cycle and cost tiers when unset. Without
// it the Settings tab, which says it shows defaults filled in, published
// `decay_rate = 0.0` and `treatment_cycle_years = 0.0` and no cost tiers for
// every city that left them to the defaults. growth_rate needs nothing: an
// unset growth rate is a growth of 0, which is what it shows. fc's cost tiers
// are replaced, not appended to, so a shared slice is never written.
func effectiveForecast(fc *config.ForecastConfig) {
	fc.DecayRate = forecast.ResolveDecayRate(fc.DecayRate)
	fc.TreatmentCycleYears = forecast.ResolveCycleYears(fc.TreatmentCycleYears)
	if len(fc.CostTiers) == 0 {
		tiers := make([]config.CostTierCfg, 0, len(forecast.DefaultCostTiers))
		for _, t := range forecast.DefaultCostTiers {
			tiers = append(tiers, config.CostTierCfg{
				MinPCI:     t.MinPCI,
				MaxPCI:     t.MaxPCI,
				CostPerSqM: t.CostPerSqM,
				Label:      t.Label,
			})
		}
		fc.CostTiers = tiers
	}
}

// stripZeroCurrentBudget removes `current_budget = 0.0` lines from encoded
// TOML. current_budget uses 0 as a "not provided" sentinel, but BurntSushi's
// isEmpty (encode.go) has no float case, so the `,omitempty` tag is decorative
// — a zero value is always emitted. Removing it here keeps the published Config
// tab from showing a fabricated $0 budget for uncalibrated cities. Operating on
// the encoded text (rather than zeroing struct fields) also covers the per-city
// [[cities.forecast]] blocks without mutating the caller's shared *ForecastConfig
// pointers, which `resolved := *cfg` aliases.
func stripZeroCurrentBudget(s string) string {
	lines := slices.DeleteFunc(strings.Split(s, "\n"), func(ln string) bool {
		key, val, ok := strings.Cut(ln, "=")
		if !ok || strings.TrimSpace(key) != "current_budget" {
			return false
		}
		f, err := strconv.ParseFloat(strings.TrimSpace(val), 64)
		return err == nil && f == 0
	})
	return strings.Join(lines, "\n")
}

// writeBoundary writes the city's display boundary, if it has one.
//
// A nil FC means no boundary is stored — skip the file, exactly as the inline
// GetBoundary check this replaced did. A non-nil error ALONGSIDE a usable FC
// means simplification was skipped and the raw geometry is going out (see
// BuildBoundaryGeoJSON's error contract); that is a warning, not a failure,
// because every shape it fires on exports fine today. Only a write failure
// aborts the export.
func (e *Exporter) writeBoundary(ctx context.Context, entry CityEntry, proj *geo.UTMProjector, dataDir string) error {
	fc, simplifyErr := BuildBoundaryGeoJSON(ctx, entry, proj)
	if fc == nil {
		return nil
	}
	if simplifyErr != nil {
		warn.Fprintf(e.warnOut(),
			"city %q boundary could not be simplified, writing it in full: %v",
			entry.City.Name, simplifyErr)
	}
	if err := e.site.writeJSON(filepath.Join(dataDir, BoundaryFileName), fc); err != nil {
		return fmt.Errorf("write boundary geojson: %w", err)
	}
	return nil
}

// writeNojekyll drops a zero-byte .nojekyll at the output root. GitHub Pages
// runs the published tree through Jekyll otherwise, which is slow on a large
// site and silently drops files/dirs whose names start with "_". check-site
// requires it (checkNojekyll fails on a missing or non-zero-byte file), so the
// exporter emits a publish-ready tree on its own — this was gensite's job
// before the site consolidated to a single `pvmt export`. Written first, once
// Run has created the output dir and opened its manifest.
func (e *Exporter) writeNojekyll() error {
	path := filepath.Join(e.outputDir, NojekyllFileName)
	if err := e.site.write(path, nil); err != nil {
		return fmt.Errorf("write .nojekyll: %w", err)
	}
	return nil
}

// writePages writes the site's pages (PagePaths) and its 404 page. cities is
// the site's city list, nil for a single-city site, and docs each city's
// documents by slug, a single city's under "".
func (e *Exporter) writePages(ctx context.Context, cities []CityInfo, docs map[string]CityDocs) error {
	opts := SiteOptions{UnitSystem: e.unitSystem, Assets: e.assets}
	if len(cities) == 0 {
		var err error
		if opts.HexEdges, err = HexEdges(ctx, e.entries); err != nil {
			return err
		}
	}
	site, err := NewSite(e.cfg, cities, opts)
	if err != nil {
		return err
	}
	for _, f := range siteFiles(site, cities, docs) {
		data, err := f.render()
		if err != nil {
			return fmt.Errorf("render %s: %w", f.name, err)
		}
		if data == nil {
			continue
		}
		if err := e.site.write(filepath.Join(e.outputDir, filepath.FromSlash(f.name)), data); err != nil {
			return err
		}
	}
	return nil
}

// siteFile is one of the files Site renders, relative to the site root with
// forward slashes. A nil rendering is a file the site goes without.
type siteFile struct {
	name   string
	render func() ([]byte, error)
}

func siteFiles(site *Site, cities []CityInfo, docs map[string]CityDocs) []siteFile {
	files := []siteFile{{NotFoundFileName, site.NotFound}, {SitemapFileName, site.Sitemap}}
	for _, slug := range slices.Sorted(maps.Keys(docs)) {
		files = append(files,
			siteFile{CityPath(slug) + IndexFileName, func() ([]byte, error) { return site.CityPage(docs[slug]) }},
			siteFile{PlayPath(slug) + IndexFileName, func() ([]byte, error) { return site.PlayPage(docs[slug]) }})
	}
	if len(cities) == 0 {
		return files
	}
	files = append(files, siteFile{IndexFileName, site.Landing})
	for _, p := range SitePages {
		files = append(files, siteFile{p.Path() + IndexFileName, func() ([]byte, error) { return site.SitePage(p) }})
	}
	return files
}

// writeJSON writes minified JSON (no indentation). Indentation is pure weight
// on a published site — it was the majority of boundary.geojson's bytes — and
// buys nothing a formatter can't give back on demand. It also removes a
// whitespace-only divergence from the live server, which marshals the same
// values compact in serveJSONCached. Pinned by TestExport_DataFilesAreMinified.
func (w *siteWriter) writeJSON(path string, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return w.write(path, data)
}
