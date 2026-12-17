package list

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jcrussell/solvent-streets/internal/db"
	"github.com/jcrussell/solvent-streets/internal/db/dbtest"
	"github.com/jcrussell/solvent-streets/internal/featattr"
	"github.com/jcrussell/solvent-streets/internal/resource"
	"github.com/jcrussell/solvent-streets/internal/units"
	"github.com/jcrussell/solvent-streets/pkg/cmd/cmdtest"
	"github.com/jcrussell/solvent-streets/pkg/cmdutil"
	"github.com/jcrussell/solvent-streets/pkg/iostreams"
)

const boundary = `{"type":"Polygon","coordinates":[[[-122.30,37.86],[-122.25,37.86],[-122.25,37.89],[-122.30,37.89],[-122.30,37.86]]]}`

// line is a road about 100 m long across the boundary at lat.
func line(lat string) string {
	return `{"type":"LineString","coordinates":[[-122.280,` + lat + `],[-122.27886,` + lat + `]]}`
}

// testRoads are Test City's four roads.
var testRoads = []db.Feature{
	{ID: "w1", SourceAPI: resource.SourceOverpass, GeometryJSON: line("37.870"), Tags: map[string]string{"highway": "residential", "name": "A St"}},
	{ID: "w2", SourceAPI: resource.SourceOverpass, GeometryJSON: line("37.872"), Tags: map[string]string{"highway": "residential", "name": "B St", "oneway": "yes"}},
	{ID: "w3", SourceAPI: resource.SourceOverpass, GeometryJSON: line("37.874"), Tags: map[string]string{"highway": "motorway", "ref": "I 80"}},
	{ID: "w4", SourceAPI: resource.SourceOverpass, GeometryJSON: line("37.876"), Tags: map[string]string{"highway": "service", "access": "private"}},
}

// testCity is a database holding Test City's boundary, four roads and a
// width reading of one, and a Factory over it.
type testCity struct {
	f              *cmdutil.Factory
	store          db.Store
	stdout, stderr interface{ String() string }
}

func newTestCity(t *testing.T, sys units.System) testCity {
	t.Helper()
	ctx := context.Background()
	city := cmdtest.NewTestCity()
	_, _, store := dbtest.OpenCity(t, city.Slug(), city.Name, "test")
	if err := store.SaveBoundary(ctx, boundary, "test"); err != nil {
		t.Fatal(err)
	}
	if err := store.UpsertFeatures(ctx, resource.TypeRoads, testRoads, nil); err != nil {
		t.Fatal(err)
	}
	if err := store.ReplaceFeatureAttributes(ctx, resource.TypeRoads, featattr.Width, []db.FeatureAttribute{
		{FeatureID: "w1", Value: 10, Method: featattr.MethodRead, Source: "test", ObservedAt: time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)},
	}); err != nil {
		t.Fatal(err)
	}
	ios, _, stdout, stderr := iostreams.Test()
	f := cmdtest.Factory(ios, store, city, cmdtest.NewTestConfig(city))
	f.UnitSystem = cmdtest.Units(sys)
	// list only reads, through the store that writes nothing.
	f.CityDB = func() (db.Store, error) { return nil, errors.New("list opened the writing store") }
	return testCity{f: f, store: store, stdout: stdout, stderr: stderr}
}

func (c testCity) run(t *testing.T, rt resource.Source, args ...string) error {
	t.Helper()
	return cmdtest.Run(NewCmdList(c.f, rt, nil), args...)
}

func (c testCity) json(t *testing.T, args ...string) []map[string]any {
	t.Helper()
	if err := c.run(t, &resource.Pavement{}, args...); err != nil {
		t.Fatalf("%v: %v (stderr %s)", args, err, c.stderr.String())
	}
	var rows []map[string]any
	if err := json.Unmarshal([]byte(c.stdout.String()), &rows); err != nil {
		t.Fatalf("%v: %v in %s", args, err, c.stdout.String())
	}
	return rows
}

