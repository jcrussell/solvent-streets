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
  const h = await ready(assumed, '/cities/alpha-ca/?tab=forecast');
  h.win.renderSolvencyHeadline();
  const detail = h.$('#solvency-headline .default-pci-detail');
  assert.ok(detail, 'the headline does not flag the assumed PCI');
  assert.ok(detail.textContent.includes('(' + seedJSON.initial_pci + ')'), 'the assumed PCI is not named: ' + detail.textContent);

  const cited = await ready(forecastJSON, '/cities/alpha-ca/?tab=forecast');
  cited.win.renderSolvencyHeadline();
  assert.ok(cited.$('#solvency-headline .lead'), 'the cited city has no headline');
  assert.equal(cited.$('#solvency-headline .default-pci-detail'), null, 'a cited PCI is flagged as assumed');
});
