// The hexgrid.geojson reader. This is the B6 change
// that would have silently dropped 69.7% of city-scope features while the map
// kept rendering — the exact class of failure eslint and tsc cannot see.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { load, openCity, hexFC } from './harness.mjs';
import { metaJSON, readFixture } from './fixtures.mjs';

// Four per-feature property shapes exist in a hexgrid file, and all four have
// to roll up correctly:
//   city_same: 1   -> city scope reuses the all-scope coverage (the dedup, ~70% of features)
//   city: {...}    -> city scope differs and carries its own object
//   all only       -> the hex has no city-scope rows at all
//   id only        -> a grid hex with no pavement rows: geometry for
//                     stored metrics, nothing for the pavement colorings

function loadHexes(hexgrid) {
  return openCity({ data: { 'meta.json': metaJSON, 'hexgrid.geojson': hexgrid } });
}

test('all three per-feature scope shapes roll up correctly', async () => {
  const { get } = await loadHexes(hexFC([
    { all: { roads: { area: 100, share: 0.1 } }, city_same: 1 },              // dedup
    { all: { roads: { area: 200, share: 0.2 } }, city: { roads: { area: 50, share: 0.05 } } },
    { all: { roads: { area: 300, share: 0.3 } } },                             // all only
  ]));

  const byScope = get('hexDataByScope');
  assert.equal(byScope.all.roads.length, 3, 'every hex has all-scope coverage');
  assert.equal(byScope.city.roads.length, 2,
    'city scope should hold the city_same hex and the explicit-city hex, and only those');

  // Array.from, not .map: arrays produced inside the jsdom realm have a
  // different Array.prototype, and deepStrictEqual compares prototypes. Build
  // the array in this realm instead.
  const cityAreas = Array.from(byScope.city.roads, (f) => f.properties.area).sort((a, b) => a - b);
  assert.deepEqual(cityAreas, [50, 100],
    'city_same must reuse the all-scope measurement (100), not drop it or read the city object');
});

test('a city_same hex is not silently dropped from city scope', async () => {
  // The regression this exists for: reading f.properties.city directly means
  // every city_same feature has no city entry and vanishes. With 70% of a real
  // file deduped, the map still draws and the totals are quietly ~1/3 right.
  const { get } = await loadHexes(hexFC(
    Array.from({ length: 10 }, () => ({ all: { roads: { area: 100, share: 0.1 } }, city_same: 1 })),
  ));

  assert.equal(get('hexDataByScope').city.roads.length, 10,
    'every city_same hex must appear in city scope');
});

test('an unsupported hexgrid version is refused rather than under-reported', async () => {
  // Failing loudly is the point: an older client reading a newer file finds
  // keys it does not know (or misses ones it expects) and under-reports with no
  // error anywhere.
  const stale = hexFC([{ all: { roads: { area: 100, share: 0.1 } } }]);
  delete stale.v;
  const { get, doc } = await loadHexes(stale);

  assert.equal(Object.keys(get('hexDataByScope').city).length, 0,
    'a version-less file must not populate any scope');
  // The banner is up, with a line naming the file and the format the page reads.
  assert.equal(doc.getElementById('error-banner').hidden, false, 'no error surfaced for an unsupported hexgrid format');
  const version = get('PVMT_CONFIG.hexgrid_version');
  assert.ok(Array.from(doc.querySelectorAll('#error-banner-list li'))
    .some((li) => li.textContent.includes('hexgrid') && li.textContent.includes('v' + version)),
  'no banner line names the hexgrid and v' + version);
});

test('multiple resource types stay separated per scope', async () => {
  const { get } = await loadHexes(hexFC([
    {
      all: { roads: { area: 100, share: 0.1 }, sidewalks: { area: 20, share: 0.02 } },
      city_same: 1,
    },
  ]));

  const city = get('hexDataByScope').city;
  assert.equal(city.roads.length, 1);
  assert.equal(city.sidewalks.length, 1);
  assert.equal(city.sidewalks[0].properties.area, 20);
});

test('parking spaces ride the per-resource map into the blended hex layer', async () => {
  const { get, win } = await loadHexes(hexFC([
    { all: { roads: { area: 100, share: 0.1 }, parking: { area: 60, share: 0.06, spaces: 12 } }, city_same: 1 },
    { all: { roads: { area: 100, share: 0.1 } }, city_same: 1 },
  ]));
  const parking = get('hexDataByScope').all.parking;
  assert.equal(parking.length, 1);
  assert.equal(parking[0].properties.spaces, 12, 'spaces must be read from the parking map');
  assert.equal(get('hexDataByScope').all.roads[0].properties.spaces, 0, 'resources without the key read as 0');

  const fc = win.buildBlendedHexFC();
  const byId = {};
  for (const f of fc.features) byId[f.properties.hex_id] = f.properties;
  assert.equal(byId['hex:0:0'].spaces, 12, 'the blended layer must carry the hex spaces for the tooltip');
  assert.equal(byId['hex:0:1'].spaces, 0);
});

// A hex the boundary clip left whole ships without geometry, and the page
// rebuilds it from its id and the file's lattice. The reference is the
// geometry the exporter would have written for every hex
// (js_harness_test.go:writeJSFixtureBoard), so the rebuild must match it
// coordinate for coordinate: a neighbor that kept its geometry shares the
// rebuilt hex's vertices, and any drift would open a seam on the map.
test('whole hexes are rebuilt to exactly the geometry the exporter would write', () => {
  const { win } = load();
  const fc = readFixture('hexgrid.geojson');
  const want = readFixture('hexgrid-geometry.json');
  const bare = fc.features.filter((f) => !f.geometry).length;
  assert.ok(bare > 0, 'the fixture hexgrid has no whole hex to rebuild');
  assert.ok(bare < fc.features.length, 'the fixture hexgrid has no clipped hex');
  assert.ok(fc.lattice && fc.lattice.hex_edge_m > 0, 'the hexgrid carries no lattice');

  const n = fc.features.length;
  win.PvmtCommon.fillHexGeometry(fc);
  assert.equal(fc.features.length, n, 'a feature was dropped');
  for (const f of fc.features) {
    assert.deepEqual(JSON.parse(JSON.stringify(f.geometry)), want[f.properties.id], f.properties.id);
  }
});

test('a geometry-less feature off the lattice is dropped, not drawn at 0,0', () => {
  const { win } = load();
  const fc = win.PvmtCommon.fillHexGeometry({
    lattice: { hex_edge_m: 100, utm_zone: '10N', coordinate_decimals: 5 },
    features: [{ type: 'Feature', properties: { id: 'not-a-hex' } }],
  });
  assert.equal(fc.features.length, 0);
  const none = win.PvmtCommon.fillHexGeometry({
    features: [{ type: 'Feature', properties: { id: 'hex:1:2' } }],
  });
  assert.equal(none.features.length, 0, 'without a lattice nothing can be rebuilt');
});

test('the map draws a whole hex the file ships without geometry', async () => {
  const fc = readFixture('hexgrid.geojson');
  const bare = fc.features.find((f) => !f.geometry && f.properties.all);
  assert.ok(bare, 'the fixture hexgrid has no whole hex with coverage');
  const { get } = await loadHexes(fc);
  const id = bare.properties.id;
  assert.ok(get('hexGeomById')[id], 'the whole hex has no geometry on the map');
  const roads = get('hexDataByScope').all.roads || [];
  const f = roads.find((x) => x.properties.hex_id === id);
  assert.ok(f && f.geometry && f.geometry.type === 'Polygon', 'the coverage feature lacks the rebuilt polygon');
});
