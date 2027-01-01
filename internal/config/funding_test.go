package config

import (
	"path/filepath"
	"strings"
	"testing"
)

const testLine = `{source = "FY2026 CIP", amount = %s, url = "https://example.com/cip", accessed = "2026-06-14"}`

func fundingTOML(budget, scope, extra string, amounts ...string) string {
	lines := make([]string, len(amounts))
	for i, a := range amounts {
		lines[i] = "  " + strings.Replace(testLine, "%s", a, 1)
	}
	s := "[[cities]]\nname = \"Reno, NV\"\noverpass = true\n"
	if budget != "" {
		s += "forecast.current_budget = " + budget + "\n"
	}
	return s + "forecast.funding.scope = \"" + scope + "\"\n" + extra +
		"forecast.funding.lines = [\n" + strings.Join(lines, ",\n") + ",\n]\n"
}

func TestFunding_Grade(t *testing.T) {
	for name, tc := range map[string]struct {
		scope, extra string
		want         BudgetGrade
		caveat       string // in Caveat, "" for none
	}{
		"whole program":     {"pavement", "forecast.funding.years = [2024, 2027]\n", BudgetGradeA, ""},
		"bundles sidewalks": {"streets", "", BudgetGradeB, "sidewalks and curbs"},
		"all road spending": {"highways", "", BudgetGradeB, "more than pavement alone"},
		"reported spending": {"pavement", "forecast.funding.reported = true\n", BudgetGradeB, "reported spending"},
		"one project":       {"pavement", "forecast.funding.one_off = true\n", BudgetGradeC, "one project’s"},
		"one line":          {"pavement", "forecast.funding.partial = true\n", BudgetGradeC, "one part of its"},
		"broad and one-off": {"streets", "forecast.funding.one_off = true\n", BudgetGradeC, "one project’s"},
	} {
		t.Run(name, func(t *testing.T) {
			cfg, city := loadCity(t, writeTOML(t, t.TempDir(), "pvmt.toml", fundingTOML("4800000", tc.scope, tc.extra, "4000000", "800000")), "reno-nv")
			fc := cfg.ResolvedForecast(city)
			if got := fc.Funding.Grade(); got != tc.want {
				t.Errorf("grade = %q, want %q", got, tc.want)
			}
			if got := fc.Funding.Caveat(); (got == "") != (tc.caveat == "") || !strings.Contains(got, tc.caveat) {
				t.Errorf("caveat = %q, want one saying %q", got, tc.caveat)
			}
			if len(fc.Funding.Lines) != 2 {
				t.Errorf("lines = %+v, want 2", fc.Funding.Lines)
			}
		})
	}
	if got := (*Funding)(nil).Grade(); got != "" {
		t.Errorf("an undescribed budget has grade %q, want none", got)
	}
}

func TestFunding_Refused(t *testing.T) {
	const pciOnly = "[[cities]]\nname = \"Reno, NV\"\noverpass = true\n"
	for name, tc := range map[string]struct{ toml, want string }{
		"no figure":       {fundingTOML("", "pavement", "", "5"), "current_budget, which is not set"},
		"unknown scope":   {fundingTOML("5", "roads", "", "5"), "funding.scope"},
		"no lines":        {fundingTOML("5", "pavement", ""), "funding.lines"},
		"wrong sum":       {fundingTOML("5000000", "pavement", "", "4000000", "800000"), "add up to 4800000, not current_budget 5000000"},
		"negative line":   {fundingTOML("5", "pavement", "", "10", "-5"), "funding.lines[1].amount"},
		"years reversed":  {fundingTOML("5", "pavement", "forecast.funding.years = [2027, 2024]\n", "5"), "first to last"},
		"year not a year": {fundingTOML("5", "pavement", "forecast.funding.years = [24]\n", "5"), "not a fiscal year"},
		"script URL":      {strings.Replace(fundingTOML("5", "pavement", "", "5"), "https://example.com/cip", "javascript:alert(1)", 1), "http(s) URL"},
		"bad date":        {strings.Replace(fundingTOML("5", "pavement", "", "5"), "2026-06-14", "June 2026", 1), "YYYY-MM-DD"},
		"no source":       {strings.Replace(fundingTOML("5", "pavement", "", "5"), "FY2026 CIP", " ", 1), "source is required"},
		"unknown key":     {fundingTOML("5", "pavement", "forecast.funding.oneoff = true\n", "5"), "one_off"},
		"cite without PCI": {pciOnly + `forecast.initial_pci_cite = {source = "s", url = "https://example.com"}` + "\n",
			"initial_pci, which is not set"},
		"cite without hold-PCI budget": {pciOnly + `forecast.hold_pci_budget_cite = {source = "s", url = "https://example.com"}` + "\n",
			"hold_pci_budget, which is not set"},
		"negative hold-PCI budget": {pciOnly + "forecast.hold_pci_budget = -5\n", "hold_pci_budget"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Load(writeTOML(t, t.TempDir(), "pvmt.toml", tc.toml))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want it to name %q", err, tc.want)
			}
		})
	}
}

