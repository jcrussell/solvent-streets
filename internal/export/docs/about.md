## About

Solvent Streets estimates what it costs a city to keep its streets in good
repair, and whether today's paving budget is enough. A city's
Summary gives the answer for that city: the share of its streets' upkeep it
funds, and what a different budget would do. The Map shows the city's
streets, parking lots and sidewalks. Forecast projects the streets'
condition and repair costs year by year, by default over the next 30 years,
and the asphalt that work takes. Facts lays out what the figures are built from: the
city's pavement, roads and their widths, parking, people and services, the
sources behind each, and the settings they are computed under. Where several
cities are loaded, Explore lists them in a table to search and sort, Compare
sets a few side by side, and Totals adds them up as one network. Game turns
the paving budget into a game.

### Where the data comes from

- **Streets, parking lots and sidewalks:** OpenStreetMap, the volunteer-built
  map of the world. That data is © [OpenStreetMap
  contributors](https://www.openstreetmap.org/copyright), available under the
  Open Database License. A city can be set up to use its own agency's
  published street centerlines instead.
- **Street widths:** read curb to curb off public aerial imagery (NAIP, US
  Department of Agriculture) where a city's streets have been measured.
  Otherwise its main and side streets take the mean measured width of their
  class across 30 cities, and other roads a width from their map tags. The
  Facts page says which, under Roads, and how far off the result could be.
- **City boundaries:** OpenStreetMap's administrative boundaries, with open
  water removed.
- **Fire stations:** OpenStreetMap, plus any a city's settings add.
- **Population and housing:** the 2020 U.S. Census, block by block.
- **Budgets and pavement condition:** each city's own published figures,
  where it has them. For most California cities no budget was found, and the
  figure is the average the city reported to the State Controller as spent
  on its streets, which can be far from what it budgets. Each figure's
  source is cited beside it in the project's [example configs](../../../examples).

### How the forecast works

Pavement condition is scored from 0 to 100, the Pavement Condition Index
(PCI). The site's words for a score, and what a street like that is like to
drive on:

- **Very good** (80 to 100): smooth, like new.
- **Good** (70 to 79): mostly smooth, a few cracks.
- **Fair** (60 to 69): noticeable cracks and patches.
- **At risk** (50 to 59): rough in places, wearing out fast.
- **Poor** (25 to 49): bumpy, with widespread cracks and potholes.
- **Failed** (0 to 24): very rough, needs rebuilding.

The bands are the ones the San Francisco Bay Area's [Metropolitan
Transportation
Commission](https://mtc.ca.gov/news/bay-area-pavement-marked-mediocrity-pothole-problems-persist)
reports by; the descriptions are ours.

In the model every street wears down a little each year, side streets faster
than main roads, and repairs cost more the worse a road gets: about $5 per square meter to
seal a good road, $35 to resurface a worn one and $125 to rebuild a failed
one. Those are typical prices from cities' own reports. They and the 30 years
are the model's defaults. Some cities set their own repair prices, often in more
condition tiers, and Facts' Settings section shows the prices and the horizon
each city uses. The **hold-steady budget** is what a city would have to
spend each year to keep put-off repairs from piling up. It is our
estimate. Some cities publish a cost of their own, usually an easier target:
keeping the average condition level while put-off repairs pile up. We show that
figure beside ours, and use it only where it is the higher of the two.

### What "solvent" means here

A city's streets are **solvent** when its street budget pays for their
upkeep: it at least matches the hold-steady budget. Nothing happens to a
city that isn't. Its streets just get worse each year it falls short. The
headline on Summary and Forecast says what share of the upkeep the city
funds, and the tiles below it where its streets are headed at that rate.

The **Solvency Score** puts that share on a scale of 0 to 100. A score of
100 means the city spends enough that put-off repairs don't pile up; 50 means it
would need twice today's budget. A city that cites no budget cannot be
scored and shows a dash, and neither can one whose budget is over three times
its hold-steady cost, since the two likely cover different streets.

A city that keeps falling short ends up a **full round of repairs behind**:
the work it has put off would cost as much as repairing every one of its
streets once does today, more than it could catch up on. The headline names the year that happens only
when it comes within the forecast. [How both are
computed](../../../docs/methodology.md#solvency-metrics-streetsroads-only).

### Map colorings

The map's **Color by** menu shades each hexagon by one measure, and its legend
says what that measure is. The pavement colorings follow the layers switched
on in the map's Layers list. [How each is
computed](../../../docs/methodology.md#color-by).

### Keep in mind

- **Modeled, not measured.** These are planning-grade estimates built on
  national averages for how fast pavement wears and typical contractor
  prices, not on a city's own engineering data.
- **Starting condition is often assumed.** Where a city cites no pavement
  survey, every street starts at PCI 70 and the city is tagged Assumed PCI.
  Its score rests on that assumption.
- **OpenStreetMap coverage varies.** Where volunteers have mapped few
  parking lots or sidewalks, those figures run low. City boundaries are
  OpenStreetMap's too, and can lag recent annexations.
- **Pavement only.** A road or lot mapped as gravel or dirt is not counted as
  paved, and the cost of grading it is left out.
- **Inflation.** Unless Facts' Settings section says otherwise, we assume a
  city's street budget grows every year, but repair prices grow 1 point faster. That is a low estimate: in California, building
  costs outgrew cities' street revenue by about 1 to 2 points a year between
  2018 and 2025. A city whose budget keeps up with prices does better than
  shown here. All figures are at today's prices.

See all the [assumptions and
limitations](../../../docs/methodology.md#assumptions-and-limitations).

### Learn more

- [Full methodology](../../../docs/methodology.md): every model, setting and
  source.
- [Validation](../../../docs/validation.md): how the estimates compare with
  cities' published figures.
- [README](../../../README.md) and the [source
  code](https://github.com/jcrussell/solvent-streets) on GitHub.
