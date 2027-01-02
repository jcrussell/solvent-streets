/// <reference types="maplibre-gl" />
/// <reference types="geojson" />
// Ambient declarations for the globals the pages provide to app.js / game.js
// before those scripts run: the maplibre-gl and Chart.js bundles
// (internal/export/libs.go), the Go WASM runtime from wasm_exec.js, and the
// window.PVMT_CONFIG payload injected by the template (see
// TemplateData.IndexConfigJSON / GameConfigJSON in internal/export/meta.go).
// The two libraries are typed from their npm packages (package.json pins the
// versions the pages load), so a library upgrade that changes an API the pages
// call fails `npm run typecheck`.

// maplibre-gl's types declare the `maplibregl` UMD global themselves
// (`export as namespace`); Chart.js's UMD bundle sets `Chart`.
declare const Chart: typeof import('chart.js').Chart;
// The chart instance type, for annotations (the value above is the class).
type Chart = import('chart.js').Chart;

declare class Go {
  importObject: WebAssembly.Imports;
  run(instance: WebAssembly.Instance): void;
}

// A Go WASM export registered on window after pvmt.wasm boots (see the
// js.Global().Set calls in cmd/wasm/pvmt/main.go): JSON-string in, JSON-string
// out, may throw. Declared optional on Window because they are absent until the
// runtime has run — app.js/game.js guard for that.
type WasmFn = (...args: any[]) => string;

// window.PVMT_CONFIG, injected inline by the template as the whole config
// payload. Shape is the union of IndexConfigJSON (the dashboard's pages) and
// GameConfigJSON (Play); a given page only populates its own subset, so page-specific
// fields are optional. forecast_seed is an opaque json.RawMessage blob consumed
// loosely (it is even reassigned from fetched JSON), so it stays `any` — typing
// it fully is high effort, low payoff under checkJs.
// One city as PVMT_SITE.cities carries it (CityInfo in
// meta.go). bbox/center are present on every emitted entry; they are optional
// here only so selectors.js can also take hand-built test cities.
interface PvmtCity {
  slug: string;
  name: string;
  bbox?: [number, number, number, number]; // [west, south, east, north]
  center?: [number, number]; // [lon, lat]
  tags?: string[];
  population?: number; // census residents; absent when none is stored
}

// One tag dimension (default "group" first), each value carrying the full tag
// string a city's tags contain plus its display label (jsTagDimension).
// note and weak are a data-quality tag's (config.DataTag): what it means, and
// whether it makes the city's figures less certain.
interface PvmtTagValue {
  tag: string;
  label: string;
  note?: string;
  weak?: boolean;
}
interface PvmtTagDimension {
  name: string;
  label: string;
  values: PvmtTagValue[];
}

// A per-resource hex property a derived metric sums (hexmetric.Prop*).
type PvmtDeriveProp = 'share' | 'area' | 'spaces' | 'year1_need';

// One "Color by" metric: an entry of hex-metrics.json's metrics map
// (export.MetricJSON, a stored metric with values) or of PVMT_CONFIG.hex_metrics
// (hexmetric.Spec, a derived metric the client computes; carries key/derive).
interface PvmtHexMetric {
  key?: string;
  label: string;
  unit: string;
  format: string;
  source: string;
  scale: { kind: string; transform: string; bands: number[] | null };
  group?: string;
  order?: number;
  per_hex_edge_m?: number; // set for a total inside the hex: the hex edge its bands are picked for
  derive?: { op: string; prop: PvmtDeriveProp; max?: number };
  threshold_s?: number;
  values?: Record<string, number>;
  refs?: Record<string, number>;
  unreachable?: string[]; // a service's: hexes on the road network no facility reaches, which have no value
  points?: Array<{ id: string; name: string; position: [number, number]; source: string }>; // position is [lon, lat]
}

// The tag filters in force: for each tag dimension, the config tags a city
// may carry to pass (any one of them; every dimension listed must pass).
type PvmtFilters = Record<string, string[]>;

