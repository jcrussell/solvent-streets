package widths

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jcrussell/solvent-streets/internal/config"
	"github.com/jcrussell/solvent-streets/internal/db"
	"github.com/jcrussell/solvent-streets/internal/db/dbtest"
	"github.com/jcrussell/solvent-streets/internal/httpio"
	"github.com/jcrussell/solvent-streets/internal/streetwidth"
	"github.com/jcrussell/solvent-streets/pkg/cmd/factory"
	"github.com/jcrussell/solvent-streets/pkg/cmdutil"
	"github.com/jcrussell/solvent-streets/pkg/iostreams"
)

// imageryService answers as the imagery service does, without a network: a
// catalog of one flight over everything, and gray pictures. With broken set
// its catalog is no catalog.
type imageryService struct{ broken bool }

func (s *imageryService) RoundTrip(r *http.Request) (*http.Response, error) {
	answer := func(status int, body []byte) (*http.Response, error) {
		return &http.Response{StatusCode: status, Status: http.StatusText(status), Header: http.Header{},
			Body: io.NopCloser(bytes.NewReader(body)), Request: r}, nil
	}
	if strings.HasSuffix(r.URL.Path, "/query") {
		if s.broken {
			return answer(http.StatusOK, []byte(`<html>maintenance</html>`))
		}
		return answer(http.StatusOK, []byte(`{"features":[{"attributes":{"Name":"m_3812201_ne_10_060_20240520"},
			"geometry":{"rings":[[[-123,37],[-123,39],[-121,39],[-121,37],[-123,37]]]}}]}`))
	}
	var w, h int
	if _, err := fmt.Sscanf(r.URL.Query().Get("size"), "%d,%d", &w, &h); err != nil {
		return answer(http.StatusBadRequest, nil)
	}
	img := image.NewGray(image.Rect(0, 0, w, h))
	for i := range img.Pix {
		img.Pix[i] = 120
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, nil); err != nil {
		return nil, err
	}
	return answer(http.StatusOK, b.Bytes())
}

// measureFixture is a database of one city of six streets, configured with
// a state tag and no state in its name, and a Factory over it.
func measureFixture(t *testing.T) (*cmdutil.Factory, *bytes.Buffer, string) {
	t.Helper()
	ctx := context.Background()
	root, err := db.Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	cfg := &config.Config{Cities: []config.CityConfig{{Name: "Testville", Tags: []string{"state:CA"}}}}
	city := &cfg.Cities[0]
	id, err := root.EnsureCity(ctx, city.Slug(), city.Name, "test")
	if err != nil {
		t.Fatal(err)
	}
	store := root.ForCity(id)
	if err := store.SaveBoundary(ctx, `{"type":"Polygon","coordinates":[[[-122.1,37.9],[-121.9,37.9],[-121.9,38.4],[-122.1,38.4],[-122.1,37.9]]]}`, "test"); err != nil {
		t.Fatal(err)
	}
	roads := make([]db.Feature, 6)
	for i := range roads {
		lat := 38 + 0.0005*float64(i)
		roads[i] = db.Feature{ID: fmt.Sprintf("osm:way:%d", i+1), SourceAPI: "overpass",
			Tags:         map[string]string{"highway": "residential", "name": fmt.Sprintf("Street %d", i+1)},
			GeometryJSON: fmt.Sprintf(`{"type":"LineString","coordinates":[[-122.004,%.4f],[-122,%.4f]]}`, lat, lat)}
	}
	if err := store.UpsertFeatures(ctx, "roads", roads, []string{"overpass"}); err != nil {
		t.Fatal(err)
	}
	ios, _, stdout, _ := iostreams.Test()
	return &cmdutil.Factory{
		IOStreams: ios,
		Config:    func() (*config.Config, error) { return cfg, nil },
		RootDB:    func() (*db.RootStore, error) { return root, nil },
	}, stdout, t.TempDir()
}

// measure runs `pvmt widths measure --dir dir` against service.
func measure(t *testing.T, f *cmdutil.Factory, dir string, service *imageryService, args ...string) error {
	t.Helper()
	cmd := NewCmdMeasure(f, func(ctx context.Context, o *MeasureOptions) error {
		o.HttpClient = func() (*http.Client, error) { return &http.Client{Transport: service}, nil }
		o.Revision = func() (string, error) { return "abc123", nil }
		return runMeasure(ctx, o)
	})
	cmd.SetArgs(append([]string{"--dir", dir}, args...))
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	return cmd.ExecuteContext(context.Background())
}

