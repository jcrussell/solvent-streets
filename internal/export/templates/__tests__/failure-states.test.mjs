// What the pages show when the browser cannot do what they need: draw a map
// (no WebGL, or MapLibre missing or throwing) or run the forecast (no
// WebAssembly), and what the dashboard shows while its data loads.
//
// The map is built at the top of app.js, before the tabs are wired, so a
// throw there used to take Financials, Compare, Data and About down with it.
// A browser with no WebAssembly used to get a Forecast page whose forecast
// controls simply never appeared.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { load, openCity } from './harness.mjs';
import { fullData, readFixture } from './fixtures.mjs';

// noWebGL makes every canvas refuse a WebGL context, as a browser with WebGL
// turned off does, while 2d contexts (the charts) still work.
const noWebGL = (win) => {
  const get = win.HTMLCanvasElement.prototype.getContext;
  win.HTMLCanvasElement.prototype.getContext = function (kind) {
    return kind === 'webgl' || kind === 'webgl2' ? null : get.call(this, kind);
  };
};
// throwingMap makes MapLibre's constructor throw, as it does when it cannot
// set up its renderer.
const throwingMap = (win) => {
  win.maplibregl.Map = class { constructor() { throw new Error('Failed to initialize WebGL'); } };
};
const noMaplibre = (win) => { delete win.maplibregl; };
const noWasm = (win) => { delete win.WebAssembly; };

// An error before the style is in, from no source or tile, is a map that will
// never draw. The same error later (a bad paint value, say, while the hexes
// load) comes from a map on screen, which the note must not cover.
test('a map error is fatal only until the style is in', async () => {
  const error = { error: new Error('layers.hex-fill.paint: bad value') };
  const early = load({ data: fullData });
  early.fireMap('error', { ...error, sourceId: 'basemap' });
  assert.equal(early.$('#map .map-unavailable'), null, 'one source failing hid the map');
  early.fireMap('error', error);
  assert.ok(early.$('#map .map-unavailable'), 'no message for a map that never starts');

  const late = load({ data: fullData });
  late.fireMap('style.load');
  await late.flush();
  late.fireMap('error', error);
  assert.equal(late.$('#map .map-unavailable'), null, 'the note covered a map that draws');
});

for (const [name, before] of [['WebGL is off', noWebGL], ['the map constructor throws', throwingMap], ['MapLibre is missing', noMaplibre]]) {
  test(`when ${name}, the map pane says so and the other tabs still work`, async () => {
    const h = load({ data: fullData, before });
    await h.flush();
    const note = h.$('#map .map-unavailable');
    assert.ok(note, 'no message in the map pane');
    assert.match(note.textContent, /WebGL/);
    // The toolbar and legend act on the map, so they go with it (CSS keyed
    // on .no-map).
    assert.ok(h.$('#map-tab').classList.contains('no-map'));
    // The stats panel still fills from the city's data.
    assert.ok(h.fetches().some((k) => k.endsWith('meta.json')), 'the city data never loaded');
    assert.notEqual(h.$('#stats').textContent.trim(), '', 'the stats panel stayed empty');

    h.win.selectTab('forecast-tab');
    await h.flush();
    assert.ok(h.$('#forecast-tab').classList.contains('active'), 'Financials did not open');
    assert.ok(h.chartsOn('#charts').length > 0, 'Financials drew no chart');

    h.win.selectTab('data-tab');
    await h.flush();
    assert.notEqual(h.$('#data-view-overview').textContent.trim(), '', 'the Data tab stayed empty');

    h.win.selectTab('compare-tab');
    await h.flush();
    assert.ok(h.$('#compare-tab').classList.contains('active'), 'Compare did not open');

    h.win.selectTab('about-tab');
    assert.ok(h.$('#about-tab').classList.contains('active'), 'About did not open');
  });
}

test('a map error before the style is in shows the map-unavailable message', async () => {
  const h = load({ data: fullData });
  await h.flush();
  assert.equal(h.$('#map .map-unavailable'), null);
  h.fireMap('error');
  assert.ok(h.$('#map .map-unavailable'), 'a fatal map error left the pane blank');
});

test('a tile error is not mistaken for a map that cannot draw', async () => {
  const h = load({ data: fullData });
  await h.flush();
  for (const fn of h.win.__mapHandlers.get('error') || []) fn({ sourceId: 'osm', tile: {} });
  assert.equal(h.$('#map .map-unavailable'), null);
});

test('without WebAssembly, Financials says the interactive forecast cannot run', async () => {
  const h = load({ data: fullData, before: noWasm, url: 'https://example.test/index.html?tab=map' });
  await h.flush();
  assert.ok(h.$('#no-wasm-note').hidden, 'the note showed before a forecast tab opened');
  h.win.selectTab('forecast-tab');
  await h.flush();
  assert.equal(h.$('#no-wasm-note').hidden, false, 'no word that the forecast cannot run');
  assert.match(h.$('#no-wasm-note').textContent, /WebAssembly/);
  // The exported scenarios still chart.
  assert.ok(h.chartsOn('#charts').length > 0, 'Financials drew no chart');
});

test('with WebAssembly, the no-WASM note stays hidden', async () => {
  const h = load({ data: fullData, wasm: true });
  await h.flush();
  h.win.selectTab('forecast-tab');
  await h.flush();
  assert.ok(h.$('#no-wasm-note').hidden);
});