// window.PvmtSelectors, assigned by selectors.js (loaded before the page
// script); the shared tag-filter + city-select logic both pages call.
interface PvmtSelectorsAPI {
  site(): PvmtSite;
  normalizeTag(tag: string): string;
  dimOf(tag: string): string;
  offered(dim: PvmtTagDimension): boolean;
  parseTags(params: URLSearchParams, dims: PvmtTagDimension[] | undefined): PvmtFilters;
  hasTag(filters: PvmtFilters, tag: string): boolean;
  withTag(filters: PvmtFilters, tag: string): PvmtFilters;
  withoutTag(filters: PvmtFilters, tag: string): PvmtFilters;
  listTags(filters: PvmtFilters, dims: PvmtTagDimension[] | undefined): string[];
  urlTags(filters: PvmtFilters, dims: PvmtTagDimension[] | undefined): string[];
  tagValue(tag: string, dims: PvmtTagDimension[] | undefined): PvmtTagValue | undefined;
  tagLabel(tag: string, dims: PvmtTagDimension[] | undefined): string;
  describe(filters: PvmtFilters, dims: PvmtTagDimension[] | undefined): string;
  matches(cityTags: string[] | undefined, filters: PvmtFilters): boolean;
  filterCities<T extends { tags?: string[] }>(cities: T[], filters: PvmtFilters): T[];
  tagCounts(cities: { tags?: string[] }[], filters: PvmtFilters, dim: PvmtTagDimension): Map<string, number>;
  sameFilters(a: PvmtFilters, b: PvmtFilters): boolean;
  rebuildCitySelect(sel: HTMLSelectElement, cities: PvmtCity[], dims: PvmtTagDimension[] | undefined, filters: PvmtFilters, inView: string): void;
  onChoose(select: HTMLSelectElement, rest: string, fn: (value: string) => void): void;
  pageMenu(sel: HTMLSelectElement, inView: string, href: (value: string) => string): void;
  syncFilterChip(doc: Document, cities: { tags?: string[] }[], filters: PvmtFilters, dims: PvmtTagDimension[] | undefined): void;
  byName(a: Record<string, any>, b: Record<string, any>): number;
  tagQuery(filters: PvmtFilters, dims: PvmtTagDimension[] | undefined): string[][];
}
declare const PvmtSelectors: PvmtSelectorsAPI;

// window.PvmtTable, assigned by table.js (loaded before app.js): a sortable,
// paged table whose rows open for detail.
interface PvmtTableColumn<T> {
  key: string;
  label: string; // HTML
  title?: string; // attribute-escaped
  cls?: string;
  value?: (row: T) => string | number | null; // what it sorts by; none: not sortable
  order?: (a: T, b: T) => number; // sorts by this in place of comparing values
  html: (row: T) => string;
  total?: string; // HTML of its cell in the total row
  ascending?: boolean; // the first click sorts smallest first
}
interface PvmtTableSort { key: string; dir: 1 | -1 }
interface PvmtTableOptions<T> {
  columns: PvmtTableColumn<T>[];
  key: (row: T) => string;
  noun?: [string, string]; // one, many: what the pager counts
  sort: PvmtTableSort;
  pager?: HTMLElement; // none: every row on one page
  empty?: string; // HTML shown in place of no rows
  onSort?: (sort: PvmtTableSort) => void;
  detail?: (row: T, into: HTMLElement) => void; // fills an opened row
}
interface PvmtTableHandle<T> {
  draw(): void;
  setRows(rows: T[], stay?: boolean): void;
  set(columns: PvmtTableColumn<T>[], sort: PvmtTableSort): void;
}
interface PvmtTableAPI {
  create<T>(table: HTMLTableElement, opts: PvmtTableOptions<T>): PvmtTableHandle<T>;
  compare(a: string | number | null, b: string | number | null, dir: 1 | -1): number;
}
declare const PvmtTable: PvmtTableAPI;

