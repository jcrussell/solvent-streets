package list

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/jcrussell/solvent-streets/internal/db"
	"github.com/jcrussell/solvent-streets/internal/resource"
	"github.com/jcrussell/solvent-streets/internal/units"
	"github.com/jcrussell/solvent-streets/pkg/cmd/cmdtest"
	"github.com/jcrussell/solvent-streets/pkg/cmdutil"
)

// outside is a road wholly outside Test City's boundary.
const outside = `{"type":"LineString","coordinates":[[-122.40,37.87],[-122.39,37.87]]}`

// newShowCity is Test City with, beside its four roads, one road of each
// kind compute leaves out, an underground lot, and two lots compute cannot
// make a polygon of.
func newShowCity(t *testing.T, sys units.System) testCity {
	t.Helper()
	ctx := context.Background()
	c := newTestCity(t, sys)
	roads := slices.Concat(testRoads, []db.Feature{
		{ID: "platform", SourceAPI: resource.SourceOverpass, GeometryJSON: line("37.878"), Tags: map[string]string{"highway": "platform"}},
		{ID: "outside", SourceAPI: resource.SourceOverpass, GeometryJSON: outside, Tags: map[string]string{"highway": "residential"}},
		{ID: "agency", SourceAPI: resource.SourceArcGIS, GeometryJSON: line("37.880"), Tags: map[string]string{"highway": "residential"}},
	})
	if err := c.store.UpsertFeatures(ctx, resource.TypeRoads, roads, nil); err != nil {
		t.Fatal(err)
	}
	lot := `{"type":"Polygon","coordinates":[[[-122.28,37.87],[-122.279,37.87],[-122.279,37.871],[-122.28,37.871],[-122.28,37.87]]]}`
	if err := c.store.UpsertFeatures(ctx, resource.TypeParking, []db.Feature{
		{ID: "garage", SourceAPI: resource.SourceOverpass, GeometryJSON: lot, Tags: map[string]string{"amenity": "parking", "parking": "underground"}},
		{ID: "line-lot", SourceAPI: resource.SourceOverpass, GeometryJSON: line("37.870"), Tags: map[string]string{"amenity": "parking", "parking": "surface"}},
		{ID: "point-lot", SourceAPI: resource.SourceOverpass, GeometryJSON: `{"type":"Point","coordinates":[-122.28,37.87]}`,
			Tags: map[string]string{"amenity": "parking", "parking": "underground"}},
	}, nil); err != nil {
		t.Fatal(err)
	}
	return c
}

func (c testCity) show(t *testing.T, rt resource.Source, args ...string) []map[string]any {
	t.Helper()
	if err := cmdtest.Run(NewCmdShow(c.f, rt, nil), args...); err != nil {
		t.Fatalf("%v: %v (stderr %s)", args, err, c.stderr.String())
	}
	var rows []map[string]any
	if err := json.Unmarshal([]byte(c.stdout.String()), &rows); err != nil {
		t.Fatalf("%v: %v in %s", args, err, c.stdout.String())
	}
	return rows
}

func TestShow_Fates(t *testing.T) {
	c := newShowCity(t, units.Metric)
	rows := c.show(t, &resource.Pavement{}, "w1", "w3", "w4", "platform", "outside", "agency",
		"--json", "id,jurisdiction,rule,rule_reason,width_m,width_source,represented_length_m,status,reason")
	byID := map[string]map[string]any{}
	for _, r := range rows {
		byID[r["id"].(string)] = r
	}
	if len(byID) != 6 {
		t.Fatalf("rows %v, want one per id", rows)
	}
	// w1 has its own reading (newTestCity), so its width is read.
	if r := byID["w1"]; r["status"] != statusMeasured || r["reason"] != nil || r["width_source"] != "read" || r["width_m"] != 10.0 {
		t.Errorf("w1: %v, want measured at its read 10 m", r)
	}
	if r := byID["w3"]; r["rule"] == "default" || r["rule_reason"] == "" || r["jurisdiction"] == "city" {
		t.Errorf("w3: %v, want a ref rule and its description", r)
	}
	// w4 is a private service road: the rule says why.
	if r := byID["w4"]; r["rule"] != "private" || !strings.Contains(r["rule_reason"].(string), "service road") {
		t.Errorf("w4: %v, want the private rule, described as a service road", r)
	}
	for id, want := range map[string]string{
		"platform": "highway=platform is not a carriageway",
		"outside":  "no part of it is inside the city boundary",
		"agency":   "the city's roads are measured from overpass; its arcgis roads are left out",
	} {
		if r := byID[id]; r["status"] != statusLeftOut || r["reason"] != want {
			t.Errorf("%s: %v, want left out: %q", id, r, want)
		}
	}
}

func TestShow_UndergroundLot(t *testing.T) {
	c := newShowCity(t, units.Metric)
	rows := c.show(t, &resource.Parking{}, "garage", "--json", "id,kind,area,status,reason,width_m")
	r := rows[0]
	if r["status"] != statusMeasured || r["area"] != 0.0 || r["kind"] != "underground" ||
		!strings.Contains(r["reason"].(string), "not pavement at ground level") {
		t.Errorf("garage: %v, want measured, area 0, and why", r)
	}
	if _, ok := r["width_m"]; ok {
		t.Errorf("garage: %v, want no width for a lot", r)
	}
}

// compute keeps only a lot that is a polygon (cleanPolygonsPaired): a lot
// mapped as a line or a point is left out, whatever else it is.
func TestShow_LotThatIsNotAPolygon(t *testing.T) {
	c := newShowCity(t, units.Metric)
	for _, r := range c.show(t, &resource.Parking{}, "line-lot", "point-lot", "--json", "id,status,reason") {
		if r["status"] != statusLeftOut || !strings.Contains(r["reason"].(string), "not a polygon") {
			t.Errorf("%s: %v, want left out as not a polygon", r["id"], r)
		}
	}
}

func TestShow_UnknownID(t *testing.T) {
	c := newShowCity(t, units.Metric)
	err := cmdtest.Run(NewCmdShow(c.f, &resource.Pavement{}, nil), "nope")
	if !errors.Is(err, cmdutil.ErrNoResults) || !strings.Contains(c.stderr.String(), "No roads stored with id nope.") {
		t.Errorf("err %v, stderr %q; want no results naming the id", err, c.stderr.String())
	}
	// A found id still shows; the missing one is named.
	c = newShowCity(t, units.Metric)
	if rows := c.show(t, &resource.Pavement{}, "w2", "nope", "--json", "id"); len(rows) != 1 || rows[0]["id"] != "w2" {
		t.Errorf("rows %v, want w2 alone", rows)
	}
	if !strings.Contains(c.stderr.String(), "nope") {
		t.Errorf("stderr %q, want the missing id named", c.stderr.String())
	}
}

func TestShow_Block(t *testing.T) {
	c := newShowCity(t, units.Imperial)
	if err := cmdtest.Run(NewCmdShow(c.f, &resource.Pavement{}, nil), "w2"); err != nil {
		t.Fatal(err)
	}
	out := c.stdout.String()
	for _, want := range []string{"id\tw2\n", "oneway\tyes\n", "width (ft)\t", "area (sq ft)\t", "status\tmeasured\n", "tag\thighway=residential\n", "tag\tname=B St\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("block lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "tags\t") {
		t.Errorf("block prints the tags map whole:\n%s", out)
	}
}
