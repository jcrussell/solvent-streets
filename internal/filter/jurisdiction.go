package filter

import (
	"regexp"
	"strings"

	"github.com/jcrussell/solvent-streets/internal/resource"
)

// Jurisdiction classifies road ownership/maintenance responsibility.
type Jurisdiction int

const (
	JurisdictionCity Jurisdiction = iota
	JurisdictionCounty
	JurisdictionState
	JurisdictionFederal
	// JurisdictionForeign is a road carrying another country's route
	// designation: a border city's bbox reaches across the line.
	JurisdictionForeign
	// JurisdictionPrivate is pavement its tags mark as not open to the
	// public (a driveway, a parking aisle, a gated street, a customer lot),
	// which no government maintains.
	JurisdictionPrivate
)

// Jurisdictions lists every bucket in display order, for callers that print or
// tabulate one column per bucket.
var Jurisdictions = []Jurisdiction{
	JurisdictionCity,
	JurisdictionCounty,
	JurisdictionState,
	JurisdictionFederal,
	JurisdictionForeign,
	JurisdictionPrivate,
}

// roadOwnerPrecedence orders the jurisdictions for pavement that two roads of
// the same class share: a government above the city before the city, and the
// city before a private owner. Between classes the higher class wins first
// (resource.RoadClassPrecedence).
var roadOwnerPrecedence = []Jurisdiction{
	JurisdictionFederal,
	JurisdictionState,
	JurisdictionCounty,
	JurisdictionForeign,
	JurisdictionCity,
	JurisdictionPrivate,
}

// RoadOwnerPrecedence returns the jurisdictions by their claim on pavement two
// roads of one class share, strongest first, by name (Jurisdiction.String),
// as resource.PartitionRoadAreas takes them. The roads compute and the
// combined pass split road area by it.
func RoadOwnerPrecedence() []string {
	out := make([]string, len(roadOwnerPrecedence))
	for i, j := range roadOwnerPrecedence {
		out[i] = j.String()
	}
	return out
}

func (j Jurisdiction) String() string {
	switch j {
	case JurisdictionCity:
		return "city"
	case JurisdictionCounty:
		return "county"
	case JurisdictionState:
		return "state"
	case JurisdictionFederal:
		return "federal"
	case JurisdictionForeign:
		return "foreign"
	case JurisdictionPrivate:
		return "private"
	default:
		return "unknown"
	}
}

// stateNameAlt is the regex alternation of every US state name (plus DC and
// the territories), shared by every rule that has to tell a state agency from
// a municipal one. It is a single source of truth so the two spellings of a
// transportation department cannot drift apart in which names they recognize:
// "<State> Transportation Department" and "<City> Department of
// Transportation" are both anchored on this list, not on a bare substring test.
const stateNameAlt = `alabama|alaska|arizona|arkansas|california|colorado|connecticut|delaware|` +
	`florida|georgia|hawaii|idaho|illinois|indiana|iowa|kansas|kentucky|louisiana|` +
	`maine|maryland|massachusetts|michigan|minnesota|mississippi|missouri|montana|` +
	`nebraska|nevada|new hampshire|new jersey|new mexico|new york|north carolina|` +
	`north dakota|ohio|oklahoma|oregon|pennsylvania|rhode island|south carolina|` +
	`south dakota|tennessee|texas|utah|vermont|west virginia|virginia|washington|` +
	`wisconsin|wyoming|district of columbia|puerto rico|guam|virgin islands|` +
	`american samoa|northern mariana islands`

