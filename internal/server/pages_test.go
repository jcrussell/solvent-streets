package server

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jcrussell/solvent-streets/internal/config"
	"github.com/jcrussell/solvent-streets/internal/db"
	"github.com/jcrussell/solvent-streets/internal/db/dbtest"
	"github.com/jcrussell/solvent-streets/internal/export"
	"github.com/jcrussell/solvent-streets/internal/results"
	"github.com/jcrussell/solvent-streets/pkg/iostreams"
)

// boundaryStore is a city's store whose boundary is read from get.
func boundaryStore(get func() (string, error)) *dbtest.MockStore {
	return &dbtest.MockStore{GetBoundaryFunc: func(context.Context) (string, error) { return get() }}
}

// ingested is the store of a city with its boundary in.
func ingested() *dbtest.MockStore {
	return boundaryStore(func() (string, error) { return testBoundary, nil })
}

// pageServer serves cfg's cities, each read from the store in its place. log
// is what the server reports.
func pageServer(t *testing.T, cfg *config.Config, stores ...db.Store) (srv *Server, log *bytes.Buffer) {
	t.Helper()
	entries := make([]export.CityEntry, len(cfg.Cities))
	for i, c := range cfg.Cities {
		entries[i] = export.CityEntry{Config: cfg, City: c, Store: stores[i], Slug: c.Slug()}
	}
	ios, _, _, errOut := iostreams.Test()
	return New(entries, "127.0.0.1", 0, ios, testAssets(t)), errOut
}

// cities is a config naming one city per name.
func cities(names ...string) *config.Config {
	cfg := &config.Config{}
	for _, n := range names {
		cfg.Cities = append(cfg.Cities, config.CityConfig{Name: n})
	}
	return cfg
}

func getPage(srv *Server, target string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	srv.handler().ServeHTTP(w, httptest.NewRequestWithContext(context.Background(), http.MethodGet, target, nil))
	return w
}

// wantPage is getPage for an address that must have a page.
func wantPage(t *testing.T, srv *Server, target string) string {
	t.Helper()
	w := getPage(srv, target)
	if w.Code != http.StatusOK {
		t.Fatalf("GET %s = %d, want 200: %s", target, w.Code, w.Body.String())
	}
	if got := w.Header().Get("Content-Type"); !strings.HasPrefix(got, "text/html") {
		t.Errorf("GET %s Content-Type = %q, want text/html", target, got)
	}
	if got := w.Header().Get("Cache-Control"); got != "public, max-age=300" {
		t.Errorf("GET %s Cache-Control = %q, want %q", target, got, "public, max-age=300")
	}
	return w.Body.String()
}

func wantTitle(t *testing.T, target, body, want string) {
	t.Helper()
	m := regexp.MustCompile(`<title>([^<]*)</title>`).FindStringSubmatch(body)
	if m == nil || !strings.Contains(m[1], want) {
		t.Errorf("GET %s is titled %q, want it to name %q", target, m, want)
	}
}

// The live server answers every address a static export of the same cities
// writes a page at.
func TestPages_AnswerEveryExportedAddress(t *testing.T) {
	for name, tc := range map[string]struct {
		cfg    *config.Config
		stores []db.Store
	}{
		"one city": {cities("City A"), []db.Store{ingested()}},
		"many":     {cities("City A", "City B"), []db.Store{ingested(), ingested()}},
	} {
		t.Run(name, func(t *testing.T) {
			srv, _ := pageServer(t, tc.cfg, tc.stores...)
			var listed []export.CityInfo
			if len(srv.cities) > 1 {
				var err error
				if listed, err = srv.listedCities(context.Background()); err != nil {
					t.Fatal(err)
				}
			}
			for _, path := range export.PagePaths(listed) {
				wantPage(t, srv, "/"+path)
			}
		})
	}
}

func TestCityPages_ShowTheCityInTheirAddress(t *testing.T) {
	srv, _ := pageServer(t, cities("City B", "City A"), ingested(), ingested())
	for _, c := range srv.cities {
		for _, path := range []string{export.CityPath(c.Slug), export.PlayPath(c.Slug)} {
			body := wantPage(t, srv, "/"+path)
			wantTitle(t, "/"+path, body, c.City.Name)
			if !strings.Contains(body, `"city":"`+c.Slug+`"`) {
				t.Errorf("GET /%s: the page's scripts are not told its city is %s", path, c.Slug)
			}
			if !strings.Contains(body, `id="city-select"`) {
				t.Errorf("GET /%s has no city menu", path)
			}
		}
	}
}

