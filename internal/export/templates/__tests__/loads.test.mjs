// A city's loads: each starts once, and what the reader does while one is
// still in flight holds once it lands.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { hexFC, load, openCity, params } from './harness.mjs';
import { fullData, metaJSON, readFixture, scenariosJSON } from './fixtures.mjs';

const mapData = {
  ...fullData,
  'meta.json': metaJSON,
  'hexgrid.geojson': hexFC([{ all: { roads: { area: 1000, share: 0.4 } }, city_same: 1 }]),
};

// loading opens Alpha at query with file still on its way, and its map drawn.
async function loading(file, query, data = mapData) {
  const h = load({ data, url: '/cities/alpha-ca/' + query, hold: [file] });
  await h.flush();
  h.fireMap('style.load');
  await h.flush(12);
  return h;
}

// While a city loads there is nothing for the map's controls to act on.
test('the map\'s controls act on nothing while a city loads', async () => {
  const h = await loading('meta.json', '?tab=map');
  assert.equal(h.$$('#toggles input').length, 0);
  assert.equal(h.$('#region-select-btn').disabled, true);

  h.release('meta.json');
  await h.flush(12);
  assert.equal(h.$('#region-select-btn').disabled, false);
  assert.ok(h.$$('#toggles input').length > 0, 'the city\'s layers have no boxes');
  assert.ok(h.$$('#toggles input').every((box) => box.checked));
});

test('a Color by chosen while a city loads is drawn once its data is in', async () => {
  const h = await loading('meta.json', '?tab=map');
  h.win.selectHexMetric('maintained_area');
  assert.equal(params(h.win).get('metric'), 'maintained_area');

  h.release('meta.json');
  await h.flush(12);
  assert.equal(h.get('hexMetric'), 'maintained_area', 'the choice was dropped');
  assert.equal(h.$('#hex-metric').value, 'maintained_area');
  assert.equal(params(h.win).get('metric'), 'maintained_area');
});

// Forecast and Materials read the same three files: one load serves both,
// and what only redraws them (the owners, the units, a sub-tab) asks for none.
const FORECAST_FILES = ['scenarios.json', 'forecast_seed.json', 'forecast.json'];
const asked = (h, city) => h.fetches().filter((f) => FORECAST_FILES.some((n) => f === `cities/${city}/data/${n}`)).map((f) => f.split('/').pop()).sort();

test('Forecast and Materials share one load of a city\'s files', async () => {
  const h = load({ data: fullData, url: '/cities/alpha-ca/?tab=forecast&view=materials' });
  await h.flush(12);
  assert.ok(h.chartsOn('#forecast-tab').length > 0);
  h.win.selectScope('all');
  h.win.selectUnits('metric');
  h.win.selectSubtab('forecast-tab', 'money');
  h.win.selectSubtab('forecast-tab', 'materials');
  await h.flush(12);
  assert.deepEqual(asked(h, 'alpha-ca'), [...FORECAST_FILES].sort());
});

test('a failed load of the forecast files is asked for again', async () => {
  let down = true;
  const before = (win) => {
    const get = win.fetch;
    win.fetch = async (url) => { const r = await get(url); return down && String(url).includes('scenarios.json') ? { ok: false, status: 503 } : r; };
  };
  const h = load({ data: fullData, before, url: '/cities/alpha-ca/?tab=forecast&view=materials' });
  await h.flush(12);
  assert.match(h.$('#forecast-tab').textContent, /The forecast for this city could not be loaded/);
  down = false;
  h.win.selectSubtab('forecast-tab', 'money');
  h.win.selectSubtab('forecast-tab', 'materials');
  await h.flush(12);
  assert.equal(h.$('#materials-headlines').hidden, false, 'Materials kept the failure');
});

test('every page starts each load once, and only the loads it shows', async () => {
  const city = ['', '?tab=map', '?tab=forecast', '?tab=data'].map((q) => '/cities/alpha-ca/' + q);
  const site = ['/explore/', '/compare/', '/totals/', '/about/'];
  for (const url of city.concat(site)) {
    const h = load({ data: { ...fullData, 'compare.json': readFixture('compare.json') }, url });
    h.fireMap('style.load');
    await h.flush(12);
    const seen = h.fetches();
    assert.deepEqual(seen.filter((f, i) => seen.indexOf(f) !== i), [], url + ' asked twice');
    assert.equal(seen.some((f) => f.endsWith('compare.json')), site.includes(url) && url !== '/about/', url);
    assert.equal(seen.some((f) => f.includes('cities/')), city.includes(url), url + ' asked for ' + seen);
  }
});

test('switching tabs while a city loads keeps the scope in every history entry', async () => {
  for (const file of ['meta.json', 'scenarios.json']) {
    const h = await loading(file, '?tab=map&scope=all');
    h.win.selectTab('data-tab');
    h.win.selectTab('forecast-tab');
    assert.equal(params(h.win).get('scope'), 'all');
    h.release(file);
    await h.flush(12);
    h.win.history.back();
    await h.flush();
    assert.equal(params(h.win).get('tab'), 'data');
    assert.equal(params(h.win).get('scope'), 'all', file + ': the entry was written without the scope');
  }
});

test('a city with one scope offers no toggle once its map is in, its forecast still loading', async () => {
  const oneScope = { ...mapData, 'hexgrid.geojson': hexFC([{ all: { roads: { area: 1000, share: 0.4 } } }]) };
  const h = await loading('scenarios.json', '?tab=map&scope=all', oneScope);
  assert.equal(h.$('#scope-toggle').hidden, true, 'a click on City would empty the map');
  h.win.selectTab('data-tab');
  assert.equal(params(h.win).get('scope'), 'all', 'the forecast may yet show the toggle');
  h.release('scenarios.json');
  await h.flush(12);
  assert.equal(h.$('#scope-toggle').hidden, false, 'fixture: the forecast has both scopes');
});

test('a city with one scope hides the toggle and drops the scope from the address', async () => {
  const h = await openCity({ data: {
    ...mapData,
    'hexgrid.geojson': hexFC([{ all: { roads: { area: 1000, share: 0.4 } } }]),
    'scenarios.json': { all: scenariosJSON.all },
  }, url: '/cities/alpha-ca/?tab=map&scope=all' });
  assert.equal(h.$('#scope-toggle').hidden, true);
  assert.equal(params(h.win).get('scope'), null, 'a hidden toggle left its scope in the address');
});
