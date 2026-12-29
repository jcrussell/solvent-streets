package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path"

	"github.com/jcrussell/solvent-streets/internal/config"
	"github.com/jcrussell/solvent-streets/internal/db"
	"github.com/jcrussell/solvent-streets/internal/export"
	"github.com/jcrussell/solvent-streets/internal/geo"
	"github.com/jcrussell/solvent-streets/internal/warn"
)

// handleCityPage serves one of a city's pages, rendered by render: the city is
// the path's {slug}, or a single-city server's one city. ?snapshot= picks the
// snapshot shown, as it does for the data files.
func (s *Server) handleCityPage(render func(*export.Site, export.CityDocs) ([]byte, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		entry := &s.cities[0]
		if len(s.cities) > 1 {
			if entry = s.cityBySlug(r.PathValue("slug")); entry == nil {
				s.handleNotFound(w, r)
				return
			}
		}
		view, snapshotID, ok := s.snapshotView(w, r, *entry)
		if !ok {
			return
		}
		page, err := s.pages.get(cacheKey(r.Pattern, entry.Slug, snapshotID), func() ([]byte, error) {
			site, err := s.buildSite()
			if err != nil {
				return nil, err
			}
			docs, err := s.cityDocs(view, snapshotID)
			if err != nil {
				return nil, err
			}
			return render(site, docs)
		})
		if err != nil {
			code := http.StatusInternalServerError
			if errors.Is(err, export.ErrNoBoundary) {
				// The city is configured but not ingested: there is no page to
				// serve for it, now or on a retry.
				code = http.StatusNotFound
			}
			s.httpErrMsg(w, err, code, fmt.Sprintf(pageBuildFailedMessage, entry.City.Name))
			return
		}
		writePage(w, http.StatusOK, page)
	}
}

// cityDocs are the documents the city's pages are rendered from. They share
// the drawn grid and the forecasts of the data files the page then loads.
func (s *Server) cityDocs(entry export.CityEntry, snapshotID int64) (export.CityDocs, error) {
	docs, err := s.withDrawnGrid(entry, snapshotID, func(grid *export.DrawnGrid) (any, error) {
		return export.BuildCityDocs(context.Background(), s.citySource(entry, snapshotID, grid))
	})
	if err != nil {
		return export.CityDocs{}, err
	}
	return docs.(export.CityDocs), nil //nolint:forcetypeassert // the build above returns one
}

// handleSitePage serves a page about no one city, cached as key.
func (s *Server) handleSitePage(key string, render func(*export.Site) ([]byte, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		page, err := s.sitePage(key, render)
		if err != nil {
			s.httpErr(w, err, http.StatusInternalServerError)
			return
		}
		writePage(w, http.StatusOK, page)
	}
}

// handleNotFound answers an address the site does not have with its 404 page.
func (s *Server) handleNotFound(w http.ResponseWriter, _ *http.Request) {
	page, err := s.sitePage(export.NotFoundFileName, (*export.Site).NotFound)
	if err != nil {
		s.httpErr(w, err, http.StatusInternalServerError)
		return
	}
	writePage(w, http.StatusNotFound, page)
}

func (s *Server) sitePage(key string, render func(*export.Site) ([]byte, error)) ([]byte, error) {
	return s.pages.get(key, func() ([]byte, error) {
		site, err := s.buildSite()
		if err != nil {
			return nil, err
		}
		return render(site)
	})
}

// buildSite is the export.Site every page is rendered by, built once: which
// cities it lists and at what hex edges changes only with a restart.
func (s *Server) buildSite() (*export.Site, error) {
	if len(s.cities) == 0 {
		return nil, errors.New("no cities configured")
	}
	return s.site.get("site", func() (*export.Site, error) {
		ctx := context.Background()
		cfg := s.cities[0].Config
		opts := export.SiteOptions{UnitSystem: s.unitSystem(cfg), Assets: s.assets, Live: true}
		var cities []export.CityInfo
		var err error
		if len(s.cities) > 1 {
			cities, err = s.listedCities(ctx)
		} else {
			opts.HexEdges, err = export.HexEdges(ctx, s.cities)
		}
		if err == nil && len(s.cities) > 1 && len(cities) == 0 {
			err = fmt.Errorf("none of the %d cities can be listed: %w", len(s.cities), export.ErrNoBoundary)
		}
		if err != nil {
			return nil, err
		}
		return export.NewSite(cfg, cities, opts)
	})
}