func TestList_Rows(t *testing.T) {
	rows := newTestCity(t, units.Metric).json(t, "--json", "city,id,jurisdiction,rule,ref,oneway,width_m,width_source,length_m,area,tags")
	if len(rows) != 4 {
		t.Fatalf("%d rows, want 4: %v", len(rows), rows)
	}
	byID := map[string]map[string]any{}
	for i, r := range rows {
		byID[r["id"].(string)] = r
		if want := []string{"w1", "w2", "w3", "w4"}[i]; r["id"] != want {
			t.Errorf("row %d is %v, want %s: rows are sorted by city, then id", i, r["id"], want)
		}
	}
	w1 := byID["w1"]
	if w1["city"] != "test-city" || w1["jurisdiction"] != "city" || w1["rule"] != "default" || w1["width_source"] != "read" || w1["width_m"] != 10.0 {
		t.Errorf("w1: %v, want a city road read at 10 m", w1)
	}
	if l, a := w1["length_m"].(float64), w1["area"].(float64); l < 95 || l > 105 || a != l*10 {
		t.Errorf("w1: length %v, area %v; want about 100 m and length x width", l, a)
	}
	if _, ok := w1["ref"]; ok {
		t.Errorf("w1: ref %v, want none for a road without one", w1["ref"])
	}
	if w2 := byID["w2"]; w2["oneway"] != true || w2["width_source"] == "read" || strings.HasPrefix(w2["width_source"].(string), "tags") {
		t.Errorf("w2: %v, want a oneway road filled from w1's reading, not its tags", w2)
	}
	if w3 := byID["w3"]; w3["jurisdiction"] == "city" || w3["ref"] != "I 80" || w3["width_source"] != "tags:highway" {
		t.Errorf("w3: %v, want a non-city interstate at its class width", w3)
	}
	if tags := byID["w4"]["tags"].(map[string]any); tags["access"] != "private" {
		t.Errorf("w4 tags: %v", tags)
	}
}

func TestList_Filter(t *testing.T) {
	rows := newTestCity(t, units.Metric).json(t, "--ref", "I 80", "--json", "id")
	if len(rows) != 1 || rows[0]["id"] != "w3" {
		t.Errorf("--ref 'I 80': %v, want w3 alone", rows)
	}
	rows = newTestCity(t, units.Metric).json(t, "--jurisdiction", "city", "--rule", "default", "--json", "id")
	if len(rows) != 2 {
		t.Errorf("--jurisdiction city --rule default: %v, want w1 and w2", rows)
	}
}

func TestList_GroupBy(t *testing.T) {
	rows := newTestCity(t, units.Metric).json(t, "--group-by", "jurisdiction,oneway", "--json", "jurisdiction,oneway,class,feature_count,length_m,area,mean_width_m")
	if len(rows) != 4 {
		t.Fatalf("%d groups, want 4: %v", len(rows), rows)
	}
	city := rows[0]
	if city["jurisdiction"] != "city" || city["oneway"] != false || city["feature_count"] != 1.0 || city["mean_width_m"] != 10.0 {
		t.Errorf("first group %v, want the twoway city road w1 at 10 m", city)
	}
	if _, ok := city["class"]; ok {
		t.Errorf("first group has class %v; it is not grouped on it", city["class"])
	}

	rows = newTestCity(t, units.Metric).json(t, "--group-by", "rule-tags", "--json", "rule_tags,feature_count")
	if len(rows) != 4 {
		t.Fatalf("%d tag groups, want 4", len(rows))
	}
	for _, r := range rows {
		if _, ok := r["tags"]; ok {
			t.Errorf("group %v has tags, the feature field", r)
		}
		tags, ok := r["rule_tags"].(map[string]any)
		if !ok {
			t.Fatalf("rule_tags %v is not an object", r["rule_tags"])
		}
		if _, named := tags["name"]; named {
			t.Errorf("tags %v keeps name, which no rule reads", tags)
		}
	}
}

