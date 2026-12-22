package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/jcrussell/solvent-streets/internal/config"
	"github.com/jcrussell/solvent-streets/internal/db"
	"github.com/jcrussell/solvent-streets/internal/db/dbtest"
	"github.com/jcrussell/solvent-streets/pkg/cmd/cmdtest"
	"github.com/jcrussell/solvent-streets/pkg/cmdutil"
	"github.com/jcrussell/solvent-streets/pkg/iostreams"
)

// runServicesList runs `pvmt services <args>` over the fixture store, for a
// city with one ingested station and one hand-placed one, and returns
// stdout.
func runServicesList(t *testing.T, args ...string) (string, error) {
	t.Helper()
	city := *testCity
	city.Facilities = []config.FacilityConfig{{Service: "fire", Name: "Station 2", Lon: -121.76, Lat: 37.68}}
	cfg := testCfg()
	cfg.Cities = []config.CityConfig{city}
	ios, _, stdout, _ := iostreams.Test()
	f := cmdtest.Factory(ios, fixtureStore(nil), &city, cfg)
	f.CityDB = func(context.Context) (db.Store, error) {
		return nil, errors.New("services list opened the writing store")
	}
	err := cmdtest.Run(NewCmdServices(f), args...)
	return stdout.String(), err
}

func TestServicesList(t *testing.T) {
	out, err := runServicesList(t, "list", "--json", "city,service,id,name,source,position,facility_count")
	if err != nil {
		t.Fatal(err)
	}
	var rows []map[string]any
	if err := json.Unmarshal([]byte(out), &rows); err != nil {
		t.Fatalf("%v in %s", err, out)
	}
	if len(rows) != 2 {
		t.Fatalf("%d rows, want the OSM station and the configured one: %v", len(rows), rows)
	}
	sources := map[string]map[string]any{}
	for _, r := range rows {
		sources[r["source"].(string)] = r
		if _, ok := r["facility_count"]; ok {
			t.Errorf("facility row %v has a facility_count", r)
		}
	}
	if osm := sources["osm"]; osm["id"] != "osm:node:9" || osm["name"] != "Station 9" || osm["service"] != "fire" || osm["city"] != testCity.Slug() {
		t.Errorf("osm row: %v", osm)
	}
	if conf := sources["config"]; conf["name"] != "Station 2" || fmt.Sprint(conf["position"]) != "[-121.76 37.68]" || !strings.HasPrefix(conf["id"].(string), "config:fire:") {
		t.Errorf("config row: %v", conf)
	}
}

func TestServicesList_Filter(t *testing.T) {
	out, err := runServicesList(t, "list", "--source", "config", "--json", "name")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "Station 9") || !strings.Contains(out, "Station 2") {
		t.Errorf("--source config: %s, want Station 2 alone", out)
	}
}

func TestServicesList_GroupBy(t *testing.T) {
	out, err := runServicesList(t, "list", "--group-by", "city", "--json", "city,source,id,facility_count")
	if err != nil {
		t.Fatal(err)
	}
	var rows []map[string]any
	if err := json.Unmarshal([]byte(out), &rows); err != nil {
		t.Fatalf("%v in %s", err, out)
	}
	if len(rows) != 1 || rows[0]["facility_count"] != 2.0 || rows[0]["city"] != testCity.Slug() {
		t.Errorf("--group-by city: %v, want one row of 2", rows)
	}
	if _, ok := rows[0]["source"]; ok {
		t.Errorf("--group-by city: %v has a source it is not grouped on", rows[0])
	}
	if _, ok := rows[0]["id"]; ok {
		t.Errorf("--group-by city: %v has an id", rows[0])
	}

	out, err = runServicesList(t, "list", "--group-by", "source,city")
	if err != nil {
		t.Fatal(err)
	}
	if want := "config\t" + testCity.Slug() + "\t1\nosm\t" + testCity.Slug() + "\t1\n"; out != want {
		t.Errorf("--group-by source,city:\n%q\nwant\n%q", out, want)
	}
}

func TestServicesList_Errors(t *testing.T) {
	for _, args := range [][]string{
		{"list", "--service", "police"},
		{"list", "--source", "survey"},
		{"list", "--group-by", "service"},
	} {
		_, err := runServicesList(t, args...)
		if _, ok := errors.AsType[*cmdutil.FlagError](err); !ok {
			t.Errorf("%v: error %v, want a flag error", args, err)
		}
	}
}

func TestServicesList_NoFacilitiesIsNoResults(t *testing.T) {
	ios, _, _, stderr := iostreams.Test()
	cfg := testCfg()
	f := cmdtest.Factory(ios, &dbtest.MockStore{}, testCity, cfg)
	err := cmdtest.Run(NewCmdServices(f), "list")
	if !errors.Is(err, cmdutil.ErrNoResults) {
		t.Errorf("error %v, want ErrNoResults", err)
	}
	if !strings.Contains(stderr.String(), "services ingest") || !strings.Contains(stderr.String(), "[[cities.facilities]]") {
		t.Errorf("stderr %q, want the ingest hint and the config alternative", stderr.String())
	}
}
