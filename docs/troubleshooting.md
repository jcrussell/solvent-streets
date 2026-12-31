# Troubleshooting

When pvmt fails it prints the error and then a **hint** with the likely fix.
Most sections here are named for an error: find the message you got. The last
two cover problems that produce no error.

## Exit codes

Every command uses the same codes, so a chain like `pvmt all compute && pvmt
snapshots create 2026-11 && pvmt export` can be trusted.

| Code | Meaning |
|------|---------|
| 0 | Success, or you declined a confirmation prompt |
| 1 | The command failed or was interrupted |
| 2 | Usage error: a bad flag or argument, a `--city` or snapshot name that matches nothing, an invalid config, or a destructive command run without `--yes` and without a terminal |
| 3 | Nothing to do yet: the command needs an earlier step, which its hint names, or it ran cleanly and produced nothing. A run over several cities exits 3 only when no city produced a result |

An interrupt exits 1 because the work did not finish. Treating it as success
would let `pvmt check-site && deploy` publish a site whose checks never ran.
`pvmt serve` is the exception: Ctrl-C is how you stop it, and it exits 0.

## pvmt.toml not found

pvmt looks for `pvmt.toml` in the current directory and every parent, the way
`git` finds `.git`, and found none. Run pvmt from inside a project, or create
a config: the hint prints a minimal one, and
[configuration](configuration.md) covers the rest.

## At least one `[[cities]]` entry is required

The config parsed but defines no cities, directly or through `[[include]]`.

## Invalid config

The config parsed as TOML but a value is wrong. There is usually no hint,
because the error names the field and what is wrong with it. Valid values and
ranges are in [configuration](configuration.md).

## Permission denied

