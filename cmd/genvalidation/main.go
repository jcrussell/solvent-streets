// Command genvalidation regenerates the validation figures that come from a
// computed database: the paved areas of pkg/cmd/validate/reference.json, the
// cohorts of the budgeted backtest fixture
// (internal/forecast/testdata/mtc_budgeted_backtest.json), and the generated
// regions of docs/validation.md (the §1 pavement-area table and the §2
// budgeted-backtest table). Run it from the repository root, after a full
// compute, with `make validation-figures`, and review the diff.
//
// It reads the database read-only (db.OpenReadOnly) through the cities of
// examples/bay-area-ca, from the newest snapshot by default. The figures the
// page's prose quotes are printed to stderr for the maintainer to check; the
// tool never rewrites prose.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/jcrussell/solvent-streets/internal/config"
	"github.com/jcrussell/solvent-streets/internal/db"
	"github.com/jcrussell/solvent-streets/internal/export"
	"github.com/jcrussell/solvent-streets/internal/forecast"
	"github.com/jcrussell/solvent-streets/internal/paths"
	"github.com/jcrussell/solvent-streets/internal/resource"
	"github.com/jcrussell/solvent-streets/internal/results"
	"github.com/jcrussell/solvent-streets/pkg/cmd/validate"
)

// The files the generator rewrites, relative to the repository root.
const (
	referencePath  = "pkg/cmd/validate/reference.json"
	backtestPath   = "internal/forecast/testdata/mtc_budgeted_backtest.json"
	validationPath = "docs/validation.md"
)

type options struct {
	configDir string
	dbPath    string
	snapshot  string
	latest    bool
	check     bool
}

func main() {
	var opts options
	flag.StringVar(&opts.configDir, "config", "examples/bay-area-ca", "directory of the pvmt.toml whose cities are read")
	flag.StringVar(&opts.dbPath, "db", "", "database to read (default: pvmt's data directory)")
	flag.StringVar(&opts.snapshot, "snapshot", "", "snapshot to read (default: the newest)")
	flag.BoolVar(&opts.latest, "latest", false, "read each city's latest compute instead of a snapshot")
	flag.BoolVar(&opts.check, "check", false, "write nothing; exit 1 if any file would change")
	flag.Parse()
	if flag.NArg() > 0 {
		fmt.Fprintf(os.Stderr, "genvalidation: unexpected arguments %q\n", flag.Args())
		os.Exit(2)
	}
	if opts.latest && opts.snapshot != "" {
		fmt.Fprintln(os.Stderr, "genvalidation: --latest and --snapshot are exclusive")
		os.Exit(2)
	}
	changed, err := run(context.Background(), opts, os.Stderr)
	if err != nil {
		fmt.Fprintln(os.Stderr, "genvalidation:", err)
		os.Exit(1)
	}
	if opts.check && changed {
		os.Exit(1)
	}
}

// run reads the figures, renders the files and writes (or, with check,
// compares) them. It reports whether any file differs from what was on disk.
func run(ctx context.Context, opts options, log io.Writer) (bool, error) {
	cfg, err := config.Load(filepath.Join(opts.configDir, "pvmt.toml"))
	if err != nil {
		return false, err
	}
	root, src, err := openSource(ctx, opts, cfg, log)
	if err != nil {
		return false, err
	}
	defer func() { _ = root.Close() }() // a read-only handle

	var raw [3][]byte
	for i, path := range []string{referencePath, backtestPath, validationPath} {
		if raw[i], err = os.ReadFile(path); err != nil {
			return false, err
		}
	}
	refRaw, btRaw, docRaw := raw[0], raw[1], raw[2]

	figs, err := readFigures(ctx, root, cfg, src, neededSlugs(refRaw, btRaw))
	if err != nil {
		return false, err
	}
	out, err := render(refRaw, btRaw, docRaw, figs, log)
	if err != nil {
		return false, err
	}
	return writeOutputs([]fileUpdate{
		{referencePath, refRaw, out.reference},
		{backtestPath, btRaw, out.backtest},
		{validationPath, docRaw, out.doc},
	}, opts.check, log)
}

