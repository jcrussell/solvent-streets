// The Forecast status quo against the reader's what-if. The status quo
// runs at the city's cited budget, worst-first. A budget off it or another
// strategy makes a what-if: the tiles show it with today's figure under
// each, the charts draw it beside the status quo, and it is named above
// the controls with the way back. Initial PCI and the cost multiplier are
// assumptions about the city: both runs (and the headline) follow them, and
// moving them alone is no what-if.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { withSimulator, defaultSimulate, drag } from './harness.mjs';
import { fullData, forecastJSON, seedJSON } from './fixtures.mjs';

const TODAY = forecastJSON.find((f) => f.resource_type === 'roads').current_budget;
const SEED_PCI = seedJSON.initial_pci;

// sim gives each run a PCI that names its budget and strategy, so a spec can
// tell which run a line or tile came from: 40 + $M, plus 1 for preventive
// first, shifted by Initial PCI's distance from the seed's.
function sim(input) {
  const out = defaultSimulate(input);
  if (input.solvency) {
    out.break_even_budget = 30_000_000;
    out.tipping_point_year = 7;
    return out;
  }
  const pci = 40 + (input.annual_budget || 0) / 1e6 + (input.strategy === 'preventive_first' ? 1 : 0) + ((input.initial_pci ?? SEED_PCI) - SEED_PCI);
  out.years.forEach((y) => { y.pci = pci; });
  return out;
}
const pciOf = (budget, strategy = 'worst_first', initial = SEED_PCI) =>
  40 + budget / 1e6 + (strategy === 'preventive_first' ? 1 : 0) + (initial - SEED_PCI);

function ready(opts = {}) {
  return withSimulator({ data: fullData, simulate: sim, url: 'https://example.test/index.html?tab=forecast', ...opts });
}

// The slider runs in tenths of a percent of hold steady ($30M above).
const budgetAt = (dollars) => String(Math.round(1000 * dollars / 30_000_000));

/** The interactive lines of the PCI chart, by label, as their first value. */
function pciLines(win) {
  // The live chart: each render draws new ones.
  const chart = win.__charts.filter((c) => c.ctx.canvas.closest('[data-chart="pci"]')).at(-1);
  const want = [win.eval('TODAY_LINE'), win.eval('WHATIF_LINE')];
  return Object.fromEntries(chart.data.datasets.filter((d) => want.includes(d.label)).map((d) => [d.label, d.data[0]]));
}

/** The button a reader can see with this name, or null. */
function button(win, name) {
  return Array.from(win.document.querySelectorAll('button'))
    .find((b) => !b.closest('[hidden]') && b.textContent.trim() === name) ?? null;
}

const endPCI = ($) => Number($('#hl-end-pci').textContent);

test('at the status quo the charts draw today\'s budget alone and there is nothing to go back to', async () => {
  assert.ok(TODAY > 0, 'fixture must cite a current budget');
  const { win, $ } = await ready();
  assert.deepEqual(pciLines(win), { [win.eval('TODAY_LINE')]: pciOf(TODAY) });
  assert.equal($('#whatif-reset').hidden, true);
  assert.equal(endPCI($), pciOf(TODAY), 'the tiles do not show the status quo');
  assert.equal($('#hl-pci-today').hidden, true, 'the status quo is compared with itself');
});

test('a budget off today\'s draws the what-if beside the status quo and compares the tiles', async () => {
  const { win, $ } = await ready();
  const what = 6_000_000; // on a slider step
  drag(win, '#budget-slider', budgetAt(what));
  assert.deepEqual(pciLines(win), {
    [win.eval('TODAY_LINE')]: pciOf(TODAY),
    [win.eval('WHATIF_LINE')]: pciOf(what),
  });
  assert.equal($('#whatif-reset').hidden, false, 'no way back from the what-if');
  assert.ok($('#whatif-what').textContent.includes(win.PvmtCommon.fmtMoney(what)), 'the what-if is not named');
  // One row of tiles shows the what-if, each with today's figure under it.
  assert.equal(endPCI($), pciOf(what));
  assert.equal($('#hl-pci-today').hidden, false, 'the what-if tile does not say what today\'s budget comes to');
  assert.match($('#hl-pci-today').textContent, new RegExp('today.*\\b' + pciOf(TODAY) + '$'));
  for (const id of ['hl-spend-today', 'hl-deficit-today']) assert.match($('#' + id).textContent, /today.*\$/);
  // The headline stays at today's budget.
  const probe = win.__simCalls.filter((c) => c.solvency && c.annual_budget > 0).at(-1);
  assert.equal(probe.annual_budget, TODAY);
});

