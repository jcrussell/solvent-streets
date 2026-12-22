package widths

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/jcrussell/solvent-streets/internal/build"
	"github.com/jcrussell/solvent-streets/internal/db"
	"github.com/jcrussell/solvent-streets/internal/featattr"
	"github.com/jcrussell/solvent-streets/internal/offlinetest"
	"github.com/jcrussell/solvent-streets/internal/resource"
	"github.com/jcrussell/solvent-streets/internal/streetwidth"
	"github.com/jcrussell/solvent-streets/pkg/cmd/cmdtest"
	"github.com/jcrussell/solvent-streets/pkg/cmdutil"
	"github.com/jcrussell/solvent-streets/pkg/iostreams"
)

func TestMain(m *testing.M) { offlinetest.Main(m) }

// fixture is a cmdtest.RoadsCity and a run directory to put a run's files
// in.
type fixture struct {
	*cmdtest.RoadsCity
	layout streetwidth.Layout
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	layout := streetwidth.Layout{Dir: t.TempDir(), Run: "trial"}
	if err := os.MkdirAll(layout.WidthsDir(), 0o750); err != nil {
		t.Fatal(err)
	}
	return &fixture{RoadsCity: cmdtest.NewRoadsCity(t), layout: layout}
}

// run executes `pvmt widths <args>` against the fixture's run.
func (fx *fixture) run(args ...string) error {
	cmd := NewCmdWidths(fx.F)
	return cmdtest.RunContext(context.Background(), cmd, append(args, "--dir", fx.layout.Dir, "--run", fx.layout.Run)...)
}

// done writes a done row and the width file content for Test City.
func (fx *fixture) done(t *testing.T, row streetwidth.CityRow, widths string) {
	t.Helper()
	row.Slug, row.Name, row.Status = "test-city", "Test City", streetwidth.StatusDone
	if row.Source == "" {
		row.Source, row.Observed = "pvmt abc reader def on every street", "2024-05-20"
	}
	if err := streetwidth.WriteTable(fx.layout.Table(), []streetwidth.CityRow{row}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fx.layout.Widths("test-city"), []byte(widths), 0o600); err != nil {
		t.Fatal(err)
	}
}

