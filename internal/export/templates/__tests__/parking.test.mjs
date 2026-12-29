// Estimated parking spaces on the dashboard: the
// stats panel shows the count for the parking card only, Compare's metric
// extraction reads it, and a city without the estimate shows a dash, not zero.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { load, openCity, compareCities, figure } from './harness.mjs';
import { metaJSON, fullData } from './fixtures.mjs';

const fixtureSpaces = metaJSON.stats.find((s) => s.resource_type === 'parking').parking_spaces;

test('the fixture parking stat carries parking_spaces', () => {
  assert.ok(fixtureSpaces > 0, 'the Go fixture must supply parking_spaces for parking');
  for (const s of metaJSON.stats) {
    if (s.resource_type !== 'parking') assert.equal(s.parking_spaces, undefined, s.resource_type + ' must omit parking_spaces');
  }
});

test('the stats panel shows the estimated spaces for parking only', async () => {
  const { $$ } = await openCity({ data: fullData });
  // Each resource lists its area, and parking adds its spaces.
  const groups = $$('#stats .type-rows');
  const values = (c) => Array.from(c.querySelectorAll('.stat-row .stat-value'), (v) => v.textContent);
  const parking = groups.find((c) => c.dataset.type === 'parking');
  assert.ok(parking, 'no parking rows rendered');
  assert.equal(values(parking).length, 2);
  assert.equal(values(parking).at(-1), fixtureSpaces.toLocaleString('en-US'));
  assert.ok(groups.length > 1, 'only parking rendered');
  for (const c of groups) {
    if (c !== parking) assert.equal(values(c).length, 1, 'only parking carries a spaces row');
  }
});

test('extractMetrics reads parkingSpaces and defaults to 0 when absent', async () => {
  const { win, flush } = load({ data: fullData });
  await flush();
  const withSpaces = win.extractMetrics({ name: 'A', slug: 'a', meta: { stats: [{ resource_type: 'parking', area: 10, parking_spaces: 321 }] }, scenarios: null, seed: null, forecast: [] });
  assert.equal(withSpaces.parkingSpaces, 321);
  const without = win.extractMetrics({ name: 'B', slug: 'b', meta: { stats: [{ resource_type: 'parking', area: 10 }] }, scenarios: null, seed: null, forecast: [] });
  assert.equal(without.parkingSpaces, 0, 'a meta without the estimate must read as 0, which shows as no figure');
});

test('Compare shows the parking spaces, and a dash without the estimate', async () => {
  const h = load({ data: fullData, url: '/compare/' });
  await h.flush();
  const city = (meta) => ({ name: 'c', meta, scenarios: fullData['scenarios.json'], seed: fullData['forecast_seed.json'], forecast: fullData['forecast.json'] });
  const noSpaces = (stats) => stats.map((s) => ({ ...s, parking_spaces: undefined }));
  compareCities(h, [city(metaJSON), city({ ...metaJSON, stats: noSpaces(metaJSON.stats), city_stats: noSpaces(metaJSON.city_stats) })]);
  assert.equal(figure(h, 'spaces', 0).textContent, fixtureSpaces.toLocaleString('en-US'));
  assert.ok(figure(h, 'spaces', 1).querySelector('.no-figure'));
});

test('no parking is a zero that medians count; no data stays a dash', async () => {
  const h = load({ data: fullData, url: '/compare/' });
  await h.flush();
  const city = (areas, extra = {}) => ({ name: 'c', scenarios: null, seed: null, forecast: [],
    meta: { ...metaJSON, ...extra, city_stats: metaJSON.city_stats.filter((s) => areas[s.resource_type] !== null)
      .map((s) => (s.resource_type in areas ? { ...s, area: areas[s.resource_type], parking_spaces: undefined } : s)) } });
  compareCities(h, [city({ parking: null, sidewalks: null }), city({ parking: 0, sidewalks: 0 }), city({ parking: null, sidewalks: null }, { missing_resources: ['parking', 'sidewalks'] })]);
  for (const i of [0, 1]) {
    assert.deepEqual(['parking', 'spaces', 'sidewalks'].map((k) => figure(h, k, i).textContent), ['0', '0', '0.0%'], 'column ' + i);
  }
  for (const k of ['parking', 'spaces', 'sidewalks']) assert.ok(figure(h, k, 2).querySelector('.no-figure'), k + ' of a city with no data');
  // A city whose files did not load has no figure either.
  compareCities(h, [{ name: 'c', meta: null, scenarios: null, seed: null, forecast: null }]);
  for (const k of ['parking', 'spaces', 'sidewalks']) assert.ok(figure(h, k, 0).querySelector('.no-figure'), k + ' of a city with no meta.json');
});

test('a sliver of parking does not read as none', async () => {
  const h = load({ data: fullData, url: '/compare/' });
  await h.flush();
  const fmt = h.get("figures(30).find((f) => f.key === 'parking').fmt");
  assert.equal(fmt(0.2, 30), 'under 1');
  assert.equal(fmt(0, 30), '0');
});