func writePage(w http.ResponseWriter, code int, page []byte) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if code == http.StatusOK {
		w.Header().Set("Cache-Control", "public, max-age=300")
	}
	w.WriteHeader(code)
	w.Write(page)
}

// listedCities is the pages' city list. export.CityInfos leaves out a city
// with no boundary ingested (logged, since what is built from the list is
// cached for the server's lifetime) and returns any other error, so the caches
// evict and the next request retries rather than losing a city for good.
func (s *Server) listedCities(ctx context.Context) ([]export.CityInfo, error) {
	return export.CityInfos(ctx, s.cities, s.logUnlisted("the city list"))
}

// unitSystem is the display unit system the pages open in: s.UnitSystem when
// the caller set one (pvmt serve passes --units), else the config's.
func (s *Server) unitSystem(cfg *config.Config) string {
	if s.UnitSystem != "" {
		return s.UnitSystem
	}
	return cfg.UnitSystem().String()
}

// httpErr logs the full err server-side and writes a generic status-matched
// message to the client. The split exists so DB paths, file paths, and
// wrapped error chains stay out of the response body while operators still
// see the real cause in the server log.
//
// db.ErrSnapshotGone overrides code: the snapshot this server pinned at
// startup (or a ?snapshot=<name> that resolved a moment ago) was deleted or
// pruned, which a retry cannot fix, so it is 410 Gone with a fixed message
// saying to restart. Every cache here evicts errors, so the 410 is never
// memoized and a restarted server serves the current snapshot.
//
//nolint:unparam // every current caller is 500, but the helper is the seam for any 4xx/5xx surface.
func (s *Server) httpErr(w http.ResponseWriter, err error, code int) {
	s.httpErrMsg(w, err, code, http.StatusText(code))
}

// httpErrMsg is httpErr with msg as the body in place of the status text.
// msg is fixed text: the cause goes to the server log only.
func (s *Server) httpErrMsg(w http.ResponseWriter, err error, code int, msg string) {
	if errors.Is(err, db.ErrSnapshotGone) {
		code, msg = http.StatusGone, snapshotGoneMessage
	}
	fmt.Fprintf(s.ios.ErrOut, "server: %d %s: %v\n", code, http.StatusText(code), err)
	http.Error(w, msg, code)
}

// pageBuildFailedMessage is the body when a city's page cannot be built; %s is
// the city's configured name.
const pageBuildFailedMessage = "the page for %s could not be built (the cause is in the 'pvmt serve' log); " +
	"a city is served once 'pvmt all ingest', 'pvmt all compute' and 'pvmt snapshots create <name>' have run for it"

// snapshotGoneMessage is the 410 body for a read of a deleted snapshot.
const snapshotGoneMessage = "the snapshot this page was serving has been deleted or pruned; " +
	"restart 'pvmt serve' to serve the current snapshot"

// handleAsset serves one site-root browser asset. They are immutable for the
// server's lifetime, so they get the same Cache-Control as the JSON endpoints
// (serveJSONCached): the browser stops re-fetching them, the ~3.4 MB
// pvmt.wasm above all, under the restart-after-changes invariant.
func (s *Server) handleAsset(name string) http.HandlerFunc {
	body := s.assets.Bytes(name)
	return func(w http.ResponseWriter, _ *http.Request) { writeAsset(w, name, body) }
}

func writeAsset(w http.ResponseWriter, name string, body []byte) {
	w.Header().Set("Content-Type", assetContentType(name))
	w.Header().Set("Cache-Control", "public, max-age=300")
	w.Write(body)
}

// handleSiteData serves the city list the pages load (export.SiteDataJS), the
// same bytes their URL for it is versioned by.
func (s *Server) handleSiteData(w http.ResponseWriter, _ *http.Request) {
	body, err := s.cache.get(export.SiteDataFileName, func() ([]byte, error) {
		cities, err := s.listedCities(context.Background())
		return export.SiteDataJS(cities), err
	})
	if err != nil {
		s.httpErr(w, err, http.StatusInternalServerError)
		return
	}
	writeAsset(w, export.SiteDataFileName, body)
}