test('another strategy alone is a what-if', async () => {
  const { win, $, doc } = await ready();
  doc.querySelector('#strategy-buttons [data-strategy="preventive_first"]').click();
  assert.deepEqual(pciLines(win), {
    [win.eval('TODAY_LINE')]: pciOf(TODAY),
    [win.eval('WHATIF_LINE')]: pciOf(TODAY, 'preventive_first'),
  });
  assert.equal($('#whatif-reset').hidden, false);
  assert.equal(endPCI($, 'wi'), pciOf(TODAY, 'preventive_first'));
});

test('Back to today\'s budget returns the budget and the strategy, and keeps Initial PCI', async () => {
  const { win, $, doc } = await ready();
  drag(win, '#pci-slider', String(SEED_PCI - 5));
  drag(win, '#budget-slider', budgetAt(6_000_000));
  doc.querySelector('#strategy-buttons [data-strategy="preventive_first"]').click();
  assert.equal($('#whatif-reset').hidden, false);

  $('#whatif-reset').click();
  assert.equal($('#whatif-reset').hidden, true);
  assert.deepEqual(pciLines(win), { [win.eval('TODAY_LINE')]: pciOf(TODAY, 'worst_first', SEED_PCI - 5) });
  const params = new URLSearchParams(win.location.search);
  assert.equal(params.get('budget'), null, 'the what-if budget stayed in the URL');
  assert.equal(params.get('strategy'), null, 'the what-if strategy stayed in the URL');
  assert.equal(params.get('pci'), String(SEED_PCI - 5), 'the reset dropped the Initial PCI assumption');
});

test('Initial PCI alone is no what-if: the status quo follows it', async () => {
  const { win, $ } = await ready();
  drag(win, '#pci-slider', String(SEED_PCI - 5));
  assert.deepEqual(pciLines(win), { [win.eval('TODAY_LINE')]: pciOf(TODAY, 'worst_first', SEED_PCI - 5) });
  assert.equal($('#whatif-reset').hidden, true);
  assert.equal(endPCI($), pciOf(TODAY, 'worst_first', SEED_PCI - 5), 'the tiles ignored Initial PCI');
});

test('without a cited budget there is no status quo: the controls\' run is the line', async () => {
  const forecast = structuredClone(forecastJSON);
  for (const f of forecast) delete f.current_budget;
  const { win, $ } = await ready({ data: { ...fullData, 'forecast.json': forecast } });
  const lines = pciLines(win);
  assert.deepEqual(Object.keys(lines), [win.eval('WHATIF_LINE')]);
  assert.equal($('#whatif-reset').hidden, true, 'a way back to a status quo that does not exist');
  assert.equal($('#headlines').hidden, false, 'the controls\' run has no tiles');
  assert.equal($('#hl-pci-today').hidden, true, 'a comparison with a status quo that does not exist');
  assert.equal(button(win, 'Double it'), null, 'nothing to double');
});

test('Double it sets twice today\'s budget, and the slider makes room', async () => {
  const { win, $ } = await ready();
  button(win, 'Double it').click();
  assert.equal(new URLSearchParams(win.location.search).get('budget'), String(2 * TODAY));
  assert.equal(endPCI($), pciOf(2 * TODAY));
  const slider = $('#budget-slider');
  assert.ok(Number(slider.value) <= Number(slider.max), 'the doubled budget is off the end of the slider');
  assert.match(slider.getAttribute('aria-valuetext'), new RegExp(win.PvmtCommon.fmtMoney(2 * TODAY).replace(/[$.]/g, '\\$&')));
});

