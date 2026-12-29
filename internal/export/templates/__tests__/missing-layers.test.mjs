// A layer that was never ingested is not a zero.
// meta.json's missing_resources names it; the stats panel says the data is
// unavailable, and Compare and Explore show a dash that says why.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { load, openCity, compareCities, figure } from './harness.mjs';
import { metaJSON, fullData } from './fixtures.mjs';

const noSidewalks = {
  ...metaJSON,
  stats: metaJSON.stats.map((s) => (s.resource_type === 'sidewalks' ? { ...s, area: 0 } : s)),
  missing_resources: ['sidewalks'],
};

const city = (slug, name, meta) => ({
  slug, name, meta,
  scenarios: fullData['scenarios.json'], seed: fullData['forecast_seed.json'], forecast: fullData['forecast.json'],
});

// panel loads a city with `meta` and returns its stats-panel row groups for
// the resource type rt, plus the window.
/** @param {any} meta @param {string} rt */
async function panel(meta, rt) {
  const { win, $$ } = await openCity({ data: { ...fullData, 'meta.json': meta } });
  const groups = $$('#stats .type-rows[data-type="' + rt + '"]');
  return { win, groups };
}

// whyMissing is the reason a city's panel gives for having no data for rt:
// the one line it has for the layer.
/** @param {any} meta @param {string} rt */
async function whyMissing(meta, rt) {
  const { win, groups } = await panel(meta, rt);
  assert.equal(groups.length, 1, 'one group of ' + rt + ' rows');
  assert.ok(groups[0].classList.contains('missing'), rt + ' is not shown as missing');
  assert.equal(groups[0].querySelector('.stat-value'), null, 'no figures for a layer with no data');
  const rows = groups[0].querySelectorAll('.stat-row');
  assert.equal(rows.length, 1);
  assert.ok(rows[0].textContent.trim().length > 0, 'the missing layer gives no reason');
  // The line names the layer, then the reason.
  const [name, why] = rows[0].textContent.split(': ');
  assert.equal(name, win.capitalize(rt));
  return { win, why };
}

test('the stats panel says a missing layer is unavailable instead of showing 0', async () => {
  // whyMissing asserts the line: marked missing, one reason, no figures.
  await whyMissing(noSidewalks, 'sidewalks');
  // A layer with data has figures and is not marked.
  const { groups } = await panel(noSidewalks, 'roads');
  assert.equal(groups.length, 1);
  assert.ok(!groups[0].classList.contains('missing'));
  assert.ok(groups[0].querySelectorAll('.stat-value').length > 0);
});

// withheld checks that Compare shows cities[0] a dash for the figure key, for
// the reason the page gives for its layers, and the others a figure.
/** @param {any} h @param {any[]} cities @param {string} key */
function withheld(h, cities, key) {
  compareCities(h, cities);
  const why = h.win.unrankedLabel(h.win.extractMetrics(cities[0]));
  const none = figure(h, key, 0).querySelector('.no-figure');
  assert.ok(none, key + ' is shown for a city without the layer');
  assert.equal(none.title, why);
  for (let i = 1; i < cities.length; i++) assert.equal(figure(h, key, i).querySelector('.no-figure'), null);
  // A figure that reads no layer still shows.
  assert.equal(figure(h, 'city-area', 0).querySelector('.no-figure'), null);
  return why;
}

test('Compare shows no figure that reads a layer the city is missing', async () => {
  const h = load({ data: fullData, url: '/compare/' });
  await h.flush();
  const cities = [city('alpha-ca', 'Alpha, CA', noSidewalks), city('beta-ca', 'Beta, CA', metaJSON)];
  assert.deepEqual(Array.from(h.win.extractMetrics(cities[0]).missing), ['sidewalks']);
  for (const key of ['sidewalks', 'maintained', 'need']) assert.match(withheld(h, cities, key), /sidewalks/);
});

// A layer one of whose sources failed is partial (meta.json failing_sources):
// its card keeps its data with a note, and Compare treats the city like one
// missing it, so a data gap does not pass for a figure (Albany's 100%
// city-owned roads came from ArcGIS alone).
const partialRoads = {
  ...metaJSON,
  failing_sources: { roads: ['overpass'] },
};
const failedSidewalks = {
  ...noSidewalks,
  failing_sources: { sidewalks: ['overpass'] },
};

