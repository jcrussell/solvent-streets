package forecast

import (
	"encoding/json"
	"flag"
	"math"
	"math/rand/v2"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/jcrussell/solvent-streets/internal/stats"
)

// The checks on MTC's tables and reported spending that follow the backtest.
// Their marks were fixed in solvent-streets-o7cs before any run, and none of
// them sets a parameter of the model.

var updateForecast = flag.Bool("update-forecast", false, "fill predicted_2027 in testdata/mtc_forecast_2027.json where it is not yet set")

type mtcJurisdiction struct {
	Name      string             `json:"name"`
	County    string             `json:"county"`
	LaneMiles map[string]float64 `json:"lane_miles"`
	PCI       map[string]float64 `json:"pci"`
}

func loadMTC(t *testing.T) []mtcJurisdiction {
	t.Helper()
	var f struct {
		Jurisdictions []mtcJurisdiction `json:"jurisdictions"`
	}
	readJSON(t, "testdata/mtc_pci.json", &f)
	return f.Jurisdictions
}

func readJSON(t *testing.T, path string, v any) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, v); err != nil {
		t.Fatal(err)
	}
}

// mtcCity is the jurisdiction a city slug names.
func mtcCity(t *testing.T, all []mtcJurisdiction, slug string) mtcJurisdiction {
	t.Helper()
	letters := func(s string) string {
		return strings.Map(func(r rune) rune {
			if r >= 'a' && r <= 'z' {
				return r
			}
			return -1
		}, strings.ReplaceAll(strings.ToLower(s), "é", "e"))
	}
	for _, j := range all {
		if letters(j.Name) == letters(strings.TrimSuffix(slug, "-ca")) {
			return j
		}
	}
	t.Fatalf("no MTC jurisdiction for %s", slug)
	return mtcJurisdiction{}
}

// TestMTCTables checks the parsed tables whole, and against the scores the
// other fixtures carry.
func TestMTCTables(t *testing.T) {
	all := loadMTC(t)
	if len(all) != 109 {
		t.Errorf("%d jurisdictions, want MTC's 109", len(all))
	}
	for _, j := range all {
		if len(j.PCI) != 12 || len(j.LaneMiles) != 6 {
			t.Errorf("%s: %d scores and %d lane-mile figures, want 12 and 6", j.Name, len(j.PCI), len(j.LaneMiles))
		}
	}
	for _, path := range []string{"testdata/sco_backtest.json", "testdata/sco_holdout.json"} {
		for _, c := range loadSCOCities(t, path) {
			if j := mtcCity(t, all, c.Slug); j.PCI["2019"] != c.PCI2019 || j.PCI["2024"] != c.PCI2024 {
				t.Errorf("%s: %s has %g and %g, the tables %g and %g", path, c.Slug, c.PCI2019, c.PCI2024, j.PCI["2019"], j.PCI["2024"])
			}
		}
	}
}

// variant changes one thing about the model's run on reported spending.
type variant struct {
	name          string
	price, decay  float64
	straightLine  bool
	predictChange func(pci float64) float64 // a baseline in the model's place
}

func (v variant) run(c scoCity) float64 {
	if v.predictChange != nil {
		return c.PCI2019 + v.predictChange(c.PCI2019)
	}
	cohorts := c.cohorts(c.PCI2019)
	for i := range cohorts {
		cohorts[i].DecayRate *= v.decay
	}
	p := NewParams(c.GrowthRate, nil, DefaultTreatmentCycleYears, v.price)
	if !v.straightLine {
		return runSpending(cohorts, c.Spending, p)
	}
	// fundedFraction(r^eff) = r, so spending need*r^eff recovers what a
	// straight line gives r.
	return runBudgets(cohorts, len(c.Spending), p, func(year int, need float64) float64 {
		if budget := c.Spending[year]; budget < need {
			return need * math.Pow(budget/need, partialEfficiency(StrategyWorstFirst))
		}
		return c.Spending[year]
	})
}

func rmseOf(predicted []float64, cities []scoCity, pick []int) float64 {
	var sum float64
	for _, i := range pick {
		sum += (predicted[i] - cities[i].PCI2024) * (predicted[i] - cities[i].PCI2024)
	}
	return math.Sqrt(sum / float64(len(pick)))
}

