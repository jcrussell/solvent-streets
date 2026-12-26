// Regression locks for app.js behavior eslint and tsc cannot see: forecast
// controls survive a city switch, and a re-render runs no redundant WASM
// simulations.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { load, withSimulator } from './harness.mjs';
import { fullData, metaJSON, seedJSON } from './fixtures.mjs';

// ready boots a window, loads the Financials data, and brings WASM up.
function ready(opts = {}) {
  return withSimulator({ data: fullData, ...opts });
}

// The whole Forecast page is four charts, and three of them are drawn from
// the scenarios scenarios.json describes. A set the page cannot read renders
// ONE card while every other spec still passes, so assert the count and the
// titles: this is the tripwire that drift trips.
test('all four Financials charts render from real exporter data', async () => {
  const { win, $$, flush } = await ready();
  win.selectTab('forecast-tab');
  await flush();

  // Four titled cards, each with a chart drawn on its canvas and data in it.
  const titles = $$('#charts h3').map((h) => h.textContent.trim());
  assert.equal(titles.length, 4, 'the funding-level charts did not render from scenarios.json');
  assert.ok(titles.every((t) => t.length > 0), 'a chart card has no title');
  assert.equal(new Set(titles).size, 4, 'two chart cards share a title');
  const canvases = $$('#charts canvas');
  assert.equal(canvases.length, 4);
  for (const canvas of canvases) {
    const drawn = win.__charts.filter((c) => c.ctx.canvas === canvas).at(-1);
    assert.ok(drawn, 'a chart card has no chart on its canvas');
    assert.ok(drawn.data.datasets.length > 0 && drawn.data.datasets.every((d) => d.data.length > 0),
      'a chart was drawn without data');
  }
});

// The other half of the same drift: meta.json's per-resource numbers live in
// stats[], and a fixture that put them at the top level rendered a stats panel
// with zero resource cards and Paved Footprint reading 0.0.
test('the stats panel renders a card per resource from meta.city_stats[] / stats[]', async () => {
  const { win, $$, flush } = await ready();
  await win.loadCityData();   // renderCityStats runs off the meta.json fetch
  await flush();

  // Per-hex metric cards (fire response, …) are separate from the resource
  // cards the scope's stats produce. The panel opens on the city scope
  // (city_stats); the toggle switches it to every owner's (stats).
  const cards = () => $$('#stats .stat-card:not(.metric-card):not(.summary-card) h3').map((h) => h.textContent);
  assert.deepEqual(cards(), metaJSON.city_stats.map((s) => win.capitalize(s.resource_type)),
    'meta.city_stats[] did not produce a card per resource');
  assert.equal(cards().length, 3, 'fixture: meta.city_stats[] should carry roads, parking and sidewalks');

  // Read the number, do not pattern-match around it: the drift this guards
  // showed up as Paved Footprint rendering 0.0 off a missing total_paved key, and
  // "does not say 0.0" is satisfied by a panel that says nothing at all.
  // The summary card's rows carry no key, so look for the figure itself.
  const reads = (key) => {
    assert.ok(metaJSON[key] > 0, 'fixture: meta.json has no ' + key);
    const want = win.PvmtCommon.fmtNum1(win.toAreaLarge(metaJSON[key]));
    assert.ok(parseFloat(want) > 0);
    const summary = $$('#stats .summary-card .stat-value').map((v) => v.textContent);
    assert.ok(summary.includes(want), `no summary row reads the paved footprint ${want} — meta.${key} did not reach the panel: ${summary}`);
  };
  reads('city_total_paved');
  win.selectScope('all', { push: false });
  await flush();
  assert.deepEqual(cards(), metaJSON.stats.map((s) => win.capitalize(s.resource_type)),
    'meta.stats[] did not produce a card per resource');
  reads('total_paved');
});

// The seed's area and cohort keys are what getControlValues ships to the WASM
// bridge, and a mismatched key is INVISIBLE: `FORECAST_SEED.maintained_area` on
// a seed that spells it `area` is undefined, which JSON.stringify turns into null,
// which the bridge reads as zero area. Every dollar figure on the tab then comes
// off a network of no size, with nothing thrown anywhere. Assert the values that
// crossed, not just that a call happened.
test('the seeded area and cohorts reach the WASM bridge', async () => {
  const { win } = await ready();

  const sent = win.__simCalls.at(-1);
  assert.ok(sent, 'no simulation ran');
  // Default scope is city, so the city-maintained area is the basis. Assert
  // the seed carries the key at all first: comparing two undefineds passes.
  assert.equal(typeof seedJSON.city_maintained_area, 'number',
    'forecast_seed.json has no numeric city_maintained_area; the Go json tag moved');
  assert.equal(sent.area, seedJSON.city_maintained_area,
    'the bridge did not receive the seeded city_maintained_area');
  assert.ok(sent.area > 0, 'the bridge simulated a network of zero area');
  // The forecast covers streets only.
  assert.deepEqual(
    Array.from(sent.cohorts ?? [], (c) => c.classification).sort(),
    roadClasses(seedJSON.city_cohorts),
    'the bridge did not receive the seeded city road cohorts');

});

