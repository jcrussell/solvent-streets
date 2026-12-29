// compare.json: Compare and Aggregate load one
// site-level rollup instead of four files per city, and render exactly what
// the per-city files would have given them. `pvmt serve` has no rollup, so a
// 404 falls back to the per-city files without an error banner.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { load, pageConfig, figure } from './harness.mjs';
import { fullData, readFixture } from './fixtures.mjs';

const withRollup = { ...fullData, 'compare.json': readFixture('compare.json') };

/** @param {any} data @param {string} url */
async function render(data, url) {
  const h = load({ data, url });
  await h.flush(12);
  return h;
}

const perCityFiles = (fetches) => fetches.filter((f) => /cities\/(alpha-ca|beta-ca|gamma-or)\/data\/(meta|scenarios|forecast_seed|forecast)\.json$/.test(f));

test('Compare renders the same from compare.json as from the per-city files', async () => {
  const rollup = await render(withRollup, '/compare/');
  const files = await render(fullData, '/compare/');

  assert.equal(perCityFiles(rollup.fetches()).length, 0,
    'with compare.json the tab must not fetch per-city files');
  assert.equal(perCityFiles(files.fetches()).length, 12, 'fallback did not fetch four files for each city');
  const board = (h) => h.doc.getElementById('compare-table').innerHTML;
  assert.ok(board(rollup).length > 0, 'Compare did not render from the rollup');
  assert.equal(board(rollup), board(files));
});

test('Aggregate renders the same from compare.json as from the per-city files', async () => {
  const rollup = await render(withRollup, '/totals/');
  const files = await render(fullData, '/totals/');
  const cards = (h) => h.doc.getElementById('aggregate-headlines').innerHTML;
  assert.ok(cards(rollup).length > 0, 'aggregate cards did not render from the rollup');
  assert.equal(cards(rollup), cards(files));
});

test('a missing compare.json falls back quietly', async () => {
  const h = await render(fullData, '/compare/');
  assert.ok(h.fetches().includes('compare.json'), 'the rollup was never tried');
  const banner = h.doc.getElementById('error-banner-list');
  assert.ok(!/compare\.json/.test(banner ? banner.textContent : ''),
    'a 404 on compare.json must not raise the error banner');
});

// The rollup format the page reads is the exporter's (compare_version in
// PVMT_CONFIG); a rollup of another format falls back to the per-city files.
test('a compare.json of another format falls back to the per-city files', async () => {
  const rollup = readFixture('compare.json');
  assert.equal(rollup.v, pageConfig().compare_version, 'the fixture rollup is at the page config version');
  const h = await render({ ...fullData, 'compare.json': { ...rollup, v: rollup.v + 1 } }, '/compare/');
  assert.equal(perCityFiles(h.fetches()).length, 12, 'an unknown rollup format must not be read');
});

// A layer a city has no data for is in its rollup entry as it is in its
// meta.json, so the rollup leaves the city out of the figures that read that layer
// instead of counting the gap as a zero.
test('Compare leaves a city missing a layer out of its medians from compare.json too', async () => {
  const noSidewalks = { ...fullData['meta.json'], missing_resources: ['sidewalks'] };
  const rollup = readFixture('compare.json');
  const cities = rollup.cities.map((/** @type {any} */ c) =>
    (c.slug === 'beta-ca' ? { ...c, meta: { ...c.meta, missing_resources: ['sidewalks'] } } : c));
  // Beta's own meta.json is listed first: the harness serves the first key
  // a URL ends with.
  const files = { 'beta-ca/data/meta.json': noSidewalks, ...fullData };
  const fromRollup = await render({ ...files, 'compare.json': { ...rollup, cities } }, '/compare/');
  const fromFiles = await render(files, '/compare/');

  assert.equal(perCityFiles(fromRollup.fetches()).length, 0, 'the rollup was not read');
  // Alpha against all three cities: two of them have the figure.
  assert.match(figure(fromFiles, 'sidewalks', 1).textContent, /2 of 3 cities$/, 'the per-city files count Beta on a layer it lacks');
  const board = (h) => h.doc.getElementById('compare-table').innerHTML;
  assert.equal(board(fromRollup), board(fromFiles));
});
