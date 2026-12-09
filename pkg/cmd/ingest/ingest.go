package ingest

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/jcrussell/solvent-streets/internal/cache"
	"github.com/jcrussell/solvent-streets/internal/config"
	"github.com/jcrussell/solvent-streets/internal/db"
	"github.com/jcrussell/solvent-streets/internal/geo"
	"github.com/jcrussell/solvent-streets/internal/logs"
	"github.com/jcrussell/solvent-streets/internal/resource"
	"github.com/jcrussell/solvent-streets/pkg/cmdutil"
	"github.com/jcrussell/solvent-streets/pkg/iostreams"

	"github.com/spf13/cobra"
)

type Options struct {
	IO *iostreams.IOStreams
	cmdutil.CityScope
	HttpClient func() (*http.Client, error)
	// OverpassURL is the factory's cmdutil.Factory.OverpassURL; nil uses
	// ingest.DefaultOverpassURL.
	OverpassURL  func() (string, error)
	ResourceType resource.Source
	Source       cmdutil.Source
	Force        bool
	DryRun       bool
	// RebuildBoundary re-resolves a stored boundary through the HTTP cache.
	// --force implies it (see rebuildsBoundary).
	RebuildBoundary bool

	boundary *Boundary // resolved up front by `all ingest`; nil resolves it per run

	// overpassURL is OverpassURL's value, resolved by resolveOverpassURL
	// before the run's first fetch; empty means ingest.DefaultOverpassURL.
	overpassURL string
}

// resolveOverpassURL resolves o.OverpassURL into o.overpassURL. It runs
// before the first fetch, so a non-default endpoint that fails the SSRF guard
// stops the run before any Overpass request is sent.
func (o *Options) resolveOverpassURL() error {
	if o.OverpassURL == nil {
		return nil
	}
	u, err := o.OverpassURL()
	if err != nil {
		return err
	}
	o.overpassURL = u
	return nil
}

func NewCmdIngest(f *cmdutil.Factory, rt resource.Source, runF func(context.Context, *Options) error) *cobra.Command {
	opts := &Options{
		IO:           f.IOStreams,
		CityScope:    f.CityScope(),
		HttpClient:   f.HttpClient,
		OverpassURL:  f.OverpassURL,
		ResourceType: rt,
		Source:       cmdutil.SourceAll,
	}

	cmd := &cobra.Command{
		Use:     "ingest",
		Args:    cobra.NoArgs,
		Short:   Short(string(rt.Type())),
		Long:    Long(string(rt.Type()), string(rt.Type()), rt),
		Example: Example(string(rt.Type()), string(rt.Type()), rt),
		RunE: func(cmd *cobra.Command, args []string) error {
			if runF != nil {
				return runF(cmd.Context(), opts)
			}
			return runIngestAllCities(cmd.Context(), f, opts)
		},
	}

	source := &cmdutil.SourceFlag{Value: &opts.Source, Valid: sourceValues(rt)}
	cmd.Flags().Var(source, "source", "Data source ("+strings.Join(source.Valid, "|")+")")
	_ = cmd.RegisterFlagCompletionFunc("source", source.Completion())
	cmd.Flags().BoolVar(&opts.Force, "force", false, "Bypass the HTTP cache and re-fetch the city boundary")
	cmd.Flags().BoolVar(&opts.RebuildBoundary, "rebuild-boundary", false, "Re-resolve the stored city boundary and its water strip, through the HTTP cache")
	cmd.Flags().BoolVar(&opts.DryRun, "dry-run", false, "Resolve sources and print the plan without fetching anything or storing features")

	// --dry-run never fetches, so --force (bypass cache) is meaningless
	// in that combination. Reject the typo with cobra's flag-group helper
	// rather than silently ignoring one.
	cmd.MarkFlagsMutuallyExclusive("force", "dry-run")

	return cmd
}

// sourceValues returns the --source values rt accepts. A pavement resource
// takes "all" or either configurable source (cmdutil.PavementSources). An
// own-sourced resource (resource.OwnSourced: census blocks from tigerweb,
// facilities from overpass) takes "all" or its own source's name, both
// meaning that one source; any other value cannot apply to it.
func sourceValues(rt resource.Source) []string {
	if own, ok := rt.(resource.OwnSourced); ok {
		return []string{string(cmdutil.SourceAll), own.OwnSource()}
	}
	return cmdutil.PavementSources()
}