for (const [tab, note, file, start] of [
  ['map-tab', '#map-loading', 'hexgrid.geojson', (h) => h.fireMap('style.load')],
  ['forecast-tab', '#financials-loading', 'scenarios.json', () => {}],
  ['forecast-tab', '#materials-loading', 'scenarios.json', (h) => { h.win.selectTab('forecast-tab'); h.win.selectSubtab('forecast-tab', 'materials'); }],
]) {
  test(`${tab} shows a loading note until its data is in`, async () => {
    const h = load({ data: fullData, hold: [file] });
    await h.flush();
    start(h);
    await h.flush();
    assert.equal(h.$(note).hidden, false, `${note} was not shown while ${file} loaded`);
    h.release(file);
    await h.flush();
    assert.ok(h.$(note).hidden, `${note} stayed up after ${file} loaded`);
  });
}

test('a city switch mid-load keeps the map loading note up until the newer load is in', async () => {
  const h = load({ data: fullData });
  await h.flush();
  const release = h.hold('hexgrid.geojson');
  const first = h.win.loadCityData();
  await h.flush();
  const second = h.win.loadCityData();
  await h.flush();
  assert.equal(h.$('#map-loading').hidden, false);
  release();
  await Promise.all([first, second]);
  await h.flush();
  assert.ok(h.$('#map-loading').hidden);
});

test('on Play, a browser that cannot draw the map gets a message and no loading note', async () => {
  const h = load({ page: 'play', data: fullData, before: noWebGL });
  await h.flush();
  assert.match(h.$('#map .map-unavailable').textContent, /Play/);
  assert.equal(h.$('#loading').style.display, 'none');
  assert.equal(h.win.__goRuns || 0, 0, 'the game engine booted with no map');
  // The city select still works: the top bar was wired.
  assert.ok(h.$('#city-select'));
});

test('on Play, a browser with no WebAssembly is told so instead of left loading', async () => {
  const h = load({ page: 'play', data: fullData, before: noWasm });
  await h.flush();
  assert.match(h.$('#loading').textContent, /WebAssembly/);
});

// failing answers every request for a file ending in one of the names with a
// server error, until it is emptied.
const failing = (names) => (win) => {
  const get = win.fetch;
  win.fetch = async (url) => (names.some((n) => String(url).split('?')[0].endsWith(n)) ? { ok: false, status: 503 } : get(url));
};

test('a forecast that did not load is not called one the city does not have', async () => {
  const files = ['scenarios.json', 'forecast_seed.json', 'forecast.json'];
  const h = load({ data: fullData, before: failing(files) });
  await h.flush();
  assert.equal(h.$('#summary-none').hidden, false);
  assert.match(h.$('#summary-none').textContent, /^The forecast for this city could not be loaded\. Its streets/);
  h.win.selectTab('forecast-tab');
  await h.flush();
  assert.match(h.$('#charts .no-data').textContent, /could not be loaded/);
  const none = load({ data: { 'meta.json': fullData['meta.json'] } });
  await none.flush();
  assert.match(none.$('#summary-none').textContent, /^There is no forecast for this city yet\./);
});

test('when compare.json fails, the pages of every city say so, and the next visit tries again', async () => {
  const names = ['compare.json'];
  const h = load({ data: { ...fullData, 'compare.json': readFixture('compare.json') }, before: failing(names) });
  await h.flush();
  for (const [tab, note, content] of [['explore-tab', '#explore-loading', '#explore-content'], ['compare-tab', '#compare-loading', '#compare-content'], ['totals-tab', '#aggregate-loading', '#aggregate-content']]) {
    h.win.selectTab(tab);
    await h.flush();
    assert.match(h.$(note).textContent, /could not be loaded/, tab);
    assert.equal(h.$(content).hidden, true, tab);
  }
  assert.ok(!h.fetches().some((f) => /beta-ca\/data\/meta\.json$/.test(f)), 'a failed rollup set off four files a city');
  names.length = 0;
  h.win.selectTab('explore-tab');
  await h.flush();
  assert.equal(h.$('#explore-loading').hidden, true);
  assert.equal(h.$('#explore-content').hidden, false);
});

// The page's own seed adds up every city. Simulated for want of the city's,
// it showed all of them as one city's budget.
test('the simulator waits for the city\'s own seed, and never runs on the whole region\'s', async () => {
  const names = ['scenarios.json', 'forecast_seed.json', 'forecast.json'];
  const h = load({ data: fullData, before: failing(names) });
  await h.flush(12);
  h.win.onWasmReady();
  assert.equal(h.simCalls(), 0);
  assert.equal(h.$('#summary-whatif').hidden, true);
  assert.equal(h.$('#forecast-controls').classList.contains('visible'), false);
  assert.match(h.$('#summary-none').textContent, /could not be loaded/);

  const slow = load({ data: fullData, hold: ['forecast_seed.json'] });
  await slow.flush(12);
  slow.win.onWasmReady();
  assert.equal(slow.simCalls(), 0);
  slow.release('forecast_seed.json');
  await slow.flush(12);
  assert.ok(slow.simCalls() > 0);
  assert.equal(slow.$('#summary-whatif').hidden, false);
  assert.ok(slow.$('#forecast-controls').classList.contains('visible'));
});

test('one forecast file failing is a failure too', async () => {
  const h = load({ data: fullData, before: failing(['forecast.json']) });
  await h.flush();
  assert.match(h.$('#summary-none').textContent, /could not be loaded/);
});

test('without its meta.json the map panel still names the city in view', async () => {
  const h = await openCity({ data: fullData, before: failing(['meta.json']), url: 'https://example.test/index.html?city=beta-ca&tab=map' });
  const name = h.get('currentCityName()');
  assert.match(name, /^Beta/);
  assert.equal(h.$('#panel h2').textContent, name);
  assert.ok(h.doc.title.endsWith(name));
});