// openSource opens the database read-only and names the snapshot to read:
// opts.snapshot, else the newest; "" with opts.latest, for the latest compute.
func openSource(ctx context.Context, opts options, cfg *config.Config, log io.Writer) (*db.RootStore, string, error) {
	dbPath := opts.dbPath
	if dbPath == "" {
		p, err := paths.Resolve("pvmt")
		if err != nil {
			return nil, "", err
		}
		dbPath = filepath.Join(p.Data, db.FileName)
	}
	root, err := db.OpenReadOnly(ctx, dbPath)
	if err != nil {
		return nil, "", err
	}
	if opts.latest {
		fmt.Fprintf(log, "reading the latest compute of %s in %s\n", cfg.ConfigID, dbPath)
		return root, "", nil
	}
	src := opts.snapshot
	if src == "" {
		snaps, err := root.ListSnapshots(ctx)
		if err == nil && len(snaps) == 0 {
			err = errors.New("the database has no snapshot; pass --latest to read the latest compute")
		}
		if err != nil {
			_ = root.Close() // a read-only handle
			return nil, "", err
		}
		src = snaps[0].Name // newest first
	}
	fmt.Fprintf(log, "reading snapshot %s of %s in %s\n", src, cfg.ConfigID, dbPath)
	return root, src, nil
}

// fileUpdate is one output file: what is on disk and what it renders to.
type fileUpdate struct {
	path      string
	old, next []byte
}

// writeOutputs writes each file whose content changed, or with check only
// names it, and reports whether any did.
func writeOutputs(files []fileUpdate, check bool, log io.Writer) (bool, error) {
	changed := false
	for _, f := range files {
		if bytes.Equal(f.old, f.next) {
			continue
		}
		changed = true
		if check {
			fmt.Fprintf(log, "%s is out of date\n", f.path)
			continue
		}
		if err := os.WriteFile(f.path, f.next, 0o644); err != nil {
			return changed, err
		}
		fmt.Fprintf(log, "wrote %s\n", f.path)
	}
	if !changed {
		fmt.Fprintln(log, "every file is up to date")
	}
	return changed, nil
}

// neededSlugs is every city the outputs need: the §1 cities and those of the
// two committed files. A file that does not parse adds none here; render
// reports it.
func neededSlugs(refRaw, btRaw []byte) []string {
	var slugs []string
	for _, c := range areaCities {
		slugs = append(slugs, c.Slug)
	}
	if ref, err := parseReference(refRaw); err == nil {
		for _, c := range ref.Cities {
			slugs = append(slugs, c.Slug)
		}
	}
	if bt, err := parseBacktest(btRaw); err == nil {
		for _, c := range bt.Cities {
			slugs = append(slugs, c.Slug)
		}
	}
	slices.Sort(slugs)
	return slices.Compact(slugs)
}

// readFigures reads each city's city-maintained roads from snapshot src, or
// from its latest compute under cfg's settings when src is "". It only reads.
func readFigures(ctx context.Context, root *db.RootStore, cfg *config.Config, src string, slugs []string) (figures, error) {
	figs := figures{}
	for _, slug := range slugs {
		store, err := cityStore(ctx, root, cfg, src, slug)
		if err != nil {
			return nil, err
		}
		f, err := readCity(ctx, store)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", slug, err)
		}
		figs[slug] = f
	}
	return figs, nil
}

// cityStore is the view of slug's results to read: its part of snapshot
// src, or its latest compute under cfg's settings when src is "".
func cityStore(ctx context.Context, root *db.RootStore, cfg *config.Config, src, slug string) (db.Store, error) {
	i := slices.IndexFunc(cfg.Cities, func(c config.CityConfig) bool { return c.Slug() == slug })
	if i < 0 {
		return nil, fmt.Errorf("%s: not a city of %s", slug, cfg.SourcePath)
	}
	city := &cfg.Cities[i]
	id, err := root.LookupCity(ctx, slug, cfg.CityConfigID(city))
	if err != nil {
		return nil, err
	}
	base := root.ForCity(id)
	if src == "" {
		return base.WithLatestCompute(cfg.CityHash(city)), nil
	}
	snapID, err := base.ResolveSnapshot(ctx, src)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", slug, err)
	}
	return base.WithSnapshot(snapID, src), nil
}