// The command measures a configured city end to end: a first run is named
// for its day, the city's state comes from its tag, and its width file and
// row are what status and import go on from.
func TestMeasure_MeasuresACity(t *testing.T) {
	f, stdout, dir := measureFixture(t)
	if err := measure(t, f, dir, &imageryService{}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stdout.String(), "1 done, 0 without imagery, 0 held, 0 failed") {
		t.Errorf("stdout = %q", stdout.String())
	}
	layout := streetwidth.Layout{Dir: dir}
	if layout.Run = newestRun(layout); len(layout.Run) != len("2006-01-02") {
		t.Fatalf("the first run is named %q, want its day", layout.Run)
	}
	rows, err := streetwidth.ReadTable(layout.Table())
	if err != nil || len(rows) != 1 || rows[0].Status != streetwidth.StatusDone || rows[0].Revision != "abc123" || rows[0].Streets != 6 {
		t.Fatalf("rows = %+v, %v; want Testville done, six streets, by abc123", rows, err)
	}
	if _, err := os.Stat(layout.Widths("testville")); err != nil {
		t.Errorf("no width file: %v", err)
	}
	if drawn, ok, err := streetwidth.ReadDrawn(layout.Work("testville")); err != nil || !ok || drawn.Roads == "" {
		t.Errorf("drawn = %+v, %v, %v; want the roads the city was drawn from", drawn, ok, err)
	}
	// Run again, it goes on with the same run and has nothing left to do.
	stdout.Reset()
	if err := measure(t, f, dir, &imageryService{broken: true}); err != nil {
		t.Errorf("a second run, the city done: %v", err)
	}
	if !strings.Contains(stdout.String(), "Measured 0 of 1 cities in run "+layout.Run) {
		t.Errorf("stdout = %q, want the same run with nothing to measure", stdout.String())
	}
}

// A run in which a city failed fails, so that nothing goes on to store it
// as whole.
func TestMeasure_FailsWhenACityFailed(t *testing.T) {
	f, stdout, dir := measureFixture(t)
	err := measure(t, f, dir, &imageryService{broken: true}, "--run", "trial", "--stop-after", "5")
	if err == nil || !strings.Contains(err.Error(), "1 of 1 cities failed (testville)") {
		t.Fatalf("err = %v, want the run to fail and name the city", err)
	}
	if !strings.Contains(stdout.String(), "0 done, 0 without imagery, 0 held, 1 failed") {
		t.Errorf("stdout = %q", stdout.String())
	}
}

// With --json the report of the cities measured is one document on stdout.
func TestMeasure_JSON(t *testing.T) {
	f, stdout, dir := measureFixture(t)
	if err := measure(t, f, dir, &imageryService{}, "--run", "trial", "--json"); err != nil {
		t.Fatal(err)
	}
	var doc measureDoc
	if err := json.Unmarshal(stdout.Bytes(), &doc); err != nil {
		t.Fatalf("stdout is no JSON document: %v\n%s", err, stdout)
	}
	if doc.Run != "trial" || doc.CityCount != 1 || doc.DoneCount != 1 || len(doc.Cities) != 1 ||
		doc.Cities[0].Slug != "testville" || doc.Cities[0].Status != "done" || doc.WidthsDir != filepath.Join(dir, "runs", "trial", "widths") {
		t.Errorf("doc = %+v, want Testville done in run trial", doc)
	}
}

// The imagery is asked for with the factory's uncached client, which keeps
// the factory's rules for a redirect: none from https to plain http,
// whatever else the request may reach.
func TestImageryClient_RefusesARedirectToPlainHTTP(t *testing.T) {
	f := factory.New()
	client, err := imageryClient(f.UncachedHttpClient, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if client.Timeout != time.Minute {
		t.Errorf("timeout %v, want a minute", client.Timeout)
	}
	ctx := httpio.WithAllowPrivate(context.Background())
	from, _ := http.NewRequestWithContext(ctx, http.MethodGet, "https://imagery.example/exportImage", nil)
	to, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://imagery.example/exportImage", nil)
	if err := client.CheckRedirect(to, []*http.Request{from}); err == nil || !strings.Contains(err.Error(), "redirect blocked") {
		t.Errorf("https to http: err = %v, want the redirect blocked", err)
	}
	if shared, _ := f.UncachedHttpClient(); shared.Timeout != 0 {
		t.Errorf("the factory's client has timeout %v: the widths timeout is set on a copy", shared.Timeout)
	}
}
