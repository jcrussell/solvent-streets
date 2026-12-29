// One forecast horizon: Financials, Compare and
// Aggregate label the same year, and each figure "at the horizon" is read at
// the year its label names. A city whose series stops short of the horizon
// shows its last year and is flagged, the same way on Compare and Aggregate.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { load, compareCities, figure } from './harness.mjs';
import { fullData, seedJSON, scenariosJSON, readFixture } from './fixtures.mjs';

const HORIZON = seedJSON.horizon_years;
const baselineYears = scenariosJSON.city[0].years;

test('the fixture forecasts to its seeded horizon', () => {
  assert.ok(HORIZON > 12, 'the specs below shorten a series to 12 years');
  assert.equal(baselineYears.length, HORIZON);
  assert.notEqual(baselineYears[11].deferred_backlog, baselineYears[HORIZON - 1].deferred_backlog,
    'year 12 and the horizon year must be distinguishable');
});

// namesNumber matches a text that carries n as a whole number ("20-Year",
// "20yr", "Year 20"), not as part of a longer one.
/** @param {number} n */
const namesNumber = (n) => new RegExp('(^|[^\\d.])' + n + '([^\\d.]|$)');

// The Aggregate cards carry no key; the deferred backlog is the fifth.
const backlogCard = (doc) => doc.querySelectorAll('#aggregate-headlines .headline-card')[4];

/** @param {any} seed */
async function financials(seed) {
  const h = load({ data: { ...fullData, 'forecast_seed.json': seed } });
  await h.flush();
  return h;
}

test('Financials: the deficit tile is read at the year its label names', async () => {
  const { win, $ } = await financials({ ...readFixture('forecast_seed.json'), horizon_years: 12 });
  assert.match($('#hl-deficit-label').textContent, namesNumber(12));
  assert.match($('#hl-spend-label').textContent, namesNumber(12));
  win.fillTiles({ years: baselineYears }, 0, 80, null);
  assert.equal($('#hl-total-deficit').textContent, win.PvmtCommon.fmtMoney(baselineYears[11].deferred_backlog));
  assert.equal($('#hl-end-pci').textContent, baselineYears[11].pci.toFixed(0));
  assert.equal($('#hl-start-pci').textContent, '80', 'the tile does not start at the run\'s Initial PCI');
});

test('Financials: a seed without horizon_years is labeled with the series length', async () => {
  const seed = readFixture('forecast_seed.json');
  delete seed.horizon_years;
  const { win, $ } = await financials(seed);
  assert.match($('#hl-deficit-label').textContent, namesNumber(HORIZON));
  assert.match($('#cohort-table button[data-sort="backlog"]').textContent, namesNumber(HORIZON));
  win.fillTiles({ years: baselineYears }, 0, 80, null);
  assert.equal($('#hl-total-deficit').textContent, win.PvmtCommon.fmtMoney(baselineYears[HORIZON - 1].deferred_backlog));
});

/** @param {string} name @param {number} [years] series length; the full horizon by default */
function city(name, years) {
  const scenarios = readFixture('scenarios.json');
  if (years) {
    for (const scope of ['city', 'all']) {
      for (const s of scenarios[scope]) s.years = s.years.slice(0, years);
    }
  }
  return {
    slug: name.toLowerCase(), name,
    meta: readFixture('meta.json'), scenarios,
    seed: readFixture('forecast_seed.json'), forecast: readFixture('forecast.json'),
  };
}

// pages draws Compare and Totals over the same cities.
async function pages(cities) {
  const compare = load({ data: fullData, url: '/compare/' });
  const totals = load({ data: fullData, url: '/totals/' });
  await compare.flush();
  await totals.flush();
  compareCities(compare, cities);
  totals.win.renderAggregate(cities);
  return { compare, totals };
}

const full = baselineYears[HORIZON - 1];
const short = baselineYears[11];