// window.PvmtCommon, assigned by common.js (loaded before the page script):
// the number and money formatters, typed DOM accessors, error banner, JSON
// fetch, WASM plumbing and the hexgrid's whole-hex rebuild both pages share.
interface PvmtCommonAPI {
  fmtNum(n: number): string;
  fmtNum1(n: number): string;
  pct1(f: number): string;
  share(f: number): string;
  compact(n: number, scale?: 'count' | 'money'): string;
  fmtMoney(n: number | null | undefined, opts?: { full?: boolean }): string;
  shownPCI(pci: number): number;
  markPressed(buttons: Iterable<HTMLElement>, isOn: (b: HTMLElement) => boolean): void;
  siteURL(path: string): string;
  pageLink(name: string, slug: string, query?: string[][]): string;
  navigateTo(href: string): void;
  rememberCity(slug: string): void;
  lastCity(): string | null;
  dataURL(slug: string, file: string, snapshot?: string): string;
  eachPolygon(features: any[] | null | undefined, fn: (rings: number[][][]) => void): void;
  ringsBounds(rings: Iterable<number[][]>): [[number, number], [number, number]] | null;
  fitPadding(mapEl: Element | null, overlayEls: (Element | null)[]): { top: number; right: number; bottom: number; left: number };
  elementById(id: string): HTMLElement;
  inputById(id: string): HTMLInputElement;
  selectById(id: string): HTMLSelectElement;
  buttonById(id: string): HTMLButtonElement;
  canvasById(id: string): HTMLCanvasElement;
  queryEl(sel: string, root?: ParentNode): HTMLElement;
  queryInput(sel: string, root?: ParentNode): HTMLInputElement;
  queryAll(sel: string, root?: ParentNode): HTMLElement[];
  showError(label: string, detail?: string): void;
  errorText(err: unknown): string;
  loadJSON(url: string, opts?: { silent404?: boolean }): Promise<any>;
  callWasm(fnName: string, args: any[], label?: string): any;
  cssVar(name: string): string;
  osmStyle(): any;
  createMap(options: maplibregl.MapOptions & { container: string }, message: string): maplibregl.Map | null;
  setTapDragZoom(map: maplibregl.Map, on: boolean): void;
  inertMap(): maplibregl.Map;
  storageGet(key: string): string | null;
  storageSet(key: string, value: string): void;
  loadWasm(): Promise<void>;
  roadsForecast(forecast: any): any;
  citedBudget(forecast: any): number;
  fundedShareText(budget: number, holdSteady: number): string;
  inYearsText(year: number): string;
  scopeCohorts(seed: any, scope: string): any[];
  hasCityScope(seed: any): boolean;
  hexgridReadable(hexgrid: any, label: string): boolean;
  hexScope(props: any, scope: string): any;
  fillHexGeometry(fc: { lattice?: any; features?: any[] }): { lattice?: any; features?: any[] };
}
declare const PvmtCommon: PvmtCommonAPI;

interface PvmtConfig {
  // The way from the page back to the site root: "" there, "../" one folder
  // down (TemplateData.Root). PvmtCommon.siteURL applies it.
  root: string;
  center: [number, number];
  // index page only: the derived metrics (hexmetric.DerivedSpecs), each
  // carrying its key.
  hex_metrics?: Array<PvmtHexMetric & { key: string }>;
  unit_system?: string;
  city: string; // the page's city's slug, '' on a single-city site and a page about none
  site_page: string; // index page only: explore, compare, totals or about on one of those, else ''
  nav_city: string; // index page only: the city the page's city links lead to
  city_name: string; // index page only: that city's name
  band_count?: number;
  hexgrid_version: number; // the hexgrid.geojson "v" both pages read (export.HexGridFileVersion)
  // The content-hashed URLs of the assets common.js loads itself, keyed by
  // file name (pvmt.wasm, wasm_exec.js; TemplateData.scriptAssetURLs).
  assets?: Record<string, string>;
  hex_metrics_version?: number; // index page only: the hex-metrics.json "v" (export.HexMetricsFileVersion)
  compare_version?: number; // index page only: the compare.json "v" (export.CompareFileVersion)
  max_scored_coverage?: number; // index page only: forecast.MaxScoredCoverage
  forecast_seed?: any; // index page only: the play board fetches its city's seed
  // index page only: the Data tab's parking view (export.parkingPageConfig)
  parking?: { space_area: number; kinds: { label: string; kinds: string[] }[] };
  // The Go-owned forecast settings (export.ForecastDefaults), for a value a
  // city's seed omits.
  forecast_defaults: {
    initial_pci: number;
    horizon_years: number;
    treatment_cycle_years: number;
    barrels_per_ton_binder: number;
    pci_decimals: number;
  };
}

// window.PVMT_SITE, from site-data.js (export.SiteDataJS): the city list, and
// the names of the pages about no one city, that every page of a multi-city
// site shares. Absent on a single-city page.
interface PvmtSite {
  cities: PvmtCity[];
  tag_dimensions: PvmtTagDimension[];
  pages: string[];
}

