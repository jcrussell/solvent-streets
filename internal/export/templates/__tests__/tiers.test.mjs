// Financials -> Advanced options cost-tier table: bad
// input is caught inline, in display units, before it reaches the simulator,
// and the table reads cleanly (rounded costs, 100 for the open top bound,
// labeled inputs).
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { defaultSimulate, drag, params, withSimulator } from './harness.mjs';
import { fullData, seedJSON } from './fixtures.mjs';

function ready() {
  return withSimulator({ data: fullData });
}

const input = ($, i, field) => $('#tier-inputs input[data-tier="' + i + '"][data-field="' + field + '"]');

function type(win, el, value) {
  el.value = String(value);
  el.dispatchEvent(new win.Event('input'));
}

test('a negative cost is flagged inline and never reaches the simulator', async () => {
  const { win, $, flush } = await ready();
  const calls = win.__simCalls.length;
  type(win, input($, 0, 'cost_per_sqm'), -5);
  await flush();
  assert.equal(win.__simCalls.length, calls, 'invalid input must not be simulated');
  assert.equal($('#tier-errors').hidden, false);
  // The message quotes the floor in the units on screen.
  assert.equal(win.areaUnit(), 'sq ft');
  assert.ok($('#tier-errors').textContent.includes('$0/' + win.areaUnit()), $('#tier-errors').textContent);
  assert.equal(input($, 0, 'cost_per_sqm').getAttribute('aria-invalid'), 'true');
  assert.equal($('#error-banner').hidden, true, 'an input error is not a load failure');

  // A free tier is refused too: the simulator rejects a zero cost.
  type(win, input($, 0, 'cost_per_sqm'), 0);
  await flush();
  assert.equal(win.__simCalls.length, calls, 'a $0 tier must not be simulated');
  assert.equal($('#tier-errors').hidden, false);

  // Correcting it clears the message and runs again.
  type(win, input($, 0, 'cost_per_sqm'), 1);
  await flush();
  assert.equal($('#tier-errors').hidden, true);
  assert.ok(win.__simCalls.length > calls, 'a corrected value runs the simulator');
});

// Invalid tiers stop the forecast, so the headline figures above still show
// the last valid run: they are dimmed until the inputs are fixed.
test('the forecast figures dim while the tier inputs are invalid', async () => {
  const { win, $, flush } = await ready();
  const ids = ['solvency-headline', 'headlines', 'cohort-section', 'charts', 'summary-tiles'];
  const stale = () => ids.filter((id) => $('#' + id).classList.contains('forecast-stale'));
  assert.deepEqual(stale(), [], 'valid inputs: nothing dimmed');

  type(win, input($, 0, 'cost_per_sqm'), -5);
  await flush();
  assert.deepEqual(stale(), ids, 'every forecast figure is dimmed while the run is refused');
  assert.ok(($('#headlines').getAttribute('title') || '').trim().length > 0, 'the dimmed figures do not say why');
  assert.equal($('#summary-stale').hidden, false, 'Summary, which has no tier inputs, does not say why');

  type(win, input($, 0, 'cost_per_sqm'), 1);
  await flush();
  assert.deepEqual(stale(), [], 'a corrected value runs again and undims');
  assert.equal($('#headlines').getAttribute('title'), null);
  assert.equal($('#summary-stale').hidden, true);
});

test('an inverted or overlapping range is flagged', async () => {
  const { win, $, flush } = await ready();
  type(win, input($, 0, 'min_pci'), 90);
  type(win, input($, 0, 'max_pci'), 20);
  await flush();
  assert.equal($('#tier-errors').hidden, false);
  const inverted = $('#tier-errors').textContent;
  assert.ok(inverted.trim().length > 0, 'an inverted range is not flagged');
  assert.equal(input($, 0, 'min_pci').getAttribute('aria-invalid'), 'true');

  type(win, input($, 0, 'min_pci'), 0);
  type(win, input($, 0, 'max_pci'), 100);
  await flush();
  // A different fault, so a different message: it gives the PCI range the
  // two tiers share.
  assert.equal($('#tier-errors').hidden, false, 'two tiers covering the same PCI must be flagged');
  const overlap = $('#tier-errors').textContent;
  assert.notEqual(overlap, inverted);
  assert.match(overlap, /\d+\u2013\d+/, 'the overlap does not name the shared range: ' + overlap);
});

test('costs show rounded, the open top shows 100, inputs are labeled', async () => {
  const { $ } = await ready();
  const tiers = seedJSON.cost_tiers;
  tiers.forEach((t, i) => {
    const cost = input($, i, 'cost_per_sqm').value;
    assert.ok(!/\.\d{3,}/.test(cost), `tier ${i} cost shows unrounded: ${cost}`);
    assert.ok(parseFloat(input($, i, 'max_pci').value) <= 100, `tier ${i} shows the internal 101 sentinel`);
    for (const f of ['min_pci', 'max_pci', 'cost_per_sqm']) {
      assert.ok(input($, i, f).getAttribute('aria-label'), `tier ${i} ${f} has no label`);
    }
  });
});

test('rounding the display does not move the simulated costs', async () => {
  const { win, $, flush } = await ready();
  type(win, input($, 0, 'min_pci'), seedJSON.cost_tiers[0].min_pci); // any valid edit re-runs
  await flush();
  const sent = Array.from(win.__simCalls.at(-1).cost_tiers, (t) => [t.cost_per_sqm, t.max_pci]);
  assert.deepEqual(sent, seedJSON.cost_tiers.map((t) => [t.cost_per_sqm, t.max_pci]),
    'the sim must get the exact seeded $/sq m and the 101 sentinel back');
});

