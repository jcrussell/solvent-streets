package export

import "github.com/jcrussell/solvent-streets/internal/config"

// CitationJSON is where a cited figure comes from (config.Citation).
type CitationJSON struct {
	Source   string `json:"source"`
	URL      string `json:"url"`
	Accessed string `json:"accessed,omitempty"`
}

func newCitationJSON(c config.Citation) CitationJSON {
	return CitationJSON{Source: c.Source, URL: c.URL, Accessed: c.Accessed}
}

// FundingJSON is what a city's current_budget covers and where it comes from
// (config.Funding), with the grade that says how far it can be compared.
type FundingJSON struct {
	Grade    config.BudgetGrade `json:"grade"`
	Scope    string             `json:"scope"`
	OneOff   bool               `json:"one_off,omitempty"`
	Partial  bool               `json:"partial,omitempty"`
	Reported bool               `json:"reported,omitempty"`
	// Caveat is config.Funding.Caveat.
	Caveat string            `json:"caveat,omitempty"`
	Years  []int             `json:"years,omitempty"`
	Lines  []FundingLineJSON `json:"lines"`
}

// FundingLineJSON is one cited figure, in dollars a year.
type FundingLineJSON struct {
	Amount float64 `json:"amount"`
	CitationJSON
}

// Money is the amount as the site's pages show it.
func (l FundingLineJSON) Money() string { return formatMoney(l.Amount) }

func newFundingJSON(f *config.Funding) *FundingJSON {
	if f == nil {
		return nil
	}
	out := &FundingJSON{Grade: f.Grade(), Scope: f.Scope, OneOff: f.OneOff, Partial: f.Partial, Reported: f.Reported, Caveat: f.Caveat(), Years: f.Years}
	for _, l := range f.Lines {
		out.Lines = append(out.Lines, FundingLineJSON{Amount: l.Amount, CitationJSON: newCitationJSON(l.Citation())})
	}
	return out
}
