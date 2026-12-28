// Overlapping data loads: switching cities while the previous city's files are
// still in flight must leave the NEWER city on screen. loadCityData and
// loadFinancials each bump a generation counter and bail after every await if
// a newer load has started. These specs make the race happen: the outgoing
// city's response is held until after the incoming city's lands.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { hexFC, load, openCity } from './harness.mjs';
import { fullData, metaJSON, readFixture, scenariosJSON } from './fixtures.mjs';

const mapData = {
  ...fullData,
  'meta.json': metaJSON,
  'hexgrid.geojson': hexFC([{ all: { roads: { area: 1000, share: 0.4 } }, city_same: 1 }]),
};

// perCity gives alpha-ca and beta-ca their own copy of file, tagged so a spec
// can tell whose data is on screen. Per-city keys come FIRST: the fetch stub
// matches by suffix and takes the first key that matches, so a bare
// 'meta.json' listed earlier would answer for every city.
function perCity(file, base, tag) {
  return {
    ['cities/alpha-ca/data/' + file]: tag(structuredClone(base), 'alpha'),
    ['cities/beta-ca/data/' + file]: tag(structuredClone(base), 'beta'),
  };
}

test('a slow load for the previous city cannot overwrite the city switched to', async () => {
  const data = {
    ...perCity('meta.json', metaJSON, (m, who) => ({ ...m, name: who + ' project' })),
    ...fullData,
  };
  // The page loads CITIES[0] (Alpha) once the map is ready; hold Alpha's
  // meta.json so that load is still in flight when the user switches to Beta.
  const { win, get, flush, release, fireMap } = load({ data, hold: ['cities/alpha-ca/data/meta.json'] });
  const shown = () => get('lastCityMeta && lastCityMeta.name');
  await flush();
  fireMap('load');
  await flush();
  assert.equal(shown(), null, 'Alpha\'s held load should not have rendered yet');

  win.selectCity('beta-ca');
  await flush();
  assert.equal(shown(), 'beta project', 'the Beta load did not render');

  // Alpha's response finally arrives. It belongs to a superseded load and must
  // be dropped rather than replace Beta's stats (or re-add its map sources,
  // which the MapLibre-faithful stub would throw on).
  release('cities/alpha-ca/data/meta.json');
  await flush(12);
  assert.equal(shown(), 'beta project', 'a stale Alpha response overwrote Beta');
});

test('a slow financials load for the previous city cannot replace the new one', async () => {
  const data = {
    ...perCity('scenarios.json', scenariosJSON, (s, who) => ({ ...s, __city: who })),
    ...fullData,
  };
  const { win, get, flush, release } = load({ data, hold: ['cities/alpha-ca/data/scenarios.json'] });
  await flush();

  win.selectCity('beta-ca');
  await flush();
  assert.equal(get('scenarioData && scenarioData.__city'), 'beta', 'the Beta financials did not load');

  release('cities/alpha-ca/data/scenarios.json');
  await flush(12);
  assert.equal(get('scenarioData && scenarioData.__city'), 'beta', 'a stale Alpha scenarios.json replaced Beta');
});

// While a city loads, the map's controls would act on the city that is gone:
// a box unticked then came back ticked over a map still drawn without it.
test('the map\'s controls act on nothing while a city loads', async () => {
  const h = await openCity({ data: mapData });
  assert.ok(h.$$('#toggles input').length > 0, 'fixture: the map has no layer boxes');
  h.hold('cities/beta-ca/data/meta.json');
  h.win.selectCity('beta-ca');
  await h.flush();
  assert.equal(h.$$('#toggles input').length, 0, 'the last city\'s boxes are still offered');
  assert.equal(h.$('#region-select-btn').disabled, true);

  h.release('cities/beta-ca/data/meta.json');
  await h.flush(12);
  assert.equal(h.$('#region-select-btn').disabled, false);
  assert.ok(h.$$('#toggles input').length > 0, 'the new city\'s layers have no boxes');
  assert.ok(h.$$('#toggles input').every((box) => box.checked));
});

