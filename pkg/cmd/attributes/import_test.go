package attributes

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jcrussell/solvent-streets/internal/config"
	"github.com/jcrussell/solvent-streets/internal/db"
	"github.com/jcrussell/solvent-streets/internal/featattr"
	"github.com/jcrussell/solvent-streets/internal/featattr/attrimport"
	"github.com/jcrussell/solvent-streets/internal/hint"
	"github.com/jcrussell/solvent-streets/internal/resource"
	"github.com/jcrussell/solvent-streets/pkg/cmd/prompt"
	"github.com/jcrussell/solvent-streets/pkg/cmdutil"
	"github.com/jcrussell/solvent-streets/pkg/iostreams"
)

const roadLine = `{"type":"LineString","coordinates":[[-121.77,37.68],[-121.76,37.68]]}`

// fixture is a database holding the city Test City with roads w1..w3, and a
// Factory over it for a config of that one city.
type fixture struct {
	f              *cmdutil.Factory
	store          db.Store
	stdout, stderr *bytes.Buffer
	city           *config.CityConfig
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	ctx := context.Background()
	root, err := db.Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	cfg := &config.Config{Cities: []config.CityConfig{{Name: "Test City"}}}
	city := &cfg.Cities[0]
	_, store, err := db.CityStore(ctx, root, city.Slug(), city.Name, "test")
	if err != nil {
		t.Fatal(err)
	}
	var roads []db.Feature
	for _, id := range []string{"w1", "w2", "w3"} {
		roads = append(roads, db.Feature{ID: id, Tags: map[string]string{"highway": "residential"}, GeometryJSON: roadLine, SourceAPI: "overpass"})
	}
	if err := store.UpsertFeatures(ctx, resource.TypeRoads, roads, nil); err != nil {
		t.Fatal(err)
	}
	ios, _, stdout, stderr := iostreams.Test()
	return &fixture{store: store, stdout: stdout, stderr: stderr, city: city, f: &cmdutil.Factory{
		IOStreams:   ios,
		Prompter:    &prompt.Stub{},
		Config:      func() (*config.Config, error) { return cfg, nil },
		CurrentCity: func() (*config.CityConfig, error) { return city, nil },
		CityDB:      func() (db.Store, error) { return store, nil },
	}}
}

func (fx *fixture) widths(t *testing.T) map[string]float64 {
	t.Helper()
	rows, err := fx.store.ListFeatureAttributes(context.Background(), resource.TypeRoads, featattr.Width)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]float64{}
	for _, r := range rows {
		out[r.FeatureID] = r.Value
	}
	return out
}

func writeCSV(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "values.csv")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// run executes `attributes <args>` over the fixture.
func (fx *fixture) run(args ...string) error {
	cmd := NewCmdAttributes(fx.f)
	cmd.SilenceErrors, cmd.SilenceUsage = true, true
	cmd.SetArgs(args)
	fx.stdout.Reset()
	fx.stderr.Reset()
	return cmd.Execute()
}

