# JSON conventions

Every JSON document pvmt emits shares one vocabulary, so a key reads the same
everywhere: CLI `--json` output, the HTTP API, the exported site files,
`window.PVMT_CONFIG`, and the game and WASM payloads. These rules are
normative. `TestJSONTagsSnakeCase` and `TestJSONFields_SnakeCase` enforce the
naming, and the metric catalog (`internal/metric`) enforces it for metric
keys when one is declared.

## Names

- Keys are `snake_case`, and so are enumerated values (`not_computed`).
- A value has one name across every surface. The one exception is a metric
  key's unit suffix (see Values).
- A plural noun is a collection. An integer count of entities ends in
  `_count`. A quantity in a unit keeps its noun (`parking_spaces`).
- A city is named by its slug. An object that is a city holds it as `slug`;
  an object that belongs to a city holds it as `city`. The display name is
  `name`.
- Elsewhere `name` is an identifier and `label` its display form: a scenario,
  a snapshot, a tag dimension, a cost tier.
- `resource_type` is a pavement resource (`roads`, `parking`, `sidewalks`).
  `layer` is any stored input, so it also takes `boundary`, each service's
  stations, `routing_roads` and `census_blocks`. These are public names
  (`resource.Type.PublicName`); the database keeps its own hyphenated ids.
- `class` is the class compute files pavement under: a road's highway class
  (`residential` for anything that is not a highway class of its own), or
  the resource itself for parking and sidewalks, which have one. `kind` is
  pvmt's kind of parking (`multi_story`, `unspecified`). An OSM value is
  never renamed into either: it stays in the feature's `tags` object,
  spelled as OSM spells it (`highway`, `parking=multi-storey`).

## Values

- Units are canonical, and the UI converts for display:
  - areas in m² and money in dollars, with no unit suffix;
  - lengths in meters, suffixed `_m`;
  - durations in seconds, suffixed `_s`;
  - rates carry their unit (`cost_per_sqm`).
- A metric key carries no unit suffix except a duration's `_s`: the catalog
  holds its unit and refuses a `_m`. So a width is `mean_width` as a metric
  key and `mean_width_m` in `meta.json`'s `widths`.
- Proportions are fractions in 0..1. A part-of-whole proportion ends in
  `_share`. Signed ratios (`funding_gap`, `relative_change`) keep plain
  names.
- Timestamps end in `_at` and are RFC3339 UTC at second precision. Calendar
  dates end in `_date`.
- Positions are `[lon, lat]`, and extents are `bbox: [west, south, east,
  north]` (GeoJSON order). The Go internals use Overpass's `[south, west,
  north, east]`; the exporter reorders.
- A value that does not apply is omitted, never `null` or a 0 sentinel.

## Scope

Scope values are `"city"` (city-maintained) and `"all"` (every jurisdiction).
A value per scope is an object keyed by scope, or a pair of keys where the
bare one is `all` and the `city_` one is city-maintained (`baseline` and
`city_baseline`). The prefix means a scope only beside a bare partner:
`city_area` (the boundary's land area) and `city_count` are not scoped
values.

## Versions and errors

- A versioned data file carries its format version as `v`. The page config
  names the version the page reads, and `pvmt check-site` fails a file at
  another.
- An error is `{"error": "<message>"}`, from the `pvmt serve` `/api/`
  endpoints and from every WASM export. The `/data/` files keep plain-text
  errors, like the static host they stand in for.

## Exempt

Upstream formats, HTTP cache entries, `pvmt.toml` keys,
`pkg/cmd/validate/reference.json`, the deliberately short per-hex keys in
`hexgrid.geojson`, and the `values` and `refs` arrays of `hex-metrics.json`,
which align with the file's one `ids` list and hold `null` for a hex the
metric has nothing for. Its `unreachable` arrays hold positions in `ids`.

## CLI flags

A command that prints rows takes `--json <field,...>`
(`cmdutil.AddJSONFlags`) and prints an array of row objects. A command that
prints one document takes a bare `--json` (`cmdutil.AddDocumentJSONFlags`).
In a document a total has a key of its own (`widths.total` beside
`widths.classes`). In rows, which are long form, a total is a row of its own
whose class or kind is `"total"`, so summing rows of one metric across a
class needs `select(.class != "total")`.
`--jq` and `--template` need `--json` and see exactly what it prints: `--jq`
runs once over the whole output, and `--template` once per row or once over
the document.
