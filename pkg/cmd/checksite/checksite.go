// Package checksite implements `pvmt check-site`, a read-only validator over a
// built static-site tree (the output of `make site` / `pvmt export`). It performs the
// publish-readiness audit: structural inventory, dangling-reference detection, WASM
// freshness against this binary's embedded copy, publish hygiene (no host paths,
// emails, or secrets), size constraints, and data reasonableness/regression
// guards. It never touches the database, network, or config.
package checksite

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jcrussell/solvent-streets/internal/export"
	"github.com/jcrussell/solvent-streets/pkg/cmdutil"
	"github.com/jcrussell/solvent-streets/pkg/iostreams"

	"github.com/spf13/cobra"
)

// Options holds the resolved inputs for a check-site run. Only IOStreams is
// pulled from the Factory — this command needs no DB, config, or network.
type Options struct {
	IO     *iostreams.IOStreams
	Dir    string
	Strict bool
	// BuiltBy is the pvmt version the site must have been exported by; empty
	// accepts any.
	BuiltBy string
	// Assets loads the site-root browser files this binary would write, which
	// the freshness check compares the tree's copies against.
	// NewCmdCheckSite sets export.EmbeddedAssets; tests pass fakes.
	Assets func() (*export.Assets, error)
	// Now is the clock the budget check ages budgets by. NewCmdCheckSite
	// sets time.Now.
	Now func() time.Time
	// Exporter is set by --json: one row per check result instead of text.
	Exporter cmdutil.Exporter
}

// checkName names one of the checks, as --help's sections do (STRUCTURE,
// WASM FRESHNESS, ...): the --json check value, and in the text output the
// line's prefix (with a space for the underscore).
type checkName string

const (
	chkStructure      checkName = "structure"
	chkReferences     checkName = "references"
	chkWasmFreshness  checkName = "wasm_freshness"
	chkHygiene        checkName = "hygiene"
	chkConstraints    checkName = "constraints"
	chkSizes          checkName = "sizes"
	chkReasonableness checkName = "reasonableness"
	chkConsistency    checkName = "consistency"
	chkCoverage       checkName = "coverage"
	chkDecay          checkName = "decay"
	chkBudgets        checkName = "budgets"
	chkVersions       checkName = "versions"
	chkBuild          checkName = "build"
)

// checkNames lists every check, in the order they run.
var checkNames = []checkName{chkStructure, chkReferences, chkWasmFreshness, chkHygiene, chkConstraints,
	chkSizes, chkReasonableness, chkConsistency, chkCoverage, chkDecay, chkBudgets, chkVersions, chkBuild}

// result is one check's verdict: the check, pass/warn/fail, and the message.
type result struct {
	Check   checkName
	Status  string
	Message string
}

var _ cmdutil.RowExporter = result{}

func (r result) ExportData(fields []string) map[string]any {
	return resultFields.Export(r, fields)
}

var resultFields = cmdutil.Fields[result]{
	cmdutil.Always("check", func(r result) any { return string(r.Check) }),
	cmdutil.Always("status", func(r result) any { return r.Status }),
	cmdutil.Always("message", func(r result) any { return r.Message }),
}

