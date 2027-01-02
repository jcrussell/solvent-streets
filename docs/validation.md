# Validation: forecast outputs against real city data

Do pvmt's dollar and timeline figures land near what real cities publish?
This page compares each stage of the [model](methodology.md) against
published figures for eight Alameda County cities: Oakland, Berkeley,
Fremont, Hayward, Livermore, San Leandro, Pleasanton and Dublin. Berkeley is
the one city that publishes the full set: PCI, budget, backlog, treatment
output and condition distribution. Every figure has a [source](#sources).

## Summary

| Stage | Result | Evidence |
|---|---|---|
| Pavement area | Matches two published areas | with measured widths Berkeley's area is 2% over its published ~3.3M m² and Albany's 0.5% under its 0.48M m²; Berkeley's is 31% under on tags alone (§1) |
| Pavement area, other cities | In line with the eight | 77 more Bay Area cities: median 16.9 ft per lane-mile against 17.7, a mark set beforehand (§1) |
| Decay form | Sound | the do-nothing curve is a lower bound on every city (§2) |
| Decay rate | Not verifiable from public data | published PCI already includes maintenance (§2) |
| Spending response | Set by five-year budgeted history | six cities at their cited budgets: RMSE 4.2 PCI (§2) |
| Spending response, held out | Passes a mark set beforehand, narrowly | 63 Bay Area cities on the spending they reported: 83% within 6 PCI; one city decides whether it beats predicting no change (§2) |
| Spending response, stop-start cities | Misses a mark set beforehand | 16 cities with a year or two of no reported paving: 69% within 6 PCI, 3 PCI low (§2) |
| Price level | Not half as high; could be twice | the reported-spending backtest rules out halved prices, not doubled ones (§2) |
| Unit costs | Set to what cities pay | the medians of 23 to 29 cities' own street prices (§3) |
| Amount of work scheduled | Too much on poor networks | at their own prices, about right for five cities at PCI 70 and over, 2.6 to 5.6 times too high for four below, Berkeley included (§6) |
| Condition spread | Partly corrected | pricing a single average understates cost by 24–27% (the real spread costs 32–37% more); the default spread recovers much of it, and comes 11% under Oakland's surveyed one (§4) |
| Treatment cycle | Matches published cadences | N = 12 sits inside the 10–14-year cycles cities report (§5) |
| Break-even budget, three California cities | **Misses a mark set beforehand** | San Diego 6% under, Albany 29% under, Long Beach 43% under (§6) |
| Break-even budget, 18 city reports | **Misses a mark set beforehand** | typically 1.8 times what the city publishes; 8 of 18 within a factor of 1.5 (§6) |
| Break-even budget, Berkeley | Inside its ±25% gate | $4.46/m²·yr against the cited $5.5; $15.0M against the cited $18.3M (§6) |

The solvency model comes 18% under Berkeley's hold-steady figure, which its
cycle was set from, and under three other California cities' by 6 to 43%.
Against 18 more cities' own reports it is typically 1.8 times too high, and
further off the worse the streets are. Read the solvency dollars as
an upper estimate for most cities, not a budget line item. The area rests on
street widths measured from aerial imagery ([widths](widths.md)).

## Method

Area and cost figures come from `all ingest` and `all compute` on the Alameda
County cities of [`examples/bay-area-ca`](../examples/bay-area-ca/pvmt.toml),
with Overpass as the only road source and each city's measured widths
imported between the two. The `initial_pci` values there match the MTC 2024
table. Cohort area does not depend on the hex edge.

The solvency figures in §6 come from `TestBreakEven_PublishedCities`, which CI runs
([§7](#7-what-is-gated-and-what-remains-open)).

The paved areas it prices (`internal/forecast/testdata/break_even_reference.json`)
and the road classes of the budgeted backtest
(`internal/forecast/testdata/mtc_budgeted_backtest.json`) come from the
newest snapshot of these cities. Integration tests check both against a
computed database and rewrite them with `-update`; they also log the tables
and figures on this page, which are kept up to date by hand
([CONTRIBUTING.md](../CONTRIBUTING.md#releasing-and-publishing-the-showcase)).

## 1. Pavement area

Does buffering centerlines by width recover real pavement area? MTC publishes
**lane-miles**, a count of travel lanes. The tool measures curb-to-curb
pavement, which includes parking lanes, shoulders and turn pockets, so its
area should come out somewhat larger.

Tool area is each city's city-maintained road area.

| City | Tool area | MTC lane-mi | Implied ft/lane-mi | vs 12-ft travel lane | Streets measured |
|---|---|---|---|---|---|
| Oakland | 151.5M sf | 2,052 | 14.0 | 1.16× | sample |
| Berkeley | 36.2M sf | 450 | 15.2 | 1.27× | every street |
| San Leandro | 35.9M sf | 394 | 17.3 | 1.44× | sample |
| Livermore | 67.2M sf | 734 | 17.3 | 1.45× | every street |
| Pleasanton | 49.4M sf | 520 | 18.0 | 1.50× | sample |
| Hayward | 65.6M sf | 681 | 18.3 | 1.52× | sample |
| Dublin | 34.6M sf | 350 | 18.7 | 1.56× | sample |
| Fremont | 110.3M sf | 1,095 | 19.1 | 1.59× | sample |

Tool area is 1.1–1.6× the bare travel-lane area, lowest in the dense grids
(Oakland, Berkeley) and highest in the suburban networks, where streets carry
parking lanes, shoulders and turn pockets beside their travel lanes.

**Berkeley** is the one of the eight that publishes a curb-to-curb area, about
3.3M m². The tool's 3.36M m² is 1.8% over it. The reader that measured
Berkeley's streets was refitted without them, so it had never seen them. The
published figure is itself a round one.

**Albany**, next door, publishes 5,158,526 sq ft (479,000 m²), its lengths and
widths field-measured in 2021. The tool's 477,000 m² is 0.5% under it, with
89% of its street length read from imagery.

**Livermore** publishes no area. There the reader, refitted without Livermore,
gives a city area 0.8% under the one from widths an AI agent read off the same
imagery street by street ([how good the reader
is](widths.md#how-good-the-reader-is)).

**Tags alone are much narrower.** Most residential streets carry no `width`
or `lanes` tag and take a 5.5 m default, against a measured 9.2 m in Berkeley
and 10.4 m in Livermore. On tags alone Berkeley's area is 2.29M m², 31% under
its published figure.

**The sampled cities are less certain.** In Berkeley and Livermore every
eligible street was measured: 91% and 93% of the four classes' length has a
width of its own, and the rest is filled. In the other six about 120 streets
were, and the rest are filled from those ([sampling
error](widths.md#sampling-error)).

**Service roads.** City-maintained area leaves out service roads other than
alleys ([scopes](methodology.md#the-two-scopes)). In these eight cities the
streets alone carry 0.93 to 1.21 times the lane-miles each city reports to
MTC, and 1.03 to 1.81 times once service roads with no `service` tag are
added.

### Lane miles in the other cities

Do the other Bay Area cities look like these eight? For the 77 with road areas
in the backtest data below, area was divided by MTC's 2024 lane miles
(`TestLaneMiles_RoadArea`). The pass mark was written down first: a median
within 10% of the eight's (15.9 to 19.4 ft), and 80% of cities within 12 to
21 ft.

It passes: the median is 16.9 ft and 97% are within 12 to 21. Two fall
outside, Gilroy at 21.6 ft and Rio Vista at 34.4 ft, whose road area is
therefore suspect. The check compares cities with each other, so an error the
eight share, such as a network longer than the one a city reports, would not
show.

## 2. Decay: form and rate

The model is `PCI(t) = PCI₀·e^(−k·t)` per road class. The table below is
arithmetic, not a model run: each city's 2019 MTC PCI decayed for five years
at the aggregate road rate, k = 0.035 (a residential street alone decays at
0.040), against the audited 2024 value.

| City | PCI 2019 | Predicted 2024 (do-nothing) | Audited 2024 | Residual | Implied real k |
|---|---|---|---|---|---|
| Oakland | 53 | 44.5 | 58 | −13.5 | −0.018 (improved) |
| Berkeley | 57 | 47.8 | 56 | −8.2 | +0.004 |
| Fremont | 73 | 61.3 | 71 | −9.7 | +0.006 |
| Hayward | 70 | 58.8 | 73 | −14.2 | −0.008 (improved) |
| Livermore | 79 | 66.3 | 75 | −8.7 | +0.010 |
| San Leandro | 57 | 47.8 | 57 | −9.2 | ~0.000 |
| Pleasanton | 79 | 66.3 | 76 | −9.7 | +0.008 |
| Dublin | 85 | 71.4 | 78 | −6.6 | +0.017 |

Every city beat the do-nothing curve, by 7–14 PCI over five years. That is what
the curve should do. It answers "what if spending stopped", while the audited
series reflects the maintenance cities actually did. The **form** is therefore
a sound lower bound.

The **rate** cannot be checked from this data, for two reasons. MTC's PCI is a
three-year moving average imputed by StreetSaver's own model. It also embeds
maintenance: even Dublin, the one sustained decliner, decays at an effective
k ≈ 0.017, because it still maintains its streets. Checking the rate needs raw
field surveys over a documented low-spend period. Until then, this data gives
no grounds to tune `decay_rate` per city: the observed rates are maintenance,
not deterioration.

### Budgeted backtest

Six cities in the table above cite a roads budget. Each is run worst-first at
that budget for five years from its 2019 PCI, as the dashboard's "Today's
budget" line runs it, on its city-maintained road classes from the §1 compute
(`internal/forecast/testdata/mtc_budgeted_backtest.json`, gated by
`TestBacktest_BudgetedFiveYears`).

| City | Budget | PCI 2019 | Predicted 2024 | Audited 2024 | Residual |
|---|---|---|---|---|---|
| Oakland | $60.0M | 53 | 52.7 | 58 | −5.3 |
| Berkeley | $15.0M | 57 | 58.3 | 56 | +2.3 |
| Hayward | $10.1M | 70 | 68.3 | 73 | −4.7 |
| Livermore | $4.85M | 79 | 75.8 | 75 | +0.8 |
| Pleasanton | $4.8M | 79 | 77.0 | 76 | +1.0 |
| Dublin | $3.7M | 85 | 85.1 | 78 | +7.1 |

RMSE 4.2 PCI.

Every city but Berkeley and Dublin runs below its hold-steady need here, so
this mostly tests the
partial-funding response: how much of a year's decay a budget short of need
recovers.

- That response and the decay rate trade off almost one for one over five
  years, so the data cannot set both. The decay rates stay at their
  LTPP-derived values, and the response's strength (the worst-first
  efficiency, 3.0) was fitted on these six cities, at prices of $5, $50 and
  $150 per m². It was not refitted when the prices changed.
- Oakland and Hayward improved on budgets the model reads as underfunded, so
  they stay about 5 PCI low. Today's budgets stand in for
  2019–24 spending, and MTC's three-year average smooths the 2024 value.
- The gate fits and checks the same six cities, so it guards against a
  regression rather than validating independently.
- Spending above need is barely tested: only two budgets cover their need, and
  only just.

### Backtest on reported spending

The gate above has six cities, and today's budget stands in for what they
spent. This one gives the model the paving spending each Bay Area city
reported to the State Controller for each of FY2020 to FY2024, starts it at the
city's 2019 score, and compares its fifth year with the 2024 score. 68 cities
reported spending in every year. The five of them that the response was fitted
on are left out, which leaves 63. Every setting is the default. The pass mark
was written down before any run (`TestBacktest_ReportedSpending`):

| Test | Pass mark | Result |
|---|---|---|
| Median residual | within 3 PCI | +0.06 |
| Cities within 6 PCI | at least two thirds | 83% |
| Rank correlation of predicted and actual change | at least 0.3 | 0.38 |
| RMSE | below predicting no change (6.2) | 5.2 |

It passes. The prices were since set from city price lists (§3), not from this
test.

The shuffles, the earlier window and the spending-line checks below were run at
prices of $5, $50 and $150 per m². What each city spent carries real information: giving cities each
other's spending per m² did as well on neither the correlation nor the RMSE in
any of 1,000 shuffles, and with nothing spent the model runs 10 PCI low.

These were looked at after the result, except the lines and timing checks,
which were planned:

- **The last test hangs on one city.** Larkspur rose from 52 to 87. Without it
  the RMSE is 4.4 against 4.3 for no change, a fail. The other three tests hold.
- **An earlier window agrees.** From 2017 to 2022 on FY2018 to FY2022 spending
  (55 cities), 82% are within 6 PCI, the correlation is 0.49 and the RMSE is 5.7
  against 7.0; without Larkspur, 5.0 against 5.5. The two windows share three
  years, so this is not a second independent test.
- **The spending lines matter.** Adding "Other Street Purpose Maintenance"
  drops the correlation to 0.27, under the mark. Shifting the spending a year
  either way still passes.

So on these 63 cities the model is typically within a few points and has some skill at telling
which cities gain and which lose, but for most cities "no change" is about as
good a five-year guess. The test is of prices, repair cycle, wear rate and spending
response together, and cannot say any one of them is right. MTC's scores are
three-year averages, partly modeled.

### What the backtest can rule out

A pass means little if a wrong model would pass too. The same 63 cities were
rerun with one thing changed at a time (`TestBacktest_WhatItRulesOut`). A
change counts as ruled out if it misses the pass mark above and its RMSE is
worse than the default's in at least 95% of 2,000 resamples of the cities. That
rule was fixed first; the spending and scores had already been seen.

| Change | Median residual | Within 6 PCI | Correlation | RMSE | Worse than default | Ruled out |
|---|---|---|---|---|---|---|
| none (default) | +0.06 | 83% | 0.38 | 5.20 | | |
| prices × 0.5 | +3.58 | 68% | 0.41 | 6.02 | 99% | yes |
| prices × 0.75 | +1.54 | 81% | 0.39 | 5.32 | 78% | no |
| prices × 1.5 | −1.46 | 79% | 0.41 | 5.53 | 94% | no |
| prices × 2 | −2.35 | 75% | 0.43 | 5.99 | 99% | no |
| decay × 0.5 | +1.81 | 87% | 0.37 | 5.13 | 34% | no |
| decay × 1.5 | −1.64 | 78% | 0.40 | 5.83 | 100% | no |
| straight-line spending response | −2.89 | 78% | 0.43 | 6.25 | 100% | yes |

- **It bounds one side only.** With the rest of the model as it is, prices
  half as high, or a response with no diminishing returns, do not fit. Prices
  twice as high, or wear half as fast or half as fast again, do. The
  backtest does not confirm the price level or the decay rate.
- **No default was changed.** Slower wear scores slightly better, but prices,
  wear and response trade off, and tuning to this data would leave nothing to
  check against.
- **It beats a simple rule, though not decisively.** Low scores tend to rise
  and high ones to fall. That tendency, estimated on 2013 to 2018 scores alone,
  gives an RMSE of 6.09 and a correlation of 0.14; it does worse than the model
  in 90% of resamples. Without Larkspur, its 4.70 and the model's 4.36 both
  trail no change, 4.34.

### Cities the backtest left out

Sixteen cities were left out above because they reported no paving in one or
two of the five years. They had not been looked at, so they were run once, as
a holdout (`TestBacktest_Holdout`). The mark was a median residual within
3 PCI and at least 11 of the 16 within 6.

**It misses.** The median residual is −3.17, 11 of 16 are within 6, and the RMSE
is 7.2 against 6.0 for no change. The model runs low on these cities.

Looked at afterwards, at prices of $5, $50 and $150 per m²: with the same dollars spread evenly over the five years,
13 of 16 are within 6 and the median residual is −2.0, though the RMSE, 6.5, is
still worse than no change. Either the empty years are gaps in reporting or in
the timing of the books, or the model is too hard on a city that paves in some
years and not others. This data cannot say which. The site's forecasts hold a
budget constant, so they do not meet the second case.

### A forecast frozen for 2027

Everything above looks back at scores already published. On 2026-12-30 a
forecast was frozen for scores that do not exist yet
(`internal/forecast/testdata/mtc_forecast_2027.json`): 92 Bay Area cities, their
2024 scores and road areas, and for 79 of them a 2027 score if they keep
spending what they reported on average over FY2020 to FY2024.

When MTC publishes 2027 scores, the first to share no year with 2024's:

1. Take the model at commit 709c8a8f, every setting the default, worst-first.
2. Run it three years from the 2024 score on the paving spending each city
   reported for FY2025, FY2026 and FY2027, in the same lines as above.
3. Score the cities with spending above zero in all three years.

It passes only if all five hold: median residual within 2 PCI; two thirds of
cities within 4; rank correlation at least 0.3; RMSE below no change; and RMSE
below the tendency of scores to even out, frozen as change = 7.334 − 0.1104 ×
score.

## 3. Cost basis: bare construction vs. loaded program cost

The default tiers are $5, $35 and $125 per m² for preventive work,
rehabilitation and reconstruction: the typical prices in cities' own reports
([below](#what-cities-pay-on-their-own-streets)). Here they are set against three
other sources: Caltrans bid prices, which are bare construction; historical FHWA
guidance; and Berkeley's StreetSaver schedule, which is
[loaded](methodology.md#bare-construction-cost-vs-loaded-program-cost) with
ADA, soft-cost and contingency allowances.

The conversions used are 1 lane-mile = 5,886 m² and 1 SY = 0.836 m².

| Tier | Default | Caltrans bare bid | FHWA historical | Berkeley StreetSaver (loaded) |
|---|---|---|---|---|
| Preventive | $5 | slurry ~$3.6; crack seal ~$1 | slurry $4.5–5.5 (2009) | slurry/micro $10–14; heavy preventive $24–32 |
| Rehab | $35 | mill + 2″ overlay ≈ $30–45 | mill-and-fill $18–41 (2009) | overlay / mill-and-fill $62–124 |
| Reconstruction | $125 | removal + full depth ≈ $120–200 | — | full reconstruction $196–287 |

The tiers match **bare construction** bids, and sit about 2 to 3.5 times below
Berkeley's **loaded** program costs. Every shipped example runs on them, so Compare sets
cities against each other at one price: a city's own tiers or
`cost_multiplier` need a cited source, and none has one yet.

### What cities pay on their own streets

Highway bids are a loose guide to local streets, where jobs are small and the
pavement thin. Cities' own pavement reports list what they expect to pay. Two
readers took the prices from each report separately. The defaults are the
medians, to the nearest $5. All three were set this way at once, and no
hold-steady cost or PCI result was used to choose them. Each city counts once, at its median price for local streets. The
Fresno County cities, whose reports come from one joint program, count as one.

| Per m² | Default | Cities | Lower quartile | Median | Upper quartile |
|---|---|---|---|---|---|
| Seal coat | $5 | 23 | $3.2 | $5.3 | $10 |
| Overlay | $35 | 29 | $27 | $35 | $48 |
| Reconstruction | $125 | 24 | $70 | $125 | $202 |

Counting each Fresno County city by itself puts the overlay median at $41. The reports run from 2015 to 2026, no index
was applied, and some prices include design and contingency while others do
not. Berkeley is the most expensive city in all three rows, at $41, $148 and
$318.

**Why the tiers are not loaded.** This section compares *per-treatment
unit costs*. §6 compares *whole-program annual dollars*, which is what the
site publishes. At that level the default tiers already come out above what
most cities publish (§6). A city whose program costs genuinely run higher has
`cost_multiplier` (see the
[methodology](methodology.md#bare-construction-cost-vs-loaded-program-cost)).

### Inflation

By default the forecast assumes repair prices grow one point a year faster than
street budgets (`excess_inflation` 0.01). The comparisons on this page leave
inflation out. What prices and budgets have done:

| Growth per year | 2018–19 to 2024–25 | 2019–20 to 2024–25 |
|---|---|---|
| Building costs (California Construction Cost Index) | 6.7% | 7.4% |
| California cities' street revenue, all cities together | 5.7% | 5.4% |
| **Gap** | **1.0** | **2.0** |
| Street revenue, median city | 6.6% | 6.0% |
| Street spending, all cities together | 6.0% | 6.0% |

Each pair of years is two fiscal years added together. Revenue leaves out bonds
and investment gains.

- **The default is the low end for cities together.** The median city did
  better, with a gap of 0.1 to 1.4 points. Cities differ widely: a quarter's
  revenue grew about 2% a year or less, and a quarter's over 11%.
- **The price index is a stand-in.** It tracks building costs in Los Angeles
  and San Francisco, not paving, and is matched to fiscal years only roughly.
  Over the longer run from 2016 to 2025 it rose 5.3% a year.
- **Cities plan for less.** Of 54 cities whose own pavement reports state the
  price inflation their plans assume, 33 use 3% a year, and the range is 2% to
  5%. About a dozen of them are in the one Fresno County program.
- **The years are unusual.** They include the price jump of 2021 to 2023 and
  new state fuel-tax money, so they say little about the next 30. No
  comparable figures for cities outside California were found.

## 4. Condition spread

A real network is a distribution of conditions. Cost rises convexly as PCI
falls: the tier midpoints anchor PCI 85 at $5, PCI 55 at $35 and PCI 20 at
$125. So pricing the network at its *average* PCI understates the
area-weighted cost of the real spread. Here is what each published
distribution costs, against pricing at its mean. It was worked out at $5, $50
and $150; at the default prices, which rise more steeply, the gap is wider:

| City (source) | Avg PCI | cost(mean) | cost(distribution) | Real spread costs more by |
|---|---|---|---|---|
| Berkeley, area-weighted (2022 PMP) | 55 | $50.0/m² | $65.8/m² | +32% |
| MTC Bay Area, lane-mile (2024) | 67 | $32.0/m² | $44.0/m² | +37% |

The failed tail drives it. Berkeley's 24.5% "Failed" share supplies $37 of its
$66 per m². The gap is zero when a distribution sits inside one linear band,
and it grows as the distribution straddles the PCI-55 kink. It is also
sensitive to how the distribution is weighted. San Francisco's segment data
gives +5% against its length-weighted mean and +91% against its segment-count
mean, so only the official, internally consistent distributions are
tabulated.

The forecast prices an assumed spread around the configured average (see the
[methodology](methodology.md#condition-spread)). It moves Berkeley's
break-even from about $3.5 to $4.5 per m² a year. A single-peaked spread
cannot reproduce a barbell, though, so the correction is partial.

Oakland publishes the condition of each street segment, so there the spread
can be checked (`TestConditionSpread_AgainstOaklandSurvey`). Its 2024 survey
averages PCI 61.7 by area, with 15% of the area below 25 and 29% at 85 or
more. The table prices that network three ways at the default costs:

| Starting condition | Hold-steady, $/m²·yr | Against the survey |
|---|---|---|
| each segment as surveyed | $3.92 | |
| assumed spread around the survey's average | $3.47 | −11% |
| every street at the average | $2.54 | −35% |

So the spread recovers about two thirds of what the average alone misses, and
what is left is smaller than the uncertainty in the unit costs (§3). This is
one city, whose survey areas come from its own section widths rather than
this project's.

### Starting condition

A city with no cited PCI starts at 70. That was the middle of the 142 example
cities that cited one when it was chosen (2026-12-22). The 36 added since are a
check on it, and it holds:

| | Cities | Mean | Quartiles | At 85 or above | Average miss from 70 |
|---|---|---|---|---|---|
| cited when 70 was chosen | 142 | 67.9 | 62 / 69.5 / 75 | 3 | 7.5 |
| added 2026-12-31 | 36 | 66.3 | 60.75 / 68 / 73.25 | 0 | 7.0 |
| all cited | 178 | 67.6 | 61 / 69 / 74.75 | 3 | 7.4 |
| outside California | 46 | 68.1 | 63.25 / 69.5 / 74 | 2 | 7.2 |

The default was 85 before that, which missed the first 142 by 17.1 points on
average. A miss of 7 on average means a city tagged Assumed PCI can easily be
10 points off either way. The cited cities are those that publish a figure, and
132 of the 178 are in California, so they are not a random sample.

The 36 come from the cities' own reports, memos and web pages. Each is a
measured average for the whole city network, from 2015 or later, and two
readers working separately found the same figure in the document. Press
articles, forecasts and figures for main roads only were left out.

Most cited figures are averages a city or region published. For 19 cities the
average is this project's own, taken over the street segments in a public map
layer from the city or its survey contractor, weighted by area where the layer
gives widths and by length otherwise. A layer was used only if it covers the
city's network, says when the condition dates from, and does not fill unrated
or merely planned streets with a perfect score. Eight of 29 candidates failed.
On 14 cities that already cited a published figure, the same averaging came
within about 4 points for ten and 7 to 8 points off for four, some of them from
surveys in different years.

## 5. Treatment cycle

Cities treat a slice of their network each year, not the whole of it. The
evidence on cycle length:

- Berkeley treats 31.9 of its 448.7 lane-miles a year at its $15M budget, 7.1%
  a year, which is a ~14-year cycle. It frames its goal as "PCI 75 in 14
  years".
- Dublin states slurry seals every 5–8 years (arterials) or 6–10 years
  (residential), and overlays every 15–20 years.

The model schedules 1/N of the network each year, with N = 12, the middle of
the 10–14-year municipal range (see the
[methodology](methodology.md#treatment-cycle)). The cycle has to be in the
model. Pricing the whole network every year (N = 1) multiplies every
break-even by 12, which would put Berkeley at about $54 per m² a year against
its real $5.5. The threshold for a full round of repairs behind would
shrink to a single year's need, which a city funding only a small share of it
crosses within a year or two, so the metric could not tell cities apart. With the cycle,
`tipping_point_year` separates the underfunded cities from the funded ones.

## 6. How the cost and cycle are anchored

The break-even budget scales exactly as cost ÷ N, so the cost level and the
cycle length can't be told apart from dollar figures alone: a 2.5× lower cost
gives the same break-even as a 2.5× longer cycle. Breaking the tie needs an
anchor that is not in dollars. That anchor is the **physical paving cadence**.
Berkeley (PCI 55, a published deferred backlog of $259.8M) treats its network
on a 14.1-year cadence at $15M a year. Its $18.3M hold-steady budget buys
proportionally more, a cadence of 14.1 × 15 / 18.3 ≈ 11.6 years, which is the
model's N = 12. With the cycle fixed there, the cost level is no longer free:

- The default tiers with the §4 spread give **$4.46/m²·yr**, against Berkeley's
  cited **$5.5** ($18.3M over 3.3M m²). Without the spread they give about $3.5.
- Loaded tiers (~2.5×) would give ~$11, which only N ≈ 24 could match, and
  that contradicts the published cadence.

So the default prices, spread and cycle come 18% under Berkeley's published
cost: $15.0M on the tool's area (§1) against $18.3M, at the decay rate the
reference data gives Berkeley (below). That is the expected direction, since
Berkeley pays the highest prices of any city collected (§3).

`go test ./internal/forecast -run TestBreakEven_PublishedCities -v` prints this
for Berkeley and five more cities with committed reference data. Its figures are not the
dashboard's. It prices each city as one residential cohort at the paved area
and decay rate in that file, with 0.5% annual growth over 25 years, where the
dashboard prices each road class at the configured settings. The file gives
Berkeley and Oakland a decay rate of 0.045 and Hayward 0.040, against the
residential default of 0.040, and cites no source for them. §2 finds no
grounds to tune the rate per city, so the Berkeley comparison rests on that
choice too.

### Other cities' hold-steady figures

Three more California cities publish what holding their condition would cost.
Each was run from its own report's PCI, over the report's own years, on its
city-maintained road classes, with every setting the default and no growth
(`TestCityReports`). The mark was written down first: at least two
of the three within 25%, and all within a factor of 1.5.

| City | PCI | Published, per year | Model | Model against published |
|---|---|---|---|---|
| Albany | 56 | $2.8M, 2022–26 | $2.0M | −29% |
| San Diego | 65 | $180M, FY2027–36 | $170M | −6% |
| Long Beach | 61 | $95M, FY2028–32 | $54M | −43% |

**It misses both.** One city is within 25%, and Long Beach is 1.75 times the
model. How far to trust the comparison:

- **Albany was not a blind test.** Its own figure per m², $5.84, was seen before
  the run and is close to Berkeley's at nearly the same PCI.
- **The figures are not alike.** Long Beach's allows for inflation,
  complete-streets and safety work, which the model leaves out. Albany's prices
  include design, ramps and contingency. San Diego and Long Beach publish no
  pavement area, so an error in the tool's area would show up here as cost.
- **It tests the product of prices and cycle**, as Berkeley does, not either
  alone.

### Eighteen more city reports

About 500 links to city pavement reports were collected by web search and 404
downloaded. Eighteen cities' own reports, from 2015 or later, give all three
things a direct test needs: a measured average PCI, a yearly cost to hold it,
and the pavement area both cover. Two readers worked separately on each. The
model priced each report's own area from its own PCI over its own years, with
every setting the default (`TestCityReports`). Using the report's
area takes the tool's area error out.

The mark and the list were written down before the run: a median of model over
published between 0.75 and 1.33, and at least half the cities between 0.67 and
1.5. **It misses both.** The median is 1.82, and 8 of 18 are in the band.

| City | PCI | Published, $/m²·yr | Model, $/m²·yr | Model ÷ published |
|---|---|---|---|---|
| Salem, NH | 80 | 2.26 | 1.54 | 0.68 |
| Gardena, CA | 81 | 2.06 | 1.48 | 0.72 |
| Veneta, OR | 84 | 1.32 | 1.21 | 0.91 |
| Oxnard, CA | 67 | 2.63 | 2.83 | 1.08 |
| Dunwoody, GA | 75 | 1.73 | 1.97 | 1.14 |
| Rohnert Park, CA | 66 | 2.27 | 2.95 | 1.30 |
| Sierra Madre, CA | 77 | 1.36 | 1.80 | 1.33 |
| Lomita, CA | 75 | 1.49 | 1.99 | 1.34 |
| Hermosa Beach, CA | 70 | 1.56 | 2.49 | 1.60 |
| West Covina, CA | 71 | 1.15 | 2.35 | 2.04 |
| Signal Hill, CA | 74 | 1.01 | 2.10 | 2.08 |
| Glendale, AZ | 58 | 1.57 | 3.96 | 2.52 |
| Cincinnati, OH | 61 | 1.40 | 3.59 | 2.57 |
| Manhattan, KS | 70 | 0.96 | 2.49 | 2.60 |
| West Linn, OR | 65 | 1.02 | 3.08 | 3.01 |
| Oak Harbor, WA | 78 | 0.46 | 1.69 | 3.67 |
| Berwyn, IL | 54 | 1.11 | 4.46 | 4.04 |
| South Gate, CA | 52 | 0.86 | 4.78 | 5.58 |

Where the miss is:

| | Cities | Published, median | Model ÷ published, median |
|---|---|---|---|
| PCI 75 and over | 6 | $1.55 | 1.03 |
| PCI 65 to 75 | 8 | $1.32 | 1.82 |
| PCI under 65 | 4 | $1.26 | 3.31 |
| California | 9 | | 1.34 |
| elsewhere | 9 | | 2.57 |
| reports by one firm, Bucknam | 6 | | 1.69 |

- **Condition is the main pattern.** The model charges far more to hold a poor
  network than a good one. The cities' own figures hardly change with
  condition, and across the 18 the two do not rank alike (rank correlation
  −0.14).
- **Berkeley is an expensive anchor.** Its $5.5 per m² is over twice the
  highest of the 18.
- **The reports price an easier target.** Most hold the average PCI while the
  backlog grows. Five reports price both. Holding the backlog costs four of
  them 1.2 to 3.3 times as much (Tucker GA, Payson AZ, Federal Way WA, East
  Point GA), and Augusta GA 0.6 times. In the model the two targets cost the same, and so do both repair
  orders, so it cannot show the cheaper one. That was worked out after the
  miss and does not excuse it.
- **Not all of the gap need be ours.** A consultant's forecast is also a
  model, and dollars run from 2017 to 2026 with no index applied. Neither
  comes near a factor of two for the typical city.

Nine reports were left out by the rules, for ride quality in the index, a cost
for part of the network, a press source and the like. They miss the same way,
at a median of 2.34. Eleven Fresno County cities give a cost but no area in
their own reports. With areas from the county council's 2025 memo their median
is 1.13, again worst where streets are worst.

**Price or amount of work?** Eight of the 18 reports, and Berkeley's, also list
the city's own repair prices. Pricing each network at its own prices leaves
the amount of work the model schedules as the main thing under test
(`TestCityReports_OwnPrices`, run after the miss, with no mark):

| City | PCI | Model ÷ published, default prices | Its own prices |
|---|---|---|---|
| Veneta, OR | 84 | 0.91 | 0.58 |
| Salem, NH | 80 | 0.68 | 0.96 |
| Oak Harbor, WA | 78 | 3.67 | 1.45 |
| Dunwoody, GA | 75 | 1.14 | 0.93 |
| Hermosa Beach, CA | 70 | 1.60 | 1.14 |
| West Linn, OR | 65 | 3.01 | 3.94 |
| Cincinnati, OH | 61 | 2.57 | 5.58 |
| Berkeley, CA | 55 | 0.79 | 2.56 |
| Berwyn, IL | 54 | 4.04 | 2.75 |

With price settled, the model is about right for the five cities at PCI 70 and
over (median 0.96) and 2.6 to 5.6 times too high for the four below. So it
schedules far more work on poor networks than cities plan for. **That the model
is near Berkeley is two errors canceling:** prices well below Berkeley's, and
too much work. Nine cities is few, and only four are in poor condition.

No default was changed on this result.

**The limit.** The anchor rests on Berkeley, the only city found with an
independent budget, hold-steady cost and cadence, and the 18 reports say it is
not a typical one. Dublin cross-checks the
cadence only.
The decay rate (§2) and the condition spread (§4) cannot be identified
separately from this data.

### Reported spending against cited budgets

160 California cities with no cited budget are scored on what they reported to
the State Controller
([rule](methodology.md#solvency-score)). The FY2021–25 averages were set
against the budgets this project cites:

| | Cities | Reported ÷ cited: quartiles | Within 1.5× | Within 2× |
|---|---|---|---|---|
| all with a cited budget and a match | 26 | 0.39 / 0.89 / 1.40 | | |
| those passing the rule | 21 | 0.65 / 1.00 / 1.49 | 11 | 16 |

The typical city agrees, but one city's score can be off by a factor of two or
more. Two cautions:

- The source failed the test set for it before the data was read: at least 90%
  of the 219 California cities had to report spending in four of the five
  years, and 84% did. The rule in use, which judges each city by itself, was
  written after seeing that, so the second row is not an independent check.
- Cities book the work differently. Oakland reports much of its maintenance on
  a line this average leaves out, and comes to 0.41 of its cited budget. A few
  very small or lumpy cities come out implausibly high per m².

## 7. What is gated, and what remains open

`TestBreakEven_PublishedCities` runs offline, from committed data that cites a
source on every row. CI fails if Berkeley's break-even leaves a ±25% band
around its published figure. The other cities are context and are not gated,
because none has an independent hold-steady figure in that file.

The band is wide on purpose: the model is calibrated on one city, with an
unverifiable decay rate and an assumed spread. The gate exists to catch a
change to the cost level or the cycle that moves the dollars by a factor.
Separately, `internal/forecast/backtest_test.go` holds Berkeley's $/m²·yr to
within 25% of $5.5.

Four things remain open:

- **Road width.** Measured widths are checked against two published
  areas, Berkeley's and Albany's, and against lane miles elsewhere, and six of the eight cities are measured on a sample (§1) ([what
  is not tested](widths.md#what-is-not-tested)). These eight cities are all
  measured. A city with no measured widths is priced on other cities' mean
  widths ([how far off](widths.md#no-readings)).
- **Cost level away from Berkeley.** The break-even is nearly twice what most
  cities publish, and the gap grows as condition falls (§6). How much of that
  is the model's error is not known. At cities' own prices the excess is in
  the amount of work scheduled on networks below about PCI 70.
- **Decay rate.** It needs raw field-survey PCI over a low-maintenance period
  (§2).
- **Real condition distribution.** Ingesting measured per-segment PCI would
  replace the assumed spread (§4), and would allow a calibration that rests on
  more than one city.

## Sources

All accessed 2026-06-27 unless noted.

| # | Source | Used for |
|---|---|---|
| 1 | MTC PCI tables (`mtc.ca.gov`), 2015/2016/2018/2019/2021/2022/2023/2024 | §2 decay series, reported-spending backtests and frozen forecast; provenance |
| 2 | MTC 2024 PCI table, "Total Lane Miles" column (`mtc.ca.gov`) | §1 area |
| 3 | Caltrans Contract Cost Database (`sv08data.dot.ca.gov`), 2022–2026 | §3 bare bid prices |
| 4 | FHWA `FHWA-HIF-10-020` (2010), `fhwa.dot.gov` | §3 historical costs |
| 5 | Berkeley StreetSaver unit-cost schedule (2022 PMP "Table 1", `berkeleyca.gov`) | §3 loaded municipal cost |
| 6 | City of Berkeley 2022 PMP / PTAP-23 Final Report (`berkeleyca.gov`) | §5 cadence; §6 anchor |
| 7 | Berkeley PMP condition categories and MTC 2024 Figure 1 (`mtc.ca.gov`) | §4 distributions |
| 8 | SF DataSF Streets PCI scores (`data.sfgov.org`) | §4 weighting caveat |
| 9 | Hayward FY2026 Pavement Improvement Project (`hayward-ca.gov`) | §2 Hayward budget |
| 10 | Dublin Pavement Resurfacing, stated cycles (`dublin.ca.gov`) | §5 cadence; §2 Dublin budget |
| 11 | Pleasanton FY23/24–26/27 CIP, programs 24503 and 24504 (`cityofpleasantonca.gov`), accessed 2026-06-28 | §2 Pleasanton budget |
| 12 | California State Controller, Street Expenditures (`bythenumbers.sco.ca.gov/d/kpck-fpqv`), accessed 2026-12-22 | §2 reported-spending backtest; §3 inflation (spending); §6 reported spending |
| 13 | City of Albany 2021 PMP Update, March 2022 (`albanyca.gov`), accessed 2026-12-30 | §1 area; §6 hold-steady cost |
| 14 | City of San Diego Pavement Management Plan, FY26 Update, §4.4 (`sandiego.gov`), accessed 2026-12-30 | §6 hold-steady cost |
| 15 | City of Long Beach, Pavement Management Program page (`longbeach.gov`), accessed 2026-12-30 | §6 hold-steady cost |
| 16 | Pavement reports of the 18 cities in §6 and the cities priced in §3, and the Fresno Council of Governments' 2025 regional update, collected 2026-12-31 | §3 prices and inflation; §6 hold-steady cost |
| 17 | California Department of General Services, California Construction Cost Index (`dgs.ca.gov`), December to December; 2021–2025 from the department's page, 2016–2020 from web search results, 2027-01-02 | §3 inflation |
| 18 | California State Controller, Street Revenues (`bythenumbers.sco.ca.gov`), accessed 2026-12-22 | §3 inflation |

MTC table URLs, all under `mtc.ca.gov/sites/default/files`:

- 2024: `/documents/2025-11/PCI_table_2024_data_11-10-2025.pdf`
- 2023: `/documents/2024-10/PCI_table_2023_data_10-30-2024.pdf`
- 2021: `/documents/2022-10/PCI_table-2021_data.pdf`
- 2019: `/PCI_table_2019_data.pdf`

The scores and lane miles of the 2015, 2016, 2018, 2019, 2022 and 2024 (January
2026 update) tables are in `internal/forecast/testdata/mtc_pci.json`, with each
file's name and SHA-256. Between those editions only 2018 scores were revised,
by up to 4 points in 63 of 109 jurisdictions.

Berkeley report: `berkeleyca.gov/sites/default/files/documents/City of
Berkeley_2022 PMP Update_PTAP 23 Final Report.pdf`.