var (
	// federalRefRe matches Interstate and US-highway refs in both the
	// spaced ("I 80", "US 101") and hyphenated ("I-80", "US-101") forms
	// that both appear in OSM. The trailing \d guards against matching
	// unrelated tokens that merely start with "I"/"US".
	//
	// "IH" is the Texas-style interstate prefix ("IH 35", "IH-10"). It is
	// listed before the bare "I" alternative for readability; RE2 tries all
	// alternatives, so "I" cannot shadow it either way. Without "IH" here
	// the ref falls through to statePostalRefRe and is classified State.
	//
	// NF / FR / FS are the National Forest and Forest Service road prefixes —
	// federally administered, not state maintained. They are matched here
	// rather than deny-listed in statePostalDeny because a deny entry routes
	// to City, the fallthrough bucket, which is further from the truth than
	// State would be. None of the three is a USPS state code, so
	// none can shadow a real state route. Measured against the ingested
	// corpus: NF 61 (Angeles NF, in the Los Angeles/Glendale/La Cañada
	// Flintridge bboxes), FR 2N72 / 3S04 / 333 (San Bernardino NF plus
	// El Paso, Albuquerque, Colorado Springs), FS 368 / 370 (Colorado
	// Springs — the same roads FR also tags).
	federalRefRe = regexp.MustCompile(`^(IH|I|US|NF|FR|FS)[ -]\d`)

	// federalWordRefRe is the spelled-out twin of federalRefRe, kept as a
	// sibling rather than folded into the alternation above because that
	// regex is already carrying six prefixes and three paragraphs of
	// justification. Mirrors the stateExplicitRefRe / stateWordRefRe split.
	// Without it "US Highway 12", "U.S. 40", "Interstate 90" and "US Route 66"
	// would match nothing and fall through to City.
	//
	// Measured: every one of these is ZERO in the corpus except a single
	// "US Route 1/9 Southbound" (New York NY), and that one is highway=trunk
	// so it is State without this rule -- this rule moves it State -> Federal and
	// takes nothing out of City. The whole arm is therefore inert-plus-one,
	// carried on domain knowledge like the CO RD arm below.
	//
	// Because it IS domain knowledge rather than measurement, the shape set
	// is enumerated completely: dotted and undotted US, the spelled and
	// abbreviated designators, "Interstate Highway", and a lettered
	// designator. A half-enumerated shape set is the trap countyRefRe's
	// comment describes -- a fourth shape springing later.
	//
	// The trailing \d is load-bearing the same way stateWordRefRe's is: it
	// keeps a way whose ref is the bare word "Interstate" or "US Highway"
	// out of the Federal bucket.
	//
	// It does not match "US HISTORIC 66": HISTORIC diverges from HIGHWAY at
	// the third character. Historic designations make no claim at all; see
	// refClaim.
	federalWordRefRe = regexp.MustCompile(
		`^(U\.?S\.?[ -](HIGHWAY|HWY|ROUTE|RTE)[ -]?|U\.S\.[ -]?|INTERSTATE([ -]HIGHWAY)?[ -])[A-Z]?\d`)

	// stateExplicitRefRe matches the unambiguous state-route conventions:
	// SR/SH (State Route / State Highway) and "Route N" / "State Route N".
	// These are never county or federal, so they can match directly.
	//
	// The optional [A-Z] before the number covers Florida's lettered state
	// roads -- "SR A1A" is 466 features in Jacksonville. Anchoring on a bare
	// \d would miss every one of them, and a state route that falls through this
	// ladder lands in City, billing FDOT arterial to the city.
	// The spelled STATE forms live here rather than in stateWordRefRe below,
	// which is LOOP|SPUR-shaped for a different reason. This regex carries
	// "STATE ROUTE", bare "ROUTE" and the HIGHWAY/HWY/ROAD/RD/RTE designators,
	// any of which would otherwise fall through the whole ladder into City.
	// Sharing this regex also inherits the [A-Z]?
	// lettered handling, so "State Highway A1A" works like "SR A1A".
	//
	// Measured: STATE HIGHWAY and STATE ROAD are ZERO in the corpus and
	// "State Hwy 391" is 3 features (Lakewood CO, highway=primary) -- the
	// only features this whole change moves out of City. The bare ROUTE arm
	// beside them is itself inert (^ROUTE is 0), so a rule carrying its
	// domain knowledge ahead of the corpus is the norm here, not an exception.
	//
	// "S.R." is the dotted spelling of SR, the state-side twin of the dotted
	// "U.S." in federalWordRefRe (2 features in Charlotte, "S.R. 1176").
	stateExplicitRefRe = regexp.MustCompile(
		`^(SR|S\.R\.|SH|STATE[ -](ROUTE|HIGHWAY|HWY|ROAD|RD|RTE)|ROUTE)[ -]?[A-Z]?\d`)

	// statePostalRefRe matches a generic two-letter postal-code state route
	// ("CA 84", "CO 2", "MA 9", "OR 99E", "OR-99E"). It is deliberately
	// applied AFTER federalRefRe (so US/I never reach it) and after the
	// county-ref check, and excludes the deny-listed prefixes below so it
	// cannot reclassify county routes ("CR 12") or business/federal forms.
	//
	// The [A-Z]{1,2} alternative covers the designators that are LETTERS
	// rather than digits: MoDOT's supplemental routes -- "MO W" (53
	// features), "MO V" (18), "MO C" (6), "MO D", "MO N", plus the doubled
	// "MO AA"/"MO FF" -- 81 of which land in City in Kansas City, MO.
	// Requiring a digit was the last thing keeping the lettered spellings of
	// a state route out, exactly as it was for CR/SR before f24871f.
	//
	// The ([^A-Z]|$) tail caps the designator at two letters, and it is
	// load-bearing. Histogramming every two-letter-then-letter ref not
	// already claimed by an earlier rule turns up exactly two things across
	// the corpus: the 81 Missouri supplementals, and Washington DC's
	// ref="DC GOVERNMENT" on one residential way. The latter is junk, and
	// routing a DC residential road out of City would be the wrong direction
	// besides -- DC the city IS the maintaining entity there.
	statePostalRefRe = regexp.MustCompile(`^([A-Z]{2})[ -](\d|[A-Z]{1,2}([^A-Z]|$))`)

	// singleLetterStateRefRe and singleLetterCountyRefRe carry the route
	// conventions that number with a SINGLE letter. statePostalRefRe requires
	// two, so without these rules every one of them would match nothing, fall
	// through the whole ladder and land in City -- 1648 features billing
	// state highway to the city.
	//
	// This is an explicit ALLOW LIST rather than a `^[A-Z][ -]\d` pattern, and
	// the distinction is the whole point. The complete set of single-letter
	// prefixes in the ingested corpus is I, M, N, K, L, S, C -- and "I" is
	// 65385 features of Interstate. A generic rule would swallow all of them,
	// business routes included ("I 70 BUS;US 40"); they would survive only
	// because federalRefRe runs earlier, which puts a large silent move one
	// reordering away. Enumerating the six leaves nothing to reorder.
	//
	// Measured over 8741198 road features, per prefix:
	//
	//	M  2355  Michigan (Detroit). "M 1" is Woodward Ave, MDOT;
	//	         also M 5, M 3, M 53, M 85, M 153.                  -> State
	//	N   456  Nebraska (Omaha). N-64, N-133, N-50.               -> State
	//	K    63  Kansas. "K-32" reaches the Kansas City, MO bbox.   -> State
	//	L    58  Nebraska link routes (Omaha). L-28K, L-28B, L-28H. -> State
	//	S    41  NCDOT secondary routes (Charlotte, "S-29-64") plus
	//	         Omaha's S-28J.                                     -> State
	//	C    22  Columbus, OH: C-138, C-288, C-36, C-28, C-501.
	//	         Franklin COUNTY roads, not state routes -- which is
	//	         why C is split out below.                          -> County
	//
	// Both separators are accepted for every prefix even though the corpus is
	// cleanly split (M spaced, the other five hyphenated). Pinning the
	// measured separator looks tighter and is worse: Michigan routes are
	// commonly tagged "M-5" in OSM and Detroit simply happens not to, so a
	// space-only M rule would silently miss MDOT the first time another
	// Michigan city is ingested. The trailing \d holds the line instead --
	// it is what keeps a street whose ref is its own name ("M Street") out of
	// the State bucket.
	//
	// The mandatory separator shadows nothing: SR, SS, SL, SH, MO, NF, LOOP,
	// CR, CH, CC, CTH and COUNTY all carry a letter in position 2.
	//
	// KNOWN LIMIT, measured and left alone. The trailing \d excludes a plain
	// street name but not an ORDINAL one: a ref of "N 1ST ST" would classify
	// State. It is not tightened, for two reasons. There is no such ref in the
	// corpus, and the control for that is E and W -- the two direction letters
	// with no route convention at all, which would carry any leaked street
	// names ("E 12TH ST") and have ZERO refs of this shape across all
	// 8,741,198 features. And the obvious tightening, anchoring the end of the
	// designator, breaks a real one: "M 1 N" is an actual Michigan ref that a
	// $-anchored pattern rejects. A trailing designator is genuinely open,
	// so leaving the rule permissive costs less than closing it wrongly.
	singleLetterStateRefRe = regexp.MustCompile(`^[MNKLS][ -]\d`)

	// singleLetterCountyRefRe is the County half of the allow list above; see
	// that comment for the measurement. It is kept out of countyRefRe because
	// that rule matches on the PREFIX ALONE with no designator shape,
	// and this one does require a digit: "C" is a single letter,
	// with far more ways to turn up on a road than "CR" has.
	singleLetterCountyRefRe = regexp.MustCompile(`^C[ -]\d`)

	// countyRefRe matches county-route refs. Each alternative must be checked
	// before the generic two-letter state match, which would otherwise swallow
	// it; none of them is a USPS state code, so none can shadow a real state
	// route.
	//
	//   CR — the near-universal OSM county-route prefix.
	//   CH — county highway. Documented as an IL/WI convention, but the
	//        ingested corpus finds it only in Lakewood, CO and Minneapolis, MN
	//        (CH 19/23/30/34/35/42/44/77/93/94, 172 features).
	//   CC — Clark County, NV. "CC 215" is the Bruce Woodbury Beltway
	//        (133 features, Las Vegas). Found by measuring.
	//        Currently INERT on the corpus: every CC 215 way is tagged
	//        highway=motorway, and ClassifyJurisdiction's motorway rule runs
	//        ahead of the ref checks, so those 133 resolve Federal -- arguably
	//        wrong for a county beltway, but that is the generic
	//        motorways-are-federal heuristic's call to revisit, not this
	//        rule's. The entry still earns its place for CC ways tagged
	//        anything else.
	//   TR — township road (OH/IN/MI/PA). A township is a sub-county civil
	//        division, so County is the nearest correct bucket of the four
	//        this type offers — NOT a claim that townships are county
	//        maintained. Unlike the other three this has ZERO occurrences in
	//        the ingested corpus (~400 cities); it is recorded here on domain
	//        knowledge alone. Close to harmless if wrong: see the note below
	//        on how little separates County from State.
	// Anything carrying one of these prefixes, a separator and a designator
	// is a county route; no designator SHAPE is required, only its first
	// character. A bare-\d anchor missed California's letter designators
	// entirely -- San Diego County's S-routes (CR S21, 1064 features; CR
	// S17, 670; CR S11, 604), Los Angeles County's N-routes (CR N8, 624),
	// the G/J/E series (CR G8, 600) -- 9025 features, overwhelmingly
	// highway=primary, every one landing in City and billing a county
	// arterial to the city's area, AnnualNeed and FundingGap. Requiring
	// [A-Z]?\d still missed 75 further features in three more shapes --
	// hyphenated "CR S-40" (16), and letter-only "CR G" (15), "CR LL" (6),
	// "CR H". None of CR/CH/CC/TR is a USPS state code (see
	// statePostalDeny), so the open designator cannot shadow a real state
	// route.
	countyRefRe = regexp.MustCompile(`^(CR|CH|CC|TR)[ -]+[^ -]`)

	// spelledCountyRefRe matches the county-route forms written out in words,
	// which no numeric pattern can reach. Wisconsin spells County Trunk
	// Highway out: "CTH PP" (171 features, Milwaukee), "CTH E", "CTH ZZ" --
	// note the letter-only designator carries no digit at all, so this cannot
	// reuse the shape above -- plus "County Highway S21" (178). 455 features.
	//
	// The `CO RD` family is the ABBREVIATED spelling of the same thing, and it
	// is here because "CO" is both Colorado's USPS code and the near-universal
	// abbreviation for "County". Without it, statePostalRefRe's [A-Z]{1,2}
	// arm reads "CO RD 45" as a Colorado state route (its two-letter
	// designator "RD" is followed by a non-letter), while "CO HWY 12" and
	// "CO RTE 9" match nothing at all -- their three-letter designators fail
	// that arm -- and fall through the whole ladder into City. One county road
	// billed to the state, its neighbor billed to the city, for the same
	// road type.
	//
	// Like TR above, this is recorded on domain knowledge and has ZERO
	// occurrences in the ingested corpus: histogramming every ^CO ref over
	// ~400 cities returns 33 distinct refs, 12118 features, and every one is a
	// real Colorado route in the "CO <digits>" shape ("CO 121", 2377; "CO 30",
	// 1398). `CO RD`/`CO HWY`/`CO RTE` appear zero times -- unsurprising for a
	// city-focused corpus, since the abbreviation belongs to rural county
	// addressing. So this rule is INERT today and cannot regress those 12118:
	// a digit can never match (RD|ROAD|HWY|HIGHWAY|RTE|ROUTE), so Colorado
	// keeps every ref it already had.
	//
	// Both spelled prefixes share ONE designator alternation. Separate lists
	// drift: with RD|ROAD|HWY|HIGHWAY|RTE|ROUTE on the CO arm but only the
	// spelled-out ROAD|HIGHWAY|ROUTE|TRUNK on the COUNTY arm, "CO RD 45" is
	// County but "County Rd 12" is City, and "CO HWY 12" is County but
	// "COUNTY HWY 5" is City -- the same "one county road billed to the
	// state, its neighbor billed to the city" split the CO arm exists to
	// prevent, one level down.
	//
	// Measured: every spelling only the shared alternation reaches is ZERO
	// in the ingested corpus (8.7M road features) -- COUNTY HWY, COUNTY RTE, CO.RD, CO TRUNK
	// all absent; "County Road 17" is the single COUNTY-arm feature and it
	// already matched. So this is INERT today, kept for the same reason the
	// CO arm above is: the shape belongs to rural county addressing that a
	// city-focused corpus does not sample.
	//
	// The separator group is `CO(\.[ -]?|[ -])` and NOT `CO\.?[ -]?`, which
	// would match a street named "CORD 45". A period makes the separator
	// optional ("CO.RD 45"); without one a separator is still required.
	//
	// The COUNTY arm's separator is [ -], so "COUNTY-RD 12" matches too.
	//
	// Colorado is still safe. The 33 distinct ^CO refs in the corpus (12118
	// features, "CO 121" 2377, "CO 30" 1398) are all the "CO <digits>" shape,
	// and a digit can never match the designator alternation, whose members
	// are all words. Verified over the corpus with
	// 'pvmt roads list --group-by tag:ref'.
	//
	// The shared \b after the shared alternation is load-bearing the same way stateWordRefRe's
	// trailing \d is: without it "CO ROUTED", "COUNTY ROADWAY 4" or a street
	// named "CO RDS" would match.
	spelledCountyRefRe = regexp.MustCompile(
		`^(CTH[ -]|(CO(\.[ -]?|[ -])|COUNTY[ -])(RD|ROAD|HWY|HIGHWAY|RTE|ROUTE|TRUNK)\b)`)

	// stateWordRefRe matches the state-route types spelled as words rather than
	// abbreviated. statePostalDeny's note below already records that TxDOT's
	// abbreviated SL/SS (state loop / state spur) forms reach isStateRef and
	// are correctly State; without this rule the spelled forms of the very
	// same roads match nothing and fall through to City -- "Loop 12" is 1172 features in
	// Dallas, "Spur 303" 327, 2905 in total across Dallas, Austin, San Antonio
	// and Fort Worth.
	//
	// The trailing \d is load-bearing: it is what keeps a street literally
	// named "Loop Road" or "Spur Trail" out of the State bucket.
	//
	// This covers the LOOP/SPUR gap and nothing wider; the spelled State, US
	// and County forms are handled by
	// stateExplicitRefRe, federalWordRefRe and spelledCountyRefRe's shared
	// designator alternation (all measured ~0 and
	// carried on domain knowledge).
	//
	stateWordRefRe = regexp.MustCompile(`^(LOOP|SPUR)[ -]\d`)

	// The shapes below defeat a prefix anchor altogether: a bare designator
	// with no route-system prefix, or another country's prefix. Each is an
	// allow list of what the ingested corpus (9,042,805 road features, 407
	// cities) holds. A bare designator is a local convention, and off a
	// through road the same shape is a bus stop's or a rest area's label, so
	// each is read only on through roads (claimsBareRef). It is read in every
	// state: in the corpus no city outside the cities it was measured in
	// carries the shape on a through road, and a city added later that does
	// would see its streets leave city scope.

	// foreignRefRe matches Mexican federal ("MEX 45", "MEX 1D") and
	// Chihuahua state ("CHIH 174") routes: 152 features in the El Paso and
	// San Diego bboxes that classified City, billing a Mexican highway to a
	// US city.
	foreignRefRe = regexp.MustCompile(`^(MEX|CHIH)[ -]\d`)

	// bureauRefRe matches Bureau of Indian Affairs routes ("BIA 741", Mesa
	// AZ), which are federal.
	bureauRefRe = regexp.MustCompile(`^BIA[ -]\d`)

	// bareSecondaryRefRe matches a bare North Carolina secondary-road number
	// ("1139", "1362"): the NCDOT system of "S.R. 1176", which is State.
	// Measured: 127 features in Charlotte on secondary, tertiary and
	// residential roads, 0.5% of its city road area; on through roads no
	// other corpus city carries the shape.
	bareSecondaryRefRe = regexp.MustCompile(`^[12]\d{3}$`)

	// parenCountyRefRe matches a designator written in parentheses, the New
	// Jersey convention for a 600-series county route with no shield:
	// "(608)", "(S-25)", "(C-2)". Measured: 79 features in New York and five
	// New Jersey and Pennsylvania cities, 1.0% of New Brunswick's city road
	// area.
	parenCountyRefRe = regexp.MustCompile(`^\([A-Z]?-?\d+\)$`)

	// federalOperatorRe matches the federal DOT and the federal highway
	// agencies. It exists because these strings also satisfy the generic
	// "department of transportation" / bare-"dot" tests in isStateOperator,
	// which would otherwise bucket federally operated roads as State.
	//
	// The leading \b is load-bearing: "Columbus Department of Transportation"
	// (Columbus, OH is in examples/top-50-cities) contains the substring
	// "us department of transportation", and a plain strings.Contains check
	// would misclassify that city operator as federal.
	federalOperatorRe = regexp.MustCompile(
		`\b(usdot|fhwa|(u\.?s\.?|united states|federal)[ .]+` +
			`(department of transportation|transportation department|dot\b|highway administration))`)

	// notDOTRe matches an operator that explicitly DISCLAIMS a DOT rather than
	// naming one. Measured: operator="not fdot", 9 features -- Tampa primary
	// 4, Jacksonville secondary 5. It is the only standalone "not" in any
	// operator or network value across the corpus.
	//
	// Without this they reach isStateOperator's bare-"dot" fallback, because
	// spacedDOTRe needs a word boundary before "dot" and "fdot" has none, and
	// classify State -- the exact opposite of what the tag says. The guard
	// only makes isStateOperator decline them; where they land afterward is
	// the ordinary ladder's call: City, except four Jacksonville ways that
	// carry ref="CR 228" and are County via countyRefRe, which runs ahead of
	// every operator rule.
	//
	// Consulted by BOTH isFederalOperator and isStateOperator, because
	// ClassifyJurisdiction asks the federal question first: guarding only the
	// state rule would leave "not USDOT" classifying Federal, which is the
	// same inversion one level over.
	//
	// Deliberately narrow: it requires the negated token to END in "dot", so
	// a spelled-out disclaimer ("not the ohio department of transportation")
	// still reaches stateNameSuffixRe and still classifies State. Zero such
	// features exist; widening it would be guessing at a shape rather than
	// measuring one.
	notDOTRe = regexp.MustCompile(`\bnot\s+\S*dot\b`)

	// stateTransportationDeptRe matches the "<State> Transportation
	// Department" word order that isStateOperator's "department of
	// transportation" check misses.
	//
	// It is anchored on an actual state name rather than testing for the
	// bare "transportation department" substring, because that substring is
	// overwhelmingly a CITY agency: "Boston Transportation Department",
	// "Austin Transportation Department", "Phoenix Street Transportation
	// Department" are all municipal, and none of them contain the
	// "city"/"municipal" tokens isCityOperator looks for. A substring test
	// would move that city lane area into the State cohort.
	//
	// The mandatory \s+ between the state name and "transportation" is what
	// keeps "Virginia Beach Transportation Department" and "Kansas City
	// Transportation Department" out: their state-named prefix is followed
	// by another word, not by "transportation".
	stateTransportationDeptRe = regexp.MustCompile(
		`\b(` + stateNameAlt + `)\s+(state\s+)?transportation department\b`)

	// stateNameSuffixRe matches a state name occupying the END of a string.
	// It is used on the qualifier that precedes a transportation-agency name,
	// where anchoring at the end is what separates a state from a city that
	// merely starts with one: "virginia beach" ends in "beach", "kansas city"
	// in "city", while "washington" and "new york" end in themselves.
	stateNameSuffixRe = regexp.MustCompile(`(^|\s)(` + stateNameAlt + `)$`)

	// deptOfTransportationRe and spacedDOTRe capture everything in front of a
	// transportation-agency name, in the two spellings that need a qualifier
	// test. The optional "the"/"state" words are absorbed by the pattern
	// rather than left in the capture, so "the state department of
	// transportation" yields an EMPTY qualifier and not a bogus local one.
	//
	// spacedDOTRe requires a word boundary before "dot", which is exactly what
	// keeps the glued state abbreviations ("massdot", "caltrans"-adjacent
	// forms like "cdot", "odot") out of it: they have no boundary there and
	// stay on isStateOperator's bare-"dot" fallback.
	deptOfTransportationRe = regexp.MustCompile(
		`^(.*?)\b(?:the\s+)?(?:state\s+)?department of transportation\b`)
	spacedDOTRe = regexp.MustCompile(`^(.*?)\b(?:the\s+)?(?:state\s+)?dot\b`)
)

