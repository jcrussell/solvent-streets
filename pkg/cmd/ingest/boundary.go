package ingest

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jcrussell/solvent-streets/internal/config"
	"github.com/jcrussell/solvent-streets/internal/db"
	"github.com/jcrussell/solvent-streets/internal/geo"
	"github.com/jcrussell/solvent-streets/internal/hint"
	"github.com/jcrussell/solvent-streets/internal/httpio"
	ingestpkg "github.com/jcrussell/solvent-streets/internal/ingest"
	"github.com/jcrussell/solvent-streets/internal/logs"
	"github.com/jcrussell/solvent-streets/internal/resource"
	"github.com/jcrussell/solvent-streets/internal/warn"
	"github.com/jcrussell/solvent-streets/pkg/cmdutil"
	"github.com/jcrussell/solvent-streets/pkg/iostreams"
)

// Boundary is a city's boundary resolved once by ResolveBoundaryForCity and
// shared by the ingest steps that follow, so `pvmt all ingest` fetches the
// boundary and its water strip once per city instead of once per step. The
// boundary itself lives in the store; Boundary carries what resolving it
// did that a later step reports: a fresh boundary fetches and saves the
// city's roads (fetchBoundary), so the roads step has nothing left to fetch.
type Boundary struct {
	roads *roadsOutcome // nil on a cache hit, or when no roads were fetched
}

// boundaryRoads returns the roads b's resolution saved, or nil (also for a
// nil b).
func (b *Boundary) boundaryRoads() *roadsOutcome {
	if b == nil {
		return nil
	}
	return b.roads
}

// roadsOutcome is the roads a fresh boundary's resolution fetched, over the
// unstripped boundary's bbox, and saved, over the final boundary's bbox.
type roadsOutcome struct {
	saved     int
	succeeded []string // sources that answered
	failed    []string // sources that did not
	err       error    // the save failed
}

// result is what the roads step reports for roads the boundary step saved,
// matching what fetchAndSave reports for a fetch of its own: the save error,
// ErrNoResults (or ErrPartialIngest when a source failed) for nothing saved,
// ErrPartialIngest naming a failed source, or nil.
func (o *roadsOutcome) result() error {
	switch {
	case o.err != nil:
		return o.err
	case o.saved == 0:
		return emptyFetchErr(resource.TypeRoads, o.failed, o.succeeded)
	case len(o.failed) > 0:
		return fmt.Errorf("%s: %s failed, saved %d features from %s: %w",
			resource.TypeRoads, strings.Join(o.failed, ", "), o.saved,
			strings.Join(o.succeeded, ", "), cmdutil.ErrPartialIngest)
	}
	return nil
}

// ResolveBoundaryForCity returns the city's cached boundary or fetches and
// saves a fresh one, exactly as the first step of a plain ingest would. Pass
// the result to RunResourceWithBoundary for each step. An error means the
// city has no usable boundary, so every one of its ingest steps would fail
// the same way. rebuild re-resolves a boundary the store already holds, as
// --rebuild-boundary does for a plain ingest. It does not bypass the HTTP
// cache: for --force (which implies rebuild) the caller marks ctx with
// cache.WithBypass.
func ResolveBoundaryForCity(ctx context.Context, f *cmdutil.Factory, rebuild bool) (*Boundary, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	opts := &Options{IO: f.IOStreams, OverpassURL: f.OverpassURL, Source: cmdutil.SourceAll, RebuildBoundary: rebuild}
	city, err := f.CurrentCity()
	if err != nil {
		return nil, err
	}
	if err := opts.resolveOverpassURL(ctx); err != nil {
		return nil, err
	}
	client, err := f.HttpClient()
	if err != nil {
		return nil, fmt.Errorf("http client: %w", err)
	}
	store, err := f.CityDB(ctx)
	if err != nil {
		return nil, err
	}
	_, b, err := resolveBoundary(withRetryNotices(ctx, opts.IO), opts, store, client, city, liveBoundaryFetchers(opts, city))
	if err != nil {
		return nil, err
	}
	if b == nil {
		b = &Boundary{}
	}
	return b, nil
}

