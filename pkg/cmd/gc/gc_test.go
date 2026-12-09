package gc

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/jcrussell/solvent-streets/internal/config"
	"github.com/jcrussell/solvent-streets/internal/db"
	"github.com/jcrussell/solvent-streets/internal/db/dbtest"
	"github.com/jcrussell/solvent-streets/internal/hint"
	"github.com/jcrussell/solvent-streets/pkg/cmd/prompt"
	"github.com/jcrussell/solvent-streets/pkg/cmdutil"
	"github.com/jcrussell/solvent-streets/pkg/iostreams"
)

func resolveCitiesFunc(cities []config.CityConfig) func() ([]config.CityConfig, error) {
	return func() ([]config.CityConfig, error) { return cities, nil }
}

func rootDBFunc(root db.RootStorer) func() (db.RootStorer, error) {
	return func() (db.RootStorer, error) { return root, nil }
}

// reportWithCounts builds a GCReport whose total is non-zero so the run
// proceeds past the "nothing to collect" short-circuit.
func reportWithCounts() *db.GCReport {
	return &db.GCReport{
		StaleFeatures:    3,
		OrphanRuns:       1,
		OrphanRunResults: db.GCResultCounts{CityMetrics: 6, HexMetrics: 2},
	}
}

// TestNewCmdGC_RunFInjection pins the test-injection seam.
func TestNewCmdGC_RunFInjection(t *testing.T) {
	ios, _, _, _ := iostreams.Test()
	f := &cmdutil.Factory{IOStreams: ios}
	called := false
	cmd := NewCmdGC(f, func(context.Context, *Options) error {
		called = true
		return nil
	})
	cmd.SetArgs([]string{})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if !called {
		t.Error("runF was not called")
	}
}

