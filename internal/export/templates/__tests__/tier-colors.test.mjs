// What the page derives from the city's cost tiers:
// the tier colors and the chart legend
// follow forecast_seed.json's cost_tiers, including a config's own bands and
// labels.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { load } from './harness.mjs';
import { fullData, seedJSON, readFixture } from './fixtures.mjs';

// The theme's good-to-bad colors (--good, --fair, --poor) and --status-unknown.
const GREEN = '#059669', AMBER = '#f59e0b', RED = '#dc2626', GRAY = '#9ca3af';

/** @param {any[]} [tiers] the seed's cost tiers; the fixture's by default */
async function page(tiers, scenarios = readFixture('scenarios.json')) {
  const seed = readFixture('forecast_seed.json');
  if (tiers) seed.cost_tiers = tiers;
  const h = load({ data: { ...fullData, 'forecast_seed.json': seed, 'scenarios.json': scenarios } });
  await h.flush();
  return h;
}

/** badges renders the cohort table for the given end PCIs and returns each badge's class. */
function badges(win, pcis) {
  win.renderCohortBreakdown(pcis.map((pci, i) => ({
    classification: 'class' + i, area: 1000 - i, decay_rate: 0.04, end_pci: pci, total_spend: 0, deferred_backlog: 0,
  })));
  // Rows sort by area descending, which is the order given.
  return Array.from(win.document.querySelectorAll('#cohort-table tbody .pci-badge'),
    (b) => b.className.replace('pci-badge ', ''));
}

const tier = (min, max, label) => ({ min_pci: min, max_pci: max, cost_per_sqm: 1, label });

test('the fixture schedule is three tiers split at 50 and 70', () => {
  assert.deepEqual(seedJSON.cost_tiers.map((t) => [t.min_pci, t.label]),
    [[70, 'preventive'], [50, 'rehab'], [0, 'reconstruction']]);
});

test('the PCI badge and the words follow the fixed condition bands', async () => {
  const h = await page();
  assert.deepEqual(badges(h.win, [80, 70, 69, 50, 49, 10]),
    ['pci-good', 'pci-good', 'pci-fair', 'pci-fair', 'pci-poor', 'pci-poor']);
  assert.deepEqual([100, 80, 79, 70, 69, 60, 59, 50, 49, 25, 24, 0].map((pci) => h.win.conditionBand(pci).word),
    ['very good', 'very good', 'good', 'good', 'fair', 'fair', 'at risk', 'at risk', 'poor', 'poor', 'failed', 'failed']);
});

test('the condition line says what each score is like, once when they share a word', async () => {
  const { win } = await page();
  assert.equal(win.conditionText(75, 46, 2055),
    'Pavement Condition Index, out of 100: good today, poor in 2055. Good means mostly smooth, a few cracks. Poor means bumpy, with widespread cracks and potholes');
  assert.equal(win.conditionText(75, 72, 2055, true),
    'Pavement Condition Index, out of 100: good today (assumed, as no survey is on file), good in 2055. Good means mostly smooth, a few cracks');
});

// The site shows PCI as a whole number, and the badge follows that number:
// 69.995 shows as 70, in the band that starts at 70, and so does 69.497,
// which the export writes as 69.50.
test('the PCI badge follows the whole number it shows', async () => {
  const { win, doc } = await page();
  assert.deepEqual(badges(win, [69.995, 69.497, 69.494]), ['pci-good', 'pci-good', 'pci-fair']);
  assert.deepEqual(Array.from(doc.querySelectorAll('#cohort-table tbody .pci-badge'), (b) => b.textContent),
    ['70', '70', '69']);
});

// The PCI chart's tooltip shows the same whole number, not the raw value.
test('the PCI Over Time tooltip shows a whole-number PCI', async () => {
  const { win, flush, keyedChart } = await page();
  win.selectTab('forecast-tab');
  await flush();
  const chart = keyedChart('pci');
  assert.ok(chart, 'no PCI chart rendered');
  const label = chart.options.plugins.tooltip.callbacks.label;
  assert.equal(label({ dataset: { label: 'Do nothing' }, parsed: { y: 69.497 } }), 'Do nothing: 70');
  assert.equal(label({ dataset: { label: 'Do nothing' }, parsed: { y: 72.34 } }), 'Do nothing: 72');
});

test('a config\'s own cost tiers do not move the condition words', async () => {
  const { win } = await page([tier(80, 101, 'preventive'), tier(30, 80, 'rehab'), tier(0, 30, 'reconstruction')]);
  assert.deepEqual(badges(win, [85, 75, 55, 45]), ['pci-good', 'pci-good', 'pci-fair', 'pci-poor']);
});

test('the default three tiers keep green, amber and red', async () => {
  const { win } = await page();
  assert.deepEqual(win.tierLegendLabels().map((l) => [l.text, l.fillStyle]),
    [['Preventive', GREEN], ['Rehab', AMBER], ['Reconstruction', RED]]);
});