// reportBoundaryRoads folds the roads a fresh boundary saved during a
// non-roads ingest (`pvmt parking ingest` on a new city) into that ingest's
// result err. A failed roads save fails the run, so its exit status says
// so; a road source that failed while the rest saved is a warning with the
// command that retries it. roads is nil when the run's boundary was not
// fresh.
func reportBoundaryRoads(ios *iostreams.IOStreams, city *config.CityConfig, roads *roadsOutcome, err error) error {
	if roads == nil {
		return err
	}
	if len(roads.failed) > 0 && roads.err == nil {
		warn.Fprint(ios.ErrOut, hint.Withf(fmt.Errorf("roads fetched with the boundary: %s failed, saved %d roads from %s",
			strings.Join(roads.failed, ", "), roads.saved, strings.Join(roads.succeeded, ", ")),
			"retry it with 'pvmt --city %s roads ingest'", city.Slug()))
	}
	if roads.err == nil {
		return err
	}
	rerr := hint.Addf(fmt.Errorf("roads fetched with the boundary: %w", roads.err),
		"retry it with 'pvmt --city %s roads ingest'", city.Slug())
	if err == nil || errors.Is(err, cmdutil.ErrNoResults) {
		// ErrNoResults would file the run as empty and swallow the failure.
		return rerr
	}
	return errors.Join(err, rerr)
}

// nominatimFetcher abstracts the by-name Nominatim search so tests
// can inject canned responses without spinning up an httptest server
// inside the consumer test file. Keep it narrow: define it in the consumer,
// not in internal/ingest.
type nominatimFetcher func(ctx context.Context, client *http.Client, cityName string) (string, error)

// relationFetcher abstracts the Overpass-relation-by-id fetch with
// the same shape and rationale as nominatimFetcher.
type relationFetcher func(ctx context.Context, client *http.Client, relationID int64) (string, error)

// roadsFetcher fetches the city's roads over bbox from every configured road
// source, as fetchFromSources does. A failed source is in the result, not
// the error; err is non-nil only when every source failed (or the fetch was
// canceled).
type roadsFetcher func(ctx context.Context, client *http.Client, bbox [4]float64) (roadsFetch, error)

// roadsFetch is one roadsFetcher answer.
type roadsFetch struct {
	features  []db.Feature
	sources   []string // every source asked, in order
	succeeded []string
	attempts  []db.IngestAttempt
}

// boundaryFetchers is every network call resolveBoundary makes. All four
// are injected — the water and roads fetches included — so its tests never
// reach Nominatim or Overpass and cannot hang `make test` where the network
// is unreachable.
type boundaryFetchers struct {
	byName     nominatimFetcher
	byRelation relationFetcher
	water      waterFetcher
	roads      roadsFetcher
}

// boundarySource is where a fresh boundary for a city is fetched from. The
// real run fetches through it and the dry run describes it, so the two
// cannot disagree about which upstream a city uses.
type boundarySource struct {
	// name is the source the unstripped boundary is saved under.
	name string
	// from names the upstream in messages.
	from string
	// relationID is the OSM relation to fetch via Overpass; 0 means search
	// Nominatim by city name.
	relationID int64
}

// boundarySourceFor picks the boundary source for city: its
// boundary_relation_id via Overpass when set (the escape hatch for cities
// like Albuquerque whose boundary lives only in OSM, not in Nominatim's
// index), otherwise the Nominatim search by city name.
func boundarySourceFor(city *config.CityConfig) boundarySource {
	if city.BoundaryRelationID > 0 {
		return boundarySource{
			name:       "overpass-relation",
			from:       fmt.Sprintf("OSM relation %d via Overpass", city.BoundaryRelationID),
			relationID: city.BoundaryRelationID,
		}
	}
	return boundarySource{name: "nominatim", from: "Nominatim"}
}

func (s boundarySource) fetch(ctx context.Context, client *http.Client, cityName string, fetch boundaryFetchers) (string, error) {
	if s.relationID > 0 {
		return fetch.byRelation(ctx, client, s.relationID)
	}
	return fetch.byName(ctx, client, cityName)
}

// nonCityBoundaryWarning is what ingest says when Nominatim had no
// city-typed polygon for cityName and the boundary is the first polygon of
// another type, which may be a county or a neighborhood of the same name.
func nonCityBoundaryWarning(cityName, addressType string) string {
	return fmt.Sprintf("boundary for %s: Nominatim has no city-typed polygon, so this is its first match, "+
		"typed %q, which may not be the city; set [[cities]].boundary_relation_id to pin the right one",
		cityName, addressType)
}

