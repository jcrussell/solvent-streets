package export

import (
	"html"
	"html/template"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jcrussell/solvent-streets/internal/config"
)

// headlineText is the headline a page of the city shows, and its link
// preview's description, as a reader sees them.
func headlineText(t *testing.T, fe ForecastExport, seed string) (lead, detail, description string) {
	t.Helper()
	fe.ResourceType = "roads"
	site, err := NewSite(&config.Config{}, nil, SiteOptions{UnitSystem: "imperial", Assets: testAssets(t)})
	if err != nil {
		t.Fatal(err)
	}
	page, err := site.CityPage(CityDocs{
		Meta: MetaJSON{Name: "Test City", SnapshotDate: "2026-11-20"}, Seed: template.JS(`{` + seed + `}`),
		Forecasts: []ForecastExport{{ResourceType: "parking", BreakEvenBudget: 1}, fe},
	})
	if err != nil {
		t.Fatal(err)
	}
	find := func(re string) string {
		m := regexp.MustCompile(`(?s)` + re).FindSubmatch(page)
		if m == nil {
			t.Fatalf("the page has nothing matching %s", re)
		}
		text := regexp.MustCompile(`(?s)<span id="headline-scope-note".*?</span>|<[^>]*>`).ReplaceAllString(string(m[1]), "")
		return strings.Join(strings.Fields(html.UnescapeString(text)), " ")
	}
	return find(`<div class="lead">(.*?)</div>`), find(`<div class="detail">(.*?)</div>`), find(`<meta name="description" content="([^"]*)"`)
}

func TestHeadline(t *testing.T) {
	year := func(n int) *int { return &n }
	for name, tc := range map[string]struct {
		fe                        ForecastExport
		lead, detail, description string
	}{
		"short of need": {
			ForecastExport{BreakEvenBudget: 18.9e6, CurrentBudget: 15e6},
			"Test City funds 79% of its streets’ upkeep.",
			"It spends $15.0M of the $18.9M a year it takes to hold its streets steady: $3.9M a year short.",
			"Test City funds an estimated 79% of its streets’ upkeep: $15.0M of the $18.9M a year it takes to hold them steady.",
		},
		"a full round of repairs behind within the forecast": {
			ForecastExport{BreakEvenBudget: 10e6, CurrentBudget: 5e6, TippingPointYear: year(9)},
			"Test City funds 50% of its streets’ upkeep.",
			"It spends $5.0M of the $10.0M a year it takes to hold its streets steady: $5.0M a year short." +
				" If its spending keeps pace with repair prices, by 2034 it will be a full round of repairs behind, more than it could catch up on.",
			"Test City funds an estimated 50% of its streets’ upkeep: $5.0M of the $10.0M a year it takes to hold them steady.",
		},
		"a budget that is a lower bound": {
			ForecastExport{BreakEvenBudget: 10e6, CurrentBudget: 5e6, TippingPointYear: year(1), Funding: &FundingJSON{Grade: config.BudgetGradeC}},
			"Test City funds at least 50% of its streets’ upkeep.",
			"It spends at least $5.0M of the $10.0M a year it takes to hold its streets steady: up to $5.0M a year short." +
				" If its spending is no more than the budget on file and keeps pace with repair prices, by 2026 it will be a full round of repairs behind, more than it could catch up on.",
			"Test City funds at least an estimated 50% of its streets’ upkeep: $5.0M of the $10.0M a year it takes to hold them steady.",
		},
		"a dollar short": {
			ForecastExport{BreakEvenBudget: 10e6, CurrentBudget: 10e6 - 1},
			"Test City funds 99% of its streets’ upkeep.",
			"It spends $10.0M of the $10.0M a year it takes to hold its streets steady: $1 a year short.",
			"Test City funds an estimated 99% of its streets’ upkeep: $10.0M of the $10.0M a year it takes to hold them steady.",
		},
		"fully funded": {
			ForecastExport{BreakEvenBudget: 10e6, CurrentBudget: 12e6},
			"Test City fully funds its streets’ upkeep.",
			"It spends $12.0M a year, at least the $10.0M a year it takes to hold its streets steady.",
			"Test City spends $12.0M a year on its streets, at least the estimated $10.0M it takes to hold them steady.",
		},
		"over three times the need": {
			ForecastExport{BreakEvenBudget: 10e6, CurrentBudget: 35e6},
			"Test City has no Solvency Score.",
			"It spends $35.0M a year, at least the $10.0M a year it takes to hold its streets steady." +
				" Not scored: the budget is over 3× the hold-steady cost, so the two likely cover different streets.",
			"Test City has no Solvency Score: the $35.0M a year on file for its streets is over 3× the estimated cost of holding them steady," +
				" so the two likely cover different streets.",
		},
		"no budget": {
			ForecastExport{BreakEvenBudget: 5_842_000},
			"Holding Test City’s streets steady would take $5.8M/yr.",
			"No cited street budget for Test City is on file, so the share it funds isn’t shown.",
			"Holding Test City’s streets steady would take an estimated $5.8M a year.",
		},
	} {
		t.Run(name, func(t *testing.T) {
			lead, detail, description := headlineText(t, tc.fe, `"treatment_cycle_years":12`)
			if lead != tc.lead {
				t.Errorf("lead = %q\nwant   %q", lead, tc.lead)
			}
			if detail != tc.detail {
				t.Errorf("detail = %q\nwant     %q", detail, tc.detail)
			}
			if description != tc.description {
				t.Errorf("description = %q\nwant          %q", description, tc.description)
			}
		})
	}
}

