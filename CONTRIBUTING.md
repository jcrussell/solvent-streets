# Contributing to solvent-streets

The workflow for changing the code: building and testing it, the rules for
changes that alter stored results, commit messages, writing docs, and how a
release and the showcase site go out. How the code is put together is in
[docs/architecture.md](docs/architecture.md).

## Prerequisites

You need Go at the release in the `go` line of [`go.mod`](go.mod). That line
names the exact release CI uses, and with the default `GOTOOLCHAIN=auto` the
go command downloads it for you. The dev tools (golangci-lint, govulncheck,
byob) are pinned as `go tool` lines in [`tools/go.mod`](tools/go.mod), and
`go tool -modfile=tools/go.mod <name>` fetches them, so none needs a separate
install. You also need `make`, and Node for the JavaScript lint and tests and
for the map and chart libraries `make build` embeds (`npm ci`; without it the
site loads them from their CDN). Rerun `npm ci` after `package-lock.json`
changes: `make build` and `make test` refuse a `node_modules` whose libraries
differ from the lockfile. Nothing needs CGO: `pvmt` builds with
`CGO_ENABLED=0`, and must keep doing so. SQL goes through `modernc.org/sqlite`
and geometry through `peterstace/simplefeatures`; don't add CGO-backed
replacements.

## Build, test, lint

`make build`, `make test` and `make lint` are the loop, and all three must be
green before a PR. Each `Makefile` target is a command or two under a
comment that says what it is for. To run one test, use `go test -race
./internal/geo -run TestHexGrid`. To run the binary without installing it,
use `go run ./cmd/pvmt <args>`.

Always build with `make build`, not `go build ./cmd/pvmt`. The forecast WASM
(`internal/export/wasm/pvmt.wasm`) is `go:embed`ed into the binary, and `make
build` regenerates it first (`go generate ./internal/export`). A bare `go
build` embeds whatever stale WASM is on disk, or on a fresh clone none at
all. That binary's `export` and `serve` then refuse to run, and
`check-site` fails its asset check (`export.ErrNoWasm`). Unit tests use fake
assets (`exporttest.AssetFiles`), so only `integration/` needs the real WASM,
and `make test` builds it.

`make ci` runs everything CI checks in Go: lint, vet of the tagged suites,
`go mod tidy -diff`, the tests, govulncheck and the commit-msg hook's table
test. Run it by hand before a PR: git takes its hooks from `.beads/hooks`, so
a `.git/hooks/pre-commit` would never run. The JavaScript lint is `npm run
lint` and `npm run typecheck`, after `npm ci`.

Don't commit generated output. The WASM and the CLI reference (`go run
./cmd/gendocs`: `docs/reference/`, `manpages/`, `completions/`) are
gitignored, and the release build regenerates them.

## Testing

`go test -race ./...` (`make test`) is the default suite. It runs offline, in
seconds, with no service to start. Anything slower or less hermetic sits
behind a build tag, so the default suite never needs a flag to stay green.

| Suite | Run with | What it tests |
|---|---|---|
| unit | `go test -race ./...` | domain logic, parsing, SQL, migrations and persistence, HTTP clients |
| `integration` | `go test -tags integration -p 1 ./...` with `PVMT_CORPUS_DB` | the validation figures, checked against a real ingested and computed database |
| `e2e` | `go test -tags e2e -race -timeout=25m -run TestE2ENetwork ./integration/...` | the live upstreams, by hand, to catch an upstream that changed |
| `release` | `go test -tags release -run '^TestReleasedMigrations_' ./internal/db` | what only a release must hold (every shipped migration pinned) |

**Databases.** SQLite runs in-process (`modernc.org/sqlite`), so the default
suite tests queries, migrations and persistence against a real database in a
temp dir or in memory (`dbtest.OpenRoot`, `dbtest.OpenCity`). Never mock
`sql.DB`, and don't add a container: there is no server to run. A command's
own logic (flags, output, which store calls it makes) may run over
`dbtest.MockStore` or `MockRootStore` instead; anything that depends on what
the SQL does needs the real database.

**Integration tests** need a corpus, the multi-gigabyte database a full
ingest and compute builds, which only a developer machine has. Each one:

- lives in a file named `*_integration_test.go` whose first line is
  `//go:build integration`, followed by a blank line;
