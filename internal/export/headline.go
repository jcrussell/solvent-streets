package export

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jcrussell/solvent-streets/internal/config"
	"github.com/jcrussell/solvent-streets/internal/forecast"
	"github.com/jcrussell/solvent-streets/internal/resource"
)

// Headline is what a city's page opens with: whether its street budget holds
// its streets steady. It states the city as its data has it, so it is written
// here, once, and no control on the page changes it.
type Headline struct {
	City string
	// Lead is the claim, its figure set apart.
	Lead Phrase
	// Detail is the dollars behind it.
	Detail string
	// Tipping is when the backlog passes a full repair cycle at that budget;
	// nil when it does not within the forecast, or there is no budget.
	Tipping *TippingPoint
	// HasBudget reports whether a street budget is on file for the city.
	HasBudget bool
	// Description is the claim as a link preview shows it, with nothing
	// around to say it is an estimate.
	Description string
	// CostMultiplier is the factor the city's dollars carry over the
	// calibrated default ("1.5"), "" at that default.
	CostMultiplier string
	// OwnCosts reports that the city's repair prices or treatment cycle are
	// not the defaults, which are what other cities' figures were checked
	// against.
	OwnCosts bool
	// CitedCost reports that the cost of holding the streets steady is the
	// city's own published one (ForecastExport.ModeledBreakEvenBudget); Notes
	// then say where it is from.
	CitedCost bool
	// BudgetGrowth is how the city's street budget is taken to grow beside
	// repair prices: "grows 1 point a year slower than repair prices".
	BudgetGrowth string
	// PriceGap is the size of the difference ("1 point"), "" when the budget
	// keeps pace.
	PriceGap string
	// DefaultPriceGap reports that PriceGap is the default.
	DefaultPriceGap bool
	// Notes say how sure the city's own figures are, one for each the
	// headline rests on.
	Notes []DataNote
}

// DataNote says where one of a city's figures comes from.
type DataNote struct {
	// Label is the value of the data-quality tag it explains, so the note and
	// the tag read alike ("Reported spending").
	Label string
	// DataTag's Note is "" where More and a source say it better.
	config.DataTag
	// More is what else is known of this city's figure, in sentences.
	More    string
	Sources []FundingLineJSON
}

// Phrase is a sentence around one figure, Num, which may be "".
type Phrase struct{ Before, Num, After string }

// TippingPoint is the year a city falls a full round of repairs behind: the
// work it puts off costs as much as a treatment cycle's at year 1's need.
type TippingPoint struct {
	Year int
	// AtLeast marks a budget that is a lower bound: the city may spend more
	// and get there later.
	AtLeast bool
}

// Headline is the page's Headline, nil for a city with no forecast.
func (d TemplateData) Headline() *Headline {
	i := slices.IndexFunc(d.Forecasts, func(fe ForecastExport) bool { return fe.ResourceType == string(resource.TypeRoads) })
	if i < 0 || d.Forecasts[i].BreakEvenBudget <= 0 {
		return nil
	}
	h := newHeadline(d.Name, d.Forecasts[i])
	if yr := d.Forecasts[i].TippingPointYear; h.HasBudget && yr != nil {
		h.Tipping = &TippingPoint{
			Year:    forecastYearOne(d.SnapshotDate) + *yr - 1,
			AtLeast: d.Forecasts[i].Funding.isLowerBound(),
		}
	}
	seed := d.seed()
	h.OwnCosts = seed.TreatmentCycleYears > 0 && seed.TreatmentCycleYears != forecast.DefaultTreatmentCycleYears ||
		len(seed.CostTiers) > 0 && !slices.Equal(seed.CostTiers, forecast.DefaultCostTiers)
	if m := seed.CostMultiplier; m > 1 {
		h.CostMultiplier = strings.TrimSuffix(strconv.FormatFloat(m, 'f', 2, 64), "0")
	}
	h.PriceGap, h.BudgetGrowth = priceGapText(seed.ExcessInflation)
	h.DefaultPriceGap = seed.ExcessInflation == config.DefaultExcessInflation
	h.CitedCost = d.Forecasts[i].ModeledBreakEvenBudget > 0
	h.Notes = d.dataNotes(d.Forecasts[i])
	return &h
}