func (fx *fixture) stored(t *testing.T) []db.FeatureAttribute {
	t.Helper()
	rows, err := fx.Store.ListFeatureAttributes(context.Background(), resource.TypeRoads, featattr.Width)
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

const fullWidths = "id,class,name,width\nw1,residential,A Street,9.50\nw2,residential,B Street,\nw3,residential,C Street,11.25\n"

// An import stores a done city's widths under the source and date its row
// carries, and storing them again changes nothing.
func TestImport_StoresADoneCity(t *testing.T) {
	fx := newFixture(t)
	fx.done(t, streetwidth.CityRow{Mode: streetwidth.ModeFull, Streets: 3, StreetsRead: 2}, fullWidths)
	if err := fx.run("import"); err != nil {
		t.Fatal(err)
	}
	rows := fx.stored(t)
	if len(rows) != 2 || rows[0].Source != "pvmt abc reader def on every street" || rows[0].ObservedAt.Format("2006-01-02") != "2024-05-20" {
		t.Fatalf("stored %+v, want the two widths under the row's source and date", rows)
	}
	if !strings.Contains(fx.Stdout.String(), "Test City: stored 2 widths") {
		t.Errorf("stdout = %q", fx.Stdout.String())
	}
	fx.Stdout.Reset()
	if err := fx.run("import"); err != nil || !strings.Contains(fx.Stdout.String(), "already stored 2 widths") {
		t.Errorf("second import: %v, stdout %q; want it to say the widths are stored already", err, fx.Stdout.String())
	}
}

func TestImport_DryRunStoresNothing(t *testing.T) {
	fx := newFixture(t)
	fx.done(t, streetwidth.CityRow{Mode: streetwidth.ModeFull, Streets: 3, StreetsRead: 2}, fullWidths)
	// A dry run reads through the store that writes nothing.
	fx.F.CityDB = func(context.Context) (db.Store, error) { return nil, errors.New("a dry run opened the writing store") }
	if err := fx.run("import", "--dry-run"); err != nil {
		t.Fatal(err)
	}
	if rows := fx.stored(t); len(rows) != 0 {
		t.Errorf("a dry run stored %d widths", len(rows))
	}
	if !strings.Contains(fx.Stdout.String(), "would store 2 widths") {
		t.Errorf("stdout = %q", fx.Stdout.String())
	}
}

// A street that is no stored road means the roads were ingested again since
// the streets were drawn: the city is held and nothing of it is stored.
func TestImport_HoldsACityWhoseStreetsAreGone(t *testing.T) {
	fx := newFixture(t)
	fx.done(t, streetwidth.CityRow{Mode: streetwidth.ModeFull, Streets: 2, StreetsRead: 2},
		"id,class,name,width\nw1,residential,A Street,9.50\ngone,residential,B Street,8.00\n")
	err := fx.run("import")
	if err == nil || !strings.Contains(err.Error(), "held: 1 of its 2 streets") {
		t.Fatalf("err = %v, want the city held", err)
	}
	if rows := fx.stored(t); len(rows) != 0 {
		t.Errorf("a held city stored %d widths", len(rows))
	}
}

// A city the run did not finish is passed over, which for the only city is
// no result.
func TestImport_PassesOverACityThatIsNotDone(t *testing.T) {
	fx := newFixture(t)
	if err := streetwidth.WriteTable(fx.layout.Table(), []streetwidth.CityRow{{Slug: "test-city", Name: "Test City", Status: streetwidth.StatusNoImagery}}); err != nil {
		t.Fatal(err)
	}
	if err := fx.run("import"); !errors.Is(err, cmdutil.ErrNoResults) {
		t.Errorf("err = %v, want ErrNoResults", err)
	}
	if !strings.Contains(fx.Stderr.String(), "no_imagery") {
		t.Errorf("stderr = %q, want the city's status", fx.Stderr.String())
	}
}

const sampleWidths = "id,class,name,oneway,width,represented_length_m,basis\n" +
	"w1,residential,A Street,,9.50,100.0,sample\n" +
	"w2,residential,B Street,,,,sample\n" +
	"w3,residential,C Street,,31.00,,incidental\n"

// Status reports a sound run and lists the widths outside 3.5 to 25 m.
func TestStatus_ReportsAndListsExtremes(t *testing.T) {
	fx := newFixture(t)
	fx.done(t, streetwidth.CityRow{Mode: streetwidth.ModeSample, Streets: 2, StreetsRead: 1, Incidental: 1}, sampleWidths)
	extremes := filepath.Join(t.TempDir(), "extremes.csv")
	if err := fx.run("status", "--extremes", extremes); err != nil {
		t.Fatal(err)
	}
	out := fx.Stdout.String()
	for _, want := range []string{"Run trial, 1 cities: 1 done.", "test-city read 1 of 2", "1 widths are outside 3.5 to 25 m, 1 of them not reviewed yet"} {
		if !strings.Contains(out, want) {
			t.Errorf("stdout lacks %q:\n%s", want, out)
		}
	}
	got, err := os.ReadFile(extremes)
	if err != nil || string(got) != "slug,id,class,name,oneway,width,basis,decision,note\ntest-city,w3,residential,C Street,,31.00,incidental,,\n" {
		t.Errorf("extremes = %q, %v", got, err)
	}
}

// Status fails when a width file and its row disagree.
func TestStatus_FailsOnAFileThatDiffersFromItsRow(t *testing.T) {
	fx := newFixture(t)
	fx.done(t, streetwidth.CityRow{Mode: streetwidth.ModeSample, Streets: 2, StreetsRead: 2, Incidental: 1}, sampleWidths)
	err := fx.run("status")
	if err == nil || !strings.Contains(err.Error(), "its file has 2 streets, 1 read and 1 incidental") {
		t.Errorf("err = %v, want the difference named", err)
	}
}

func TestStatus_NoRunYet(t *testing.T) {
	fx := newFixture(t)
	if err := fx.run("status"); err == nil || !strings.Contains(err.Error(), "no status table") {
		t.Errorf("err = %v, want it to say the run has no table", err)
	}
}

func TestMeasure_RefusesBadFlags(t *testing.T) {
	for _, args := range [][]string{{"--fetchers", "9"}, {"--stop-after", "0"}} {
		fx := newFixture(t)
		err := fx.run(append([]string{"measure"}, args...)...)
		_, ok := errors.AsType[*cmdutil.FlagError](err)
		if !ok {
			t.Errorf("measure %v: err = %v, want a flag error", args, err)
		}
	}
	fx := newFixture(t)
	fx.layout.Run = "../escape"
	err := fx.run("status")
	_, ok := errors.AsType[*cmdutil.FlagError](err)
	if !ok {
		t.Errorf("--run ../escape: err = %v, want a flag error", err)
	}
}

func TestFitAndPolygons_RefuseBadFlags(t *testing.T) {
	for _, args := range [][]string{
		{"fit"},
		{"fit", "--labels", "l.csv", "--out", "t", "--set", "nogrid"},
		{"fit", "--labels", "l.csv", "--out", "t", "--set", "a=g", "--cap", "a=0"},
		{"polygons", "--samples", "s.csv"},
		{"polygons", "--samples", "s.csv", "--layer", "http://x/query", "--out", "o.csv", "--cell", "0"},
		{"polygons", "--samples", "s.csv", "--layer", "http://x/query", "--out", "o.csv", "--cell", "+Inf"},
		{"polygons", "--samples", "s.csv", "--layer", "http://x/query", "--out", "o.csv", "--cell", "NaN"},
		{"polygons", "--samples", "s.csv", "--layer", "http://x/query", "--out", "o.csv", "--cell", "1e-7"},
		{"fit", "--labels", "l.csv", "--out", "t", "--set", "a=g", "--weight", "a=inf"},
		{"fit", "--labels", "l.csv", "--out", "t", "--set", "a=g", "--conf-floor", "NaN"},
		{"fit", "--labels", "l.csv", "--out", "t", "--set", "a=g", "--conf-floor", "+Inf"},
		{"review", "--streets", "s.csv"},
	} {
		ios, _, _, _ := iostreams.Test()
		cmd := NewCmdWidths(&cmdutil.Factory{IOStreams: ios})
		err := cmdtest.Run(cmd, args...)
		_, ok := errors.AsType[*cmdutil.FlagError](err)
		if !ok {
			t.Errorf("widths %v: err = %v, want a flag error", args, err)
		}
	}
}

// Fit refuses a set the
// labels do not have.
func TestFit_RefusesASetWithoutLabels(t *testing.T) {
	fx := newFixture(t)
	labels := filepath.Join(t.TempDir(), "labels.csv")
	if err := os.WriteFile(labels, []byte("run_id,crop,left_m,right_m\nother,c1,20,28\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := NewCmdWidths(fx.F)
	if err := cmdtest.RunContext(context.Background(), cmd, "fit", "--conf-floor", "3", "--labels", labels, "--out", t.TempDir(), "--set", "mine="+t.TempDir()); err == nil || !strings.Contains(err.Error(), `no marked curbs for run "mine"`) {
		t.Errorf("err = %v, want it to name the run without labels", err)
	}
}

// A width outside 3.5 to 25 m holds its city until someone has decided of
// it; a width decided against is left out of what is stored, and the width
// file stays as it was measured.
func TestImport_HoldsUnreviewedExtremesAndLeavesOutBlanks(t *testing.T) {
	fx := newFixture(t)
	fx.done(t, streetwidth.CityRow{Mode: streetwidth.ModeSample, Streets: 2, StreetsRead: 1, Incidental: 1}, sampleWidths)
	err := fx.run("import")
	if err == nil || !strings.Contains(err.Error(), "held: 1 of its widths are outside 3.5 to 25 m and not reviewed") {
		t.Fatalf("err = %v, want the city held for its unreviewed width", err)
	}
	if rows := fx.stored(t); len(rows) != 0 {
		t.Fatalf("a held city stored %d widths", len(rows))
	}
	if err := fx.run("review", "--blank", "test-city=w3"); err != nil {
		t.Fatal(err)
	}
	if err := fx.run("import"); err != nil {
		t.Fatal(err)
	}
	if rows := fx.stored(t); len(rows) != 1 || rows[0].FeatureID != "w1" {
		t.Errorf("stored %+v, want only w1: w3 was decided against", rows)
	}
	if !strings.Contains(fx.Stdout.String(), "leaving out 1 that review decided against") {
		t.Errorf("stdout = %q", fx.Stdout.String())
	}
	if got, _ := os.ReadFile(fx.layout.Widths("test-city")); string(got) != sampleWidths {
		t.Errorf("the width file was changed:\n%s", got)
	}
	// Status still finds the file sound, and the width reviewed.
	fx.Stdout.Reset()
	if err := fx.run("status"); err != nil || !strings.Contains(fx.Stdout.String(), "1 widths are outside 3.5 to 25 m, 0 of them not reviewed yet") {
		t.Errorf("status: %v\n%s", err, fx.Stdout.String())
	}
}

// The list status writes comes back with its decision column filled in.
func TestReview_RecordsTheDecisionsOfAList(t *testing.T) {
	fx := newFixture(t)
	fx.done(t, streetwidth.CityRow{Mode: streetwidth.ModeSample, Streets: 2, StreetsRead: 1, Incidental: 1}, sampleWidths)
	list := filepath.Join(t.TempDir(), "extremes.csv")
	if err := fx.run("status", "--extremes", list); err != nil {
		t.Fatal(err)
	}
	// Nothing decided yet: nothing to record.
	if err := fx.run("review", "--record", list); err == nil || !strings.Contains(err.Error(), "no decision to record") {
		t.Errorf("err = %v, want it to say the list holds no decision", err)
	}
	b, _ := os.ReadFile(list)
	if err := os.WriteFile(list, []byte(strings.Replace(string(b), "incidental,,", "incidental,keep,a boulevard", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := fx.run("review", "--record", list); err != nil {
		t.Fatal(err)
	}
	if err := fx.run("import"); err != nil {
		t.Fatal(err)
	}
	if rows := fx.stored(t); len(rows) != 2 {
		t.Errorf("stored %d widths, want both: the wide one was kept", len(rows))
	}
	// The next list carries the decision.
	if err := fx.run("status", "--extremes", list); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(list); !strings.Contains(string(b), "incidental,keep,a boulevard") {
		t.Errorf("the list lost the decision:\n%s", b)
	}
}

func TestReview_RefusesADecisionItCannotRecord(t *testing.T) {
	fx := newFixture(t)
	fx.done(t, streetwidth.CityRow{Mode: streetwidth.ModeSample, Streets: 2, StreetsRead: 1, Incidental: 1}, sampleWidths)
	if err := fx.run("review", "--keep", "test-city=nosuch"); err == nil || !strings.Contains(err.Error(), "not a street of test-city's width file") {
		t.Errorf("a street the run has no width of: err = %v", err)
	}
	if err := fx.run("review", "--keep", "other-city=w1"); err == nil || !strings.Contains(err.Error(), "other-city has no widths in run trial") {
		t.Errorf("a city the run has no widths of: err = %v", err)
	}
	var flagErr *cmdutil.FlagError
	for _, args := range [][]string{
		{"review", "--keep", "w1"},
		{"review", "--keep", "test-city=w1", "--streets", "s.csv", "--out", "o"},
		{"review"},
	} {
		if err := fx.run(args...); !errors.As(err, &flagErr) {
			t.Errorf("widths %v: err = %v, want a flag error", args, err)
		}
	}
}

// A file that is not the one its row describes is not stored.
func TestImport_HoldsAFileThatDiffersFromItsRow(t *testing.T) {
	fx := newFixture(t)
	fx.done(t, streetwidth.CityRow{Mode: streetwidth.ModeFull, Streets: 3, StreetsRead: 3}, fullWidths)
	if err := fx.run("import"); err == nil || !strings.Contains(err.Error(), "held: test-city: its file has 3 streets, 2 read") {
		t.Errorf("err = %v, want the city held", err)
	}
	if rows := fx.stored(t); len(rows) != 0 {
		t.Errorf("a held city stored %d widths", len(rows))
	}
}

func TestRevision(t *testing.T) {
	for _, c := range []struct {
		info build.Info
		want string
	}{
		{build.Info{Commit: "0123456789abcdef0123"}, "0123456789ab"},
		{build.Info{Commit: "0123456789abcdef0123", Modified: true}, "0123456789ab+dirty"},
		// go install of a release records no commit, and names its version.
		{build.Info{Commit: build.CommitNone, Version: "v1.4.0", Sum: "h1:abc"}, "v1.4.0"},
		{build.Info{Commit: build.CommitNone, Version: build.VersionDev}, ""},
		{build.Info{Version: "v1.4.0"}, ""},
	} {
		got, err := revision(c.info)
		if got != c.want || (err == nil) != (c.want != "") {
			t.Errorf("revision(%+v) = %q, %v; want %q", c.info, got, err, c.want)
		}
	}
}

func TestFailedCities(t *testing.T) {
	rows := []streetwidth.CityRow{{Slug: "a", Status: streetwidth.StatusDone}, {Slug: "b", Status: streetwidth.StatusFailedFetch},
		{Slug: "c", Status: streetwidth.StatusNoImagery}, {Slug: "d", Status: streetwidth.StatusFailedRead}}
	if got := failedCities(rows); !slices.Equal(got, []string{"b", "d"}) {
		t.Errorf("failed = %v, want b and d: no imagery is not a failure", got)
	}
	var many []streetwidth.CityRow
	for i := range 8 {
		many = append(many, streetwidth.CityRow{Slug: fmt.Sprint("c", i), Status: streetwidth.StatusFailedFetch})
	}
	if got := failedCities(many); len(got) != 6 || got[5] != "and 3 more" {
		t.Errorf("failed = %v, want five names and a count of the rest", got)
	}
}

// With --json each city's import is a row: what was stored and under what,
// and a city passed over says why.
func TestImport_JSON(t *testing.T) {
	fx := newFixture(t)
	fx.done(t, streetwidth.CityRow{Mode: streetwidth.ModeFull, Streets: 3, StreetsRead: 2}, fullWidths)
	if err := fx.run("import", "--json", "city,result,run_status,value_count,left_out_count,source,observed_date"); err != nil {
		t.Fatal(err)
	}
	var rows []map[string]any
	if err := json.Unmarshal(fx.Stdout.Bytes(), &rows); err != nil {
		t.Fatalf("stdout is no JSON: %v\n%s", err, fx.Stdout)
	}
	want := map[string]any{"city": "test-city", "result": "stored", "run_status": "done", "value_count": 2.0, "left_out_count": 0.0,
		"source": "pvmt abc reader def on every street", "observed_date": "2024-05-20"}
	if len(rows) != 1 || !reflect.DeepEqual(rows[0], want) {
		t.Errorf("rows = %v, want %v", rows, want)
	}

	if err := streetwidth.WriteTable(fx.layout.Table(), []streetwidth.CityRow{{Slug: "test-city", Name: "Test City", Status: streetwidth.StatusNoImagery}}); err != nil {
		t.Fatal(err)
	}
	fx.Stdout.Reset()
	if err := fx.run("import", "--json", "result,run_status,value_count,left_out_count,source,observed_date"); !errors.Is(err, cmdutil.ErrNoResults) {
		t.Fatalf("err = %v, want ErrNoResults", err)
	}
	// The test's command prints its usage after the rows, as a command
	// under the root does not.
	rows = nil
	want = map[string]any{"result": "passed_over", "run_status": "no_imagery"}
	if err := json.NewDecoder(fx.Stdout).Decode(&rows); err != nil || len(rows) != 1 || !reflect.DeepEqual(rows[0], want) {
		t.Errorf("rows = %v, %v; want %v: the city passed over for having no imagery, with nothing that does not apply", rows, err, want)
	}
}

// With --json a review's recording is one document of what it recorded.
func TestReview_RecordJSON(t *testing.T) {
	fx := newFixture(t)
	fx.done(t, streetwidth.CityRow{Mode: streetwidth.ModeSample, Streets: 2, StreetsRead: 1, Incidental: 1}, sampleWidths)
	if err := fx.run("review", "--keep", "test-city=w3", "--blank", "test-city=w1", "--json"); err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(fx.Stdout.Bytes(), &doc); err != nil {
		t.Fatalf("stdout is no JSON document: %v\n%s", err, fx.Stdout)
	}
	want := map[string]any{"run": "trial", "decisions_file": fx.layout.Decisions(), "keep_count": 1.0, "blank_count": 1.0}
	if !reflect.DeepEqual(doc, want) {
		t.Errorf("doc = %v, want %v: one kept and one blanked in run trial, and nothing of a page", doc, want)
	}
}

// A status row's JSON spells its enums in snake_case and leaves out what
// does not apply: a city with no imagery has no streets read, flights or
// reader, and one whose coverage the service did not answer has no share.
func TestStatusCityOf_JSON(t *testing.T) {
	asJSON := func(r streetwidth.CityRow) map[string]any {
		b, err := json.Marshal(statusCityOf(r))
		if err != nil {
			t.Fatal(err)
		}
		var m map[string]any
		if err := json.Unmarshal(b, &m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	done := asJSON(streetwidth.CityRow{Slug: "a", Name: "A", Status: streetwidth.StatusDone, Mode: streetwidth.ModeSample,
		CandidateWays: 900, Streets: 120, StreetsRead: 0, Points: 400, CoveredPct: 97, FlownFrom: "2022-06-01", FlownTo: "2022-06-03",
		ResolutionM: "0.30+0.60", Revision: "abc", ModelSHA: "def"})
	want := map[string]any{"slug": "a", "name": "A", "status": "done", "mode": "sampled", "candidate_way_count": 900.0,
		"covered_share": 0.97, "street_count": 120.0, "read_count": 0.0, "incidental_count": 0.0, "point_count": 400.0,
		"incidental_point_count": 0.0, "flown_from_date": "2022-06-01", "flown_to_date": "2022-06-03",
		"resolutions_m": []any{0.3, 0.6}, "revision": "abc", "model_sha": "def"}
	if !reflect.DeepEqual(done, want) {
		t.Errorf("done city = %v, want %v", done, want)
	}
	full := asJSON(streetwidth.CityRow{Slug: "f", Name: "F", Status: streetwidth.StatusDone, Mode: streetwidth.ModeFull,
		CandidateWays: 90, Streets: 90, StreetsRead: 80, Points: 900, CoveredPct: 100, FlownFrom: "2022-06-01", FlownTo: "2022-06-01",
		ResolutionM: "0.60", Revision: "abc", ModelSHA: "def"})
	if _, ok := full["incidental_count"]; ok {
		t.Errorf("a city read in full = %v, want no incidental counts: it reads no incidental streets", full)
	}
	none := asJSON(streetwidth.CityRow{Slug: "b", Name: "B", Status: streetwidth.StatusNoImagery, Mode: streetwidth.ModeSample,
		CandidateWays: 50, Points: 120, FlownFrom: "-", FlownTo: "-", ResolutionM: "-"})
	want = map[string]any{"slug": "b", "name": "B", "status": "no_imagery", "mode": "sampled", "candidate_way_count": 50.0,
		"point_count": 120.0, "covered_share": 0.0}
	if !reflect.DeepEqual(none, want) {
		t.Errorf("city with no imagery = %v, want %v", none, want)
	}
	// The service did not answer: how much it covers is not known.
	unknown := asJSON(streetwidth.CityRow{Slug: "c", Name: "C", Status: streetwidth.StatusFailedCoverage, Mode: streetwidth.ModeSample,
		CandidateWays: 50, Points: 120, Reason: "timeout"})
	want = map[string]any{"slug": "c", "name": "C", "status": "failed_coverage", "reason": "timeout", "mode": "sampled",
		"candidate_way_count": 50.0, "point_count": 120.0}
	if !reflect.DeepEqual(unknown, want) {
		t.Errorf("city whose coverage failed = %v, want %v", unknown, want)
	}
}

// The JSON names an outlying city by its slug; the text output says why.
func TestOutliers_SlugsAndLines(t *testing.T) {
	slugs, lines := outliers(map[string]float64{"a": 10, "b": 10.2, "c": 9.9, "d": 10.1, "e": 30})
	if !slices.Equal(slugs, []string{"e"}) || len(lines) != 1 || !strings.HasPrefix(lines[0], "e 30.00 m") {
		t.Errorf("outliers = %v, %v; want e alone, by slug and in a line", slugs, lines)
	}
	if slugs, _ := outliers(map[string]float64{"a": 10}); slugs == nil || len(slugs) != 0 {
		t.Errorf("outliers of one city = %#v, want an empty list, not null", slugs)
	}
}
