// How the Data tab groups what it knows: Pavement is the overview, and each
// thing a reader comes asking about (roads, parking) has a section of its
// own.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { openCity } from './harness.mjs';
import { fullData, metaJSON } from './fixtures.mjs';

function open(meta = metaJSON, query = '?city=alpha-ca&tab=data') {
  return openCity({ data: { ...fullData, 'meta.json': meta }, url: 'https://example.test/index.html' + query });
}
// onShow lists the sub-tabs on show, in order.
const onShow = ($$) => $$('#data-tab .subtab-btn').filter(b => !b.hidden).map(b => b.dataset.view);

test('each resource has its section: the overview, the roads with their widths, and the parking', async () => {
  const { $, $$ } = await open();
  assert.deepEqual(onShow($$), ['overview', 'roads', 'parking', 'services', 'sources', 'settings']);
  // Pavement is the overview: the three bars and the sidewalks.
  assert.ok($('#data-view-overview').contains($('#pavement-areas')));
  assert.ok($('#data-view-overview').contains($('#pavement-sidewalks')));
  assert.equal($('#data-view-overview').querySelector('table'), null, 'the overview has a breakdown that belongs to a section');
  assert.match($('#pavement-more').textContent, /Roads and parking are broken down under their own tabs/);
  // Roads: by type first, then how wide they are.
  const roads = $('#data-view-roads');
  assert.ok(roads.contains($('#roads-types')));
  assert.ok(roads.contains($('#data-city-widths')));
  assert.ok($('#data-roads-types').compareDocumentPosition($('#data-city-widths')) & 4, 'the widths come before the roads by type');
  assert.match($('#roads-scope-note').textContent, /^Roads the city itself maintains\./);
  // Parking: spaces, kinds and lot sizes.
  const parking = $('#data-view-parking');
  for (const id of ['parking-lead', 'parking-kinds', 'lot-sizes']) assert.ok(parking.contains($('#' + id)), id + ' is not under Parking');
  // City-only parking is what the map marks as public or the city's, which
  // is not what the city owns, and the page says so.
  assert.match($('#parking-scope-note').textContent, /^Parking the map marks as public or as the city's: .*a city lot with no such tag is left out.*privately owned/);
  // It sends the reader to the control by the name the page gives it.
  assert.ok($('#parking-scope-note').textContent.includes('choose ' + $('button[data-scope="all"]').getAttribute('aria-label')));
  assert.equal(parking.firstElementChild.tagName, 'H3', 'the section opens with a note, not its heading');
});

test('?view=roads and ?view=parking open their sections', async () => {
  for (const view of ['roads', 'parking']) {
    const { $, win } = await open(metaJSON, '?city=alpha-ca&tab=data&view=' + view);
    assert.equal($('#data-view-' + view).hidden, false);
    assert.equal($('#data-view-overview').hidden, true);
    assert.equal(new URLSearchParams(win.location.search).get('view'), view);
  }
});

test('a city with no parking has no Parking section, and a link to it opens Pavement', async () => {
  const { $, $$, win } = await open({ ...metaJSON, missing_resources: ['parking'] }, '?city=alpha-ca&tab=data&view=parking');
  assert.equal($('#data-view-parking-btn').hidden, true);
  assert.equal($('#data-view-parking').innerHTML, '');
  assert.deepEqual(onShow($$).slice(0, 2), ['overview', 'roads']);
  assert.equal($('#data-view-overview').hidden, false);
  assert.equal(new URLSearchParams(win.location.search).get('view'), null);
});

test('the roads and parking sections follow the scope toggle, and say whose they are', async () => {
  const { $, $$, win, flush } = await open();
  const roadArea = () => $$('#roads-types tbody tr').pop().querySelectorAll('td')[1].textContent;
  const city = roadArea();
  win.selectScope('all', { push: false });
  await flush();
  assert.notEqual(roadArea(), city);
  assert.match($('#roads-scope-note').textContent, /^Every road inside the city boundary/);
  assert.match($('#parking-scope-note').textContent, /^All mapped parking inside the city boundary/);
});

test('a city with no roads has an empty roads-by-type block over the widths\' own message', async () => {
  const { $ } = await open({ ...metaJSON, missing_resources: ['roads'], widths: undefined });
  assert.equal($('#data-roads-types').innerHTML, '');
  assert.equal($('#data-view-roads-btn').hidden, false);
  assert.match($('#data-city-widths').textContent, /have not been published for this city yet/);
});
