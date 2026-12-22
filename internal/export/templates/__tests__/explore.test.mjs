// Explore lists every city as a table row: searched, sorted, filtered by its
// pills, and opened for every figure. The fixture's three cities share one
// set of data files, so specs that need them to differ vary the files per city.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { load, params } from './harness.mjs';
import { fullData, readFixture } from './fixtures.mjs';

const roads = (forecast) => forecast.find((f) => f.resource_type === 'roads');

// cityFiles is the three cities' files, their budgets the given shares of
// what holds their streets steady (null: no budget).
/** @param {Record<string, number | null>} shares */
function cityFiles(shares) {
  const data = {};
  for (const [slug, share] of Object.entries(shares)) {
    const forecast = readFixture('forecast.json');
    const fe = roads(forecast);
    fe.current_budget = share === null ? undefined : fe.break_even_budget * share;
    data[`cities/${slug}/data/forecast.json`] = forecast;
  }
  return { ...data, ...fullData };
}

const files = cityFiles({ 'alpha-ca': 0.5, 'beta-ca': null, 'gamma-or': 0.8 });

async function explore(query = '', data = files) {
  const h = load({ data, url: 'https://example.test/index.html?tab=explore' + query });
  await h.flush(20);
  return h;
}

const rows = (h) => h.$$('#explore-table tbody tr[data-key]').map((r) => r.dataset.key);
const cell = (h, slug, key) => {
  const i = h.$$('#explore-table thead th').findIndex((th) => th.querySelector(`[data-sort="${key}"]`));
  return h.$(`#explore-table tr[data-key="${slug}"]`).cells[i];
};
async function click(h, sel) {
  assert.ok(h.$(sel), 'nothing matches ' + sel);
  h.$(sel).click();
  await h.flush(12);
}

test('Explore opens on the best score first, cities without one last', async () => {
  const h = await explore();
  assert.deepEqual(rows(h), ['gamma-or', 'alpha-ca', 'beta-ca']);
  assert.equal(cell(h, 'alpha-ca', 'score').textContent, '50');
  const none = cell(h, 'beta-ca', 'score').querySelector('.no-figure');
  assert.ok(none && none.title.length > 0, 'a missing score is not explained');
  assert.equal(params(h.win).get('sort'), null, 'the default sort is in the URL');
});

test('the sort, columns and search are in the URL and come back from it', async () => {
  const h = await explore();
  await click(h, '#explore-cols [data-cols="streets"]');
  await click(h, '#explore-table [data-sort="population"]');
  const search = h.$('#explore-search');
  search.value = 'a, ca';
  search.dispatchEvent(new h.win.Event('input'));
  await h.flush(12);
  h.get('Router.replace()');
  const p = params(h.win);
  assert.deepEqual([p.get('cols'), p.get('sort'), p.get('q')], ['streets', '-population', 'a, ca']);

  const again = await explore('&cols=streets&sort=-population&q=a%2C+ca');
  assert.deepEqual(rows(again), rows(h));
  assert.equal(again.$('#explore-search').value, 'a, ca');
  assert.ok(again.$('#explore-table th[aria-sort="descending"] [data-sort="population"]'));

  // They are Explore's: another tab's URL carries none of them.
  h.win.selectTab('map-tab');
  for (const k of ['cols', 'sort', 'q']) assert.equal(params(h.win).get(k), null, k);
});

test('an unknown sort or column set in the URL is ignored', async () => {
  const h = await explore('&cols=nope&sort=-nope');
  assert.deepEqual(rows(h), ['gamma-or', 'alpha-ca', 'beta-ca']);
});

test('search matches names and tags', async () => {
  const h = await explore('&q=metro');
  assert.deepEqual(rows(h).sort(), ['alpha-ca', 'beta-ca']);
  const none = await explore('&q=zzz');
  assert.deepEqual(rows(none), []);
  assert.ok(none.$('#explore-table .table-empty'));
});

test('a row pill filters the site and stays on Explore', async () => {
  const h = await explore();
  await click(h, '#explore-table .pill[data-tag="Metro"]');
  assert.deepEqual(rows(h).sort(), ['alpha-ca', 'beta-ca']);
  assert.deepEqual(params(h.win).getAll('tag'), ['group:Metro']);
  assert.ok(h.$('#explore-tab').classList.contains('active'));
});

test('a row opens to every figure, whatever the columns', async () => {
  const h = await explore();
  await click(h, '#explore-table tr[data-key="alpha-ca"] .row-toggle');
  const detail = h.$('#explore-table .table-detail');
  const labels = Array.from(detail.querySelectorAll('dt')).map((d) => d.textContent);
  assert.equal(labels.length, h.get('figures(20)').length);
  assert.equal(new Set(labels).size, labels.length, 'a figure is listed twice');
  assert.ok(detail.querySelector('[data-open-tab="map-tab"]'));
});

test('a city name opens its finances', async () => {
  const h = await explore();
  await click(h, '#explore-table [data-open-city="gamma-or"]');
  assert.equal(params(h.win).get('city'), 'gamma-or');
  assert.ok(h.$('#financials-tab').classList.contains('active'));
});

test('a figure that reads a layer the city lacks is a dash, not a zero', async () => {
  const meta = readFixture('meta.json');
  meta.missing_resources = ['parking'];
  const h = await explore('&cols=streets', { 'cities/alpha-ca/data/meta.json': meta, ...files });
  assert.ok(cell(h, 'alpha-ca', 'maintained').querySelector('.no-figure'));
  assert.equal(cell(h, 'gamma-or', 'maintained').querySelector('.no-figure'), null);
});

test('the Map panel shows the city\'s tags; one opens the cities that share it', async () => {
  const h = load({ data: files, url: 'https://example.test/index.html?city=gamma-or' });
  await h.flush(12);
  await click(h, '#city-pills .pill[data-tag="state:OR"]');
  assert.ok(h.$('#explore-tab').classList.contains('active'));
  assert.deepEqual(rows(h), ['gamma-or']);
});
