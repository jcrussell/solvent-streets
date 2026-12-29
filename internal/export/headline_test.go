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
		"with a tipping point": {
			ForecastExport{BreakEvenBudget: 10e6, CurrentBudget: 5e6, TippingPointYear: year(9)},
			"Test City funds 50% of its streets’ upkeep.",
			"It spends $5.0M of the $10.0M a year it takes to hold its streets steady: $5.0M a year short." +
				" By 2034 the repairs it has put off add up to 12 years’ worth of upkeep: its tipping point.",
			"Test City funds an estimated 50% of its streets’ upkeep: $5.0M of the $10.0M a year it takes to hold them steady.",
		},
		"a budget that is a lower bound": {
			ForecastExport{BreakEvenBudget: 10e6, CurrentBudget: 5e6, TippingPointYear: year(1), Funding: &FundingJSON{Grade: config.BudgetGradeC}},
			"Test City funds at least 50% of its streets’ upkeep.",
			"It spends at least $5.0M of the $10.0M a year it takes to hold its streets steady: up to $5.0M a year short." +
				" If that is all it spends, by 2026 the repairs it has put off add up to 12 years’ worth of upkeep: its tipping point.",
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
			"Test City spends $35.0M a year on its streets, at least the estimated $10.0M it takes to hold them steady.",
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
		{`"cost_multiplier":1`, "Calibrated against real city pavement budgets", "cost multiplier"},
		{`"cost_multiplier":1.5`, "1.5× cost multiplier", "Calibrated against"},
		{`"cost_multiplier":1.25`, "1.25× cost multiplier", "Calibrated against"},
	} {
		td := TemplateData{Name: "Test City", ForecastSeed: template.JS(`{` + tc.seed + `}`),
			Forecasts: []ForecastExport{{ResourceType: "roads", BreakEvenBudget: 2, CurrentBudget: 1}}}
		page, err := RenderPage(ParseIndexTemplate, td)
		if err != nil {
			t.Fatal(err)
		}
		note := string(regexp.MustCompile(`(?s)id="cost-regime-note">.*?</div>`).Find(page))
		note = regexp.MustCompile(`<[^>]*>`).ReplaceAllString(note, "")
		if !strings.Contains(note, tc.want) || strings.Contains(note, tc.not) {
			t.Errorf("%s: note %q, want it to say %q and not %q", tc.seed, note, tc.want, tc.not)
		}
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

// The headline links to sections of the About page, which must be there.
func TestHeadline_LinksToAboutSections(t *testing.T) {
	yr := 3
	page, err := RenderPage(ParseIndexTemplate, TemplateData{Name: "Test City", Forecasts: []ForecastExport{
		{ResourceType: "roads", BreakEvenBudget: 2, CurrentBudget: 1, TippingPointYear: &yr}}})
	if err != nil {
		t.Fatal(err)
	}
	headline := regexp.MustCompile(`(?s)id="solvency-headline".*?id="summary-none"`).Find(page)
	site, err := NewSite(&config.Config{}, []CityInfo{{Slug: "test-city", Name: "Test City"}}, SiteOptions{Assets: testAssets(t)})
	if err != nil {
		t.Fatal(err)
	}
	about, err := site.SitePage(SitePages[slices.IndexFunc(SitePages, func(p SitePage) bool { return p.Path() == "about/" })])
	if err != nil {
		t.Fatal(err)
	}
	links := regexp.MustCompile(`href="[^"]*#([^"]+)"`).FindAllSubmatch(headline, -1)
	if len(links) != 2 {
		t.Fatalf("the headline has %d links to a section, want the tipping point and the forecast", len(links))
	}
	for _, l := range links {
		if !strings.Contains(string(about), `id="`+string(l[1])+`"`) {
			t.Errorf("no section %q on the About page", l[1])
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
