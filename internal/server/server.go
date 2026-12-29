package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jcrussell/solvent-streets/internal/export"
	"github.com/jcrussell/solvent-streets/internal/fsutil"
	"github.com/jcrussell/solvent-streets/internal/recovery"
	"github.com/jcrussell/solvent-streets/pkg/iostreams"
)

type Server struct {
	cities    []export.CityEntry
	assets    *export.Assets // site-root browser files, routed at /<name>
	host      string
	port      int
	ios       *iostreams.IOStreams
	cache     onceCache[[]byte]                  // JSON bodies by cacheKey; never invalidated — restart server after data changes
	forecasts onceCache[[]export.ForecastExport] // "<slug>:<snapshot>"; shared by the forecast files (serveCityFile)
	grids     sync.Map                           // "grid:<slug>:<snapshot>" → *export.DrawnGrid; shared by meta.json, hex-metrics.json, hexgrid.geojson and the pages (withDrawnGrid)

	pages onceCache[[]byte]            // rendered HTML, by cacheKey or a site page's name; same lifetime as cache
	infos onceCache[[]export.CityInfo] // "cities": the city list (listedCities)
	site  onceCache[*export.Site]      // "site": what every page is rendered by

	// UnitSystem is the display unit system the pages open in ("metric" or
	// "imperial"). Empty means the config's own.
	UnitSystem string

	// ReadyFile, if non-empty, receives the listening URL atomically
	// once the TCP listener is bound. Container/test orchestration polls
	// for the file's existence instead of parsing log lines or sleeping.
	ReadyFile string

	// Ready, if non-nil, is closed once the TCP listener is bound and
	// (when set) ReadyFile has been written. In-process callers — chiefly
	// tests — can `<-srv.Ready` instead of polling the filesystem or
	// sleeping; assign before ListenAndServe.
	Ready chan struct{}
}

// New returns a Server for cities that serves assets (export.EmbeddedAssets
// in production) at the site root, as a static export lays them out.
func New(cities []export.CityEntry, host string, port int, ios *iostreams.IOStreams, assets *export.Assets) *Server {
	return &Server{
		cities: cities,
		assets: assets,
		host:   host,
		port:   port,
		ios:    ios,
	}
}

func (s *Server) ListenAndServe(ctx context.Context) error {
	srv := &http.Server{
		Addr:    net.JoinHostPort(s.host, strconv.Itoa(s.port)),
		Handler: s.handler(),
		// ReadHeaderTimeout bounds slowloris-style header dribbling
		// independently of ReadTimeout; MaxHeaderBytes caps header size so
		// a client cannot exhaust memory with unbounded headers. The cap has
		// to be BELOW net/http.DefaultMaxHeaderBytes (1 MiB) to do anything at
		// all -- setting it to that value, or leaving it zero, is the same
		// no-op. A static-site server has no legitimate 64 KiB header, let
		// alone a megabyte one.
		ReadTimeout:       15 * time.Second,
		ReadHeaderTimeout: 10 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    1 << 16, // 64 KiB (stdlib default is 1 MiB)
	}

	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", srv.Addr)
	if err != nil {
		return fmt.Errorf("listen: %w", err)
	}

	url := readyURL(ln.Addr())
	if s.ReadyFile != "" {
		if err := fsutil.WriteFile(s.ReadyFile, []byte(url+"\n"), 0o644); err != nil {
			_ = ln.Close()
			return fmt.Errorf("write ready file: %w", err)
		}
	}
	if s.Ready != nil {
		close(s.Ready)
	}

	fmt.Fprintf(s.ios.ErrOut, "Serving on %s\n", url)

	// Graceful shutdown: Serve runs in a goroutine; whichever of ctx
	// cancellation or Serve returning first wins.
	done := make(chan error, 1)
	go func() {
		done <- srv.Serve(ln)
	}()

	select {
	case <-ctx.Done():
		fmt.Fprintln(s.ios.ErrOut, "\nShutting down...")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return srv.Shutdown(shutdownCtx)
	case err := <-done:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	}
}