pvmt could not read the config, or could not create or write its cache or
data directory ([where they are](configuration.md#files-and-directories)).
The hint names the path. The usual causes:

- An earlier `sudo pvmt` created the directory as root. Fix it with
  `chown -R "$USER" <path>`.
- The filesystem is read-only, as in a container. On Linux, point
  `XDG_CACHE_HOME` and `XDG_DATA_HOME` somewhere writable.
- SELinux or AppArmor denies the write. Check the audit log.

## Incompatible database

Every database is stamped with a *schema generation*, and pvmt opens only its
own. The error says which way the mismatch runs:

- `schema generation N predates this pvmt's M`: an older pvmt created the
  database.
- `schema generation N is newer than this pvmt's M`: a newer pvmt created it.
  Upgrade pvmt instead.
- `not a pvmt database`: the file is some other program's SQLite database.
- `built from an earlier draft of NNN_name.sql`: a development build applied a
  version of that migration which changed before release.

The refused file is left untouched. To start over, move it aside with its
companions:

```
for f in <path> <path>-wal <path>-shm; do [ -e "$f" ] && mv "$f" "$f.old"; done
```

Then run the three commands the hint names. Everything in the database is
rebuilt from upstream sources. The HTTP cache is separate, so responses
younger than `[cache] ttl` are reused.

## Database is locked

Several pvmt commands can run against one database at once, and writes take
turns. A command that finds another holding the write lock waits up to two
minutes, then fails with `database is locked (5) (SQLITE_BUSY)` rather than
hanging, and its uncommitted work is discarded. Usually the other command is
in a long write, such as a large ingest saving its features or `pvmt gc`. Let
it finish, then run yours again.

## Built without the forecast WASM

`this pvmt binary was built without the forecast WASM`. The dashboard's
forecast is compiled to WASM when pvmt is built, and a binary from
`go install` has none. `pvmt export` and `pvmt serve` refuse to run, and
`pvmt check-site` fails its asset check. Everything else works. Install a
release or build from a checkout ([README](../README.md#install)).

## City has no snapshot

`pvmt export` fails with `no snapshot to export: N cities have none` before
it writes anything. Its hint lists each such city with the command that fixes
it:

```
hint: export publishes each city's newest snapshot; create one for each first:
  Oakland, CA: pvmt snapshots create <name>
  Reno, NV: pvmt --city reno-nv all compute && pvmt snapshots create <name>
```

Computes only update a city's latest compute, and export publishes snapshots
([why](configuration.md#snapshots-and-the-config-hash)). Run the computes
first, then one `snapshots create`, which covers every configured city. A
city is listed with `all compute` when it has nothing computed under the
current settings.

Variants:

- **`nothing to export`** (exit 3): no city has a boundary stored. Run
  `pvmt all ingest` first.
- **`snapshot "NAME" does not cover N cities`**, with `--snapshot NAME`: a
  configured city was added after the snapshot was created. Export the cities
  it covers with `--city`, or create a new snapshot.
- **`pvmt serve`** serves a city with no snapshot from its latest compute and
  says so at startup: `<city> has no snapshot; serving its latest compute
  (not snapshotted)`. With nothing computed either, it logs `no snapshot for
  <city>; serving it without data`. It refuses to start with `nothing to
  serve` (exit 3) only when no city has data.
- **A city you have already ingested has no data**: its slug or `config_id`
  changed, by an edit or by an upgrade, and the data is stored under the old
  one ([config identity](configuration.md#config-identity-config_id)).
- **`<slug> was computed, but not under the current settings`**, from
  `pvmt forecast`: a setting in the hash changed since the compute.

For an `[[include]]`d city, the message can instead say the including config
resolves a hashed setting differently from the file that declared the city,
and name it: `hex_edge_m`, `census` or `[[cities.facilities]]`. Make the two
agree, or compute and snapshot the city under the including config ([config
identity](configuration.md#config-identity-config_id)).

## Snapshot was created under other settings

`<city>: snapshot "<name>" was created under other settings (hash <old>, now
<new>): …; exporting it as created`, a warning from export. Serve warns the
same at startup, ending `serving it as created`. Both publish each city from
its snapshot whatever settings it was frozen under, and draw it exactly as
created. Since then a [setting in the
hash](configuration.md#snapshots-and-the-config-hash) changed,
`PVMT_HEX_EDGE_M` was set or unset, or a pvmt release changed compute logic.
To publish the current settings, run `pvmt --city <slug> all compute`, then
`pvmt snapshots create <name>`. To keep publishing the old snapshot, ignore
the warning.

A related warning reads `<city>: the latest compute has <parts> not yet
snapshotted`. A compute ran after the newest snapshot was created. Run
`pvmt snapshots create <name>` to publish it.

## Snapshot no longer exists

`pvmt serve` answers a data request with **410 Gone**, or `pvmt export` fails
with `snapshot "<name>" no longer exists (deleted or pruned)`. Both pin each
city's snapshot when they start, and it was deleted while they ran. Restart
serve or re-run the export. Serve also answers 410 for a city it serves from
its latest compute once `pvmt gc` has swept runs a later compute replaced.

## `snapshots create` refuses a city

`pvmt snapshots create <name>` is all or nothing. When any city is refused it
creates nothing, prints one line per refused city with its hint, and exits 1:

```
oakland-ca: refused: roads re-ingested 2026-11-14 10:02 UTC after the combined, roads and fire coverage computes
hint: run 'pvmt --city oakland-ca all compute'
refused "2026-11": 1 of 2 cities refused; nothing was created
```

Each reason names the input and when it changed. Identical data re-ingested
does not count: the check compares content, not times. `pvmt status` shows
the same verdict before you create, as each part's *State*. Run the hinted
command, then create again with the same name.

| Hint | Cause |
|---|---|
| `all compute` | The boundary changed, the combined pass is stale or missing, there is no pavement compute, or two or more parts are stale |
| `services compute` | Only the service coverage is stale: its facilities were re-ingested |
| `census compute` | Only the population is stale: the census blocks were re-ingested |

Related outcomes:

- **Exit 3** when every refused city simply has nothing computed under the
  current settings. The hint names the compute to run first.
- **`snapshot "<name>" already exists`**: snapshots never change. Delete it
  with `pvmt snapshots delete <name>` and create it again, or choose another
  name. Cities that were not recomputed keep their runs, so this is cheap.
- **A warning** such as `no fire coverage: fire_stations are ingested but
  never computed` does not refuse the city. The snapshot is created without
  that part.

## No usable boundary to clip the hex grid against

```
Error: Colma, CA: no usable boundary to clip the hex grid against: boundary empty after cleaning
hint: re-resolve the stored boundary with 'pvmt --city colma-ca roads ingest --rebuild-boundary'
```

Compute could not cut the hex grid to the city's stored boundary: the
geometry does not parse, or nothing is left once degenerate rings are
dropped. The city is skipped and nothing is stored, because results over the
uncut grid would cover the whole bounding box. Run the hinted command, then
compute again. If the boundary comes back the same, the source is at fault:
set `boundary_relation_id` ([Cities](configuration.md#cities)).

## Geometry failed in N of M hexes

```
Error: measure roads: split road area: geometry failed in 1 of 4210 hexes; the first, hex:12:7 at osm:way:123: intersection: side location conflict
hint: look at the feature with 'pvmt --city colma-ca roads show osm:way:123'; once its shape is corrected at its source, run 'pvmt --city colma-ca roads ingest --force'
```

A shape could not be measured in some hex, even after pvmt rebuilt it, so the
compute stored nothing: leaving the shape out would understate the city's
pavement. The error names a feature involved. When it says `clip the hex grid`
instead, the city boundary is at fault, and the hint fetches it again. A
boundary that crosses itself comes back the same until its source is
corrected; `boundary_relation_id` ([Cities](configuration.md#cities)) can name
another. For a Census block (`apportion census blocks`) the hint is to fetch
the blocks again.

`pvmt export` draws a snapshot an older pvmt computed on such a boundary, less
the hexes that fail, and logs a warning.

## Water strip errors and warnings

Ingest subtracts OSM water from the city boundary, using the city's roads to
tell water from land
([how](architecture.md#city-boundary-and-water-strip)).

- **Warning `water strip skipped: …`.** The geometry step failed, so the
  boundary was saved with its water still in, and area figures are inflated.
  Re-run the ingest with `--rebuild-boundary`, or with `--force` to fetch the
  boundary fresh. If it recurs, the boundary itself is probably wrong (last
  item).
- **Error `water fetch failed`.** Overpass did not answer. Nothing was saved,
  so the next ingest retries.
- **Error `roads fetch failed`.** Every road source failed, or, for a city
  with `overpass = true`, Overpass did even if ArcGIS answered: the OSM roads
  are the strip's land evidence. Nothing was saved. The warnings above name
  the source. If Overpass keeps failing, see [Overpass busy or
  down](#overpass-busy-or-down-switch-instance).
- **Warning `no road probes for <city> (fewer than 30 roads inside its
  boundary)`.** Too few roads lie inside the boundary, as in a very small
  town, or the city has no road source. The strip fell back to interior
  points and can keep water that roads would have exposed. Check the city's
  road source.
- **Warning `Water-strip inversion recovered …` or `Water-strip rollback
  …`.** The strip left too few of the city's roads inside, so its complement,
  or the unstripped boundary, was saved instead. Compare the saved area with
  the city's land area. If it is wrong, open an issue with the city and the
  warning.
- **Error `water strip over-subtracted`, or `boundary excludes most of the
  city's own roads`.** The water polygon or Nominatim's boundary has the
  wrong shape. For a bad boundary, set `boundary_relation_id`
  ([Cities](configuration.md#cities)). For bad water, run the ingest again
  with `-vv`: the `water way:`, `water relation:` or `water coastline:`
  debug lines above the error name the OSM element at fault. Open an issue
  with the city, its bbox and those lines.

## Overpass busy or down: switch instance

Lines such as `overpass-api.de busy (HTTP 504), retrying in 1m0s (retry 3 of
6)` are the client backing off from an instance at capacity, which usually
answers within minutes. When every city's Overpass step ends in `overpass:
HTTP 5xx` or `overpass: Post ...` errors, or header timeouts, the instance is
down and waiting does not help. Point pvmt at another public instance for the
run:

```
PVMT_OVERPASS_URL=https://overpass.private.coffee/api/interpreter pvmt all ingest
```

or set `[overpass] url`
([configuration](configuration.md#overpass-endpoint-overpass), which also
gives the URL rules and why cached responses are per instance). The run
prints `overpass endpoint: <host>` when it starts. Other
instances are listed on the OpenStreetMap wiki's Overpass API page.

An endpoint refused before the first fetch (`refusing "<host>": resolves to
...`) resolves to a private address, which nothing allows for Overpass.

## `pvmt widths` does not measure a city, or will not store it

`pvmt widths status` says what became of each city of a run. A city that is
not `done` has no widths, and compute fills its roads from other cities'
means. Nothing is wrong with its other figures.

| Status | What to do |
|---|---|
| `no_imagery`, `held_low_coverage` | Nothing. Neither NAIP service [covers](widths.md#imagery) 90% of the city. A later run asks again |
| `failed_sample_draw` | The usual reason is no roads stored: `pvmt --city <slug> all ingest`, then measure again |
| `failed_coverage`, `failed_fetch` | The imagery service did not answer. Run `pvmt widths measure` again: done cities are skipped and fetched imagery is kept |
| `failed_read` | Run it again. If it repeats, report the reason in the city's row |

`pvmt widths import` holds a city, storing nothing of it, and says why. The
reasons are in `pvmt widths import --help`.

## Disk usage: the HTTP cache keeps growing

No error. Run `pvmt cache prune --dry-run` to see what would go
([why it grows](configuration.md#http-cache-cache)).

## Hexes overhang the city outline at high zoom

No error. The drawn outline is simplified, but hexes are clipped to the full
boundary. Lower `[export].boundary_simplify_m`, or set it negative to draw the
exact boundary ([Export and hosting](configuration.md#export-and-hosting)).
