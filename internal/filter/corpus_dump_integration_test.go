//go:build integration

package filter

import (
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/jcrussell/solvent-streets/internal/corpustest"
)

// The integration tests print what the rules in this package do to a real
// ingested database; see corpustest for how to run them. Lines are tab-separated and
// sorted so two runs diff cleanly.

// TestIntegration_JurisdictionDump prints, for roads and for parking lots, the
// feature count per city and bucket, and the count each ladder rung decided.
func TestIntegration_JurisdictionDump(t *testing.T) {
	for _, resourceType := range []string{"roads", "parking"} {
		t.Run(resourceType, func(t *testing.T) {
			type counts map[Jurisdiction]int
			byCity := map[string]counts{}
			total := counts{}
			byRule := map[Rule]int{}
			scanned := corpustest.Scan(t, resourceType, func(f corpustest.Feature) {
				j, rule := Classify(f.Tags)
				if byCity[f.City] == nil {
					byCity[f.City] = counts{}
				}
				byCity[f.City][j] += f.N
				total[j] += f.N
				byRule[rule] += f.N
			})

			header := []string{"city"}
			for _, j := range Jurisdictions {
				header = append(header, j.String()+"_n")
			}
			t.Log(strings.Join(header, "\t"))
			row := func(name string, c counts) string {
				cols := []string{name}
				for _, j := range Jurisdictions {
					cols = append(cols, fmt.Sprint(c[j]))
				}
				return strings.Join(cols, "\t")
			}
			for _, city := range slices.Sorted(maps.Keys(byCity)) {
				t.Log(row(city, byCity[city]))
			}
			t.Logf("%s  (%d %s features across %d cities)",
				row("TOTAL", total), scanned, resourceType, len(byCity))
			for _, rule := range slices.Sorted(maps.Keys(byRule)) {
				t.Logf("RULE\t%s\t%d", rule, byRule[rule])
			}
		})
	}
}

// TestIntegration_RefShapeDump lists every road ref that no ladder rung claimed, with
// its highway class and feature count, largest first. These are the refs
// billed to the city: a route designator among them is a shape the ref rules
// do not recognize yet.
func TestIntegration_RefShapeDump(t *testing.T) {
	type key struct{ ref, highway string }
	unclaimed := map[key]int{}
	corpustest.Scan(t, "roads", func(f corpustest.Feature) {
		if f.Tags["ref"] == "" {
			return
		}
		if _, rule := Classify(f.Tags); rule == RuleDefault {
			unclaimed[key{f.Tags["ref"], f.Tags["highway"]}] += f.N
		}
	})

	keys := make([]key, 0, len(unclaimed))
	var features int
	for k, n := range unclaimed {
		keys = append(keys, k)
		features += n
	}
	sort.Slice(keys, func(a, b int) bool {
		if unclaimed[keys[a]] != unclaimed[keys[b]] {
			return unclaimed[keys[a]] > unclaimed[keys[b]]
		}
		if keys[a].ref != keys[b].ref {
			return keys[a].ref < keys[b].ref
		}
		return keys[a].highway < keys[b].highway
	})
	t.Log("ref\thighway\tn")
	for _, k := range keys {
		t.Logf("%q\t%s\t%d", k.ref, k.highway, unclaimed[k])
	}
	t.Logf("TOTAL\t%d features, %d distinct (ref, highway) pairs", features, len(keys))
}