// handleDataFile returns a handler for /data/{file} for a specific city entry.
func (s *Server) handleDataFile(entry export.CityEntry) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		file := r.PathValue("file")
		s.serveDataFile(w, r, file, entry)
	}
}

// handleCityDataFile handles /cities/{slug}/data/{file}
func (s *Server) handleCityDataFile(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	entry := s.cityBySlug(slug)
	if entry == nil {
		http.NotFound(w, r)
		return
	}
	file := r.PathValue("file")
	s.serveDataFile(w, r, file, *entry)
}

// handleCitiesList returns JSON list of all cities. The list is immutable for
// the server's lifetime (same restart-after-changes invariant as the /data
// endpoints), and e.Info does a GetBoundary + full-coordinate BBoxFromGeoJSON
// walk per city, so it routes through serveJSONCached for single-flight,
// lifetime caching, and the Cache-Control header. The build runs against
// context.Background() (not r.Context()) for the reason documented on
// serveJSONCached: the first arriver's build outlives their request.
func (s *Server) handleCitiesList(w http.ResponseWriter, _ *http.Request) {
	s.serveJSONCached(w, "cities", func() (any, error) {
		// The same list, order and skip rule as the static cities.json. An
		// error other than a missing boundary fails the request, and
		// serveJSONCached evicts so the next one retries.
		return export.CityInfos(context.Background(), s.cities, s.logUnlisted("/api/cities"))
	})
}

// logUnlisted returns export.CityInfos' callback: it logs each city left out
// of a lifetime-cached list for want of a boundary, so the drop is not silent.
func (s *Server) logUnlisted(where string) func(export.CityEntry) {
	return func(e export.CityEntry) {
		warn.Fprintf(s.ios.ErrOut, "skipping %s in %s: no boundary stored", e.Slug, where)
	}
}

// handleSnapshotsList returns a handler for the single-city /api/snapshots route.
func (s *Server) handleSnapshotsList(entry export.CityEntry) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s.serveSnapshotsJSON(w, r, entry)
	}
}

// handleCitySnapshotsList handles /api/cities/{slug}/snapshots
func (s *Server) handleCitySnapshotsList(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	entry := s.cityBySlug(slug)
	if entry == nil {
		http.NotFound(w, r)
		return
	}
	s.serveSnapshotsJSON(w, r, *entry)
}

// snapshotView is entry as the request's ?snapshot= asks to see it, and that
// snapshot's id (parseSnapshotParam, which answers the request when it returns
// false).
//
// Any snapshot renders on its own lattice: a pinned store reads the snapshot's
// hex edge and frozen boundary (CityEntry.HexEdge, GetBoundary), so a snapshot
// computed under other settings, at another hex_edge_m say, draws its stored
// hex ids on the hexes they were computed for.
func (s *Server) snapshotView(w http.ResponseWriter, r *http.Request, entry export.CityEntry) (export.CityEntry, int64, bool) {
	snapshotID, ok := s.parseSnapshotParam(r.Context(), w, r, entry.Store)
	switch {
	case !ok:
	case snapshotID == latestSnapshot:
		entry = export.LatestComputeEntry(entry, entry.Latest)
	case snapshotID > 0:
		entry = entry.WithSnapshot(snapshotID, r.URL.Query().Get("snapshot"))
	}
	return entry, snapshotID, ok
}

func (s *Server) serveDataFile(w http.ResponseWriter, r *http.Request, file string, entry export.CityEntry) {
	entry, snapshotID, ok := s.snapshotView(w, r, entry)
	if !ok {
		return
	}
	serve, ok := s.dataFiles()[file]
	if !ok {
		http.NotFound(w, r)
		return
	}
	serve(w, r, entry, snapshotID)
}

// dataFileHandler serves one of a city's data files.
type dataFileHandler func(w http.ResponseWriter, r *http.Request, entry export.CityEntry, snapshotID int64)

