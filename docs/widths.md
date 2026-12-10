# Widths: how street widths are measured, and how far to trust them

pvmt turns a road centerline into pavement by buffering it to a width. This
document is the evidence for where that width comes from: what is measured,
by what, how well each step was checked, and what has not been checked. How
compute uses the result is in
[architecture](architecture.md#measured-widths); what it does to a city's
area and budget figures is in [validation](validation.md#1-pavement-area).

The measuring is done by `pvmt widths` (`internal/streetwidth`). It is not
part of ingest or compute: a run reads cities' streets off aerial imagery and
writes a file of widths per city, and `pvmt widths import` stores them.

## Summary

- A street's width is read curb to curb off public aerial imagery (NAIP) by
  a fitted program, the *reader*.
- The reader was fitted on about 5,300 crops read by AI agents in 30 cities
  and Livermore and 4,800 crops whose curbs come from eight cities' own
  pavement polygons. The agents were checked against hand measurements of
  59 crops in Boston and Vallejo, and both agents and reader against the
  pavement polygons of 20 cities.
- A city is measured on every street or on a sample of about 120. Other
  streets are filled from those
  ([architecture](architecture.md#measured-widths)).
- A city with no measurements takes the mean width of each road class across
  30 cities.
- The chain is hand, then agent, then reader, and each link is looser than
  the summary rows suggest: read the sections behind them. Against 20
  cities' own pavement polygons a street's width, the median of its points,
  is about 0.9 m off, and correlates 0.82 with the polygon width; part of
  that is the polygons' own error. City road area against the polygons is 2%
  low pooled, with a spread of 6 to 7% between cities that is partly where
  each city's polygons draw the edge and partly the reader's own lean by
  city. The best check of a whole city is Berkeley's published pavement
  area, which measured widths come within 2% of; the others (a state road
  inventory in two Massachusetts cities, surveyed tags in Columbus) disagree
  by 0.5 to 1.8 m and do not measure quite the same thing.

| Step | Checked against | Result |
|---|---|---|
| Agent on 15 cm imagery | hand, Boston, 44 crops | lean −1.01 m, mean difference 1.31 m; on the 36 that agree within 1 m, +0.04 m and 0.25 m |
| Agent on NAIP | hand, Boston, 27 crops | lean −1.86 m, mean difference 2.35 m, median 0.60 m |
| Agent on NAIP | hand, Vallejo, 18 crops | lean +0.41 m, mean difference 0.97 m |
| Reader on NAIP | agents on the same crops, each city held out, 2,721 crops | lean −0.16 m, mean difference 1.18 m, median 0.63 m |
| Reader, city road area | agents, 30 cities each held out | ratio mean 1.00, sd 4.8% on the crops agents read, 6.1% on all sampled streets |
| Reader, every street of a city | agents' readings and fill, Livermore | area ratio 0.99 |
| Reader, every street of a city | Berkeley's published area | 1.9% over |
| Reader on NAIP | city pavement polygons, 12 cities, each held out, 20,280 crops | mean difference 1.28 m |
| Reader, street width | the same, 1,233 streets of 3 or more points | mean difference 1.05 m; road area ratio 0.97 |
| Reader, street width | polygons of 8 cities in no fit, 831 streets, each city's mean offset removed | 0.71 m; city street area within 2% in 5 of 8 |
| The forest built in, six folds each held out | polygons of 8 cities it is fitted on, 825 streets | mean difference 0.99 m, correlation 0.79; road area ratio 1.00, sd 6.2% between cities |
| The stored run | polygons of 12 cities in no fit, 1,233 streets | mean difference 0.92 m, correlation 0.86; road area ratio 0.96 |
| 120 sampled streets and the fill | the reader's fuller reading, 14 cities | 1.9% median error of city road area (simulated) |
| Cross-city mean, no readings | the city's own readings, 19 pilot cities | 11.0% rms error, +7.3% on average |

## What is measured

The width is the paved surface between curb faces at one point on the
street, parking and cycle lanes included. Where OpenStreetMap maps a street
as two one-way lines, each line's width is its own carriageway, from the
outer curb to the median.

A measuring point is at least 15 m from a junction. Around it a crop of
imagery is made with the street's mapped line marked, and for the reader a
grid of 48 transects across the street, each of 192 quarter-meter cells. The
reader looks 22 m to each side of the line; a side with no curb in that
reach is not read, and nor is a crop with blank imagery in it (the edge of a
flight beside the street).

Streets are the four classes a city mostly owns: residential, tertiary,
secondary and primary, and only the segments compute counts as the city's
own road surface. Service roads, links, motorways and trunks are not
measured; compute leaves them to their tags. A width tag from the 2007
MassGIS import, on most streets of the Massachusetts cities, is a
right-of-way width (40 ft on one-lane one-way streets), so compute drops it
and such a road takes its class's width.

## Imagery

Streets are read on NAIP, the US Department of Agriculture's aerial program,
in color infrared, from a public ArcGIS image service. NAIP is in the public
domain. It is flown at 60 cm a pixel in some states and years and 30 cm in
others, mostly from May to September with trees in leaf; some cities'
flights are in April or in October and November. The stored cities were
flown from April 2024 to November 2025: 330 at 60 cm, 49 at 30 cm and 3 at
both.

Before any imagery is fetched the service's catalog says which flights
cover a city's points. It held nothing of the corpus's cities in Arizona,
Colorado, Maryland and Washington state, of Dover, Delaware, or of Alaska
and Hawaii, and only part of Washington, DC and Newark, Delaware: 25 of the
corpus's 407 cities.

The service draws each picture as JPEG at quality 75 and the tile cache
keeps it at that quality. Read from lossless pictures of the same flight,
street widths come out the same (within 0.001 m on average over 1,128
streets), so nothing is lost to the compression.

## From hand to agent to reader

**Hand against agent.** The maintainer measured 50 Boston crops on 15 cm
imagery by hand and an agent measured the same crops. Both read 44. Over all
44 the agent leans −1.01 m with a mean difference of 1.31 m, which fails a
0.5 m test on primary and secondary streets. The lean comes from 8 crops off
by more than 1 m, 7 of them narrower: on some the agent stopped at a
parked-car or painted line, and on some the two measured different things (a
junction mouth, one carriageway against both). On the other 36 the lean is
+0.04 m and the mean difference 0.25 m.

That agent is not the one whose readings the reader was fitted on. Those are
a cheaper model's (Sonnet, high effort), which on the same imagery is noisier
(mean difference 0.49 m against 0.34 m on undivided streets) and leaves more
crops unread.

**Agents on NAIP.** The teaching readings are that model's on NAIP color
infrared, to a written brief that puts the curb beyond parked cars. Against
hand:

- Boston, 27 crops both read: lean −1.86 m, mean difference 2.35 m, median
  0.60 m. By street median on 27 undivided streets, with one street set
  aside, the lean is −0.22 m and the mean difference 0.78 m, 8 streets off by
  more than 1 m; 13 of 50 streets went unread.
- Vallejo, 18 crops both read: lean +0.41 m, mean difference 0.97 m, 7 off
  by more than 1 m. Tertiary streets lean +1.45 m on 4 crops. Streets mapped
  as two lines, 8 crops: lean +0.42 m.

So against a hand the agents are within about half a meter on average and
about a meter off on a single crop, with a few gross misses on wide streets.
Agents read about two crops in three and leave the rest, mostly under tree
canopy. Two agents reading the same crop differ by 0.33 m, and about one
reading in five is off by more than 1.5 m.

**The reader.** For each quarter-meter column across the street the reader
summarizes the imagery along the street; going outward from the mapped line
on each side, a gradient-boosted forest of 300 trees scores each column as
still pavement or not, and the curb is put where the scores change over. It
reports a confidence with each reading. Each column's row also carries what
the street's OSM tags say of it (lanes, turn lanes, one-way, parking sides,
sidewalks, bike lanes, speed limit, class, and the width tag where it is not
the MassGIS or Columbus one), what lies past the column's window (2 to 14 m
out: street-like or green, where the next street-like run starts, how much
vegetation or shadow runs up to it), and how the other side looks at the same
distance. A reading under the confidence floor (the 20th percentile of
confidence on held-out cities, 3.12) is not used, and the street is filled
as an unread one.

The forest is fitted on the agents' crops of 30 cities and Livermore and on
600 crops in each of eight cities whose curbs are where the city's own
pavement polygons cross the crop's ruler, each polygon crop's rows weighted
twice an agent's. The polygon cities are Atlanta, Nashville, New York,
Philadelphia, Providence, Raleigh, San Rafael and Tuscaloosa. A polygon crop
is kept only where both its curbs are on the ruler: not where the line is
off the layer's pavement or the pavement runs past the ruler's end. Where a
twin carriageway shares the surface, the crop is kept with its half. Its
width must then be 2 m or more and at most 2.5 lanes of 3.5 m (14 m at least) where the
street's lanes are tagged, or 25 m where not; a wider crop is a junction.
It is
built into pvmt (`internal/streetwidth/model/forest.json.gz`); a run names
it by the first digits of its hash.

## How good the reader is

**Which fit a figure is of.** The forest built in was fitted by pvmt itself.
Most studies below used forests fitted to the same recipe, on the same rows,
by scikit-learn, and were not repeated; a figure of the forest in use says
so. The two fits agree where they are set side by side: each held out of six
folds and read against the polygon curbs of the eight cities in the fit, 825
streets, the forest built in is 0.99 m off a street and scikit-learn's
1.02 m; both correlate 0.789 with the polygon width, with road area ratios
of 0.996 and 0.995 and spreads between cities of 6.2% and 6.4%.

The forest was fitted on cells drawn by resampling each crop to 960 by 960
pixels and averaging; the reader takes a crop's cells straight from the
imagery tiles, at ten places a cell. Cut the reader's way, 92% of the
teaching cells are the same and the rest one level of 255 off, and a forest
fitted on them scores as the built-in one does (1.01 m a street,
correlation 0.789, area ratio 0.996).

**Against the agents.** With each of 30 cities held out of the fit in turn,
a forest fitted on the agents alone against the agents on the same crops:

| Streets | Crops | Lean | Mean difference | Median difference | Within 1 m |
|---|---|---|---|---|---|
| All, mapped as one line | 2,721 | −0.16 m | 1.18 m | 0.63 m | 65% |
| Residential | 1,007 | +0.06 m | 0.83 m | 0.46 m | 75% |
| Tertiary | 803 | −0.22 m | 1.16 m | 0.67 m | 63% |
| Secondary | 557 | −0.25 m | 1.48 m | 0.87 m | 54% |
| Primary | 354 | −0.54 m | 1.72 m | 0.78 m | 57% |
| Mapped as two lines | 1,338 | −0.09 m | 1.20 m | 0.76 m | 60% |

The lean is over 0.5 m in 8 of the 30 cities (Chicago −0.78 m, Houston and
Cambridge +0.63 m), though every city's median is within 0.5 m. The ratio of
reader to agent road area has a standard deviation across cities of 4.8% on
the crops agents read (0.90 in Columbus to 1.12 in Houston) and 6.1% on all
sampled streets, where the reader also reads streets the agents left (0.89
in Minneapolis to 1.15 in Houston). **Sampling more streets does not reduce
this.** It is the main uncertainty in a measured city's area. The forest in
use, taught by polygons as well, departs a little further from the agents
(mean difference 1.24 m), as it should where they are biased; where agents
can read a crop it agrees with them in every polygon city (median ratio
1.006, standard deviation 0.022 across cities).

**Against a hand, and whole cities.**

- Hand, Boston, 36 crops: lean −2.22 m, median −0.36 m. On the 27 of them
  the NAIP agent read, the reader leans −1.97 m and the agent −1.86 m: the
  reader inherits its teachers' misses on wide streets.
- Hand, Vallejo, 23 crops: lean +0.78 m.
- Livermore, every street. The agents read 88% of street length and the rest
  was filled. Through the real compute the forest in use, refitted without
  Livermore, gives 6.25 km² of city road against the agents' 6.30 km², a
  ratio of 0.992. The forest fitted on the agents alone, never on Livermore,
  gave 6.33 km², 1.005; by class its ratio was 1.02 for residential and 0.95
  for secondary, two-way secondary streets alone 0.92.
- Berkeley, every street, by the forest in use refitted without Berkeley:
  3.36M m² against a published "about 3.3M m²", 1.9% over. The forest fitted
  on the agents alone, never on Berkeley, gave 3.29M m², 0.3% under. On the
  37 Berkeley streets the agents also read, that forest is 0.46 m narrower
  than they are, so the agents' own widths would overshoot the published
  figure by more.
- MassDOT's road inventory surface width, undivided streets. Boston, 38
  crops the agent could read: reader lean +0.49 m, mean difference 1.07 m; 20
  it could not: +1.09 m and 2.68 m. Cambridge, 41 crops: −1.49 m and 2.46 m.
  The inventory is not curb to curb everywhere (one Cambridge street is 6.1 m
  in the inventory with curbs 14 m apart).
- Columbus, streets with a surveyed `width:carriageway` tag: agents' NAIP
  readings exceed the tag by 1.80 m on 39 undivided streets. The tag is the
  traveled way without shoulders; against agents on 30 cm imagery of the
  same streets the NAIP readings lean +0.44 m.

Both cities' stored widths are the forest in use's, each read by the fold
forest that was fitted without it (`pvmt widths measure --full --model`).
The published figure is a round one ("about 3.3M"), good to a percent or
two.

**Against cities' pavement polygons.** Twenty cities publish their road
surface as polygons that stop at the curb, and `pvmt widths polygons`
measures them on each crop's ruler; the polygons owe nothing to imagery or
to a measurer. Twelve were measured first (Atlanta, Austin, Detroit,
Milwaukee, Nashville, New York, Philadelphia, Providence, Raleigh, Richmond,
San Rafael, Tuscaloosa) and eight later that were in no fit (Auburn, Benicia,
Des Moines, Dixon, Louisville, Suisun City, Tallahassee, Vallejo). A crop
whose ruler runs off the polygon into an alley or plaza, or misses it, is
dropped; where a street is mapped as two lines and the polygon spans both
carriageways, the curb is split halfway between the lines. Each city is read
by a forest fitted without it.

- On the 12 cities, 20,280 crops: mean difference 1.28 m a crop; 1.05 m a
  street over 1,233 streets of 3 or more points; road area ratio 0.97.
- On the 8 cities in no fit, 831 streets, each city's mean offset removed:
  0.71 m a street; street area within 2% of the polygons in five, and the
  other three share one county layer that runs 6% wider than a hand
  measurement to the curb.
- Over all 20, by street with each city's means removed: the reading
  correlates 0.82 with the polygon width, and the polygon width rises 1.00 m
  for each meter of reading, so a street's reading is the best straight-line
  guess of its width.

**The pull toward the middle.** Turned the other way, the reading rises
about 0.68 m for each meter of polygon width: the widest fifth of streets
read 1.5 to 1.9 m narrow and the narrowest fifth 0.7 to 1.1 m wide, and a
city's road area comes out near right only where the two ends cancel. That
is what a calibrated reading that correlates 0.82 with the truth must do: it
is the size of what the reading does not know about the street. A decoder or
a calibration that straightens the line adds error to single streets (1.28 m
a crop becomes 1.44 m with half the pull removed), so none is applied. The
agents show the same pull.

**The polygons are not exact either.** A comparison of three measures of
the same streets that lets each have its own error (triple collocation) puts
the reader's street correlation with an error-free width at about 0.86 (0.82
to 0.94) and its street error at about 0.9 m; polygon residential widths
sit on a 2 or 4 ft lattice in 11 of the 20 cities. Des Moines's polygons
leave out paved shoulders, and some divided streets in Louisville are not
split in the polygons.

**Why city area is as close as this yardstick shows.** Against the polygons
a city's street area is off by about 6% rms. The layers do not all draw the
same edge: Austin's is the back of the curb, gutter included, about 20%
wider than agents read the same crops; the Solano County cities' 5 to 12%
wider; most others within 3%. Dividing each layer by the agents' reading of
35 of its crops takes the spread between cities from 0.061 to 0.054 and the
2% pooled shortfall to nothing. About 4 to 5% is the reader's own lean by
city (New York, San Rafael and Milwaukee low; Philadelphia high), which no
image statistic tried predicts. In 16 of the 20 cities city area is as close
to the polygons as the polygons' own conventions let any measure be.

**Where the error comes from.** After the layers' conventions, a city's
area error sits in the crops more than 3 m from the polygon. Agents cannot
read 52% of those (canopy, shadow); of the rest they side with the reader in
59% and with the polygon in 19%. Crops with parked cars read no narrower
and no noisier than crops without (722 crops with an agent's mark of
parking: +0.01 m, interval −0.29 to +0.51). Two flights of one street, read
by the same forest, differ by 0.9 m (standard deviation, city offset
removed), so about a third of a street's error is the flight's own (shadow,
canopy, registration) and two thirds is shared by any flight.

**Imagery resolution.** Five of the 30 teaching cities are flown at 30 cm.
Against the agents the reader's road area is 3.6% ± 1.6 (one standard error)
higher there than in the 60 cm cities. On three polygon cities with a 30 cm
and a 60 cm flight of the same streets the two read no differently in any
consistent way, so the lean is not confirmed, and it is not corrected for.

## From readings to a city

**Every street.** A city with fewer than 400 candidate ways is read in
full: each street at a point every 30 m, taking the median of its readings
over the confidence floor. Seventy-nine stored cities are, with a median
91% of streets read; so are Livermore and Berkeley (`--full`), with 93% and
91% of the four classes' city-maintained length read directly.

**A sample read all along, and what its imagery shows.** Any other city is
read by a sample of 120 streets, drawn of all four classes together with
probability proportional to length. Each sampled street is read at a point
every 30 m along its whole length and takes the median of its readings, so
a single spot under canopy, on a shadow or at a turn bay does not decide a
street's width. Each reading is stored with the meters of street it stands
for: its class's length shared among the class's read streets, or its own
length for a street longer than that share. Compute fills the other streets
from namesakes, neighbors and the class mean, shrunk toward the cross-city
mean. The stored cities read 101 to 120 of their 120, median 117; in the
first six cities sampled, 30 streets a class at two points each, 95 to 110
of each city's 120 were read. Against blind estimates of 35 streets' whole-length
width, the mean error is 1.33 m for the median along the street and 1.37 m
for two points mid-street.

The imagery fetched for a sample shows other streets too, and they are read
as well: the streets outside the sample with at least two points read are
stored with no represents (basis `harvest` in the width file), a median of
659 a city. They give their own street its width and feed the namesake and
neighbor fills, which in a simulation over the cities read in full cut the
error of unread streets' widths from 1.64 m to 1.24 m or less on average.
They are no sample of the city: in a pilot of ten cities they read tertiary
streets 0.27 m wider than the sample and one-way secondary streets 1.2 m
wider, so a class's mean is of its sampled readings alone where it has any.

A reading over 25 m of a street tagged narrow (one-way, one to three lanes,
or residential with no lanes tag) is left unread
(`streetwidth.ImplausiblyWide`): in a review every such reading was wrong
(graded land, a parking aisle, the other carriageway, a curve), and every
right one was of a street tagged four lanes or more, or a two-way secondary
or primary street.

Widths outside 3.5 to 25 m are reviewed before a run is stored
(`pvmt widths status --extremes`, `pvmt widths review`). Of 327 such
streets in one run, with 30 ordinary streets mixed in unmarked (29 judged
right, one unclear): over 25 m, 172 of 176 were right; under 3.5 m, 80 were
right, 51 wrong and 20 unclear (canopy, a shadow's edge, or a map line on
the verge), and of the 30 primary, secondary and tertiary streets read under
3.5 m, 26 were wrong. A width judged wrong is recorded in the run
(`review.csv`) and not stored. The stored run has 152 such widths, 148 of
them over 25 m: 126 were kept and 4 left out on the estimates earlier
reviewers made of the same streets (kept when the new width is within 1.5 m
or a fifth of every estimate), and the 22 with no estimate or with estimates
that disagree were looked at again, 21 kept and one left out, a street torn
up for rebuilding. Readings between 3.5 and 5 m have not been reviewed.

Over 55 cities read in full, the sample's mean is the better class value
than its median (city area error 2.7% rms against 3.4%, the median biased
low by 0.7%); a trimmed mean is within the noise of it.

Against a fuller reading by the same reader (every street in 11 cities, a
1,000-street sample in 3), the root-mean-square error of city road area from
sampling and filling, over 200 to 400 simulated draws a city, is:

| Sampled streets | Median over 14 cities | Largest |
|---|---|---|
| 60 | 2.9% | 4.7% |
| 120 | 1.9% | 3.5% (Denton, TX) |
| 240 | 1.4% | 3.2% |

It hardly grows with city size: at 120 streets, 1.3% under 200 km of street,
2.0% from 200 to 700 km, 2.3% above. A prior by region does no better than
one for the country (better in 4 cities, worse in 6).

These are errors against the reader's own reading, and if anything slightly
low: the simulated reading is quieter than a real one. A fifteenth city,
Washington, DC, is left out because half its crops are blank; on the covered
half its error is 7.3% at 120 streets. Dallas's reference sample is less
sure than its standard error says (its two halves differ by 8.6%).

**No readings.** A city with no imagery takes the cross-city mean of each
class and direction (`widthPrior`; 9.19 m for a two-way residential street).
In a pilot of 19 cities outside the 30, set against each city's own
readings through the real compute, that mean alone is off by 11.0% rms of
city road area and by as much as 17%, where widths inferred from tags are
off by 27.5% rms. It is the closer of the two in 17 of the 19. It runs high:
+7.3% on average, and high in 15 of the 19. Thirteen of the 30 cities behind
the mean are in California, where residential streets read about a meter
wider than elsewhere. In 14 other cities, simulated, the figures are 10.9%
rms and +3.6% on average.

## What is not tested

- **The reader against anything but its own teachers, beyond 59 hand
  crops and 20 cities' pavement polygons.** Hand readings exist for 36
  crops in Boston and 23 in Vallejo. Of the polygon cities, five are in
  California (San Rafael and four that share Solano County's layer), where
  13 of the 30 teaching cities are. Everything else compares the reader with
  agents.
- **A published area outside California.** Berkeley is the only city whose
  published pavement area has been set against measured widths, and it is a
  round figure that the two forests' areas, 0.3% under and 1.9% over, both
  agree with; the agents' own widths would overshoot it by more.
- **Divided streets.** Hand readings of streets mapped as two lines are 8
  crops in Vallejo; three of the Boston hand readings of such streets measure
  the whole street.
- **Streets under canopy.** Agents skip them. On the crops agents skipped,
  the NAIP reader is 0.6 to 0.8 m wider than the same reader on sharp imagery
  in four cities of six, and its mean difference from agents on sharp imagery
  is 2.1 m. Where the reader itself abstains in Livermore, the fill is 1.5 m
  narrower than the agents' readings; those streets are 1.7% of length.
- **30 cm imagery** against anything but NAIP: all the cities with hand or
  sharp-imagery readings are 60 cm.
- **Wide arterials** read narrow: primary −0.54 m against agents, two-way
  secondary 8% low by area in Livermore, and the pull toward the middle
  above. Not corrected: a calibration of the reading cannot undo it without
  making single readings worse. Against the polygons of the 20 cities at
  120,000 more points, multi-lane, one-way and divided carriageways read no
  narrower than residential streets of the same width. Gross narrow readings
  grow with width, and where two raters could tell, the polygon was wrong
  in 32 of 40 such crops (a junction mouth, a lot, the other carriageway).
  Neither a revised brief for the agents nor any reader change tried moved
  them.
- **Known biases of the fill, not corrected.** Filling from namesakes and
  neighbors leaves the narrower streets to the class mean, about +0.5 to
  +1.3% of city area in Berkeley. Sampled streets the reader cannot read are
  wider than the ones it can (residential +28% in Livermore), about −0.6% of
  city area.
- **Service roads and other unmeasured classes**, which keep widths
  inferred from tags.
- **The sample's error in a single city** is a simulation against the
  reader's own fuller reading. It leaves out the reader's 5 to 6% city-level
  spread, which is larger.
- **A second flight.** The service holds one flight of each place. On 11
  polygon cities, the median over two flights' points lowered street error
  by 0.06 m (interval −0.11 to −0.02) where the mean of the two flights'
  street widths did not clear the test set for it; the finding was not
  confirmed on other cities, and city area did not move. Streets are read
  from one flight.

## Running it

After a city's roads are ingested, from the directory of the config the
cities are computed under:

```
pvmt widths measure                                    # every configured city the run has not done
pvmt widths status --extremes extremes.csv             # what became of each city; the widths to look at
pvmt widths review --streets extremes.csv --out review # a page of those streets' crops with the curbs read
pvmt widths review --record extremes.csv               # the list back, each street's decision filled in
pvmt widths import                                     # store the run's widths
pvmt all compute
```

Each command's help says what it does and takes. `measure` goes on with the
newest run, or starts one named for the day; `--run` names another. A run
can be stopped and run again: a city that is done is skipped, and the
imagery fetched is kept in one tile cache. For a sampled city the tiles its
120 streets need are planned into exports, rectangles fitted to the tiles,
up to the service's largest of 58 by 16 tiles, with up to four in flight;
NAIP's service takes about 0.5 s an export and 0.03 s a tile it draws. A
sampled city takes about two minutes and keeps about 100 MB of tiles; read
again from the cache, about a quarter of a minute (all 407 cities in 100
minutes on eight cores). `--full` reads every street of a city of
any size, which takes the sampling out of its error and many times as long.

A width outside 3.5 to 25 m is looked at before it is stored. `status
--extremes` lists them, `review --streets` draws each street's crops with
the curbs the reader found, and the reviewer writes `keep` or `blank` in
the list's `decision` column and gives it back with `review --record`. The
decisions are kept in the run (`review.csv`); a width file is what the
reader read and is not edited.

`pvmt widths import` holds a city, storing nothing of it, when a width
outside 3.5 to 25 m has no decision; when its width file does not hold the
streets its row of the status table counts (streets, streets read and
streets harvested, none written twice); or when
the file names a street that is no longer a stored road, because its roads
were ingested again since its streets were drawn. A city held for either of
the last two is measured again in a new run. A width decided
against is not stored, and compute fills that street as it fills any street
that was not read.

## Where the data is

A run's files and the tile cache are not in this repository. They are in the
data directory beside the database (`~/.local/share/pvmt/widths` on Linux,
or `--dir`):

| Directory | Holds |
|---|---|
| `tiles/` | the imagery every run shares, about 29 GB for the stored cities |
| `runs/<run>/` | a run's status table, each city's width file, the review's decisions, and its sample, points and readings |

Measured widths are stored for 382 cities, 262,517
readings, from the run `2026-12-05`, all read by the built-in forest: 79 in
full, 301 by a sample read all along with the streets its imagery shows, and
Berkeley and Livermore in full for
[validation](validation.md#1-pavement-area), each by the fold forest fitted
without it. Of the corpus's other cities, 23 have no NAIP imagery on the
service, two are covered only in part and were held back, and all 25 take
the cross-city mean.

## Refitting the built-in reader (maintainer)

This section is for refitting the forest built into pvmt. The marked curbs,
grids and study records it needs are not distributed; they are in the
maintainer's data directory, beside `tiles/` and `runs/`:

| Directory | Holds |
|---|---|
| `refit/` | marked curbs, grids, 20 cities' polygon curbs, and held-out readings to score a forest against |
| `notebook/` | the decision logs, briefs, score tables and scripts of every study behind this document |
| `archive/` | the rest of what the studies left: crops, agents' outputs, earlier runs |

The figures in this document come from the studies in `notebook/`, each of
which wrote its rule before its result. What was tried and not adopted is
recorded there with its numbers.

`pvmt widths fit` fits the forest, in Go, on crops whose curbs are marked,
by agents or by `pvmt widths polygons`. It and `polygons`, `--model` (of
`measure` and `review`) and `measure --keep-grids` are hidden from the help: a run reads with the
forest built into pvmt. From `refit/`:

```
cd ~/.local/share/pvmt/widths/refit
pvmt widths fit --labels labels-agents.csv --out fit --folds folds.csv \
    $(cat prepare.args) $(cat weights.args) $(cat polygons.args)
gzip -n -9 -c fit/forest.json > <repo>/internal/streetwidth/model/forest.json.gz
```

`labels-agents.csv` holds the agents' marked curbs. `prepare.args` names the
sets and their caps (every set; at most 1,200 crops of Livermore's full
inventory and 600 of each polygon city), and `weights.args` gives a polygon
city's rows twice an agent's. `polygons.args` gives each polygon city's set
as `--polygons truth-<slug>=<curbs>,<points>`: the curbs `pvmt widths
polygons` measured, and the run's `work/<slug>/along.csv` they were measured
on. The fit keeps a polygon crop as the junction rule above says, and takes
each crop's street from the points. `folds.csv` puts each set in one of six
folds, a polygon city with the agents' set of the same city. For each fold a
forest is fitted without it and reads its marked crops, so every crop is
read by a forest that never saw its city; `fit/report.txt` holds those
readings against the marks by crop and, for the polygon cities, by street,
and the confidence floor is the confidence the least sure fifth of the
agents' crops were read with. The forest of every set is `fit/forest.json`.
The fit takes about eight minutes on eight cores and 3.3 GB of memory at its
peak, and the same files give the same forest, byte for byte.

The forest built in is that fit's (sha256 of its JSON `f3aec8b038ae...`).
The grids in `refit/grids` are cut the fitting way described under
[How good the reader is](#how-good-the-reader-is). The agents' curbs and the
grids are files of the studies; which layer of each city's pavement polygons
`pvmt widths polygons` read is recorded in `notebook/`.

A new polygon city: measure it in a run with `--keep-grids`; `pvmt widths
polygons` on its `work/<slug>/along.csv` gives its curbs. Add its grid with
`--set truth-<slug>=<grid>` and `--cap truth-<slug>=600` to `prepare.args`,
`--weight truth-<slug>=2` to `weights.args`, its curbs and points to
`polygons.args`, and the set to `folds.csv`.