// liveBoundaryFetchers wires the real upstream fetchers. The roads come
// from every road source city configures, whatever --source says: they are
// the water strip's land evidence, and the roads step reuses them.
// Every Overpass fetch among them goes to opts.overpassURL.
func liveBoundaryFetchers(opts *Options, city *config.CityConfig) boundaryFetchers {
	overpassURL := opts.overpassURL
	return boundaryFetchers{
		byName: func(ctx context.Context, client *http.Client, cityName string) (string, error) {
			gjson, fallbackType, err := ingestpkg.FetchCityBoundary(ctx, client, cityName)
			if err == nil && fallbackType != "" {
				warn.Fprintf(opts.IO.ErrOut, "%s", nonCityBoundaryWarning(cityName, fallbackType))
			}
			return gjson, err
		},
		byRelation: func(ctx context.Context, client *http.Client, relationID int64) (string, error) {
			return ingestpkg.FetchCityBoundaryFromRelation(ctx, client, overpassURL, relationID)
		},
		water: func(ctx context.Context, client *http.Client, bbox [4]float64, probes ingestpkg.LandProbes) (string, error) {
			return ingestpkg.FetchOSMWater(ctx, client, overpassURL, bbox, probes)
		},
		roads: func(ctx context.Context, client *http.Client, bbox [4]float64) (roadsFetch, error) {
			sources := ingestpkg.AllSources(bbox, city.Overpass, city.ArcGISURL,
				ingestpkg.Options{Progress: opts.IO.ErrOut, AllowPrivateArcGIS: city.AllowPrivateArcGIS, OverpassURL: overpassURL})
			roadOpts := &Options{IO: opts.IO, ResourceType: &resource.Pavement{}, Source: cmdutil.SourceAll}
			features, succeeded, attempts, err := fetchFromSources(ctx, sources, client, roadOpts, city.Name)
			out := roadsFetch{features: features, succeeded: succeeded, attempts: attempts}
			for _, src := range sources {
				out.sources = append(out.sources, src.Name())
			}
			return out, err
		},
	}
}

// rebuildsBoundary reports whether this run re-resolves a boundary the store
// already holds: --rebuild-boundary, or --force, which also bypasses the
// HTTP cache.
// A run whose boundary was already resolved (o.boundary set: by `all ingest`,
// or by the resource a companion rides along with) never rebuilds it again.
func (o *Options) rebuildsBoundary() bool {
	return o.boundary == nil && (o.Force || o.RebuildBoundary)
}

// replaceScope returns the source_api values a save replaces, or nil to
// replace the city's whole resource. Only a run that covered every configured
// source (--source all) and saw each succeed replaces the whole set, which
// also clears any legacy/empty source_api rows. Otherwise the replace is
// scoped to the sources that succeeded: a down source's previously-stored
// rows, and a source the run never asked for (--source arcgis on a city that
// also uses overpass), are preserved rather than wiped.
func replaceScope(requested cmdutil.Source, resolved int, succeeded []string) []string {
	if requested == cmdutil.SourceAll && len(succeeded) == resolved {
		return nil
	}
	return succeeded
}

// resolveBoundary returns the cached city boundary or fetches a fresh
// one. GetBoundary returns ("", nil) when none is stored — any returned
// error is a real DB problem and must surface.
//
// The second return is non-nil exactly when a fresh fetch happened
// (cache miss, --force or --rebuild-boundary), and carries the roads that
// fetch saved (fetchBoundary).
//
// The fetch goes to the city's boundarySourceFor.
func resolveBoundary(
	ctx context.Context,
	opts *Options,
	store db.Store,
	client *http.Client,
	city *config.CityConfig,
	fetch boundaryFetchers,
) (string, *Boundary, error) {
	boundaryGJSON, err := store.GetBoundary(ctx)
	if err != nil {
		return "", nil, fmt.Errorf("reading cached boundary: %w", err)
	}
	if boundaryGJSON != "" && !opts.rebuildsBoundary() {
		fmt.Fprintf(opts.IO.ErrOut, "Using cached boundary for %s (--rebuild-boundary re-resolves it).\n", city.Name)
		return boundaryGJSON, nil, nil
	}

	src := boundarySourceFor(city)
	started := time.Now()
	boundaryGJSON, b, err := fetchBoundary(ctx, opts, store, client, city, src, fetch)
	attempt := db.IngestAttempt{Input: db.InputBoundary, Source: src.name, StartedAt: started, FinishedAt: time.Now(),
		Outcome: db.IngestOK, FeatureCount: 1}
	switch {
	case errors.Is(err, context.Canceled):
	case err != nil:
		attempt.Outcome, attempt.FeatureCount, attempt.Error = db.IngestFailed, 0, err.Error()
		recordAttempts(ctx, opts, store, []db.IngestAttempt{attempt})
	default:
		recordAttempts(ctx, opts, store, []db.IngestAttempt{attempt})
	}
	return boundaryGJSON, b, err
}

