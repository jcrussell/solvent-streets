// Overlapping data loads: switching cities while the previous city's files are
// still in flight must leave the NEWER city on screen. loadCityData and
// loadFinancials each bump a generation counter and bail after every await if
// a newer load has started. These specs make the race happen: the outgoing
// city's response is held until after the incoming city's lands.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { hexFC, load, openCity } from './harness.mjs';
import { fullData, metaJSON, scenariosJSON } from './fixtures.mjs';

const mapData = {
  ...fullData,
  'meta.json': metaJSON,
  'hexgrid.geojson': hexFC([{ all: { roads: { area: 1000, share: 0.4 } }, city_same: 1 }]),
};

// perCity gives alpha-ca and beta-ca their own copy of file, tagged so a spec
// can tell whose data is on screen. Per-city keys come FIRST: the fetch stub
// matches by suffix and takes the first key that matches, so a bare
// 'meta.json' listed earlier would answer for every city.
function perCity(file, base, tag) {
  return {
    ['cities/alpha-ca/data/' + file]: tag(structuredClone(base), 'alpha'),
    ['cities/beta-ca/data/' + file]: tag(structuredClone(base), 'beta'),
  };
}

test('a slow load for the previous city cannot overwrite the city switched to', async () => {
  const data = {
    ...perCity('meta.json', metaJSON, (m, who) => ({ ...m, name: who + ' project' })),
    ...fullData,
  };
  // The page loads CITIES[0] (Alpha) once the map is ready; hold Alpha's
  // meta.json so that load is still in flight when the user switches to Beta.
  const { win, get, flush, release, fireMap } = load({ data, hold: ['cities/alpha-ca/data/meta.json'] });
  const shown = () => get('lastCityMeta && lastCityMeta.name');
  await flush();
  fireMap('load');
  await flush();
  assert.equal(shown(), null, 'Alpha\'s held load should not have rendered yet');

  win.selectCity('beta-ca');
  await flush();
  assert.equal(shown(), 'beta project', 'the Beta load did not render');

  // Alpha's response finally arrives. It belongs to a superseded load and must
  // be dropped rather than replace Beta's stats (or re-add its map sources,
  // which the MapLibre-faithful stub would throw on).
  release('cities/alpha-ca/data/meta.json');
  await flush(12);
  assert.equal(shown(), 'beta project', 'a stale Alpha response overwrote Beta');
});

test('a slow financials load for the previous city cannot replace the new one', async () => {
  const data = {
    ...perCity('scenarios.json', scenariosJSON, (s, who) => ({ ...s, __city: who })),
    ...fullData,
  };
  const { win, get, flush, release } = load({ data, hold: ['cities/alpha-ca/data/scenarios.json'] });
  await flush();

  win.selectCity('beta-ca');
  await flush();
  assert.equal(get('scenarioData && scenarioData.__city'), 'beta', 'the Beta financials did not load');

  release('cities/alpha-ca/data/scenarios.json');
  await flush(12);
  assert.equal(get('scenarioData && scenarioData.__city'), 'beta', 'a stale Alpha scenarios.json replaced Beta');
});

// While a city loads, the map's controls would act on the city that is gone:
// a box unticked then came back ticked over a map still drawn without it.
test('the map\'s controls act on nothing while a city loads', async () => {
  const h = await openCity({ data: mapData });
  assert.ok(h.$$('#toggles input').length > 0, 'fixture: the map has no layer boxes');
  h.hold('cities/beta-ca/data/meta.json');
  h.win.selectCity('beta-ca');
  await h.flush();
  assert.equal(h.$$('#toggles input').length, 0, 'the last city\'s boxes are still offered');
  assert.equal(h.$('#region-select-btn').disabled, true);

  h.release('cities/beta-ca/data/meta.json');
  await h.flush(12);
  assert.equal(h.$('#region-select-btn').disabled, false);
  assert.ok(h.$$('#toggles input').every((box) => box.checked));
});

test('a Color by chosen while a city loads is drawn once its data is in', async () => {
  const h = await openCity({ data: mapData });
  h.win.selectTab('map-tab');
  h.hold('cities/beta-ca/data/meta.json');
  h.win.selectCity('beta-ca');
  await h.flush();
  h.win.selectHexMetric('maintained_area');
  assert.equal(new URL(h.win.location.href).searchParams.get('metric'), 'maintained_area');

  h.release('cities/beta-ca/data/meta.json');
  await h.flush(12);
  assert.equal(h.get('hexMetric'), 'maintained_area', 'the choice was dropped');
  assert.equal(h.$('#hex-metric').value, 'maintained_area');
  assert.equal(new URL(h.win.location.href).searchParams.get('metric'), 'maintained_area');
});