// TestKeepSourcesFor verifies the config -> source-set mapping that decides
// which feature source_api values gc treats as keepers (mirrors ingest).
func TestKeepSourcesFor(t *testing.T) {
	cases := []struct {
		name          string
		city          config.CityConfig
		sweepDisabled bool
		want          []string
	}{
		// "arcgis" is kept only when ArcGISURL is set — removing arcgis_url is
		// the unambiguous case gc advertises, and it stays sweepable.
		{"overpass flag on", config.CityConfig{Overpass: true}, false, []string{"overpass"}},
		{"overpass+arcgis", config.CityConfig{Overpass: true, ArcGISURL: "https://x"}, false, []string{"overpass", "arcgis"}},
		// overpass=false + an ArcGIS URL KEEPS overpass by default.
		// `overpass` defaults to false and older
		// releases ingested overpass regardless, so a user who never touched
		// the flag holds real data here, not orphans.
		{"arcgis url, overpass flag off", config.CityConfig{Overpass: false, ArcGISURL: "https://x"}, false, []string{"overpass", "arcgis"}},
		// The explicit opt-in is what drops it — for the user who really did
		// flip overpass=false and wants the old rows gone.
		{"arcgis url, overpass off, opt-in", config.CityConfig{Overpass: false, ArcGISURL: "https://x"}, true, []string{"arcgis"}},
		// The opt-in cannot drop a source the city actually enables.
		{"overpass on, opt-in", config.CityConfig{Overpass: true, ArcGISURL: "https://x"}, true, []string{"overpass", "arcgis"}},
		// Empty config under the opt-in keeps nothing; config validation forbids
		// this combination for a real city, so keepSourcesFor is only ever
		// handed valid cities. Without the opt-in it still keeps overpass, which
		// is what stops an empty keep set from reaching GCSweep.
		{"none configured, opt-in", config.CityConfig{}, true, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := keepSourcesFor(tc.city, tc.sweepDisabled)
			if strings.Join(got, ",") != strings.Join(tc.want, ",") {
				t.Errorf("keepSourcesFor = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestRunGC_ArcGISOnlyKeepsOverpassByDefault: a city
// with Overpass:false and an ArcGIS URL must NOT have its overpass rows swept
// unless the user opts in.
//
// The regression this guards is silent data loss on upgrade, not a wrong count.
// `overpass` defaults to false and validateCityFields accepts a city that sets
// arcgis_url and omits it, while older releases appended OverpassSource
// unconditionally. So a user who never touched the flag can hold a full set of
// real overpass rows, and a keep set that mirrors ingest.AllSources exactly
// would delete every one of them on the first `pvmt gc --yes` after an upgrade
// — surfacing only as a smaller paved area on the next compute.
func TestRunGC_ArcGISOnlyKeepsOverpassByDefault(t *testing.T) {
	cities := []config.CityConfig{{Name: "Alpha", Overpass: false, ArcGISURL: "https://x"}}
	var sweptKeep []string
	root := &dbtest.MockRootStore{
		EnsureCityFunc: func(context.Context, string, string, string) (int64, error) { return 1, nil },
		ForCityFunc: func(int64) db.Store {
			return &dbtest.MockStore{
				GCScanFunc: func(_ context.Context, keep []string) (*db.GCReport, error) {
					return reportWithCounts(), nil
				},
				GCSweepFunc: func(_ context.Context, keep []string) (*db.GCReport, error) {
					sweptKeep = keep
					return reportWithCounts(), nil
				},
			}
		},
	}
	ios, _, _, _ := iostreams.Test()
	opts := &Options{
		IO:            ios,
		RootDB:        rootDBFunc(root),
		ResolveCities: resolveCitiesFunc(cities),
		Yes:           true,
	}
	if err := runGC(context.Background(), opts); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(sweptKeep, "overpass") {
		t.Errorf("GCSweep keep = %v, want it to CONTAIN overpass; "+
			"overpass rows on an overpass=false city are not orphans by default", sweptKeep)
	}
	if !slices.Contains(sweptKeep, "arcgis") {
		t.Errorf("GCSweep keep = %v, want it to contain arcgis", sweptKeep)
	}
}

// TestRunGC_RetainedCountFailureIsNotFatal:
// retainedOverpassRows issues a SECOND GCScan purely to derive the cosmetic
// "kept (overpass off)" line. A query that feeds nothing but an informational
// message must not fail a gc run whose real scan — and whole sweep —
// succeeded: it warns and carries on.
//
// The city deliberately omits overpass and sets arcgis_url: that is the only
// shape for which retainedOverpassRows touches the DB at all (it returns
// (0, nil) up front when sweepDisabled || city.Overpass).
func TestRunGC_RetainedCountFailureIsNotFatal(t *testing.T) {
	cities := []config.CityConfig{{Name: "Alpha", Overpass: false, ArcGISURL: "https://x"}}
	scans := 0
	swept := false
	root := &dbtest.MockRootStore{
		EnsureCityFunc: func(context.Context, string, string, string) (int64, error) { return 1, nil },
		ForCityFunc: func(int64) db.Store {
			return &dbtest.MockStore{
				GCScanFunc: func(_ context.Context, keep []string) (*db.GCReport, error) {
					scans++
					if scans == 1 {
						return reportWithCounts(), nil // the primary scan succeeds
					}
					return nil, errors.New("boom") // the cosmetic rescan does not
				},
				GCSweepFunc: func(_ context.Context, keep []string) (*db.GCReport, error) {
					swept = true
					return reportWithCounts(), nil
				},
			}
		},
	}
	ios, _, _, errOut := iostreams.Test()
	opts := &Options{
		IO:            ios,
		RootDB:        rootDBFunc(root),
		ResolveCities: resolveCitiesFunc(cities),
		Yes:           true,
	}
	if err := runGC(context.Background(), opts); err != nil {
		t.Fatalf("runGC = %v, want nil; a cosmetic rescan must not fail the run", err)
	}
	if scans < 2 {
		t.Fatalf("GCScan called %d time(s); the test never exercised the rescan path", scans)
	}
	if !swept {
		t.Error("GCSweep was not called; the run aborted before doing its real work")
	}
	if !strings.Contains(errOut.String(), "warning:") {
		t.Errorf("no warning printed for the failed rescan:\n%s", errOut.String())
	}
}

// TestRunGC_SweepDisabledSourcesDropsOverpass pins the other half: the explicit
// opt-in is what makes an overpass=false city's overpass rows sweepable, for the
// user who really did flip the flag.
func TestRunGC_SweepDisabledSourcesDropsOverpass(t *testing.T) {
	cities := []config.CityConfig{{Name: "Alpha", Overpass: false, ArcGISURL: "https://x"}}
	var sweptKeep []string
	root := &dbtest.MockRootStore{
		EnsureCityFunc: func(context.Context, string, string, string) (int64, error) { return 1, nil },
		ForCityFunc: func(int64) db.Store {
			return &dbtest.MockStore{
				GCScanFunc: func(_ context.Context, keep []string) (*db.GCReport, error) {
					if slices.Contains(keep, "overpass") {
						t.Errorf("GCScan keep = %v, want it NOT to contain overpass under the opt-in", keep)
					}
					return reportWithCounts(), nil
				},
				GCSweepFunc: func(_ context.Context, keep []string) (*db.GCReport, error) {
					sweptKeep = keep
					return reportWithCounts(), nil
				},
			}
		},
	}
	ios, _, _, _ := iostreams.Test()
	opts := &Options{
		IO:                   ios,
		RootDB:               rootDBFunc(root),
		ResolveCities:        resolveCitiesFunc(cities),
		Yes:                  true,
		SweepDisabledSources: true,
	}
	if err := runGC(context.Background(), opts); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(sweptKeep, "overpass") {
		t.Errorf("GCSweep keep = %v, want it NOT to contain overpass", sweptKeep)
	}
	if !slices.Contains(sweptKeep, "arcgis") {
		t.Errorf("GCSweep keep = %v, want it to contain arcgis", sweptKeep)
	}
}

// TestRunGC_ReportsRetainedOverpassRows pins that the rows gc holds back are
// NAMED rather than silently omitted: the scan re-runs with the strict keep set,
// diffs the stale counts, and prints the difference with the remedy.
//
// Without this line the report reads as "3 stale features" whether or not
// another 7 rows were spared, and a user with a genuinely stale overpass source
// would have no way to find out gc is not going to clean it.
func TestRunGC_ReportsRetainedOverpassRows(t *testing.T) {
	cities := []config.CityConfig{{Name: "Alpha", Overpass: false, ArcGISURL: "https://x"}}
	root := &dbtest.MockRootStore{
		EnsureCityFunc: func(context.Context, string, string, string) (int64, error) { return 1, nil },
		ForCityFunc: func(int64) db.Store {
			return &dbtest.MockStore{
				GCScanFunc: func(_ context.Context, keep []string) (*db.GCReport, error) {
					// The strict pass (no "overpass") finds 7 more stale rows
					// than the safe one; those 7 are the retained overpass rows.
					if slices.Contains(keep, "overpass") {
						return &db.GCReport{StaleFeatures: 3}, nil
					}
					return &db.GCReport{StaleFeatures: 10}, nil
				},
			}
		},
	}
	ios, _, stdout, _ := iostreams.Test()
	opts := &Options{
		IO:            ios,
		RootDB:        rootDBFunc(root),
		ResolveCities: resolveCitiesFunc(cities),
		DryRun:        true,
	}
	if err := runGC(context.Background(), opts); err != nil {
		t.Fatal(err)
	}
	out := stdout.String()
	// A row of the report counts the 7 rows kept, beside the 3 reported
	// stale, and names the source they belong to.
	var kept string
	for line := range strings.SplitSeq(out, "\n") {
		if slices.Contains(strings.Fields(line), "7") {
			kept = line
		}
	}
	if !strings.Contains(kept, "overpass") {
		t.Errorf("report did not count the 7 retained overpass rows:\n%s", out)
	}
	if !strings.Contains(out, "--sweep-disabled-sources") {
		t.Errorf("report did not name the remedy flag:\n%s", out)
	}
}

// TestRunGC_DryRunScansButDoesNotSweep pins the dry-run contract: GCScan is
// called, GCSweep is NOT, nothing is deleted, and the per-table counts are
// reported.
func TestRunGC_DryRunScansButDoesNotSweep(t *testing.T) {
	cities := []config.CityConfig{{Name: "Alpha", Overpass: true}}
	var scanned, swept bool
	root := &dbtest.MockRootStore{
		EnsureCityFunc: func(context.Context, string, string, string) (int64, error) { return 1, nil },
		ForCityFunc: func(int64) db.Store {
			return &dbtest.MockStore{
				GCScanFunc: func(_ context.Context, keep []string) (*db.GCReport, error) {
					scanned = true
					if len(keep) != 1 || keep[0] != "overpass" {
						t.Errorf("keepSources = %v, want [overpass]", keep)
					}
					return reportWithCounts(), nil
				},
				GCSweepFunc: func(context.Context, []string) (*db.GCReport, error) {
					swept = true
					return &db.GCReport{}, nil
				},
			}
		},
	}
	ios, _, stdout, stderr := iostreams.Test()
	opts := &Options{
		IO:            ios,
		RootDB:        rootDBFunc(root),
		ResolveCities: resolveCitiesFunc(cities),
		DryRun:        true,
	}
	if err := runGC(context.Background(), opts); err != nil {
		t.Fatal(err)
	}
	if !scanned {
		t.Error("GCScan was not called")
	}
	if swept {
		t.Error("GCSweep was called during --dry-run")
	}
	if got := stderr.String(); got != "" {
		t.Errorf("stderr should be empty; got: %q", got)
	}
	out := stdout.String()
	// The report heads each city with its slug, even for one city.
	if !strings.Contains(out, "=== alpha ===") {
		t.Errorf("report lacks the city's header:\n%s", out)
	}
	// Each table's count is a row ending in it, and the summary gives the
	// total across them.
	lines := strings.Split(strings.TrimSpace(out), "\n")
	endsWith := func(count string) bool {
		return slices.ContainsFunc(lines, func(l string) bool {
			f := strings.Fields(l)
			return len(f) > 1 && f[len(f)-1] == count
		})
	}
	if !endsWith("3") || !strings.Contains(out, "city=6") {
		t.Errorf("report lacks the 3 stale features or the 6 city metrics:\n%s", out)
	}
	if total := strconv.Itoa(reportWithCounts().Total()); !strings.Contains(lines[len(lines)-1], total) {
		t.Errorf("summary %q lacks the total %s", lines[len(lines)-1], total)
	}
}

// TestRunGC_YesSweeps pins that --yes skips the prompt and calls GCSweep.
func TestRunGC_YesSweeps(t *testing.T) {
	cities := []config.CityConfig{{Name: "Alpha", Overpass: true}}
	var swept bool
	root := &dbtest.MockRootStore{
		EnsureCityFunc: func(context.Context, string, string, string) (int64, error) { return 1, nil },
		ForCityFunc: func(int64) db.Store {
			return &dbtest.MockStore{
				GCScanFunc:  func(context.Context, []string) (*db.GCReport, error) { return reportWithCounts(), nil },
				GCSweepFunc: func(context.Context, []string) (*db.GCReport, error) { swept = true; return reportWithCounts(), nil },
			}
		},
	}
	ios, _, stdout, _ := iostreams.Test()
	opts := &Options{
		IO:            ios,
		RootDB:        rootDBFunc(root),
		ResolveCities: resolveCitiesFunc(cities),
		Yes:           true,
	}
	if err := runGC(context.Background(), opts); err != nil {
		t.Fatal(err)
	}
	if !swept {
		t.Error("GCSweep was not called with --yes")
	}
	// The report says what was collected: the total, from which city.
	out := stdout.String()
	if total := strconv.Itoa(reportWithCounts().Total()); !strings.Contains(out, total) || !strings.Contains(out, "alpha") {
		t.Errorf("expected the %s rows collected from alpha on stdout, got: %s", total, out)
	}
}

// TestRunGC_NoTTYWithoutYesIsFlagError: with orphans
// to collect, no TTY, and no --yes, gc refuses with a --yes hint and never
// sweeps.
func TestRunGC_NoTTYWithoutYesIsFlagError(t *testing.T) {
	cities := []config.CityConfig{{Name: "Alpha", Overpass: true}}
	var swept bool
	root := &dbtest.MockRootStore{
		EnsureCityFunc: func(context.Context, string, string, string) (int64, error) { return 1, nil },
		ForCityFunc: func(int64) db.Store {
			return &dbtest.MockStore{
				GCScanFunc:  func(context.Context, []string) (*db.GCReport, error) { return reportWithCounts(), nil },
				GCSweepFunc: func(context.Context, []string) (*db.GCReport, error) { swept = true; return &db.GCReport{}, nil },
			}
		},
	}
	ios, _, _, _ := iostreams.Test() // stdin TTY defaults to false
	opts := &Options{
		IO:            ios,
		RootDB:        rootDBFunc(root),
		ResolveCities: resolveCitiesFunc(cities),
	}
	err := runGC(context.Background(), opts)
	if _, ok := errors.AsType[*cmdutil.FlagError](err); !ok {
		t.Fatalf("want *cmdutil.FlagError, got %T: %v", err, err)
	}
	var he *hint.ErrHint
	if !errors.As(err, &he) || !strings.Contains(he.Hint, "--yes") {
		t.Errorf("expected --yes hint, got: %v", err)
	}
	if swept {
		t.Error("GCSweep was called despite refusal")
	}
}

// TestRunGC_NothingToCollect verifies the no-op path: a zero-total report
// short-circuits before any prompt or sweep.
func TestRunGC_NothingToCollect(t *testing.T) {
	cities := []config.CityConfig{{Name: "Alpha", Overpass: true}}
	var swept bool
	root := &dbtest.MockRootStore{
		EnsureCityFunc: func(context.Context, string, string, string) (int64, error) { return 1, nil },
		ForCityFunc: func(int64) db.Store {
			return &dbtest.MockStore{
				GCScanFunc:  func(context.Context, []string) (*db.GCReport, error) { return &db.GCReport{}, nil },
				GCSweepFunc: func(context.Context, []string) (*db.GCReport, error) { swept = true; return &db.GCReport{}, nil },
			}
		},
	}
	ios, _, stdout, _ := iostreams.Test()
	ios.SetStdinTTY(true) // would prompt — must not, nothing to do
	opts := &Options{
		IO:            ios,
		Prompter:      &prompt.Stub{}, // zero confirms queued: a prompt would panic
		RootDB:        rootDBFunc(root),
		ResolveCities: resolveCitiesFunc(cities),
	}
	if err := runGC(context.Background(), opts); err != nil {
		t.Fatal(err)
	}
	if swept {
		t.Error("GCSweep was called when there was nothing to collect")
	}
	// The scan is still reported, under the city's header, and after its
	// indented rows a closing line says there was nothing to do.
	lines := strings.Split(strings.TrimSpace(stdout.String()), "\n")
	last := lines[len(lines)-1]
	if !strings.Contains(stdout.String(), "=== alpha ===") || strings.HasPrefix(last, " ") || strings.HasPrefix(last, "===") {
		t.Errorf("expected the city's (empty) report and a closing line on stdout, got: %s", stdout.String())
	}
}

// TestRunGC_PromptCancelDoesNotSweep pins the "no" branch: declining the
// prompt returns ErrCancel and never sweeps.
func TestRunGC_PromptCancelDoesNotSweep(t *testing.T) {
	cities := []config.CityConfig{{Name: "Alpha", Overpass: true}}
	var swept bool
	root := &dbtest.MockRootStore{
		EnsureCityFunc: func(context.Context, string, string, string) (int64, error) { return 1, nil },
		ForCityFunc: func(int64) db.Store {
			return &dbtest.MockStore{
				GCScanFunc:  func(context.Context, []string) (*db.GCReport, error) { return reportWithCounts(), nil },
				GCSweepFunc: func(context.Context, []string) (*db.GCReport, error) { swept = true; return &db.GCReport{}, nil },
			}
		},
	}
	ios, _, _, _ := iostreams.Test()
	ios.SetStdinTTY(true)
	opts := &Options{
		IO:            ios,
		Prompter:      &prompt.Stub{Confirms: []bool{false}},
		RootDB:        rootDBFunc(root),
		ResolveCities: resolveCitiesFunc(cities),
	}
	err := runGC(context.Background(), opts)
	if !errors.Is(err, cmdutil.ErrCancel) {
		t.Errorf("want ErrCancel, got: %v", err)
	}
	if swept {
		t.Error("GCSweep was called after the user declined")
	}
}

// rowRecorder is an Exporter that keeps the rows it is given.
type rowRecorder struct {
	fields []string
	rows   []map[string]any
	writes int
}

func (r *rowRecorder) Fields() []string { return r.fields }
func (r *rowRecorder) Write(_ *iostreams.IOStreams, rows []map[string]any) error {
	r.rows, r.writes = rows, r.writes+1
	return nil
}

// TestRunGC_JSON: --json writes one row per city, from the scan on a dry run
// and from the sweep otherwise, and no text report.
func TestRunGC_JSON(t *testing.T) {
	cities := []config.CityConfig{{Name: "Alpha", Overpass: true}, {Name: "Beta", ArcGISURL: "https://example.test/arcgis"}}
	root := &dbtest.MockRootStore{
		EnsureCityFunc: func(context.Context, string, string, string) (int64, error) { return 1, nil },
		ForCityFunc: func(int64) db.Store {
			return &dbtest.MockStore{
				GCScanFunc:  func(context.Context, []string) (*db.GCReport, error) { return reportWithCounts(), nil },
				GCSweepFunc: func(context.Context, []string) (*db.GCReport, error) { return reportWithCounts(), nil },
			}
		},
	}
	for _, dryRun := range []bool{true, false} {
		ios, _, stdout, _ := iostreams.Test()
		rec := &rowRecorder{fields: gcFields.Names()}
		opts := &Options{
			IO:            ios,
			RootDB:        rootDBFunc(root),
			ResolveCities: resolveCitiesFunc(cities),
			DryRun:        dryRun,
			Yes:           true,
			Exporter:      rec,
		}
		if err := runGC(context.Background(), opts); err != nil {
			t.Fatal(err)
		}
		if stdout.Len() != 0 {
			t.Errorf("dry run %v: text report beside --json: %q", dryRun, stdout.String())
		}
		if rec.writes != 1 || len(rec.rows) != 2 {
			t.Fatalf("dry run %v: %d writes of %v, want one write of two rows", dryRun, rec.writes, rec.rows)
		}
		r := rec.rows[1]
		if r["city"] != "beta" || r["stale_feature_count"] != 3 || r["orphan_city_metric_count"] != 6 || r["deleted"] != !dryRun {
			t.Errorf("dry run %v: row = %v", dryRun, r)
		}
		if _, ok := r["kept_feature_count"]; ok == !dryRun {
			t.Errorf("dry run %v: kept_feature_count present = %v, want only on a scan", dryRun, ok)
		}
		if _, ok := rec.rows[0]["kept_feature_count"]; ok {
			t.Errorf("dry run %v: kept_feature_count on a city with overpass on, which holds nothing back", dryRun)
		}
	}
}

// TestRunGC_JSONSweepFailsPartway: a sweep that fails on a later city still
// writes the --json rows of the cities it already swept, then fails.
func TestRunGC_JSONSweepFailsPartway(t *testing.T) {
	cities := []config.CityConfig{{Name: "Alpha", Overpass: true}, {Name: "Beta", Overpass: true}}
	ids := map[string]int64{"alpha": 1, "beta": 2}
	boom := errors.New("disk full")
	root := &dbtest.MockRootStore{
		EnsureCityFunc: func(_ context.Context, slug, _, _ string) (int64, error) { return ids[slug], nil },
		ForCityFunc: func(id int64) db.Store {
			return &dbtest.MockStore{
				GCScanFunc: func(context.Context, []string) (*db.GCReport, error) { return reportWithCounts(), nil },
				GCSweepFunc: func(context.Context, []string) (*db.GCReport, error) {
					if id == 2 {
						return nil, boom
					}
					return reportWithCounts(), nil
				},
			}
		},
	}
	ios, _, _, _ := iostreams.Test()
	rec := &rowRecorder{fields: gcFields.Names()}
	opts := &Options{IO: ios, RootDB: rootDBFunc(root), ResolveCities: resolveCitiesFunc(cities), Yes: true, Exporter: rec}
	if err := runGC(context.Background(), opts); !errors.Is(err, boom) {
		t.Fatalf("err = %v, want the sweep failure", err)
	}
	if len(rec.rows) != 1 || rec.rows[0]["city"] != "alpha" || rec.rows[0]["deleted"] != true {
		t.Errorf("rows = %v, want alpha's sweep", rec.rows)
	}
}
