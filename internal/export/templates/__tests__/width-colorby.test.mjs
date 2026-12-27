// The road width colorings: two stored pavement metrics from
// hex-metrics.json. Their widths are meters, shown in the viewer's units, and
// their popup rows sit with the pavement table, not under People.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { openCity, hexFC, hexMetricsFile } from './harness.mjs';
import { metaJSON } from './fixtures.mjs';

const grid = hexFC([
  { all: { roads: { area: 1000, share: 0.4 } }, city_same: 1 },
  { all: { roads: { area: 500, share: 0.2 } }, city_same: 1 },
]);

const widths = {
  mean_width: {
    label: 'Road width', unit: 'm', format: 'meters', source: 'test', group: 'pavement', order: 5,
    scale: { kind: 'sequential', transform: 'linear', bands: [6, 8, 9, 10, 12] },
    values: { 'hex:0:0': 9.128, 'hex:0:1': 12.4 },
  },
  width_local_share: {
    label: 'Width measured nearby', unit: 'share', format: 'percent', source: 'test', group: 'pavement', order: 6,
    scale: { kind: 'sequential', transform: 'linear', bands: [0.1, 0.25, 0.5, 0.75, 0.9] },
    values: { 'hex:0:0': 0.75, 'hex:0:1': 0 },
  },
};

function loadGrid(metrics) {
  const data = { 'meta.json': metaJSON, 'hexgrid.geojson': grid, ...(metrics ? { 'hex-metrics.json': hexMetricsFile(metrics) } : {}) };
  return openCity({ data });
}

const legend = ($$) => $$('#legend .legend-labels span').map((s) => s.textContent);
const options = ($$) => $$('#hex-metric option').map((o) => o.value);

test('a city with stored road widths offers both colorings, and one without offers neither', async () => {
  const withWidths = await loadGrid(widths);
  assert.ok(options(withWidths.$$).includes('mean_width'));
  assert.ok(options(withWidths.$$).includes('width_local_share'));
  const without = await loadGrid(null);
  assert.ok(!options(without.$$).includes('mean_width'));
  assert.ok(!options(without.$$).includes('width_local_share'));
});

test('road width paints each hex its stored width, and the legend reads in the viewer\'s units', async () => {
  const { win, $$, flush } = await loadGrid(widths);
  win.selectUnits('metric'); await flush();
  win.selectHexMetric('mean_width');
  const byId = Object.fromEntries(JSON.parse(JSON.stringify(win.buildBlendedHexFC())).features.map((f) => [f.properties.hex_id, f.properties]));
  assert.equal(byId['hex:0:0'].metric_v, 9.128);
  assert.equal(byId['hex:0:1'].metric_v, 12.4);
  assert.deepEqual(legend($$), ['≤ 6', '6–8', '8–9', '9–10', '10–12', '> 12 m']);
  assert.equal(win.fmtMetric(9.128, 'meters'), '9.1 m');
  // In feet the edges are whole feet, not 19.7 and 26.2.
  win.selectUnits('imperial'); await flush();
  assert.deepEqual(legend($$), ['≤ 20', '20–26', '26–30', '30–33', '33–39', '> 39 ft']);
  assert.equal(win.fmtMetric(9.128, 'meters'), '29.9 ft');
});

test('the share measured nearby is a percentage, and a hex with none reads 0%', async () => {
  const { win, $$ } = await loadGrid(widths);
  win.selectHexMetric('width_local_share');
  assert.deepEqual(legend($$), ['≤ 10%', '10–25%', '25–50%', '50–75%', '75–90%', '> 90%']);
  assert.equal(win.fmtMetric(0, 'percent'), '0%');
});

test('the hex popup lists the road widths with the pavement, not under People', async () => {
  const { win, flush } = await loadGrid(widths);
  win.selectUnits('metric'); await flush();
  const box = win.document.createElement('div');
  box.innerHTML = win.hexDetail('hex:0:0').html;
  const groups = Array.from(box.querySelectorAll('.hex-group'));
  assert.equal(groups.length, 1, 'the widths made a group of their own: ' + groups.map((g) => g.querySelector('h4').textContent));
  assert.equal(groups[0].querySelector('h4').textContent, 'Pavement');
  assert.ok(groups[0].querySelector('table'), 'the pavement table is gone');
  assert.deepEqual(Array.from(groups[0].querySelectorAll('.stat-row'), (r) => [r.querySelector('.stat-label').textContent, r.querySelector('.stat-value').textContent]),
    [['Road width', '9.1 m'], ['Width measured nearby', '75%']]);
  assert.equal(win.metricGroup(win.lookupMetric('mean_width')), 'Pavement');
});

test('the panel gives the average road width the Data tab does, and no row without a figure', async () => {
  const total = { length_m: 1000, mean_width_m: 9.7, mean_tag_width_m: 6.2, length_m_by_width_source: { read: 500 } };
  const meta = { ...metaJSON, widths: { scope: 'city', measured: true, total, classes: [] }, metrics: { mean_width: { min: 6, median: 9, max: 12 }, width_local_share: { min: 0, median: 0.5, max: 1 } } };
  const { win, $$ } = await openCity({ data: { 'meta.json': meta, 'hexgrid.geojson': grid, 'hex-metrics.json': hexMetricsFile(widths) } });
  const rows = $$('#stats .metric-rows').map((r) => [r.dataset.metric, r.closest('.stat-card').querySelector('h3').textContent, r.querySelector('.stat-value').textContent]);
  assert.deepEqual(rows, [['mean_width', 'Pavement', win.widthText(9.7)]]);
});

test('beside every owner\'s pavement the average width says it is the city\'s roads', async () => {
  const total = { length_m: 1000, mean_width_m: 9.7, mean_tag_width_m: 6.2, length_m_by_width_source: { read: 500 } };
  const open = (scope) => openCity({ data: {
    'meta.json': { ...metaJSON, widths: { scope, measured: true, total, classes: [] }, metrics: { mean_width: { min: 6, median: 9, max: 12 } } },
    'hexgrid.geojson': grid, 'hex-metrics.json': hexMetricsFile(widths),
  } });
  const label = (h) => h.$('#stats [data-metric="mean_width"] .stat-label').textContent;
  const h = await open('city');
  const own = label(h);
  assert.doesNotMatch(own, /city-maintained/);
  h.win.selectScope('all', { push: false });
  assert.match(label(h), /city-maintained/);
  // Widths over every owner's roads need no such label.
  const every = await open('all');
  every.win.selectScope('all', { push: false });
  assert.equal(label(every), own);
});