// dataFiles routes every per-city data file a static export can write
// (export.AllDataFileNames) to the handler that builds the same document:
// export.CityFiles through serveCityFile, and the boundary.
func (s *Server) dataFiles() map[string]dataFileHandler {
	files := map[string]dataFileHandler{export.BoundaryFileName: s.serveBoundaryGeoJSON}
	for _, f := range export.CityFiles {
		files[f.Name] = s.serveCityFile(f)
	}
	return files
}

// latestSnapshot is the snapshot id parseSnapshotParam returns for
// ?snapshot=latest: the city's latest compute as the server read it at
// startup (CityEntry.Latest), snapshotted or not. Negative, so it never
// collides with a snapshot id and caches under its own key.
const latestSnapshot int64 = -1

// latestSnapshotParam is the ?snapshot= value for latestSnapshot. No snapshot
// can be named it (db.CheckSnapshotName).
const latestSnapshotParam = db.LatestComputeName

// parseSnapshotParam reads ?snapshot=<name> from the request:
//   - absent → returns (0, true): caller serves the pinned view.
//   - "latest" → returns (latestSnapshot, true).
//   - an invalid name, or a snapshot that does not cover this city → writes
//     404 and returns (_, false): an unknown snapshot is a 404, not a 500.
//   - a snapshot covering this city → returns (its id, true). Responses
//     cache under the id, so a snapshot deleted and created again under the
//     same name never serves the old one's cache.
func (s *Server) parseSnapshotParam(ctx context.Context, w http.ResponseWriter, r *http.Request, store db.Store) (int64, bool) {
	raw := r.URL.Query().Get("snapshot")
	if raw == "" {
		return 0, true
	}
	if raw == latestSnapshotParam {
		return latestSnapshot, true
	}
	if db.CheckSnapshotName(raw) != nil {
		http.NotFound(w, r)
		return 0, false
	}
	id, err := store.ResolveSnapshot(ctx, raw)
	if err != nil {
		if errors.Is(err, db.ErrSnapshotNotFound) {
			http.NotFound(w, r)
			return 0, false
		}
		s.httpErr(w, err, http.StatusInternalServerError)
		return 0, false
	}
	return id, true
}

// cacheKey composes the s.cache key for a per-snapshot JSON build. The
// trailing :%d keeps "latest" (snapshotID=0) separate from any pinned
// snapshot, and two pinned snapshots cache independently.
func cacheKey(kind, slug string, snapshotID int64) string {
	return fmt.Sprintf("%s:%s:%d", kind, slug, snapshotID)
}