// fetchBoundary fetches city's boundary from src, strips water from it and
// saves it: the network half of resolveBoundary.
//
// The city's roads are its land evidence. They are fetched first, from every
// configured road source, over the unstripped boundary's bbox, which holds
// every boundary the strip can produce. Their points inside the unstripped
// boundary are the water strip's land probes (ingest.RoadLandProbes), so a
// water candidate that holds the city's streets is dropped; a city with no
// such roads falls back to the boundary's interior points. The road-coverage
// backstop (chooseBoundary) then checks the stripped boundary against the
// same roads before anything is saved. The boundary is saved once, and the
// roads are saved filtered to the saved boundary's bbox, the rows a fetch
// over that bbox would store, so the roads step has nothing left to fetch.
//
// A failed water or roads FETCH is a HARD error and nothing is saved, so
// the next ingest retries (ErrWaterFetch, ErrRoadsFetch); geometry-side
// strip failures are warned + fallback; over-subtraction, and a boundary
// that holds too few of the city's own roads, are HARD errors.
func fetchBoundary(
	ctx context.Context,
	opts *Options,
	store db.Store,
	client *http.Client,
	city *config.CityConfig,
	src boundarySource,
	fetch boundaryFetchers,
) (string, *Boundary, error) {
	unstrippedSource := src.name
	fmt.Fprintf(opts.IO.ErrOut, "Fetching boundary for %s from %s...\n", city.Name, src.from)
	unstripped, err := src.fetch(ctx, client, city.Name, fetch)
	if err != nil {
		// A canceled fetch needs no remediation, as for the water strip below.
		if errors.Is(err, context.Canceled) {
			return "", nil, fmt.Errorf("fetch boundary: %w", err)
		}
		return "", nil, hint.Withf(fmt.Errorf("fetch boundary: %w", err),
			"%s", boundaryFetchHint(err))
	}

	bbox, err := geo.BBoxFromGeoJSON(unstripped)
	if err != nil {
		// Nothing can be fetched over it: save it unstripped and let the
		// roads step fail on it.
		fmt.Fprintf(opts.IO.ErrOut, "  water strip skipped: bbox: %v\n", err)
		if err := store.SaveBoundary(ctx, unstripped, unstrippedSource); err != nil {
			return "", nil, fmt.Errorf("save boundary: %w", err)
		}
		fmt.Fprintf(opts.IO.ErrOut, "  Boundary saved (source=%s).\n", unstrippedSource)
		return unstripped, &Boundary{}, nil
	}

	fmt.Fprintf(opts.IO.ErrOut, "  Fetching roads over the unstripped boundary as land evidence for the water strip...\n")
	roads, err := fetch.roads(ctx, client, bbox)
	if err == nil && ctx.Err() == nil && city.Overpass &&
		slices.Contains(roads.sources, resource.SourceOverpass) && !slices.Contains(roads.succeeded, resource.SourceOverpass) {
		// The OSM roads are the land evidence of a city that uses Overpass
		// (landEvidenceRoads); without them the strip would fall back to
		// the interior points, and the weaker boundary would be stored for
		// good. So, as when every source fails, nothing is saved and the
		// next ingest retries, even though another source answered.
		err = fmt.Errorf("roads: %s failed, and its roads are the water strip's land evidence", resource.SourceOverpass)
		roads.attempts = failAnswered(roads.attempts, fmt.Errorf("not saved: %w", err))
	}
	if err != nil {
		recordAttempts(ctx, opts, store, roads.attempts)
		if cerr := ctx.Err(); cerr != nil {
			// A canceled source counts as failed in fetchFromSources; the
			// user stopped the run, so no retry advice.
			return "", nil, fmt.Errorf("water strip for %s: roads: %w", city.Name, cerr)
		}
		err = fmt.Errorf("water strip for %s: %w: %w", city.Name, ErrRoadsFetch, err)
		return "", nil, hint.Withf(err,
			"re-run in a few minutes: the boundary was not saved, so the next ingest retries the roads fetch; "+
				"the warnings above name the road source that failed, and Overpass is usually just overloaded")
	}

	// From here on a failure saves neither the boundary nor the roads, so
	// the sources that answered are recorded as failed, as a roads ingest
	// whose save failed records them (failAnswered).
	// A canceled run records nothing, as a canceled request leaves no row.
	unsaved := func(err error) (string, *Boundary, error) {
		if !errors.Is(err, context.Canceled) && ctx.Err() == nil {
			recordAttempts(ctx, opts, store, failAnswered(roads.attempts, fmt.Errorf("not saved: the boundary failed: %w", err)))
		}
		return "", nil, err
	}
	stripped, err := stripWithLandEvidence(ctx, opts, client, city, fetch.water, unstripped, roads.features)
	if err != nil {
		return unsaved(err)
	}
	savedSource := unstrippedSource
	if stripped != "" {
		savedSource += "+osm-water"
	}

	final, finalSource, note, err := chooseBoundary(ctx, city.Name, unstripped, stripped, savedSource, unstrippedSource, roads.features)
	if err != nil {
		return unsaved(err)
	}
	if note != "" {
		cmdutil.Warnf(opts.IO, "%s", note)
	}
	if err := store.SaveBoundary(ctx, final, finalSource); err != nil {
		return unsaved(fmt.Errorf("save boundary: %w", err))
	}
	fmt.Fprintf(opts.IO.ErrOut, "  Boundary saved (source=%s).\n", finalSource)
	return final, &Boundary{roads: saveBoundaryRoads(ctx, opts, store, city, final, roads)}, nil
}

