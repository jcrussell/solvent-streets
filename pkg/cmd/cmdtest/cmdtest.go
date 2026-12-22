// Package cmdtest provides shared fixtures and helpers for command-package
// tests under pkg/cmd. Keep helpers minimal — only the fields tests actually
// exercise — so they don't drift into a parallel definition of the production
// types.
package cmdtest

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"regexp"
	"strings"
	"testing"

	"github.com/jcrussell/solvent-streets/internal/config"
	"github.com/jcrussell/solvent-streets/internal/db"
	"github.com/jcrussell/solvent-streets/internal/db/dbtest"
	"github.com/jcrussell/solvent-streets/internal/resource"
	"github.com/jcrussell/solvent-streets/internal/units"
	"github.com/jcrussell/solvent-streets/internal/warn"
	"github.com/jcrussell/solvent-streets/pkg/cmd/prompt"
	"github.com/jcrussell/solvent-streets/pkg/cmdutil"
	"github.com/jcrussell/solvent-streets/pkg/iostreams"

	"github.com/spf13/cobra"
)

// NewTestCity returns a CityConfig populated with the minimum fields command
// tests rely on. Callers may mutate the returned pointer to set additional
// fields (e.g. Overpass) before handing it to a Factory.
func NewTestCity() *config.CityConfig {
	return &config.CityConfig{Name: "Test City"}
}

// NewTestConfig wraps city in a *config.Config whose Cities slice contains
// a copy of it, matching the production shape where Config owns the slice.
func NewTestConfig(city *config.CityConfig) *config.Config {
	return &config.Config{Cities: []config.CityConfig{*city}}
}

// Const returns a lazy-dependency closure (the shape of Factory.Config,
// Factory.CurrentCity and friends) that always returns v. Name the type when v's
// static type is not the field's, e.g. Const[db.Store](mockStore).
func Const[T any](v T) func() (T, error) {
	return func() (T, error) { return v, nil }
}

// ConstCtx is Const for a closure that takes the caller's ctx (the shape of
// Factory.CityDB, ReadCityDB, RootDB and OverpassURL).
func ConstCtx[T any](v T) func(context.Context) (T, error) {
	return func(context.Context) (T, error) { return v, nil }
}

// Units returns a Factory.UnitSystem that always returns s.
func Units(s units.System) func() units.System {
	return func() units.System { return s }
}

// Factory returns a Factory over ios whose CityDB and ReadCityDB,
// CurrentCity and Config return store, city and cfg, and whose UnitSystem is
// metric. Set any other field on the result.
func Factory(ios *iostreams.IOStreams, store db.Store, city *config.CityConfig, cfg *config.Config) *cmdutil.Factory {
	return &cmdutil.Factory{
		IOStreams:   ios,
		CityDB:      ConstCtx(store),
		ReadCityDB:  ConstCtx(store),
		CurrentCity: Const(city),
		Config:      Const(cfg),
		UnitSystem:  Units(units.Metric),
	}
}

// Run executes cmd with args, its errors and usage silenced, and returns
// the error Execute returns.
func Run(cmd *cobra.Command, args ...string) error {
	return RunContext(context.Background(), cmd, args...)
}

// RunContext is Run under ctx.
func RunContext(ctx context.Context, cmd *cobra.Command, args ...string) error {
	cmd.SilenceErrors = true
	cmd.SilenceUsage = true
	if args == nil {
		args = []string{}
	}
	cmd.SetArgs(args)
	return cmd.ExecuteContext(ctx)
}

// WarningLines returns the "warning: ..." lines (cmdutil.Warnf's prefix) of
// a run's stderr.
func WarningLines(stderr string) []string {
	var ws []string
	for line := range strings.SplitSeq(stderr, "\n") {
		if strings.HasPrefix(line, warn.Prefix) {
			ws = append(ws, line)
		}
	}
	return ws
}

var digits = regexp.MustCompile(`\d+`)

// NumbersIn returns the integers in s, in order, once the given names (which
// may hold digits of their own, like "v2") are cut out: the values a line of
// prose reports, whatever its wording.
func NumbersIn(s string, names ...string) []string {
	for _, n := range names {
		s = strings.ReplaceAll(s, n, "")
	}
	return digits.FindAllString(s, -1)
}

// Capture builds a command with build, handing it a runF that records the
// options the command resolved, runs it with args (see Run), and returns
// those options: nil when runF was never reached.
func Capture[O any](build func(runF func(context.Context, *O) error) *cobra.Command, args ...string) (*O, error) {
	var got *O
	cmd := build(func(_ context.Context, opts *O) error {
		got = opts
		return nil
	})
	err := Run(cmd, args...)
	return got, err
}

// RootFactory returns the minimum Factory the root command's
// PersistentPreRunE needs: a log level and a logger (discarding) for the
// log-level and structured-log middlewares, and a stub metric Config. No
// middleware may dereference Config (it must stay lazy), but the stub keeps
// a factory-shape change from failing a test for the wrong reason.
func RootFactory(ios *iostreams.IOStreams) *cmdutil.Factory {
	return &cmdutil.Factory{
		IOStreams: ios,
		LogLevel:  new(slog.LevelVar),
		Logger:    slog.New(slog.NewTextHandler(io.Discard, nil)),
		Config:    Const(&config.Config{Display: config.DisplayConfig{Units: "metric"}}),
	}
}

// Walk calls fn on cmd and every command under it, parents first.
func Walk(cmd *cobra.Command, fn func(*cobra.Command)) {
	fn(cmd)
	for _, sub := range cmd.Commands() {
		Walk(sub, fn)
	}
}

// RoadsCity is an in-memory database holding the city Test City with three
// residential roads, w1..w3, and a Factory over it for a config of that one
// city. The Factory's Prompter is a Stub with nothing queued.
type RoadsCity struct {
	F              *cmdutil.Factory
	Store          db.Store
	City           *config.CityConfig
	Stdout, Stderr *bytes.Buffer
}

// NewRoadsCity builds a RoadsCity.
func NewRoadsCity(t *testing.T) *RoadsCity {
	t.Helper()
	ctx := context.Background()
	cfg := &config.Config{Cities: []config.CityConfig{{Name: "Test City"}}}
	city := &cfg.Cities[0]
	_, store, err := db.CityStore(ctx, dbtest.OpenRoot(t), city.Slug(), city.Name, "test")
	if err != nil {
		t.Fatal(err)
	}
	const line = `{"type":"LineString","coordinates":[[-121.77,37.68],[-121.76,37.68]]}`
	var roads []db.Feature
	for _, id := range []string{"w1", "w2", "w3"} {
		roads = append(roads, db.Feature{ID: id, Tags: map[string]string{"highway": "residential"}, GeometryJSON: line, SourceAPI: "overpass"})
	}
	if err := store.UpsertFeatures(ctx, resource.TypeRoads, roads, nil); err != nil {
		t.Fatal(err)
	}
	ios, _, stdout, stderr := iostreams.Test()
	return &RoadsCity{Store: store, City: city, Stdout: stdout, Stderr: stderr, F: &cmdutil.Factory{
		IOStreams:   ios,
		Prompter:    &prompt.Stub{},
		Config:      Const(cfg),
		CurrentCity: Const(city),
		CityDB:      ConstCtx[db.Store](store),
		ReadCityDB:  ConstCtx[db.Store](store),
	}}
}