test('a Color by chosen while a city loads is drawn once its data is in', async () => {
  const h = await openCity({ data: mapData });
  h.win.selectTab('map-tab');
  h.hold('cities/beta-ca/data/meta.json');
  h.win.selectCity('beta-ca');
  await h.flush();
  h.win.selectHexMetric('maintained_area');
  assert.equal(new URL(h.win.location.href).searchParams.get('metric'), 'maintained_area');

  h.release('cities/beta-ca/data/meta.json');
  await h.flush(12);
  assert.equal(h.get('hexMetric'), 'maintained_area', 'the choice was dropped');
  assert.equal(h.$('#hex-metric').value, 'maintained_area');
  assert.equal(new URL(h.win.location.href).searchParams.get('metric'), 'maintained_area');
});

// Forecast and Materials read the same three files: one load serves both,
// and what only redraws them (the owners, the units, a sub-tab) asks for none.
const FORECAST_FILES = ['scenarios.json', 'forecast_seed.json', 'forecast.json'];
const asked = (h, city) => h.fetches().filter((f) => FORECAST_FILES.some((n) => f === `cities/${city}/data/${n}`)).map((f) => f.split('/').pop()).sort();

test('Forecast and Materials share one load of a city\'s files', async () => {
  const h = load({ data: fullData, url: 'https://example.test/index.html?city=alpha-ca&tab=forecast&view=materials' });
  await h.flush(12);
  assert.ok(h.chartsOn('#forecast-tab').length > 0);
  h.win.selectScope('all');
  h.win.selectUnits('metric');
  h.win.selectSubtab('forecast-tab', 'money');
  h.win.selectSubtab('forecast-tab', 'materials');
  await h.flush(12);
  assert.deepEqual(asked(h, 'alpha-ca'), [...FORECAST_FILES].sort());
  h.win.selectCity('beta-ca');
  await h.flush(12);
  assert.deepEqual(asked(h, 'beta-ca'), [...FORECAST_FILES].sort());
});

test('a failed load of the forecast files is asked for again', async () => {
  let down = true;
  const before = (win) => {
    const get = win.fetch;
    win.fetch = async (url) => { const r = await get(url); return down && String(url).includes('scenarios.json') ? { ok: false, status: 503 } : r; };
  };
  const h = load({ data: fullData, before, url: 'https://example.test/index.html?city=alpha-ca&tab=forecast&view=materials' });
  await h.flush(12);
  assert.match(h.$('#forecast-tab').textContent, /The forecast for this city could not be loaded/);
  down = false;
  h.win.selectSubtab('forecast-tab', 'money');
  h.win.selectSubtab('forecast-tab', 'materials');
  await h.flush(12);
  assert.equal(h.$('#materials-headlines').hidden, false, 'Materials kept the failure');
});

test('a link to any page starts each load once', async () => {
  for (const tab of ['summary', 'map', 'forecast', 'data', 'explore', 'compare', 'totals', 'about']) {
    const h = load({ data: { ...fullData, 'compare.json': readFixture('compare.json') }, url: 'https://example.test/index.html?tab=' + tab });
    h.fireMap('style.load');
    await h.flush(12);
    const seen = h.fetches();
    assert.deepEqual(seen.filter((f, i) => seen.indexOf(f) !== i), [], tab + ' asked twice');
    assert.equal(seen.includes('compare.json'), ['explore', 'compare', 'totals'].includes(tab), tab);
  }
});

test('switching pages while a city loads keeps the scope in every history entry', async () => {
  const h = await openCity({ data: mapData, url: 'https://example.test/index.html?city=alpha-ca&tab=map&scope=all' });
  const scope = () => new URL(h.win.location.href).searchParams.get('scope');
  assert.equal(scope(), 'all', 'fixture: both scopes have data');
  h.hold('cities/beta-ca/data/meta.json');
  h.hold('cities/beta-ca/data/scenarios.json');
  h.win.selectCity('beta-ca');
  await h.flush();
  h.win.selectTab('data-tab');
  h.win.selectTab('compare-tab');
  assert.equal(scope(), 'all');
  h.release('cities/beta-ca/data/meta.json');
  h.release('cities/beta-ca/data/scenarios.json');
  await h.flush(12);
  h.win.history.back();
  await h.flush();
  assert.equal(new URL(h.win.location.href).searchParams.get('tab'), 'data');
  assert.equal(scope(), 'all', 'the entry was written without the scope');
});

