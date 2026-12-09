package ingest

import (
	"context"
	"fmt"
	"strings"

	"github.com/jcrussell/solvent-streets/internal/config"
	"github.com/jcrussell/solvent-streets/internal/db"
	ingestpkg "github.com/jcrussell/solvent-streets/internal/ingest"
	"github.com/jcrussell/solvent-streets/internal/redact"
	"github.com/jcrussell/solvent-streets/internal/resource"
	"github.com/jcrussell/solvent-streets/pkg/cmdutil"
)

type dryRunKey struct{}

// dryRunState is what a dry run shared by several steps remembers: the
// cities whose boundary plan it has printed, so each prints once.
type dryRunState struct {
	boundaryShown map[string]bool
}

// WithDryRun marks ctx so every ingest step run through it
// (RunResourceForCity, RunResourceWithBoundary) prints its plan instead of
// fetching, as --dry-run does for one resource: `pvmt all ingest --dry-run`.
func WithDryRun(ctx context.Context) context.Context {
	return context.WithValue(ctx, dryRunKey{}, &dryRunState{boundaryShown: map[string]bool{}})
}

// withDryRunState is ctx marked by WithDryRun, unless it already is.
func withDryRunState(ctx context.Context) context.Context {
	if IsDryRun(ctx) {
		return ctx
	}
	return WithDryRun(ctx)
}

// IsDryRun reports whether ctx is marked by WithDryRun.
func IsDryRun(ctx context.Context) bool {
	_, ok := ctx.Value(dryRunKey{}).(*dryRunState)
	return ok
}

// firstBoundaryPlan reports whether the dry run on ctx has not yet printed
// city's boundary plan, and records that it now has.
func firstBoundaryPlan(ctx context.Context, city *config.CityConfig) bool {
	st, ok := ctx.Value(dryRunKey{}).(*dryRunState)
	if !ok {
		return true
	}
	if st.boundaryShown[city.Slug()] {
		return false
	}
	st.boundaryShown[city.Slug()] = true
	return true
}

// printDryRunPlan reports what runIngest would do without making any
// network calls or writing to the DB. Reachability probing is
// intentionally omitted: a dry-run that hits the network is slow and
// can fail for reasons unrelated to the config the user is validating
// (transient outages, rate limits). For reachability checks, run the
// real ingest with --source <single-source>.
func printDryRunPlan(ctx context.Context, opts *Options, store db.Store, city *config.CityConfig) error {
	out := opts.IO.Out
	fmt.Fprintf(out, "[dry-run] ingest %s for %s\n", opts.ResourceType.Type().PublicName(), city.Name)
	boundary, err := store.GetBoundary(ctx)
	if err != nil {
		return fmt.Errorf("reading cached boundary: %w", err)
	}
	showBoundary := firstBoundaryPlan(ctx, city)
	switch src := boundarySourceFor(city); {
	case !showBoundary:
	case boundary == "" || opts.Force:
		fmt.Fprintf(out, "[dry-run]   would fetch boundary for %q from %s\n", city.Name, src.from)
	case opts.RebuildBoundary:
		fmt.Fprintf(out, "[dry-run]   would re-resolve the stored boundary for %q from %s, through the HTTP cache\n", city.Name, src.from)
	default:
		fmt.Fprintf(out, "[dry-run]   boundary cached, would skip %s\n", src.from)
	}
	if showBoundary && (boundary == "" || opts.rebuildsBoundary()) {
		fmt.Fprintln(out, "[dry-run]   would fetch roads over the unstripped boundary bbox as land evidence for the water strip, and save them")
	}
	if p, ok := opts.ResourceType.(resource.FetchPadder); ok {
		fmt.Fprintf(out, "[dry-run]   would fetch over the boundary bbox padded by %.0f m\n", p.FetchPadM())
	}
	if own, ok := opts.ResourceType.(resource.OwnSourced); ok {
		fmt.Fprintf(out, "[dry-run]   would fetch from source: %s (fixed for %s)\n", own.OwnSource(), opts.ResourceType.Type().PublicName())
	} else if opts.Source == cmdutil.SourceAll {
		fmt.Fprintln(out, "[dry-run]   would resolve sources: "+fmtOverpass(city.Overpass)+
			fmtArcgis(city.ArcGISURL, opts.ResourceType))
		fmt.Fprintln(out, "[dry-run]   would fetch + dedupe across all sources")
	} else {
		fmt.Fprintf(out, "[dry-run]   would fetch from source: %s\n", opts.Source)
		if reason := disabledSourceReason(opts.Source, city.Overpass, city.ArcGISURL); reason != "" {
			cmdutil.Warnf(opts.IO, "--source %s is not available for %s: %s", opts.Source, city.Name, reason)
		}
	}
	return nil
}

func fmtOverpass(overpass bool) string {
	if overpass {
		return string(cmdutil.SourceOverpass)
	}
	return "(overpass: skipped — overpass=false for this city)"
}

// servedTypes names the pavement resources src serves ("roads"), for a
// TypeServer; every resource otherwise.
func servedTypes(src ingestpkg.Source) string {
	ts, ok := src.(ingestpkg.TypeServer)
	var names []string
	for _, rt := range resource.All {
		if !ok || ts.Serves(rt) {
			names = append(names, string(rt.Type()))
		}
	}
	return strings.Join(names, ", ")
}

func fmtArcgis(url string, rt resource.Source) string {
	switch {
	case url == "":
		return " (arcgis: skipped, no arcgis_url for this city)"
	case rt.Type() != resource.TypeRoads:
		return " (arcgis: skipped, it serves only " + servedTypes(&ingestpkg.ArcGISSource{}) + ")"
	}
	return ", arcgis (" + redact.URL(url) + ")"
}