- is named `TestIntegration_…`;
- reads the database through `internal/corpustest`, which opens it once per
  package from `TestMain` and skips every test when `PVMT_CORPUS_DB` is unset.

The `integration/` directory is not that suite: it runs the whole pipeline
over fixtures and in-process SQLite, and is part of the default suite.

**HTTP.** Tests never reach a live server. Packages that talk to upstreams
call `offlinetest.Main` from `TestMain`, which fails the run on any
non-loopback dial. A fetcher takes its endpoint as a `baseURL` parameter
(defaulting to the real one), and its test points it at an
`httptest.NewServer` that replays a response captured in the package's
`testdata/`. Fetcher tests check the `User-Agent` and the handling of `429`
and `5xx`. Load payloads with `os.ReadFile("testdata/…")` rather than
inlining large JSON, XML or SQL in a `_test.go` file. A `testdata/` directory
that holds OpenStreetMap responses carries a `README.md` with the attribution
`Data © OpenStreetMap contributors, licensed under ODbL 1.0.`

**JavaScript.** The jsdom specs (`go test -run TestJS ./internal/export`
after `npm ci`; without node_modules they skip) test UI state, events and
rendering through accessible queries (role, label). They mock the network at
the HTTP boundary with the same JSON the Go side writes, and never
re-implement Go logic in JavaScript.

**Style.** Table-driven tests with `t.Run(tt.name, …)` for edge cases,
`t.Helper()` first in every helper, and small consumer-defined interfaces
with in-memory fakes rather than a mocking library.

## Changes that affect stored results

