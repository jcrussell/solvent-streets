//go:build integration

package forecast_test

import (
	"cmp"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/jcrussell/solvent-streets/internal/corpustest"
	"github.com/jcrussell/solvent-streets/internal/forecast"
	"github.com/jcrussell/solvent-streets/internal/units"
)

// TestIntegration_ReferencePavedAreas checks that each city's paved_area_sqm
// in break_even_reference.json is its city-maintained road area in the corpus's newest
// snapshot of examples/bay-area-ca, rounded to the m². With -update it
// rewrites the file; every other field is published and kept as it is.
//
// It logs the figures docs/validation.md quotes, so a maintainer can bring
// the page's tables and prose up to date by hand: the §1 pavement-area rows,
// Berkeley's area against its published one, and each city's break-even
// budget, against its published figure.
func TestIntegration_ReferencePavedAreas(t *testing.T) {
	snap := corpustest.NewestSnapshot(t, bayAreaConfig)
	raw, err := os.ReadFile(forecast.BreakEvenReferencePath)
	if err != nil {
		t.Fatal(err)
	}
	var ref forecast.BreakEvenReference
	if err := json.Unmarshal(raw, &ref); err != nil {
		t.Fatal(err)
	}
	for i, c := range ref.Cities {
		ref.Cities[i].PavedAreaSqM = math.Round(snap.CityRoads(t, c.Slug).Area)
	}
	corpustest.Golden(t, forecast.BreakEvenReferencePath, ref, "  ", *update)

	logPavementArea(t, snap)
	berkeley := snap.CityRoads(t, "berkeley-ca").Area
	t.Logf("§1 Berkeley: %.2fM m², %+.1f%% against its published %.1fM m²",
		berkeley/1e6, 100*(berkeley/berkeleyPublishedSqM-1), berkeleyPublishedSqM/1e6)
	for _, c := range ref.Cities {
		got, published := c.BreakEvenBudget(), ""
		if c.PublishedBreakEvenBudget > 0 {
			published = fmt.Sprintf(", %+.1f%% against the published $%.1fM", 100*(got/c.PublishedBreakEvenBudget-1), c.PublishedBreakEvenBudget/1e6)
		}
		t.Logf("§6 %s: break-even $%.1fM, $%.2f/m²·yr%s", c.Name, got/1e6, got/c.PavedAreaSqM, published)
	}
}

// berkeleyPublishedSqM is the curb-to-curb area Berkeley publishes, the one
// city that does (docs/validation.md §1).
const berkeleyPublishedSqM = 3.3e6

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