// serveJSONCached runs build at most once per key — concurrent first callers
// single-flight on s.cache (onceCache). Build closures must use
// context.Background(), not the request context: the first arriver's build
// outlives their request, and any later arriver waiting on the OnceValues
// thunk gets that same result. Tying the build to a request ctx would let
// the first arriver's disconnect cancel the build for everyone — and for
// builds that swallow ctx errors (e.g. BuildForecastsForCity skips per-
// resource errors silently) it would even let a dropped client poison the
// cache with a partial slice. Successful results stay cached for the
// server's lifetime ("never invalidated" — restart for fresh data); errors
// and panics are evicted so the next request retries.
func (s *Server) serveJSONCached(w http.ResponseWriter, key string, build func() (any, error)) {
	data, err := s.cache.get(key, func() ([]byte, error) {
		v, err := build()
		if err != nil {
			return nil, err
		}
		return json.Marshal(v)
	})
	if err != nil {
		s.httpErr(w, err, http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "public, max-age=300")
	w.Write(data)
}

// withDrawnGrid runs build on the city's drawn hex grid for snapshotID
// (export.DrawnGrid), shared by meta.json, hex-metrics.json, hexgrid.geojson
// and the pages, so a cold city clips its lattice once however many of them
// arrive together, rather than once each. entry is the entry serveDataFile
// resolved for snapshotID, so one key is always one snapshot, boundary and
// hex edge.
//
// A DrawnGrid keeps its first build's result, error included, so a build
// over it that fails (or panics) drops it from s.grids: the next request
// builds a fresh one, matching the evict-on-error rule of every cache here.
// Like serveJSONCached builds, the grid runs under context.Background(): the
// first arriver's build is shared and outlives their request.
func (s *Server) withDrawnGrid(entry export.CityEntry, snapshotID int64, build func(*export.DrawnGrid) (any, error)) (any, error) {
	return evictOnFailure(&s.grids, cacheKey("grid", entry.Slug, snapshotID),
		func() *export.DrawnGrid { return export.NewDrawnGrid(context.Background(), entry, nil) },
		build)
}

// serveCityFile serves f as the export would write it, or, for a city with
// no such file, the empty document f.Build returns, which the page reads the
// same as the export's missing file. Grid files share the city's drawn grid
// (withDrawnGrid); the forecast files share one forecast build
// (buildForecasts). Builds run under context.Background() (serveJSONCached).
func (s *Server) serveCityFile(f export.CityFile) dataFileHandler {
	return func(w http.ResponseWriter, _ *http.Request, entry export.CityEntry, snapshotID int64) {
		s.serveJSONCached(w, cacheKey(f.Name, entry.Slug, snapshotID), func() (any, error) {
			build := func(grid *export.DrawnGrid) (any, error) {
				doc, _, err := f.Build(context.Background(), s.citySource(entry, snapshotID, grid))
				return doc, err
			}
			if f.UsesGrid {
				return s.withDrawnGrid(entry, snapshotID, build)
			}
			return build(nil)
		})
	}
}

// citySource is what the city's documents are built from, its forecasts
// shared by every one of them (buildForecasts).
func (s *Server) citySource(entry export.CityEntry, snapshotID int64, grid *export.DrawnGrid) export.CitySource {
	return export.CitySource{
		Entry:      entry,
		SnapshotID: snapshotID,
		Grid:       grid,
		Forecasts:  func() ([]export.ForecastExport, error) { return s.buildForecasts(entry, snapshotID) },
	}
}

// buildForecasts returns the per-city forecast list, single-flighted via
// sync.OnceValues and shared by the city's pages, forecast.json,
// hex-cost-summary.json and scenarios.json.
// See serveJSONCached for why builds run against context.Background().
//
// An error here evicts the thunk so the next request retries — sync.OnceValues
// makes errors sticky for the thunk's lifetime, so without eviction a transient
// DB hiccup would surface as a permanent 500 until the server restarted.
// A panic evicts both this thunk and (after re-panic propagates up through
// serveJSONCached's OnceValues) the outer s.cache thunk — that stacked
// eviction is intentional so the next request rebuilds both layers instead
// of one rebuilding atop a cached panic in the other.
func (s *Server) buildForecasts(entry export.CityEntry, snapshotID int64) ([]export.ForecastExport, error) {
	return s.forecasts.get(fmt.Sprintf("%s:%d", entry.Slug, snapshotID), func() ([]export.ForecastExport, error) {
		return export.CityForecasts(context.Background(), entry)
	})
}

// serveBoundaryGeoJSON serves the display boundary, built through the same
// export.BuildBoundaryGeoJSON the static exporter uses so the served bytes and
// the exported file stay identical.
//
// The cache key is the boundary itself (the frozen boundary's digest), not
// the snapshot: snapshots that froze the same boundary share one entry, so
// scrubbing the time-travel picker does not re-run the projector derivation —
// which json.Unmarshals once per coordinate, 205,961 times for Jacksonville —
// to produce the same bytes, while a snapshot clipped to another boundary
// gets its own.
func (s *Server) serveBoundaryGeoJSON(w http.ResponseWriter, _ *http.Request, entry export.CityEntry, _ int64) {
	key, err := boundaryCacheKey(entry)
	if err != nil {
		s.httpErr(w, err, http.StatusInternalServerError)
		return
	}
	s.serveJSONCached(w, key, func() (any, error) {
		ctx := context.Background()

		// Derive the projector the shared builder needs. BBoxAndCenter reports
		// a genuinely-absent boundary as ErrNoBoundary (cache the empty FC —
		// the city is simply unconfigured) and propagates real DB errors so
		// serveJSONCached evicts and the next request retries instead of
		// locking in an empty boundary for the server's lifetime.
		//
		// Anything else it can fail on — a stored Feature wrapper, a
		// GeometryCollection, an out-of-range or antimeridian-spanning polygon
		// — is NOT a reason to fail the request. All of those serve 200 today.
		// Fall through with a nil projector, which makes BuildBoundaryGeoJSON
		// skip simplification and emit the stored geometry as-is. Returning the
		// error instead would evict the cache entry and 500 on every request,
		// forever, for a city that renders fine.
		var proj *geo.UTMProjector
		_, lon, lat, err := entry.BBoxAndCenter(ctx)
		switch {
		case errors.Is(err, export.ErrNoBoundary):
			return export.EmptyBoundary(), nil
		case err != nil:
			fmt.Fprintf(s.ios.ErrOut,
				"server: city %q boundary has no derivable projection (%v); serving it unsimplified\n",
				entry.City.Name, err)
		default:
			proj = geo.NewUTMProjector(lon, lat)
		}

		fc, simplifyErr := export.BuildBoundaryGeoJSON(ctx, entry, proj)
		if fc == nil {
			// Either a GetBoundary failure (propagate: evict and retry) or the
			// boundary vanished between the two reads (empty FC).
			if simplifyErr != nil {
				return nil, simplifyErr
			}
			return export.EmptyBoundary(), nil
		}
		if simplifyErr != nil {
			fmt.Fprintf(s.ios.ErrOut,
				"server: city %q boundary could not be simplified, serving it in full: %v\n",
				entry.City.Name, simplifyErr)
		}
		return fc, nil
	})
}

// boundaryCacheKey keys a city's boundary.geojson on the boundary its store
// reads: the frozen boundary's digest for a snapshot that froze one, else
// "live" (the stored boundary, cached for the server's lifetime like every
// other endpoint).
func boundaryCacheKey(entry export.CityEntry) (string, error) {
	snap, err := entry.Store.ViewSnapshot(context.Background())
	if err != nil {
		return "", err
	}
	id := "live"
	if snap != nil && snap.BoundaryDigest != "" {
		id = snap.BoundaryDigest
	}
	return "boundary:" + entry.Slug + ":" + id, nil
}

// snapshotJSON is one entry of /api/snapshots: the city in a snapshot, and
// whether it is the one this server pinned at startup (what the picker's
// default option shows).
type snapshotJSON struct {
	db.SnapshotCity
	Served bool `json:"served,omitempty"`
}

// serveSnapshotsJSON serves the per-city snapshot list, newest first: the one
// read at startup with the pin (CityEntry.Snapshots) when there is one, with
// the pinned snapshot marked served. New snapshots appear after a restart, as
// new data does everywhere else in serve.
func (s *Server) serveSnapshotsJSON(w http.ResponseWriter, _ *http.Request, entry export.CityEntry) {
	s.serveJSONCached(w, "snapshots:"+entry.Slug, func() (any, error) {
		ctx := context.Background()
		snaps := entry.Snapshots
		if snaps == nil {
			var err error
			if snaps, err = entry.Store.ListSnapshots(ctx); err != nil {
				return nil, fmt.Errorf("listing snapshots: %w", err)
			}
		}
		var served int64
		if !entry.ReadsLatest() {
			pinned, err := entry.Store.ViewSnapshot(ctx)
			if err != nil {
				return nil, err
			}
			if pinned != nil {
				served = pinned.ID
			}
		}
		out := make([]snapshotJSON, len(snaps))
		for i, snap := range snaps {
			out[i] = snapshotJSON{SnapshotCity: snap, Served: served != 0 && snap.ID == served}
		}
		return out, nil
	})
}

// assetContentType is the Content-Type of a site-root asset, by its
// extension. It has to be exact: every response carries
// X-Content-Type-Options: nosniff, under which a browser drops a stylesheet
// or script served as anything else.
func assetContentType(name string) string {
	switch path.Ext(name) {
	case ".wasm":
		return "application/wasm"
	case ".css":
		return "text/css; charset=utf-8"
	case ".txt":
		return "text/plain; charset=utf-8"
	default:
		return "application/javascript"
	}
}