// handler builds the routes: every address a static export of the site has
// (export/layout.go), its data files read live, plus the API. A page's address
// is a folder with a trailing slash; ServeMux redirects one asked for without
// it, keeping the query.
func (s *Server) handler() http.Handler {
	mux := http.NewServeMux()
	// The API has its own mux, so its 404s and 405s, like its handlers'
	// errors and panics, come back as JSON (apiHandler).
	api := http.NewServeMux()

	if len(s.cities) == 1 {
		// Single-city mode: serve data at /data/{file}, the same layout a
		// single-city static export uses.
		entry := s.cities[0]
		mux.HandleFunc("GET /"+export.DataDirName+"/{file}", s.handleDataFile(entry))
		api.HandleFunc("GET "+apiPrefix+"snapshots", s.handleSnapshotsList(entry))
		mux.HandleFunc("GET /{$}", s.handleCityPage((*export.Site).CityPage))
		mux.HandleFunc("GET /"+export.PlayPath("")+"{$}", s.handleCityPage((*export.Site).PlayPage))
	} else {
		// Multi-city mode
		api.HandleFunc("GET "+apiPrefix+"cities", s.handleCitiesList)
		api.HandleFunc("GET "+apiPrefix+"cities/{slug}/snapshots", s.handleCitySnapshotsList)
		mux.HandleFunc("GET /"+export.SiteDataFileName, s.handleSiteData)
		mux.HandleFunc("GET /"+export.CityPath("{slug}")+export.DataDirName+"/{file}", s.handleCityDataFile)
		mux.HandleFunc("GET /"+export.CityPath("{slug}")+"{$}", s.handleCityPage((*export.Site).CityPage))
		mux.HandleFunc("GET /"+export.PlayPath("{slug}")+"{$}", s.handleCityPage((*export.Site).PlayPage))
		mux.HandleFunc("GET /{$}", s.handleSitePage("", (*export.Site).Landing))
		for _, p := range export.SitePages {
			mux.HandleFunc("GET /"+p.Path()+"{$}", s.handleSitePage(p.Name,
				func(site *export.Site) ([]byte, error) { return site.SitePage(p) }))
		}
	}

	// Site-root browser assets: the same list `pvmt export` writes.
	for _, name := range s.assets.Names() {
		mux.HandleFunc("GET /"+name, s.handleAsset(name))
	}

	mux.HandleFunc("GET /", s.handleNotFound)

	// Every /api/ request goes to the API mux, registered or not; a pattern
	// "/api/" on mux would conflict with "GET /".
	apiH := apiHandler(s.ios.ErrOut, api)
	root := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, apiPrefix) {
			apiH.ServeHTTP(w, r)
			return
		}
		mux.ServeHTTP(w, r)
	})
	return recoveryMiddleware(nosniffMiddleware(root), s.ios.ErrOut)
}

// readyURL formats the listener address as a URL suitable for the
// human banner and the --ready-file payload. For wildcard binds
// (0.0.0.0 / [::]) we substitute localhost so the value is directly
// usable by a client on the same host.
func readyURL(addr net.Addr) string {
	host, port, err := net.SplitHostPort(addr.String())
	if err != nil {
		return "http://" + addr.String()
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "localhost"
	}
	return "http://" + net.JoinHostPort(host, port)
}

func (s *Server) cityBySlug(slug string) *export.CityEntry {
	for i := range s.cities {
		if s.cities[i].Slug == slug {
			return &s.cities[i]
		}
	}
	return nil
}

// nosniffMiddleware stamps X-Content-Type-Options: nosniff on every
// response so browsers honor the declared Content-Type instead of
// MIME-sniffing (which can turn a data file into executable script). Set
// before the handler runs so it survives even a handler that writes its own
// headers and body.
func nosniffMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		next.ServeHTTP(w, r)
	})
}

func recoveryMiddleware(next http.Handler, errOut io.Writer) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		err := recovery.Guard(errOut, func() error {
			next.ServeHTTP(w, r)
			return nil
		})
		if err != nil {
			fmt.Fprintf(errOut, "panic context: %s %s\n", r.Method, r.URL.RequestURI())
			http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		}
	})
}
