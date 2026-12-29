// common.js is the plumbing both pages load before their own script:
// one money formatter, one error banner, one JSON
// fetch wrapper, and one way to boot and call the forecast WASM. These specs
// run it inside both rendered pages.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { load, withSimulator } from './harness.mjs';
import { fullData, forecastJSON, seedJSON, hexgridJSON } from './fixtures.mjs';

const [DASHBOARD, PLAY] = ['/cities/alpha-ca/', '/cities/alpha-ca/play/'];
const PAGES = [DASHBOARD, PLAY];

test('both pages load the city list and common.js before the selector and page scripts', () => {
  for (const [page, scripts] of [[DASHBOARD, ['table.js', 'app.js']], [PLAY, ['game.js']]]) {
    const { $$ } = load({ url: page });
    const srcs = $$('body script[src]').map((s) => s.getAttribute('src').split('?')[0].replace(/^(\.\.\/)+/, ''));
    assert.deepEqual(srcs, ['site-data.js', 'common.js', 'selectors.js', ...scripts], page);
  }
});

test('fmtMoney: one rounding rule per magnitude, on both pages', () => {
  const cases = [
    [0, '$0'],
    [789.4, '$789'],
    [999.4, '$999'],
    [999.6, '$1.0K'],
    [1_000, '$1.0K'],
    [2_500, '$2.5K'],
    [45_649, '$45.6K'],
    [999_949, '$999.9K'],
    [999_960, '$1.0M'],
    [12_345_678, '$12.3M'],
    [999_960_000, '$1.00B'],
    [1_254_000_000, '$1.25B'],
    // Past a thousand billion is trillions, never "$1236.15B".
    [999_996_000_000, '$1.00T'],
    [1_236_150_000_000, '$1.24T'],
    [-1_234_567, '-$1.2M'],
    [-0.2, '$0'],
    [null, '$0'],
    [undefined, '$0'],
    [NaN, '$0'],
  ];
  for (const page of PAGES) {
    const { win } = load({ url: page });
    for (const [n, want] of cases) {
      assert.equal(win.PvmtCommon.fmtMoney(n), want, page + ': fmtMoney(' + n + ')');
    }
  }
});

test('fmtMoney full: whole dollars with en-US separators at any size', () => {
  const { win } = load();
  const full = (n) => win.PvmtCommon.fmtMoney(n, { full: true });
  assert.equal(full(12_345_678.4), '$12,345,678');
  assert.equal(full(999.6), '$1,000');
  assert.equal(full(-4_200), '-$4,200');
  assert.equal(full(0), '$0');
});

// A legend edge just under a unit boundary rounds into the next unit, as a
// dollar amount does: 999,960 is "1M", never "1000K".
test('compact rolls over at a unit boundary, on both pages', () => {
  const cases = [
    [0, '0'],
    [5.44, '5.4'],
    [500, '500'],
    [999.96, '1K'],
    [5_382, '5.4K'],
    [22_400, '22K'],
    [999_499, '999K'],
    [999_960, '1M'],
    [1_234_567, '1.2M'],
    [-5_382, '-5.4K'],
    [-0.01, '0'],
  ];
  for (const page of PAGES) {
    const { win } = load({ url: page });
    for (const [n, want] of cases) {
      assert.equal(win.PvmtCommon.compact(n), want, page + ': compact(' + n + ')');
    }
    assert.equal(win.PvmtCommon.compact(999_960, 'money'), '1.0M', page);
  }
});

test('the index legend shows an edge just under a million as 1M', () => {
  const { win } = load();
  assert.equal(win.fmtLegend(999_960, 'int', false), '1M');
  assert.equal(win.fmtLegend(999_960, 'usd', false), '$1M');
});

// Every figure uses one locale (en-US), whatever the browser's: a German
// browser must not turn 12,345.7 into "12.345,7".
test('fmtNum and fmtNum1 ignore the browser locale', () => {
  for (const page of PAGES) {
    const { win } = load({ url: page });
    const proto = win.Number.prototype;
    const native = proto.toLocaleString;
    proto.toLocaleString = function (locale, opts) {
      return native.call(this, locale === undefined ? 'de-DE' : locale, opts);
    };
    try {
      assert.equal(win.PvmtCommon.fmtNum1(12_345.67), '12,345.7', page);
      assert.equal(win.PvmtCommon.fmtNum1(2), '2.0', page);
      assert.equal(win.PvmtCommon.fmtNum(12_345.67), '12,346', page);
    } finally {
      proto.toLocaleString = native;
    }
  }
});