// Short is the one-line help of the ingest subcommand of a command group
// whose features are noun ("roads", "Census blocks").
func Short(noun string) string {
	return fmt.Sprintf("Fetch %s for each configured city", noun)
}

// sourceNames are the upstream services as help prose names them.
var sourceNames = map[string]string{
	resource.SourceOverpass: "Overpass",
	resource.SourceTigerweb: "TIGERweb",
	resource.SourceArcGIS:   "ArcGIS",
}

// sourceName is source as help prose names it.
func sourceName(source string) string {
	if n, ok := sourceNames[source]; ok {
		return n
	}
	return source
}

// Long is the --help description of the ingest subcommand of the command
// group named group, whose features are noun. Its source sentence depends on
// whether rt has its own fixed source or reads the city's overpass /
// arcgis_url settings.
func Long(group, noun string, rt resource.Source) string {
	var src string
	if own, ok := rt.(resource.OwnSourced); ok {
		src = fmt.Sprintf("from %s (its only source; the city's overpass and arcgis_url settings do not apply)", sourceName(own.OwnSource()))
	} else {
		src = "from the city's configured sources: OpenStreetMap via Overpass when overpass = true, and the agency ArcGIS layer when arcgis_url is set"
	}
	return cmdutil.Reflow(fmt.Sprintf(`Fetch %s for every configured city, or the one --city names,
%s, and store them in the local database. Rows from each
source that answered replace that source's previous rows; a source that
fails leaves its rows in place.

The city boundary is resolved first, from boundary_relation_id when set and
otherwise by name from Nominatim, with open water stripped, and stored for
every later step. Resolving a boundary also fetches the city's roads, from
every configured source and over the unstripped boundary, as land evidence
for the water strip, and stores them; a roads ingest then reports those
instead of fetching again. HTTP responses are cached; --force bypasses the cache and
re-fetches the boundary. --rebuild-boundary re-resolves a stored boundary
through the cache without bypassing it, so a change to the water strip can
be replayed; any request the cache does not hold (such as roads over an
unstripped bbox no earlier ingest queried) goes upstream.

Run 'pvmt %s compute' next.`, noun, src, group), cmdutil.HelpWidth)
}

// Example is the --help example text for the ingest subcommand of the
// command group named group (`pvmt <group> ingest`), whose features are noun.
// The group name is not derivable from rt: census blocks are stored as
// "layer-census-blocks" and fire stations as "facility-fire", but their
// commands are `pvmt census` and `pvmt services`. A resource with one fixed
// source gets no --source example.
func Example(group, noun string, rt resource.Source) string {
	var b strings.Builder
	if own, ok := rt.(resource.OwnSourced); ok {
		fmt.Fprintf(&b, "  # Ingest every configured city (%s come from %s only)\n  pvmt %s ingest\n\n",
			noun, sourceName(own.OwnSource()), group)
	} else {
		fmt.Fprintf(&b, "  # Pull %s from the OpenStreetMap Overpass API only\n  pvmt %s ingest --source overpass\n\n",
			noun, group)
	}
	fmt.Fprintf(&b, `  # Bypass the HTTP cache and re-fetch
  pvmt %s ingest --force

  # Re-resolve the stored boundary through the HTTP cache
  pvmt %s ingest --rebuild-boundary

  # Show what would be fetched without making any requests
  pvmt %s ingest --dry-run`, group, group, group)
	return b.String()
}

// RunResourceForCity ingests a single resource type against the already
// city-scoped factory f. `all ingest` calls it (as RunResourceWithBoundary)
// and the fire and Census steps call it in-process — instead of
// building a throwaway ingest cobra command and re-parsing flags through it —
// so the fan-out uses the same mechanism as `all compute`'s
// compute.RunResourceForCity. It mirrors the Options NewCmdIngest builds at
// their flag defaults: `all ingest` registers no --source/--force/--dry-run
// flags of its own, so there is nothing to forward and Source is pinned to
// the same cmdutil.SourceAll default the flag would have supplied.
func RunResourceForCity(ctx context.Context, f *cmdutil.Factory, rt resource.Source) error {
	return RunResourceWithBoundary(ctx, f, rt, nil)
}

