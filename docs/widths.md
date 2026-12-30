# Widths: how street widths are measured, and how far to trust them

pvmt turns a road centerline into pavement by buffering it to a width. This
page is the evidence for where that width comes from: what is measured, by
what, how well each step was checked, and what has not been checked.

- How a road with no reading is filled is in
  [methodology](methodology.md#road-widths), and how the code stores widths in
  [architecture](architecture.md#measured-widths).
- What they do to a city's area and budget is in
  [validation](validation.md#1-pavement-area).
- To measure a city, skip to [Running it](#running-it).

## Summary

- A street's width is read curb to curb off public aerial imagery (NAIP) by a
  fitted program, the *reader*.
- The reader was fitted on about 5,300 crops read by AI agents and 4,800 crops
  whose curbs come from cities' own pavement polygons. The agents were checked
  against hand measurements.
- A city is measured on every street or on a sample of about 120. Other
  streets are filled from those.
- A city with no measurements takes the mean width of each road class across
  30 cities.

How far to trust it:

- **One street:** about 0.9 m off against cities' own pavement polygons,
  correlating 0.82 with the polygon width. Part of that is the polygons' own
  error.
- **A measured city's road area:** a spread of about 6% between cities, which
  sampling more streets does not reduce.
- **A city with no measurements:** off by 11% rms, and high on average.
- **The best check of a whole city** is Berkeley's published pavement area,
  which measured widths come within 2% of.

The chain is hand, then agent, then reader, and each link is looser than the
table suggests. Read the sections behind the rows.

| Step | Checked against | Result |
|---|---|---|
| Agent on 15 cm imagery | hand, Boston, 44 crops | lean −1.01 m, mean difference 1.31 m; on the 36 that agree within 1 m, +0.04 m and 0.25 m |
| Agent on NAIP | hand, Boston, 27 crops | lean −1.86 m, mean difference 2.35 m, median 0.60 m |
| Agent on NAIP | hand, Vallejo, 18 crops | lean +0.41 m, mean difference 0.97 m |
| A forest fitted on agents alone, on NAIP | agents on the same crops, each city held out, 2,721 crops | lean −0.16 m, mean difference 1.18 m, median 0.63 m |
| The same, city road area | agents, 30 cities each held out | ratio mean 1.00, sd 4.8% on the crops agents read, 6.1% on all sampled streets |
| Reader, every street of a city | agents' readings and fill, Livermore | area ratio 0.99 |
| Reader, every street of a city | Berkeley's published area | 1.8% over |
| Reader on NAIP | city pavement polygons, 12 cities, each held out, 20,280 crops | mean difference 1.28 m |
| Reader, street width | the same, 1,233 streets of 3 or more points | mean difference 1.05 m; road area ratio 0.97 |
| Reader, street width | polygons of 8 cities in no fit, 831 streets, each city's mean offset removed | 0.71 m; city street area within 2% in 5 of 8 |
| The forest built in, six folds each held out | polygons of 8 cities it is fitted on, 825 streets | mean difference 0.99 m, correlation 0.79; road area ratio 1.00, sd 6.2% between cities |
| The stored run | polygons of 12 cities in no fit, 1,233 streets | mean difference 0.92 m, correlation 0.86; road area ratio 0.96 |
| 120 sampled streets and the fill | the reader's fuller reading, 14 cities | 1.9% median error of city road area (simulated) |
| Cross-city mean, no readings | the city's own readings, 19 pilot cities | 11.0% rms error, +7.3% on average |

## What is measured

The width is the paved surface between curb faces at one point on the street,
parking and cycle lanes included. Where OpenStreetMap maps a street as two
one-way lines, each line's width is its own carriageway, from the outer curb
to the median.

- A measuring point is at least 15 m from a junction.
- The reader looks 22 m to each side of the mapped line. A side with no curb
  in that reach is not read, and nor is a crop with blank imagery in it.
- Streets are the four classes a city mostly owns: residential, tertiary,
  secondary and primary, and only the segments compute counts as the city's
  own. Service roads, links, motorways and trunks keep widths inferred from
  their tags. Compute uses no reading of a road of those classes, so a street
  retagged to one since it was read keeps its tags' width and fills no
  neighbor.
- A `width` tag from the 2007 MassGIS import, on most streets of the
  Massachusetts cities, is a right-of-way width, so compute drops it.

## Imagery

Streets are read on NAIP, the US Department of Agriculture's aerial program,
in color infrared, from a public ArcGIS image service. NAIP is in the public
domain. It is flown at 60 cm a pixel in some states and years and 30 cm in
others, mostly from May to September with trees in leaf.

**Coverage.** Before any imagery is fetched, the service's catalog says which
flights cover a city's points. The USDA's service held nothing of the cities
tried in Arizona, Colorado, Maryland, Washington state, Alaska and Hawaii, nor
of Dover, Delaware, and only part of Washington, DC and Newark, Delaware.

**A second service.** Where the USDA's covers under 90% of a city's points,
the city is read on the GeoPlatform's NAIP mosaic, served by the Forest
Service, if that covers 90%. It holds an earlier flight of most places and of
states the USDA's lacks: 2023 in Arizona, Maryland, Delaware and Washington
state, 2021 in Colorado and 2022 in Hawaii, at 30 or 60 cm. Rasters coarser
than 60 cm do not count. A city's stored source names the service and the
flight dates. A city neither service covers, as in Alaska, is held back.
On 2,051 streets of 20 cities with curb polygons, read on both, the
within-city street error is 0.84 m on the USDA's flight and 0.88 m on the
GeoPlatform's (+0.04 m, 95% interval −0.01 to +0.10), and widths come out
0.03 m wider on average, from 0.45 m narrower to 0.41 m wider by city.

**Compression.** The USDA's service draws each picture as JPEG at quality 75. Read
from lossless pictures of the same flight, street widths come out the same
(within 0.001 m on average over 1,128 streets).

## From hand to agent to reader

### Hand against agent

The maintainer measured 50 Boston crops on 15 cm imagery by hand, and an agent
measured the same crops. Both read 44. The agent leans −1.01 m with a mean
difference of 1.31 m, which fails a 0.5 m test on primary and secondary
streets. The lean comes from 8 crops off by more than 1 m, 7 of them narrower:
on some the agent stopped at a parked-car or painted line, and on some the two
measured different things (a junction mouth, one carriageway against both). On
the other 36 the lean is +0.04 m and the mean difference 0.25 m.

The reader's teaching readings are a cheaper model's, which on the same
imagery is noisier (mean difference 0.49 m against 0.34 m on undivided
streets) and leaves more crops unread.

### Agents on NAIP

The teaching readings are on NAIP color infrared, to a written brief that
puts the curb beyond parked cars. Against hand:

- **Boston**, 27 crops both read: lean −1.86 m, mean difference 2.35 m,
  median 0.60 m. By street median on 27 undivided streets, with one street
  set aside: lean −0.22 m, mean difference 0.78 m. 13 of 50 streets went
  unread.
- **Vallejo**, 18 crops both read: lean +0.41 m, mean difference 0.97 m, 7
  off by more than 1 m.

So against a hand the agents are within about half a meter on average and
about a meter off on a single crop, with a few gross misses on wide streets.
Agents read about two crops in three and leave the rest, mostly under tree
canopy. Two agents reading the same crop differ by 0.33 m, and about one
reading in five is off by more than 1.5 m.

### The reader

For each quarter-meter column across the street, the reader summarizes the
imagery along the street. Going outward from the mapped line on each side, a
gradient-boosted forest of 300 trees scores each column as still pavement or
not, and the curb is put where the scores change over. Each column also
carries what the street's OSM tags say, what lies past the column's window,
and how the other side looks at the same distance.

The reader reports a confidence with each reading. A reading under the
confidence floor (the 20th percentile of confidence on held-out cities, 3.12)
is not used, and the street is filled as an unread one.

The forest is fitted on:

- the agents' crops of 30 cities and Livermore;
- 600 crops in each of eight cities whose curbs are where the city's own
  pavement polygons cross the crop, each weighted twice an agent's. The
  cities are Atlanta, Nashville, New York, Philadelphia, Providence, Raleigh,
  San Rafael and Tuscaloosa.

A polygon crop is kept only where both curbs are on the crop and its width is
2 m or more and at most 2.5 lanes of 3.5 m (14 m at least) where lanes are
tagged, or 25 m where not. A wider crop is a junction.

The forest is built into pvmt (`internal/streetwidth/model/forest.json.gz`),
and a run names it by the first digits of its hash.

## How good the reader is

**Which fit a figure is of.** The built-in forest was fitted by pvmt. Most
studies below used forests fitted to the same recipe on the same rows by
scikit-learn; a figure of the built-in forest says so. The two agree where
set side by side: each held out of six folds against the polygon curbs of the
eight cities in the fit, 825 streets, the built-in forest is 0.99 m off a
street and scikit-learn's 1.02 m, both correlating 0.789.

The forest was fitted on cells cut by resampling each crop, and the reader
cuts a crop's cells straight from the imagery tiles. Cut the reader's way,
92% of the teaching cells are the same and the rest one level of 255 off, and
a forest fitted on them scores as the built-in one does.

### Against the agents

With each of 30 cities held out in turn, a forest fitted on the agents alone,
against the agents on the same crops:

| Streets | Crops | Lean | Mean difference | Median difference | Within 1 m |
|---|---|---|---|---|---|
| All, mapped as one line | 2,721 | −0.16 m | 1.18 m | 0.63 m | 65% |
| Residential | 1,007 | +0.06 m | 0.83 m | 0.46 m | 75% |
| Tertiary | 803 | −0.22 m | 1.16 m | 0.67 m | 63% |
| Secondary | 557 | −0.25 m | 1.48 m | 0.87 m | 54% |
| Primary | 354 | −0.54 m | 1.72 m | 0.78 m | 57% |
| Mapped as two lines | 1,338 | −0.09 m | 1.20 m | 0.76 m | 60% |

The lean is over 0.5 m in 8 of the 30 cities (Chicago −0.78 m, Houston and
Cambridge +0.63 m), though every city's median is within 0.5 m.

The ratio of reader to agent road area has a standard deviation across cities
of 4.8% on the crops agents read (0.90 in Columbus to 1.12 in Houston), and
6.1% on all sampled streets, where the reader also reads streets the agents
left (0.89 in Minneapolis to 1.15 in Houston). **Sampling more streets does
not reduce this.** It is the main uncertainty in a measured city's area.

The built-in forest, taught by polygons as well, departs a little further
from the agents (mean difference 1.24 m), as it should where they are biased.
Where agents can read a crop it agrees with them in every polygon city
(median ratio 1.006, sd 0.022 across cities).

### Against a hand, and whole cities

- **Hand, Boston**, 36 crops: lean −2.22 m, median −0.36 m. On the 27 the
  NAIP agent read, the reader leans −1.97 m and the agent −1.86 m: the reader
  inherits its teachers' misses on wide streets.
- **Hand, Vallejo**, 23 crops: lean +0.78 m.
- **Livermore, every street.** The agents read 88% of street length and the
  rest was filled. The built-in forest, refitted without Livermore, gives 6.25
  km² of city road against the agents' 6.30 km², a ratio of 0.992.
- **Berkeley, every street**, by the built-in forest refitted without
  Berkeley: 3.36M m² against a published "about 3.3M m²", 1.8% over. The
  published figure is a round one, good to a percent or two. The agents' own
  widths would overshoot it by more.
- **MassDOT's road inventory surface width**, undivided streets. Boston, 38
  crops the agent could read: reader lean +0.49 m, mean difference 1.07 m; 20
  it could not: +1.09 m and 2.68 m. Cambridge, 41 crops: −1.49 m and 2.46 m.
  The inventory is not curb to curb everywhere.
- **Columbus**, streets with a surveyed `width:carriageway` tag: agents' NAIP
  readings exceed the tag by 1.80 m on 39 undivided streets. The tag is the
  traveled way without shoulders.

### Against cities' pavement polygons

Twenty cities publish their road surface as polygons that stop at the curb.
The polygons owe nothing to imagery or to a measurer. Each city is read by a
forest fitted without it. Twelve are Atlanta, Austin, Detroit, Milwaukee,
Nashville, New York, Philadelphia, Providence, Raleigh, Richmond, San Rafael
and Tuscaloosa. Eight are in no fit: Auburn, Benicia, Des Moines, Dixon,
Louisville, Suisun City, Tallahassee and Vallejo.

- **12 cities**, 20,280 crops: mean difference 1.28 m a crop; 1.05 m a street
  over 1,233 streets of 3 or more points; road area ratio 0.97.
- **8 cities in no fit**, 831 streets, each city's mean offset removed:
  0.71 m a street. Street area is within 2% of the polygons in five. The
  other three share one county layer that runs 6% wider than a hand
  measurement to the curb.
- **All 20**, by street with each city's means removed: the reading
  correlates 0.82 with the polygon width, and the polygon width rises 1.00 m
  for each meter of reading. So a street's reading is the best straight-line
  guess of its width.

**The pull toward the middle.** Turned the other way, the reading rises about
0.68 m for each meter of polygon width. The widest fifth of streets read 1.5
to 1.9 m narrow and the narrowest fifth 0.7 to 1.1 m wide, and a city's road
area comes out near right only where the two ends cancel. That is what a
calibrated reading that correlates 0.82 with the truth must do. A calibration
that straightens the line adds error to single streets (1.28 m a crop becomes
1.44 m with half the pull removed), so none is applied.

**The polygons are not exact either.** A comparison of three measures of the
same streets that lets each have its own error (triple collocation) puts the
reader's street correlation with an error-free width at about 0.86 (0.82 to
0.94) and its street error at about 0.9 m. Polygon residential widths sit on
a 2 or 4 ft lattice in 11 of the 20 cities. Des Moines's polygons leave out
paved shoulders, and some divided streets in Louisville are not split.

**City area is as close as this yardstick shows.** Against the polygons a
city's street area is off by about 6% rms, and 2% low pooled. The layers do
not all draw the same edge: Austin's is the back of the curb, about 20% wider
than agents read the same crops; the Solano County cities' 5 to 12% wider;
most others within 3%. Dividing each layer by the agents' reading of 35 of its
crops takes the spread between cities from 6.1% to 5.4% and the pooled
shortfall to nothing. About 4 to 5% is the reader's own lean by city, which no
image statistic tried predicts.

### Where the error comes from

- After the layers' conventions, a city's area error sits in the crops more
  than 3 m from the polygon. Agents cannot read 52% of those (canopy,
  shadow). Of the rest they side with the reader in 59% and with the polygon
  in 19%.
- Crops with parked cars read no narrower and no noisier than crops without.
- Two flights of one street, read by the same forest, differ by 0.9 m. So
  about a third of a street's error is the flight's own (shadow, canopy,
  registration), and two thirds is shared by any flight.
- **Resolution.** Five of the 30 teaching cities are flown at 30 cm. Against
  the agents the reader's road area is 3.6% ± 1.6 (one standard error) higher
  there than in the 60 cm cities. On three polygon cities with both flights of
  the same streets, the two read no differently in any consistent way, so the
  lean is not confirmed and not corrected for.
- **Curves and junctions** cost little. On the 20 polygon cities a crop whose
  street turns 20° or more is off by about 0.1 m more than a straight one, and
  a side street in the crop makes no difference. A street's median is no worse
  for having many bent crops. Every gate tried, leaving bent or junction crops
  unread, made street medians slightly worse, so there is none.
- **Widening pavement is left out.** Where a street widens inside a crop (a
  turn pocket, a merge lane), the reader takes the through width: 82% of such
  readings are at or under the narrow part. On the 20 polygon cities this
  leaves out about 1.5% of road area overall, and 4 to 14% on the tenth of
  streets with many widened crops. Point truth hides it, since points avoid
  junctions. Not corrected; leaving widened crops unread does not help,
  because the missing pavement is at the widened places themselves.

## From readings to a city

### Every street

A city with fewer than 400 candidate ways is read in full: each street at a
point every 30 m, taking the median of its readings over the confidence
floor. `--full` reads any city this way.

### A sample

Any other city is read by a sample of 120 streets, drawn across all four
classes with probability proportional to length.

- Each sampled street is read every 30 m along its whole length and takes the
  median, so a single spot under canopy or at a turn bay does not decide its
  width. Against blind estimates of 35 streets' whole-length width, the mean
  error is 1.33 m for the median along the street and 1.37 m for two points
  mid-street.
- Each reading is stored with the meters of street it stands for.
- Not every sampled street can be read: the stored cities read 101 to 120 of
  their 120, median 117.
- The sample's mean is a better class value than its median: over 55 cities
  read in full, city area error is 2.7% rms against 3.4%.

**Streets beside the sample.** The imagery fetched for a sample shows other
streets too, and those with at least two points read are stored as well (basis
`incidental`). They give their own street its width and feed the namesake and
neighbor fills, which in a simulation over the cities read in full cut the
error of unread streets' widths from 1.64 m to 1.24 m or less on average. They
are no sample of the city: in a pilot of ten cities they read tertiary streets
0.27 m wider than the sample and one-way secondary streets 1.2 m wider. So a
class's mean is of its sampled readings alone, where it has any.

### Readings that are not used

A reading over 25 m of a street tagged narrow (one-way, one to three lanes,
or residential with no lanes tag) is left unread
(`streetwidth.ImplausiblyWide`). In a review every such reading was wrong:
graded land, a parking aisle, the other carriageway, a curve.

Widths outside 3.5 to 25 m are reviewed by eye before a run is stored. In a
review of 327 such streets:

- over 25 m, 172 of 176 were right;
- under 3.5 m, 80 were right, 51 wrong and 20 unclear;
- of the 30 primary, secondary and tertiary streets read under 3.5 m, 26 were
  wrong.

Readings between 3.5 and 5 m have not been reviewed.

### Sampling error

Against a fuller reading by the same reader, the rms error of city road area
from sampling and filling, simulated:

| Sampled streets | Median over 14 cities | Largest |
|---|---|---|
| 60 | 2.9% | 4.7% |
| 120 | 1.9% | 3.5% |
| 240 | 1.4% | 3.2% |

It hardly grows with city size: at 120 streets, 1.3% under 200 km of street,
2.0% from 200 to 700 km, 2.3% above. A prior by region does no better than
one for the country.

These are errors against the reader's own reading, and if anything slightly
low: the simulated reading is quieter than a real one. They leave out the
reader's 5 to 6% city-level spread, which is larger. A fifteenth city,
Washington, DC, is left out because half its crops are blank; on the covered
half its error is 7.3% at 120 streets. Dallas's reference sample is less sure
than its standard error says (its two halves differ by 8.6%).

### No readings

A city with no imagery takes the cross-city mean of each class and direction
(`widthPrior`; 9.19 m for a two-way residential street). In a pilot of 19
cities outside the 30, set against each city's own readings through the real
compute:

- That mean alone is off by 11.0% rms of city road area, and by as much as
  17%. Widths inferred from tags are off by 27.5% rms.
- It is the closer of the two in 17 of the 19.
- It runs high: +7.3% on average, and high in 15 of the 19. Thirteen of the
  30 cities behind the mean are in California, where residential streets read
  about a meter wider than elsewhere.
- In 14 other cities, simulated, the figures are 10.9% rms and +3.6% on
  average.

## What is not tested

- **The reader against anything but its own teachers**, beyond 59 hand crops
  and 20 cities' pavement polygons. Five of the polygon cities are in
  California, where 13 of the 30 teaching cities are.
- **A published area outside California.** Berkeley and Albany are the only cities
  whose published areas have been set against measured widths, and Berkeley's
  is a round figure.
- **Divided streets.** Hand readings of streets mapped as two lines are 8
  crops in Vallejo.
- **Streets under canopy.** Agents skip them. On the crops agents skipped,
  the NAIP reader is 0.6 to 0.8 m wider than the same reader on sharp imagery
  in four cities of six, and its mean difference from agents on sharp imagery
  is 2.1 m. Where the reader itself abstains in Livermore, the
  fill is 1.5 m narrower than the agents' readings; those streets are 1.7% of
  length.
- **30 cm imagery** against anything but NAIP. All the cities with hand or
  sharp-imagery readings are 60 cm.
- **Wide arterials read narrow**: primary −0.54 m against agents, two-way
  secondary 8% low by area in Livermore, and the pull toward the middle
  above. Not corrected, because a calibration cannot undo it without making
  single readings worse. Against the polygons at 120,000 more points,
  multi-lane, one-way and divided carriageways read no narrower than
  residential streets of the same width. Gross narrow readings grow with
  width, and where two raters could tell, the polygon was wrong in 32 of 40
  such crops.
- **Known biases of the fill, not corrected.** Filling from namesakes and
  neighbors leaves the narrower streets to the class mean, about +0.5 to
  +1.3% of city area in Berkeley. Sampled streets the reader cannot read are
  wider than the ones it can, about −0.6% of city area.
- **Service roads and other unmeasured classes**, which keep widths inferred
  from tags.
- **A second flight.** Streets are read from one flight. On 11 polygon
  cities the median over two flights' points lowered street error by 0.06 m,
  which was not confirmed on other cities, and city area did not move.

## Running it

After a city's roads are ingested, from the directory of its config:

```
pvmt widths measure                                    # every configured city the run has not done
pvmt widths status --extremes extremes.csv             # what became of each city; the widths to look at
pvmt widths review --streets extremes.csv --out review # a page of those streets' crops with the curbs read
pvmt widths review --record extremes.csv               # the list back, each street's decision filled in
pvmt widths import                                     # store the run's widths
pvmt all compute
```

Each command's `--help` says what it takes, what `review` records and when
`import` holds a city. A run can be stopped and run again: a finished city is
skipped, and fetched imagery is kept. A sampled city takes about two minutes
and about 100 MB of imagery ([where](configuration.md#files-and-directories)).

A width outside 3.5 to 25 m is looked at before it is stored
([why](#readings-that-are-not-used)).

**Import after ingest, not before.** Readings are kept by road id, and a
re-ingest can change ids.

## Refitting the built-in reader (maintainer)

The marked curbs, grids and study records a refit needs are not distributed.
They are in the maintainer's data directory beside `tiles/` and `runs/`:
`refit/` holds the inputs, `notebook/` the decision logs and score tables of
every study behind this page, each of which wrote its rule before its result.

`pvmt widths fit` fits the forest on crops whose curbs are marked, by agents
or by `pvmt widths polygons`. These two commands, `--model` and
`--keep-grids` are hidden from `--help`. From `refit/`:

```
pvmt widths fit --labels labels-agents.csv --out fit --folds folds.csv \
    $(cat prepare.args) $(cat weights.args) $(cat polygons.args)
gzip -n -9 -c fit/forest.json > <repo>/internal/streetwidth/model/forest.json.gz
```

- `folds.csv` puts each set in one of six folds, a polygon city with the
  agents' set of the same city. `fit/report.txt` holds each fold's readings
  against the marks.
- The fit takes about eight minutes on eight cores and 3.3 GB of memory. What
  the flags and files mean is in `pvmt widths fit --help`.

The built-in forest is that fit's (sha256 of its JSON `f3aec8b038ae...`).
`TestLoadModel_EmbeddedIsPinned` pins it, so a new fit fails that test until
the pin, and this page, are updated.

**A new polygon city.** Measure it in a run with `--keep-grids`, then
`pvmt widths polygons` on its `work/<slug>/along.csv` gives its curbs. Add
its set to `prepare.args` (`--set`, `--cap <run_id>=600`), `weights.args`
(`--weight <run_id>=2`), `polygons.args` and `folds.csv`.
