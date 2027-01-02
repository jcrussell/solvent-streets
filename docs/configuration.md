# Configuration

One `pvmt.toml` drives everything. It lists cities as `[[cities]]` entries.
Each city names its data sources and inherits the top-level settings (grid,
forecast, display, export), any of which it can override. A config can pull
in other configs with `[[include]]`. The smallest config is one city:

```toml
[[cities]]
name = "Alameda, CA"
overpass = true
```

Unknown keys and out-of-range values are rejected at load, with exit code 2
and a message naming the field. `pvmt config show` prints the resolved
config, and `--sources` says where each overridable value came from. Working
configs to copy are in [`examples/`](../examples/README.md).

## Finding the config and resolving values

pvmt looks for `pvmt.toml` in the current directory and then in each parent,
and the first match wins.

A value comes from the first layer that sets it:

1. `--units`, the one flag that overrides a config value.
2. Environment variables.
3. The city's own `[[cities]]` entry.
4. The top-level tables: `[grid]`, `[forecast]`, `[display]`.
5. Built-in defaults.

A per-city `[cities.forecast]` overrides field by field, so set only the
fields that differ.

| Variable | Overrides |
|---|---|
| `PVMT_UNITS` | `[display].units` |
| `PVMT_HEX_EDGE_M` | `hex_edge_m` |
| `PVMT_FORECAST_HORIZON_YEARS` | `[forecast].horizon_years` |
| `PVMT_FORECAST_INITIAL_PCI` | `[forecast].initial_pci` |
| `PVMT_OVERPASS_URL` | `[overpass].url` |
| `PVMT_LOG_LEVEL` | the log level, as `--log-level` (default `warn`). `PVMT_LOG` is accepted too, and `PVMT_LOG_LEVEL` wins when both are set |

