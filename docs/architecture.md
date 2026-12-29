# Architecture

`pvmt` is a pipeline with a database in the middle.

- **Ingest** fetches each configured city's features from upstream services
  and stores them.
- **Compute** projects them onto a hex grid. Each producer stores its results
  as an immutable *run* in the city's *latest compute*.
- **`pvmt snapshots create <name>`** freezes every city's latest compute into
  one named *snapshot*.
- **Export and serve** publish each city from a snapshot; serve falls back
  to the latest compute for a city with none. `pvmt forecast` reads the
  latest compute, or a snapshot with `--snapshot`.

Every reader simulates the forecast when it runs, so nothing forecast-related
is stored.

```mermaid
flowchart LR
    Upstreams["Nominatim, Overpass, ArcGIS, TIGERweb"] -- ingest --> Features[(features)]
    Features -- "widths measure, import" --> Attributes[(feature_attributes)]
    Features & Attributes -- compute --> Latest[(latest compute)]
    Latest -- "snapshots create" --> Snap[(snapshot)]
    Snap --> Publish["export, serve"]
    Latest -. "no snapshot" .-> Publish
    Latest & Snap --> Forecast["forecast"]
```

This page says how each stage is built and why. Related pages:

- [database](database.md): the storage model, runs, snapshots, the config hash.
- [json](json.md): the vocabulary every JSON document shares.
- [methodology](methodology.md): what the models mean.
- [configuration](configuration.md): every setting.

## Commands and the Factory

Commands follow the `gh` CLI's shape: an Options struct, a constructor and a
`Run` function. Each receives a `*cmdutil.Factory`, and tests swap in a `runF`
to capture the options. The Factory's accessors are lazy (`sync.OnceValues`),
so a command pays only for what it touches: `--version` opens no config and
no database. `IOStreams`, `Prompter` and `Logger` are the eager exceptions,
because they are cheap to build.

The root command wraps the `CurrentCity` and `UnitSystem` accessors with
`--city` and `--units`, so a flag beats config when the accessor is first
read. Multi-city commands iterate with `cmdutil.ForEachCity`, which builds a
city-scoped Factory per city.

