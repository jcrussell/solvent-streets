// The Map tab's side panel: its City Summary and pavement cards follow the
// Jurisdiction toggle, as the Data tab's tiles do, and say whose pavement
// they count (site review 2026-11-30: the panel showed every owner's
// figures while the toggle read City Only).
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { load } from './harness.mjs';
import { fullData, metaJSON } from './fixtures.mjs';

function scoped(meta) {
  const stat = (rt, area, extra = {}) => ({ resource_type: rt, area, feature_count: 1, ...extra });
  return {
    ...meta,
    city_area: 10_000_000,
    stats: [stat('roads', 1_000_000), stat('parking', 200_000, { parking_spaces: 4000 }), stat('sidewalks', 100_000)],
    total_paved: 1_200_000, paved_share: 0.12,
    city_stats: [stat('roads', 600_000), stat('parking', 50_000, { parking_spaces: 900 }), stat('sidewalks', 90_000)],
    city_total_paved: 700_000, city_paved_share: 0.07,
  };
}

async function open(meta) {
  const page = load({ data: { ...fullData, 'meta.json': meta }, url: 'https://example.test/index.html?city=alpha-ca' });
  await page.flush();
  await page.win.loadCityData();
  await page.flush();
  page.win.selectUnits('metric');
  await page.flush();
  return page;
}

const rows = ($$) => Object.fromEntries($$('#stats .stat-card').flatMap(card => {
  const h = card.querySelector('h3').textContent;
  return [...card.querySelectorAll('.stat-row')].filter(r => r.querySelector('.stat-value'))
    .map(r => [h + ' / ' + r.querySelector('.stat-label').textContent, r.querySelector('.stat-value').textContent]);
}));

test('the Map panel shows the city\'s own pavement by default and every owner\'s on the toggle', async () => {
  const { $, $$, win, flush } = await open(scoped(metaJSON));
  let r = rows($$);
  assert.equal(r['City Summary / Paved Footprint (ha)'], '70.0');
  assert.equal(r['City Summary / Paved Share'], '7.0%');
  assert.equal(r['roads / Area (ha)'], '60.0');
  assert.equal(r['parking / Parking spaces'], '900');
  assert.match($('#stats-scope-note').textContent, /^City-maintained/);
  win.selectScope('all', { push: false });
  await flush();
  r = rows($$);
  assert.equal(r['City Summary / Paved Footprint (ha)'], '120.0');
  assert.equal(r['City Summary / Paved Share'], '12.0%');
  assert.equal(r['roads / Area (ha)'], '100.0');
  assert.equal(r['parking / Parking spaces'], '4,000');
  assert.match($('#stats-scope-note').textContent, /^Every owner's/);
});

test('a city that maintains none of its own falls back to every owner\'s pavement and says so', async () => {
  const { $, $$ } = await open({ ...scoped(metaJSON), city_stats: [] });
  assert.equal(rows($$)['City Summary / Paved Share'], '12.0%');
  assert.match($('#stats-scope-note').textContent, /maintains none of its own/);
});