// statePostalDeny lists two-letter prefixes that look like postal codes to
// statePostalRefRe but are NOT state-route designations: county routes (CR),
// federal (US/IH — already caught earlier, defensive), and business routes
// (BR).
//
// This list is deliberately a DENY list, not an allow list of real USPS
// codes. Several non-postal two-letter prefixes are genuinely state
// maintained — Texas "FM"/"RM" (Farm-to-Market / Ranch-to-Market, TxDOT
// maintained) and Texas "SL"/"SS"/"BU"/"BS" (state loops, spurs, business
// routes). Under an allow list those would stop matching isStateRef, fall
// past the county checks, and land in the City bucket, silently inflating
// city cohort area, AnnualNeed and FundingGap.
//
// The deny list is NOT the whole story. Every rule
// here is a two-letter-then-DIGIT shape, so it can only ever see the
// ABBREVIATED spelling of a route. The same TxDOT loops and spurs the
// permissive default catches as "SL 12"/"SS 55" are also written out as
// "Loop 12" and "Spur 303", which this list cannot reach — 2905 features.
// Lettered designators (CR S21, SR A1A) are out of its reach the same way,
// for 9491 more. Those are handled by stateWordRefRe, spelledCountyRefRe and
// the [A-Z]? in countyRefRe/stateExplicitRefRe. Before adding a prefix here,
// check whether the ref convention you are reasoning about also has a spelled
// or lettered form that no pattern in this file can reach.
//
// Refs whose shape defeats a prefix anchor entirely (a leading paren, a
// foreign country prefix, a bare number) have their own patterns, above
// federalOperatorRe.
// Single letters and lettered supplementals are covered too.
// A rule requiring TWO letters would send the
// single-letter conventions to City -- Michigan's "M 5"/"M 1", Nebraska's
// "N-64"/"L-28K", Kansas's "K-32", 1648 features -- and one requiring a DIGIT
// would do the same to Missouri's lettered supplementals ("MO W"), 81 more.
// Both are handled above -- by singleLetterStateRefRe and
// singleLetterCountyRefRe, and by the [A-Z]{1,2} alternative in
// statePostalRefRe. The single-letter case is an allow list of the six
// measured prefixes and NOT a bare ^[A-Z][ -]\d, which would swallow 65385
// Interstate features and put Ohio's county "C-138" in the State bucket.
//
// Three more non-postal prefixes reach this rule and are left as State
// deliberately, each for its own reason. All three were found by histogramming
// distinct ^[A-Z]{2}[ -]\d prefixes over the ingested corpus rather than
// reasoned about in the abstract:
//
//	BW (1015 features, Houston) — "BW 8" is Beltway 8 / the Sam Houston
//	   Tollway, a TxDOT-designated state highway. State is simply correct
//	   here; the permissive default got it right. Noted because the volume
//	   makes it the largest prefix with no explicit rule.
//	PR (17 features, Houston + San Antonio) — this settles the long-standing
//	   ambiguity between Texas rural "Private Road" addressing and PRDOT
//	   Puerto Rico highways: every occurrence is Texas, so these are private
//	   roads, and no Puerto Rico city is in the set. The ref reads as a
//	   state route here, which keeps a road the city does not maintain out
//	   of the city's cohort area and funding gap, which City would not.
//	OS (19 features, Jacksonville) — unidentified. Possibly Osceola National
//	   Forest, which is ~50 mi west of the bbox, but not confidently enough to
//	   route it federal on 19 features. Left as State until there is evidence.
//
// Only add a prefix here when its roads are demonstrably not state
// maintained AND another rule already routes them somewhere better (or City
// is genuinely the correct bucket, not merely the fallthrough one); the
// permissive default stands for everything else.
//
// Worth knowing before agonizing over County vs State vs Federal for a new
// prefix: ClassifyJurisdiction is consumed as a binary City / not-City gate
// everywhere it feeds an output (compute.go's filterBufferedByJurisdiction,
// combined.go), so a choice to route something to City is the one that moves
// area, AnnualNeed and FundingGap. The choice among the government buckets
// is close to a label: beyond compute's progress line it decides only which
// of two same-class roads keeps the pavement they share (compute's
// roadOwnerPrecedence). Private is not a label in that sense: it ranks below
// City there, so between two roads of the same class a private road never
// takes shared pavement from a city street, and a government road does.
var statePostalDeny = map[string]bool{
	"CR": true, // county route
	"US": true, // federal (handled by federalRefRe; defensive)
	"IH": true, // federal interstate, Texas style (handled by federalRefRe; defensive)
	"BR": true, // business route
}