// A source describes one figure, so no layer may pair a figure with another
// layer's source.
func TestCitations_FollowTheirFigure(t *testing.T) {
	const top = `
[forecast]
initial_pci = 60
initial_pci_cite = {source = "region", url = "https://example.com/region"}
hold_pci_budget = 8
hold_pci_budget_cite = {source = "region", url = "https://example.com/region"}
current_budget = 5
[forecast.funding]
scope = "pavement"
lines = [{source = "region", amount = 5, url = "https://example.com/region"}]
`
	const city = "[[cities]]\nname = \"Reno, NV\"\noverpass = true\n"
	const ownFigures = "forecast.initial_pci = 70\nforecast.hold_pci_budget = 7\nforecast.current_budget = 9\n"

	t.Run("city figure drops the top-level source", func(t *testing.T) {
		cfg, c := loadCity(t, writeTOML(t, t.TempDir(), "pvmt.toml", top+city+ownFigures), "reno-nv")
		if fc := cfg.ResolvedForecast(c); fc.InitialPCICite != nil || fc.Funding != nil || fc.HoldPCIBudget != 7 || fc.HoldPCIBudgetCite != nil {
			t.Errorf("forecast = %+v, want the city's uncited figures", fc)
		}
	})
	t.Run("env figure drops the source", func(t *testing.T) {
		t.Setenv(EnvForecastInitialPCI, "70")
		cfg, c := loadCity(t, writeTOML(t, t.TempDir(), "pvmt.toml", top+city), "reno-nv")
		if fc := cfg.ResolvedForecast(c); fc.InitialPCICite != nil || fc.Funding == nil {
			t.Errorf("cite = %+v, budget = %+v, want only the budget's", fc.InitialPCICite, fc.Funding)
		}
	})

	union := func(t *testing.T, first, second string) ForecastConfig {
		t.Helper()
		dir := t.TempDir()
		writeTOML(t, dir, "a/pvmt.toml", city+first)
		writeTOML(t, dir, "b/pvmt.toml", top+city+second)
		cfg, c := loadCity(t, writeTOML(t, dir, filepath.Join("all", "pvmt.toml"),
			"[[include]]\npath = \"../a/pvmt.toml\"\n[[include]]\npath = \"../b/pvmt.toml\"\n"), "reno-nv")
		return cfg.ResolvedForecast(c)
	}
	t.Run("include backfills both", func(t *testing.T) {
		if fc := union(t, "", ""); fc.CurrentBudget != 5 || fc.Funding == nil || fc.InitialPCICite == nil ||
			fc.HoldPCIBudget != 8 || fc.HoldPCIBudgetCite == nil {
			t.Errorf("forecast = %+v, want the second include's figures with their sources", fc)
		}
	})
	t.Run("include with another figure keeps its source out", func(t *testing.T) {
		if fc := union(t, ownFigures, ""); fc.CurrentBudget != 9 || fc.Funding != nil || fc.InitialPCICite != nil ||
			fc.HoldPCIBudget != 7 || fc.HoldPCIBudgetCite != nil {
			t.Errorf("forecast = %+v, want the first include's uncited figures", fc)
		}
	})
}