// RunResourceWithBoundary is RunResourceForCity for a city whose boundary
// ResolveBoundaryForCity already resolved; b may be nil, which resolves it
// here.
func RunResourceWithBoundary(ctx context.Context, f *cmdutil.Factory, rt resource.Source, b *Boundary) error {
	// Pre-check cancellation before doing any work. The `all` fan-out calls
	// this in-process, not through a cobra command, so cmdutil.ForEachCity's
	// pre-check does not cover it, and without this check a mid-fan-out
	// cancellation aborts only because the store or HTTP layer happens to
	// surface context.Canceled. Real sqlite does; a ctx-ignoring store —
	// dbtest.MockStore — would run every remaining resource after cancellation.
	if err := ctx.Err(); err != nil {
		return err
	}
	opts := &Options{
		IO:           f.IOStreams,
		CityScope:    f.CityScope(),
		HttpClient:   f.HttpClient,
		OverpassURL:  f.OverpassURL,
		ResourceType: rt,
		Source:       cmdutil.SourceAll,
		DryRun:       IsDryRun(ctx),
		boundary:     b,
	}
	return runIngest(ctx, opts)
}

func runIngestAllCities(ctx context.Context, f *cmdutil.Factory, opts *Options) error {
	if err := checkSourceForCities(f, opts); err != nil {
		return err
	}
	return cmdutil.ForEachCity(ctx, f, func(ctx context.Context, cf *cmdutil.Factory, _ *config.CityConfig) error {
		cityOpts := *opts
		cityOpts.CityScope = cf.CityScope()
		return runIngest(ctx, &cityOpts)
	})
}

func runIngest(ctx context.Context, opts *Options) error {
	city, err := opts.CurrentCity()
	if err != nil {
		return err
	}
	if err := censusOptOut(opts, city); err != nil {
		return err
	}

	store, err := opts.CityDB()
	if err != nil {
		return err
	}

	if opts.DryRun {
		ctx = withDryRunState(ctx)
		return ingestCompanions(opts, printDryRunPlan(ctx, opts, store, city), func(o *Options) error {
			return printDryRunPlan(ctx, o, store, city)
		})
	}

	client, err := opts.HttpClient()
	if err != nil {
		return fmt.Errorf("http client: %w", err)
	}

	// --force is documented as "bypass HTTP cache". Mark the context so
	// the outermost cache.CachingTransport skips serving/revalidating
	// cached GET responses (it still writes the fresh ones back). All
	// fetches below derive from this ctx, and stdlib propagates it across
	// redirects, so every hop is bypassed too.
	if opts.Force {
		ctx = cache.WithBypass(ctx)
	}
	ctx = withRetryNotices(ctx, opts.IO)
	if err := opts.resolveOverpassURL(); err != nil {
		return err
	}

	// A --source this city's pvmt.toml switched off fails before the
	// boundary fetch, not after it. The dry run above
	// only warns about it.
	roads, err := fetchAndSave(ctx, opts, store, client, city)
	err = ingestCompanions(opts, err, func(o *Options) error {
		// The resource's own run resolved the boundary, so a companion
		// reads it from the store rather than re-resolving it for
		// --force or --rebuild-boundary.
		if o.boundary == nil {
			o.boundary = &Boundary{}
		}
		_, err := fetchAndSave(ctx, o, store, client, city)
		return err
	})
	// The roads a fresh boundary saved are reported after the companions,
	// which do not depend on them: a failed roads save must not keep the
	// routing roads from being fetched.
	return reportBoundaryRoads(opts.IO, city, roads, err)
}

// ingestCompanions runs run for each of opts.ResourceType's companions
// (resource.Companioned) with the same options, after the resource's own
// ingest returned err. A failed own ingest stops there; one that found
// nothing (ErrNoResults: a city whose stations are all hand-placed) still
// fetches its companions, and reports ErrNoResults only if they succeed.
func ingestCompanions(opts *Options, err error, run func(*Options) error) error {
	c, ok := opts.ResourceType.(resource.Companioned)
	if !ok || (err != nil && !errors.Is(err, cmdutil.ErrNoResults)) {
		return err
	}
	for _, rt := range c.Companions() {
		o := *opts
		o.ResourceType = rt
		if cerr := run(&o); cerr != nil && !errors.Is(cerr, cmdutil.ErrNoResults) {
			return fmt.Errorf("%s: %w", rt.Type().PublicName(), cerr)
		}
	}
	return err
}

