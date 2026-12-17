package cmdutil

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"

	"github.com/jcrussell/solvent-streets/internal/config"
	"github.com/jcrussell/solvent-streets/internal/db"
	"github.com/jcrussell/solvent-streets/internal/hint"
	"github.com/jcrussell/solvent-streets/internal/logs"
	"github.com/jcrussell/solvent-streets/internal/paths"
	"github.com/jcrussell/solvent-streets/internal/recovery"
	"github.com/jcrussell/solvent-streets/internal/units"
	"github.com/jcrussell/solvent-streets/pkg/cmd/prompt"
	"github.com/jcrussell/solvent-streets/pkg/iostreams"

	"github.com/spf13/cobra"
)

type Factory struct {
	AppVersion     string
	ExecutableName string
	IOStreams      *iostreams.IOStreams
	HttpClient     func() (*http.Client, error)
	// UncachedHttpClient is HttpClient without the HTTP disk cache, for
	// answers a command keeps itself (the imagery 'pvmt widths' keeps in
	// its tile cache). Its redirects are held to the same rules. It has no
	// client-wide timeout: a command that wants one sets it on a copy.
	UncachedHttpClient func() (*http.Client, error)
	// OverpassURL is the Overpass interpreter endpoint ingest queries:
	// PVMT_OVERPASS_URL, else the config's [overpass] url, else
	// ingest.DefaultOverpassURL. Lazy and resolved once; a non-default
	// endpoint has passed the SSRF guard by the time it is returned. Nil
	// (a test factory) means the default.
	OverpassURL func() (string, error)
	RootDB      func() (*db.RootStore, error)
	// CloseRootDB releases the RootDB handle at process shutdown, but only
	// if RootDB was actually opened during the run — commands that never
	// touch the database (--version, --help) pay nothing and never create
	// the DB file just to close it. Set by factory.New; Main defers it.
	// Nil-safe: a nil closure means "nothing to close".
	CloseRootDB func() error
	Config      func() (*config.Config, error)
	CurrentCity func() (*config.CityConfig, error)
	CityDB      func() (db.Store, error)
	// ReadCityDB is CityDB for a command that only reads: it looks the city
	// up instead of storing it (ReadCityStore), so it writes nothing.
	ReadCityDB  func() (db.Store, error)
	CityFlagSet func() bool
	UnitSystem  func() units.System
	Paths       func() (*paths.Paths, error)

	// Prompter is the interactive-input surface for destructive or
	// otherwise-prompting commands. Eager like
	// IOStreams: construction is cheap, and a per-call closure adds
	// nothing here. Tests replace it with prompt.Stub; production uses
	// prompt.NewLive(IOStreams). Commands that prompt should also
	// accept a --yes flag and short-circuit before
	// calling Prompter when the flag is set.
	Prompter prompt.Prompter

	// Logger is the base slog.Logger wired to IOStreams.ErrOut. It is eager (cheap to construct) rather than lazy.
	// The root command's PersistentPreRunE clones it with per-run
	// attributes and attaches the result to cmd.Context() via
	// internal/logs.WithLogger; command bodies pull it back out via
	// logs.From(ctx) or use slog.InfoContext/slog.Default.
	Logger *slog.Logger

	// LogLevel is the handler's level knob. PersistentPreRunE sets it
	// from --log-level / -v / PVMT_LOG_LEVEL so existing Logger instances
	// (snapshotted into Options) see the updated level.
	LogLevel *slog.LevelVar

	// requestCtx is the per-invocation context installed by the root
	// command's PersistentPreRunE (SetRequestContext). Lazily-built
	// closures such as CityDB — constructed in factory.New() with no
	// request ctx — read it via RequestContext() so EnsureCity honors
	// cancellation instead of falling back to context.Background().
	// It is an interface value, so copying the Factory by value is safe
	// (no copylocks).
	requestCtx context.Context

	// cityStores memoizes city-scoped stores so repeated CityDB() calls
	// (and value-copies made by withCity) don't re-run EnsureCity on
	// every access. It lives behind a pointer so a copied Factory shares
	// the same cache; it is keyed by (slug, configID) so a copy scoped to
	// city A never hands back city B's store.
	cityStores *storeCache
}

// SetRequestContext installs the per-invocation context (called from the
// root command's PersistentPreRunE). Later closures read it via
// RequestContext.
func (f *Factory) SetRequestContext(ctx context.Context) { f.requestCtx = ctx }