// priceGapText is Headline's PriceGap and BudgetGrowth for an excess_inflation
// of e. A gap too small to show, under a hundredth of a point, is none.
func priceGapText(e float64) (gap, growth string) {
	points := math.Round(1e4*math.Abs(e)) / 100
	if points == 0 {
		return "", "keeps pace with repair prices"
	}
	gap = strconv.FormatFloat(points, 'f', -1, 64) + " points"
	if points == 1 {
		gap = "1 point"
	}
	if e < 0 {
		return gap, "grows " + gap + " a year faster than repair prices"
	}
	return gap, "grows " + gap + " a year slower than repair prices"
}

// dataNotes are the Headline's Notes for the roads forecast fe.
func (d TemplateData) dataNotes(fe ForecastExport) []DataNote {
	notes := []DataNote{budgetNote(fe), conditionNote(fe, d.seed().InitialPCI)}
	if fe.HoldPCIBudget > 0 {
		notes = append([]DataNote{publishedCostNote(fe)}, notes...)
	}
	if d.Widths != nil {
		notes = append(notes, widthsNote(d.Widths))
	}
	return notes
}

func newDataNote(dim, value string) DataNote {
	return DataNote{Label: value, DataTag: config.DataTagFor(dim, value)}
}

// cite adds what the figure came from. It takes the place of the tag's
// general account of such a figure, but not of what makes one weak.
func (n DataNote) cite(sources ...FundingLineJSON) DataNote {
	n.Sources = sources
	if len(sources) > 0 && !n.Weak {
		n.Note = ""
	}
	return n
}

func budgetNote(fe ForecastExport) DataNote {
	f := fe.Funding
	if f == nil {
		f = &FundingJSON{}
	}
	n := newDataNote(config.BudgetTagDimension, config.BudgetValue(fe.CurrentBudget, f.Grade, f.Reported)).cite(f.Lines...)
	if f.Caveat != "" {
		n.Note = "The budget is " + f.Caveat
	}
	if len(f.Years) > 0 {
		n.More = fmt.Sprintf("Fiscal %d.", f.Years[0])
		if last := f.Years[len(f.Years)-1]; last != f.Years[0] {
			n.More = fmt.Sprintf("Fiscal %d–%d.", f.Years[0], last)
		}
	}
	return n
}

func conditionNote(fe ForecastExport, initialPCI float64) DataNote {
	n := newDataNote(config.ConditionTagDimension, config.ConditionTagValue(fe.InitialPCISource))
	if initialPCI > 0 {
		n.More = "The forecast starts at " + strconv.FormatFloat(initialPCI, 'f', -1, 64) + "."
		if n.Weak {
			n.More = "The default is " + strconv.FormatFloat(initialPCI, 'f', -1, 64) + "."
		}
	}
	if fe.InitialPCICite != nil {
		n = n.cite(FundingLineJSON{CitationJSON: *fe.InitialPCICite})
	}
	return n
}

// publishedCostNote is the note on a city's own published upkeep cost: what it
// pays for, and whether it or the modeled cost is the one used.
func publishedCostNote(fe ForecastExport) DataNote {
	n := newDataNote(config.PublishedTagDimension, config.PublishedCost)
	n.More = "It is " + formatMoney(fe.HoldPCIBudget) + " a year"
	if fe.ModeledBreakEvenBudget > 0 {
		n.More += ", more than the " + formatMoney(fe.ModeledBreakEvenBudget) +
			" we estimate it takes to keep put-off repairs from piling up, so the city’s figure is used here."
	} else {
		n.More += ". Repairs usually still pile up at that level, so the cost used here is our higher estimate of what stops that."
	}
	if fe.HoldPCIBudgetCite != nil {
		n.Sources = []FundingLineJSON{{CitationJSON: *fe.HoldPCIBudgetCite}}
	}
	return n
}

func widthsNote(w *WidthsJSON) DataNote {
	value := config.WidthsEstimated
	if w.Measured {
		value = config.WidthsMeasured
	}
	n := newDataNote(config.WidthsTagDimension, value)
	if u := w.Uncertainty; u != nil {
		n.More = fmt.Sprintf("The total road area could be off by about %.0f%%.", 100*u.typicalError())
	}
	return n
}

