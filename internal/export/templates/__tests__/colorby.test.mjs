// Generic "Color by": every hex coloring is a registry
// metric. The pavement colorings are DERIVED specs shipped in
// PVMT_CONFIG.hex_metrics (rendered from the real Go registry by the harness)
// and computed client-side over the toggled resources; stored metrics come
// from hex-metrics.json; hexgrid carries geometry-only hexes so stored
// metrics can paint hexes without pavement.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { bandPaint, openCity, plain, hexFC, hexMetricsFile, pageConfig } from './harness.mjs';
import { fullData, metaJSON } from './fixtures.mjs';

const grid = hexFC([
  { all: { roads: { area: 1000, share: 0.4 }, parking: { area: 3000, share: 0.7, spaces: 120 } }, city_same: 1 },
  { all: { roads: { area: 500, share: 0.2 } }, city_same: 1 },
  {}, // a grid hex with no pavement rows
]);

const costSummary = {
  all: { roads: { area: 1500, year1_need: 15000 }, parking: { area: 3000, year1_need: 6000 } },
  city: { roads: { area: 1500, year1_need: 15000 }, parking: { area: 3000, year1_need: 6000 } },
};

const population = {
  label: 'Population', unit: '', format: 'int', source: 'test',
  scale: { kind: 'sequential', transform: 'linear', bands: [10, 100] },
  values: { 'hex:0:0': 50, 'hex:0:1': 2, 'hex:0:2': 80 },
};

function loadGrid(extra = {}) {
  const data = { 'meta.json': metaJSON, 'hexgrid.geojson': grid, 'hex-cost-summary.json': costSummary, ...extra };
  return openCity({ data });
}

// ratioRows reads the per-resident rows, or the per-home ones, as {pavement
// figure: value text}. A row shows only its label, so each is matched to the
// entry of the page's RATIO_FIGURES its label starts with, and keyed by the
// figure (prop) that entry divides.
function ratioRows(h, over = 'population') {
  const figures = h.get('RATIO_FIGURES');
  return Object.fromEntries(h.$$('#stats .ratio-rows[data-over="' + over + '"] .stat-row').map((r) => {
    const label = r.querySelector('.stat-label').textContent;
    const figure = figures.find((f) => label.startsWith(f.label));
    assert.ok(figure, `the ratio row "${label}" is not on the RATIO_FIGURES list`);
    return [figure.prop, r.querySelector('.stat-value').textContent];
  }));
}

const byId = (fc) => Object.fromEntries(plain(fc).features.map((f) => [f.properties.hex_id, f.properties]));

test('the derived pavement colorings come from the registry and are all offered when their inputs exist', async () => {
  const { $$, get } = await loadGrid();
  const opts = $$('#hex-metric option').map((o) => o.value);
  assert.deepEqual(opts, ['maintained_share', 'maintained_area', 'parking_spaces', 'year1_need']);
  assert.equal(get('hexMetric'), 'maintained_share');
});

test('a derived sum paints its registry bands from the blended toggled resources', async () => {
  const { win } = await loadGrid();
  win.selectHexMetric('maintained_area');
  assert.ok(bandPaint(win).edges.length > 0);
  const fc = byId(win.buildBlendedHexFC());
  assert.equal(fc['hex:0:0'].metric_v, 4000, 'area sums roads + parking');
  assert.equal(fc['hex:0:1'].metric_v, 500);
  assert.equal(fc['hex:0:2'], undefined, 'a derived pavement coloring does not paint pavement-free hexes');

  win.selectHexMetric('year1_need');
  const cost = byId(win.buildBlendedHexFC());
  // roads: 1000/1500 × 15000 + parking: 3000/3000 × 6000
  assert.equal(cost['hex:0:0'].metric_v, 16000);

  win.selectHexMetric('maintained_share');
  assert.equal(byId(win.buildBlendedHexFC())['hex:0:0'].metric_v, 1, 'coverage is capped at a share of 1');
});

test('legend labels follow the metric format', async () => {
  const { win, $$ } = await loadGrid();
  win.selectHexMetric('parking_spaces');
  const labels = $$('#legend .legend-labels span').map((s) => s.textContent);
  // One label per band, the outer two open-ended at the registry's first and
  // last edges, written as whole numbers.
  const bands = win.lookupMetric('parking_spaces').scale.bands;
  assert.equal(labels.length, bands.length + 1);
  assert.match(labels[0], new RegExp('\\D' + bands[0] + '$'));
  assert.match(labels[labels.length - 1], new RegExp('\\D' + bands.at(-1) + '$'));
  assert.notEqual(labels[0].replace(/\d+/, ''), labels.at(-1).replace(/\d+/, ''), 'the open ends read the same way');
});

