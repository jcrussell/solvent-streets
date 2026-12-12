package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/jcrussell/solvent-streets/internal/forecast"
	"github.com/jcrussell/solvent-streets/internal/units"
	"github.com/jcrussell/solvent-streets/pkg/cmd/validate"
)

// cityFigures is what the generator reads for one city from a computed
// database: its city-maintained roads.
type cityFigures struct {
	// Area is the city-maintained road area in m² (paved_area, roads:city).
	Area float64
	// Cohorts are the city-maintained road classes and their areas in m²,
	// ordered by class.
	Cohorts []forecast.BacktestCohort
	// WidthBasis is how the city's road widths were arrived at
	// (export.WidthBasis): "full", "sample", "none" or "".
	WidthBasis string
}

// figures is the read figures by city slug.
type figures map[string]cityFigures

func (f figures) city(slug string) (cityFigures, error) {
	c, ok := f[slug]
	if !ok {
		return cityFigures{}, fmt.Errorf("no figures read for %q", slug)
	}
	return c, nil
}

// areaCity is one row of validation.md §1: a city and the "Total Lane Miles"
// MTC's 2024 PCI table gives it (validation.md source 2). The lane-miles are
// published figures, so they live here rather than in the database.
type areaCity struct {
	Slug      string
	LaneMiles float64
}

// areaCities are the §1 cities. The table orders them by implied width.
var areaCities = []areaCity{
	{"oakland-ca", 2052},
	{"berkeley-ca", 450},
	{"fremont-ca", 1095},
	{"hayward-ca", 681},
	{"livermore-ca", 734},
	{"san-leandro-ca", 394},
	{"pleasanton-ca", 520},
	{"dublin-ca", 350},
}

const (
	feetPerMile = 5280
	// travelLaneFt is the travel lane §1 compares the implied width with.
	travelLaneFt = 12
	// berkeleyPublishedAreaSqM is Berkeley's published curb-to-curb area,
	// about 3.3M m² (validation.md source 6), which §1 and §6 compare with.
	berkeleyPublishedAreaSqM = 3.3e6
)

// The regions of docs/validation.md the generator owns.
const (
	regionPavementArea     = "pavement-area"
	regionBudgetedBacktest = "budgeted-backtest"
)

// beginMarker and endMarker delimit a generated region of a Markdown page.
// They are HTML comments, which the rendered page does not show.
func beginMarker(name string) string {
	return "<!-- BEGIN GENERATED " + name + " (make validation-figures) -->"
}

func endMarker(name string) string { return "<!-- END GENERATED " + name + " -->" }

// replaceRegion returns doc with the lines between name's begin and end
// markers replaced by body, set off by a blank line on each side. Each marker
// must stand on a line of its own, once, begin before end.
func replaceRegion(doc []byte, name, body string) ([]byte, error) {
	lines := strings.SplitAfter(string(doc), "\n")
	find := func(marker string) (int, error) {
		at := -1
		for i, l := range lines {
			if strings.TrimRight(l, "\r\n") != marker {
				continue
			}
			if at >= 0 {
				return 0, fmt.Errorf("region %q: marker %q appears twice", name, marker)
			}
			at = i
		}
		if at < 0 {
			return 0, fmt.Errorf("region %q: no line %q", name, marker)
		}
		return at, nil
	}
	begin, err := find(beginMarker(name))
	if err != nil {
		return nil, err
	}
	end, err := find(endMarker(name))
	if err != nil {
		return nil, err
	}
	if end < begin {
		return nil, fmt.Errorf("region %q: end marker before begin marker", name)
	}
	var out strings.Builder
	for _, l := range lines[:begin+1] {
		out.WriteString(l)
	}
	out.WriteString("\n" + strings.TrimSpace(body) + "\n\n")
	for _, l := range lines[end:] {
		out.WriteString(l)
	}
	return []byte(out.String()), nil
}

// marshalJSON encodes v as its committed file does: indented by indent, with
// no HTML escaping and a final newline.
func marshalJSON(v any, indent string) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", indent)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// commentKey is the key a committed file's prose comment sits under. It is
// no field of the parsed types (JSON keys are snake_case, docs/json.md), so
// it is carried over from the file as it is.
const commentKey = "_comment"