func TestNewCmdImport_RunFInjection(t *testing.T) {
	fx := newFixture(t)
	var got *ImportOptions
	cmd := NewCmdImport(fx.f, func(_ context.Context, o *ImportOptions) error { got = o; return nil })
	cmd.SetArgs([]string{"width", "w.csv", "--source", "reader", "--observed", "2024-05-15", "--dry-run"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if got == nil || got.Attribute != "width" || got.Path != "w.csv" || got.Source != "reader" ||
		got.Observed != "2024-05-15" || !got.DryRun || got.Resource != "roads" {
		t.Errorf("options = %+v", got)
	}
}

// TestImport_StoresMeasurements: the calibration tool's per-way file loads
// as it is. Columns are found by name; a row with no value and a row that is
// someone's fill are skipped and counted; an id with no stored feature is
// stored and warned about; and the stored rows carry the provenance given.
func TestImport_StoresMeasurements(t *testing.T) {
	fx := newFixture(t)
	path := writeCSV(t, `id,class,name,length_m,width,source,confidence,extra
w1,residential,Elm,100,9.25,read,0.8,x
w2,residential,Elm,100,,,,
w3,residential,Oak,100,11,name,,
gone,residential,Ash,100,7.5,read,,
`)
	if err := fx.run("import", "width", path, "--source", "reader v3; NAIP", "--observed", "2024-05-15"); err != nil {
		t.Fatalf("import: %v\n%s", err, fx.stderr)
	}
	if got := fx.widths(t); len(got) != 2 || got["w1"] != 9.25 || got["gone"] != 7.5 {
		t.Errorf("stored %v, want w1 9.25 and gone 7.5", got)
	}
	rows, _ := fx.store.ListFeatureAttributes(context.Background(), resource.TypeRoads, featattr.Width)
	for _, r := range rows {
		if r.Method != featattr.MethodRead || r.Source != "reader v3; NAIP" || !r.ObservedAt.Equal(time.Date(2024, 5, 15, 0, 0, 0, 0, time.UTC)) {
			t.Errorf("row %+v lacks its provenance", r)
		}
		if r.FeatureID == "w1" && (r.Confidence == nil || *r.Confidence != 0.8) {
			t.Errorf("w1 confidence = %v, want 0.8", r.Confidence)
		}
	}
	out := fx.stdout.String()
	for _, want := range []string{"Stored 2 roads width values for Test City (1 match a stored feature)", "Skipped 1 rows with no value and 1 that are not measurements"} {
		if !strings.Contains(out, want) {
			t.Errorf("stdout lacks %q:\n%s", want, out)
		}
	}
	errOut := fx.stderr.String()
	if !strings.Contains(errOut, "warning: 1 of the 2 ids match no roads feature") || !strings.Contains(errOut, "'pvmt --city test-city all compute'") {
		t.Errorf("stderr lacks the unmatched warning or the compute hint:\n%s", errOut)
	}

	// The same file again changes nothing, and says so.
	before, _ := fx.store.InputStates(context.Background())
	if err := fx.run("import", "width", path, "--source", "reader v3; NAIP", "--observed", "2024-05-15"); err != nil {
		t.Fatal(err)
	}
	after, _ := fx.store.InputStates(context.Background())
	if len(before) != len(after) {
		t.Fatalf("inputs changed: %v -> %v", before, after)
	}
	for i := range before {
		if before[i] != after[i] {
			t.Errorf("input %s moved on an identical import: %+v -> %+v", before[i].Input, before[i], after[i])
		}
	}
	if !strings.Contains(fx.stdout.String(), "Already stored 2") || strings.Contains(fx.stderr.String(), "all compute") {
		t.Errorf("an identical import reads as a change:\n%s\n%s", fx.stdout, fx.stderr)
	}
}

// TestImport_ObservedColumn: a row's own date wins over --observed, and a
// file with the column needs no flag.
func TestImport_ObservedColumn(t *testing.T) {
	fx := newFixture(t)
	path := writeCSV(t, "width,observed,id\n9,2022-06-01,w1\n10,2023-07-02,w2\n")
	if err := fx.run("import", "width", path, "--source", "s"); err != nil {
		t.Fatalf("import: %v", err)
	}
	rows, _ := fx.store.ListFeatureAttributes(context.Background(), resource.TypeRoads, featattr.Width)
	if len(rows) != 2 || rows[0].ObservedAt.Format(attrimport.DateLayout) != "2022-06-01" || rows[1].ObservedAt.Format(attrimport.DateLayout) != "2023-07-02" {
		t.Errorf("rows = %+v", rows)
	}
}

func TestImport_DryRunAndJSON(t *testing.T) {
	fx := newFixture(t)
	path := writeCSV(t, "id,width\nw1,9\nw2,\nnope,8\n")
	if err := fx.run("import", "width", path, "--source", "s", "--observed", "2024-05-15", "--dry-run", "--json"); err != nil {
		t.Fatalf("dry run: %v", err)
	}
	if got := fx.widths(t); len(got) != 0 {
		t.Errorf("a dry run stored %v", got)
	}
	var doc map[string]any
	if err := json.Unmarshal(fx.stdout.Bytes(), &doc); err != nil {
		t.Fatalf("stdout is not one JSON document: %v\n%s", err, fx.stdout)
	}
	want := map[string]any{"city": "test-city", "resource_type": "roads", "attribute": "width", "value_count": 2.0,
		"matched_count": 1.0, "unmatched_count": 1.0, "represents_count": 0.0, "empty_count": 1.0, "filled_count": 0.0, "imported": false}
	for k, v := range want {
		if doc[k] != v {
			t.Errorf("%s = %v, want %v", k, doc[k], v)
		}
	}
	if _, ok := doc["changed"]; ok {
		t.Error("a dry run reports changed")
	}

	if err := fx.run("import", "width", path, "--source", "s", "--observed", "2024-05-15", "--json"); err != nil {
		t.Fatal(err)
	}
	doc = nil
	if err := json.Unmarshal(fx.stdout.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	if doc["imported"] != true || doc["changed"] != true {
		t.Errorf("import document = %v, want imported and changed", doc)
	}
}

// TestImport_Refusals: every bad file, flag or argument fails before anything
// is stored, with the exit class its kind has.
func TestImport_Refusals(t *testing.T) {
	good := "id,width\nw1,9\n"
	base := []string{"--source", "s", "--observed", "2024-05-15"}
	cases := map[string]struct {
		csv  string
		args []string // replaces base when set
		attr string
		want string
		flag bool // a usage error (exit 2)
	}{
		"unknown attribute":   {csv: good, attr: "pci", want: `unknown roads attribute "pci" (valid: width)`, flag: true},
		"unknown resource":    {csv: good, args: append([]string{"--resource", "parking"}, base...), want: `unknown resource "parking" (valid: roads)`, flag: true},
		"no source":           {csv: good, args: []string{"--observed", "2024-05-15"}, want: "--source is required", flag: true},
		"bad observed":        {csv: good, args: []string{"--source", "s", "--observed", "May 2024"}, want: "is not a date", flag: true},
		"no observed":         {csv: good, args: []string{"--source", "s"}, want: "--observed is required", flag: true},
		"no value column":     {csv: "id,width_m\nw1,9\n", want: "needs the columns id and width"},
		"no id column":        {csv: "way,width\nw1,9\n", want: "needs the columns id and width"},
		"empty file":          {csv: "", want: "header row"},
		"missing id":          {csv: "id,width\n,9\n", want: "line 2: no id"},
		"not a number":        {csv: "id,width\nw1,9\nw2,wide\n", want: `line 3: width "wide" is not a number`},
		"out of range":        {csv: "id,width\nw1,900\n", want: "line 2: width 900 is outside"},
		"not finite":          {csv: "id,width\nw1,NaN\n", want: "line 2: width NaN is outside"},
		"duplicate id":        {csv: "id,width\nw1,9\nw2,8\nw1,9\n", want: "line 4: id w1 is already on line 2"},
		"bad confidence":      {csv: "id,width,confidence\nw1,9,1.5\n", want: `line 2: confidence "1.5"`},
		"represents zero":     {csv: "id,width,represents\nw1,9,0\n", want: `line 2: represents "0" is not a number above 0`},
		"represents negative": {csv: "id,width,represents\nw1,9,-3\n", want: `line 2: represents "-3"`},
		"represents a word":   {csv: "id,width,represents\nw1,9,abc\n", want: `line 2: represents "abc"`},
		"represents NaN":      {csv: "id,width,represents\nw1,9,NaN\n", want: `line 2: represents "NaN"`},
		"represents infinite": {csv: "id,width,represents\nw1,9,Inf\n", want: `line 2: represents "Inf"`},
		"bad row date":        {csv: "id,width,observed\nw1,9,yesterday\n", want: `line 2: observed "yesterday"`},
		"nothing measured":    {csv: "id,width,method\nw1,9,name\nw2,,\n", want: "no row holds a measurement"},
		"another city's file": {csv: "id,width\nx1,9\nx2,8\n", want: "none of the 2 ids"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			fx := newFixture(t)
			attr := tc.attr
			if attr == "" {
				attr = "width"
			}
			args := tc.args
			if args == nil {
				args = base
			}
			err := fx.run(append([]string{"import", attr, writeCSV(t, tc.csv)}, args...)...)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %v, want one containing %q", err, tc.want)
			}
			if _, got := errors.AsType[*cmdutil.FlagError](err); got != tc.flag {
				t.Errorf("usage error = %v, want %v (%v)", got, tc.flag, err)
			}
			if got := fx.widths(t); len(got) != 0 {
				t.Errorf("a refused import stored %v", got)
			}
		})
	}
}

// TestImport_WrongCityNeedsAnIngest: a file none of whose ids is stored is a
// missing prerequisite (exit 3) naming the ingest.
func TestImport_WrongCityNeedsAnIngest(t *testing.T) {
	fx := newFixture(t)
	err := fx.run("import", "width", writeCSV(t, "id,width\nx1,9\n"), "--source", "s", "--observed", "2024-05-15")
	if _, ok := errors.AsType[*hint.PrereqError](err); !ok {
		t.Fatalf("error %v is not a missing prerequisite", err)
	}
	if h, ok := errors.AsType[*hint.ErrHint](err); !ok || !strings.Contains(h.Hint, "pvmt --city test-city roads ingest") {
		t.Errorf("hint = %v, want the roads ingest", h)
	}
}

// TestImport_SeveralCitiesNeedCity: with several cities configured and no
// --city, the import is a usage error, not a write to the first city.
func TestImport_SeveralCitiesNeedCity(t *testing.T) {
	fx := newFixture(t)
	cfg := &config.Config{Cities: []config.CityConfig{{Name: "Test City"}, {Name: "Other City"}}}
	fx.f.Config = func() (*config.Config, error) { return cfg, nil }
	err := fx.run("import", "width", writeCSV(t, "id,width\nw1,9\n"), "--source", "s", "--observed", "2024-05-15")
	if _, ok := errors.AsType[*cmdutil.FlagError](err); !ok || !strings.Contains(err.Error(), "--city") {
		t.Fatalf("error %v, want a usage error naming --city", err)
	}
	if got := fx.widths(t); len(got) != 0 {
		t.Errorf("stored %v without a city", got)
	}
	fx.f.CityFlagSet = func() bool { return true }
	if err := fx.run("import", "width", writeCSV(t, "id,width\nw1,9\n"), "--source", "s", "--observed", "2024-05-15"); err != nil {
		t.Errorf("with --city: %v", err)
	}
}

// TestImport_Represents: a represents column is stored with the value, a
// blank cell as none, the report counts the values that carry it, and a file
// that differs only in it is a change.
func TestImport_Represents(t *testing.T) {
	fx := newFixture(t)
	args := []string{"--source", "s", "--observed", "2024-05-15"}
	run := func(csv string, extra ...string) {
		t.Helper()
		fx.stdout.Reset()
		if err := fx.run(append(append([]string{"import", "width", writeCSV(t, csv)}, args...), extra...)...); err != nil {
			t.Fatalf("import: %v\n%s", err, fx.stderr)
		}
	}
	run("id,width,represents\nw1,9,412.5\nw2,10,\n")
	if out := fx.stdout.String(); !strings.Contains(out, "Stored 2 roads width values for Test City (2 match a stored feature; 1 carry represents)") {
		t.Errorf("report: %q", out)
	}
	rows, err := fx.store.ListFeatureAttributes(context.Background(), resource.TypeRoads, featattr.Width)
	if err != nil || len(rows) != 2 {
		t.Fatalf("stored %+v, %v", rows, err)
	}
	for _, r := range rows {
		switch {
		case r.FeatureID == "w1" && (r.Represents == nil || *r.Represents != 412.5):
			t.Errorf("w1 represents %v, want 412.5", r.Represents)
		case r.FeatureID == "w2" && r.Represents != nil:
			t.Errorf("w2 represents %v, want none", *r.Represents)
		}
	}

	run("id,width,represents\nw1,9,412.5\nw2,10,\n")
	if out := fx.stdout.String(); !strings.Contains(out, "Already stored") {
		t.Errorf("the same file again: %q", out)
	}
	run("id,width,represents\nw1,9,300\nw2,10,\n", "--json")
	var doc map[string]any
	if err := json.Unmarshal(fx.stdout.Bytes(), &doc); err != nil {
		t.Fatalf("--json: %v\n%s", err, fx.stdout)
	}
	if doc["changed"] != true || doc["represents_count"] != 1.0 {
		t.Errorf("a different represents: %v, want changed with represents_count 1", doc)
	}
}

// TestImport_SaysWhatItReplaces: an import that changes a city's stored
// values says how many it took the place of, and a first or an identical
// import does not.
func TestImport_SaysWhatItReplaces(t *testing.T) {
	fx := newFixture(t)
	run := func(csv string, extra ...string) string {
		t.Helper()
		fx.stdout.Reset()
		args := append([]string{"import", "width", writeCSV(t, csv), "--source", "s", "--observed", "2024-05-15"}, extra...)
		if err := fx.run(args...); err != nil {
			t.Fatalf("import: %v\n%s", err, fx.stderr)
		}
		return fx.stdout.String()
	}
	if out := run("id,width\nw1,9\nw2,10\n"); strings.Contains(out, "eplace") {
		t.Errorf("a first import: %q", out)
	}
	if out := run("id,width\nw1,9\nw2,10\n"); strings.Contains(out, "eplace") {
		t.Errorf("the same file again: %q", out)
	}
	if out := run("id,width\nw1,11\n", "--dry-run"); !strings.Contains(out, "Would replace the 2 values stored before.") {
		t.Errorf("a dry run over stored values: %q", out)
	}
	if out := run("id,width\nw1,11\n"); !strings.Contains(out, "Replaced the 2 values stored before.") {
		t.Errorf("an import over stored values: %q", out)
	}
}