// Area band edges are metric, so in sq ft they are rounded again. Compact
// edges, with the unit named once on the last label, keep the legend narrower
// than the map.
test('area legend edges are compact and name the unit once', async () => {
  const { win, $$ } = await loadGrid();
  win.selectHexMetric('maintained_area');
  const labels = $$('#legend .legend-labels span').map((s) => s.textContent);
  const unit = win.areaUnit();
  const sqft = unit !== 'm²' && unit !== 'sq m';
  assert.deepEqual(labels, sqft
    ? ['≤ 5K', '5–10K', '10–20K', '20–40K', '40–80K', '> 80K ' + unit]
    : ['≤ 500', '500–1K', '1–2K', '2–4K', '4–8K', '> 8K ' + unit]);

  // Dollar edges are compacted like the other legend edges.
  win.selectHexMetric('year1_need');
  assert.deepEqual($$('#legend .legend-labels span').map((s) => s.textContent),
    ['≤ $1K', '$1–2.5K', '$2.5–5K', '$5–10K', '$10–20K', '> $20K']);
});

// edges is the values the map changes color at.
const edges = (win) => bandPaint(win).edges;
const onLattice = (edge) => ({ ...grid, lattice: { hex_edge_m: edge, utm_zone: '10N', coordinate_decimals: 5 } });

// A 200 m hex has four times the area of the 100 m one the edges are picked
// for, so it holds four times the people at one density.
test('the bands of a per-hex total follow the size of the city\'s hexes', async () => {
  const total = { ...population, per_hex_edge_m: 100 };
  const at = async (edge, metric) => {
    const h = await loadGrid({ 'hexgrid.geojson': onLattice(edge), 'hex-metrics.json': hexMetricsFile({ population: metric }) });
    h.win.selectHexMetric('population');
    return { edges: edges(h.win), def: h.$('#legend-def').textContent };
  };
  assert.deepEqual((await at(100, total)).edges, [10, 100]);
  assert.deepEqual((await at(200, total)).edges, [40, 400]);
  assert.deepEqual((await at(60, total)).edges, [4, 40], 'edges are whole, round counts');
  assert.deepEqual((await at(200, population)).edges, [10, 100], 'a rate or share does not grow with the hex');
  const [small, large] = [(await at(100, total)).def, (await at(200, total)).def];
  assert.notEqual(small, large, 'the legend does not say how big a hexagon is');
  assert.equal((await at(200, population)).def, population.source);
});

test('the map paints at the round edges the legend names, in either unit system', async () => {
  const { win, $$ } = await loadGrid({ 'hexgrid.geojson': onLattice(150) });
  win.selectHexMetric('maintained_area');
  const labels = () => $$('#legend .legend-labels span').map((s) => s.textContent);
  for (const units of ['metric', 'imperial']) {
    win.selectUnits(units);
    // The layer itself, not only what a fresh one would be given.
    const painted = bandPaint(win, win._map.__layers.get('hex-fill').paint['fill-color']).edges;
    assert.deepEqual(painted, edges(win), units);
    painted.forEach((v, i) => {
      const shown = win.toAreaBase(v);
      assert.ok(Math.abs(shown - Number(shown.toPrecision(2))) < 1e-6 * shown, `${units}: ${shown} is not round`);
      assert.ok(labels()[i].endsWith(win.PvmtCommon.compact(shown)), `${units}: ${labels()[i]} does not name ${shown}`);
    });
  }
});

test('density follows the unit system: per m² stored, per sq km or sq mi shown', async () => {
  const { win } = await loadGrid();
  const big = win.areaVeryLargeUnit();
  const want = big === 'sq mi' ? '2,590 / sq mi' : '1,000 / sq km';
  assert.equal(win.fmtMetric(0.001, 'density'), want);
});

test('untoggling the only resource with spaces falls back from Parking spaces', async () => {
  const { win, $, $$, get } = await loadGrid();
  win.selectHexMetric('parking_spaces');
  const cb = $('#toggles input[data-type="parking"]');
  cb.checked = false;
  cb.dispatchEvent(new win.Event('change'));
  assert.equal(get('hexMetric'), 'maintained_share');
  assert.ok(!$$('#hex-metric option').map((o) => o.value).includes('parking_spaces'));
});

test('a stored metric paints pavement-free hexes too', async () => {
  const { win } = await loadGrid({ 'hex-metrics.json': hexMetricsFile({ population }) });
  win.selectHexMetric('population');
  const fc = byId(win.buildBlendedHexFC());
  assert.equal(fc['hex:0:2'].metric_v, 80, 'the geometry-only hex carries the stored value');
  assert.equal(fc['hex:0:2'].share, 0);
});