// RequestContext returns the per-invocation context set by
// SetRequestContext, or context.Background() when none was installed (e.g.
// commands exempt from PersistentPreRunE, or a test factory built directly).
func (f *Factory) RequestContext() context.Context {
	if f.requestCtx != nil {
		return f.requestCtx
	}
	return context.Background()
}

// storeCache memoizes db.Store values by an opaque key. It is shared across
// value-copies of a Factory via a pointer, so the embedded Mutex is never
// copied (no copylocks).
type storeCache struct {
	mu     sync.Mutex
	stores map[string]db.Store
}

func newStoreCache() *storeCache {
	return &storeCache{stores: make(map[string]db.Store)}
}

// get returns the cached store for key, building and caching it on a miss.
// Errors are not cached so a transient failure can be retried on the next
// call. The build runs under the lock so two concurrent callers for the same
// key don't both run EnsureCity.
func (c *storeCache) get(key string, build func() (db.Store, error)) (db.Store, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if s, ok := c.stores[key]; ok {
		return s, nil
	}
	s, err := build()
	if err != nil {
		return nil, err
	}
	c.stores[key] = s
	return s, nil
}

// AddCityOverride registers a --city/-c flag on the command and wraps
// f.CurrentCity so the flag takes precedence when set. This is called once
// during command construction (not per-request), so the mutation is safe.
func AddCityOverride(cmd *cobra.Command, f *Factory) {
	cmd.PersistentFlags().StringP("city", "c", "", "Target city name or slug")
	_ = cmd.RegisterFlagCompletionFunc("city", CitySlugCompletion(f))
	f.CurrentCity = cityOverrideFunc(cmd, f, f.CurrentCity)
	f.CityFlagSet = func() bool {
		fl := cmd.PersistentFlags().Lookup("city")
		return fl != nil && fl.Changed
	}
}

func cityOverrideFunc(cmd *cobra.Command, f *Factory, fallback func() (*config.CityConfig, error)) func() (*config.CityConfig, error) {
	return func() (*config.CityConfig, error) {
		flag := cmd.PersistentFlags().Lookup("city")
		if flag == nil || flag.Value.String() == "" {
			return fallback()
		}
		val := flag.Value.String()
		cfg, err := f.Config()
		if err != nil {
			return nil, err
		}
		slug := config.Slugify(val)
		var matches []int
		for i := range cfg.Cities {
			if cfg.Cities[i].Slug() == slug || strings.EqualFold(cfg.Cities[i].Name, val) {
				matches = append(matches, i)
			}
		}
		switch len(matches) {
		case 0:
			return nil, hint.Withf(FlagErrorf("--city %q matches no [[cities]] entry by name or slug", val),
				"run 'pvmt cities' for the stored slugs, or check [[cities]] in pvmt.toml")
		case 1:
			return &cfg.Cities[matches[0]], nil
		default:
			// Two or more [[cities]] resolve to the same slug/name (e.g. two
			// "Austin" entries): picking the first would silently operate on an
			// arbitrary one. Force the user to disambiguate their config instead.
			names := make([]string, 0, len(matches))
			for _, i := range matches {
				names = append(names, cfg.Cities[i].Name)
			}
			return nil, FlagErrorf("--city %q is ambiguous: it matches %d configured cities (%s); disambiguate them in pvmt.toml",
				val, len(matches), strings.Join(names, ", "))
		}
	}
}

// ForEachCityRows is ForEachCity for a command that emits JSON rows: run is
// called once per city with rows, the shared accumulator (nil when exporter
// is nil, i.e. human output), and when exporter is set every city's rows are
// written once as a single document instead of one per city.
//
// When some cities fail, the rows the others produced are still written and
// the error is returned after them, so the run exits non-zero without hiding
// the cities that did commit. A failed city's own
// rows are dropped: a command may record a row before the city's commit
// fails or is canceled, and that row would name a discarded run.
// A run with no rows at all writes nothing.
func ForEachCityRows[R RowExporter](ctx context.Context, f *Factory, ios *iostreams.IOStreams, exporter Exporter, run func(ctx context.Context, cf *Factory, rows *[]R) error) error {
	var acc []R
	err := ForEachCity(ctx, f, func(ctx context.Context, cf *Factory, _ *config.CityConfig) error {
		if exporter == nil {
			return run(ctx, cf, nil)
		}
		var cityRows []R
		err := run(ctx, cf, &cityRows)
		if err == nil || errors.Is(err, ErrNoResults) {
			acc = append(acc, cityRows...)
		}
		return err
	})
	if exporter == nil || (err != nil && len(acc) == 0) {
		return err
	}
	if werr := WriteRows(ios, exporter, acc); werr != nil {
		return errors.Join(err, werr)
	}
	return err
}

