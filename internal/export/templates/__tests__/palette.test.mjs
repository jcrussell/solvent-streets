// The site's chart colors: every one a theme token with a light and a dark
// value, grouped by chart family, and the groups told apart by readers with a color vision deficiency
// as well as without. The separation is measured, not judged by eye:
// distance in OKLab (x100) between two colors as seen, and as simulated for
// protanopia and deuteranopia (Machado, Oliveira & Fernandes 2009).
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { join, dirname } from 'node:path';
import { fileURLToPath } from 'node:url';
import { load, withSimulator, drag, plain } from './harness.mjs';
import { fullData, readFixture, seedJSON, hexgridJSON } from './fixtures.mjs';

const THEME = readFileSync(join(dirname(fileURLToPath(import.meta.url)), '..', 'common.css'), 'utf8');

/** tokens is a theme block's hex color tokens by name. @param {string} selector */
function tokens(selector) {
  const block = THEME.slice(THEME.indexOf(selector + ' {'));
  return Object.fromEntries(Array.from(block.slice(0, block.indexOf('\n}')).matchAll(/(--[\w-]+):\s*(#[0-9a-f]{6});/g), (m) => [m[1], m[2]]));
}
const LIGHT = tokens(':root');
const DARK = tokens(':root[data-theme="dark"]');
const THEMES = { light: LIGHT, dark: { ...LIGHT, ...DARK } };

// Every color scheme has a light and a dark value, written out even where
// the two are equal, so the dark theme never inherits a color by omission.
test('every color token has a dark value', () => {
  const missing = Object.keys(LIGHT).filter((n) => !(n in DARK));
  assert.deepEqual(missing, [], `no dark value for ${missing.join(', ')}`);
});

const linear = (hex) => [1, 3, 5].map((i) => {
  const c = parseInt(hex.slice(i, i + 2), 16) / 255;
  return c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
});
const oklab = ([r, g, b]) => {
  const l = Math.cbrt(0.4122214708 * r + 0.5363325363 * g + 0.0514459929 * b);
  const m = Math.cbrt(0.2119034982 * r + 0.6806995451 * g + 0.1073969566 * b);
  const s = Math.cbrt(0.0883024619 * r + 0.2817188376 * g + 0.6299787005 * b);
  return [0.2104542553 * l + 0.793617785 * m - 0.0040720468 * s, 1.9779984951 * l - 2.428592205 * m + 0.4505937099 * s, 0.0259040371 * l + 0.7827717662 * m - 0.808675766 * s];
};
const SEEN = {
  normal: [[1, 0, 0], [0, 1, 0], [0, 0, 1]],
  protan: [[0.152286, 1.052583, -0.204868], [0.114503, 0.786281, 0.099216], [-0.003882, -0.048116, 1.051998]],
  deutan: [[0.367322, 0.860646, -0.227968], [0.280085, 0.672501, 0.047413], [-0.01182, 0.04294, 0.968881]],
};
/** seen is a color in OKLab as a kind of vision sees it. */
const seen = (hex, kind) => oklab(SEEN[kind].map((row) => Math.max(0, Math.min(1, row.reduce((sum, k, i) => sum + k * linear(hex)[i], 0)))));
/** distance is how far apart two colors look to a kind of vision. */
function distance(a, b, kind) {
  const [p, q] = [seen(a, kind), seen(b, kind)];
  return 100 * Math.hypot(p[0] - q[0], p[1] - q[1], p[2] - q[2]);
}
const lightness = (hex) => oklab(linear(hex))[0];
const seenLightness = (hex, kind) => seen(hex, kind)[0];

// Any two colors of a group can meet in one chart: each pair must be apart
// by 15 as seen and by 8 with either deficiency. Tokens are six-digit hex:
// the page appends an alpha to some and interpolates between others.
/** @param {Record<string, string>} colors name → hex @param {string} where */
function assertApart(colors, where) {
  const names = Object.keys(colors);
  for (let i = 0; i < names.length; i++) {
    for (let j = i + 1; j < names.length; j++) {
      const [a, b] = [colors[names[i]], colors[names[j]]];
      const pair = `${where}: ${names[i]} ${a} and ${names[j]} ${b}`;
      assert.ok(distance(a, b, 'normal') >= 15, `${pair} look alike`);
      for (const kind of ['protan', 'deutan']) assert.ok(distance(a, b, kind) >= 8, `${pair} look alike with ${kind}opia`);
    }
  }
}
const pick = (theme, names) => Object.fromEntries(names.map((n) => { assert.match(theme[n] || '', /^#/, `no ${n}`); return [n, theme[n]]; }));

const STATUS = ['--good', '--fair', '--poor'];
const SCENARIOS = ['--scenario-baseline', '--scenario-full', '--scenario-today', '--scenario-whatif'];

for (const [name, theme] of Object.entries(THEMES)) {
  test(`${name}: good, fair and poor are told apart`, () => assertApart(pick(theme, STATUS), name));
  test(`${name}: the scenario lines are told apart`, () => assertApart(pick(theme, SCENARIOS), name));

  test(`${name}: Compare's columns are told apart, and none passes for a condition`, () => {
    const cats = pick(theme, [1, 2, 3, 4, 5, 6].map((n) => '--cat-' + n));
    assertApart(cats, name);
    for (const [token, hex] of Object.entries(cats)) {
      for (const [what, other] of Object.entries(pick(theme, STATUS))) {
        assert.ok(distance(hex, other, 'normal') >= 15, `${name}: ${token} ${hex} passes for ${what} ${other}`);
      }
    }
  });

  // Good to bad is read the same everywhere, so no other chart color may
  // pass for one of its three. The series colors also share tabs with the
  // resource colors (Data, Compare, Aggregate); the scenario lines do not.
  test(`${name}: no scenario or series color passes for a condition, and no series color for a resource`, () => {
    const status = pick(theme, STATUS);
    const resources = readFixture('meta.json').stats.reduce((o, s) => ({ ...o, [s.resource_type]: s.color }), {});
    assert.ok(Object.keys(resources).length > 0, 'the fixture has no resource colors');
    /** @param {string[]} names @param {Record<string, string>} others */
    const clear = (names, others) => {
      for (const [token, hex] of Object.entries(pick(theme, names))) {
        for (const [what, other] of Object.entries(others)) {
          assert.ok(distance(hex, other, 'normal') >= 15, `${name}: ${token} ${hex} passes for ${what} ${other}`);
        }
      }
    };
    clear(SCENARIOS.slice(1), status);
    clear(['--series', '--series-muted'], { ...status, ...resources });
  });

  test(`${name}: each ramp runs one way in lightness, in steps that show`, () => {
    for (const [family, n] of [['--metric-seq-', 6], ['--ord-', 4], ['--evidence-', 5]]) {
      const ls = Array.from({ length: n }, (_, i) => lightness(pick(theme, [family + (i + 1)])[family + (i + 1)]));
      const steps = ls.slice(1).map((l, i) => l - ls[i]);
      assert.ok(steps.every((d) => Math.sign(d) === Math.sign(steps[0]) && Math.abs(d) >= 0.06), `${name}: ${family}* is uneven: ${ls.map((l) => l.toFixed(2))}`);
    }
  });
}

// Play follows the theme like the dashboard: its page and script name theme
// tokens and hold no color of their own.
test('the Play page holds no color of its own', () => {
  const src = (file) => readFileSync(join(dirname(fileURLToPath(import.meta.url)), '..', file), 'utf8');
  for (const file of ['game.html.tmpl', 'game.css', 'game.js']) {
    const colors = src(file).match(/#[0-9a-f]{3}(?:[0-9a-f]{3})?\b(?![\w-])/gi) || [];
    assert.deepEqual(colors, [], `${file} hard-codes ${colors.join(', ')}`);
  }
});

// The Play board paints each hex's condition band, worst first, and a road
// closed to gravel. The bands are an order, so they must run one way in
// lightness in steps that show, as seen and with either deficiency; the
// gravel must pass for no band. Read off the paint rule the page builds,
// in each theme.
for (const name of Object.keys(THEMES)) {
  test(`${name}: the Play bands read in order, and gravel passes for none of them`, async () => {
    const h = load({
      url: '/cities/alpha-ca/play/', wasm: true,
      data: { ...fullData, 'forecast_seed.json': seedJSON, 'hexgrid.geojson': hexgridJSON },
      before: (win) => { win.document.documentElement.dataset.theme = name; },
    });
    await h.flush();
    h.fireMap('load');
    await h.flush(12);
    const layer = h.get('map').__layers.get('play-fill');
    assert.ok(layer, 'the board did not boot');
    const [, , gravel, match] = plain(layer.paint['fill-color']);
    const arms = match.slice(2, -1);
    const bands = arms.filter((_, i) => i % 2 === 1);
    assert.deepEqual(arms.filter((_, i) => i % 2 === 0), bands.map((_, i) => i), 'the bands are not 0..n-1');
    assert.equal(bands.length, h.win.PVMT_CONFIG.band_count);
    for (const kind of ['normal', 'protan', 'deutan']) {
      const ls = bands.map((hex) => seenLightness(hex, kind));
      const steps = ls.slice(1).map((l, i) => l - ls[i]);
      assert.ok(steps.every((d) => d >= 0.06), `${name}: the bands ${bands.join(' ')} do not lighten from worst to best in steps that show (${kind}): ${ls.map((l) => l.toFixed(2))}`);
    }
    for (const band of bands) assertApart({ gravel, band }, `${name} Play board`);
  });
}

// A scenario's color is what the scenario is, so dropping the partial
// funding levels from the set repaints nothing; and a chart drawn in one
// theme is recolored by the switch to the other.
test('a scenario line is colored by what it is, and follows the theme', async () => {
  const draw = async (scenarios) => {
    const h = load({ data: { ...fullData, 'scenarios.json': scenarios } });
    await h.flush();
    h.win.selectTab('forecast-tab');
    await h.flush();
    return h;
  };
  const lines = (h) => Object.fromEntries(h.win.__charts.find((c) => c.config.type === 'line').data.datasets.map((d) => [d.label, d.borderColor()]));
  const all = readFixture('scenarios.json');
  const h = await draw(all);
  const expected = { 'Baseline (Do Nothing)': LIGHT['--scenario-baseline'], 'Full Funding': LIGHT['--scenario-full'] };
  assert.deepEqual(lines(h), expected);

  const bounds = JSON.parse(JSON.stringify(all));
  for (const scope of Object.keys(bounds)) {
    if (Array.isArray(bounds[scope])) bounds[scope] = bounds[scope].filter((s) => !/^fund-(25|50)pct$/.test(s.scenario.name));
  }
  assert.deepEqual(lines(await draw(bounds)), expected);

  // The switch redraws the charts, which is when a color is read again.
  let redrawn = 0;
  for (const c of h.win.__charts) c.update = () => { redrawn++; };
  h.win.setTheme('dark');
  assert.equal(h.win.document.documentElement.dataset.theme, 'dark');
  assert.ok(redrawn > 0, 'the theme switch redraws no chart');
  assert.equal(lines(h)['Full Funding'], THEMES.dark['--scenario-full']);
});

// The interactive lines take the other two scenario colors, the what-if dashed.
test('today\'s budget and the what-if have scenario colors of their own', async () => {
  const h = await withSimulator({ data: fullData, url: '/cities/alpha-ca/?tab=forecast' });
  // A budget off today's draws the what-if beside the status quo.
  const slider = h.$('#budget-slider');
  drag(h.win, '#budget-slider', slider.value === slider.min ? slider.max : slider.min);
  const [today, whatif] = [h.win.eval('TODAY_LINE'), h.win.eval('WHATIF_LINE')];
  const drawn = Object.fromEntries(h.keyedChart('pci').data.datasets
    .filter((d) => d.label === today || d.label === whatif)
    .map((d) => [d.label, { color: d.borderColor(), dash: plain(d.borderDash) }]));
  assert.deepEqual(drawn, {
    [today]: { color: LIGHT['--scenario-today'], dash: [] },
    [whatif]: { color: LIGHT['--scenario-whatif'], dash: [6, 3] },
  });
});