Computed results are stored per city under a hash of the settings that change
them, plus a hand-maintained `ComputeEpoch`
([how](docs/database.md#config-hash)). Users see this as the table in
[configuration.md](docs/configuration.md#snapshots-and-the-config-hash). Two
kinds of change have to keep that table true.

**Adding a config field.** `TestComputeInputs_EveryFieldClassified`
(`internal/config/hash_test.go`) fails until the field is entered in
`configFieldRules`. The entry needs a `mutate` func, which the test uses to
check the classification against `CityHash`. A field is *hashed* when some
producer reads it, so changing it changes a stored row. The producers are the
roads/parking/sidewalks compute, the combined pass, `services` and `census`.
For a hashed field:

- add its resolved value to `computeInputs`, with defaults, env overrides and
  `[[include]]` flattening applied;
- make it `omitempty`, with a zero value that means today's behavior, so
  existing configs keep their hashes;
- add it to `SourceDivergence`, so the stale hint can name it.

Every other field is *presentation* (read only when exporting or rendering),
*simulated* (read only by the forecast, which is never stored), *ingest*
(decides what is fetched, not what compute does with it) or *plumbing*.
When unsure, grep the producers for the field. Hashing a field no producer
reads costs users spurious recomputes. Leaving out a field a producer does read
lets `snapshots create` freeze stale results.

**Changing compute logic.** Bump `config.ComputeEpoch` by one, in the same
commit, when a code change alters what a producer stores for the same features
and settings. Examples:

- jurisdiction classification;
- buffering or width rules;
- hex tiling, clipping or stats;
- cohort classification (`forecast.NormalizeClass`);
- routing, speeds or the services registry defaults;
- census apportionment;
- what a producer writes or drops.

A change that only adds rows, and leaves every row a producer already wrote
as it was, needs no bump: a city gains the new rows at its next compute, and
shows what it showed before until then. Say so in the commit body, and pin
it: `TestCompute_NoStoredWidthsStoresTheSameRows` pins every row compute
stores for a fixture, and beside that digest goes a digest of the rows less
the new ones, equal to the digest before the change.

Every city's latest compute under the new hash is then empty, so `pvmt
snapshots create` has nothing to freeze until the city is recomputed, which is
the point. Existing snapshots still export as created, with a warning that
they were created under other settings. Don't bump it for ingest, forecast,
export, serve, CLI, docs or test changes. Each bump costs every user a full
recompute. Note the bump in the commit body.

While the current epoch has not shipped in a release, fold a further change
into it instead of bumping again, and name the change in the epoch's History
entry (`internal/config/hash.go`). Bump anyway if a database someone keeps was
computed at the unreleased epoch: its rows would look current and be stale.

To see what a jurisdiction or width rule change moves before anyone
recomputes, run `pvmt roads list --group-by city,source,rule_tags,jurisdiction,rule`
(or `parking`, `sidewalks`) from `examples/all` on the commits before and
after the change, and join the two outputs on their first three columns. It
reads the stored features, classifies them with the binary's own rules and
writes nothing.

## Schema changes

Released migrations are immutable ([why](docs/database.md#migrations)). Every
schema change is a new numbered migration in `internal/db/migrations/`. The one
exception is `schema_version`, the runner's own bookkeeping table: the runner
creates it, and adds its `sha256` column to a table from an older pvmt, before
any migration runs, since a migration could not record its own hash otherwise.
`migrateFS` (`internal/db/migrations.go`) applies the ones a database has not
recorded in `schema_version`, in numeric order, each in its own transaction. A
migration must carry an existing database forward: add tables, columns and
indexes, and backfill them in the same file. Bump the expected version in
`TestColdMigration_SchemaShape`, give the migration a `sinceV050` entry
that exercises it on the populated v0.5.0 database
`TestUpgrade_PopulatedV050` builds, and describe the reason for the change in
[database.md](docs/database.md) when it is not obvious from the SQL. Rewriting
a shipped migration instead is a squash, a breaking change: it needs a
`schemaGeneration` bump and a `!` commit, and every user's database is
rebuilt. `TestReleasedMigrations_Unchanged` pins each shipped migration's hash
to the generation; add a migration's hash there in the release that ships it.
The release-tagged `TestReleasedMigrations_EveryFilePinned`, which the release
workflow runs, fails while any migration is unpinned.
Until then a new migration is a draft to edit in place: the runner records
each file's sha256 in `schema_version`, so a database that applied an earlier
draft is refused rather than run on the wrong schema.

## Commit messages

Use [Conventional Commits](https://www.conventionalcommits.org/). There is no
hand-maintained changelog: GoReleaser builds the release notes from commit
subjects, so write each subject for a reader of the release notes. It groups
`feat`, `fix` and `perf` and drops `docs`, `test`, `chore`, `ci`, `refactor`,
`style` and `build` (the filters are in [`.goreleaser.yaml`](.goreleaser.yaml)).
Mark a breaking change with `!` in the subject (`feat(db)!: …`). GoReleaser
matches subjects only, so a `BREAKING CHANGE:` footer alone is invisible to it.
Breaking subjects lead the release notes in their own group, which is the
only record of what a release breaks, so the subject must say it.

To reference a bead, end the subject with its ID:
`fix(ingest): page ArcGIS by exceededTransferLimit (solvent-streets-o9a3)`.

The `.beads/hooks/commit-msg` hook checks the Conventional Commit subject (not
the bead ID). It runs when `core.hooksPath` is `.beads/hooks`, which `bd hooks
install` sets, or set it yourself with `git config core.hooksPath
.beads/hooks`. The check is `scripts/check-commit-msg.sh`, and `sh
scripts/check-commit-msg_test.sh` tests it. Dependabot commits as `chore(deps):`
and `ci(deps):`, so dependency bumps stay out of the release notes.

## Command-line conventions

Every command follows the same rules, so the CLI reads as one tool:

- **Output streams.** A command's result goes to stdout: the rows and
  tables it prints, a `--dry-run` plan, the report of what a delete
  removed. Prose about the run goes to stderr: progress, warnings (through
  `cmdutil.Warnf`, which adds `warning: `) and hints. A command that prints
  a result offers `--json` for it: rows (`cmdutil.AddJSONFlags`) or one
  document (`cmdutil.AddDocumentJSONFlags`). `all compute` is the
  exception: its stdout is each step's report, and a script reads the
  steps' own `--json` (`pvmt <resource> compute --json`).
- **Deleting commands.** A command that deletes stored data or cached
  responses offers `--dry-run` and `-y/--yes`, goes through
  `cmdutil.ConfirmDestructive` (prompt on a TTY, refuse without `--yes`
  off one) and ends its `Long` with `cmdutil.ConfirmHelp`.
- **Messages.** Errors, warnings and hints are Go-style: no leading capital,
  no trailing period, values quoted with `%q`, commands quoted
  `'pvmt like this'`. The fix goes in a hint (`hint.Withf`), not after a
  dash, and an unknown value lists the valid ones
  (`cmdutil.UnknownValueErrorf`). `internal/msgvoice` checks these rules.
- **Exit codes** ([what each means](docs/troubleshooting.md#exit-codes)). A
  usage error is a `cmdutil.FlagError` (2). A command that needs an earlier
  step, or has nothing to do, returns `cmdutil.NeedsFirst(err, "pvmt ...")`
  (3), or `cmdutil.SkipNeedsFirst` to warn and skip one city of many.

## Writing documentation

Each fact has one home. Other pages link to that home rather than restate
it, so a change is made once and nothing drifts:

- A command's or flag's behavior lives in its cobra `Short`, `Long` and
  `Example` and in the flag's usage string. Other pages name the command
  and point at its `--help`.
- Concepts and workflows live in `docs/`. Help text gives one sentence and
  points there with `cmdutil.HelpTopic`: the pages are embedded in the binary
  and printed by `pvmt help <page> [section]` (`pkg/cmd/helptopic`), so a
  topic is the page and never a copy of it. A section that help points at
  gets a short name in `sectionAliases`.
- An error's hint owns its remediation. `troubleshooting.md` explains the
  error and quotes only enough of the hint to be searchable.
- Docs describe the code as it is now. History belongs in commit messages
  and release notes.

The pages and what each owns:

| Page | Owns |
|---|---|
| [README.md](README.md) | what pvmt is, install, quickstart, where to go next |
| [CONTRIBUTING.md](CONTRIBUTING.md) | the workflow: build, test, stored-results rules, commits, docs, releases |
| [AGENTS.md](AGENTS.md) | only what is specific to coding agents |
| [SECURITY.md](SECURITY.md) | reporting a vulnerability, and where pvmt may fetch from (the address guard) |
| [docs/architecture.md](docs/architecture.md) | how the code is built and why |
| [docs/database.md](docs/database.md) | the storage model: runs, snapshots, the config hash |
| [docs/json.md](docs/json.md) | the vocabulary every JSON document shares |
| [docs/configuration.md](docs/configuration.md) | every `pvmt.toml` setting, env var and directory, and what invalidates stored results |
| [docs/troubleshooting.md](docs/troubleshooting.md) | errors, one section per hint, and silent symptoms |
| [docs/methodology.md](docs/methodology.md) | what the models mean, in full |
| [internal/export/docs/about.md](internal/export/docs/about.md) | the dashboard's About tab: a plain-language summary that links to the methodology |
| [docs/validation.md](docs/validation.md) | the evidence that the models match real cities |
| [docs/widths.md](docs/widths.md) | how street widths are measured from imagery, and what that has been checked against |
| [examples/](examples/README.md) | which example to start from; each config's header comment describes that config |
| `--help` (`go run ./cmd/gendocs`) | each command's flags and usage |

Style:

- Open each page with the big picture. Detail follows, or lives behind a
  link.
- Write short declarative sentences. Prefer a list to a long paragraph.
- Write no "now", "no longer" or "previously" notes, and keep no dated run
  results or tables of superseded ones.
- Don't list what `ls`, `--help`, the `Makefile`, the migrations or a registry
  file already shows. A list or table earns its place only when it holds
  facts found nowhere else.
- When a change alters behavior, update the page that owns it in the same
  commit.

## Issue tracking

Work is tracked with [beads](https://github.com/steveyegge/beads): `bd ready`
shows what is open and `bd prime` explains the rest. GitHub Issues are welcome
too. Vulnerabilities go through [SECURITY.md](SECURITY.md), not a public issue.

## Pull requests

Keep a PR to one change, with its tests. Architectural choices are explained in
[docs/architecture.md](docs/architecture.md). Coding agents also follow
[AGENTS.md](AGENTS.md).

## Releasing and publishing the showcase

Pushing a `v*` tag releases. The release workflow first runs the whole CI
workflow on the tagged commit, and publishes nothing unless it passes. It also
smoke-tests a snapshot build on Linux (amd64) and macOS (arm64) runners
(`--version`, `--help`, and `status` in `examples/livermore-ca`, then an
`export` there that must reach the snapshot check, which proves the forecast
WASM is embedded), so that example's path is release-blocking;
`TestShippedExamplesLoad` (`integration/`) pins it and checks that every
example still loads. GoReleaser then builds Linux and macOS binaries (amd64
and arm64) and a `.deb`, and publishes them to GitHub Releases. `goreleaser
release --snapshot --clean --skip=publish` checks the build locally, but not the
changelog filters.

To rehearse a release, run the Release workflow by hand (Actions, Release, Run
workflow). It runs the same CI and smoke jobs, then builds every artifact
without signing or publishing any. Like the local build, it does not check the
changelog filters.

The showcase at <https://joncrussell.com/solvent-streets/> is one `pvmt
export` of [`examples/all/`](examples/all/pvmt.toml), which `[[include]]`s
most of the other examples and stores no data of its own: an ingest or compute
run from it fills each included example's data (see [Config
identity](docs/configuration.md#config-identity-config_id)). Ingest and
compute can't run in CI: the database runs to several gigabytes, and the
upstream pulls are slow and rate-limited. So the site is built from a
developer machine. To publish, from the repo root (the `pvmt` steps run in a
subshell inside `examples/all`, and the `make` targets run from the root):

```
(cd examples/all && pvmt all ingest && pvmt all compute)   # every city; hours (one city: --city <slug>)
(cd examples/all && pvmt snapshots create 2026-11)         # freeze every city's latest compute
PVMT_CORPUS_DB=~/.local/share/pvmt/pvmt.db go test -tags integration -p 1 \
  ./pkg/cmd/validate ./internal/forecast -run TestIntegration_ -update -v   # the validation figures
make site          # render ./site/ from each city's newest snapshot
make deploy        # check-site, then force-push ./site/ to gh-pages
```

`site_url` in `examples/all/pvmt.toml` must be the address the site is
published at. Every page, the sitemap and the 404 page name it, and
`check-site` cannot tell whether it is the right one.

`make deploy` runs `pvmt check-site site` first, so a site that fails the
audit (per-city size budgets and the asset checks) is not pushed. It refuses
a working tree with uncommitted changes, and a site that `make site` did not
build from the commit checked out. A new tag changes the version the pages
carry, so tag first, then run `make site` and `make deploy`.

Ingest does not fetch measured street widths. Import them after the ingest
and before the compute ([widths](docs/widths.md#running-it)).

The `-update` run rewrites what the validation gates read from the computed
database: the paved areas in `pkg/cmd/validate/reference.json` and the road
classes in the budgeted backtest fixture. Review its diff and commit it: a
change there is a change to what the gates measure, so `make test` and `pvmt
validate` must still pass. It logs the tables and figures
[validation.md](docs/validation.md#method) quotes; update the page by hand
where they moved. Without `-update` the same tests fail when a committed
figure no longer matches the snapshot.

`make site` never creates snapshots: publishing is the deliberate `snapshots
create`, and rolling back is `pvmt snapshots delete` of the newest snapshot (a
snapshot covers every city), which a create inside `make site` would undo. A
city with no snapshot makes `make site` refuse, naming it. So does incomplete
data: before exporting, `make site` runs `pvmt status --all --incomplete
--exit-status` over `examples/all`, which lists each layer that was never
ingested or whose newest attempt failed, with the command that retries it. Run
those, or publish anyway with `make site-unchecked`. Run `make
site` and `pvmt check-site site` before tagging a release that changes export
output, so a city over its size budget is caught first. GitHub Pages serves
the new commit on its next sync.