// ForEachCity resolves cities from config (all if no --city flag, one if set)
// and calls fn for each. Prints a city header when iterating multiple cities.
// Collects and joins all errors. A single per-city ErrNoResults is skipped so
// one empty city doesn't fail a run that produced results elsewhere — but when
// EVERY city yields ErrNoResults, ForEachCity returns ErrNoResults so the
// "nothing produced" outcome maps to the same exit code (3) as the single-city
// path, instead of silently exiting 0. A panic in fn is that city's error
// (recovery.Guard). A cancellation,
// whether ctx is done or fn returns context.Canceled, stops the loop, and a
// database that will not open fails the run once, before any city.
func ForEachCity(ctx context.Context, f *Factory, fn func(ctx context.Context, cf *Factory, city *config.CityConfig) error) error {
	cities, err := f.Cities()
	if err != nil {
		return err
	}

	// Honor cancellation (Ctrl-C / SIGTERM) before any per-city work, in both
	// the single-city and multi-city paths.
	if err := ctx.Err(); err != nil {
		return err
	}

	// A panic in one city's work (a geometry library on a malformed shape)
	// fails that city like any other error: its stack goes to stderr, and
	// the cities after it still run.
	guarded := func(ctx context.Context, cf *Factory, city *config.CityConfig) error {
		return recovery.Guard(f.IOStreams.ErrOut, func() error { return fn(ctx, cf, city) })
	}

	if len(cities) == 1 {
		return guarded(cityContext(ctx, &cities[0]), f, &cities[0])
	}

	// Open the database before the first city. Failing to (say, a database
	// from an older pvmt) is not about any one city: reported per city it
	// printed once for every city, with its hint lost below them all.
	if f.RootDB != nil {
		if _, err := f.RootDB(); err != nil {
			return err
		}
	}

	var out Outcomes
	for _, city := range cities {
		if err := ctx.Err(); err != nil {
			out.Fail(err)
			break
		}
		fmt.Fprintf(f.IOStreams.ErrOut, "\n=== %s ===\n", city.Name)
		cityCtx := cityContext(ctx, &city)
		err := guarded(cityCtx, withCity(cityCtx, f, &city), &city)
		out.Add(city.Name, err)
		// A city that was canceled stops the run even when ctx is still live:
		// a ctrl+c inside a TUI step never reaches ctx (raw mode swallows the
		// signal) and surfaces only as the step's tui.ErrInterrupted.
		if errors.Is(err, context.Canceled) {
			break
		}
	}
	return out.Err()
}

// EachCityFunc runs fn over the cities a reporting command covers, each
// with its config and a store that only reads. A command holds one in its
// options, so a test can hand it cities and stores directly.
type EachCityFunc func(ctx context.Context, fn func(ctx context.Context, city *config.CityConfig, store db.Store) error) error

// ForEachReadCity is EachCityFunc over f's cities (ForEachCity), each read
// through the store that writes nothing (Factory.ReadCityDB).
func ForEachReadCity(f *Factory) EachCityFunc {
	return func(ctx context.Context, fn func(context.Context, *config.CityConfig, db.Store) error) error {
		return ForEachCity(ctx, f, func(ctx context.Context, cf *Factory, city *config.CityConfig) error {
			store, err := cf.ReadCityDB()
			if err != nil {
				return err
			}
			return fn(ctx, city, store)
		})
	}
}

// cityContext is ctx with its logger carrying city=<slug>, so every record
// a per-city step logs names the city.
func cityContext(ctx context.Context, city *config.CityConfig) context.Context {
	return logs.WithLogger(ctx, logs.From(ctx).With("city", city.Slug()))
}

// Outcomes folds the results of running one step over several items (cities,
// resources) into the run's error. An item that returns ErrNoResults is
// skipped, so one empty item does not fail a run that produced results
// elsewhere; a real failure is kept and the rest still run. The run is
// ErrNoResults only when nothing failed, nothing produced a result and at
// least one item was empty, so "nothing produced" exits 3 at every level.
type Outcomes struct {
	errs         []error
	sawResult    bool
	skippedEmpty bool
}