test('invalid tiers are not linked to, and the budget label keeps up with its slider', async () => {
  const { win, $, flush } = await ready();
  win.selectTab('forecast-tab');
  type(win, input($, 0, 'cost_per_sqm'), 3);
  win.eval('Router.flushSoon()');
  assert.notEqual(params(win).get('tiers'), null, 'fixture: a valid tier is linked to');
  type(win, input($, 0, 'cost_per_sqm'), -5);
  win.eval('Router.flushSoon()');
  await flush();
  assert.equal(params(win).get('tiers'), null, 'the address carries tiers the page refuses');

  const label = $('#budget-value').textContent;
  drag(win, '#budget-slider', '300');
  assert.notEqual($('#budget-value').textContent, label, 'the label stayed behind the slider');
  assert.equal($('#budget-value').textContent, $('#summary-budget-value').textContent);
});

test('while a tier is invalid the budget still follows the scope', async () => {
  // Hold steady follows the streets in view.
  const simulate = (input) => {
    const out = defaultSimulate(input);
    if (input.solvency) out.break_even_budget = input.cohorts.reduce((sum, c) => sum + c.area, 0);
    return out;
  };
  const { win, $, flush } = await withSimulator({ data: fullData, simulate });
  const shown = () => [$('#budget-hold').dataset.budget, $('#budget-share').textContent, $('#budget-slider').getAttribute('aria-valuetext')];
  const city = shown();
  win.selectScope('all');
  const all = shown();
  assert.notEqual(all[0], city[0], 'fixture: every owner has more streets');
  type(win, input($, 0, 'cost_per_sqm'), -5);
  win.selectScope('city');
  assert.deepEqual(shown(), city);
  win.selectScope('all');
  assert.deepEqual(shown(), all);
  assert.ok(win.__simCalls.every((c) => c.cost_tiers.every((t) => t.cost_per_sqm >= 0)), 'an invalid tier reached the simulator');
  await flush();
});

test('back from a scope with no streets, an invalid tier still has its controls', async () => {
  const seed = { ...seedJSON, city_cohorts: seedJSON.city_cohorts.filter((c) => c.resource_type !== 'roads') };
  const { win, $ } = await withSimulator({ data: { ...fullData, 'forecast_seed.json': seed }, url: 'https://example.test/index.html?city=alpha-ca&tab=forecast&scope=all' });
  type(win, input($, 0, 'cost_per_sqm'), -5);
  win.selectScope('city');
  const sections = ['#whatif-section', '#summary-whatif', '#headlines', '#cohort-section'];
  for (const s of sections) assert.equal($(s).hidden, true, 'fixture: the city has no streets');
  win.selectScope('all');
  for (const s of sections) assert.equal($(s).hidden, false, s);
});

test('an invalid tier brings up no other city\'s table', async () => {
  // Beta has one type of street, so no table by type; Alpha has two.
  const only = (cohorts) => cohorts.filter((c) => c.resource_type === 'roads').slice(0, 1);
  const beta = { ...seedJSON, cohorts: only(seedJSON.cohorts), city_cohorts: only(seedJSON.city_cohorts) };
  const { win, $, flush } = await withSimulator({ data: { 'cities/beta-ca/data/forecast_seed.json': beta, ...fullData },
    url: 'https://example.test/index.html?city=alpha-ca&tab=forecast' });
  assert.equal($('#cohort-section').hidden, false, 'fixture: Alpha has a table');
  win.selectCity('beta-ca');
  await flush(12);
  assert.equal($('#cohort-section').hidden, true, 'fixture: Beta has none');
  type(win, input($, 0, 'cost_per_sqm'), -5);
  assert.equal($('#cohort-section').hidden, true);
});

test('an invalid tier in one city does not mark the next one out of date', async () => {
  const h = await withSimulator({ data: fullData, url: 'https://example.test/index.html?city=alpha-ca&scope=all' });
  type(h.win, input(h.$, 0, 'cost_per_sqm'), -5);
  assert.equal(h.$('#summary-stale').hidden, false, 'fixture: the tier is refused');
  h.hold('cities/beta-ca/data/scenarios.json');
  h.win.selectCity('beta-ca');
  await h.flush();
  assert.equal(h.$('#summary-stale').hidden, true);
  assert.equal(h.$$('.forecast-stale').length, 0);
  h.release('cities/beta-ca/data/scenarios.json');
  await h.flush(12);
  assert.equal(h.$('#summary-stale').hidden, true);
});

test('a cleared cost box takes the new unit in its name', async () => {
  const { win, $ } = await ready();
  const box = input($, 0, 'cost_per_sqm');
  type(win, box, '');
  win.selectUnits('metric');
  assert.match(box.getAttribute('aria-label'), /cost per sq m$/);
});

test('the way back to the default budget works while a tier is invalid', async () => {
  const { win, $, flush } = await ready();
  win.selectTab('forecast-tab');
  const start = $('#budget-value').textContent;
  drag(win, '#budget-slider', '300');
  assert.notEqual($('#budget-value').textContent, start, 'fixture: the drag moved the budget');
  type(win, input($, 0, 'cost_per_sqm'), -5);
  await flush();
  $('#whatif-reset').click();
  assert.equal($('#budget-value').textContent, start, 'the budget stayed where it was');
  assert.equal($('#summary-budget-value').textContent, start);
  assert.equal($('#whatif-reset').hidden, true, 'the way back is still offered');
  assert.equal(params(win).get('budget'), null);
  assert.ok($('#whatif-what').classList.contains('forecast-stale'), 'the charts it describes are not redrawn');
});