// TestBacktest_WhatItRulesOut reruns the reported-spending backtest with one
// part of the model changed at a time, to see which changes it would catch. It
// reports; it fails on nothing but the default model, which
// TestBacktest_ReportedSpending already gates.
func TestBacktest_WhatItRulesOut(t *testing.T) {
	var cities []scoCity
	larkspur := -1
	for _, c := range loadSCOCities(t, "testdata/sco_backtest.json") {
		if slices.Contains(scoGateCities, c.Slug) {
			continue
		}
		if c.Slug == "larkspur-ca" {
			larkspur = len(cities)
		}
		cities = append(cities, c)
	}
	var x, y []float64
	for _, j := range loadMTC(t) {
		x, y = append(x, j.PCI["2013"]), append(y, j.PCI["2018"]-j.PCI["2013"])
	}
	a, b := leastSquares(x, y)
	t.Logf("mean reversion, 2013 to 2018: change = %.2f %+.3f * score", a, b)
	variants := []variant{
		{name: "default", price: 1, decay: 1},
		{name: "prices x0.5", price: 0.5, decay: 1},
		{name: "prices x0.75", price: 0.75, decay: 1},
		{name: "prices x1.5", price: 1.5, decay: 1},
		{name: "prices x2", price: 2, decay: 1},
		{name: "decay x0.5", price: 1, decay: 0.5},
		{name: "decay x1.5", price: 1, decay: 1.5},
		{name: "straight line", price: 1, decay: 1, straightLine: true},
		{name: "mean reversion", predictChange: func(pci float64) float64 { return a + b*pci }},
	}
	predicted := make([][]float64, len(variants))
	for i, v := range variants {
		for _, c := range cities {
			predicted[i] = append(predicted[i], v.run(c))
		}
	}
	const resamples = 2000
	worse := make([]int, len(variants))
	rng := rand.New(rand.NewPCG(1, 2))
	pick := make([]int, len(cities))
	for range resamples {
		for i := range pick {
			pick[i] = rng.IntN(len(cities))
		}
		base := rmseOf(predicted[0], cities, pick)
		for i := range variants {
			if rmseOf(predicted[i], cities, pick) > base {
				worse[i]++
			}
		}
	}
	for i, v := range variants {
		s := scoreOf(cities, predicted[i])
		rest := scoreOf(slices.Delete(slices.Clone(cities), larkspur, larkspur+1), slices.Delete(slices.Clone(predicted[i]), larkspur, larkspur+1))
		w := float64(worse[i]) / resamples
		t.Logf("%-14s %v; pass %-5v worse than default in %3.0f%% of resamples, ruled out %v", v.name, s, s.passes(), 100*w, !s.passes() && w >= 0.95)
		t.Logf("%-14s %v, without Larkspur", "", rest)
	}
}

func leastSquares(x, y []float64) (intercept, slope float64) {
	n := float64(len(x))
	var mx, my, xy, xx float64
	for i := range x {
		mx += x[i] / n
		my += y[i] / n
	}
	for i := range x {
		xy += (x[i] - mx) * (y[i] - my)
		xx += (x[i] - mx) * (x[i] - mx)
	}
	return my - xy/xx*mx, xy / xx
}

// TestLaneMiles_RoadArea: road area per MTC lane mile, in the cities outside
// the eight of docs/validation.md §1, is what it is in the eight.
func TestLaneMiles_RoadArea(t *testing.T) {
	eight := append([]string{"fremont-ca", "san-leandro-ca"}, scoGateCities...)
	const sqMPerFtMile = 0.3048 * 1609.344
	all := loadMTC(t)
	var feet []float64
	within := 0
	for _, c := range append(loadSCOCities(t, "testdata/sco_backtest.json"), loadSCOCities(t, "testdata/sco_holdout.json")...) {
		if slices.Contains(eight, c.Slug) {
			continue
		}
		var area float64
		for _, k := range c.Cohorts {
			area += k.Area
		}
		ft := area / sqMPerFtMile / mtcCity(t, all, c.Slug).LaneMiles["2024"]
		feet = append(feet, ft)
		if ft >= 12 && ft <= 21 {
			within++
		} else {
			t.Logf("outside 12-21 ft: %s %.1f", c.Slug, ft)
		}
	}
	slices.Sort(feet)
	mid, share := stats.Median(feet), float64(within)/float64(len(feet))
	t.Logf("%d cities: median %.1f ft per lane mile, range %.1f to %.1f, %.0f%% within 12-21", len(feet), mid, feet[0], feet[len(feet)-1], 100*share)
	if mid < 15.9 || mid > 19.4 || share < 0.8 {
		t.Error("road area per lane mile does not meet its pass mark (solvent-streets-o7cs)")
	}
}