// A city with nothing to maintain, or not forecast yet, has no headline: its
// page's element stays, hidden, and the preview falls back to what the page
// is about.
func TestHeadline_NoneWithoutAForecast(t *testing.T) {
	for name, td := range map[string]TemplateData{
		"no forecast":  {},
		"no roads":     {Forecasts: []ForecastExport{{ResourceType: "parking", BreakEvenBudget: 1e6}}},
		"no streets":   {Forecasts: []ForecastExport{{ResourceType: "roads"}}},
		"about nobody": {SitePage: &SitePages[0]},
	} {
		if h := td.Headline(); h != nil {
			t.Errorf("%s: headline %+v, want none", name, h)
		}
	}
}

func TestHeadline_NamesTheCostBasis(t *testing.T) {
	for _, tc := range []struct {
		seed      string
		want, not string
	}{
		{`"cost_multiplier":1`, "21 other cities’ own reports", "cost multiplier"},
		{`"cost_multiplier":1,"treatment_cycle_years":12`, "21 other cities’ own reports", "set for this city"},
		{`"cost_multiplier":1,"treatment_cycle_years":15`, "set for this city", "Berkeley"},
		{`"cost_multiplier":1,"cost_tiers":[{"min_pci":0,"max_pci":101,"cost_per_sqm":9,"label":"all"}]`, "set for this city", "Berkeley"},
		{`"cost_multiplier":1.5`, "1.5× cost multiplier", "Berkeley"},
		{`"cost_multiplier":1.25`, "1.25× cost multiplier", "Berkeley"},
	} {
		td := TemplateData{Name: "Test City", ForecastSeed: template.JS(`{` + tc.seed + `}`),
			Forecasts: []ForecastExport{{ResourceType: "roads", BreakEvenBudget: 2, CurrentBudget: 1}}}
		page, err := RenderPage(ParseIndexTemplate, td)
		if err != nil {
			t.Fatal(err)
		}
		note := string(regexp.MustCompile(`(?s)id="cost-regime-note">.*?</li>`).Find(page))
		note = regexp.MustCompile(`<[^>]*>`).ReplaceAllString(note, "")
		if !strings.Contains(note, tc.want) || strings.Contains(note, tc.not) {
			t.Errorf("%s: note %q, want it to say %q and not %q", tc.seed, note, tc.want, tc.not)
		}
	}
}