// Add records the outcome of the item named label. A real failure is kept as
// "label: err", unless err already leads with "label: " or names it as
// "for <label>" ("no boundary stored for <city>" needs no "<city>: " before
// it).
func (o *Outcomes) Add(label string, err error) {
	switch {
	case err == nil:
		o.sawResult = true
	case errors.Is(err, ErrNoResults):
		o.skippedEmpty = true
	default:
		if msg := err.Error(); !strings.HasPrefix(msg, label+": ") && !containsPhrase(msg, "for "+label) {
			err = fmt.Errorf("%s: %w", label, err)
		}
		o.errs = append(o.errs, err)
	}
}

// containsPhrase reports whether phrase occurs in s as whole words: not
// running on into a letter or digit at either end ("for roads" is not in
// "for roadside").
func containsPhrase(s, phrase string) bool {
	for i := 0; ; {
		j := strings.Index(s[i:], phrase)
		if j < 0 {
			return false
		}
		start, end := i+j, i+j+len(phrase)
		if (start == 0 || !isWordByte(s[start-1])) && (end == len(s) || !isWordByte(s[end])) {
			return true
		}
		i = start + 1
	}
}

func isWordByte(b byte) bool {
	return b == '_' || '0' <= b && b <= '9' || 'a' <= b && b <= 'z' || 'A' <= b && b <= 'Z'
}

// Fail records a failure that belongs to no one item.
func (o *Outcomes) Fail(err error) { o.errs = append(o.errs, err) }

// Err is the run's error: the failures joined, else ErrNoResults when every
// item was empty, else nil.
func (o *Outcomes) Err() error {
	if len(o.errs) == 0 && !o.sawResult && o.skippedEmpty {
		return ErrNoResults
	}
	err := errors.Join(o.errs...)
	if err != nil && o.sawResult {
		// Some items did their work: a missing prerequisite elsewhere still
		// fails the run, but with exit 1, not the "nothing to do" 3.
		return &partialError{err: err}
	}
	return err
}

// ResolveConfigID returns the ConfigID that owns city's row in the cities
// table, or "" if the resolver is nil, errors, or returns a nil config. Used as
// the EnsureCity config_id argument across commands that scope city ids to a
// specific pvmt.toml. An empty return is intentional and surfaces at the
// EnsureCity boundary as "config_id is required" — a clear failure mode beats
// silently writing a row keyed on "".
//
// It takes the CITY, not just the config, because a city pulled in through
// [[include]] belongs to the file that declared it (Config.CityConfigID). Do
// not hoist this out of a per-city loop: with includes in play, two cities of
// the same config can legitimately resolve to different ids, and hoisting
// silently points half of them at the wrong namespace. A nil city is fine and
// means "this config's own id".
func ResolveConfigID(resolveConfig func() (*config.Config, error), city *config.CityConfig) string {
	if resolveConfig == nil {
		return ""
	}
	cfg, err := resolveConfig()
	if err != nil || cfg == nil {
		return ""
	}
	return cfg.CityConfigID(city)
}

// ResolveCityHash returns the snapshot key that scopes snapshot reads for city
// (Config.CityHash: the per-city hash of the settings that affect results, so
// an included city shares its source config's while the two agree). Returns ""
// when no config is available, which callers treat as "don't pin".
//
// Same warning as ResolveConfigID: resolve it per city, not once per command.
func ResolveCityHash(resolveConfig func() (*config.Config, error), city *config.CityConfig) string {
	if resolveConfig == nil {
		return ""
	}
	cfg, err := resolveConfig()
	if err != nil || cfg == nil {
		return ""
	}
	return cfg.CityHash(city)
}

// Cities returns the single city selected by --city, or all configured
// cities when no flag is set. Callers that need the filtered list without the
// ForEachCity loop (e.g. export, serve) use this directly.
func (f *Factory) Cities() ([]config.CityConfig, error) {
	if f.CityFlagSet != nil && f.CityFlagSet() {
		city, err := f.CurrentCity()
		if err != nil {
			return nil, err
		}
		return []config.CityConfig{*city}, nil
	}
	cfg, err := f.Config()
	if err != nil {
		return nil, err
	}
	if len(cfg.Cities) == 0 {
		return nil, errors.New("no cities configured")
	}
	return cfg.Cities, nil
}