An environment value that does not parse or is out of range is ignored with a
`warning:`, and the next layer wins. `PVMT_HEX_EDGE_M` changes computed
results, so it is part of the [config hash](#snapshots-and-the-config-hash).

## Files and directories

| What | Linux | macOS |
|---|---|---|
| Database (`pvmt.db`) | `$XDG_DATA_HOME/pvmt`, default `~/.local/share/pvmt` | `~/Library/Application Support/pvmt/data` |
| HTTP response cache | `$XDG_CACHE_HOME/pvmt/http`, default `~/.cache/pvmt/http` | `~/Library/Caches/pvmt/http` |
| Street-width runs and imagery | `widths/` beside the database | `widths/` beside the database |

Every config on the machine shares one database and one cache. On macOS the
`XDG_*` variables are ignored. pvmt creates both directories owner-only
(0700) and narrows them when it finds them wider. New cache files and a new
database are owner-only too.

`pvmt widths` keeps each run's status table and width files under
`widths/runs/`, and the aerial imagery every run shares under
`widths/tiles/`: about 100 MB for a sampled city and up to a gigabyte for one
read in full.

- Imagery does not go through the HTTP cache, and `pvmt cache prune` does not
  touch it.
- `pvmt widths review` draws its infrared crops from `tiles/` without
  fetching, so keep `tiles/` until a run's cities are reviewed. Only its
  true-color row is fetched.
- A run's directory is the record of what its stored widths were read from.
  Keep it for as long as the widths are stored.

## Cities

A city's `name` is how pvmt finds its boundary, and its slug is derived from
it: `"Berkeley, CA"` becomes `berkeley-ca`, and an accented letter becomes the
plain one. No two cities in a file may share a slug. Without `--city` a command
runs over every city; `--city` picks one by name or slug.

**Data sources.** A city must set at least one road source:

- `overpass = true` fetches roads, parking and sidewalks from OpenStreetMap.
- `arcgis_url` is an ArcGIS FeatureServer of road centerlines. It must be
  `https://` and public, unless the city sets `allow_private_arcgis = true`
  ([address guard](../SECURITY.md#address-guard)).

Set one, not both ([why](#one-road-source-per-city)). Fire stations always
come from OpenStreetMap and census blocks from the Census Bureau's TIGERweb,
whatever these say.

An `arcgis_url` may carry an access token in its query string. pvmt prints
and records the URL with the value of every parameter named like a token,
key, secret, password or signature replaced by `REDACTED`, including on an
exported site's Settings section (under Facts). When TOML escapes spell a token
so that pvmt cannot be sure it caught it, that section shows only the resolved
settings.

**Boundary.** The boundary comes from a Nominatim search for the name. When
Nominatim has no polygon for the city, set `boundary_relation_id` to the
city's OSM `admin_level=8` relation, and the boundary is fetched from
Overpass. Find the id with [Overpass Turbo](https://overpass-turbo.eu/):
`relation["name"="<city>"]["boundary"="administrative"]["admin_level"="8"];out;`.
A relation whose bbox spans more than 5° is rejected as a likely county or
state.

**Census.** `census` defaults to true: `pvmt all` apportions 2020 Census
population onto the city's hexes. Set `census = false` for a city outside the
US, where TIGERweb has no blocks.

### One road source per city

pvmt does not merge two road networks. Two sources rarely draw a street on
the same line, so buffering both counts part of every shared street twice: in
the 14 Alameda County cities, whose county centerlines duplicate OSM's
streets, that came to about 19% more city-maintained road area than OSM
alone.

So compute measures one network per city, chosen from the rows it has
stored. When a city holds OSM roads it uses those and leaves agency rows out,
with a warning that counts them. Agency rows are measured only in a city with
no OSM roads stored. Service routing makes the same choice.

- `overpass = true` alone gives OSM roads, parking and sidewalks.
- `arcgis_url` alone gives agency roads and no parking or sidewalks. ArcGIS
  rows carry no route number, so a state highway in the feed is filed as
  city-maintained.

Compute chooses among stored rows whether or not their source is still
configured. To switch a city's source, remove the setting, run `pvmt gc` to
delete that source's rows (with `--sweep-disabled-sources` when the source is
Overpass), then `pvmt all compute`.

### Tags

`tags` group cities in the city menu and on the site's first page, and drive
the filters:

```toml
[[cities]]
name = "San Jose, CA"
tags = ["Bay Area", "metro:South Bay"]
```

A tag is a `dimension:value` pair or a plain label, and a plain label belongs
to the `group` dimension. A dimension name is a lowercase identifier, and the
value is everything after the first colon.

- `group` builds the menu's sections.
- Every dimension with at least two values can be filtered by, from Explore,
  Totals or a city's pills. A city passes with any of the values picked
  in a dimension, and must pass every dimension. The filters narrow the city
  menu, Explore, Totals and the game, and are recorded in the URL as
  `?tag=dimension:value`, repeated.
- Any tag can be a column on Compare, as `?vs=dimension:value`. With nothing
  picked, Compare sets the city last viewed against its own `group`, `size` and
  `state` tags, leaving out one that fewer than five cities carry.
- A city whose name ends in a comma and a US state, DC or territory postal
  code gets a `state:XX` tag at export. Any other code (`"Toronto, ON"`)
  derives none.
- A city with census population gets a `size:` tag at export for its band:
  `Under 25k`, `25k–100k`, `100k–500k` or `500k+`.
- Four more dimensions say how good the city's data is:
  - `condition:` is `Cited PCI` or `Assumed PCI`, by whether an `initial_pci`
    is set for it.
  - `budget:` is `City budget`, `Partial budget` (one project, or one line of
    the program), `Reported spending` or `No budget`, from `current_budget` and
    `funding`.
  - `published:` is `Published cost` or `No published cost on file`, by
    whether a `hold_pci_budget` is set for it.
  - `widths:` is `Measured widths` or `Estimated widths`, by whether any street
    width was read from imagery. A city whose roads have not been computed has
    neither.

A tag in the config takes precedence over the derived one in its dimension.

## Including other configs (`[[include]]`)

`[[include]]` merges the cities of other configs into this one and tags them
at the include site. It is how
[`examples/all`](../examples/all/pvmt.toml) builds the published site from
the other examples without repeating a city:

```toml
[[include]]
path = "../bay-area-ca/pvmt.toml"   # relative to this file
tags = ["Bay Area"]
```

**Cities merge by slug.** A city reached through several includes appears
once, with the union of their tags. Two different names that slugify alike
are an error. A city the including file declares itself replaces every
included definition's sources and calibration whole; tags are still unioned.

**Calibration merges per field** for every `[forecast]` field: the first
include to set a field wins it, so list the more specific config first.
`hex_edge_m` and `min_hex_area` are taken together, as a pair, from the first
include that sets either, and the city then reads that include's data. Two
includes that set a field to different values print a `warning:` naming the
city, the field, both values and both files.

**What the including file may set.** An included file's calibration is
flattened into per-city values, so the including file may not set top-level
`[grid]` or `[forecast]`: those would silently recalibrate the included
cities. The exceptions are `[forecast].horizon_years` and
`[forecast].excess_inflation` ([Forecast](#forecast)).

**What is not carried over.** Only the loaded file's `[display]`, `[export]`,
`[cache]` and `[overpass]` apply. An included file's `[[services]]` apply to
its own cities only, and the including file's to the cities it declares.

### Config identity (`config_id`)

Cities in the database are keyed by slug and config, so two unrelated configs
that both define "Livermore, CA" keep separate data. The config's key is
`config_id`, which defaults to a hash of the config file's absolute path. Set
it to keep the key stable when the file moves, or across machines sharing a
database:

```toml
config_id = "austin-tx"
```

A city pulled in through `[[include]]` keeps the `config_id` of the file that
declared it. So `examples/all` reads the data each example's own ingest and
compute produce, and an ingest or compute run from `examples/all` writes
into those examples' data. This holds while the including config resolves the
same [compute inputs](#snapshots-and-the-config-hash) for the city. When it
does not, the city reads nothing until it is computed under the including
config, and export's warning names the setting that differs.

Two configs that set the same `config_id` and define the same city share its
row and overwrite each other's data.

**A city whose slug changes starts empty.** Its stored data and snapshots stay
under the old slug, so ingest, compute and snapshot it again:

```
pvmt --city <slug> all ingest && pvmt --city <slug> all compute && pvmt snapshots create <name>
```

Two things change a slug:

- editing the city's `name`;
- upgrading from pvmt 0.7.1 or older, for a name with an accented letter:
  those versions store "La Cañada Flintridge, CA" as
  `la-ca-ada-flintridge-ca`, not `la-canada-flintridge-ca`.

## Snapshots and the config hash

Computed results are stored per city under a hash of just the resolved
settings that change them.

- Every compute updates the city's *latest compute* under its current hash.
  `pvmt forecast` and `pvmt status` read it.
- A *snapshot* is a named, immutable tag over every configured city, like a
  git tag. `pvmt snapshots create <name>` freezes every city's latest compute
  at once, or refuses and freezes nothing.
- Export and serve publish snapshots, so publishing is always a deliberate
  step. Rolling back is deleting the newest snapshot or publishing an older
  one.

By convention a snapshot is named for the month its data was cut (`2026-11`,
then `2026-11.1`). How this is stored is in [database](database.md).

| Changes the hash (recompute the city) | Does not |
|---|---|
| `hex_edge_m`, including `PVMT_HEX_EDGE_M` | comments, whitespace, key order |
| `[[services]].turnout_s`, an explicit `0` too | `[[services]].travel_threshold_s` |
| a facility's `service`, `lat` or `lon` | a facility's `name` |
| `census = false` | `[display]`, `min_hex_area`, `[export]`, `tags`, the city's name |
| a pvmt release whose compute logic changed | every `[forecast]` setting and `PVMT_FORECAST_*` |
| | data sources: `overpass`, `arcgis_url`, `allow_private_arcgis`, `boundary_relation_id` |
| | ingest settings: `[cache]`, `[overpass]`, `PVMT_OVERPASS_URL` |

An explicit default (`hex_edge_m = 100`) hashes the same as leaving it out.
The exception is `turnout_s`, whose default lives in the services registry.

**Forecasts are never stored.** Every reader simulates them from the stored
results under the settings in force, so a forecast edit takes effect on the
next read.

**Stale data is caught at snapshot time, not by the hash.** Editing a data
source changes what the next ingest fetches. Each computed part records the
features and boundary it was computed from, and `snapshots create` refuses
when any city has a part computed from data ingested again since, naming the
compute to rerun
([troubleshooting](troubleshooting.md#snapshots-create-refuses-a-city)).
After a single `pvmt roads compute`, for example, the combined total and the
service coverage still read the old roads, so create asks for
`pvmt all compute`. Importing or removing measured road widths makes the
roads compute and the combined total stale the same way.

**After a hash change** the latest compute under the new hash is empty until
the city is recomputed. The one under the old hash is kept, so reverting the
setting makes it current again without a recompute. A pvmt release that
changes compute logic is the exception: `pvmt gc` drops latest computes from
before it, except the runs a snapshot holds.

**A snapshot never changes.** It keeps the hash, `hex_edge_m`, boundary,
stations and turnout it was created with, and exports exactly as created after
any later ingest or config edit. Export and serve warn when a city's snapshot
was frozen [under other
settings](troubleshooting.md#snapshot-was-created-under-other-settings), and
export refuses when a city [has no
snapshot](troubleshooting.md#city-has-no-snapshot).

## Grid and display

**`hex_edge_m`** is the hex edge in meters, in `[grid]` or per city. The
default is 100 and the minimum 10. Hex count grows with the inverse square of
the edge, so large cities run coarser: the examples range from 60 m to 400 m.

**`min_hex_area`** drops boundary slivers smaller than this many m² from the
map, the stats and the play board, in `[grid]` or per city. The default is
100. It is coupled to the edge: a threshold above a full hex's area
(`3√3/2 · edge²`) drops every hex. A snapshot is drawn at the edge it was
computed at, so export checks the threshold against that edge and warns.

**`[display].units`** is `imperial` (the default) or `metric`. It changes
presentation only.

Leave a key out to get its default: `hex_edge_m = 0`, `min_hex_area = 0` and
`units = ""` are refused.

## HTTP cache (`[cache]`)

**`ttl`** is how long a cached upstream response is served before pvmt asks
again. It is a quoted Go duration (`"24h"`; hours are the largest unit) of at
least `"1m"`. The default is a week.

```toml
[cache]
ttl = "24h"
```

The default is long for two reasons. Overpass and Nominatim send no `ETag` or
`Last-Modified`, so a stale entry is downloaded in full again. And a retry of
a failed city should see the same data as the rest of the run. Shorten it to
pick up OpenStreetMap edits sooner, or pass `--force` to one ingest.

Nothing in the request path removes an entry, and an edited bbox or config
writes new entries beside the old ones, so a long-lived install can reach
several GiB. `pvmt cache prune` reclaims it. The cache cannot be turned
off.

## Overpass endpoint (`[overpass]`)

**`url`** is the Overpass API instance every OpenStreetMap query goes to. The
default is the public `https://overpass-api.de/api/interpreter`.
`PVMT_OVERPASS_URL` overrides it for one run, and applies with no `pvmt.toml`
too. A run against a non-default endpoint prints `overpass endpoint: <host>`.

```toml
[overpass]
url = "https://overpass.private.coffee/api/interpreter"
```

The URL must be `https://`, name its host by DNS name, carry no credentials,
query string or fragment, and end in `/interpreter`. A file value that breaks
these rules fails the load; an env value that does is ignored with a
`warning:`. A non-default endpoint must also resolve to public addresses
([address guard](../SECURITY.md#address-guard)).

Do not put an API key in the URL. An instance that takes its key as a path
segment is not supported: the key would be stored in the cache's metadata,
printed in messages and published in an exported site's Settings section.

**Cached responses are per instance**, keyed on the full URL. A city ingested
from one instance replays from the cache only with that endpoint set. When a
request misses but the cache holds it under another endpoint, the run fetches
it live and warns once, naming that endpoint.

Every instance serves the same OpenStreetMap data, give or take replication
lag, so the endpoint is not part of the config hash.

## Forecast

The forecast models each road class's condition decaying over the horizon,
priced by PCI-banded cost tiers, against the city's budget. What each setting
means is in the [methodology](methodology.md). Every setting except
`horizon_years` and `excess_inflation` goes in `[forecast]` or a city's
`[cities.forecast]`. Those two go in `[forecast]` alone.

| Key | Default | Range | Sets |
|---|---|---|---|
| `initial_pci` | 70 | (0, 100] | the network's average starting condition ([Data sources](methodology.md#data-sources)) |
| `decay_rate` | per class | 0–1 | the annual decay constant of a typical road; every road class scales with it ([Decay model](methodology.md#decay-model)) |
| `growth_rate` | 0 | −0.5–0.5 | linear annual growth of paved area, as a fraction ([Area growth](methodology.md#area-growth)) |
| `horizon_years` | 30 | 1–200 | the forecast horizon, one per config |
| `excess_inflation` | 0.01 | −0.1–0.1 | how much faster than street budgets repair prices rise each year, as a fraction; one per config ([Inflation](methodology.md#inflation)) |
| `cost_tiers` | 3 tiers | PCI 0–101 | treatment cost per m² by PCI band ([Cost model](methodology.md#cost-model)) |
| `cost_multiplier` | 1.0 | 0–5 | a factor on every tier's cost ([Bare construction cost vs. loaded program cost](methodology.md#bare-construction-cost-vs-loaded-program-cost)) |
| `treatment_cycle_years` | 12 | 1–40 | the share of the network treated per year, 1/N ([Treatment cycle](methodology.md#treatment-cycle)) |
| `current_budget` | unset | > 0 | the annual pavement budget in dollars; enables the year the city falls a full round of repairs behind, and the funding gap ([Solvency metrics](methodology.md#solvency-metrics-streetsroads-only)) |
| `hold_pci_budget` | unset | > 0 | the city's own published cost of holding its average PCI, in dollars a year; the hold-steady budget is never below it ([Published upkeep costs](methodology.md#published-upkeep-costs)) |
| `initial_pci_cite` | unset | | where `initial_pci` comes from |
| `hold_pci_budget_cite` | unset | | where `hold_pci_budget` comes from |
| `funding` | unset | | what `current_budget` covers and where it comes from |

Leave a key out to get its default. Writing `0` is refused, except for
`growth_rate` and `excess_inflation`, where `0` is a rate: a per-city `growth_rate = 0` overrides the
top level.

**Cost tiers.** A tier is one `[[forecast.cost_tiers]]` table with `min_pci`,
`max_pci`, `cost_per_sqm` and a `label`. Bands must not overlap. A gap is
allowed: a PCI in the gap is priced on the line between the neighboring bands'
midpoints, as everywhere else, and takes the nearest band's label. Setting tiers
replaces the road defaults entirely. The default tiers are typical
city prices, and with the default cycle the model already comes out above what
most cities publish ([validation](validation.md#eighteen-more-city-reports)),
which is why `cost_multiplier` defaults to 1.0.

**Sources.** `initial_pci_cite`, `hold_pci_budget_cite` and `funding` say
where the three figures come from. The site shows them beside the figures, and
links to them:

```toml
initial_pci = 79
initial_pci_cite = {source = "2024 pavement report", url = "https://example.com/pci", accessed = "2026-06-28"}
hold_pci_budget = 6200000
hold_pci_budget_cite = {source = "2024 pavement report", url = "https://example.com/pci", accessed = "2026-06-28"}
current_budget = 4800000
funding.scope = "pavement"
funding.years = [2024, 2027]
funding.lines = [
  {source = "Annual resurfacing", amount = 4000000, url = "https://example.com/cip", accessed = "2026-06-28"},
  {source = "Annual slurry seal", amount = 800000, url = "https://example.com/cip", accessed = "2026-06-28"},
]
```

- `scope` is what the source's figure pays for: `pavement`, `streets`
  (bundled with sidewalks or curbs) or `highways` (all road spending).
- `one_off = true` marks one project's or one year's estimate, and
  `partial = true` one line of a larger pavement program.
- `reported = true` marks an average of what the city reported spending, from
  a standard government report, rather than a budget it set.
- `years` is one fiscal year, or a first and last.
- `lines` are dollars a year and must add up to `current_budget`.
- `accessed` is the day the source was read, and may be left out.

A source belongs to the figure beside it. A city that sets its own
`current_budget`, `initial_pci` or `hold_pci_budget` does not take the top
level's source for it.
The scope and the three marks set the budget's grade
([Solvency Score](methodology.md#solvency-score)).

**One outlook per config.** Every city in a config, and so every city side by
side on Compare and Totals, is forecast over the same years and the same price
gap. A `horizon_years` or `excess_inflation` inside `[cities.forecast]` fails
to load, and an included file must resolve to the same values as the file that
includes it.

The browser forecast checks the exported settings against these same ranges,
so a config that loads exports a site whose forecast runs.

## Services (`[[services]]`, `[[cities.facilities]]`)

`pvmt services` computes how long a public service takes to reach each hex
over the road network
([methodology](methodology.md#service-coverage-fire-response)). `fire` is the
one registered service.

```toml
[[services]]
name = "fire"
turnout_s = 90            # added to every travel time; default 80
travel_threshold_s = 300  # travel time that counts as covered; default 240

[[cities]]
name = "Livermore, CA"
overpass = true

  [[cities.facilities]]   # a station OpenStreetMap is missing
  service = "fire"
  name = "Station 10"
  lat = 37.6819
  lon = -121.7680
```

- `[[services]]` overrides only the fields it sets, and an explicit `0`
  counts as set.
- A hand-placed facility is routed from exactly like a mapped one.
- Coverage routes over the ingested roads, so it needs a roads ingest but not
  a roads compute.
- In `pvmt all compute`, a city with no stations is skipped quietly, and any
  other service failure is a warning.

## Export and hosting

The `[export]` settings apply to `pvmt serve` as well as `pvmt export`.

**`title`** names a site's cities taken together (`"US College Towns"`): the
heading of its first page, which is "Solvent Streets" when unset. A single-city
site has no use for it. Every site is called Solvent Streets, whatever its
title.

**`default_city`** is the city a site of many features on its first page, by
name or slug (`"San Jose, CA"` or `"san-jose-ca"`). The pages about no one city
(Explore, Compare, Totals and About) lead back to it when the reader has not
yet opened another. It may be a city an `[[include]]` brings in, and one the
config does not have is an error. Unset, it is the first city in the menu.

**`site_url`** is the address the exported site is published at
(`"https://example.org/streets/"`). With it, each page names its full address
to search engines and link previews, the site has a `sitemap.xml`, and the 404
page links to the first page. Unset, those are left out, and everything else
works the same at any address. `pvmt serve` ignores it, as does an export of
one city from a config of many.

**`coordinate_decimals`** is the precision of emitted GeoJSON. The default is
5, about 1 m, and the range 1–15; `0` means the default.

**`boundary_simplify_m`** is the simplification tolerance, in meters, for the
drawn city outline only. The default is 10, a negative value disables it, and
the maximum is 1000. Hex clipping and every area figure use the full stored
boundary, so at high zoom a clipped hex can overhang the drawn outline by up
to the tolerance. A simplified ring is not guaranteed to be a valid polygon,
which matters only to a consumer that fills `boundary.geojson`.

**The export manifest.** Every export lists the files it writes in
`.pvmt-export` at the site root, which is what `--clean` removes. It is plain
text: the line `pvmt export manifest v1`, then `state: complete` or
`state: in-progress`, then one path per line relative to the site root. An
in-progress manifest still lists its files, so `--clean` recovers a failed
export. Run one export into a directory at a time.

**Caching.** `pvmt serve` pins its snapshots at startup and sends
`Cache-Control: public, max-age=300`, so restart it to pick up a new
snapshot. `pvmt export` writes plain files, so caching is whatever the host
applies. After re-publishing, purge the CDN if the new build has to show
immediately.