// readCity reads one city's city-maintained roads from store: the total that
// export and `pvmt validate` price, the class split the forecast builds its
// cohorts from (results.Load, as export.BuildScopedCohorts reads it), and the
// width basis export's meta.json reports.
func readCity(ctx context.Context, store db.Store) (cityFigures, error) {
	roads := resource.TypeRoads.With(resource.ScopeCity)
	totals, cohorts, err := results.Load(ctx, store, []resource.Type{roads})
	if err != nil {
		return cityFigures{}, err
	}
	total, ok := totals[roads]
	if !ok {
		return cityFigures{}, errors.New("no city-maintained roads computed")
	}
	widths, err := results.LoadRoadWidths(ctx, store, roads)
	if err != nil {
		return cityFigures{}, fmt.Errorf("road widths: %w", err)
	}
	f := cityFigures{Area: total.Area}
	for _, c := range cohorts[roads] {
		f.Cohorts = append(f.Cohorts, forecast.BacktestCohort{Classification: c.Class, Area: c.Area})
	}
	slices.SortFunc(f.Cohorts, func(a, b forecast.BacktestCohort) int {
		return strings.Compare(a.Classification, b.Classification)
	})
	if t := slices.IndexFunc(widths, func(w results.RoadWidth) bool { return w.Class == "" }); t >= 0 {
		f.WidthBasis = export.WidthBasis(widths[t])
	}
	return f, nil
}

// outputs are the rendered files.
type outputs struct {
	reference, backtest, doc []byte
}

// render builds every output from the committed files and figs, and prints
// the figures the page's prose quotes to log.
func render(refRaw, btRaw, docRaw []byte, figs figures, log io.Writer) (outputs, error) {
	var out outputs
	var err error
	var ref validate.Reference
	if out.reference, ref, err = updateReference(refRaw, figs); err != nil {
		return out, err
	}
	var bt forecast.BudgetedBacktest
	if out.backtest, bt, err = updateBacktest(btRaw, figs); err != nil {
		return out, err
	}
	area, span, err := areaTable(figs)
	if err != nil {
		return out, err
	}
	backtest, err := backtestTable(bt)
	if err != nil {
		return out, err
	}
	if out.doc, err = replaceRegion(docRaw, regionPavementArea, area); err != nil {
		return out, err
	}
	if out.doc, err = replaceRegion(out.doc, regionBudgetedBacktest, backtest.table); err != nil {
		return out, err
	}
	proseFigures(log, ref, span, backtest)
	return out, nil
}

// proseFigures prints the figures docs/validation.md quotes in prose (the
// summary, §1, §2, §4 and §6), computed by the code `pvmt validate` runs on
// the regenerated reference data, so the maintainer can check the prose.
func proseFigures(log io.Writer, ref validate.Reference, span [2]float64, bt backtestResult) {
	fmt.Fprintln(log, "\nfigures the prose of docs/validation.md quotes (not rewritten; check them):")
	fmt.Fprintf(log, "  §1 tool area vs a 12-ft travel lane: %.2f–%.2f×\n", span[0], span[1])
	fmt.Fprintf(log, "  §2 budgeted backtest: RMSE %.2f PCI, mean residual %s\n", bt.rmse, signed(bt.bias, 2))
	report := validate.EvaluateReference(ref, validate.DefaultTolerance)
	for _, c := range ref.Cities {
		i := slices.IndexFunc(report.Results, func(r validate.Result) bool { return r.Slug == c.Slug })
		if i < 0 || report.Results[i].Residual == nil {
			continue
		}
		r := report.Results[i]
		fmt.Fprintf(log, "  %s: area %.2fM m²", c.Name, c.PavedAreaSqM/1e6)
		if c.Slug == "berkeley-ca" {
			fmt.Fprintf(log, " (%s%% vs the published %.1fM)",
				signed(100*(c.PavedAreaSqM/berkeleyPublishedAreaSqM-1), 1), berkeleyPublishedAreaSqM/1e6)
		}
		fmt.Fprintf(log, "; break-even $%.1fM (%s%% vs the published $%.1fM), $%.2f/m²·yr\n",
			r.BreakEvenBudget/1e6, signed(100*(*r.Residual), 1), c.PublishedBreakEvenBudget/1e6, r.BreakEvenPerSqM)
	}
}

// parseReference and parseBacktest parse the committed files.
func parseReference(raw []byte) (validate.Reference, error) {
	var ref validate.Reference
	err := json.Unmarshal(raw, &ref)
	return ref, err
}

func parseBacktest(raw []byte) (forecast.BudgetedBacktest, error) {
	var bt forecast.BudgetedBacktest
	err := json.Unmarshal(raw, &bt)
	return bt, err
}
