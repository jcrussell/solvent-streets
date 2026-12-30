// The Data tab's headline tiles and its Pavement section: how much of each
// kind of pavement the city in view has, its roads by type, what its parking
// is made of and how long its sidewalks are (meta.json stats / city_stats).
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { openCity } from './harness.mjs';
import { fullData, metaJSON } from './fixtures.mjs';

// withRoads gives both scopes' roads stat a length and a length per class,
// as a roads compute that stored a width summary does.
function withRoads(meta) {
  const add = (stats, k) => stats.map(s => s.resource_type !== 'roads' ? s : {
    ...s, length_m: 150000 * k, classes: s.classes.map((c, i) => ({ ...c, length_m: (i === 0 ? 30000 : 120000) * k })),
  });
  return { ...meta, stats: add(meta.stats, 1), city_stats: add(meta.city_stats, 0.6) };
}

function open(meta = withRoads(metaJSON), query = '?tab=data') {
  return openCity({ data: { ...fullData, 'meta.json': meta }, url: '/cities/alpha-ca/' + query, units: 'metric' });
}

const tiles = ($$) => Object.fromEntries($$('#data-header-tiles .headline-card').map(c => [c.querySelector('.label').textContent, c]));
const bars = ($$, id) => $$('#' + id + ' .bar-row').map(r => ({
  label: r.querySelector('.bar-label').firstChild.textContent,
  value: r.querySelector('.bar-value').firstChild.textContent,
  width: parseFloat(r.querySelector('.bar-fill').style.width),
}));

