// The Data tab's Sources section: which snapshot the figures are, where each
// layer behind them was fetched from and when, what is missing, and when
// each part was computed (meta.json sources).
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { load } from './harness.mjs';
import { fullData, metaJSON } from './fixtures.mjs';

async function open(meta = metaJSON, query = '?city=alpha-ca&tab=data&view=sources') {
  const page = load({ data: { ...fullData, 'meta.json': meta }, url: 'https://example.test/index.html' + query });
  await page.flush();
  await page.win.loadCityData();
  await page.flush();
  return page;
}
const rows = ($$, id) => $$('#' + id + ' tbody tr').map(tr => Array.from(tr.children).map(td => td.textContent));

test('each layer the results read is listed with where and when it was fetched', async () => {
  const { $, $$ } = await open();
  assert.equal($('#data-view-sources-btn').hidden, false);
  assert.equal($('#data-view-sources').hidden, false);
  // The exporter's own account of the fixture: the boundary first, then the
  // pavement layers, then the rest. The city's ArcGIS fetch, from before
  // that source was turned off, is not among them.
  assert.deepEqual(rows($$, 'sources-layers'), [
    ['City boundary', 'OpenStreetMap (boundary search)', '2025-12-18', '1'],
    ['Roads', 'OpenStreetMap', '2025-12-18', '800'],
    ['Parking', 'OpenStreetMap', 'Fetched again since *', '–'],
    ['Sidewalks', 'OpenStreetMap', '2025-12-18', '250'],
    ['Fire stations', 'OpenStreetMap', '2025-12-19', '1'],
  ]);
});

test('a layer fetched again since the results were computed is not dated, and the page says why', async () => {
  const { $, $$ } = await open();
  assert.deepEqual($$('#sources-layers thead th').map(th => th.textContent), ['Data', 'Fetched from', 'Fetched on', 'Records']);
  assert.match($('#sources-records').textContent, /fetched for a rectangle around the city, so there are more of them than the city has/);
  assert.doesNotMatch($('#data-view-sources').textContent, /two sources|combined/, 'roads are measured on one network, never two combined');
  assert.match($('#sources-stale').textContent, /Fetched again after these figures were computed/);
  const fresh = { ...metaJSON, sources: { ...metaJSON.sources, layers: metaJSON.sources.layers.filter(l => l.fetched_date) } };
  const page = await open(fresh);
  assert.equal(page.$('#sources-stale'), null);
});

test('each part of the results has the day it was computed, under a reader\'s name', async () => {
  const { $$ } = await open();
  assert.deepEqual(rows($$, 'sources-parts'), [
    ['Paved area, shared ground counted once', '2025-12-21'],
    ['Parking', '2025-12-20'],
    ['Roads', '2025-12-20'],
    ['Fire response', '2025-12-21'],
    ['Sidewalks', '2025-12-20'],
  ]);
});

test('the lead names the snapshot and its date, or says the results are not published yet', async () => {
  let page = await open({ ...metaJSON, snapshot: '2026-01 <release>' });
  assert.match(page.$('#sources-lead').textContent, /^These figures are the snapshot 2026-01 <release>, taken on 2026-01-01\./);
  assert.equal(page.$('#sources-lead strong').textContent, '2026-01 <release>');
  page = await open({ ...metaJSON, snapshot: undefined, latest_compute: true });
  assert.match(page.$('#sources-lead').textContent, /latest results, which have not been published as a snapshot yet/);
});

test('a missing or partial layer is listed with the reason', async () => {
  const { $, $$ } = await open({
    ...metaJSON,
    missing_resources: ['sidewalks', 'parking'],
    empty_sources: { sidewalks: ['overpass'] },
    failing_sources: { parking: ['overpass'], roads: ['arcgis'] },
  });
  assert.deepEqual($$('#sources-gaps li').map(li => li.textContent), [
    'Sidewalks: no data, none mapped in OpenStreetMap',
    'Parking: no data, the last fetch from OpenStreetMap failed',
    'Roads: partial, the last fetch from ArcGIS failed',
  ]);
  const whole = await open();
  assert.equal(whole.$('#sources-gaps'), null);
  assert.ok($('#sources-parts'));
});

test('an upstream or part the page has no name for is shown by its own', async () => {
  const meta = { ...metaJSON, sources: {
    parts: [{ part: 'service:transit', computed_date: '2026-02-02' }],
    layers: [{ layer: 'transit_stops', source: 'gtfs<feed>', fetched_date: '2026-02-01', feature_count: 1234 }],
  } };
  const { $, $$ } = await open(meta);
  assert.deepEqual(rows($$, 'sources-layers'), [['Transit stops', 'Gtfs<feed>', '2026-02-01', '1,234']]);
  assert.deepEqual(rows($$, 'sources-parts'), [['Transit', '2026-02-02']]);
  assert.equal($('#sources-layers td').querySelector('feed'), null);
});

test('a city with no results has no Sources section, and a link to it opens Pavement', async () => {
  const meta = Object.fromEntries(Object.entries(metaJSON).filter(([key]) => key !== 'sources'));
  const { $, win } = await open(meta);
  assert.equal($('#data-view-sources-btn').hidden, true);
  assert.equal($('#data-view-sources').innerHTML, '');
  assert.equal($('#data-view-pavement').hidden, false);
  assert.equal(new URLSearchParams(win.location.search).get('view'), null);
});

test('a city with no fire stations fetched says the response times are left out', async () => {
  const layers = metaJSON.sources.layers.filter((l) => l.layer !== 'fire_stations');
  assert.ok(layers.length > 0 && layers.length < metaJSON.sources.layers.length, 'fixture must fetch fire stations');
  const { $$ } = await open({ ...metaJSON, sources: { ...metaJSON.sources, layers } });
  assert.deepEqual($$('#sources-gaps li').map((li) => li.textContent),
    ['Fire stations: no data, so fire response times are left out']);
});