// stripWithLandEvidence strips water from unstripped with the city's roads
// as land probes, falling back to the boundary's interior points when no
// road qualifies. It returns the stripped boundary, or "" when nothing was
// stripped (no water, or a soft failure, which it warns about); err is a
// HARD failure (stripWaterFromBoundary) with its hint attached.
func stripWithLandEvidence(
	ctx context.Context,
	opts *Options,
	client *http.Client,
	city *config.CityConfig,
	fetchWater waterFetcher,
	unstripped string,
	roads []db.Feature,
) (string, error) {
	probes := ingestpkg.RoadLandProbes(landEvidenceRoads(roads, city), unstripped)
	if len(probes.Points) == 0 {
		cmdutil.Warnf(opts.IO, "water strip: no road probes for %s (fewer than %d roads inside its boundary), using the boundary's interior points",
			city.Name, ingestpkg.RoadProbeMinCells)
		var err error
		if probes, err = ingestpkg.InteriorLandProbes(unstripped); err != nil {
			fmt.Fprintf(opts.IO.ErrOut, "  water strip skipped: interior points: %v\n", err)
			return "", nil
		}
	}

	fmt.Fprintf(opts.IO.ErrOut, "  Fetching water features from Overpass to strip from the boundary...\n")
	stripped, warn, stripErr := stripWaterFromBoundary(ctx, client, fetchWater, unstripped, probes)
	if errors.Is(stripErr, context.Canceled) {
		// The user stopped it; no "Overpass is overloaded" advice.
		return "", fmt.Errorf("water strip for %s: %w", city.Name, stripErr)
	}
	if errors.Is(stripErr, ErrWaterFetch) {
		return "", hint.Withf(fmt.Errorf("water strip for %s: %w", city.Name, stripErr),
			"re-run in a few minutes: the boundary was not saved, so the next ingest retries the water fetch, "+
				"and Overpass is usually just overloaded")
	}
	if stripErr != nil {
		return "", hint.Withf(fmt.Errorf("water strip for %s: %w", city.Name, stripErr),
			"re-run with -vv and open an issue with the city name, bbox and the 'water way:', "+
				"'water relation:' or 'water coastline:' debug lines, which name the offending OSM way "+
				"or relation id: the OSM water-stitching pipeline usually produced a polygon covering "+
				"more than the city boundary")
	}
	if warn != "" {
		fmt.Fprintf(opts.IO.ErrOut, "  %s\n", warn)
	}
	return stripped, nil
}

// landEvidenceRoads is the roads whose points are land probes: the OSM
// (Overpass) roads when the city has Overpass enabled, and the ArcGIS roads
// only when ArcGIS is its sole road source. ArcGIS centerlines carry no
// bridge or tunnel tags, so beside OSM they would put a probe on every
// bridge OSM's tags leave out, and a river with a few bridges would read as
// city land. Every source's roads are still saved.
func landEvidenceRoads(roads []db.Feature, city *config.CityConfig) []db.Feature {
	if !city.Overpass {
		return roads
	}
	var osm []db.Feature
	for _, r := range roads {
		if r.SourceAPI == resource.SourceOverpass {
			osm = append(osm, r)
		}
	}
	return osm
}