// fetchAndSave is the network half of runIngest: the source check, the
// boundary, the fetch and the save. A fresh boundary saves the city's roads
// itself (fetchBoundary), so a roads ingest then reports those instead of
// fetching them again. Any other ingest returns, beside its own result, the
// roads its fresh boundary saved, for the caller to report
// (reportBoundaryRoads); nil when the boundary was not fresh in this run.
func fetchAndSave(ctx context.Context, opts *Options, store db.Store, client *http.Client, city *config.CityConfig) (*roadsOutcome, error) {
	if err := checkSourceEnabled(opts, city); err != nil {
		return nil, err
	}
	ios := opts.IO

	boundaryGJSON, b, err := resolveBoundary(ctx, opts, store, client, city, liveBoundaryFetchers(opts, city))
	if err != nil {
		return nil, err
	}
	// Roads a fresh boundary saved in this very run, which a step other than
	// roads reports alongside its own result (reportBoundaryRoads).
	freshRoads := b.boundaryRoads()
	if b == nil {
		// A boundary resolved up front (`all ingest`) makes this run a cache
		// hit, but the roads it saved are still this step's to report.
		b = opts.boundary
	}
	if roads := b.boundaryRoads(); roads != nil && opts.ResourceType.Type() == resource.TypeRoads {
		fmt.Fprintf(ios.ErrOut, "Roads for %s were fetched with the boundary; not fetching them again.\n", city.Name)
		return nil, roads.result()
	}
	return freshRoads, fetchAndSaveResource(ctx, opts, store, client, city, boundaryGJSON)
}

// fetchAndSaveResource is fetchAndSave's own fetch and save of
// opts.ResourceType over boundaryGJSON.
func fetchAndSaveResource(ctx context.Context, opts *Options, store db.Store, client *http.Client, city *config.CityConfig, boundaryGJSON string) error {
	ios := opts.IO

	bbox, err := geo.BBoxFromGeoJSON(boundaryGJSON)
	if err != nil {
		return fmt.Errorf("derive bbox: %w", err)
	}
	// A city whose roads come from Overpass already holds every road that
	// touches its boundary bbox, so the routing roads around it are fetched
	// as the ring outside it (resource.ExcludingQuerier).
	var exclude *[4]float64
	if city.Overpass {
		inner := bbox
		exclude = &inner
	}
	bbox = fetchBBox(opts.ResourceType, bbox)

	// An own-sourced resource (facilities, census blocks) ignores the city's
	// overpass / arcgis_url settings; see resolveSources.
	sources, err := resolveSources(opts, bbox, exclude, city.Overpass, city.ArcGISURL, city.AllowPrivateArcGIS, ios)
	if err != nil {
		return err
	}

	allFeatures, succeeded, attempts, err := fetchFromSources(ctx, sources, client, opts, city.Name)
	if err != nil {
		recordAttempts(ctx, opts, store, attempts)
		return err
	}
	failed := failedSources(sources, succeeded)
	if len(allFeatures) == 0 {
		// Nothing fetched: return without touching the DB so a transient
		// all-empty result never wipes previously-stored rows. (A surviving
		// source that legitimately emptied out thus keeps its stale rows until
		// a clean full re-ingest — preferred over destructive deletion.)
		recordAttempts(ctx, opts, store, attempts)
		logs.From(ctx).Debug("no features fetched", "resource", opts.ResourceType.Type())
		return emptyFetchErr(opts.ResourceType.Type(), failed, succeeded)
	}

	replaceSources := replaceScope(opts.Source, len(sources), succeeded)

	logs.From(ctx).Info("saving features to database", "count", len(allFeatures), "resource", opts.ResourceType.Type())
	if err := store.UpsertFeatures(ctx, opts.ResourceType.Type(), allFeatures, replaceSources); err != nil {
		err = fmt.Errorf("save features: %w", err)
		recordAttempts(ctx, opts, store, failAnswered(attempts, err))
		return err
	}
	recordAttempts(ctx, opts, store, attempts)

	logs.From(ctx).Info("ingest complete", "count", len(allFeatures), "resource", opts.ResourceType.Type())
	if len(failed) > 0 {
		return fmt.Errorf("%s: %s failed, saved %d features from %s: %w",
			opts.ResourceType.Type().PublicName(), strings.Join(failed, ", "), len(allFeatures),
			strings.Join(succeeded, ", "), cmdutil.ErrPartialIngest)
	}
	return nil
}