test('the tiles give the city\'s own pavement by default, and every owner\'s on the scope toggle', async () => {
  const { $$, win, flush } = await open();
  let t = tiles($$);
  assert.deepEqual(Object.keys(t).slice(0, 4), ['City area', 'Paved area', 'Paved road length', 'Parking spaces']);
  // The fixture's city-maintained totals: 900,000 + 150,000 + 80,000 m².
  assert.equal(t['Paved area'].querySelector('.value').textContent, '113 ha');
  // Every pavement tile says whose pavement it counts.
  assert.match(t['Paved area'].querySelector('.sub').textContent, /City-maintained pavement$/);
  assert.equal(t['Paved road length'].querySelector('.sub').textContent, 'City-maintained roads');
  assert.match(t['Parking spaces'].querySelector('.sub').textContent, /in parking mapped as public or the city's$/);
  assert.equal(t['Paved road length'].querySelector('.value').textContent, '90 km');
  win.selectScope('all', { push: false });
  await flush();
  t = tiles($$);
  assert.equal(t['Paved area'].querySelector('.value').textContent, '180 ha');
  assert.match(t['Paved area'].querySelector('.sub').textContent, /Every owner's/);
  assert.equal(t['Paved road length'].querySelector('.value').textContent, '150 km');
  assert.equal(t['Parking spaces'].querySelector('.value').textContent, '4,321');
  assert.match(t['Parking spaces'].querySelector('.sub').textContent, /in all mapped parking$/);
  assert.equal(t['Paved road length'].querySelector('.sub').textContent, 'Every owner\'s roads');
});

test('the tiles and the section follow the units toggle', async () => {
  const { $, $$, win, flush } = await open();
  win.selectUnits('imperial');
  await flush();
  assert.equal(tiles($$)['Paved road length'].querySelector('.value').textContent, '56 mi');
  assert.match(tiles($$)['Paved area'].querySelector('.value').textContent, / acres$/);
  assert.match($('#pavement-sidewalks').textContent, /^30 mi of sidewalk/);
});

test('a bar per kind of pavement, the largest full width, each with its area and share of the land', async () => {
  const { $, $$ } = await open();
  const rows = bars($$, 'pavement-areas');
  assert.deepEqual(rows.map(r => [r.label, r.value]), [['Roads', '90 ha'], ['Parking', '15 ha'], ['Sidewalks', '8 ha']]);
  assert.equal(rows[0].width, 100);
  assert.ok(Math.abs(rows[1].width - 100 * 150000 / 900000) < 0.01);
  for (const r of $$('#pavement-areas .bar-row')) {
    assert.match(r.querySelector('.bar-value small').textContent, /% of the city's land$/);
    // The bar is not the only place its figure is: it is in words beside it
    // and on the bar for a screen reader.
    assert.match(r.querySelector('.bar-track').getAttribute('aria-label'), /ha, .*% of the city's land/);
  }
  assert.match($('#pavement-scope-note').textContent, /the city itself maintains/);
});

// A resource is its own theme color wherever it is shown: the Data bars and
// the map's layer boxes, listed in the same order, name the same tokens.
test('the bars and the map\'s layer boxes paint each resource its theme color', async () => {
  const { $$ } = await open();
  const want = ['roads', 'parking', 'sidewalks'].map((type) => [type, `var(--res-${type})`]);
  assert.deepEqual($$('#pavement-areas .bar-row').map((r) =>
    [r.querySelector('.bar-label').textContent.toLowerCase(), r.querySelector('.bar-fill').style.background]), want);
  assert.deepEqual($$('#toggles input[data-type]').map((box) =>
    [box.dataset.type, box.parentElement.querySelector('.legend-dot').style.background]), want);
});

test('roads by type, largest first, with length, area and share, and a row for all roads', async () => {
  const { $$ } = await open();
  const rows = $$('#roads-types tbody tr').map(tr => Array.from(tr.querySelectorAll('td')).map(td => td.textContent));
  assert.deepEqual(rows, [
    ['Residential', '72 km', '60.0 ha', '67%'],
    ['Main roads and highways (primary)', '18 km', '30.0 ha', '33%'],
    ['All roads', '90 km', '90.0 ha', '100%'],
  ]);
});

test('parking says how its spaces were arrived at and what kinds of parking hold them', async () => {
  const { $, $$ } = await open();
  assert.match($('#parking-lead').textContent, /^110 mapped lots and garages hold an estimated 4,321 spaces\. 10% of those spaces were counted by the volunteer mappers who drew the lots on OpenStreetMap\./);
  // Lots with no parking value are shown with the surface lots.
  assert.deepEqual(bars($$, 'parking-kinds').map(r => [r.label, r.value]), [
    ['Surface lots', '2,700 spaces'], ['Multi-story garages', '1,300 spaces'], ['Underground garages', '321 spaces'],
  ]);
  const notes = $$('#parking-kinds .bar-label small').map(s => s.textContent);
  assert.equal(notes[0], '104 mapped, 15.0 ha of ground');
  assert.equal(notes[2], '2 mapped', 'an underground garage has no ground to report');
});

test('the surface lots\' sizes are one strip, said in words too', async () => {
  const { $ } = await open();
  assert.match($('#lot-sizes-says').textContent, /Half of the surface lots are between 500 sq m and 3,500 sq m\. The middle lot is 1,400 sq m, room for about 40 cars\./);
  const track = $('#lot-sizes .dist-track');
  assert.equal(track.getAttribute('aria-label'), $('#lot-sizes-says').textContent);
  const left = (sel) => parseFloat(track.querySelector(sel).style.left);
  // A logarithmic axis: the middle lot sits between the quartiles, and all
  // of it inside the track.
  assert.ok(left('.dist-line') > 0 && left('.dist-line') < left('.dist-box') && left('.dist-box') < left('.dist-median'));
  assert.ok(left('.dist-median') < 100);
});

test('sidewalks give their length, and how it compares with the roads', async () => {
  const { $ } = await open();
  assert.match($('#pavement-sidewalks').textContent, /^48 km of sidewalk is mapped, 0\.5 km for every km of paved road, covering 8\.0 ha\. .*the area is an estimate, and the length is the reliable figure\./);
});

test('a city computed before these figures were stored shows the totals it has', async () => {
  const strip = (stats) => stats.map(({ length_m: _l, parking: _p, classes, ...s }) => ({ ...s, ...(classes ? { classes: classes.map(({ length_m: _c, ...c }) => c) } : {}) }));
  const { $, $$ } = await open({ ...metaJSON, stats: strip(metaJSON.stats), city_stats: strip(metaJSON.city_stats) });
  assert.equal(tiles($$)['Paved road length'], undefined);
  assert.equal(bars($$, 'pavement-areas').length, 3);
  assert.deepEqual($$('#roads-types thead th').map(th => th.textContent), ['Road type', 'Area', 'Share of road area']);
  assert.match($('#parking-lead').textContent, /room for an estimated 4,321 cars\. A breakdown by kind of parking is not part of this snapshot\./);
  assert.equal($('#parking-kinds'), null);
  assert.equal($('#lot-sizes'), null);
  assert.match($('#pavement-sidewalks').textContent, /Their length is not part of this snapshot\./);
  // Results not yet frozen as a snapshot gain the figures at the next compute.
  const latest = await open({ ...metaJSON, latest_compute: true, stats: strip(metaJSON.stats), city_stats: strip(metaJSON.city_stats) });
  assert.match(latest.$('#pavement-sidewalks').textContent, /Their length has not been computed for this city yet\./);
});

test('a city that maintains no pavement of its own shows every owner\'s, and says so', async () => {
  const own = ['city_stats', 'city_total_paved', 'city_paved_share'];
  const meta = Object.fromEntries(Object.entries(withRoads(metaJSON)).filter(([key]) => !own.includes(key)));
  const { $, $$ } = await open(meta);
  assert.match($('#pavement-scope-note').textContent, /maintains no pavement of its own in the data, so these are every owner's figures/);
  assert.equal(bars($$, 'pavement-areas')[0].value, '150 ha');
  assert.match(tiles($$)['Paved area'].querySelector('.sub').textContent, /Every owner's/);
});

test('a missing layer is left out and named, and a city with none says so', async () => {
  let page = await open({ ...withRoads(metaJSON), missing_resources: ['sidewalks'] });
  assert.deepEqual(bars(page.$$, 'pavement-areas').map(r => r.label), ['Roads', 'Parking']);
  assert.match(page.$('#pavement-missing').textContent, /No data for sidewalks in this city/);
  assert.equal(page.$('#pavement-sidewalks'), null);
  page = await open({ ...metaJSON, stats: [], city_stats: undefined });
  assert.ok(page.$('#pavement-none'));
  assert.equal(page.$$('#data-header-tiles .headline-card').some(c => c.querySelector('.label').textContent === 'Paved area' && !c.querySelector('.value').textContent), false);
});

test('a city whose data did not load has no tiles and an empty section', async () => {
  const { $, win } = await open();
  win.renderDataTab(null);
  assert.equal($('#data-header-tiles').innerHTML, '');
  assert.equal($('#data-view-overview').innerHTML, '');
});

// cityHas is meta.json with the city's own stats edited: null drops the row,
// a number is its area.
const cityHas = (areas) => ({
  ...withRoads(metaJSON),
  metrics: { ...metaJSON.metrics, population: { total: 50000 } },
  city_stats: withRoads(metaJSON).city_stats.filter((s) => areas[s.resource_type] !== null)
    .map((s) => (areas[s.resource_type] === undefined ? s : { ...s, area: areas[s.resource_type], length_m: undefined, parking: undefined, parking_spaces: undefined })),
});

test('a city whose own roads are all gravel is not said to maintain none', async () => {
  const meta = withRoads(metaJSON);
  const noArea = (unpaved) => ({
    ...meta,
    widths: undefined,
    city_stats: meta.city_stats.map((s) => (s.resource_type === 'roads'
      ? { ...s, area: 0, length_m: 0, unpaved_length_m: unpaved, classes: [{ class: 'residential', area: 0, length_m: 0 }] } : s)),
  });
  // Roads with no area may also lie outside the boundary: nothing is said to
  // be gravel unless some is.
  const outside = await open(noArea(undefined));
  assert.doesNotMatch(outside.$$('#pavement-areas .bar-value')[0].textContent, /none paved/);
  assert.equal(outside.$('#roads-unpaved'), null);

  const { $ , $$ } = await open(noArea(4200));
  assert.match($$('#pavement-areas .bar-value')[0].textContent, /mapped, but none paved/);
  assert.match($('#roads-unpaved').textContent, /None of the roads this city maintains is mapped as paved/);
  assert.equal($('#widths-none'), null);
});

test('a snapshot that counts unpaved roads does not call its roads paved', async () => {
  const { $, $$ } = await open({ ...withRoads(metaJSON), counts_unpaved: true });
  assert.ok(tiles($$)['Road length'], 'no "Road length" tile');
  assert.equal(tiles($$)['Paved road length'], undefined);
  assert.match($('#data-roads-types').textContent, /gravel or dirt are counted as if paved/);
  assert.doesNotMatch($('#pavement-sidewalks').textContent, /paved road/);
});

test('a layer the city maintains none of says so, with a row for it or without', async () => {
  for (const areas of [{ parking: 0, sidewalks: 0 }, { parking: null, sidewalks: null }]) {
    const { $, $$, win, flush } = await open(cityHas(areas));
    const values = $$('#pavement-areas .bar-value').map((v) => v.textContent);
    assert.deepEqual(values.slice(1), ['0 hanone maintained by the city', '0 hanone maintained by the city'], JSON.stringify(areas));
    assert.equal($('#pavement-sidewalks'), null, 'a length and width account of no sidewalks');
    assert.equal($('#pavement-overlap'), null, 'one kind of pavement overlaps nothing');
    assert.equal($('#data-view-parking-btn').hidden, true, 'a Parking section about no parking');
    assert.match($('#people-table').textContent, /Paved area for each residentRoads\d/);
    win.selectScope('all', { push: false });
    await flush();
    assert.match($('#pavement-overlap').textContent, /^The three overlap where a sidewalk runs beside a road or a lot's edge meets a street/);
    assert.match($('#people-table').textContent, /Roads, parking and sidewalks, shared ground counted once/);
  }
});

test('the note on overlaps names only the kinds present', async () => {
  const { $ } = await open(cityHas({ parking: 0 }));
  assert.match($('#pavement-overlap').textContent, /^The two overlap where a sidewalk runs beside a road, so they add up/);
});

test('small figures keep their size and their noun', async () => {
  const { win } = await open();
  const areas = (sqm) => [win.areaText(sqm), win.areaText(sqm, true)];
  assert.deepEqual(areas(100), ['under 0.1 ha', 'under 0.1 ha']);
  assert.deepEqual(areas(4000), ['0.4 ha', '0.4 ha']);
  assert.deepEqual(areas(0), ['0 ha', '0.0 ha']);
  assert.equal(win.lengthText(10), 'under 0.1 km');
  assert.equal(win.counted(1, 'space', 'spaces'), '1 space');
  win.selectUnits('imperial');
  assert.deepEqual(areas(4047), ['1 acre', '1.0 acres']);
  assert.deepEqual(areas(8094), ['2 acres', '2.0 acres']);
});

test('a road type with no area is left out of the table', async () => {
  const meta = withRoads(metaJSON);
  const roads = meta.city_stats.find((s) => s.resource_type === 'roads');
  roads.classes = roads.classes.concat({ class: 'motorway', area: 0 });
  const { $ } = await open(meta);
  assert.doesNotMatch($('#roads-types').textContent, /Motorway/);
});

test('parking with spaces and no area is mapped, not missing', async () => {
  const meta = withRoads(metaJSON);
  Object.assign(meta.city_stats.find((s) => s.resource_type === 'parking'), { area: 0, parking_spaces: 28 });
  const { $, $$ } = await open(meta);
  assert.equal($$('#pavement-areas .bar-value')[1].textContent, '0 hamapped, but adds no area');
  assert.equal($('#data-view-parking-btn').hidden, false);
  assert.match($('#stats .type-rows[data-type="parking"]').textContent, /28$/);
});

test('Overview points only to the tabs on show', async () => {
  assert.match((await open()).$('#pavement-more').textContent, /^Roads and parking are broken down under their own tabs/);
  assert.match((await open(cityHas({ parking: 0 }))).$('#pavement-more').textContent, /^Roads are broken down under their own tab above/);
});

test('a little sidewalk for a lot of road is not none', async () => {
  const meta = withRoads(metaJSON);
  meta.city_stats.find((s) => s.resource_type === 'sidewalks').length_m = 1900;
  assert.match((await open(meta)).$('#pavement-sidewalks').textContent, /under 0\.1 km for every km of paved road/);
});