// newHeadline is the headline of the city name from its roads forecast.
func newHeadline(name string, fe ForecastExport) Headline {
	budget, hold := fe.CurrentBudget, fe.BreakEvenBudget
	h := Headline{City: name, HasBudget: budget > 0}
	if !h.HasBudget {
		h.Lead = Phrase{"Holding " + name + "’s streets steady would take ", formatMoney(hold) + "/yr", "."}
		h.Detail = "No cited street budget for " + name + " is on file, so the share it funds isn’t shown."
		h.Description = "Holding " + name + "’s streets steady would take an estimated " + formatMoney(hold) + " a year."
		return h
	}
	atLeast, upTo := "", ""
	if fe.Funding.isLowerBound() {
		atLeast, upTo = "at least ", "up to "
	}
	if budget >= hold {
		h.Lead.Before = name + " fully funds its streets’ upkeep."
		h.Detail = fmt.Sprintf("It spends %s%s a year, at least the %s a year it takes to hold its streets steady.",
			atLeast, formatMoney(budget), formatMoney(hold))
		h.Description = fmt.Sprintf("%s spends %s%s a year on its streets, at least the estimated %s it takes to hold them steady.",
			name, atLeast, formatMoney(budget), formatMoney(hold))
	} else {
		share := fundedShare(budget, hold)
		h.Lead = Phrase{name + " funds " + atLeast, share, " of its streets’ upkeep."}
		h.Detail = fmt.Sprintf("It spends %s%s of the %s a year it takes to hold its streets steady: %s%s a year short.",
			atLeast, formatMoney(budget), formatMoney(hold), upTo, formatMoney(hold-budget))
		h.Description = fmt.Sprintf("%s funds %san estimated %s of its streets’ upkeep: %s of the %s a year it takes to hold them steady.",
			name, atLeast, share, formatMoney(budget), formatMoney(hold))
	}
	if budget > forecast.MaxScoredCoverage*hold {
		h.Lead = Phrase{Before: name + " has no Solvency Score."}
		h.Detail += fmt.Sprintf(" Not scored: the budget is over %d× the hold-steady cost, so the two likely cover different streets.",
			forecast.MaxScoredCoverage)
		h.Description = fmt.Sprintf("%s has no Solvency Score: the %s a year on file for its streets is over %d× the estimated cost of holding them steady, so the two likely cover different streets.",
			name, formatMoney(budget), forecast.MaxScoredCoverage)
	}
	return h
}

// isLowerBound reports whether the city may spend more on its streets than
// the budget on file: a grade C one is a single project or one line of the
// pavement program (config.Funding.Grade).
func (f *FundingJSON) isLowerBound() bool { return f != nil && f.Grade == config.BudgetGradeC }

// forecastYearOne is the calendar year of forecast year 1: that of the data's
// date, so the page names the same years whenever it is built.
func forecastYearOne(snapshotDate string) int {
	if t, err := time.Parse(time.DateOnly, snapshotDate); err == nil {
		return t.Year()
	}
	return time.Now().Year()
}

// fundedShare is the share of the hold-steady budget a smaller one covers, as
// a whole percent rounded down, so a city short of it never reads as fully
// funded.
func fundedShare(budget, hold float64) string {
	return strconv.Itoa(min(99, int(100*budget/hold))) + "%"
}

// moneyUnits are the scales formatMoney shows dollars at, largest first.
var moneyUnits = []moneyUnit{{1e12, "T", 2}, {1e9, "B", 2}, {1e6, "M", 1}, {1e3, "K", 1}, {1, "", 0}}

type moneyUnit struct {
	div      float64
	suffix   string
	decimals int
}

// formatMoney is a dollar amount of zero or more as the page's scripts show
// it (common.js fmtMoney): "$1.25B", "$12.3M", "$45.6K", "$789". One that
// would round up to 1000 of a unit is shown in the next: "$1.0M", never
// "$1000.0K".
func formatMoney(v float64) string {
	i := 0
	for i < len(moneyUnits)-1 && v < moneyUnits[i].div && len(moneyUnits[i+1].whole(v)) < 4 {
		i++
	}
	return "$" + moneyUnits[i].shown(v) + moneyUnits[i].suffix
}

// shown is v in the unit, at its decimals. A tie rounds up, as JavaScript's
// toFixed does, so 12.25 is "12.3".
func (u moneyUnit) shown(v float64) string {
	x := v / u.div
	twice := 2 * math.Pow10(u.decimals)
	if t := x * twice; math.Mod(t, 2) == 1 && math.FMA(x, twice, -t) == 0 {
		x = math.Nextafter(x, math.Inf(1))
	}
	return strconv.FormatFloat(x, 'f', u.decimals, 64)
}

// whole is the digits of shown before its point.
func (u moneyUnit) whole(v float64) string {
	digits, _, _ := strings.Cut(u.shown(v), ".")
	return digits
}
