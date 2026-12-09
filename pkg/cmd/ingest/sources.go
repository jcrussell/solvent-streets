package ingest

import (
	"context"
	"errors"
	"fmt"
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
	"github.com/jcrussell/solvent-streets/internal/resource"
	"github.com/jcrussell/solvent-streets/pkg/cmdutil"
	"github.com/jcrussell/solvent-streets/pkg/iostreams"
)

// fetchBBox is the bbox rt is fetched over: the boundary's, grown by the
// resource's pad when it has one (resource.FetchPadder: service facilities
// and their routing roads reach past the city line).
func fetchBBox(rt resource.Source, bbox [4]float64) [4]float64 {
	if p, ok := rt.(resource.FetchPadder); ok {
		return geo.PadBBox(bbox, p.FetchPadM())
	}
	return bbox
}

// emptyFetchErr is the result of a fetch that saved nothing. A source that
// failed outranks an empty survivor: reporting ErrNoResults would let
// `pvmt all ingest` skip the layer as empty and exit 0 with it missing.
func emptyFetchErr(rt resource.Type, failed, succeeded []string) error {
	if len(failed) == 0 {
		return cmdutil.ErrNoResults
	}
	return fmt.Errorf("%s: %s failed, %s returned no features: %w",
		rt.PublicName(), strings.Join(failed, ", "), strings.Join(succeeded, ", "), cmdutil.ErrPartialIngest)
}

// failedSources lists the sources that did not answer, in source order.
func failedSources(sources []ingestpkg.Source, succeeded []string) []string {
	var failed []string
	for _, src := range sources {
		if !slices.Contains(succeeded, src.Name()) {
			failed = append(failed, src.Name())
		}
	}
	return failed
}

func resolveSources(opts *Options, bbox [4]float64, exclude *[4]float64, overpass bool, arcgisURL string, allowPrivateArcGIS bool, ios *iostreams.IOStreams) ([]ingestpkg.Source, error) {
	srcOpts := ingestpkg.Options{Progress: ios.ErrOut, AllowPrivateArcGIS: allowPrivateArcGIS, OverpassExclude: exclude, OverpassURL: opts.overpassURL}
	// An own-sourced resource has exactly one source, fixed by the resource
	// rather than the city config (resource.OwnSourced). The --source flag
	// admits only "all" or that source's name (sourceValues), both of which
	// mean the one source.
	if _, ok := opts.ResourceType.(resource.OwnSourced); ok {
		return ingestpkg.SourcesFor(opts.ResourceType, bbox, overpass, arcgisURL, srcOpts), nil
	}
	if opts.Source == cmdutil.SourceAll {
		return ingestpkg.AllSources(bbox, overpass, arcgisURL, srcOpts), nil
	}
	// SourceByName builds AllSources and reports "unknown source" when nothing
	// matches, which is the wrong diagnosis for a source that IS a valid
	// --source value (sourceValues) but is switched off for this city.
	// The user typed nothing wrong; their pvmt.toml disagrees with their flag,
	// and "unknown source: overpass" sends them looking for a typo. The dry
	// run warns with the same disabledSourceReason.
	if disabled := disabledSourceReason(opts.Source, overpass, arcgisURL); disabled != "" {
		return nil, hint.Withf(
			fmt.Errorf("source %q is not available for this city", opts.Source),
			"%s", disabled)
	}
	src, err := ingestpkg.SourceByName(string(opts.Source), bbox, overpass, arcgisURL, srcOpts)
	if err != nil {
		return nil, fmt.Errorf("resolving source %q: %w", opts.Source, err)
	}
	return []ingestpkg.Source{src}, nil
}

// censusOptOut keeps a city with census = false out of every census step,
// `pvmt census ingest` and its --dry-run included, as `pvmt census compute`
// already does: a quiet skip, exit 3.
func censusOptOut(opts *Options, city *config.CityConfig) error {
	if opts.ResourceType.Type() != resource.TypeCensusBlocks || city.CensusEnabled() {
		return nil
	}
	fmt.Fprintf(opts.IO.ErrOut, "Skipping %s: census = false.\n", city.Name)
	return cmdutil.ErrNoResults
}

// checkSourceForCities refuses, as a usage error and before any work, a
// named --source that the config switches off for any selected city. Cities
// that do not resolve are left for the run to report.
func checkSourceForCities(f *cmdutil.Factory, opts *Options) error {
	if _, ok := opts.ResourceType.(resource.OwnSourced); ok || opts.Source == cmdutil.SourceAll {
		return nil
	}
	cities, err := f.Cities()
	if err != nil {
		return nil //nolint:nilerr // the run reports an unresolved city itself
	}
	for i := range cities {
		if disabled := disabledSourceReason(opts.Source, cities[i].Overpass, cities[i].ArcGISURL); disabled != "" {
			return hint.Withf(cmdutil.FlagErrorf("--source %s is not available for %s", opts.Source, cities[i].Name), "%s", disabled)
		}
	}
	return nil
}