// stateAbbrev lists the qualifier forms that name a state or territory by
// ABBREVIATION rather than by its spelled-out name. It is consulted by
// isStateQualifier, alongside stateNameSuffixRe.
//
// Anchoring the DOT qualifier on the 52 spelled-out names alone would make "NYS Department of Transportation", "NC Department
// of Transportation" and "Guam Department of Transportation" fail
// isStateTransportationAgency, PASS isLocalTransportationAgency, and land in
// City.
//
// This is an ALLOW list, and unlike the ref-side rules it is NOT restricted to
// prefixes measured in the corpus. That is a deliberate departure and the
// reason is the difference in ambiguity between the two signals. Refs collide
// with local conventions -- in the corpus "CT" is Wisconsin County Trunk and
// "ME" a California county road, neither of them the state
// the postal code names. An agency NAME does not collide that way: "<code>
// Department of Transportation" is a state DOT essentially always. Enumerating
// only the handful of forms someone happened to write down would leave the
// next one ("PA ...", "WA ...") silently broken: the next shape would spring
// the same trap.
//
// TWO DELIBERATE OMISSIONS, both two-letter codes that are far more often a
// CITY:
//
//	la — Los Angeles. "LA Department of Transportation" (LADOT) already
//	     classifies City via isLocalTransportationAgency; omitting "la" here
//	     PRESERVES that rather than changing it. Louisiana's own agency is
//	     "Department of Transportation and Development", which reaches State
//	     on the no-qualifier path regardless.
//	dc — accepting it would flip Washington DC road area from City to State,
//	     which is the wrong direction: DC the city IS the maintaining entity
//	     there, and City is where its funding obligation belongs. DC's actual
//	     agency, "District Department of Transportation", stays City on the
//	     "district" qualifier either way.
//
// Worth knowing about one entry that stays: "co" is also how "County" is
// abbreviated, so a bare qualifier of "co" reaches State rather than the
// County that strings.Contains(operator, "county") above would have given it.
// It survives only because isStateQualifier demands the abbreviation be the
// WHOLE qualifier -- "fairfax co" is not "co", so "Fairfax Co DOT" is
// untouched by this map. Colorado's own agency reaches State by other routes
// (glued "CDOT" on the bare-dot fallback, or the spelled-out name), so drop
// "co" if a real county-abbreviated operator ever turns up.
//
// Expect ZERO corpus movement from this map. The operator tag covers 0.042% of
// road features (3,631 of 8,741,198, 160 distinct values, dominated by transit
// agencies and businesses), and every state DOT actually present already
// classified correctly -- spelled-out forms via stateNameSuffixRe, glued forms
// (FDOT, MassDOT) via the bare-"dot" fallback. The gap is real; its
// measured impact is not. The map exists for correctness, not volume.
var stateAbbrev = map[string]bool{
	"al": true, "ak": true, "az": true, "ar": true, "ca": true, "co": true,
	"ct": true, "de": true, "fl": true, "ga": true, "hi": true, "id": true,
	"il": true, "in": true, "ia": true, "ks": true, "ky": true, "me": true,
	"md": true, "ma": true, "mi": true, "mn": true, "ms": true, "mo": true,
	"mt": true, "ne": true, "nv": true, "nh": true, "nj": true, "nm": true,
	"ny": true, "nc": true, "nd": true, "oh": true, "ok": true, "or": true,
	"pa": true, "ri": true, "sc": true, "sd": true, "tn": true, "tx": true,
	"ut": true, "vt": true, "va": true, "wa": true, "wv": true, "wi": true,
	"wy": true,
	// Territories. Puerto Rico, Guam, the US Virgin Islands, American Samoa
	// and the Northern Mariana Islands all run their own DOTs; their spelled
	// names live in stateNameAlt.
	"pr": true, "vi": true, "gu": true, "as": true, "mp": true,
	// Not postal codes, but the abbreviations these two states actually use.
	"nys":  true, // New York State
	"mass": true, // Massachusetts (the spelled-out "MassDOT" is glued and
	// reaches the bare-"dot" fallback instead)
}