interface Window {
  PVMT_CONFIG: PvmtConfig;
  PVMT_SITE?: PvmtSite;
  PvmtSelectors: PvmtSelectorsAPI;
  PvmtTable: PvmtTableAPI;
  PvmtCommon: PvmtCommonAPI;
  // Test seam for a script leaving the page (see common.js navigateTo).
  __pvmtNavigate?: (u: URL) => void;
  _map?: maplibregl.Map; // debug/resize handle to the live maplibre Map (app.js sets window._map = map)
  simulateForecast?: WasmFn;
  gameInit?: WasmFn;
  gameTick?: WasmFn;
  gameTreatBatch?: WasmFn;
  gameProjectInsolvency?: WasmFn;
}


// ---- The data files the pages fetch -------------------------------------
// Each interface below describes the fields app.js / game.js read from one
// file under data/ (or the site root); the Go type named beside it is the
// emitter, which carries the full shape.

// One cost tier (forecast.CostTier): a PCI band and its treatment cost.
interface PvmtCostTier {
  min_pci: number;
  max_pci: number;
  cost_per_sqm: number;
  label?: string;
}

// One forecast cohort (forecast.SeedCohort).
interface PvmtSeedCohort {
  resource_type: string;
  classification: string;
  area: number;
  decay_rate: number;
  cost_scale?: number;
}

// Material quantities (forecast.MaterialQuantities).
interface PvmtMaterials {
  mix_tonnes: number;
  binder_tonnes: number;
  oil_barrels: number;
}

// One material tier and what treating 1000 m² at it takes
// (export.MaterialTierSeed).
interface PvmtMaterialTier {
  label: string;
  min_pci: number;
  max_pci: number;
  mix_kg_per_sqm: number;
  binder_share: number;
  per_1000_sqm: PvmtMaterials;
}

// forecast_seed.json, and PVMT_CONFIG.forecast_seed (export.ForecastSeedJSON).
interface PvmtForecastSeed {
  initial_pci: number;
  decay_rate: number;
  growth_rate: number;
  horizon_years: number;
  treatment_cycle_years: number;
  excess_inflation: number;
  maintained_area: number;
  city_maintained_area: number;
  cost_tiers: PvmtCostTier[];
  cost_multiplier: number;
  material_tiers?: PvmtMaterialTier[];
  barrels_per_ton_binder?: number;
  cohorts?: PvmtSeedCohort[];
  city_cohorts?: PvmtSeedCohort[];
  asphalt_area_share: number;
  city_asphalt_area_share: number;
}

// One year of a scenario (forecast.ScenarioYear).
interface PvmtScenarioYear {
  year: number;
  pci: number;
  area: number;
  annual_need: number;
  annual_spend: number;
  deferred_backlog: number;
  cost_tier: string;
  materials?: PvmtMaterials;
  need_by_tier?: Array<{ tier: string; need: number }>;
  materials_by_tier?: Array<{ tier: string; mix_tonnes: number }>;
}

// One cohort at the end of a scenario run (forecast.CohortSummary).
interface PvmtCohortSummary {
  classification: string;
  end_pci: number;
  area: number;
  decay_rate: number;
  total_spend: number;
  deferred_backlog: number;
}

// One scenario run (forecast.ScenarioResult).
interface PvmtScenarioResult {
  scenario: {
    name: string;
    label: string;
    annual_budget?: number;
    full_funding?: boolean;
    strategy: string;
  };
  years: PvmtScenarioYear[];
  final_cohorts?: PvmtCohortSummary[];
}

// scenarios.json (export.BuildScenariosData): each scope's scenario runs;
// "city" only for a city with a city-maintained view.
interface PvmtScenarios {
  city?: PvmtScenarioResult[];
  all?: PvmtScenarioResult[];
  [scope: string]: PvmtScenarioResult[] | undefined;
}

// The forecast simulator's output (bridge.Output): a run plus, on request,
// its solvency metrics and the reference scenarios.
interface PvmtSimOutput extends PvmtScenarioResult {
  break_even_budget?: number;
  tipping_point_year?: number;
  scenarios?: PvmtScenarioResult[];
}

// A simulator run asked for its solvency metrics (solvency: true), which
// always carries the hold-steady budget.
interface PvmtSolvencyOutput extends PvmtSimOutput {
  break_even_budget: number;
}

