# Database

Everything pvmt stores is in one SQLite file in the data directory
([where](configuration.md#files-and-directories)), opened in WAL mode.

- **Inputs** are what ingest fetched: `features`, boundaries and feature
  attributes, each scoped to a city.
- **Results** are long-format metric rows written by compute. Each row
  belongs to a *run*, and runs are immutable.
- A city's **latest compute** names one run per producer.
- A **snapshot** is a named, immutable copy of every city's latest compute,
  like a git tag.
- Latest computes and snapshots are keyed by a **config hash**, so results
  computed under different settings never mix.

The schema is `internal/db/migrations/`. This page explains the choices in
it. What a user sees of snapshots and staleness is in
[configuration](configuration.md#snapshots-and-the-config-hash).

## Tables

**City scoping.** Every input table carries a `city_id`. Result rows do not:
each hangs off the run that wrote it and is deleted with it, so a city's
results are its runs' results. `cities` is unique on `(slug, config_id)`, not
on slug alone. That keeps two configs that define the same city apart, while
a city pulled in through `[[include]]` resolves to its declaring config's row
([config identity](configuration.md#config-identity-config_id)).

**Long-format results.** `city_metrics` and `hex_metrics` hold (metric,
subject, value) rows, so a new producer adds metric keys, not tables. A city
row also carries a `class`, for the per-class split (a road class, or for
parking the kind of parking), and a hex row a `ref`. Both are keyed by run and
measure, which makes each row write-once. The keys are declared in
`internal/metric/catalog.go`. `pvmt roads|parking|sidewalks metrics` prints
a resource's rows from the latest compute (`--hex` for a hex metric).

**Timestamps.** Every `*_at` column is an integer of unix seconds, UTC. Go
writes each one and the columns have no SQL default, so a statement that
forgets one fails rather than storing another format. Result rows have no
timestamp: a row's time is its run's `computed_at`, set when the run is
created, so `status` shows when a compute began, not when it finished saving.
`internal/db/timestamps.go` holds the one pair of conversions every bind and
scan uses.

### Freshness by content

Freshness is tracked by content, not by clock. `city_inputs` holds a sha256
digest of each stored input, updated in the same transaction as the rows: one
per feature type, `boundary`, and one per attribute a producer reads
(`attr:<type>:<attribute>`). The digest is `""` when the input has no rows.
Re-ingesting identical data changes no digest, and `ingested_at` moves only
when the digest does.

Each run records the digests it read in `run_inputs`. `db.ProducerInputs` is
the one statement of which inputs each producer reads. A producer takes the
digests before it reads the data, so an ingest that lands mid-compute makes
the run look stale rather than current.

`city_inputs` also keeps each input's row count and newest fetch time, so
`status` reads them with a key lookup rather than a scan.

### Feature attributes

`feature_attributes` holds what was observed of a feature that no ingest
fetches, such as a road's measured width. It is long format, one row per
feature and attribute key, so a new measurement adds a key to the catalog
(`internal/featattr`), not a table. Each row carries its provenance: method,
source, the date observed and an optional confidence. An optional
`represents` is how much of the resource the observation stands for (meters
of street for a road), which is the weight of a sampled feature's value. The
import file and `pvmt roads show` call it `represented_length_m`.

- There is no foreign key to `features`. An ingest deletes and re-inserts a
  resource's rows, and a measurement must outlive that. A row whose feature
  is gone joins to nothing.
- An attribute a producer reads is one of that producer's inputs, with a
  digest in `city_inputs`. Importing widths makes the roads compute and the
  combined pass stale, as a re-ingest of the roads would. A run made before
  any width was stored stays current.
- The digest leaves out `imported_at`, so importing the same file again
  changes nothing.
- Nothing about attributes is frozen in a snapshot. Whatever export needs of
  an attribute's values, a run writes as metric rows.

### Ingest history

`features` keeps only the last successful fetch, so `ingest_attempts` keeps
the rest: one row per source an ingest asked, with its outcome, feature count
and error. It is how a failed or partial ingest is told apart from a complete
one.

- The write is best-effort and never fails an ingest.
- Attempts are recorded after the save, so a source whose rows could not be
  saved is recorded as failed. A canceled request leaves no row.
- Only the newest 20 rows per city, input and source are kept.

The history outlives the rows: a source dropped from the config keeps its last
fetch on record after `pvmt gc` collects its rows. So the export, which puts
this history in `meta.json`'s `sources`, lists only the sources the city is
configured with, and for roads only the network compute measures
(`resource.PreferredRoads`). The history is live and a snapshot is not, so a
fetch is dated only while the layer's stored digest is the one the results'
runs recorded. A layer stored anew since is named without a date.

### What a service run freezes

A service run writes the facilities it routed from to `run_facilities`, and
the turnout its times include as a city metric. Export reads both back, so
station markers, legend bands and the covered line stay those of the run that
produced the colors. Only `travel_threshold_s`, a presentation setting, comes
from the current config.

### Features

`features` is keyed `(city_id, resource_type, id)` and is `WITHOUT ROWID`, so
the rows live in the key's b-tree and the key is the table's only index.
Every statement against it names a city and a type, so each is a seek on the
key's prefix. `TestQueryPlan_FeaturesStatements` pins the plans, and
`TestQueryPlan_SnapshotStatements` does the same for the snapshot tables.

`COUNT(*)` on a `WITHOUT ROWID` table reads every row of the slice, which is
why counts come from `city_inputs`.

A `WITHOUT ROWID` b-tree keeps about 1 KB of a row on its leaf page and
spills the rest to an overflow page. About 0.07% of rows are that large
(census blocks and a few long roads), so the page size stays the default.

**Geometry** is
[TWKB](https://github.com/TWKB/Specification/blob/master/twkb.md) at 7 decimal
places (about 1 cm), about a sixth of the GeoJSON text
(`internal/db/geometry.go`). Readers and writers see GeoJSON.

- OSM coordinates (7 decimals) and TIGER's (6) read back as bit-identical
  floats. The routing graph relies on this: it joins vertices by exact
  equality. ArcGIS's 12 to 13 decimals are rounded to 7, which is TWKB's
  maximum.
- GeoJSON is parsed but not validated on write. OSM holds invalid shapes,
  such as self-intersecting polygons, that must come back as they went in.
- Every ring is written with its closing point, so a closed ring reads back
  exactly as written, a doubled closing vertex or a 2-point ring included. A
  ring whose ends differ keeps every vertex but reads back closed.
- GeoJSON the store cannot parse fails the upsert. ArcGIS and TIGERweb rows
  that would are dropped at ingest with a warning, so one bad row does not
  fail a layer.
- Rows are encoded before the write transaction begins, so parsing never
  holds the write lock.
- The features digest hashes decoded coordinates, not stored bytes, so a
  change of encoding that reads back the same coordinates keeps every input
  current.

Tags, names and sources stay JSON and text, and boundaries stay GeoJSON, so
the database is readable with `sqlite3`.

### Migrations

Every database is stamped with a schema *generation* (`PRAGMA user_version`).
Numbered migrations add to the schema within a generation, and a database
carries forward through them. pvmt refuses a database from any other
generation rather than converting it
([troubleshooting](troubleshooting.md#incompatible-database)), so a released
migration is never rewritten: that would be a new generation, and every user's
database rebuilt. How to make a schema change is in
[CONTRIBUTING](../CONTRIBUTING.md#schema-changes).

`schema_version` records each applied migration's sha256. A migration added
since the last release is a draft that may still change, so a database that
applied a different draft of a file is refused too, and rebuilt like one from
another generation. Rows recorded before the hash column existed carry no
hash and are trusted. The runner adds that column itself, not through a
numbered migration: it needs the column before the first migration it records.

## Runs and snapshots

A *run* is one producer's output for one city. The producers are the roads,
parking and sidewalks computes, the combined pass, each service and census. A
city's *latest compute* under a config hash (`working_parts`) names the
newest committed run of each producer. `pvmt snapshots create <name>` copies
every city's latest compute into a snapshot, which never changes after that:
replacing one is `delete` then `create`.

Every city read resolves exactly one manifest and reads only its runs: a
pinned snapshot (`Store.WithSnapshot`), the latest compute under the current
config hash (`Store.WithLatestCompute`, what `cmdutil.PinnedCityStore` gives
compute, status and forecast), or a latest compute pinned at one moment
(`Store.WithRuns`).

### Committing

Each command builds a `db.Draft` and commits it into the latest compute
(`Store.CommitLatest`).

- Only the parts the command produced swap in. `pvmt roads compute` replaces
  the roads part, and the others carry over. A failed step leaves its part as
  it was.
- `pvmt all compute` commits once per city, covering all of its steps. It
  builds one grid from the boundary for every step, so it pins the boundary
  digest it read: a boundary ingest during the compute then reads as stale.
- A rerun that reaches nothing still commits, as an empty run, and a producer
  with nothing to work from drops its part. Either way the older result
  leaves the latest compute.
- A commit that would not change the manifest writes nothing.
- A replaced run is not deleted at commit. Once nothing references it, gc
  sweeps it.

### Creating a snapshot

What `pvmt snapshots create` refuses is in its help. A city with nothing
computed under its current config hash is refused before the coherence check
(`db.ErrNothingComputed`), so no city of a snapshot is ever empty.

`internal/coherence.Check` is a pure function of the city's config, its latest
compute and the input digests. It refuses a city when:

- a part recorded a digest that is not the stored one;
- there is no pavement part, or pavement has no combined part;
- a pavement input is stored with no part.

It warns about a missing service or census part whose inputs are stored.
`pvmt status` shows the same comparison per part.

The check runs inside the snapshot's write transaction, so no ingest lands
between the check and the freeze. A city unchanged since the last snapshot is
frozen with the same runs, so a new snapshot of a mostly unchanged tree costs
a few rows per city.

A snapshot also freezes what drawing its grid depends on: the hex edge it was
tiled at and the boundary it was clipped to (`snapshot_boundaries`). So any
snapshot renders as computed after a `hex_edge_m` edit or a boundary
re-ingest. It also records the `config.ComputeEpoch` of the pvmt that created
it.

### Publishing

Which snapshot `pvmt export` and `pvmt serve` publish, and what each refuses,
is in their help. A snapshot is published as created, whatever config hash it
was frozen under.

- Both pin once at startup, so a snapshot created meanwhile cannot mix two
  into one city's files. Export pins every city before writing anything, and
  before `--clean`, so a refused export leaves the output directory alone.
- `?snapshot=<name>` overrides the pin per request. `?snapshot=latest` shows
  the latest compute read at startup, which is why no snapshot may be named
  `latest`.
- If a pinned snapshot is deleted, or gc sweeps a pinned run, every read
  fails with `db.ErrSnapshotGone` rather than reading as an empty city. The
  check runs before and after each read, so a delete mid-read is caught.
  Export fails, and serve answers 410 and caches nothing.

### Isolation and cleanup

Nothing carries across config hashes, because hex ids from another grid would
land on the wrong hexes. Each hash has its own latest compute, and a snapshot
holds, per city, runs of one hash.

Uncommitted runs are invisible. A canceled or failed command discards its
own. What `pvmt gc`, `pvmt snapshots delete` and `prune` remove is in their
help; the rules behind it:

- A run is an orphan when neither a snapshot nor a latest compute references
  it. gc leaves one alone until it is a day old (`db.OrphanRunGrace`),
  because one city of `pvmt all compute` can hold an uncommitted run for
  hours.
- Each latest compute records the `config.ComputeEpoch` that committed it.
  No config can produce an older epoch's hash again, so gc drops those rows
  and their runs become orphans in the same pass.
- Deleting a snapshot leaves a run the latest compute still references, so
  `delete v1` then `create v1` re-freezes it rather than recomputing. A
  frozen boundary goes when no snapshot uses it.
- Deleting features changes the input digests, so a gc that sweeps a
  source's rows can make computes stale.

### Concurrent writers

Write transactions take the lock up front. One that finds another process
holding it keeps retrying for up to two minutes (`commitBusyBudget`), well
past SQLite's five-second busy timeout. So a compute beside a long ingest or
`pvmt gc` saves its results once the other's transaction ends. Because no
producer reads another's results, two commands committing in either order
each swap in only their own parts.

## Config hash

Latest computes and snapshots are keyed by `Config.CityHash`
(`internal/config/hash.go`): a hash over only the resolved inputs that change
a stored result (`computeInputs`), plus a hand-bumped `ComputeEpoch` for code
changes. Resolved means defaults, `[[include]]` flattening and env overrides
are applied first. The hash depends only on what a city resolves to, so an
included city hashes as its source config does when both resolve the same
inputs. When they differ, `SourceDivergence` names the setting.

`TestComputeInputs_EveryFieldClassified` forces every new config field to be
classified. Which settings are in the hash is stated for users in
[configuration](configuration.md#snapshots-and-the-config-hash), and the
rules for contributors in
[CONTRIBUTING](../CONTRIBUTING.md#changes-that-affect-stored-results).
