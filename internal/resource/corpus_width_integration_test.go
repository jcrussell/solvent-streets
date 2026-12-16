//go:build integration

package resource_test

import (
	"fmt"
	"maps"
	"slices"
	"testing"

	"github.com/jcrussell/solvent-streets/internal/corpustest"
	"github.com/jcrussell/solvent-streets/internal/geo"
	"github.com/jcrussell/solvent-streets/internal/resource"
)

// TestIntegration_WidthDump prints what geo.InferWidth does to the roads of a real
// ingested database (see corpustest for how to run it): per highway class,
// how many features take their width from each source, split by oneway, with
// the mean inferred width; then the count of every on-street parking tag and
// value. Lines are tab-separated and sorted so two runs diff cleanly.
//
// The means weight every feature equally, not by length, so they show which
// way a rule change moves widths rather than the area it moves.
func TestIntegration_WidthDump(t *testing.T) {
	type group struct {
		n        int
		widthSum float64
	}
	groups := map[string]*group{}
	parking := map[string]int{}
	scanned := corpustest.Scan(t, "roads", func(f corpustest.Feature) {
		if f.Source == resource.SourceArcGIS {
			delete(f.Tags, "width") // compute does not read an agency's width
		}
		source := "default"
		switch {
		case f.Tags["width"] != "":
			source = "width"
		case f.Tags["lanes"] != "":
			source = "lanes"
		}
		oneway := "twoway"
		if f.Tags["oneway"] == "yes" {
			oneway = "oneway"
		}
		key := fmt.Sprintf("%s\t%s\t%s", f.Tags["highway"], source, oneway)
		g := groups[key]
		if g == nil {
			g = &group{}
			groups[key] = g
		}
		g.n += f.N
		g.widthSum += float64(f.N) * geo.InferWidth(f.Tags)

		for _, k := range []string{
			"parking:left", "parking:right", "parking:both",
			"parking:lane:left", "parking:lane:right", "parking:lane:both",
		} {
			if v := f.Tags[k]; v != "" {
				parking[k+"="+v] += f.N
			}
		}
	})

	t.Log("highway\tsource\toneway\tn\tmean_width_m")
	var total group
	for _, key := range slices.Sorted(maps.Keys(groups)) {
		g := groups[key]
		t.Logf("%s\t%d\t%.2f", key, g.n, g.widthSum/float64(g.n))
		total.n += g.n
		total.widthSum += g.widthSum
	}
	t.Logf("TOTAL\t%d features, mean width %.3f m", scanned, total.widthSum/float64(total.n))
	for _, tag := range slices.Sorted(maps.Keys(parking)) {
		t.Logf("PARKING\t%s\t%d", tag, parking[tag])
	}
}
