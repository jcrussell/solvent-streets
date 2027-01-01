package config

import (
	"errors"
	"fmt"
	"math"
	"net/url"
	"slices"
	"strings"
	"time"
)

// Citation says where a figure comes from.
type Citation struct {
	// Source is what a reader is told: the document, its date, and how the
	// figure was read from it.
	Source string `toml:"source"`
	URL    string `toml:"url"`
	// Accessed is the day the source was read, as YYYY-MM-DD.
	Accessed string `toml:"accessed,omitempty"`
}

// The scopes a cited budget can have: what the source's own figure pays for.
const (
	BudgetScopePavement = "pavement" // street pavement: resurfacing, reconstruction, sealing, repair
	BudgetScopeStreets  = "streets"  // pavement bundled with sidewalks, curbs or other street work
	BudgetScopeHighways = "highways" // all road spending, with bridges, lighting, snow and the rest
)

var budgetScopes = []string{BudgetScopePavement, BudgetScopeStreets, BudgetScopeHighways}

// Funding describes a current_budget: what it covers, for which years,
// and the figures that add up to it. It decides how far the budget can be
// compared with another city's (Grade).
type Funding struct {
	Scope string `toml:"scope"`
	// OneOff marks a figure that is one project's or one year's estimate, not
	// a yearly program.
	OneOff bool `toml:"one_off,omitempty"`
	// Partial marks a figure for one line of a larger pavement program.
	Partial bool `toml:"partial,omitempty"`
	// Reported marks an average of what the city reported spending, from a
	// standard government report, rather than a budget it set.
	Reported bool `toml:"reported,omitempty"`
	// Years is the fiscal years the figure covers: one, or a first and last.
	Years []int `toml:"years,omitempty"`
	// Lines are the cited figures, in dollars a year, that sum to
	// current_budget.
	Lines []FundingLine `toml:"lines"`
}

// FundingLine is one cited figure of a budget. Source, URL and Accessed are
// Citation's.
type FundingLine struct {
	Amount   float64 `toml:"amount"` // dollars a year
	Source   string  `toml:"source"`
	URL      string  `toml:"url"`
	Accessed string  `toml:"accessed,omitempty"`
}

// Citation is l's source.
func (l FundingLine) Citation() Citation {
	return Citation{Source: l.Source, URL: l.URL, Accessed: l.Accessed}
}

// BudgetGrade says how far a budget can be compared with another city's.
type BudgetGrade string

const (
	// BudgetGradeA is a recurring budget for the whole pavement program.
	BudgetGradeA BudgetGrade = "A"
	// BudgetGradeB is a recurring figure broader than pavement, a pavement
	// share taken out of one, or reported spending rather than a budget.
	BudgetGradeB BudgetGrade = "B"
	// BudgetGradeC is a lower bound: one project or one line of the program.
	BudgetGradeC BudgetGrade = "C"
)

// Grade is d's grade, or "" for a budget that says nothing about itself.
func (d *Funding) Grade() BudgetGrade {
	switch {
	case d == nil:
		return ""
	case d.OneOff || d.Partial:
		return BudgetGradeC
	case d.Reported || d.Scope != BudgetScopePavement:
		return BudgetGradeB
	}
	return BudgetGradeA
}

// Caveat says what keeps d from being the city's budget for its whole
// pavement program, to follow "it is": "" when it is that, or when the
// config says nothing about it.
func (d *Funding) Caveat() string {
	switch {
	case d == nil:
		return ""
	case d.OneOff:
		return "one project’s or one year’s estimate, so the city may spend more"
	case d.Partial:
		return "one part of its pavement program, so the city may spend more"
	case d.Reported:
		return "what the city reported spending on its streets, not a budget it set, and the two can be far apart"
	case d.Scope == BudgetScopeStreets:
		return "drawn from a program that also pays for sidewalks and curbs"
	case d.Scope == BudgetScopeHighways:
		return "all road spending, more than pavement alone"
	}
	return ""
}

// fundingSumTolerance is how far, in dollars, a budget's lines may add up from
// current_budget: enough for cents, not for a mistyped digit.
const fundingSumTolerance = 1

func (d *Funding) validate(budget float64) error {
	if budget == 0 {
		return errors.New("funding describes current_budget, which is not set beside it")
	}
	if !slices.Contains(budgetScopes, d.Scope) {
		return fmt.Errorf("funding.scope %q must be one of %s", d.Scope, strings.Join(budgetScopes, ", "))
	}
	if err := validateFundingYears(d.Years); err != nil {
		return err
	}
	if len(d.Lines) == 0 {
		return errors.New("funding.lines needs at least one cited figure")
	}
	var sum float64
	for i, l := range d.Lines {
		where := fmt.Sprintf("funding.lines[%d]", i)
		if math.IsNaN(l.Amount) || math.IsInf(l.Amount, 0) || l.Amount <= 0 {
			return fmt.Errorf("%s.amount %v must be a positive number of dollars a year", where, l.Amount)
		}
		if err := l.Citation().validate(where); err != nil {
			return err
		}
		sum += l.Amount
	}
	if math.Abs(sum-budget) > fundingSumTolerance {
		return fmt.Errorf("funding.lines add up to %s, not current_budget %s", plainFloat(sum), plainFloat(budget))
	}
	return nil
}

func validateFundingYears(years []int) error {
	if len(years) > 2 {
		return fmt.Errorf("funding.years %v must be one fiscal year, or a first and last", years)
	}
	for _, y := range years {
		if y < 1990 || y > 2100 {
			return fmt.Errorf("funding.years: %d is not a fiscal year", y)
		}
	}
	if len(years) == 2 && years[0] > years[1] {
		return fmt.Errorf("funding.years %v must run from first to last", years)
	}
	return nil
}

// validateCite checks c as the source of the setting called figure: valid, and
// with no source for a figure that is unset. A nil c is no source.
func validateCite(c *Citation, figure string, unset bool) error {
	if c == nil {
		return nil
	}
	if unset {
		return fmt.Errorf("%s_cite describes %s, which is not set beside it", figure, figure)
	}
	return c.validate(figure + "_cite")
}

// validate checks c, naming it where in messages. The site links to URL, so
// only http and https are allowed.
func (c Citation) validate(where string) error {
	if strings.TrimSpace(c.Source) == "" {
		return fmt.Errorf("%s.source is required", where)
	}
	u, err := url.Parse(c.URL)
	if err != nil || (u.Scheme != schemeHTTPS && u.Scheme != schemeHTTP) || u.Host == "" {
		return fmt.Errorf("%s.url %q must be an http(s) URL", where, c.URL)
	}
	if c.Accessed != "" {
		if _, err := time.Parse(time.DateOnly, c.Accessed); err != nil {
			return fmt.Errorf("%s.accessed %q must be a date, YYYY-MM-DD", where, c.Accessed)
		}
	}
	return nil
}