// isStateRef reports whether one ref element denotes a state route. It assumes
// federal and county refs have already been ruled out by the caller, and is
// correct only inside refElementClaim, which does that first.
// Called on its own it misreads county refs: statePostalRefRe's [A-Z]{1,2}
// arm reads "CO RD 45" as a Colorado state route ("CO" plus the designator
// "RD"), which the ladder's earlier spelledCountyRefRe check routes to
// County. statePostalDeny cannot backstop it, since denying "CO" would lose
// every real Colorado route.
func isStateRef(ref string) bool {
	if stateExplicitRefRe.MatchString(ref) {
		return true
	}
	if stateWordRefRe.MatchString(ref) {
		return true
	}
	if singleLetterStateRefRe.MatchString(ref) {
		return true
	}
	if m := statePostalRefRe.FindStringSubmatch(ref); m != nil {
		return !statePostalDeny[m[1]]
	}
	return false
}

// isFederalOperator reports whether an operator/network string denotes the
// federal DOT or a federal highway agency ("US Department of Transportation",
// "USDOT", "Federal Highway Administration"). The operator is expected to be
// lowercased by the caller.
func isFederalOperator(operator string) bool {
	if operator == "" {
		return false
	}
	// "not USDOT" names no federal agency; see notDOTRe. Checked here as well
	// as in isStateOperator because ClassifyJurisdiction consults this
	// predicate FIRST, so a disclaimer that only guarded the state rule would
	// still come back Federal.
	if notDOTRe.MatchString(operator) {
		return false
	}
	return federalOperatorRe.MatchString(operator)
}

// isStateOperator reports whether an operator/network string denotes a state
// DOT. Covers Caltrans plus the generic "<State> Department of Transportation"
// / "<State> Transportation Department" / "DOT" / "State Highway" forms used
// outside California.
func isStateOperator(operator string) bool {
	if operator == "" {
		return false
	}
	// The federal DOT satisfies the generic "department of transportation"
	// and bare-"dot" tests below, so rule it out up front. Callers must send
	// it to JurisdictionFederal themselves — returning false here only keeps
	// it out of the State bucket.
	if isFederalOperator(operator) {
		return false
	}
	// An operator that explicitly disclaims a DOT ("not FDOT") is not naming
	// one. Checked here rather than next to the bare-"dot" fallback it exists
	// to guard, so that a disclaimer beats every positive match below it
	// rather than only the last one. isFederalOperator carries the same guard
	// for the same reason.
	if notDOTRe.MatchString(operator) {
		return false
	}
	// Caltrans is unambiguous regardless of other tokens.
	if strings.Contains(operator, "caltrans") {
		return true
	}
	// Counties and cities also run "Departments of Transportation" / "DOT"s
	// (e.g. "Los Angeles County DOT", "Anytown City DOT"). Those are NOT
	// state operators — exclude them so the generic DOT match below can't
	// steal county/city roads into the State bucket.
	if strings.Contains(operator, "county") || isCityOperator(operator) {
		return false
	}
	// Both word orders appear in OSM: "Nevada Department of Transportation"
	// and "Nevada Transportation Department". BOTH must be state-name
	// anchored -- see stateTransportationDeptRe -- because either bare
	// substring is far more often a city public-works agency: "Columbus
	// Department of Transportation" and "Boston Transportation Department"
	// are both municipal.
	if isStateTransportationAgency(operator) ||
		stateTransportationDeptRe.MatchString(operator) ||
		strings.Contains(operator, "state highway") {
		return true
	}
	// Bare "dot" token (e.g. "CDOT", "MassDOT", "ODOT") -- safe to match now
	// that county and city operators have been excluded above. The city
	// exclusion is what carries "Columbus DOT" and "Corpus Christi DOT": a
	// SPACE-separated "dot" with a non-state qualifier is a local agency, and
	// isCityOperator knows that. A glued abbreviation has no qualifier to
	// read, so it stays here and stays State.
	if strings.Contains(operator, "dot") {
		return true
	}
	return false
}