/** @param {Array<{classification: string}> | undefined} cohorts */
function roadClasses(cohorts) {
  return Array.from(cohorts ?? [], (c) => c.classification)
    .filter((k) => k !== 'parking' && k !== 'sidewalks').sort();
}

// The other half of the same key contract: the All-Roads scope reads
// maintained_area / cohorts instead. Both branches of getControlValues' scope
// selection need a live assertion, or a rename covers whichever one is unwatched.
test('the All-Roads scope simulates over the seeded all-scope area', async () => {
  const { win, flush } = await ready();

  win.selectScope('all', { push: false });
  await flush();

  const sent = win.__simCalls.at(-1);
  assert.equal(typeof seedJSON.maintained_area, 'number',
    'forecast_seed.json has no numeric maintained_area; the Go json tag moved');
  assert.equal(sent.area, seedJSON.maintained_area,
    'the bridge did not receive the seeded maintained_area in all scope');
  assert.ok(sent.area > 0, 'the bridge simulated a network of zero area');
  assert.deepEqual(
    Array.from(sent.cohorts ?? [], (c) => c.classification).sort(),
    roadClasses(seedJSON.cohorts),
    'the bridge did not receive the seeded all-scope road cohorts');
});

// loadFinancials strips .visible from #forecast-controls on every teardown,
// and onWasmReady fires only once per page load, so something else must put
// it back on a city switch — or the PCI slider and cost-tier inputs vanish for
// the rest of the session.
test('forecast controls survive a city switch', async () => {
  const { win, $, flush } = await ready();
  assert.ok($('#forecast-controls').classList.contains('visible'),
    'controls should be visible once WASM is up');

  await win.loadFinancials();   // the teardown-and-refetch path a city switch takes
  await flush();

  assert.ok($('#forecast-controls').classList.contains('visible'),
    'controls vanished after a city switch and nothing re-reveals them');

  // Twice, because the bug only bit on switches AFTER the one-shot onWasmReady.
  await win.loadFinancials();
  await flush();
  assert.ok($('#forecast-controls').classList.contains('visible'),
    'controls vanished on the second city switch');
});

// The controls must stay hidden when this city's seed did not load:
// FORECAST_SEED and the inputs still describe the PREVIOUS city, so showing
// them would invite edits against the wrong parameters.
test('forecast controls stay hidden when the seed is missing', async () => {
  const noSeed = { ...fullData };
  delete noSeed['forecast_seed.json'];
  const h = await withSimulator({ data: noSeed });
  await h.win.loadFinancials();
  await h.flush();

  assert.equal(h.$('#forecast-controls').classList.contains('visible'), false,
    'controls revealed without this city\'s seed');
});

// Three call sites each ran runCustomScenario twice —
// renderFinancialsFromCache, selectScope, and the renderFinancials wrapper
// firing inside both, so a render cost two custom scenarios where one would
// do. Each runCustomScenario is one scenario simulation, plus solvency probes
// (the slider's hold-steady anchor and the live headline) that are memoized
// on their inputs, so count the scenario runs.
/** @param {any} win */
const scenarioRuns = (win) => win.__simCalls.filter((c) => !c.solvency && !c.scenarios).length;

test('a cache re-render runs exactly one custom scenario', async () => {
  const { win, resetSimCalls, flush } = await ready();

  resetSimCalls();
  win.renderFinancialsFromCache();
  await flush();

  assert.equal(scenarioRuns(win), 1,
    `expected one custom scenario, got ${scenarioRuns(win)}`);
  assert.equal(win.__simCalls.length, 1,
    'unchanged inputs must reuse the memoized solvency probes');
});

test('a scope change runs exactly one custom scenario', async () => {
  const { win, resetSimCalls, flush } = await ready();

  resetSimCalls();
  win.selectScope('all', { push: false });
  await flush();

  assert.equal(scenarioRuns(win), 1,
    `expected one custom scenario, got ${scenarioRuns(win)}`);
});