// marshalWithComment is marshalJSON of v, an object, with orig's commentKey,
// when it has one, as the first key, so a regenerated file keeps its comment.
func marshalWithComment(orig []byte, v any, indent string) ([]byte, error) {
	body, err := marshalJSON(v, indent)
	if err != nil {
		return nil, err
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(orig, &top); err != nil {
		return nil, err
	}
	comment, ok := top[commentKey]
	if !ok {
		return body, nil
	}
	var compact, indented bytes.Buffer
	if err := json.Compact(&compact, comment); err != nil {
		return nil, err
	}
	if err := json.Indent(&indented, compact.Bytes(), indent, indent); err != nil {
		return nil, err
	}
	rest, ok := bytes.CutPrefix(body, []byte("{\n"))
	if !ok {
		return nil, errors.New("not a JSON object")
	}
	var out bytes.Buffer
	fmt.Fprintf(&out, "{\n%s%q: %s,\n", indent, commentKey, indented.Bytes())
	out.Write(rest)
	return out.Bytes(), nil
}

// updateReference returns pkg/cmd/validate/reference.json with each city's
// paved_area_sqm set to its city-maintained road area, rounded to the m².
// Every other field is published and kept as it is.
func updateReference(raw []byte, figs figures) ([]byte, validate.Reference, error) {
	ref, err := parseReference(raw)
	if err != nil {
		return nil, ref, fmt.Errorf("parse reference.json: %w", err)
	}
	for i, c := range ref.Cities {
		f, err := figs.city(c.Slug)
		if err != nil {
			return nil, ref, err
		}
		ref.Cities[i].PavedAreaSqM = math.Round(f.Area)
	}
	out, err := marshalWithComment(raw, ref, "  ")
	return out, ref, err
}

// updateBacktest returns the budgeted backtest fixture with each city's
// cohorts set to its city-maintained road classes, areas rounded to the m².
// Every other field is published and kept as it is.
func updateBacktest(raw []byte, figs figures) ([]byte, forecast.BudgetedBacktest, error) {
	bt, err := parseBacktest(raw)
	if err != nil {
		return nil, bt, fmt.Errorf("parse backtest fixture: %w", err)
	}
	for i, c := range bt.Cities {
		f, err := figs.city(c.Slug)
		if err != nil {
			return nil, bt, err
		}
		if len(f.Cohorts) == 0 {
			return nil, bt, fmt.Errorf("%s: no city-maintained road classes", c.Slug)
		}
		cohorts := make([]forecast.BacktestCohort, len(f.Cohorts))
		for j, k := range f.Cohorts {
			cohorts[j] = forecast.BacktestCohort{Classification: k.Classification, Area: math.Round(k.Area)}
		}
		bt.Cities[i].Cohorts = cohorts
	}
	out, err := marshalWithComment(raw, bt, " ")
	return out, bt, err
}

// areaRow is one row of the §1 table, before formatting.
type areaRow struct {
	name, measured string
	areaSqFt       float64
	laneMiles      float64
	ftPerLaneMile  float64
}

// areaTable renders the §1 table: each city's tool area against its MTC
// lane-miles, ordered by implied width, narrowest first. It also returns the
// range of the "vs 12-ft travel lane" column, which the prose quotes.
func areaTable(figs figures) (string, [2]float64, error) {
	rows := make([]areaRow, 0, len(areaCities))
	for _, c := range areaCities {
		f, err := figs.city(c.Slug)
		if err != nil {
			return "", [2]float64{}, err
		}
		sqft := units.SqMToSqFt(f.Area)
		rows = append(rows, areaRow{
			name:          displayName(c.Slug),
			measured:      measuredLabel(f.WidthBasis),
			areaSqFt:      sqft,
			laneMiles:     c.LaneMiles,
			ftPerLaneMile: sqft / (c.LaneMiles * feetPerMile),
		})
	}
	slices.SortStableFunc(rows, func(a, b areaRow) int {
		if c := cmpRounded(a.ftPerLaneMile, b.ftPerLaneMile, 1); c != 0 {
			return c
		}
		return strings.Compare(a.name, b.name)
	})
	var b strings.Builder
	b.WriteString("| City | Tool area | MTC lane-mi | Implied ft/lane-mi | vs 12-ft travel lane | Streets measured |\n")
	b.WriteString("|---|---|---|---|---|---|\n")
	span := [2]float64{math.Inf(1), math.Inf(-1)}
	for _, r := range rows {
		ratio := r.ftPerLaneMile / travelLaneFt
		span[0], span[1] = min(span[0], ratio), max(span[1], ratio)
		fmt.Fprintf(&b, "| %s | %.1fM sf | %s | %.1f | %.2f× | %s |\n",
			r.name, r.areaSqFt/1e6, thousands(r.laneMiles), r.ftPerLaneMile, ratio, r.measured)
	}
	return b.String(), span, nil
}

// cmpRounded compares a and b as they print to places decimals, so the
// table's order follows the figures a reader sees.
func cmpRounded(a, b float64, places int) int {
	p := math.Pow10(places)
	ra, rb := math.Round(a*p), math.Round(b*p)
	switch {
	case ra < rb:
		return -1
	case ra > rb:
		return 1
	}
	return 0
}

// measuredLabel is the §1 "Streets measured" cell for a width basis.
func measuredLabel(basis string) string {
	switch basis {
	case "full":
		return "every street"
	case "sample":
		return "sample"
	case "none":
		return "none"
	}
	return "—"
}

// thousands formats a whole number with comma separators: 2052 -> "2,052".
func thousands(v float64) string {
	s := strconv.FormatInt(int64(math.Round(v)), 10)
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	var b strings.Builder
	for i, r := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	if neg {
		return "-" + b.String()
	}
	return b.String()
}

// backtestResult is the budgeted backtest run over its fixture.
type backtestResult struct {
	table      string
	rmse, bias float64
}

// backtestTable runs each fixture city as TestBacktest_BudgetedFiveYears does
// (forecast.BacktestCity.Run) and renders the "Budgeted backtest" table in
// fixture order, with its RMSE line.
func backtestTable(bt forecast.BudgetedBacktest) (backtestResult, error) {
	if len(bt.Cities) == 0 {
		return backtestResult{}, errors.New("backtest fixture has no cities")
	}
	var b strings.Builder
	b.WriteString("| City | Budget | PCI 2019 | Predicted 2024 | Audited 2024 | Residual |\n")
	b.WriteString("|---|---|---|---|---|---|\n")
	var sse, bias float64
	for _, c := range bt.Cities {
		got, _ := c.Run()
		resid := got - c.PCI2024
		sse += resid * resid
		bias += resid
		fmt.Fprintf(&b, "| %s | %s | %.0f | %.1f | %.0f | %s |\n",
			displayName(c.Slug), budgetLabel(c.CurrentBudget), c.PCI2019, got, c.PCI2024, signed(resid, 1))
	}
	n := float64(len(bt.Cities))
	res := backtestResult{rmse: math.Sqrt(sse / n), bias: bias / n}
	fmt.Fprintf(&b, "\nRMSE %.1f PCI.\n", res.rmse)
	res.table = b.String()
	return res, nil
}

// budgetLabel formats a budget in millions to three significant figures,
// keeping at least one decimal: $60.0M, $10.1M, $4.85M, $4.8M.
func budgetLabel(v float64) string {
	s := strconv.FormatFloat(v/1e6, 'g', 3, 64)
	if !strings.Contains(s, ".") {
		s += ".0"
	}
	return "$" + s + "M"
}

// signed formats v to places decimals with an explicit sign, using the
// typographic minus the page uses; a value that rounds to zero has no sign.
func signed(v float64, places int) string {
	s := strconv.FormatFloat(math.Abs(v), 'f', places, 64)
	if r, _ := strconv.ParseFloat(s, 64); r == 0 {
		return s
	}
	if v < 0 {
		return "−" + s
	}
	return "+" + s
}

// displayName is a city's name for the page from its slug: "san-leandro-ca"
// -> "San Leandro".
func displayName(slug string) string {
	words := strings.Split(slug, "-")
	if len(words) > 1 {
		words = words[:len(words)-1] // the state
	}
	for i, w := range words {
		if w != "" {
			words[i] = strings.ToUpper(w[:1]) + w[1:]
		}
	}
	return strings.Join(words, " ")
}