test('the scope stays in history while only the forecast is still loading', async () => {
  const h = await openCity({ data: { 'cities/beta-ca/data/hexgrid.geojson': hexFC([]), ...mapData },
    url: 'https://example.test/index.html?city=alpha-ca&tab=map&scope=all' });
  h.hold('cities/beta-ca/data/scenarios.json');
  h.win.selectCity('beta-ca');
  await h.flush(12);
  h.win.selectTab('data-tab');
  h.win.selectTab('about-tab');
  h.release('cities/beta-ca/data/scenarios.json');
  await h.flush(12);
  h.win.history.back();
  await h.flush();
  assert.equal(new URL(h.win.location.href).searchParams.get('tab'), 'data');
  assert.equal(new URL(h.win.location.href).searchParams.get('scope'), 'all');
});

test('a city with one scope offers no toggle once its map is in, its forecast still loading', async () => {
  const h = await openCity({ data: {
    'cities/beta-ca/data/hexgrid.geojson': hexFC([{ all: { roads: { area: 1000, share: 0.4 } } }]), ...mapData,
  }, url: 'https://example.test/index.html?city=alpha-ca&tab=map&scope=all' });
  h.hold('cities/beta-ca/data/scenarios.json');
  h.win.selectCity('beta-ca');
  await h.flush(12);
  assert.equal(h.$('#scope-toggle').hidden, true, 'a click on City would empty the map');
  h.win.selectTab('data-tab');
  assert.equal(new URL(h.win.location.href).searchParams.get('scope'), 'all', 'the forecast may yet show the toggle');
  h.release('cities/beta-ca/data/scenarios.json');
  await h.flush(12);
  assert.equal(h.$('#scope-toggle').hidden, false, 'fixture: the forecast has both scopes');
});

test('Back keeps the scope of a city whose forecast fails before its map is in', async () => {
  const h = await openCity({ data: {
    'cities/beta-ca/data/hexgrid.geojson': hexFC([{ all: { roads: { area: 1000, share: 0.4 } } }]),
    'cities/beta-ca/data/scenarios.json': { all: scenariosJSON.all },
    ...mapData,
  }, url: 'https://example.test/index.html?city=alpha-ca&tab=map&scope=all' });
  const scope = () => new URL(h.win.location.href).searchParams.get('scope');
  h.win.selectCity('beta-ca');
  await h.flush(12);
  assert.equal(h.$('#scope-toggle').hidden, true, 'fixture: Beta has one scope');
  h.hold('cities/alpha-ca/data/hexgrid.geojson');
  const get = h.win.fetch;
  h.win.fetch = (url, ...rest) => (/alpha-ca\/data\/scenarios/.test(String(url))
    ? Promise.resolve({ ok: false, status: 500 }) : get(url, ...rest));
  h.win.history.back();
  await h.flush(12);
  assert.equal(scope(), 'all');
  h.win.selectTab('data-tab');
  h.release('cities/alpha-ca/data/hexgrid.geojson');
  await h.flush(12);
  h.win.history.back();
  await h.flush(12);
  assert.equal(scope(), 'all');
  assert.equal(h.$('#scope-toggle').hidden, false);
});

test('a city with one scope hides the toggle once its data is in', async () => {
  const h = await openCity({ data: {
    'cities/beta-ca/data/hexgrid.geojson': hexFC([{ all: { roads: { area: 1000, share: 0.4 } } }]),
    'cities/beta-ca/data/scenarios.json': { all: scenariosJSON.all },
    ...mapData,
  }, url: 'https://example.test/index.html?city=alpha-ca&tab=map' });
  assert.equal(h.$('#scope-toggle').hidden, false, 'fixture: Alpha has both scopes');
  h.win.selectScope('all');
  h.win.selectCity('beta-ca');
  await h.flush(12);
  assert.equal(h.$('#scope-toggle').hidden, true);
  assert.equal(new URL(h.win.location.href).searchParams.get('scope'), null, 'a hidden toggle left its scope in the address');
});
