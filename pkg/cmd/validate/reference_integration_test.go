//go:build integration

package validate_test

import (
	"cmp"
	"encoding/json"
	"flag"
	"math"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/jcrussell/solvent-streets/internal/corpustest"
	"github.com/jcrussell/solvent-streets/internal/units"
	"github.com/jcrussell/solvent-streets/pkg/cmd/validate"
)

var update = flag.Bool("update", false, "rewrite reference.json from the corpus's newest snapshot")

func TestMain(m *testing.M) { corpustest.Main(m) }

const bayAreaConfig = "../../../examples/bay-area-ca/pvmt.toml"

// TestIntegration_ReferencePavedAreas checks that each city's paved_area_sqm
// in reference.json is its city-maintained road area in the corpus's newest
// snapshot of examples/bay-area-ca, rounded to the m². With -update it
// rewrites the file; every other field is published and kept as it is.
//
// It logs the figures docs/validation.md quotes, so a maintainer can bring
// the page's tables and prose up to date by hand: the §1 pavement-area rows
// and each city's break-even budget as `pvmt validate` will report it.
func TestIntegration_ReferencePavedAreas(t *testing.T) {
	snap := corpustest.NewestSnapshot(t, bayAreaConfig)
	raw, err := os.ReadFile("reference.json")
	if err != nil {
		t.Fatal(err)
	}
	var ref validate.Reference
	if err := json.Unmarshal(raw, &ref); err != nil {
		t.Fatal(err)
	}
	for i, c := range ref.Cities {
		ref.Cities[i].PavedAreaSqM = math.Round(snap.CityRoads(t, c.Slug).Area)
	}
	corpustest.Golden(t, "reference.json", ref, "  ", *update)

	logPavementArea(t, snap)
	report := validate.EvaluateReference(ref, validate.DefaultTolerance)
	for _, r := range report.Results {
		t.Logf("%s: break-even $%.1fM, $%.2f/m²·yr, %s", r.Name, r.BreakEvenBudget/1e6, r.BreakEvenPerSqM, r.Status)
	}
}

// laneMiles are the "Total Lane Miles" MTC's 2024 PCI table gives the §1
// cities of docs/validation.md (its source 2).
var laneMiles = map[string]float64{
	"oakland-ca":     2052,
	"berkeley-ca":    450,
	"fremont-ca":     1095,
	"hayward-ca":     681,
	"livermore-ca":   734,
	"san-leandro-ca": 394,
	"pleasanton-ca":  520,
	"dublin-ca":      350,
}

// logPavementArea logs the §1 table of docs/validation.md: each city's area
// against its MTC lane-miles, narrowest implied width first.
func logPavementArea(t *testing.T, snap *corpustest.Snapshot) {
	t.Helper()
	const feetPerMile, travelLaneFt = 5280, 12
	type row struct {
		slug, basis       string
		sqft, ftPerLaneMi float64
	}
	var rows []row
	for slug, lm := range laneMiles {
		r := snap.CityRoads(t, slug)
		sqft := units.SqMToSqFt(r.Area)
		rows = append(rows, row{slug, r.UncertaintyBasis, sqft, sqft / (lm * feetPerMile)})
	}
	slices.SortFunc(rows, func(a, b row) int {
		return cmp.Or(cmp.Compare(a.ftPerLaneMi, b.ftPerLaneMi), strings.Compare(a.slug, b.slug))
	})
	t.Log("§1 | City | Tool area | MTC lane-mi | Implied ft/lane-mi | vs 12-ft travel lane | width basis |")
	for _, r := range rows {
		t.Logf("§1 | %s | %.1fM sf | %.0f | %.1f | %.2f× | %s |",
			r.slug, r.sqft/1e6, laneMiles[r.slug], r.ftPerLaneMi, r.ftPerLaneMi/travelLaneFt, r.basis)
	}
}