// EnsureCityStore ensures the city row exists under configID and returns
// its city-scoped store. It deliberately does NOT apply a config-hash pin:
// snapshots commands span config hashes (rm searches all cities by id, ls
// displays the ConfigHash column, prune lists all snapshots), so pinning
// here would hide rows they need to see. Commands that read one config's
// results use PinnedCityStore instead. Its errors lead with "database: ",
// like the Factory's RootDB.
func EnsureCityStore(ctx context.Context, root db.RootStorer, loadConfig func() (*config.Config, error), city *config.CityConfig) (db.Store, error) {
	_, store, err := db.CityStore(ctx, root, city.Slug(), city.Name, ResolveConfigID(loadConfig, city))
	if err != nil {
		return nil, fmt.Errorf("database: %w", err)
	}
	return store, nil
}

// PinnedCityStore is EnsureCityStore pinned to the city's latest compute
// under its current settings (Store.WithLatestCompute of Config.CityHash), so
// result reads see only what this config computed and slug-sharing configs
// cannot read each other's results. It is the store behind Factory.CityDB. When the config does not
// load the pin is skipped, for commands that work without one.
func PinnedCityStore(ctx context.Context, root db.RootStorer, loadConfig func() (*config.Config, error), city *config.CityConfig) (db.Store, error) {
	store, err := EnsureCityStore(ctx, root, loadConfig, city)
	if err != nil {
		return nil, err
	}
	if hash := ResolveCityHash(loadConfig, city); hash != "" {
		store = store.WithLatestCompute(hash)
	}
	return store, nil
}

// LookupCityStore is EnsureCityStore for a command that only reads: it
// looks the city up (RootStorer.LookupCity) instead of storing it, so a
// report writes nothing. A city never stored reads as a city with nothing
// stored: its store is over no city row (id 0), so every read comes back
// empty, and a write through it fails on the cities foreign key. Like
// EnsureCityStore it applies no config-hash pin.
func LookupCityStore(ctx context.Context, root db.RootStorer, loadConfig func() (*config.Config, error), city *config.CityConfig) (db.Store, error) {
	id, err := root.LookupCity(ctx, city.Slug(), ResolveConfigID(loadConfig, city))
	switch {
	case errors.Is(err, db.ErrCityNotFound):
		id = 0
	case err != nil:
		return nil, fmt.Errorf("database: %w", err)
	}
	return root.ForCity(id), nil
}

// ReadCityStore is LookupCityStore pinned as PinnedCityStore pins: the store
// behind Factory.ReadCityDB.
func ReadCityStore(ctx context.Context, root db.RootStorer, loadConfig func() (*config.Config, error), city *config.CityConfig) (db.Store, error) {
	store, err := LookupCityStore(ctx, root, loadConfig, city)
	if err != nil {
		return nil, err
	}
	if hash := ResolveCityHash(loadConfig, city); hash != "" {
		store = store.WithLatestCompute(hash)
	}
	return store, nil
}

func withCity(ctx context.Context, f *Factory, city *config.CityConfig) *Factory {
	cp := *f
	c := *city
	cp.CurrentCity = func() (*config.CityConfig, error) { return &c, nil }
	cp.CityFlagSet = func() bool { return true }

	// Share one store cache across the parent and all its withCity copies so
	// repeated CityDB() calls memoize EnsureCity. Lazily install it on the
	// parent (f is a pointer, and ForEachCity iterates sequentially) so a
	// bare Factory built in tests memoizes too. Keyed by (slug, configID),
	// so this per-city copy can never return a different city's store.
	if f.cityStores == nil {
		f.cityStores = newStoreCache()
	}
	cache := f.cityStores
	cp.cityStores = cache

	cp.CityDB = func() (db.Store, error) {
		root, err := f.RootDB()
		if err != nil {
			return nil, err
		}
		configID := ResolveConfigID(f.Config, &c)
		key := c.Slug() + "\x00" + configID
		return cache.get(key, func() (db.Store, error) {
			return PinnedCityStore(ctx, root, f.Config, &c)
		})
	}
	cp.ReadCityDB = func() (db.Store, error) {
		root, err := f.RootDB()
		if err != nil {
			return nil, err
		}
		return ReadCityStore(ctx, root, f.Config, &c)
	}
	return &cp
}

// ConfigUnitSystem is the display unit system the config asks for (display.units
// or PVMT_UNITS), and imperial when the config does not load.
func ConfigUnitSystem(loadConfig func() (*config.Config, error)) units.System {
	cfg, err := loadConfig()
	if err != nil {
		return units.Imperial
	}
	return cfg.UnitSystem()
}
