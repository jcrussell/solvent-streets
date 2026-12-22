package cmdutil_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"testing"

	"github.com/jcrussell/solvent-streets/internal/config"
	"github.com/jcrussell/solvent-streets/internal/db"
	"github.com/jcrussell/solvent-streets/internal/db/dbtest"
	"github.com/jcrussell/solvent-streets/internal/hint"
	"github.com/jcrussell/solvent-streets/internal/logs"
	"github.com/jcrussell/solvent-streets/pkg/cmdutil"
	"github.com/jcrussell/solvent-streets/pkg/iostreams"

	"github.com/spf13/cobra"
)

// TestForEachCity pins the multi-city iteration contract used by every
// `pvmt all *` subcommand:
//
//   - Single configured city: callback runs once, no city-header chatter on
//     ErrOut (so a single-city user doesn't see the multi-city framing).
//   - Multiple cities: each gets a header on ErrOut and the callback runs
//     for every one, even if an earlier callback errored.
//   - cmdutil.ErrNoResults from the callback: silently skipped — that city
//     simply had nothing to report, not a failure.
//   - Any other error: aggregated via errors.Join and surfaced, so the
//     caller sees the full picture and `errors.Is` reaches each underlying
//     error.
//   - CityFlagSet → Factory.Cities returns only the selected city and
//     ForEachCity drives the callback once.
//
// Today this contract is enforced only by hand inspection (pkg/cmd/all has
// 0% coverage). A regression — say, returning early on the first error or
// stopping at ErrNoResults — would silently change CLI behavior for every
// multi-city user.
func TestForEachCity(t *testing.T) {
	cityA := config.CityConfig{Name: "Alpha"}
	cityB := config.CityConfig{Name: "Beta"}
	cityC := config.CityConfig{Name: "Gamma"}

	newFactory := newCitiesFactory

	t.Run("logger_names_the_city", func(t *testing.T) {
		f, _ := newFactory([]config.CityConfig{cityA, cityB}, false, nil)
		var buf bytes.Buffer
		ctx := logs.WithLogger(context.Background(), slog.New(slog.NewTextHandler(&buf, nil)))
		if err := cmdutil.ForEachCity(ctx, f, func(ctx context.Context, _ *cmdutil.Factory, _ *config.CityConfig) error {
			logs.From(ctx).Info("step")
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if out := buf.String(); !strings.Contains(out, "city=alpha") || !strings.Contains(out, "city=beta") {
			t.Errorf("log records do not name their city:\n%s", out)
		}
	})

	t.Run("single_city_no_header", func(t *testing.T) {
		f, errOut := newFactory([]config.CityConfig{cityA}, false, nil)

		var calls []string
		err := cmdutil.ForEachCity(context.Background(), f, func(ctx context.Context, _ *cmdutil.Factory, city *config.CityConfig) error {
			calls = append(calls, city.Name)
			return nil
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(calls) != 1 || calls[0] != "Alpha" {
			t.Errorf("calls = %v; want [Alpha]", calls)
		}
		if got := errOut(); got != "" {
			t.Errorf("single-city errOut = %q; want empty (no header)", got)
		}
	})

	t.Run("multi_city_each_gets_header", func(t *testing.T) {
		f, errOut := newFactory([]config.CityConfig{cityA, cityB, cityC}, false, nil)

		var calls []string
		err := cmdutil.ForEachCity(context.Background(), f, func(ctx context.Context, _ *cmdutil.Factory, city *config.CityConfig) error {
			calls = append(calls, city.Name)
			return nil
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(calls) != 3 {
			t.Errorf("calls = %v; want all three cities visited", calls)
		}
		out := errOut()
		for _, name := range []string{"Alpha", "Beta", "Gamma"} {
			if !strings.Contains(out, "=== "+name+" ===") {
				t.Errorf("missing header for %q in:\n%s", name, out)
			}
		}
	})

	t.Run("err_no_results_silently_skipped", func(t *testing.T) {
		f, _ := newFactory([]config.CityConfig{cityA, cityB}, false, nil)

		err := cmdutil.ForEachCity(context.Background(), f, func(ctx context.Context, _ *cmdutil.Factory, city *config.CityConfig) error {
			if city.Name == "Alpha" {
				return cmdutil.ErrNoResults
			}
			return nil
		})
		if err != nil {
			t.Errorf("ErrNoResults must be silently skipped; got %v", err)
		}
	})

	t.Run("all_cities_empty_returns_err_no_results", func(t *testing.T) {
		// When EVERY city yields ErrNoResults, the multi-city path must return
		// ErrNoResults (exit 3), matching the single-city path — not silently
		// exit 0.
		f, _ := newFactory([]config.CityConfig{cityA, cityB}, false, nil)

		err := cmdutil.ForEachCity(context.Background(), f, func(ctx context.Context, _ *cmdutil.Factory, _ *config.CityConfig) error {
			return cmdutil.ErrNoResults
		})
		if !errors.Is(err, cmdutil.ErrNoResults) {
			t.Errorf("all-empty multi-city: want ErrNoResults, got %v", err)
		}
	})

	t.Run("single_city_err_no_results_propagates", func(t *testing.T) {
		// The single-city contract ForEachCity's all-empty case now mirrors.
		f, _ := newFactory([]config.CityConfig{cityA}, false, nil)

		err := cmdutil.ForEachCity(context.Background(), f, func(ctx context.Context, _ *cmdutil.Factory, _ *config.CityConfig) error {
			return cmdutil.ErrNoResults
		})
		if !errors.Is(err, cmdutil.ErrNoResults) {
			t.Errorf("single-city ErrNoResults must propagate, got %v", err)
		}
	})

	t.Run("real_error_joined_other_cities_still_run", func(t *testing.T) {
		f, _ := newFactory([]config.CityConfig{cityA, cityB, cityC}, false, nil)
		sentinel := errors.New("boom")

		var calls []string
		err := cmdutil.ForEachCity(context.Background(), f, func(ctx context.Context, _ *cmdutil.Factory, city *config.CityConfig) error {
			calls = append(calls, city.Name)
			if city.Name == "Alpha" {
				return sentinel
			}
			return nil
		})
		if err == nil {
			t.Fatal("expected joined error, got nil")
		}
		if !errors.Is(err, sentinel) {
			t.Errorf("errors.Is(err, sentinel) = false; err = %v", err)
		}
		if len(calls) != 3 {
			t.Errorf("real error must not short-circuit; calls = %v", calls)
		}
	})

	t.Run("canceled_context_stops_before_any_city", func(t *testing.T) {
		f, _ := newFactory([]config.CityConfig{cityA, cityB, cityC}, false, nil)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		var calls []string
		err := cmdutil.ForEachCity(ctx, f, func(ctx context.Context, _ *cmdutil.Factory, city *config.CityConfig) error {
			calls = append(calls, city.Name)
			return nil
		})
		if !errors.Is(err, context.Canceled) {
			t.Errorf("want context.Canceled, got %v", err)
		}
		if len(calls) != 0 {
			t.Errorf("canceled context must run no cities; calls = %v", calls)
		}
	})

	t.Run("canceled_context_honored_single_city", func(t *testing.T) {
		f, _ := newFactory([]config.CityConfig{cityA}, false, nil)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		called := false
		err := cmdutil.ForEachCity(ctx, f, func(ctx context.Context, _ *cmdutil.Factory, _ *config.CityConfig) error {
			called = true
			return nil
		})
		if !errors.Is(err, context.Canceled) {
			t.Errorf("want context.Canceled, got %v", err)
		}
		if called {
			t.Error("canceled context must not invoke fn in single-city path")
		}
	})

	t.Run("city_flag_runs_only_selected_city", func(t *testing.T) {
		f, _ := newFactory([]config.CityConfig{cityA, cityB, cityC}, true, &cityB)

		var calls []string
		err := cmdutil.ForEachCity(context.Background(), f, func(ctx context.Context, _ *cmdutil.Factory, city *config.CityConfig) error {
			calls = append(calls, city.Name)
			return nil
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(calls) != 1 || calls[0] != "Beta" {
			t.Errorf("CityFlagSet should drive single-city run; calls = %v", calls)
		}
	})
}

// TestCityOverride_AmbiguousMatch: when two or more
// [[cities]] resolve to the same slug/name, `--city X` must fail with a clear
// ambiguity error rather than silently operating on the first match. A unique
// match still resolves, and an unknown value still reports "not found".
func TestCityOverride_AmbiguousMatch(t *testing.T) {
	newFactory := func(cities []config.CityConfig) (*cobra.Command, *cmdutil.Factory) {
		cfg := &config.Config{Cities: cities}
		f := &cmdutil.Factory{
			Config:      func() (*config.Config, error) { return cfg, nil },
			CurrentCity: func() (*config.CityConfig, error) { return &cities[0], nil },
		}
		cmd := &cobra.Command{Use: "pvmt"}
		cmdutil.AddCityOverride(cmd, f)
		return cmd, f
	}

	t.Run("ambiguous name errors", func(t *testing.T) {
		cmd, f := newFactory([]config.CityConfig{{Name: "Austin"}, {Name: "Austin"}})
		if err := cmd.PersistentFlags().Set("city", "Austin"); err != nil {
			t.Fatal(err)
		}
		_, err := f.CurrentCity()
		if err == nil {
			t.Fatal("expected ambiguity error, got nil")
		}
		if !strings.Contains(err.Error(), "ambiguous") {
			t.Errorf("expected ambiguity error, got %v", err)
		}
	})

	t.Run("unique match resolves", func(t *testing.T) {
		cmd, f := newFactory([]config.CityConfig{{Name: "Austin"}, {Name: "Oakland"}})
		if err := cmd.PersistentFlags().Set("city", "Oakland"); err != nil {
			t.Fatal(err)
		}
		city, err := f.CurrentCity()
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if city.Name != "Oakland" {
			t.Errorf("got %q, want Oakland", city.Name)
		}
	})

	t.Run("unknown value not found", func(t *testing.T) {
		cmd, f := newFactory([]config.CityConfig{{Name: "Austin"}, {Name: "Oakland"}})
		if err := cmd.PersistentFlags().Set("city", "Nowhere"); err != nil {
			t.Fatal(err)
		}
		_, err := f.CurrentCity()
		_, ok := errors.AsType[*cmdutil.FlagError](err)
		if err == nil || !strings.Contains(err.Error(), "matches no [[cities]] entry") || !ok {
			t.Errorf("expected a not-found usage error, got %v", err)
		}
	})
}

// TestResolveConfigID pins the contract that the helper returns
// cfg.ConfigID, not cfg.SourcePath. This is load-bearing because every
// `pvmt all|status|snapshots` subcommand uses ResolveConfigID to key
// the cities table; keying on SourcePath would leak $HOME paths into the DB
// and break gensite/pvmt-all collation, and would split one city's rows
// across path spellings without breaking any other test.
func TestResolveConfigID(t *testing.T) {
	t.Run("returns ConfigID not SourcePath", func(t *testing.T) {
		cfg := &config.Config{
			ConfigID:   "expected-id",
			SourcePath: "/home/someone/secret/path.toml",
		}
		got := cmdutil.ResolveConfigID(func() (*config.Config, error) { return cfg, nil }, nil)
		if got != "expected-id" {
			t.Errorf("ResolveConfigID = %q, want %q (must be ConfigID, not SourcePath)", got, "expected-id")
		}
	})

	t.Run("nil resolver returns empty string", func(t *testing.T) {
		got := cmdutil.ResolveConfigID(nil, nil)
		if got != "" {
			t.Errorf("ResolveConfigID(nil) = %q, want empty string", got)
		}
	})

	t.Run("resolver error returns empty string", func(t *testing.T) {
		got := cmdutil.ResolveConfigID(func() (*config.Config, error) { return nil, errors.New("boom") }, nil)
		if got != "" {
			t.Errorf("ResolveConfigID on error = %q, want empty string", got)
		}
	})

	// An included city belongs to the file that DECLARED it, not the one that
	// included it — that is what lets a union config read the data its source
	// examples ingested. A nil city keeps the config's own id.
	t.Run("included city keeps its source config id", func(t *testing.T) {
		cfg := &config.Config{ConfigID: "union"}
		included := &config.CityConfig{Name: "Oakland, CA", SourceConfigID: "bay-area-ca"}
		if got := cmdutil.ResolveConfigID(func() (*config.Config, error) { return cfg, nil }, included); got != "bay-area-ca" {
			t.Errorf("ResolveConfigID = %q, want %q (the source config's id)", got, "bay-area-ca")
		}
		direct := &config.CityConfig{Name: "Bend, OR"}
		if got := cmdutil.ResolveConfigID(func() (*config.Config, error) { return cfg, nil }, direct); got != "union" {
			t.Errorf("ResolveConfigID = %q, want %q (a directly-declared city keeps the config's own id)", got, "union")
		}
	})
}

// cityRow is a RowExporter carrying one city's name.
type cityRow struct{ city string }

func (r cityRow) ExportData([]string) map[string]any { return map[string]any{"city": r.city} }

// recordingExporter records every Write so a test can count documents.
type recordingExporter struct{ writes [][]map[string]any }

func (e *recordingExporter) Fields() []string { return []string{"city"} }
func (e *recordingExporter) Write(_ *iostreams.IOStreams, rows []map[string]any) error {
	e.writes = append(e.writes, rows)
	return nil
}

// newCitiesFactory builds a factory over cities, with --city reported as
// set when flagSet and CurrentCity returning current. The second return
// reads what was written to ErrOut.
func newCitiesFactory(cities []config.CityConfig, flagSet bool, current *config.CityConfig) (*cmdutil.Factory, func() string) {
	ios, _, _, errOut := iostreams.Test()
	cfg := &config.Config{Cities: cities}
	f := &cmdutil.Factory{
		IOStreams:   ios,
		Config:      func() (*config.Config, error) { return cfg, nil },
		CityFlagSet: func() bool { return flagSet },
		CurrentCity: func() (*config.CityConfig, error) { return current, nil },
	}
	return f, errOut.String
}

// TestForEachCity_PanicFailsTheCity: a panic in one city's work is that
// city's failure, with its stack on stderr, and the cities after it still
// run; with one city it is the command's error, not a crash.
func TestForEachCity_PanicFailsTheCity(t *testing.T) {
	cities := []config.CityConfig{{Name: "Alpha"}, {Name: "Beta"}, {Name: "Gamma"}}
	work := func(calls *[]string) func(context.Context, *cmdutil.Factory, *config.CityConfig) error {
		return func(_ context.Context, _ *cmdutil.Factory, city *config.CityConfig) error {
			*calls = append(*calls, city.Name)
			if city.Name == "Alpha" {
				panic("bad ring")
			}
			return nil
		}
	}

	t.Run("several_cities", func(t *testing.T) {
		f, errOut := newCitiesFactory(cities, false, nil)
		var calls []string
		err := cmdutil.ForEachCity(context.Background(), f, work(&calls))
		if err == nil || !strings.Contains(err.Error(), "bad ring") || !strings.Contains(err.Error(), "Alpha") {
			t.Errorf("err = %v, want Alpha's panic", err)
		}
		if !slices.Equal(calls, []string{"Alpha", "Beta", "Gamma"}) {
			t.Errorf("cities run = %v, want all three", calls)
		}
		if !strings.Contains(errOut(), "goroutine") {
			t.Errorf("stderr has no stack for the panic:\n%s", errOut())
		}
	})

	t.Run("one_city", func(t *testing.T) {
		f, _ := newCitiesFactory(cities[:1], false, nil)
		var calls []string
		err := cmdutil.ForEachCity(context.Background(), f, work(&calls))
		if err == nil || !strings.Contains(err.Error(), "bad ring") {
			t.Errorf("err = %v, want the panic as an error", err)
		}
	})
}

// TestForEachCity_StopsEarly pins the failures that end a multi-city run
// instead of being collected per city: a cancellation surfaced by a city, and
// a database that will not open.
func TestForEachCity_StopsEarly(t *testing.T) {
	cityA := config.CityConfig{Name: "Alpha"}
	cityB := config.CityConfig{Name: "Beta"}
	cityC := config.CityConfig{Name: "Gamma"}

	t.Run("city_returning_cancel_stops_remaining_cities", func(t *testing.T) {
		// A ctrl+c inside a TUI step never cancels ctx (raw mode swallows
		// SIGINT); the step just returns an error wrapping context.Canceled.
		// That must stop the run, not move on to the next city.
		f, _ := newCitiesFactory([]config.CityConfig{cityA, cityB, cityC}, false, nil)
		interrupted := fmt.Errorf("interrupted: %w", context.Canceled)

		var calls []string
		err := cmdutil.ForEachCity(context.Background(), f, func(ctx context.Context, _ *cmdutil.Factory, city *config.CityConfig) error {
			calls = append(calls, city.Name)
			return interrupted
		})
		if !errors.Is(err, context.Canceled) {
			t.Errorf("ForEachCity = %v, want context.Canceled", err)
		}
		if len(calls) != 1 {
			t.Errorf("cities run = %v, want only [Alpha]: a canceled city must stop the run", calls)
		}
	})

	t.Run("database_open_failure_reported_once", func(t *testing.T) {
		// The database is shared by every city, so failing to open it (here,
		// one from an older pvmt) must fail the run once, hint intact, not once
		// per city.
		f, errOut := newCitiesFactory([]config.CityConfig{cityA, cityB, cityC}, false, nil)
		openErr := hint.With(fmt.Errorf("open: %w", db.ErrIncompatibleDatabase), "move the old database aside")
		f.RootDB = func(context.Context) (*db.RootStore, error) { return nil, openErr }

		var calls []string
		err := cmdutil.ForEachCity(context.Background(), f, func(ctx context.Context, cf *cmdutil.Factory, city *config.CityConfig) error {
			calls = append(calls, city.Name)
			_, err := cf.CityDB(ctx)
			return err
		})
		if !errors.Is(err, db.ErrIncompatibleDatabase) {
			t.Fatalf("ForEachCity = %v, want the database error", err)
		}
		if n := strings.Count(err.Error(), db.ErrIncompatibleDatabase.Error()); n != 1 {
			t.Errorf("error reports the database failure %d times, want once:\n%v", n, err)
		}
		he, ok := errors.AsType[*hint.ErrHint](err)
		if !ok || he.Hint != "move the old database aside" {
			t.Errorf("ForEachCity = %v, want the open error's hint intact", err)
		}
		if len(calls) != 0 {
			t.Errorf("cities run = %v, want none", calls)
		}
		if got := errOut(); strings.Contains(got, "===") {
			t.Errorf("printed city headers for a run that never reached a city:\n%s", got)
		}
	})
}

// TestForEachCityRows: with an exporter, every city's rows land in ONE
// written document, in city order; without one (human output) run sees a nil
// accumulator and nothing is written.
func TestForEachCityRows(t *testing.T) {
	ios, _, _, _ := iostreams.Test()
	cfg := &config.Config{Cities: []config.CityConfig{{Name: "Alpha"}, {Name: "Beta"}}}
	f := &cmdutil.Factory{
		IOStreams:   ios,
		Config:      func() (*config.Config, error) { return cfg, nil },
		CityFlagSet: func() bool { return false },
	}
	run := func(_ context.Context, cf *cmdutil.Factory, rows *[]cityRow) error {
		city, err := cf.CurrentCity()
		if err != nil {
			return err
		}
		if rows != nil {
			*rows = append(*rows, cityRow{city: city.Name})
		}
		return nil
	}

	exp := &recordingExporter{}
	if err := cmdutil.ForEachCityRows(context.Background(), f, ios, exp, run); err != nil {
		t.Fatal(err)
	}
	if len(exp.writes) != 1 || len(exp.writes[0]) != 2 || exp.writes[0][0]["city"] != "Alpha" || exp.writes[0][1]["city"] != "Beta" {
		t.Errorf("writes = %v, want one document with Alpha then Beta", exp.writes)
	}

	sawRows := false
	if err := cmdutil.ForEachCityRows(context.Background(), f, ios, nil, func(ctx context.Context, _ *cmdutil.Factory, rows *[]cityRow) error {
		sawRows = sawRows || rows != nil
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if sawRows {
		t.Error("without an exporter run must get a nil accumulator")
	}
}

// TestForEachCityRows_PartialFailureStillWritesRows:
// when one city fails, the rows of the cities that succeeded are still
// written, and the failure is still returned so the run exits non-zero.
func TestForEachCityRows_PartialFailureStillWritesRows(t *testing.T) {
	ios, _, _, _ := iostreams.Test()
	cfg := &config.Config{Cities: []config.CityConfig{{Name: "Alpha"}, {Name: "Beta"}}}
	f := &cmdutil.Factory{
		IOStreams:   ios,
		Config:      func() (*config.Config, error) { return cfg, nil },
		CityFlagSet: func() bool { return false },
	}
	boom := errors.New("boom")
	run := func(_ context.Context, cf *cmdutil.Factory, rows *[]cityRow) error {
		city, err := cf.CurrentCity()
		if err != nil {
			return err
		}
		// Every city records its row first; Beta then fails, as a
		// compute whose commit fails after its row is recorded does.
		*rows = append(*rows, cityRow{city: city.Name})
		if city.Name == "Beta" {
			return boom
		}
		return nil
	}
	exp := &recordingExporter{}
	err := cmdutil.ForEachCityRows(context.Background(), f, ios, exp, run)
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want the Beta failure", err)
	}
	if len(exp.writes) != 1 || len(exp.writes[0]) != 1 || exp.writes[0][0]["city"] != "Alpha" {
		t.Errorf("writes = %v, want one document with Alpha", exp.writes)
	}

	// Every city failing writes nothing.
	exp = &recordingExporter{}
	if err := cmdutil.ForEachCityRows(context.Background(), f, ios, exp, func(context.Context, *cmdutil.Factory, *[]cityRow) error { return boom }); !errors.Is(err, boom) {
		t.Fatalf("err = %v, want boom", err)
	}
	if len(exp.writes) != 0 {
		t.Errorf("writes = %v, want none when no city produced rows", exp.writes)
	}
}

// PinnedCityStore pins the city's store to its current settings hash when a
// config loads, and returns it unpinned when none does.
func TestPinnedCityStore(t *testing.T) {
	cfg := &config.Config{Cities: []config.CityConfig{{Name: "Test City"}}}
	city := &cfg.Cities[0]
	var pinned []string
	store := &dbtest.MockStore{}
	store.WithLatestComputeFunc = func(hash string) db.Store {
		pinned = append(pinned, hash)
		return store
	}
	root := &dbtest.MockRootStore{ForCityFunc: func(int64) db.Store { return store }}

	if _, err := cmdutil.PinnedCityStore(context.Background(), root, func() (*config.Config, error) { return cfg, nil }, city); err != nil {
		t.Fatal(err)
	}
	if len(pinned) != 1 || pinned[0] != cfg.CityHash(city) {
		t.Errorf("pinned to %q, want the city hash %q", pinned, cfg.CityHash(city))
	}

	pinned = nil
	noConfig := func() (*config.Config, error) { return nil, errors.New("no pvmt.toml") }
	if _, err := cmdutil.PinnedCityStore(context.Background(), root, noConfig, city); err != nil {
		t.Fatal(err)
	}
	if len(pinned) != 0 {
		t.Errorf("without a config the store must stay unpinned, got %q", pinned)
	}
}

// ReadCityStore writes nothing: a city never stored stays unstored, and reads
// as a city with nothing stored; a stored city reads its own rows, pinned to
// its settings hash.
func TestReadCityStore(t *testing.T) {
	ctx := context.Background()
	root := dbtest.OpenRoot(t)
	cfg := &config.Config{ConfigID: "test", Cities: []config.CityConfig{{Name: "Stored"}, {Name: "Never Stored"}}}
	loadConfig := func() (*config.Config, error) { return cfg, nil }
	stored, never := &cfg.Cities[0], &cfg.Cities[1]
	ensured, err := cmdutil.EnsureCityStore(ctx, root, loadConfig, stored)
	if err != nil {
		t.Fatal(err)
	}
	if err := ensured.SaveBoundary(ctx, `{"type":"Polygon","coordinates":[[[0,0],[1,0],[1,1],[0,0]]]}`, "test"); err != nil {
		t.Fatal(err)
	}

	store, err := cmdutil.ReadCityStore(ctx, root, loadConfig, never)
	if err != nil {
		t.Fatal(err)
	}
	if b, err := store.GetBoundary(ctx); err != nil || b != "" {
		t.Errorf("a never-stored city's boundary = %q, %v; want none", b, err)
	}
	cities, err := root.ListCities(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(cities) != 1 {
		t.Errorf("ReadCityStore stored a city: %d cities, want only the one ensured", len(cities))
	}

	store, err = cmdutil.ReadCityStore(ctx, root, loadConfig, stored)
	if err != nil {
		t.Fatal(err)
	}
	if b, err := store.GetBoundary(ctx); err != nil || b == "" {
		t.Errorf("a stored city's boundary = %q, %v; want its own", b, err)
	}
}
