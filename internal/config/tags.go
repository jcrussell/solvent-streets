package config

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"
)

// DefaultTagDimension is the dimension a tag with no "dimension:" prefix
// belongs to. Every tag that existed before dimensions were introduced is a
// plain label ("Bay Area", "Top 50"), so they all land here and configs written
// against the flat scheme keep working unchanged.
const DefaultTagDimension = "group"

// StateTagDimension is the dimension of the per-city state tag derived from
// the ", XX" suffix of the city name (see CityConfig.EffectiveTags). An
// explicit "state:XX" tag in the config takes precedence over the derivation.
const StateTagDimension = "state"

// SizeTagDimension is the dimension of the per-city population band the
// exporter derives from the city's census population (SizeTagValue), so cities of
// a size can be compared with each other. An explicit "size:..." tag in the
// config takes precedence over the derivation.
const SizeTagDimension = "size"

// The dimensions that say how good a city's data is, each derived at export
// unless the config names one: where the starting PCI comes from, what kind of
// budget is on file, whether the city publishes an upkeep cost of its own, and
// whether its street widths were measured. A label
// makes sense on its own, since the site shows it as a pill with no heading.
const (
	ConditionTagDimension = "condition"
	BudgetTagDimension    = "budget"
	PublishedTagDimension = "published"
	WidthsTagDimension    = "widths"

	ConditionCited   = "Cited PCI"
	ConditionAssumed = "Assumed PCI"

	BudgetCity     = "City budget"
	BudgetPartial  = "Partial budget"
	BudgetReported = "Reported spending"
	BudgetNone     = "No budget"

	PublishedCost = "Published cost"
	PublishedNone = "No published cost on file"

	WidthsMeasured  = "Measured widths"
	WidthsEstimated = "Estimated widths"
)

// sizeBand is one population band of the size dimension.
type sizeBand struct {
	below float64
	label string
}

// sizeBands are SizeTagValue's population bands, smallest first: each holds the
// cities below its upper bound and at or above the previous one's.
var sizeBands = []sizeBand{
	{25_000, "Under 25k"},
	{100_000, "25k–100k"},
	{500_000, "100k–500k"},
	{math.Inf(1), "500k+"},
}

// tagValueOrder lists the derived values of each dimension the filters show in
// an order of their own: sizes smallest first, data best first.
var tagValueOrder = map[string][]string{
	SizeTagDimension: func() []string {
		out := make([]string, 0, len(sizeBands))
		for _, b := range sizeBands {
			out = append(out, b.label)
		}
		return out
	}(),
	ConditionTagDimension: {ConditionCited, ConditionAssumed},
	BudgetTagDimension:    {BudgetCity, BudgetPartial, BudgetReported, BudgetNone},
	PublishedTagDimension: {PublishedCost, PublishedNone},
	WidthsTagDimension:    {WidthsMeasured, WidthsEstimated},
}

// DataTag says what a data-quality tag means.
type DataTag struct {
	// Note is a sentence without its period.
	Note string
	// Weak marks one that makes the city's figures less certain.
	Weak bool
}

var dataTags = map[string]DataTag{
	ConditionCited:   {Note: "The starting condition is a figure given for this city, usually from its published pavement survey"},
	ConditionAssumed: {Note: "No pavement survey is cited, so the forecast starts at the default PCI", Weak: true},
	BudgetCity:       {Note: "The budget is a yearly figure given for this city, usually from its own published budget"},
	BudgetPartial:    {Note: "The cited budget is one project or one part of the pavement program, so the city may spend more", Weak: true},
	BudgetReported:   {Note: "No budget was found, so this is the average the city reported spending on its streets, which can be far from what it budgets", Weak: true},
	BudgetNone:       {Note: "No street budget is on file, so the city has no score", Weak: true},
	PublishedCost:    {Note: "The city has published what it would cost to keep its streets’ average condition level"},
	PublishedNone:    {Note: "No upkeep cost published by the city is on file to set beside our estimate", Weak: true},
	WidthsMeasured:   {Note: "Street widths were measured from aerial imagery"},
	WidthsEstimated:  {Note: "No street here has been measured, so the road area is an estimate from other cities’ averages and map tags", Weak: true},
}

// DataTagFor is what the derived value of a data-quality dimension means;
// zero for any other tag.
func DataTagFor(dim, value string) DataTag {
	if slices.Contains(dataTagDimensions, dim) {
		return dataTags[value]
	}
	return DataTag{}
}

// dataTagDimensions are the data-quality dimensions in the order the site
// lists them, after every dimension that describes the city itself.
var dataTagDimensions = []string{ConditionTagDimension, BudgetTagDimension, PublishedTagDimension, WidthsTagDimension}

// CompareTagDimensions orders dimensions for the site: the default dimension,
// then the others by name, then the data-quality ones in their own order.
func CompareTagDimensions(a, b string) int {
	rank := func(d string) int {
		if d == DefaultTagDimension {
			return -1
		}
		return slices.Index(dataTagDimensions, d) + 1
	}
	return cmp.Or(cmp.Compare(rank(a), rank(b)), strings.Compare(a, b))
}

// TagValueRank is where value comes among dim's derived values
// (tagValueOrder). A value that is not one of them (an explicit config tag)
// ranks after them all, and every value of any other dimension ranks alike.
func TagValueRank(dim, value string) int {
	order := tagValueOrder[dim]
	if i := slices.Index(order, value); i >= 0 {
		return i
	}
	return len(order)
}

// WithDerivedTag returns tags with "dim:value" added, or tags itself when value
// is empty or a tag in dim is there already: what the config says wins over
// what the exporter derives. It never writes to tags's backing array.
func WithDerivedTag(tags []string, dim, value string) []string {
	if value == "" || slices.ContainsFunc(tags, func(t string) bool {
		d, _ := ParseTag(t)
		return d == dim
	}) {
		return tags
	}
	return append(slices.Clone(tags), dim+":"+value)
}