test('a partial layer keeps its data and says which source failed', async () => {
  const { win, groups: roads } = await panel(partialRoads, 'roads');
  assert.equal(roads.length, 1, 'one group of roads rows');
  assert.ok(!roads[0].classList.contains('missing'));
  assert.ok(roads[0].querySelectorAll('.stat-value').length > 0, 'the data that did arrive is shown');
  // The note names the failed source as the page names sources.
  const note = roads[0].querySelector('.stat-note');
  assert.ok(note, 'a partial layer carries no note');
  assert.equal(win.sourceNames(['overpass', 'arcgis']), 'OpenStreetMap, ArcGIS');
  assert.ok(note.textContent.includes(win.sourceNames(['overpass'])), note.textContent);
  // A complete layer carries none.
  assert.equal((await panel(metaJSON, 'roads')).groups[0].querySelector('.stat-note'), null);
});

// A missing layer says why, and each cause reads differently: never
// ingested, not yet computed, an ingest that failed, a source with none
// mapped. The last two name the source.
const neverIngested = async () => (await whyMissing(noSidewalks, 'sidewalks')).why;

// Serve's Latest compute view after a settings change
// has nothing computed; its panel says that, not that nothing was ingested.
test('an empty latest compute says not computed, not not ingested', async () => {
  const empty = { ...metaJSON, latest_compute: true, stats: [], missing_resources: ['roads', 'parking', 'sidewalks'] };
  const { why } = await whyMissing(empty, 'roads');
  // The same city outside the latest-compute view is simply not ingested.
  const snapshot = (await whyMissing({ ...empty, latest_compute: false }, 'roads')).why;
  assert.notEqual(why, snapshot);
  assert.equal(snapshot, await neverIngested());
});

test('a missing layer whose ingest failed says so', async () => {
  const { win, why } = await whyMissing(failedSidewalks, 'sidewalks');
  assert.notEqual(why, await neverIngested());
  assert.ok(why.includes(win.sourceNames(['overpass'])), why);
});

// A layer every source answered empty for is not
// un-ingested: OpenStreetMap maps none there (meta.json empty_sources).
test('a missing layer no source has says none is mapped, not not ingested', async () => {
  const emptySidewalks = { ...noSidewalks, empty_sources: { sidewalks: ['overpass'] } };
  const { win, why } = await whyMissing(emptySidewalks, 'sidewalks');
  assert.notEqual(why, await neverIngested());
  assert.notEqual(why, (await whyMissing(failedSidewalks, 'sidewalks')).why, 'an empty source reads as a failed one');
  assert.ok(why.includes(win.sourceNames(['overpass'])), why);
});

test('Compare treats partial roads as missing ones, and says which it is', async () => {
  const h = load({ data: fullData, url: '/compare/' });
  await h.flush();
  const cities = [city('alpha-ca', 'Alpha, CA', partialRoads), city('beta-ca', 'Beta, CA', metaJSON)];
  const alpha = h.win.extractMetrics(cities[0]);
  assert.deepEqual(Array.from(alpha.partial), ['roads']);
  assert.deepEqual(Array.from(alpha.missing), []);
  const why = withheld(h, cities, 'owned');
  assert.match(why, /roads/);
  assert.notEqual(why, h.win.unrankedLabel({ missing: alpha.partial, partial: [] }));
});

// A layer with features but no area reads as none mapped, as a missing one
// does, not as a card of zeros.
test('a layer with no area is shown as none mapped, not 0.0', async () => {
  const zero = (stats) => stats.map((s) => (s.resource_type === 'parking' ? { ...s, area: 0, parking_spaces: 0 } : s));
  const { groups } = await panel({ ...metaJSON, stats: zero(metaJSON.stats), city_stats: zero(metaJSON.city_stats) }, 'parking');
  assert.equal(groups.length, 1);
  assert.ok(groups[0].classList.contains('missing'));
  assert.match(groups[0].textContent, /none mapped with any area/);
});

test('under the city scope a layer only other owners have reads as none the city maintains', async () => {
  const zero = (stats) => stats.map((s) => (s.resource_type === 'parking' ? { ...s, area: 0, parking_spaces: 0 } : s));
  assert.ok(metaJSON.stats.find((s) => s.resource_type === 'parking').area > 0, 'fixture: every owner has parking');
  const { groups } = await panel({ ...metaJSON, city_stats: zero(metaJSON.city_stats) }, 'parking');
  assert.equal(groups.length, 1);
  assert.match(groups[0].textContent, /none maintained by the city/);
  // A layer the city has no row for at all is not dropped from the panel.
  const noRow = await panel({ ...metaJSON, city_stats: metaJSON.city_stats.filter((s) => s.resource_type !== 'parking') }, 'parking');
  assert.equal(noRow.groups.length, 1);
  assert.match(noRow.groups[0].textContent, /none maintained by the city/);
});