// transportationAgencyQualifier returns the words standing in front of a
// "department of transportation" or space-separated "DOT" agency name, and
// whether operator names such an agency at all.
//
// The qualifier is what decides the bucket. "Nevada Department of
// Transportation" is a state agency; "Columbus Department of Transportation"
// and DC's "District Department of Transportation" are municipal ones; a bare
// "Department of Transportation" carries no qualifier at all and is the state's
// own agency as OSM uses the tag. Louisiana's "Department of Transportation and
// Development" reaches the same answer either way -- the pattern ends on a word
// boundary, so the trailing "and development" neither breaks the match nor
// lands in the qualifier.
func transportationAgencyQualifier(operator string) (qualifier string, ok bool) {
	for _, re := range []*regexp.Regexp{deptOfTransportationRe, spacedDOTRe} {
		if m := re.FindStringSubmatch(operator); m != nil {
			return strings.TrimSpace(m[1]), true
		}
	}
	return "", false
}

// isStateQualifier reports whether the words standing in front of a
// transportation-agency name denote a STATE or territory rather than a city.
//
// It MUST be the single predicate both isStateTransportationAgency and
// isLocalTransportationAgency consult, and that is not a stylistic preference.
// isStateOperator bails on isCityOperator BEFORE it reaches the state-agency
// test, and isCityOperator -> isLocalTransportationAgency answers yes to
// "nc department of transportation" -- a qualifier that is present and is not a
// state NAME. Teaching only isStateTransportationAgency about abbreviations
// would compile, pass every existing test, and move zero features, because the
// operator would still be rejected as a city one first.
//
// An abbreviation must be the WHOLE qualifier, with dots stripped so "n.c."
// and "nc" agree, and with a leading "the" dropped -- deptOfTransportationRe
// only absorbs "the" when it sits directly before "department", so "the nc
// department of transportation" yields the qualifier "the nc".
//
// Whole-qualifier and not a suffix, even though stateNameSuffixRe next door IS
// a suffix test, and the asymmetry is the point. A state NAME ending the
// qualifier identifies the state, because the cities that begin with one are
// separated by what FOLLOWS it ("virginia beach", "kansas city"). A state CODE
// ending the qualifier identifies nothing of the sort: "Charlotte NC
// Department of Transportation" and "Boston MA Department of Transportation"
// are the ordinary way to disambiguate a CITY, and a suffix test reads both as
// state agencies and moves municipal lane area out of the City cohort.
func isStateQualifier(qualifier string) bool {
	if stateNameSuffixRe.MatchString(qualifier) {
		return true
	}
	return stateAbbrev[strings.ReplaceAll(strings.TrimPrefix(qualifier, "the "), ".", "")]
}

// isStateTransportationAgency reports whether operator names a transportation
// department belonging to a state: either state-qualified, or carrying no
// qualifier at all.
func isStateTransportationAgency(operator string) bool {
	qualifier, ok := transportationAgencyQualifier(operator)
	return ok && (qualifier == "" || isStateQualifier(qualifier))
}

// isLocalTransportationAgency reports whether operator names a transportation
// department run by a CITY: a qualifier that is present and is neither a state
// name nor the two other levels of government that also run DOTs.
//
// The federal and county exclusions are not reachable through
// ClassifyJurisdiction — both are decided before anything consults
// isCityOperator — but this predicate is also read on its own, and "US
// Department of Transportation" or "Fairfax County Department of
// Transportation" answering yes to "is this a city agency?" is wrong on its own
// terms and would become a live bug the first time the rule order moved.
func isLocalTransportationAgency(operator string) bool {
	qualifier, ok := transportationAgencyQualifier(operator)
	if !ok || qualifier == "" || isStateQualifier(qualifier) {
		return false
	}
	return !isFederalOperator(operator) && !strings.Contains(operator, "county")
}

// classifyInput is the normalized view of a feature's tags that the ladder
// rules read.
type classifyInput struct {
	// refClaim is the jurisdiction the ref tag names, when hasRefClaim.
	refClaim    Jurisdiction
	hasRefClaim bool
	highway     string
	// operator and network are lower-cased.
	operator string
	network  string
	tags     map[string]string
}

func newClassifyInput(tags map[string]string) classifyInput {
	in := classifyInput{
		highway:  tags["highway"],
		operator: strings.ToLower(tags["operator"]),
		network:  strings.ToLower(tags["network"]),
		tags:     tags,
	}
	if carriesRouteRef(tags) {
		in.refClaim, in.hasRefClaim = refClaim(tags["ref"], in.highway)
	}
	return in
}

// claimsRef reports whether the ref names jurisdiction j.
func (in classifyInput) claimsRef(j Jurisdiction) bool {
	return in.hasRefClaim && in.refClaim == j
}

// refClaimStrength orders the jurisdictions a ref can name, strongest first.
// A road signed for several systems ("US 6;CO 2;CR 14") belongs to the
// strongest one that signs it.
var refClaimStrength = []Jurisdiction{
	JurisdictionForeign,
	JurisdictionFederal,
	JurisdictionState,
	JurisdictionCounty,
}

// refClaim returns the jurisdiction a ref tag names, if any. OSM joins the
// designations of a road signed for several routes with ";", so each element
// is read on its own and the strongest claim wins; the order they are written
// in carries no meaning. highway is the road class, which gates the bare
// shapes (claimsBareRef).
func refClaim(ref, highway string) (Jurisdiction, bool) {
	claimed := map[Jurisdiction]bool{}
	for element := range strings.SplitSeq(ref, ";") {
		if j, ok := refElementClaim(strings.ToUpper(strings.TrimSpace(element)), highway); ok {
			claimed[j] = true
		}
	}
	for _, j := range refClaimStrength {
		if claimed[j] {
			return j, true
		}
	}
	return 0, false
}

// historicRe matches the historic marker in an upper-cased ref element, as a
// word of its own: "HIST", "HISTORIC", "HISTORICAL". The letters inside
// another word ("WHISTLER") are not a marker.
var historicRe = regexp.MustCompile(`\bHIST(ORIC(AL)?)?\b`)

// refElementClaim returns the jurisdiction one upper-cased ref element names,
// if any. The order of the checks is part of the rules: federal refs are read
// first so "US"/"I" never reach the generic two-letter state-postal match, and
// county refs ("CR 12", "CR S21", "CTH PP") before the state refs, whose
// postal match would otherwise claim them.
//
// A historic designation makes no claim. "US 66 HIST", "US 101 HISTORIC" and
// "US HISTORIC 66" name a decommissioned route, now maintained by a patchwork
// of local, state and federal owners, so the marker says nothing about who
// maintains the road and the road is classified on its other elements and
// tags. Measured: 14,485 features carried a "US <n> ...HIST..." ref and were
// Federal on its leading "US <n>", 13,303 of them on primary and secondary
// roads, while the 1,490 spelled "US HISTORIC <n>" never were.
func refElementClaim(element, highway string) (Jurisdiction, bool) {
	switch {
	case element == "", historicRe.MatchString(element):
		return 0, false
	case foreignRefRe.MatchString(element):
		return JurisdictionForeign, true
	case federalRefRe.MatchString(element), federalWordRefRe.MatchString(element),
		bureauRefRe.MatchString(element):
		return JurisdictionFederal, true
	case countyRefRe.MatchString(element), spelledCountyRefRe.MatchString(element),
		singleLetterCountyRefRe.MatchString(element):
		return JurisdictionCounty, true
	case isStateRef(element):
		return JurisdictionState, true
	case !claimsBareRef(highway):
		return 0, false
	case bareSecondaryRefRe.MatchString(element):
		return JurisdictionState, true
	case parenCountyRefRe.MatchString(element):
		return JurisdictionCounty, true
	}
	return 0, false
}