// ConditionTagValue is the condition value of a city whose resolved
// initial_pci comes from kind (Config.InitialPCISource).
func ConditionTagValue(kind SourceKind) string {
	if kind == SourceDefault {
		return ConditionAssumed
	}
	return ConditionCited
}

// BudgetTagValue is the budget value of a city forecast under fc.
func BudgetTagValue(fc *ForecastConfig) string {
	return BudgetValue(fc.CurrentBudget, fc.Funding.Grade(), fc.Funding != nil && fc.Funding.Reported)
}

// BudgetValue is the budget value of a city with a budget of that many
// dollars a year, its Funding's grade, and whether it is reported spending.
func BudgetValue(budget float64, grade BudgetGrade, reported bool) string {
	switch {
	case budget <= 0:
		return BudgetNone
	case grade == BudgetGradeC:
		return BudgetPartial
	case reported:
		return BudgetReported
	}
	return BudgetCity
}

// PublishedTagValue is the published cost value of a city forecast under fc.
func PublishedTagValue(fc *ForecastConfig) string {
	if fc.HoldPCIBudget > 0 {
		return PublishedCost
	}
	return PublishedNone
}

// SizeTagValue is the size value for a city of population residents: its band
// in sizeBands, or "" for a city with no census population.
func SizeTagValue(population float64) string {
	if !(population > 0) {
		return ""
	}
	for _, b := range sizeBands {
		if population < b.below {
			return b.label
		}
	}
	return ""
}

// tagDimRe is the shape a dimension name must have. Lowercase so "state:CA"
// and "State:CA" cannot silently become two dimensions, and no spaces so a
// legacy label that happens to contain a colon ("Metro: Boston") is rejected
// with a pointer to the fix rather than mis-parsed as a dimension.
var tagDimRe = regexp.MustCompile(`^[a-z][a-z0-9_-]*$`)

// stateSuffixRe matches the ", XX" two-letter postal suffix that every US city
// name in the shipped examples carries ("Livermore, CA", "Washington, DC").
var stateSuffixRe = regexp.MustCompile(`, ([A-Z]{2})$`)

// usPostalCodes is every code StateFromName accepts: the 50 states, DC and
// the inhabited territories. Any other ", XX" suffix ("Toronto, ON") is not a
// US state and derives no tag.
var usPostalCodes = func() map[string]bool {
	m := make(map[string]bool)
	for c := range strings.FieldsSeq(`
		AL AK AZ AR CA CO CT DE FL GA HI ID IL IN IA KS KY LA ME MD
		MA MI MN MS MO MT NE NV NH NJ NM NY NC ND OH OK OR PA RI SC
		SD TN TX UT VT VA WA WV WI WY
		DC PR GU VI AS MP`) {
		m[c] = true
	}
	return m
}()

// ParseTag splits a tag into its dimension and value. The split is on the
// FIRST colon only, so a value may itself contain colons. A tag with no colon
// belongs to DefaultTagDimension and is returned whole as the value.
func ParseTag(tag string) (dim, value string) {
	dim, value, ok := strings.Cut(tag, ":")
	if !ok {
		return DefaultTagDimension, tag
	}
	return dim, value
}

// TagLabel is the display form of a tag: the value without its dimension
// prefix. "state:CA" renders as "CA"; a default-dimension tag is unchanged.
func TagLabel(tag string) string {
	_, value := ParseTag(tag)
	return value
}

// validateTag rejects a blank tag and a malformed "dimension:value" prefix. A
// blank tag groups the city under the exporter's "untagged" bucket rather than
// a named group — a silent mis-grouping; a malformed prefix would either create
// a stray dimension or be mis-read as a plain label, so both fail loudly here
// at the config boundary.
func validateTag(tag string) error {
	if strings.TrimSpace(tag) == "" {
		return errors.New("is empty; remove it or give it a label")
	}
	if !strings.ContainsRune(tag, ':') {
		return nil
	}
	dim, value := ParseTag(tag)
	if !tagDimRe.MatchString(dim) {
		return fmt.Errorf("%q has dimension %q, which must match %s (e.g. \"state:CA\", \"metro:Bay Area\")",
			tag, dim, tagDimRe.String())
	}
	if strings.TrimSpace(value) == "" {
		return fmt.Errorf("%q has no value after the %q: dimension", tag, dim)
	}
	return nil
}

// StateFromName extracts the two-letter postal state from a ", XX" suffix on a
// city name. Returns false when the name has no such suffix or XX is not a US
// postal code (see usPostalCodes).
func StateFromName(name string) (string, bool) {
	m := stateSuffixRe.FindStringSubmatch(strings.TrimSpace(name))
	if m == nil || !usPostalCodes[m[1]] {
		return "", false
	}
	return m[1], true
}

// EffectiveTags returns the city's explicit Tags plus a derived
// "state:XX" tag when the name carries a ", XX" US postal suffix and no explicit tag in
// the state dimension is present. It is the single place the derivation lives;
// the exporter calls it when building CityInfo so cities.json, the inline
// PVMT_CONFIG payload, the selector groups and /api/cities all agree, while
// CityConfig.Tags itself stays a faithful copy of what the file says (config show,
// ResolvedTOML and the include merge are unaffected). The returned slice is
// never the receiver's own backing array when a tag is added; when nothing is
// added the receiver's slice is returned as-is and must not be mutated.
func (c *CityConfig) EffectiveTags() []string {
	st, _ := StateFromName(c.Name)
	return WithDerivedTag(c.Tags, StateTagDimension, st)
}
