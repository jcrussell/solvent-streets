// Ambient declarations for the globals the pages provide to app.js / game.js
// before those scripts run: the maplibre + Chart.js CDN bundles, the Go WASM
// runtime from wasm_exec.js, and the window.PVMT_CONFIG payload injected by the
// template (see TemplateData.IndexConfigJSON / GameConfigJSON in
// internal/export/meta.go). The CDN surfaces are `any` so tsc --checkJs focuses
// on the extracted code's own correctness, not on modeling third-party APIs we
// don't control; the boundaries we DO own (PVMT_CONFIG shape, the Go WASM
// exports) are typed so their call sites get checked.

declare const maplibregl: any;
declare const Chart: any;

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
// payload. Shape is the union of IndexConfigJSON (index.html) and GameConfigJSON
// (play.html); a given page only populates its own subset, so page-specific
// fields are optional. forecast_seed/layer_colors are opaque json.RawMessage
// blobs consumed loosely (forecast_seed is even reassigned from fetched JSON), so
// they stay `any` — typing them fully is high effort, low payoff under checkJs.
// One city as both pages' PVMT_CONFIG.cities carries it (CityInfo in
// meta.go). bbox/center are present on every emitted entry; they are optional
// here only so selectors.js can also take hand-built test cities.
interface PvmtCity {
  slug: string;
  name: string;
  bbox?: [number, number, number, number]; // [west, south, east, north]
  center?: [number, number]; // [lon, lat]
  tags?: string[];
}

// One tag dimension (default "group" first), each value carrying the full tag
// string a city's tags contain plus its display label (jsTagDimension).
interface PvmtTagDimension {
  name: string;
  label: string;
  values: Array<{ tag: string; label: string }>;
}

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
  derive?: { op: string; prop: string; max?: number };
  threshold_s?: number;
  values?: Record<string, number>;
  refs?: Record<string, number>;
  points?: Array<{ id: string; name: string; position: [number, number]; source: string }>; // position is [lon, lat]
}

// window.PvmtSelectors, assigned by selectors.js (loaded before the page
// script); the shared tag-filter + city-select logic both pages call.
interface PvmtSelectorsAPI {
  normalizeTag(tag: string): string;
  parseTags(params: URLSearchParams, dims: PvmtTagDimension[] | undefined): Record<string, string>;
  urlTags(selected: Record<string, string>, dims: PvmtTagDimension[] | undefined): string[];
  matches(cityTags: string[] | undefined, selected: Record<string, string>): boolean;
  filtersShowing(city: { tags?: string[] } | null | undefined, selected: Record<string, string>): Record<string, string>;
  filterCities<T extends { tags?: string[] }>(cities: T[], selected: Record<string, string>): T[];
  readFilters(root?: ParentNode): Record<string, string>;
  writeFilters(selected: Record<string, string>, root?: ParentNode): void;
  sameFilters(a: Record<string, string>, b: Record<string, string>): boolean;
  rebuildCitySelect(sel: HTMLSelectElement, cities: PvmtCity[], dims: PvmtTagDimension[] | undefined, selected: Record<string, string>, prefer?: string): string;
  byName(a: PvmtCity, b: PvmtCity): number;
  linkQuery(city: string | null, selected: Record<string, string>, dims: PvmtTagDimension[] | undefined): string;
}
declare const PvmtSelectors: PvmtSelectorsAPI;

// window.PvmtCommon, assigned by common.js (loaded before the page script):
// the money formatter, error banner, JSON fetch and WASM plumbing both pages
// share.
interface PvmtCommonAPI {
  fmtNum(n: number): string;
  fmtNum1(n: number): string;
  pct1(f: number): string;
  share(f: number): string;
  compact(n: number, scale?: 'count' | 'money'): string;
  fmtMoney(n: number | null | undefined, opts?: { full?: boolean }): string;
  shownPCI(pci: number): number;
  markPressed(buttons: Iterable<HTMLElement>, isOn: (b: HTMLElement) => boolean): void;
  cityPrefix(slug: string): string;
  slugOfPrefix(prefix: string): string;
  dataURL(prefix: string, file: string, snapshot?: string): string;
  eachPolygon(features: any[] | null | undefined, fn: (rings: number[][][]) => void): void;
  ringsBounds(rings: Iterable<number[][]>): [[number, number], [number, number]] | null;
  fitPadding(mapEl: Element | null, overlayEls: (Element | null)[]): { top: number; right: number; bottom: number; left: number };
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
  osmStyle(): any;
  storageGet(key: string): string | null;
  storageSet(key: string, value: string): void;
  loadWasm(): Promise<void>;
  roadsForecast(forecast: any): any;
  citedBudget(forecast: any): number;
  hexgridReadable(hexgrid: any, label: string): boolean;
  hexScope(props: any, scope: string): any;
}
declare const PvmtCommon: PvmtCommonAPI;

interface PvmtConfig {
  center: [number, number];
  cities?: PvmtCity[];
  tag_dimensions?: PvmtTagDimension[];
  layer_colors?: any;
  hex_metrics?: PvmtHexMetric[];
  unit_system?: string;
  data_prefix?: string;
  map_href?: string;
  band_count?: number;
  hexgrid_version: number; // the hexgrid.geojson "v" both pages read (export.HexGridFileVersion)
  hex_metrics_version?: number; // index page only: the hex-metrics.json "v" (export.HexMetricsFileVersion)
  compare_version?: number; // index page only: the compare.json "v" (export.CompareFileVersion)
  forecast_seed?: any; // index page only: the play board fetches its city's seed
  // index page only: the Data tab's parking view (export.parkingPageConfig)
  parking?: { space_m2: number; kinds: { label: string; kinds: string[] }[] };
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

interface Window {
  PVMT_CONFIG: PvmtConfig;
  PvmtSelectors: PvmtSelectorsAPI;
  PvmtCommon: PvmtCommonAPI;
  // Test seam for the play page's navigation (see game.js navigateTo).
  __pvmtNavigate?: (u: URL) => void;
  _map?: any; // debug/resize handle to the live maplibre Map (app.js sets window._map = map)
  simulateForecast?: WasmFn;
  gameInit?: WasmFn;
  gameTick?: WasmFn;
  gameTreatBatch?: WasmFn;
  gameProjectInsolvency?: WasmFn;
}