// The budget and the strategy are the questions a resident asks. The settings
// that describe the city, and the table by class, wait until asked for.
test('the expert settings and the table by street type start closed', async () => {
  const { win, $ } = await ready();
  const advanced = $('#pci-slider').closest('details');
  assert.ok(advanced && $('#multiplier-slider').closest('details') === advanced && $('#tier-inputs').closest('details') === advanced);
  assert.equal(advanced.open, false);
  assert.equal($('#budget-slider').closest('details'), null, 'the budget is behind a disclosure');
  assert.equal($('#strategy-buttons').closest('details'), null);
  assert.equal($('#cohort-table').closest('details').open, false);
  assert.ok(button(win, 'Worst streets first'));
});

test('a link that carries an expert setting opens them', async () => {
  const { $ } = await ready({ url: 'https://example.test/index.html?tab=forecast&pci=' + (SEED_PCI - 5) });
  assert.equal($('#pci-slider').closest('details').open, true);
});

// A city with no cited budget opens at hold steady: once the reader moves
// the budget or the strategy, the reset takes them back there.
test('without a cited budget, the reset goes back to hold steady once the controls move', async () => {
  const forecast = structuredClone(forecastJSON);
  for (const f of forecast) delete f.current_budget;
  const { win, $ } = await ready({ data: { ...fullData, 'forecast.json': forecast } });
  const hold = Number($('#budget-hold').dataset.budget);
  assert.ok(hold > 0, 'no hold-steady budget');
  assert.equal(win.eval('budgetDollars'), hold, 'the tab did not open at hold steady');

  drag(win, '#budget-slider', budgetAt(hold / 2));
  const reset = $('#whatif-reset');
  assert.equal(reset.hidden, false, 'no way back after moving the budget');
  assert.match(reset.textContent, /hold steady/i);
  reset.click();
  assert.equal(win.eval('budgetDollars'), hold);
  assert.equal(reset.hidden, true);

  $('#strategy-buttons [data-strategy="preventive_first"]').click();
  assert.equal(reset.hidden, false, 'no way back after changing the strategy');
  reset.click();
  assert.equal(win.eval('currentStrategy'), 'worst_first');
  assert.equal(reset.hidden, true);
});

test('under every owner\'s scope the way back shows only once the budget moved', async () => {
  const { win, $ } = await ready({ url: 'https://example.test/index.html?tab=forecast&scope=all' });
  assert.equal($('#whatif-reset').hidden, true, 'a way back to where the page already is');
  drag(win, '#budget-slider', budgetAt(6_000_000));
  assert.equal($('#whatif-reset').hidden, false);
  assert.equal($('#whatif-reset').textContent, 'Back to today’s budget');
  $('#whatif-reset').click();
  assert.equal($('#whatif-reset').hidden, true, 'the reset did not go back');
  assert.equal(win.eval('budgetDollars'), TODAY);
});

test('the street-type table keeps the reader\'s sort as the budget moves, and leaves out a type with no area', async () => {
  const cohort = (classification, area, end_pci) => ({ classification, area, end_pci, decay_rate: 0.04, total_spend: area, deferred_backlog: 1 });
  const simulate = (input) => ({ ...sim(input), final_cohorts: [cohort('residential', 300, 50), cohort('primary', 100, 70), cohort('service', 200, 60), cohort('track', 0, 0)] });
  const { win, $, $$ } = await ready({ simulate });
  const rows = () => $$('#cohort-table tbody tr[data-key]').map((r) => r.dataset.key);
  assert.deepEqual(rows(), ['residential', 'service', 'primary'], 'largest first');
  const head = $('#cohort-table button[data-sort="pci"]');
  assert.ok(head, 'a header is not a button a keyboard reaches');
  head.click();
  assert.deepEqual(rows(), ['primary', 'service', 'residential']);
  drag(win, '#budget-slider', budgetAt(6_000_000));
  assert.deepEqual(rows(), ['primary', 'service', 'residential'], 'moving the budget dropped the sort');
  assert.equal($('#cohort-table th[aria-sort]').querySelector('button').dataset.sort, 'pci');
});