func NewCmdCheckSite(f *cmdutil.Factory, runF func(context.Context, *Options) error) *cobra.Command {
	opts := &Options{
		IO:     f.IOStreams,
		Assets: export.EmbeddedAssets,
		Now:    time.Now,
	}

	cmd := &cobra.Command{
		Use:   "check-site [dir]",
		Short: "Check an exported site before publishing it",
		Long: `Check a site 'pvmt export' wrote, before publishing it. It reads only the
files under the given directory (default "site"): no database, network or
config.

  - STRUCTURE: the site root has its shared files (index.html, 404.html,
    .nojekyll, pvmt.wasm, wasm_exec.js, app.js, game.js, selectors.js,
    table.js, common.js, common.css, index.css, narrow.css, landing.css,
    game.css); every city has its page and its Play page; a multi-city
    tree has the pages about every city (explore/, compare/, totals/,
    about/), cities.json, site-data.js and the compare.json rollup; and
    every city has its data files (boundary.geojson, hexgrid.geojson,
    meta.json, forecast_seed.json, forecast.json, hex-cost-summary.json,
    scenarios.json; hex-metrics.json is optional).
  - REFERENCES: every local file and page a page links is on disk (a
    reference's ?v= content-hash query is not part of the file name), and
    so is every page sitemap.xml lists, if there is one.
  - WASM FRESHNESS: the site's pvmt.wasm and wasm_exec.js are the copies
    embedded in this binary.
  - HYGIENE: no text file holds a host path (/home/, /Users/), an author
    email, or an api-key, password or secret token.
  - CONSTRAINTS: no file exceeds 100 MB, .nojekyll is present and empty,
    and the total size is reported (warned over 1 GB).
  - SIZES: a total per data file name, largest first. Each per-city data
    file has a budget, held against the largest city's file, so a warning
    names the city that is over and adding cities cannot hide it. Shared
    root assets have no budget.
  - REASONABLENESS: every meta.json has a plausible paved_share (a positive
    one under 0.01 fails, unless the city paves 10 m² or more per
    resident, which is a rural city and only warned), and every
    forecast.json baseline has falling PCI and a backlog that never
    shrinks. A city with a layer
    never ingested, or one whose last ingest failed, is warned, unless
    every source answered with none.
  - CONSISTENCY: where a tree holds several exports, a city in more than
    one has the same paved area in each.
  - COVERAGE: once at least 10 populated cities have a resource, a city
    whose paved area per resident for it is under 10% of the site median
    is warned as a likely OpenStreetMap mapping gap.
  - DECAY: each city's map and forecast agree on its road decay rate
    within 5%. A gap means the roads were computed under another decay
    rate: recompute.
  - BUDGETS: a cited budget over 3 times the site's median per m² of road,
    or under a fifth of it, is warned (once at least 10 cities cite one), as
    is one whose last fiscal year is over 2 years ago or not given. The
    source needs another look; the figure may be right.
  - VERSIONS: hexgrid.geojson, hex-metrics.json and compare.json carry the
    format version this binary's page reads; another fails: re-export.
  - BUILD: with --built-by, the site was exported by that pvmt version;
    another fails: re-export.

Exits non-zero if any check FAILs. With --strict, warnings fail too.`,
		Example: `  # Validate the default ./site tree
  pvmt check-site

  # Validate a specific built tree
  pvmt check-site ./site

  # Treat warnings as failures (CI gate)
  pvmt check-site --strict

  # Refuse a site another version exported
  pvmt check-site --built-by v0.7.0

  # Only the warnings and failures, as JSON
  pvmt check-site --json check,status,message \
      --jq '.[] | select(.status != "pass")'`,
		Args: cobra.MaximumNArgs(1),
		ValidArgsFunction: func(_ *cobra.Command, args []string, _ string) ([]cobra.Completion, cobra.ShellCompDirective) {
			if len(args) > 0 {
				return nil, cobra.ShellCompDirectiveNoFileComp
			}
			return nil, cobra.ShellCompDirectiveFilterDirs
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.Dir = "site"
			if len(args) == 1 {
				opts.Dir = args[0]
			}
			if runF != nil {
				return runF(cmd.Context(), opts)
			}
			return runCheckSite(cmd.Context(), opts)
		},
	}

	cmd.Flags().BoolVar(&opts.Strict, "strict", false, "Treat warnings as failures")
	cmd.Flags().StringVar(&opts.BuiltBy, "built-by", "", "Fail unless this pvmt `version` exported the site")
	cmdutil.AddJSONFlags(cmd, &opts.Exporter, resultFields.Names())

	return cmd
}