// The page says what it assumes of prices, and only the default is called
// a low estimate.
func TestHeadline_SaysWhatItAssumesOfPrices(t *testing.T) {
	for _, tt := range []struct {
		gap       string
		want, not string
		spending  string
	}{
		{"0.01", "repair prices grow 1 point faster. That is a low estimate", "points faster", "If its spending grows 1 point a year slower than repair prices, by"},
		{"0.035", "budget grows 3.5 points a year slower than repair prices. All", "low estimate", "If its spending grows 3.5 points a year slower than repair prices, by"},
		{"-0.02", "budget grows 2 points a year faster than repair prices. All", "low estimate", "If its spending grows 2 points a year faster than repair prices, by"},
		{"0.0004", "budget grows 0.04 points a year slower than repair prices. All", "low estimate", "If its spending grows 0.04 points a year slower"},
		{"0", "", "Inflation.", "If its spending keeps pace with repair prices, by"},
	} {
		t.Run(tt.gap, func(t *testing.T) {
			td := TemplateData{Name: "Test City", ForecastSeed: template.JS(`{"excess_inflation":` + tt.gap + `}`),
				Forecasts: []ForecastExport{{ResourceType: "roads", BreakEvenBudget: 2, CurrentBudget: 1, TippingPointYear: new(5)}}}
			page, err := RenderPage(ParseIndexTemplate, td)
			if err != nil {
				t.Fatal(err)
			}
			note := string(regexp.MustCompile(`(?s)id="inflation-note">.*?</li>`).Find(page))
			note = regexp.MustCompile(`<[^>]*>`).ReplaceAllString(note, "")
			if !strings.Contains(note, tt.want) || tt.not != "" && strings.Contains(note, tt.not) {
				t.Errorf("note %q, want it to say %q and not %q", note, tt.want, tt.not)
			}
			if !strings.Contains(string(page), tt.spending) {
				t.Errorf("the page does not say %q", tt.spending)
			}
		})
	}
}