// One entry of forecast.json (export.ForecastExport). The solvency fields
// are on the roads entry only.
interface PvmtForecastEntry {
  resource_type: string;
  baseline: PvmtScenarioResult;
  city_baseline?: PvmtScenarioResult;
  scenarios: PvmtScenarioResult[];
  tipping_point_year?: number;
  break_even_budget?: number;
  current_budget?: number;
  funding_gap?: number;
  modeled_break_even_budget?: number;
  hold_pci_budget?: number;
  hold_pci_budget_cite?: PvmtCitation;
  roads_area?: number;
  initial_pci_source?: string;
  initial_pci_cite?: PvmtCitation;
  funding?: PvmtFunding;
}

// Where a cited figure comes from (export.CitationJSON).
interface PvmtCitation {
  source: string;
  url: string;
  accessed?: string;
}

// What current_budget covers and its sources (export.FundingJSON).
// compare.json carries grade and reported alone.
interface PvmtFunding {
  grade: string;
  scope?: string;
  one_off?: boolean;
  partial?: boolean;
  reported?: boolean;
  caveat?: string;
  years?: number[];
  lines?: (PvmtCitation & { amount: number })[];
}

// One road class of a roads stat (export.StatClassJSON).
interface PvmtStatClass {
  class: string;
  area: number;
  length_m?: number;
}

// One kind of parking (export.ParkingKindJSON).
interface PvmtParkingKind {
  kind: string;
  parking_lot_count: number;
  parking_lot_area: number;
  parking_spaces: number;
}

// What a city's parking is made of (export.ParkingJSON).
interface PvmtParking {
  parking_lot_count: number;
  parking_spaces_tagged: number;
  parking_lot_area_quantiles?: number[];
  kinds: PvmtParkingKind[];
}

// One resource's totals in meta.json (export.StatJSON).
interface PvmtStat {
  resource_type: string;
  color: string;
  area: number;
  parking_spaces?: number;
  length_m?: number;
  unpaved_length_m?: number;
  classes?: PvmtStatClass[];
  parking?: PvmtParking;
}

// Road length by where its width comes from (export.WidthSourceLengthsJSON).
interface PvmtWidthSourceLengths {
  read: number;
  name: number;
  near: number;
  class: number;
  prior: number;
  tags: number;
}

// One width row of meta.json's widths (export.WidthClassJSON).
interface PvmtWidthClass {
  class?: string;
  length_m: number;
  mean_width_m: number;
  mean_tag_width_m: number;
  length_m_by_width_source: PvmtWidthSourceLengths;
  read_count?: number;
  sample_count?: number;
  incidental_count?: number;
  read_quantiles_m?: number[];
  incidental_quantiles_m?: number[];
}

// The width-error estimate (export.WidthUncertaintyJSON).
interface PvmtWidthUncertainty {
  basis: string;
  area_error: number;
  sampling_error?: number;
  area_bias?: number;
}

// Where a city's road widths come from (export.WidthsJSON).
interface PvmtWidths {
  scope: string;
  measured: boolean;
  total: PvmtWidthClass;
  classes: PvmtWidthClass[];
  area_change: number;
  readings?: { reading_count: number; sources: string[]; observed_from_date: string; observed_to_date: string };
  uncertainty?: PvmtWidthUncertainty;
}

// When a city's results were computed and where its layers came from
// (export.SourcesJSON).
interface PvmtSources {
  parts: Array<{ part: string; computed_date: string }>;
  layers?: PvmtSourceLayer[];
}

// One layer a city's results were built from (export.SourceLayerJSON).
interface PvmtSourceLayer {
  layer: string;
  source: string;
  fetched_date?: string;
  feature_count?: number;
}

// One metric's summary over the drawn hexes (export.MetricSummaryJSON).
interface PvmtMetricSummary {
  total?: number;
  min: number;
  median: number;
  max: number;
  point_count?: number;
  point_label?: string;
  outside_point_count?: number;
  points_caveat?: string;
  unreachable_count?: number;
  threshold_s?: number;
  within_threshold_share?: number;
}

// meta.json (export.MetaJSON).
interface PvmtMeta {
  name: string;
  city?: string;
  bbox: [number, number, number, number];
  center: [number, number];
  snapshot_date: string;
  snapshot?: string;
  latest_compute?: boolean;
  counts_unpaved?: boolean;
  stats: PvmtStat[];
  city_area?: number;
  total_paved?: number;
  paved_share?: number;
  city_stats?: PvmtStat[];
  city_total_paved?: number;
  city_paved_share?: number;
  metrics?: Record<string, PvmtMetricSummary>;
  missing_resources?: string[];
  failing_sources?: Record<string, string[]>;
  empty_sources?: Record<string, string[]>;
  settings_toml?: string;
  widths?: PvmtWidths;
  sources?: PvmtSources;
}