`UncachedHttpClient` is `HttpClient` without the disk cache and with a longer
wait for response headers. It keeps the same dialer and redirect rules, so the
[address guard](../SECURITY.md#address-guard) still applies. `pvmt widths`
uses it for aerial imagery: an imagery export takes tens of seconds, and a
run's tile cache already keeps each tile once.

## Ingest

Ingest resolves a city's boundary, then fetches each layer over the boundary's
bbox. Its requests go through an HTTP client with a disk cache.

- A large Overpass query splits into quadrants, up to depth 3, and features
  are deduplicated at the seams.
- Fire stations and census blocks each come from one fixed upstream, whatever
  the city's road source (`resource.OwnSourced`). `pvmt gc`'s stale-source
  sweep covers only the pavement types in `resource.All`, so an own-sourced
  type needs no special case.
- A facility ingest also fetches its *companion*, the routing roads (OSM only,
  never in `resource.All`). Both are fetched over the boundary bbox padded by
  `resource.ServiceAreaPadM`, so a station across the city line exists and the
  graph reaches it. Pavement stays unpadded, so its feature counts are those
  of the boundary bbox.
- For a city whose roads come from Overpass, the routing roads are only the
  ring outside the boundary bbox (one Overpass difference query): every road
  touching the bbox is already in the city's own roads, which the graph joins
  by way id.

### City boundary and water strip

Every ingest step starts from the city boundary: the stored one, or a fresh
one fetched from `boundary_relation_id` via Overpass or by name from
Nominatim. Open water is subtracted so that the paved share compares land
with land. The city's roads are the evidence of where the land is, so a fresh
boundary (`fetchBoundary`, `pkg/cmd/ingest`) is resolved in one pass that
saves nothing until it ends:

1. Fetch the unstripped boundary. Its bbox holds every boundary the strip can
   produce.
2. Fetch the roads over that bbox and take their land probes
   (`ingest.RoadLandProbes`): each road's middle vertex inside the unstripped
   boundary, at most one per 0.001° cell, leaving out bridges, tunnels, piers
   and fords. The probes come from OSM roads whenever the city uses Overpass,
   and from ArcGIS only when it is the sole source, because ArcGIS
   centerlines carry no bridge tags. With fewer than 30 such roads the probes
   are the boundary's interior points, one per sub-polygon.
3. Fetch the OSM water (`natural=water`, and `natural=coastline` closed along
   the bbox). Drop every candidate that holds more probes than a small
   allowance, since it covers the city's streets, and subtract the rest. The
   water is clipped to the bbox before the subtract, so a Great Lake costs no
   more than a pond.
4. Check the result against the same roads (`chooseBoundary`): a strip that
   leaves too few of them inside is replaced by its complement, or else by
   the unstripped boundary.
5. Save the boundary, then the roads that touch its bbox. Those are the rows
   a fetch over that bbox stores, so the roads step reuses them, and the
   routing roads' ring still excludes exactly the city's own roads.

Two details of step 3:

- Coastlines are judged as faces (`coastlineFaces`). Every open coastline
  cuts the bbox along itself, so each landmass and each body of water is its
  own face, and a face holding more probes than the allowance is land. An
  island's closed coastline is a hole in the face around it, so an island
  city is cut to its islands. A water face with a few piers' roads beside a
  land face holding thousands is the one exception, and it warns.
- A lake or river may be far larger than the city. A way or relation covering
  most of the bbox is rejected only with the interior-point fallback, which
  is too sparse to catch a mis-tagged giant polygon.

A failed roads or water fetch saves nothing, so the next ingest retries. For
a city that uses Overpass, a failed Overpass roads fetch counts as failed
even when ArcGIS answered. `--rebuild-boundary` replays the pass through the
HTTP cache; where an earlier strip shrank the bbox, its first replay fetches
the roads upstream.

### HTTP cache

Upstream responses are cached on disk and served for `[cache] ttl`
([configuration](configuration.md#http-cache-cache)).

- The key folds in the method, the full URL and the body, so Overpass POSTs
  are cached and each Overpass endpoint has entries of its own. The default
  endpoint's URL is a pinned constant so its entries keep matching.
- A `200` over the 100 MiB response cap is not cached. A `.toolarge` marker
  records it for the TTL, and the request then fails at once without asking
  upstream, so an Overpass fetch splits straight to its quadrants, which are
  cached. `--force` ignores the marker.
- There is no online eviction: a directory scan in front of every request
  would cost more than it saves. Eviction is `pvmt cache prune`, a command
  group of its own rather than part of `pvmt gc`, because reclaiming disk
  must not depend on the config or the database.
- An entry's age is the newer of its body and `.meta` files, because a 304
  revalidation rewrites only the `.meta`.

### Overpass header deadline

Overpass sends response headers only once a query has run, which can take up
to the query's server-side timeout. So Overpass alone gets a header deadline
just above that (`ingest.OverpassHeaderTimeout`), and a slow query is waited
out rather than cut off and retried. Other upstreams keep a short deadline, so
a dead server fails fast. The factory picks the transport by host, resolved
once per process (`cmdutil.Factory.OverpassURL`). A non-default endpoint
passes the address guard there, before the first fetch.

## Geometry

All area math happens in projected meters, never in degrees. Each city is
projected to the UTM zone of its bbox center. Hex polygons are projected back
to WGS84 only for output.

A road centerline is buffered by a curb-to-curb width, and a sidewalk by a
width from its tags ([Road widths](methodology.md#road-widths)). Parking lots
are already polygons. The `width` of an ArcGIS row (agency feet) and of a
MassGIS-import way (a right-of-way width) is ignored
(`resource.withoutAgencyWidth`).

Buffered geometries go into an R-tree. The city is tiled with flat-top hexes
of the configured edge and clipped to the city boundary. For each hex, the
parking lots or sidewalks it touches are unioned and clipped to it, which
gives its paved area and the paved share of the hex. Roads are first cut to
the ones compute measures (`resource.MeasuredFeatures`), less the unpaved ones
(`resource.AtSurface`), then split by class
and owner (`geo.ComputeHexPartition`), so that each square meter counts once
([the rule](methodology.md#road-classes-and-owners)).

A stored boundary whose holes or parts overlap is repaired first
(`geo.PrepareBoundary`). A shape whose overlay fails in some hex is rebuilt
and tried again. One that still cannot be measured fails the city's compute,
naming the hex and the feature, and stores nothing: leaving it out would
understate the city's pavement with no sign of it. Export draws the grid
without such hexes (`ClipHexesPartial`), since an old snapshot cannot be
recomputed.

Geometry is pure Go, `peterstace/simplefeatures`. Several of its constructors
have non-obvious signatures (`NewLineString` returns one value,
`Envelope.MinMaxXYs()` returns `(XY, XY, bool)`), so copy the existing
`internal/geo/` call sites rather than guessing.

### Measured widths

How widths are measured, and how well that has been checked, is in
[widths](widths.md). This section covers how the code stores and uses them.

Measuring is its own command group, `pvmt widths` (`pkg/cmd/widths` over
`internal/streetwidth`), and no part of ingest or compute. A run is a
directory under the data directory and can be stopped and resumed: a finished
city is skipped. A run picks the city's own streets with the classifier
compute uses (`filter.ClassifyJurisdiction`), reads their curbs with a forest
embedded in the binary, and writes a width file per city. It records the
roads input's digest so a later review can tell whether the roads changed.
Import matches by road id, and holds a city whose streets are not stored
roads.

Nothing reaches the database until `pvmt widths import` stores the file as
[feature attributes](database.md#feature-attributes) under the key `width`:
one row per measured road, and for a sampled road the meters of street the
reading stands for (`represents`). Compute reads only the attributes
`db.ProducerAttributes` names, so it never reads one without recording its
digest.

The roads compute and the combined pass give every road a width before
buffering (`resource.ResolveWidths`): its own reading, else a fill from other
readings, else the width its tags imply ([the
order](methodology.md#road-widths)). The fill runs at compute and is never
stored. OSM way ids change when a city is ingested again, so a road that lost
its reading must be filled at compute time whatever was stored, and one
mechanism is easier to keep right than two. The order, its constants and the
cross-city means (`widthPrior`) are compute logic, covered by
`config.ComputeEpoch`.

#### What compute stores about widths

Readings are not snapshotted, so the roads compute stores what a snapshot must
still be able to show, as city metrics under both roads subjects, for the
total and each class: road length, the mean width roads are buffered to, the
mean their tags alone imply, the length under each [fill
step](methodology.md#road-widths), and counts and percentiles of the readings.
The keys are in the metric catalog (`internal/metric`).

- Stored roads cover the city's bbox while stored areas are clipped to its
  boundary. So the summary counts each road by its length inside the boundary
  (`geo.Boundary.LengthsInside`) and weights its width by that length. A
  class's area is then about its length times its mean width. A road's
  reading counts once however little of the road is inside.
- The fill takes its means over every stored road, and the summary counts
  paved roads inside the boundary. At a city's edge, or where a street is
  unpaved, the two are not quite the same readings.
- Readings beside a sample (`resource.WidthSampleGroups`) take no part in a
  class mean and are summarized apart.
- A percentile is the narrowest width that, with the narrower ones, carries
  that share of the weight. It is always a width some street has, and a stub
  of a street cannot move it.

Per hex, the roads compute stores the mean buffered width and the share of
road length whose width is local (the road's own reading, or fill steps 1 and
2). A road's length is spread over the hexes its buffered polygon overlaps
(`geo.ComputeHexWeightedSharesN`). A city with no locally measured road stores
no share, so it offers no such coloring rather than one of zeros.

The export writes the city summary into `meta.json` as `widths`:

- `area_change` is road length times the difference of the two mean widths.
  It is an approximation, because it counts junction overlaps that the stored
  areas count once.
- `uncertainty` is how far the city's road area may be off, chosen by how the
  widths were arrived at: every street measured, a sample of 90 streets or
  more, or other cities' means. The figures are the ones
  [widths](widths.md) reports, kept in one block of
  `internal/export/widths.go`. They are spreads against agents'
  readings of the same imagery, not against surveyed widths. A city that fits
  none of the three kinds has no `uncertainty`.
- The readings' sources and imagery dates are included only when
  `pvmt serve` shows a latest compute, and only while its roads run read the
  readings stored now. A snapshot's readings may have been replaced.

## Per-hex metrics

Every per-hex value is a row of `hex_metrics` and every city-wide one a row of
`city_metrics`: a metric, the subject it is measured over, and the value ([how
they are keyed](database.md#tables)). Every metric key, stored or derived, is
declared once in the metric catalog (`internal/metric`) with its unit, level
and meaning. Registration enforces the [JSON naming rules](json.md), and the
save functions refuse a key the catalog does not store at that level. A key is
the measure's name everywhere: the database, the site's data files, `?metric=`
and `pvmt snapshots diff`.

`internal/hexmetric` is presentation only. A Spec names a catalog key and
adds the label, format, color scale and, for a derived metric, how the
dashboard computes it. The dashboard paints every coloring from that
registry, so a new coloring is a registry entry, plus a producer if it needs
stored data, and no client code.

Stored metrics ship in `hex-metrics.json`, which lists the hex ids once and
gives each metric arrays aligned with them. The pavement keys are stored per
hex too, but are registered as derived colorings: the exporter folds coverage
and parking spaces into `hexgrid.geojson`, and the dashboard derives their
colorings from there. The road width colorings are stored under the roads
subjects, and the exporter publishes the first that has rows: the city's own
roads, else every owner's. Every other per-hex metric has subject `""`.

**Producers.** Pavement coverage is metric keys over a resource subject
(`roads`, `roads:city`, ...). Fire response (`internal/services`) routes from
fire stations over a graph built from the stored roads. Population
(`internal/population`) apportions Census blocks onto hexes by area. Two
rules hold for all of them:

- No producer reads another producer's stored results.
- The metric producers resolve, through `compute.LoadMetricTarget`, the same
  projection and clipped grid the pavement passes use, so hex ids line up.

**Clipping.** Area is clipped to the boundary hex by hex, and road and
sidewalk length are the length inside the boundary. A figure that describes
whole features cannot be clipped, so it counts a feature when its center lies
inside the boundary: the count and size spread of parking lots.

**Unreachable hexes.** A hex on the road network that no station reaches gets
a row under subject `unreachable` instead of a time. The exporter counts
those rows against the within-threshold share, and `hex-metrics.json` lists
them under the metric's `unreachable`, apart from its values, so the share of
a selected region counts them too.

**Decay rate per hex.** The roads compute stores each city road hex's blend
of its road classes' decay rates, weighted by in-hex class area, at no
`decay_rate` override. The exporter scales it by the override (every class
scales linearly, so the blend does too) and writes it as the hex's `k` in
`hexgrid.geojson`, which is where the Play board reads its hexes. Export
never reads road features.

**The drawn grid.** `hexgrid.geojson` carries every hex the export draws,
pavement or not, so a stored metric can paint a hex with no pavement. The
drawn grid is not quite the computed one: the export drops edge and shoreline
slivers below `min_hex_area`, a presentation setting, so pavement totals stay
whole while the map shows no misleading sliver. `hex-metrics.json` and the
per-metric summaries in `meta.json` cover exactly the drawn hexes
(`export.DrawnGrid`), so the stats panel counts only what the map can paint.
The drawn grid encodes each hex's geometry once, and both the features and
the drawn id set come from that, so they cannot disagree.

A hex the clip left whole (`geo.Hex.IsWhole`), most of a city's, ships no
`geometry`. The page rebuilds it from the column and row in its id and the
file's `lattice` (hex edge, UTM zone, coordinate decimals) with a port of the
exporter's inverse UTM (`PvmtCommon.fillHexGeometry`), to the same rounded
coordinates. A reader that wants plain GeoJSON has to do the same.

The clip (`geo.Boundary.ClipHexes`) cuts each straddling hex against a
quadtree piece of the boundary rather than all of it. That takes under a
second where clipping against the whole boundary takes tens of seconds
(Charlotte's boundary has 57,000 vertices) or minutes (Jacksonville's has
211,000).

## Site colors

The colors on the charts and the map come in chart families, each with its
own color scheme. A family keeps its colors on every page it appears on; a
color need not mean the same thing in two families that never share a tab.
Three rules hold across them:

- Green, amber and red mean good to bad and nothing else, anywhere.
- A resource is always its own color wherever resources are shown.
- Within one tab no color means two things.

The colors are theme tokens in `internal/export/templates/common.css`.
Every color scheme has a light and a dark value: each token has a dark entry,
written out even where it equals the light one. The map's basemap and the
Play board are light in both themes, so most of what is drawn on them keeps
its light value. The page script reads the tokens and holds no color of its
own. The resource colors are the exception for now: they come from Go
(`export.ResourceColors`) and have no dark value (solvent-streets-no9z).

| Chart family | Colors |
|---|---|
| Which resource | gray, blue, amber |
| Good to bad: condition, cost tier, target met | green, amber, red |
| Which scenario | neutral for the do-nothing baseline, two blues, a purple for the dashed what-if |
| One series, or the one picked out among many | violet against a muted gray |
| Which column on Compare | six hues, none close to a good-to-bad color |
| Ordered classes | one violet, light to dark |
| How much (the map), and condition on the Play board | yellow to brown |
| Strength of evidence, and now against later on Compare | one gray, light to dark |

A scenario's color follows what the scenario is, not its place in a list. Hue
tells apart six things at most, and past four each is named beside its mark as
well. That is why Compare stops at six columns. A column keeps its color as
others come and go.

The scenario lines are blue because Forecast's Money and Materials chart no
resource. The series color is violet because Data and Totals do,
and parking is blue there.

One overlap is known: sidewalks and a fair condition are the same amber. They
never share a tab.

The Play board paints six condition bands, worst darkest, with the map's
ramp rather than green to red: six steps of one order need a ramp that runs
one way in lightness, which a green, amber and red ramp cannot do and still
read with a red-green deficiency. A road closed to gravel is a gray of its
own (`--play-gravel`).

`internal/export/templates/__tests__/palette.test.mjs` checks that every
token has a dark value and measures the groups in both themes: colors of a
group are told apart with and without a color vision deficiency, no scenario
or series color passes for a condition, no series color for a resource, and
each ramp runs one way in lightness. A new or
changed token has to pass it, and so do the Play board's colors, as the
page paints them.

## Design decisions

**Metric internals.** Areas are stored in square meters and money in dollars.
`--units` and `[display].units` change presentation only.

**Embedded WASM.** The forecast runs in the browser as the same Go forecast
code compiled to WASM (`cmd/wasm/pvmt`), so the site and the CLI run one
model. The binary embeds it from `internal/export/wasm/`, whose only tracked
file is a README, so a build without the generated WASM still compiles. That
keeps `go install` working, at the cost of the commands that ship the
forecast ([building](../CONTRIBUTING.md#build-test-lint)).

**Page addresses.** A page's path says what it is about, and its query how it
is viewed. A city has `/cities/<slug>/` and its game `/cities/<slug>/play/`; a
site of many cities adds a first page listing them, `/explore/`, `/compare/`,
`/totals/` and `/about/`, and a one-city site has just `/` and `/play/`
(`internal/export/layout.go`). The city's tabs are `?tab=`, next to the
filters, scope, budget and model settings, so they switch in place; another
city or a page about them all is an ordinary page load. Each page is a folder
holding an `index.html`, addressed with a trailing slash. `pvmt serve` answers
the same addresses, and every link is relative to the page (`TemplateData.Root`
and `PVMT_CONFIG.root`), so a site works at any mount point.

**One writer of pages.** `export.Site` renders every page for both `pvmt
export` and `pvmt serve`; they differ only in where the city's documents come
from. What a page says of its city before any script runs is written in Go: its
title and preview (`internal/export/page.go`), and the headline with its notes
on where each figure comes from (`internal/export/headline.go`). The page
script adds only what the reader's settings change, in elements of its own, and
never rewrites that text. A page about no one city is an entry in
`export.SitePages`; a file of city data is one in `export.CityFiles`.

**Asset URLs.** The pages load their scripts, the vendored libraries and the
WASM by a URL that carries a hash of the file's bytes (`app.js?v=3f2a…`,
`export.Assets.URL`), so a deploy cannot pair a new page with a browser's
cached old copy. The files keep their bare names on disk: `pvmt serve` routes
them, and `pvmt check-site` checks them, by name, and every static host
ignores the query.

A multi-city site also has a `site-data.js`: its city list with each city's
tags, which every page loads instead of carrying a copy. It is generated from
the config (`export.SiteDataJS`), so it is not one of the built-in assets, but
its address carries a hash the same way.

**The Data tab.** Everything on it comes from `meta.json`. Its sub-tabs have
classes of their own (`.subtab-btn`, `.subtab-panel`), because the page's tab
code selects `.tab-btn` and `.tab-content` across the whole document. They
are an ARIA tablist; the page tabs are not, but links in a `<nav>`: each has
an address of its own, and on a narrow screen they are a menu, in a sidebar.
What the parking view needs from compute comes in the page config, so the page
holds no copy of it.

**One rollup for every city.** Explore, Compare and Totals read a small slice
of four data files for every city. A multi-city export writes that slice for
all cities into one `compare.json`, in the same shape as the per-city files,
so a large site loads it in one request rather than four per city. The
browser falls back to the per-city files when the rollup is absent or of an
unknown version, which is how it runs under `pvmt serve`. `pvmt check-site`
requires the rollup on a multi-city tree.

**TUI progress.** `internal/tui` is one bubbletea model that renders the
phase checklist, log tail, warnings and progress bar in a single view, with
no widget dependencies.