// The complaint behind the shared formatter: the same hold-steady budget read
// "$12.3M" on Financials and "$12.35M" on Play.
test('the hold-steady budget reads the same on Financials and on Play', async () => {
  const forecast = structuredClone(forecastJSON);
  const roads = forecast.find((f) => f.resource_type === 'roads');
  delete roads.current_budget; // both pages then lead with the hold-steady budget
  roads.break_even_budget = 12_345_678;
  const data = {
    ...fullData,
    'forecast.json': forecast,
    'forecast_seed.json': seedJSON,
    'hexgrid.geojson': hexgridJSON,
  };

  const index = load({ data });
  await index.flush(12);
  assert.match(index.$('#solvency-headline .lead .num').textContent, /\$12\.3M/);
  // Without a cited budget there is no gap to price: the detail line is
  // still written, carries no dollar figure, and (visitors read it) does not
  // name the config key to set.
  const detail = index.$('#solvency-headline .detail').textContent;
  assert.ok(detail.trim().length > 0, 'no detail line without a cited budget');
  assert.doesNotMatch(detail, /\$/, 'a funding gap was priced without a cited budget');
  assert.doesNotMatch(index.$('#solvency-headline').innerHTML, /current_budget|<code>/);

  const play = load({ url: '/cities/alpha-ca/play/', wasm: true, data });
  await play.flush();
  play.fireMap('load');
  await play.flush(12);
  assert.equal(play.$('#start-budget-value').textContent, '$12.3M');
});

test('the error banner is the same markup on both pages, hidden until an error', () => {
  const shape = (h) => {
    const b = h.$('#error-banner');
    return {
      role: b.getAttribute('role'),
      live: b.getAttribute('aria-live'),
      heading: b.querySelector('strong').textContent,
      hidden: b.hidden,
      items: h.$$('#error-banner-list li').length,
    };
  };
  // The index page never reaches the WASM in this harness; on Play the boot is
  // held so its 404 has not been reported yet.
  const index = shape(load());
  const play = shape(load({ url: '/cities/alpha-ca/play/', hold: ['pvmt.wasm'] }));
  assert.ok(index.heading.trim().length > 0, 'the banner has no heading');
  assert.deepEqual(index, { role: 'alert', live: 'assertive', heading: index.heading, hidden: true, items: 0 });
  assert.deepEqual(play, index);
});

test('showError lists the failure and reveals the banner; Dismiss hides it again', () => {
  for (const page of PAGES) {
    const { win, $, $$ } = load({ url: page, hold: ['pvmt.wasm'] });
    win.PvmtCommon.showError('data/x.json', 'HTTP 500');
    assert.equal($('#error-banner').hidden, false, page);
    assert.deepEqual($$('#error-banner-list li').map((li) => li.textContent), ['data/x.json (HTTP 500)'], page);

    $('#error-banner-dismiss').click();
    assert.equal($('#error-banner').hidden, true, page + ': Dismiss left the banner up');

    win.PvmtCommon.showError('board data');
    assert.equal($('#error-banner').hidden, false, page + ': a later error did not bring the banner back');
    assert.equal($$('#error-banner-list li').at(-1).textContent, 'board data', page);
  }
});

