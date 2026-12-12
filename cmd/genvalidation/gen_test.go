package main

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jcrussell/solvent-streets/internal/config"
	"github.com/jcrussell/solvent-streets/internal/db"
	"github.com/jcrussell/solvent-streets/internal/forecast"
	"github.com/jcrussell/solvent-streets/internal/offlinetest"
	"github.com/jcrussell/solvent-streets/internal/resource"
	"github.com/jcrussell/solvent-streets/internal/results"
)

func TestMain(m *testing.M) { offlinetest.Main(m) }

func TestReplaceRegion(t *testing.T) {
	doc := strings.Join([]string{
		"# Page",
		"",
		"Prose before.",
		"",
		beginMarker("t"),
		"",
		"| old |",
		"",
		endMarker("t"),
		"",
		"Prose after.",
		"",
	}, "\n")
	got, err := replaceRegion([]byte(doc), "t", "| new |\n|---|\n")
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Replace(doc, "| old |", "| new |\n|---|", 1)
	if string(got) != want {
		t.Errorf("replaced:\n%s\nwant:\n%s", got, want)
	}
	again, err := replaceRegion(got, "t", "| new |\n|---|\n")
	if err != nil || !bytes.Equal(again, got) {
		t.Errorf("a second replacement changed the page (%v):\n%s", err, again)
	}

	for name, bad := range map[string]string{
		"no begin":     "x\n" + endMarker("t") + "\n",
		"no end":       beginMarker("t") + "\nx\n",
		"end first":    endMarker("t") + "\n" + beginMarker("t") + "\n",
		"begin twice":  beginMarker("t") + "\n" + beginMarker("t") + "\n" + endMarker("t") + "\n",
		"inline begin": "see " + beginMarker("t") + "\n" + endMarker("t") + "\n",
	} {
		if _, err := replaceRegion([]byte(bad), "t", "y"); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestFormatting(t *testing.T) {
	for _, c := range []struct{ got, want string }{
		{thousands(2052), "2,052"},
		{thousands(450), "450"},
		{thousands(1234567.4), "1,234,567"},
		{budgetLabel(60e6), "$60.0M"},
		{budgetLabel(10063947), "$10.1M"},
		{budgetLabel(4.85e6), "$4.85M"},
		{budgetLabel(4.8e6), "$4.8M"},
		{signed(-6.04, 1), "−6.0"},
		{signed(0.44, 1), "+0.4"},
		{signed(-0.04, 1), "0.0"},
		{displayName("san-leandro-ca"), "San Leandro"},
		{measuredLabel("full"), "every street"},
		{measuredLabel(""), "—"},
	} {
		if c.got != c.want {
			t.Errorf("got %q, want %q", c.got, c.want)
		}
	}
}

// fixtureFigures gives each §1 city the area whose implied width is
// widths[slug] feet per lane-mile, a sampled width basis and one cohort.
func fixtureFigures(widths map[string]float64) figures {
	figs := figures{}
	for _, c := range areaCities {
		w := widths[c.Slug]
		area := w * c.LaneMiles * feetPerMile / 10.763910417
		figs[c.Slug] = cityFigures{
			Area:       area,
			Cohorts:    []forecast.BacktestCohort{{Classification: "residential", Area: area}},
			WidthBasis: "sample",
		}
	}
	return figs
}

func TestAreaTable_OrderAndFormat(t *testing.T) {
	figs := fixtureFigures(map[string]float64{
		"oakland-ca": 19.0, "berkeley-ca": 14.0, "fremont-ca": 15.0, "hayward-ca": 16.0,
		// Livermore and Dublin tie as printed, so they go by name.
		"livermore-ca": 17.04, "san-leandro-ca": 18.0, "pleasanton-ca": 12.0, "dublin-ca": 16.96,
	})
	b := figs["berkeley-ca"]
	b.WidthBasis = "full"
	figs["berkeley-ca"] = b

	table, span, err := areaTable(figs)
	if err != nil {
		t.Fatal(err)
	}
	var order []string
	for _, l := range strings.Split(strings.TrimSpace(table), "\n")[2:] {
		order = append(order, strings.TrimSpace(strings.Split(l, "|")[1]))
	}
	want := []string{"Pleasanton", "Berkeley", "Fremont", "Hayward", "Dublin", "Livermore", "San Leandro", "Oakland"}
	if strings.Join(order, ",") != strings.Join(want, ",") {
		t.Errorf("order %v, want %v", order, want)
	}
	if !strings.Contains(table, "| Berkeley | 33.3M sf | 450 | 14.0 | 1.17× | every street |\n") {
		t.Errorf("Berkeley's row is not formatted as the page's:\n%s", table)
	}
	if !strings.Contains(table, "| Oakland | 205.9M sf | 2,052 | 19.0 | 1.58× | sample |\n") {
		t.Errorf("Oakland's row is not formatted as the page's:\n%s", table)
	}
	if span[0] < 0.9999 || span[0] > 1.0001 || span[1] < 1.583 || span[1] > 1.584 {
		t.Errorf("span %v, want 1.00–1.58", span)
	}
	again, _, _ := areaTable(figs)
	if again != table {
		t.Error("a second rendering differs")
	}
	delete(figs, "dublin-ca")
	if _, _, err := areaTable(figs); err == nil {
		t.Error("a city with no figures rendered")
	}
}

// committedFigures are the figures the committed reference data and backtest
// fixture were generated from, read back out of them.
func committedFigures(t *testing.T) ([]byte, []byte, figures) {
	t.Helper()
	refRaw, err := os.ReadFile(filepath.Join("..", "..", referencePath))
	if err != nil {
		t.Fatal(err)
	}
	btRaw, err := os.ReadFile(filepath.Join("..", "..", backtestPath))
	if err != nil {
		t.Fatal(err)
	}
	ref, err := parseReference(refRaw)
	if err != nil {
		t.Fatal(err)
	}
	bt, err := parseBacktest(btRaw)
	if err != nil {
		t.Fatal(err)
	}
	figs := figures{}
	for _, c := range ref.Cities {
		figs[c.Slug] = cityFigures{Area: c.PavedAreaSqM}
	}
	for _, c := range bt.Cities {
		f := figs[c.Slug]
		f.Cohorts = c.Cohorts
		figs[c.Slug] = f
	}
	return refRaw, btRaw, figs
}

// TestUpdate_CommittedFilesRoundTrip: regenerating the committed files from
// their own figures changes no byte, so a regeneration's diff shows only
// figures that moved.
func TestUpdate_CommittedFilesRoundTrip(t *testing.T) {
	refRaw, btRaw, figs := committedFigures(t)
	ref, _, err := updateReference(refRaw, figs)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(ref, refRaw) {
		t.Errorf("reference.json does not round-trip:\n%s", ref)
	}
	bt, _, err := updateBacktest(btRaw, figs)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(bt, btRaw) {
		t.Errorf("the backtest fixture does not round-trip:\n%s", bt)
	}
}

// TestBacktestTable_MatchesThePage: the page's budgeted-backtest table is the
// one the committed fixture renders, so the fixture and the page cannot
// drift apart between regenerations.
func TestBacktestTable_MatchesThePage(t *testing.T) {
	_, btRaw, _ := committedFigures(t)
	bt, err := parseBacktest(btRaw)
	if err != nil {
		t.Fatal(err)
	}
	res, err := backtestTable(bt)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := os.ReadFile(filepath.Join("..", "..", validationPath))
	if err != nil {
		t.Fatal(err)
	}
	got, err := replaceRegion(doc, regionBudgetedBacktest, res.table)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, doc) {
		t.Errorf("docs/validation.md's budgeted backtest is not the committed fixture's; run 'make validation-figures'. The fixture renders:\n%s", res.table)
	}
}

// seedDatabase writes a database at path holding each §1 city of cfg with
// figs as its city-maintained roads, committed and frozen into snapshot name.
func seedDatabase(t *testing.T, path string, cfg *config.Config, figs figures, name string) {
	t.Helper()
	ctx := context.Background()
	root, err := db.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	roads := resource.TypeRoads.With(resource.ScopeCity)
	var reqs []db.SnapshotRequest
	for i := range cfg.Cities {
		city := &cfg.Cities[i]
		f, ok := figs[city.Slug()]
		if !ok {
			continue
		}
		id, err := root.EnsureCity(ctx, city.Slug(), city.Name, cfg.CityConfigID(city))
		if err != nil {
			t.Fatal(err)
		}
		store := root.ForCity(id)
		hash := cfg.CityHash(city)
		run, err := store.CreateRun(ctx, "roads", hash, nil)
		if err != nil {
			t.Fatal(err)
		}
		rows := results.TotalRows(roads, results.Totals{Area: f.Area})
		var cohorts []results.Cohort
		for _, k := range f.Cohorts {
			cohorts = append(cohorts, results.Cohort{Class: k.Classification, Area: k.Area})
		}
		rows = append(rows, results.CohortRows(roads, cohorts)...)
		width := results.RoadWidth{Length: 1000, Read: 100, ReadCount: 100, SampleCount: 100}
		if f.WidthBasis == "full" {
			width = results.RoadWidth{Length: 1000, Read: 950, ReadCount: 400}
		}
		rows = append(rows, results.RoadWidthRows(roads, []results.RoadWidth{width})...)
		if err := store.SaveCityMetrics(ctx, run.ID, rows); err != nil {
			t.Fatal(err)
		}
		if err := store.CommitLatest(ctx, hash, config.ComputeEpoch, map[string]int64{"roads": run.ID}); err != nil {
			t.Fatal(err)
		}
		reqs = append(reqs, db.SnapshotRequest{CityID: id, ConfigHash: hash, HexEdgeM: 100})
	}
	if _, err := root.CreateSnapshot(ctx, name, config.ComputeEpoch, reqs); err != nil {
		t.Fatal(err)
	}
}

// TestRun_SmallDatabase runs the generator end to end over a database of the
// §1 cities: it rewrites the stale figures and only those, a second run
// changes nothing, and the database is only read.
func TestRun_SmallDatabase(t *testing.T) {
	dir := t.TempDir()
	var toml strings.Builder
	toml.WriteString("config_id = \"fixture\"\n")
	for _, c := range areaCities {
		toml.WriteString("\n[[cities]]\nname = \"" + displayName(c.Slug) + ", CA\"\noverpass = true\n")
	}
	cfgDir := filepath.Join(dir, "cfg")
	writeFile(t, filepath.Join(cfgDir, "pvmt.toml"), toml.String())
	cfg, err := config.Load(filepath.Join(cfgDir, "pvmt.toml"))
	if err != nil {
		t.Fatal(err)
	}

	widths := map[string]float64{}
	for i, c := range areaCities {
		widths[c.Slug] = 14 + float64(i)
	}
	figs := fixtureFigures(widths)
	b := figs["berkeley-ca"]
	b.Area = 3_000_000.4
	b.Cohorts = []forecast.BacktestCohort{{Classification: "tertiary", Area: 1_000_000.4}, {Classification: "residential", Area: 2_000_000}}
	b.WidthBasis = "full"
	figs["berkeley-ca"] = b
	dbPath := filepath.Join(dir, "pvmt.db")
	seedDatabase(t, dbPath, cfg, figs, "fixture-snap")
	before, err := os.Stat(dbPath)
	if err != nil {
		t.Fatal(err)
	}

	work := filepath.Join(dir, "repo")
	writeFile(t, filepath.Join(work, referencePath), `{
  "_comment": [
    "fixture"
  ],
  "yardstick_per_sqm_year": {
    "value": 5.6,
    "low": 4.5,
    "high": 6.5,
    "source": "fixture"
  },
  "cities": [
    {
      "slug": "berkeley-ca",
      "name": "Berkeley, CA",
      "pci": 56,
      "decay_rate": 0.045,
      "paved_area_sqm": 1,
      "current_budget": 15000000,
      "published_break_even_budget": 18300000,
      "sources": [
        "fixture"
      ]
    }
  ]
}
`)
	writeFile(t, filepath.Join(work, backtestPath), `{
 "_comment": "fixture",
 "cities": [
  {
   "slug": "berkeley-ca",
   "pci_2019": 57,
   "pci_2024": 56,
   "current_budget": 15000000,
   "growth_rate": 0.005,
   "cohorts": [
    {
     "classification": "residential",
     "area": 1
    }
   ]
  }
 ]
}
`)
	page := "# Validation\n\n" +
		beginMarker(regionPavementArea) + "\n\nstale\n\n" + endMarker(regionPavementArea) + "\n\nProse.\n\n" +
		beginMarker(regionBudgetedBacktest) + "\n\nstale\n\n" + endMarker(regionBudgetedBacktest) + "\n\nMore prose.\n"
	writeFile(t, filepath.Join(work, validationPath), page)
	t.Chdir(work)

	opts := options{configDir: cfgDir, dbPath: dbPath}
	var log bytes.Buffer
	changed, err := run(context.Background(), opts, &log)
	if err != nil {
		t.Fatalf("run: %v\n%s", err, log.String())
	}
	if !changed {
		t.Fatalf("the first run changed nothing:\n%s", log.String())
	}
	if !strings.Contains(log.String(), "reading snapshot fixture-snap") {
		t.Errorf("did not read the newest snapshot:\n%s", log.String())
	}

	ref := readFile(t, referencePath)
	if !strings.Contains(ref, `"paved_area_sqm": 3000000,`) || !strings.Contains(ref, `"current_budget": 15000000,`) {
		t.Errorf("reference.json:\n%s", ref)
	}
	bt := readFile(t, backtestPath)
	if !strings.Contains(bt, "\"classification\": \"residential\",\n     \"area\": 2000000\n    },\n    {\n     \"classification\": \"tertiary\",\n     \"area\": 1000000\n") {
		t.Errorf("the backtest fixture's cohorts are not the city's, by class:\n%s", bt)
	}
	doc := readFile(t, validationPath)
	for _, want := range []string{
		"| Oakland | 151.7M sf | 2,052 | 14.0 | 1.17× | sample |\n",
		"| Berkeley | 32.3M sf | 450 | 13.6 | 1.13× | every street |\n",
		"| Berkeley | $15.0M | 57 |",
		"\n\nProse.\n\n",
		"\n\nMore prose.\n",
	} {
		if !strings.Contains(doc, want) {
			t.Errorf("validation.md lacks %q:\n%s", want, doc)
		}
	}
	if strings.Contains(doc, "stale") {
		t.Errorf("validation.md kept a stale region:\n%s", doc)
	}

	log.Reset()
	opts.check = true
	changed, err = run(context.Background(), opts, &log)
	if err != nil || changed {
		t.Errorf("a second run would change the files (%v):\n%s", err, log.String())
	}
	opts.check, opts.latest = false, true
	changed, err = run(context.Background(), opts, io.Discard)
	if err != nil || changed {
		t.Errorf("the latest compute, which the snapshot froze, reads differently (%v)", err)
	}

	after, err := os.Stat(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if !after.ModTime().Equal(before.ModTime()) || after.Size() != before.Size() {
		t.Error("the database was written")
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