// An address without its trailing slash is sent to the one with it, still
// asking for the same view.
func TestPages_MissingSlashKeepsTheQuery(t *testing.T) {
	srv, _ := pageServer(t, cities("City A", "City B"), ingested(), ingested())
	a := srv.cities[0].Slug
	for _, target := range []string{"/cities/" + a + "?tab=map&tag=state:CA", "/cities/" + a + "/play?tag=state:CA", "/compare?vs=" + a} {
		w := getPage(srv, target)
		if w.Code < 300 || w.Code > 399 {
			t.Errorf("GET %s = %d, want a redirect", target, w.Code)
			continue
		}
		if got, want := w.Header().Get("Location"), strings.Replace(target, "?", "/?", 1); got != want {
			t.Errorf("GET %s leads to %q, want %q", target, got, want)
		}
	}
}

func TestPages_UnknownAddressIsTheNotFoundPage(t *testing.T) {
	many, _ := pageServer(t, cities("City A", "City B"), ingested(), ingested())
	one, _ := pageServer(t, cities("City A"), ingested())
	for _, tc := range []struct {
		srv    *Server
		target string
	}{
		{many, "/cities/no-such-city/"}, {many, "/cities/no-such-city/play/"}, {many, "/play/"}, {many, "/no-such-page"},
		{one, "/compare/"}, {one, "/cities/" + one.cities[0].Slug + "/"},
	} {
		w := getPage(tc.srv, tc.target)
		if w.Code != http.StatusNotFound {
			t.Errorf("GET %s = %d, want 404", tc.target, w.Code)
		}
		if !strings.Contains(w.Body.String(), `href="/"`) {
			t.Errorf("GET %s: the 404 page has no way home: %s", tc.target, w.Body.String())
		}
		if got := w.Header().Get("Cache-Control"); got != "" {
			t.Errorf("GET %s: the 404 is cached (%q)", tc.target, got)
		}
	}
}

// Building a city's page reads its data, so it is built once.
func TestCityPage_IsBuiltOnce(t *testing.T) {
	var reads atomic.Int32
	srv, _ := pageServer(t, cities("Test City"), boundaryStore(func() (string, error) { reads.Add(1); return testBoundary, nil }))
	first := wantPage(t, srv, "/")
	after := reads.Load()
	if second := wantPage(t, srv, "/"); second != first {
		t.Error("the same page differs between requests")
	}
	if got := reads.Load(); got != after {
		t.Errorf("the second request read the boundary again: %d reads, then %d", after, got)
	}
}

// The snapshot picker needs the API, which only the live server has.
func TestCityPage_OffersSnapshots(t *testing.T) {
	srv, _ := pageServer(t, cities("Test City"), ingested())
	if !strings.Contains(wantPage(t, srv, "/"), `id="snapshot-picker"`) {
		t.Error("the live server's page has no snapshot picker")
	}
}

// ?snapshot= picks what the page itself is written from, not only the data
// files it loads.
func TestCityPage_IsWrittenFromTheSnapshotAsked(t *testing.T) {
	at := func(area float64) *dbtest.MockStore {
		s := ingested()
		s.CityMetrics = results.TotalRows(srvRtRoads, results.Totals{Area: area, Features: 1})
		return s
	}
	latest := at(999000)
	latest.ResolveSnapshotFunc = func(_ context.Context, name string) (int64, error) {
		if name == "v1" {
			return 1, nil
		}
		return 0, db.ErrSnapshotNotFound
	}
	latest.WithSnapshotFunc = func(int64, string) db.Store {
		s := at(1000)
		s.ListSnapshotsFunc = func(context.Context) ([]db.SnapshotCity, error) { return []db.SnapshotCity{{ID: 1, Name: "v1"}}, nil }
		return s
	}
	srv, _ := pageServer(t, cities("Test City"), latest)
	seed := regexp.MustCompile(`"forecast_seed":\{.*`)
	now, then := seed.FindString(wantPage(t, srv, "/")), seed.FindString(wantPage(t, srv, "/?snapshot=v1"))
	if now == "" || now == then {
		t.Errorf("the page for v1 carries the latest forecast settings: %.200s", then)
	}
	if w := getPage(srv, "/?snapshot=v9"); w.Code != http.StatusNotFound {
		t.Errorf("GET /?snapshot=v9 = %d, want 404", w.Code)
	}
}