test('loadJSON: parsed JSON on success; a failure is reported and resolves to null', async () => {
  for (const page of PAGES) {
    const { win, $$ } = load({ url: page, hold: ['pvmt.wasm'], data: { 'data/ok.json': { a: 1 } } });
    // Only this spec's own requests: the page's boot loads report theirs too.
    const lines = () => $$('#error-banner-list li').map((li) => li.textContent).filter((l) => l.startsWith('data/'));

    assert.deepEqual(JSON.parse(JSON.stringify(await win.PvmtCommon.loadJSON('data/ok.json'))), { a: 1 }, page);
    assert.deepEqual(lines(), [], page);

    assert.equal(await win.PvmtCommon.loadJSON('data/optional.json', { silent404: true }), null, page);
    assert.deepEqual(lines(), [], page + ': a silent 404 was reported');

    assert.equal(await win.PvmtCommon.loadJSON('data/missing.json'), null, page);
    assert.deepEqual(lines(), ['data/missing.json (HTTP 404)'], page);

    // A file that is there but did not load is told apart from an absent one.
    const get = win.fetch;
    win.fetch = async () => ({ ok: false, status: 503 });
    assert.equal(await win.PvmtCommon.loadJSON('data/ok.json', { silent404: true }), undefined, page);
    win.fetch = async () => { throw new Error('offline'); };
    assert.equal(await win.PvmtCommon.loadJSON('data/ok.json'), undefined, page);
    win.fetch = get;
    assert.deepEqual(lines().slice(1), ['data/ok.json (HTTP 503)', 'data/ok.json (offline)'], page);
  }
});

test('callWasm unwraps the result and reports an error envelope, a throw or a missing export', () => {
  for (const page of PAGES) {
    const { win, $$ } = load({ url: page, hold: ['pvmt.wasm'] });
    const lines = () => $$('#error-banner-list li').map((li) => li.textContent);
    const call = win.PvmtCommon.callWasm;

    win.gameTick = (dt) => JSON.stringify({ year: dt * 2 });
    assert.equal(call('gameTick', [1.5]).year, 3, page);
    assert.deepEqual(lines(), [], page);

    win.gameTick = () => JSON.stringify({ error: 'no game' });
    assert.equal(call('gameTick', [1]), null, page);
    win.gameTick = () => { throw new Error('boom'); };
    assert.equal(call('gameTick', [1], 'the clock'), null, page);
    win.gameTick = () => 'not json';
    assert.equal(call('gameTick', [1]), null, page);
    assert.equal(call('gameNope', []), null, page);

    const got = lines();
    assert.equal(got[0], 'gameTick (no game)', page);
    assert.equal(got[1], 'the clock (boom)', page);
    // An unparseable response and a missing export are each listed under the
    // call's name, with a reason of the page's own.
    assert.equal(got.length, 4, page);
    assert.match(got[2], /^gameTick \(.+\)$/, page);
    assert.match(got[3], /^gameNope \(.+\)$/, page);
  }
});

test('the dashboard reports a simulator error under one name', async () => {
  const h = await withSimulator({ data: fullData, simulate: () => ({ error: 'bad tiers' }) });
  // Every report of the simulator's error reads the same: one name for it,
  // whichever code path ran the simulation.
  const reports = h.$$('#error-banner-list li').map((li) => li.textContent).filter((l) => l.includes('bad tiers'));
  assert.ok(reports.length > 0, 'the simulator error was not reported');
  assert.equal(new Set(reports).size, 1, 'the simulator error is reported under several names: ' + reports.join(' | '));
  assert.match(reports[0], /^.+ \(bad tiers\)$/);
});

test('loadWasm fetches the Go runtime itself when the page has not loaded it', async () => {
  for (const page of PAGES) {
    const { win, $$, flush } = load({ url: page, goRuntime: false });
    await flush();
    // The dashboard boots the simulator when a tab that runs it opens.
    if (page === DASHBOARD) { win.selectTab('forecast-tab'); await flush(); }
    assert.equal($$('head script[src*="wasm_exec.js"]').length, 1, page);
    // A second caller joins the same boot rather than starting another.
    win.PvmtCommon.loadWasm();
    assert.equal($$('head script[src*="wasm_exec.js"]').length, 1, page);
  }
});

test('loadWasm boots the WASM once and hands over to the page', async () => {
  const index = load({ data: fullData, goRuntime: true, wasm: true });
  await index.flush();
  index.win.selectTab('forecast-tab');
  await index.flush();
  assert.equal(index.get('wasmReady'), true, 'the dashboard never learned the simulator was up');
  await index.win.PvmtCommon.loadWasm();
  assert.equal(index.win.__goRuns, 1);

  const play = load({ url: '/cities/alpha-ca/play/', wasm: true });
  await play.flush();
  assert.equal(play.win.__goRuns, 1);
  assert.equal(play.$('#error-banner').hidden, true);
});