// claimsBareRef reports whether a road of class highway can carry a route
// designator written with no route-system prefix (bareSecondaryRefRe,
// parenCountyRefRe). Those shapes were measured on through roads; on anything
// else a short number is a label for the thing itself, such as a rest area,
// a bus stop or a service bay.
func claimsBareRef(highway string) bool {
	switch strings.TrimSuffix(highway, "_link") {
	case "primary", "secondary", "tertiary", "residential", "unclassified":
		return true
	}
	return false
}

// notRouteWays lists the highway values of ways for walking and cycling, the
// sidewalks resource's features.
var notRouteWays = map[string]bool{
	"footway": true, "pedestrian": true, "path": true, "steps": true,
	"corridor": true, "cycleway": true,
}

// lotWays lists the service values of the ways inside one property's parking:
// its aisles, its driveway, its drive-through lane.
var lotWays = map[string]bool{
	"parking_aisle": true, "driveway": true, "drive-through": true,
}

// carriesRouteRef reports whether a feature can carry a road route
// designation. A parking lot or a footway cannot: its ref is a label for the
// lot or the path ("C-1", "P2", "(12)"), which the route patterns would read
// as a county or state road. Measured: 96 parking lots left city scope on
// such a ref. Nor can an aisle, a driveway or a drive-through lane, whose ref
// is the lot's label too: 24 such ways in the corpus were filed under a
// county, a state or a federal owner. Any other service road keeps its ref,
// because the 61 that carry one are real routes (forest roads, county roads,
// ramps).
func carriesRouteRef(tags map[string]string) bool {
	if tags["highway"] == "service" && lotWays[strings.ToLower(strings.TrimSpace(tags["service"]))] {
		return false
	}
	return tags["amenity"] != "parking" && !notRouteWays[tags["highway"]]
}

// accessKind is what one access value says about who may use a way.
type accessKind int

const (
	// accessOpen is the public, or no statement at all: yes, designated,
	// permissive, destination, an empty or an unknown value.
	accessOpen accessKind = iota
	// accessClosed is "no": nobody, which says who may not pass and
	// nothing about who owns the way.
	accessClosed
	// accessGroup names the people a way is kept for: it is theirs, not
	// the public's.
	accessGroup
)

// groupAccess lists the access values that keep a way for a named group.
var groupAccess = map[string]bool{
	"private": true, "customers": true, "permit": true,
	"residents": true, "employees": true, "military": true,
}

// kindOf reads one access value: lower-cased, and a ";" list by its
// elements. A list is for a group when it names one and nothing open
// ("private;customers", "no;permit"), closed when it says only "no", and
// open otherwise.
func kindOf(value string) accessKind {
	kind := accessOpen
	for v := range strings.SplitSeq(value, ";") {
		switch v = strings.ToLower(strings.TrimSpace(v)); {
		case v == "":
		case groupAccess[v]:
			kind = accessGroup
		case v == "no":
			if kind == accessOpen {
				kind = accessClosed
			}
		default:
			return accessOpen
		}
	}
	return kind
}

// modeAccess returns the access value that governs a mode of travel: OSM
// access is a hierarchy, and the most specific tag that is set decides. keys
// lists the mode's tags from the most specific to the general "access".
func modeAccess(tags map[string]string, keys ...string) string {
	for _, key := range keys {
		if v := strings.TrimSpace(tags[key]); v != "" {
			return v
		}
	}
	return ""
}

// opens reports whether any of the mode tags named by keys admits the public
// by name.
func opens(tags map[string]string, keys ...string) bool {
	for _, key := range keys {
		switch strings.ToLower(strings.TrimSpace(tags[key])) {
		case "yes", "designated", "permissive", "destination":
			return true
		}
	}
	return false
}

// isPrivate reports whether a feature's tags mark it as pavement no
// government maintains. It reads explicit tags only:
//
//   - access. A feature is judged on the mode it is built for: a road or a
//     parking lot on motor traffic (motorcar, motor_vehicle, vehicle, then
//     access), a way for walking or cycling on foot traffic (foot, then
//     access), the most specific tag that is set deciding (modeAccess). It
//     is private when that access is kept for a group (groupAccess). When
//     the mode is closed outright ("no"), the general access tag decides: a
//     group there makes it private, and so does "no" unless a mode tag opens
//     the way to someone. A busway, a transit mall, a pedestrianized or
//     bollarded street are closed to cars and public;
//
//   - a service road that is not an alley. A driveway, a parking aisle and a
//     drive-through serve one property, and so, measured, does the service
//     road with no service tag: in eight Alameda County cities the streets
//     alone carry 0.93 to 1.21 times the lane-miles each city reports, and
//     1.03 to 1.81 times with the untagged service roads added. An alley is
//     the one kind a city commonly maintains.
//
//   - a parking lot with nothing to say it is public (isPublicLot).
//
// A municipal owner overrides all three: a city's permit lot or the drive of
// its own depot is city pavement (isMunicipalOwner).
//
// Measured over the corpus: 5,380,000 of 9,037,726 road features, 45% of
// road length (nearly all of it highway=service; 112,000 features are
// residential streets with restricted access), and 442,217 of 490,990
// parking lots, 119,131 of them by their access and 323,086 for want of
// anything to say they are public.
func isPrivate(in classifyInput) bool {
	if isMunicipalOwner(in) {
		return false
	}
	mode := []string{"motorcar", "motor_vehicle", "vehicle", "access"}
	if notRouteWays[in.highway] {
		mode = []string{"foot", "access"}
	}
	switch kindOf(modeAccess(in.tags, mode...)) {
	case accessGroup:
		return true
	case accessClosed:
		// The mode is closed; what the general access tag says about the
		// way decides. Kept for a group, it is theirs. Closed too, it is
		// private unless a tag opens it to someone.
		switch kindOf(in.tags["access"]) {
		case accessGroup:
			return true
		case accessClosed:
			if !opens(in.tags, "bus", "psv", "foot", "bicycle") {
				return true
			}
		case accessOpen:
		}
	case accessOpen:
	}
	if in.tags["amenity"] == "parking" && !isPublicLot(in.tags) {
		return true
	}
	return in.highway == "service" && strings.ToLower(strings.TrimSpace(in.tags["service"])) != "alley"
}

// isPublicLot reports whether a parking lot's tags give a reason to count it
// as public pavement: it is parking beside the carriageway, mapped as an
// area (resource.ParkingStreetSide), which is part of the street; or its
// access for motor traffic names the public (yes, public, permissive). A lot
// that says nothing is not public: most lots are a shop's, an employer's or
// a landlord's, and mappers leave the access tag off those as readily as off
// a city's.
//
// Measured over the corpus: of 371,022 lots (1,005 km2) that no earlier rung
// claims, 332,412 (867 km2, 86% of the area) have no access tag and no
// operator. Counting them as the city's gave Emeryville, a town of 12,766,
// nine parking garages. No published figure exists to check either choice
// against, so this is the maintainer's ruling (2026-12-12), not a
// calibration; an explicitly public lot is still sometimes a shopping
// center's.
func isPublicLot(tags map[string]string) bool {
	if resource.ParkingKind(tags) == resource.ParkingStreetSide {
		return true
	}
	access := modeAccess(tags, "motorcar", "motor_vehicle", "vehicle", "access")
	for v := range strings.SplitSeq(access, ";") {
		switch strings.ToLower(strings.TrimSpace(v)) {
		case "yes", "public", "permissive":
			return true
		}
	}
	return false
}

// cityCountyRe matches a consolidated city-county ("City and County of San
// Francisco", "City & County of Honolulu"), which is the municipality.
var cityCountyRe = regexp.MustCompile(`\bcity (and|&) county of\b`)