// TestBacktest_Holdout runs the reported-spending backtest on the cities it
// left out for a year or two without paving. It missed its mark (median within
// 3 PCI, 11 of 16 within 6), so it reports and does not gate: docs/validation.md
// §2 publishes the miss.
func TestBacktest_Holdout(t *testing.T) {
	cities := loadSCOCities(t, "testdata/sco_holdout.json")
	var predicted []float64
	for _, c := range cities {
		predicted = append(predicted, variant{price: 1, decay: 1}.run(c))
		t.Logf("%-22s 2019 %2.0f -> %5.1f, audited %2.0f", c.Slug, c.PCI2019, predicted[len(predicted)-1], c.PCI2024)
	}
	s := scoreOf(cities, predicted)
	t.Logf("%v; meets its mark: %v", s, math.Abs(s.median) <= 3 && s.within >= 11.0/16)
	if len(cities) != 16 {
		t.Errorf("%d cities, want the 16 the mark was set for", len(cities))
	}
}

// TestForecast_2027 reads the forecast frozen for MTC's 2027 scores and logs
// where today's model has moved from it. The frozen numbers do not follow the
// model: the rule scores the model as it was (docs/validation.md §2).
func TestForecast_2027(t *testing.T) {
	const path = "testdata/mtc_forecast_2027.json"
	var f struct {
		Comment  string `json:"_comment"`
		Baseline struct {
			Intercept float64 `json:"intercept"`
			Slope     float64 `json:"slope"`
		} `json:"baseline"`
		Cities []struct {
			Slug            string           `json:"slug"`
			PCI2024         float64          `json:"pci_2024"`
			GrowthRate      float64          `json:"growth_rate"`
			AssumedSpending *float64         `json:"assumed_spending"`
			Predicted2027   *float64         `json:"predicted_2027"`
			Cohorts         []BacktestCohort `json:"cohorts"`
		} `json:"cities"`
	}
	readJSON(t, path, &f)
	all := loadMTC(t)
	var x, y []float64
	for _, from := range []int{2016, 2019} {
		for _, j := range all {
			start := j.PCI[strconv.Itoa(from)]
			x, y = append(x, start), append(y, j.PCI[strconv.Itoa(from+3)]-start)
		}
	}
	a, b := leastSquares(x, y)
	if math.Abs(a-f.Baseline.Intercept) > 0.001 || math.Abs(b-f.Baseline.Slope) > 0.0001 {
		t.Errorf("baseline %.3f %+.4f, the tables give %.3f %+.4f", f.Baseline.Intercept, f.Baseline.Slope, a, b)
	}
	moved := 0
	for i := range f.Cities {
		c := &f.Cities[i]
		if got := mtcCity(t, all, c.Slug).PCI["2024"]; got != c.PCI2024 {
			t.Errorf("%s starts at %g, MTC's 2024 score is %g", c.Slug, c.PCI2024, got)
		}
		if c.AssumedSpending == nil {
			continue
		}
		city := scoCity{GrowthRate: c.GrowthRate, Cohorts: c.Cohorts}
		got := runSpending(city.cohorts(c.PCI2024), slices.Repeat([]float64{*c.AssumedSpending}, 3), NewParams(c.GrowthRate, nil, DefaultTreatmentCycleYears, 1))
		got = math.Round(got*10) / 10
		switch {
		case c.Predicted2027 == nil && *updateForecast:
			c.Predicted2027 = &got
		case c.Predicted2027 == nil:
			t.Errorf("%s has no frozen forecast", c.Slug)
		case math.Abs(got-*c.Predicted2027) > 0.1:
			moved++
		}
	}
	t.Logf("%d cities; today's model differs from the frozen forecast in %d", len(f.Cities), moved)
	if *updateForecast {
		raw, err := json.MarshalIndent(f, "", " ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, append(raw, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}