test('a WASM that fails to load is reported on both pages', async () => {
  for (const page of PAGES) {
    // The runtime is there but pvmt.wasm 404s through the fetch stub. The
    // page's data files 404 too, so the WASM's line is the one a page whose
    // WASM loads does not list.
    const lines = async (wasm) => {
      const { win, $, $$, flush } = load({ url: page, goRuntime: true, wasm });
      await flush();
      if (page === DASHBOARD) { win.selectTab('forecast-tab'); await flush(); }
      return { hidden: $('#error-banner').hidden, items: $$('#error-banner-list li').map((li) => li.textContent) };
    };
    const failed = await lines(false);
    const booted = await lines(true);
    assert.equal(failed.hidden, false, page);
    const extra = failed.items.filter((l) => !booted.items.includes(l));
    assert.equal(extra.length, 1, page + ': the failed WASM load added ' + JSON.stringify(extra));
  }
});

// The dashboard's Map tab never runs the forecast simulator, so opening on it
// leaves pvmt.wasm unfetched until the map has drawn (its 'idle' event, then
// the browser's idle time) or a tab that runs it opens. Summary, where the
// site opens, runs it.
test('the dashboard fetches pvmt.wasm after the map draws or a forecast tab opens', async () => {
  const wasmFetched = (h) => h.fetches().some((p) => p.endsWith('pvmt.wasm'));

  const onMap = load({ data: fullData, goRuntime: true, wasm: true, url: '/cities/alpha-ca/?tab=map' });
  await onMap.flush();
  assert.equal(wasmFetched(onMap), false, 'the Map tab fetched pvmt.wasm before the map drew');
  onMap.fireMap('idle');
  await new Promise((r) => setTimeout(r, 10));
  await onMap.flush();
  assert.equal(onMap.get('wasmReady'), true, 'the simulator did not boot once the map was idle');

  const onTab = load({ data: fullData, goRuntime: true, wasm: true, url: '/cities/alpha-ca/?tab=map' });
  await onTab.flush();
  onTab.win.selectTab('forecast-tab');
  await onTab.flush();
  assert.equal(onTab.get('wasmReady'), true, 'opening Forecast did not boot the simulator');

  // A deep link straight to a forecast tab boots it on first load, without
  // waiting for the map.
  for (const tab of ['', 'summary', 'forecast', 'forecast&view=materials']) {
    const deep = load({ data: fullData, goRuntime: true, wasm: true, url: '/cities/alpha-ca/?tab=' + tab });
    await deep.flush();
    assert.equal(deep.get('wasmReady'), true, 'a ?tab=' + tab + ' deep link did not boot the simulator');
  }
});

// The WASM and its loader are loaded by the content-hashed URLs the export
// puts in PVMT_CONFIG.assets, so a deploy cannot pair a new page with a
// browser's cached old copies; a page without them (an older config) falls
// back to the bare names.
test('the WASM and wasm_exec.js are loaded by their content-hashed URLs', async () => {
  const assets = (cfg) => { cfg.assets = { 'pvmt.wasm': 'pvmt.wasm?v=aaaaaaaaaaaa', 'wasm_exec.js': 'wasm_exec.js?v=bbbbbbbbbbbb' }; };
  const h = load({ data: fullData, goRuntime: true, wasm: true, config: assets });
  await h.flush();
  h.win.selectTab('forecast-tab');
  await h.flush();
  assert.ok(h.fetchURLs().includes('pvmt.wasm?v=aaaaaaaaaaaa'), 'pvmt.wasm was fetched by ' + h.fetchURLs().filter((u) => u.includes('wasm')));

  const loader = load({ data: fullData, goRuntime: false, config: assets });
  await loader.flush();
  loader.win.selectTab('forecast-tab');
  await loader.flush();
  const src = Array.from(loader.doc.querySelectorAll('script[src]')).map((s) => s.getAttribute('src'));
  assert.ok(src.includes('wasm_exec.js?v=bbbbbbbbbbbb'), 'wasm_exec.js was injected as ' + src);

  const bare = load({ data: fullData, goRuntime: true, wasm: true, config: (cfg) => { delete cfg.assets; } });
  await bare.flush();
  bare.win.selectTab('forecast-tab');
  await bare.flush();
  assert.ok(bare.fetchURLs().includes('../../pvmt.wasm'));
});