// hex-metrics.json (export.HexMetricsJSON).
interface PvmtHexMetricsFile {
  v: number;
  metrics: Record<string, PvmtHexMetric>;
}

// hex-cost-summary.json (export.BuildHexCostSummary): scope -> resource ->
// the year-1 need and the area it covers.
type PvmtHexCostSummary = Partial<Record<'city' | 'all', Record<string, { year1_need: number; area: number }>>>;

// One resource's coverage of a hex (hexgrid.geojson): its area (m²), the
// share of the hex it covers (0..1) and, for parking, its spaces.
interface PvmtHexCoverage {
  area: number;
  share: number;
  spaces?: number;
}

// One hexgrid.geojson feature's properties (export.BuildHexGeoJSONOn): the
// hex id, each scope's coverage per resource ("city" elided as city_same when
// equal to "all"), and k, its city-jurisdiction road decay rate.
interface PvmtHexProps {
  id: string;
  all?: Record<string, PvmtHexCoverage>;
  city?: Record<string, PvmtHexCoverage>;
  city_same?: number;
  k?: number;
}

// hexgrid.geojson (export.BuildHexGeoJSONOn).
interface PvmtHexGrid extends GeoJSON.FeatureCollection<GeoJSON.Polygon | GeoJSON.MultiPolygon, PvmtHexProps> {
  v: number;
  lattice?: { hex_edge_m: number; utm_zone: string; coordinate_decimals: number };
}

// ---- The play board's engine (internal/game) ----------------------------

// The gameInit config (game.Config) game.js builds from the city's seed.
interface PvmtGameConfig {
  hexes: Array<{ id: string; roads_area: number; decay_rate: number }>;
  initial_pci: number;
  cost_tiers: PvmtCostTier[];
  cost_multiplier: number;
  annual_budget: number;
  horizon_years: number;
  endless: boolean;
  treatment_cycle_years: number;
  growth_rate: number;
  excess_inflation: number;
  cohorts: PvmtSeedCohort[];
}

// The engine's state after a call (the game package's stateOut): the HUD
// fields plus the hexes whose band or closed state changed.
interface PvmtGameState {
  year: number;
  treasury: number;
  annual_budget: number;
  network_pci: number;
  deferred_backlog: number;
  status: string;
  loss_reason?: string;
  out_of_funds: boolean;
  total_spend: number;
  treatment_count: number;
  closed_share: number;
  changed: Array<{ id: string; band: number; closed: boolean }>;
}

// compare.json (export.CompareJSON): each city's slice of the four data
// files the Compare and Aggregate tabs read, each field shaped like (a
// subset of) its file.
interface PvmtCompareFile {
  v: number;
  cities: Array<{
    slug: string;
    meta?: PvmtMeta;
    seed?: PvmtForecastSeed;
    scenarios?: PvmtScenarios;
    forecast?: PvmtForecastEntry[];
  }>;
}

// One city's Compare/Aggregate inputs (app.js loadAllCityData), from
// compare.json or the city's own files; null where a file is missing.
interface PvmtCityData {
  slug: string;
  name: string;
  meta: PvmtMeta | null;
  scenarios: PvmtScenarios | null;
  seed: PvmtForecastSeed | null;
  forecast: PvmtForecastEntry[] | null;
}

// The forecast simulator's input (bridge.Input), as app.js sends it to the
// WASM's simulateForecast export.
interface PvmtSimInput {
  area: number;
  initial_pci: number;
  decay_rate: number;
  growth_rate: number;
  horizon_years: number;
  cost_tiers: PvmtCostTier[];
  annual_budget: number;
  strategy: string;
  treatment_cycle_years: number;
  cost_multiplier?: number;
  excess_inflation?: number;
  cohorts?: PvmtSeedCohort[];
  solvency?: boolean;
  scenarios?: boolean;
}

// One entry of the live server's /api/snapshots (server.snapshotJSON): a
// snapshot of the city, and whether the server pinned it.
interface PvmtSnapshotInfo {
  name: string;
  created_at: string;
  config_hash: string;
  served?: boolean;
}