test('Compare and Aggregate label the config horizon when one city stops short', async () => {
  assert.notEqual(HORIZON, 12, 'fixture: the short city must stop short of the horizon');
  const cities = [city('Full'), city('Short', 12)];
  const { compare, totals } = await pages(cities);
  for (const [doc, sel] of [[compare.doc, '#compare-cost-title'], [compare.doc, '#compare-need-title'], [totals.doc, '#agg-backlog-title'], [totals.doc, '#aggregate-contrib-table button[data-sort="backlog"]']]) {
    assert.match(doc.querySelector(sel).textContent, namesNumber(HORIZON), sel + ' does not name the horizon');
    assert.doesNotMatch(doc.querySelector(sel).textContent, namesNumber(12), sel + ' names the short city\'s last year');
  }
  assert.match(compare.doc.querySelector('#compare-table tr[data-figure="backlog"] th').textContent, namesNumber(HORIZON));
  const card = backlogCard(totals.doc);
  assert.match(card.querySelector('.label').textContent, namesNumber(HORIZON));
  assert.match(card.querySelector('.sub').textContent, namesNumber(HORIZON));
});

test('a city that stops short shows its last year on both pages, flagged', async () => {
  const cities = [city('Full'), city('Short', 12)];
  const { compare: h, totals } = await pages(cities);
  const { win, chartsOn } = h;
  const { doc } = totals;

  // Compare: the horizon-year bars beside the year-1 bars.
  const need = chartsOn('#compare-need-chart').at(-1);
  assert.ok(need, 'the need chart did not render');
  assert.match(need.data.datasets[1].label, namesNumber(HORIZON), 'the need chart is not labeled with the horizon');
  assert.deepEqual(Array.from(need.data.datasets[1].data), [full, short].map((y) => y.annual_need / win.toAreaLarge(y.area)));

  // Compare: each city's backlog shows its per-area denominator in a note;
  // the short city's has a second, naming its last year.
  const notes = (i) => Array.from(figure(h, 'backlog', i).querySelectorAll('.fig-note'), (n) => n.textContent);
  assert.equal(notes(0).length, 1, 'a city at the horizon must not be flagged');
  assert.equal(notes(1).length, 2);
  assert.match(notes(1)[1], namesNumber(12));
  const m = win.extractMetrics(city('Short', 12));
  win.applyRegionHorizon([win.extractMetrics(city('Full')), m]);
  assert.equal(m.horizonBacklog, short.deferred_backlog);

  // Aggregate: the same city at the same figure, with the same flag.
  const rows = Array.from(doc.querySelectorAll('#aggregate-contrib-table tbody tr'));
  const row = rows.find((r) => r.cells[0].textContent.startsWith('Short'));
  assert.equal(row.cells[0].querySelector('.fig-note').textContent, notes(1)[1]);
  assert.equal(row.cells[4].textContent, win.PvmtCommon.fmtMoney(short.deferred_backlog));
  const fullRow = rows.find((r) => r.cells[0].textContent.startsWith('Full'));
  assert.equal(fullRow.cells[0].textContent, 'Full');
  assert.equal(fullRow.cells[4].textContent, win.PvmtCommon.fmtMoney(full.deferred_backlog));

  // The region headline is the sum of the rows and the chart's last point.
  const region = full.deferred_backlog + short.deferred_backlog;
  assert.equal(backlogCard(doc).querySelector('.value').textContent, win.PvmtCommon.fmtMoney(region));
  const chart = totals.chartsOn('#aggregate-backlog-chart').at(-1);
  assert.equal(chart.data.labels.length, HORIZON);
  assert.equal(chart.data.datasets[0].data.at(-1), region);
});

test('with every city at the horizon nothing is flagged', async () => {
  const cities = [city('A'), city('B')];
  const { compare, totals } = await pages(cities);
  // Only the per-area denominator's note on Compare; none on Aggregate.
  for (const i of [0, 1]) assert.equal(figure(compare, 'backlog', i).querySelectorAll('.fig-note').length, 1);
  assert.equal(totals.$$('#aggregate-contrib-table tbody .fig-note').length, 0);
});
