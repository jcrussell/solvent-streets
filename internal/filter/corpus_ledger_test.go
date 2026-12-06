package filter

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"slices"
	"testing"

	"github.com/jcrussell/solvent-streets/internal/corpustest"
	"github.com/jcrussell/solvent-streets/internal/geo"
	"github.com/jcrussell/solvent-streets/internal/resource"
)

// ledgerKeys are the tags a ledger row is grouped on: every tag the
// jurisdiction rules and the width inference read. Two features that agree
// on all of them are classified alike, so one row stands for both. (The
// marks of a MassGIS import, which drop a width tag, are not among them:
// each feature's size by width is taken on its own tags.)
var ledgerKeys = []string{
	"highway", "service", "footway", "amenity", "parking",
	"ref", "operator", "network", "owner", "ownership", "operator:type",
	"access", "motorcar", "motor_vehicle", "vehicle", "foot", "bicycle", "bus", "psv",
	"oneway", "lanes", "width",
	"parking:both", "parking:left", "parking:right",
	"parking:lane:both", "parking:lane:left", "parking:lane:right",
	"bridge", "tunnel", "layer", "building", "building:levels", "parking:levels", "capacity",
}

// TestCorpusLedger logs one tab-separated row per distinct (resource, city,
// source, rule-relevant tags) among the features compute measures
// (corpustest.ScanSized): the bucket and rung the classifier gives it, how
// many features share it, their summed length in meters (lines) or area in
// square meters (polygons), and that size times the width compute infers
// from their tags (resource.TagWidth; a sidewalk's from its own rule). Run it
// on two commits with PVMT_LEDGER=1 as well as the corpus database, keep the
// rows (each log line after its file:line prefix) and join them on the first
// four columns to see, by size and not by argument, what a rule change
// moved. It reads every stored geometry, so it takes minutes, and the other
// corpus tests run without it.
func TestCorpusLedger(t *testing.T) {
	if os.Getenv("PVMT_LEDGER") == "" {
		t.Skip("set PVMT_LEDGER=1 as well as " + corpustest.EnvDB + " for the ledger, which takes minutes")
	}
	type entry struct {
		bucket, rule      string
		n                 int
		size, sizeByWidth float64
	}
	ledger := map[string]*entry{}
	for _, rt := range []resource.Type{resource.TypeRoads, resource.TypeParking, resource.TypeSidewalks} {
		corpustest.ScanSized(t, string(rt), func(f corpustest.Feature) {
			sig := map[string]string{}
			for _, k := range ledgerKeys {
				if v, ok := f.Tags[k]; ok {
					sig[k] = v
				}
			}
			sigJSON, err := json.Marshal(sig) // map keys marshal sorted
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			key := fmt.Sprintf("%s\t%d:%s\t%s\t%s", rt, f.CityID, f.City, f.Source, sigJSON)
			e := ledger[key]
			if e == nil {
				j, rule := Classify(f.Tags)
				e = &entry{bucket: j.String(), rule: string(rule)}
				ledger[key] = e
			}
			e.n += f.N
			e.size += f.Size
			switch rt { //nolint:exhaustive // the ledger's three pavement resources
			case resource.TypeRoads:
				e.sizeByWidth += f.Size * resource.TagWidth(resource.Feature{Tags: f.Tags, SourceAPI: f.Source})
			case resource.TypeSidewalks:
				e.sizeByWidth += f.Size * geo.InferSidewalkWidth(f.Tags)
			default:
				e.sizeByWidth += f.Size
			}
		})
	}
	t.Log("resource\tcity\tsource\ttags\tbucket\trule\tn\tsize\tsize_by_width")
	for _, k := range slices.Sorted(maps.Keys(ledger)) {
		e := ledger[k]
		t.Logf("%s\t%s\t%s\t%d\t%.1f\t%.1f", k, e.bucket, e.rule, e.n, e.size, e.sizeByWidth)
	}
	t.Logf("TOTAL\t%d rows", len(ledger))
}