// checkSourceEnabled refuses a named --source the city's config switched off.
// resolveSources makes the same check; this runs it before any network work.
// Own-sourced resources ignore the city's source settings, so never fail here.
func checkSourceEnabled(opts *Options, city *config.CityConfig) error {
	if _, ok := opts.ResourceType.(resource.OwnSourced); ok || opts.Source == cmdutil.SourceAll {
		return nil
	}
	if disabled := disabledSourceReason(opts.Source, city.Overpass, city.ArcGISURL); disabled != "" {
		return hint.Withf(fmt.Errorf("--source %s is not available for %s", opts.Source, city.Name), "%s", disabled)
	}
	return nil
}

// disabledSourceReason explains why an otherwise-valid --source value yields no
// source for this city, or "" when the source is available. It mirrors
// ingest.AllSources' two conditions, which are the only two ways a named source
// can be missing.
func disabledSourceReason(source cmdutil.Source, overpass bool, arcgisURL string) string {
	switch {
	case source == cmdutil.SourceOverpass && !overpass:
		return "set overpass = true for this city in pvmt.toml, or pick another --source"
	case source == cmdutil.SourceArcGIS && arcgisURL == "":
		return "set arcgis_url for this city in pvmt.toml, or pick another --source"
	}
	return ""
}

// fetchFromSources fetches from each source, tolerating per-source failures as
// long as one succeeds. It returns the fetched features, the names of the
// sources that succeeded (which equal the source_api written on their rows), so
// the caller can scope persistence to the sources that actually returned, and
// how each source answered, for recordAttempts. A source whose request the
// user canceled has no attempt.
func fetchFromSources(ctx context.Context, sources []ingestpkg.Source, client *http.Client, opts *Options, cityName string) ([]db.Feature, []string, []db.IngestAttempt, error) {
	var allFeatures []db.Feature
	var succeeded []string
	var attempts []db.IngestAttempt
	failures := 0
	input := string(opts.ResourceType.Type())
	for _, src := range sources {
		serves := true
		if ts, ok := src.(ingestpkg.TypeServer); ok {
			serves = ts.Serves(opts.ResourceType)
		}
		if serves {
			fmt.Fprintf(opts.IO.ErrOut, "Fetching %s from %s for %s...\n", opts.ResourceType.Type().PublicName(), src.Name(), cityName)
		} else {
			fmt.Fprintf(opts.IO.ErrOut, "Skipping %s for %s: it serves only %s\n", src.Name(), opts.ResourceType.Type().PublicName(), servedTypes(src))
		}
		started := time.Now()
		features, err := src.Fetch(ctx, client, opts.ResourceType)
		attempt := db.IngestAttempt{Input: input, Source: src.Name(), StartedAt: started, FinishedAt: time.Now()}
		if err != nil {
			cmdutil.Warnf(opts.IO, "%s fetch failed: %v", src.Name(), err)
			hint.Fprint(opts.IO.ErrOut, err)
			failures++
			if !errors.Is(err, context.Canceled) {
				attempt.Outcome, attempt.Error = db.IngestFailed, err.Error()
				attempts = append(attempts, attempt)
			}
			continue
		}
		if serves {
			fmt.Fprintf(opts.IO.ErrOut, "  Got %d features from %s\n", len(features), src.Name())
		}
		attempt.Outcome, attempt.FeatureCount = db.IngestOK, len(features)
		if len(features) == 0 {
			attempt.Outcome = db.IngestEmpty
		}
		attempts = append(attempts, attempt)
		allFeatures = append(allFeatures, features...)
		succeeded = append(succeeded, src.Name())
	}
	if len(sources) > 0 && failures == len(sources) {
		return nil, nil, attempts, fmt.Errorf("%s: %w", opts.ResourceType.Type().PublicName(), cmdutil.ErrAllSourcesFailed)
	}
	return allFeatures, succeeded, attempts, nil
}

// failAnswered marks every source that answered as failed with err: its rows
// were fetched but not saved.
func failAnswered(attempts []db.IngestAttempt, err error) []db.IngestAttempt {
	out := slices.Clone(attempts)
	for i := range out {
		if out[i].Outcome != db.IngestFailed {
			out[i].Outcome, out[i].FeatureCount, out[i].Error = db.IngestFailed, 0, err.Error()
		}
	}
	return out
}

// recordAttempts stores attempts (ingest_attempts), best-effort: a failure to
// record is warned about and never fails the ingest. It records even when ctx
// is canceled, so the sources that answered before a Ctrl-C keep their trace.
func recordAttempts(ctx context.Context, opts *Options, store db.Store, attempts []db.IngestAttempt) {
	if err := store.RecordIngestAttempts(context.WithoutCancel(ctx), attempts); err != nil {
		cmdutil.Warnf(opts.IO, "could not record the ingest attempt: %v", err)
	}
}

// withRetryNotices makes every request under ctx print a line to ios.ErrOut
// when the HTTP client waits to retry it, so minutes of backoff against a busy
// Overpass are not silent.
func withRetryNotices(ctx context.Context, ios *iostreams.IOStreams) context.Context {
	return httpio.WithRetryNotifier(ctx, func(n httpio.RetryNotice) {
		wait := n.Wait.Round(time.Second)
		if n.Wait < 10*time.Second {
			wait = n.Wait.Round(100 * time.Millisecond) // a jittered first retry is under a second
		}
		fmt.Fprintf(ios.ErrOut, "  %s busy (%s), retrying in %s (retry %d of %d)\n",
			n.Host, n.Reason, wait, n.Attempt, n.Retries)
	})
}
