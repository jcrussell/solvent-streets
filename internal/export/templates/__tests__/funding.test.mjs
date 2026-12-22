// A cited budget carries what it covers and where it comes from
// (forecast.json's funding). A budget that is one project or one part of the
// program is a lower bound: it is shown with ≥ and ranked, but the medal goes
// to a city whose budget covers the whole pavement program.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { withSimulator } from './harness.mjs';
import { metaJSON, scenariosJSON, forecastJSON, seedJSON } from './fixtures.mjs';

const roadsFE = forecastJSON.find((f) => f.resource_type === 'roads');
const need = roadsFE.break_even_budget;
const withRoads = (extra) => forecastJSON.map((f) => (f.resource_type === 'roads' ? { ...f, ...extra } : f));

/** A Compare city funding share of its need, its budget of the given grade. */
function city(name, share, grade) {
  return {
    slug: name.toLowerCase(), name, meta: metaJSON, scenarios: scenariosJSON, seed: seedJSON,
    forecast: withRoads({ current_budget: need * share, funding_gap: 1 / share - 1, funding: grade ? { grade } : undefined }),
  };
}

function ready(forecast, url = undefined) {
  return withSimulator({
    data: { 'meta.json': metaJSON, 'scenarios.json': scenariosJSON, 'forecast.json': forecast, 'forecast_seed.json': seedJSON },
    ...(url ? { url } : {}),
  });
}

test('Compare gives medals only to budgets for the whole program', async () => {
  const h = await ready(forecastJSON);
  h.win.renderCompare([city('Low', 0.9, 'C'), city('Broad', 0.8, 'B'), city('Whole', 0.7, 'A'), city('Plain', 0.6)]);
  const card = (slug) => h.$(`#solvency-cards .score-card[data-slug="${slug}"]`);
  const medal = (slug) => card(slug).querySelector('.rank-medal').textContent;
  const score = (slug) => card(slug).querySelector('.score-value').textContent;
  // Ranks follow the score, whatever the grade.
  assert.deepEqual(h.$$('#solvency-cards .score-card').map((c) => c.getAttribute('data-slug')), ['low', 'broad', 'whole', 'plain']);
  assert.equal(medal('low'), '#1');
  assert.equal(medal('broad'), '#2');
  assert.equal(medal('whole'), '\u{1F947}', 'the best whole-program budget takes gold');
  assert.equal(medal('plain'), '\u{1F948}', 'a budget the config does not describe is taken as stated');
  assert.ok(score('low').startsWith('≥'), 'a lower bound is not marked: ' + score('low'));
  for (const slug of ['broad', 'whole', 'plain']) assert.ok(!score(slug).includes('≥'), slug + ' is marked as a lower bound');
  assert.equal(h.win.document.getElementById('lower-bound-note').hidden, false);
  const gapAward = h.$$('#leaderboard-list .lb-award').map((el) => el.textContent).find((s) => s.includes('Smallest Funding Gap'));
  assert.ok(gapAward && gapAward.endsWith('Whole'), 'the funding-gap award names ' + gapAward);

  h.win.renderCompare([city('Whole', 0.7, 'A'), city('Plain', 0.6)]);
  assert.equal(h.win.document.getElementById('lower-bound-note').hidden, true, 'the note stays up with no lower bound in view');
});

test('a fully funded lower bound scores a plain 100', async () => {
  const h = await ready(forecastJSON);
  h.win.renderCompare([city('Low', 1.5, 'C'), city('Whole', 0.7, 'A')]);
  assert.equal(h.$('#solvency-cards .score-card[data-slug="low"] .score-value').textContent, '100');
});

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

test('reported spending is labeled, ranked and takes no medal', async () => {
  const h = await ready(forecastJSON);
  const reported = city('State', 0.9, 'B');
  reported.forecast.find((f) => f.resource_type === 'roads').funding.reported = true;
  h.win.renderCompare([reported, city('Whole', 0.7, 'A')]);
  const card = h.$('#solvency-cards .score-card[data-slug="state"]');
  assert.equal(card.querySelector('.rank-medal').textContent, '#1');
  assert.ok(card.querySelector('.score-label').textContent.includes('reported spending'));
  assert.ok(card.querySelector('.score-breakdown').textContent.includes('Reported Spending'));
  assert.equal(h.win.document.getElementById('reported-spending-note').hidden, false);
  h.win.renderCompare([city('Whole', 0.7, 'A'), city('Plain', 0.6)]);
  assert.equal(h.win.document.getElementById('reported-spending-note').hidden, true);
});