// A toggle group's pressed button is stated for assistive technology too:
// aria-pressed follows .active (PvmtCommon.markPressed).
test('toggle groups keep aria-pressed in step with the active button', async () => {
  const pressed = (doc, sel) => Array.from(doc.querySelectorAll(sel)).map((b) => [b.classList.contains('active'), b.getAttribute('aria-pressed')]);
  const agree = (rows) => rows.every(([active, aria]) => aria === String(active));

  const idx = load({ data: fullData });
  await idx.flush();
  idx.win.selectScope('all', { push: false });
  await idx.flush();
  assert.equal(idx.doc.querySelector('#scope-toggle button[data-scope="all"]').getAttribute('aria-pressed'), 'true');
  idx.doc.querySelector('#strategy-buttons button[data-strategy="preventive_first"]').click();
  for (const sel of ['#scope-toggle button', '#strategy-buttons button', '#units-toggle button']) {
    const rows = pressed(idx.doc, sel);
    assert.ok(rows.some(([a]) => a) && agree(rows), sel + ': ' + JSON.stringify(rows));
  }

  const play = load({ data: {}, url: '/cities/beta-ca/play/' });
  play.win.setRate(0);
  const rows = pressed(play.doc, '#speed-buttons .btn');
  assert.ok(agree(rows), JSON.stringify(rows));
  assert.equal(play.doc.getElementById('pause-btn').getAttribute('aria-pressed'), 'true');
});

// One cohort-scope rule for the dashboard and Play: a city with city-scope
// cohorts is priced on its own even for a resource it maintains none of, and
// only a city with none at all falls back to every jurisdiction's.
test('scopeCohorts: city scope falls back only when the city has no cohorts at all', () => {
  const { win } = load({ url: '/cities/alpha-ca/play/' });
  const all = [{ resource_type: 'roads', area: 9 }, { resource_type: 'parking', area: 2 }];
  const parkingOnly = [{ resource_type: 'parking', area: 1 }];
  // Array.from: the page's arrays are another realm's, which deepEqual
  // never matches.
  const roads = (seed, scope) =>
    Array.from(win.PvmtCommon.scopeCohorts(seed, scope).filter((c) => c.resource_type === 'roads'), (c) => c.area);
  assert.deepEqual(roads({ cohorts: all, city_cohorts: parkingOnly }, 'city'), []);
  assert.deepEqual(roads({ cohorts: all, city_cohorts: parkingOnly }, 'all'), [9]);
  assert.deepEqual(roads({ cohorts: all }, 'city'), [9]);
  assert.equal(win.PvmtCommon.scopeCohorts(null, 'city').length, 0);
});

test('a percentage never rounds a part to nothing or to all', async () => {
  const { win } = load();
  const { pct1, share } = win.PvmtCommon;
  assert.deepEqual([0, 0.0001, 0.1234, 0.9997, 1, 1.2].map(pct1), ['0.0%', '<0.1%', '12.3%', '>99.9%', '100.0%', '120.0%']);
  assert.deepEqual([0, 0.0001, 0.1234, 0.9997, 1, 1.2].map(share), ['0%', '<1%', '12%', '>99%', '100%', '120%']);
});

test('a page in a folder asks for every file from the site root', async () => {
  for (const page of PAGES) {
    const h = load({ url: page, config: (cfg) => { cfg.root = '../../'; delete cfg.assets; } });
    await h.flush(20);
    if (page === DASHBOARD) { h.win.selectTab('explore-tab'); await h.flush(20); }
    const asked = h.fetchURLs();
    assert.ok(asked.some((u) => u.startsWith('../../cities/alpha-ca/data/')), page + ' asked for no city file');
    assert.deepEqual(asked.filter((u) => !u.startsWith('../../')), [], page + ' asked for a file relative to its own folder');
  }
});