test('a metric card gives the city one figure: a count\'s total, a density over all its land', async () => {
  const meta = { ...metaJSON, city_area: 10_000, metrics: {
    population: { min: 2, median: 50, max: 80, total: 132 },
    population_density: { min: 0.00007, median: 0.0019, max: 0.003 },
  } };
  const densitySpec = {
    label: 'Population density', unit: '1/m2', format: 'density', source: 'test',
    scale: { kind: 'sequential', transform: 'linear', bands: [0.001, 0.002] },
    values: { 'hex:0:0': 0.0019, 'hex:0:1': 0.00007, 'hex:0:2': 0.003 },
  };
  const specs = { population, population_density: densitySpec };
  const h = await loadGrid({ 'meta.json': meta, 'hex-metrics.json': hexMetricsFile(specs) });
  const values = (key) => h.$$('#stats .metric-rows[data-metric="' + key + '"] .stat-value').map((v) => v.textContent);
  assert.deepEqual(values('population'), ['132']);
  // Residents over the city's land, not a median hex, as the Data tab has it.
  const perUnit = Math.round(132 / h.win.toAreaVeryLarge(10_000) / 100) * 100;
  assert.deepEqual(values('population_density'), [perUnit.toLocaleString('en-US')]);
  assert.ok(h.$('#people-tiles').textContent.includes(perUnit.toLocaleString('en-US')));
});

test('a sparse city\'s density is rounded less, and never to nothing', async () => {
  const h = await loadGrid();
  // The same thousand residents over ever more land.
  const density = (perUnit) => plain(h.win.residentDensity({
    metrics: { population: { total: 1000 } }, city_area: 1000 / perUnit / h.win.toAreaVeryLarge(1),
  }));
  assert.deepEqual(density(4251), { value: 4300, step: 100 });
  assert.deepEqual(density(346), { value: 350, step: 10 });
  assert.deepEqual(density(44.4), { value: 44, step: 1 });
  assert.equal(h.win.residentDensity({ metrics: {}, city_area: 1000 }).value, 0);
});

test('the Data page says how far its density is rounded', async () => {
  const note = async (residents) => {
    const h = await loadGrid({ 'meta.json': { ...metaJSON, city_area: 1e7, metrics: { population: { min: 1, median: 2, max: 3, total: residents } } },
      'hex-metrics.json': hexMetricsFile({ population }) });
    return h.$$('#people-tiles .headline-card').find((c) => c.textContent.includes(h.win.densityLabel())).textContent;
  };
  // 10 sq km is 3.86 sq mi.
  assert.match(await note(40_000), /nearest hundred/);
  assert.match(await note(2000), /nearest ten/);
  assert.doesNotMatch(await note(200), /nearest/);
});

test('without hex-metrics.json the panel shows no metric by its key', async () => {
  const h = await loadGrid({ 'meta.json': { ...metaJSON, metrics: { housing_units: { min: 1, median: 2, max: 3, total: 6 } } } });
  assert.ok(h.$('#stats .type-rows'), 'fixture: the panel is empty');
  assert.equal(h.$('#stats .metric-rows'), null);
  assert.ok(!h.$('#stats').textContent.includes('housing_units'));
});

test('there are no per-resident figures without population', async () => {
  const h = await loadGrid();
  assert.equal(h.$('#stats .ratio-rows'), null);
});

test('per-resident figures are cards only, never a Color by choice', async () => {
  const h = await loadGrid({ 'hex-metrics.json': hexMetricsFile({ population }) });
  // The card shows them; the menu offers only the pavement colorings and the
  // stored metric, none of which divides by residents.
  assert.ok(Object.keys(ratioRows(h)).length > 0, 'fixture: no per-resident card');
  const opts = h.$$('#hex-metric option').map((o) => o.value);
  assert.deepEqual(opts, ['maintained_share', 'maintained_area', 'parking_spaces', 'year1_need', 'population']);
  assert.ok(opts.every((k) => (h.win.lookupMetric(k).derive || {}).op !== 'ratio'), 'offered: ' + opts.join(', '));
});

test('the per-resident card is a city-wide sum over sum and follows the toggles', async () => {
  const h = await loadGrid({ 'hex-metrics.json': hexMetricsFile({ population }) });
  const rows = () => ratioRows(h);
  // 4500 m² paved / 132 residents (34.1 m², shown in sq ft); $21,000 year-1 need / 132 residents.
  assert.deepEqual(rows(), { area: '367 sq ft', year1_need: '$159' });
  const cb = h.$('#toggles input[data-type="parking"]');
  cb.checked = false;
  cb.dispatchEvent(new h.win.Event('change'));
  // Roads only: 1500 m² and $15,000 over the same 132 residents.
  assert.deepEqual(rows(), { area: '122 sq ft', year1_need: '$114' });
});

