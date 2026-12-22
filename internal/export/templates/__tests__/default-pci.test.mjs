// A city whose config cites no PCI forecasts from
// the default condition, so its hold-steady budget and solvency score rest
// on an assumed starting point. forecast.json's roads entry says so
// (initial_pci_source "default"), and Financials says it in words; elsewhere
// the city's condition tag does.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { withSimulator } from './harness.mjs';
import { metaJSON, scenariosJSON, forecastJSON, seedJSON } from './fixtures.mjs';

function ready(forecast = forecastJSON, url = undefined) {
  return withSimulator({
    data: { 'meta.json': metaJSON, 'scenarios.json': scenariosJSON, 'forecast.json': forecast, 'forecast_seed.json': seedJSON },
    ...(url ? { url } : {}),
  });
}

test('the Financials headline names an assumed PCI', async () => {
  const assumed = forecastJSON.map((f) => (f.resource_type === 'roads' ? { ...f, initial_pci_source: 'default' } : f));
  const h = await ready(assumed, 'https://example.test/index.html?tab=financials');
  h.win.renderSolvencyHeadline();
  const detail = h.$('#solvency-headline .default-pci-detail');
  assert.ok(detail, 'the headline does not flag the assumed PCI');
  assert.ok(detail.textContent.includes('(' + seedJSON.initial_pci + ')'), 'the assumed PCI is not named: ' + detail.textContent);

  const cited = await ready(forecastJSON, 'https://example.test/index.html?tab=financials');
  cited.win.renderSolvencyHeadline();
  assert.ok(cited.$('#solvency-headline .lead'), 'the cited city has no headline');
  assert.equal(cited.$('#solvency-headline .default-pci-detail'), null, 'a cited PCI is flagged as assumed');
});

test('the Financials headline says when a city funds its streets\' upkeep in full', async () => {
  const solvent = forecastJSON.map((f) => {
    if (f.resource_type !== 'roads') return f;
    const rest = { ...f, current_budget: f.break_even_budget * 2 };
    delete rest.tipping_point_year;
    return rest;
  });
  const h = await ready(solvent, 'https://example.test/index.html?tab=financials');
  h.win.eval('liveSolvency = null');
  h.win.renderSolvencyHeadline();
  // Fully funded: the lead quotes no share, and the detail sets the budget
  // against the need without a backlog year (either would be a .num figure).
  const money = h.win.PvmtCommon.fmtMoney;
  const roads = solvent.find((f) => f.resource_type === 'roads');
  const lead = h.$('#solvency-headline .lead');
  assert.ok(lead.textContent.trim().length > 0);
  assert.equal(lead.querySelector('.num'), null, 'a fully funded city is given a share');
  const detail = h.$('#solvency-headline .detail');
  assert.ok(detail.textContent.includes(money(roads.current_budget)) && detail.textContent.includes(money(roads.break_even_budget)),
    detail.textContent);
  assert.equal(detail.querySelector('.num'), null, 'a funded city never names a backlog year');

  // The same city short of need leads with the share it funds, and names
  // the year its backlog passes a full cycle.
  const short = solvent.map((f) => (f.resource_type === 'roads'
    ? { ...f, current_budget: f.break_even_budget / 2, tipping_point_year: 9 } : f));
  const s = await ready(short, 'https://example.test/index.html?tab=financials');
  s.win.eval('liveSolvency = null');
  s.win.renderSolvencyHeadline();
  assert.equal(s.$('#solvency-headline .lead .num').textContent, '50%');
  assert.equal(s.$('#solvency-headline .detail .num').textContent, String(s.get('forecastYearOne()') + 8));
});
