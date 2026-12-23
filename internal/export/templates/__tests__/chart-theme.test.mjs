// A theme toggle recolors the charts already drawn: their gridlines and
// axis text, not only their series. Chart.js copies the scale defaults into
// each chart's own options when it builds it, so setting the new theme's
// Chart.defaults and calling update() left a dark page's charts with the
// light theme's gridlines and tick labels.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { withSimulator } from './harness.mjs';
import { fullData } from './fixtures.mjs';

test('after a theme toggle, drawn charts take the new theme’s gridline and axis text colors', async () => {
  const h = await withSimulator({ data: fullData, beforeParse: (win) => win.localStorage.setItem('pvmtTheme', 'light') });
  h.win.selectTab('financials-tab');
  await h.flush();
  const cssVar = (name) => h.win.PvmtCommon.cssVar(name);
  const light = { grid: cssVar('--border'), text: cssVar('--text-muted') };
  const chart = h.keyedChart('pci');
  assert.ok(chart, 'Financials drew no PCI chart');

  h.$('#theme-toggle [data-theme-choice="dark"]').click();
  assert.equal(h.$('#theme-toggle [data-theme-choice="dark"]').getAttribute('aria-pressed'), 'true');
  assert.equal(h.doc.documentElement.dataset.theme, 'dark');
  const dark = { grid: cssVar('--border'), text: cssVar('--text-muted') };
  assert.notEqual(dark.grid, light.grid, 'the two themes share a gridline color; the test proves nothing');

  const scales = Object.entries(chart.config.options.scales || {});
  assert.ok(scales.length > 0, 'the PCI chart has no axes');
  for (const [id, scale] of scales) {
    assert.equal(scale.grid.color, dark.grid, `axis ${id} gridlines kept the old theme`);
    assert.equal(scale.ticks.color, dark.text, `axis ${id} tick labels kept the old theme`);
    assert.equal(scale.title.color, dark.text, `axis ${id} title kept the old theme`);
  }

  h.$('#theme-toggle [data-theme-choice="light"]').click();
  for (const [id, scale] of Object.entries(chart.config.options.scales)) {
    assert.equal(scale.grid.color, light.grid, `axis ${id} gridlines did not come back to the light theme`);
  }
});

// With nothing stored the page follows the system, so choosing the theme it
// happens to show is still a choice.
test('choosing the theme already showing keeps it for the next visit', async () => {
  const h = await withSimulator({ data: fullData });
  const showing = h.doc.documentElement.dataset.theme;
  assert.equal(h.win.localStorage.getItem('pvmtTheme'), null, 'fixture: a theme is already stored');
  h.$('#theme-toggle [data-theme-choice="' + showing + '"]').click();
  assert.equal(h.win.localStorage.getItem('pvmtTheme'), showing);
});