func TestList_Table(t *testing.T) {
	c := newTestCity(t, units.Imperial)
	c.f.IOStreams.SetTTY(true)
	if err := c.run(t, &resource.Pavement{}, "--group-by", "class"); err != nil {
		t.Fatal(err)
	}
	out := c.stdout.String()
	for _, want := range []string{"Class", "Features", "Length (ft)", "Mean width (ft)", "Area (sq ft)", "residential", "motorway"} {
		if !strings.Contains(out, want) {
			t.Errorf("table lacks %q:\n%s", want, out)
		}
	}
}

func TestList_Errors(t *testing.T) {
	for _, args := range [][]string{
		{"--group-by", "class,bucket"},
		{"--jurisdiction", "town"},
		{"--rule", "ownerless"},
	} {
		err := newTestCity(t, units.Metric).run(t, &resource.Pavement{}, args...)
		var flagErr *cmdutil.FlagError
		if !errors.As(err, &flagErr) || !strings.Contains(err.Error(), "valid:") {
			t.Errorf("%v: error %v, want a flag error listing the valid values", args, err)
		}
	}
}

func TestList_NothingStored(t *testing.T) {
	c := newTestCity(t, units.Metric)
	err := c.run(t, &resource.Parking{})
	if !errors.Is(err, cmdutil.ErrNoResults) {
		t.Errorf("error %v, want ErrNoResults", err)
	}
	if !strings.Contains(c.stderr.String(), "pvmt --city test-city parking ingest") {
		t.Errorf("stderr %q, want the ingest hint", c.stderr.String())
	}
}

func TestList_Parking(t *testing.T) {
	c := newTestCity(t, units.Metric)
	store, err := c.f.ReadCityDB()
	if err != nil {
		t.Fatal(err)
	}
	lot := db.Feature{ID: "lot", SourceAPI: resource.SourceOverpass, Tags: map[string]string{"amenity": "parking", "parking": "surface"},
		GeometryJSON: `{"type":"Polygon","coordinates":[[[-122.28,37.87],[-122.279,37.87],[-122.279,37.871],[-122.28,37.871],[-122.28,37.87]]]}`}
	if err := store.UpsertFeatures(context.Background(), resource.TypeParking, []db.Feature{lot}, nil); err != nil {
		t.Fatal(err)
	}
	if err := c.run(t, &resource.Parking{}, "--json", "id,class,area,width_m,oneway,length_m"); err != nil {
		t.Fatal(err)
	}
	var rows []map[string]any
	if err := json.Unmarshal([]byte(c.stdout.String()), &rows); err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0]["class"] != "surface" || rows[0]["area"].(float64) < 8000 {
		t.Errorf("rows %v, want the lot with its polygon area", rows)
	}
	for _, k := range []string{"width_m", "oneway", "length_m"} {
		if _, ok := rows[0][k]; ok {
			t.Errorf("a lot has %s %v; it does not apply", k, rows[0][k])
		}
	}

	for _, key := range []string{"oneway", "width-source"} {
		err := c.run(t, &resource.Parking{}, "--group-by", "city,"+key)
		if _, ok := errors.AsType[*cmdutil.FlagError](err); !ok || !strings.Contains(err.Error(), "parking") {
			t.Errorf("parking --group-by %s: error %v, want a flag error", key, err)
		}
	}
}

func TestList_TwoRoadNetworksWarns(t *testing.T) {
	c := newTestCity(t, units.Metric)
	store, err := c.f.ReadCityDB()
	if err != nil {
		t.Fatal(err)
	}
	agency := db.Feature{ID: "a1", SourceAPI: resource.SourceArcGIS, GeometryJSON: line("37.878"), Tags: map[string]string{"highway": "residential"}}
	if err := store.UpsertFeatures(context.Background(), resource.TypeRoads, []db.Feature{agency}, []string{resource.SourceArcGIS}); err != nil {
		t.Fatal(err)
	}
	if err := c.run(t, &resource.Pavement{}, "--group-by", "source"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(c.stderr.String(), "two sources") {
		t.Errorf("stderr %q, want a warning that one network is left out", c.stderr.String())
	}
}
