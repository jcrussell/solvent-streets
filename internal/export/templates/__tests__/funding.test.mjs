// A cited budget carries what it covers and where it comes from
// (forecast.json's funding). A budget that is one project or one part of the
// program is a lower bound, which the Financials headline says in words;
// elsewhere the city's budget tag does.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { withSimulator } from './harness.mjs';
import { metaJSON, scenariosJSON, forecastJSON, seedJSON } from './fixtures.mjs';

const roadsFE = forecastJSON.find((f) => f.resource_type === 'roads');
const need = roadsFE.break_even_budget;
const withRoads = (extra) => forecastJSON.map((f) => (f.resource_type === 'roads' ? { ...f, ...extra } : f));

function ready(forecast, url = undefined) {
  return withSimulator({
    data: { 'meta.json': metaJSON, 'scenarios.json': scenariosJSON, 'forecast.json': forecast, 'forecast_seed.json': seedJSON },
    ...(url ? { url } : {}),
  });
}

const line = (source, amount, url = 'https://example.com/cip') => ({ source, amount, url, accessed: '2026-06-14' });

async function headline(extra) {
  const h = await ready(withRoads({ current_budget: need / 2, ...extra }), 'https://example.test/index.html?tab=financials');
  h.win.renderSolvencyHeadline();
  return h;
}

test('the Financials headline links its sources', async () => {
  const h = await headline({
    funding: { grade: 'A', scope: 'pavement', years: [2024, 2027], lines: [line('Resurfacing', 4e6), line('Slurry <b>seal</b>', 8e5)] },
    initial_pci_cite: { source: 'PCI report', url: 'https://example.com/pci' },
  });
  const links = h.$$('#headline-sources a');
  assert.deepEqual(links.map((a) => a.textContent), ['Resurfacing', 'Slurry <b>seal</b>', 'PCI report']);
  assert.equal(links[2].getAttribute('href'), 'https://example.com/pci');
  assert.ok(h.$('#headline-sources').textContent.includes('fiscal 2024–2027'));
  assert.ok(!h.$('#solvency-headline .lead').textContent.includes('at least'));
});

test('the Financials headline calls a one-project budget a lower bound', async () => {
  const h = await headline({ funding: { grade: 'C', scope: 'pavement', one_off: true, lines: [line('2025 project', need / 2)] } });
  assert.match(h.$('#solvency-headline .lead').textContent, /funds at least \d+%/);
  assert.ok(h.$('#headline-sources').textContent.includes('one project'));
});

test('a source with another kind of URL is not linked, and no source means no list', async () => {
  const h = await headline({ initial_pci_cite: { source: 'odd', url: 'javascript:alert(1)' } });
  assert.equal(h.$$('#headline-sources a').length, 0);
  assert.ok(h.$('#headline-sources').textContent.includes('odd'));
  const bare = await headline({});
  assert.equal(bare.$('#headline-sources'), null);
});