func TestPlayPage_HasTheGameControls(t *testing.T) {
	srv, _ := pageServer(t, cities("Test City"), ingested())
	body := wantPage(t, srv, "/play/")
	if strings.Contains(body, `id="city-select"`) {
		t.Error("the Play page of a one-city server has a city menu")
	}
	for _, want := range []string{
		`id="game-root"`,
		`href="../?tab=map"`, // back to the city's page
		`id="reset-btn"`,
		`id="brush-size"`,
		`id="start-btn"`,
		`id="horizon-buttons"`,
		`data-horizon="endless"`,
		`id="start-budget-slider"`,
		`id="start-projection"`,
		`id="speed-buttons"`,
		`data-speed="2"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the Play page has no %q", want)
		}
	}
	// The budget is set before the game starts, not during it.
	for _, gone := range []string{`id="budget-slider"`, `id="hud-solvency"`} {
		if strings.Contains(body, gone) {
			t.Errorf("the Play page has %q", gone)
		}
	}
}

// A city with no boundary ingested has no pages. The others leave it out of
// their menu, and the log says so.
func TestPages_CityWithoutABoundary(t *testing.T) {
	srv, log := pageServer(t, cities("City A", "City B"), ingested(), boundaryStore(func() (string, error) { return "", nil }))
	a, b := srv.cities[0].Slug, srv.cities[1].Slug
	for _, path := range []string{export.CityPath(b), export.PlayPath(b)} {
		w := getPage(srv, "/"+path)
		if w.Code != http.StatusNotFound {
			t.Errorf("GET /%s = %d, want 404", path, w.Code)
		}
		if body := w.Body.String(); !strings.Contains(body, "City B") || !strings.Contains(body, "pvmt all ingest") {
			t.Errorf("GET /%s = %q, want it to say how to build City B", path, body)
		}
	}
	if body := wantPage(t, srv, "/"); !strings.Contains(body, export.CityPath(a)) || strings.Contains(body, export.CityPath(b)) {
		t.Error("the landing page should link City A and not City B")
	}
	if !strings.Contains(log.String(), b) {
		t.Errorf("City B was left out without a word: %q", log.String())
	}
}

// A read that fails is an error the next request retries: neither a page
// without the city nor the failure is kept.
func TestPages_RecoverFromAFailedRead(t *testing.T) {
	var broken atomic.Bool
	flaky := boundaryStore(func() (string, error) {
		if broken.Load() {
			return "", errors.New("db unavailable")
		}
		return testBoundary, nil
	})
	for _, path := range []string{"/", "/explore/", "/cities/city-b/", "/cities/city-b/play/"} {
		srv, _ := pageServer(t, cities("City A", "City B"), ingested(), flaky)
		broken.Store(true)
		if w := getPage(srv, path); w.Code != http.StatusInternalServerError {
			t.Errorf("GET %s while City B cannot be read = %d, want 500", path, w.Code)
		}
		broken.Store(false)
		wantPage(t, srv, path)
	}
}

// The pages open in the unit system the caller chose (pvmt serve passes
// --units), and in the config's own when none was chosen.
func TestCityPage_UnitSystem(t *testing.T) {
	for _, tc := range []struct{ chosen, want string }{
		{"", "imperial"},
		{"metric", "metric"},
	} {
		cfg := cities("Test City")
		cfg.Display.Units = "imperial"
		srv, _ := pageServer(t, cfg, ingested())
		srv.UnitSystem = tc.chosen
		if body := wantPage(t, srv, "/"); !strings.Contains(body, `"unit_system":"`+tc.want+`"`) {
			t.Errorf("UnitSystem %q: the page does not open in %s", tc.chosen, tc.want)
		}
	}
}

// A one-city page's Settings tab shows the config file as written, less any
// arcgis_url token.
func TestCityPage_PublishesNoArcGISToken(t *testing.T) {
	const secret = "s3cr3t-tok"
	arcgis := "https://gis.example/FeatureServer/0/query?token=" + secret
	src := filepath.Join(t.TempDir(), "pvmt.toml")
	if err := os.WriteFile(src, []byte("[[cities]]\nname = \"Test City\"\narcgis_url = \""+arcgis+"\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{SourcePath: src, Cities: []config.CityConfig{{Name: "Test City", ArcGISURL: arcgis}}}
	srv, _ := pageServer(t, cfg, ingested())
	body := wantPage(t, srv, "/")
	if strings.Contains(body, secret) {
		t.Error("the served page carries the arcgis_url token")
	}
	if !strings.Contains(body, "token=REDACTED") {
		t.Error("the served page's Settings tab does not show the redacted arcgis_url")
	}
}