// saveBoundaryRoads saves the roads fetched over the unstripped boundary's
// bbox that touch the saved boundary's bbox (ingest.FeaturesTouchingBBox):
// the rows a fetch over that bbox would store, so feature counts, and the
// routing-roads ring that excludes the boundary bbox
// (resource.ExcludingQuerier), are those of a plain roads ingest. Each
// source's attempt records the count it saved. Nothing fetched leaves the
// stored roads untouched, as fetchAndSave does.
func saveBoundaryRoads(ctx context.Context, opts *Options, store db.Store, city *config.CityConfig, boundary string, fetched roadsFetch) *roadsOutcome {
	out := &roadsOutcome{succeeded: fetched.succeeded}
	for _, name := range fetched.sources {
		if !slices.Contains(fetched.succeeded, name) {
			out.failed = append(out.failed, name)
		}
	}
	features := fetched.features
	if bbox, err := geo.BBoxFromGeoJSON(boundary); err == nil {
		features = ingestpkg.FeaturesTouchingBBox(features, bbox)
	}
	saved := map[string]int{}
	for _, f := range features {
		saved[f.SourceAPI]++
	}
	attempts := slices.Clone(fetched.attempts)
	for i, a := range attempts {
		if a.Outcome == db.IngestFailed {
			continue
		}
		attempts[i].FeatureCount, attempts[i].Outcome = saved[a.Source], db.IngestOK
		if saved[a.Source] == 0 {
			attempts[i].Outcome = db.IngestEmpty
		}
	}
	if len(features) == 0 {
		recordAttempts(ctx, opts, store, attempts)
		logs.From(ctx).Debug("no features fetched", "resource", resource.TypeRoads)
		return out
	}
	logs.From(ctx).Info("saving features to database", "count", len(features), "resource", resource.TypeRoads)
	replace := replaceScope(cmdutil.SourceAll, len(fetched.sources), fetched.succeeded)
	if err := store.UpsertFeatures(ctx, resource.TypeRoads, features, replace); err != nil {
		out.err = fmt.Errorf("save features: %w", err)
		recordAttempts(ctx, opts, store, failAnswered(attempts, out.err))
		return out
	}
	recordAttempts(ctx, opts, store, attempts)
	out.saved = len(features)
	fmt.Fprintf(opts.IO.ErrOut, "  Saved %d roads for %s from %s with the boundary; the roads step reuses them.\n",
		out.saved, city.Name, strings.Join(fetched.succeeded, ", "))
	return out
}

// boundaryFetchHint picks a remediation message tailored to the failure
// mode. The Nominatim-only "set boundary_relation_id" hint is misleading
// when the failure came from the relation path itself, and when the request
// never got an answer (a timeout, DNS, a refused connection or a proxy).
func boundaryFetchHint(err error) string {
	switch {
	case errors.Is(err, ingestpkg.ErrBoundaryRelationNotFound):
		return "OSM relation not found or has no closed outer rings: check that the " +
			"relation id is an admin_level=8 boundary at https://overpass-turbo.eu/ " +
			`with: relation(<id>);out;`
	case errors.Is(err, ingestpkg.ErrBoundaryRelationTooLarge):
		return "OSM relation spans >5°, usually a county or state relation id by " +
			"mistake: find the admin_level=8 city relation at https://overpass-turbo.eu/"
	case isNetworkErr(err):
		return "check the network connection and DNS, and any HTTPS_PROXY, HTTP_PROXY " +
			"or NO_PROXY setting, then rerun the ingest"
	default:
		return "if Nominatim returned a non-Polygon result, set [[cities]].boundary_relation_id " +
			"to the OSM admin_level=8 relation for this city; find it at " +
			"https://overpass-turbo.eu/ with " +
			`relation["name"="<city>"]["boundary"="administrative"]["admin_level"="8"];out;`
	}
}

// isNetworkErr reports whether err is a request that got no HTTP answer
// from the network: a dial, read or proxy failure (*net.OpError), a DNS
// failure, or a timeout. The SSRF guard's refusal (BlockedAddressError) and
// a refused redirect also come back as a *url.Error, but are not the
// network's doing, so they are not.
func isNetworkErr(err error) bool {
	if _, ok := errors.AsType[*httpio.BlockedAddressError](err); ok {
		return false
	}
	if _, ok := errors.AsType[*net.OpError](err); ok {
		return true
	}
	if _, ok := errors.AsType[*net.DNSError](err); ok {
		return true
	}
	ne, ok := errors.AsType[net.Error](err)
	return ok && ne.Timeout()
}