test('the per-home card divides the same totals by the homes', async () => {
  const housing = { ...population, label: 'Housing units', values: { 'hex:0:0': 20, 'hex:0:2': 30 } };
  const h = await loadGrid({ 'hex-metrics.json': hexMetricsFile({ population, housing_units: housing }) });
  // 4500 m² paved / 50 homes (90 m², shown in sq ft); $21,000 / 50 homes.
  assert.deepEqual(ratioRows(h, 'housing_units'), { area: '969 sq ft', year1_need: '$420' });
  assert.deepEqual(ratioRows(h), { area: '367 sq ft', year1_need: '$159' }, 'homes changed the per-resident card');
  const labels = h.$$('#stats .ratio-rows .stat-label').map((l) => l.textContent);
  assert.equal(new Set(labels).size, labels.length, 'two rows read alike: ' + labels.join(', '));
});

test('a city with residents but no home counts has no per-home figures', async () => {
  const h = await loadGrid({ 'hex-metrics.json': hexMetricsFile({ population }) });
  assert.equal(h.$('#stats .ratio-rows[data-over="housing_units"]'), null);
  assert.equal(h.$('#stats .ratio-rows').closest('.stat-card').querySelector('h3').textContent, 'Per resident');
});

// Untoggling the resource the Color-by metric needs falls back to the default
// metric; the per-resident card must follow the toggle on that path too.
test('the per-resident card follows a toggle that drops the Color-by metric', async () => {
  const h = await loadGrid({ 'hex-metrics.json': hexMetricsFile({ population }) });
  h.win.selectHexMetric('parking_spaces');
  const cb = h.$('#toggles input[data-type="parking"]');
  cb.checked = false;
  cb.dispatchEvent(new h.win.Event('change'));
  assert.equal(h.get('hexMetric'), 'maintained_share');
  assert.deepEqual(ratioRows(h), { area: '122 sq ft', year1_need: '$114' });
});

// The hex-metrics format the page reads is the exporter's
// (hex_metrics_version in PVMT_CONFIG); another is refused with the banner.
test('a hex-metrics.json of another format is refused', async () => {
  const want = pageConfig().hex_metrics_version;
  assert.equal(want, 4, 'the specs write hex-metrics at v4');
  const h = await loadGrid({ 'hex-metrics.json': { ...hexMetricsFile({ population }), v: want + 1 } });
  assert.ok(!h.$$('#hex-metric option').map((o) => o.value).includes('population'), 'an unknown format must not be read');
  // The banner names the file and the format the page reads.
  assert.ok(h.$$('#error-banner-list li').some((li) => li.textContent.includes('hex-metrics') && li.textContent.includes('v' + want)),
    'no banner line names hex-metrics and v' + want);
});

// hex-cost-summary.json is optional: a city without one draws its map
// without a banner line for it.
test('a missing hex-cost-summary.json raises no error banner', async () => {
  const data = { 'meta.json': metaJSON, 'hexgrid.geojson': grid };
  const h = await openCity({ data });
  assert.ok(h.fetches().some((f) => f.endsWith('hex-cost-summary.json')), 'the summary was never fetched');
  // The fixture lacks other files too; only the summary's line matters here.
  assert.doesNotMatch(h.doc.getElementById('error-banner-list').textContent, /hex-cost-summary/, 'a missing summary raised the banner');
});

test('Color by sits in the map toolbar and the legend is titled by the chosen metric', async () => {
  const h = await loadGrid({ 'hex-metrics.json': hexMetricsFile({ population }) });
  const ctrl = h.$('#map-toolbar #map-color-by');
  assert.ok(ctrl, 'Color by lives in the map toolbar, not inside the legend');
  assert.equal(ctrl.hidden, false, 'with several metrics the control is shown');
  assert.equal(h.$('#legend select'), null, 'the legend holds no selector');

  h.win.selectHexMetric('population');
  assert.equal(h.$('#legend-title').textContent, population.label);
});

test('the legend names the default metric before any choice', async () => {
  const h = await loadGrid();
  assert.equal(h.$('#legend-title').textContent, h.$('#hex-metric').selectedOptions[0].textContent);
});

test('the map says whose pavement it is colored by, under the pavement colorings only', async () => {
  const { $, win, flush } = await openCity({ data: { ...fullData, 'hexgrid.geojson': grid, 'hex-metrics.json': hexMetricsFile({ population }) } });
  const note = $('#map-scope-note');
  assert.equal($('#scope-toggle').hidden, false, 'fixture: the city has both scopes');
  assert.equal(note.hidden, false);
  assert.match(note.textContent, /the city maintains/);
  win.selectScope('all', { push: false });
  await flush();
  assert.match(note.textContent, /everyone/);
  win.selectHexMetric('population');
  assert.equal(note.hidden, true, 'residents are nobody\'s pavement');
  win.selectHexMetric('maintained_share');
  assert.equal(note.hidden, false);
});
