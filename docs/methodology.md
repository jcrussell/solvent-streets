# Methodology

What the dashboard's figures mean: where the data comes from, how condition
and cost are modeled, and what each figure counts. The evidence that the
models match real cities is in [validation](validation.md) and
[widths](widths.md). The dashboard's About tab is a short summary of this
page.

The model in one paragraph: pavement area is measured from maps. Each road
class's condition (PCI) decays exponentially from an assumed starting value.
Each year a slice of the network is due for treatment, priced by its
condition. A budget below that need lets condition fall and a backlog grow. A
city is *solvent* when its budget covers the need.

## Data sources

- **Road, parking and sidewalk geometry.** OpenStreetMap via the Overpass
  API, under the [ODbL](https://www.openstreetmap.org/copyright). Coverage
  inherits OSM's gaps, most notably uneven sidewalk tagging and inconsistent
  classification of alleys and unpaved service roads.
- **Agency road centerlines.** Optional ArcGIS layers, read only for a city
  that has no OSM roads, never merged with them ([One road source per
  city](configuration.md#one-road-source-per-city)).
- **Road widths.** Measured from aerial imagery where the city has been
  measured, otherwise filled from measured streets or inferred from OSM tags
  ([Road widths](#road-widths)).
- **City boundaries.** OpenStreetMap administrative boundaries, with OSM
  water subtracted so that cities with lakes or coastline compare fairly.
  Pavement on a bridge over that water is outside the boundary, so it is in
  no figure.
- **Population.** 2020 Census blocks from the Census Bureau's TIGERweb
  ([Population, per-resident and per-home
  figures](#population-per-resident-and-per-home-figures)).
- **Initial PCI.** A stand-in value from config or the interactive slider: a
  city's published network average where one is cited, otherwise 70
  ([where 70 comes from](validation.md#starting-condition)).
  pvmt does not ingest field-measured PCI and makes no claim that the
  starting condition matches reality. Changing this input is the way to
  explore sensitivity to it.

A city's Facts page lists its sources and when each was fetched, and, under
Settings, the settings it is computed and forecast under.

## Road widths

A road centerline becomes pavement by buffering it to a curb-to-curb width. A
measured road takes its reading as the whole width, with no parking allowance.
Any other road takes, in order:

1. the mean of the measured roads with its name, highway class and direction
   (`oneway=yes` or not);
2. the mean of the nearest measured roads of its class and direction within
   400 m, midpoint to midpoint, at most 5, when there are at least 3;
3. the mean of the city's measured roads of its class and direction, pulled
   toward the cross-city mean for that class and direction;
4. the cross-city mean alone, when the city measured no road of the class and
   direction;
5. the width its tags imply, for a class the cross-city table does not hold
   (service roads, links, motorways and trunks among them): the `width` tag
   alone, else `lanes` or a class default, plus any parking lanes.

Only readings of roads of the four measured classes (residential, tertiary,
secondary and primary) are used. A road retagged to another class since it
was read takes step 5, and its reading fills no other road.

A city with no readings has only steps 4 and 5. A sidewalk is buffered to its
`width` tag, else to a default for its kind.

The fill ranks above a road's own `width` tag, because a curb-to-curb reading
is better evidence than a tag whose meaning depends on who imported it.

**The class mean.** In step 3 each reading is weighted by the meters of street
it stands for.

- In a city measured street by street, each road stands for its own length,
  and the mean is length-weighted.
- In a sample drawn with probability proportional to length, every drawn
  street stands for the same sampling step, and the mean is a plain one.
  Weighting such a sample by length again would count length twice, and width
  changes with a street's length.
- Where a class and direction has sampled readings, its mean is of them alone.
  Other streets read from the same imagery give their own roads, namesakes and
  neighbors a width but are no sample of the city
  ([why](widths.md#from-readings-to-a-city)).

The city mean and the cross-city mean combine as `(n·mean + k·prior) / (n +
k)`. `n` is the effective number of readings, `(Σa)² / Σa²` over the weights
`a`. `k = 4.5` is the variance of widths within a city over the variance of
class means between cities. A class with thirty readings keeps its own mean
almost whole, and a class with two leans on the other cities.

How the widths are measured and how far to trust them is in
[widths](widths.md#summary). The Facts page, under Roads, says how much of a
city's road length takes its width from each step.

## Decay model

Each road class decays independently:

```
PCI(t) = PCI₀ · exp(−k · t)
```

| Class | `k` per year |
|---|---|
| motorway | 0.015 |
| trunk | 0.020 |
| primary | 0.025 |
| secondary | 0.030 |
| tertiary | 0.035 |
| residential | 0.040 |
| service | 0.045 |
| parking | 0.035 |
| sidewalks | 0.025 |

A road of any other class (`unclassified`, `living_street`) decays as
residential, and a link ramp as its parent class. Higher classes decay more
slowly because they are built to thicker, more rigorous standards. The values
are derived from LTPP data in FHWA-RD-01-156. They are continental-US averages
and do not account for local climate, traffic or construction quality.

A per-city `decay_rate` tunes for local conditions. It is applied as the rate
of a typical road and scales every road class proportionally, so the ordering
of classes is preserved. The shipped examples set none: no public source
gives a local rate ([validation](validation.md#2-decay-form-and-rate)).

**The Play board** decays each hex at one blended rate: the rates of the road
classes the city maintains in that hex, weighted by each class's paved area
there. It starts in the forecast's [condition spread](#condition-spread),
with each slice of the spread on hexes picked by a fixed hash of the hex id,
so the same city always starts the same board. Each year's need is priced as
the forecast prices it, so the board's need and the backlog at which the game
is lost match the Forecast tab's for the same roads. The game is also lost
when the network's PCI falls below 30, or when more than half its road area has
closed. The treasury opens with one year's budget and refills through the
year, so a player has had two years' money by the end of year 1.

## Cost model

Treatment costs are banded by PCI. Each band has a representative cost per
m², and costs between bands are interpolated linearly at the tier midpoints,
so the cost-versus-PCI curve is smooth. Beyond the outermost midpoints the
cost is clamped, not extrapolated.

The default tiers are the typical prices in cities' own pavement reports: $5
per m² for a seal coat, $35 for an overlay and $125 for full-depth
reconstruction ([evidence](validation.md#what-cities-pay-on-their-own-streets)).
Sidewalks are priced at 0.6× the road tiers in every band, including a
config's own `cost_tiers`. That ratio is an assumption: no sidewalk prices
were collected.

The site shows PCI as a whole number. A forecast year's tier and label are
taken at that shown number. The dollars are not: each road class is priced at
its own unrounded condition.

## Bare construction cost vs. loaded program cost

The tiers are close to **bare construction** prices: what a contractor bids to
lay the pavement. A city's budget line for the same work carries more. Berkeley's
StreetSaver schedule itemizes +20% ADA curb-ramp compliance, +15% soft costs
and +10% contingency, together roughly 1.5×.

No such multiplier is applied by default, deliberately. The model's
whole-program output is already higher than most cities' own: 18 city reports
typically come to a little over half of what the model gives them, so loading
the tiers would widen that gap
([evidence](validation.md#eighteen-more-city-reports)).

`cost_multiplier` (default 1.0) makes the regime explicit and adjustable, and
the Forecast tab exposes it as a slider. It scales every treatment cost, so
the need and the hold-steady budget move with it. A budget in dollars does
not, so at a higher multiplier the same budget funds a smaller share, and the
condition, backlog, asphalt laid and the year it falls a full round of repairs
behind change too.

## Condition spread

A real network is a distribution of conditions, not a single average. Because
the cost curve is non-linear, pricing everything at the average PCI
understates the program cost: the poor tail is disproportionately expensive.
pvmt has no per-segment condition data, so it spreads the configured average
into a Beta distribution around it, with the average preserved exactly, and
prices each slice separately.

This under-corrects the worst cases. A single-peaked spread cannot reproduce
a network split between excellent and failed streets
([evidence](validation.md#4-condition-spread)).

## Treatment cycle

A city treats a slice of its network each year, not all of it. With a
**treatment cycle** of `N` years (default 12, `treatment_cycle_years`), `1/N`
of the network is scheduled each year, so the annual need is the full-network
retreatment cost divided by `N`.

The default is anchored to the rate at which a real city repaves, in
lane-miles per year, and with it the default cost tiers reproduce that city's
published budget ([evidence](validation.md#5-treatment-cycle)).

## Materials

Forecast's Materials section turns each forecast year's spending into the asphalt it
lays. It covers streets only, and draws Full Funding and Today's budget.
Doing nothing lays no asphalt.

- Each year's spending treats the share of the scheduled slice its money
  covers. A surplus treats extra area at the same cost.
- Material is priced over the condition spread, as costs are: each band of
  the spread takes the treatment tier of its own condition. So as streets
  wear, the mix shifts toward the heavier tiers gradually.
- Mix per area is a treatment's compacted lift thickness times dense-graded
  hot-mix density (Asphalt Institute MS-2), or a slurry application rate for
  preventive work. Binder is a typical asphalt-content share of the mix mass.
- **Oil-equivalent barrels** are the binder's volume in barrels: a
  first-order "how much oil" figure, not a refinery yield.

The headline cards are the yearly average over the horizon under Full
Funding. The tiers are planning-grade defaults, the same for every city.

Until the in-browser simulator loads, the tab shows exported figures, which
cover streets and parking lots.

## Scenario comparisons

Three comparison runs differ by annual funding, all
[worst-first](#how-spending-moves-condition):

- **25% Funding**: annual spend is 25% of the do-nothing baseline's year-1
  need.
- **50% Funding**: 50% of the same need.
- **Full Funding**: no cap. Each year's whole scheduled need is funded.

A **do-nothing** baseline (no spend) is the lower bound.

The Forecast charts draw the two bounds, do-nothing and Full Funding, and
between them the interactive lines:

- **Today's budget** (solid) is the status quo: the city's cited budget,
  worst-first. The headline describes this run.
- **What-if** (dashed) appears once the budget slider or the Strategy control
  moves off the status quo.

The tiles under the controls show the run the controls describe. Under a
what-if each tile also gives its figure at today's budget. The Strategy
control's "Worst streets first" is the worst-first program and "Upkeep first"
the preventive-first one.

Initial PCI, the cost multiplier and the cost tiers are assumptions about the
city, not choices about its budget. They sit under Advanced options. Both
lines follow them, and moving them alone makes no what-if.

A city with no cited budget has no status quo: its one interactive line is
the what-if, at Hold steady until the slider moves. The all-jurisdictions
scope has no status quo either, because its network is larger than the one the
cited budget pays for. Its one line is the what-if too, but it starts at the
city's cited budget where there is one, so the tiles show how far that budget
would go over every owner's streets.

Forecast covers streets only, the network the cited budget and the solvency
headline describe. Parking lots and sidewalks have other owners and no cited
budget. The 25% and 50% runs appear in `pvmt forecast` and `forecast.json` for
each resource, and in `scenarios.json` for streets, parking lots and sidewalks
together.

## How spending moves condition

Each year a road class's **need** is the cost of holding it steady: treating
its scheduled 1/N slice at the cost of its condition. Condition responds
smoothly to spend on both sides of that need.

- **Below need**, spend recovers part of the year's decay, from none at $0 to
  all of it at full need.
- **Above need**, the extra money treats more pavement at the same cost, with
  diminishing returns. No surplus closes more than the strategy's efficiency
  times 1/12 of the class's gap to PCI 100 in one year. The 1/12 is the
  default cycle, whatever `treatment_cycle_years` says. A second need's worth
  gets about 63% of that ceiling, and three more needs' worth about 95%.
  Condition approaches 100 but never reaches it.

Better pavement is cheaper to treat. So a budget slightly above need improves
condition a little faster each year, and one slightly below loses it a little
faster: the network drifts away from the hold-steady point.

The budget is split across road classes in proportion to their need. The
**strategy** sets only how efficiently that money works:

| | Below need | Above need |
|---|---|---|
| Worst-first | 3.0 | 0.8 |
| Preventive-first | 4.5 | 1.2 |

A worst-first program at half its need recovers about 79% of a year's decay.
That level is set by six Bay Area cities' audited condition five years after
running at their cited budgets ([validation
§2](validation.md#budgeted-backtest)).

The 1.5× ratio between the strategies is an illustrative calibration
constant. It reflects the direction of the effect reported in
FHWA-HIF-12-042, that $1 of preventive maintenance avoids $6–$10 of future
reconstruction. It does not reproduce that ratio as a single-year spending
efficiency.

Today's budget, the comparison runs and the Hold steady mark are always
worst-first. The Strategy control moves only the What-if line.

## Area growth

Optional linear growth adds a fixed share of the starting area each year:

```
Area(y) = Area₀ · (1 + g · y)
```

`g` is `growth_rate`, default zero. A negative `g` models a shrinking
network, floored at zero.

Added area joins at the network's condition that year, with the same mix of
classes, not as new pavement. So a fast-growing city's later need is
overstated: at 4% a year, by about half in year 30 with no spending.

## Inflation

Every cost and backlog is at today's repair prices. What matters to a city is
not how fast prices rise but whether its budget keeps up. `excess_inflation`
is the gap between the two, `e` a year. In forecast year `y` a budget buys
`1 / (1 + e)^(y − 1)` of the work it buys in the first.

The default is one point (0.01): budgets grow, but prices grow a point a year
faster. That is the low end of what California's cities saw as a whole
([evidence](validation.md#inflation)). Against a budget
that keeps pace with prices, a gap of one point a year raises a typical city's
hold-steady budget by about 9%, two points by 18% and three by 29%.

The Full Funding and do-nothing runs do not depend on the gap. In Play, the
treasury refills with less each year.

## Solvency metrics (streets/roads only)

A city's streets are **solvent** when its current budget at least matches the
hold-steady budget. The figures below are computed on streets only, because a
paving budget is a street budget, from a worst-first run at the city's
configured budget.

**Hold-steady (break-even) budget.** The smallest constant annual budget
whose final deferred backlog is within a small tolerance of zero, found by
searching over budgets. It does not depend on the current budget, so it is
reported for every city. Read it precisely:

- The backlog only grows, so a near-zero final backlog means no year of the
  horizon defers more than a rounding error. The budget covers the costliest
  year of its own run, not the average year.
- It is one flat amount. A network with area growth needs more each year, so
  its break-even is sized for the larger late-horizon network, and in the
  early years the surplus raises condition.
- It is in today's dollars. Compare it with a current budget, not with a
  future year's appropriation ([Inflation](#inflation)).
- It is higher than most cities' own figures, most of all where streets are
  poor ([evidence](validation.md#eighteen-more-city-reports)). Most of those
  price an easier target (below). How much of the rest is the model's error
  and how much is the cities' is not known. A share funded or a gap worked out
  from it can make a city look worse off than its own engineers would say.

### Published upkeep costs

Some cities publish what it would cost to hold their streets' average PCI.
That is an easier target than hold-steady: a city can keep its average level
by letting failed streets wait, while the repairs it has put off pile up. Of
five reports that price both targets, four put holding the backlog at 1.2 to
3.3 times the cost of holding the average
([evidence](validation.md#eighteen-more-city-reports)).

So a published figure (`hold_pci_budget`) is a minimum, not the hold-steady
budget:

- **Below the modeled cost**, it is shown beside the headline with its source
  and changes nothing.
- **Above it**, the model prices that city too low. The city's road costs are
  all multiplied by one scale, so that the hold-steady budget comes out at the
  published figure and the score, charts, budget slider and Play agree with it.
  Parking and sidewalks are not scaled, and the tier prices shown are the ones
  before the scale. Since holding the backlog likely costs more still, the
  score is then if anything too high.

A figure qualifies when it is in the city's own report or presentation, dated
2019 or later, covers the whole city street network, and holds the average PCI
rather than a ride-quality index. The `published:` tag says which cities have
one.

### Funding gap and full round behind

**Funding gap.** `(break-even − current budget) / current budget`. Negative
when a city budgets at or above hold-steady. Needs a current budget.

**Full round behind** (`tipping_point_year`). The first forecast year in which the cumulative deferred
backlog reaches one full treatment cycle of deferred work: `N` times the
first year's scheduled need. Past it the city is a whole cycle behind and
does not recover within the model. Needs a current budget.

- A do-nothing network crosses around year `N`. A city funding a fraction `f`
  of each slice crosses around `N / (1 − f)`, though that rule of thumb is
  optimistic: an underfunded network's need rises, so the simulated year
  comes sooner.
- The headline names the year only when it falls within the horizon. Explore
  and Compare show "Not in N yrs" otherwise, for the configured horizon.
- It says nothing about condition. A city that starts in good shape can cross
  while its streets are still better than another city's today. The share
  funded is the primary signal.

Three caveats:

- The **deferred backlog is cumulative unmet need, not a recoverable
  balance.** Spending in a later year reduces new need but never pays down
  backlog already accrued. Read it as treatment value foregone to date.
- The reported **annual spend can be below the configured budget.** A class
  can use at most its need plus three more needs' worth in a year. Money
  beyond that would buy almost no condition, so it is not counted as spend.
- Break-even assumes worse pavement costs more to treat, which holds for the
  default tiers. A custom `cost_tiers` curve that violates it could make the
  search overstate the break-even budget. That is the conservative direction:
  it never understates the gap.

## Area figures

The site reports two areas:

- **Paved area** is the ground pavement covers: roads, parking and
  sidewalks buffered and unioned, so an overlap counts once. It is used for
  itself and for the city's **Paved Share**, which divides it by the city's
  area.
- **Maintained area** is the resources' areas summed as the forecast prices
  them, so a sidewalk beside a road counts in both. Everything priced or
  apportioned uses it.

Which resources maintained area sums depends on the figure. Compare and
Totals sum roads, parking and sidewalks. Forecast sums streets only. The
Map's colorings and per-resident figures sum the layers toggled on.

### The two scopes

*All owners* is every road, lot and sidewalk inside the boundary.
*City-maintained* leaves out what the tags say someone else keeps up:

- **Higher jurisdictions.** Motorways and trunk roads, and roads whose `ref`,
  `operator` or `network` names a federal, state or county system. A road
  signed for several routes goes with the highest. A historic designation
  names no current owner and is ignored.
- **Another country's routes**, where a border city's bbox reaches across the
  line.
- **Private pavement.** A service road that is not an alley, anything with
  access of `private`, `customers`, `permit`, `residents`, `employees` or
  `military`, and a parking lot with nothing to say it is public.

How access is read:

- A road or parking lot is judged on its access for motor traffic: the most
  specific of `motorcar`, `motor_vehicle`, `vehicle` and `access` that is
  tagged. A footway, path or cycleway is judged on `foot`, then `access`.
- A way closed outright (`access=no`) is private only when no tag opens it to
  buses, walkers or cyclists. A busway or pedestrianized street is public.
- A municipal operator or owner keeps restricted pavement the city's.

A parking lot is the city's only on evidence: a municipal operator or owner,
access for motor traffic of `yes`, `public` or `permissive`, or curbside bays
mapped as an area (`parking=street_side`, `lane`, `on_kerb`, `half_on_kerb`,
`shoulder`), which are part of the street. A lot that says nothing is private.
Across the corpus, 86% of the lot area no other rule claims has no access tag
and no operator, and counting it as the city's gave Emeryville, a town of
12,766, nine parking garages. No published figure checks either choice, so
this is a ruling, not a calibration.

Every other road counts as the city's, because nothing on it says otherwise.
A service road is the exception because it can be checked against the
lane-miles cities report: counting untagged service roads overstates them
([validation §1](validation.md#1-pavement-area)).

A signed county route (`CR`, `CTH`, `CH` and the like) is the county's in every
state. Who maintains one inside city limits is a matter of state law: New
Jersey and Minnesota counties keep theirs, while in California the city
usually does, apart from expressways such as Santa Clara County's. The rule
does not know the state, so it leaves out streets some cities maintain:
33,392 ways in 134 corpus cities, 1.4% as much pavement as the corpus's city
streets, and over 5% in 59 cities. In Livermore it is South Livermore Avenue
and part of Portola Avenue, 1.4% of the city's road area.

### What counts as a road

Only a surface vehicles drive along is measured. Some OSM `highway` values are
stored with a city's roads and left out of every road figure:

- things beside or on a road: `platform`, `elevator`, `bus_stop`, `crossing`,
  `traffic_island`, `traffic_calming`, `mini_roundabout`, `turning_loop`,
  `street_lamp`, `emergency_access_point`;
- places: `services`, `rest_area`, `trailhead`, `hitchhiking`;
- ways that are not there: `planned`, `demolished`, `destroyed`, `removed`,
  `razed`, `abandoned`, `disused`, `closed`, `no`;
- tracks that are not public roadway: `raceway`, `bus_guideway`, `escape`,
  `emergency_bay`, `via_ferrata`, `ladder`.

These are never fetched from OSM: `proposed`, `construction`, `bridleway`,
`steps`, `footway`, `cycleway`, `path`, `track`, `pedestrian` and `corridor`.
Any other value is measured, because an agency feed may use names of its own.

A road whose `surface` tag says it is unpaved is not pavement. It adds no
paved area and counts in no road length or mean width. The unpaved values are
`unpaved`, `gravel`, `fine_gravel`, `compacted`, `dirt`, `earth`, `ground`,
`grass`, `mud`, `sand`, `rock`, `pebblestone`, `woodchips` and `shells`, judged
on the first of a list. A road with no `surface` tag, or any other value, is
paved.

- Grading and re-graveling an unpaved street costs a city money that these
  figures leave out. In most cities unpaved streets would be well under 1% of
  the city's road area, but in a few small towns they are close to half.
- A gravel street nobody has tagged is still counted as pavement.
- Fire engines drive on unpaved roads, so [fire response](#service-coverage-fire-response)
  keeps them.

### Road classes and owners

Where two roads overlap, at an intersection or where one is drawn along
another, the shared pavement is counted once and belongs to the higher class
(motorway, trunk, primary, secondary, tertiary, residential, service).
Between two roads of one class it belongs to the higher level of government,
and to the city before a private owner. So a city street gives up its
crossing with a state arterial and keeps its crossing with a driveway.

Both scopes read this one split, so each scope's classes sum to its total and
no class or hex holds more city-maintained than all-owner area.

The split is drawn in plan and does not read `bridge`, `tunnel` or `layer`: a
street passing under a viaduct of a higher class loses the ground under it.

A paved road's length and mean width count the part inside the city boundary,
as its area does, so a class's area is about its length times its mean width.
That holds less well for a short link beside a road of a higher class, which
takes most of the link's pavement. It also fails where the city limit runs
along a street, since pavement inside counts though its centerline is outside,
and for the few roads mapped as areas, which have area but no length.

## Solvency Score

The road-budget coverage ratio, `current_budget / break_even_budget`, on a
0–100 scale, rounded down. 100 is funded
to hold the network steady, 50 needs twice today's budget. A city short of 100
has a modeled backlog of put-off repairs that grows, and a [published upkeep
cost](#published-upkeep-costs) can only raise the break-even budget. Explore
sorts by the score and Compare shows it.

- Over-funded cities cap at 100 for display but sort by their uncapped
  coverage.
- A city needs a cited `current_budget` to be scored. Without one it shows a
  dash and sorts last.
- A city whose budget is over **3×** its hold-steady cost is not scored. No
  city plausibly spends three times what its streets need, so the two likely
  cover different streets: private ones the forecast leaves out, or work
  beyond pavement. Its funding gap is the same ratio, so that is left out too.
  Its dollar figures still show, on their own rather than as a share.
- A city's tags say how good its data is
  ([the values](configuration.md#tags)). `Assumed PCI` means the forecast
  starts at the default PCI and the score rests on that assumption.

Each cited budget is graded by what its source covers
([Sources](configuration.md#forecast)):

| Grade | The cited figure is | Shown as |
|---|---|---|
| A | a recurring budget for the whole pavement program | `City budget` |
| B | recurring, but the source also pays for other street work | `City budget`, with what it covers among the sources |
| B | reported spending rather than a budget | `Reported spending` |
| C | one project's or year's estimate, or one line of the program | `Partial budget`: the city may spend more, so Forecast says "at least" |

**Reported spending.** California cities report their street spending to the
State Controller in one format. A California city with no cited budget is
scored on the FY2021–25 average of its patching, overlay and sealing, and
street reconstruction lines, if it reported spending in at least four of the
five years and no negative year. Its tag says `Reported spending`. How well the
reports match cited budgets is in
[validation](validation.md#reported-spending-against-cited-budgets).

A broad capital category, one grant line, or a figure that bundles sidewalks
in an unknown share is not cited at all: it is not comparable with a
roads-only need, and it bounds nothing. ADA curb ramps
rebuilt as part of resurfacing are not bundled sidewalk work: federal law
requires them whenever a street is resurfaced, so a resurfacing budget that
includes them stays comparable
([why](#bare-construction-cost-vs-loaded-program-cost)).

**A tag on Compare** is its typical city: for each figure, the median over the
cities that carry the tag and have the figure. The column says how many that is
when some lack it. Each figure's median is taken on its own, so a column is no
one city, and its budget over its hold-steady cost need not equal its score. A
city not a full round behind within the forecast counts as later than any year
in it. The per-area charts take the median year by year, and the road-class bars average
each class's share, so that they add up to 100%.

## Parking space estimate

Parking figures are an estimated vehicle capacity for mapped lots and
garages. Per lot:

1. The OSM `capacity` tag, when it is a plain positive integer. Values like
   `yes`, `~50` or `50;60` are not counts.
2. Otherwise the footprint divided by **35 m² per space**. Planning
   references put a surface lot at 300–400 sq ft per space including aisles
   (VTPI). 35 m² sits in that range because a mapped polygon also takes in
   landscaped islands, internal drives and walkways. Each lot is rounded down
   to a whole space, and a lot counts at least 2.

Structures:

- A garage (`multi-storey` or `underground`) multiplies the footprint
  estimate by its tagged level count. An untagged garage counts as one deck.
- Rooftop parking is one deck whatever the building under it.
- A multi-storey garage or rooftop deck mapped inside a surface lot is taken
  out of that lot's area first. The minimum of 2 does not apply to what is left
  of a lot more than half covered.
- An underground garage holds spaces but adds no paved area.
- So does a lot whose `surface` tag says it is unpaved, by the [rule for
  roads](#what-counts-as-a-road).

Lot estimates are apportioned onto hexes by the fraction of each lot inside
the hex, and the city total is the sum of those shares, consistent with the
paved-area totals.

Limitations:

- Only `amenity=parking` polygons count. On-street parking is not estimated,
  and lots mapped as a single node are not ingested.
- Two overlapping surface lots are each counted whole, unlike paved area,
  which unions overlaps.
- `capacity` tags are sparse, so most lots use the area rule.

### Kinds of parking

Parking is also stored by kind, from the `parking` tag: surface, no value
(mostly unlabeled surface lots), street-side bays mapped as an area,
multi-story, rooftop, underground and other.

- A kind's **spaces** and **ground area** are clipped to the boundary. The
  kinds' spaces sum to the city's. Their areas need not sum to its paved
  area, which counts shared ground once.
- A kind's **number of lots** cannot be clipped, so a lot counts when the
  center of its footprint is inside the boundary.
- The spread of lot sizes covers surface lots only. A garage's footprint is
  one deck, and a row of bays is not a lot.

## Color by

The map's **Color by** selector offers every per-hex metric available for the
city, and the legend shows each one's definition. What is worth knowing
beyond the legend:

- **Maintained share** adds each toggled resource's share of the hex and caps
  the total at 100%, so where a sidewalk overlaps a road the hex reads a
  little high. The city's Paved Share uses the paved area instead
  ([Area figures](#area-figures)).
- **Year-1 need** is one year's share of the treatment cycle, before any
  backlog, shared among hexes by area.
- **Road width** is the width the road area is computed from, each road
  counted by its length in the hex.
- **Width measured nearby** is the share of the hex's road length whose width
  comes from a measurement of that street, a namesake, or its nearest
  measured neighbors. A city with no measurements does not offer it.

The maintained share, maintained area, parking and year-1 need colorings are
computed in the browser over the resources toggled on. The width colorings
are of the city's own roads whatever is toggled. Stored metrics, such as
fire response and population, can paint hexes that hold no pavement.

Colors compare across cities. The band edges of a share, rate or width are the
same in every city. Those of a total inside a hexagon (people, homes, parking
spaces, maintained area, year-1 need) scale with the area of the city's
hexagons, which run from about 60 m to 400 m on a side, and are then rounded.
In imperial units the area, density and width edges are rounded too. Fire
response time is the exception: its bands start at the covered threshold,
which a `[[services]]` override moves.

## Population, per-resident and per-home figures

Population, housing units and density come from 2020 Census blocks. Each
block's people and homes are spread onto the hexes it overlaps in proportion
to overlapping area. That assumes people are spread evenly within a block.
Blocks are small, so this moves people only within a block and never changes
the city total. Density divides a hex's population by its own area after
clipping, so edge hexes are not understated.

**Per-resident and per-home figures** on the Map divide the whole city's
maintained area, or its year-1 need, by the residents or the homes of the
same hexes, over the resources toggled on. Homes are the Census count of
housing units, so an empty home counts as one.

- Facts' People figures divide paved area instead, with shared ground counted
  once, whatever layers are on. Summary's "Needed per resident" divides the
  hold-steady budget, for streets only.
- They are not offered per hex. A hex holds a few dozen residents, so
  shopping, industrial and park hexes would read blank or enormous.
- The year-1 need is the first year's work, before any backlog, not a
  recurring upkeep cost.
- The figures set 2020 counts against today's roads, so fast-growing areas
  read high.

## Service coverage (fire response)

The **Fire response time** coloring paints each hex with an estimated response
time from the nearest fire station. It is computed, not observed. A hex's
value is a turnout time plus the travel time over the road network to the
first point an engine reaches on any road inside the hex.

**Stations.** OSM `amenity=fire_station` features, plus hand-placed
`[[cities.facilities]]`. Stations are fetched up to 5 km beyond the city's
bbox, so a neighbor's station across the line serves the hexes it is nearest
to. 5 km is the 240 s travel threshold at 75 km/h.

**Road graph.** The city's stored roads, joined to the public roads in the
same margin. Ways that share an OSM node join there.

- A segment costs its length over the road's `maxspeed` when that is a
  number from 5 to 200 km/h, else a per-class free-flow speed
  (`internal/services/speed.go`). These are near posted limits rather than
  emergency speeds: intersections and turns roughly offset the exemption.
- `oneway` is respected.
- Ways closed to traffic are left out, unless they admit emergency vehicles.
  An emergency access road (`service=emergency_access`) does, unless it is
  tagged `emergency=no`.
  Private (gated) ways stay in, as engines carry the gate codes.
- Agency centerlines carry no `maxspeed` and never share a vertex with OSM.
  A city routed over them gets no margin roads, and an outside station counts
  only within 500 m of the city's own roads.

**Placement.** Each station is placed at the nearest point along a road,
preferring the main network over a closer unconnected stub. A station farther
than 500 m from any road is ignored with a warning.

**Timing a hex.** Turnout is 80 s (NFPA 1710).

- The time is to first arrival anywhere in the hex, not at its center. The
  road nearest a center is often a driveway or a private campus road that
  joins the streets far away.
- A hex with no road an engine reaches (a park, a hillside) is timed to the
  nearest reachable point along a road within 300 m of its center. It reads
  slow because an engine can only stop at that road.
- An edge hex counts only the roads inside what remains of it after clipping,
  so a sliver is not timed to a road across a river.

**Freeways.** A motorway or ramp passing through a hex does not count as
reaching it, and no station or hex center is placed on one while another road
is within reach. A freeway carriageway is one-way with no frontage, so a
point placed on it would be reachable in one direction only. Trunk roads,
often surface arterials, are not excluded.

**Display.** Five bands of total time, starting at turnout plus the 240 s
first-engine travel time (NFPA 1710), then two-minute steps.

- A hex with no road within reach is blank.
- A hex with a road that no station can drive to (a disconnected fragment, a
  one-way trap) is blank too, but counts as **unreachable**: the "within
  threshold" share is of every hex with a road within reach.
- The median and range are over the hexes that were reached.
- The summary counts the stations that are nearest to at least one hex, and
  how many lie outside the boundary.
- The Map draws the stations under the fire response coloring, and under any
  other when Layers turns them on. Clicking one lists the hexes it is nearest
  to, the residents in them, and the median and range of their response
  times, and outlines those hexes.

**Incomplete station lists.** A station missing from OSM reads as a slow
neighborhood. The summary carries the caveat "Station list from OpenStreetMap
may be incomplete" when no station inside the city serves it, or when the
stations inside number fewer than 2 per 100,000 residents, about the 5th
percentile of the showcase cities, where cities known to be missing stations
sit. The caveat is a prompt to check the list, not a finding: a city served
under contract by a county or a neighbor can rightly have none inside.

Not modeled: traffic, signals, unit availability, dispatch time, apparatus
type, and grade separation beyond what OSM encodes.

## Assumptions and limitations

- Initial PCI is a chosen stand-in, not a field measurement.
- Decay rates are continental-US averages.
- No network effects are modeled: detours, closures, project bundling.
- A hex averages the streets in it: one badly deteriorated street among three
  good ones reads as a moderately deteriorated hex.
- All costs are at today's prices, with no discounting, and by default
  budgets grow a point a year slower than prices ([Inflation](#inflation)).
- Treatment effectiveness is an efficiency factor on how much condition a
  dollar buys, not a post-treatment PCI bump.
- Boundaries are OpenStreetMap's. Where OSM lags the Census, a city is
  smaller than its legal limits, and where OSM maps a consolidated
  government, the city is that whole area.
- Where OSM maps few parking lots or sidewalks, that layer's figures
  undercount the city.
- Jurisdiction is read from tags ([Area figures](#area-figures)), so it is as
  good as the tagging. A city lot with no owner or public access tag counts
  as private, and so does a service road the city maintains, which understates
  city-maintained area. A private lot tagged open to the public counts as the
  city's, which overstates it. A county route a city maintains counts as the
  county's. An unsigned county or state road counts
  as a city street.
- Output is a planning-grade estimate, not an engineering specification.

## References

- **FHWA-RD-01-156**, *Long-Term Pavement Performance*, Federal Highway
  Administration. Per-class decay rates.
- **FHWA-HIF-12-042**, *Pavement Preservation: Preserving our Investment*,
  Federal Highway Administration. Direction of the preventive-first
  efficiency adjustment.
- **NFPA 1710**, *Standard for the Organization and Deployment of Fire
  Suppression Operations… by Career Fire Departments*. The 80 s turnout and
  240 s first-engine travel time.
- **VTPI**, Litman, T., *Transportation Cost and Benefit Analysis II: Parking
  Costs*, Victoria Transport Policy Institute. The 300–400 sq ft per space
  rule.
- **Asphalt Institute MS-2**. Hot-mix density.
- [OpenStreetMap contributors](https://www.openstreetmap.org/copyright).
  Road, parking, sidewalk and fire-station geometry (ODbL).