// isCountyOperator reports whether a lower-cased operator or network names a
// county government. A consolidated city-county is the city.
func isCountyOperator(operator string) bool {
	return strings.Contains(operator, "county") && !cityCountyRe.MatchString(operator)
}

// municipalOwnerRe matches an operator that names a municipality as such:
// "City of Athens", "Town of Colma", "Municipal Services". It is stricter
// than isCityOperator, whose bare "city" substring is safe where it is used,
// to keep a city DOT out of the State bucket, but here would keep the
// customer lot of "Park City Mall" or "Electricity Board" in the city's
// scope.
var municipalOwnerRe = regexp.MustCompile(`\b((city|town|village|borough|township) (of|(and|&) county of)|municipal(ity)?)\b`)

// isMunicipalOwner reports whether the tags name a municipality as the
// feature's operator or owner (operator, owner, ownership=municipal).
func isMunicipalOwner(in classifyInput) bool {
	// A local DOT counts only when spelled out: the abbreviated form also
	// matches any name with the word "dot" in it ("Red Dot Storage").
	if municipalOwnerRe.MatchString(in.operator) ||
		(strings.Contains(in.operator, "department of transportation") && isLocalTransportationAgency(in.operator)) {
		return true
	}
	if municipalOwnerRe.MatchString(strings.ToLower(in.tags["owner"])) {
		return true
	}
	// ownership=public and operator:type=government do not say which
	// government: a state university's or an army base's lot carries them too.
	return strings.ToLower(strings.TrimSpace(in.tags["ownership"])) == "municipal"
}

// Rule names one rung of the classification ladder. Tests and
// 'pvmt roads list --group-by rule' read it to tell which rung decided a
// feature, so that a feature reaching the right bucket through the wrong rung
// is visible.
type Rule string

// The ladder's rungs, in the order ClassifyJurisdiction tries them.
const (
	RuleForeignRef      Rule = "foreign_ref"
	RuleFederalRef      Rule = "federal_ref"
	RuleMotorway        Rule = "motorway"
	RuleCountyRef       Rule = "county_ref"
	RuleFederalOperator Rule = "federal_operator"
	RuleStateOperator   Rule = "state_operator"
	RuleStateRef        Rule = "state_ref"
	RuleTrunk           Rule = "trunk"
	RuleCountyOperator  Rule = "county_operator"
	RulePrivate         Rule = "private"
	// RuleDefault is the fallthrough: no rung claimed the feature.
	RuleDefault Rule = "default"
)

// Rules lists every rung in ladder order, then RuleDefault.
func Rules() []Rule {
	out := make([]Rule, 0, len(ladder)+1)
	for _, r := range ladder {
		out = append(out, r.name)
	}
	return append(out, RuleDefault)
}

// Describe says, in a phrase, what decides a feature by rung r: what the
// rung matches, or for RuleDefault that none did. An unknown rule has none.
func (r Rule) Describe() string {
	if r == RuleDefault {
		return "no rule claimed it, so the city maintains it"
	}
	for _, l := range ladder {
		if l.name == r {
			return l.description
		}
	}
	return ""
}

// ladderRule is one rung: the first whose match reports true decides the
// feature's jurisdiction.
type ladderRule struct {
	name   Rule
	result Jurisdiction
	match  func(in classifyInput) bool
	// description says, in a phrase, what the rung matches (Rule.Describe).
	description string
}

// ladder is the ordered rule table. The order is part of the rules:
//
//   - a federal ref outranks the motorway class, and both outrank a county
//     ref, as they did when only a ref's first element was read;
//   - the federal operator comes before the state operator, because "US
//     Department of Transportation" also satisfies the generic DOT matching in
//     isStateOperator, and with no rung of its own it would fall through to
//     City;
//   - the county operator comes after the state rungs. highway=secondary is
//     road importance, not ownership: untagged secondaries are overwhelmingly
//     city arterials, and real county roads carry a county ref or a county
//     operator/network;
//   - private comes last, so it takes only what would otherwise be billed to
//     the city: an express lane closed to general traffic stays with its
//     motorway.
var ladder = []ladderRule{
	{RuleForeignRef, JurisdictionForeign, func(in classifyInput) bool {
		return in.claimsRef(JurisdictionForeign)
	}, "its ref names a route of another country"},
	{RuleFederalRef, JurisdictionFederal, func(in classifyInput) bool {
		return in.claimsRef(JurisdictionFederal)
	}, "its ref names a federal route"},
	{RuleMotorway, JurisdictionFederal, func(in classifyInput) bool {
		return in.highway == "motorway" || in.highway == "motorway_link"
	}, "a motorway or motorway link"},
	{RuleCountyRef, JurisdictionCounty, func(in classifyInput) bool {
		return in.claimsRef(JurisdictionCounty)
	}, "its ref names a county road"},
	{RuleFederalOperator, JurisdictionFederal, func(in classifyInput) bool {
		return isFederalOperator(in.operator) || isFederalOperator(in.network)
	}, "its operator or network is a federal agency"},
	{RuleStateOperator, JurisdictionState, func(in classifyInput) bool {
		return isStateOperator(in.operator) || isStateOperator(in.network)
	}, "its operator or network is a state agency"},
	{RuleStateRef, JurisdictionState, func(in classifyInput) bool {
		return in.claimsRef(JurisdictionState)
	}, "its ref names a state route"},
	{RuleTrunk, JurisdictionState, func(in classifyInput) bool {
		return in.highway == "trunk" || in.highway == "trunk_link"
	}, "a trunk road or trunk link"},
	{RuleCountyOperator, JurisdictionCounty, func(in classifyInput) bool {
		return isCountyOperator(in.operator) || isCountyOperator(in.network)
	}, "its operator or network is a county"},
	{RulePrivate, JurisdictionPrivate, isPrivate, "a service road (not an alley), a lot nothing says is public, or restricted access"},
}

// ClassifyJurisdiction determines who maintains a feature from its OSM tags.
func ClassifyJurisdiction(tags map[string]string) Jurisdiction {
	j, _ := Classify(tags)
	return j
}

// IsCity reports whether the city maintains a feature with these tags.
func IsCity(tags map[string]string) bool {
	return ClassifyJurisdiction(tags) == JurisdictionCity
}

// Owners is the jurisdiction of each buffered feature, as a name, in order:
// the owners resource.PartitionRoadAreas splits road area among, which
// RoadOwnerPrecedence ranks.
func Owners(bufs []resource.BufferedFeature) []string {
	owners := make([]string, len(bufs))
	for i, bf := range bufs {
		owners[i] = ClassifyJurisdiction(bf.Feature.Tags).String()
	}
	return owners
}

// Classify is ClassifyJurisdiction that also names the rung that decided: the
// first ladder rule that matches, or RuleDefault with JurisdictionCity when
// none does.
func Classify(tags map[string]string) (Jurisdiction, Rule) {
	in := newClassifyInput(tags)
	for _, r := range ladder {
		if r.match(in) {
			return r.result, r.name
		}
	}
	return JurisdictionCity, RuleDefault
}

// Summary returns feature counts per jurisdiction.
func Summary(features []resource.Feature) map[Jurisdiction]int {
	counts := make(map[Jurisdiction]int)
	for _, f := range features {
		counts[ClassifyJurisdiction(f.Tags)]++
	}
	return counts
}

// isCityOperator reports whether operator names a municipal agency.
//
// Beyond the "city"/"municipal" tokens, it recognizes a transportation
// department whose qualifier is not a state name -- "Columbus Department of
// Transportation", DC's "District Department of Transportation". Those carry
// neither token, so without this they would fail isStateOperator's City
// exclusion and land in the State bucket.
func isCityOperator(operator string) bool {
	return strings.Contains(operator, "city") ||
		strings.Contains(operator, "municipal") ||
		isLocalTransportationAgency(operator)
}