func runCheckSite(ctx context.Context, opts *Options) error {
	r := newRunner(opts.IO, opts.Strict)
	r.assets, r.exporter, r.now = opts.Assets, opts.Exporter, opts.Now

	st, err := discoverSite(opts.Dir)
	if err != nil {
		return err
	}

	// The checks are CPU/IO bound and run sequentially; interleave a
	// cancellation probe so a SIGINT aborts promptly instead of grinding
	// through every remaining check.
	checks := []func(*site){
		r.checkStructure,
		r.checkReferences,
		r.checkWasmFreshness,
		func(s *site) { r.checkHygiene(ctx, s) },
		func(s *site) { r.checkConstraints(ctx, s) },
		func(s *site) { r.checkSizes(ctx, s) },
		r.checkReasonableness,
		r.checkConsistency,
		r.checkCoverage,
		r.checkDecays,
		r.checkBudgets,
		r.checkVersions,
		func(s *site) { r.checkBuild(s, opts.BuiltBy) },
	}
	for i, check := range checks {
		if cerr := ctx.Err(); cerr != nil {
			// An interrupted run that has ALREADY recorded a failure must
			// still finish: finish() is the only thing that prints the tally,
			// and the only thing that converts those failures into
			// cmdutil.ErrSilent. Returning the ctx error directly made
			// check-site stream its FAIL lines and print no summary.
			// Main installs signal.NotifyContext, so
			// the first Ctrl-C reaches exactly here rather than killing the
			// process.
			//
			// With nothing recorded there is no verdict to report, so a clean
			// interrupt stays quiet — but it is still an
			// interrupt, so the bare ctx error is returned and exitCode maps it
			// to 1 — never 0, or `pvmt check-site && deploy` would publish a
			// site whose remaining checks never ran.
			//
			// The interrupted tally names how many checks never ran, so it
			// cannot be mistaken for a completed audit.
			if r.failing() {
				r.skipped, r.total = len(checks)-i, len(checks)
				return r.finish()
			}
			return cerr
		}
		check(st)
	}

	return r.finish()
}

// runner accumulates pass/warn/fail results and streams a one-line verdict per
// check to the user, or with --json collects them as rows. finish() prints
// the summary (on stderr beside --json) and returns ErrSilent (which the
// top-level runner maps to exit 1 without reprinting) when anything failed.
type runner struct {
	io     *iostreams.IOStreams
	strict bool
	assets func() (*export.Assets, error) // see Options.Assets
	now    func() time.Time               // see Options.Now
	// exporter is --json's (nil: stream text); results holds the rows.
	exporter cmdutil.Exporter
	results  []result
	pass     int
	warn     int
	fail     int
	// skipped and total are set only by an interrupted run: skipped is how
	// many of the total checks never ran. finish() reports them so a partial
	// tally does not read like a full audit.
	skipped int
	total   int
}

func newRunner(io *iostreams.IOStreams, strict bool) *runner {
	return &runner{io: io, strict: strict}
}

func (r *runner) passf(check checkName, format string, a ...any) {
	r.pass++
	r.record(check, "pass", fmt.Sprintf(format, a...))
}

func (r *runner) warnf(check checkName, format string, a ...any) {
	r.warn++
	r.record(check, "warn", fmt.Sprintf(format, a...))
}

func (r *runner) failf(check checkName, format string, a ...any) {
	r.fail++
	r.record(check, "fail", fmt.Sprintf(format, a...))
}

// record streams one verdict line ("PASS  structure: ..."), or keeps it as
// a --json row.
func (r *runner) record(check checkName, status, msg string) {
	if r.exporter == nil {
		fmt.Fprintf(r.io.Out, "%-4s  %s: %s\n", strings.ToUpper(status), strings.ReplaceAll(string(check), "_", " "), msg)
		return
	}
	r.results = append(r.results, result{Check: check, Status: status, Message: msg})
}

// failing reports whether the results recorded so far already amount to a
// non-zero verdict. Shared with finish() so the two cannot disagree about what
// counts as a failure — the cancellation path keys off this to decide whether
// an interrupted run still owes the user a summary.
func (r *runner) failing() bool {
	return r.fail > 0 || (r.strict && r.warn > 0)
}

func (r *runner) finish() error {
	w := r.io.Out
	if r.exporter != nil {
		rows := r.results
		if rows == nil {
			rows = []result{}
		}
		if err := cmdutil.WriteRows(r.io, r.exporter, rows); err != nil {
			return err
		}
		w = r.io.ErrOut
	}
	fmt.Fprintf(w, "\n%d passed, %d warnings, %d failed\n", r.pass, r.warn, r.fail)
	if r.skipped > 0 {
		fmt.Fprintf(w, "interrupted: %d of %d checks not run\n", r.skipped, r.total)
	}
	if r.fail > 0 {
		return cmdutil.ErrSilent
	}
	if r.strict && r.warn > 0 {
		fmt.Fprintln(w, "--strict: warnings treated as failures")
		return cmdutil.ErrSilent
	}
	return nil
}