// The dedupe must not silently drop the re-run: the headline tiles are written
// by runCustomScenario AFTER renderFinancialsFromCache's baseline write, so
// suppressing the wrong one leaves baseline numbers under a custom chart line.
test('the custom scenario, not the baseline, has the last word on the tiles', async () => {
  const { win, flush } = await ready();

  // A distinguishable custom result: spend far above the baseline's.
  win.simulateForecast = (json) => {
    const input = JSON.parse(json);
    return JSON.stringify({
      scenario: { name: 'custom', strategy: input.strategy },
      years: [{ year: 1, pci: 60, area: input.area, annual_need: 99_000_000, annual_spend: 99_000_000, deferred_backlog: 0, cost_tier: 'rehab' }],
      final_cohorts: [],
    });
  };
  win.renderFinancialsFromCache();
  await flush();

  const spend = win.document.getElementById('hl-total-spend');
  assert.ok(spend, '#hl-total-spend missing from the template');
  assert.equal(spend.textContent, win.PvmtCommon.fmtMoney(99_000_000),
    'headline tiles were not written by the custom scenario');
});

// Each Financials chart is kept for the interactive lines under its own key.
// Kept by position instead, a scenario set with no funded scenario skipped
// Cumulative Spending and filed the tier bar chart as the spending chart,
// which then had what-if lines drawn into it.
test('with no funded scenario the tier chart is still the tier chart', async () => {
  const { win, get, flush, chartsOn } = await ready();
  win.selectTab('forecast-tab');
  await flush();
  const scope = get('currentScope');
  const unfunded = win.financialScenarios(scope).filter((s) => !s.scenario.full_funding);
  win.renderFinancials(unfunded, scope);
  const refs = get('chartRefs');
  assert.equal(refs.spending, null, 'a chart was filed as Cumulative Spending without one drawn');
  assert.equal(refs.tier.config.type, 'bar');
  assert.equal(chartsOn('[data-chart="tier"]').at(-1), refs.tier);
  assert.equal(chartsOn('[data-chart="pci"]').at(-1), refs.pci);
});

// The four Financials charts are created without the
// entry animation, because the interactive series is pushed with
// update('none') right after creation and that froze the other series
// mid-animation, drawn below their data.
test('the Financials charts are built without the entry animation', async () => {
  const { win, flush } = await ready();
  win.selectTab('forecast-tab');
  await flush();
  // renderFinancials builds the four charts last, in this order.
  const financial = win.__charts.slice(-4);
  assert.equal(financial.length, 4, `expected the four Financials charts, got ${financial.length}`);
  for (const c of financial) {
    assert.equal(c.options.animation, false, 'a Financials chart animates its first draw');
  }
});

// Financials renders once scenarios.json, forecast_seed.json and forecast.json
// have all landed. They are fetched at once, so a slow scenarios.json does not
// hold back the other two requests, and the tab still renders only when the
// last one arrives.
test('the Financials files are fetched together and render once all land', async () => {
  const { win, $$, flush, hold, release, fetches } = load({ data: fullData });
  await flush();
  win.selectTab('forecast-tab');
  await flush();

  // Clear the first load's charts, so what is drawn below is this load's.
  win.document.getElementById('charts').innerHTML = '';
  hold('scenarios.json');
  const before = fetches().length;
  const loading = win.loadFinancials();
  await flush();
  const asked = fetches().slice(before);
  for (const f of ['scenarios.json', 'forecast_seed.json', 'forecast.json']) {
    assert.ok(asked.some((p) => p.endsWith(f)), `${f} was not requested while scenarios.json was in flight: ${asked}`);
  }
  assert.equal($$('#charts h3').length, 0, 'Financials rendered before scenarios.json landed');

  release('scenarios.json');
  await loading;
  await flush();
  assert.equal($$('#charts h3').length, 4, 'Financials did not render once every file landed');
});

// A city with no scenarios shows the no-data message, and the previous
// city's charts are destroyed with it rather than left alive behind it.
test('a city without scenarios destroys the previous city\'s charts', async () => {
  for (const scenarios of [undefined, { all: [] }]) {
    const data = { ...fullData };
    const { win, get, flush } = await ready({ data });
    const before = get('currentCharts').slice();
    assert.ok(before.length > 0, 'the first city drew no Financials charts');
    let destroyed = 0;
    for (const c of before) c.destroy = () => { destroyed++; };

    if (scenarios === undefined) delete data['scenarios.json'];
    else data['scenarios.json'] = scenarios;
    await win.loadFinancials();
    await flush();
    const charts = win.document.getElementById('charts');
    assert.ok(charts.querySelector('.no-data').textContent.trim().length > 0, 'no no-data message');
    assert.equal(charts.querySelector('canvas'), null, 'a chart card outlived the data');
    assert.equal(destroyed, before.length, 'the previous charts were not destroyed');
    assert.equal(get('currentCharts').length, 0);
  }
});