// Beside the claim, the page says of each of the city's figures whether it
// was cited, reported, assumed or estimated, and links what it came from.
func TestHeadline_SaysWhereItsFiguresComeFrom(t *testing.T) {
	cite := func(source string) CitationJSON {
		return CitationJSON{Source: source, URL: "https://example.com/" + source}
	}
	for name, tc := range map[string]struct {
		fe     ForecastExport
		widths *WidthsJSON
		want   []string
	}{
		"all given": {
			ForecastExport{CurrentBudget: 4.8e6, InitialPCISource: config.SourceFile, InitialPCICite: new(cite("survey")),
				Funding: &FundingJSON{Grade: config.BudgetGradeA, Years: []int{2024, 2027}, Lines: []FundingLineJSON{
					{Amount: 4e6, CitationJSON: cite("resurfacing")}, {Amount: 8e5, CitationJSON: cite("slurry")}}}},
			&WidthsJSON{Measured: true, Uncertainty: &WidthUncertaintyJSON{AreaError: 0.06, SamplingError: 0.08}},
			[]string{
				"City budget. Fiscal 2024–2027. Source: $4.0M, resurfacing; $800.0K, slurry.",
				"Cited PCI. The forecast starts at 62. Source: survey.",
				"Measured widths. Street widths were measured from aerial imagery. The total road area could be off by about 10%.",
			},
		},
		"none given": {
			ForecastExport{InitialPCISource: config.SourceDefault},
			&WidthsJSON{},
			[]string{
				"No budget. No street budget is on file, so the city has no score.",
				"Assumed PCI. No pavement survey is cited, so the forecast starts at the default PCI. The default is 62.",
				"Estimated widths. No street here has been measured, so the road area is an estimate from other cities’ averages and map tags.",
			},
		},
		"a cited budget for more than pavement": {
			ForecastExport{CurrentBudget: 1, InitialPCISource: config.SourceDefault, Funding: newFundingJSON(&config.Funding{
				Scope: config.BudgetScopeStreets, Lines: []config.FundingLine{{Amount: 1, Source: "CIP", URL: "https://example.com/cip"}}})},
			nil,
			[]string{
				"City budget. The budget is drawn from a program that also pays for sidewalks and curbs. Source: CIP.",
				"Assumed PCI. No pavement survey is cited, so the forecast starts at the default PCI. The default is 62.",
			},
		},
		"a published cost above ours": {
			ForecastExport{InitialPCISource: config.SourceDefault, HoldPCIBudget: 1e7, ModeledBreakEvenBudget: 8e6, HoldPCIBudgetCite: new(cite("report"))},
			nil,
			[]string{
				"Published cost. The city has published what it would cost to keep its streets’ average condition level. It is $10.0M a year, more than the $8.0M we estimate it takes to keep put-off repairs from piling up, so the city’s figure is used here. Source: report.",
				"No budget. No street budget is on file, so the city has no score.",
				"Assumed PCI. No pavement survey is cited, so the forecast starts at the default PCI. The default is 62.",
			},
		},
		"a published cost below ours": {
			ForecastExport{InitialPCISource: config.SourceDefault, HoldPCIBudget: 6e6, HoldPCIBudgetCite: new(cite("report"))},
			nil,
			[]string{
				"Published cost. The city has published what it would cost to keep its streets’ average condition level. It is $6.0M a year. Repairs usually still pile up at that level, so the cost used here is our higher estimate of what stops that. Source: report.",
				"No budget. No street budget is on file, so the city has no score.",
				"Assumed PCI. No pavement survey is cited, so the forecast starts at the default PCI. The default is 62.",
			},
		},
		"one part of the program": {
			ForecastExport{CurrentBudget: 1, InitialPCISource: config.SourceDefault,
				Funding: newFundingJSON(&config.Funding{Scope: config.BudgetScopePavement, Partial: true, Years: []int{2026}})},
			nil,
			[]string{
				"Partial budget. The budget is one part of its pavement program, so the city may spend more. Fiscal 2026.",
				"Assumed PCI. No pavement survey is cited, so the forecast starts at the default PCI. The default is 62.",
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			tc.fe.ResourceType, tc.fe.BreakEvenBudget = "roads", 1e7
			page, err := RenderPage(ParseIndexTemplate, TemplateData{Name: "Test City", Widths: tc.widths,
				ForecastSeed: `{"initial_pci":62}`, Forecasts: []ForecastExport{tc.fe}})
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			list := regexp.MustCompile(`(?s)<ul class="data-notes".*?</ul>`).Find(page)
			for _, li := range regexp.MustCompile(`(?s)<li>.*?</li>`).FindAllString(string(list), -1) {
				text := regexp.MustCompile(`<[^>]*>`).ReplaceAllString(li, "")
				got = append(got, strings.Join(strings.Fields(html.UnescapeString(text)), " "))
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("notes\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(tc.want, "\n"))
			}
			if tc.fe.InitialPCICite != nil && !strings.Contains(string(list), `<a href="https://example.com/survey"`) {
				t.Error("the condition's source is not linked")
			}
		})
	}
}

// The year repairs pile up counts from the data's date, so it stays the same
// whenever the page is read.
func TestHeadline_DatesTheTippingPointFromTheData(t *testing.T) {
	yr := 3
	for date, want := range map[string]int{"2020-06-01": 2022, "12345": time.Now().Year() + 2} {
		td := TemplateData{SnapshotDate: date, Forecasts: []ForecastExport{
			{ResourceType: "roads", BreakEvenBudget: 2, CurrentBudget: 1, TippingPointYear: &yr}}}
		if got := td.Headline().Tipping.Year; got != want {
			t.Errorf("snapshot %q: tipping year %d, want %d", date, got, want)
		}
	}
}

// Under every owner's scope the charts cover more streets than the headline,
// and its note claims a budget pays for them only when there is one.
func TestHeadline_ScopeNoteFollowsTheBudget(t *testing.T) {
	const pays = "maintains, which its budget pays for; the charts"
	for budget, want := range map[float64]bool{0: false, 1: true} {
		page, err := RenderPage(ParseIndexTemplate, TemplateData{Name: "Test City", Forecasts: []ForecastExport{
			{ResourceType: "roads", BreakEvenBudget: 2, CurrentBudget: budget}}})
		if err != nil {
			t.Fatal(err)
		}
		note := string(regexp.MustCompile(`(?s)id="headline-scope-note".*?</span>`).Find(page))
		if note == "" || strings.Contains(note, pays) != want {
			t.Errorf("budget %v: note %q, want it to say the budget pays: %v", budget, note, want)
		}
	}
}

// The page's scripts show the same amounts, so the two round alike.
func TestFormatMoney(t *testing.T) {
	for _, tc := range []struct {
		v    float64
		want string
	}{
		{0, "$0"},
		{789.4, "$789"},
		{999.4, "$999"},
		{999.6, "$1.0K"},
		{1_000, "$1.0K"},
		{45_649, "$45.6K"},
		{999_949, "$999.9K"},
		{999_960, "$1.0M"},
		{12_250_000, "$12.3M"},
		{12_350_000, "$12.3M"},
		{999_960_000, "$1.00B"},
		{1_254_000_000, "$1.25B"},
		{999_996_000_000, "$1.00T"},
		{1_236_150_000_000, "$1.24T"},
	} {
		if got := formatMoney(tc.v); got != tc.want {
			t.Errorf("formatMoney(%v) = %q, want %q", tc.v, got, tc.want)
		}
	}
}