test('custom tier labels get their own legend entries and colors', async () => {
  // Listed worst-first on purpose: rank comes from the PCI bands, not the order.
  const custom = [tier(0, 25, 'rebuild'), tier(25, 50, 'mill'), tier(50, 75, 'overlay'), tier(75, 101, 'seal')];
  const scenarios = readFixture('scenarios.json');
  for (const scope of ['city', 'all']) {
    for (const s of scenarios[scope]) {
      // Each year's need, split between the best tier and the worst.
      for (const y of s.years) {
        y.need_by_tier = [{ tier: 'seal', need: y.annual_need / 4 }, { tier: 'rebuild', need: y.annual_need * 3 / 4 }];
      }
    }
  }
  const { win } = await page(custom, scenarios);

  const chart = win.__charts.find((c) => c.options?.plugins?.legend?.labels?.generateLabels);
  assert.ok(chart, 'no tier-colored chart rendered');
  win.Chart.defaults.color = '#c0ffee';
  const legend = chart.options.plugins.legend.labels.generateLabels();
  assert.deepEqual(legend.map((l) => l.text), ['Seal', 'Overlay', 'Mill', 'Rebuild']);
  assert.ok(legend.every((l) => l.fontColor === '#c0ffee'),
    'the legend text takes the theme\'s chart color, not Chart.js\'s black');
  assert.equal(legend[0].fillStyle, GREEN, 'the best tier is green');
  assert.equal(legend.at(-1).fillStyle, RED, 'the worst tier is red');
  assert.equal(new Set(legend.map((l) => l.fillStyle)).size, 4, 'every tier has its own color');

  // The bars are drawn in the legend's colors, never the unknown-tier gray.
  // They stack to the year's need, each part under its own tier.
  const stack = Array.from(chart.data.datasets);
  assert.deepEqual(stack.map((d) => [d.label, d.backgroundColor]), legend.map((l) => [l.text, l.fillStyle]).reverse());
  assert.ok(chart.options.scales.y.stacked && chart.options.scales.x.stacked);
  const part = (label) => Array.from(stack.find((d) => d.label === label).data);
  const need = scenarios.city[0].years.map((y) => y.annual_need);
  assert.deepEqual(part('Seal'), need.map((n) => n / 4));
  assert.deepEqual(part('Rebuild'), need.map((n) => n * 3 / 4));
  assert.ok(part('Mill').every((v) => v === 0));
});

test('a material tier keeps its default color under a custom cost schedule', async () => {
  const { win } = await page([tier(60, 101, 'light'), tier(0, 60, 'heavy')]);
  assert.equal(win.tierColor('light'), GREEN);
  assert.equal(win.tierColor('heavy'), RED);
  assert.equal(win.tierColor('rehab'), AMBER, 'material tiers use the default labels');
  assert.equal(win.tierColor('no-such-tier'), GRAY);
});

// The Materials mix chart stacks the material tiers the tonnes were priced
// at, which a custom cost schedule does not rename or re-band, so its legend
// lists the seed's material tiers, in the stacks' colors.
test('the Materials mix legend lists the material tiers under a custom cost schedule', async () => {
  const custom = [tier(0, 25, 'rebuild'), tier(25, 50, 'mill'), tier(50, 75, 'overlay'), tier(75, 101, 'seal')];
  const { win, flush } = await page(custom);
  // The page-config seed is the city's too, as on a single-city export.
  win.eval('FORECAST_SEED = { cost_tiers: ' + JSON.stringify(custom) + ' }');
  win.__charts.length = 0;
  win.selectTab('forecast-tab'); win.selectSubtab('forecast-tab', 'materials');
  await flush(12);

  const chart = win.__charts.find((c) => c.config.type === 'bar' && c.options?.plugins?.legend?.labels?.generateLabels);
  assert.ok(chart, 'no Materials mix chart rendered');
  win.Chart.defaults.color = '#c0ffee';
  const legend = chart.options.plugins.legend.labels.generateLabels();
  assert.ok(legend.every((l) => l.fontColor === '#c0ffee'),
    'the legend text takes the theme\'s chart color, not Chart.js\'s black');
  assert.deepEqual(legend.map((l) => [l.text, l.fillStyle]),
    [['Preventive', GREEN], ['Rehab', AMBER], ['Reconstruction', RED]]);
  const byLabel = new Map(legend.map((l) => [l.text.toLowerCase(), l.fillStyle]));
  const stacks = chart.data.datasets.map((d) => [d.label, d.backgroundColor]);
  assert.ok(stacks.length > 0, 'the mix chart has no stacks');
  for (const [label, color] of stacks) {
    assert.equal(byLabel.get(label.toLowerCase()), color, `the ${label} stack is not in its legend color`);
  }
});
